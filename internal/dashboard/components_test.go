package dashboard

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestStatusBadgeAlwaysCommunicatesGlyphAndText(t *testing.T) {
	p := newPalette()
	cases := []struct {
		name string
		spec statusBadgeSpec
		want string
	}{
		{"live", statusBadgeSpec{Glyph: "●", Text: "LIVE", Tone: toneGood}, "● LIVE"},
		{"replay", statusBadgeSpec{Glyph: "◆", Text: "REPLAY", Tone: toneAccent}, "◆ REPLAY"},
		{"stopped", statusBadgeSpec{Glyph: "■", Text: "STOPPED", Tone: toneBad}, "■ STOPPED"},
		{"stale", statusBadgeSpec{Glyph: "▲", Text: "STALE", Tone: toneWarn}, "▲ STALE"},
		{"default glyph", statusBadgeSpec{Text: "WAITING", Tone: toneMuted}, "● WAITING"},
		{"glyph only", statusBadgeSpec{Glyph: "◆", Tone: toneAccent}, "◆"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := renderStatusBadge(p, tc.spec)
			if stripped := ansi.Strip(got); stripped != tc.want {
				t.Fatalf("badge = %q, want %q", stripped, tc.want)
			}
			if tc.spec.Glyph != "" && !strings.Contains(ansi.Strip(got), tc.spec.Glyph) {
				t.Fatalf("badge %q lost glyph", ansi.Strip(got))
			}
			if tc.spec.Text != "" && !strings.Contains(ansi.Strip(got), tc.spec.Text) {
				t.Fatalf("badge %q lost text", ansi.Strip(got))
			}
		})
	}
}

func TestSectionRuleResponsiveWidth(t *testing.T) {
	p := newPalette()
	if got := renderSectionRule(p, "Arrival Evidence", 0); got != "" {
		t.Fatalf("zero-width rule = %q", got)
	}
	for _, width := range []int{10, 20, 60, 120} {
		got := renderSectionRule(p, "Recent Events", width)
		if ansi.StringWidth(got) != width {
			t.Fatalf("rule width %d rendered as %d", width, ansi.StringWidth(got))
		}
		if strings.Contains(got, "\n") {
			t.Fatalf("rule contains newline: %q", got)
		}
		if width >= 20 && !strings.HasPrefix(ansi.Strip(got), "RECENT EVENTS") {
			t.Fatalf("rule width %d lost label: %q", width, ansi.Strip(got))
		}
		if width >= 14 && !strings.Contains(ansi.Strip(got), "─") {
			t.Fatalf("rule width %d lost line: %q", width, ansi.Strip(got))
		}
	}
}

// lineBackgrounds parses ANSI SGR background attributes cell by cell for a
// rendered line. It returns every visible character's active background.
func lineBackgrounds(t *testing.T, line string) (string, []string) {
	t.Helper()
	var backgrounds []string
	current := ""
	for i := 0; i < len(line); {
		if line[i] == 0x1b && i+1 < len(line) && line[i+1] == '[' {
			end := i + 2
			for end < len(line) && !(line[end] >= '@' && line[end] <= '~') {
				end++
			}
			if end >= len(line) {
				t.Fatalf("unterminated escape in %q", line)
			}
			final := line[end]
			params := line[i+2 : end]
			if final == 'm' {
				values := strings.Split(params, ";")
				for j := 0; j < len(values); j++ {
					code := values[j]
					switch code {
					case "", "0", "49":
						current = ""
					case "38", "48":
						prefix := ""
						if code == "48" {
							prefix = "bg:"
						}
						if j+1 < len(values) && values[j+1] == "5" && j+2 < len(values) {
							if prefix != "" {
								current = fmt.Sprintf("%s5;%s", prefix, values[j+2])
							}
							j += 2
						} else if j+1 < len(values) && values[j+1] == "2" && j+4 < len(values) {
							if prefix != "" {
								current = fmt.Sprintf("%s2;%s;%s;%s", prefix, values[j+2], values[j+3], values[j+4])
							}
							j += 4
						}
					default:
						if strings.HasPrefix(code, "48;") {
							current = "bg:" + strings.TrimPrefix(code, "48;")
						}
					}
				}
			}
			i = end + 1
			continue
		}
		var runeLen int
		for runeLen = 1; i+runeLen < len(line) && line[i+runeLen]&0xc0 == 0x80; runeLen++ {
		}
		backgrounds = append(backgrounds, current)
		i += runeLen
	}
	return "", backgrounds
}

func assertUniformSurfaceLine(t *testing.T, line string, expectedBg string, width int) {
	t.Helper()
	if got := ansi.StringWidth(line); got != width {
		t.Fatalf("surface line width = %d, want %d: %q", got, width, ansi.Strip(line))
	}
	_, backgrounds := lineBackgrounds(t, line)
	if len(backgrounds) == 0 {
		t.Fatal("empty rendered surface line")
	}
	for i, bg := range backgrounds {
		if bg == "" {
			t.Fatalf("cell %d in %q has default background instead of %q", i, ansi.Strip(line), expectedBg)
		}
		if bg != expectedBg {
			t.Fatalf("cell %d in %q has background %q, want %q", i, ansi.Strip(line), bg, expectedBg)
		}
	}
}

func TestMetricCardUsesUniformBorderlessSurfaceAcrossEveryCell(t *testing.T) {
	p := newPalette()
	expectedStyle := p.surfaceTone(toneMuted, false).Render("X")
	_, expectedBgs := lineBackgrounds(t, expectedStyle)
	if len(expectedBgs) != 1 || expectedBgs[0] == "" {
		t.Fatalf("expected rendered surface background, got %q", expectedStyle)
	}
	expectedBg := expectedBgs[0]

	cards := []metricCardSpec{
		{Label: "Altitude", Value: "21,200 ft", Visual: "▁▂▃▄▅", Caption: "5 fixes", Tone: toneNeutral, VisualTone: toneGood},
		{Label: "Rough Touchdown", Value: "~16:21 UTC", Caption: "267.3 nm · straight line", Tone: toneAccent},
	}
	if got := renderMetricCard(p, cards[0], 0, false); len(got) != 1 || got[0] != "" {
		t.Fatalf("zero-width card = %#v", got)
	}
	if got := renderMetricCard(p, cards[0], 5, false); len(got) != 1 || ansi.StringWidth(got[0]) > 5 {
		t.Fatalf("narrow card = %#v", got)
	}
	for _, width := range []int{28, 34, 38} {
		for _, vertical := range []bool{false, true} {
			for _, card := range cards {
				lines := renderMetricCard(p, card, width, vertical)
				wantLen := 3
				if vertical {
					wantLen = 5
				}
				if len(lines) != wantLen {
					t.Fatalf("width %d vertical=%v card %q lines = %d, want %d", width, vertical, card.Label, len(lines), wantLen)
				}
				for _, line := range lines {
					assertUniformSurfaceLine(t, line, expectedBg, width)
					for _, border := range []string{"╭", "╮", "╰", "╯", "│", "┌", "┐", "└", "┘"} {
						if strings.Contains(ansi.Strip(line), border) {
							t.Fatalf("borderless card contained %q: %q", border, ansi.Strip(line))
						}
					}
				}
				text := ansi.Strip(strings.Join(lines, "\n"))
				if !strings.Contains(text, strings.ToUpper(card.Label)) || !strings.Contains(text, card.Value) {
					t.Fatalf("width %d card lost label/value: %q", width, text)
				}
				if card.Caption != "" && !strings.Contains(text, strings.Split(card.Caption, " ")[0]) {
					t.Fatalf("width %d card lost caption: %q", width, text)
				}
			}
		}
	}
}

func TestMetricRowRenderingUsesUniformSurfaceAndNoBorders(t *testing.T) {
	p := newPalette()
	expectedStyle := p.surfaceTone(toneMuted, false).Render("X")
	_, expectedBgs := lineBackgrounds(t, expectedStyle)
	expectedBg := expectedBgs[0]
	card := metricCardSpec{
		Label: "Rough Touchdown", Value: "~16:21 UTC", Caption: "267.3 nm · straight line",
		Tone: toneAccent,
	}
	for _, width := range []int{36, 58, 80} {
		line := renderMetricRowLine(p, card, width)
		assertUniformSurfaceLine(t, line, expectedBg, width)
		text := ansi.Strip(line)
		if !strings.Contains(text, "ROUGH TOUCHDOWN") || !strings.Contains(text, "~16:21 UTC") {
			t.Fatalf("row width %d lost label/value: %q", width, text)
		}
		if width >= 58 && !strings.Contains(text, "267.3 nm · straight line") {
			t.Fatalf("row width %d lost caption: %q", width, text)
		}
	}
	rows := renderMetricRows(p, []metricCardSpec{card}, []int{40})
	if len(rows) != 1 || ansi.StringWidth(rows[0]) != 40 {
		t.Fatalf("renderMetricRows = %#v", rows)
	}
	if got := renderMetricRows(p, nil, []int{40}); got != nil {
		t.Fatalf("empty metric rows = %#v", got)
	}
	if got := renderMetricRows(p, []metricCardSpec{card}, nil); got != nil {
		t.Fatalf("missing widths metric rows = %#v", got)
	}
}

func TestKeyValueRowRenderingAndNarrowFallback(t *testing.T) {
	p := newPalette()
	pairs := []keyValuePair{
		{Key: "FIX", Value: "19s", Tone: toneNeutral},
		{Key: "CONTACT", Value: "18s", Tone: toneNeutral},
		{Key: "TRACK", Value: "220°", Tone: toneAccent},
	}
	line := renderKeyValueRow(p, 70, pairs...)
	if ansi.StringWidth(line) != 70 {
		t.Fatalf("key/value row width = %d, want 70", ansi.StringWidth(line))
	}
	want := "FIX 19s   CONTACT 18s   TRACK 220°"
	if got := ansi.Strip(line); !strings.HasPrefix(got, want) {
		t.Fatalf("key/value row = %q, want prefix %q", got, want)
	}
	narrow := renderKeyValueRow(p, 20, pairs...)
	if ansi.StringWidth(narrow) != 20 {
		t.Fatalf("narrow key/value row width = %d, want 20", ansi.StringWidth(narrow))
	}
	if got := ansi.Strip(narrow); !strings.HasPrefix(got, "FIX 19s") {
		t.Fatalf("narrow key/value row lost leading data: %q", got)
	}
	if got := renderKeyValueRow(p, 0, pairs...); got != "" {
		t.Fatalf("zero-width key/value row = %q", got)
	}
}

func TestMetricCardsKeepSymmetricalPaddingAndEqualHeight(t *testing.T) {
	p := newPalette()
	cards := []metricCardSpec{
		{Label: "Altitude", Value: "21,200 ft", Visual: "▁▂▃▄▅", Tone: toneNeutral, VisualTone: toneGood},
		{Label: "Ground Speed", Value: "331 kt", Tone: toneNeutral, VisualTone: toneAccent},
		{Label: "Vertical Rate", Value: "+2,368 ft/min", Tone: toneNeutral, VisualTone: toneGood},
		{Label: "Rough Touchdown", Value: "unavailable", Caption: "no estimate", Tone: toneMuted},
	}
	for _, width := range []int{28, 34, 38} {
		for _, vertical := range []bool{false, true} {
			heights := make([]int, 0, len(cards))
			for _, card := range cards {
				lines := renderMetricCard(p, card, width, vertical)
				heights = append(heights, len(lines))
				if vertical {
					if len(lines) != 5 {
						t.Fatalf("width %d vertical card %q height = %d, want 5", width, card.Label, len(lines))
					}
					if strings.TrimSpace(ansi.Strip(lines[0])) != "" || strings.TrimSpace(ansi.Strip(lines[len(lines)-1])) != "" {
						t.Fatalf("width %d card %q padding rows are not blank: %q / %q", width, card.Label, ansi.Strip(lines[0]), ansi.Strip(lines[len(lines)-1]))
					}
				} else if len(lines) != 3 {
					t.Fatalf("width %d compact card %q height = %d, want 3", width, card.Label, len(lines))
				}
			}
			for i, height := range heights {
				if height != heights[0] {
					t.Fatalf("width %d vertical=%v card %d height=%d, want %d", width, vertical, i, height, heights[0])
				}
			}
		}
	}
}

func TestKeyHintRendererFormattingPrioritiesAndTones(t *testing.T) {
	p := newPaletteFor(Theme{id: "nord"})
	hints := []keyHint{
		{Key: "Esc", Label: "Nearby", Tone: toneMuted, Priority: 80},
		{Key: "r", Label: "Stop Recording", Tone: toneMuted, Priority: 70},
		{Key: "T", Label: "Theme", Tone: toneMuted, Priority: 50},
		{Key: "?", Label: "Help", Tone: toneMuted, Priority: 100},
		{Key: "q", Label: "Quit", Tone: toneMuted, Priority: 100},
	}
	wide := ansi.Strip(renderKeyHints(p, 78, hints))
	wantWide := "[Esc] Nearby   [r] Stop Recording   [T] Theme   [?] Help   [q] Quit"
	if got := strings.TrimSpace(wide); got != wantWide {
		t.Fatalf("wide key hints = %q, want %q", got, wantWide)
	}
	if got := ansi.StringWidth(wide); got != 78 {
		t.Fatalf("wide key hint width = %d, want 78", got)
	}
	// Prioritized fallback keeps Help/Quit and adds Esc before lower-priority
	// optional controls, without splitting any chip.
	narrow := strings.TrimSpace(ansi.Strip(renderKeyHints(p, 34, hints)))
	if narrow != "[Esc] Nearby   [?] Help   [q] Quit" {
		t.Fatalf("narrow key hints = %q", narrow)
	}
	if strings.Contains(narrow, "…") || strings.Contains(narrow, "·") {
		t.Fatalf("narrow key hints split/separated chips: %q", narrow)
	}
	if got := renderKeyHints(p, 0, hints); got != "" {
		t.Fatalf("zero-width key hints = %q", got)
	}
	if got := renderKeyHints(p, 4, hints); got != "" {
		t.Fatalf("too-narrow key hints should omit whole chips: %q", got)
	}

	all := []keyHint{
		{Key: "Enter", Label: "Save", Tone: toneMuted, Priority: 100},
		{Key: "Enter", Label: "Unavailable", Tone: toneSubtle, Priority: 100},
	}
	spans := keyHintSpans(78, all, keyHintMeta{Text: "[1–4/4]", Priority: 90})
	if len(spans) != 5 {
		t.Fatalf("key hint spans = %+v", spans)
	}
	if spans[0].tone != toneMuted || spans[2].tone != toneSubtle || spans[4].tone != toneSubtle {
		t.Fatalf("key hint semantic tones = %+v", spans)
	}
	if spans[1].text != "   " || spans[3].text != "   " {
		t.Fatalf("key hint separators = %+v", spans)
	}
	// Zero Tone defaults to the active muted tone, never arbitrary colors.
	spans = keyHintSpans(78, []keyHint{{Key: "T", Label: "Theme"}})
	if len(spans) != 1 || spans[0].tone != toneMuted || spans[0].text != "[T] Theme" {
		t.Fatalf("default key hint tone = %+v", spans)
	}
}

func TestWrapKeyHintsKeepsWholeChips(t *testing.T) {
	hints := []keyHint{
		{Key: "↑↓ / j k", Label: "Select"},
		{Key: "PgUp/PgDn", Label: "Page"},
		{Key: "Enter", Label: "Track"},
		{Key: "T", Label: "Theme"},
		{Key: "q / Ctrl+C", Label: "Quit"},
	}
	rows := wrapKeyHints(36, hints)
	if len(rows) < 2 {
		t.Fatalf("wrapped rows = %d, want multiple: %+v", len(rows), rows)
	}
	seen := 0
	for _, row := range rows {
		if got := keyHintsWidth(row); got > 36 {
			t.Fatalf("wrapped row width = %d > 36: %+v", got, row)
		}
		seen += len(row)
	}
	if seen != len(hints) {
		t.Fatalf("wrapped hints = %d, want %d", seen, len(hints))
	}
	if got := wrapKeyHints(0, hints); got != nil {
		t.Fatalf("zero-width wrap = %+v", got)
	}
}

func TestKeyHintsWidthEmptyInputs(t *testing.T) {
	for _, hints := range [][]keyHint{nil, {}} {
		if got := keyHintsWidth(hints); got != 0 {
			t.Fatalf("keyHintsWidth(%#v) = %d, want 0", hints, got)
		}
	}
}
