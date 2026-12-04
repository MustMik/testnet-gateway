package ui

import (
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"fyne.io/fyne/v2"
)

//go:embed assets/icon.svg
var iconSVG []byte

// Icon is the application and tray icon.
var Icon = fyne.NewStaticResource("testnet-gateway.svg", iconSVG)

// IconSVG returns the icon source (used by the installer).
func IconSVG() []byte { return iconSVG }

func autostartPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = filepath.Join(os.Getenv("HOME"), ".config")
	}
	return filepath.Join(dir, "autostart", "testnet-gateway.desktop")
}

func autostartEnabled() bool {
	_, err := os.Stat(autostartPath())
	return err == nil
}

func setAutostart(on bool) error {
	path := autostartPath()
	if !on {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	content := fmt.Sprintf(`[Desktop Entry]
Type=Application
Name=Testnet Gateway
Comment=Local testnet node gateway
Exec="%s" --hidden
Icon=testnet-gateway
Terminal=false
X-GNOME-Autostart-enabled=true
`, exe)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o644)
}

func openPath(path string) {
	_ = exec.Command("xdg-open", path).Start()
}
