package dashboard

import (
	"strings"
	"testing"
)

func TestThemeCanvasLuminanceClassification(t *testing.T) {
	for _, entry := range BuiltInThemeCatalog().Entries() {
		if entry.ID == "auto" {
			continue
		}
		if got := classifyThemeCanvas(entry.Palette.Canvas); got != entry.Classification {
			t.Fatalf("%s classification = %s, luminance classification = %s", entry.ID, entry.Classification, got)
		}
	}
	for _, tc := range []struct {
		canvas string
		want   ThemeClass
	}{
		{"#000000", ThemeClassDark},
		{"#BBBBBB", ThemeClassDark},  // relative luminance 0.4969
		{"#BCBCBC", ThemeClassLight}, // relative luminance 0.5029
		{"#FFFFFF", ThemeClassLight},
	} {
		if got := classifyThemeCanvas(tc.canvas); got != tc.want {
			t.Fatalf("classifyThemeCanvas(%s) = %s, want %s", tc.canvas, got, tc.want)
		}
	}
}

func TestValidateThemePaletteBuiltInsAndFailures(t *testing.T) {
	for name, palette := range paletteDefinitions {
		if issues := validateThemePalette(palette); len(issues) != 0 {
			t.Fatalf("built-in %s failed validation: %+v", name, issues)
		}
	}
	base := paletteDefinitions["dracula"]
	for _, tc := range []struct {
		name   string
		mutate func(*ThemePalette)
		token  string
		want   string
	}{
		{
			name:   "surface equals canvas",
			mutate: func(p *ThemePalette) { p.Surface = p.Canvas },
			token:  "surface", want: "must be distinct from canvas",
		},
		{
			name:   "selected equals canvas",
			mutate: func(p *ThemePalette) { p.SurfaceSelected = p.Canvas },
			token:  "surfaceSelected", want: "must be distinct from canvas",
		},
		{
			name:   "selected equals surface",
			mutate: func(p *ThemePalette) { p.SurfaceSelected = p.Surface },
			token:  "surfaceSelected", want: "must be distinct from surface",
		},
		{
			name:   "surface contrast below minimum",
			mutate: func(p *ThemePalette) { p.Surface = "#2c2d39" },
			token:  "surface", want: "below 1.08:1",
		},
		{
			name:   "selected contrast below minimum",
			mutate: func(p *ThemePalette) { p.SurfaceSelected = "#3a3c4c" },
			token:  "surfaceSelected", want: "below 1.18:1",
		},
		{
			name:   "ink canvas contrast",
			mutate: func(p *ThemePalette) { p.Ink = p.Canvas },
			token:  "ink", want: "against canvas is below 4.5:1",
		},
		{
			name:   "ink selected contrast",
			mutate: func(p *ThemePalette) { p.Ink = p.SurfaceSelected },
			token:  "ink", want: "against surfaceSelected is below 4.5:1",
		},
		{
			name:   "muted selected contrast",
			mutate: func(p *ThemePalette) { p.Muted = p.SurfaceSelected },
			token:  "muted", want: "against surfaceSelected is below 3.5:1",
		},
		{
			name:   "accent selected contrast",
			mutate: func(p *ThemePalette) { p.Accent = p.SurfaceSelected },
			token:  "accent", want: "against surfaceSelected is below 3.5:1",
		},
		{
			name:   "subtle surface contrast",
			mutate: func(p *ThemePalette) { p.Subtle = p.Surface },
			token:  "subtle", want: "against surface is below 3.0:1",
		},
		{
			name:   "status colors not distinct",
			mutate: func(p *ThemePalette) { p.Warn = p.Good },
			token:  "good", want: "good, warn, and bad status colors must be distinct",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := base
			tc.mutate(&p)
			issues := validateThemePalette(p)
			for _, issue := range issues {
				if issue.Token == tc.token && strings.Contains(issue.Reason, tc.want) {
					if strings.Contains(tc.want, "below") && !strings.Contains(issue.Reason, ":1") {
						t.Fatalf("contrast diagnostic lacks ratio: %+v", issue)
					}
					return
				}
			}
			t.Fatalf("issues = %+v, want token %q reason containing %q", issues, tc.token, tc.want)
		})
	}
}
