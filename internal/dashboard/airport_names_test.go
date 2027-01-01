package dashboard

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"

	"aerolatch/internal/flight"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func namedRouteSnapshot(at time.Time) flight.Snapshot {
	s := fixture(at)
	s.Route.Origin.Name = "Venice Marco Polo Airport"
	s.Route.Destination.Name = "Stockholm-Arlanda Airport"
	s.Destination.Airport.Name = "Stockholm-Arlanda Airport"
	return s
}

func namedProgressSnapshot(at time.Time) flight.Snapshot {
	s := progressFixture(at)
	s.Route.Origin.Name = "Helsinki-Vantaa Airport"
	s.Route.Destination.Name = "Stockholm-Arlanda Airport"
	s.Destination.Airport.Name = "Stockholm-Arlanda Airport"
	return s
}

func namedMatchedSwedaviaSnapshot(at time.Time) flight.Snapshot {
	s := matchedSwedaviaFixture(at)
	s.Route.Origin.Name = "Reference Stockholm-Arlanda"
	s.Route.Destination.Name = "Reference Copenhagen"
	s.AirportReport.Flight.Origin.Name = "Stockholm-Arlanda Airport"
	s.AirportReport.Flight.Destination.Name = "Copenhagen Kastrup Airport"
	s.Destination.Airport.Name = "Copenhagen Kastrup Airport"
	return s
}

func airportKey() tea.KeyPressMsg { return tea.KeyPressMsg{Code: 'a', Text: "a"} }

func airportChoiceKey() tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: 'T', Text: "T"}
}

func airportEscapeKey() tea.KeyPressMsg { return tea.KeyPressMsg{Code: tea.KeyEsc} }

func airportModel(t *testing.T, s flight.Snapshot, width, height int) model {
	t.Helper()
	m := newModel(s, 30*time.Second)
	m = apply(m, tea.WindowSizeMsg{Width: width, Height: height})
	m = apply(m, snapshotMsg(s))
	return m
}

func airportExpandedLines(t *testing.T, m model) []string {
	t.Helper()
	width := viewportWidth(m.width)
	lines := m.airportNameLines(width, m.routeState())
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = strings.TrimRight(ansi.Strip(line), " ")
	}
	return out
}

func airportHelpReconstruct(help string) string {
	var parts []string
	for _, raw := range strings.Split(ansi.Strip(help), "\n") {
		line := strings.TrimRight(raw, " ")
		if !strings.HasPrefix(line, "│ ") || !strings.HasSuffix(line, " │") {
			continue
		}
		content := strings.TrimSuffix(strings.TrimPrefix(line, "│ "), " │")
		parts = append(parts, strings.TrimSpace(content))
	}
	return strings.Join(strings.Fields(strings.Join(parts, " ")), " ")
}

func hasUnsafeAirportControl(value string, allowNewline bool) bool {
	for _, r := range value {
		if allowNewline && (r == '\n' || r == '\r') {
			continue
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return true
		}
	}
	return false
}

func airportRenderThroughColorProfile(t *testing.T, content string) string {
	t.Helper()
	var buf bytes.Buffer
	if _, err := lipgloss.Fprint(&buf, content); err != nil {
		t.Fatalf("color profile Fprint: %v", err)
	}
	return buf.String()
}

func airportSGRParameters(value string) [][]string {
	var sequences [][]string
	for i := 0; i < len(value); {
		if value[i] != '\x1b' || i+1 >= len(value) || value[i+1] != '[' {
			i++
			continue
		}
		end := i + 2
		for end < len(value) && ((value[end] >= '0' && value[end] <= '9') || value[end] == ';' || value[end] == ':') {
			end++
		}
		if end < len(value) && value[end] == 'm' {
			if raw := value[i+2 : end]; raw != "" {
				sequences = append(sequences, strings.Split(raw, ";"))
			} else {
				sequences = append(sequences, nil)
			}
		}
		i = end + 1
	}
	return sequences
}

func airportVisitSGR(value string, visit func(code int)) []string {
	var malformed []string
	for _, params := range airportSGRParameters(value) {
		for i := 0; i < len(params); i++ {
			raw := params[i]
			if raw == "" {
				continue
			}
			base := raw
			if idx := strings.IndexByte(base, ':'); idx >= 0 {
				base = base[:idx]
			}
			code, err := strconv.Atoi(base)
			if err != nil {
				malformed = append(malformed, raw)
				continue
			}
			visit(code)
			if strings.Contains(raw, ":") {
				continue
			}
			switch code {
			case 38, 48, 58:
				if i+1 >= len(params) {
					continue
				}
				switch params[i+1] {
				case "5":
					i += 2
				case "2":
					i += 4
				default:
					malformed = append(malformed, params[i+1])
				}
			}
		}
	}
	return malformed
}

type airportSGRColorState struct {
	foreground bool
	background bool
}

func airportSGRColors(value string) airportSGRColorState {
	var state airportSGRColorState
	airportVisitSGR(value, func(code int) {
		switch {
		case code == 38 || code == 58 || (code >= 30 && code <= 37) || (code >= 90 && code <= 97):
			state.foreground = true
		case code == 48 || (code >= 40 && code <= 47) || (code >= 100 && code <= 107):
			state.background = true
		}
	})
	return state
}

func airportAssertNoColorSGR(t *testing.T, label, value string) {
	t.Helper()
	var unexpected int
	firstBad := false
	malformed := airportVisitSGR(value, func(code int) {
		switch {
		case code == 0 || code == 1 || code == 2 || code == 3 || code == 4 || code == 22 || code == 23 || code == 24:
			return
		default:
			if !firstBad {
				unexpected = code
				firstBad = true
			}
		}
	})
	if firstBad {
		t.Fatalf("%s retained disallowed SGR code %d after NO_COLOR", label, unexpected)
	}
	if len(malformed) > 0 {
		t.Fatalf("%s retained malformed SGR parameters %q after NO_COLOR", label, malformed)
	}
}

func TestAirportNamesToggleAndStatePersistence(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	snapshot := namedRouteSnapshot(at)
	m := airportModel(t, snapshot, 120, 32)
	if m.showAirportNames {
		t.Fatal("airport names enabled by default")
	}
	initial := m.View().Content
	initialPlain := ansi.Strip(initial)
	if strings.Contains(initialPlain, "VCE · Venice Marco Polo Airport") || strings.Contains(initialPlain, "ARN · Stockholm-Arlanda Airport") {
		t.Fatalf("default compact view contained expanded airport lines:\n%s", initialPlain)
	}

	m = apply(m, airportKey())
	if !m.showAirportNames {
		t.Fatal("a did not enable airport names")
	}
	onPlain := ansi.Strip(m.View().Content)
	for _, want := range []string{"VCE · Venice Marco Polo Airport", "ARN · Stockholm-Arlanda Airport"} {
		if !strings.Contains(onPlain, want) {
			t.Fatalf("expanded view missing %q:\n%s", want, onPlain)
		}
	}
	m = apply(m, airportKey())
	if m.showAirportNames {
		t.Fatal("second a did not disable airport names")
	}
	if got := m.View().Content; got != initial {
		t.Fatalf("toggling airport names off changed default view:\n%s\nvs\n%s", ansi.Strip(got), initialPlain)
	}

	m = apply(m, airportKey())
	m = apply(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	if !m.showAirportNames {
		t.Fatal("WindowSizeMsg reset airport name toggle")
	}
	m = apply(m, snapshotMsg(snapshot))
	if !m.showAirportNames {
		t.Fatal("snapshotMsg reset airport name toggle")
	}
	m = apply(m, tea.KeyPressMsg{Code: '?', Text: "?"})
	if !m.showHelp || !m.showAirportNames {
		t.Fatalf("opening help state: help=%v names=%v", m.showHelp, m.showAirportNames)
	}
	m = apply(m, tea.KeyPressMsg{Code: '?', Text: "?"})
	if m.showHelp || !m.showAirportNames {
		t.Fatalf("closing help state: help=%v names=%v", m.showHelp, m.showAirportNames)
	}

	// Picker intercepts keys; a while open must not toggle names in either direction.
	for _, initialEnabled := range []bool{true, false} {
		m = airportModel(t, snapshot, 120, 32)
		m.showAirportNames = initialEnabled
		m = apply(m, airportChoiceKey())
		if !m.themeState.picker.open {
			t.Fatal("T did not open theme picker")
		}
		m = apply(m, airportKey())
		if m.showAirportNames != initialEnabled {
			t.Fatalf("a while picker open changed name toggle: got %v want %v", m.showAirportNames, initialEnabled)
		}
		m = apply(m, airportEscapeKey())
		if m.themeState.picker.open || m.showAirportNames != initialEnabled {
			t.Fatalf("closing picker changed state: open=%v names=%v", m.themeState.picker.open, m.showAirportNames)
		}
	}

	// Replay supports the same session-local toggle.
	replay := airportModel(t, snapshot, 120, 32)
	replay.replay = true
	replay = apply(replay, airportKey())
	if !replay.showAirportNames {
		t.Fatal("a did not toggle airport names in replay")
	}
	if got := ansi.Strip(replay.View().Content); !strings.Contains(got, "VCE · Venice Marco Polo Airport") {
		t.Fatalf("replay expanded view missing name:\n%s", got)
	}

	// Nearby detail/browser path uses the shared Track model Update.
	nearby := newNearbyModel(nearbyFixture(at), 10*time.Second)
	detail := airportModel(t, snapshot, 120, 32)
	detail.canReturn = true
	browser := browserModel{
		nearby: nearby, detail: detail, detailMode: true,
		initial: nearbyFixture(at), interval: 10 * time.Second, generation: 2,
		transition: func(browserRequest) tea.Cmd { return nil },
	}
	next, _ := browser.Update(airportKey())
	browser = next.(browserModel)
	if !browser.detail.showAirportNames {
		t.Fatal("a did not toggle airport names in nearby detail")
	}
	if got := ansi.Strip(browser.View().Content); !strings.Contains(got, "ARN · Stockholm-Arlanda Airport") {
		t.Fatalf("nearby detail expanded view missing name:\n%s", got)
	}
	next, _ = browser.Update(airportKey())
	browser = next.(browserModel)
	if browser.detail.showAirportNames {
		t.Fatal("a did not disable airport names in nearby detail")
	}

	// No persistence into a new session/model.
	if fresh := airportModel(t, snapshot, 120, 32); fresh.showAirportNames {
		t.Fatal("airport name toggle leaked into a new model")
	}
}

func TestAirportNameSanitizationFallbacksAndUnsafeCharacters(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	dirty := "\x1b[31mStockholm\x1b[0m\x1b]0;title\x07\n - \tArlanda\u202e\u2066\u200b\u200d\ufeff  Airport\x7f"
	if got := cleanAirportName(dirty); got != "Stockholm - Arlanda Airport" {
		t.Fatalf("cleanAirportName = %q", got)
	}
	if hasUnsafeAirportControl(cleanAirportName(dirty), false) {
		t.Fatalf("cleanAirportName retained unsafe rune: %q", cleanAirportName(dirty))
	}

	t.Run("both names displayed in main and help", func(t *testing.T) {
		m := airportModel(t, namedRouteSnapshot(at), 120, 32)
		m = apply(m, airportKey())
		plain := ansi.Strip(m.View().Content)
		for _, want := range []string{"VCE · Venice Marco Polo Airport", "ARN · Stockholm-Arlanda Airport"} {
			if !strings.Contains(plain, want) {
				t.Fatalf("main view missing %q:\n%s", want, plain)
			}
		}
		help := airportHelpReconstruct(m.help(110))
		for _, want := range []string{
			"Origin airport: VCE · Venice Marco Polo Airport",
			"Destination airport: ARN · Stockholm-Arlanda Airport",
		} {
			if !strings.Contains(help, want) {
				t.Fatalf("help missing %q:\n%s", want, help)
			}
		}
	})

	t.Run("missing name falls back to code without duplication", func(t *testing.T) {
		s := fixture(at)
		s.Route.Origin.Name = ""
		s.Route.Destination.Name = "arn" // equals code case-insensitively
		s.Destination.Airport.Name = ""
		m := airportModel(t, s, 120, 32)
		m = apply(m, airportKey())
		if got := airportExpandedLines(t, m); strings.Join(got, "|") != "VCE|ARN" {
			t.Fatalf("expanded fallback lines = %q, want VCE|ARN", got)
		}
		help := airportHelpReconstruct(m.help(110))
		for _, want := range []string{"Origin airport: VCE", "Destination airport: ARN"} {
			if !strings.Contains(help, want) {
				t.Fatalf("help missing fallback %q:\n%s", want, help)
			}
		}
		if strings.Contains(help, "VCE ·") || strings.Contains(help, "ARN ·") {
			t.Fatalf("help duplicated equal/empty name:\n%s", help)
		}
	})

	t.Run("entries with neither code nor name are skipped", func(t *testing.T) {
		s := fixture(at)
		s.Route.Origin = flight.Airport{}
		s.Destination = nil
		m := airportModel(t, s, 120, 32)
		m = apply(m, airportKey())
		if got := airportExpandedLines(t, m); strings.Join(got, "|") != "ARN" {
			t.Fatalf("expanded lines with empty origin = %q, want ARN", got)
		}
		help := airportHelpReconstruct(m.help(110))
		if strings.Contains(help, "Origin airport:") || !strings.Contains(help, "Destination airport: ARN") {
			t.Fatalf("empty airport was not skipped:\n%s", help)
		}
	})

	t.Run("airport code precedence and name formatting", func(t *testing.T) {
		cases := []struct {
			name     string
			airport  flight.Airport
			wantCode string
			wantName string
		}{
			{"IATA wins", flight.Airport{IATA: "VCE", ICAO: "LIPZ", Name: "Venice"}, "VCE", "Venice"},
			{"ICAO fallback", flight.Airport{ICAO: "ESSA", Name: "Stockholm Arlanda"}, "ESSA", "Stockholm Arlanda"},
			{"name fallback equal", flight.Airport{Name: "Arlanda"}, "Arlanda", ""},
			{"equal code case-insensitive", flight.Airport{IATA: "ARN", Name: "arn"}, "ARN", ""},
			{"empty airport", flight.Airport{}, "", ""},
			{"control-only IATA falls back to ICAO", flight.Airport{IATA: "\x1b[31m\x1b[0m\u202e", ICAO: "ESSA", Name: "Stockholm Arlanda"}, "ESSA", "Stockholm Arlanda"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				code, name := airportDisplayParts(tc.airport)
				if code != tc.wantCode || name != tc.wantName {
					t.Fatalf("airportDisplayParts(%+v) = (%q,%q), want (%q,%q)", tc.airport, code, name, tc.wantCode, tc.wantName)
				}
			})
		}
	})

	t.Run("provider names are sanitized in main and help", func(t *testing.T) {
		s := namedRouteSnapshot(at)
		s.Route.Origin.Name = dirty
		s.Route.Destination.Name = dirty
		s.Destination.Airport.Name = dirty
		m := airportModel(t, s, 120, 32)
		m = apply(m, airportKey())
		rawView := m.View().Content
		plainView := ansi.Strip(rawView)
		if strings.Contains(rawView, "\x1b]0;title") || strings.Contains(plainView, "title") {
			t.Fatalf("OSC payload leaked into view: %q", rawView)
		}
		if hasUnsafeAirportControl(plainView, true) {
			t.Fatalf("view retained unsafe control/format rune:\n%q", plainView)
		}
		if !strings.Contains(plainView, "VCE · Stockholm - Arlanda Airport") || !strings.Contains(plainView, "ARN · Stockholm - Arlanda Airport") {
			t.Fatalf("sanitized names missing from view:\n%s", plainView)
		}
		rawHelp := m.help(110)
		plainHelp := ansi.Strip(rawHelp)
		if strings.Contains(rawHelp, "\x1b]0;title") || hasUnsafeAirportControl(plainHelp, true) {
			t.Fatalf("help retained unsafe rune/payload: %q", plainHelp)
		}
		if !strings.Contains(airportHelpReconstruct(rawHelp), "Origin airport: VCE · Stockholm - Arlanda Airport") {
			t.Fatalf("sanitized name missing from help:\n%s", plainHelp)
		}
	})
}

func TestAirportNamesModesDedupeAndEffectiveAirports(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

	t.Run("destination-only populates destinationAirport without changing fallback", func(t *testing.T) {
		s := fixture(at)
		s.Route = nil
		s.Destination = &flight.Destination{Airport: flight.Airport{IATA: "ALC", Name: "Alicante Airport"}, Source: "user_override"}
		m := airportModel(t, s, 120, 32)
		rp := m.routeState()
		if rp.destinationAirport.IATA != "ALC" || rp.destinationAirport.Name != "Alicante Airport" {
			t.Fatalf("destination-only routeState destinationAirport = %+v", rp.destinationAirport)
		}
		if got := strings.TrimSpace(ansi.Strip(m.routeLine(78, rp))); got != "Destination: ALC (override)" {
			t.Fatalf("destination-only route line changed: %q", got)
		}
		m = apply(m, airportKey())
		if got := airportExpandedLines(t, m); strings.Join(got, "|") != "ALC · Alicante Airport" {
			t.Fatalf("destination-only expanded lines = %q", got)
		}
		help := airportHelpReconstruct(m.help(110))
		if !strings.Contains(help, "Destination airport: ALC · Alicante Airport") || strings.Contains(help, "Origin airport:") {
			t.Fatalf("destination-only help airports incorrect:\n%s", help)
		}
	})

	t.Run("route plus distinct destination override", func(t *testing.T) {
		s := namedRouteSnapshot(at)
		s.Destination = &flight.Destination{Airport: flight.Airport{IATA: "ALC", Name: "Alicante Airport"}, Source: "user_override"}
		m := airportModel(t, s, 120, 32)
		rp := m.routeState()
		if rp.destination != "ALC" || rp.destinationAirport.IATA != "ALC" || rp.sourceDetail != "override" {
			t.Fatalf("route+override routeState = %+v", rp)
		}
		if line := strings.TrimSpace(ansi.Strip(m.routeLine(78, rp))); !strings.Contains(line, "VCE") || !strings.Contains(line, "ALC") || !strings.Contains(line, "override") {
			t.Fatalf("route+override route line = %q", line)
		}
		if summary := m.routeSummary(); !strings.Contains(summary, "VCE → ALC") || !strings.Contains(summary, "override") {
			t.Fatalf("route+override summary = %q", summary)
		}
		m = apply(m, airportKey())
		if got := airportExpandedLines(t, m); strings.Join(got, "|") != "VCE · Venice Marco Polo Airport|ALC · Alicante Airport" {
			t.Fatalf("route+override expanded lines = %q", got)
		}
		help := airportHelpReconstruct(m.help(110))
		for _, want := range []string{
			"Origin airport: VCE · Venice Marco Polo Airport",
			"Destination airport: ALC · Alicante Airport",
			"Reference destination airport: ARN · Stockholm-Arlanda Airport",
		} {
			if !strings.Contains(help, want) {
				t.Fatalf("route+override help missing %q:\n%s", want, help)
			}
		}
		if strings.Contains(help, "Using destination:") {
			t.Fatalf("route+override help retained obsolete using-destination entry:\n%s", help)
		}
	})

	t.Run("same code override wins effective destination name and dedupes", func(t *testing.T) {
		s := namedRouteSnapshot(at)
		s.Destination = &flight.Destination{Airport: flight.Airport{IATA: "ARN", Name: "Override Arlanda"}, Source: "user_override"}
		m := airportModel(t, s, 120, 32)
		m = apply(m, airportKey())
		if got := airportExpandedLines(t, m); strings.Join(got, "|") != "VCE · Venice Marco Polo Airport|ARN · Override Arlanda" {
			t.Fatalf("same-code override expanded lines = %q", got)
		}
		help := airportHelpReconstruct(m.help(110))
		if !strings.Contains(help, "Destination airport: ARN · Override Arlanda") || strings.Contains(help, "Using destination:") {
			t.Fatalf("same-code override help = %s", help)
		}
		if strings.Contains(help, "Reference destination airport:") {
			t.Fatalf("same-code reference destination was not deduped:\n%s", help)
		}
		if strings.Count(help, "Destination airport: ARN") != 1 {
			t.Fatalf("destination airport help not deduped:\n%s", help)
		}
	})

	t.Run("same code override fills missing active name", func(t *testing.T) {
		s := fixture(at)
		s.Route.Destination.Name = ""
		s.Destination = &flight.Destination{Airport: flight.Airport{IATA: "ARN", Name: "Override Arlanda"}, Source: "user_override"}
		m := airportModel(t, s, 120, 32)
		m = apply(m, airportKey())
		if got := airportExpandedLines(t, m); strings.Join(got, "|") != "VCE|ARN · Override Arlanda" {
			t.Fatalf("missing active name with override = %q", got)
		}
		help := airportHelpReconstruct(m.help(110))
		if !strings.Contains(help, "Destination airport: ARN · Override Arlanda") || strings.Contains(help, "Using destination:") {
			t.Fatalf("override name fill help incorrect:\n%s", help)
		}
	})

	t.Run("swedavia matched route names", func(t *testing.T) {
		s := namedMatchedSwedaviaSnapshot(at)
		m := airportModel(t, s, 120, 32)
		m = apply(m, airportKey())
		got := airportExpandedLines(t, m)
		want := "ARN · Stockholm-Arlanda Airport|CPH · Copenhagen Kastrup Airport"
		if strings.Join(got, "|") != want {
			t.Fatalf("matched Swedavia expanded lines = %q, want %q", got, want)
		}
		help := airportHelpReconstruct(m.help(110))
		for _, want := range []string{
			"Origin airport: ARN · Stockholm-Arlanda Airport",
			"Destination airport: CPH · Copenhagen Kastrup Airport",
		} {
			if !strings.Contains(help, want) {
				t.Fatalf("matched Swedavia help missing %q:\n%s", want, help)
			}
		}
	})

	t.Run("reference-route mismatch help uses distinct endpoints", func(t *testing.T) {
		s := namedMatchedSwedaviaSnapshot(at)
		s.Route.Origin = flight.Airport{IATA: "VCE", Name: "Venice Marco Polo Airport"}
		s.Route.Destination = flight.Airport{IATA: "LHR", Name: "London Heathrow Airport"}
		s.Destination = nil
		m := airportModel(t, s, 120, 32)
		m = apply(m, airportKey())
		if helpRoute := m.routeSummary(); !strings.Contains(helpRoute, "ref VCE → LHR") {
			t.Fatalf("test fixture route summary missing mismatch: %q", helpRoute)
		}
		help := airportHelpReconstruct(m.help(110))
		for _, want := range []string{
			"Origin airport: ARN · Stockholm-Arlanda Airport",
			"Destination airport: CPH · Copenhagen Kastrup Airport",
			"Reference origin airport: VCE · Venice Marco Polo Airport",
			"Reference destination airport: LHR · London Heathrow Airport",
		} {
			if !strings.Contains(help, want) {
				t.Fatalf("mismatch help missing %q:\n%s", want, help)
			}
		}
		if got := airportExpandedLines(t, m); strings.Contains(strings.Join(got, "|"), "VCE") || strings.Contains(strings.Join(got, "|"), "LHR") {
			t.Fatalf("main expanded lines unexpectedly included reference endpoints: %q", got)
		}
	})

	t.Run("reference mismatch dedupes endpoints sharing active code", func(t *testing.T) {
		s := namedMatchedSwedaviaSnapshot(at)
		s.Route.Origin = flight.Airport{IATA: "ARN", Name: "Reference Arlanda"}
		s.Route.Destination = flight.Airport{IATA: "LHR", Name: "London Heathrow Airport"}
		s.Destination = nil
		m := airportModel(t, s, 120, 32)
		help := airportHelpReconstruct(m.help(110))
		if strings.Contains(help, "Reference origin airport: ARN") || strings.Contains(help, "Reference Arlanda") {
			t.Fatalf("reference endpoint duplicate was not deduped:\n%s", help)
		}
		if strings.Count(help, "Origin airport: ARN") != 1 || !strings.Contains(help, "Reference destination airport: LHR · London Heathrow Airport") {
			t.Fatalf("mismatch help dedupe/roles incorrect:\n%s", help)
		}
	})
}

func TestAirportNamesPresentationHelpAndFooter(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	t.Run("expanded lines follow route line and preserve route progress", func(t *testing.T) {
		s := namedProgressSnapshot(at)
		m := airportModel(t, s, 120, 32)
		width := viewportWidth(120)
		rp := m.routeState()
		routeBefore := m.routeLine(width, rp)
		progressPlain := ansi.Strip(routeBefore)
		if !strings.Contains(progressPlain, "~") || !strings.Contains(progressPlain, "●") {
			t.Fatalf("progress fixture route line missing progress: %q", progressPlain)
		}
		headerBefore := m.headerLines(width)
		m = apply(m, airportKey())
		routeAfter := m.routeLine(width, m.routeState())
		if routeAfter != routeBefore {
			t.Fatalf("route line changed with airport names toggle:\nbefore=%q\nafter=%q", routeBefore, routeAfter)
		}
		headerAfter := m.headerLines(width)
		wantExpanded := m.airportNameLines(width, m.routeState())
		if len(headerAfter) != len(headerBefore)+len(wantExpanded) {
			t.Fatalf("header lines after=%d before=%d expanded=%d", len(headerAfter), len(headerBefore), len(wantExpanded))
		}
		routeIndex := -1
		for i, line := range headerBefore {
			if line == routeBefore {
				routeIndex = i
				break
			}
		}
		if routeIndex < 0 {
			t.Fatal("route line not found in header")
		}
		for i := 0; i < routeIndex; i++ {
			if headerAfter[i] != headerBefore[i] {
				t.Fatalf("header line %d changed before route line", i)
			}
		}
		for i, want := range wantExpanded {
			if headerAfter[routeIndex+1+i] != want {
				t.Fatalf("expanded line %d not immediately after route line: got %q want %q", i, ansi.Strip(headerAfter[routeIndex+1+i]), ansi.Strip(want))
			}
		}
		for i := routeIndex + 1; i < len(headerBefore); i++ {
			if headerAfter[i+len(wantExpanded)] != headerBefore[i] {
				t.Fatalf("header line after route changed: before=%q after=%q", ansi.Strip(headerBefore[i]), ansi.Strip(headerAfter[i+len(wantExpanded)]))
			}
		}
	})

	t.Run("expanded lines appear before Swedavia airport block", func(t *testing.T) {
		s := namedMatchedSwedaviaSnapshot(at)
		m := airportModel(t, s, 120, 32)
		m = apply(m, airportKey())
		header := m.headerLines(viewportWidth(120))
		routeIdx, expIdx, swedIdx := -1, -1, -1
		for i, line := range header {
			plain := strings.TrimSpace(ansi.Strip(line))
			switch {
			case strings.Contains(plain, "ARN") && strings.Contains(plain, "CPH") && strings.Contains(plain, "■") == false && strings.Contains(plain, "→") == false && strings.Contains(plain, "─") == false:
				// handled below via exact route line
			case strings.HasPrefix(plain, "Scheduled "):
				if swedIdx < 0 {
					swedIdx = i
				}
			}
			if line == m.routeLine(viewportWidth(120), m.routeState()) {
				routeIdx = i
			}
			if plain == "ARN · Stockholm-Arlanda Airport" {
				expIdx = i
			}
		}
		if routeIdx < 0 || expIdx != routeIdx+1 || swedIdx <= expIdx {
			t.Fatalf("order route=%d expanded=%d swedavia=%d:\n%s", routeIdx, expIdx, swedIdx, ansi.Strip(strings.Join(header, "\n")))
		}
	})

	t.Run("semantic styles code separator name and effective override destination", func(t *testing.T) {
		t.Setenv("COLORFGBG", "15;0")
		p := newPalette()
		s := namedRouteSnapshot(at)
		s.Destination = &flight.Destination{Airport: flight.Airport{IATA: "ALC", Name: "Alicante Airport"}, Source: "user_override"}
		m := newModelWithPalette(s, 30*time.Second, p)
		m = apply(m, tea.WindowSizeMsg{Width: 120, Height: 32})
		m = apply(m, snapshotMsg(s))
		m.showAirportNames = true
		lines := m.airportNameLines(viewportWidth(120), m.routeState())
		if len(lines) != 2 {
			t.Fatalf("expanded semantic lines = %d, want 2", len(lines))
		}
		routeLine := lines[0]
		for _, want := range []string{
			p.defaultTone(toneNeutral, true).Render("VCE"),
			p.defaultTone(toneSubtle, false).Render(" · "),
			p.defaultTone(toneMuted, false).Render("Venice Marco Polo Airport"),
		} {
			if !strings.Contains(routeLine, want) {
				t.Fatalf("route airport line missing semantic style %q: %q", ansi.Strip(want), routeLine)
			}
		}
		destinationLine := lines[1]
		for _, want := range []string{
			p.defaultTone(toneNeutral, true).Render("ALC"),
			p.defaultTone(toneSubtle, false).Render(" · "),
			p.defaultTone(toneMuted, false).Render("Alicante Airport"),
		} {
			if !strings.Contains(destinationLine, want) {
				t.Fatalf("override destination line missing semantic style %q: %q", ansi.Strip(want), destinationLine)
			}
		}
		if strings.Contains(destinationLine, "Using destination:") {
			t.Fatalf("override destination line retained obsolete prefix: %q", ansi.Strip(destinationLine))
		}
	})

	t.Run("help shortcut and footers remain unchanged", func(t *testing.T) {
		m := airportModel(t, namedRouteSnapshot(at), 120, 32)
		help := ansi.Strip(m.help(110))
		if !strings.Contains(help, "[a] Toggle airport names") {
			t.Fatalf("help missing exact [a] shortcut:\n%s", help)
		}
		offFooter := ansi.Strip(m.footerLine(viewportWidth(120)))
		offKeys := ansi.Strip(m.keysLine(viewportWidth(120), false, 0, 0))
		offHelpKeys := ansi.Strip(m.helpKeysLine(viewportWidth(120), false, 0, 0))
		for label, line := range map[string]string{"footer": offFooter, "keys": offKeys, "help keys": offHelpKeys} {
			if strings.Contains(line, "[a]") || strings.Contains(line, "airport names") {
				t.Fatalf("%s contains airport-name shortcut: %q", label, line)
			}
		}
		m = apply(m, airportKey())
		if got := ansi.Strip(m.footerLine(viewportWidth(120))); got != offFooter {
			t.Fatalf("footer changed with airport names toggle: %q vs %q", got, offFooter)
		}
		if got := ansi.Strip(m.keysLine(viewportWidth(120), false, 0, 0)); got != offKeys {
			t.Fatalf("keys changed with airport names toggle: %q vs %q", got, offKeys)
		}
		// Help always shows names regardless of toggle state.
		onHelp := ansi.Strip(m.help(110))
		for _, want := range []string{"Origin airport: VCE · Venice Marco Polo Airport", "Destination airport: ARN · Stockholm-Arlanda Airport"} {
			if !strings.Contains(airportHelpReconstruct(help), want) || !strings.Contains(airportHelpReconstruct(onHelp), want) {
				t.Fatalf("help missing %q before/after toggle:\n%s", want, onHelp)
			}
		}
	})

	t.Run("narrow help wraps full names while main truncates", func(t *testing.T) {
		s := namedRouteSnapshot(at)
		s.Route.Origin.Name = "Stockholm Arlanda International Airport"
		s.Route.Destination.Name = "Copenhagen Kastrup International Airport"
		m := airportModel(t, s, 38, 12)
		m = apply(m, airportKey())
		raw := m.View().Content
		assertViewFits(t, ansi.Strip(raw), 38, 12)
		if !strings.Contains(ansi.Strip(raw), "…") {
			t.Fatalf("expected narrow main view to truncate long airport names:\n%s", ansi.Strip(raw))
		}
		help := m.help(36)
		for _, line := range strings.Split(ansi.Strip(help), "\n") {
			if ansi.StringWidth(line) > 36 {
				t.Fatalf("narrow help overflow (%d > 36): %q", ansi.StringWidth(line), line)
			}
		}
		reconstructed := airportHelpReconstruct(help)
		for _, want := range []string{
			"Origin airport: VCE · Stockholm Arlanda International Airport",
			"Destination airport: ARN · Copenhagen Kastrup International Airport",
		} {
			if !strings.Contains(reconstructed, want) {
				t.Fatalf("wrapped help did not retain full airport name %q:\n%s", want, reconstructed)
			}
		}
	})
}

func TestAirportNameHelperFormattingWrappingAndDedupe(t *testing.T) {
	t.Run("display handles code-only, name-only, and combined entries", func(t *testing.T) {
		cases := []struct {
			name  string
			entry airportNameEntry
			want  string
		}{
			{"combined", airportNameEntry{code: "ARN", name: "Stockholm-Arlanda Airport"}, "ARN · Stockholm-Arlanda Airport"},
			{"code only", airportNameEntry{code: "ARN"}, "ARN"},
			{"name only", airportNameEntry{name: "Arlanda"}, "Arlanda"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if got := tc.entry.display(); got != tc.want {
					t.Fatalf("display() = %q, want %q", got, tc.want)
				}
			})
		}
	})

	t.Run("dedupe key prefers uppercase code then name fallback", func(t *testing.T) {
		if got := airportEntryKey("arn", "Arlanda"); got != "ARN" {
			t.Fatalf("airportEntryKey(code) = %q, want ARN", got)
		}
		if got := airportEntryKey("", "Stockholm Arlanda"); got != "STOCKHOLM ARLANDA" {
			t.Fatalf("airportEntryKey(name) = %q", got)
		}
	})

	t.Run("add entry skips empty, dedupes, and upgrades names only when allowed", func(t *testing.T) {
		entries := []airportNameEntry{}
		entries = addAirportNameEntry(entries, airportNameEntry{}, true)
		if len(entries) != 0 {
			t.Fatalf("empty entry was added: %+v", entries)
		}
		entries = addAirportNameEntry(entries, airportNameEntry{role: airportRoleDestination, code: "ARN"}, true)
		if len(entries) != 1 || entries[0].name != "" {
			t.Fatalf("code-only entry = %+v", entries)
		}
		entries = addAirportNameEntry(entries, airportNameEntry{role: airportRoleUsingDestination, code: "arn", name: "Arlanda override"}, true)
		if len(entries) != 1 || entries[0].role != airportRoleDestination || entries[0].name != "Arlanda override" {
			t.Fatalf("allowed name upgrade = %+v", entries)
		}
		entries = addAirportNameEntry(entries, airportNameEntry{role: airportRoleUsingDestination, code: "ARN", name: "Should not replace"}, true)
		if len(entries) != 1 || entries[0].name != "Arlanda override" {
			t.Fatalf("active name was replaced: %+v", entries)
		}
		entries = addAirportNameEntry(entries, airportNameEntry{role: airportRoleReferenceOrigin, code: "ARN", name: "Reference name"}, false)
		if len(entries) != 1 || entries[0].name != "Arlanda override" {
			t.Fatalf("disallowed upgrade changed entry: %+v", entries)
		}

		noUpgrade := []airportNameEntry{{role: airportRoleDestination, code: "VCE"}}
		noUpgrade = addAirportNameEntry(noUpgrade, airportNameEntry{role: airportRoleUsingDestination, code: "vce", name: "Venice"}, false)
		if len(noUpgrade) != 1 || noUpgrade[0].name != "" {
			t.Fatalf("upgrade without permission = %+v", noUpgrade)
		}
		upgraded := addAirportNameEntry(noUpgrade, airportNameEntry{role: airportRoleUsingDestination, code: "vce", name: "Venice"}, true)
		if len(upgraded) != 1 || upgraded[0].name != "Venice" {
			t.Fatalf("upgrade with permission = %+v", upgraded)
		}

		named := []airportNameEntry{{role: airportRoleOrigin, name: "Arlanda"}}
		named = addAirportNameEntry(named, airportNameEntry{role: airportRoleDestination, name: "ARLANDA"}, true)
		if len(named) != 1 || named[0].role != airportRoleOrigin || named[0].name != "Arlanda" {
			t.Fatalf("name-key dedupe = %+v", named)
		}
		named = addAirportNameEntry(named, airportNameEntry{role: airportRoleDestination, code: "ARN", name: "Arlanda"}, true)
		if len(named) != 2 {
			t.Fatalf("distinct code entry not appended: %+v", named)
		}
	})

	t.Run("wrap help line handles limits, blanks, words, and long tokens", func(t *testing.T) {
		const line = "Origin airport: ARN · Stockholm Arlanda Airport"
		for _, limit := range []int{0, -1} {
			if got := wrapAirportHelpLine(line, limit); len(got) != 1 || got[0] != line {
				t.Fatalf("limit %d = %q, want original line", limit, got)
			}
		}
		for _, blank := range []string{"", "   \t  "} {
			if got := wrapAirportHelpLine(blank, 10); len(got) != 1 || got[0] != blank {
				t.Fatalf("blank %q = %q, want original", blank, got)
			}
		}
		wrapped := wrapAirportHelpLine(line, 24)
		if got, want := strings.Join(wrapped, "|"), "Origin airport: ARN ·|Stockholm Arlanda|Airport"; got != want {
			t.Fatalf("wrapped help = %q, want %q", got, want)
		}
		if got := strings.Join(strings.Fields(strings.Join(wrapped, " ")), " "); got != line {
			t.Fatalf("wrapped help lost content: %q", got)
		}
		long := "Supercalifragilisticexpialidocious"
		if got := wrapAirportHelpLine(long, 8); len(got) != 1 || got[0] != long {
			t.Fatalf("long token = %q, want unchanged for panel hardwrap", got)
		}
	})
}

func TestAirportNamesLayoutsThemesReplayAndOldSnapshots(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

	t.Run("layouts sizes and small edge heights", func(t *testing.T) {
		s := namedRouteSnapshot(at)
		for _, size := range []struct{ width, height int }{{120, 32}, {80, 24}, {60, 18}, {38, 12}, {120, 12}, {80, 12}, {60, 12}} {
			t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
				m := airportModel(t, s, size.width, size.height)
				m = apply(m, airportKey())
				view := m.View().Content
				plain := ansi.Strip(view)
				assertViewFits(t, plain, size.width, size.height)
				if got := len(strings.Split(plain, "\n")); got != size.height {
					t.Fatalf("height = %d, want %d", got, size.height)
				}
				if !strings.Contains(plain, "AEROLATCH") || !strings.Contains(plain, "VCE") || !strings.Contains(plain, "ARN") {
					t.Fatalf("expanded layout lost header/codes:\n%s", plain)
				}
				if strings.Contains(plain, "[a]") {
					t.Fatalf("normal view footer leaked [a] shortcut:\n%s", plain)
				}
			})
		}
		for _, size := range []struct{ width, height int }{{120, 11}, {38, 11}, {37, 12}} {
			t.Run(fmt.Sprintf("resize prompt %dx%d", size.width, size.height), func(t *testing.T) {
				m := airportModel(t, s, size.width, size.height)
				m = apply(m, airportKey())
				assertViewFits(t, ansi.Strip(m.View().Content), size.width, size.height)
			})
		}
	})

	t.Run("explicit canvas themes keep airport names readable", func(t *testing.T) {
		s := namedRouteSnapshot(at)
		for _, theme := range []Theme{{id: "nord"}, {id: "gruvbox-light"}} {
			m := newModelWithPalette(s, 30*time.Second, newPaletteFor(theme))
			m = apply(m, tea.WindowSizeMsg{Width: 120, Height: 32})
			m = apply(m, snapshotMsg(s))
			m = apply(m, airportKey())
			raw := m.View().Content
			assertPaintedViewport(t, raw, 120, 32)
			plain := ansi.Strip(raw)
			if !strings.Contains(plain, "VCE · Venice Marco Polo Airport") || !strings.Contains(plain, "ARN · Stockholm-Arlanda Airport") {
				t.Fatalf("theme %s expanded names missing:\n%s", theme.Name(), plain)
			}
			if hasUnsafeAirportControl(plain, true) || strings.ContainsRune(plain, '\x1b') {
				t.Fatalf("theme %s stripped output retained control/format rune:\n%q", theme.Name(), plain)
			}
		}
	})

	t.Run("NO_COLOR strips color while airport names remain readable", func(t *testing.T) {
		t.Setenv("TERM", "xterm-256color")
		t.Setenv("COLORTERM", "truecolor")
		t.Setenv("TTY_FORCE", "1")
		t.Setenv("CLICOLOR_FORCE", "1")
		t.Setenv("CLICOLOR", "")
		s := namedRouteSnapshot(at)
		for _, theme := range []Theme{{}, {id: "nord"}, {id: "gruvbox-light"}} {
			m := newModelWithPalette(s, 30*time.Second, newPaletteFor(theme))
			m = apply(m, tea.WindowSizeMsg{Width: 120, Height: 32})
			m = apply(m, snapshotMsg(s))
			m = apply(m, airportKey())
			raw := m.View().Content
			helpRaw := m.help(trackContentWidth(m.width))

			t.Setenv("NO_COLOR", "")
			control := airportRenderThroughColorProfile(t, raw)
			colors := airportSGRColors(control)
			if !colors.foreground || !colors.background {
				t.Fatalf("theme %s control color profile lacks foreground/background color SGR (fg=%v bg=%v)", theme.Name(), colors.foreground, colors.background)
			}

			t.Setenv("NO_COLOR", "1")
			noColor := airportRenderThroughColorProfile(t, raw)
			airportAssertNoColorSGR(t, fmt.Sprintf("theme %s expanded view", theme.Name()), noColor)
			plain := ansi.Strip(noColor)
			for _, want := range []string{"VCE · Venice Marco Polo Airport", "ARN · Stockholm-Arlanda Airport"} {
				if !strings.Contains(plain, want) {
					t.Fatalf("theme %s NO_COLOR expanded view missing %q:\n%s", theme.Name(), want, plain)
				}
			}

			noColorHelp := airportRenderThroughColorProfile(t, helpRaw)
			airportAssertNoColorSGR(t, fmt.Sprintf("theme %s help", theme.Name()), noColorHelp)
			help := airportHelpReconstruct(noColorHelp)
			for _, want := range []string{
				"Origin airport: VCE · Venice Marco Polo Airport",
				"Destination airport: ARN · Stockholm-Arlanda Airport",
			} {
				if !strings.Contains(help, want) {
					t.Fatalf("theme %s NO_COLOR help missing %q:\n%s", theme.Name(), want, help)
				}
			}
		}
	})

	t.Run("replay old snapshots without names fall back to codes", func(t *testing.T) {
		s := fixture(at) // route/destination airports have codes only
		m := airportModel(t, s, 120, 32)
		m.replay = true
		m = apply(m, airportKey())
		if got := airportExpandedLines(t, m); strings.Join(got, "|") != "VCE|ARN" {
			t.Fatalf("replay fallback expanded lines = %q, want VCE|ARN", got)
		}
		plain := ansi.Strip(m.View().Content)
		if !strings.Contains(plain, "VCE") || !strings.Contains(plain, "ARN") {
			t.Fatalf("replay view lost code fallback:\n%s", plain)
		}
		help := airportHelpReconstruct(m.help(110))
		if !strings.Contains(help, "Origin airport: VCE") || !strings.Contains(help, "Destination airport: ARN") {
			t.Fatalf("replay help lost code fallback:\n%s", help)
		}
	})
}
