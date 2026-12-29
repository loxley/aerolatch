package dashboard

import (
	"fmt"
	"image/color"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func colorHex(c color.Color) string {
	r, g, b, _ := c.RGBA()
	return fmt.Sprintf("#%02X%02X%02X", r>>8, g>>8, b>>8)
}

func TestThemeRegistryAndResolution(t *testing.T) {
	wantNames := []string{
		"auto",
		"catppuccin-latte", "catppuccin-frappe", "catppuccin-macchiato", "catppuccin-mocha",
		"tokyo-night", "nord", "gruvbox-dark", "gruvbox-light",
		"solarized-dark", "solarized-light", "dracula",
	}
	if got := ThemeNames(); strings.Join(got, ",") != strings.Join(wantNames, ",") {
		t.Fatalf("ThemeNames = %v, want %v", got, wantNames)
	}
	if got := (Theme{}).Name(); got != "auto" {
		t.Fatalf("zero Theme Name = %q", got)
	}
	for _, name := range wantNames {
		resolved, err := ResolveTheme("  " + strings.ToUpper(name) + "  ")
		if err != nil {
			t.Fatalf("ResolveTheme(%q): %v", name, err)
		}
		if resolved.Name() != name {
			t.Fatalf("ResolveTheme(%q) = %q, want %q", name, resolved.Name(), name)
		}
	}
	for _, input := range []string{"", "   "} {
		resolved, err := ResolveTheme(input)
		if err != nil || resolved.Name() != "auto" {
			t.Fatalf("ResolveTheme(%q) = %q, %v; want auto", input, resolved.Name(), err)
		}
	}
	_, err := ResolveTheme("not-a-theme")
	if err == nil || !strings.Contains(err.Error(), "not-a-theme") || !strings.Contains(err.Error(), "catppuccin-mocha") {
		t.Fatalf("unknown theme error = %v", err)
	}
	seen := map[string]bool{}
	for _, name := range wantNames[1:] {
		if seen[name] {
			t.Fatalf("duplicate theme %q", name)
		}
		seen[name] = true
		if _, ok := paletteDefinitions[name]; !ok {
			t.Fatalf("missing palette definition for %q", name)
		}
	}
	if len(paletteDefinitions) != len(wantNames)-1 {
		t.Fatalf("paletteDefinitions has %d entries, want %d", len(paletteDefinitions), len(wantNames)-1)
	}
}

func TestExplicitThemePalettesMeetContrastAndIgnoreColorFGBG(t *testing.T) {
	for _, name := range ThemeNames()[1:] {
		t.Run(name, func(t *testing.T) {
			t.Setenv("COLORFGBG", "0;15")
			light := newPaletteFor(Theme{id: name})
			t.Setenv("COLORFGBG", "15;0")
			dark := newPaletteFor(Theme{id: name})
			for _, field := range []string{"canvas", "surface", "surfaceSelected", "rule", "ink", "muted", "subtle", "accent", "brand", "good", "warn", "bad"} {
				a, b := colorHex(tokenByName(light, field)), colorHex(tokenByName(dark, field))
				if a == "" || a != b {
					t.Fatalf("%s token %s changed with COLORFGBG: %q vs %q", name, field, a, b)
				}
			}
			p := newPaletteFor(Theme{id: name})
			if !p.hasCanvas() {
				t.Fatal("explicit theme canvas disabled")
			}
			canvas := colorHex(p.tokens.canvas)
			surface := colorHex(p.tokens.surface)
			selected := colorHex(p.tokens.surfaceSelected)
			if canvas == surface || canvas == selected || surface == selected {
				t.Fatalf("canvas/surface/selected not distinct: %s %s %s", canvas, surface, selected)
			}
			if contrastRatio(surface, selected) < 1.18 || contrastRatio(canvas, surface) < 1.08 {
				t.Fatalf("surfaces insufficiently distinct: canvas/surface %.2f surface/selected %.2f", contrastRatio(canvas, surface), contrastRatio(surface, selected))
			}
			for _, token := range []string{"ink", "muted", "accent", "brand", "good", "warn", "bad"} {
				value := colorHex(tokenByName(p, token))
				for _, bg := range []string{canvas, surface} {
					if ratio := contrastRatio(value, bg); ratio < 4.5 {
						t.Fatalf("%s %s contrast %.2f against %s < 4.5", token, value, ratio, bg)
					}
				}
			}
			for _, token := range []string{"ink"} {
				value := colorHex(tokenByName(p, token))
				if ratio := contrastRatio(value, selected); ratio < 4.5 {
					t.Fatalf("ink contrast %.2f against selected < 4.5", ratio)
				}
			}
			for _, token := range []string{"muted", "accent"} {
				value := colorHex(tokenByName(p, token))
				if ratio := contrastRatio(value, selected); ratio < 3.5 {
					t.Fatalf("%s contrast %.2f against selected < 3.5", token, ratio)
				}
			}
			subtle := colorHex(p.tokens.subtle)
			for _, bg := range []string{canvas, surface} {
				if ratio := contrastRatio(subtle, bg); ratio < 3.0 {
					t.Fatalf("subtle contrast %.2f against %s < 3.0", ratio, bg)
				}
			}
			if colorHex(p.tokens.good) == colorHex(p.tokens.warn) || colorHex(p.tokens.warn) == colorHex(p.tokens.bad) || colorHex(p.tokens.good) == colorHex(p.tokens.bad) {
				t.Fatal("status colors are not distinct")
			}
			if got := p.surfaceTone(toneAccent, true).GetBackground(); colorHex(got) != surface {
				t.Fatalf("surfaceTone background = %v", got)
			}
			if got := p.selectedSurfaceTone(toneAccent, true).GetBackground(); colorHex(got) != selected {
				t.Fatalf("selectedSurfaceTone background = %v", got)
			}
			if p.border.GetForeground() != p.tokens.rule || p.title.GetForeground() != p.tokens.accent || p.dim.GetForeground() != p.tokens.muted {
				t.Fatal("explicit structural styles not derived from rule/accent/muted tokens")
			}
		})
	}
	t.Setenv("COLORFGBG", "15;0")
	if newPalette().hasCanvas() {
		t.Fatal("auto palette must not have canvas")
	}
	if newPaletteFor(Theme{}).hasCanvas() {
		t.Fatal("zero theme must resolve to auto without canvas")
	}
}

func tokenByName(p palette, name string) color.Color {
	switch name {
	case "canvas":
		return p.tokens.canvas
	case "surface":
		return p.tokens.surface
	case "surfaceSelected":
		return p.tokens.surfaceSelected
	case "rule":
		return p.tokens.rule
	case "ink":
		return p.tokens.ink
	case "muted":
		return p.tokens.muted
	case "subtle":
		return p.tokens.subtle
	case "accent":
		return p.tokens.accent
	case "brand":
		return p.tokens.brand
	case "good":
		return p.tokens.good
	case "warn":
		return p.tokens.warn
	case "bad":
		return p.tokens.bad
	}
	return nil
}

func trimmedStripped(view string) []string {
	lines := strings.Split(ansi.Strip(view), "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " ")
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func assertPaintedViewport(t *testing.T, view string, width, height int) {
	t.Helper()
	rawLines := strings.Split(view, "\n")
	if len(rawLines) != height {
		t.Fatalf("painted height = %d, want %d", len(rawLines), height)
	}
	for i, raw := range rawLines {
		if got := ansi.StringWidth(ansi.Strip(raw)); got != width {
			t.Fatalf("painted line %d width = %d, want %d", i, got, width)
		}
		_, bgs := lineBackgrounds(t, raw)
		if len(bgs) == 0 || len(bgs) > width {
			t.Fatalf("painted line %d has unexpected cell count %d for width %d", i, len(bgs), width)
		}
		for cell, bg := range bgs {
			if bg == "" {
				t.Fatalf("painted line %d cell %d has default background: %q", i, cell, ansi.Strip(raw))
			}
		}
	}
}

func TestExplicitThemeCanvasAcrossViews(t *testing.T) {
	at := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	theme, err := ResolveTheme("nord")
	if err != nil {
		t.Fatal(err)
	}
	styles := newPaletteFor(theme)
	for _, size := range []struct{ width, height int }{{120, 32}, {80, 24}, {60, 18}, {38, 12}} {
		t.Run(fmt.Sprintf("track/%dx%d", size.width, size.height), func(t *testing.T) {
			auto := newModel(fixture(at), 30*time.Second)
			auto = apply(auto, tea.WindowSizeMsg{Width: size.width, Height: size.height})
			auto = apply(auto, snapshotMsg(fixture(at)))
			explicit := newModelWithPalette(fixture(at), 30*time.Second, styles)
			explicit = apply(explicit, tea.WindowSizeMsg{Width: size.width, Height: size.height})
			explicit = apply(explicit, snapshotMsg(fixture(at)))
			assertPaintedViewport(t, explicit.View().Content, size.width, size.height)
			if a, b := strings.Join(trimmedStripped(auto.View().Content), "\n"), strings.Join(trimmedStripped(explicit.View().Content), "\n"); a != b {
				t.Fatalf("explicit track content changed:\nAUTO:\n%s\nEXPLICIT:\n%s", a, b)
			}
			autoRaw := auto.View().Content
			if !strings.Contains(autoRaw, "\x1b[48;2;") {
				// Auto may still use surfaces; ensure auto outer blank rows/default cells stay unpainted.
				if strings.Contains(autoRaw, colorHex(styles.tokens.canvas)) {
					t.Fatal("auto view leaked explicit canvas color")
				}
			}
		})
	}
	explicitAuto := newModelWithPalette(fixture(at), 30*time.Second, newPaletteFor(Theme{}))
	explicitAuto = apply(explicitAuto, tea.WindowSizeMsg{Width: 80, Height: 24})
	explicitAuto = apply(explicitAuto, snapshotMsg(fixture(at)))
	auto := newModel(fixture(at), 30*time.Second)
	auto = apply(auto, tea.WindowSizeMsg{Width: 80, Height: 24})
	auto = apply(auto, snapshotMsg(fixture(at)))
	if explicitAuto.View().Content != auto.View().Content {
		t.Fatal("zero theme is not byte-identical to auto")
	}

	for _, size := range []struct{ width, height int }{{120, 32}, {80, 24}, {60, 18}, {38, 14}} {
		t.Run(fmt.Sprintf("nearby/%dx%d", size.width, size.height), func(t *testing.T) {
			auto := newNearbyModel(richNearbySnapshot(at), 10*time.Second)
			auto = updateNearby(auto, tea.WindowSizeMsg{Width: size.width, Height: size.height})
			auto = updateNearby(auto, nearbyMsg(richNearbySnapshot(at)))
			explicit := newNearbyWithPalette(richNearbySnapshot(at), 10*time.Second, styles)
			explicit = updateNearby(explicit, tea.WindowSizeMsg{Width: size.width, Height: size.height})
			explicit = updateNearby(explicit, nearbyMsg(richNearbySnapshot(at)))
			raw := explicit.View().Content
			assertPaintedViewport(t, raw, size.width, size.height)
			if a, b := strings.Join(trimmedStripped(auto.View().Content), "\n"), strings.Join(trimmedStripped(raw), "\n"); a != b {
				t.Fatalf("explicit nearby content changed:\nAUTO:\n%s\nEXPLICIT:\n%s", a, b)
			}
			if size.width == 120 {
				selectedBG := colorHex(styles.tokens.surfaceSelected)
				found := false
				for _, line := range strings.Split(raw, "\n") {
					if !strings.Contains(ansi.Strip(line), "▸ SAS123") {
						continue
					}
					_, bgs := lineBackgrounds(t, line)
					for _, bg := range bgs {
						if strings.Contains(bg, fmt.Sprintf("2;%d;%d;%d", parseHexByte(selectedBG, 1), parseHexByte(selectedBG, 2), parseHexByte(selectedBG, 3))) {
							found = true
						}
					}
				}
				if !found {
					t.Fatal("selected-row surface background not preserved on canvas")
				}
			}
		})
	}

	for _, size := range []struct{ width, height int }{{37, 13}, {30, 10}} {
		t.Run(fmt.Sprintf("resize/%dx%d", size.width, size.height), func(t *testing.T) {
			m := newNearbyWithPalette(richNearbySnapshot(at), 10*time.Second, styles)
			m = updateNearby(m, nearbyMsg(richNearbySnapshot(at)))
			m = updateNearby(m, tea.WindowSizeMsg{Width: size.width, Height: size.height})
			assertPaintedViewport(t, m.View().Content, size.width, size.height)
			track := newModelWithPalette(fixture(at), 30*time.Second, styles)
			track = apply(track, snapshotMsg(fixture(at)))
			track = apply(track, tea.WindowSizeMsg{Width: size.width, Height: size.height})
			assertPaintedViewport(t, track.View().Content, size.width, size.height)
		})
	}

	t.Run("place picker", func(t *testing.T) {
		places := placePickerFixture()
		for _, size := range []struct{ width, height int }{{120, 32}, {80, 24}, {60, 18}, {38, 12}} {
			t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
				auto := placeModelForTest(places, size.width, size.height, 0, newPaletteFor(Theme{}))
				explicit := placeModelForTest(places, size.width, size.height, 0, styles)
				raw := explicit.View().Content
				assertPaintedViewport(t, raw, size.width, size.height)
				if a, b := strings.Join(trimmedStripped(auto.View().Content), "\n"), strings.Join(trimmedStripped(raw), "\n"); a != b {
					t.Fatalf("explicit place picker content changed:\nAUTO:\n%s\nEXPLICIT:\n%s", a, b)
				}
				// Selected row surface remains visible on the explicit canvas.
				selectedBG := colorHex(styles.tokens.surfaceSelected)
				found := false
				for _, line := range strings.Split(raw, "\n") {
					if !strings.Contains(ansi.Strip(line), "▸ Kastrup") {
						continue
					}
					_, bgs := lineBackgrounds(t, line)
					for _, bg := range bgs {
						if strings.Contains(bg, fmt.Sprintf("2;%d;%d;%d", parseHexByte(selectedBG, 1), parseHexByte(selectedBG, 2), parseHexByte(selectedBG, 3))) {
							found = true
						}
					}
				}
				if !found {
					t.Fatal("selected-row surface background not preserved on place picker canvas")
				}
			})
		}
	})
	t.Run("detail and replay", func(t *testing.T) {
		m := newModelWithPalette(fixture(at), 30*time.Second, styles)
		m = apply(m, tea.WindowSizeMsg{Width: 80, Height: 24})
		m = apply(m, snapshotMsg(fixture(at)))
		m.replay = true
		assertPaintedViewport(t, m.View().Content, 80, 24)
		m.showHelp = true
		assertPaintedViewport(t, m.View().Content, 80, 24)
		browser := browserModel{nearby: newNearbyWithPalette(richNearbySnapshot(at), 10*time.Second, styles), initial: richNearbySnapshot(at), interval: 10 * time.Second, generation: 1, detailMode: true}
		browser.nearby = updateNearby(browser.nearby, tea.WindowSizeMsg{Width: 80, Height: 24})
		browser.nearby = updateNearby(browser.nearby, nearbyMsg(richNearbySnapshot(at)))
		browser.detail = newModelWithPalette(fixture(at), 30*time.Second, styles)
		browser.detail.width, browser.detail.height = 80, 24
		browser.detail = apply(browser.detail, snapshotMsg(fixture(at)))
		assertPaintedViewport(t, browser.View().Content, 80, 24)
	})
	t.Run("safe dimensions and wide glyphs", func(t *testing.T) {
		if got := styles.paintCanvas("abc", 0, 10); got != "" {
			t.Fatalf("zero width canvas = %q", got)
		}
		if got := styles.paintCanvas("abc", 10, 0); got != "" {
			t.Fatalf("zero height canvas = %q", got)
		}
		got := styles.paintCanvas("界\x1b[1mwide\x1b[0m", 10, 2)
		if a, b := strings.Join(trimmedStripped(got), "\n"), "界wide"; !strings.HasPrefix(a, b) {
			t.Fatalf("wide glyph content lost: %q", ansi.Strip(got))
		}
		assertPaintedViewport(t, got, 10, 2)
	})
}

func parseHexByte(hex string, index int) int {
	var v int
	_, _ = fmt.Sscanf(hex[1+2*(index-1):1+2*index], "%02x", &v)
	return v
}

func TestCanvasPainterSGRAwarenessAndBounds(t *testing.T) {
	p := newPaletteFor(Theme{id: "dracula"})
	if p.hasCanvas() != true {
		t.Fatal("expected explicit canvas")
	}
	// Direct SGR state parsing branches: 16/bright colors, 256/truecolor,
	// attributes, resets, default colors, and malformed/truncated sequences.
	style := canvasStyle{}
	for _, code := range []int{30, 31, 32, 33, 34, 35, 36, 37, 90, 91, 92, 93, 94, 95, 96, 97} {
		parseCanvasSGR(strconv.Itoa(code), &style)
		if style.fg != strconv.Itoa(code) {
			t.Fatalf("foreground SGR %d = %+v", code, style)
		}
	}
	for _, code := range []int{40, 41, 42, 43, 44, 45, 46, 47, 100, 101, 102, 103, 104, 105, 106, 107} {
		parseCanvasSGR(strconv.Itoa(code), &style)
		if style.bg != strconv.Itoa(code) {
			t.Fatalf("background SGR %d = %+v", code, style)
		}
	}
	style = canvasStyle{}
	parseCanvasSGR("31;104", &style)
	if style.fg != "31" || style.bg != "104" {
		t.Fatalf("basic/bright SGR = %+v", style)
	}
	parseCanvasSGR("1;2;3;4", &style)
	if !style.bold || !style.faint || !style.italic || !style.under {
		t.Fatalf("attribute SGR = %+v", style)
	}
	parseCanvasSGR("22;23;24", &style)
	if style.bold || style.faint || style.italic || style.under {
		t.Fatalf("attribute reset SGR = %+v", style)
	}
	parseCanvasSGR("38;5;123;48;5;45", &style)
	if style.fg != "38;5;123" || style.bg != "48;5;45" {
		t.Fatalf("256-color SGR = %+v", style)
	}
	parseCanvasSGR("38;2;1;2;3;48;2;4;5;6", &style)
	if style.fg != "38;2;1;2;3" || style.bg != "48;2;4;5;6" {
		t.Fatalf("truecolor SGR = %+v", style)
	}
	parseCanvasSGR("39;49", &style)
	if style.fg != "" || style.bg != "" {
		t.Fatalf("default color SGR = %+v", style)
	}
	parseCanvasSGR("0", &style)
	if style != (canvasStyle{}) {
		t.Fatalf("reset SGR = %+v", style)
	}
	for _, params := range []string{"", "999", "38", "38;5", "38;x;1", "38;2;1", "48;9;1", "not-a-number;1", "1;38;5"} {
		copyStyle := canvasStyle{fg: "31", bg: "42", bold: true}
		parseCanvasSGR(params, &copyStyle)
	}
	canvasBG := sgrColor("48", p.tokens.canvas)
	canvasInk := sgrColor("38", p.tokens.ink)
	styled := "\x1b[31;44mR\x1b[38;5;12;48;5;17mG\x1b[38;2;1;2;3;48;2;4;5;6mT\x1b[0m" +
		"\x1b[1;2;3;4mA\x1b[22;23;24mB\x1b[39;49mD\x1b[?25h"
	line := p.paintCanvasLine(styled, 20, canvasBG, canvasInk)
	if a, b := strings.TrimRight(ansi.Strip(line), " "), "RGTABD"; a != b {
		t.Fatalf("styled text changed: %q, want %q", a, b)
	}
	if ansi.StringWidth(ansi.Strip(line)) != 20 {
		t.Fatalf("painted styled line width = %d", ansi.StringWidth(ansi.Strip(line)))
	}
	if !strings.Contains(line, "31;44") || !strings.Contains(line, "38;5;12;48;5;17") || !strings.Contains(line, "38;2;1;2;3;48;2;4;5;6") {
		t.Fatalf("styled SGR not preserved: %q", line)
	}
	if !strings.Contains(line, "1;2;3;4") {
		t.Fatalf("attribute SGR not preserved: %q", line)
	}
	surfaceLine := p.paintCanvasLine(p.surfaceTone(toneAccent, true).Render("S")+p.selectedSurfaceTone(toneAccent, true).Render("X"), 4, canvasBG, canvasInk)
	_, surfaceBgs := lineBackgrounds(t, surfaceLine)
	hexRGB := func(hex string) string {
		return fmt.Sprintf("2;%d;%d;%d", parseHexByte(hex, 1), parseHexByte(hex, 2), parseHexByte(hex, 3))
	}
	wantBgs := []string{"bg:" + hexRGB(colorHex(p.tokens.surface)), "bg:" + hexRGB(colorHex(p.tokens.surfaceSelected)), "bg:" + hexRGB(colorHex(p.tokens.canvas)), "bg:" + hexRGB(colorHex(p.tokens.canvas))}
	if strings.Join(surfaceBgs, ",") != strings.Join(wantBgs, ",") {
		t.Fatalf("surface/selection/canvas backgrounds = %v, want %v in %q", surfaceBgs, wantBgs, surfaceLine)
	}
	// Malformed/truncated/unknown escape sequences must not panic or drop visible text.
	for _, input := range []string{
		"ok\x1b[38;2;1mstill\x1b[\x1b[?25hdone",
		"ok\x1b]0;title\x07still\x1b]8;;url\x1b\\done",
		"okstill\x1b[31;5",
	} {
		malformed := p.paintCanvasLine(input, 24, canvasBG, canvasInk)
		stripped := ansi.Strip(malformed)
		if !strings.HasPrefix(stripped, "okstill") {
			t.Fatalf("malformed escapes lost text: %q from %q", stripped, input)
		}
		if strings.Contains(stripped, "?25h") || strings.Contains(stripped, "title") || strings.Contains(stripped, "url") {
			t.Fatalf("escape payload leaked: %q from %q", stripped, input)
		}
	}
	// Short/long lines and fewer/more lines than the viewport.
	short := p.paintCanvas("a\nlonger than four", 8, 3)
	assertPaintedViewport(t, short, 8, 3)
	if !strings.Contains(ansi.Strip(short), "a") || strings.Contains(ansi.Strip(short), "longer than four") {
		t.Fatalf("canvas bounds failed: %q", ansi.Strip(short))
	}
	more := p.paintCanvas("1\n2\n3\n4", 4, 2)
	assertPaintedViewport(t, more, 4, 2)
	if !strings.Contains(ansi.Strip(more), "1") || strings.Contains(ansi.Strip(more), "3") {
		t.Fatalf("extra lines not truncated: %q", ansi.Strip(more))
	}
	blank := p.paintCanvas("", 5, 2)
	assertPaintedViewport(t, blank, 5, 2)
	// Combined wide rune and combining mark remain intact.
	wide := p.paintCanvas("界e\u0301", 6, 1)
	if !strings.Contains(ansi.Strip(wide), "界") || !strings.Contains(ansi.Strip(wide), "e\u0301") {
		t.Fatalf("wide/combining content lost: %q", ansi.Strip(wide))
	}
	assertPaintedViewport(t, wide, 6, 1)
	truncatedWide := p.paintCanvas("界", 1, 1)
	if strings.Contains(ansi.Strip(truncatedWide), "界") || ansi.StringWidth(ansi.Strip(truncatedWide)) != 1 {
		t.Fatalf("wide glyph exceeding width = %q", ansi.Strip(truncatedWide))
	}
	assertPaintedViewport(t, truncatedWide, 1, 1)
}

func TestCanvasPainterPreservesTrailingCombiningMarks(t *testing.T) {
	p := newPaletteFor(Theme{id: "dracula"})
	canvasBG := sgrColor("48", p.tokens.canvas)
	canvasInk := sgrColor("38", p.tokens.ink)
	for _, tc := range []struct {
		name  string
		input string
		width int
		want  string
	}{
		{name: "single-cell base and combining mark", input: "e\u0301", width: 1, want: "e\u0301"},
		{name: "multiple combining marks", input: "e\u0301\u0302\u0303", width: 1, want: "e\u0301\u0302\u0303"},
		{name: "combining mark after SGR update", input: "e\x1b[31m\u0301", width: 1, want: "e\u0301"},
		{name: "combining mark after SGR reset", input: "e\x1b[31m\x1b[0m\u0301", width: 1, want: "e\u0301"},
		{name: "wide glyph with combining mark", input: "界\u0301", width: 2, want: "界\u0301"},
		{name: "full width with combining still truncates visible rune", input: "ab\u0301c", width: 2, want: "ab\u0301"},
		{name: "leading combining mark without previous cell", input: "\u0301a", width: 1, want: "a"},
		{name: "final cell combining mark after full width", input: "e\u0301x", width: 1, want: "e\u0301"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			line := p.paintCanvasLine(tc.input, tc.width, canvasBG, canvasInk)
			stripped := ansi.Strip(line)
			if got := strings.TrimRight(stripped, " "); got != tc.want {
				t.Fatalf("painted content = %q, want %q (raw %q)", got, tc.want, line)
			}
			if got := ansi.StringWidth(stripped); got != tc.width {
				t.Fatalf("painted width = %d, want %d (content %q)", got, tc.width, stripped)
			}
		})
	}
}

func TestNearbyHelpExplicitCanvas(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	p := newPaletteFor(Theme{id: "nord"})
	m := newNearbyWithPalette(richNearbySnapshot(now), 10*time.Second, p)
	m = updateNearby(m, nearbyMsg(richNearbySnapshot(now)))
	m = updateNearby(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	m = updateNearby(m, tea.KeyPressMsg{Code: '?', Text: "?"})
	view := m.View().Content
	assertPaintedViewport(t, view, 80, 24)
	if !strings.Contains(ansi.Strip(view), "NEARBY HELP") {
		t.Fatalf("nearby help missing: %s", ansi.Strip(view))
	}
}

func TestNearbyDetailBackRetainsExplicitPalette(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	p := newPaletteFor(Theme{id: "dracula"})
	s := nearbyFixture(now)
	m := browserModel{nearby: newNearbyWithPalette(s, 10*time.Second, p), initial: s,
		interval: 10 * time.Second, generation: 1, transition: func(browserRequest) tea.Cmd { return nil }}
	update := func(msg tea.Msg) {
		next, _ := m.Update(msg)
		m = next.(browserModel)
	}
	update(nearbyMsg(s))
	update(tea.WindowSizeMsg{Width: 80, Height: 24})
	update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !m.detailMode || !m.detail.styles.hasCanvas() {
		t.Fatal("detail did not retain explicit palette canvas")
	}
	if colorHex(m.detail.styles.tokens.canvas) != colorHex(p.tokens.canvas) {
		t.Fatal("detail canvas token changed")
	}
	update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.detailMode || !m.nearby.styles.hasCanvas() || colorHex(m.nearby.styles.tokens.canvas) != colorHex(p.tokens.canvas) {
		t.Fatal("nearby palette was not retained after returning from detail")
	}
	if !strings.Contains(m.View().Content, "\x1b[") {
		t.Fatal("returned nearby view is not themed")
	}
}

func TestNewPaletteForUnknownInternalThemeFallsBackToAuto(t *testing.T) {
	t.Setenv("COLORFGBG", "15;0")
	fallback := newPaletteFor(Theme{id: "internal-unknown"})
	auto := newPalette()
	if fallback.hasCanvas() {
		t.Fatal("unknown internal theme fallback must not enable canvas")
	}
	for _, token := range []string{"surface", "surfaceSelected", "rule", "ink", "muted", "subtle", "accent", "brand", "good", "warn", "bad"} {
		if colorHex(tokenByName(fallback, token)) != colorHex(tokenByName(auto, token)) {
			t.Fatalf("fallback token %s differs from auto", token)
		}
	}
}
