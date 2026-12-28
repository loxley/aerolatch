package dashboard

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

type inlineSpan struct {
	text string
	tone componentTone
	bold bool
}

func ansiWidth(text string) int { return ansi.StringWidth(text) }

func ansiTruncate(text string, width int) string {
	return ansi.Truncate(text, max(0, width), "…")
}

func renderStyledSpans(width int, spans []inlineSpan, styleFor func(componentTone, bool) lipgloss.Style, base lipgloss.Style) string {
	if width <= 0 {
		return ""
	}
	var b strings.Builder
	used := 0
	for _, span := range spans {
		if used >= width {
			break
		}
		text := clean(span.text)
		if text == "" {
			continue
		}
		remaining := width - used
		if ansi.StringWidth(text) > remaining {
			text = ansi.Truncate(text, remaining, "…")
		}
		if text == "" {
			break
		}
		b.WriteString(styleFor(span.tone, span.bold).Render(text))
		used += ansi.StringWidth(text)
	}
	if used < width {
		b.WriteString(base.Render(strings.Repeat(" ", width-used)))
	}
	return b.String()
}

func renderInlineSpans(p palette, width int, spans ...inlineSpan) string {
	return renderStyledSpans(width, spans, p.defaultTone, p.defaultTone(toneMuted, false))
}

// surfacePadding returns the consistent horizontal padding inside a slate
// surface card. Narrower surfaces keep one cell of padding, and very narrow
// fallbacks drop it so content stays aligned.
func surfacePadding(width int) int {
	switch {
	case width >= 12:
		return 2
	case width >= 6:
		return 1
	default:
		return 0
	}
}

func surfaceContentWidth(width int) int {
	if width <= 0 {
		return 0
	}
	return max(0, width-2*surfacePadding(width))
}

// renderSurfaceRowOn paints one complete row on a chosen solid surface
// background, including both horizontal padding margins.
func renderSurfaceRowOn(p palette, width int, styleFor func(componentTone, bool) lipgloss.Style, spans ...inlineSpan) string {
	if width <= 0 {
		return ""
	}
	pad := surfacePadding(width)
	contentWidth := max(0, width-2*pad)
	base := styleFor(toneMuted, false)
	body := renderStyledSpans(contentWidth, spans, styleFor, base)
	padText := base.Render(strings.Repeat(" ", pad))
	return padText + body + padText
}

// renderSurfaceRow paints one complete row with the same solid surface
// background, including both horizontal padding margins. Every row of a
// borderless card uses this helper, preventing default-background gaps.
func renderSurfaceRow(p palette, width int, spans ...inlineSpan) string {
	return renderSurfaceRowOn(p, width, p.surfaceTone, spans...)
}

// renderSelectedSurfaceRow paints a complete selected row with the adaptive
// selected-surface highlight.
func renderSelectedSurfaceRow(p palette, width int, spans ...inlineSpan) string {
	return renderSurfaceRowOn(p, width, p.selectedSurfaceTone, spans...)
}

// renderSurfaceCard renders content rows on a borderless slate surface with
// optional symmetrical surface padding rows.
func renderSurfaceCard(p palette, width int, verticalPadding bool, rows [][]inlineSpan) []string {
	lines := make([]string, 0, len(rows)+2)
	if verticalPadding {
		lines = append(lines, renderSurfaceRow(p, width))
	}
	for _, row := range rows {
		lines = append(lines, renderSurfaceRow(p, width, row...))
	}
	if verticalPadding {
		lines = append(lines, renderSurfaceRow(p, width))
	}
	return lines
}

type statusBadgeSpec struct {
	Glyph string
	Text  string
	Tone  componentTone
}

// renderStatusBadge always includes a glyph and text so status is never
// communicated by color alone.
func renderStatusBadge(p palette, spec statusBadgeSpec) string {
	glyph := strings.TrimSpace(spec.Glyph)
	if glyph == "" {
		glyph = "●"
	}
	label := glyph
	if text := strings.TrimSpace(clean(spec.Text)); text != "" {
		label += " " + text
	}
	return p.defaultTone(spec.Tone, true).Render(label)
}

// renderSectionRule renders an uppercase muted section label followed by a
// subtle rule extending to the content edge.
func renderSectionRule(p palette, label string, width int) string {
	if width <= 0 {
		return ""
	}
	label = strings.ToUpper(clean(label))
	maxLabel := max(0, width-2)
	if ansi.StringWidth(label) > maxLabel {
		label = ansi.Truncate(label, maxLabel, "…")
	}
	used := ansi.StringWidth(label) + 2
	dashes := max(0, width-used)
	return p.defaultTone(toneMuted, false).Render(label) +
		p.rule.Render("  "+strings.Repeat("─", dashes))
}

type metricCardSpec struct {
	Label        string
	LabelNote    string
	CompactLabel string
	Value        string
	Visual       string
	Caption      string
	Tone         componentTone
	VisualTone   componentTone
	FixedColumns bool
	LabelWidth   int
	ValueWidth   int
	CaptionWidth int
}

func metricCardDetailSpans(card metricCardSpec) []inlineSpan {
	spans := []inlineSpan{}
	if card.Visual != "" {
		spans = append(spans, inlineSpan{text: card.Visual, tone: card.VisualTone})
	}
	if card.Visual != "" && card.Caption != "" {
		spans = append(spans, inlineSpan{text: "  ·  ", tone: toneSubtle})
	}
	if card.Caption != "" {
		spans = append(spans, inlineSpan{text: card.Caption, tone: toneMuted})
	}
	return spans
}

func metricCardLabelSpans(card metricCardSpec, contentWidth int) []inlineSpan {
	label := strings.ToUpper(clean(card.Label))
	note := clean(card.LabelNote)
	if note == "" {
		return []inlineSpan{{text: label, tone: toneMuted}}
	}
	labelWidth, noteWidth := ansiWidth(label), ansiWidth(note)
	if labelWidth+1+noteWidth <= contentWidth {
		return []inlineSpan{
			{text: label, tone: toneMuted},
			{text: strings.Repeat(" ", contentWidth-labelWidth-noteWidth)},
			{text: note, tone: toneMuted},
		}
	}
	if compact := strings.ToUpper(clean(card.CompactLabel)); compact != "" {
		shortNote := strings.TrimPrefix(note, "SPD~ · ")
		combined := compact + " · " + shortNote
		if ansiWidth(combined) <= contentWidth {
			return []inlineSpan{{text: combined, tone: toneMuted}}
		}
	}
	return []inlineSpan{
		{text: label, tone: toneMuted},
		{text: " "},
		{text: note, tone: toneMuted},
	}
}

// renderMetricCard renders a borderless slate card. When verticalPadding is
// true, equal blank surface rows pad the top and bottom so every card has a
// symmetrical height; compact layouts use the three content rows directly.
// Every cell uses the same surface background, and cards always keep the same
// height even when visual or caption content is empty.
func renderMetricCard(p palette, card metricCardSpec, width int, verticalPadding bool) []string {
	if width <= 0 {
		return []string{""}
	}
	if width < 6 {
		return []string{fit(clean(strings.ToUpper(card.Label)+" "+card.Value), width)}
	}
	lines := make([]string, 0, 5)
	if verticalPadding {
		lines = append(lines, renderSurfaceRow(p, width))
	}
	lines = append(lines,
		renderSurfaceRow(p, width, metricCardLabelSpans(card, surfaceContentWidth(width))...),
		renderSurfaceRow(p, width, inlineSpan{text: card.Value, tone: card.Tone, bold: true}),
		renderSurfaceRow(p, width, metricCardDetailSpans(card)...),
	)
	if verticalPadding {
		lines = append(lines, renderSurfaceRow(p, width))
	}
	return lines
}

func fitMetricColumn(value string, width int) string {
	if width <= 0 {
		return ""
	}
	value = clean(value)
	if ansiWidth(value) > width {
		return ansiTruncate(value, width)
	}
	return value + strings.Repeat(" ", width-ansiWidth(value))
}

// renderMetricRowLine renders one borderless condensed metric row on the same
// solid surface with consistent horizontal padding.
func renderMetricRowLine(p palette, card metricCardSpec, width int) string {
	if card.FixedColumns {
		label := card.Label
		if card.CompactLabel != "" {
			label = card.CompactLabel
		}
		spans := []inlineSpan{
			{text: fitMetricColumn(strings.ToUpper(clean(label)), card.LabelWidth), tone: toneMuted},
			{text: "  "},
			{text: fitMetricColumn(card.Value, card.ValueWidth), tone: card.Tone, bold: true},
			{text: "  "},
		}
		if card.Visual != "" {
			spans = append(spans, inlineSpan{text: card.Visual, tone: card.VisualTone})
		}
		if card.Caption != "" && card.CaptionWidth > 0 {
			spans = append(spans, inlineSpan{text: "  "}, inlineSpan{text: fitMetricColumn(card.Caption, card.CaptionWidth), tone: toneMuted})
		}
		return renderSurfaceRow(p, width, spans...)
	}
	spans := []inlineSpan{
		{text: strings.ToUpper(clean(card.Label)), tone: toneMuted},
		{text: "  "},
		{text: card.Value, tone: card.Tone, bold: true},
	}
	if card.Visual != "" {
		spans = append(spans, inlineSpan{text: "  "}, inlineSpan{text: card.Visual, tone: card.VisualTone})
	}
	if card.Caption != "" {
		spans = append(spans, inlineSpan{text: "  "}, inlineSpan{text: card.Caption, tone: toneMuted})
	}
	return renderSurfaceRow(p, width, spans...)
}

func renderMetricRows(p palette, cards []metricCardSpec, widths []int) []string {
	if len(cards) == 0 {
		return nil
	}
	if len(widths) == 0 {
		return nil
	}
	lines := make([]string, 0, len(cards))
	for i, card := range cards {
		width := widths[min(i, len(widths)-1)]
		lines = append(lines, renderMetricRowLine(p, card, width))
	}
	return lines
}

type keyValuePair struct {
	Key   string
	Value string
	Tone  componentTone
}

// renderKeyValueRow renders one compact horizontal label/value strip using
// uppercase muted labels and whitespace separation, suitable for freshness
// metadata and nearby previews.
func renderKeyValueRow(p palette, width int, pairs ...keyValuePair) string {
	spans := make([]inlineSpan, 0, len(pairs)*3)
	for i, pair := range pairs {
		if i > 0 {
			spans = append(spans, inlineSpan{text: "   "})
		}
		spans = append(spans, inlineSpan{text: strings.ToUpper(clean(pair.Key)), tone: toneMuted})
		spans = append(spans, inlineSpan{text: " "})
		spans = append(spans, inlineSpan{text: pair.Value, tone: pair.Tone})
	}
	return renderInlineSpans(p, width, spans...)
}
