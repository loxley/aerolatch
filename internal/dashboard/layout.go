package dashboard

import "strings"

const (
	maxTrackContentWidth  = 78
	maxNearbyContentWidth = 116
)

// viewportWidth is the usable inner width after one-cell left/right margins.
func viewportWidth(terminalWidth int) int {
	return max(terminalWidth-2, 0)
}

// trackContentWidth caps the track body column to a compact left-aligned
// width while retaining one-cell outer margins at narrow terminals.
func trackContentWidth(terminalWidth int) int {
	return min(viewportWidth(terminalWidth), maxTrackContentWidth)
}

// nearbyContentWidth caps the nearby body column while header and footer rows
// still span the full viewport width.
func nearbyContentWidth(terminalWidth int) int {
	return min(viewportWidth(terminalWidth), maxNearbyContentWidth)
}

func bodyHeightFor(height, headerRows, footerRows int) int {
	return max(1, height-headerRows-footerRows)
}

func frameComposedRow(line string, width int) string {
	if width <= 0 {
		return ""
	}
	return " " + fit(line, width)
}

// composeViewport frames header/footer rows at the full viewport width and
// body rows at the applicable body cap. Body rows are truncated or padded
// before the footer so bottom rows stay anchored and the exact height holds.
func composeViewport(header, body, footer []string, viewport, bodyWidth, height int) []string {
	if height <= 0 {
		return nil
	}
	if len(footer) > height {
		footer = footer[:height]
	}
	if len(header)+len(footer) > height {
		header = header[:max(0, height-len(footer))]
	}
	bodyRows := max(0, height-len(header)-len(footer))
	if len(body) > bodyRows {
		body = body[:bodyRows]
	}
	rows := make([]string, 0, height)
	for _, line := range header {
		rows = append(rows, frameComposedRow(line, viewport))
	}
	for i := 0; i < bodyRows; i++ {
		line := ""
		if i < len(body) {
			line = body[i]
		}
		rows = append(rows, frameComposedRow(line, bodyWidth))
	}
	for _, line := range footer {
		rows = append(rows, frameComposedRow(line, viewport))
	}
	for len(rows) < height {
		rows = append(rows, frameComposedRow("", viewport))
	}
	return rows[:height]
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
