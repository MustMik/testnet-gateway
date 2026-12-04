package ui

import (
	"testnet-gateway/internal/i18n"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"testnet-gateway/internal/version"
)

// buildMini creates the borderless mini panel shown from the tray icon.
func (u *UI) buildMini() {
	drv, ok := u.app.Driver().(desktop.Driver)
	var w fyne.Window
	if ok {
		w = drv.CreateSplashWindow()
	} else {
		w = u.app.NewWindow(version.Name)
	}
	w.SetTitle(version.Name + i18n.T(" — mini panel"))
	u.mini = w

	title := widget.NewLabelWithStyle(version.Name, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	hide := widget.NewButtonWithIcon("", theme.CancelIcon(), func() { u.mini.Hide() })
	hide.Importance = widget.LowImportance
	u.miniSummary = widget.NewLabel("")
	u.miniRows = container.New(layout.NewCustomPaddedVBoxLayout(-8))

	expand := widget.NewButtonWithIcon(i18n.T("Open window"), theme.ViewFullScreenIcon(), u.showMain)
	expand.Importance = widget.HighImportance
	quit := widget.NewButtonWithIcon(i18n.T("Quit"), theme.LogoutIcon(), u.quit)

	header := container.NewBorder(nil, nil, container.NewHBox(widget.NewIcon(Icon), title), hide)
	content := container.NewBorder(
		container.NewVBox(header, u.miniSummary, widget.NewSeparator()),
		container.NewVBox(widget.NewSeparator(), container.NewGridWithColumns(2, expand, quit)),
		nil, nil,
		u.miniRows,
	)
	w.SetContent(container.NewStack(newThemedRect(theme.ColorNameBackground), container.NewPadded(content)))
	w.Canvas().SetOnTypedKey(func(ev *fyne.KeyEvent) {
		if ev.Name == fyne.KeyEscape {
			u.mini.Hide()
		}
	})
	w.Resize(fyne.NewSize(340, 0))
	u.refreshMini()
}

func (u *UI) refreshMini() {
	working, enabled := 0, 0
	rows := make([]fyne.CanvasObject, 0, len(u.statuses))
	for _, st := range u.statuses {
		c, state := stateOf(st)
		if st.Config.Enabled {
			enabled++
			if c == colorOK {
				working++
			}
		}
		name := widget.NewLabelWithStyle(st.Chain.Ticker, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
		info := widget.NewLabel(i18n.S(st.Variant.Title))
		info.Truncation = fyne.TextTruncateEllipsis
		right := state
		if c == colorOK {
			right = "#" + formatHeight(st.Height)
		}
		value := widget.NewLabelWithStyle(right, fyne.TextAlignTrailing, fyne.TextStyle{Monospace: true})
		left := container.NewHBox(dot(c, 10), container.NewGridWrap(fyne.NewSize(52, 30), name))
		rows = append(rows, container.NewBorder(nil, nil, left, value, info))
	}
	u.miniRows.Objects = rows
	u.miniRows.Refresh()
	u.miniSummary.SetText(i18n.T("%d of %d enabled chains are working", working, enabled))
}
