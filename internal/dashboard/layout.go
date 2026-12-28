package dashboard

import "strings"

const maxTrackContentWidth = 78

// trackContentWidth caps the track content column to a compact left-aligned
// width while retaining a one-cell outer margin at narrow terminals.
func trackContentWidth(terminalWidth int) int {
	return min(max(terminalWidth-2, 0), maxTrackContentWidth)
}

func metricCardsVerticalPadding(height int) bool {
	return height >= 28
}

// splitColumns distributes total width across columns with gap spaces between
// them. It always returns non-negative widths whose sum plus gaps equals total.
func splitColumns(total, columns, gap int) []int {
	if columns <= 0 || total <= 0 {
		return nil
	}
	if gap < 0 {
		gap = 0
	}
	available := total - gap*(columns-1)
	if available < columns {
		available = columns
	}
	widths := make([]int, columns)
	base := available / columns
	remainder := available % columns
	for i := range widths {
		widths[i] = base
		if i >= columns-remainder {
			widths[i]++
		}
	}
	return widths
}

// joinColumns aligns blocks vertically and joins them horizontally with gap
// spaces between columns. Each row is padded/truncated to its column width.
func joinColumns(columns [][]string, widths []int, gap int) []string {
	if len(columns) == 0 || len(widths) == 0 {
		return nil
	}
	count := min(len(columns), len(widths))
	height := 0
	for i := 0; i < count; i++ {
		height = max(height, len(columns[i]))
	}
	lines := make([]string, 0, height)
	for row := 0; row < height; row++ {
		var b strings.Builder
		for col := 0; col < count; col++ {
			if col > 0 {
				b.WriteString(strings.Repeat(" ", max(0, gap)))
			}
			line := ""
			if row < len(columns[col]) {
				line = columns[col][row]
			}
			b.WriteString(fit(line, widths[col]))
		}
		lines = append(lines, b.String())
	}
	return lines
}

func responsiveColumns(width, minColumn, maxColumns int) int {
	if width <= 0 || minColumn <= 0 || maxColumns <= 0 {
		return 1
	}
	columns := width / minColumn
	if columns < 1 {
		columns = 1
	}
	if columns > maxColumns {
		columns = maxColumns
	}
	return columns
}

// metricLayoutMode selects the metric presentation that fits both dimensions.
// Wide but short terminals use compact two-column rows; narrow terminals use
// single-column condensed rows; wide and tall terminals use full 2x2 cards.
type metricLayoutMode int

const (
	metricModeRows metricLayoutMode = iota
	metricModeCards
)

func chooseMetricLayout(terminalWidth, height int) metricLayoutMode {
	if height < 22 || responsiveColumns(terminalWidth, 30, 2) < 2 {
		return metricModeRows
	}
	return metricModeCards
}
