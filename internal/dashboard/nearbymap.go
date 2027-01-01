package dashboard

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"aerolatch/internal/flight"
	"aerolatch/internal/mapview"

	"charm.land/lipgloss/v2"
)

const (
	nearbyMapMinWidth            = 24
	nearbyMapMinHeight           = 5
	nearbyMapPanDots             = 10.0
	nearbyMapZoomFactor          = 1.25
	nearbyMapScaleMinWidth       = 50
	nearbyMapScaleMinBodyHeight  = 10
	nearbyMapScaleMinBarCells    = 4
	nearbyMapScaleMaxBarCells    = 10
	nearbyMapScaleTargetBarCells = 6
)

func (m nearbyModel) mapCoverageNM() float64 {
	if m.snapshot.RadiusNM > 0 {
		return float64(m.snapshot.RadiusNM)
	}
	return 25
}

func (m nearbyModel) mapRadiusText() int {
	if m.snapshot.RadiusNM > 0 {
		return m.snapshot.RadiusNM
	}
	return 25
}

func (m *nearbyModel) markMapReference() {
	m.mapRefLat = m.snapshot.Location.Latitude
	m.mapRefLon = m.snapshot.Location.Longitude
	m.mapRefRadius = m.snapshot.RadiusNM
	m.mapRefSet = true
}

func (m nearbyModel) mapReferenceMatches() bool {
	return m.mapRefSet &&
		m.mapRefLat == m.snapshot.Location.Latitude &&
		m.mapRefLon == m.snapshot.Location.Longitude &&
		m.mapRefRadius == m.snapshot.RadiusNM
}

func (m *nearbyModel) updateMapReference() {
	if !m.mapRefSet || !m.mapReferenceMatches() {
		m.markMapReference()
		m.mapCameraReady = false
		m.mapCameraUser = false
	}
}

func (m *nearbyModel) toggleMapMode() {
	m.mapMode = !m.mapMode
	if m.mapMode {
		m.syncMapCamera()
	}
}

func (m *nearbyModel) syncMapCamera() {
	pane := m.mapPaneSize()
	if !pane.Valid() || m.mapCoverageNM() <= 0 {
		return
	}
	if !m.mapCameraReady || !m.mapReferenceMatches() || !m.mapCameraUser ||
		m.mapCamera == (mapview.Camera{}) {
		m.mapCamera = mapview.FitCamera(pane, m.mapCoverageNM())
		m.mapCameraReady = true
		m.mapCameraUser = false
	} else {
		m.mapCamera = m.mapCamera.Clamp(pane, m.mapCoverageNM())
	}
	m.markMapReference()
}

func (m nearbyModel) effectiveMapCamera(pane mapview.Viewport) mapview.Camera {
	if !pane.Valid() || m.mapCoverageNM() <= 0 {
		return mapview.Camera{}
	}
	if !m.mapCameraReady || !m.mapReferenceMatches() || !m.mapCameraUser ||
		m.mapCamera == (mapview.Camera{}) {
		return mapview.FitCamera(pane, m.mapCoverageNM())
	}
	return m.mapCamera.Clamp(pane, m.mapCoverageNM())
}

func (m *nearbyModel) panMap(eastDots, northDots float64) {
	pane := m.mapPaneSize()
	if !pane.Valid() {
		return
	}
	m.syncMapCamera()
	if !m.mapCameraReady {
		return
	}
	step := m.mapCamera.Scale * nearbyMapPanDots
	eastNM := eastDots * step
	northStep := m.mapCamera.Scale * nearbyMapPanDots
	northNM := northDots * northStep
	m.mapCamera = m.mapCamera.Pan(eastNM, northNM).Clamp(pane, m.mapCoverageNM())
	m.mapCameraUser = true
}

func (m *nearbyModel) zoomMap(factor float64) {
	pane := m.mapPaneSize()
	if !pane.Valid() {
		return
	}
	m.syncMapCamera()
	if !m.mapCameraReady {
		return
	}
	m.mapCamera = m.mapCamera.Zoom(factor).Clamp(pane, m.mapCoverageNM())
	m.mapCameraUser = true
}

func (m *nearbyModel) resetMapCamera() {
	pane := m.mapPaneSize()
	if !pane.Valid() {
		return
	}
	m.mapCamera = mapview.FitCamera(pane, m.mapCoverageNM())
	m.mapCameraReady = true
	m.mapCameraUser = false
	m.markMapReference()
}

func (m *nearbyModel) cycleMapSelection(rows []flight.NearbyAircraft, reverse bool) {
	if len(rows) == 0 {
		return
	}
	index := m.index(rows)
	if index < 0 {
		if reverse {
			index = len(rows) - 1
		} else {
			index = 0
		}
	} else if reverse {
		index = (index - 1 + len(rows)) % len(rows)
	} else {
		index = (index + 1) % len(rows)
	}
	m.selected = rows[index].Hex
	m.selectionLost = false
}

func (m nearbyModel) mapPaneSizeFor(bodyWidth, bodyHeight int) mapview.Viewport {
	if bodyWidth <= 0 || bodyHeight <= 0 {
		return mapview.Viewport{}
	}
	if m.layoutKind() == nearbyWide {
		widths := splitColumns(bodyWidth, 2, 4)
		if len(widths) == 2 {
			headerCount := len(m.mapHeaderLinesFor(widths[0], bodyHeight))
			return mapview.Viewport{Width: widths[0], Height: bodyHeight - headerCount}
		}
	}
	headerCount := len(m.mapHeaderLinesFor(bodyWidth, bodyHeight))
	return mapview.Viewport{Width: bodyWidth, Height: bodyHeight - headerCount - 1}
}

func (m nearbyModel) mapPaneSize() mapview.Viewport {
	if m.width < 38 || m.height < 14 {
		return mapview.Viewport{}
	}
	viewport := viewportWidth(m.width)
	header := m.nearbyHeaderLines(viewport)
	footer := m.nearbyFooterLines(viewport)
	bodyHeight := bodyHeightFor(m.height, len(header), len(footer))
	bodyWidth := nearbyContentWidth(m.width)
	return m.mapPaneSizeFor(bodyWidth, bodyHeight)
}

func mapCoverageNote(width int) string {
	return nearbyFitText(width,
		"outside search radius not sampled · observations may be incomplete",
		"outside search radius not sampled",
		"observations may be incomplete",
	)
}

func (m nearbyModel) mapBaseHeaderLines(width, bodyHeight int) []string {
	if width <= 0 {
		return nil
	}
	title := fmt.Sprintf("Map · %d nm search radius", m.mapRadiusText())
	lines := []string{renderInlineSpans(m.styles, width, inlineSpan{text: title, tone: toneMuted, bold: true})}
	if bodyHeight >= 12 && width >= 40 {
		lines = append(lines, renderInlineSpans(m.styles, width, inlineSpan{text: mapCoverageNote(width), tone: toneSubtle}))
	}
	return lines
}

func nearbyMapScaleVisible(width, bodyHeight int) bool {
	return width >= nearbyMapScaleMinWidth && bodyHeight >= nearbyMapScaleMinBodyHeight
}

func nearbyMapScaleMaxCellsForWidth(width int) int {
	if width <= 0 {
		return 0
	}
	cells := width / 6
	if cells > nearbyMapScaleMaxBarCells {
		cells = nearbyMapScaleMaxBarCells
	}
	if cells < nearbyMapScaleMinBarCells {
		return 0
	}
	return cells
}

type nearbyMapScaleChoice struct {
	NM    float64
	Cells int
}

func chooseNearbyMapScale(scale float64, width int) (nearbyMapScaleChoice, bool) {
	if math.IsNaN(scale) || math.IsInf(scale, 0) || scale <= 0 {
		return nearbyMapScaleChoice{}, false
	}
	maxCells := nearbyMapScaleMaxCellsForWidth(width)
	if maxCells < nearbyMapScaleMinBarCells {
		return nearbyMapScaleChoice{}, false
	}
	targetCells := nearbyMapScaleTargetBarCells
	if targetCells > maxCells {
		targetCells = maxCells
	}
	desiredNM := float64(targetCells) * 2 * scale
	if desiredNM <= 0 || math.IsNaN(desiredNM) || math.IsInf(desiredNM, 0) {
		return nearbyMapScaleChoice{}, false
	}
	exponent := int(math.Floor(math.Log10(desiredNM)))
	best := nearbyMapScaleChoice{}
	bestScore := 0.0
	found := false
	for e := exponent - 2; e <= exponent+2; e++ {
		power := math.Pow(10, float64(e))
		for _, mantissa := range []float64{1, 2, 5} {
			nm := mantissa * power
			if nm <= 0 || math.IsNaN(nm) || math.IsInf(nm, 0) {
				continue
			}
			cells := int(math.Round(nm / (2 * scale)))
			if cells < nearbyMapScaleMinBarCells || cells > maxCells {
				continue
			}
			score := math.Abs(math.Log(nm / desiredNM))
			if !found || score < bestScore-1e-12 || (math.Abs(score-bestScore) <= 1e-12 && nm < best.NM) {
				best = nearbyMapScaleChoice{NM: nm, Cells: cells}
				bestScore = score
				found = true
			}
		}
	}
	return best, found
}

func formatNearbyMapScaleNM(nm float64) string {
	if nm >= 1 && math.Abs(nm-math.Round(nm)) < 1e-9 {
		return strconv.FormatInt(int64(math.Round(nm)), 10)
	}
	exponent := int(math.Floor(math.Log10(nm)))
	decimals := 0
	if exponent < 0 {
		decimals = -exponent
	}
	if decimals > 6 {
		decimals = 6
	}
	value := strconv.FormatFloat(nm, 'f', decimals, 64)
	if strings.Contains(value, ".") {
		value = strings.TrimRight(value, "0")
		value = strings.TrimRight(value, ".")
	}
	return value
}

func formatNearbyMapScaleBar(cells int) string {
	dashes := cells - 2
	if dashes < 1 {
		dashes = 1
	}
	return "├" + strings.Repeat("─", dashes) + "┤"
}

func (m nearbyModel) mapScaleLine(camera mapview.Camera, width int) (string, bool) {
	choice, ok := chooseNearbyMapScale(camera.Scale, width)
	if !ok {
		return "", false
	}
	label := "Scale " + formatNearbyMapScaleNM(choice.NM) + " nm "
	bar := formatNearbyMapScaleBar(choice.Cells)
	if ansiWidth(label+bar) > width {
		return "", false
	}
	line := renderInlineSpans(m.styles, width,
		inlineSpan{text: "Scale ", tone: toneSubtle},
		inlineSpan{text: formatNearbyMapScaleNM(choice.NM) + " nm ", tone: toneMuted},
		inlineSpan{text: bar, tone: toneMuted},
	)
	return line, true
}

func (m nearbyModel) mapPaneForHeaderState(width, bodyHeight int, includeScale bool) mapview.Viewport {
	headerCount := len(m.mapBaseHeaderLines(width, bodyHeight))
	height := bodyHeight - headerCount
	if m.layoutKind() != nearbyWide {
		height--
	}
	if includeScale {
		height--
	}
	if height < 0 {
		height = 0
	}
	return mapview.Viewport{Width: width, Height: height}
}

func (m nearbyModel) mapHeaderLinesFor(width, bodyHeight int) []string {
	if width <= 0 {
		return nil
	}
	lines := m.mapBaseHeaderLines(width, bodyHeight)
	if nearbyMapScaleVisible(width, bodyHeight) {
		pane := m.mapPaneForHeaderState(width, bodyHeight, true)
		if pane.Valid() {
			if line, ok := m.mapScaleLine(m.effectiveMapCamera(pane), width); ok {
				lines = append(lines, line)
			}
		}
	}
	return lines
}

func (m nearbyModel) mapAircraft(rows []flight.NearbyAircraft) []mapview.Aircraft {
	aircraft := make([]mapview.Aircraft, 0, len(rows))
	for _, row := range rows {
		lat, lon := math.NaN(), math.NaN()
		if row.Latitude != nil {
			lat = *row.Latitude
		}
		if row.Longitude != nil {
			lon = *row.Longitude
		}
		var track *float64
		if row.Track != nil {
			value := *row.Track
			track = &value
		}
		current := m.rowCurrent(row)
		selected := current && m.snapshot.Status == "visible" && row.Hex == m.selected
		aircraft = append(aircraft, mapview.Aircraft{
			Hex:      row.Hex,
			Label:    nearbyCallsign(row.Aircraft),
			Lat:      lat,
			Lon:      lon,
			Track:    track,
			OnGround: row.OnGround != nil && *row.OnGround,
			Current:  current,
			Selected: selected,
		})
	}
	return aircraft
}

func (m nearbyModel) mapSceneOptions(pane mapview.Viewport, rows []flight.NearbyAircraft) mapview.SceneOptions {
	return mapview.SceneOptions{
		StaticOptions: mapview.StaticOptions{
			ReferenceLat: m.snapshot.Location.Latitude,
			ReferenceLon: m.snapshot.Location.Longitude,
			CoverageNM:   m.mapCoverageNM(),
			Viewport:     pane,
			Camera:       m.effectiveMapCamera(pane),
			Layers:       mapview.LayerAll,
		},
		Aircraft: m.mapAircraft(rows),
	}
}

func (m nearbyModel) mapRoleStyle(role mapview.Role) lipgloss.Style {
	switch role {
	case mapview.RoleCoastlineInside:
		return m.styles.defaultTone(toneNeutral, false)
	case mapview.RoleCoastlineOutside, mapview.RoleBoundaryOutside:
		return m.styles.defaultTone(toneSubtle, false)
	case mapview.RoleBoundaryInside:
		return m.styles.defaultTone(toneMuted, false)
	case mapview.RoleCoverageRing:
		return m.styles.defaultTone(toneAccent, false)
	case mapview.RoleReference:
		return m.styles.defaultTone(toneAccent, true)
	case mapview.RoleTrackVector:
		return m.styles.defaultTone(toneGood, true)
	case mapview.RoleCountryLabel:
		return m.styles.defaultTone(toneSubtle, false)
	case mapview.RoleAircraftRetained:
		return m.styles.defaultTone(toneMuted, false)
	case mapview.RoleAircraftCurrent:
		return m.styles.defaultTone(toneGood, true)
	case mapview.RoleAircraftSelected:
		return m.styles.defaultTone(toneAccent, true)
	default:
		return m.styles.defaultTone(toneNeutral, false)
	}
}

func (m nearbyModel) renderMapPane(pane mapview.Viewport, rows []flight.NearbyAircraft) ([]string, bool) {
	if !pane.Valid() || pane.Width < nearbyMapMinWidth || pane.Height < nearbyMapMinHeight {
		return nil, false
	}
	frame, err := mapview.RenderScene(m.mapSceneOptions(pane, rows))
	if err != nil {
		return nil, false
	}
	lines := make([]string, pane.Height)
	for row := 0; row < pane.Height && row < frame.Height; row++ {
		var builder strings.Builder
		lastRole := mapview.Role(255)
		var run strings.Builder
		flush := func() {
			if run.Len() == 0 {
				return
			}
			builder.WriteString(m.mapRoleStyle(lastRole).Render(run.String()))
			run.Reset()
		}
		for col := 0; col < pane.Width && col < frame.Width; col++ {
			cell := frame.CellAt(col, row)
			glyph := cell.Rune
			if glyph == 0 {
				glyph = ' '
			}
			if cell.Role != lastRole {
				flush()
				lastRole = cell.Role
			}
			run.WriteRune(glyph)
		}
		flush()
		lines[row] = builder.String()
	}
	return lines, true
}

func (m nearbyModel) mapPlaceholderLines(width, maxHeight int) []string {
	if maxHeight <= 0 || width <= 0 {
		return nil
	}
	lines := []string{renderInlineSpans(m.styles, width,
		inlineSpan{text: nearbyFitText(width, "Map pane too small · resize terminal", "Map pane too small", "Resize"), tone: toneMuted})}
	if maxHeight >= 2 {
		lines = append(lines, renderInlineSpans(m.styles, width,
			inlineSpan{text: nearbyFitText(width, "Resize terminal to show the map", "Resize to show map"), tone: toneSubtle}))
	}
	if len(lines) > maxHeight {
		lines = lines[:maxHeight]
	}
	return lines
}

func (m nearbyModel) mapSelectedStrip(width int, rows []flight.NearbyAircraft, index int) string {
	if width <= 0 {
		return ""
	}
	if m.snapshot.Error != "" {
		return renderInlineSpans(m.styles, width, inlineSpan{
			text: nearbyFitText(width, "Retained observations are not selectable", "Not selectable"),
			tone: toneWarn,
		})
	}
	if index < 0 || index >= len(rows) {
		message := "Select an aircraft with Tab / Shift+Tab"
		if len(rows) == 0 {
			switch {
			case !m.received:
				message = "Waiting for aircraft…"
			case m.finished:
				message = "STOPPED · No fresh positions in radius"
			default:
				message = "No fresh positions in radius"
			}
		} else if m.selectionLost {
			message = "Selection lost · use Tab / Shift+Tab to select again"
		}
		if m.finished && len(rows) > 0 {
			message = "STOPPED · " + message
		}
		return renderInlineSpans(m.styles, width, inlineSpan{text: message, tone: toneMuted})
	}
	return m.compactAircraftRow(rows[index], true, width)
}

func (m nearbyModel) mapColumnLines(width, bodyHeight int, rows []flight.NearbyAircraft) []string {
	header := m.mapHeaderLinesFor(width, bodyHeight)
	maxMapHeight := bodyHeight - len(header)
	if maxMapHeight < 0 {
		maxMapHeight = 0
	}
	pane := mapview.Viewport{Width: width, Height: maxMapHeight}
	lines := append([]string{}, header...)
	if mapLines, ok := m.renderMapPane(pane, rows); ok {
		lines = append(lines, mapLines...)
	} else {
		lines = append(lines, m.mapPlaceholderLines(width, maxMapHeight)...)
	}
	if len(lines) > bodyHeight {
		lines = lines[:bodyHeight]
	}
	return lines
}

func (m nearbyModel) mapFullWidthBodyLines(width, bodyHeight int, rows []flight.NearbyAircraft, index int) []string {
	header := m.mapHeaderLinesFor(width, bodyHeight)
	maxMapHeight := bodyHeight - len(header) - 1
	if maxMapHeight < 0 {
		maxMapHeight = 0
	}
	pane := mapview.Viewport{Width: width, Height: maxMapHeight}
	lines := append([]string{}, header...)
	if mapLines, ok := m.renderMapPane(pane, rows); ok {
		lines = append(lines, mapLines...)
	} else {
		lines = append(lines, m.mapPlaceholderLines(width, maxMapHeight)...)
	}
	if len(lines) < bodyHeight {
		lines = append(lines, m.mapSelectedStrip(width, rows, index))
	}
	if len(lines) > bodyHeight {
		lines = lines[:bodyHeight]
	}
	return lines
}

func (m nearbyModel) nearbyMapBodyLines(width, bodyHeight int, rows []flight.NearbyAircraft, index int) []string {
	if m.layoutKind() == nearbyWide {
		widths := splitColumns(width, 2, 4)
		if len(widths) == 2 {
			mapColumn := m.mapColumnLines(widths[0], bodyHeight, rows)
			detail := m.detailedPreviewLines(widths[1], rows, index, true)
			body := joinColumns([][]string{mapColumn, detail}, widths, 4)
			if len(body) > bodyHeight {
				body = body[:bodyHeight]
			}
			return body
		}
	}
	return m.mapFullWidthBodyLines(width, bodyHeight, rows, index)
}

func (m nearbyModel) nearbyMapKeys(width int) string {
	hints := []keyHint{
		{Key: "m", Label: "List", Tone: toneMuted, Priority: 100},
		{Key: "←↑↓→", Label: "Pan", Tone: toneMuted, Priority: 90},
		{Key: "+/-", Label: "Zoom", Tone: toneMuted, Priority: 85},
		{Key: "0", Label: "Reset", Tone: toneMuted, Priority: 80},
		{Key: "Tab", Label: "Aircraft", Tone: toneMuted, Priority: 80},
		{Key: "Enter", Label: "Track", Tone: toneMuted, Priority: 70},
		{Key: "T", Label: "Theme", Tone: toneMuted, Priority: 75},
		{Key: "?", Label: "Help", Tone: toneMuted, Priority: 95},
		{Key: "q", Label: "Quit", Tone: toneMuted, Priority: 95},
	}
	if m.detailDisabled {
		hints[5] = keyHint{Key: "Enter", Label: "Unavailable", Tone: toneSubtle, Priority: 60}
	}
	return renderKeyHints(m.styles, width, hints)
}

func (m nearbyModel) mapHelpControlHints() []keyHint {
	hints := []keyHint{
		{Key: "m", Label: "List", Tone: toneMuted, Priority: 100},
		{Key: "←↑↓→ / h j k l", Label: "Pan", Tone: toneMuted, Priority: 95},
		{Key: "+ / =", Label: "Zoom In", Tone: toneMuted, Priority: 85},
		{Key: "- / _", Label: "Zoom Out", Tone: toneMuted, Priority: 80},
		{Key: "0", Label: "Reset", Tone: toneMuted, Priority: 75},
		{Key: "Tab", Label: "Aircraft", Tone: toneMuted, Priority: 90},
		{Key: "Shift+Tab", Label: "Previous", Tone: toneMuted, Priority: 70},
		{Key: "Enter", Label: "Track", Tone: toneMuted, Priority: 80},
		{Key: "T", Label: "Theme", Tone: toneMuted, Priority: 85},
		{Key: "? / Esc", Label: "Close Help", Tone: toneMuted, Priority: 100},
		{Key: "q / Ctrl+C", Label: "Quit", Tone: toneMuted, Priority: 95},
	}
	if m.detailDisabled {
		hints[7] = keyHint{Key: "Enter", Label: "Unavailable", Tone: toneSubtle, Priority: 60}
	}
	return hints
}

func nearbyMapHelpDescriptions() []string {
	return []string{
		"⊕ is the search-centre crosshair — not your position.",
		"Search radius is the provider query; outside search radius not sampled.",
		"Scale reflects current zoom; search radius stays fixed.",
		"Observations may be incomplete; map zoom does not add data.",
		"Aircraft priority: selected then current; retained/error rows are not selectable.",
		"Callsigns suppress on collision; markers remain.",
		"Country labels use Natural Earth (public domain) and avoid aircraft.",
		"Map requires Unicode Braille U+2800–U+28FF; Nerd Fonts are not required.",
		"List remains default; [m] switches between List and Map.",
	}
}

func (m *nearbyModel) copyMapStateFrom(previous nearbyModel) {
	m.mapMode = previous.mapMode
	m.mapCamera = previous.mapCamera
	m.mapCameraReady = previous.mapCameraReady
	m.mapCameraUser = previous.mapCameraUser
	m.mapRefLat = previous.mapRefLat
	m.mapRefLon = previous.mapRefLon
	m.mapRefRadius = previous.mapRefRadius
	m.mapRefSet = previous.mapRefSet
}
