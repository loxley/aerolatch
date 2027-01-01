package dashboard

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"

	"aerolatch/internal/flight"
	"aerolatch/internal/schedule"
)

type arrivalDetails struct {
	phase       string
	distance    string
	eta         string
	assessment  inlineSpan
	evidence    string
	surface     string
	reason      string
	airport     bool
	airportLine inlineSpan
	airportWhen string
	airportInfo string
	inferred    inlineSpan
}

type routePresentation struct {
	label              string
	origin             string
	destination        string
	sourceDetail       string
	fallback           string
	originAirport      flight.Airport
	destinationAirport flight.Airport
}

type measuredValues struct {
	altitude        string
	altitudeCaption string
	speed           string
	track           string
	rate            string
}

type swedaviaAirportInfo struct {
	flight     *flight.ScheduledFlight
	movement   string
	actualVerb string
	scheduled  *time.Time
	estimated  *time.Time
	actual     *time.Time
	terminal   string
	gate       string
}

func (m model) effectiveRoute() flight.EffectiveRoute {
	return flight.ResolveEffectiveRoute(m.snapshot, flight.RouteResolutionOptions{Stale: m.state() == "STALE"})
}

func (m model) matchedSwedaviaAirport() (swedaviaAirportInfo, bool) {
	if !m.effectiveRoute().MatchedSwedavia {
		return swedaviaAirportInfo{}, false
	}
	report := m.snapshot.AirportReport
	if report == nil || report.Flight == nil {
		return swedaviaAirportInfo{}, false
	}
	f := report.Flight
	info := swedaviaAirportInfo{
		flight:   f,
		movement: "Arrival", actualVerb: "Arrived",
		terminal: clean(f.Terminal), gate: clean(f.Gate),
	}
	if report.Direction == "departures" {
		info.movement = "Departure"
		info.actualVerb = "Departed"
		info.scheduled = f.Departure.Scheduled
		info.estimated = f.Departure.Estimated
		info.actual = f.Departure.Actual
	} else {
		info.scheduled = f.Arrival.Scheduled
		info.estimated = f.Arrival.Estimated
		info.actual = f.Arrival.Actual
	}
	return info, true
}

func appendUniqueValue(parts []string, value string) []string {
	value = clean(value)
	if value == "" {
		return parts
	}
	for _, existing := range parts {
		if strings.EqualFold(existing, value) {
			return parts
		}
	}
	return append(parts, value)
}

func (m model) swedaviaIdentityLine(width int, info swedaviaAirportInfo) string {
	s := m.snapshot
	a, _ := m.aircraft()
	callsign := clean(info.flight.Callsign)
	if callsign == "" {
		callsign = clean(s.Callsign)
	}
	identityParts := []string{}
	if callsign != "" {
		identityParts = append(identityParts, callsign)
	}
	identityParts = appendUniqueValue(identityParts, info.flight.FlightID)
	if len(identityParts) == 0 {
		identityParts = appendUniqueValue(identityParts, s.Query)
	}

	aircraftParts := []string{}
	if a != nil {
		aircraftParts = appendUniqueValue(aircraftParts, a.Type)
		registration := clean(a.Registration)
		if registration == "" {
			registration = clean(info.flight.Registration)
		}
		aircraftParts = appendUniqueValue(aircraftParts, registration)
	} else {
		aircraftParts = appendUniqueValue(aircraftParts, info.flight.Registration)
	}

	spans := []inlineSpan{}
	if len(identityParts) > 0 {
		spans = append(spans, inlineSpan{text: strings.Join(identityParts, " · "), tone: toneNeutral, bold: true})
	}
	if len(aircraftParts) > 0 {
		if len(spans) > 0 {
			spans = append(spans, inlineSpan{text: "  ", tone: toneSubtle})
		}
		spans = append(spans, inlineSpan{text: strings.Join(aircraftParts, " · "), tone: toneMuted})
	}
	return renderInlineSpans(m.styles, width, spans...)
}

func (m model) headerLines(width int) []string {
	spaced := m.height >= 22
	lines := []string{m.headerLine(width)}
	if errLine := m.errorLine(width); errLine != "" {
		lines = append(lines, errLine)
	} else if spaced {
		lines = append(lines, "")
	}
	lines = append(lines, m.identityLine(width), m.airlineLine(width))
	if spaced {
		lines = append(lines, "")
	}
	rp := m.routeState()
	lines = append(lines,
		renderInlineSpans(m.styles, width, inlineSpan{text: rp.label, tone: toneMuted}),
		m.routeLine(width, rp),
	)
	if m.showAirportNames {
		lines = append(lines, m.airportNameLines(width, rp)...)
	}
	lines = append(lines, m.airportHeaderLines(width)...)
	return lines
}

func (m model) airportHeaderLines(width int) []string {
	info, ok := m.matchedSwedaviaAirport()
	if !ok {
		return nil
	}
	if m.height >= 28 {
		return m.fullSwedaviaAirportLines(width, info)
	}
	line := m.compactSwedaviaAirportLine(width, info)
	if line == "" {
		return nil
	}
	return []string{line}
}

func swedaviaMovementTimeLine(info swedaviaAirportInfo) string {
	if info.actual != nil {
		return info.actualVerb + " " + info.actual.UTC().Format("15:04:05") + " UTC"
	}
	if info.estimated != nil {
		return "Estimated " + info.estimated.UTC().Format("15:04") + " UTC"
	}
	return ""
}

func (m model) fullSwedaviaAirportLines(width int, info swedaviaAirportInfo) []string {
	lines := make([]string, 0, 3)
	if info.scheduled != nil {
		lines = append(lines, renderInlineSpans(m.styles, width,
			inlineSpan{text: "Scheduled " + info.scheduled.UTC().Format("15:04") + " UTC", tone: toneMuted}))
	}
	if line := swedaviaMovementTimeLine(info); line != "" {
		lines = append(lines, renderInlineSpans(m.styles, width, inlineSpan{text: line, tone: toneMuted}))
	}
	if line := swedaviaTerminalGateLine(info); line != "" {
		lines = append(lines, renderInlineSpans(m.styles, width, inlineSpan{text: line, tone: toneMuted}))
	}
	return lines
}

func swedaviaTerminalGateLine(info swedaviaAirportInfo) string {
	parts := []string{}
	if info.terminal != "" {
		parts = append(parts, "terminal "+info.terminal)
	}
	if info.gate != "" {
		parts = append(parts, "Gate "+info.gate)
	}
	if len(parts) == 0 {
		return ""
	}
	return info.movement + " " + strings.Join(parts, " · ")
}

func (m model) compactSwedaviaAirportLine(width int, info swedaviaAirportInfo) string {
	tokens := []string{}
	scheduledIdx, movementIdx, terminalIdx := -1, -1, -1
	if info.scheduled != nil {
		scheduledIdx = len(tokens)
		tokens = append(tokens, "Scheduled "+info.scheduled.UTC().Format("15:04")+" UTC")
	}
	if line := swedaviaMovementTimeLine(info); line != "" {
		movementIdx = len(tokens)
		tokens = append(tokens, line)
	}
	if line := swedaviaTerminalGateLine(info); line != "" {
		terminalIdx = len(tokens)
		tokens = append(tokens, line)
	}
	for i := range tokens {
		tokens[i] = clean(tokens[i])
	}
	if len(tokens) == 0 {
		return ""
	}
	if ansiWidth(strings.Join(tokens, " · ")) <= width {
		return renderInlineSpans(m.styles, width, inlineSpan{text: strings.Join(tokens, " · "), tone: toneMuted})
	}

	selected := make([]bool, len(tokens))
	used := 0
	selectToken := func(index int) {
		if index < 0 || tokens[index] == "" {
			return
		}
		added := ansiWidth(tokens[index])
		if used > 0 {
			added += 3
		}
		if used+added <= width {
			selected[index] = true
			used += added
		}
	}
	selectToken(movementIdx)
	selectToken(scheduledIdx)
	selectToken(terminalIdx)

	selectedTokens := make([]string, 0, len(tokens))
	for i, token := range tokens {
		if selected[i] {
			selectedTokens = append(selectedTokens, token)
		}
	}
	if len(selectedTokens) == 0 {
		return ""
	}
	return renderInlineSpans(m.styles, width, inlineSpan{text: strings.Join(selectedTokens, " · "), tone: toneMuted})
}

func (m model) headerLine(width int) string {
	p := m.styles
	brand := "AEROLATCH / TRACK"
	if ansiWidth(brand) > width {
		brand = "AEROLATCH"
	}
	badge := m.badge()
	badgeWidth := ansiWidth(badge)
	right := badge
	rightWidth := badgeWidth
	recordText, recordRendered := "", ""
	if m.recording.Active {
		recordText = "REC " + clean(m.recording.Filename)
		recordRendered = p.good.Render(recordText)
		right = recordRendered + "  " + badge
		rightWidth = ansiWidth(recordRendered) + 2 + badgeWidth
	}
	if rightWidth > width && recordText != "" {
		keep := max(0, width-badgeWidth-2-ansiWidth("AEROLATCH")-1)
		recordText = ansiTruncate(recordText, keep)
		recordRendered = p.good.Render(recordText)
		right = recordRendered + "  " + badge
		rightWidth = ansiWidth(recordRendered) + 2 + badgeWidth
		if recordText == "" {
			right, rightWidth = badge, badgeWidth
		}
	}
	if ansiWidth(brand)+1+rightWidth > width {
		brand = "AEROLATCH"
	}
	if ansiWidth(brand)+1+rightWidth > width {
		brand = ansiTruncate(brand, max(0, width-1-rightWidth))
	}
	left := p.brand.Render(brand)
	if brand == "AEROLATCH / TRACK" {
		left = p.brand.Render("AEROLATCH") + p.muted.Render(" / TRACK")
	}
	leftWidth := ansiWidth(left)
	gap := max(0, width-leftWidth-rightWidth)
	line := left + strings.Repeat(" ", gap) + right
	if ansiWidth(line) < width {
		line += strings.Repeat(" ", width-ansiWidth(line))
	}
	return fit(line, width)
}

func (m model) identityLine(width int) string {
	if info, ok := m.matchedSwedaviaAirport(); ok {
		return m.swedaviaIdentityLine(width, info)
	}
	s := m.snapshot
	identity := clean(s.Query)
	if s.Callsign != "" && s.Callsign != s.Query {
		identity += " → " + clean(s.Callsign)
	} else if s.Callsign == "" && s.Inspection != nil && s.Inspection.LastKnownCallsign != "" {
		identity += " → " + clean(s.Inspection.LastKnownCallsign) + " (last known)"
	}
	spans := []inlineSpan{{text: identity, tone: toneNeutral, bold: true}}
	a, _ := m.aircraft()
	if a != nil {
		parts := make([]string, 0, 2)
		if a.Type != "" {
			parts = append(parts, clean(a.Type))
		}
		if a.Registration != "" {
			parts = append(parts, clean(a.Registration))
		}
		if len(parts) > 0 {
			spans = append(spans,
				inlineSpan{text: "  ", tone: toneSubtle},
				inlineSpan{text: strings.Join(parts, " · "), tone: toneMuted},
			)
		}
	} else if len(s.Aircraft) > 1 {
		spans = append(spans,
			inlineSpan{text: "  ", tone: toneSubtle},
			inlineSpan{text: fmt.Sprintf("%d matches; no unique aircraft", len(s.Aircraft)), tone: toneWarn},
		)
	}
	return renderInlineSpans(m.styles, width, spans...)
}

func (m model) airlineLine(width int) string {
	s := m.snapshot
	airline := "Waiting for the first observation…"
	if m.received {
		airline = "Airline unavailable"
	}
	if s.Route != nil && strings.TrimSpace(clean(s.Route.Airline)) != "" {
		airline = clean(s.Route.Airline)
	}
	if m.state() != "STALE" {
		if info, ok := m.matchedSwedaviaAirport(); ok {
			if strings.TrimSpace(clean(info.flight.Airline)) != "" {
				airline = clean(info.flight.Airline)
			}
		} else if f, ok := s.MatchedSwedaviaFlight(); ok && strings.TrimSpace(clean(f.Airline)) != "" {
			airline = clean(f.Airline)
		}
	}
	return renderInlineSpans(m.styles, width, inlineSpan{text: airline, tone: toneMuted})
}

func (m model) routeState() routePresentation {
	s := m.snapshot
	resolved := m.effectiveRoute()
	if resolved.MatchedSwedavia {
		rp := routePresentation{
			label:              "AIRPORT ROUTE · SWEDAVIA",
			origin:             airport(resolved.Origin.Airport),
			destination:        airport(resolved.Destination.Airport),
			originAirport:      resolved.Origin.Airport,
			destinationAirport: resolved.Destination.Airport,
		}
		details := []string{}
		if resolved.DestinationOverridden {
			details = append(details, resolved.Destination.TrackSourceLabel())
		}
		if resolved.MatchedReferenceMismatch && resolved.ReferenceRouteOrigin != nil && resolved.ReferenceRouteDestination != nil {
			details = append(details, "ref "+airport(resolved.ReferenceRouteOrigin.Airport)+"→"+airport(resolved.ReferenceRouteDestination.Airport))
		}
		if len(details) > 0 {
			rp.sourceDetail = strings.Join(details, " · ")
		}
		return rp
	}
	rp := routePresentation{label: "REFERENCE ROUTE"}
	if resolved.RoutePresent {
		switch {
		case s.RouteSource == "Swedavia":
			rp.label = "DATED ROUTE"
		case s.Inspection != nil && (s.Callsign == "" || m.state() != "LIVE" || s.Inspection.RouteStatus != "available"):
			rp.label = "LAST-KNOWN ROUTE"
		}
		rp.origin = airport(resolved.Origin.Airport)
		rp.destination = airport(resolved.Destination.Airport)
		rp.originAirport, rp.destinationAirport = resolved.Origin.Airport, resolved.Destination.Airport
		if resolved.DestinationOverridden {
			rp.sourceDetail = resolved.Destination.TrackSourceLabel()
		} else if s.Destination != nil {
			label := flight.DestinationSourceLabel(s.Destination.Source)
			if airport(s.Destination.Airport) != rp.destination {
				rp.sourceDetail = "Using " + airport(s.Destination.Airport) + " · " + label
			} else {
				rp.sourceDetail = label
			}
		}
		return rp
	}
	if s.Destination != nil {
		label := resolved.Destination.TrackSourceLabel()
		rp.label = "DESTINATION"
		rp.fallback = "Destination: " + airport(resolved.Destination.Airport) + " (" + label + ")"
		rp.sourceDetail = label
		rp.destinationAirport = resolved.Destination.Airport
		return rp
	}
	rp.label = "ROUTE"
	rp.fallback = "Destination unavailable; use --destination to enable arrival estimates"
	if m.canReturn {
		rp.fallback = "Physical aircraft tracking · route/destination not resolved"
	}
	if info := s.Inspection; info != nil {
		switch info.RouteStatus {
		case "resolving":
			rp.label = "REFERENCE ROUTE"
			rp.fallback = "Resolving reference route for " + clean(info.RouteCallsign) + "…"
		case "available":
			rp.label = "REFERENCE ROUTE"
			rp.fallback = "Reference resolved · updating tracking destination…"
		case "unavailable":
			rp.label = "REFERENCE ROUTE"
			rp.fallback = "Reference route unavailable"
			if info.LastKnownCallsign == "" {
				rp.fallback += " · no callsign broadcast"
			}
		}
	}
	return rp
}

func (m model) routeLine(width int, rp routePresentation) string {
	p := m.styles
	if rp.origin == "" || rp.destination == "" {
		return renderInlineSpans(p, width, inlineSpan{text: rp.fallback, tone: toneMuted})
	}
	const (
		maxTrackCells         = 12
		minProgressTrackCells = 3
	)
	originWidth, destWidth := ansiWidth(rp.origin), ansiWidth(rp.destination)
	suffix := ""
	if rp.sourceDetail != "" {
		suffix = "  ·  " + rp.sourceDetail
	}
	suffixWidth := ansiWidth(suffix)
	fraction, hasProgress := m.routeProgress(rp)
	pctText := ""
	progressWidth := 0
	if hasProgress {
		pctText = fmt.Sprintf("~%d%%", routeProgressDisplayPercent(fraction))
		progressWidth = ansiWidth(pctText)
		maxTrack := width - (originWidth + destWidth + 3) - suffixWidth - progressWidth
		if maxTrack < minProgressTrackCells && suffix != "" {
			suffix = ""
			suffixWidth = 0
			maxTrack = width - (originWidth + destWidth + 3) - progressWidth
		}
		if maxTrack >= minProgressTrackCells {
			trackCells := min(maxTrackCells, maxTrack)
			spans := []inlineSpan{
				{text: rp.origin, tone: toneNeutral, bold: true},
				{text: " ", tone: toneMuted},
			}
			spans = append(spans, routeProgressTrackSpans(fraction, trackCells)...)
			spans = append(spans,
				inlineSpan{text: " " + rp.destination, tone: toneNeutral, bold: true},
				inlineSpan{text: " " + pctText, tone: toneAccent},
			)
			if suffix != "" {
				spans = append(spans, inlineSpan{text: suffix, tone: toneSubtle})
			}
			return renderInlineSpans(p, width, spans...)
		}
	}
	maxArrow := width - (originWidth + destWidth + 3) - suffixWidth
	if maxArrow < 3 && suffix != "" {
		suffix = ""
		suffixWidth = 0
		maxArrow = width - (originWidth + destWidth + 3)
	}
	if maxArrow < 1 {
		return renderInlineSpans(p, width,
			inlineSpan{text: rp.origin, tone: toneNeutral, bold: true},
			inlineSpan{text: " → ", tone: toneSubtle},
			inlineSpan{text: rp.destination, tone: toneNeutral, bold: true},
		)
	}
	dashes := min(12, maxArrow)
	spans := []inlineSpan{
		{text: rp.origin, tone: toneNeutral, bold: true},
		{text: " ", tone: toneMuted},
		{text: strings.Repeat("─", dashes) + "→", tone: toneSubtle},
		{text: " " + rp.destination, tone: toneNeutral, bold: true},
	}
	if suffix != "" {
		spans = append(spans, inlineSpan{text: suffix, tone: toneSubtle})
	}
	return renderInlineSpans(p, width, spans...)
}

func (m model) routeSummary() string {
	s := m.snapshot
	resolved := m.effectiveRoute()
	route := "Destination unavailable; use --destination to enable arrival estimates"
	if m.canReturn {
		route = "Physical aircraft tracking · route/destination not resolved"
	}
	if info := s.Inspection; info != nil {
		switch info.RouteStatus {
		case "resolving":
			route = "Resolving reference route for " + clean(info.RouteCallsign) + "…"
		case "available":
			route = "Reference resolved · updating tracking destination…"
		case "unavailable":
			route = "Reference route unavailable"
			if info.LastKnownCallsign == "" {
				route += " · no callsign broadcast"
			}
		}
	}
	if resolved.RoutePresent {
		label := "Reference: "
		if s.Inspection != nil && (s.Callsign == "" || m.state() != "LIVE" || s.Inspection.RouteStatus != "available") {
			label = "Last-known reference: "
		}
		if s.RouteSource == "Swedavia" {
			label = "Dated route: "
		}
		if resolved.MatchedSwedavia {
			label = "Airport route: "
		}
		route = label + airport(resolved.Origin.Airport) + " → " + airport(resolved.Destination.Airport)
		if resolved.DestinationOverridden {
			route += " (" + resolved.Destination.TrackSourceLabel() + ")"
		}
		if resolved.MatchedReferenceMismatch && resolved.ReferenceRouteOrigin != nil && resolved.ReferenceRouteDestination != nil {
			route += " | ref " + airport(resolved.ReferenceRouteOrigin.Airport) + " → " + airport(resolved.ReferenceRouteDestination.Airport)
		}
		if s.Destination != nil && !resolved.DestinationOverridden {
			route += " | Using " + airport(s.Destination.Airport) + " (" + flight.DestinationSourceLabel(s.Destination.Source) + ")"
		}
		return route
	}
	if s.Destination != nil {
		route = "Destination: " + airport(resolved.Destination.Airport) + " (" + resolved.Destination.TrackSourceLabel() + ")"
	}
	return route
}

func (m model) badgeSpec() statusBadgeSpec {
	state := m.state()
	if m.replay {
		if m.finished || state == "STOPPED" {
			return statusBadgeSpec{Glyph: "■", Text: "REPLAY · STOPPED", Tone: toneBad}
		}
		label := "REPLAY"
		if state != "LIVE" && state != "" {
			label += " · " + state
		}
		return statusBadgeSpec{Glyph: "◆", Text: label, Tone: toneAccent}
	}
	switch state {
	case "LIVE":
		glyph := "●"
		if !m.liveDotOn {
			glyph = "○"
		}
		return statusBadgeSpec{Glyph: glyph, Text: state, Tone: toneGood}
	case "LANDED / AIRPORT", "LIKELY LANDED":
		return statusBadgeSpec{Glyph: "●", Text: state, Tone: toneGood}
	case "ERROR", "STOPPED", "CANCELLED", "REMOVED / AIRPORT":
		return statusBadgeSpec{Glyph: "■", Text: state, Tone: toneBad}
	case "STALE", "RETRYING", "CLOCK SKEW", "PROVIDER WAIT", "WAITING / SCHEDULE":
		return statusBadgeSpec{Glyph: "▲", Text: state, Tone: toneWarn}
	case "CONNECTING", "SCHEDULED", "VISIBLE / NO FIX", "AMBIGUOUS":
		return statusBadgeSpec{Glyph: "◆", Text: state, Tone: toneAccent}
	default:
		return statusBadgeSpec{Glyph: "●", Text: state, Tone: toneMuted}
	}
}

func (m model) badge() string {
	return renderStatusBadge(m.styles, m.badgeSpec())
}

func groupedDigits(value int64) string {
	text := strconv.FormatInt(value, 10)
	if len(text) <= 3 {
		return text
	}
	first := len(text) % 3
	if first == 0 {
		first = 3
	}
	var b strings.Builder
	b.WriteString(text[:first])
	for i := first; i < len(text); i += 3 {
		b.WriteByte(',')
		b.WriteString(text[i : i+3])
	}
	return b.String()
}

func formatMeasuredValue(value float64, unit string, plusSign, space bool) string {
	rounded := int64(math.Round(value))
	sign := ""
	if rounded < 0 {
		sign = "-"
		rounded = -rounded
	} else if rounded > 0 && plusSign {
		sign = "+"
	}
	text := sign + groupedDigits(rounded)
	if unit != "" {
		if space {
			text += " "
		}
		text += unit
	}
	return text
}

func formatFallbackMeasurement(reported *float64, calculated *flight.CalculatedMeasurement, unit string, plusSign, space bool) string {
	if reported != nil {
		return formatMeasuredValue(*reported, unit, plusSign, space)
	}
	if calculated != nil {
		return "~" + formatMeasuredValue(calculated.Value, unit, plusSign, space)
	}
	return "unavailable"
}

func (m model) measuredValues() measuredValues {
	values := measuredValues{altitude: "unavailable", speed: "unavailable", track: "unavailable", rate: "unavailable"}
	a, _ := m.aircraft()
	if a == nil {
		return values
	}
	var c flight.CalculatedKinematics
	if a.Calculated != nil {
		c = *a.Calculated
	}
	if a.AltitudeFeet != nil {
		values.altitude = formatMeasuredValue(*a.AltitudeFeet, "ft", false, true)
	}
	values.speed = formatFallbackMeasurement(a.GroundSpeed, c.GroundSpeed, "kt", false, true)
	values.track = formatFallbackMeasurement(a.Track, c.GroundTrack, "°", false, false)
	values.rate = formatFallbackMeasurement(a.VerticalRate, c.VerticalRate, "ft/min", true, true)
	if a.OnGround != nil && *a.OnGround {
		values.altitude = "On ground"
		values.altitudeCaption = "surface report"
	}
	return values
}

func (m model) touchdownValues() (string, string) {
	s := m.snapshot
	value := "unavailable"
	caption := ""
	if s.Tracking != nil && s.Tracking.FlightState == "subsequent_departure" {
		return value, "new session required"
	}
	if e := s.LandingEstimate; e != nil {
		currentEstimate := m.state() == "LIVE" && e.Status == "estimated" && e.TouchdownAt != nil && e.TouchdownAt.After(m.now)
		if currentEstimate {
			value = "~" + e.TouchdownAt.UTC().Format("15:04 UTC")
		} else if m.state() == "LIVE" && e.Status == "estimated" && e.TouchdownAt != nil {
			value = "awaiting fresh fix"
		}
		parts := []string{}
		if currentEstimate && e.MinutesRemaining != nil && *e.MinutesRemaining > 0 {
			minutes := *e.MinutesRemaining
			if minutes < 1 {
				parts = append(parts, "~<1 min")
			} else {
				parts = append(parts, fmt.Sprintf("~%.0f min", math.Round(minutes)))
			}
		}
		if e.DistanceNM != nil {
			prefix := ""
			if m.state() != "LIVE" {
				prefix = "last "
			}
			parts = append(parts, fmt.Sprintf("%s%.1f nm · straight line", prefix, *e.DistanceNM))
		}
		caption = strings.Join(parts, " · ")
	}
	if caption == "" {
		if a := s.Arrival; a != nil && a.DistanceNM != nil {
			caption = fmt.Sprintf("last %.1f nm", *a.DistanceNM)
		}
	}
	return value, caption
}

func roundCaptionDistance(caption string) string {
	idx := strings.Index(caption, " nm")
	if idx < 0 {
		return caption
	}
	start := idx
	for start > 0 && (caption[start-1] == '.' || (caption[start-1] >= '0' && caption[start-1] <= '9')) {
		start--
	}
	if start == idx {
		return caption
	}
	distance, err := strconv.ParseFloat(caption[start:idx], 64)
	if err != nil {
		return caption
	}
	return caption[:start] + strconv.FormatFloat(math.Round(distance), 'f', 0, 64) + caption[idx:]
}

func fitTouchdownCaption(caption string, width int) string {
	if width <= 0 {
		return ""
	}
	if ansiWidth(caption) <= width {
		return caption
	}
	rounded := roundCaptionDistance(caption)
	if ansiWidth(rounded) <= width {
		return rounded
	}
	trimmed := strings.TrimSuffix(caption, " · straight line")
	if ansiWidth(trimmed) <= width {
		return trimmed
	}
	trimmed = strings.TrimSuffix(rounded, " · straight line")
	if ansiWidth(trimmed) <= width {
		return trimmed
	}
	return ansiTruncate(trimmed, width)
}

type metricRowColumnText struct {
	label, value, caption string
}

type metricRowColumns struct {
	label, value, caption, spark int
}

func fitMetricRowColumns(contentWidth int, columns []metricRowColumnText) metricRowColumns {
	maxLabel, maxValue, maxCaption := 0, 0, 0
	for _, column := range columns {
		maxLabel = max(maxLabel, ansiWidth(strings.ToUpper(clean(column.label))))
		maxValue = max(maxValue, ansiWidth(clean(column.value)))
		maxCaption = max(maxCaption, ansiWidth(clean(column.caption)))
	}
	separatorWidth := 4
	if maxCaption > 0 {
		separatorWidth += 2
	}
	budget := max(1, contentWidth-separatorWidth)
	remaining := max(0, budget-1)
	takeMinimum := func(maxWidth int) int {
		if maxWidth > 0 && remaining > 0 {
			remaining--
			return 1
		}
		return 0
	}
	labelWidth := takeMinimum(maxLabel)
	valueWidth := takeMinimum(maxValue)
	captionWidth := takeMinimum(maxCaption)
	grow := func(width *int, target int) {
		add := min(max(0, target-*width), remaining)
		*width += add
		remaining -= add
	}
	grow(&labelWidth, maxLabel)
	grow(&valueWidth, maxValue)
	grow(&captionWidth, maxCaption)
	sparkWidth := max(1, budget-labelWidth-valueWidth-captionWidth)
	return metricRowColumns{
		label:   labelWidth,
		value:   valueWidth,
		caption: captionWidth,
		spark:   sparkWidth,
	}
}

func (m model) metricCards(columnWidth int) []metricCardSpec {
	values := m.measuredValues()
	contentWidth := max(8, surfaceContentWidth(columnWidth))
	rows := chooseMetricLayout(m.width, m.height) == metricModeRows

	var rowColumns metricRowColumns
	sparkCols := contentWidth
	if rows {
		rowColumns = fitMetricRowColumns(contentWidth, []metricRowColumnText{
			{label: "Altitude", value: values.altitude, caption: values.altitudeCaption},
			{label: "Ground Speed", value: values.speed},
		})
		sparkCols = rowColumns.spark
	} else if values.altitudeCaption != "" {
		sparkCols = max(1, contentWidth-ansiWidth("  ·  ")-ansiWidth(clean(values.altitudeCaption)))
	} else {
		sparkCols = contentWidth
	}
	altVisual := sparkline(m.points, sparkCols, true)
	speedVisual := sparkline(m.points, sparkCols, false)
	speedCalculated := calculatedSpeedSeries(m.points, sparkCols)

	verticalVisual, verticalTone := verticalTrend(m)
	touchdownValue, touchdownCaption := m.touchdownValues()
	captionWidth := contentWidth
	if chooseMetricLayout(m.width, m.height) == metricModeRows {
		captionWidth = max(0, contentWidth-ansiWidth("ROUGH TOUCHDOWN")-ansiWidth(touchdownValue)-4)
	}
	touchdownCaption = fitTouchdownCaption(touchdownCaption, captionWidth)
	touchdownTone := toneMuted
	if strings.HasPrefix(touchdownValue, "~") {
		touchdownTone = toneAccent
	}

	altitudeCard := metricCardSpec{
		Label: "Altitude", Value: values.altitude, Visual: altVisual, Caption: values.altitudeCaption,
		Tone: toneNeutral, VisualTone: toneGood,
	}
	speedCard := metricCardSpec{
		Label: "Ground Speed", Value: values.speed, Visual: speedVisual,
		Tone: toneNeutral, VisualTone: toneAccent,
	}
	if speedCalculated {
		speedCard.CompactLabel = "Ground Spd~"
		if !rows {
			speedCard.LabelNote = "SPD~ · ~ calc"
		}
	}
	if rows {
		altitudeCard.FixedColumns, speedCard.FixedColumns = true, true
		altitudeCard.LabelWidth, speedCard.LabelWidth = rowColumns.label, rowColumns.label
		altitudeCard.ValueWidth, speedCard.ValueWidth = rowColumns.value, rowColumns.value
		altitudeCard.CaptionWidth, speedCard.CaptionWidth = rowColumns.caption, rowColumns.caption
	}
	return []metricCardSpec{
		altitudeCard,
		speedCard,
		{
			Label: "Vertical Rate", Value: values.rate, Visual: verticalVisual,
			Tone: toneNeutral, VisualTone: verticalTone,
		},
		{
			Label: "Rough Touchdown", Value: touchdownValue, Caption: touchdownCaption,
			Tone: touchdownTone,
		},
	}
}

func verticalTrend(m model) (string, componentTone) {
	a, _ := m.aircraft()
	if a == nil {
		return "Unavailable", toneMuted
	}
	var value *float64
	if a.VerticalRate != nil {
		value = a.VerticalRate
	} else if a.Calculated != nil && a.Calculated.VerticalRate != nil {
		value = &a.Calculated.VerticalRate.Value
	}
	if value == nil {
		return "Unavailable", toneMuted
	}
	switch {
	case *value > 0:
		return "↑ Climbing", toneGood
	case *value < 0:
		return "↓ Descending", toneAccent
	default:
		return "– Level", toneMuted
	}
}

func (m model) metricSection(width int) []string {
	p := m.styles
	switch chooseMetricLayout(m.width, m.height) {
	case metricModeCards:
		gap := 2
		widths := splitColumns(width, 2, gap)
		if len(widths) != 2 {
			cards := m.metricCards(width)
			return renderMetricRows(p, cards, splitColumns(width, 1, 0))
		}
		cards := m.metricCards(widths[0])
		tall := metricCardsVerticalPadding(m.height)
		var lines []string
		for i := 0; i < len(cards); i += 2 {
			left := renderMetricCard(p, cards[i], widths[0], tall)
			right := renderMetricCard(p, cards[i+1], widths[1], tall)
			lines = append(lines, joinColumns([][]string{left, right}, widths, gap)...)
			if i+2 < len(cards) {
				lines = append(lines, "")
			}
		}
		return lines
	default:
		cards := m.metricCards(width)
		return renderMetricRows(p, cards, splitColumns(width, 1, 0))
	}
}

func (m model) arrivalDetails() arrivalDetails {
	s := m.snapshot
	d := arrivalDetails{
		phase:       "Phase: unavailable",
		distance:    "Distance: unavailable",
		eta:         "Touchdown: unavailable",
		assessment:  inlineSpan{text: "Arrival: unknown", tone: toneMuted},
		evidence:    "Gathering observations",
		surface:     "Surface: unavailable",
		reason:      "Waiting for tracking data",
		airportLine: inlineSpan{text: "Airport: unavailable", tone: toneMuted},
		inferred:    inlineSpan{text: "Inferred: UNKNOWN", tone: toneMuted},
	}
	if m.lastPhase != "" {
		d.phase = "Last phase: " + human(m.lastPhase)
	}
	if m.received && s.Status != "visible" {
		d.evidence = "No fresh observation"
	}
	if e := s.LandingEstimate; e != nil {
		if e.Phase != "" && m.state() == "LIVE" {
			d.phase = "Phase: " + human(e.Phase)
		}
		if e.DistanceNM != nil {
			prefix := "Last distance"
			if m.state() == "LIVE" {
				prefix = "Distance"
			}
			d.distance = fmt.Sprintf("%s: %.1f nm (straight line)", prefix, *e.DistanceNM)
		}
		if e.Status == "estimated" && e.TouchdownAt != nil && m.state() == "LIVE" {
			if e.TouchdownAt.After(m.now) {
				d.eta = "Touchdown: ~" + e.TouchdownAt.UTC().Format("15:04 UTC") + " (rough)"
			} else {
				d.eta = "Touchdown: awaiting fresh fix"
			}
		}
	}
	if a := s.Arrival; a != nil {
		if a.DistanceNM != nil && (s.LandingEstimate == nil || s.LandingEstimate.DistanceNM == nil) {
			d.distance = fmt.Sprintf("Last distance: %.1f nm", *a.DistanceNM)
		}
		prefix := "Arrival: "
		if a.Historical {
			prefix = "Last report: "
			if a.Status == "possible_landing" || a.Status == "likely_landed" {
				prefix = "Last inferred: "
			}
		} else if m.state() == "STALE" {
			prefix = "Last report: "
			if a.Status == "possible_landing" || a.Status == "likely_landed" {
				prefix = "Last inferred: "
			}
		}
		tone := toneMuted
		if a.Status == "possible_landing" {
			tone = toneWarn
		}
		if a.Status == "likely_landed" {
			tone = toneGood
		}
		d.assessment = inlineSpan{text: prefix + strings.ToUpper(human(a.Status)), tone: tone}
		d.reason = clean(a.Reason)
		if a.Approach != nil {
			d.evidence = fmt.Sprintf("Approach: %d fixes / %s", a.Approach.ObservationCount, a.Approach.LastPositionAt.Sub(a.Approach.StartedAt))
			d.surface = fmt.Sprintf("Empty replies: %d · surface unknown", a.EmptyResponses)
		}
		if a.FirstSurfaceAt != nil {
			d.surface = "First surface: " + a.FirstSurfaceAt.UTC().Format("15:04:05Z")
		}
		if a.CorroboratedAt != nil {
			d.evidence = "Corroborated: " + a.CorroboratedAt.UTC().Format("15:04:05Z")
		}
		if a.SurfaceReports > 0 && a.FirstSurfaceAt != nil && a.LastSurfaceAt != nil {
			prefix := "Surface"
			if a.Historical {
				prefix = "Retained surface"
			}
			d.evidence = fmt.Sprintf("%s: %d fixes / %s", prefix, a.SurfaceReports, a.LastSurfaceAt.Sub(*a.FirstSurfaceAt).Round(time.Millisecond))
			d.surface = "Last surface: " + a.LastSurfaceAt.UTC().Format("15:04:05Z")
		}
		if a.Status == "airborne" {
			d.evidence = "Airborne report; no arrival inferred"
			d.surface = "Surface: not observed (airborne)"
		}
	}
	if s.Tracking != nil && s.Tracking.FlightState == "subsequent_departure" {
		d.phase, d.eta = "New leg / previous route inactive", "Touchdown: new session required"
		d.assessment = inlineSpan{text: "SUBSEQUENT DEPARTURE", tone: toneWarn}
		d.reason = "Continue aircraft tracking; restart for next-leg estimates"
	}
	if r := s.AirportReport; r != nil {
		if f := r.Flight; f != nil && (r.Match == "matched" || r.Stale) {
			staleAirport := r.Stale || m.state() == "STALE"
			prefix := "Airport: "
			if staleAirport {
				prefix = "Last airport: "
			}
			statusText := prefix + schedule.StatusName(f.StatusCode) + " (Swedavia)"
			tone := toneAccent
			if f.StatusCode == "LAN" {
				statusText, tone = prefix+"LANDED (Swedavia)", toneGood
			}
			if f.StatusCode == "CAN" {
				statusText, tone = prefix+"CANCELLED (Swedavia)", toneBad
			}
			d.airport = true
			d.airportLine = inlineSpan{text: statusText, tone: tone}
			times, label := f.Arrival, "Arrival"
			if r.Direction == "departures" {
				times, label = f.Departure, "Departure"
			}
			timePrefix := label
			if staleAirport {
				timePrefix = "Last " + strings.ToLower(label)
			}
			when := "Time: unavailable"
			if staleAirport {
				when = "Last time: unavailable"
			}
			if times.Scheduled != nil {
				when = timePrefix + " sched: " + times.Scheduled.UTC().Format("02 Jan 15:04Z")
			}
			if times.Estimated != nil {
				when = timePrefix + " est: " + times.Estimated.UTC().Format("15:04Z")
			}
			if times.Actual != nil {
				when = timePrefix + " actual: " + times.Actual.UTC().Format("15:04:05Z")
			}
			d.airportWhen = when
			inferredText := strings.Replace(d.assessment.text, "Arrival: ", "Inferred: ", 1)
			d.inferred = inlineSpan{text: inferredText, tone: d.assessment.tone}
			d.airportInfo = "Swedavia fetched " + age(&f.FetchedAt, m.now)
		} else {
			d.reason = "Swedavia: " + r.Match
		}
	}
	return d
}

func (m model) airportActive() bool {
	s := m.snapshot
	if r := s.AirportReport; r != nil && r.Match == "matched" && !r.Stale {
		return true
	}
	return s.Destination != nil
}

func inlineSpansWidth(spans []inlineSpan) int {
	total := 0
	for _, span := range spans {
		if text := clean(span.text); text != "" {
			total += ansiWidth(text)
		}
	}
	return total
}

func sentenceCase(value string) string {
	value = clean(strings.TrimSpace(value))
	if value == "" {
		return ""
	}
	runes := []rune(strings.ToLower(value))
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
}

func compactInferredStatus(d arrivalDetails) inlineSpan {
	text := clean(strings.TrimSpace(d.inferred.text))
	prefix := ""
	for _, candidate := range []string{"Last inferred: ", "Last report: "} {
		if strings.HasPrefix(text, candidate) {
			prefix, text = candidate, strings.TrimPrefix(text, candidate)
			break
		}
	}
	for _, candidate := range []string{"Inferred: ", "Arrival: "} {
		text = strings.TrimPrefix(text, candidate)
	}
	return inlineSpan{text: prefix + sentenceCase(text), tone: d.inferred.tone}
}

func (m model) compactArrivalPhase(d arrivalDetails) string {
	phase := clean(strings.TrimSpace(d.phase))
	if phase == "" || phase == "Phase: unavailable" {
		return ""
	}
	if strings.HasPrefix(phase, "Phase: ") {
		return sentenceCase(strings.TrimPrefix(phase, "Phase: "))
	}
	if m.state() != "STALE" {
		return ""
	}
	if strings.HasPrefix(phase, "Last phase: ") {
		return "Last phase: " + sentenceCase(strings.TrimPrefix(phase, "Last phase: "))
	}
	return sentenceCase(phase)
}

func compactAirportStatus(d arrivalDetails) inlineSpan {
	text := clean(strings.TrimSpace(d.airportLine.text))
	prefix := "Swedavia: "
	if strings.HasPrefix(text, "Last airport: ") {
		prefix, text = "Last Swedavia: ", strings.TrimPrefix(text, "Last airport: ")
	} else {
		text = strings.TrimPrefix(text, "Airport: ")
	}
	text = strings.TrimSuffix(text, " (Swedavia)")
	return inlineSpan{text: prefix + text, tone: d.airportLine.tone}
}

func (m model) compactAirportArrivalSpans(d arrivalDetails) []inlineSpan {
	spans := []inlineSpan{
		{text: "ARRIVAL", tone: toneMuted},
		{text: " ", tone: toneMuted},
	}
	inferred := compactInferredStatus(d)
	if inferred.text != "" {
		spans = append(spans, inlineSpan{text: inferred.text, tone: inferred.tone, bold: true})
	}
	if phase := m.compactArrivalPhase(d); phase != "" {
		spans = append(spans,
			inlineSpan{text: " · ", tone: toneSubtle},
			inlineSpan{text: phase, tone: toneMuted},
		)
	}
	airport := compactAirportStatus(d)
	spans = append(spans,
		inlineSpan{text: " | ", tone: toneSubtle},
		inlineSpan{text: airport.text, tone: airport.tone, bold: true},
	)
	return spans
}

func (m model) compactArrivalStatusSpans(d arrivalDetails, withPhase bool) []inlineSpan {
	spans := []inlineSpan{}
	inferred := compactInferredStatus(d)
	if inferred.text != "" {
		spans = append(spans, inlineSpan{text: inferred.text, tone: inferred.tone, bold: true})
	}
	if withPhase {
		if phase := m.compactArrivalPhase(d); phase != "" {
			if len(spans) > 0 {
				spans = append(spans, inlineSpan{text: " · ", tone: toneSubtle})
			}
			spans = append(spans, inlineSpan{text: phase, tone: toneMuted})
		}
	}
	airport := compactAirportStatus(d)
	if airport.text != "" {
		if len(spans) > 0 {
			spans = append(spans, inlineSpan{text: " | ", tone: toneSubtle})
		}
		spans = append(spans, inlineSpan{text: airport.text, tone: airport.tone, bold: true})
	}
	return spans
}

func compactArrivalLineFits(spans []inlineSpan, width int) bool {
	if len(spans) == 0 {
		return false
	}
	for _, span := range spans {
		if strings.Contains(clean(span.text), "…") {
			return false
		}
	}
	return inlineSpansWidth(spans) <= width
}

func (m model) compactArrivalFallbackLines(d arrivalDetails, width int) []string {
	p := m.styles
	for _, spans := range [][]inlineSpan{
		m.compactArrivalStatusSpans(d, true),
		m.compactArrivalStatusSpans(d, false),
	} {
		if compactArrivalLineFits(spans, width) {
			return []string{renderInlineSpans(p, width, spans...)}
		}
	}
	lines := []inlineSpan{}
	inferred := compactInferredStatus(d)
	if inferred.text != "" {
		line := []inlineSpan{{text: inferred.text, tone: inferred.tone, bold: true}}
		if phase := m.compactArrivalPhase(d); phase != "" {
			withPhase := append(append([]inlineSpan{}, line...),
				inlineSpan{text: " · ", tone: toneSubtle},
				inlineSpan{text: phase, tone: toneMuted},
			)
			if compactArrivalLineFits(withPhase, width) {
				line = withPhase
			}
		}
		if compactArrivalLineFits(line, width) {
			lines = append(lines, line...)
		}
	}
	airport := compactAirportStatus(d)
	if airport.text != "" {
		line := []inlineSpan{{text: airport.text, tone: airport.tone, bold: true}}
		if compactArrivalLineFits(line, width) {
			if len(lines) > 0 {
				return []string{
					renderInlineSpans(p, width, lines...),
					renderInlineSpans(p, width, line...),
				}
			}
			return []string{renderInlineSpans(p, width, line...)}
		}
	}
	if len(lines) > 0 {
		return []string{renderInlineSpans(p, width, lines...)}
	}
	return nil
}

func (m model) arrivalLines(width int) []string {
	p := m.styles
	d := m.arrivalDetails()
	spans := []inlineSpan{{text: "ARRIVAL", tone: toneMuted}, {text: " ", tone: toneMuted}}
	addPhase := func(spans []inlineSpan, status string) []inlineSpan {
		if d.phase == "" || d.phase == "Phase: unavailable" || strings.Contains(status, d.phase) {
			return spans
		}
		if !strings.HasPrefix(d.phase, "Phase: ") && m.state() != "STALE" {
			return spans
		}
		return append(spans,
			inlineSpan{text: " · ", tone: toneSubtle},
			inlineSpan{text: d.phase, tone: toneMuted},
		)
	}
	if d.airport {
		fullSpans := append([]inlineSpan{}, spans...)
		fullSpans = append(fullSpans, inlineSpan{text: d.airportLine.text, tone: d.airportLine.tone, bold: true})
		fullSpans = addPhase(fullSpans, d.airportLine.text)
		if d.inferred.text != "" {
			fullSpans = append(fullSpans,
				inlineSpan{text: " · ", tone: toneSubtle},
				inlineSpan{text: d.inferred.text, tone: d.inferred.tone},
			)
		}
		var lines []string
		switch compact := m.compactAirportArrivalSpans(d); {
		case inlineSpansWidth(fullSpans) <= width:
			lines = []string{renderInlineSpans(p, width, fullSpans...)}
		case compactArrivalLineFits(compact, width):
			lines = []string{renderInlineSpans(p, width, compact...)}
		default:
			lines = m.compactArrivalFallbackLines(d, width)
		}
		if _, matchedSwedavia := m.matchedSwedaviaAirport(); d.airportWhen != "" && !matchedSwedavia {
			lines = append(lines, renderInlineSpans(p, width, inlineSpan{text: d.airportWhen, tone: toneMuted}))
		}
		return lines
	}
	assessment := d.assessment.text
	assessmentTone := d.assessment.tone
	if m.state() == "LIVE" && strings.HasPrefix(assessment, "Arrival: ") {
		assessment = strings.TrimPrefix(assessment, "Arrival: ")
		switch assessment {
		case "AIRBORNE":
			assessment = "Airborne"
		case "UNKNOWN":
			assessment = "Unknown"
		default:
			assessment = human(strings.ToLower(assessment))
		}
	}
	spans = append(spans, inlineSpan{text: assessment, tone: assessmentTone, bold: true})
	spans = addPhase(spans, assessment)
	if m.state() == "LIVE" && m.airportActive() {
		spans = append(spans,
			inlineSpan{text: " · ", tone: toneSubtle},
			inlineSpan{text: "Airport active", tone: toneMuted},
		)
	}
	lines := []string{renderInlineSpans(p, width, spans...)}
	normalAirborne := m.state() == "LIVE" && m.snapshot.Arrival != nil &&
		m.snapshot.Arrival.Status == "airborne" && !m.snapshot.Arrival.Historical
	if normalAirborne {
		return lines
	}
	if d.evidence != "" && d.surface != "" {
		lines = append(lines, renderInlineSpans(p, width,
			inlineSpan{text: d.evidence, tone: toneMuted},
			inlineSpan{text: " · ", tone: toneSubtle},
			inlineSpan{text: d.surface, tone: toneSubtle},
		))
	}
	return lines
}

func shortAge(at *time.Time, now time.Time) string {
	if at == nil {
		return "unavailable"
	}
	if at.After(now) {
		return "ahead of clock"
	}
	return now.Sub(*at).Round(time.Second).String()
}

func (m model) freshnessLine(width int) string {
	values := m.measuredValues()
	fix, contact := "unavailable", "unavailable"
	if a, _ := m.aircraft(); a != nil {
		fix = shortAge(a.PositionUpdated, m.now)
		contact = shortAge(a.LastContact, m.now)
	}
	return renderKeyValueRow(m.styles, width,
		keyValuePair{Key: "FIX", Value: fix, Tone: toneNeutral},
		keyValuePair{Key: "CONTACT", Value: contact, Tone: toneNeutral},
		keyValuePair{Key: "TRACK", Value: values.track, Tone: toneAccent},
	)
}

func (m model) positionLine(width int) string {
	p := m.styles
	coords := "unavailable"
	retained := false
	a, isRetained := m.aircraft()
	if a != nil {
		retained = isRetained
		if a.Latitude != nil && a.Longitude != nil {
			coords = fmt.Sprintf("%.5f, %.5f", *a.Latitude, *a.Longitude)
		}
	}
	spans := []inlineSpan{
		{text: "POSITION", tone: toneMuted},
		{text: " ", tone: toneMuted},
		{text: coords, tone: toneNeutral},
	}
	if retained {
		spans = append(spans,
			inlineSpan{text: " · ", tone: toneSubtle},
			inlineSpan{text: "NOT CURRENT", tone: toneWarn},
		)
	}
	if a != nil {
		fix := "fix unavailable"
		if a.PositionUpdated != nil {
			fix = "fix " + a.PositionUpdated.UTC().Format("15:04:05Z")
		}
		spans = append(spans,
			inlineSpan{text: " · ", tone: toneSubtle},
			inlineSpan{text: fix, tone: toneSubtle},
		)
		hex := ""
		if m.snapshot.Tracking != nil && m.snapshot.Tracking.LockedHex != "" {
			hex = clean(m.snapshot.Tracking.LockedHex)
		} else if a.Hex != "" {
			hex = clean(a.Hex)
		}
		if hex != "" {
			spans = append(spans,
				inlineSpan{text: " · ", tone: toneSubtle},
				inlineSpan{text: "hex " + hex, tone: toneSubtle},
			)
		}
	}
	return renderInlineSpans(p, width, spans...)
}

func (m model) errorLine(width int) string {
	if m.snapshot.Error == "" {
		return ""
	}
	return renderInlineSpans(m.styles, width,
		inlineSpan{text: "▲ PROVIDER ERROR: ", tone: toneBad, bold: true},
		inlineSpan{text: clean(m.snapshot.Error), tone: toneNeutral},
	)
}

func (m model) navigationLine(width int) string {
	a, _ := m.aircraft()
	if a == nil || a.Navigation == nil {
		return ""
	}
	summary := navigationSummary(a.Navigation)
	if summary == "" {
		summary = "details under ?"
	}
	return renderInlineSpans(m.styles, width,
		inlineSpan{text: "NAV", tone: toneMuted},
		inlineSpan{text: " ", tone: toneMuted},
		inlineSpan{text: summary, tone: toneMuted},
	)
}

func (m model) eventsSection(width, count int) []string {
	count = max(1, count)
	offset := min(m.eventOffset, max(0, len(m.events)-1))
	lines := []string{renderSectionRule(m.styles, "Recent Events", width)}
	if len(m.events) == 0 {
		lines = append(lines, renderInlineSpans(m.styles, width, inlineSpan{text: "Waiting for tracker events…", tone: toneMuted}))
		return lines
	}
	for i := offset; i < min(len(m.events), offset+count); i++ {
		e := m.events[i]
		lines = append(lines, renderInlineSpans(m.styles, width,
			inlineSpan{text: e.at.UTC().Format("15:04:05") + "  ", tone: toneSubtle},
			inlineSpan{text: "• ", tone: toneAccent},
			inlineSpan{text: e.text, tone: toneNeutral},
		))
	}
	return lines
}

func trackFooterAttributions(legacyAttribution, legacySource, sourceName, providerURL string) []string {
	var out []string
	seen := map[string]bool{}
	for _, value := range []string{legacyAttribution, legacySource, sourceName, providerURL} {
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func renderTrackStatusFooter(p palette, width int, attributions []string, status string, hints []keyHint) string {
	for _, attribution := range attributions {
		prefix := status
		if attribution != "" {
			prefix = attribution + " · " + status
		}
		if ansiWidth(prefix) > width {
			continue
		}
		spans := []inlineSpan{{text: prefix, tone: toneSubtle}}
		if len(hints) > 0 {
			remaining := width - ansiWidth(prefix) - 3
			if hintSpans := keyHintSpans(remaining, hints); len(hintSpans) > 0 {
				spans = append(spans, inlineSpan{text: "   ", tone: toneSubtle})
				spans = append(spans, hintSpans...)
			}
		}
		return renderInlineSpans(p, width, spans...)
	}
	if ansiWidth(status) > width {
		status = ansiTruncate(status, width)
	}
	spans := []inlineSpan{{text: status, tone: toneSubtle}}
	if len(hints) > 0 {
		if hintSpans := keyHintSpans(width-ansiWidth(status)-3, hints); len(hintSpans) > 0 {
			spans = append(spans, inlineSpan{text: "   ", tone: toneSubtle})
			spans = append(spans, hintSpans...)
		}
	}
	return renderInlineSpans(p, width, spans...)
}

func (m model) footerLine(width int) string {
	sourceName := clean(m.snapshot.Source)
	providerURL := sourceName
	switch m.snapshot.Source {
	case "ADSB.fi":
		providerURL = "https://adsb.fi"
	case "ADSB.lol":
		providerURL = "https://www.adsb.lol"
	}
	inspectionStatus := ""
	if info := m.snapshot.Inspection; info != nil && info.SwedaviaStatus != "" {
		inspectionStatus = "Swedavia: " + human(info.SwedaviaStatus)
	}
	legacySource := providerURL
	if m.snapshot.AirportReport != nil {
		legacySource = "https://www.swedavia.se · " + providerURL
	} else if inspectionStatus != "" {
		legacySource = inspectionStatus + " + " + providerURL
	}
	if ansiWidth(legacySource) > width-2 {
		legacySource = sourceName
		if m.snapshot.AirportReport != nil {
			legacySource = "Swedavia · " + sourceName
		} else if inspectionStatus != "" {
			legacySource = inspectionStatus + " + " + sourceName
		}
	}
	legacyAttribution := legacySource
	if sourceName != "" && !strings.Contains(legacySource, sourceName) {
		legacyAttribution = sourceName + " · " + legacySource
	}
	fetched := "waiting"
	if m.received {
		fetched = age(&m.snapshot.CheckedAt, m.now)
	}
	renderFooter := func(text string) string {
		return renderInlineSpans(m.styles, width, inlineSpan{text: text, tone: toneSubtle})
	}
	statusAttributions := trackFooterAttributions(legacyAttribution, legacySource, sourceName, providerURL)
	waitingHints := []keyHint{
		{Key: "Esc", Label: "Nearby", Tone: toneMuted, Priority: 80},
		{Key: "q", Label: "Quit", Tone: toneMuted, Priority: 100},
	}
	quitHints := []keyHint{{Key: "q", Label: "Quit", Tone: toneMuted, Priority: 100}}
	requestStatus := func() (string, []keyHint) {
		if info := m.snapshot.Inspection; info != nil && info.RequestState != "" {
			if info.WaitUntil != nil && info.WaitUntil.After(m.now) {
				return fmt.Sprintf("Waiting for provider: %s", info.WaitUntil.Sub(m.now).Round(time.Second)), waitingHints
			}
			started := info.RequestStartedAt
			if info.WaitUntil != nil {
				started = info.WaitUntil
			}
			status := "Fetching aircraft…"
			if started != nil {
				status += " " + max(0, m.now.Sub(*started)).Round(time.Second).String()
			}
			return status, nil
		}
		return "", nil
	}
	if m.snapshot.RetryAt != nil {
		status := "retry " + m.snapshot.RetryAt.UTC().Format("15:04:05Z")
		var hints []keyHint
		if request, requestHints := requestStatus(); request != "" {
			status, hints = request, requestHints
		}
		if m.finished {
			status, hints = "TRACKING STOPPED", quitHints
		}
		return renderTrackStatusFooter(m.styles, width, statusAttributions, status, hints)
	}
	if status, hints := requestStatus(); status != "" {
		if m.finished {
			status, hints = "TRACKING STOPPED", quitHints
		}
		return renderTrackStatusFooter(m.styles, width, statusAttributions, status, hints)
	}
	if m.finished {
		return renderTrackStatusFooter(m.styles, width, statusAttributions, "TRACKING STOPPED", quitHints)
	}

	var attributions []string
	var attributionFallbacks []string
	switch {
	case m.snapshot.AirportReport != nil:
		full := "https://www.swedavia.se"
		if providerURL != "" {
			full += " · " + providerURL
		}
		readable := "Swedavia"
		if sourceName != "" {
			readable += " · " + sourceName
		}
		attributions = []string{full, readable}
		attributionFallbacks = []string{readable, full}
	case inspectionStatus != "":
		full := inspectionStatus
		if providerURL != "" {
			full += " + " + providerURL
		}
		readable := inspectionStatus
		if sourceName != "" {
			readable += " + " + sourceName
		}
		compact := strings.ReplaceAll(readable, " + ", "+")
		attributions = []string{full, readable, compact}
		attributionFallbacks = []string{compact, readable, inspectionStatus, full}
	default:
		attributions = []string{providerURL}
		if legacyAttribution != providerURL {
			attributions = append(attributions, legacyAttribution)
		}
		attributionFallbacks = []string{legacyAttribution, providerURL}
	}
	shortFetched := strings.TrimSuffix(fetched, " ago")
	tails := []string{
		fmt.Sprintf(" · %s UTC · fetched %s · poll %s", m.now.UTC().Format("15:04:05"), fetched, m.interval),
		fmt.Sprintf(" · fetched %s · poll %s", fetched, m.interval),
		fmt.Sprintf(" · fetched %s · poll %s", shortFetched, m.interval),
	}
	for _, attribution := range attributions {
		if attribution == "" {
			continue
		}
		for _, tail := range tails {
			if candidate := attribution + tail; ansiWidth(candidate) <= width {
				return renderFooter(candidate)
			}
		}
	}
	for _, attribution := range attributionFallbacks {
		if attribution != "" && ansiWidth(attribution) <= width {
			return renderFooter(attribution)
		}
	}
	if len(attributions) > 0 {
		return renderFooter(attributions[0])
	}
	return renderFooter(legacyAttribution)
}

func (m model) scrollRangeMeta(offset, total int, available int) []keyHintMeta {
	if total <= available {
		return nil
	}
	return []keyHintMeta{{
		Text:     fmt.Sprintf("[%d–%d/%d]", offset+1, min(total, offset+max(1, available)), total),
		Priority: 90,
	}}
}

func (m model) keysLine(width int, scrolled bool, offset, total int) string {
	hints := make([]keyHint, 0, 7)
	if m.canReturn {
		hints = append(hints, keyHint{Key: "Esc", Label: "Nearby", Tone: toneMuted, Priority: 95})
	}
	if m.recorder != nil {
		label := "Record"
		if m.recording.Active {
			label = "Stop Recording"
		}
		hints = append(hints, keyHint{Key: "r", Label: label, Tone: toneMuted, Priority: 70})
	}
	if m.webEnabled() {
		hints = append(hints, keyHint{Key: "w", Label: "Web", Tone: toneMuted, Priority: 60})
	}
	hints = append(hints,
		keyHint{Key: "m", Label: "Map", Tone: toneMuted, Priority: 45},
		keyHint{Key: "T", Label: "Theme", Tone: toneMuted, Priority: 50},
		keyHint{Key: "?", Label: "Help", Tone: toneMuted, Priority: 100},
		keyHint{Key: "q", Label: "Quit", Tone: toneMuted, Priority: 100},
	)
	var metadata []keyHintMeta
	if scrolled {
		metadata = m.scrollRangeMeta(offset, total, m.viewAvailableBody())
	}
	return renderKeyHints(m.styles, width, hints, metadata...)
}

func (m model) helpKeysLine(width int, scrolled bool, offset, total int) string {
	hints := []keyHint{
		{Key: "?", Label: "Close Help", Tone: toneMuted, Priority: 100},
		{Key: "q", Label: "Quit", Tone: toneMuted, Priority: 100},
	}
	var metadata []keyHintMeta
	if scrolled {
		metadata = m.scrollRangeMeta(offset, total, m.viewAvailableBody())
	}
	return renderKeyHints(m.styles, width, hints, metadata...)
}

func (m model) viewAvailableBody() int {
	viewport := viewportWidth(m.width)
	header := m.headerLines(viewport)
	footerRows := 2
	if m.themeState.picker.open {
		footerRows = 1 + len(pickerKeyLines(viewport, m.styles))
	}
	return bodyHeightFor(m.height, len(header), footerRows)
}

type trackBodyLayout struct {
	lines       []string
	metricStart int
	metricRows  int
}

func (m model) trackBodyLines(width, available int) []string {
	return m.trackBodyLayout(width, available).lines
}

func (m model) trackBodyLayout(width, available int) trackBodyLayout {
	spaced := m.height >= 22
	metrics := m.metricSection(width)
	meta := []string{m.freshnessLine(width), m.positionLine(width)}
	if nav := m.navigationLine(width); nav != "" {
		meta = append(meta, nav)
	}
	arrival := m.arrivalLines(width)

	gapBeforeMetrics := spaced
	gapMetrics := spaced
	gapArrival := spaced && m.height >= 28
	gapEvents := spaced
	gapCount := func() int {
		count := 0
		for _, gap := range []bool{gapBeforeMetrics, gapMetrics, gapArrival, gapEvents} {
			if gap {
				count++
			}
		}
		return count
	}
	fixed := len(metrics) + len(meta) + len(arrival) + gapCount() + 1
	for fixed+1 > available {
		changed := false
		switch {
		case gapEvents:
			gapEvents, changed = false, true
		case gapArrival:
			gapArrival, changed = false, true
		case gapBeforeMetrics || gapMetrics:
			gapBeforeMetrics, gapMetrics, changed = false, false, true
		}
		if !changed {
			break
		}
		fixed = len(metrics) + len(meta) + len(arrival) + gapCount() + 1
	}
	remaining := available - fixed
	eventCount := min(6, max(1, remaining))

	lines := make([]string, 0, available+5)
	if gapBeforeMetrics {
		lines = append(lines, "")
	}
	metricStart := len(lines)
	lines = append(lines, metrics...)
	if gapMetrics {
		lines = append(lines, "")
	}
	lines = append(lines, meta...)
	if gapArrival {
		lines = append(lines, "")
	}
	lines = append(lines, arrival...)
	if gapEvents {
		lines = append(lines, "")
	}
	lines = append(lines, m.eventsSection(width, eventCount)...)
	return trackBodyLayout{lines: lines, metricStart: metricStart, metricRows: len(metrics)}
}
