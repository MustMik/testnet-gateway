package ui

import (
	"testnet-gateway/internal/i18n"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"testnet-gateway/internal/config"
	"testnet-gateway/internal/version"
)

var (
	listenModes = []struct{ id, title, desc string }{
		{config.ListenLocal, "This computer only",
			"Ports listen on 127.0.0.1 — only programs on this computer can connect (not from Docker)."},
		{config.ListenDocker, "This computer and Docker containers",
			"Plus the docker bridge addresses (docker0, br-*). Containers reach the gateway via host.docker.internal or the bridge IP, the local network does not."},
		{config.ListenAll, "All network interfaces",
			"0.0.0.0 — the ports are open to everyone on your network. Note: their requests will also spend your API keys."},
		{"custom", "Custom addresses", "List addresses separated by commas, for example: 127.0.0.1, 192.168.1.10"},
	}
	themeTitles = []struct{ id, title string }{
		{config.ThemeSystem, "Same as the system"},
		{config.ThemeLight, "Light"},
		{config.ThemeDark, "Dark"},
	}
	pollOptions = []struct {
		seconds int
		title   string
	}{
		{15, "every 15 seconds"}, {30, "every 30 seconds"}, {60, "every minute"},
		{120, "every 2 minutes"}, {300, "every 5 minutes"},
	}
)

type settingsPanel struct {
	u    *UI
	root fyne.CanvasObject

	listen      *widget.RadioGroup
	listenDesc  *widget.Label
	custom      *widget.Entry
	binds       *widget.Label
	startHidden *widget.Check
	autostart   *widget.Check
	themeSel    *widget.Select
	langSel     *widget.Select
	updates     *updatesSection
	notify      *widget.Check
	poll        *widget.Select
	loading     bool
}

func newSettingsPanel(u *UI) *settingsPanel {
	p := &settingsPanel{u: u}

	// --- network access ---
	titles := make([]string, len(listenModes))
	for i, m := range listenModes {
		titles[i] = i18n.S(m.title)
	}
	p.listenDesc = widget.NewLabel("")
	p.listenDesc.Wrapping = fyne.TextWrapWord
	p.listenDesc.Importance = widget.LowImportance
	p.custom = widget.NewEntry()
	p.custom.SetPlaceHolder("127.0.0.1, 192.168.1.10")
	p.listen = widget.NewRadioGroup(titles, func(string) { p.onListenChanged() })
	p.binds = widget.NewLabel("")
	p.binds.Wrapping = fyne.TextWrapWord
	applyNet := widget.NewButtonWithIcon(i18n.T("Apply and restart ports"), theme.ConfirmIcon(), p.applyListen)
	applyNet.Importance = widget.HighImportance
	network := section(i18n.T("Network access"), container.NewVBox(
		p.listen, p.custom, p.listenDesc, widget.NewSeparator(), p.binds, container.NewHBox(applyNet)))

	// --- start ---
	p.startHidden = widget.NewCheck(i18n.T("Start in the tray, without the window"), func(v bool) {
		if p.loading {
			return
		}
		p.save(func(g *config.General) { g.StartHidden = v })
	})
	p.autostart = widget.NewCheck(i18n.T("Start on login"), func(v bool) {
		if p.loading {
			return
		}
		if err := setAutostart(v); err != nil {
			dialog.ShowError(err, u.main)
		}
	})
	start := section(i18n.T("Startup"), container.NewVBox(p.startHidden, p.autostart))

	// --- appearance ---
	langNames := make([]string, len(i18n.Languages))
	for i, l := range i18n.Languages {
		langNames[i] = l.Name
	}
	p.langSel = widget.NewSelect(langNames, func(name string) {
		if p.loading {
			return
		}
		for _, l := range i18n.Languages {
			if l.Name == name && l.Code != i18n.Current() {
				code := l.Code
				p.save(func(g *config.General) { g.Language = code })
				confirm(i18n.T("Change language"),
					i18n.T("The language changes after a restart (takes a second, the ports come back right away). Restart now?"),
					i18n.T("Restart"), func(ok bool) {
						if ok && u.opts.Restart != nil {
							u.opts.Restart(false)
						}
					}, u.main)
			}
		}
	})

	themeNames := make([]string, len(themeTitles))
	for i, t := range themeTitles {
		themeNames[i] = i18n.S(t.title)
	}
	p.themeSel = widget.NewSelect(themeNames, func(title string) {
		if p.loading {
			return
		}
		for _, t := range themeTitles {
			if i18n.S(t.title) == title {
				id := t.id
				p.save(func(g *config.General) { g.Theme = id })
				u.app.Settings().SetTheme(themeFor(id))
			}
		}
	})
	appearance := section(i18n.T("Appearance"), widget.NewForm(
		widget.NewFormItem(i18n.T("Language"), p.langSel),
		widget.NewFormItem(i18n.T("Theme"), p.themeSel)))

	// --- monitoring ---
	p.notify = widget.NewCheck(i18n.T("Notify when a chain goes down or comes back"), func(v bool) {
		if p.loading {
			return
		}
		p.save(func(g *config.General) { g.MuteNotifications = !v })
	})
	pollNames := make([]string, len(pollOptions))
	for i, o := range pollOptions {
		pollNames[i] = i18n.S(o.title)
	}
	p.poll = widget.NewSelect(pollNames, func(title string) {
		if p.loading {
			return
		}
		for _, o := range pollOptions {
			if i18n.S(o.title) == title {
				sec := o.seconds
				p.save(func(g *config.General) { g.PollSeconds = sec })
				u.m.KickPolls()
			}
		}
	})
	pollHint := widget.NewLabel(i18n.T("Providers without a key are checked at most every 5 minutes to save their limit."))
	pollHint.Wrapping = fyne.TextWrapWord
	pollHint.Importance = widget.LowImportance
	monitoring := section(i18n.T("Monitoring"), container.NewVBox(
		p.notify, widget.NewForm(widget.NewFormItem(i18n.T("Check chains"), p.poll)), pollHint))

	// --- chains ---
	bulk := func(label string, icon fyne.Resource, run func() error) *widget.Button {
		return widget.NewButtonWithIcon(label, icon, func() {
			go func() {
				err := run()
				fyne.Do(func() {
					if err != nil {
						dialog.ShowError(err, u.main)
					}
					u.reloadAll()
				})
			}()
		})
	}
	enableAll := bulk(i18n.T("Enable all"), theme.MediaPlayIcon(), func() error { return u.m.SetAllEnabled(true) })
	disableAll := bulk(i18n.T("Disable all"), theme.MediaPauseIcon(), func() error { return u.m.SetAllEnabled(false) })
	clearStats := widget.NewButtonWithIcon(i18n.T("Clear logs and counters"), theme.DeleteIcon(), func() {
		u.m.ClearStats()
		u.reloadAll()
	})
	resetChains := widget.NewButtonWithIcon(i18n.T("Reset chain settings"), theme.ContentUndoIcon(), func() {
		confirm(i18n.T("Reset chain settings?"),
			i18n.T("Ports, networks, upstreams and API keys will return to their defaults."), i18n.T("Reset"),
			func(ok bool) {
				if !ok {
					return
				}
				go func() {
					err := u.m.ResetChains()
					fyne.Do(func() {
						if err != nil {
							dialog.ShowError(err, u.main)
						}
						u.reloadAll()
					})
				}()
			}, u.main)
	})
	resetChains.Importance = widget.DangerImportance
	chainsBox := section(i18n.T("Chains"), container.NewVBox(
		container.NewGridWithColumns(2, enableAll, disableAll),
		container.NewGridWithColumns(2, clearStats, resetChains)))

	// --- files ---
	cfgPath := u.m.Config().Path()
	fileRow := func(title, path string, open func()) fyne.CanvasObject {
		lbl := widget.NewLabelWithStyle(path, fyne.TextAlignLeading, fyne.TextStyle{Monospace: true})
		lbl.Truncation = fyne.TextTruncateEllipsis
		btn := widget.NewButtonWithIcon(i18n.T("Open"), theme.FolderOpenIcon(), open)
		return container.NewBorder(nil, nil, widget.NewLabel(title), btn, lbl)
	}
	files := container.NewVBox(fileRow(i18n.T("Config"), cfgPath, func() { openPath(filepath.Dir(cfgPath)) }))
	if u.opts.LogPath != "" {
		logPath := u.opts.LogPath
		files.Add(fileRow(i18n.T("Log"), logPath, func() { openPath(logPath) }))
	}
	filesBox := section(i18n.T("Files"), files)

	// --- about ---
	name := widget.NewLabelWithStyle(version.Name, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	name.SizeName = theme.SizeNameSubHeadingText
	ver := widget.NewLabel(i18n.T("Version %s", version.Version))
	ver.Importance = widget.LowImportance
	desc := widget.NewLabel(i18n.T("Testnet nodes for sixteen blockchains on localhost — no syncing, no gigabytes on disk. MIT license."))
	desc.Wrapping = fyne.TextWrapWord
	icon := widget.NewIcon(Icon)
	about := section(i18n.T("About"), container.NewBorder(nil, nil,
		container.NewGridWrap(fyne.NewSquareSize(64), icon), nil,
		container.NewVBox(container.New(layout.NewCustomPaddedVBoxLayout(-10), name, ver), desc)))

	p.updates = newUpdatesSection(u)
	left := container.NewVBox(network, monitoring, p.updates.box)
	right := container.NewVBox(start, appearance, chainsBox, filesBox, about)
	p.root = container.NewVScroll(container.NewPadded(container.NewGridWithColumns(2, left, right)))
	p.reload()
	return p
}

// reload fills the controls from the saved configuration.
func (p *settingsPanel) reload() {
	p.loading = true
	defer func() { p.loading = false }()
	g := p.u.m.Config().General()

	mode := "custom"
	for _, m := range listenModes {
		if m.id == g.Listen {
			mode = m.id
		}
	}
	for _, m := range listenModes {
		if m.id == mode {
			p.listen.SetSelected(i18n.S(m.title))
		}
	}
	if mode == "custom" {
		p.custom.SetText(g.Listen)
	}
	p.onListenChanged()
	p.showBinds()

	p.startHidden.SetChecked(g.StartHidden)
	p.autostart.SetChecked(autostartEnabled())
	for _, t := range themeTitles {
		if t.id == g.Theme {
			p.themeSel.SetSelected(i18n.S(t.title))
		}
	}
	for _, l := range i18n.Languages {
		if l.Code == i18n.Normalize(g.Language) {
			p.langSel.SetSelected(l.Name)
		}
	}
	p.notify.SetChecked(!g.MuteNotifications)
	chosen := pollOptions[len(pollOptions)-1].title
	for _, o := range pollOptions {
		if o.seconds >= g.PollSeconds {
			chosen = i18n.S(o.title)
			break
		}
	}
	p.poll.SetSelected(chosen)
	p.updates.reload()
}

func (p *settingsPanel) showUpdateState() {
	if p.updates != nil {
		p.updates.showUpdateState()
	}
}

func (p *settingsPanel) selectedMode() string {
	for _, m := range listenModes {
		if i18n.S(m.title) == p.listen.Selected {
			return m.id
		}
	}
	return config.ListenDocker
}

func (p *settingsPanel) onListenChanged() {
	mode := p.selectedMode()
	for _, m := range listenModes {
		if m.id == mode {
			p.listenDesc.SetText(i18n.S(m.desc))
		}
	}
	if mode == config.ListenAll {
		p.listenDesc.Importance = widget.WarningImportance
	} else {
		p.listenDesc.Importance = widget.LowImportance
	}
	p.listenDesc.Refresh()
	if mode == "custom" {
		p.custom.Show()
	} else {
		p.custom.Hide()
	}
}

func (p *settingsPanel) showBinds() {
	p.binds.SetText(i18n.T("Ports are open on: %s", strings.Join(p.u.m.Binds(), ", ")))
}

func (p *settingsPanel) applyListen() {
	mode := p.selectedMode()
	if mode == "custom" {
		var addrs []string
		for _, a := range strings.Split(p.custom.Text, ",") {
			if a = strings.TrimSpace(a); a != "" {
				addrs = append(addrs, a)
			}
		}
		if len(addrs) == 0 {
			dialog.ShowError(errors.New(i18n.T("enter at least one address")), p.u.main)
			return
		}
		mode = strings.Join(addrs, ", ")
	}
	if err := p.u.m.Config().UpdateGeneral(func(g *config.General) { g.Listen = mode }); err != nil {
		dialog.ShowError(err, p.u.main)
		return
	}
	p.binds.SetText(i18n.T("Restarting ports…"))
	go func() {
		start := time.Now()
		p.u.m.RestartAll()
		fyne.Do(func() {
			p.showBinds()
			p.u.reloadAll()
			var failed []string
			for _, st := range p.u.statuses {
				if st.StartErr != "" {
					failed = append(failed, st.Chain.Ticker+": "+st.StartErr)
				}
			}
			if len(failed) > 0 {
				dialog.ShowError(errors.New(i18n.T("not all ports opened:\n%s", strings.Join(failed, "\n"))), p.u.main)
			} else {
				p.u.app.SendNotification(fyne.NewNotification(version.Name,
					i18n.T("Ports restarted in %.1f s: %s", time.Since(start).Seconds(), strings.Join(p.u.m.Binds(), ", "))))
			}
		})
	}()
}

func (p *settingsPanel) save(fn func(g *config.General)) {
	if err := p.u.m.Config().UpdateGeneral(fn); err != nil {
		dialog.ShowError(err, p.u.main)
	}
}
