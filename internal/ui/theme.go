package ui

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/theme"

	"testnet-gateway/internal/config"
)

// variantTheme forces the light or dark variant of the default theme.
type variantTheme struct {
	fyne.Theme
	variant fyne.ThemeVariant
}

func (t variantTheme) Color(n fyne.ThemeColorName, _ fyne.ThemeVariant) color.Color {
	return t.Theme.Color(n, t.variant)
}

func themeFor(name string) fyne.Theme {
	switch name {
	case config.ThemeLight:
		return variantTheme{Theme: theme.DefaultTheme(), variant: theme.VariantLight}
	case config.ThemeDark:
		return variantTheme{Theme: theme.DefaultTheme(), variant: theme.VariantDark}
	}
	return theme.DefaultTheme()
}

// Plain rectangles do not follow theme changes by themselves, so the ones used
// as backgrounds are registered here and recoloured when the theme changes.
type themedRect struct {
	rect *canvas.Rectangle
	name fyne.ThemeColorName
}

var themedRects []themedRect

func newThemedRect(name fyne.ThemeColorName) *canvas.Rectangle {
	r := canvas.NewRectangle(theme.Color(name))
	themedRects = append(themedRects, themedRect{rect: r, name: name})
	return r
}

func refreshThemedRects() {
	for _, t := range themedRects {
		t.rect.FillColor = theme.Color(t.name)
		t.rect.Refresh()
	}
}
