// Package ui is the desktop interface: main window, mini panel and tray icon.
package ui

import (
	"testnet-gateway/internal/i18n"
	"fmt"
	"image/color"
	"log"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/driver"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/lang"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"testnet-gateway/internal/gateway"
	"testnet-gateway/internal/update"
	"testnet-gateway/internal/version"
)

const appID = "local.testnet-gateway"

var (
	colorOK       = color.NRGBA{R: 0x22, G: 0xc5, B: 0x5e, A: 0xff}
	colorWarn     = color.NRGBA{R: 0xf5, G: 0x9e, B: 0x0b, A: 0xff}
	colorError    = color.NRGBA{R: 0xef, G: 0x44, B: 0x44, A: 0xff}
	colorDisabled = color.NRGBA{R: 0x9c, G: 0xa3, B: 0xaf, A: 0xff}
)

// Options configure the GUI start.
type Options struct {
	StartHidden bool
	ShowRequest <-chan struct{}
	LogPath     string
	// Restart replaces the process; preferInstalled starts the packaged binary (after an update).
	Restart func(preferInstalled bool)
}

// UI holds every window and widget of the application.
type UI struct {
	app  fyne.App
	m    *gateway.Manager
	opts Options

	main fyne.Window
	mini fyne.Window

	x              *x11
	mainXID        atomic.Uint32
	miniXID        atomic.Uint32
	miniWasVisible bool
	trayNotified   bool

	statuses []gateway.Status
	selected int
	health   map[string]bool

	list     *widget.List
	detail   *detailPanel
	settings *settingsPanel

	miniRows    *fyne.Container
	miniSummary *widget.Label

	trayMenu   *fyne.Menu
	trayUpdate *fyne.MenuItem
	available  *update.Release

	dirty atomic.Bool
}

// Run starts the GUI and blocks until the application quits.
func Run(m *gateway.Manager, opts Options) {
	// Fyne picks its language at package init; adding (empty) translations makes it re-read
	// the locale, which main() has already set from the configured language.
	_ = lang.AddTranslationsForLocale([]byte("{}"), fyne.Locale(i18n.Current()))
	app.SetMetadata(fyne.AppMetadata{ID: appID, Name: version.Name, Version: version.Version, Icon: Icon, Release: true})
	a := app.NewWithID(appID)
	a.SetIcon(Icon)
	a.Settings().SetTheme(themeFor(m.Config().General().Theme))
	u := &UI{app: a, m: m, opts: opts, statuses: m.Snapshot(), health: map[string]bool{}}

	u.buildMain()
	u.buildMini()
	u.buildTray()
	a.Settings().AddListener(func(fyne.Settings) { fyne.Do(refreshThemedRects) })

	m.OnChange(func() { u.dirty.Store(true) })
	go u.refreshLoop()
	go func() {
		for range opts.ShowRequest {
			fyne.Do(u.showMain)
		}
	}()
	if x, err := newX11(); err == nil {
		u.x = x
		go u.x11Loop()
	} else {
		log.Printf("ui: X11 is not available, minimize-to-tray works only on close: %v", err)
	}

	go u.autoUpdateLoop()

	if !opts.StartHidden {
		u.main.Show()
	}
	a.Run()
}

// ---------- status helpers ----------

func stateOf(st gateway.Status) (color.Color, string) {
	switch {
	case !st.Config.Enabled:
		return colorDisabled, i18n.T("disabled")
	case st.StartErr != "":
		return colorError, i18n.T("start error")
	case st.HeightErr != "":
		return colorWarn, i18n.T("upstream unavailable")
	case st.HeightAt.IsZero():
		return colorWarn, i18n.T("checking…")
	}
	return colorOK, i18n.T("working")
}

func dot(c color.Color, size float32) *fyne.Container {
	circle := canvas.NewCircle(c)
	return container.NewCenter(container.NewGridWrap(fyne.NewSquareSize(size), circle))
}

func setDot(box *fyne.Container, c color.Color) {
	circle := box.Objects[0].(*fyne.Container).Objects[0].(*canvas.Circle)
	circle.FillColor = c
	circle.Refresh()
}

func formatHeight(h int64) string {
	s := strconv.FormatInt(h, 10)
	var out []byte
	for i, c := range []byte(s) {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, ' ')
		}
		out = append(out, c)
	}
	return string(out)
}

func ago(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	d := time.Since(t)
	switch {
	case d < 5*time.Second:
		return i18n.T("just now")
	case d < time.Minute:
		return i18n.T("%d s ago", int(d.Seconds()))
	case d < time.Hour:
		return i18n.T("%d min ago", int(d.Minutes()))
	}
	return t.Format("15:04:05")
}

func hostOf(u string) string {
	u = strings.TrimPrefix(strings.TrimPrefix(u, "https://"), "http://")
	if i := strings.IndexByte(u, '/'); i >= 0 {
		u = u[:i]
	}
	return u
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// confirm shows a yes/no dialog with Russian button labels.
func confirm(title, message, okLabel string, cb func(bool), parent fyne.Window) {
	text := widget.NewLabel(message)
	text.Wrapping = fyne.TextWrapWord
	d := dialog.NewCustomConfirm(title, okLabel, i18n.T("Cancel"), text, cb, parent)
	d.Resize(fyne.NewSize(460, 0))
	d.Show()
}

// section is a compact titled block on a card-like background.
func section(title string, content fyne.CanvasObject) fyne.CanvasObject {
	head := widget.NewLabelWithStyle(title, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	bg := newThemedRect(theme.ColorNameInputBackground)
	bg.CornerRadius = theme.Size(theme.SizeNameInputRadius)
	return container.NewPadded(container.NewStack(bg, container.NewPadded(container.NewBorder(head, nil, nil, nil, content))))
}

// ---------- main window ----------

func (u *UI) buildMain() {
	w := u.app.NewWindow(version.Name)
	w.SetIcon(Icon)
	w.Resize(fyne.NewSize(1100, 720))
	w.SetCloseIntercept(func() { u.hideMainToTray() })
	u.main = w

	u.list = widget.NewList(
		func() int { return len(u.statuses) },
		func() fyne.CanvasObject {
			title := widget.NewLabelWithStyle("Chain", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
			sub := widget.NewLabel("variant")
			sub.Importance = widget.LowImportance
			sub.Truncation = fyne.TextTruncateEllipsis
			return container.NewBorder(nil, nil, dot(colorDisabled, 12), nil,
				container.New(layout.NewCustomPaddedVBoxLayout(-12), title, sub))
		},
		func(id widget.ListItemID, obj fyne.CanvasObject) {
			if id >= len(u.statuses) {
				return
			}
			st := u.statuses[id]
			row := obj.(*fyne.Container)
			texts := row.Objects[0].(*fyne.Container)
			c, _ := stateOf(st)
			setDot(row.Objects[1].(*fyne.Container), c)
			texts.Objects[0].(*widget.Label).SetText(fmt.Sprintf("%s · %s", st.Chain.Ticker, i18n.S(st.Chain.Name)))
			sub := fmt.Sprintf(":%d · %s", st.Config.Port, i18n.S(st.Variant.Title))
			if st.Config.Enabled && !st.HeightAt.IsZero() {
				sub += " · #" + formatHeight(st.Height)
			}
			texts.Objects[1].(*widget.Label).SetText(sub)
		},
	)
	u.list.OnSelected = func(id widget.ListItemID) {
		u.selected = id
		u.detail.load(u.statuses[id])
	}

	u.detail = newDetailPanel(u)
	u.settings = newSettingsPanel(u)

	split := container.NewHSplit(u.list, u.detail.root)
	settingsTab := container.NewTabItemWithIcon(i18n.T("Settings"), theme.SettingsIcon(), u.settings.root)
	split.Offset = 0.3
	tabs := container.NewAppTabs(
		container.NewTabItemWithIcon(i18n.T("Chains"), theme.StorageIcon(), split),
		settingsTab,
	)
	tabs.OnSelected = func(t *container.TabItem) {
		if t == settingsTab {
			u.settings.reload()
		}
	}

	toTray := widget.NewButtonWithIcon(i18n.T("To tray"), theme.VisibilityOffIcon(), u.hideMainToTray)
	toTray.Importance = widget.LowImportance
	quit := widget.NewButtonWithIcon(i18n.T("Quit"), theme.LogoutIcon(), u.quit)
	quit.Importance = widget.LowImportance
	actions := container.NewHBox(layout.NewSpacer(), toTray, quit)

	// The action buttons sit on the empty right part of the tab bar.
	w.SetContent(container.NewStack(tabs, container.NewVBox(actions)))
	u.list.Select(0)
}

func (u *UI) showMain() {
	u.mini.Hide()
	u.main.Show()
	u.main.RequestFocus()
}

func (u *UI) hideMainToTray() {
	u.main.Hide()
	if !u.trayNotified {
		u.trayNotified = true
		u.app.SendNotification(fyne.NewNotification(version.Name,
			i18n.T("The app keeps running in the tray. Click the icon to open the mini panel.")))
	}
}

func (u *UI) quit() {
	u.m.StopAll()
	u.app.Quit()
}

// reloadAll re-reads every status and the form of the selected chain (after bulk changes).
func (u *UI) reloadAll() {
	u.refresh()
	if u.selected < len(u.statuses) {
		u.detail.load(u.statuses[u.selected])
	}
}

// ---------- tray ----------

func (u *UI) buildTray() {
	desk, ok := u.app.(desktop.App)
	if !ok {
		return
	}
	menu := fyne.NewMenu(version.Name,
		fyne.NewMenuItem(i18n.T("Mini panel"), func() { u.mini.Show() }),
		fyne.NewMenuItem(i18n.T("Open window"), u.showMain),
		fyne.NewMenuItemSeparator(),
	)
	quit := fyne.NewMenuItem(i18n.T("Quit"), u.quit)
	quit.IsQuit = true
	menu.Items = append(menu.Items, quit)
	u.trayMenu = menu
	desk.SetSystemTrayMenu(menu)
	desk.SetSystemTrayIcon(Icon)
	desk.SetSystemTrayWindow(u.mini)
}

// ---------- background loops ----------

func (u *UI) refreshLoop() {
	t := time.NewTicker(700 * time.Millisecond)
	defer t.Stop()
	n := 0
	for range t.C {
		n++
		// Re-render at least every ~5s so "N s ago" labels stay fresh.
		if u.dirty.Swap(false) || n%7 == 0 {
			fyne.Do(u.refresh)
		}
	}
}

func (u *UI) refresh() {
	u.statuses = u.m.Snapshot()
	u.list.Refresh()
	if u.selected < len(u.statuses) {
		u.detail.update(u.statuses[u.selected])
	}
	u.refreshMini()
	u.notifyTransitions()
}

// notifyTransitions sends a desktop notification when a chain goes down or comes back.
func (u *UI) notifyTransitions() {
	mute := u.m.Config().General().MuteNotifications
	for _, st := range u.statuses {
		id := st.Chain.ID
		if !st.Config.Enabled || (st.HeightAt.IsZero() && st.HeightErr == "" && st.StartErr == "") {
			delete(u.health, id)
			continue
		}
		ok := st.HeightErr == "" && st.StartErr == ""
		was, known := u.health[id]
		u.health[id] = ok
		if !known || was == ok || mute {
			continue
		}
		if ok {
			u.app.SendNotification(fyne.NewNotification(i18n.T("%s is working again", st.Chain.Ticker),
				i18n.T("%s · %s, height %s", i18n.S(st.Chain.Name), i18n.S(st.Variant.Title), formatHeight(st.Height))))
		} else {
			reason := st.HeightErr
			if reason == "" {
				reason = st.StartErr
			}
			u.app.SendNotification(fyne.NewNotification(i18n.T("%s is unavailable", st.Chain.Ticker), truncate(reason, 160)))
		}
	}
}

func windowXID(w fyne.Window) uint32 {
	var id uint32
	if nw, ok := w.(driver.NativeWindow); ok {
		nw.RunNative(func(ctx any) {
			if x, ok := ctx.(driver.X11WindowContext); ok {
				id = uint32(x.WindowHandle)
			}
		})
	}
	return id
}

// x11Loop hides the main window into the tray when it gets minimized and keeps
// the mini panel in the top right corner, next to the tray icons.
func (u *UI) x11Loop() {
	t := time.NewTicker(150 * time.Millisecond)
	defer t.Stop()
	for range t.C {
		if u.mainXID.Load() == 0 || u.miniXID.Load() == 0 {
			fyne.DoAndWait(func() {
				if u.mainXID.Load() == 0 {
					u.mainXID.Store(windowXID(u.main))
				}
				if u.miniXID.Load() == 0 {
					u.miniXID.Store(windowXID(u.mini))
				}
			})
		}
		if id := u.mainXID.Load(); id != 0 && u.x.minimized(id) {
			fyne.Do(u.hideMainToTray)
		}
		if id := u.miniXID.Load(); id != 0 {
			visible := u.x.viewable(id)
			if visible && !u.miniWasVisible {
				u.x.moveTopRight(id, 12, 40)
				fyne.Do(func() { u.mini.RequestFocus() })
			}
			u.miniWasVisible = visible
		}
	}
}
