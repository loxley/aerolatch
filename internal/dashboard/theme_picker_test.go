package dashboard

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"aerolatch/internal/flight"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type fakeThemePersister struct {
	saved   []string
	err     error
	savedCh chan string
}

func (f *fakeThemePersister) SaveTheme(theme string) error {
	if f.err != nil {
		return f.err
	}
	f.saved = append(f.saved, theme)
	if f.savedCh != nil {
		f.savedCh <- theme
	}
	return nil
}

func pickerKeyT() tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: 'T', Text: "T"}
}

func pickerKeyEnter() tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: tea.KeyEnter}
}

func pickerKeyEsc() tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: tea.KeyEsc}
}

func pickerKeyRune(r rune) tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: r, Text: string(r)}
}

func pickerIsQuit(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	_, ok := cmd().(tea.QuitMsg)
	return ok
}

func TestThemeCatalogMetadataAndCustomCatalogFallback(t *testing.T) {
	catalog := BuiltInThemeCatalog()
	entries := catalog.Entries()
	if len(entries) != 12 {
		t.Fatalf("catalog entries = %d, want 12", len(entries))
	}
	want := []struct {
		id, label string
		class     ThemeClass
	}{
		{"auto", "Auto", ThemeClassAdaptive},
		{"catppuccin-latte", "Catppuccin Latte", ThemeClassLight},
		{"catppuccin-frappe", "Catppuccin Frappé", ThemeClassDark},
		{"catppuccin-macchiato", "Catppuccin Macchiato", ThemeClassDark},
		{"catppuccin-mocha", "Catppuccin Mocha", ThemeClassDark},
		{"tokyo-night", "Tokyo Night", ThemeClassDark},
		{"nord", "Nord", ThemeClassDark},
		{"gruvbox-dark", "Gruvbox Dark", ThemeClassDark},
		{"gruvbox-light", "Gruvbox Light", ThemeClassLight},
		{"solarized-dark", "Solarized Dark", ThemeClassDark},
		{"solarized-light", "Solarized Light", ThemeClassLight},
		{"dracula", "Dracula", ThemeClassDark},
	}
	for i, tc := range want {
		entry := entries[i]
		if entry.ID != tc.id || entry.Label != tc.label || entry.Classification != tc.class || entry.Source != ThemeSourceBuiltIn {
			t.Fatalf("entry %d = %+v, want id=%q label=%q class=%q", i, entry, tc.id, tc.label, tc.class)
		}
		if entry.ID == "auto" {
			if entry.Palette != (ThemePalette{}) {
				t.Fatalf("auto palette definition = %+v, want zero", entry.Palette)
			}
		} else if entry.Palette.Canvas == "" || entry.Palette.Surface == "" || entry.Palette.Accent == "" || entry.Palette.Good == "" || entry.Palette.Warn == "" || entry.Palette.Bad == "" {
			t.Fatalf("entry %q missing palette definition: %+v", entry.ID, entry.Palette)
		}
	}
	entries[0].Label = "mutated"
	if got := BuiltInThemeCatalog().Entries()[0].Label; got != "Auto" {
		t.Fatalf("catalog entry slice not defensive: %q", got)
	}
	if _, ok := catalog.Lookup("missing"); ok {
		t.Fatal("Lookup found missing theme")
	}
	resolved, err := catalog.ResolveTheme("  DRACULA ")
	if err != nil || resolved.Name() != "dracula" {
		t.Fatalf("catalog resolve = %q, %v", resolved.Name(), err)
	}
	if _, err := catalog.ResolveTheme("future-theme"); err == nil {
		t.Fatal("unknown custom theme resolved without custom catalog")
	}

	customPalette := paletteDefinitions["dracula"]
	customPalette.Canvas = "#010203"
	customPalette.Surface = "#040506"
	customPalette.Accent = "#070809"
	custom, err := NewThemeCatalog([]ThemeEntry{
		{ID: "auto", Label: "Auto", Classification: ThemeClassAdaptive, Source: ThemeSourceBuiltIn},
		{ID: "custom-mono", Label: "Custom Mono", Classification: ThemeClassDark, Palette: customPalette, Source: ThemeSource("custom")},
	})
	if err != nil {
		t.Fatal(err)
	}
	resolved, err = custom.ResolveTheme("CUSTOM-MONO")
	if err != nil || resolved.Name() != "custom-mono" {
		t.Fatalf("custom resolve = %q, %v", resolved.Name(), err)
	}
	p := newPaletteForCatalog(resolved, custom)
	if colorHex(p.tokens.canvas) != "#010203" || colorHex(p.tokens.surface) != "#040506" || colorHex(p.tokens.accent) != "#070809" {
		t.Fatalf("custom palette not used: canvas=%s surface=%s accent=%s", colorHex(p.tokens.canvas), colorHex(p.tokens.surface), colorHex(p.tokens.accent))
	}
	if fallback := newPaletteForCatalog(resolved, nil); fallback.tokens.canvas != nil {
		t.Fatalf("unknown theme with nil catalog did not fall back to auto: %s", colorHex(fallback.tokens.canvas))
	}
	if fallback := newPaletteForCatalog(Theme{id: "dracula"}, nil); colorHex(fallback.tokens.canvas) != "#282A36" {
		t.Fatalf("nil catalog did not fall back to built-in dracula palette: %s", colorHex(fallback.tokens.canvas))
	}
	if _, err := NewThemeCatalog(nil); err == nil {
		t.Fatal("empty catalog accepted")
	}
	if _, err := NewThemeCatalog([]ThemeEntry{{ID: "same"}, {ID: "same"}}); err == nil {
		t.Fatal("duplicate catalog IDs accepted")
	}
}

func TestThemePickerPreviewUsesMetricSparklines(t *testing.T) {
	entry, ok := BuiltInThemeCatalog().Lookup("dracula")
	if !ok {
		t.Fatal("missing dracula entry")
	}
	for _, tc := range []struct {
		name    string
		width   int
		compact bool
	}{
		{name: "wide card", width: 30, compact: false},
		{name: "compact row", width: 58, compact: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cards := pickerPreviewMetricCards(tc.width, tc.compact)
			if len(cards) != 2 {
				t.Fatalf("preview cards = %d, want 2", len(cards))
			}
			altitude, speed := cards[0], cards[1]
			if altitude.Label != "Altitude" || altitude.Value != "32,000 ft" ||
				speed.Label != "Ground Speed" || speed.Value != "412 kt" {
				t.Fatalf("preview labels/values = %+v / %+v", altitude, speed)
			}
			if altitude.Caption != "" || speed.Caption != "" {
				t.Fatalf("repeated preview captions returned: %+v / %+v", altitude, speed)
			}
			if altitude.Tone != toneNeutral || speed.Tone != toneNeutral {
				t.Fatalf("value tones = %v / %v, want neutral", altitude.Tone, speed.Tone)
			}
			if altitude.VisualTone != toneGood || speed.VisualTone != toneAccent {
				t.Fatalf("sparkline tones = %v / %v, want good / accent", altitude.VisualTone, speed.VisualTone)
			}
			expectedSpark := surfaceContentWidth(tc.width)
			if tc.compact {
				columns := fitMetricRowColumns(surfaceContentWidth(tc.width), []metricRowColumnText{
					{label: "Altitude", value: "32,000 ft"},
					{label: "Ground Speed", value: "412 kt"},
				})
				expectedSpark = columns.spark
				if !altitude.FixedColumns || !speed.FixedColumns ||
					altitude.LabelWidth != columns.label || speed.LabelWidth != columns.label ||
					altitude.ValueWidth != columns.value || speed.ValueWidth != columns.value {
					t.Fatalf("compact rows do not share fixed columns: %+v / %+v", altitude, speed)
				}
			}
			for _, card := range cards {
				if card.Visual == "" || strings.Contains(card.Visual, "preview") {
					t.Fatalf("%s visual = %q", card.Label, card.Visual)
				}
				if got := ansi.StringWidth(card.Visual); got != expectedSpark {
					t.Fatalf("%s sparkline width = %d, want %d", card.Label, got, expectedSpark)
				}
				widths := sparklineRunWidths(card.Visual)
				if len(widths) != 1 || widths[0] != expectedSpark {
					t.Fatalf("%s sparkline runs = %v, want [%d]", card.Label, widths, expectedSpark)
				}
			}

			lines := pickerPreviewLines(entry, tc.width, tc.compact)
			stripped := ansi.Strip(strings.Join(lines, "\n"))
			if strings.Contains(stripped, "preview") {
				t.Fatalf("preview lines retain repeated lowercase preview caption:\n%s", stripped)
			}
			for _, want := range []string{"PREVIEW", "SAMPLE", "ALTITUDE", "32,000 ft", "GROUND SPEED", "412 kt", "GOOD", "WARN", "BAD"} {
				if !strings.Contains(stripped, want) {
					t.Fatalf("preview lines missing %q:\n%s", want, stripped)
				}
			}
			sparkLines := 0
			for _, line := range lines {
				plain := ansi.Strip(line)
				if got := ansi.StringWidth(plain); got != tc.width {
					t.Fatalf("preview line width = %d, want %d: %q", got, tc.width, plain)
				}
				if len(sparklineRunWidths(plain)) > 0 {
					sparkLines++
				}
			}
			if sparkLines != 2 {
				t.Fatalf("preview sparkline lines = %d, want 2:\n%s", sparkLines, stripped)
			}
		})
	}
}

func TestThemePickerSaveFailureShowsReasonAtSupportedWidths(t *testing.T) {
	at := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	longRoot := "/tmp/" + strings.Repeat("long-config-directory-segment-", 8)
	longPath := longRoot + "/config.json"
	for _, failure := range []struct {
		name string
		err  error
	}{
		{name: "path error", err: &os.PathError{Op: "open", Path: longPath, Err: os.ErrPermission}},
		{name: "link error", err: &os.LinkError{Op: "rename", Old: longRoot + "/.config-123.tmp", New: longPath, Err: os.ErrPermission}},
		{name: "normalized write context", err: errors.New("create temporary config: permission denied")},
	} {
		for _, size := range []struct {
			width, height int
		}{{80, 24}, {60, 18}} {
			t.Run(fmt.Sprintf("%s/%dx%d", failure.name, size.width, size.height), func(t *testing.T) {
				persister := &fakeThemePersister{err: failure.err}
				m := newModelWithTheme(fixture(at), 30*time.Second, Theme{id: "nord"}, BuiltInThemeCatalog(), persister)
				m = apply(m, tea.WindowSizeMsg{Width: size.width, Height: size.height})
				m = apply(m, snapshotMsg(fixture(at)))
				m = apply(m, pickerKeyT())
				m = apply(m, pickerKeyEnter())
				if !m.themeState.picker.open || m.themeState.applied.Name() != "nord" {
					t.Fatalf("failure state: open=%v applied=%q", m.themeState.picker.open, m.themeState.applied.Name())
				}
				view := ansi.Strip(m.View().Content)
				assertViewFits(t, view, size.width, size.height)
				for _, want := range []string{"permission denied", "[Enter] Retry", "[Esc] Cancel", "Applied: Nord", "Preview: Nord (same)"} {
					if !strings.Contains(view, want) {
						t.Fatalf("%dx%d save failure missing %q:\n%s", size.width, size.height, want, view)
					}
				}
				if strings.Contains(view, "long-config-directory-segment-") || strings.Contains(view, longPath) {
					t.Fatalf("%dx%d save failure leaked long path:\n%s", size.width, size.height, view)
				}
				if m.themeState.picker.err == "" {
					t.Fatal("picker error missing")
				}
			})
		}
	}
}

func TestThemePickerCompactKeyHintsUseEnterSave(t *testing.T) {
	p := newPaletteFor(Theme{id: "nord"})
	wideLines := pickerKeyLines(78, p)
	if len(wideLines) != 1 {
		t.Fatalf("wide key hint lines = %d, want 1", len(wideLines))
	}
	wide := strings.TrimSpace(ansi.Strip(wideLines[0]))
	wantWide := "[↑↓] Preview   [Enter] Apply & Save   [Esc] Cancel   [q] Quit"
	if wide != wantWide {
		t.Fatalf("wide key hint = %q, want %q", wide, wantWide)
	}
	for _, width := range []int{58, 45, 36, 28} {
		lines := pickerKeyLines(width, p)
		if len(lines) == 0 {
			t.Fatalf("%d-column picker returned no key hints", width)
		}
		for _, rendered := range lines {
			if got := ansi.StringWidth(rendered); got > width {
				t.Fatalf("picker key hint width = %d, limit %d: %q", got, width, ansi.Strip(rendered))
			}
			if strings.Contains(ansi.Strip(rendered), "…") {
				t.Fatalf("%d-column picker key hint was ellipsized: %q", width, ansi.Strip(rendered))
			}
		}
		text := ansi.Strip(strings.Join(lines, "\n"))
		if width >= 58 {
			if !strings.Contains(text, "[Enter] Save") || strings.Contains(text, "Apply") || !strings.Contains(text, "[q] Quit") {
				t.Fatalf("%d-column compact key hint = %q", width, text)
			}
		}
	}
	minimum := pickerKeyLines(36, p)
	if len(minimum) != 2 {
		t.Fatalf("minimum-width picker key lines = %d, want 2: %q", len(minimum), minimum)
	}
	minText := ansi.Strip(strings.Join(minimum, "\n"))
	for _, want := range []string{"[↑↓] Preview", "[Enter] Save", "[Esc] Cancel", "[q] Quit"} {
		if !strings.Contains(minText, want) {
			t.Fatalf("minimum-width picker hints missing %q: %q", want, minText)
		}
	}
	for _, line := range minimum {
		if ansi.StringWidth(line) > 36 || strings.Contains(ansi.Strip(line), "…") {
			t.Fatalf("minimum-width picker hint overflowed: %q", ansi.Strip(line))
		}
	}
}

func TestThemePickerTrackPreviewApplyCancelAndBlockedKeys(t *testing.T) {
	at := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	persister := &fakeThemePersister{}
	m := newModelWithTheme(fixture(at), 30*time.Second, Theme{id: "dracula"}, BuiltInThemeCatalog(), persister)
	m = apply(m, tea.WindowSizeMsg{Width: 120, Height: 32})
	m = apply(m, snapshotMsg(fixture(at)))
	m = apply(m, pickerKeyT())
	if !m.themeState.picker.open {
		t.Fatal("T did not open picker")
	}
	view := ansi.Strip(m.View().Content)
	for _, want := range []string{"THEME PICKER", "Applied: Dracula", "Preview: Dracula (same)", "Auto", "Catppuccin", "Dracula", "PREVIEW", "SAMPLE", "ALTITUDE", "32,000 ft", "GROUND SPEED", "412 kt", "GOOD", "WARN", "BAD"} {
		if !strings.Contains(view, want) {
			t.Fatalf("picker view missing %q:\n%s", want, view)
		}
	}
	if !strings.Contains(view, "▸◆") && !strings.Contains(view, "◆▸") {
		t.Fatalf("same applied/preview row lacks markers:\n%s", view)
	}
	assertPaintedViewport(t, m.View().Content, 120, 32)

	// j/k move and live-preview the candidate across the whole model.
	m = apply(m, pickerKeyRune('k'))
	if got := m.themeState.previewTheme().Name(); got != "solarized-light" {
		t.Fatalf("preview after k = %q, want solarized-light", got)
	}
	if got := colorHex(m.styles.tokens.canvas); got != colorHex(newPaletteFor(Theme{id: "solarized-light"}).tokens.canvas) {
		t.Fatalf("preview canvas = %s", got)
	}
	view = ansi.Strip(m.View().Content)
	for _, want := range []string{"Applied: Dracula", "Preview: Solarized Light", "applied", "preview"} {
		if !strings.Contains(view, want) {
			t.Fatalf("different applied/preview missing %q:\n%s", want, view)
		}
	}
	// Blocked keys while open: T, ?, r, w.
	preview := m.themeState.previewTheme()
	for _, key := range []tea.KeyPressMsg{pickerKeyT(), pickerKeyRune('?'), pickerKeyRune('r'), pickerKeyRune('w')} {
		m = apply(m, key)
		if !m.themeState.picker.open || m.themeState.previewTheme() != preview || m.showHelp {
			t.Fatalf("blocked key %q changed picker state", key.String())
		}
	}
	// Cancel restores the applied theme without writing config.
	m = apply(m, pickerKeyEsc())
	if m.themeState.picker.open {
		t.Fatal("Escape did not close picker")
	}
	if got := m.themeState.applied.Name(); got != "dracula" {
		t.Fatalf("Escape changed applied theme to %q", got)
	}
	if len(persister.saved) != 0 {
		t.Fatalf("Escape wrote config: %v", persister.saved)
	}
	if got := colorHex(m.styles.tokens.canvas); got != colorHex(newPaletteFor(Theme{id: "dracula"}).tokens.canvas) {
		t.Fatalf("Escape did not restore applied palette: %s", got)
	}

	// Enter applies and persists the previewed candidate.
	m = apply(m, pickerKeyT())
	m = apply(m, pickerKeyRune('k'))
	m = apply(m, pickerKeyEnter())
	if m.themeState.picker.open {
		t.Fatal("successful Enter did not close picker")
	}
	if got := m.themeState.applied.Name(); got != "solarized-light" {
		t.Fatalf("applied after Enter = %q", got)
	}
	if len(persister.saved) != 1 || persister.saved[0] != "solarized-light" {
		t.Fatalf("persisted = %v", persister.saved)
	}
	if got := colorHex(m.styles.tokens.canvas); got != colorHex(newPaletteFor(Theme{id: "solarized-light"}).tokens.canvas) {
		t.Fatalf("applied palette after Enter = %s", got)
	}
	if strings.Contains(ansi.Strip(m.View().Content), "THEME PICKER") {
		t.Fatal("picker body remained after Enter")
	}

	// Save failure stays open with sanitized error, keeps preview/applied, and Enter retries.
	persister.err = errors.New("permission denied\x1b[31m")
	m = apply(m, pickerKeyT())
	m = apply(m, pickerKeyRune('k'))
	m = apply(m, pickerKeyRune('k'))
	m = apply(m, pickerKeyEnter())
	if !m.themeState.picker.open {
		t.Fatal("save failure closed picker")
	}
	if got := m.themeState.applied.Name(); got != "solarized-light" {
		t.Fatalf("failed save changed applied theme: %q", got)
	}
	if got := m.themeState.previewTheme().Name(); got != "gruvbox-light" {
		t.Fatalf("failed save changed preview: %q", got)
	}
	rawView := m.View().Content
	if strings.Contains(rawView, "\x1b[31m") {
		t.Fatalf("save failure error leaked injected escape sequence:\n%q", rawView)
	}
	view = ansi.Strip(rawView)
	if !strings.Contains(view, "Could not save config: permission denied") || !strings.Contains(view, "[Enter] Retry") {
		t.Fatalf("save failure error not clear/sanitized:\n%s", view)
	}
	persister.err = nil
	m = apply(m, pickerKeyEnter())
	if m.themeState.picker.open || m.themeState.applied.Name() != "gruvbox-light" {
		t.Fatalf("retry did not apply: open=%v applied=%q", m.themeState.picker.open, m.themeState.applied.Name())
	}
	if len(persister.saved) != 2 || persister.saved[1] != "gruvbox-light" {
		t.Fatalf("retry persisted = %v", persister.saved)
	}

	// q still quits while picker open.
	m = apply(m, pickerKeyT())
	updated, cmd := m.Update(pickerKeyRune('q'))
	if !pickerIsQuit(cmd) {
		t.Fatalf("q while picker open did not quit: cmd=%v model=%+v", cmd, updated)
	}
}

func TestThemePickerNearbyDetailPropagationAndResize(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	persister := &fakeThemePersister{}
	state := newThemeState(Theme{id: "nord"}, BuiltInThemeCatalog(), persister)
	nearby := newNearbyWithThemeState(richNearbySnapshot(now), 10*time.Second, state, newPaletteFor(Theme{id: "nord"}))
	browser := browserModel{nearby: nearby, initial: richNearbySnapshot(now), interval: 10 * time.Second, generation: 1,
		transition: func(browserRequest) tea.Cmd { return nil }}
	updateBrowser := func(msg tea.Msg) {
		next, _ := browser.Update(msg)
		browser = next.(browserModel)
	}
	updateBrowser(tea.WindowSizeMsg{Width: 120, Height: 32})
	updateBrowser(nearbyMsg(richNearbySnapshot(now)))

	// Open nearby picker, preview, apply solarized-light, then enter detail.
	updateBrowser(pickerKeyT())
	for i := 0; i < 4; i++ {
		updateBrowser(pickerKeyRune('j'))
	}
	if browser.nearby.themeState.previewTheme().Name() != "solarized-light" {
		t.Fatalf("nearby preview = %q", browser.nearby.themeState.previewTheme().Name())
	}
	updateBrowser(pickerKeyEnter())
	if browser.nearby.themeState.applied.Name() != "solarized-light" || len(persister.saved) != 1 {
		t.Fatalf("nearby apply = %q saved=%v", browser.nearby.themeState.applied.Name(), persister.saved)
	}
	updateBrowser(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !browser.detailMode {
		t.Fatal("Enter did not open nearby detail")
	}
	if browser.detail.themeState.applied.Name() != "solarized-light" || colorHex(browser.detail.styles.tokens.canvas) != colorHex(newPaletteFor(Theme{id: "solarized-light"}).tokens.canvas) {
		t.Fatalf("detail did not inherit theme: %q", browser.detail.themeState.applied.Name())
	}
	// Change theme in detail, then Esc return must recreate nearby with it.
	updateBrowser(pickerKeyT())
	for i := 0; i < 2; i++ {
		updateBrowser(pickerKeyRune('k'))
	}
	updateBrowser(pickerKeyEnter())
	if browser.detail.themeState.applied.Name() != "gruvbox-light" {
		t.Fatalf("detail applied = %q", browser.detail.themeState.applied.Name())
	}
	// Blocked Esc while detail picker is open must cancel, not return.
	updateBrowser(pickerKeyT())
	updateBrowser(pickerKeyEsc())
	if !browser.detailMode || browser.detail.themeState.picker.open {
		t.Fatal("Esc while detail picker open returned or left picker open")
	}
	updateBrowser(pickerKeyEsc())
	if browser.detailMode {
		t.Fatal("Esc did not return from detail")
	}
	if browser.nearby.themeState.applied.Name() != "gruvbox-light" || colorHex(browser.nearby.styles.tokens.canvas) != colorHex(newPaletteFor(Theme{id: "gruvbox-light"}).tokens.canvas) {
		t.Fatalf("returned nearby theme = %q canvas=%s", browser.nearby.themeState.applied.Name(), colorHex(browser.nearby.styles.tokens.canvas))
	}

	// Picker state survives resizes and fits the supported layouts.
	for _, size := range []struct{ width, height int }{{120, 32}, {80, 24}, {60, 18}, {38, 14}} {
		updateBrowser(tea.WindowSizeMsg{Width: size.width, Height: size.height})
		updateBrowser(pickerKeyT())
		for i := 0; i < 4; i++ {
			updateBrowser(pickerKeyRune('j'))
		}
		view := ansi.Strip(browser.View().Content)
		assertNearbyFits(t, view, size.width, size.height)
		for _, want := range []string{"THEME PICKER", "Applied:", "Preview:"} {
			if !strings.Contains(view, want) {
				t.Fatalf("%dx%d picker missing %q:\n%s", size.width, size.height, want, view)
			}
		}
		if size.width == 120 || size.width == 80 {
			for _, want := range []string{"PREVIEW", "32,000 ft", "412 kt"} {
				if !strings.Contains(view, want) {
					t.Fatalf("%dx%d picker missing preview %q:\n%s", size.width, size.height, want, view)
				}
			}
		} else if strings.Contains(view, "32,000 ft") {
			t.Fatalf("%dx%d unexpectedly showed preview card:\n%s", size.width, size.height, view)
		}
		if size.height == 18 {
			if !strings.Contains(view, "/12") || !strings.Contains(view, "Dracula") {
				t.Fatalf("60x18 scrolling picker missing range/visible selection:\n%s", view)
			}
		}
		updateBrowser(pickerKeyEsc())
	}
}

func TestThemePickerTrackLayoutsScrollAndMinimumPrompt(t *testing.T) {
	at := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	persister := &fakeThemePersister{}
	base := newModelWithTheme(fixture(at), 30*time.Second, Theme{id: "nord"}, BuiltInThemeCatalog(), persister)
	base = apply(base, snapshotMsg(fixture(at)))

	for _, size := range []struct {
		width, height int
		preview       bool
	}{
		{38, 12, false},
		{38, 24, false},
		{60, 18, false},
		{60, 24, true},
		{80, 24, true},
		{120, 32, true},
	} {
		t.Run(strings.ReplaceAll(strings.TrimSpace(time.Duration(size.width).String()), "ns", ""), func(t *testing.T) {
			m := base
			m = apply(m, tea.WindowSizeMsg{Width: size.width, Height: size.height})
			m = apply(m, pickerKeyT())
			for i := 0; i < 8; i++ {
				m = apply(m, pickerKeyRune('j'))
			}
			view := m.View().Content
			stripped := ansi.Strip(view)
			assertViewFits(t, stripped, size.width, size.height)
			for _, want := range []string{"THEME PICKER", "Applied:", "Preview:", "Themes ", "/12"} {
				if !strings.Contains(stripped, want) {
					t.Fatalf("%dx%d picker missing %q:\n%s", size.width, size.height, want, stripped)
				}
			}
			if !strings.Contains(stripped, "Dracula") || !strings.Contains(stripped, "▸") {
				t.Fatalf("%dx%d picker lost selection marker:\n%s", size.width, size.height, stripped)
			}
			if size.height != 12 && !strings.Contains(stripped, "◆") {
				t.Fatalf("%dx%d picker lost applied marker:\n%s", size.width, size.height, stripped)
			}
			if size.preview {
				for _, want := range []string{"PREVIEW", "32,000 ft", "412 kt", "GOOD", "WARN", "BAD"} {
					if !strings.Contains(stripped, want) {
						t.Fatalf("%dx%d picker missing preview %q:\n%s", size.width, size.height, want, stripped)
					}
				}
			} else if strings.Contains(stripped, "32,000 ft") {
				t.Fatalf("%dx%d unexpectedly showed preview card:\n%s", size.width, size.height, stripped)
			}
			// Explicit palette preview fills the entire viewport.
			assertPaintedViewport(t, view, size.width, size.height)
		})
	}

	if help := base.help(100); !strings.Contains(help, "[T] Choose, preview, and save TUI theme") {
		t.Fatalf("track help missing theme key guidance:\n%s", help)
	}

	// Minimum-size prompt takes precedence while picker state is retained.
	m := base
	m = apply(m, tea.WindowSizeMsg{Width: 120, Height: 32})
	m = apply(m, pickerKeyT())
	m = apply(m, pickerKeyRune('k'))
	m = apply(m, tea.WindowSizeMsg{Width: 30, Height: 10})
	prompt := ansi.Strip(m.View().Content)
	if !strings.Contains(prompt, "Resize terminal to at least 38") || strings.Contains(prompt, "THEME PICKER") {
		t.Fatalf("minimum-size prompt wrong:\n%s", prompt)
	}
	m = apply(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	if !m.themeState.picker.open || m.themeState.previewTheme().Name() != "tokyo-night" {
		t.Fatalf("picker state lost across resize: open=%v preview=%q", m.themeState.picker.open, m.themeState.previewTheme().Name())
	}
}

func TestThemePickerHelpClosesFirstAndCustomCatalogInjection(t *testing.T) {
	at := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	customPalette := paletteDefinitions["dracula"]
	customPalette.Canvas = "#010203"
	catalog, err := NewThemeCatalog([]ThemeEntry{
		{ID: "auto", Label: "Auto", Classification: ThemeClassAdaptive, Source: ThemeSourceBuiltIn},
		{ID: "custom-mono", Label: "Custom Mono", Classification: ThemeClassDark, Palette: customPalette, Source: ThemeSource("custom")},
	})
	if err != nil {
		t.Fatal(err)
	}
	m := newModelWithTheme(fixture(at), 30*time.Second, Theme{id: "custom-mono"}, catalog, nil)
	m = apply(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	m = apply(m, snapshotMsg(fixture(at)))
	m = apply(m, pickerKeyRune('?'))
	if !m.showHelp {
		t.Fatal("help did not open")
	}
	m = apply(m, pickerKeyT())
	if m.showHelp || !m.themeState.picker.open {
		t.Fatalf("T with help open: help=%v picker=%v", m.showHelp, m.themeState.picker.open)
	}
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "Custom Mono") || !strings.Contains(view, "Custom Mono (same)") {
		t.Fatalf("custom catalog not displayed:\n%s", view)
	}
	if colorHex(m.styles.tokens.canvas) != "#010203" {
		t.Fatalf("custom palette canvas = %s", colorHex(m.styles.tokens.canvas))
	}
	// Asset-free pure model view with picker open still uses custom catalog.
	m = apply(m, pickerKeyEsc())
	if m.themeState.picker.open || m.themeState.applied.Name() != "custom-mono" {
		t.Fatal("custom catalog Escape state wrong")
	}
	_ = flight.Snapshot{}
}

func TestThemePickerLoadedCustomEntriesPreviewApplyAndRestore(t *testing.T) {
	at := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	result := LoadThemeCatalog(filepath.Join("..", "..", "docs", "themes", "examples"))
	if len(result.Diagnostics) != 0 {
		t.Fatalf("example diagnostics = %v", result.Diagnostics)
	}
	persister := &fakeThemePersister{}
	m := newModelWithTheme(fixture(at), 30*time.Second, Theme{id: "nord"}, result.Catalog, persister)
	m = apply(m, tea.WindowSizeMsg{Width: 120, Height: 32})
	m = apply(m, snapshotMsg(fixture(at)))
	m = apply(m, pickerKeyT())
	view := ansi.Strip(m.View().Content)
	for _, want := range []string{"THEME PICKER", "Applied: Nord", "Preview: Nord (same)", "Harbor Night", "Rosé Pine Dawn", "Themes 1–14/14", "PREVIEW", "SAMPLE"} {
		if !strings.Contains(view, want) {
			t.Fatalf("picker missing %q:\n%s", want, view)
		}
	}
	for i := 0; i < 6; i++ {
		m = apply(m, pickerKeyRune('j'))
	}
	if got := m.themeState.previewTheme().Name(); got != "harbor-night" {
		t.Fatalf("preview target = %q, want harbor-night", got)
	}
	if got := colorHex(m.styles.tokens.canvas); got != colorHex(newPaletteForCatalog(Theme{id: "harbor-night"}, result.Catalog).tokens.canvas) {
		t.Fatalf("harbor preview canvas = %s", got)
	}
	view = ansi.Strip(m.View().Content)
	for _, want := range []string{"Applied: Nord", "Preview: Harbor Night", "Harbor Night", "Rosé Pine Dawn"} {
		if !strings.Contains(view, want) {
			t.Fatalf("custom preview missing %q:\n%s", want, view)
		}
	}
	m = apply(m, pickerKeyEsc())
	if m.themeState.picker.open || m.themeState.applied.Name() != "nord" || len(persister.saved) != 0 {
		t.Fatalf("Escape state = open %v applied %q saved %v", m.themeState.picker.open, m.themeState.applied.Name(), persister.saved)
	}
	if got := colorHex(m.styles.tokens.canvas); got != colorHex(newPaletteFor(Theme{id: "nord"}).tokens.canvas) {
		t.Fatalf("Escape did not restore Nord canvas: %s", got)
	}

	m = apply(m, pickerKeyT())
	for i := 0; i < 7; i++ {
		m = apply(m, pickerKeyRune('j'))
	}
	if got := m.themeState.previewTheme().Name(); got != "rose-pine-dawn" {
		t.Fatalf("second preview target = %q, want rose-pine-dawn", got)
	}
	m = apply(m, pickerKeyEnter())
	if m.themeState.picker.open || m.themeState.applied.Name() != "rose-pine-dawn" {
		t.Fatalf("custom apply state = open %v applied %q", m.themeState.picker.open, m.themeState.applied.Name())
	}
	if len(persister.saved) != 1 || persister.saved[0] != "rose-pine-dawn" {
		t.Fatalf("persisted custom IDs = %v", persister.saved)
	}
	if got := colorHex(m.styles.tokens.canvas); got != "#FAF4ED" {
		t.Fatalf("rose-pine-dawn canvas = %s", got)
	}
	// Applied custom entry is retained in the picker state and nearby model.
	m = apply(m, pickerKeyT())
	view = ansi.Strip(m.View().Content)
	if !strings.Contains(view, "Applied: Rosé Pine Dawn") || !strings.Contains(view, "Preview: Rosé Pine Dawn (same)") {
		t.Fatalf("custom applied state not retained:\n%s", view)
	}
	m = apply(m, pickerKeyEsc())

	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	nearby := newNearbyWithTheme(richNearbySnapshot(now), 10*time.Second, Theme{id: "rose-pine-dawn"}, result.Catalog, persister)
	nearby = updateNearby(nearby, tea.WindowSizeMsg{Width: 120, Height: 32})
	nearby = updateNearby(nearby, nearbyMsg(richNearbySnapshot(now)))
	if got := colorHex(nearby.styles.tokens.canvas); got != "#FAF4ED" {
		t.Fatalf("nearby custom canvas = %s", got)
	}
	nearby = updateNearby(nearby, pickerKeyT())
	nearbyView := ansi.Strip(nearby.View().Content)
	if !strings.Contains(nearbyView, "Applied: Rosé Pine Dawn") || !strings.Contains(nearbyView, "Harbor Night") || !strings.Contains(nearbyView, "Themes 1–14/14") {
		t.Fatalf("nearby custom picker missing entries/state:\n%s", nearbyView)
	}
	_ = flight.Snapshot{}
}

func TestThemePickerNearbyBlockedKeysHelpAndSelectionPreserved(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	persister := &fakeThemePersister{}
	m := newNearbyWithTheme(richNearbySnapshot(now), 10*time.Second, Theme{id: "nord"}, BuiltInThemeCatalog(), persister)
	m = updateNearby(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	m = updateNearby(m, nearbyMsg(richNearbySnapshot(now)))

	m = updateNearby(m, pickerKeyRune('?'))
	if !m.help {
		t.Fatal("help did not open")
	}
	if help := ansi.Strip(m.View().Content); !strings.Contains(help, "[T] Opens the theme picker") || !strings.Contains(help, "[T] Theme") {
		t.Fatalf("nearby help missing theme key guidance:\n%s", help)
	}
	m = updateNearby(m, pickerKeyT())
	if m.help || !m.themeState.picker.open {
		t.Fatalf("T with nearby help open: help=%v picker=%v", m.help, m.themeState.picker.open)
	}
	selected := m.selected
	preview := m.themeState.previewTheme()
	for _, key := range []tea.KeyPressMsg{
		pickerKeyRune('r'), pickerKeyRune('w'), pickerKeyRune('?'),
		pickerKeyRune('T'),
	} {
		m = updateNearby(m, key)
		if !m.themeState.picker.open || m.themeState.previewTheme() != preview ||
			m.selected != selected || m.picked != "" || m.help {
			t.Fatalf("blocked nearby key %q changed state", key.String())
		}
	}
	// Arrow keys navigate the picker, not the aircraft selection.
	m = updateNearby(m, pickerKeyRune('j'))
	if m.selected != selected || !m.themeState.picker.open {
		t.Fatalf("picker j changed aircraft selection: selected=%q", m.selected)
	}
	// Enter applies/closes picker but does not select an aircraft for detail.
	m = updateNearby(m, pickerKeyEnter())
	if m.themeState.picker.open || m.picked != "" || m.selected != selected {
		t.Fatalf("picker Enter selected aircraft or stayed open: picked=%q", m.picked)
	}
	// Escape cancels and restores the theme active when opened.
	m = updateNearby(m, pickerKeyT())
	m = updateNearby(m, pickerKeyRune('k'))
	if m.themeState.previewTheme().Name() != "nord" {
		t.Fatalf("nearby preview = %q, want nord", m.themeState.previewTheme().Name())
	}
	m = updateNearby(m, pickerKeyEsc())
	if m.themeState.picker.open || m.themeState.applied.Name() != "gruvbox-dark" || m.help || m.picked != "" {
		t.Fatalf("nearby Escape state: open=%v applied=%q help=%v picked=%q", m.themeState.picker.open, m.themeState.applied.Name(), m.help, m.picked)
	}
	if len(persister.saved) != 1 || persister.saved[0] != "gruvbox-dark" {
		t.Fatalf("nearby persisted themes = %v, want only prior Enter", persister.saved)
	}
	// q still quits while picker is open.
	m = updateNearby(m, pickerKeyT())
	_, cmd := m.Update(pickerKeyRune('q'))
	if !pickerIsQuit(cmd) {
		t.Fatalf("nearby q while picker open did not quit: cmd=%v", cmd)
	}
}

type lockedTestBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedTestBuffer) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(data)
}

func (b *lockedTestBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func waitForCondition(t *testing.T, label string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", label)
}

func TestRunReplayWithOptionsPickerPersistsTheme(t *testing.T) {
	at := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	input, inputWriter := io.Pipe()
	t.Cleanup(func() {
		input.Close()
		inputWriter.Close()
	})
	output := &lockedTestBuffer{}
	savedCh := make(chan string, 1)
	persister := &fakeThemePersister{savedCh: savedCh}
	done := make(chan error, 1)
	go func() {
		done <- RunReplayWithOptions(context.Background(), input, output, flight.Snapshot{Query: "NSZ4366", Source: "ADSB.fi"}, time.Second,
			func(ctx context.Context, emit func(flight.Snapshot) error) error {
				if err := emit(fixture(at)); err != nil {
					return err
				}
				<-ctx.Done()
				return ctx.Err()
			}, ReplayOptions{Theme: Theme{id: "nord"}, ThemePersister: persister})
	}()
	waitForCondition(t, "replay dashboard", func() bool { return strings.Contains(output.String(), "AEROLATCH / TRACK") })
	if _, err := io.WriteString(inputWriter, "T"); err != nil {
		t.Fatal(err)
	}
	waitForCondition(t, "picker open", func() bool { return strings.Contains(output.String(), "THEME PICKER") })
	if _, err := io.WriteString(inputWriter, "k"); err != nil {
		t.Fatal(err)
	}
	waitForCondition(t, "preview tokyo-night", func() bool { return strings.Contains(output.String(), "Preview: Tokyo Night") })
	if _, err := io.WriteString(inputWriter, "\r"); err != nil {
		t.Fatal(err)
	}
	select {
	case persisted := <-savedCh:
		if persisted != "tokyo-night" {
			t.Fatalf("persisted theme = %q, want tokyo-night", persisted)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("theme was not persisted")
	}
	if _, err := io.WriteString(inputWriter, "q"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("replay returned %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("replay did not exit after q")
	}
}

func TestThemePickerHelperEdgeCases(t *testing.T) {
	builtin := BuiltInThemeCatalog()
	custom, err := NewThemeCatalog([]ThemeEntry{
		{ID: "solo", Label: "Solo", Classification: ThemeClassDark, Palette: paletteDefinitions["nord"]},
	})
	if err != nil {
		t.Fatal(err)
	}
	state := themeState{catalog: custom, applied: Theme{id: "missing"}}
	if got := state.appliedEntry().ID; got != "solo" {
		t.Fatalf("appliedEntry fallback = %q, want solo", got)
	}
	state = themeState{catalog: builtin, applied: Theme{id: "dracula"}}
	state.movePicker(1)
	if err := state.applyPicker(); err != nil {
		t.Fatalf("closed applyPicker = %v", err)
	}
	state.openPicker()
	state.picker.cursor = 0
	if got := state.previewTheme(); got != (Theme{}) {
		t.Fatalf("preview auto = %q", got.Name())
	}
	if err := state.applyPicker(); err != nil || state.applied.Name() != "auto" {
		t.Fatalf("apply auto = %q, %v", state.applied.Name(), err)
	}
	if got := pickerEntryLabel(ThemeEntry{ID: "fallback"}); got != "fallback" {
		t.Fatalf("empty label = %q", got)
	}
	if got := pickerEntryClass(ThemeEntry{}); got != string(ThemeClassAdaptive) {
		t.Fatalf("empty class = %q", got)
	}
	if got := pickerLine(newPalette(), 0, "text", toneMuted, false); got != "" {
		t.Fatalf("zero width pickerLine = %q", got)
	}
	if got := ansi.Strip(pickerLine(newPaletteFor(Theme{id: "nord"}), 4, "very long line", toneMuted, false)); !strings.Contains(got, "…") {
		t.Fatalf("truncated pickerLine = %q", got)
	}
	if got := renderPickerRow(0, nil, nil, []pickerRowSpan{{text: "x"}}); got != "" {
		t.Fatalf("zero width row = %q", got)
	}
	rowPalette := newPaletteFor(Theme{id: "nord"})
	row := renderPickerRow(5, nil, rowPalette.tokens.ink, []pickerRowSpan{{text: ""}, {text: "abcdef"}, {text: "xy"}})
	if got := ansi.StringWidth(row); got != 5 || !strings.Contains(ansi.Strip(row), "…") {
		t.Fatalf("truncated renderPickerRow = %q width=%d", ansi.Strip(row), got)
	}
	longEntry := ThemeEntry{ID: "long", Label: "Extraordinarily Long Theme Name", Classification: ThemeClassDark}
	for _, width := range []int{0, 4, 12, 20, 36} {
		rendered := pickerRowEntry(longEntry, true, true, rowPalette, width)
		if got := ansi.StringWidth(rendered); got != width {
			t.Fatalf("pickerRowEntry width %d got width %d: %q", width, got, ansi.Strip(rendered))
		}
	}
	if start, end := pickerWindow(0, 0, 5); start != 0 || end != 0 {
		t.Fatalf("empty pickerWindow = %d,%d", start, end)
	}
	if start, end := pickerWindow(2, 5, 0); start != 0 || end != 0 {
		t.Fatalf("zero capacity pickerWindow = %d,%d", start, end)
	}
	closed := newThemeState(Theme{id: "nord"}, builtin, nil)
	if got := renderThemePicker(&closed, 0, 10); got != nil {
		t.Fatalf("zero width picker = %v", got)
	}
	if got := renderThemePicker(&closed, 80, 24); got != nil {
		t.Fatalf("closed picker = %v", got)
	}

	// Two-line status preserves the same-theme marker when narrow.
	longCatalog, err := NewThemeCatalog([]ThemeEntry{
		{ID: "auto", Label: "Auto", Classification: ThemeClassAdaptive, Source: ThemeSourceBuiltIn},
		{ID: "very-long", Label: "A Very Long Theme Label For Width Tests", Classification: ThemeClassDark, Palette: paletteDefinitions["dracula"]},
	})
	if err != nil {
		t.Fatal(err)
	}
	statusState := newThemeState(Theme{id: "very-long"}, longCatalog, nil)
	statusState.openPicker()
	if lines := pickerStatusLines(&statusState, rowPalette, 20); len(lines) != 2 || !strings.Contains(ansi.Strip(lines[1]), "(same)") {
		t.Fatalf("narrow same status lines = %q", lines)
	}

	// Error message falls back from full to compact to two truncated lines.
	errorState := newThemeState(Theme{id: "nord"}, builtin, nil)
	errorState.openPicker()
	errorState.picker.err = "permission denied"
	if lines := pickerErrorLines(&errorState, rowPalette, 100); len(lines) != 1 ||
		!strings.Contains(ansi.Strip(lines[0]), "Could not save config:") ||
		!strings.Contains(ansi.Strip(lines[0]), "   [Enter] Retry   [Esc] Cancel") {
		t.Fatalf("full error lines = %q", lines)
	}
	if lines := pickerErrorLines(&errorState, rowPalette, 60); len(lines) != 2 ||
		!strings.Contains(ansi.Strip(lines[0]), "Could not save config: permission denied") ||
		!strings.Contains(ansi.Strip(lines[1]), "[Enter] Retry") ||
		!strings.Contains(ansi.Strip(lines[1]), "[Esc] Cancel") {
		t.Fatalf("compact error lines = %q", lines)
	}
	errorState.picker.err = strings.Repeat("x", 100)
	if lines := pickerErrorLines(&errorState, rowPalette, 40); len(lines) != 2 || !strings.Contains(ansi.Strip(lines[1]), "[Enter] Retry") {
		t.Fatalf("two-line error = %q", lines)
	}

	// Very short body compresses error/status lines and still bounds output.
	if lines := renderThemePicker(&errorState, 36, 4); len(lines) != 4 {
		t.Fatalf("short error picker lines = %d: %q", len(lines), lines)
	}
	shortStatus := newThemeState(Theme{id: "very-long"}, longCatalog, nil)
	shortStatus.openPicker()
	if lines := renderThemePicker(&shortStatus, 20, 3); len(lines) != 3 {
		t.Fatalf("short status picker lines = %d: %q", len(lines), lines)
	}
	if got := pickerKeysLine(0, rowPalette); got != "" {
		t.Fatalf("zero width keys = %q", got)
	}
	if got := ansi.Strip(pickerKeysLine(3, rowPalette)); got != "" {
		t.Fatalf("narrow keys should omit whole chips without ellipsis: %q", got)
	}
}

func TestThemePickerClipsTallPreviewToAvailableHeight(t *testing.T) {
	longCatalog, err := NewThemeCatalog([]ThemeEntry{
		{ID: "auto", Label: "Auto", Classification: ThemeClassAdaptive, Source: ThemeSourceBuiltIn},
		{ID: "very-long", Label: "A Very Long Applied Theme Label", Classification: ThemeClassDark, Palette: paletteDefinitions["dracula"]},
	})
	if err != nil {
		t.Fatal(err)
	}
	state := newThemeState(Theme{id: "very-long"}, longCatalog, nil)
	state.openPicker()
	state.picker.err = strings.Repeat("x", 100)
	lines := renderThemePicker(&state, 72, 12)
	if len(lines) > 12 {
		t.Fatalf("clipped picker lines = %d", len(lines))
	}
	if !strings.Contains(ansi.Strip(strings.Join(lines, "\n")), "PREVIEW") {
		t.Fatalf("preview missing from clipped picker:\n%s", ansi.Strip(strings.Join(lines, "\n")))
	}
}

func TestPickerErrorActionFallbacksAndKeyLineWrappers(t *testing.T) {
	p := newPaletteFor(Theme{id: "nord"})
	state := newThemeState(Theme{id: "nord"}, BuiltInThemeCatalog(), nil)
	state.openPicker()
	state.picker.err = "permission denied"
	hints := pickerErrorActionHints()
	if got := pickerErrorLineWithActions(p, 0, "Save failed: permission denied", hints); got != "" {
		t.Fatalf("zero-width error action line = %q", got)
	}
	if got := pickerErrorLineWithActions(p, 4, "Save failed: permission denied", hints); got != "" {
		t.Fatalf("too-narrow error action line = %q", got)
	}
	lines := pickerErrorLines(&state, p, 65)
	if len(lines) != 1 {
		t.Fatalf("compact error action lines = %d, want 1: %q", len(lines), lines)
	}
	got := ansi.Strip(lines[0])
	for _, want := range []string{"Save failed: permission denied", "[Enter] Retry", "[Esc] Cancel"} {
		if !strings.Contains(got, want) {
			t.Fatalf("compact error action line missing %q: %q", want, got)
		}
	}
	if strings.Contains(got, "Could not save config:") {
		t.Fatalf("compact fallback kept verbose error prefix: %q", got)
	}
	if got := pickerKeysLine(0, p); got != "" {
		t.Fatalf("empty-width picker keys wrapper = %q", got)
	}
	wide := pickerKeyLines(78, p)
	if len(wide) == 0 {
		t.Fatal("wide picker key lines missing")
	}
	if got := pickerKeysLine(78, p); got != wide[0] {
		t.Fatalf("non-empty picker keys wrapper = %q, want %q", got, wide[0])
	}
}

func TestThemePickerSaveFailureAtMinimumTrackSizeKeepsRetryActions(t *testing.T) {
	at := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	longRoot := "/tmp/" + strings.Repeat("long-config-directory-segment-", 8)
	longPath := longRoot + "/config.json"

	normal := newModelWithTheme(fixture(at), 30*time.Second, Theme{id: "nord"}, BuiltInThemeCatalog(), &fakeThemePersister{})
	normal = apply(normal, tea.WindowSizeMsg{Width: 38, Height: 12})
	normal = apply(normal, snapshotMsg(fixture(at)))
	normal = apply(normal, pickerKeyT())
	normalView := ansi.Strip(normal.View().Content)
	assertViewFits(t, normalView, 38, 12)
	for _, want := range []string{"Themes ", "[↑↓] Preview", "[Enter] Save", "[Esc] Cancel", "[q] Quit"} {
		if !strings.Contains(normalView, want) {
			t.Fatalf("normal 38x12 picker missing %q:\n%s", want, normalView)
		}
	}

	persister := &fakeThemePersister{err: &os.PathError{Op: "open", Path: longPath, Err: os.ErrPermission}}
	m := newModelWithTheme(fixture(at), 30*time.Second, Theme{id: "nord"}, BuiltInThemeCatalog(), persister)
	m = apply(m, tea.WindowSizeMsg{Width: 38, Height: 12})
	m = apply(m, snapshotMsg(fixture(at)))
	m = apply(m, pickerKeyT())
	m = apply(m, pickerKeyRune('j'))
	previewLabel := pickerEntryLabel(m.themeState.cursorEntry())
	m = apply(m, pickerKeyEnter())
	if !m.themeState.picker.open || m.themeState.applied.Name() != "nord" {
		t.Fatalf("failure state: open=%v applied=%q", m.themeState.picker.open, m.themeState.applied.Name())
	}
	view := ansi.Strip(m.View().Content)
	assertViewFits(t, view, 38, 12)
	for _, want := range []string{
		"permission denied",
		"Applied: Nord",
		"Preview: " + previewLabel,
		"[Enter] Retry",
		"[Esc] Cancel",
		"[q] Quit",
	} {
		if !strings.Contains(view, want) {
			t.Fatalf("38x12 save failure missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "long-config-directory-segment-") || strings.Contains(view, longPath) {
		t.Fatalf("38x12 save failure leaked long path:\n%s", view)
	}
	if strings.Contains(view, "Themes ") {
		t.Fatalf("38x12 failure retained optional range row instead of actions:\n%s", view)
	}
	lines := strings.Split(view, "\n")
	if !strings.Contains(lines[len(lines)-1], "[q] Quit") {
		t.Fatalf("38x12 failure footer not anchored:\n%s", view)
	}
}
