package dashboard

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	themeWcagLightLuminance       = 0.5
	themeSurfaceMinContrast       = 1.08
	themeSelectedSurfaceMin       = 1.18
	themeTextMinContrast          = 4.5
	themeMutedSelectedMinContrast = 3.5
	themeSubtleMinContrast        = 3.0
)

// themePaletteIssue identifies a deterministic palette validation failure.
type themePaletteIssue struct {
	Token  string
	Reason string
}

func hexRGB(value string) (float64, float64, float64) {
	value = strings.TrimPrefix(value, "#")
	if len(value) != 6 {
		return 0, 0, 0
	}
	parsed, err := strconv.ParseUint(value, 16, 24)
	if err != nil {
		return 0, 0, 0
	}
	return float64(parsed>>16) / 255, float64((parsed>>8)&0xff) / 255, float64(parsed&0xff) / 255
}

func relativeLuminance(value string) float64 {
	r, g, b := hexRGB(value)
	linear := func(v float64) float64 {
		if v <= 0.04045 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*linear(r) + 0.7152*linear(g) + 0.0722*linear(b)
}

func contrastRatio(a, b string) float64 {
	la, lb := relativeLuminance(a), relativeLuminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// classifyThemeCanvas derives Light or Dark purely from canvas luminance.
func classifyThemeCanvas(canvas string) ThemeClass {
	if relativeLuminance(canvas) >= themeWcagLightLuminance {
		return ThemeClassLight
	}
	return ThemeClassDark
}

func sameThemeColor(a, b string) bool {
	return strings.EqualFold(a, b)
}

func formatThemeThreshold(value float64) string {
	text := strconv.FormatFloat(value, 'f', -1, 64)
	if !strings.Contains(text, ".") {
		text += ".0"
	}
	return text
}

// validateThemePalette applies the deterministic contrast and distinctness
// policy shared by built-in and custom explicit themes.
func validateThemePalette(p ThemePalette) []themePaletteIssue {
	var issues []themePaletteIssue
	add := func(token, reason string) {
		issues = append(issues, themePaletteIssue{Token: token, Reason: reason})
	}
	if sameThemeColor(p.Canvas, p.Surface) {
		add("surface", "must be distinct from canvas")
	}
	if sameThemeColor(p.Canvas, p.SurfaceSelected) {
		add("surfaceSelected", "must be distinct from canvas")
	}
	if sameThemeColor(p.Surface, p.SurfaceSelected) {
		add("surfaceSelected", "must be distinct from surface")
	}
	if ratio := contrastRatio(p.Surface, p.Canvas); ratio < themeSurfaceMinContrast {
		add("surface", fmt.Sprintf("contrast ratio %.2f:1 against canvas is below %s:1", ratio, formatThemeThreshold(themeSurfaceMinContrast)))
	}
	if ratio := contrastRatio(p.SurfaceSelected, p.Surface); ratio < themeSelectedSurfaceMin {
		add("surfaceSelected", fmt.Sprintf("contrast ratio %.2f:1 against surface is below %s:1", ratio, formatThemeThreshold(themeSelectedSurfaceMin)))
	}
	for _, token := range []string{"ink", "muted", "accent", "brand", "good", "warn", "bad"} {
		value := *themePaletteField(&p, token)
		for _, background := range []struct{ name, value string }{
			{"canvas", p.Canvas},
			{"surface", p.Surface},
		} {
			if ratio := contrastRatio(value, background.value); ratio < themeTextMinContrast {
				add(token, fmt.Sprintf("contrast ratio %.2f:1 against %s is below %s:1", ratio, background.name, formatThemeThreshold(themeTextMinContrast)))
			}
		}
	}
	if ratio := contrastRatio(p.Ink, p.SurfaceSelected); ratio < themeTextMinContrast {
		add("ink", fmt.Sprintf("contrast ratio %.2f:1 against surfaceSelected is below %s:1", ratio, formatThemeThreshold(themeTextMinContrast)))
	}
	for _, token := range []string{"muted", "accent"} {
		value := *themePaletteField(&p, token)
		if ratio := contrastRatio(value, p.SurfaceSelected); ratio < themeMutedSelectedMinContrast {
			add(token, fmt.Sprintf("contrast ratio %.2f:1 against surfaceSelected is below %s:1", ratio, formatThemeThreshold(themeMutedSelectedMinContrast)))
		}
	}
	for _, background := range []struct{ name, value string }{
		{"canvas", p.Canvas},
		{"surface", p.Surface},
	} {
		if ratio := contrastRatio(p.Subtle, background.value); ratio < themeSubtleMinContrast {
			add("subtle", fmt.Sprintf("contrast ratio %.2f:1 against %s is below %s:1", ratio, background.name, formatThemeThreshold(themeSubtleMinContrast)))
		}
	}
	if sameThemeColor(p.Good, p.Warn) || sameThemeColor(p.Warn, p.Bad) || sameThemeColor(p.Good, p.Bad) {
		add("good", "good, warn, and bad status colors must be distinct")
	}
	return issues
}

func themePaletteField(p *ThemePalette, token string) *string {
	switch token {
	case "canvas":
		return &p.Canvas
	case "surface":
		return &p.Surface
	case "surfaceSelected":
		return &p.SurfaceSelected
	case "rule":
		return &p.Rule
	case "ink":
		return &p.Ink
	case "muted":
		return &p.Muted
	case "subtle":
		return &p.Subtle
	case "accent":
		return &p.Accent
	case "brand":
		return &p.Brand
	case "good":
		return &p.Good
	case "warn":
		return &p.Warn
	case "bad":
		return &p.Bad
	default:
		return nil
	}
}
