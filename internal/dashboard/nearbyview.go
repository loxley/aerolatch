package dashboard

import (
	"fmt"
	"strings"
	"time"

	"aerolatch/internal/flight"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type nearbyLayoutKind int

const (
	nearbyWide nearbyLayoutKind = iota
	nearbyInline
	nearbyCompact
)

func (m nearbyModel) layoutKind() nearbyLayoutKind {
	if m.width >= 100 && m.height >= 24 {
		return nearbyWide
	}
	if m.width >= 60 && m.height >= 22 {
		return nearbyInline
	}
	return nearbyCompact
}

func (m nearbyModel) nearbyState() string {
	if m.finished {
		return "STOPPED"
	}
	if m.snapshot.Error != "" {
		return "RETRYING / NOT CURRENT"
	}
	if !m.received {
		return "CONNECTING"
	}
	return ""
}

func compactNearbyState(state string) string {
	if state == "RETRYING / NOT CURRENT" {
		return "NOT CURRENT"
	}
	return state
}

func nearbyFitText(width int, candidates ...string) string {
	for _, candidate := range candidates {
		if ansiWidth(candidate) <= width {
			return candidate
		}
	}
	if len(candidates) == 0 {
		return ""
	}
	return ansiTruncate(candidates[len(candidates)-1], width)
}

func (m nearbyModel) nearbyBadgeSpec(rows int) statusBadgeSpec {
	if m.finished {
		return statusBadgeSpec{Glyph: "■", Text: "STOPPED", Tone: toneBad}
	}
	if m.snapshot.Error != "" {
		return statusBadgeSpec{Glyph: "▲", Text: "NOT CURRENT", Tone: toneWarn}
	}
	if !m.received {
		return statusBadgeSpec{Glyph: "●", Text: "CONNECTING", Tone: toneAccent}
	}
	if rows > 0 {
		return statusBadgeSpec{Glyph: "●", Text: fmt.Sprintf("%d FRESH", rows), Tone: toneGood}
	}
	return statusBadgeSpec{Glyph: "▲", Text: "0 FRESH", Tone: toneWarn}
}

func renderNearbyBrandLine(p palette, width int, badge statusBadgeSpec) string {
	badgeText := renderStatusBadge(p, badge)
	brand := "AEROLATCH / NEARBY"
	left := p.brand.Render("AEROLATCH") + p.muted.Render(" / NEARBY")
	if ansiWidth(brand)+1+ansiWidth(badgeText) > width {
		brand = "AEROLATCH"
		left = p.brand.Render("AEROLATCH")
	}
	if ansiWidth(brand)+1+ansiWidth(badgeText) > width {
		keep := max(0, width-1-ansiWidth(badgeText))
		brand = ansiTruncate(brand, keep)
		left = p.brand.Render(brand)
	}
	gap := max(0, width-ansiWidth(left)-ansiWidth(badgeText))
	return fit(left+strings.Repeat(" ", gap)+badgeText, width)
}

func (m nearbyModel) nearbyReferenceLine(width int) string {
	s := m.snapshot
	coords := fmt.Sprintf("%.5f, %.5f", s.Location.Latitude, s.Location.Longitude)
	referenceOptions := []string{"Supplied coordinate reference point", "Coordinate reference point", "Coordinate reference"}
	if s.Location.Source == "city" {
		referenceOptions = []string{"City reference point — not your exact position", "City reference point", "City reference"}
	}
	for _, reference := range referenceOptions {
		candidate := coords + " · " + reference
		if ansiWidth(candidate) <= width {
			return candidate
		}
	}
	return coords
}

func (m nearbyModel) nearbySourceLine(width int) string {
	s := m.snapshot
	provider := clean(s.Source)
	state := m.nearbyState()
	fetched := "waiting"
	if m.received {
		fetched = age(&s.CheckedAt, m.now)
	}
	shortFetched := strings.TrimSuffix(fetched, " ago")
	base := provider
	if state != "" {
		base += " · " + state
	}
	full := base + " · fetched " + fetched
	if ansiWidth(full) <= width {
		return full
	}
	short := base + " · " + shortFetched
	if ansiWidth(short) <= width {
		return short
	}
	if compactState := compactNearbyState(state); compactState != state {
		compactBase := provider + " · " + compactState
		for _, candidate := range []string{
			compactBase + " · fetched " + fetched,
			compactBase + " · fetched " + shortFetched,
			compactBase + " · " + shortFetched,
			compactBase,
		} {
			if ansiWidth(candidate) <= width {
				return candidate
			}
		}
	}
	if state != "" && ansiWidth(base) <= width {
		return base
	}
	withFetched := provider + " · " + shortFetched
	if ansiWidth(withFetched) <= width {
		return withFetched
	}
	return provider
}

func (m nearbyModel) nearbyLocationLine(width int) string {
	s := m.snapshot
	radius := fmt.Sprintf("Radius: %d nm", s.RadiusNM)
	candidates := []string{clean(s.Location.Label())}
	if s.Location.Country != "" && s.Location.Country != s.Location.Name {
		candidates = append(candidates, clean(s.Location.Name)+", "+clean(s.Location.Country))
	}
	candidates = append(candidates, clean(s.Location.Name))
	for _, base := range candidates {
		if base == "" {
			continue
		}
		if candidate := base + " · " + radius; ansiWidth(candidate) <= width {
			return candidate
		}
	}
	if ansiWidth(radius) <= width {
		return radius
	}
	return ansiTruncate(radius, width)
}

// headerSpacing returns responsive Nearby header gaps matching Track's
// 22/28 height boundaries. Full headers use all three; compact Help omits the
// location/source gap because it does not render location lines.
func (m nearbyModel) headerSpacing() (afterBrand, beforeSource, afterStatus bool) {
	switch {
	case m.height >= 28:
		return true, true, true
	case m.height >= 22:
		return true, false, false
	default:
		return false, false, false
	}
}

func (m nearbyModel) nearbyHeaderLines(width int) []string {
	s := m.snapshot
	rows := m.rows()
	afterBrand, beforeSource, afterStatus := m.headerSpacing()
	lines := []string{renderNearbyBrandLine(m.styles, width, m.nearbyBadgeSpec(len(rows)))}
	if afterBrand {
		lines = append(lines, "")
	}
	location := m.nearbyLocationLine(width)
	lines = append(lines,
		renderInlineSpans(m.styles, width, inlineSpan{text: location, tone: toneNeutral, bold: true}),
		renderInlineSpans(m.styles, width, inlineSpan{text: m.nearbyReferenceLine(width), tone: toneMuted}),
	)
	if beforeSource {
		lines = append(lines, "")
	}
	lines = append(lines, renderInlineSpans(m.styles, width, inlineSpan{text: m.nearbySourceLine(width), tone: toneMuted}))
	if s.Interference != nil {
		summary, _ := m.interferenceStatus(width)
		lines = append(lines, renderInlineSpans(m.styles, width, inlineSpan{text: summary, tone: toneMuted}))
	}
	if s.Error != "" {
		base := "▲ NOT CURRENT: " + clean(s.Error)
		text := base
		if s.RetryAt != nil && !m.finished {
			withRetry := base + " · retry " + s.RetryAt.UTC().Format("15:04:05Z")
			if ansiWidth(withRetry) <= width {
				text = withRetry
			}
		}
		lines = append(lines, renderInlineSpans(m.styles, width, inlineSpan{text: text, tone: toneWarn, bold: true}))
	}
	if afterStatus {
		lines = append(lines, "")
	}
	return lines
}

func (m nearbyModel) nearbyAttribution(width int) string {
	s := m.snapshot
	liveURL := clean(s.Source)
	switch s.Source {
	case "ADSB.fi":
		liveURL = "https://adsb.fi"
	case "ADSB.lol":
		liveURL = "https://www.adsb.lol"
	}
	attribution := liveURL
	if s.Location.Source == "city" {
		attribution += " · https://open-meteo.com · https://www.geonames.org"
		if ansiWidth(attribution) > width {
			compact := clean(s.Source) + " · https://open-meteo.com · GeoNames"
			if ansiWidth(compact) <= width {
				attribution = compact
			} else {
				// Keep the mandatory Open-Meteo link complete at narrow widths.
				attribution = "https://open-meteo.com · GeoNames"
			}
		}
	}
	return attribution
}

func (m nearbyModel) nearbyKeys(width int) string {
	if m.mapMode {
		return m.nearbyMapKeys(width)
	}
	hints := []keyHint{
		{Key: "↑↓", Label: "Select", Tone: toneMuted, Priority: 100},
		{Key: "Enter", Label: "Track", Tone: toneMuted, Priority: 70},
		{Key: "T", Label: "Theme", Tone: toneMuted, Priority: 80},
		{Key: "m", Label: "Map", Tone: toneMuted, Priority: 74},
		{Key: "?", Label: "Help", Tone: toneMuted, Priority: 90},
		{Key: "q", Label: "Quit", Tone: toneMuted, Priority: 90},
	}
	if !m.detailDisabled {
		return renderKeyHints(m.styles, width, hints)
	}
	hints[1] = keyHint{Key: "Enter", Label: "Unavailable", Tone: toneSubtle, Priority: 60}
	if line := renderKeyHints(m.styles, width, hints); strings.Contains(ansi.Strip(line), "Unavailable") {
		return line
	}
	if line := renderKeyHints(m.styles, width, hints, keyHintMeta{Text: "Replay", Priority: 75}); strings.Contains(ansi.Strip(line), "Replay") {
		return line
	}
	return renderKeyHints(m.styles, width, []keyHint{
		{Key: "↑↓", Label: "Replay", Tone: toneMuted, Priority: 100},
		{Key: "T", Label: "Theme", Tone: toneMuted, Priority: 80},
		{Key: "m", Label: "Map", Tone: toneMuted, Priority: 74},
		{Key: "?", Label: "Help", Tone: toneMuted, Priority: 90},
		{Key: "q", Label: "Quit", Tone: toneMuted, Priority: 90},
	})
}

func (m nearbyModel) nearbyFooterLines(width int) []string {
	return []string{
		renderInlineSpans(m.styles, width, inlineSpan{text: m.nearbyAttribution(width), tone: toneSubtle}),
		m.nearbyKeys(width),
	}
}

func nearbyIdentityContext(r flight.NearbyAircraft, primary string, compact bool) []string {
	parts := []string{}
	add := func(value string) {
		value = clean(strings.TrimSpace(value))
		if value == "" || strings.EqualFold(value, primary) {
			return
		}
		for _, existing := range parts {
			if strings.EqualFold(existing, value) {
				return
			}
		}
		parts = append(parts, value)
	}
	add(r.Type)
	add(r.Registration)
	hex := clean(strings.TrimSpace(r.Hex))
	if hex != "" && !strings.EqualFold(hex, primary) {
		if compact {
			add(hex)
		} else {
			add("hex " + hex)
		}
	}
	return parts
}

func nearbyAltitude(r flight.NearbyAircraft) string {
	if r.OnGround != nil && *r.OnGround {
		return "GROUND"
	}
	if r.AltitudeFeet == nil {
		return "unavailable"
	}
	return formatMeasuredValue(*r.AltitudeFeet, "ft", false, true)
}

func nearbyGroundSpeed(r flight.NearbyAircraft) string {
	if r.GroundSpeed == nil {
		return "unavailable"
	}
	return formatMeasuredValue(*r.GroundSpeed, "kt", false, true)
}

func nearbyBearing(r flight.NearbyAircraft) string {
	degree := fmt.Sprintf("%03.0f°", r.BearingDegrees)
	direction := clean(strings.TrimSpace(r.Direction))
	if direction == "" {
		return degree
	}
	return direction + " " + degree
}

func nearbyFixAge(r flight.NearbyAircraft, now time.Time) string {
	return shortAge(r.PositionUpdated, now)
}

func nearbyValueTone(value string) componentTone {
	switch value {
	case "unavailable":
		return toneMuted
	case "GROUND":
		return toneGood
	case "ahead of clock":
		return toneWarn
	default:
		return toneNeutral
	}
}

func compactNearbyMeasurement(value string) string {
	value = strings.ReplaceAll(value, " ft", "ft")
	return strings.ReplaceAll(value, " kt", "kt")
}

func nearbyTelemetryText(r flight.NearbyAircraft, now time.Time, width int) string {
	full := fmt.Sprintf("%.1f nm · %s · %s · %s · fix %s",
		r.DistanceNM, nearbyBearing(r), nearbyAltitude(r), nearbyGroundSpeed(r), nearbyFixAge(r, now))
	compact := fmt.Sprintf("%.1fnm · %s · %s · %s · %s",
		r.DistanceNM, nearbyBearing(r), compactNearbyMeasurement(nearbyAltitude(r)),
		compactNearbyMeasurement(nearbyGroundSpeed(r)), nearbyFixAge(r, now))
	for _, candidate := range []string{"  " + full, "  " + compact, compact} {
		if ansiWidth(candidate) <= width {
			return candidate
		}
	}
	return "  " + full
}

func (m nearbyModel) twoLineAircraftRow(r flight.NearbyAircraft, selected bool, width int) []string {
	primary := nearbyCallsign(r.Aircraft)
	context := strings.Join(nearbyIdentityContext(r, primary, false), " · ")
	marker := "  "
	markerTone := toneMuted
	primaryTone := toneNeutral
	if selected {
		marker, markerTone, primaryTone = "▸ ", toneAccent, toneAccent
	}
	first := []inlineSpan{
		{text: marker, tone: markerTone, bold: selected},
		{text: primary, tone: primaryTone, bold: true},
	}
	if context != "" {
		first = append(first, inlineSpan{text: "  " + context, tone: toneMuted})
	}
	telemetry := nearbyTelemetryText(r, m.now, surfaceContentWidth(width))
	second := []inlineSpan{{text: telemetry, tone: toneMuted}}
	if selected {
		return []string{
			renderSelectedSurfaceRow(m.styles, width, first...),
			renderSelectedSurfaceRow(m.styles, width, second...),
		}
	}
	return []string{
		renderSurfaceRow(m.styles, width, first...),
		renderSurfaceRow(m.styles, width, second...),
	}
}

func (m nearbyModel) compactAircraftRow(r flight.NearbyAircraft, selected bool, width int) string {
	primary := nearbyCallsign(r.Aircraft)
	marker := "  "
	markerTone := toneMuted
	primaryTone := toneNeutral
	if selected {
		marker, markerTone, primaryTone = "▸ ", toneAccent, toneAccent
	}
	spans := []inlineSpan{
		{text: marker, tone: markerTone, bold: selected},
		{text: primary, tone: primaryTone, bold: true},
	}
	used := ansiWidth(marker) + ansiWidth(clean(primary))
	for _, value := range []string{
		fmt.Sprintf("%.1fnm", r.DistanceNM),
		compactNearbyMeasurement(nearbyAltitude(r)),
		compactNearbyMeasurement(nearbyGroundSpeed(r)),
		nearbyFixAge(r, m.now),
	} {
		token := " " + value
		if used+ansiWidth(token) > surfaceContentWidth(width) {
			continue
		}
		spans = append(spans, inlineSpan{text: token, tone: toneMuted})
		used += ansiWidth(token)
	}
	if selected {
		return renderSelectedSurfaceRow(m.styles, width, spans...)
	}
	return renderSurfaceRow(m.styles, width, spans...)
}

func twoLineCapacity(areaHeight int, reserveStatus bool) int {
	available := areaHeight - 1
	if reserveStatus {
		available--
	}
	if available < 2 {
		return 0
	}
	return max(1, (available+1)/3)
}

func oneLineCapacity(areaHeight int, reserveStatus bool) int {
	available := areaHeight - 1
	if reserveStatus {
		available--
	}
	return max(0, available)
}

func (m nearbyModel) listStatusText(width, rowsCount, offset, capacity int) string {
	if m.finished {
		if m.snapshot.Error != "" {
			return nearbyFitText(width,
				"STOPPED · NOT CURRENT · retained observations are not selectable",
				"STOPPED · NOT CURRENT · not selectable",
				"STOPPED · NOT CURRENT",
				"STOPPED",
			)
		}
		if m.selectionLost {
			return nearbyFitText(width,
				"STOPPED · selected aircraft left the fresh list; use arrows to select again",
				"STOPPED · selected aircraft left the list",
				"STOPPED · selection lost",
				"STOPPED",
			)
		}
		first, last := min(offset+1, rowsCount), min(offset+capacity, rowsCount)
		return nearbyFitText(width,
			fmt.Sprintf("STOPPED · %d excluded fixes · rows %d–%d/%d", m.snapshot.Excluded, first, last, rowsCount),
			fmt.Sprintf("STOPPED · rows %d–%d/%d · %d excluded", first, last, rowsCount, m.snapshot.Excluded),
			fmt.Sprintf("STOPPED · rows %d–%d/%d", first, last, rowsCount),
			"STOPPED",
		)
	}
	if m.selectionLost {
		return "Selected aircraft left the fresh list; use arrows to select again"
	}
	if m.snapshot.Error != "" {
		return nearbyFitText(width,
			"NOT CURRENT · retained observations are not selectable",
			"NOT CURRENT · not selectable",
			"NOT CURRENT",
		)
	}
	first, last := min(offset+1, rowsCount), min(offset+capacity, rowsCount)
	return nearbyFitText(width,
		fmt.Sprintf("%d excluded fixes · poll %s · rows %d–%d/%d", m.snapshot.Excluded, m.interval, first, last, rowsCount),
		fmt.Sprintf("rows %d–%d/%d · %d excluded · %s", first, last, rowsCount, m.snapshot.Excluded, m.interval),
		fmt.Sprintf("rows %d–%d/%d", first, last, rowsCount),
	)
}

func (m nearbyModel) emptyListLines(width, maxLines int) []string {
	lines := []string{}
	switch {
	case m.finished && m.snapshot.Error != "":
		lines = append(lines, "No current observations retained")
	case m.finished && !m.received:
		lines = append(lines, "No observations received")
	case m.finished:
		lines = append(lines, "No fresh positions in radius.", "Coverage may be incomplete.")
	case !m.received:
		lines = append(lines, "Waiting for aircraft…")
	case m.snapshot.Error != "":
		lines = append(lines, "No current observations retained")
	default:
		lines = append(lines, "No fresh positions in radius.", "Coverage may be incomplete.")
	}
	if maxLines > 0 && len(lines) > maxLines {
		lines = lines[:maxLines]
	}
	rendered := make([]string, 0, len(lines))
	for _, line := range lines {
		rendered = append(rendered, renderSurfaceRow(m.styles, width, inlineSpan{text: line, tone: toneMuted}))
	}
	return rendered
}

func (m nearbyModel) twoLineListLines(width, areaHeight int, rows []flight.NearbyAircraft, index int, reserveStatus bool) ([]string, int) {
	capacity := twoLineCapacity(areaHeight, reserveStatus)
	if len(rows) > 0 && capacity == 0 {
		capacity = 1
	}
	offset := 0
	if index >= 0 && capacity > 0 {
		offset = max(0, index-capacity+1)
	}
	lines := []string{renderSectionRule(m.styles, "Aircraft / Nearest First", width)}
	if len(rows) == 0 {
		remaining := max(0, areaHeight-len(lines))
		if reserveStatus {
			remaining = max(0, remaining-1)
		}
		lines = append(lines, m.emptyListLines(width, remaining)...)
	} else {
		for i := offset; i < min(len(rows), offset+capacity); i++ {
			if i > offset {
				lines = append(lines, "")
			}
			selected := i == index && m.snapshot.Error == ""
			lines = append(lines, m.twoLineAircraftRow(rows[i], selected, width)...)
		}
	}
	if reserveStatus && len(lines) < areaHeight {
		tone := toneSubtle
		if m.selectionLost || m.snapshot.Error != "" {
			tone = toneWarn
		}
		lines = append(lines, renderInlineSpans(m.styles, width, inlineSpan{text: m.listStatusText(width, len(rows), offset, capacity), tone: tone}))
	}
	if areaHeight > 0 && len(lines) > areaHeight {
		lines = lines[:areaHeight]
	}
	return lines, capacity
}

func (m nearbyModel) compactListLines(width, areaHeight int, rows []flight.NearbyAircraft, index int, reserveStatus bool) ([]string, int) {
	capacity := oneLineCapacity(areaHeight, reserveStatus)
	if len(rows) > 0 && capacity == 0 {
		capacity = 1
	}
	offset := 0
	if index >= 0 && capacity > 0 {
		offset = max(0, index-capacity+1)
	}
	lines := []string{renderSectionRule(m.styles, "Aircraft / Nearest First", width)}
	if len(rows) == 0 {
		remaining := max(0, areaHeight-len(lines))
		if reserveStatus {
			remaining = max(0, remaining-1)
		}
		lines = append(lines, m.emptyListLines(width, remaining)...)
	} else {
		for i := offset; i < min(len(rows), offset+capacity); i++ {
			selected := i == index && m.snapshot.Error == ""
			lines = append(lines, m.compactAircraftRow(rows[i], selected, width))
		}
	}
	if reserveStatus && len(lines) < areaHeight {
		tone := toneSubtle
		if m.selectionLost || m.snapshot.Error != "" {
			tone = toneWarn
		}
		lines = append(lines, renderInlineSpans(m.styles, width, inlineSpan{text: m.listStatusText(width, len(rows), offset, capacity), tone: tone}))
	}
	if areaHeight > 0 && len(lines) > areaHeight {
		lines = lines[:areaHeight]
	}
	return lines, capacity
}

func (m nearbyModel) detailTall() bool {
	return m.layoutKind() == nearbyWide && metricCardsVerticalPadding(m.height)
}

func nearbyPlaceholderRows(messages []string) [][]inlineSpan {
	rows := make([][]inlineSpan, 0, max(3, len(messages)))
	for _, message := range messages {
		rows = append(rows, []inlineSpan{{text: message, tone: toneMuted}})
	}
	for len(rows) < 3 {
		rows = append(rows, nil)
	}
	return rows
}

func (m nearbyModel) previewStatsGrid(width int, r flight.NearbyAircraft, tall bool) []string {
	altitude := nearbyAltitude(r)
	speed := nearbyGroundSpeed(r)
	bearing := nearbyBearing(r)
	fixAge := nearbyFixAge(r, m.now)
	altCaption := ""
	if r.OnGround != nil && *r.OnGround {
		altCaption = "surface report"
	} else if r.AltitudeFeet != nil {
		altCaption = "barometric"
	}
	speedCaption := ""
	if r.GroundSpeed != nil {
		speedCaption = "reported"
	}
	fixCaption := ""
	if r.PositionUpdated != nil {
		fixCaption = "position"
	}
	cards := []metricCardSpec{
		{Label: "Altitude", Value: altitude, Caption: altCaption, Tone: nearbyValueTone(altitude)},
		{Label: "Ground Speed", Value: speed, Caption: speedCaption, Tone: nearbyValueTone(speed)},
		{Label: "Bearing", Value: bearing, Caption: "from centre", Tone: toneNeutral},
		{Label: "Fix Age", Value: fixAge, Caption: fixCaption, Tone: nearbyValueTone(fixAge)},
	}
	widths := splitColumns(width, 2, 2)
	if len(widths) != 2 {
		return renderMetricRows(m.styles, cards, []int{width})
	}
	lines := []string{}
	for i := 0; i < len(cards); i += 2 {
		left := renderMetricCard(m.styles, cards[i], widths[0], tall)
		right := renderMetricCard(m.styles, cards[i+1], widths[1], tall)
		lines = append(lines, joinColumns([][]string{left, right}, widths, 2)...)
		if i+2 < len(cards) {
			lines = append(lines, "")
		}
	}
	return lines
}

func nearbyRetainedPreviewMessages(width int, stopped, hasRows bool) []string {
	title := "NOT CURRENT"
	if stopped {
		title = "STOPPED · NOT CURRENT"
	}
	contentWidth := surfaceContentWidth(width)
	detail := "No current observations retained"
	if hasRows {
		detail = "Retained observations are not selectable"
		if ansiWidth(detail) > contentWidth {
			detail = "Retained rows are not selectable"
		}
		if ansiWidth(detail) > contentWidth {
			detail = "Not selectable"
		}
	}
	return []string{title, detail}
}

func (m nearbyModel) selectAircraftPrompt() string {
	if m.mapMode {
		return "Select an aircraft with Tab / Shift+Tab"
	}
	return "Select an aircraft with ↑↓ / j k"
}

func (m nearbyModel) selectAgainPrompt() string {
	if m.mapMode {
		return "Use Tab / Shift+Tab to select again"
	}
	return "Use arrows to select again"
}

func (m nearbyModel) detailedPreviewLines(width int, rows []flight.NearbyAircraft, index int, includeRule bool) []string {
	tall := m.detailTall()
	lines := []string{}
	if includeRule {
		lines = append(lines, renderSectionRule(m.styles, "Selected Aircraft", width))
	}
	if m.snapshot.Error != "" {
		return append(lines, renderSurfaceCard(m.styles, width, tall,
			nearbyPlaceholderRows(nearbyRetainedPreviewMessages(width, m.finished, len(rows) > 0)))...)
	}
	if index < 0 || index >= len(rows) {
		messages := []string{m.selectAircraftPrompt()}
		if m.selectionLost {
			messages = []string{"Selected aircraft left the fresh list", m.selectAgainPrompt()}
		} else if len(rows) == 0 {
			if !m.received {
				messages = []string{"Waiting for aircraft…"}
			} else {
				messages = []string{"No fresh positions in radius", "Coverage may be incomplete"}
			}
		}
		if m.finished {
			messages = append([]string{"STOPPED"}, messages...)
		}
		return append(lines, renderSurfaceCard(m.styles, width, tall, nearbyPlaceholderRows(messages))...)
	}
	r := rows[index]
	primary := nearbyCallsign(r.Aircraft)
	context := strings.Join(nearbyIdentityContext(r, primary, false), " · ")
	if context == "" {
		context = "type/registration unavailable"
	}
	identityRows := [][]inlineSpan{
		{{text: primary, tone: toneAccent, bold: true}},
		{{text: context, tone: toneMuted}},
		{{text: fmt.Sprintf("%.1f nm from centre", r.DistanceNM), tone: toneMuted}},
	}
	lines = append(lines, renderSurfaceCard(m.styles, width, tall, identityRows)...)
	lines = append(lines, "")
	lines = append(lines, m.previewStatsGrid(width, r, tall)...)
	return lines
}

func (m nearbyModel) inlinePreviewLines(width int, rows []flight.NearbyAircraft, index int) []string {
	lines := []string{renderSectionRule(m.styles, "Selected Aircraft", width)}
	return append(lines, m.compactPreviewLines(width, rows, index)...)
}

func (m nearbyModel) compactPreviewLines(width int, rows []flight.NearbyAircraft, index int) []string {
	if m.snapshot.Error != "" {
		messages := nearbyRetainedPreviewMessages(width, m.finished, len(rows) > 0)
		card := [][]inlineSpan{{{text: messages[0], tone: toneWarn, bold: true}}}
		for _, message := range messages[1:] {
			card = append(card, []inlineSpan{{text: message, tone: toneMuted}})
		}
		return renderSurfaceCard(m.styles, width, false, card)
	}
	if index < 0 || index >= len(rows) {
		messages := []string{"Select an aircraft"}
		if m.selectionLost {
			messages = []string{"Selection lost", m.selectAgainPrompt()}
		} else if len(rows) == 0 {
			if !m.received {
				messages = []string{"Waiting for aircraft…"}
			} else {
				messages = []string{"No fresh positions in radius", "Coverage may be incomplete"}
			}
		}
		if m.finished {
			switch {
			case m.selectionLost:
				messages = []string{"STOPPED", "Selection lost"}
			case len(rows) == 0 && !m.received:
				messages = []string{"STOPPED", "No observations received"}
			case len(rows) == 0:
				messages = []string{"STOPPED", "No fresh positions in radius"}
			default:
				messages = []string{"STOPPED", "Select an aircraft"}
			}
		}
		return renderSurfaceCard(m.styles, width, false, nearbyPlaceholderRows(messages)[:2])
	}
	r := rows[index]
	primary := nearbyCallsign(r.Aircraft)
	context := strings.Join(nearbyIdentityContext(r, primary, true), " · ")
	identity := []inlineSpan{{text: primary, tone: toneNeutral, bold: true}}
	if context != "" {
		identity = append(identity, inlineSpan{text: " · " + context, tone: toneMuted})
	}
	altitude := nearbyAltitude(r)
	speed := nearbyGroundSpeed(r)
	stats := []inlineSpan{
		{text: "ALT ", tone: toneMuted},
		{text: altitude, tone: nearbyValueTone(altitude), bold: true},
		{text: " · GS ", tone: toneMuted},
		{text: speed, tone: nearbyValueTone(speed), bold: true},
	}
	bearing := nearbyBearing(r)
	fixAge := nearbyFixAge(r, m.now)
	contextLine := []inlineSpan{
		{text: fmt.Sprintf("%.1fnm", r.DistanceNM), tone: toneMuted},
		{text: " · " + bearing, tone: toneNeutral},
		{text: " · fix " + fixAge, tone: toneMuted},
	}
	return renderSurfaceCard(m.styles, width, false, [][]inlineSpan{identity, stats, contextLine})
}

func (m nearbyModel) pageSize() int {
	viewport := viewportWidth(m.width)
	bodyWidth := nearbyContentWidth(m.width)
	if bodyWidth <= 0 {
		return 1
	}
	header := m.nearbyHeaderLines(viewport)
	footer := m.nearbyFooterLines(viewport)
	bodyHeight := bodyHeightFor(m.height, len(header), len(footer))
	rows := m.rows()
	index := m.index(rows)
	if m.snapshot.Error != "" {
		index = -1
	}
	switch m.layoutKind() {
	case nearbyWide:
		return max(1, twoLineCapacity(bodyHeight, true))
	case nearbyInline:
		preview := m.inlinePreviewLines(bodyWidth, rows, index)
		return max(1, twoLineCapacity(max(0, bodyHeight-len(preview)), true))
	default:
		preview := m.compactPreviewLines(bodyWidth, rows, index)
		return max(1, oneLineCapacity(max(0, bodyHeight-len(preview)), true))
	}
}

func (m nearbyModel) helpHeaderLines(width int) []string {
	if m.layoutKind() != nearbyCompact {
		return m.nearbyHeaderLines(width)
	}
	afterBrand, _, afterStatus := m.headerSpacing()
	rows := m.rows()
	lines := []string{renderNearbyBrandLine(m.styles, width, m.nearbyBadgeSpec(len(rows)))}
	if afterBrand {
		lines = append(lines, "")
	}
	lines = append(lines, renderInlineSpans(m.styles, width, inlineSpan{text: m.nearbySourceLine(width), tone: toneMuted}))
	if m.snapshot.Interference != nil {
		summary, _ := m.interferenceStatus(width)
		lines = append(lines, renderInlineSpans(m.styles, width, inlineSpan{text: summary, tone: toneMuted}))
	}
	if afterStatus {
		lines = append(lines, "")
	}
	return lines
}

func (m nearbyModel) helpFooterLines(width int) []string {
	return []string{
		renderInlineSpans(m.styles, width, inlineSpan{text: m.nearbyAttribution(width), tone: toneSubtle}),
		renderKeyHints(m.styles, width, []keyHint{
			{Key: "? / Esc", Label: "Close Help", Tone: toneMuted, Priority: 100},
			{Key: "q", Label: "Quit", Tone: toneMuted, Priority: 100},
		}),
	}
}

func (m nearbyModel) helpControlHints() []keyHint {
	if m.mapMode {
		return m.mapHelpControlHints()
	}
	hints := []keyHint{
		{Key: "↑↓ / j k", Label: "Select", Tone: toneMuted, Priority: 100},
		{Key: "PgUp/PgDn", Label: "Page", Tone: toneMuted, Priority: 70},
		{Key: "Enter", Label: "Track", Tone: toneMuted, Priority: 80},
		{Key: "T", Label: "Theme", Tone: toneMuted, Priority: 85},
		{Key: "m", Label: "Map", Tone: toneMuted, Priority: 75},
		{Key: "q / Ctrl+C", Label: "Quit", Tone: toneMuted, Priority: 95},
	}
	if m.detailDisabled {
		hints[2] = keyHint{Key: "Enter", Label: "Unavailable", Tone: toneSubtle, Priority: 60}
	}
	return hints
}

func (m nearbyModel) helpControlLines(width int) []string {
	rows := wrapKeyHints(width, m.helpControlHints())
	lines := make([]string, 0, len(rows))
	for _, row := range rows {
		if line := renderKeyHints(m.styles, width, row); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func nearbyHelpURLs(width int) []string {
	if ansiWidth("https://open-meteo.com · https://www.geonames.org") <= width {
		return []string{"https://open-meteo.com · https://www.geonames.org", "https://adsb.fi · https://www.adsb.lol"}
	}
	return []string{"https://open-meteo.com", "https://www.geonames.org", "https://adsb.fi", "https://www.adsb.lol"}
}

func nearbyHelpDescriptions() []string {
	return []string{
		"Esc in detail returns here; close help first.",
		"Sorted by horizontal distance from the fixed search centre.",
		"Bearing is from the centre, clockwise from true north.",
		"Not device geolocation, slant range, or visibility prediction.",
		"Only valid ICAO hex and fixes ≤90s old (≤5s ahead) are listed.",
		"Retained results after errors are NOT CURRENT or selectable.",
		"Selected aircraft is followed by hex, not its changing callsign.",
		"Reference routes resolve in the background; not confirmed dated flights.",
		"[T] Opens the theme picker; [Enter] applies and saves, [Esc] restores.",
		"Nearby list never requests or shows photos; --photo applies in detail.",
	}
}

func nearbyHelpSelection(slots int, details, descriptions []string) []string {
	if slots <= 0 {
		return nil
	}
	if len(details) == 0 {
		return append([]string{}, descriptions[:min(slots, len(descriptions))]...)
	}
	if slots >= len(details) {
		selected := append([]string{}, details...)
		selected = append(selected, descriptions[:min(slots-len(details), len(descriptions))]...)
		return selected
	}
	var evidence, context []string
	for _, line := range details {
		if strings.Contains(line, " · ") && !strings.HasPrefix(line, "Aircraft:") &&
			!strings.HasPrefix(line, "Feed pattern;") && !strings.HasPrefix(line, "Window:") {
			evidence = append(evidence, line)
		} else {
			context = append(context, line)
		}
	}
	selected := append([]string{}, evidence[:min(slots, len(evidence))]...)
	remaining := slots - len(selected)
	if remaining > 0 {
		selected = append(selected, context[:min(remaining, len(context))]...)
	}
	return selected
}

func (m nearbyModel) nearbyHelpLines(width int, bodyHeight int) []string {
	var details []string
	if m.snapshot.Interference != nil {
		_, details = m.interferenceStatus(width)
	}
	urls := nearbyHelpURLs(width)
	capacity := max(0, bodyHeight-1)
	controls := m.helpControlLines(width)
	replayLine := ""
	if m.detailDisabled {
		replayLine = "Enter unavailable in replay."
	}
	fixed := len(controls)
	if replayLine != "" {
		fixed++
	}
	slots := max(0, capacity-fixed-len(urls))
	descriptions := nearbyHelpDescriptions()
	if m.mapMode {
		descriptions = append(nearbyMapHelpDescriptions(), descriptions...)
	}
	selected := nearbyHelpSelection(slots, details, descriptions)
	content := append([]string{}, controls...)
	if replayLine != "" {
		content = append(content, renderInlineSpans(m.styles, width, inlineSpan{text: replayLine, tone: toneMuted}))
	}
	for _, line := range selected {
		content = append(content, renderInlineSpans(m.styles, width, inlineSpan{text: line, tone: toneMuted}))
	}
	for _, line := range urls {
		content = append(content, renderInlineSpans(m.styles, width, inlineSpan{text: line, tone: toneMuted}))
	}
	if len(content) > capacity {
		content = content[:capacity]
	}
	lines := []string{renderSectionRule(m.styles, "Nearby Help", width)}
	return append(lines, content...)
}

func (m nearbyModel) nearbyBodyLines(width, bodyHeight int, rows []flight.NearbyAircraft, index int) []string {
	if m.mapMode {
		return m.nearbyMapBodyLines(width, bodyHeight, rows, index)
	}
	var body []string
	switch m.layoutKind() {
	case nearbyWide:
		widths := splitColumns(width, 2, 4)
		if len(widths) == 2 {
			master, _ := m.twoLineListLines(widths[0], bodyHeight, rows, index, true)
			preview := m.detailedPreviewLines(widths[1], rows, index, true)
			body = joinColumns([][]string{master, preview}, widths, 4)
		} else {
			master, _ := m.twoLineListLines(width, bodyHeight, rows, index, true)
			body = master
		}
	case nearbyInline:
		preview := m.inlinePreviewLines(width, rows, index)
		if len(preview) > max(1, bodyHeight-1) {
			preview = preview[:max(1, bodyHeight-1)]
		}
		listArea := max(1, bodyHeight-len(preview))
		list, _ := m.twoLineListLines(width, listArea, rows, index, true)
		body = append(list, preview...)
	default:
		preview := m.compactPreviewLines(width, rows, index)
		if len(preview) > max(1, bodyHeight-1) {
			preview = preview[:max(1, bodyHeight-1)]
		}
		listArea := max(1, bodyHeight-len(preview))
		list, _ := m.compactListLines(width, listArea, rows, index, true)
		body = append(list, preview...)
	}
	if len(body) > bodyHeight {
		body = body[:bodyHeight]
	}
	return body
}

func (m nearbyModel) View() tea.View {
	if m.width < 38 || m.height < 14 {
		return m.styles.themedView(bounded("AEROLATCH / NEARBY\nResize terminal to at least 38×14.\nq / Ctrl+C quit", m.width, m.height), m.width, m.height)
	}
	viewport := viewportWidth(m.width)
	bodyWidth := nearbyContentWidth(m.width)
	var header, body, footer []string
	switch {
	case m.themeState.picker.open:
		header = m.nearbyHeaderLines(viewport)
		attribution := renderInlineSpans(m.styles, viewport, inlineSpan{text: m.nearbyAttribution(viewport), tone: toneSubtle})
		footer = append([]string{attribution}, pickerKeyLines(viewport, m.styles)...)
		bodyHeight := bodyHeightFor(m.height, len(header), len(footer))
		body = renderThemePicker(&m.themeState, bodyWidth, bodyHeight)
	case m.help:
		header = m.helpHeaderLines(viewport)
		footer = m.helpFooterLines(viewport)
		bodyHeight := bodyHeightFor(m.height, len(header), len(footer))
		body = m.nearbyHelpLines(bodyWidth, bodyHeight)
	default:
		header = m.nearbyHeaderLines(viewport)
		footer = m.nearbyFooterLines(viewport)
		bodyHeight := bodyHeightFor(m.height, len(header), len(footer))
		rows := m.rows()
		index := m.index(rows)
		if m.snapshot.Error != "" {
			index = -1
		}
		body = m.nearbyBodyLines(bodyWidth, bodyHeight, rows, index)
	}
	rows := composeViewport(header, body, footer, viewport, bodyWidth, m.height)
	return m.styles.themedView(strings.Join(rows, "\n"), m.width, m.height)
}
