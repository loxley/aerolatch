package dashboard

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"

	"aerolatch/internal/flight"
	"aerolatch/internal/schedule"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

type palette struct{ border, title, accent, good, warn, bad, dim lipgloss.Style }

func newPalette() palette {
	isDark := darkBackground(os.Getenv("COLORFGBG"))
	lightDark := lipgloss.LightDark(isDark)
	style := func(light, dark string) lipgloss.Style {
		return lipgloss.NewStyle().Foreground(lightDark(lipgloss.Color(light), lipgloss.Color(dark)))
	}
	return palette{
		border: style("#168052", "#277C5C"), title: style("#007A80", "#63E6DF").Bold(true),
		accent: style("#007A80", "#63E6DF"), good: style("#087A36", "#80ED99").Bold(true),
		warn: style("#996000", "#F5C76B"), bad: style("#B52540", "#FF728A").Bold(true),
		dim: style("#59656D", "#94A7AD"),
	}
}

func altScreenView(content string) tea.View {
	view := tea.NewView(content)
	view.AltScreen = true
	return view
}

func darkBackground(hint string) bool {
	parts := strings.Split(hint, ";")
	bg, err := strconv.Atoi(parts[len(parts)-1])
	if err != nil {
		return true // Deterministic dark theme when no usable environment hint exists.
	}
	switch bg {
	case 7, 10, 11, 14, 15:
		return false
	default:
		return true
	}
}

func clean(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, ansi.Strip(value))
}

func fit(value string, width int) string {
	value = ansi.Truncate(value, max(0, width), "…")
	return value + strings.Repeat(" ", max(0, width-ansi.StringWidth(value)))
}

func (m model) panel(title string, lines []string, width int) string {
	label := ansi.Truncate(clean(title), width-6, "…")
	top := m.styles.border.Render("╭─ ") + m.styles.title.Render(label) + m.styles.border.Render(" "+strings.Repeat("─", max(0, width-5-ansi.StringWidth(label)))+"╮")
	rows := []string{top}
	for _, line := range lines {
		rows = append(rows, m.styles.border.Render("│")+" "+fit(line, width-4)+" "+m.styles.border.Render("│"))
	}
	return strings.Join(append(rows, m.styles.border.Render("╰"+strings.Repeat("─", width-2)+"╯")), "\n")
}

func (m model) badge() string {
	state := m.state()
	style := m.styles.warn
	if state == "LIVE" || state == "LANDED / AIRPORT" {
		style = m.styles.good
	}
	if state == "ERROR" || state == "STOPPED" || state == "CANCELLED" {
		style = m.styles.bad
	}
	dot := "●"
	if state == "LIVE" && !m.liveDotOn {
		dot = " "
	}
	return style.Render(dot + " " + state)
}

func (m model) header(width int) string {
	s := m.snapshot
	identity := clean(s.Query)
	if s.Callsign != "" && s.Callsign != s.Query {
		identity += " → " + clean(s.Callsign)
	} else if s.Callsign == "" && s.Inspection != nil && s.Inspection.LastKnownCallsign != "" {
		identity += " → " + clean(s.Inspection.LastKnownCallsign) + " (last known)"
	}
	badge := m.badge()
	left := m.styles.title.Render(identity) + " · " + clean(s.Source)
	if s.Tracking != nil && s.Tracking.LockedHex != "" {
		left += " · hex " + s.Tracking.LockedHex
	}
	left = fit(left, max(0, width-5-ansi.StringWidth(badge))) + " " + badge
	airline := "Waiting for the first observation…"
	if m.received {
		airline = "Airline unavailable"
	}
	if s.Route != nil && s.Route.Airline != "" {
		airline = clean(s.Route.Airline)
	}
	if r := s.AirportReport; r != nil && r.Match == "matched" && !r.Stale && r.Flight != nil && r.Flight.Airline != "" {
		airline = clean(r.Flight.Airline)
	}
	if a, _ := m.aircraft(); a != nil {
		airline += " · " + clean(aircraftID(*a))
	}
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
	if s.Route != nil {
		label := "Reference: "
		if s.Inspection != nil && (s.Callsign == "" || m.state() != "LIVE" || s.Inspection.RouteStatus != "available") {
			label = "Last-known reference: "
		}
		if s.RouteSource == "Swedavia" {
			label = "Dated route: "
		}
		route = label + airport(s.Route.Origin) + " → " + airport(s.Route.Destination)
	}
	if r := s.AirportReport; r != nil && r.Match == "matched" && !r.Stale && r.Flight != nil {
		route = "Airport route: " + airport(r.Flight.Origin) + " → " + airport(r.Flight.Destination)
		if s.Route != nil && (s.Route.Origin.IATA != r.Flight.Origin.IATA || s.Route.Destination.IATA != r.Flight.Destination.IATA) {
			route += " | ref " + airport(s.Route.Origin) + " → " + airport(s.Route.Destination)
		}
	}
	if s.Destination != nil {
		label := "adsbdb reference"
		if s.Destination.Source == "user_override" {
			label = "override"
		}
		if s.Destination.Source == "swedavia" {
			label = "Swedavia"
		}
		route += " | Using " + airport(s.Destination.Airport) + " (" + label + ")"
		if s.Route == nil {
			route = "Destination: " + airport(s.Destination.Airport) + " (" + label + ")"
		}
	}
	lines := []string{left, airline, clean(route)}
	if m.recording.Active {
		lines = append(lines, m.styles.good.Render("REC "+clean(m.recording.Filename)))
	}
	return m.panel("AEROLATCH / RADAR VIEW", lines, width)
}

func (m model) telemetry(width int) string {
	title := "FLIGHT DATA"
	a, retained := m.aircraft()
	altitude, speed, track, rate, aircraft := "unavailable", "unavailable", "unavailable", "unavailable", "Awaiting aircraft"
	if a != nil {
		var c flight.CalculatedKinematics
		if a.Calculated != nil {
			c = *a.Calculated
		}
		altitude, speed, track, rate = measurement(a.AltitudeFeet, "ft"), fallbackMeasurement(a.GroundSpeed, c.GroundSpeed, "kt"), fallbackMeasurement(a.Track, c.GroundTrack, "°"), fallbackMeasurement(a.VerticalRate, c.VerticalRate, "ft/min")
		aircraft = clean(a.Registration + " · " + a.Type)
		if a.Callsign != "" {
			aircraft += " · " + clean(a.Callsign)
		} else {
			aircraft += " · no callsign"
		}
		if a.OnGround != nil && *a.OnGround {
			altitude = "on ground (surface report)"
		}
	}
	if retained {
		title = "LAST OBSERVATION / NOT CURRENT"
	} else if m.state() == "STALE" {
		title = "FLIGHT DATA / STALE"
	}
	if len(m.snapshot.Aircraft) > 1 {
		aircraft = fmt.Sprintf("%d matches; no unique aircraft", len(m.snapshot.Aircraft))
	}
	columns := min(20, max(1, width-9))
	speedLabel := "SPD "
	if calculatedSpeedSeries(m.points, columns) {
		speedLabel = "SPD~"
	}
	lines := []string{
		aircraft,
		"Altitude: " + m.styles.accent.Render(altitude),
		"Speed: " + speed + " · Track: " + track,
		"Vertical: " + rate,
	}
	if a != nil && a.Navigation != nil {
		summary := navigationSummary(a.Navigation)
		if summary == "" {
			summary = "details under ?"
		}
		lines = append(lines, strings.Split(ansi.Wrap("Nav: "+summary, width-4, "·"), "\n")...)
	}
	lines = append(lines,
		m.styles.dim.Render("Distinct fixes · gap / ~ calc"),
		"ALT "+m.styles.good.Render(sparkline(m.points, columns, true)),
		speedLabel+m.styles.accent.Render(sparkline(m.points, columns, false)),
	)
	return m.panel(title, lines, width)
}

func navigationSummary(n *flight.NavigationIntegrity) string {
	var parts []string
	if n.NIC != nil {
		parts = append(parts, fmt.Sprintf("NIC %d", *n.NIC))
	}
	if n.RadiusM != nil {
		radius := fmt.Sprintf("Rc %d m", *n.RadiusM)
		if *n.RadiusM == 0 {
			radius = "Rc 0 (unknown)"
		}
		parts = append(parts, radius)
	}
	if n.NACp != nil {
		parts = append(parts, fmt.Sprintf("NACp %d", *n.NACp))
	}
	return strings.Join(parts, " · ")
}

func (m model) navigationDetails(n *flight.NavigationIntegrity, retained bool) []string {
	title := "FEED NAVIGATION"
	switch state := m.state(); {
	case retained:
		title += " / LAST OBSERVATION"
	case state == "STALE":
		title += " / STALE FIX"
	case state == "VISIBLE / NO FIX":
		title += " / NO TIMED FIX"
	case state == "CLOCK SKEW":
		title += " / FIX AHEAD OF CLOCK"
	case m.finished:
		title += " / TRACKING STOPPED"
	}
	lines := []string{title}
	if summary := navigationSummary(n); summary != "" {
		lines = append(lines, summary)
	}
	if n.SIL != nil {
		lines = append(lines, fmt.Sprintf("SIL: %d", *n.SIL))
	}
	if n.SILType != "" {
		lines = append(lines, "SIL basis: "+clean(n.SILType))
	}
	if n.ADSBVersion != nil {
		lines = append(lines, fmt.Sprintf("ADS-B version: %d", *n.ADSBVersion))
	}
	if n.ReportType != "" {
		lines = append(lines, "Report type: "+clean(n.ReportType))
	}
	if len(n.MLATFields) > 0 {
		lines = append(lines, "MLAT fields: "+clean(strings.Join(n.MLATFields, ", ")))
	}
	if len(n.TISBFields) > 0 {
		lines = append(lines, "TIS-B fields: "+clean(strings.Join(n.TISBFields, ", ")))
	}
	return append(lines,
		"NIC: integrity category (0 = unknown); Rc: containment radius, not measured error.",
		"NACp: position accuracy category; SIL: Source Integrity Level.",
		"Feed metadata has no separate field timestamps.",
		"ADS-B integrity does not establish MLAT or other non-ADS-B position quality.")
}

func (m model) arrivalPanel(width int) string {
	s := m.snapshot
	phase, distance, eta := "Phase: unavailable", "Distance: unavailable", "Touchdown: unavailable"
	if m.lastPhase != "" {
		phase = "Last phase: " + human(m.lastPhase)
	}
	if e := s.LandingEstimate; e != nil {
		if e.Phase != "" && m.state() == "LIVE" {
			phase = "Phase: " + human(e.Phase)
		}
		if e.DistanceNM != nil {
			prefix := "Last distance"
			if m.state() == "LIVE" {
				prefix = "Distance"
			}
			distance = fmt.Sprintf("%s: %.1f nm (straight line)", prefix, *e.DistanceNM)
		}
		if e.Status == "estimated" && e.TouchdownAt != nil && m.state() == "LIVE" {
			if e.TouchdownAt.After(m.now) {
				eta = "Touchdown: ~" + e.TouchdownAt.UTC().Format("15:04 UTC") + " (rough)"
			} else {
				eta = "Touchdown: awaiting fresh fix"
			}
		}
	}
	assessment, evidence, surface, reason := "Arrival: unknown", "Gathering observations", "Surface: unavailable", "Waiting for tracking data"
	if m.received && s.Status != "visible" {
		evidence = "No fresh observation"
	}
	if a := s.Arrival; a != nil {
		if a.DistanceNM != nil && (s.LandingEstimate == nil || s.LandingEstimate.DistanceNM == nil) {
			distance = fmt.Sprintf("Last distance: %.1f nm", *a.DistanceNM)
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
		style := m.styles.dim
		if a.Status == "possible_landing" {
			style = m.styles.warn
		}
		if a.Status == "likely_landed" {
			style = m.styles.good
		}
		assessment = style.Render(prefix + strings.ToUpper(human(a.Status)))
		reason = clean(a.Reason)
		if a.Approach != nil {
			evidence = fmt.Sprintf("Approach: %d fixes / %s", a.Approach.ObservationCount, a.Approach.LastPositionAt.Sub(a.Approach.StartedAt))
			surface = fmt.Sprintf("Empty replies: %d · surface unknown", a.EmptyResponses)
		}
		if a.FirstSurfaceAt != nil {
			surface = "First surface: " + a.FirstSurfaceAt.UTC().Format("15:04:05Z")
		}
		if a.CorroboratedAt != nil {
			evidence = "Corroborated: " + a.CorroboratedAt.UTC().Format("15:04:05Z")
		}
		if a.SurfaceReports > 0 && a.FirstSurfaceAt != nil && a.LastSurfaceAt != nil {
			prefix := "Surface"
			if a.Historical {
				prefix = "Retained surface"
			}
			evidence = fmt.Sprintf("%s: %d fixes / %s", prefix, a.SurfaceReports, a.LastSurfaceAt.Sub(*a.FirstSurfaceAt).Round(time.Millisecond))
			surface = "Last surface: " + a.LastSurfaceAt.UTC().Format("15:04:05Z")
		}
		if a.Status == "airborne" {
			evidence = "Airborne report; no arrival inferred"
			surface = "Surface: not observed (airborne)"
		}
	}
	if s.Tracking != nil && s.Tracking.FlightState == "subsequent_departure" {
		phase, eta, assessment = "New leg / previous route inactive", "Touchdown: new session required", m.styles.warn.Render("SUBSEQUENT DEPARTURE")
		reason = "Continue aircraft tracking; restart for next-leg estimates"
	}
	if r := s.AirportReport; r != nil {
		if f := r.Flight; f != nil && (r.Match == "matched" || r.Stale) {
			prefix := "Airport: "
			if r.Stale {
				prefix = "Last airport: "
			}
			status := m.styles.accent.Render(prefix + schedule.StatusName(f.StatusCode) + " (Swedavia)")
			if f.StatusCode == "LAN" {
				status = m.styles.good.Render(prefix + "LANDED (Swedavia)")
			}
			if f.StatusCode == "CAN" {
				status = m.styles.bad.Render(prefix + "CANCELLED (Swedavia)")
			}
			times, label := f.Arrival, "Arrival"
			if r.Direction == "departures" && f.Arrival.Scheduled == nil {
				times, label = f.Departure, "Departure"
			}
			when := "Time: unavailable"
			if times.Scheduled != nil {
				when = label + " sched: " + times.Scheduled.UTC().Format("02 Jan 15:04Z")
			}
			if times.Estimated != nil {
				when = label + " est: " + times.Estimated.UTC().Format("15:04Z")
			}
			if times.Actual != nil {
				when = label + " actual: " + times.Actual.UTC().Format("15:04:05Z")
			}
			inferred := strings.Replace(assessment, "Arrival: ", "Inferred: ", 1)
			rows := []string{status, when, phase + " · " + distance, eta, inferred, evidence, surface, m.styles.dim.Render("Swedavia fetched " + age(&f.FetchedAt, m.now))}
			return m.panel("ARRIVAL / AIRPORT + INFERRED", rows, width)
		}
		reason = "Swedavia: " + r.Match
	}
	return m.panel("ARRIVAL / INFERRED", []string{phase, distance, m.styles.accent.Render(eta), assessment, evidence, surface, m.styles.dim.Render(reason)}, width)
}

func (m model) position(width int) string {
	position, freshness := "Position unavailable", "Observation timestamps unavailable"
	if a, retained := m.aircraft(); a != nil {
		if a.Latitude != nil && a.Longitude != nil {
			position = fmt.Sprintf("%.5f, %.5f", *a.Latitude, *a.Longitude)
		}
		if retained {
			position += " · retained, not current"
		}
		fix := "unavailable"
		if a.PositionUpdated != nil {
			fix = a.PositionUpdated.UTC().Format("15:04:05Z") + " (" + age(a.PositionUpdated, m.now) + ")"
		}
		freshness = "Fix: " + fix + " · Contact: " + age(a.LastContact, m.now)
	}
	return m.panel("POSITION / ACTUAL OBSERVATION AGE", []string{position, m.styles.dim.Render(freshness)}, width)
}

func (m model) eventPanel(width, count int) string {
	lines := make([]string, 0, count)
	offset := min(m.eventOffset, max(0, len(m.events)-1))
	for i := offset; i < min(len(m.events), offset+count); i++ {
		e := m.events[i]
		lines = append(lines, m.styles.dim.Render(e.at.UTC().Format("15:04:05"))+"  "+e.text)
	}
	if len(lines) == 0 {
		lines = append(lines, "Waiting for tracker events…")
	}
	return m.panel(fmt.Sprintf("EVENTS / %d–%d OF %d", min(offset+1, len(m.events)), min(len(m.events), offset+len(lines)), len(m.events)), lines, width)
}

func (m model) help(width int) string {
	lines := []string{"q / Ctrl+C  Quit and cancel tracking"}
	if m.recorder != nil {
		recordingHelp := "r            Start/stop recording"
		if m.recording.Active {
			recordingHelp = "r            Stop recording and close " + clean(m.recording.Filename)
		} else if m.recording.Filename != "" {
			recordingHelp = "r            Start/stop recording (" + clean(m.recording.Filename) + ")"
		}
		lines = append(lines, recordingHelp,
			"Recording writes displayed snapshots only; no API request is made.",
			"Mid-session start seeds the current displayed snapshot; initial placeholders are not recorded.")
	}
	if m.webEnabled() {
		lines = append(lines, "w            Open live browser view (loopback capability URL)",
			"Sharing the URL or token grants live access while this session runs; leave or quit to end it.",
			"No external requests are made until optional OpenFreeMap basemap opt-in.")
	}
	lines = append(lines, "↑ / k        Older events", "↓ / j        Newer events", "PgUp/PgDn    Scroll panels in short/narrow terminals", "Home / g     Return to the top and newest events", "? / Esc      Toggle / close this help", "", "Colors: green = live/surface evidence; amber = stale or possible landing.", "Possible landing: airborne-to-surface transition, or approach + coverage loss.", "Likely landed: distinct fresh surface reports with a 3-second debounce.", "Charts show distinct fixes, not evenly spaced time samples; · marks gaps.", "Screen updates do not make API requests. Trend/event history is session-only.", "", "CURRENT DETAILS")
	if m.canReturn {
		lines = append([]string{"Esc          Return to nearby list (close help first)", "Aircraft selected by hex. Callsign routes are reference data, not dated legs."}, lines...)
	}
	if info := m.snapshot.Inspection; info != nil {
		lines = append(lines, "INSPECTION / IDENTITY AND REQUESTS", "Last-known callsign: "+clean(info.LastKnownCallsign),
			"Callsign observed: "+age(info.CallsignObservedAt, m.now), "Reference lookup: "+info.RouteStatus+" / "+clean(info.RouteCallsign))
		if info.RouteError != "" {
			lines = append(lines, "Reference lookup: "+clean(info.RouteError))
		}
		lines = append(lines, "Distance/ETA/arrival use the selected reference destination, as in normal tracking.")
		if info.SwedaviaStatus != "" {
			lines = append(lines, "Swedavia: "+human(info.SwedaviaStatus))
		}
	}
	if a := m.snapshot.Arrival; a != nil {
		lines = append(lines, "Arrival: "+clean(a.Reason))
		if a.Approach != nil {
			lines = append(lines, "Last approach position: "+a.Approach.LastPositionAt.UTC().Format(time.RFC3339)+" (historical)")
		}
		if a.LastSurfaceAt != nil {
			lines = append(lines, fmt.Sprintf("Surface reports: %d; last surface observation: %s", a.SurfaceReports, a.LastSurfaceAt.UTC().Format(time.RFC3339)))
		}
	}
	if e := m.snapshot.LandingEstimate; e != nil {
		lines = append(lines, "ETA: "+clean(e.Reason))
		if len(e.CalculatedInputs) > 0 {
			lines = append(lines, "Calculated ETA inputs: "+strings.Join(e.CalculatedInputs, ", "))
		}
	}
	if a, retained := m.aircraft(); a != nil {
		if a.Navigation != nil {
			lines = append(lines, m.navigationDetails(a.Navigation, retained)...)
		}
		lines = append(lines, "MEASUREMENT SOURCES (~ = calculated; SPD~ includes calculated speed points)")
		var c flight.CalculatedKinematics
		if a.Calculated != nil {
			c = *a.Calculated
		}
		for _, item := range []struct {
			name, key, unit string
			reported        *float64
			value           *flight.CalculatedMeasurement
		}{
			{"Ground speed", "ground_speed", "kt", a.GroundSpeed, c.GroundSpeed},
			{"Ground track", "ground_track", "deg", a.Track, c.GroundTrack},
			{"Vertical rate", "vertical_rate", "ft/min", a.VerticalRate, c.VerticalRate},
		} {
			if item.reported != nil {
				lines = append(lines, item.name+": reported by live feed")
				continue
			}
			if item.value != nil {
				v := item.value
				lines = append(lines, fmt.Sprintf("%s: ~%.0f %s; %d samples over %s", item.name, v.Value, item.unit, v.Samples, v.WindowEnd.Sub(v.WindowStart)),
					"Window: "+v.WindowStart.UTC().Format(time.RFC3339)+" to "+v.WindowEnd.UTC().Format(time.RFC3339)+" (end "+age(&v.WindowEnd, m.now)+")",
					"Method: "+clean(v.Method))
			} else {
				reason := c.Unavailable[item.key]
				if reason == "" {
					reason = "not enough suitable observations"
				}
				lines = append(lines, item.name+": unavailable — "+reason)
			}
		}
	}
	if m.snapshot.Error != "" {
		lines = append(lines, "Error: "+clean(m.snapshot.Error))
	}
	if t := m.snapshot.Tracking; t != nil {
		lines = append(lines, "Lookup: "+string(t.Lookup.Kind)+" "+t.Lookup.Value, "Locked hex: "+t.LockedHex, "Flight context: "+clean(t.Reason))
	}
	if r := m.snapshot.AirportReport; r != nil {
		attribution := "AIRPORT REPORT — https://www.swedavia.se"
		if ansi.StringWidth(attribution) > width-4 {
			lines = append(lines, "AIRPORT REPORT", "https://www.swedavia.se")
		} else {
			lines = append(lines, attribution)
		}
		lines = append(lines, "Matching: "+r.Match+" / "+r.Airport+" "+r.Direction+" "+r.Date)
		lines = append(lines, "Next airport refresh: "+r.NextCheckAt.UTC().Format(time.RFC3339))
		if r.Error != "" {
			lines = append(lines, "Airport lookup: "+clean(r.Error))
		}
		if f := r.Flight; f != nil {
			lines = append(lines, fmt.Sprintf("Flight %s · %s → %s · %s · callsign %s · registration %s", f.FlightID, f.Origin.IATA, f.Destination.IATA, f.StatusCode, f.Callsign, f.Registration))
			for _, item := range []struct {
				name  string
				times flight.FlightTimes
			}{{"Departure", f.Departure}, {"Arrival", f.Arrival}} {
				for _, v := range []struct {
					name string
					at   *time.Time
				}{{"scheduled", item.times.Scheduled}, {"estimated", item.times.Estimated}, {"reported actual", item.times.Actual}} {
					if v.at != nil {
						lines = append(lines, item.name+" "+v.name+": "+v.at.UTC().Format(time.RFC3339))
					}
				}
			}
			lines = append(lines, "Airport record fetched: "+f.FetchedAt.UTC().Format(time.RFC3339)+" (reported status, not aircraft telemetry)")
			lines = append(lines, "Terminal: "+clean(f.Terminal)+" · Gate: "+clean(f.Gate))
		}
	}
	lines = append(lines, "Trend span: "+trendRange(m.points))
	var wrapped []string
	for _, line := range lines {
		wrapped = append(wrapped, strings.Split(ansi.Hardwrap(line, width-4, true), "\n")...)
	}
	return m.panel("HELP / EVIDENCE DETAILS", wrapped, width)
}

func (m model) View() tea.View {
	if m.width < 38 || m.height < 12 {
		return altScreenView(bounded("AEROLATCH\nResize terminal to at least 38×12.\nq / Ctrl+C to quit", m.width, m.height))
	}
	width := min(m.width-2, 140)
	header := m.header(width)
	available := max(1, m.height-lipgloss.Height(header)-2)
	var body string
	if m.showHelp {
		body = m.help(width)
	} else {
		if width >= 76 {
			left := (width - 1) / 2
			body = lipgloss.JoinHorizontal(lipgloss.Top, m.telemetry(left), " ", m.arrivalPanel(width-left-1))
		} else {
			body = m.telemetry(width) + "\n" + m.arrivalPanel(width)
		}
		body += "\n" + m.position(width)
		if m.snapshot.Error != "" {
			lines := strings.Split(ansi.Hardwrap(clean(m.snapshot.Error), width-4, true), "\n")
			body = m.panel("PROVIDER ERROR", lines[:min(2, len(lines))], width) + "\n" + body
		}
		count := max(1, min(6, available-lipgloss.Height(body)-2))
		body += "\n" + m.eventPanel(width, count)
	}
	lines := strings.Split(body, "\n")
	offset := min(m.bodyOffset, max(0, len(lines)-available))
	visible := append([]string(nil), lines[offset:min(len(lines), offset+available)]...)
	for len(visible) < available {
		visible = append(visible, "")
	}
	sourceName := clean(m.snapshot.Source)
	source := sourceName
	switch m.snapshot.Source {
	case "ADSB.fi":
		source = "https://adsb.fi"
	case "ADSB.lol":
		source = "https://www.adsb.lol"
	}
	if m.snapshot.AirportReport != nil {
		source = "https://www.swedavia.se · " + source
	} else if info := m.snapshot.Inspection; info != nil && info.SwedaviaStatus != "" {
		source = "Swedavia: " + human(info.SwedaviaStatus) + " + " + source
	}
	// Reserve room for the footer separator and ellipsis so URLs stay complete.
	if ansi.StringWidth(source) > width-2 {
		source = sourceName
		if m.snapshot.AirportReport != nil {
			source = "Swedavia · " + source
		} else if info := m.snapshot.Inspection; info != nil && info.SwedaviaStatus != "" {
			source = "Swedavia: " + human(info.SwedaviaStatus) + " + " + source
		}
	}
	fetched := "waiting"
	if m.received {
		fetched = age(&m.snapshot.CheckedAt, m.now)
	}
	footer := fmt.Sprintf("%s | %s UTC | fetched %s | poll %s", source, m.now.UTC().Format("15:04:05"), fetched, m.interval)
	if m.snapshot.RetryAt != nil {
		footer = source + " | retry " + m.snapshot.RetryAt.UTC().Format("15:04:05Z")
	}
	if info := m.snapshot.Inspection; info != nil && info.RequestState != "" {
		if info.WaitUntil != nil && info.WaitUntil.After(m.now) {
			footer = fmt.Sprintf("%s | Waiting for provider: %s | Esc nearby · q quit", source, info.WaitUntil.Sub(m.now).Round(time.Second))
		} else {
			started := info.RequestStartedAt
			if info.WaitUntil != nil {
				started = info.WaitUntil
			}
			footer = source + " | Fetching aircraft…"
			if started != nil {
				footer += " " + max(0, m.now.Sub(*started)).Round(time.Second).String()
			}
		}
	}
	if m.finished {
		footer = source + " | TRACKING STOPPED · q to exit"
	}
	keys := "q quit"
	if m.recorder != nil {
		if m.recording.Active {
			keys += " · r stop rec"
		} else {
			keys += " · r record"
		}
	}
	if m.webEnabled() {
		keys += " · w web"
	}
	keys += " · ↑↓ events · PgUp/PgDn panels · ? help"
	if m.canReturn {
		keys = "Esc nearby · " + keys
	}
	if len(lines) > available {
		keys += fmt.Sprintf(" [%d–%d/%d]", offset+1, min(len(lines), offset+available), len(lines))
	}
	result := header + "\n" + strings.Join(visible, "\n") + "\n" + m.styles.dim.Render(fit(footer, width)) + "\n" + m.styles.dim.Render(fit(keys, width))
	rows := strings.Split(result, "\n")
	for i := range rows {
		rows[i] = " " + fit(rows[i], width)
	}
	return altScreenView(strings.Join(rows, "\n"))
}

func age(at *time.Time, now time.Time) string {
	if at == nil {
		return "unavailable"
	}
	if at.After(now) {
		return "ahead of clock"
	}
	return now.Sub(*at).Round(time.Second).String() + " ago"
}

func airport(a flight.Airport) string {
	if a.IATA != "" {
		return clean(a.IATA)
	}
	if a.ICAO != "" {
		return clean(a.ICAO)
	}
	if a.Name != "" {
		return clean(a.Name)
	}
	return "?"
}

func bounded(text string, width, height int) string {
	lines := strings.Split(text, "\n")
	lines = lines[:min(len(lines), max(0, height))]
	for i := range lines {
		lines[i] = ansi.Truncate(lines[i], max(0, width), "")
	}
	return strings.Join(lines, "\n")
}
