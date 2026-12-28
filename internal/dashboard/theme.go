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

// ThemeClass describes whether a theme adapts to the terminal or is fixed.
type ThemeClass string

const (
	ThemeClassAdaptive ThemeClass = "Adaptive"
	ThemeClassLight    ThemeClass = "Light"
	ThemeClassDark     ThemeClass = "Dark"
)

// ThemeSource identifies where a catalog entry came from.
type ThemeSource string

const (
	ThemeSourceBuiltIn ThemeSource = "built-in"
	ThemeSourceCustom  ThemeSource = "custom"
)

// ThemeEntry is immutable catalog metadata for one selectable theme.
type ThemeEntry struct {
	ID             string
	Label          string
	Classification ThemeClass
	Palette        ThemePalette
	Source         ThemeSource
}

// ThemeCatalog is an immutable ordered theme registry. Its zero value is not
// used directly; callers pass nil or BuiltInThemeCatalog() for the fallback.
type ThemeCatalog struct {
	entries []ThemeEntry
	index   map[string]int
}

func buildCatalog(entries []ThemeEntry) (*ThemeCatalog, error) {
	if len(entries) == 0 {
		return nil, fmt.Errorf("theme catalog must contain at least one entry")
	}
	copied := make([]ThemeEntry, len(entries))
	index := make(map[string]int, len(entries))
	for i, entry := range entries {
		if strings.TrimSpace(entry.ID) == "" {
			return nil, fmt.Errorf("theme catalog entry %d has an empty ID", i)
		}
		if _, exists := index[entry.ID]; exists {
			return nil, fmt.Errorf("theme catalog has duplicate ID %q", entry.ID)
		}
		copied[i] = entry
		index[entry.ID] = i
	}
	return &ThemeCatalog{entries: copied, index: index}, nil
}

var builtInThemeCatalog = mustBuiltInThemeCatalog()

func mustBuiltInThemeCatalog() *ThemeCatalog {
	entries := []ThemeEntry{
		{ID: "auto", Label: "Auto", Classification: ThemeClassAdaptive, Source: ThemeSourceBuiltIn},
		{ID: "catppuccin-latte", Label: "Catppuccin Latte", Classification: ThemeClassLight, Palette: paletteDefinitions["catppuccin-latte"], Source: ThemeSourceBuiltIn},
		{ID: "catppuccin-frappe", Label: "Catppuccin Frappé", Classification: ThemeClassDark, Palette: paletteDefinitions["catppuccin-frappe"], Source: ThemeSourceBuiltIn},
		{ID: "catppuccin-macchiato", Label: "Catppuccin Macchiato", Classification: ThemeClassDark, Palette: paletteDefinitions["catppuccin-macchiato"], Source: ThemeSourceBuiltIn},
		{ID: "catppuccin-mocha", Label: "Catppuccin Mocha", Classification: ThemeClassDark, Palette: paletteDefinitions["catppuccin-mocha"], Source: ThemeSourceBuiltIn},
		{ID: "tokyo-night", Label: "Tokyo Night", Classification: ThemeClassDark, Palette: paletteDefinitions["tokyo-night"], Source: ThemeSourceBuiltIn},
		{ID: "nord", Label: "Nord", Classification: ThemeClassDark, Palette: paletteDefinitions["nord"], Source: ThemeSourceBuiltIn},
		{ID: "gruvbox-dark", Label: "Gruvbox Dark", Classification: ThemeClassDark, Palette: paletteDefinitions["gruvbox-dark"], Source: ThemeSourceBuiltIn},
		{ID: "gruvbox-light", Label: "Gruvbox Light", Classification: ThemeClassLight, Palette: paletteDefinitions["gruvbox-light"], Source: ThemeSourceBuiltIn},
		{ID: "solarized-dark", Label: "Solarized Dark", Classification: ThemeClassDark, Palette: paletteDefinitions["solarized-dark"], Source: ThemeSourceBuiltIn},
		{ID: "solarized-light", Label: "Solarized Light", Classification: ThemeClassLight, Palette: paletteDefinitions["solarized-light"], Source: ThemeSourceBuiltIn},
		{ID: "dracula", Label: "Dracula", Classification: ThemeClassDark, Palette: paletteDefinitions["dracula"], Source: ThemeSourceBuiltIn},
	}
	catalog, err := buildCatalog(entries)
	if err != nil {
		panic(err)
	}
	return catalog
}

// BuiltInThemeCatalog returns the immutable built-in theme catalog.
func BuiltInThemeCatalog() *ThemeCatalog { return builtInThemeCatalog }

// NewThemeCatalog validates and builds an optional injectable catalog.
func NewThemeCatalog(entries []ThemeEntry) (*ThemeCatalog, error) {
	return buildCatalog(entries)
}

func catalogOrBuiltIn(catalog *ThemeCatalog) *ThemeCatalog {
	if catalog == nil || len(catalog.entries) == 0 {
		return builtInThemeCatalog
	}
	return catalog
}

// Entries returns a defensive copy of the catalog in display order.
func (c *ThemeCatalog) Entries() []ThemeEntry {
	c = catalogOrBuiltIn(c)
	return append([]ThemeEntry(nil), c.entries...)
}

// Lookup finds a catalog entry by canonical ID.
func (c *ThemeCatalog) Lookup(id string) (ThemeEntry, bool) {
	c = catalogOrBuiltIn(c)
	i, ok := c.index[id]
	if !ok {
		return ThemeEntry{}, false
	}
	return c.entries[i], true
}

// Names returns canonical IDs in catalog order.
func (c *ThemeCatalog) Names() []string {
	c = catalogOrBuiltIn(c)
	names := make([]string, len(c.entries))
	for i, entry := range c.entries {
		names[i] = entry.ID
	}
	return names
}

// ResolveTheme resolves a trimmed, case-insensitive name against this catalog.
func (c *ThemeCatalog) ResolveTheme(name string) (Theme, error) {
	c = catalogOrBuiltIn(c)
	normalized := strings.ToLower(strings.TrimSpace(name))
	if normalized == "" || normalized == "auto" {
		if _, ok := c.Lookup("auto"); ok {
			return Theme{}, nil
		}
	}
	if entry, ok := c.Lookup(normalized); ok {
		if entry.ID == "auto" {
			return Theme{}, nil
		}
		return Theme{id: entry.ID}, nil
	}
	return Theme{}, fmt.Errorf("unknown theme %q; available themes: %s", strings.TrimSpace(name), strings.Join(c.Names(), ", "))
}

// ThemeNames returns the canonical built-in selection order, starting with auto.
func ThemeNames() []string { return builtInThemeCatalog.Names() }

// ResolveTheme resolves a trimmed, case-insensitive built-in theme name.
func ResolveTheme(name string) (Theme, error) {
	return builtInThemeCatalog.ResolveTheme(name)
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
	theme                                       Theme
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

func paletteFromDefinition(def ThemePalette, theme Theme) palette {
	col := func(value string) color.Color { return lipgloss.Color(value) }
	tokens := themeTokens{
		canvas:          col(def.Canvas),
		surface:         col(def.Surface),
		surfaceSelected: col(def.SurfaceSelected),
		rule:            col(def.Rule),
		ink:             col(def.Ink),
		muted:           col(def.Muted),
		subtle:          col(def.Subtle),
		accent:          col(def.Accent),
		brand:           col(def.Brand),
		good:            col(def.Good),
		warn:            col(def.Warn),
		bad:             col(def.Bad),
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
		theme:  theme,
	}
}

func newPaletteForCatalog(theme Theme, catalog *ThemeCatalog) palette {
	c := catalogOrBuiltIn(catalog)
	entry, ok := c.Lookup(theme.Name())
	if !ok || entry.Classification == ThemeClassAdaptive {
		return newPalette()
	}
	return paletteFromDefinition(entry.Palette, Theme{id: entry.ID})
}

func newPaletteFor(theme Theme) palette {
	return newPaletteForCatalog(theme, nil)
}

func paletteForEntry(entry ThemeEntry) palette {
	if entry.Classification == ThemeClassAdaptive {
		return newPalette()
	}
	return paletteFromDefinition(entry.Palette, Theme{id: entry.ID})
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
