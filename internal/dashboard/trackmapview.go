package dashboard

import (
	"fmt"
	"math"
	"strings"

	"aerolatch/internal/flight"
	"aerolatch/internal/geo"
	"aerolatch/internal/mapview"
	"aerolatch/internal/trackmap"
)

const (
	trackMapMinWidth   = nearbyMapMinWidth
	trackMapMinHeight  = nearbyMapMinHeight
	trackMapMaxZoomIn  = 16.0
	trackMapMaxZoomOut = 2.0
	trackMapRouteNote  = "Dashed = reference, not flown path"
	trackMapFollowHelp = "[f] Follow aircraft: centers on the current aircraft and preserves zoom; pauses when the current position is unavailable or the track is STALE; zoom remains available, and pan or 0 exits follow (0 restores the route overview)."
)

type trackMapLayout struct {
	wide           bool
	bodyWidth      int
	bodyHeight     int
	mapColumnWidth int
	sidebarWidth   int
	gap            int
	stripHeight    int
	paneViewport   mapview.Viewport
}

func trackMapContentWidth(terminalWidth int) int {
	return nearbyContentWidth(terminalWidth)
}

func (m model) trackMapLayoutInfo() (trackMapLayout, int) {
	viewport := viewportWidth(m.width)
	bodyWidth := trackMapContentWidth(m.width)
	headerRows := len(m.headerLines(viewport))
	available := bodyHeightFor(m.height, headerRows, 2)
	return m.trackMapLayoutFor(bodyWidth, available), available
}

func (m model) trackMapLayoutFor(bodyWidth, bodyHeight int) trackMapLayout {
	layout := trackMapLayout{bodyWidth: bodyWidth, bodyHeight: bodyHeight}
	if bodyWidth <= 0 || bodyHeight <= 0 {
		return layout
	}
	if m.width >= 100 && m.height >= 24 {
		gap := 4
		mapWidth := max(50, bodyWidth*66/100)
		sidebarWidth := bodyWidth - mapWidth - gap
		if sidebarWidth < 24 {
			sidebarWidth = min(24, max(0, bodyWidth-gap-trackMapMinWidth))
			mapWidth = bodyWidth - gap - sidebarWidth
		}
		if mapWidth >= trackMapMinWidth && sidebarWidth >= 20 {
			layout.wide = true
			layout.gap = gap
			layout.mapColumnWidth = mapWidth
			layout.sidebarWidth = sidebarWidth
			layout.paneViewport = mapview.Viewport{Width: mapWidth, Height: bodyHeight}
			return layout
		}
	}
	stripHeight := 0
	if bodyHeight >= trackMapMinHeight+3 {
		stripHeight = 3
	} else if bodyHeight > trackMapMinHeight {
		stripHeight = bodyHeight - trackMapMinHeight
	}
	if stripHeight > bodyHeight {
		stripHeight = bodyHeight
	}
	layout.stripHeight = stripHeight
	layout.mapColumnWidth = bodyWidth
	layout.paneViewport = mapview.Viewport{Width: bodyWidth, Height: bodyHeight - stripHeight}
	return layout
}

func (m model) trackMapBuildOptions(scaleBodyHeight int) trackmap.BuildOptions {
	return trackmap.BuildOptions{
		Stale:           m.state() == "STALE",
		ScaleBodyHeight: scaleBodyHeight,
	}
}

func (m model) trackMapSceneFor(layout trackMapLayout, bodyHeight int) trackmap.Scene {
	camera := mapview.Camera{}
	if m.mapCameraReady {
		camera = m.mapCamera
	}
	return trackmap.BuildScene(m.snapshot, layout.paneViewport, camera, m.trackMapBuildOptions(bodyHeight))
}

func trackMapCameraValid(camera mapview.Camera) bool {
	for _, value := range []float64{camera.CenterEastNM, camera.CenterNorthNM, camera.Scale} {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return false
		}
	}
	return camera.Scale > 0
}

func clampTrackMapCamera(camera, fit mapview.Camera, extentNM float64, viewport mapview.Viewport) mapview.Camera {
	if !trackMapCameraValid(fit) || !viewport.Valid() {
		return mapview.Camera{}
	}
	if !trackMapCameraValid(camera) {
		return fit
	}
	if math.IsNaN(extentNM) || math.IsInf(extentNM, 0) || extentNM <= 0 {
		return fit
	}
	minScale := fit.Scale / trackMapMaxZoomIn
	maxScale := fit.Scale * trackMapMaxZoomOut
	if camera.Scale < minScale {
		camera.Scale = minScale
	} else if camera.Scale > maxScale {
		camera.Scale = maxScale
	}
	radius := math.Hypot(camera.CenterEastNM, camera.CenterNorthNM)
	if radius > extentNM && radius > 0 {
		scale := extentNM / radius
		camera.CenterEastNM *= scale
		camera.CenterNorthNM *= scale
	}
	if !trackMapCameraValid(camera) {
		return fit
	}
	return camera
}

func trackMapEndpointSignature(endpoint trackmap.Endpoint) string {
	lat, lon, hasCoordinates := endpoint.Coordinates()
	if !hasCoordinates {
		lat, lon = 0, 0
	}
	return fmt.Sprintf("%t|%s|%s|%s|%s|%t|%.6f,%.6f",
		endpoint.Present, endpoint.Source, endpoint.Airport.IATA, endpoint.Airport.ICAO,
		clean(endpoint.Airport.Name), endpoint.CoordinatesAvailable, lat, lon)
}

// trackMapGeometrySignature is a stable route/projection signature. It excludes
// volatile fields such as callsigns, fix ages and aircraft positions so polling
// and freshness-only updates do not reset a user-adjusted camera.
func trackMapGeometrySignature(scene trackmap.Scene) string {
	if !scene.Available {
		return ""
	}
	reference := "-"
	if scene.Route.ReferenceDestination != nil {
		reference = trackMapEndpointSignature(*scene.Route.ReferenceDestination)
	}
	return strings.Join([]string{
		trackMapEndpointSignature(scene.Route.Origin),
		trackMapEndpointSignature(scene.Route.Destination),
		reference,
		"source=" + scene.Route.RouteSource,
		fmt.Sprintf("override=%t", scene.Route.Overridden),
		fmt.Sprintf("matched=%t", scene.Route.MatchedSwedavia),
		fmt.Sprintf("ignored_stale=%t", scene.Route.MatchedSwedaviaIgnoredStale),
		fmt.Sprintf("path=%t", scene.Route.PathAvailable),
		"focus=" + string(scene.Focus.Mode),
		fmt.Sprintf("origin=%.6f,%.6f", scene.OriginLat, scene.OriginLon),
	}, "|")
}

func (m *model) adoptTrackMapFit(scene trackmap.Scene, layout trackMapLayout, signature string) {
	m.mapCamera = scene.Camera
	m.mapFitCamera = scene.Camera
	m.mapExtentNM = scene.Focus.ExtentNM
	m.mapPaneViewport = layout.paneViewport
	m.mapCameraReady = true
	m.mapCameraUser = false
	m.mapCameraSignature = signature
}

func (m *model) resetTrackMapCameraState() {
	m.mapCamera = mapview.Camera{}
	m.mapFitCamera = mapview.Camera{}
	m.mapExtentNM = 0
	m.mapPaneViewport = mapview.Viewport{}
	m.mapCameraReady = false
	m.mapCameraUser = false
	m.mapCameraSignature = ""
}

func (m *model) syncTrackMapCamera() {
	if !m.mapMode {
		return
	}
	layout, bodyHeight := m.trackMapLayoutInfo()
	if !layout.paneViewport.Valid() ||
		layout.paneViewport.Width < trackMapMinWidth ||
		layout.paneViewport.Height < trackMapMinHeight {
		if m.mapFollow {
			m.mapFollowPaused = true
			return
		}
		m.resetTrackMapCameraState()
		return
	}
	fitScene := trackmap.BuildScene(m.snapshot, layout.paneViewport, mapview.Camera{}, m.trackMapBuildOptions(bodyHeight))
	if !fitScene.Available || fitScene.Focus.Mode == trackmap.FocusNone || !trackMapCameraValid(fitScene.Camera) {
		if m.mapFollow {
			m.mapFollowPaused = true
			return
		}
		m.resetTrackMapCameraState()
		return
	}
	signature := trackMapGeometrySignature(fitScene)
	if m.mapFollow {
		m.syncTrackMapFollowCamera(layout, fitScene, signature)
		return
	}
	if !m.mapCameraReady || m.mapCameraSignature != signature {
		m.adoptTrackMapFit(fitScene, layout, signature)
		return
	}
	if m.mapPaneViewport == layout.paneViewport {
		return
	}
	m.mapFitCamera = fitScene.Camera
	m.mapExtentNM = fitScene.Focus.ExtentNM
	m.mapPaneViewport = layout.paneViewport
	if m.mapCameraUser {
		m.mapCamera = clampTrackMapCamera(m.mapCamera, m.mapFitCamera, m.mapExtentNM, layout.paneViewport)
		return
	}
	m.mapCamera = m.mapFitCamera
}

func (m model) trackMapFollowTarget(scene trackmap.Scene) (float64, float64, bool) {
	if m.state() == "STALE" || !scene.Available {
		return 0, 0, false
	}
	aircraft := scene.Aircraft
	if !aircraft.Present || aircraft.Retained || !aircraft.Current ||
		!aircraft.HasPosition || !aircraft.PositionSafe || !aircraft.Included {
		return 0, 0, false
	}
	lat, lon := aircraft.Aircraft.Latitude, aircraft.Aircraft.Longitude
	if lat == nil || lon == nil || !geo.ValidCoordinates(lat, lon) {
		return 0, 0, false
	}
	east, north, ok := geo.ProjectAzimuthalEquidistant(*lat, *lon, scene.OriginLat, scene.OriginLon)
	if !ok || math.IsNaN(east) || math.IsInf(east, 0) || math.IsNaN(north) || math.IsInf(north, 0) {
		return 0, 0, false
	}
	return east, north, true
}

func clampTrackMapFollowScale(camera, fit mapview.Camera) mapview.Camera {
	if !trackMapCameraValid(camera) {
		return camera
	}
	if trackMapCameraValid(fit) {
		minScale := fit.Scale / trackMapMaxZoomIn
		maxScale := fit.Scale * trackMapMaxZoomOut
		if camera.Scale < minScale {
			camera.Scale = minScale
		} else if camera.Scale > maxScale {
			camera.Scale = maxScale
		}
	}
	if !trackMapCameraValid(camera) {
		return mapview.Camera{}
	}
	return camera
}

func (m *model) syncTrackMapFollowCamera(layout trackMapLayout, fitScene trackmap.Scene, signature string) {
	m.mapFitCamera = fitScene.Camera
	m.mapExtentNM = fitScene.Focus.ExtentNM
	m.mapPaneViewport = layout.paneViewport
	m.mapCameraSignature = signature
	east, north, ok := m.trackMapFollowTarget(fitScene)
	if !ok {
		// Keep the existing center and zoom unchanged while paused.
		m.mapFollowPaused = true
		return
	}
	scale := m.mapCamera.Scale
	if !m.mapCameraReady || !trackMapCameraValid(m.mapCamera) {
		scale = fitScene.Camera.Scale
	}
	camera := mapview.Camera{CenterEastNM: east, CenterNorthNM: north, Scale: scale}
	camera = clampTrackMapFollowScale(camera, fitScene.Camera)
	if !trackMapCameraValid(camera) {
		m.mapFollowPaused = true
		return
	}
	m.mapCamera = camera
	m.mapCameraReady = true
	m.mapCameraUser = true
	m.mapFollowPaused = false
}

func (m *model) toggleTrackMapFollow() {
	if !m.mapMode {
		return
	}
	if m.mapFollow {
		m.mapFollow = false
		m.mapFollowPaused = false
		if m.mapCameraReady && trackMapCameraValid(m.mapCamera) {
			m.mapCameraUser = true
		}
		return
	}
	m.mapFollow = true
	m.mapFollowPaused = false
	if m.mapCameraReady && trackMapCameraValid(m.mapCamera) {
		m.mapCameraUser = true
	}
	m.syncTrackMapCamera()
}

func (m model) trackMapFollowStatus() string {
	if !m.mapFollow {
		return ""
	}
	if m.mapFollowPaused {
		return "FOLLOWING PAUSED"
	}
	return "FOLLOWING"
}

func (m *model) toggleTrackMapMode() {
	m.mapMode = !m.mapMode
	m.bodyOffset = 0
	if m.mapMode {
		m.syncTrackMapCamera()
	}
}

func (m *model) panTrackMap(eastDots, northDots float64) {
	if !m.mapMode {
		return
	}
	wasFollow := m.mapFollow
	if wasFollow {
		m.mapFollow = false
		m.mapFollowPaused = false
	}
	if !m.mapCameraReady || !trackMapCameraValid(m.mapCamera) {
		return
	}
	step := m.mapCamera.Scale * nearbyMapPanDots
	candidate := m.mapCamera.Pan(eastDots*step, northDots*step)
	if wasFollow {
		candidate = clampTrackMapFollowScale(candidate, m.mapFitCamera)
	} else {
		candidate = clampTrackMapCamera(candidate, m.mapFitCamera, m.mapExtentNM, m.mapPaneViewport)
	}
	if !trackMapCameraValid(candidate) {
		return
	}
	m.mapCamera = candidate
	m.mapCameraUser = true
}

func (m *model) zoomTrackMap(factor float64) {
	if !m.mapMode || !m.mapCameraReady || !trackMapCameraValid(m.mapCamera) {
		return
	}
	candidate := m.mapCamera.Zoom(factor)
	if m.mapFollow {
		candidate = clampTrackMapFollowScale(candidate, m.mapFitCamera)
	} else {
		candidate = clampTrackMapCamera(candidate, m.mapFitCamera, m.mapExtentNM, m.mapPaneViewport)
	}
	if !trackMapCameraValid(candidate) {
		return
	}
	m.mapCamera = candidate
	m.mapCameraUser = true
}

func (m *model) resetTrackMapCamera() {
	if !m.mapMode {
		return
	}
	m.mapFollow = false
	m.mapFollowPaused = false
	m.resetTrackMapCameraState()
	m.syncTrackMapCamera()
}

func trackMapWrapText(text string, width int) []string {
	text = clean(strings.TrimSpace(text))
	if text == "" || width <= 0 {
		return nil
	}
	words := strings.Fields(text)
	lines := make([]string, 0, 1)
	current := ""
	for _, word := range words {
		if ansiWidth(word) > width {
			word = ansiTruncate(word, width)
		}
		if current == "" {
			current = word
			continue
		}
		candidate := current + " " + word
		if ansiWidth(candidate) <= width {
			current = candidate
			continue
		}
		lines = append(lines, current)
		current = word
	}
	if current != "" {
		lines = append(lines, current)
	}
	return lines
}

func trackMapWrapMessageLines(width int, message string, bullet bool) []string {
	if width <= 0 {
		return nil
	}
	contentWidth := width
	if bullet {
		contentWidth = max(1, width-2)
	}
	wrapped := trackMapWrapText(message, contentWidth)
	lines := make([]string, 0, len(wrapped))
	for i, line := range wrapped {
		if !bullet {
			lines = append(lines, line)
			continue
		}
		prefix := "  "
		if i == 0 {
			prefix = "• "
		}
		lines = append(lines, prefix+line)
	}
	return lines
}

func trackMapSceneWarningLines(width int, scene trackmap.Scene, bullet bool) []string {
	lines := make([]string, 0, len(scene.Messages))
	for _, message := range scene.Messages {
		lines = append(lines, trackMapWrapMessageLines(width, message, bullet)...)
	}
	return lines
}

// trackMapCombinedMessageLines packs multiple warnings into one wrapped block
// for tight map placeholders and overlays; it preserves every message (joined
// with "; ") without spending a separate line per warning.
func trackMapCombinedMessageLines(width int, messages []string) []string {
	if width <= 0 || len(messages) == 0 {
		return nil
	}
	return trackMapWrapText(strings.Join(messages, "; "), width)
}

type trackMapStyledWord struct {
	text string
	tone componentTone
}

// trackMapWarningStatusWords assigns warning tone to message words and subtle
// tone to the follow status words (including multi-word FOLLOWING PAUSED),
// keeping the same semicolon-joined text and word wrapping as the combined
// warning block.
func trackMapWarningStatusWords(messages []string, status string) []trackMapStyledWord {
	words := make([]trackMapStyledWord, 0, len(messages)*4+4)
	for i, message := range messages {
		fields := strings.Fields(clean(message))
		for j, field := range fields {
			text := field
			if (i < len(messages)-1 || status != "") && j == len(fields)-1 {
				text += ";"
			}
			words = append(words, trackMapStyledWord{text: text, tone: toneWarn})
		}
	}
	for _, field := range strings.Fields(clean(status)) {
		words = append(words, trackMapStyledWord{text: field, tone: toneSubtle})
	}
	return words
}

func trackMapWrapStyledWords(width int, words []trackMapStyledWord) [][]inlineSpan {
	if width <= 0 || len(words) == 0 {
		return nil
	}
	lines := make([][]inlineSpan, 0, 1)
	current := make([]inlineSpan, 0, 8)
	used := 0
	for _, word := range words {
		text := word.text
		if text == "" {
			continue
		}
		if ansiWidth(text) > width {
			text = ansiTruncate(text, width)
		}
		wordWidth := ansiWidth(text)
		if len(current) > 0 && used+1+wordWidth > width {
			lines = append(lines, current)
			current = make([]inlineSpan, 0, 8)
			used = 0
		}
		if len(current) > 0 {
			current[len(current)-1].text += " "
			used++
		}
		current = append(current, inlineSpan{text: text, tone: word.tone})
		used += wordWidth
	}
	if len(current) > 0 {
		lines = append(lines, current)
	}
	return lines
}

func trackMapWarningStatusSpans(width int, messages []string, status string) [][]inlineSpan {
	return trackMapWrapStyledWords(width, trackMapWarningStatusWords(messages, status))
}

func trackMapReportedTrack(aircraft *flight.Aircraft) string {
	if aircraft == nil || aircraft.Track == nil {
		return "unavailable"
	}
	value := *aircraft.Track
	if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 || value > 360 {
		return "unavailable"
	}
	return fmt.Sprintf("%03.0f°", value)
}

func trackMapReportedTrackShort(aircraft *flight.Aircraft) string {
	if aircraft == nil || aircraft.Track == nil {
		return "—"
	}
	value := *aircraft.Track
	if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 || value > 360 {
		return "—"
	}
	return fmt.Sprintf("%03.0f°", value)
}

func trackMapPositionStatus(scene trackmap.Scene, aircraft *flight.Aircraft) (string, componentTone) {
	switch {
	case scene.Aircraft.Retained:
		return "retained · NOT CURRENT", toneWarn
	case aircraft == nil:
		// The scene warning already carries the missing/ambiguous reason;
		// keep POSITION concise instead of duplicating that message.
		return "unavailable", toneWarn
	case !scene.Aircraft.HasPosition:
		return "position unavailable", toneWarn
	case !scene.Aircraft.PositionSafe:
		return "excluded · near antipode", toneWarn
	case scene.Aircraft.Included:
		return "current", toneGood
	default:
		return "unavailable", toneMuted
	}
}

func (m model) trackMapScaleLine(width int, scene trackmap.Scene) string {
	if !scene.Scale.Available || scene.Scale.Wording == "" {
		return ""
	}
	bar := scene.Scale.Bar.Bar()
	if bar == "" {
		return ""
	}
	return renderInlineSpans(m.styles, width,
		inlineSpan{text: scene.Scale.Wording + " ", tone: toneSubtle},
		inlineSpan{text: bar, tone: toneMuted},
	)
}

func (m model) trackMapCompactMetricLine(width int, scene trackmap.Scene) string {
	values := m.measuredValues()
	aircraft, _ := m.aircraft()
	track := trackMapReportedTrackShort(aircraft)
	full := fmt.Sprintf("ALT %s · GS %s · VS %s · TRK %s", values.altitude, values.speed, values.rate, track)
	compactValue := func(value string) string {
		return strings.ReplaceAll(strings.ReplaceAll(value, " ", ""), "ft/min", "fpm")
	}
	compact := fmt.Sprintf("ALT %s · GS %s · VS %s · TRK %s",
		compactValue(values.altitude), compactValue(values.speed), compactValue(values.rate), track)
	short := fmt.Sprintf("%s · %s · %s · %s", compactValue(values.altitude), compactValue(values.speed), compactValue(values.rate), track)
	text := nearbyFitText(width, full, compact, short)
	if text == "" {
		return ""
	}
	return renderInlineSpans(m.styles, width, inlineSpan{text: text, tone: toneMuted})
}

func trackMapRouteNoteLines(width int) []string {
	return trackMapWrapText(trackMapRouteNote, width)
}

func (m model) trackMapSidebarLines(width, height int, scene trackmap.Scene) []string {
	if width <= 0 || height <= 0 {
		return nil
	}
	lines := make([]string, 0, height)
	add := func(line string) {
		if line != "" && len(lines) < height {
			lines = append(lines, line)
		}
	}
	add(renderSectionRule(m.styles, "Map status", width))
	values := m.measuredValues()
	aircraft, _ := m.aircraft()
	altitudeTone := toneNeutral
	if values.altitude == "unavailable" {
		altitudeTone = toneMuted
	}
	add(renderKeyValueRow(m.styles, width,
		keyValuePair{Key: "ALTITUDE", Value: values.altitude, Tone: altitudeTone}))
	add(renderKeyValueRow(m.styles, width,
		keyValuePair{Key: "GROUND SPEED", Value: values.speed, Tone: toneNeutral}))
	add(renderKeyValueRow(m.styles, width,
		keyValuePair{Key: "VERTICAL RATE", Value: values.rate, Tone: toneNeutral}))
	reportedTrack := trackMapReportedTrack(aircraft)
	trackTone := toneAccent
	if reportedTrack == "unavailable" {
		trackTone = toneMuted
	}
	add(renderKeyValueRow(m.styles, width,
		keyValuePair{Key: "REPORTED TRACK", Value: reportedTrack, Tone: trackTone}))
	fix, contact := "unavailable", "unavailable"
	if aircraft != nil {
		fix = shortAge(aircraft.PositionUpdated, m.now)
		contact = shortAge(aircraft.LastContact, m.now)
	}
	add(renderKeyValueRow(m.styles, width,
		keyValuePair{Key: "FIX", Value: fix, Tone: toneNeutral},
		keyValuePair{Key: "CONTACT", Value: contact, Tone: toneNeutral}))
	position, positionTone := trackMapPositionStatus(scene, aircraft)
	add(renderKeyValueRow(m.styles, width,
		keyValuePair{Key: "POSITION", Value: position, Tone: positionTone}))
	if status := m.trackMapFollowStatus(); status != "" {
		add(renderInlineSpans(m.styles, width, inlineSpan{text: status, tone: toneSubtle}))
	}
	for _, line := range trackMapSceneWarningLines(width, scene, true) {
		add(renderInlineSpans(m.styles, width, inlineSpan{text: line, tone: toneWarn}))
	}
	add(m.trackMapScaleLine(width, scene))
	for _, line := range trackMapRouteNoteLines(width) {
		add(renderInlineSpans(m.styles, width, inlineSpan{text: line, tone: toneSubtle}))
	}
	return lines
}

func (m model) trackMapStripLines(width, stripHeight int, scene trackmap.Scene) []string {
	if width <= 0 || stripHeight <= 0 {
		return nil
	}
	lines := make([]string, 0, stripHeight)
	add := func(line string) {
		if line != "" && len(lines) < stripHeight {
			lines = append(lines, line)
		}
	}
	// Essential warnings take priority over metrics, scale and the route note
	// when the compact strip is tight. Combined wrapping keeps every warning
	// visible even on a one- or two-line strip without duplicating messages.
	warningLines := trackMapCombinedMessageLines(width, scene.Messages)
	status := m.trackMapFollowStatus()
	if status != "" && len(warningLines) > 0 && len(warningLines)+1 > stripHeight {
		for _, spans := range trackMapWarningStatusSpans(width, scene.Messages, status) {
			add(renderInlineSpans(m.styles, width, spans...))
		}
	} else {
		for _, line := range warningLines {
			add(renderInlineSpans(m.styles, width, inlineSpan{text: line, tone: toneWarn}))
		}
		if status != "" {
			add(renderInlineSpans(m.styles, width, inlineSpan{text: status, tone: toneSubtle}))
		}
	}
	add(m.trackMapCompactMetricLine(width, scene))
	add(m.trackMapScaleLine(width, scene))
	for _, line := range trackMapRouteNoteLines(width) {
		add(renderInlineSpans(m.styles, width, inlineSpan{text: line, tone: toneSubtle}))
	}
	for len(lines) < stripHeight {
		lines = append(lines, strings.Repeat(" ", width))
	}
	return lines
}

func (m model) trackMapPlaceholderLines(width, maxHeight int, title, detail string) []string {
	if width <= 0 || maxHeight <= 0 {
		return nil
	}
	lines := []string{renderInlineSpans(m.styles, width,
		inlineSpan{text: nearbyFitText(width, title, "Map pane too small", "Resize"), tone: toneMuted})}
	if maxHeight >= 2 && detail != "" {
		lines = append(lines, renderInlineSpans(m.styles, width,
			inlineSpan{text: nearbyFitText(width, detail, "Resize terminal to show map"), tone: toneSubtle}))
	}
	if len(lines) > maxHeight {
		lines = lines[:maxHeight]
	}
	return lines
}

func (m model) trackMapUnavailableLines(width, height int, scene trackmap.Scene, includeMessages bool) []string {
	if width <= 0 || height <= 0 {
		return nil
	}
	titles := []string{"Map unavailable · waiting for route or aircraft position"}
	if includeMessages {
		if status := m.trackMapFollowStatus(); status != "" {
			titles = append(titles, "Map unavailable · "+status)
		}
	}
	titles = append(titles, "Map unavailable")
	lines := []string{renderInlineSpans(m.styles, width,
		inlineSpan{text: nearbyFitText(width, titles...), tone: toneMuted})}
	if !includeMessages {
		return lines
	}
	messages := scene.Messages
	if len(messages) == 0 {
		messages = []string{"No route or aircraft position available"}
	}
	for _, line := range trackMapCombinedMessageLines(width, messages) {
		if len(lines) >= height {
			break
		}
		lines = append(lines, renderInlineSpans(m.styles, width,
			inlineSpan{text: line, tone: toneWarn}))
	}
	if len(lines) > height {
		lines = lines[:height]
	}
	return lines
}

func (m model) trackMapOverlayWarnings(lines []string, width int, scene trackmap.Scene) []string {
	status := m.trackMapFollowStatus()
	if len(lines) == 0 || width <= 0 || (len(scene.Messages) == 0 && status == "") {
		return lines
	}
	maxRows := len(lines) - 1
	if maxRows <= 0 {
		return lines
	}
	var overlays [][]inlineSpan
	switch {
	case len(scene.Messages) > 0 && status != "":
		// Pack the follow indicator into the warning block so tight
		// zero-strip layouts never lose warnings or duplicate status.
		overlays = trackMapWarningStatusSpans(width, scene.Messages, status)
	case len(scene.Messages) > 0:
		for _, warning := range trackMapCombinedMessageLines(width, scene.Messages) {
			overlays = append(overlays, []inlineSpan{{text: warning, tone: toneWarn}})
		}
	default:
		overlays = trackMapWarningStatusSpans(width, nil, status)
	}
	if len(overlays) == 0 {
		return lines
	}
	if len(overlays) > maxRows {
		overlays = overlays[:maxRows]
	}
	out := append([]string(nil), lines...)
	start := len(out) - len(overlays)
	for i, spans := range overlays {
		out[start+i] = renderInlineSpans(m.styles, width, spans...)
	}
	return out
}

func padTrackMapLines(lines []string, width, height int) []string {
	if height <= 0 {
		return nil
	}
	if width < 0 {
		width = 0
	}
	for len(lines) < height {
		lines = append(lines, strings.Repeat(" ", width))
	}
	if len(lines) > height {
		lines = lines[:height]
	}
	return lines
}

func (m model) trackMapColumnLines(layout trackMapLayout, scene trackmap.Scene) []string {
	width, height := layout.paneViewport.Width, layout.paneViewport.Height
	if width < trackMapMinWidth || height < trackMapMinHeight {
		return padTrackMapLines(m.trackMapPlaceholderLines(width, height,
			"Map pane too small · resize terminal", "Resize terminal to show the map"), width, height)
	}
	showWarningsInMap := !layout.wide && layout.stripHeight == 0
	if !scene.Available {
		return padTrackMapLines(m.trackMapUnavailableLines(width, height, scene, showWarningsInMap), width, height)
	}
	frame, err := mapview.RenderScene(scene.SceneOptions)
	if err != nil {
		return padTrackMapLines(m.trackMapUnavailableLines(width, height, scene, showWarningsInMap), width, height)
	}
	lines := renderMapFrame(m.styles, frame, width, height)
	if showWarningsInMap {
		lines = m.trackMapOverlayWarnings(lines, width, scene)
	}
	return padTrackMapLines(lines, width, height)
}

func (m model) trackMapBodyLines(bodyWidth, bodyHeight int) []string {
	if bodyWidth <= 0 || bodyHeight <= 0 {
		return nil
	}
	layout := m.trackMapLayoutFor(bodyWidth, bodyHeight)
	scene := m.trackMapSceneFor(layout, bodyHeight)
	if layout.wide {
		mapColumn := m.trackMapColumnLines(layout, scene)
		sidebar := m.trackMapSidebarLines(layout.sidebarWidth, bodyHeight, scene)
		body := joinColumns([][]string{mapColumn, sidebar}, []int{layout.mapColumnWidth, layout.sidebarWidth}, layout.gap)
		if len(body) > bodyHeight {
			body = body[:bodyHeight]
		}
		return body
	}
	mapColumn := m.trackMapColumnLines(layout, scene)
	strip := m.trackMapStripLines(bodyWidth, layout.stripHeight, scene)
	body := append(mapColumn, strip...)
	if len(body) > bodyHeight {
		body = body[:bodyHeight]
	}
	return body
}

func (m model) trackMapKeysLine(width int) string {
	hints := make([]keyHint, 0, 10)
	if m.canReturn {
		hints = append(hints, keyHint{Key: "Esc", Label: "Nearby", Tone: toneMuted, Priority: 95})
	}
	if m.recorder != nil {
		label := "Record"
		if m.recording.Active {
			label = "Stop Recording"
		}
		hints = append(hints, keyHint{Key: "r", Label: label, Tone: toneMuted, Priority: 72})
	}
	if m.webEnabled() {
		hints = append(hints, keyHint{Key: "w", Label: "Web", Tone: toneMuted, Priority: 68})
	}
	followLabel := "Follow"
	if m.mapFollow {
		followLabel = "Following"
		if m.mapFollowPaused {
			followLabel = "Paused"
		}
	}
	hints = append(hints,
		keyHint{Key: "m", Label: "Track", Tone: toneMuted, Priority: 100},
		keyHint{Key: "←↑↓→", Label: "Pan", Tone: toneMuted, Priority: 94},
		keyHint{Key: "+/-", Label: "Zoom", Tone: toneMuted, Priority: 90},
		keyHint{Key: "0", Label: "Reset", Tone: toneMuted, Priority: 85},
		keyHint{Key: "f", Label: followLabel, Tone: toneMuted, Priority: 45},
		keyHint{Key: "T", Label: "Theme", Tone: toneMuted, Priority: 76},
		keyHint{Key: "?", Label: "Help", Tone: toneMuted, Priority: 100},
		keyHint{Key: "q", Label: "Quit", Tone: toneMuted, Priority: 100},
	)
	return renderKeyHints(m.styles, width, hints)
}

func trackMapOverviewLines() []string {
	return []string{
		"Track Map reference route is dashed and shows reference route geometry only, not a flown or historical path.",
		"Reported track vector uses reported Track only; calculated headings are not substituted.",
		"No search-radius ring or reference crosshair is shown; static layers are coastlines and boundaries only.",
		"Track Map renders Unicode Braille U+2800–U+28FF; Nerd Fonts are not required.",
		"Missing route or endpoint coordinates never invent geometry; route-less aircraft uses a neutral 50 nm local extent, not provider coverage.",
		"Stale matched Swedavia airport routes are ignored; fallback uses the snapshot route and destination.",
		"Reference route uses the semantic accent color when color is enabled; in NO_COLOR or monochrome it remains distinct by its dashed Braille pattern. Endpoints and labels sit above geography; aircraft markers remain highest; retained aircraft is muted.",
		"Scale: " + mapview.ScaleHelpText,
	}
}

func (m model) trackMapHelpLines(width int) []string {
	lines := append([]string(nil), trackMapOverviewLines()...)
	layout, bodyHeight := m.trackMapLayoutInfo()
	scene := m.trackMapSceneFor(layout, bodyHeight)
	if len(scene.Messages) > 0 {
		lines = append(lines, "Map messages:")
		for _, message := range scene.Messages {
			lines = append(lines, "• "+message)
		}
	}
	return lines
}
