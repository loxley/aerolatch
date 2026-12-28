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
