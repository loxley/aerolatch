package dashboard

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"aerolatch/internal/flight"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func placePickerFixture() []flight.Location {
	return []flight.Location{
		{ID: 2619030, Name: "Kastrup", Region: "Capital Region", Country: "Denmark", Latitude: 55.63524, Longitude: 12.64895},
		{ID: 2619027, Name: "Kastrup", Region: "Central Jutland", Country: "Denmark", Latitude: 56.38221, Longitude: 10.35974},
		{ID: 2619028, Name: "Kastrup", Region: "Zealand", Country: "Denmark", Latitude: 55.76675, Longitude: 11.67255},
		{ID: 2619031, Name: "Kastrup", Region: "South Denmark", Country: "Denmark", Latitude: 55.26398, Longitude: 9.07887},
		{ID: 2619032, Name: "Kastrup", Region: "Zealand", Country: "Denmark", Latitude: 55.03411, Longitude: 11.89680},
	}
}

func placePickerLongFixture(count int) []flight.Location {
	places := make([]flight.Location, count)
	for i := range places {
		places[i] = flight.Location{
			ID:        int64(1000 + i),
			Name:      "Kastrup",
			Region:    fmt.Sprintf("Region %02d", i),
			Country:   "Denmark",
			Latitude:  55 + float64(i)/1000,
			Longitude: 12 + float64(i)/1000,
		}
	}
	return places
}

func placeModelForTest(places []flight.Location, width, height, index int, styles palette) placeModel {
	return placeModel{places: places, index: index, width: width, height: height, styles: styles}
}

func placePlainLines(view string) []string {
	lines := strings.Split(ansi.Strip(view), "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " ")
	}
	return lines
}

func placePlainText(view string) string { return strings.Join(placePlainLines(view), "\n") }

func placeTrimmedLine(lines []string, index int) string {
	if index < 0 || index >= len(lines) {
		return ""
	}
	return strings.TrimSpace(lines[index])
}

func placeFindRawLine(t *testing.T, rawLines []string, substring string) string {
	t.Helper()
	for _, line := range rawLines {
		if strings.Contains(ansi.Strip(line), substring) {
			return line
		}
	}
	t.Fatalf("no rendered line contains %q in:\n%s", substring, strings.Join(placePlainLines(strings.Join(rawLines, "\n")), "\n"))
	return ""
}

func placeBackgroundCount(t *testing.T, line, want string) int {
	t.Helper()
	_, backgrounds := lineBackgrounds(t, line)
	count := 0
	for _, bg := range backgrounds {
		if bg == want {
			count++
		}
	}
	return count
}

func placeExpectedBackground(p palette, selected bool) string {
	token := p.tokens.surface
	if selected {
		token = p.tokens.surfaceSelected
	}
	return "bg:" + strings.TrimPrefix(sgrColor("48", token), "48;")
}

func placeAllBackgroundsEmpty(t *testing.T, line string) bool {
	t.Helper()
	_, backgrounds := lineBackgrounds(t, line)
	for _, bg := range backgrounds {
		if bg != "" {
			return false
		}
	}
	return true
}

func TestPlacePickerSelectionBehavior(t *testing.T) {
	styles := newPaletteFor(Theme{id: "nord"})
	places := placePickerFixture()
	t.Run("up and k clamp at first location", func(t *testing.T) {
		m := placeModelForTest(places, 60, 18, 2, styles)
		for _, key := range []tea.KeyPressMsg{
			{Code: tea.KeyUp},
			{Code: 'k', Text: "k"},
		} {
			next, _ := m.Update(key)
			m = next.(placeModel)
		}
		if m.index != 0 || m.chosen {
			t.Fatalf("up/k index=%d chosen=%v, want index 0", m.index, m.chosen)
		}
	})
	t.Run("down and j clamp at last location", func(t *testing.T) {
		m := placeModelForTest(places, 60, 18, 0, styles)
		for _, key := range []tea.KeyPressMsg{
			{Code: tea.KeyDown},
			{Code: 'j', Text: "j"},
			{Code: tea.KeyDown},
			{Code: 'j', Text: "j"},
			{Code: tea.KeyDown},
			{Code: 'j', Text: "j"},
		} {
			next, _ := m.Update(key)
			m = next.(placeModel)
		}
		if m.index != len(places)-1 || m.chosen {
			t.Fatalf("down/j index=%d chosen=%v, want last index %d", m.index, m.chosen, len(places)-1)
		}
	})
	t.Run("enter chooses selected distinct ID", func(t *testing.T) {
		m := placeModelForTest(places, 60, 18, 0, styles)
		next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
		next, _ = next.Update(tea.KeyPressMsg{Code: 'j', Text: "j"})
		next, cmd := next.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		selected := next.(placeModel)
		if !selected.chosen || selected.places[selected.index].ID != 2619028 || !pickerIsQuit(cmd) {
			t.Fatalf("enter selection = %+v chosen=%v quit=%v", selected.places[selected.index], selected.chosen, pickerIsQuit(cmd))
		}
	})
	for _, tc := range []struct {
		name string
		key  tea.KeyPressMsg
	}{
		{"esc", tea.KeyPressMsg{Code: tea.KeyEsc}},
		{"q", tea.KeyPressMsg{Code: 'q', Text: "q"}},
		{"ctrl+c", tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}},
	} {
		t.Run(tc.name+" quits without choosing", func(t *testing.T) {
			m := placeModelForTest(places, 60, 18, 2, styles)
			next, cmd := m.Update(tc.key)
			after := next.(placeModel)
			if after.chosen || !pickerIsQuit(cmd) {
				t.Fatalf("key %q chosen=%v quit=%v", tc.key.String(), after.chosen, pickerIsQuit(cmd))
			}
		})
	}
	t.Run("empty list cannot select", func(t *testing.T) {
		m := placeModelForTest(nil, 60, 18, 0, styles)
		for _, key := range []tea.KeyPressMsg{
			{Code: tea.KeyDown},
			{Code: tea.KeyUp},
			{Code: tea.KeyEnter},
		} {
			next, cmd := m.Update(key)
			m = next.(placeModel)
			if m.chosen || cmd != nil {
				t.Fatalf("empty list key %q chosen=%v cmd=%v", key.String(), m.chosen, cmd != nil)
			}
		}
		if strings.Contains(placePlainText(m.View().Content), "▸") {
			t.Fatalf("empty list rendered selection marker:\n%s", placePlainText(m.View().Content))
		}
	})
	t.Run("single list stays selected and chooses", func(t *testing.T) {
		one := places[:1]
		m := placeModelForTest(one, 60, 18, 0, styles)
		for _, key := range []tea.KeyPressMsg{{Code: tea.KeyDown}, {Code: tea.KeyUp}, {Code: 'j', Text: "j"}, {Code: 'k', Text: "k"}} {
			next, _ := m.Update(key)
			m = next.(placeModel)
		}
		if m.index != 0 {
			t.Fatalf("single location index = %d", m.index)
		}
		next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		if chosen := next.(placeModel); !chosen.chosen || chosen.places[0].ID != 2619030 || !pickerIsQuit(cmd) {
			t.Fatalf("single location Enter = chosen:%v id:%d quit:%v", chosen.chosen, chosen.places[chosen.index].ID, pickerIsQuit(cmd))
		}
	})
}

func TestPlacePickerContentOrderAndSemanticStyling(t *testing.T) {
	t.Setenv("COLORFGBG", "15;0")
	p := newPalette()
	places := placePickerFixture()
	m := placeModelForTest(places, 120, 32, 0, p)
	raw := m.View().Content
	rawLines := strings.Split(raw, "\n")
	plainLines := placePlainLines(raw)

	// Header and subtitle use the approved semantic brand/muted styles.
	header := rawLines[0]
	if !strings.Contains(header, p.brand.Render("AEROLATCH")) || !strings.Contains(header, p.muted.Render(" / CHOOSE LOCATION")) {
		t.Fatalf("header did not use semantic brand/muted styles: %q", header)
	}
	if strings.TrimSpace(ansi.Strip(header)) != "AEROLATCH / CHOOSE LOCATION" {
		t.Fatalf("header text = %q", ansi.Strip(header))
	}
	const subtitle = "Several places match. Distances use the selected city point."
	if got := placeTrimmedLine(plainLines, 1); got != subtitle {
		t.Fatalf("subtitle = %q, want %q", got, subtitle)
	}
	if !strings.Contains(rawLines[1], p.defaultTone(toneMuted, false).Render(subtitle)) {
		t.Fatalf("subtitle did not use muted tone: %q", rawLines[1])
	}
	if strings.TrimSpace(ansi.Strip(rawLines[2])) != "" {
		t.Fatalf("missing blank separator after header: %q", ansi.Strip(rawLines[2]))
	}

	// All location content and order is preserved at a normal wide size.
	var searchFrom int
	for i, loc := range places {
		marker := "  "
		if i == 0 {
			marker = "▸ "
		}
		want := fmt.Sprintf("%s%s · %.5f, %.5f · ID %d", marker, clean(loc.Label()), loc.Latitude, loc.Longitude, loc.ID)
		plain := placePlainText(raw)
		idx := strings.Index(plain[searchFrom:], want)
		if idx < 0 {
			t.Fatalf("location %d content %q missing or out of order:\n%s", i, want, plain)
		}
		searchFrom += idx + len(want)
	}

	selectedRaw := placeFindRawLine(t, rawLines, "▸ "+clean(places[0].Label()))
	selectedBG := placeExpectedBackground(p, true)
	if got := placeBackgroundCount(t, selectedRaw, selectedBG); got < nearbyContentWidth(120) {
		t.Fatalf("selected row surface cells = %d, want at least %d: %q", got, nearbyContentWidth(120), selectedRaw)
	}
	if !strings.Contains(selectedRaw, p.selectedSurfaceTone(toneAccent, true).Render("▸ ")) ||
		!strings.Contains(selectedRaw, p.selectedSurfaceTone(toneAccent, true).Render(clean(places[0].Label()))) {
		t.Fatalf("selected marker/label not accent bold on selected surface: %q", selectedRaw)
	}
	if !strings.Contains(selectedRaw, p.selectedSurfaceTone(toneMuted, false).Render(fmt.Sprintf("%.5f, %.5f", places[0].Latitude, places[0].Longitude))) ||
		!strings.Contains(selectedRaw, p.selectedSurfaceTone(toneMuted, false).Render(fmt.Sprintf("ID %d", places[0].ID))) {
		t.Fatalf("selected coordinates/ID not muted on selected surface: %q", selectedRaw)
	}
	if !strings.Contains(selectedRaw, p.selectedSurfaceTone(toneSubtle, false).Render(" · ")) {
		t.Fatalf("selected separators not subtle on selected surface: %q", selectedRaw)
	}

	normalRaw := placeFindRawLine(t, rawLines, "  "+clean(places[1].Label()))
	normalBG := placeExpectedBackground(p, false)
	if got := placeBackgroundCount(t, normalRaw, normalBG); got < nearbyContentWidth(120) {
		t.Fatalf("normal row surface cells = %d, want at least %d: %q", got, nearbyContentWidth(120), normalRaw)
	}
	if !strings.Contains(normalRaw, p.surfaceTone(toneNeutral, true).Render(clean(places[1].Label()))) ||
		!strings.Contains(normalRaw, p.surfaceTone(toneMuted, false).Render(fmt.Sprintf("%.5f, %.5f", places[1].Latitude, places[1].Longitude))) ||
		!strings.Contains(normalRaw, p.surfaceTone(toneMuted, false).Render(fmt.Sprintf("ID %d", places[1].ID))) {
		t.Fatalf("normal row semantic styles missing: %q", normalRaw)
	}
	if !strings.Contains(normalRaw, p.surfaceTone(toneSubtle, false).Render(" · ")) {
		t.Fatalf("normal row separators not subtle: %q", normalRaw)
	}

	// Footer is bottom-anchored with a blank separator and approved bracketed hints.
	footer := rawLines[len(rawLines)-1]
	if got := placeTrimmedLine(plainLines, len(plainLines)-1); got != "[↑↓] Select   [Enter] Choose   [Esc / q] Quit" {
		t.Fatalf("footer hints = %q", got)
	}
	if strings.TrimSpace(ansi.Strip(rawLines[len(rawLines)-2])) != "" {
		t.Fatalf("missing blank separator before footer: %q", ansi.Strip(rawLines[len(rawLines)-2]))
	}
	if !strings.Contains(footer, p.defaultTone(toneMuted, false).Render("[↑↓] Select")) ||
		!strings.Contains(footer, p.defaultTone(toneMuted, false).Render("[Enter] Choose")) ||
		!strings.Contains(footer, p.defaultTone(toneMuted, false).Render("[Esc / q] Quit")) {
		t.Fatalf("footer hints did not use muted tone: %q", footer)
	}

	// Auto preserves the terminal-default canvas; only row surfaces paint backgrounds.
	if p.hasCanvas() {
		t.Fatal("auto palette unexpectedly has a canvas")
	}
	if !placeAllBackgroundsEmpty(t, header) || !placeAllBackgroundsEmpty(t, footer) {
		t.Fatal("auto header/footer painted a canvas background")
	}
}

func TestPlacePickerThemesCanvasAndContentParity(t *testing.T) {
	places := placePickerFixture()
	loadPalette := func(t *testing.T, hint string, theme Theme, catalog *ThemeCatalog) palette {
		t.Helper()
		t.Setenv("COLORFGBG", hint)
		return newPaletteForCatalog(theme, catalog)
	}
	autoDark := loadPalette(t, "15;0", Theme{}, nil)
	autoLight := loadPalette(t, "0;15", Theme{}, nil)
	if autoDark.hasCanvas() || autoLight.hasCanvas() {
		t.Fatal("auto palette must not paint a full canvas")
	}
	if autoDark.tokens.surface == autoLight.tokens.surface {
		t.Fatal("auto dark/light surface tokens did not differ")
	}
	sizes := []struct{ width, height int }{{80, 24}, {60, 18}, {38, 12}}
	autoContent := map[[2]int]string{}
	for _, size := range sizes {
		autoRaw := placeModelForTest(places, size.width, size.height, 0, autoDark).View().Content
		if !placeAllBackgroundsEmpty(t, strings.Split(autoRaw, "\n")[0]) {
			t.Fatalf("auto %dx%d frame header received a canvas background", size.width, size.height)
		}
		if placeTrimmedLine(placePlainLines(autoRaw), 0) != "AEROLATCH / CHOOSE LOCATION" {
			t.Fatalf("auto %dx%d header mismatch: %q", size.width, size.height, placePlainLines(autoRaw)[0])
		}
		autoContent[[2]int{size.width, size.height}] = placePlainText(autoRaw)
	}
	selectedMarker := "▸ Kastrup"
	if _, ok := autoContent[[2]int{38, 12}]; !ok {
		t.Fatal("missing auto content baseline")
	}

	t.Run("auto light and dark preserve content without canvas", func(t *testing.T) {
		for _, size := range sizes {
			for name, p := range map[string]palette{"auto-dark": autoDark, "auto-light": autoLight} {
				t.Run(fmt.Sprintf("%s/%dx%d", name, size.width, size.height), func(t *testing.T) {
					raw := placeModelForTest(places, size.width, size.height, 0, p).View().Content
					if got := placePlainText(raw); got != autoContent[[2]int{size.width, size.height}] {
						t.Fatalf("%s stripped content changed:\n%s", name, got)
					}
					selectedLine := placeFindRawLine(t, strings.Split(raw, "\n"), selectedMarker)
					if got := placeBackgroundCount(t, selectedLine, placeExpectedBackground(p, true)); got < nearbyContentWidth(size.width) {
						t.Fatalf("%s selected surface cells = %d, want %d: %q", name, got, nearbyContentWidth(size.width), selectedLine)
					}
					if !placeAllBackgroundsEmpty(t, strings.Split(raw, "\n")[0]) {
						t.Fatalf("%s header painted background: %q", name, raw)
					}
				})
			}
		}
	})

	t.Run("all built-in explicit themes paint canvas with identical content parity", func(t *testing.T) {
		for _, name := range ThemeNames()[1:] {
			t.Run(name, func(t *testing.T) {
				p := loadPalette(t, "15;0", Theme{id: name}, nil)
				if !p.hasCanvas() {
					t.Fatalf("%s explicit theme missing canvas", name)
				}
				for _, size := range sizes {
					t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
						raw := placeModelForTest(places, size.width, size.height, 0, p).View().Content
						assertPaintedViewport(t, raw, size.width, size.height)
						if got := placePlainText(raw); got != autoContent[[2]int{size.width, size.height}] {
							t.Fatalf("%s stripped content changed:\n%s", name, got)
						}
						selectedLine := placeFindRawLine(t, strings.Split(raw, "\n"), selectedMarker)
						if got := placeBackgroundCount(t, selectedLine, placeExpectedBackground(p, true)); got < nearbyContentWidth(size.width) {
							t.Fatalf("%s selected surface cells = %d, want %d", name, got, nearbyContentWidth(size.width))
						}
					})
				}
			})
		}
	})

	t.Run("custom theme paints canvas and uses custom tokens", func(t *testing.T) {
		result := LoadThemeCatalog(filepath.Join("..", "..", "docs", "themes", "examples"))
		if len(result.Diagnostics) != 0 {
			t.Fatalf("example theme diagnostics: %v", result.Diagnostics)
		}
		resolved, err := result.Catalog.ResolveTheme("harbor-night")
		if err != nil {
			t.Fatal(err)
		}
		p := loadPalette(t, "15;0", resolved, result.Catalog)
		if !p.hasCanvas() {
			t.Fatal("custom theme missing canvas")
		}
		entry, ok := result.Catalog.Lookup("harbor-night")
		if !ok {
			t.Fatal("harbor-night entry missing")
		}
		if got, want := colorHex(p.tokens.canvas), entry.Palette.Canvas; !strings.EqualFold(got, want) {
			t.Fatalf("custom canvas = %s, want %s", got, want)
		}
		for _, size := range sizes {
			t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
				raw := placeModelForTest(places, size.width, size.height, 0, p).View().Content
				assertPaintedViewport(t, raw, size.width, size.height)
				if got := placePlainText(raw); got != autoContent[[2]int{size.width, size.height}] {
					t.Fatalf("custom theme stripped content changed:\n%s", got)
				}
				selectedLine := placeFindRawLine(t, strings.Split(raw, "\n"), selectedMarker)
				if got := placeBackgroundCount(t, selectedLine, placeExpectedBackground(p, true)); got < nearbyContentWidth(size.width) {
					t.Fatalf("custom selected surface cells = %d, want %d", got, nearbyContentWidth(size.width))
				}
			})
		}
	})

	t.Run("colorless output keeps marker and readable content", func(t *testing.T) {
		custom := LoadThemeCatalog(filepath.Join("..", "..", "docs", "themes", "examples")).Catalog
		for _, tc := range []struct {
			name   string
			styles palette
		}{
			{"auto", autoDark},
			{"nord", loadPalette(t, "15;0", Theme{id: "nord"}, nil)},
			{"gruvbox-light", loadPalette(t, "0;15", Theme{id: "gruvbox-light"}, nil)},
			{"custom", newPaletteForCatalog(Theme{id: "harbor-night"}, custom)},
		} {
			for _, size := range []struct {
				width, height int
				subtitle      string
			}{
				{120, 32, "Several places match. Distances use the selected city point."},
				{60, 18, "Several places match. Distances use the city point."},
				{38, 12, "Several places match. Pick one."},
			} {
				plain := ansi.Strip(placeModelForTest(places, size.width, size.height, 2, tc.styles).View().Content)
				if strings.ContainsRune(plain, '\x1b') {
					t.Fatalf("%s %dx%d stripped output retained ESC: %q", tc.name, size.width, size.height, plain)
				}
				if count := strings.Count(plain, "▸"); count != 1 {
					t.Fatalf("%s %dx%d colorless marker count = %d, want 1:\n%s", tc.name, size.width, size.height, count, plain)
				}
				for _, want := range []string{
					"AEROLATCH / CHOOSE LOCATION",
					size.subtitle,
					"▸ Kastrup, Zealand, Denmark",
					"ID 2619028",
				} {
					if !strings.Contains(plain, want) {
						t.Fatalf("%s %dx%d colorless output missing %q:\n%s", tc.name, size.width, size.height, want, plain)
					}
				}
				if size.width >= 60 && !strings.Contains(plain, "[↑↓] Select   [Enter] Choose   [Esc / q] Quit") {
					t.Fatalf("%s %dx%d colorless output missing footer:\n%s", tc.name, size.width, size.height, plain)
				}
			}
		}
	})
}

func TestPlacePickerSubtitleShortening(t *testing.T) {
	styles := newPaletteFor(Theme{id: "nord"})
	const (
		full    = "Several places match. Distances use the selected city point."
		medium  = "Several places match. Distances use the city point."
		compact = "Several places match. Pick one."
		short   = "Pick a place."
		tiny    = "Pick one."
	)
	cases := []struct {
		name       string
		width      int
		height     int
		want       string
		ellipsized bool
	}{
		{"120 full", 120, 32, full, false},
		{"80 full", 80, 24, full, false},
		{"60 medium no ellipsis", 60, 18, medium, false},
		{"38 compact no ellipsis", 38, 12, compact, false},
		{"20 narrow fallback", 20, 10, short, false},
		{"15 narrow exact fallback", 15, 10, short, false},
		{"12 tiny fallback", 12, 10, tiny, false},
		{"10 ultra-narrow safe truncation", 10, 10, "Pick on…", true},
		{"5 ultra-narrow safe truncation", 5, 6, "Pi…", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := placeModelForTest(placePickerFixture(), tc.width, tc.height, 0, styles).View().Content
			assertViewFits(t, ansi.Strip(raw), tc.width, tc.height)
			lines := placePlainLines(raw)
			got := placeTrimmedLine(lines, 1)
			if got != tc.want {
				t.Fatalf("width %d subtitle = %q, want %q", tc.width, got, tc.want)
			}
			if tc.ellipsized && !strings.Contains(got, "…") {
				t.Fatalf("width %d fallback subtitle = %q, want ellipsis", tc.width, got)
			}
			if !tc.ellipsized && strings.Contains(got, "…") {
				t.Fatalf("width %d subtitle unexpectedly ellipsized: %q", tc.width, got)
			}
		})
	}
}

func TestPlacePickerTwoLineRows(t *testing.T) {
	places := placePickerFixture()
	styles := newPaletteFor(Theme{id: "nord"})

	t.Run("60x18 all rows show full label and detail lines", func(t *testing.T) {
		m := placeModelForTest(places, 60, 18, 0, styles)
		raw := m.View().Content
		assertViewFits(t, ansi.Strip(raw), 60, 18)
		rawLines := strings.Split(raw, "\n")
		plainLines := placePlainLines(raw)
		if len(plainLines) != 18 {
			t.Fatalf("height = %d, want 18", len(plainLines))
		}
		for i, loc := range places {
			labelLine := plainLines[3+2*i]
			detailLine := plainLines[4+2*i]
			marker := "  "
			if i == 0 {
				marker = "▸ "
			}
			if !strings.Contains(labelLine, marker+clean(loc.Label())) {
				t.Fatalf("row %d label line = %q, want %q", i, labelLine, marker+clean(loc.Label()))
			}
			if strings.Contains(labelLine, "ID ") || strings.Contains(labelLine, fmt.Sprintf("%.5f", loc.Latitude)) {
				t.Fatalf("row %d label line included coordinates/ID: %q", i, labelLine)
			}
			wantDetail := fmt.Sprintf("%.5f, %.5f · ID %d", loc.Latitude, loc.Longitude, loc.ID)
			if got := strings.TrimSpace(detailLine); got != wantDetail {
				t.Fatalf("row %d detail = %q, want %q", i, got, wantDetail)
			}
			if indent := len(detailLine) - len(strings.TrimLeft(detailLine, " ")); indent != 5 {
				t.Fatalf("60x18 row %d detail indent = %d, want 5 (frame 1 + surface padding 2 + label indent 2)", i, indent)
			}
		}
		plain := placePlainText(raw)
		for _, want := range []string{
			"Kastrup, Zealand, Denmark",
			"55.76675, 11.67255 · ID 2619028",
			"55.03411, 11.89680 · ID 2619032",
		} {
			if !strings.Contains(plain, want) {
				t.Fatalf("60x18 missing %q:\n%s", want, plain)
			}
		}
		selectedBG := placeExpectedBackground(styles, true)
		normalBG := placeExpectedBackground(styles, false)
		for _, idx := range []int{3, 4} {
			if got := placeBackgroundCount(t, rawLines[idx], selectedBG); got < nearbyContentWidth(60) {
				t.Fatalf("60x18 selected line %d surface cells = %d, want %d", idx, got, nearbyContentWidth(60))
			}
		}
		for _, idx := range []int{5, 6} {
			if got := placeBackgroundCount(t, rawLines[idx], normalBG); got < nearbyContentWidth(60) {
				t.Fatalf("60x18 normal line %d surface cells = %d, want %d", idx, got, nearbyContentWidth(60))
			}
		}
		if got := placeTrimmedLine(plainLines, 17); got != "[↑↓] Select   [Enter] Choose   [Esc / q] Quit" {
			t.Fatalf("60x18 footer = %q", got)
		}
		if strings.TrimSpace(ansi.Strip(plainLines[16])) != "" {
			t.Fatalf("60x18 footer blank separator missing: %q", ansi.Strip(plainLines[16]))
		}
	})

	t.Run("80x24 keeps approved one-line layout", func(t *testing.T) {
		m := placeModelForTest(places, 80, 24, 0, styles)
		raw := m.View().Content
		assertViewFits(t, ansi.Strip(raw), 80, 24)
		plainLines := placePlainLines(raw)
		for i, loc := range places {
			line := plainLines[3+i]
			want := fmt.Sprintf("%s · %.5f, %.5f · ID %d", clean(loc.Label()), loc.Latitude, loc.Longitude, loc.ID)
			if !strings.Contains(line, want) {
				t.Fatalf("80x24 row %d = %q, missing one-line content %q", i, line, want)
			}
			if i == 0 && !strings.Contains(line, "▸ ") {
				t.Fatalf("80x24 selected marker missing: %q", line)
			}
		}
	})

	t.Run("38x12 index4 scroll keeps rows 2-4 visible with full details", func(t *testing.T) {
		m := placeModelForTest(places, 38, 12, 4, styles)
		raw := m.View().Content
		assertViewFits(t, ansi.Strip(raw), 38, 12)
		rawLines := strings.Split(raw, "\n")
		plainLines := placePlainLines(raw)
		if len(plainLines) != 12 {
			t.Fatalf("height = %d, want 12", len(plainLines))
		}
		for _, tc := range []struct {
			line                  int
			wantLabel, wantDetail string
			indent                int
			selected              bool
		}{
			{3, "Kastrup, Zealand, Denmark", "55.76675, 11.67255 · ID 2619028", 4, false},
			{5, "Kastrup, South Denmark, Denma…", "55.26398, 9.07887 · ID 2619031", 5, false},
			{7, "▸ Kastrup, Zealand, Denmark", "55.03411, 11.89680 · ID 2619032", 4, true},
		} {
			if got := placeTrimmedLine(plainLines, tc.line); got != tc.wantLabel {
				t.Fatalf("38x12 line %d label = %q, want %q", tc.line, got, tc.wantLabel)
			}
			detailLine := plainLines[tc.line+1]
			if got := strings.TrimSpace(detailLine); got != tc.wantDetail {
				t.Fatalf("38x12 line %d detail = %q, want %q", tc.line+1, got, tc.wantDetail)
			}
			if indent := len(detailLine) - len(strings.TrimLeft(detailLine, " ")); indent != tc.indent {
				t.Fatalf("38x12 line %d detail indent = %d, want %d", tc.line+1, indent, tc.indent)
			}
			selectedBG := placeExpectedBackground(styles, tc.selected)
			if got := placeBackgroundCount(t, rawLines[tc.line], selectedBG); got < nearbyContentWidth(38) {
				t.Fatalf("38x12 line %d label surface cells = %d, want %d", tc.line, got, nearbyContentWidth(38))
			}
			if got := placeBackgroundCount(t, rawLines[tc.line+1], selectedBG); got < nearbyContentWidth(38) {
				t.Fatalf("38x12 line %d detail surface cells = %d, want %d", tc.line+1, got, nearbyContentWidth(38))
			}
		}
		plain := placePlainText(raw)
		for _, want := range []string{
			"Kastrup, Zealand, Denmark",
			"ID 2619028",
			"ID 2619032",
			"▸ Kastrup, Zealand, Denmark",
		} {
			if !strings.Contains(plain, want) {
				t.Fatalf("38x12 missing %q:\n%s", want, plain)
			}
		}
		if got := placeTrimmedLine(plainLines, 10); got != "[↑↓] Select   [Enter] Choose" {
			t.Fatalf("38x12 compact footer first row = %q", got)
		}
		if got := placeTrimmedLine(plainLines, 11); got != "[Esc / q] Quit" {
			t.Fatalf("38x12 compact footer second row = %q", got)
		}
		if strings.TrimSpace(ansi.Strip(plainLines[9])) != "" {
			t.Fatalf("38x12 footer blank separator missing: %q", ansi.Strip(plainLines[9]))
		}
	})
}

func TestPlacePickerCompactFallbackAndThresholds(t *testing.T) {
	places := placePickerFixture()
	styles := newPaletteFor(Theme{id: "nord"})

	for _, size := range []struct{ width, height int }{{60, 10}, {38, 10}} {
		t.Run(fmt.Sprintf("%dx%d uses two-line rows", size.width, size.height), func(t *testing.T) {
			raw := placeModelForTest(places, size.width, size.height, 0, styles).View().Content
			assertViewFits(t, ansi.Strip(raw), size.width, size.height)
			lines := placePlainLines(raw)
			if len(lines) != size.height {
				t.Fatalf("height = %d, want %d", len(lines), size.height)
			}
			// Selected row occupies lines 3-4; line 3 is label only, line 4 is full detail.
			if !strings.Contains(lines[3], "▸ Kastrup, Capital Region, Denmark") && !strings.Contains(lines[3], "▸ Kastrup, Capital Region, Denm…") {
				t.Fatalf("%dx%d label line = %q", size.width, size.height, lines[3])
			}
			if strings.Contains(lines[3], "ID ") {
				t.Fatalf("%dx%d label line included ID: %q", size.width, size.height, lines[3])
			}
			wantDetail := "55.63524, 12.64895 · ID 2619030"
			if got := strings.TrimSpace(lines[4]); got != wantDetail {
				t.Fatalf("%dx%d detail line = %q, want %q", size.width, size.height, got, wantDetail)
			}
			if size.width == 38 {
				if indent := len(lines[4]) - len(strings.TrimLeft(lines[4], " ")); indent != 4 {
					t.Fatalf("38x10 detail indent = %d, want 4", indent)
				}
			}
			// 60x10 leaves one odd padding line before footer; footer remains anchored.
			if got := placeTrimmedLine(lines, size.height-1); got != "[↑↓] Select   [Enter] Choose   [Esc / q] Quit" && size.width == 60 {
				t.Fatalf("60x10 footer = %q", got)
			}
		})
	}

	t.Run("60x8 compact one-line ID-first fallback", func(t *testing.T) {
		m := placeModelForTest(places, 60, 8, 4, styles)
		raw := m.View().Content
		assertViewFits(t, ansi.Strip(raw), 60, 8)
		rawLines := strings.Split(raw, "\n")
		plainLines := placePlainLines(raw)
		if len(plainLines) != 8 {
			t.Fatalf("height = %d, want 8", len(plainLines))
		}
		// Capacity 3 with selected index 4 shows rows 2, 3, 4 as one line each.
		for i, wantID := range []string{"ID 2619028", "ID 2619031", "ID 2619032"} {
			line := plainLines[3+i]
			if !strings.Contains(line, wantID) {
				t.Fatalf("60x8 body line %d missing full ID %q: %q", i, wantID, line)
			}
			if !strings.Contains(line, " · Kastrup, ") {
				t.Fatalf("60x8 body line %d missing ID-first label content: %q", i, line)
			}
		}
		if !strings.Contains(plainLines[3], "ID 2619028 · Kastrup, Zealand, Denmark") ||
			!strings.Contains(plainLines[5], "▸ ID 2619032 · Kastrup, Zealand, Denmark") {
			t.Fatalf("60x8 duplicate labels not distinguished by ID-first rows:\n%s", placePlainText(raw))
		}
		if count := strings.Count(placePlainText(raw), "▸"); count != 1 {
			t.Fatalf("60x8 selected marker count = %d", count)
		}
		selectedBG := placeExpectedBackground(styles, true)
		normalBG := placeExpectedBackground(styles, false)
		if got := placeBackgroundCount(t, rawLines[5], selectedBG); got < nearbyContentWidth(60) {
			t.Fatalf("60x8 selected surface cells = %d, want %d", got, nearbyContentWidth(60))
		}
		if got := placeBackgroundCount(t, rawLines[3], normalBG); got < nearbyContentWidth(60) {
			t.Fatalf("60x8 normal surface cells = %d, want %d", got, nearbyContentWidth(60))
		}
		if got := placeTrimmedLine(plainLines, 7); got != "[↑↓] Select   [Enter] Choose   [Esc / q] Quit" {
			t.Fatalf("60x8 footer = %q", got)
		}
	})

	t.Run("38x8 compact one-line ID-first fallback", func(t *testing.T) {
		m := placeModelForTest(places, 38, 8, 4, styles)
		raw := m.View().Content
		assertViewFits(t, ansi.Strip(raw), 38, 8)
		plainLines := placePlainLines(raw)
		if len(plainLines) != 8 {
			t.Fatalf("height = %d, want 8", len(plainLines))
		}
		// Capacity 2 with selected index 4 shows rows 3 and 4.
		if line := plainLines[3]; !strings.Contains(line, "ID 2619031") {
			t.Fatalf("38x8 first body line missing full ID: %q", line)
		}
		if line := plainLines[4]; !strings.Contains(line, "▸ ID 2619032") {
			t.Fatalf("38x8 selected body line missing marker/full ID: %q", line)
		}
		if count := strings.Count(placePlainText(raw), "▸"); count != 1 {
			t.Fatalf("38x8 selected marker count = %d", count)
		}
		if got := placeTrimmedLine(plainLines, 6); got != "[↑↓] Select   [Enter] Choose" {
			t.Fatalf("38x8 compact footer first row = %q", got)
		}
		if got := placeTrimmedLine(plainLines, 7); got != "[Esc / q] Quit" {
			t.Fatalf("38x8 compact footer second row = %q", got)
		}
	})
}

func TestPlacePickerNarrowDetailFitFallback(t *testing.T) {
	places := placePickerFixture()
	styles := newPaletteFor(Theme{id: "nord"})
	selectedBG := placeExpectedBackground(styles, true)
	normalBG := placeExpectedBackground(styles, false)

	t.Run("36x12 compact fallback preserves complete IDs and duplicate distinction", func(t *testing.T) {
		m := placeModelForTest(places, 36, 12, 4, styles)
		raw := m.View().Content
		assertViewFits(t, ansi.Strip(raw), 36, 12)
		rawLines := strings.Split(raw, "\n")
		lines := placePlainLines(raw)
		if len(lines) != 12 {
			t.Fatalf("height = %d, want 12", len(lines))
		}
		for i, loc := range places {
			line := lines[3+i]
			wantID := placeID(loc)
			if !strings.Contains(line, wantID) {
				t.Fatalf("36x12 row %d missing full ID %q: %q", i, wantID, line)
			}
			if i == 4 {
				if !strings.Contains(line, "▸ "+wantID) {
					t.Fatalf("36x12 selected row missing marker/full ID: %q", line)
				}
			} else if strings.Contains(line, "▸") {
				t.Fatalf("36x12 normal row %d has selected marker: %q", i, line)
			}
		}
		if !strings.Contains(lines[5], "ID 2619028") || !strings.Contains(lines[7], "ID 2619032") || lines[5] == lines[7] {
			t.Fatalf("36x12 duplicate labels not distinguished by full IDs:\n%s", placePlainText(raw))
		}
		if strings.Count(placePlainText(raw), "▸") != 1 {
			t.Fatalf("36x12 marker count = %d, want 1", strings.Count(placePlainText(raw), "▸"))
		}
		if got := placeBackgroundCount(t, rawLines[7], selectedBG); got < nearbyContentWidth(36) {
			t.Fatalf("36x12 selected surface cells = %d, want %d", got, nearbyContentWidth(36))
		}
		if got := placeBackgroundCount(t, rawLines[5], normalBG); got < nearbyContentWidth(36) {
			t.Fatalf("36x12 normal surface cells = %d, want %d", got, nearbyContentWidth(36))
		}
		if got := placeTrimmedLine(lines, 10); got != "[↑↓] Select   [Enter] Choose" {
			t.Fatalf("36x12 footer first row = %q", got)
		}
		if got := placeTrimmedLine(lines, 11); got != "[Esc / q] Quit" {
			t.Fatalf("36x12 footer second row = %q", got)
		}
		if strings.TrimSpace(ansi.Strip(lines[9])) != "" {
			t.Fatalf("36x12 footer blank separator missing: %q", ansi.Strip(lines[9]))
		}
	})

	t.Run("30x12 compact fallback preserves full IDs and surfaces", func(t *testing.T) {
		m := placeModelForTest(places, 30, 12, 4, styles)
		raw := m.View().Content
		assertViewFits(t, ansi.Strip(raw), 30, 12)
		rawLines := strings.Split(raw, "\n")
		lines := placePlainLines(raw)
		if len(lines) != 12 {
			t.Fatalf("height = %d, want 12", len(lines))
		}
		for i, loc := range places {
			line := lines[3+i]
			if !strings.Contains(line, placeID(loc)) {
				t.Fatalf("30x12 row %d missing full ID %q: %q", i, placeID(loc), line)
			}
			if i == 4 && !strings.Contains(line, "▸ ID 2619032") {
				t.Fatalf("30x12 selected row missing marker/full ID: %q", line)
			}
		}
		if !strings.Contains(lines[5], "ID 2619028") || !strings.Contains(lines[7], "ID 2619032") {
			t.Fatalf("30x12 duplicate labels not distinguishable by ID:\n%s", placePlainText(raw))
		}
		if got := placeBackgroundCount(t, rawLines[7], selectedBG); got < nearbyContentWidth(30) {
			t.Fatalf("30x12 selected surface cells = %d, want %d", got, nearbyContentWidth(30))
		}
		if got := placeBackgroundCount(t, rawLines[5], normalBG); got < nearbyContentWidth(30) {
			t.Fatalf("30x12 normal surface cells = %d, want %d", got, nearbyContentWidth(30))
		}
		if got := placeTrimmedLine(lines, 10); got != "[↑↓] Select   [Enter] Choose" {
			t.Fatalf("30x12 footer first row = %q", got)
		}
		if got := placeTrimmedLine(lines, 11); got != "[Esc / q] Quit" {
			t.Fatalf("30x12 footer second row = %q", got)
		}
		if strings.TrimSpace(ansi.Strip(lines[9])) != "" {
			t.Fatalf("30x12 footer blank separator missing: %q", ansi.Strip(lines[9]))
		}
	})

	t.Run("20x20 compact fallback preserves full IDs and marker", func(t *testing.T) {
		m := placeModelForTest(places, 20, 20, 2, styles)
		raw := m.View().Content
		assertViewFits(t, ansi.Strip(raw), 20, 20)
		rawLines := strings.Split(raw, "\n")
		lines := placePlainLines(raw)
		if len(lines) != 20 {
			t.Fatalf("height = %d, want 20", len(lines))
		}
		for i, loc := range places {
			line := lines[3+i]
			if !strings.Contains(line, placeID(loc)) {
				t.Fatalf("20x20 row %d missing full ID %q: %q", i, placeID(loc), line)
			}
		}
		if !strings.Contains(lines[5], "▸ ID 2619028") {
			t.Fatalf("20x20 selected row missing marker/full ID: %q", lines[5])
		}
		if !strings.Contains(lines[7], "ID 2619032") {
			t.Fatalf("20x20 duplicate row missing full ID: %q", lines[7])
		}
		if strings.Count(placePlainText(raw), "▸") != 1 {
			t.Fatalf("20x20 marker count = %d, want 1", strings.Count(placePlainText(raw), "▸"))
		}
		if got := placeBackgroundCount(t, rawLines[5], selectedBG); got < nearbyContentWidth(20) {
			t.Fatalf("20x20 selected surface cells = %d, want %d", got, nearbyContentWidth(20))
		}
		if got := placeBackgroundCount(t, rawLines[3], normalBG); got < nearbyContentWidth(20) {
			t.Fatalf("20x20 normal surface cells = %d, want %d", got, nearbyContentWidth(20))
		}
		if got := placeTrimmedLine(lines, 17); got != "[↑↓] Select" {
			t.Fatalf("20x20 footer first row = %q", got)
		}
		if got := placeTrimmedLine(lines, 18); got != "[Enter] Choose" {
			t.Fatalf("20x20 footer second row = %q", got)
		}
		if got := placeTrimmedLine(lines, 19); got != "[Esc / q] Quit" {
			t.Fatalf("20x20 footer third row = %q", got)
		}
		if strings.TrimSpace(ansi.Strip(lines[16])) != "" {
			t.Fatalf("20x20 footer blank separator missing: %q", ansi.Strip(lines[16]))
		}
	})

	t.Run("width boundaries 39/38/37 two-line and 36 compact", func(t *testing.T) {
		for _, tc := range []struct {
			width  int
			indent int
		}{
			{39, 2},
			{38, 1},
			{37, 0},
		} {
			t.Run(fmt.Sprintf("%dx12 two-line", tc.width), func(t *testing.T) {
				m := placeModelForTest(places, tc.width, 12, 0, styles)
				raw := m.View().Content
				assertViewFits(t, ansi.Strip(raw), tc.width, 12)
				lines := placePlainLines(raw)
				if len(lines) != 12 {
					t.Fatalf("height = %d, want 12", len(lines))
				}
				if !strings.Contains(lines[3], "▸ Kastrup") || strings.Contains(lines[3], "ID 2619030") {
					t.Fatalf("width %d label line = %q", tc.width, lines[3])
				}
				const wantDetail = "55.63524, 12.64895 · ID 2619030"
				if got := strings.TrimSpace(lines[4]); got != wantDetail {
					t.Fatalf("width %d detail line = %q, want %q", tc.width, got, wantDetail)
				}
				wantIndent := 3 + tc.indent // frame margin 1 + surface padding 2 + label indent
				if got := len(lines[4]) - len(strings.TrimLeft(lines[4], " ")); got != wantIndent {
					t.Fatalf("width %d detail leading spaces = %d, want %d", tc.width, got, wantIndent)
				}
				if got := placeTrimmedLine(lines, 10); got != "[↑↓] Select   [Enter] Choose" {
					t.Fatalf("width %d footer first row = %q", tc.width, got)
				}
				if got := placeTrimmedLine(lines, 11); got != "[Esc / q] Quit" {
					t.Fatalf("width %d footer second row = %q", tc.width, got)
				}
			})
		}
		m := placeModelForTest(places, 36, 12, 0, styles)
		lines := placePlainLines(m.View().Content)
		if !strings.Contains(lines[3], "▸ ID 2619030") || !strings.Contains(lines[4], "ID 2619027") {
			t.Fatalf("36x12 boundary did not fall back to compact ID-first rows:\n%s", placePlainText(m.View().Content))
		}
	})

	t.Run("18x20 compact boundary keeps complete ID with marker", func(t *testing.T) {
		m := placeModelForTest(places, 18, 20, 0, styles)
		raw := m.View().Content
		assertViewFits(t, ansi.Strip(raw), 18, 20)
		lines := placePlainLines(raw)
		if len(lines) != 20 {
			t.Fatalf("height = %d, want 20", len(lines))
		}
		for i, loc := range places {
			if line := lines[3+i]; !strings.Contains(line, placeID(loc)) {
				t.Fatalf("18x20 row %d missing full ID %q: %q", i, placeID(loc), line)
			}
		}
		if !strings.Contains(lines[3], "▸ ID 2619030") {
			t.Fatalf("18x20 selected row missing marker/full ID: %q", lines[3])
		}
	})
}

func TestPlacePickerResponsiveLayoutAndScrolling(t *testing.T) {
	places := placePickerFixture()
	t.Run("normal sizes and footer anchoring", func(t *testing.T) {
		for _, size := range []struct{ width, height int }{{120, 32}, {80, 24}, {60, 18}, {38, 12}} {
			t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
				styles := newPaletteFor(Theme{id: "nord"})
				m := placeModelForTest(places, size.width, size.height, 0, styles)
				raw := m.View().Content
				assertViewFits(t, ansi.Strip(raw), size.width, size.height)
				plainLines := placePlainLines(raw)
				if len(plainLines) != size.height {
					t.Fatalf("height = %d, want %d", len(plainLines), size.height)
				}
				if got := strings.TrimSpace(placePlainLines(raw)[0]); got != "AEROLATCH / CHOOSE LOCATION" {
					t.Fatalf("header top = %q", got)
				}
				if !strings.Contains(ansi.Strip(raw), "▸ ") {
					t.Fatalf("selected marker missing:\n%s", ansi.Strip(raw))
				}
				last := placeTrimmedLine(plainLines, size.height-1)
				switch size.width {
				case 38:
					if last != "[Esc / q] Quit" {
						t.Fatalf("compact footer last row = %q", last)
					}
					if got := placeTrimmedLine(plainLines, size.height-2); got != "[↑↓] Select   [Enter] Choose" {
						t.Fatalf("compact footer first row = %q", got)
					}
					if strings.TrimSpace(ansi.Strip(plainLines[size.height-3])) != "" {
						t.Fatalf("compact footer missing blank separator: %q", ansi.Strip(plainLines[size.height-3]))
					}
				default:
					if last != "[↑↓] Select   [Enter] Choose   [Esc / q] Quit" {
						t.Fatalf("footer row = %q", last)
					}
					if strings.TrimSpace(ansi.Strip(plainLines[size.height-2])) != "" {
						t.Fatalf("footer missing blank separator: %q", ansi.Strip(plainLines[size.height-2]))
					}
				}
				plain := placePlainText(raw)
				if size.width >= 80 {
					for _, loc := range places {
						want := fmt.Sprintf("%s · %.5f, %.5f · ID %d", clean(loc.Label()), loc.Latitude, loc.Longitude, loc.ID)
						if !strings.Contains(plain, want) {
							t.Fatalf("%dx%d missing full location content %q:\n%s", size.width, size.height, want, plain)
						}
					}
					return
				}
				if size.width == 60 {
					for _, loc := range places {
						label := clean(loc.Label())
						detail := fmt.Sprintf("%.5f, %.5f · ID %d", loc.Latitude, loc.Longitude, loc.ID)
						if !strings.Contains(plain, label) || !strings.Contains(plain, detail) {
							t.Fatalf("60x%d missing two-line location %q / %q:\n%s", size.height, label, detail, plain)
						}
					}
					if strings.Contains(plain, "…") {
						t.Fatalf("60x%d two-line layout unexpectedly truncated:\n%s", size.height, plain)
					}
					return
				}
				for _, loc := range places[:3] {
					detail := fmt.Sprintf("%.5f, %.5f · ID %d", loc.Latitude, loc.Longitude, loc.ID)
					if !strings.Contains(plain, detail) {
						t.Fatalf("38x%d missing visible detail %q:\n%s", size.height, detail, plain)
					}
				}
				if !strings.Contains(plain, "…") {
					t.Fatalf("38x%d long label was not width-safe truncated:\n%s", size.height, plain)
				}
				if strings.Contains(plain, "ID 2619031") || strings.Contains(plain, "ID 2619032") {
					t.Fatalf("38x%d unexpectedly showed out-of-window rows:\n%s", size.height, plain)
				}
			})
		}
	})

	t.Run("long list keeps selected row visible", func(t *testing.T) {
		long := placePickerLongFixture(40)
		for _, size := range []struct{ width, height int }{{120, 32}, {60, 18}, {38, 12}} {
			t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
				styles := newPaletteFor(Theme{id: "nord"})
				m := placeModelForTest(long, size.width, size.height, 0, styles)
				for step := 0; step < 35; step++ {
					next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
					m = next.(placeModel)
					plain := placePlainText(m.View().Content)
					if strings.Count(plain, "▸") != 1 {
						t.Fatalf("step %d selected marker count = %d:\n%s", step, strings.Count(plain, "▸"), plain)
					}
					if !strings.Contains(plain, "▸ Kastrup") {
						t.Fatalf("step %d selected row not visible:\n%s", step, plain)
					}
					wantID := fmt.Sprintf("ID %d", long[m.index].ID)
					if !strings.Contains(plain, wantID) {
						t.Fatalf("step %d selected ID %q not visible:\n%s", step, wantID, plain)
					}
				}
				plain := placePlainText(m.View().Content)
				if strings.Contains(plain, "ID 1000") {
					t.Fatalf("scrolled view still shows first row:\n%s", plain)
				}
				next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyHome})
				_ = next
				// Home is not a picker binding; selection behavior remains unchanged.
				next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
				if got := next.(placeModel).index; got != 34 {
					t.Fatalf("up after scrolling selected index = %d, want 34", got)
				}
			})
		}
	})

	t.Run("narrow and short edge sizes stay safe", func(t *testing.T) {
		for _, size := range []struct{ width, height int }{{38, 8}, {20, 8}, {12, 6}, {10, 4}, {1, 4}, {60, 3}} {
			t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
				styles := newPaletteFor(Theme{id: "nord"})
				m := placeModelForTest(places, size.width, size.height, 0, styles)
				raw := m.View().Content
				lines := strings.Split(raw, "\n")
				if len(lines) != size.height {
					t.Fatalf("height = %d, want %d", len(lines), size.height)
				}
				for i, line := range lines {
					if got := ansi.StringWidth(ansi.Strip(line)); got > size.width {
						t.Fatalf("line %d width = %d exceeds %d: %q", i, got, size.width, ansi.Strip(line))
					}
				}
				assertPaintedViewport(t, raw, size.width, size.height)
			})
		}
	})

	t.Run("header width fallback and truncation", func(t *testing.T) {
		styles := newPaletteFor(Theme{id: "nord"})
		for _, tc := range []struct {
			width int
			want  string
		}{
			{20, "AEROLATCH"},
			{10, "AEROLAT…"},
		} {
			m := placeModelForTest(places, tc.width, 10, 0, styles)
			line := placeTrimmedLine(placePlainLines(m.View().Content), 0)
			if line != tc.want {
				t.Fatalf("width %d header = %q, want %q", tc.width, line, tc.want)
			}
			if strings.Contains(placePlainText(m.View().Content), "CHOOSE LOCATION") {
				t.Fatalf("width %d header retained overflowing suffix:\n%s", tc.width, placePlainText(m.View().Content))
			}
		}
	})
}
