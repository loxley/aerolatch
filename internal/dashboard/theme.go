package dashboard

import (
	"fmt"
	"image/color"
	"os"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
)

// Theme identifies a TUI palette. Its zero value is auto.
type Theme struct{ id string }

// Name returns the canonical theme name; the zero Theme is auto.
func (t Theme) Name() string {
	if t.id == "" {
		return "auto"
	}
	return t.id
}

var themeOrder = []string{
	"auto",
	"catppuccin-latte", "catppuccin-frappe", "catppuccin-macchiato", "catppuccin-mocha",
	"tokyo-night", "nord", "gruvbox-dark", "gruvbox-light",
	"solarized-dark", "solarized-light", "dracula",
}

// ThemeNames returns the canonical selection order, starting with auto.
func ThemeNames() []string { return append([]string(nil), themeOrder...) }

// ResolveTheme resolves a trimmed, case-insensitive theme name.
func ResolveTheme(name string) (Theme, error) {
	normalized := strings.ToLower(strings.TrimSpace(name))
	if normalized == "" || normalized == "auto" {
		return Theme{}, nil
	}
	for _, candidate := range themeOrder[1:] {
		if candidate == normalized {
			return Theme{id: candidate}, nil
		}
	}
	return Theme{}, fmt.Errorf("unknown theme %q; available themes: %s", strings.TrimSpace(name), strings.Join(themeOrder, ", "))
}

// componentTone is a semantic presentation color rather than a raw palette
// value. Components accept a tone so track and upcoming nearby views can share
// the same visual language while preserving glyph and text meaning.
type componentTone int

const (
	toneNeutral componentTone = iota
	toneMuted
	toneSubtle
	toneAccent
	toneGood
	toneWarn
	toneBad
)

// themeTokens carries the adaptive color tokens used by reusable presentation
// components. The terminal's default background remains untouched; surfaces
// apply only to card/panel content areas.
type themeTokens struct {
	canvas          color.Color
	surface         color.Color
	surfaceSelected color.Color
	rule            color.Color
	ink             color.Color
	muted           color.Color
	subtle          color.Color
	accent          color.Color
	brand           color.Color
	good            color.Color
	warn            color.Color
	bad             color.Color
}

type palette struct {
	border, title, accent, good, warn, bad, dim lipgloss.Style
	brand, ink, muted, subtle, rule             lipgloss.Style
	tokens                                      themeTokens
}

func newPalette() palette {
	isDark := darkBackground(os.Getenv("COLORFGBG"))
	lightDark := lipgloss.LightDark(isDark)
	pick := func(light, dark string) color.Color {
		return lightDark(lipgloss.Color(light), lipgloss.Color(dark))
	}
	style := func(light, dark string) lipgloss.Style {
		return lipgloss.NewStyle().Foreground(lightDark(lipgloss.Color(light), lipgloss.Color(dark)))
	}
	tokens := themeTokens{
		surface:         pick("#E2E8F0", "#1B2A3A"),
		surfaceSelected: pick("#CBD5E1", "#25485C"),
		rule:            pick("#CBD5E1", "#4E4E4E"),
		ink:             pick("#0F172A", "#E6EEF5"),
		muted:           pick("#475569", "#94A7B0"),
		subtle:          pick("#64748B", "#647787"),
		accent:          pick("#007A80", "#63E6DF"),
		brand:           pick("#0E7490", "#67E8F9"),
		good:            pick("#087A36", "#80ED99"),
		warn:            pick("#996000", "#F5C76B"),
		bad:             pick("#B52540", "#FF728A"),
	}
	return palette{
		border: style("#168052", "#277C5C"), title: style("#007A80", "#63E6DF").Bold(true),
		accent: style("#007A80", "#63E6DF"), good: style("#087A36", "#80ED99").Bold(true),
		warn: style("#996000", "#F5C76B"), bad: style("#B52540", "#FF728A").Bold(true),
		dim:    style("#59656D", "#94A7AD"),
		brand:  lipgloss.NewStyle().Foreground(tokens.brand).Bold(true),
		ink:    lipgloss.NewStyle().Foreground(tokens.ink),
		muted:  lipgloss.NewStyle().Foreground(tokens.muted),
		subtle: lipgloss.NewStyle().Foreground(tokens.subtle),
		rule:   lipgloss.NewStyle().Foreground(tokens.rule),
		tokens: tokens,
	}
}

func newPaletteFor(theme Theme) palette {
	if theme.Name() == "auto" {
		return newPalette()
	}
	def, ok := paletteDefinitions[theme.Name()]
	if !ok {
		return newPalette()
	}
	col := func(value string) color.Color { return lipgloss.Color(value) }
	tokens := themeTokens{
		canvas:          col(def.canvas),
		surface:         col(def.surface),
		surfaceSelected: col(def.surfaceSelected),
		rule:            col(def.rule),
		ink:             col(def.ink),
		muted:           col(def.muted),
		subtle:          col(def.subtle),
		accent:          col(def.accent),
		brand:           col(def.brand),
		good:            col(def.good),
		warn:            col(def.warn),
		bad:             col(def.bad),
	}
	// Explicit palettes derive structural styles from semantic tokens:
	// border=rule, title=accent bold, dim=muted; auto styles stay unchanged.
	return palette{
		border: lipgloss.NewStyle().Foreground(tokens.rule),
		title:  lipgloss.NewStyle().Foreground(tokens.accent).Bold(true),
		accent: lipgloss.NewStyle().Foreground(tokens.accent),
		good:   lipgloss.NewStyle().Foreground(tokens.good).Bold(true),
		warn:   lipgloss.NewStyle().Foreground(tokens.warn),
		bad:    lipgloss.NewStyle().Foreground(tokens.bad).Bold(true),
		dim:    lipgloss.NewStyle().Foreground(tokens.muted),
		brand:  lipgloss.NewStyle().Foreground(tokens.brand).Bold(true),
		ink:    lipgloss.NewStyle().Foreground(tokens.ink),
		muted:  lipgloss.NewStyle().Foreground(tokens.muted),
		subtle: lipgloss.NewStyle().Foreground(tokens.subtle),
		rule:   lipgloss.NewStyle().Foreground(tokens.rule),
		tokens: tokens,
	}
}

func darkBackground(hint string) bool {
	parts := strings.Split(hint, ";")
	bg, err := strconv.Atoi(parts[len(parts)-1])
	if err != nil {
		return true // Deterministic dark theme when no usable environment hint exists.
	}
	switch bg {
	case 7, 10, 11, 14, 15:
		return false
	default:
		return true
	}
}

func toneColor(tokens themeTokens, tone componentTone) color.Color {
	switch tone {
	case toneMuted:
		return tokens.muted
	case toneSubtle:
		return tokens.subtle
	case toneAccent:
		return tokens.accent
	case toneGood:
		return tokens.good
	case toneWarn:
		return tokens.warn
	case toneBad:
		return tokens.bad
	default:
		return tokens.ink
	}
}

func (p palette) defaultTone(tone componentTone, bold bool) lipgloss.Style {
	style := lipgloss.NewStyle().Foreground(toneColor(p.tokens, tone))
	if bold {
		style = style.Bold(true)
	}
	return style
}

func (p palette) surfaceTone(tone componentTone, bold bool) lipgloss.Style {
	style := lipgloss.NewStyle().Background(p.tokens.surface).Foreground(toneColor(p.tokens, tone))
	if bold {
		style = style.Bold(true)
	}
	return style
}

func (p palette) selectedSurfaceTone(tone componentTone, bold bool) lipgloss.Style {
	style := lipgloss.NewStyle().Background(p.tokens.surfaceSelected).Foreground(toneColor(p.tokens, tone))
	if bold {
		style = style.Bold(true)
	}
	return style
}
