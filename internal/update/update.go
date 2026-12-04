// Package update checks GitHub releases and installs new versions of the .deb package.
package update

import (
	"testnet-gateway/internal/i18n"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// InstalledBinary is where the .deb package puts the GUI binary.
const InstalledBinary = "/usr/bin/testnet-gateway"

// ErrCancelled is returned when the user closes the password dialog.
var ErrCancelled = errors.New(i18n.T("installation cancelled"))

// Release describes the latest published version.
type Release struct {
	Version   string // "1.3.0"
	Tag       string // "v1.3.0"
	Notes     string
	PageURL   string
	AssetName string
	AssetURL  string
	Size      int64
	SHA256    string // hex, empty if GitHub did not provide a digest
}

var repoRe = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

// NormalizeRepo accepts "owner/name" or a GitHub URL and returns "owner/name".
func NormalizeRepo(s string) (string, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimSuffix(s, ".git")
	s = strings.TrimSuffix(s, "/")
	for _, p := range []string{"https://github.com/", "http://github.com/", "github.com/"} {
		s = strings.TrimPrefix(s, p)
	}
	if s == "" {
		return "", nil
	}
	if !repoRe.MatchString(s) {
		return "", errors.New(i18n.T("enter the repository as owner/name, for example: alice/testnet-gateway"))
	}
	return s, nil
}

var client = &http.Client{Timeout: 30 * time.Second}

// Latest returns the latest non-draft, non-prerelease release of the repository.
func Latest(ctx context.Context, repo string) (*Release, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/"+repo+"/releases/latest", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "testnet-gateway-updater")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf(i18n.T("GitHub is unreachable: %w"), err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, errors.New(i18n.T("repository %s has no published releases (or it is private)", repo))
	case http.StatusForbidden, http.StatusTooManyRequests:
		return nil, errors.New(i18n.T("GitHub is rate limiting requests, try again later"))
	default:
		return nil, errors.New(i18n.T("GitHub answered HTTP %d", resp.StatusCode))
	}
	var gh struct {
		TagName string `json:"tag_name"`
		Body    string `json:"body"`
		HTMLURL string `json:"html_url"`
		Assets  []struct {
			Name   string `json:"name"`
			URL    string `json:"browser_download_url"`
			Size   int64  `json:"size"`
			Digest string `json:"digest"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&gh); err != nil {
		return nil, fmt.Errorf(i18n.T("unexpected GitHub response: %w"), err)
	}
	rel := &Release{Tag: gh.TagName, Version: strings.TrimPrefix(gh.TagName, "v"), Notes: strings.TrimSpace(gh.Body), PageURL: gh.HTMLURL}
	for _, a := range gh.Assets {
		if strings.HasPrefix(a.Name, "testnet-gateway_") && strings.HasSuffix(a.Name, "_amd64.deb") {
			rel.AssetName, rel.AssetURL, rel.Size = a.Name, a.URL, a.Size
			rel.SHA256 = strings.TrimPrefix(a.Digest, "sha256:")
			break
		}
	}
	return rel, nil
}

func parseVersion(v string) []int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+~"); i >= 0 {
		v = v[:i]
	}
	var out []int
	for _, p := range strings.Split(v, ".") {
		n, err := strconv.Atoi(p)
		if err != nil {
			n = 0
		}
		out = append(out, n)
	}
	return out
}

// Newer reports whether version a is newer than b.
func Newer(a, b string) bool {
	pa, pb := parseVersion(a), parseVersion(b)
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if x != y {
			return x > y
		}
	}
	return false
}

// CacheDir is where downloaded packages are stored.
func CacheDir() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = filepath.Join(os.Getenv("HOME"), ".cache")
	}
	return filepath.Join(dir, "testnet-gateway")
}

// Download fetches the release package and verifies its SHA-256 when GitHub provides one.
func Download(ctx context.Context, rel *Release, progress func(done, total int64)) (string, error) {
	if rel.AssetURL == "" {
		return "", errors.New(i18n.T("release %s has no testnet-gateway_*_amd64.deb file", rel.Tag))
	}
	if err := os.MkdirAll(CacheDir(), 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(CacheDir(), filepath.Base(rel.AssetName))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rel.AssetURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "testnet-gateway-updater")
	dl := &http.Client{Timeout: 15 * time.Minute}
	resp, err := dl.Do(req)
	if err != nil {
		return "", fmt.Errorf(i18n.T("could not download the package: %w"), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", errors.New(i18n.T("could not download the package: HTTP %d", resp.StatusCode))
	}
	total := resp.ContentLength
	if total <= 0 {
		total = rel.Size
	}
	tmp := path + ".part"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	var done int64
	buf := make([]byte, 64<<10)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				f.Close()
				return "", werr
			}
			h.Write(buf[:n])
			done += int64(n)
			if progress != nil {
				progress(done, total)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			return "", fmt.Errorf(i18n.T("download interrupted: %w"), rerr)
		}
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	if rel.SHA256 != "" && !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), rel.SHA256) {
		os.Remove(tmp)
		return "", errors.New(i18n.T("checksum of the downloaded package does not match, installation stopped"))
	}
	return path, os.Rename(tmp, path)
}

// PackageInfo returns the package name and version stored in a .deb file.
func PackageInfo(path string) (name, version string, err error) {
	out, err := exec.Command("dpkg-deb", "-f", path, "Package", "Version").Output()
	if err != nil {
		return "", "", errors.New(i18n.T("this is not a .deb package or the file is damaged"))
	}
	for _, line := range strings.Split(string(out), "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch strings.TrimSpace(k) {
		case "Package":
			name = strings.TrimSpace(v)
		case "Version":
			version = strings.TrimSpace(v)
		}
	}
	return name, version, nil
}

// Install installs a .deb package through pkexec (the system password dialog).
func Install(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if name, _, err := PackageInfo(abs); err != nil {
		return err
	} else if name != "testnet-gateway" {
		return errors.New(i18n.T("the file contains package %q, not testnet-gateway", name))
	}
	cmd := exec.Command("pkexec", "/usr/bin/apt-get", "install", "-y", "--allow-downgrades", abs)
	out, err := cmd.CombinedOutput()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && (exitErr.ExitCode() == 126 || exitErr.ExitCode() == 127) {
			return ErrCancelled
		}
		msg := strings.TrimSpace(string(out))
		if len(msg) > 600 {
			msg = "…" + msg[len(msg)-600:]
		}
		return errors.New(i18n.T("apt-get failed: %v\n%s", err, msg))
	}
	return nil
}

// InstalledFromPackage reports whether the running binary is the one installed by the .deb package.
func InstalledFromPackage() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return exe == InstalledBinary
}
