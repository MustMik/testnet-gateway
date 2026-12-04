package ui

import (
	"testnet-gateway/internal/i18n"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"testnet-gateway/internal/chains"
	"testnet-gateway/internal/config"
	"testnet-gateway/internal/gateway"
)

// detailPanel shows the settings, status and request log of the selected chain.
type detailPanel struct {
	u       *UI
	root    fyne.CanvasObject
	current string

	title     *widget.Label
	stateDot  *fyne.Container
	stateText *widget.Label

	enabled   *widget.Check
	port      *widget.Entry
	variant   *widget.Select
	apiKey    *widget.Entry
	keyItem   *widget.FormItem
	upstreams *widget.Entry
	rps       *widget.Entry
	note      *widget.Label
	form      *widget.Form

	height   *widget.Label
	updated  *widget.Label
	counters *widget.Label
	lastUp   *widget.Label
	errText  *widget.Label

	hints *fyne.Container

	logs     []gateway.LogEntry
	logList  *widget.List
	logTab   *container.TabItem
	tabs     *container.AppTabs
	variants []chains.Variant
}

func newDetailPanel(u *UI) *detailPanel {
	d := &detailPanel{u: u}
	d.title = widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	d.title.SizeName = theme.SizeNameSubHeadingText
	d.stateDot = dot(colorDisabled, 12)
	d.stateText = widget.NewLabel("")

	d.enabled = widget.NewCheck(i18n.T("Enabled"), nil)
	d.port = widget.NewEntry()
	d.variant = widget.NewSelect(nil, func(string) { d.onVariantChanged() })
	d.apiKey = widget.NewPasswordEntry()
	d.apiKey.SetPlaceHolder(i18n.T("not set"))
	d.upstreams = widget.NewMultiLineEntry()
	d.upstreams.SetMinRowsVisible(3)
	d.rps = widget.NewEntry()
	d.note = widget.NewLabel("")
	d.note.Wrapping = fyne.TextWrapWord
	d.note.Importance = widget.WarningImportance

	d.keyItem = widget.NewFormItem(i18n.T("API key"), d.apiKey)
	d.form = widget.NewForm(
		widget.NewFormItem("", d.enabled),
		widget.NewFormItem(i18n.T("Port"), d.port),
		widget.NewFormItem(i18n.T("Network"), d.variant),
		d.keyItem,
		widget.NewFormItem(i18n.T("Upstreams"), d.upstreams),
		widget.NewFormItem(i18n.T("Requests/s"), d.rps),
	)
	apply := widget.NewButtonWithIcon(i18n.T("Apply"), theme.ConfirmIcon(), d.apply)
	apply.Importance = widget.HighImportance
	reset := widget.NewButtonWithIcon(i18n.T("Default upstreams"), theme.ContentUndoIcon(), func() {
		d.upstreams.SetText("")
		d.rps.SetText("")
	})
	check := widget.NewButtonWithIcon(i18n.T("Check now"), theme.ViewRefreshIcon(), func() {
		if d.current != "" {
			u.m.Refresh(d.current)
		}
	})

	d.height = widget.NewLabel("—")
	d.updated = widget.NewLabel("—")
	d.counters = widget.NewLabel("—")
	d.lastUp = widget.NewLabel("—")
	d.errText = widget.NewLabel("")
	d.errText.Wrapping = fyne.TextWrapWord
	d.errText.Importance = widget.DangerImportance
	statusForm := widget.NewForm(
		widget.NewFormItem(i18n.T("Height"), d.height),
		widget.NewFormItem(i18n.T("Updated"), d.updated),
		widget.NewFormItem(i18n.T("Requests"), d.counters),
		widget.NewFormItem(i18n.T("Upstream"), d.lastUp),
	)

	d.hints = container.NewVBox()

	d.logList = widget.NewList(
		func() int { return len(d.logs) },
		func() fyne.CanvasObject {
			l := widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Monospace: true})
			l.Truncation = fyne.TextTruncateEllipsis
			return l
		},
		func(id widget.ListItemID, obj fyne.CanvasObject) {
			if id >= len(d.logs) {
				return
			}
			e := d.logs[id]
			line := fmt.Sprintf("%s  %-3d %6dms  %-28s %s", e.At.Format("15:04:05"), e.Status,
				e.Duration.Milliseconds(), truncate(e.Method, 28), hostOf(e.Upstream))
			if e.Err != "" {
				line += "  ⚠ " + e.Err
			}
			obj.(*widget.Label).SetText(line)
		},
	)

	header := container.NewBorder(nil, nil, nil, container.NewHBox(d.stateDot, d.stateText), d.title)
	settings := section(i18n.T("Chain settings"), container.NewVBox(d.form, d.note, container.NewHBox(apply, reset)))
	status := section(i18n.T("Status"), container.NewVBox(statusForm, d.errText, container.NewHBox(check)))
	hints := section(i18n.T("Connection"), d.hints)
	overview := container.NewVScroll(container.NewGridWithColumns(2, settings, container.NewVBox(status, hints)))
	d.logTab = container.NewTabItemWithIcon(i18n.T("Request log"), theme.ListIcon(), container.NewPadded(d.logList))
	d.tabs = container.NewAppTabs(
		container.NewTabItemWithIcon(i18n.T("Overview"), theme.InfoIcon(), overview),
		d.logTab,
	)
	d.root = container.NewPadded(container.NewBorder(header, nil, nil, nil, d.tabs))
	return d
}

// load fills the settings form for a newly selected chain.
func (d *detailPanel) load(st gateway.Status) {
	d.current = st.Chain.ID
	d.title.SetText(fmt.Sprintf("%s (%s)", i18n.S(st.Chain.Name), st.Chain.Ticker))
	d.enabled.SetChecked(st.Config.Enabled)
	d.port.SetText(strconv.Itoa(st.Config.Port))
	d.variants = st.Chain.Variants
	titles := make([]string, len(d.variants))
	for i, v := range d.variants {
		titles[i] = i18n.S(v.Title)
		if v.ID == st.Chain.DefaultVariant {
			titles[i] += i18n.T(" — default")
		}
	}
	d.variant.Options = titles
	for i, v := range d.variants {
		if v.ID == st.Variant.ID {
			d.variant.SetSelectedIndex(i)
		}
	}
	d.variant.Refresh()
	d.apiKey.SetText(st.Config.APIKey)
	d.upstreams.SetText(strings.Join(st.Config.Upstreams, "\n"))
	if st.Config.RPS > 0 {
		d.rps.SetText(strconv.FormatFloat(st.Config.RPS, 'f', -1, 64))
	} else {
		d.rps.SetText("")
	}
	d.onVariantChanged()
	d.loadHints(st)
	d.update(st)
}

func (d *detailPanel) loadHints(st gateway.Status) {
	d.hints.Objects = nil
	addrs := st.Addresses
	if len(addrs) == 0 {
		addrs = []gateway.Address{{URL: st.URL, Note: gateway.NoteLocal}}
	}
	docker := false
	for _, a := range addrs {
		note := i18n.T("Node address")
		if a.Note != "" {
			note += " " + i18n.S(a.Note)
		}
		if a.Note == gateway.NoteDocker {
			docker = true
		}
		noteLbl := widget.NewLabel(note + ":")
		urlLbl := widget.NewLabelWithStyle(a.URL, fyne.TextAlignLeading, fyne.TextStyle{Monospace: true, Bold: true})
		url := a.URL
		cp := widget.NewButtonWithIcon("", theme.ContentCopyIcon(), func() {
			d.u.app.Clipboard().SetContent(url)
		})
		cp.Importance = widget.LowImportance
		d.hints.Add(container.NewBorder(nil, nil, nil, cp, container.New(layout.NewCustomPaddedVBoxLayout(-14), noteLbl, urlLbl)))
	}
	add := func(text string, low bool) {
		l := widget.NewLabel(text)
		l.Wrapping = fyne.TextWrapWord
		if low {
			l.Importance = widget.LowImportance
		}
		d.hints.Add(l)
	}
	if st.Chain.ExtraHint != "" {
		add(i18n.S(st.Chain.ExtraHint), false)
	}
	if docker {
		add(i18n.T("Inside a container you can also use http://host.docker.internal:%d if docker-compose has extra_hosts: host.docker.internal:host-gateway.", st.Config.Port), true)
	}
	add(i18n.T("The gateway does not check the RPC login and password — any will do."), true)
	d.hints.Refresh()
}

func (d *detailPanel) selectedVariant() chains.Variant {
	i := d.variant.SelectedIndex()
	if i < 0 || i >= len(d.variants) {
		return chains.Variant{}
	}
	return d.variants[i]
}

func (d *detailPanel) onVariantChanged() {
	v := d.selectedVariant()
	if v.KeyHeader != "" {
		d.keyItem.HintText = i18n.T("sent in the %s header", v.KeyHeader)
		d.apiKey.Enable()
	} else {
		d.keyItem.HintText = i18n.T("this upstream does not use a key")
		d.apiKey.Disable()
	}
	d.upstreams.SetPlaceHolder(strings.Join(v.Upstreams, "\n"))
	d.rps.SetPlaceHolder(i18n.T("%s per upstream", strconv.FormatFloat(v.RPS, 'f', -1, 64)))
	notes := []string{}
	if v.Note != "" {
		notes = append(notes, i18n.S(v.Note))
	}
	if v.Backend == chains.BackendEsplora {
		notes = append(notes, i18n.T("The gateway translates Bitcoin Core RPC into a REST indexer (Esplora)."))
	}
	d.note.SetText(strings.Join(notes, "\n"))
	if len(notes) == 0 {
		d.note.Hide()
	} else {
		d.note.Show()
	}
	d.form.Refresh()
}

// update refreshes the live status (does not touch the settings form being edited).
func (d *detailPanel) update(st gateway.Status) {
	if st.Chain.ID != d.current {
		return
	}
	c, state := stateOf(st)
	setDot(d.stateDot, c)
	d.stateText.SetText(state)
	if st.HeightAt.IsZero() {
		d.height.SetText("—")
	} else {
		d.height.SetText(formatHeight(st.Height))
	}
	d.updated.SetText(ago(st.HeightAt))
	d.counters.SetText(i18n.T("%d total, %d with errors", st.Requests, st.Errors))
	up := st.LastUpstream
	if up == "" && len(st.Upstreams) > 0 {
		up = st.Upstreams[0]
	}
	d.lastUp.SetText(hostOf(up))
	msg := st.StartErr
	if msg == "" {
		msg = st.HeightErr
	}
	if st.Variant.NeedsKey && st.Config.APIKey == "" && st.Config.Enabled {
		if msg != "" {
			msg += "\n"
		}
		msg += i18n.T("No key set: without it the provider limit is very low.")
	}
	d.errText.SetText(msg)
	if msg == "" {
		d.errText.Hide()
	} else {
		d.errText.Show()
	}
	d.logs = d.u.m.Logs(st.Chain.ID)
	d.logList.Refresh()
	if title := i18n.T("Request log (%d)", len(d.logs)); d.logTab.Text != title {
		d.logTab.Text = title
		d.tabs.Refresh()
	}
}

func (d *detailPanel) apply() {
	id := d.current
	if id == "" {
		return
	}
	port, err := strconv.Atoi(strings.TrimSpace(d.port.Text))
	if err != nil {
		dialog.ShowError(errors.New(i18n.T("port must be a number")), d.u.main)
		return
	}
	var rps float64
	if s := strings.TrimSpace(d.rps.Text); s != "" {
		if rps, err = strconv.ParseFloat(strings.ReplaceAll(s, ",", "."), 64); err != nil || rps <= 0 {
			dialog.ShowError(errors.New(i18n.T("requests/s must be a positive number")), d.u.main)
			return
		}
	}
	var ups []string
	for _, line := range strings.Split(d.upstreams.Text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			ups = append(ups, line)
		}
	}
	cc := config.ChainConfig{
		Enabled:   d.enabled.Checked,
		Port:      port,
		Variant:   d.selectedVariant().ID,
		APIKey:    strings.TrimSpace(d.apiKey.Text),
		Upstreams: ups,
		RPS:       rps,
	}
	go func() {
		err := d.u.m.Apply(id, cc)
		fyne.Do(func() {
			if err != nil {
				dialog.ShowError(err, d.u.main)
				return
			}
			d.u.refresh()
			if st, ok := d.u.m.Get(id); ok {
				d.load(st)
			}
		})
	}()
}
