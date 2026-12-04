package ui

import (
	"testnet-gateway/internal/i18n"
	"context"
	"os/exec"
	"strings"
	"errors"
	"os"
	"path/filepath"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"testnet-gateway/internal/config"
	"testnet-gateway/internal/update"
	"testnet-gateway/internal/version"
)

const (
	autoCheckInterval = 24 * time.Hour
	prefLastDebDir    = "lastDebDir"
)

// updateRepo returns the repository to check: the user setting or the built-in default.
func (u *UI) updateRepo() string {
	if r := u.m.Config().General().UpdateRepo; r != "" {
		return r
	}
	return version.Repo
}

// autoUpdateLoop checks for a new release shortly after start and then once a day.
func (u *UI) autoUpdateLoop() {
	time.Sleep(20 * time.Second)
	for {
		g := u.m.Config().General()
		if repo := u.updateRepo(); repo != "" && !g.NoAutoUpdateCheck {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			rel, err := update.Latest(ctx, repo)
			cancel()
			if err == nil && update.Newer(rel.Version, version.Version) {
				fyne.Do(func() {
					first := u.available == nil || u.available.Version != rel.Version
					u.setAvailable(rel)
					if first {
						u.app.SendNotification(fyne.NewNotification(version.Name,
							i18n.T("Version %s is available. Update from the tray menu or in Settings.", rel.Version)))
					}
				})
			}
		}
		time.Sleep(autoCheckInterval)
	}
}

// setAvailable remembers a newer release and shows it in the tray menu and settings.
func (u *UI) setAvailable(rel *update.Release) {
	u.available = rel
	if u.settings != nil {
		u.settings.showUpdateState()
	}
	desk, ok := u.app.(interface{ SetSystemTrayMenu(*fyne.Menu) })
	if !ok || u.trayMenu == nil {
		return
	}
	label := i18n.T("Update to %s", rel.Version)
	if u.trayUpdate == nil {
		u.trayUpdate = fyne.NewMenuItem(label, func() { u.offerUpdate(u.available) })
		u.trayMenu.Items = append([]*fyne.MenuItem{u.trayUpdate, fyne.NewMenuItemSeparator()}, u.trayMenu.Items...)
	} else {
		u.trayUpdate.Label = label
	}
	desk.SetSystemTrayMenu(u.trayMenu)
}

// checkForUpdates is the manual "check for updates" action.
func (u *UI) checkForUpdates() {
	repo := u.updateRepo()
	if repo == "" {
		dialog.ShowInformation(i18n.T("Repository not set"),
			i18n.T("Enter the app's GitHub repository (owner/name) in the Updates section.\nUntil then, update with \"Install from file…\"."), u.main)
		return
	}
	wait := dialog.NewCustomWithoutButtons(i18n.T("Checking for updates"),
		container.NewVBox(widget.NewLabel(i18n.T("Asking GitHub for the latest release of %s…", repo)), widget.NewProgressBarInfinite()), u.main)
	wait.Show()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		rel, err := update.Latest(ctx, repo)
		fyne.Do(func() {
			wait.Hide()
			if err != nil {
				dialog.ShowError(err, u.main)
				return
			}
			if !update.Newer(rel.Version, version.Version) {
				dialog.ShowInformation(i18n.T("No updates"),
					i18n.T("You have the latest version: %s.", version.Version), u.main)
				return
			}
			u.setAvailable(rel)
			u.offerUpdate(rel)
		})
	}()
}

// offerUpdate shows what is new and asks to install.
func (u *UI) offerUpdate(rel *update.Release) {
	if rel == nil {
		return
	}
	u.showMain()
	notes := rel.Notes
	if notes == "" {
		notes = i18n.T("No release notes.")
	}
	if len([]rune(notes)) > 1200 {
		notes = string([]rune(notes)[:1200]) + "…"
	}
	text := widget.NewLabel(notes)
	text.Wrapping = fyne.TextWrapWord
	scroll := container.NewVScroll(text)
	scroll.SetMinSize(fyne.NewSize(460, 180))
	head := widget.NewLabelWithStyle(i18n.T("Installed %s → available %s", version.Version, rel.Version),
		fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	content := container.NewBorder(head, nil, nil, nil, scroll)
	dialog.ShowCustomConfirm(i18n.T("Update available"), i18n.T("Update"), i18n.T("Later"), content, func(ok bool) {
		if ok {
			u.downloadAndInstall(rel)
		}
	}, u.main)
}

func (u *UI) downloadAndInstall(rel *update.Release) {
	bar := widget.NewProgressBar()
	status := widget.NewLabel(i18n.T("Downloading %s…", rel.AssetName))
	dlg := dialog.NewCustomWithoutButtons(i18n.T("Updating to %s", rel.Version), container.NewVBox(status, bar), u.main)
	dlg.Show()
	go func() {
		var last time.Time
		path, err := update.Download(context.Background(), rel, func(done, total int64) {
			if total <= 0 || time.Since(last) < 100*time.Millisecond {
				return
			}
			last = time.Now()
			v := float64(done) / float64(total)
			fyne.Do(func() { bar.SetValue(v) })
		})
		fyne.Do(func() {
			dlg.Hide()
			if err != nil {
				dialog.ShowError(err, u.main)
				return
			}
			u.installDeb(path, rel.Version)
		})
	}()
}

// installFromFile installs a locally built .deb package.
func (u *UI) installFromFile() {
	fd := dialog.NewFileOpen(func(r fyne.URIReadCloser, err error) {
		if err != nil {
			dialog.ShowError(err, u.main)
			return
		}
		if r == nil {
			return
		}
		path := r.URI().Path()
		r.Close()
		u.app.Preferences().SetString(prefLastDebDir, filepath.Dir(path))
		_, ver, err := update.PackageInfo(path)
		if err != nil {
			dialog.ShowError(err, u.main)
			return
		}
		msg := i18n.T("Install version %s from %s?\n\nRunning version: %s.", ver, filepath.Base(path), version.Version)
		if !update.Newer(ver, version.Version) {
			msg += i18n.T("\nThe file is not newer than the installed version.")
		}
		confirm(i18n.T("Install from file"), msg, i18n.T("Install"), func(ok bool) {
			if ok {
				u.installDeb(path, ver)
			}
		}, u.main)
	}, u.main)
	fd.SetFilter(storage.NewExtensionFileFilter([]string{".deb"}))
	for _, dir := range []string{
		u.app.Preferences().String(prefLastDebDir),
		filepath.Join(os.Getenv("HOME"), "Downloads"),
		xdgDownloadDir(),
		os.Getenv("HOME"),
	} {
		if dir == "" {
			continue
		}
		if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
			if l, err := storage.ListerForURI(storage.NewFileURI(dir)); err == nil {
				fd.SetLocation(l)
				break
			}
		}
	}
	fd.Resize(fyne.NewSize(820, 560))
	fd.Show()
}

// installDeb runs the package installation (system password dialog) and offers a restart.
func (u *UI) installDeb(path, ver string) {
	dlg := dialog.NewCustomWithoutButtons(i18n.T("Installing %s", ver), container.NewVBox(
		widget.NewLabel(i18n.T("Enter your password in the system dialog — apt needs it to install the package.")),
		widget.NewProgressBarInfinite()), u.main)
	dlg.Show()
	go func() {
		err := update.Install(path)
		fyne.Do(func() {
			dlg.Hide()
			if errors.Is(err, update.ErrCancelled) {
				return
			}
			if err != nil {
				dialog.ShowError(err, u.main)
				return
			}
			confirm(i18n.T("Done"), i18n.T("Version %s is installed. Restart the app now?", ver), i18n.T("Restart"),
				func(ok bool) {
					if ok && u.opts.Restart != nil {
						u.opts.Restart(true)
					}
				}, u.main)
		})
	}()
}

// xdgDownloadDir returns the user's Downloads folder (localized name included).
func xdgDownloadDir() string {
	out, err := exec.Command("xdg-user-dir", "DOWNLOAD").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// ---------- settings section ----------

type updatesSection struct {
	u      *UI
	box    fyne.CanvasObject
	repo   *widget.Entry
	auto   *widget.Check
	state  *widget.Label
	update *widget.Button
}

func newUpdatesSection(u *UI) *updatesSection {
	s := &updatesSection{u: u}
	installed := widget.NewLabel(i18n.T("Installed version %s", version.Version))
	if !update.InstalledFromPackage() {
		installed.SetText(installed.Text + i18n.T(" (not running from the .deb package)"))
	}
	s.state = widget.NewLabel("")
	s.state.Wrapping = fyne.TextWrapWord
	s.repo = widget.NewEntry()
	s.repo.SetPlaceHolder(placeholderRepo())
	s.repo.OnSubmitted = func(string) { s.saveRepo() }
	saveRepo := widget.NewButtonWithIcon("", theme.DocumentSaveIcon(), s.saveRepo)
	s.auto = widget.NewCheck(i18n.T("Check for updates daily"), func(v bool) {
		if err := u.m.Config().UpdateGeneral(func(g *config.General) { g.NoAutoUpdateCheck = !v }); err != nil {
			dialog.ShowError(err, u.main)
		}
	})
	check := widget.NewButtonWithIcon(i18n.T("Check for updates"), theme.ViewRefreshIcon(), func() {
		s.saveRepo()
		u.checkForUpdates()
	})
	fromFile := widget.NewButtonWithIcon(i18n.T("Install from file…"), theme.FileApplicationIcon(), u.installFromFile)
	s.update = widget.NewButtonWithIcon("", theme.DownloadIcon(), func() { u.offerUpdate(u.available) })
	s.update.Importance = widget.HighImportance
	s.update.Hide()

	form := widget.NewForm(widget.NewFormItem("GitHub", container.NewBorder(nil, nil, nil, saveRepo, s.repo)))
	s.box = section(i18n.T("Updates"), container.NewVBox(
		installed, s.update, form, s.auto,
		container.NewGridWithColumns(2, check, fromFile), s.state))
	s.reload()
	return s
}

func placeholderRepo() string {
	if version.Repo != "" {
		return version.Repo + i18n.T(" (default)")
	}
	return "owner/testnet-gateway"
}

func (s *updatesSection) reload() {
	g := s.u.m.Config().General()
	s.repo.SetText(g.UpdateRepo)
	s.auto.Checked = !g.NoAutoUpdateCheck // set directly: SetChecked would fire OnChanged and save
	s.auto.Refresh()
	s.showUpdateState()
}

func (s *updatesSection) saveRepo() {
	repo, err := update.NormalizeRepo(s.repo.Text)
	if err != nil {
		dialog.ShowError(err, s.u.main)
		return
	}
	s.repo.SetText(repo)
	if err := s.u.m.Config().UpdateGeneral(func(g *config.General) { g.UpdateRepo = repo }); err != nil {
		dialog.ShowError(err, s.u.main)
	}
}

func (s *updatesSection) showUpdateState() {
	if rel := s.u.available; rel != nil {
		s.update.SetText(i18n.T("Update to %s", rel.Version))
		s.update.Show()
		s.state.SetText("")
		return
	}
	s.update.Hide()
	if s.u.updateRepo() == "" {
		s.state.SetText(i18n.T("Until a repository is set, update with \"Install from file…\" — for example, with a package from dist/."))
	} else {
		s.state.SetText("")
	}
}
