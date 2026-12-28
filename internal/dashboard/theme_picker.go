package dashboard

import (
	"fmt"
	"image/color"
	"os"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// ThemePersister saves an applied theme ID. The CLI injects a config-backed
// persister; nil means in-session application without disk persistence.
type ThemePersister interface {
	SaveTheme(theme string) error
}

type themePickerState struct {
	open   bool
	cursor int
	err    string
}

type themeState struct {
	catalog   *ThemeCatalog
	applied   Theme
	persister ThemePersister
	picker    themePickerState
}

func newThemeState(applied Theme, catalog *ThemeCatalog, persister ThemePersister) themeState {
	c := catalogOrBuiltIn(catalog)
	if _, ok := c.Lookup(applied.Name()); !ok {
		applied = Theme{}
	}
	return themeState{catalog: c, applied: applied, persister: persister}
}

func (s *themeState) entries() []ThemeEntry {
	c := catalogOrBuiltIn(s.catalog)
	return c.Entries()
}

func (s *themeState) appliedEntry() ThemeEntry {
	entries := s.entries()
	for _, entry := range entries {
		if entry.ID == s.applied.Name() {
			return entry
		}
	}
	return entries[0]
}

func (s *themeState) cursorEntry() ThemeEntry {
	entries := s.entries()
	cursor := min(max(0, s.picker.cursor), len(entries)-1)
	return entries[cursor]
}

func (s *themeState) previewTheme() Theme {
	if s.picker.open {
		entry := s.cursorEntry()
		if entry.ID == "auto" {
			return Theme{}
		}
		return Theme{id: entry.ID}
	}
	return s.applied
}

func (s *themeState) palette() palette {
	return newPaletteForCatalog(s.previewTheme(), s.catalog)
}

func (s *themeState) openPicker() {
	entries := s.entries()
	cursor := 0
	for i, entry := range entries {
		if entry.ID == s.applied.Name() {
			cursor = i
			break
		}
	}
	s.picker = themePickerState{open: true, cursor: cursor}
}

func (s *themeState) cancelPicker() {
	s.picker = themePickerState{}
}

func (s *themeState) movePicker(delta int) {
	if !s.picker.open {
		return
	}
	entries := s.entries()
	s.picker.cursor = min(max(0, s.picker.cursor+delta), len(entries)-1)
	s.picker.err = ""
}

func (s *themeState) applyPicker() error {
	if !s.picker.open {
		return nil
	}
	entries := s.entries()
	entry := entries[min(max(0, s.picker.cursor), len(entries)-1)]
	if s.persister != nil {
		if err := s.persister.SaveTheme(entry.ID); err != nil {
			s.picker.err = pickerErrorMessage(err)
			return err
		}
	}
	if entry.ID == "auto" {
		s.applied = Theme{}
	} else {
		s.applied = Theme{id: entry.ID}
	}
	s.picker = themePickerState{}
	return nil
}

func (s *themeState) handlePickerKey(key string) {
	switch key {
	case "up", "k":
		s.movePicker(-1)
	case "down", "j":
		s.movePicker(1)
	case "esc":
		s.cancelPicker()
	case "enter":
		_ = s.applyPicker()
	}
}

func pickerErrorMessage(err error) string {
	for {
		switch typed := err.(type) {
		case *os.PathError:
			err = typed.Err
		case *os.LinkError:
			err = typed.Err
		default:
			return err.Error()
		}
	}
}

func pickerEntryLabel(entry ThemeEntry) string {
	if strings.TrimSpace(entry.Label) != "" {
		return entry.Label
	}
	return entry.ID
}

func pickerEntryClass(entry ThemeEntry) string {
	if entry.Classification != "" {
		return string(entry.Classification)
	}
	return string(ThemeClassAdaptive)
}

func pickerLine(p palette, width int, text string, tone componentTone, bold bool) string {
	if width <= 0 {
		return ""
	}
	text = clean(text)
	if ansiWidth(text) > width {
		text = ansi.Truncate(text, width, "…")
	}
	return renderInlineSpans(p, width, inlineSpan{text: text, tone: tone, bold: bold})
}

func pickerStatusLines(state *themeState, p palette, width int) []string {
	appliedEntry := state.appliedEntry()
	previewEntry := state.cursorEntry()
	applied := pickerEntryLabel(appliedEntry)
	preview := pickerEntryLabel(previewEntry)
	same := appliedEntry.ID == previewEntry.ID
	full := fmt.Sprintf("Applied: %s · Preview: %s", applied, preview)
	if same {
		full += " (same)"
	}
	if ansiWidth(full) <= width {
		return []string{pickerLine(p, width, full, toneMuted, false)}
	}
	first := "Applied: " + applied
	second := "Preview: " + preview
	if same {
		const suffix = " (same)"
		available := width - ansiWidth("Preview: ") - ansiWidth(suffix)
		if available > 0 {
			second = "Preview: " + ansi.Truncate(preview, available, "…") + suffix
		} else {
			second += suffix
		}
	}
	return []string{
		pickerLine(p, width, first, toneMuted, false),
		pickerLine(p, width, second, toneMuted, false),
	}
}

func pickerErrorActionHints() []keyHint {
	return []keyHint{
		{Key: "Enter", Label: "Retry", Tone: toneMuted, Priority: 100},
		{Key: "Esc", Label: "Cancel", Tone: toneMuted, Priority: 100},
	}
}

func pickerErrorLineWithActions(p palette, width int, text string, hints []keyHint) string {
	if width <= 0 {
		return ""
	}
	text = clean(text)
	if ansiWidth(text)+3+keyHintsWidth(hints) > width {
		return ""
	}
	spans := []inlineSpan{
		{text: text, tone: toneBad, bold: true},
		{text: "   ", tone: toneSubtle},
	}
	spans = append(spans, keyHintSpans(width-ansiWidth(text)-3, hints)...)
	return renderInlineSpans(p, width, spans...)
}

func pickerErrorLines(state *themeState, p palette, width int) []string {
	if state.picker.err == "" || width <= 0 {
		return nil
	}
	message := clean(state.picker.err)
	actions := pickerErrorActionHints()
	if line := pickerErrorLineWithActions(p, width, "Could not save config: "+message, actions); line != "" {
		return []string{line}
	}
	if line := pickerErrorLineWithActions(p, width, "Save failed: "+message, actions); line != "" {
		return []string{line}
	}
	first := "Could not save config: " + message
	if ansiWidth(first) > width {
		first = "Save failed: " + message
	}
	if ansiWidth(first) > width {
		const prefix = "Save failed: "
		first = prefix + ansi.Truncate(message, max(0, width-ansiWidth(prefix)), "…")
	}
	lines := []string{pickerLine(p, width, first, toneBad, true)}
	if actionLine := renderKeyHints(p, width, actions); actionLine != "" {
		lines = append(lines, actionLine)
	}
	return lines
}

type pickerRowSpan struct {
	text string
	fg   color.Color
	bold bool
}

func renderPickerRow(width int, bg, defaultFg color.Color, spans []pickerRowSpan) string {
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
		if ansiWidth(text) > width-used {
			text = ansi.Truncate(text, width-used, "…")
		}
		if text == "" {
			break
		}
		style := lipgloss.NewStyle().Foreground(span.fg).Bold(span.bold)
		if bg != nil {
			style = style.Background(bg)
		}
		b.WriteString(style.Render(text))
		used += ansiWidth(text)
	}
	if used < width {
		style := lipgloss.NewStyle().Foreground(defaultFg)
		if bg != nil {
			style = style.Background(bg)
		}
		b.WriteString(style.Render(strings.Repeat(" ", width-used)))
	}
	return b.String()
}

func pickerSwatchSpans(entry ThemeEntry, count int) []pickerRowSpan {
	p := paletteForEntry(entry)
	colors := []color.Color{p.tokens.accent, p.tokens.brand, p.tokens.good, p.tokens.warn}
	spans := make([]pickerRowSpan, 0, count)
	for i := 0; i < count; i++ {
		fg := colors[min(i, len(colors)-1)]
		spans = append(spans, pickerRowSpan{text: "█", fg: fg})
	}
	return spans
}

func pickerRowEntry(entry ThemeEntry, applied, cursor bool, p palette, width int) string {
	if width <= 0 {
		return ""
	}
	cursorMark := " "
	if cursor {
		cursorMark = "▸"
	}
	appliedMark := " "
	if applied {
		appliedMark = "◆"
	}
	label := pickerEntryLabel(entry)
	class := pickerEntryClass(entry)
	tags := ""
	switch {
	case applied && cursor:
		tags = " applied+preview"
	case cursor:
		tags = " preview"
	case applied:
		tags = " applied"
	}
	build := func(swatchCount int, withTags bool) []pickerRowSpan {
		remaining := width - 3 - swatchCount - 1
		if remaining <= 0 {
			return nil
		}
		text := label
		if class != "" {
			text += " · " + class
		}
		if withTags && tags != "" {
			if ansiWidth(text+tags) <= remaining {
				text += tags
			} else if applied && cursor && ansiWidth(text+" preview") <= remaining {
				text += " preview"
			}
		}
		if ansiWidth(text) > remaining {
			if class != "" {
				suffix := " · " + class
				if ansiWidth(suffix) < remaining {
					text = ansi.Truncate(label, remaining-ansiWidth(suffix), "…") + suffix
				} else {
					text = ansi.Truncate(label, remaining, "…")
				}
			} else {
				text = ansi.Truncate(label, remaining, "…")
			}
		}
		spans := make([]pickerRowSpan, 0, 2+swatchCount+1)
		spans = append(spans,
			pickerRowSpan{text: cursorMark, fg: p.tokens.accent, bold: true},
			pickerRowSpan{text: appliedMark, fg: p.tokens.good, bold: true},
			pickerRowSpan{text: " ", fg: p.tokens.muted},
		)
		spans = append(spans, pickerSwatchSpans(entry, swatchCount)...)
		spans = append(spans,
			pickerRowSpan{text: " ", fg: p.tokens.muted},
			pickerRowSpan{text: text, fg: p.tokens.ink, bold: cursor},
		)
		return spans
	}
	attempts := []struct {
		swatch int
		tags   bool
	}{{4, true}, {4, false}, {2, true}, {2, false}}
	if width < 38 {
		attempts = []struct {
			swatch int
			tags   bool
		}{{2, true}, {2, false}, {1, true}, {1, false}}
	}
	for _, attempt := range attempts {
		if spans := build(attempt.swatch, attempt.tags); spans != nil {
			var bg color.Color
			if cursor {
				bg = p.tokens.surfaceSelected
			} else if applied {
				bg = p.tokens.surface
			}
			return renderPickerRow(width, bg, p.tokens.ink, spans)
		}
	}
	return renderPickerRow(width, nil, p.tokens.ink, []pickerRowSpan{{text: label, fg: p.tokens.ink}})
}

func pickerWindow(cursor, total, capacity int) (start, end int) {
	if total <= 0 || capacity <= 0 {
		return 0, 0
	}
	if capacity >= total {
		return 0, total
	}
	start = min(max(0, cursor-capacity+1), total-capacity)
	end = min(total, start+capacity)
	return start, end
}

func renderThemePicker(state *themeState, width, bodyHeight int) []string {
	if width <= 0 || bodyHeight <= 0 || !state.picker.open {
		return nil
	}
	entries := state.entries()
	total := len(entries)
	cursor := min(max(0, state.picker.cursor), total-1)
	entry := entries[cursor]
	appliedEntry := state.appliedEntry()
	previewPalette := state.palette()
	title := renderSectionRule(previewPalette, "Theme picker", width)
	statusLines := pickerStatusLines(state, previewPalette, width)
	errorLines := pickerErrorLines(state, previewPalette, width)

	includeTitle := len(statusLines)+len(errorLines)+3 <= bodyHeight
	for !includeTitle && len(statusLines) > 1 && len(statusLines)+len(errorLines)+2 > bodyHeight {
		if len(errorLines) > 0 && len(statusLines)+len(errorLines) <= bodyHeight {
			break
		}
		applied := pickerEntryLabel(appliedEntry)
		preview := pickerEntryLabel(entry)
		statusLines = []string{pickerLine(previewPalette, width, "Applied: "+applied+" · Preview: "+preview, toneMuted, false)}
	}
	top := make([]string, 0, len(statusLines)+len(errorLines)+1)
	if includeTitle {
		top = append(top, title)
	}
	top = append(top, statusLines...)
	top = append(top, errorLines...)
	if len(errorLines) > 0 && len(top) >= bodyHeight {
		return top[:min(len(top), bodyHeight)]
	}

	availableRows := bodyHeight - len(top) - 1 // reserve range line
	if availableRows < 1 {
		availableRows = 1
	}
	previewWidth := min(38, max(30, width/3))
	sideBySide := width >= 72 && bodyHeight >= 12 && width-4-previewWidth >= 16
	stackedPreview := !sideBySide && width >= 48 && bodyHeight >= 14

	var lines []string
	switch {
	case sideBySide:
		gap := 4
		listWidth := width - gap - previewWidth
		listRows := availableRows
		start, end := pickerWindow(cursor, total, listRows)
		rangeLine := renderInlineSpans(previewPalette, width,
			inlineSpan{text: fmt.Sprintf("Themes %d–%d/%d", start+1, end, total), tone: toneSubtle})
		listLines := make([]string, 0, end-start)
		for i := start; i < end; i++ {
			listLines = append(listLines, pickerRowEntry(entries[i], entries[i].ID == appliedEntry.ID, i == cursor, previewPalette, listWidth))
		}
		preview := pickerPreviewLines(entry, previewWidth, false)
		if len(preview) > availableRows {
			preview = preview[:availableRows]
		}
		columns := joinColumns([][]string{listLines, preview}, []int{listWidth, previewWidth}, gap)
		lines = append(top, rangeLine)
		lines = append(lines, columns...)
	case stackedPreview:
		preview := pickerPreviewLines(entry, width, true)
		previewHeight := min(len(preview), max(0, availableRows-1))
		preview = preview[:previewHeight]
		listRows := availableRows - previewHeight
		start, end := pickerWindow(cursor, total, listRows)
		rangeLine := renderInlineSpans(previewPalette, width,
			inlineSpan{text: fmt.Sprintf("Themes %d–%d/%d", start+1, end, total), tone: toneSubtle})
		listLines := make([]string, 0, end-start)
		for i := start; i < end; i++ {
			listLines = append(listLines, pickerRowEntry(entries[i], entries[i].ID == appliedEntry.ID, i == cursor, previewPalette, width))
		}
		lines = append(top, rangeLine)
		lines = append(lines, listLines...)
		lines = append(lines, preview...)
	default:
		listRows := availableRows
		start, end := pickerWindow(cursor, total, listRows)
		rangeLine := renderInlineSpans(previewPalette, width,
			inlineSpan{text: fmt.Sprintf("Themes %d–%d/%d", start+1, end, total), tone: toneSubtle})
		listLines := make([]string, 0, end-start)
		for i := start; i < end; i++ {
			listLines = append(listLines, pickerRowEntry(entries[i], entries[i].ID == appliedEntry.ID, i == cursor, previewPalette, width))
		}
		lines = append(top, rangeLine)
		lines = append(lines, listLines...)
	}
	if len(lines) > bodyHeight {
		lines = lines[:bodyHeight]
	}
	return lines
}

func pickerPreviewSparkline(width int, altitude bool) string {
	if width <= 0 {
		return ""
	}
	pattern := []rune("▄▅▆▇█▇▆▅▄▃▂▃▄▅▆▇█▇▆▅▄▃▂▁▂▃▄▅▆▇█▇▆▅▄▃▂▃▄▅▆▅")
	if altitude {
		pattern = []rune("▁▂▂▃▄▄▅▆▇█▇▆▅▅▆▇█▇▆▅▄▃▂▁▁▂▃▄▅▆▇█▇▆▅▄▃▂▂▃▄▃")
	}
	var b strings.Builder
	for i := 0; i < width; i++ {
		b.WriteRune(pattern[i%len(pattern)])
	}
	return b.String()
}

func pickerPreviewMetricCards(width int, compact bool) []metricCardSpec {
	const (
		altitudeLabel = "Altitude"
		altitudeValue = "32,000 ft"
		speedLabel    = "Ground Speed"
		speedValue    = "412 kt"
	)
	if compact {
		columns := fitMetricRowColumns(surfaceContentWidth(width), []metricRowColumnText{
			{label: altitudeLabel, value: altitudeValue},
			{label: speedLabel, value: speedValue},
		})
		return []metricCardSpec{
			{
				Label: altitudeLabel, Value: altitudeValue, Visual: pickerPreviewSparkline(columns.spark, true),
				Tone: toneNeutral, VisualTone: toneGood, FixedColumns: true,
				LabelWidth: columns.label, ValueWidth: columns.value,
			},
			{
				Label: speedLabel, Value: speedValue, Visual: pickerPreviewSparkline(columns.spark, false),
				Tone: toneNeutral, VisualTone: toneAccent, FixedColumns: true,
				LabelWidth: columns.label, ValueWidth: columns.value,
			},
		}
	}
	sparkWidth := surfaceContentWidth(width)
	return []metricCardSpec{
		{
			Label: altitudeLabel, Value: altitudeValue, Visual: pickerPreviewSparkline(sparkWidth, true),
			Tone: toneNeutral, VisualTone: toneGood,
		},
		{
			Label: speedLabel, Value: speedValue, Visual: pickerPreviewSparkline(sparkWidth, false),
			Tone: toneNeutral, VisualTone: toneAccent,
		},
	}
}

func pickerPreviewLines(entry ThemeEntry, width int, compact bool) []string {
	p := paletteForEntry(entry)
	lines := []string{renderSectionRule(p, "Preview · sample", width)}
	cards := pickerPreviewMetricCards(width, compact)
	if compact {
		lines = append(lines, renderMetricRows(p, cards, []int{width})...)
	} else {
		for _, card := range cards {
			lines = append(lines, renderMetricCard(p, card, width, false)...)
		}
	}
	lines = append(lines, renderSurfaceRow(p, width,
		inlineSpan{text: "● GOOD", tone: toneGood, bold: true},
		inlineSpan{text: "  "},
		inlineSpan{text: "▲ WARN", tone: toneWarn, bold: true},
		inlineSpan{text: "  "},
		inlineSpan{text: "■ BAD", tone: toneBad, bold: true},
	))
	return lines
}

func pickerKeyLines(width int, p palette) []string {
	if width <= 0 {
		return nil
	}
	wide := []keyHint{
		{Key: "↑↓", Label: "Preview", Tone: toneMuted, Priority: 100},
		{Key: "Enter", Label: "Apply & Save", Tone: toneMuted, Priority: 100},
		{Key: "Esc", Label: "Cancel", Tone: toneMuted, Priority: 100},
		{Key: "q", Label: "Quit", Tone: toneMuted, Priority: 100},
	}
	if keyHintsWidth(wide) <= width {
		return []string{renderKeyHints(p, width, wide)}
	}
	compact := []keyHint{
		{Key: "↑↓", Label: "Preview", Tone: toneMuted, Priority: 100},
		{Key: "Enter", Label: "Save", Tone: toneMuted, Priority: 100},
		{Key: "Esc", Label: "Cancel", Tone: toneMuted, Priority: 100},
		{Key: "q", Label: "Quit", Tone: toneMuted, Priority: 100},
	}
	if keyHintsWidth(compact) <= width {
		return []string{renderKeyHints(p, width, compact)}
	}
	var lines []string
	for _, row := range [][]keyHint{
		{
			{Key: "↑↓", Label: "Preview", Tone: toneMuted, Priority: 80},
			{Key: "Enter", Label: "Save", Tone: toneMuted, Priority: 100},
		},
		{
			{Key: "Esc", Label: "Cancel", Tone: toneMuted, Priority: 90},
			{Key: "q", Label: "Quit", Tone: toneMuted, Priority: 100},
		},
	} {
		if line := renderKeyHints(p, width, row); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func pickerKeysLine(width int, p palette) string {
	lines := pickerKeyLines(width, p)
	if len(lines) == 0 {
		return ""
	}
	return lines[0]
}
