package dashboard

import (
	"context"
	"fmt"
	"io"
	"strings"

	"aerolatch/internal/flight"

	tea "charm.land/bubbletea/v2"
)

// PlaceOptions controls optional place-picker presentation.
type PlaceOptions struct {
	Theme   Theme
	Catalog *ThemeCatalog
}

// ChoosePlace uses a cancellable terminal picker. JSON/nonterminal callers
// instead receive candidate IDs from the CLI and never consume stdin.
func ChoosePlace(ctx context.Context, input io.Reader, output io.Writer, places []flight.Location) (*flight.Location, error) {
	return ChoosePlaceWithOptions(ctx, input, output, places, PlaceOptions{})
}

// ChoosePlaceWithOptions runs the terminal picker with optional theme selection.
func ChoosePlaceWithOptions(ctx context.Context, input io.Reader, output io.Writer, places []flight.Location, options PlaceOptions) (*flight.Location, error) {
	m := placeModel{places: places, width: 80, height: 24, styles: newPaletteForCatalog(options.Theme, options.Catalog)}
	final, err := tea.NewProgram(m, tea.WithInput(input), tea.WithOutput(output),
		tea.WithWindowSize(80, 24), tea.WithContext(ctx), tea.WithoutSignalHandler()).Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	if result, ok := final.(placeModel); ok && result.chosen {
		place := result.places[result.index]
		return &place, nil
	}
	return nil, nil
}

type placeModel struct {
	places        []flight.Location
	index         int
	width, height int
	chosen        bool
	styles        palette
}

func (m placeModel) Init() tea.Cmd { return nil }

func (m placeModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.KeyPressMsg:
		switch msg.String() {
		case "up", "k":
			m.index = max(0, m.index-1)
		case "down", "j":
			m.index = min(max(0, len(m.places)-1), m.index+1)
		case "q", "esc", "ctrl+c":
			return m, tea.Quit
		case "enter":
			if len(m.places) > 0 {
				m.chosen = true
				return m, tea.Quit
			}
		}
	}
	return m, nil
}

func placeSubtitle(width int) string {
	candidates := []string{
		"Several places match. Distances use the selected city point.",
		"Several places match. Distances use the city point.",
		"Several places match. Pick one.",
		"Pick a place.",
		"Pick one.",
	}
	for _, candidate := range candidates {
		if ansiWidth(candidate) <= width {
			return candidate
		}
	}
	return candidates[len(candidates)-1]
}

func (m placeModel) headerLines(width int) []string {
	const fullBrand = "AEROLATCH / CHOOSE LOCATION"
	brandLine := m.styles.brand.Render("AEROLATCH") + m.styles.muted.Render(" / CHOOSE LOCATION")
	if ansiWidth(fullBrand) > width {
		brandLine = m.styles.brand.Render("AEROLATCH")
	}
	return []string{
		fit(brandLine, width),
		renderInlineSpans(m.styles, width, inlineSpan{text: placeSubtitle(width), tone: toneMuted}),
		"",
	}
}

func (m placeModel) footerLines(width int) []string {
	hints := []keyHint{
		{Key: "↑↓", Label: "Select", Tone: toneMuted, Priority: 100},
		{Key: "Enter", Label: "Choose", Tone: toneMuted, Priority: 90},
		{Key: "Esc / q", Label: "Quit", Tone: toneMuted, Priority: 80},
	}
	footer := []string{""}
	for _, row := range wrapKeyHints(width, hints) {
		if line := renderKeyHints(m.styles, width, row); line != "" {
			footer = append(footer, line)
		}
	}
	return footer
}

func placeMarkerSpan(selected bool) inlineSpan {
	if selected {
		return inlineSpan{text: "▸ ", tone: toneAccent, bold: true}
	}
	return inlineSpan{text: "  ", tone: toneMuted}
}

func placeLabelSpan(location flight.Location, selected bool) inlineSpan {
	tone := toneNeutral
	if selected {
		tone = toneAccent
	}
	return inlineSpan{text: clean(location.Label()), tone: tone, bold: true}
}

func placeCoordinates(location flight.Location) string {
	return fmt.Sprintf("%.5f, %.5f", location.Latitude, location.Longitude)
}

func placeID(location flight.Location) string {
	return fmt.Sprintf("ID %d", location.ID)
}

func placeDetailWidth(location flight.Location) int {
	return ansiWidth(placeCoordinates(location)) + ansiWidth(" · ") + ansiWidth(placeID(location))
}

func (m placeModel) twoLineDetailFits(width int) bool {
	contentWidth := surfaceContentWidth(width)
	for _, location := range m.places {
		if placeDetailWidth(location) > contentWidth {
			return false
		}
	}
	return true
}

func placeRowSpans(location flight.Location, selected bool) []inlineSpan {
	return []inlineSpan{
		placeMarkerSpan(selected),
		placeLabelSpan(location, selected),
		{text: " · ", tone: toneSubtle},
		{text: placeCoordinates(location), tone: toneMuted},
		{text: " · ", tone: toneSubtle},
		{text: placeID(location), tone: toneMuted},
	}
}

func placeDetailSpans(location flight.Location, width int) []inlineSpan {
	coords := placeCoordinates(location)
	sep := " · "
	id := placeID(location)
	detailWidth := placeDetailWidth(location)
	indent := 0
	contentWidth := surfaceContentWidth(width)
	switch {
	case contentWidth >= 2+detailWidth:
		indent = 2
	case contentWidth >= 1+detailWidth:
		indent = 1
	}
	spans := make([]inlineSpan, 0, 4)
	if indent > 0 {
		spans = append(spans, inlineSpan{text: strings.Repeat(" ", indent), tone: toneMuted})
	}
	return append(spans,
		inlineSpan{text: coords, tone: toneMuted},
		inlineSpan{text: sep, tone: toneSubtle},
		inlineSpan{text: id, tone: toneMuted},
	)
}

func placeCompactRowSpans(location flight.Location, selected bool) []inlineSpan {
	idTone := toneNeutral
	if selected {
		idTone = toneAccent
	}
	return []inlineSpan{
		placeMarkerSpan(selected),
		{text: placeID(location), tone: idTone, bold: true},
		{text: " · ", tone: toneSubtle},
		placeLabelSpan(location, selected),
		{text: " · ", tone: toneSubtle},
		{text: placeCoordinates(location), tone: toneMuted},
	}
}

func placeRowRenderer(p palette, selected bool) func(palette, int, ...inlineSpan) string {
	if selected {
		return renderSelectedSurfaceRow
	}
	return renderSurfaceRow
}

func (m placeModel) renderPlaceRow(location flight.Location, selected bool, width int) string {
	render := placeRowRenderer(m.styles, selected)
	return render(m.styles, width, placeRowSpans(location, selected)...)
}

func (m placeModel) renderTwoLineRow(location flight.Location, selected bool, width int) []string {
	render := placeRowRenderer(m.styles, selected)
	line1 := render(m.styles, width, placeMarkerSpan(selected), placeLabelSpan(location, selected))
	line2 := render(m.styles, width, placeDetailSpans(location, width)...)
	return []string{line1, line2}
}

func (m placeModel) renderCompactRow(location flight.Location, selected bool, width int) string {
	render := placeRowRenderer(m.styles, selected)
	return render(m.styles, width, placeCompactRowSpans(location, selected)...)
}

func (m placeModel) bodyLines(width, height int) []string {
	if height <= 0 || len(m.places) == 0 {
		return nil
	}
	selected := min(max(0, m.index), len(m.places)-1)
	if m.width >= 80 {
		offset := max(0, selected-height+1)
		end := min(len(m.places), offset+height)
		lines := make([]string, 0, end-offset)
		for i := offset; i < end; i++ {
			lines = append(lines, m.renderPlaceRow(m.places[i], i == selected, width))
		}
		return lines
	}
	if height >= 4 && m.twoLineDetailFits(width) {
		capacity := max(1, height/2)
		offset := max(0, selected-capacity+1)
		end := min(len(m.places), offset+capacity)
		lines := make([]string, 0, (end-offset)*2)
		for i := offset; i < end; i++ {
			lines = append(lines, m.renderTwoLineRow(m.places[i], i == selected, width)...)
		}
		return lines
	}
	capacity := max(1, height)
	offset := max(0, selected-capacity+1)
	end := min(len(m.places), offset+capacity)
	lines := make([]string, 0, end-offset)
	for i := offset; i < end; i++ {
		lines = append(lines, m.renderCompactRow(m.places[i], i == selected, width))
	}
	return lines
}

func (m placeModel) View() tea.View {
	if m.width <= 0 || m.height <= 0 {
		return m.styles.themedView("", m.width, m.height)
	}
	viewport := viewportWidth(m.width)
	bodyWidth := nearbyContentWidth(m.width)
	header := m.headerLines(viewport)
	footer := m.footerLines(viewport)
	body := m.bodyLines(bodyWidth, bodyHeightFor(m.height, len(header), len(footer)))
	rows := composeViewport(header, body, footer, viewport, bodyWidth, m.height)
	return m.styles.themedView(strings.Join(rows, "\n"), m.width, m.height)
}
