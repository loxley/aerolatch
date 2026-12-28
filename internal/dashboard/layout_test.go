package dashboard

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestSplitColumnsResponsiveBoundaries(t *testing.T) {
	if got := splitColumns(0, 2, 2); got != nil {
		t.Fatalf("zero total split = %#v", got)
	}
	if got := splitColumns(100, 0, 2); got != nil {
		t.Fatalf("zero columns split = %#v", got)
	}
	for _, width := range []int{38, 59, 60, 75, 76, 99, 100, 111, 112, 140} {
		for _, columns := range []int{1, 2, 3} {
			for _, gap := range []int{-1, 0, 2} {
				got := splitColumns(width, columns, gap)
				if len(got) != columns {
					t.Fatalf("width %d columns %d gap %d: len=%d", width, columns, gap, len(got))
				}
				total := 0
				for _, part := range got {
					if part <= 0 {
						t.Fatalf("width %d columns %d gap %d: non-positive part %#v", width, columns, gap, got)
					}
					total += part
				}
				effectiveGap := max(0, gap)
				if want := width; total+effectiveGap*(columns-1) != want {
					t.Fatalf("width %d columns %d gap %d: sum %d", width, columns, gap, total+effectiveGap*(columns-1))
				}
			}
		}
	}
}

func TestJoinColumnsAlignmentAndTruncation(t *testing.T) {
	widths := splitColumns(40, 2, 2)
	if len(widths) != 2 {
		t.Fatalf("widths = %#v", widths)
	}
	left := []string{"left-1", "left-2", "left-3"}
	right := []string{"right-1", strings.Repeat("x", 60)}
	lines := joinColumns([][]string{left, right}, widths, 2)
	if len(lines) != 3 {
		t.Fatalf("joined rows = %d, want 3", len(lines))
	}
	for _, line := range lines {
		if ansi.StringWidth(line) != 40 {
			t.Fatalf("joined row width = %d: %q", ansi.StringWidth(line), line)
		}
	}
	if !strings.Contains(lines[0], "left-1") || !strings.Contains(lines[0], "right-1") {
		t.Fatalf("first joined row = %q", lines[0])
	}
	if !strings.Contains(lines[1], "…") {
		t.Fatalf("long column did not truncate with ellipsis: %q", lines[1])
	}
	if got := joinColumns(nil, widths, 2); got != nil {
		t.Fatalf("empty join = %#v", got)
	}
	if got := joinColumns([][]string{left}, nil, 2); got != nil {
		t.Fatalf("missing widths join = %#v", got)
	}
}

func TestResponsiveColumnsAndMetricLayoutBoundaries(t *testing.T) {
	cases := []struct {
		width, minColumn, maxColumns int
		want                         int
	}{
		{0, 30, 2, 1},
		{38, 30, 2, 1},
		{59, 30, 2, 1},
		{60, 30, 2, 2},
		{112, 30, 2, 2},
		{140, 30, 2, 2},
		{140, 0, 2, 1},
		{140, 30, 0, 1},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("%d-%d-%d", tc.width, tc.minColumn, tc.maxColumns), func(t *testing.T) {
			if got := responsiveColumns(tc.width, tc.minColumn, tc.maxColumns); got != tc.want {
				t.Fatalf("responsiveColumns(%d,%d,%d) = %d, want %d", tc.width, tc.minColumn, tc.maxColumns, got, tc.want)
			}
		})
	}
	layoutCases := []struct {
		width, height int
		want          metricLayoutMode
	}{
		{38, 24, metricModeRows},
		{59, 24, metricModeRows},
		{60, 21, metricModeRows},
		{60, 22, metricModeCards},
		{75, 24, metricModeCards},
		{76, 24, metricModeCards},
		{99, 32, metricModeCards},
		{100, 32, metricModeCards},
		{111, 32, metricModeCards},
		{112, 32, metricModeCards},
		{140, 40, metricModeCards},
	}
	for _, tc := range layoutCases {
		t.Run(fmt.Sprintf("%dx%d", tc.width, tc.height), func(t *testing.T) {
			if got := chooseMetricLayout(tc.width, tc.height); got != tc.want {
				t.Fatalf("chooseMetricLayout(%d,%d) = %v, want %v", tc.width, tc.height, got, tc.want)
			}
		})
	}
}

func TestTrackContentWidthCapsCompactColumn(t *testing.T) {
	cases := []struct {
		terminal, want int
	}{
		{0, 0},
		{20, 18},
		{38, 36},
		{59, 57},
		{60, 58},
		{79, 77},
		{80, 78},
		{100, 78},
		{120, 78},
		{140, 78},
	}
	for _, tc := range cases {
		if got := trackContentWidth(tc.terminal); got != tc.want {
			t.Fatalf("trackContentWidth(%d) = %d, want %d", tc.terminal, got, tc.want)
		}
	}
	for _, height := range []int{21, 22, 27, 28, 32} {
		want := height >= 28
		if got := metricCardsVerticalPadding(height); got != want {
			t.Fatalf("metricCardsVerticalPadding(%d) = %v, want %v", height, got, want)
		}
	}
}

func TestViewportWidthAndContentCaps(t *testing.T) {
	widths := []struct {
		terminal, viewport, track, nearby int
	}{
		{0, 0, 0, 0},
		{-5, 0, 0, 0},
		{1, 0, 0, 0},
		{2, 0, 0, 0},
		{3, 1, 1, 1},
		{20, 18, 18, 18},
		{38, 36, 36, 36},
		{80, 78, 78, 78},
		{81, 79, 78, 79},
		{100, 98, 78, 98},
		{118, 116, 78, 116},
		{120, 118, 78, 116},
		{140, 138, 78, 116},
	}
	for _, tc := range widths {
		t.Run(fmt.Sprintf("terminal-%d", tc.terminal), func(t *testing.T) {
			if got := viewportWidth(tc.terminal); got != tc.viewport {
				t.Fatalf("viewportWidth(%d) = %d, want %d", tc.terminal, got, tc.viewport)
			}
			if got := trackContentWidth(tc.terminal); got != tc.track {
				t.Fatalf("trackContentWidth(%d) = %d, want %d", tc.terminal, got, tc.track)
			}
			if got := nearbyContentWidth(tc.terminal); got != tc.nearby {
				t.Fatalf("nearbyContentWidth(%d) = %d, want %d", tc.terminal, got, tc.nearby)
			}
		})
	}
}

func TestComposeViewportAnchorsFooterAndPreservesHeight(t *testing.T) {
	viewport, bodyWidth := 118, 78
	header := []string{"h1", "h2"}
	body := []string{"b1"}
	footer := []string{"f1", "f2"}
	rows := composeViewport(header, body, footer, viewport, bodyWidth, 8)
	if len(rows) != 8 {
		t.Fatalf("composed rows = %d, want 8", len(rows))
	}
	for i, row := range rows {
		plain := ansi.Strip(row)
		switch {
		case i < len(header) || i >= 8-len(footer):
			if got := ansi.StringWidth(plain); got != viewport+1 {
				t.Fatalf("header/footer row %d width = %d, want %d: %q", i, got, viewport+1, plain)
			}
		default:
			if got := ansi.StringWidth(plain); got != bodyWidth+1 {
				t.Fatalf("body row %d width = %d, want %d: %q", i, got, bodyWidth+1, plain)
			}
		}
	}
	if !strings.HasPrefix(strings.TrimSpace(ansi.Strip(rows[2])), "b1") {
		t.Fatalf("body row not preserved: %q", ansi.Strip(rows[2]))
	}
	if got := strings.TrimSpace(ansi.Strip(rows[6])); got != "f1" {
		t.Fatalf("first footer row = %q", got)
	}
	if got := strings.TrimSpace(ansi.Strip(rows[7])); got != "f2" {
		t.Fatalf("second footer row = %q", got)
	}

	longBody := []string{"b1", "b2", "b3", "b4", "b5"}
	truncated := composeViewport([]string{"h"}, longBody, []string{"f"}, 40, 30, 4)
	if len(truncated) != 4 {
		t.Fatalf("truncated rows = %d, want 4", len(truncated))
	}
	got := []string{
		strings.TrimSpace(ansi.Strip(truncated[0])),
		strings.TrimSpace(ansi.Strip(truncated[1])),
		strings.TrimSpace(ansi.Strip(truncated[2])),
		strings.TrimSpace(ansi.Strip(truncated[3])),
	}
	if got[0] != "h" || got[1] != "b1" || got[2] != "b2" || got[3] != "f" {
		t.Fatalf("truncated composition = %v", got)
	}

	if rows := composeViewport(header, body, footer, viewport, bodyWidth, 0); rows != nil {
		t.Fatalf("zero-height composition = %v", rows)
	}
	safe := composeViewport([]string{"h"}, nil, []string{"f"}, 0, 0, 3)
	if len(safe) != 3 {
		t.Fatalf("zero-width rows = %d, want 3", len(safe))
	}
	for _, row := range safe {
		if ansi.StringWidth(row) != 0 {
			t.Fatalf("zero-width row = %q", row)
		}
	}

	// Footer remains anchored even when the requested height is smaller than
	// header plus footer; body is discarded first.
	squeezed := composeViewport([]string{"h1", "h2", "h3"}, []string{"b1"}, []string{"f1", "f2"}, 20, 10, 3)
	if len(squeezed) != 3 {
		t.Fatalf("squeezed rows = %d", len(squeezed))
	}
	if !strings.Contains(ansi.Strip(squeezed[1]), "f1") || !strings.Contains(ansi.Strip(squeezed[2]), "f2") {
		t.Fatalf("footer not anchored under squeeze: %q", squeezed)
	}
}

func TestComposeViewportHandlesLongFooterAndPadsBodyToHeight(t *testing.T) {
	longFooter := composeViewport([]string{"header"}, []string{"body"}, []string{"f1", "f2", "f3"}, 12, 8, 2)
	if len(longFooter) != 2 {
		t.Fatalf("long-footer rows = %d, want 2", len(longFooter))
	}
	for i, want := range []string{"f1", "f2"} {
		row := strings.TrimSpace(ansi.Strip(longFooter[i]))
		if row != want {
			t.Fatalf("long-footer row %d = %q, want %q", i, row, want)
		}
		if got := ansi.StringWidth(ansi.Strip(longFooter[i])); got != 13 {
			t.Fatalf("long-footer row %d width = %d, want 13", i, got)
		}
	}

	padded := composeViewport([]string{"header"}, nil, []string{"footer"}, 12, 8, 4)
	if len(padded) != 4 {
		t.Fatalf("padded rows = %d, want 4", len(padded))
	}
	for _, index := range []int{1, 2} {
		row := ansi.Strip(padded[index])
		if strings.TrimSpace(row) != "" {
			t.Fatalf("padded body row %d = %q, want blank", index, row)
		}
		if got := ansi.StringWidth(row); got != 9 {
			t.Fatalf("padded body row %d width = %d, want 9", index, got)
		}
	}
	if got := ansi.StringWidth(ansi.Strip(padded[0])); got != 13 {
		t.Fatalf("padded header width = %d, want 13", got)
	}
	if got := ansi.StringWidth(ansi.Strip(padded[3])); got != 13 {
		t.Fatalf("padded footer width = %d, want 13", got)
	}
}
