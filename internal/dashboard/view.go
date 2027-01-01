package dashboard

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"aerolatch/internal/flight"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func altScreenView(content string) tea.View {
	view := tea.NewView(content)
	view.AltScreen = true
	return view
}

func clean(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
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

func (m model) help(width int) string {
	lines := []string{}
	if m.mapMode {
		lines = append(lines,
			formatKeyHint("m", "Switch to Track view"),
			formatKeyHint("←↑↓→ / h j k l", "Pan map"),
			formatKeyHint("+ / =", "Zoom in"),
			formatKeyHint("- / _", "Zoom out"),
			formatKeyHint("0", "Reset map camera"),
			formatKeyHint("f", "Follow aircraft (keep zoom; pauses if current position unavailable or STALE; pan or 0 exits)"),
		)
	} else {
		lines = append(lines, formatKeyHint("m", "Switch to Map view"))
	}
	lines = append(lines,
		formatKeyHint("q / Ctrl+C", "Quit and cancel tracking"),
		formatKeyHint("T", "Choose, preview, and save TUI theme"),
		formatKeyHint("a", "Toggle airport names"),
	)
	if m.mapMode {
		lines = append(lines, "TRACK MAP")
		lines = append(lines, m.trackMapHelpLines(max(1, width-4))...)
	}
	if m.recorder != nil {
		recordingHelp := formatKeyHint("r", "Start/stop recording")
		if m.recording.Active {
			recordingHelp = formatKeyHint("r", "Stop recording and close "+clean(m.recording.Filename))
		} else if m.recording.Filename != "" {
			recordingHelp = formatKeyHint("r", "Start/stop recording ("+clean(m.recording.Filename)+")")
		}
		lines = append(lines, recordingHelp,
			"Recording writes displayed snapshots only; no API request is made.",
			"Mid-session start seeds the current displayed snapshot; initial placeholders are not recorded.")
	}
	if m.webEnabled() {
		lines = append(lines, formatKeyHint("w", "Open live browser view (loopback capability URL)"),
			"Sharing the URL or token grants live access while this session runs; leave or quit to end it.",
			"No external requests are made until optional OpenFreeMap basemap opt-in.")
	}
	lines = append(lines, formatKeyHint("↑ / k", "Older events"), formatKeyHint("↓ / j", "Newer events"), formatKeyHint("PgUp/PgDn", "Scroll panels in short/narrow terminals"), formatKeyHint("Home / g", "Return to the top and newest events"), formatKeyHint("? / Esc", "Toggle / close this help"), "", "Colors: green = live/surface evidence; amber = stale or possible landing.", "Possible landing: airborne-to-surface transition, or approach + coverage loss.", "Likely landed: distinct fresh surface reports with a 3-second debounce.", "Charts show distinct fixes, not evenly spaced time samples; · marks gaps.", "Screen updates do not make API requests. Trend/event history is session-only.", "", "CURRENT DETAILS", "Route: "+m.routeSummary())
	if photoLines := m.photoHelpLines(); len(photoLines) > 0 {
		lines = append(lines, photoLines...)
	}
	for _, line := range m.airportHelpLines() {
		lines = append(lines, wrapAirportHelpLine(line, width-4)...)
	}
	lines = append(lines,
		"Route progress: approximate reduction in straight-line distance from the route origin to the destination using the latest valid position; routes at least 1 NM apart are eligible and shorter routes are omitted.",
		"Not actual flight-path completion, not time-based, capped at ~99%, and not landing confirmation.")
	if a, retained := m.aircraft(); a != nil {
		aircraft := clean(a.Registration)
		if a.Type != "" {
			if aircraft != "" {
				aircraft += " · "
			}
			aircraft += clean(a.Type)
		}
		if a.Callsign != "" {
			if aircraft != "" {
				aircraft += " · "
			}
			aircraft += clean(a.Callsign)
		} else if aircraft != "" {
			aircraft += " · no callsign"
		}
		if aircraft != "" {
			lines = append(lines, "Aircraft: "+aircraft)
		}
		position := "unavailable"
		if a.Latitude != nil && a.Longitude != nil {
			position = fmt.Sprintf("%.5f, %.5f", *a.Latitude, *a.Longitude)
		}
		if retained {
			position += " (retained observation; NOT CURRENT)"
		}
		fix, contact := "unavailable", "unavailable"
		if a.PositionUpdated != nil {
			fix = a.PositionUpdated.UTC().Format(time.RFC3339) + " (" + age(a.PositionUpdated, m.now) + ")"
		}
		contact = age(a.LastContact, m.now)
		lines = append(lines, "Position: "+position, "Fix: "+fix+" · Contact: "+contact)
	}
	arrival := m.arrivalDetails()
	if arrival.airport {
		lines = append(lines, "Arrival evidence: "+arrival.airportLine.text+" · "+arrival.airportWhen+" · "+arrival.inferred.text)
	} else {
		lines = append(lines, "Arrival evidence: "+arrival.assessment.text, arrival.phase+" · "+arrival.distance+" · "+arrival.eta, arrival.evidence+" · "+arrival.surface)
	}
	if m.canReturn {
		lines = append([]string{formatKeyHint("Esc", "Return to nearby list (close help first)"), "Aircraft selected by hex. Callsign routes are reference data, not dated legs."}, lines...)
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
		lines = append(lines, "MEASUREMENT SOURCES (~ = calculated; Ground Speed label SPD~ marks calculated speed points)")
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
			if airline := clean(f.Airline); airline != "" {
				lines = append(lines, "Airline: "+airline)
			}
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
			terminal, gate := clean(f.Terminal), clean(f.Gate)
			switch {
			case terminal != "" && gate != "":
				lines = append(lines, "Terminal: "+terminal+" · Gate: "+gate)
			case terminal != "":
				lines = append(lines, "Terminal: "+terminal)
			case gate != "":
				lines = append(lines, "Gate: "+gate)
			}
		}
	}
	lines = append(lines, "Trend span: "+trendRange(m.points))
	if !m.mapMode {
		lines = append(lines, "", "TRACK MAP")
		lines = append(lines, trackMapOverviewLines()...)
		lines = append(lines, trackMapFollowHelp)
	}
	var wrapped []string
	for _, line := range lines {
		wrapped = append(wrapped, strings.Split(ansi.Hardwrap(line, width-4, true), "\n")...)
	}
	return m.panel("HELP / EVIDENCE DETAILS", wrapped, width)
}

func (m model) effectiveBodyOffset(totalLines, available int) int {
	return min(max(0, m.bodyOffset), max(0, totalLines-available))
}

func (m model) View() tea.View {
	if m.width < 38 || m.height < 12 {
		return m.styles.themedView(bounded("AEROLATCH / TRACK\nResize terminal to at least 38×12.\nq / Ctrl+C to quit", m.width, m.height), m.width, m.height)
	}
	viewport := viewportWidth(m.width)
	bodyWidth := trackContentWidth(m.width)
	if m.mapMode {
		bodyWidth = trackMapContentWidth(m.width)
	}
	headerLines := m.headerLines(viewport)
	available := m.viewAvailableBody()
	var bodyLines []string
	var footerLines []string
	if m.themeState.picker.open {
		bodyLines = renderThemePicker(&m.themeState, bodyWidth, available)
		footerLines = []string{m.footerLine(viewport)}
		footerLines = append(footerLines, pickerKeyLines(viewport, m.styles)...)
	} else if m.showHelp {
		allLines := strings.Split(m.help(bodyWidth), "\n")
		offset := m.effectiveBodyOffset(len(allLines), available)
		bodyLines = append([]string(nil), allLines[offset:min(len(allLines), offset+available)]...)
		footerLines = []string{m.footerLine(viewport), m.helpKeysLine(viewport, len(allLines) > available, offset, len(allLines))}
	} else if m.mapMode {
		allLines := m.trackMapBodyLines(bodyWidth, available)
		bodyLines = append([]string(nil), allLines[:min(len(allLines), available)]...)
		footerLines = []string{m.footerLine(viewport), m.trackMapKeysLine(viewport)}
		rows := composeViewport(headerLines, bodyLines, footerLines, viewport, bodyWidth, m.height)
		return m.styles.themedView(strings.Join(rows, "\n"), m.width, m.height)
	} else {
		layout := m.trackBodyLayout(bodyWidth, available)
		allLines := layout.lines
		offset := m.effectiveBodyOffset(len(allLines), available)
		bodyFrameWidth := bodyWidth
		var photoImage *tea.Image
		if panel, ok := m.photoPanelAt(layout.metricRows, offset); ok {
			metrics := allLines[layout.metricStart : layout.metricStart+layout.metricRows]
			combined := joinColumns([][]string{metrics, panel.lines}, []int{bodyWidth, panel.width}, photoGutter)
			updated := make([]string, 0, len(allLines)+len(combined)-len(metrics))
			updated = append(updated, allLines[:layout.metricStart]...)
			updated = append(updated, combined...)
			updated = append(updated, allLines[layout.metricStart+layout.metricRows:]...)
			allLines = updated
			bodyFrameWidth = bodyWidth + photoGutter + panel.width
			photoImage = &tea.Image{
				Image:  panel.image.Image,
				Key:    "photo:" + panel.key,
				X:      1 + bodyWidth + photoGutter,
				Y:      len(headerLines) + layout.metricStart,
				Width:  panel.width,
				Height: panel.imageHeight,
			}
		}
		bodyLines = append([]string(nil), allLines[offset:min(len(allLines), offset+available)]...)
		footerLines = []string{m.footerLine(viewport), m.keysLine(viewport, len(allLines) > available, offset, len(allLines))}
		rows := composeViewport(headerLines, bodyLines, footerLines, viewport, bodyFrameWidth, m.height)
		view := m.styles.themedView(strings.Join(rows, "\n"), m.width, m.height)
		if photoImage != nil {
			view.Images = []tea.Image{*photoImage}
		}
		return view
	}
	rows := composeViewport(headerLines, bodyLines, footerLines, viewport, bodyWidth, m.height)
	return m.styles.themedView(strings.Join(rows, "\n"), m.width, m.height)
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
	if code := cleanAirportName(a.IATA); code != "" {
		return code
	}
	if code := cleanAirportName(a.ICAO); code != "" {
		return code
	}
	if code := cleanAirportName(a.Name); code != "" {
		return code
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
