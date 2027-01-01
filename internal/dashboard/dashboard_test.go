package dashboard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"aerolatch/internal/arrival"
	"aerolatch/internal/flight"
	"aerolatch/internal/kinematics"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func ptr[T any](v T) *T { return &v }

func fixture(at time.Time) flight.Snapshot {
	fix := at.Add(-time.Second)
	eta := at.Add(2 * time.Minute)
	return flight.Snapshot{
		CheckedAt: at, Query: "NSZ4366", Callsign: "NSZ4366", Source: "ADSB.fi", Status: "visible",
		Route:           &flight.Route{Airline: "Norwegian Air Sweden AOC", Origin: flight.Airport{IATA: "VCE"}, Destination: flight.Airport{IATA: "ARN"}},
		Destination:     &flight.Destination{Airport: flight.Airport{IATA: "ARN"}, Source: "adsbdb"},
		Aircraft:        []flight.Aircraft{{Hex: "4aca87", Registration: "SE-RTG", Type: "B38M", Latitude: ptr(59.60828), Longitude: ptr(17.90298), AltitudeFeet: ptr(300.0), GroundSpeed: ptr(125.0), Track: ptr(10.0), VerticalRate: ptr(-640.0), PositionUpdated: &fix, LastContact: &fix}},
		LandingEstimate: &flight.LandingEstimate{Status: "estimated", Phase: "approach", Quality: "rough", DistanceNM: ptr(2.7), TouchdownAt: &eta},
		Arrival:         &flight.ArrivalAssessment{Status: "airborne", Reason: "airborne observation; no landing inferred"},
	}
}

func matchedSwedaviaFixture(at time.Time) flight.Snapshot {
	s := fixture(at)
	day := time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, time.UTC)
	scheduled := day.Add(15 * time.Hour)
	actual := day.Add(14*time.Hour + 59*time.Minute + 53*time.Second)
	arrivalScheduled := day.Add(16*time.Hour + 15*time.Minute)
	s.Query, s.Callsign = "SAS409", "SAS409"
	s.Route = &flight.Route{
		Airline:     "Scandinavian Airlines",
		Origin:      flight.Airport{IATA: "ARN"},
		Destination: flight.Airport{IATA: "CPH"},
	}
	s.Destination = &flight.Destination{Airport: flight.Airport{IATA: "CPH"}, Source: "adsbdb"}
	if len(s.Aircraft) > 0 {
		s.Aircraft[0].Callsign = "SAS409"
		s.Aircraft[0].Type = "A20N"
		s.Aircraft[0].Registration = "SE-ROO"
	}
	if s.LandingEstimate != nil {
		s.LandingEstimate.MinutesRemaining = ptr(2.0)
	}
	s.AirportReport = &flight.AirportReport{
		Source: "Swedavia", Airport: "ARN", Direction: "departures", Date: day.Format("2006-01-02"),
		Match: "matched", NextCheckAt: at.Add(5 * time.Minute),
		Flight: &flight.ScheduledFlight{
			FlightID: "SK409", Callsign: "SAS409", Registration: "SE-ROO",
			Airline: "Scandinavian Airlines",
			Origin:  flight.Airport{IATA: "ARN"}, Destination: flight.Airport{IATA: "CPH"},
			Departure:  flight.FlightTimes{Scheduled: &scheduled, Actual: &actual},
			Arrival:    flight.FlightTimes{Scheduled: &arrivalScheduled},
			StatusCode: "ACT", StatusText: "Active",
			Terminal: "T5", Gate: "E5",
			FetchedAt: at.Add(-5 * time.Second),
		},
	}
	return s
}

func apply(m model, msg tea.Msg) model {
	updated, _ := m.Update(msg)
	return updated.(model)
}

func TestViewsRequestAltScreen(t *testing.T) {
	at := time.Now().UTC()
	nearby := newNearbyModel(nearbyFixture(at), 10*time.Second)
	for _, tc := range []struct {
		name string
		view func() tea.View
	}{
		{"radar", func() tea.View { return newModel(flight.Snapshot{}, 30*time.Second).View() }},
		{"nearby", func() tea.View { return nearby.View() }},
		{"place picker", func() tea.View { return placeModel{places: []flight.Location{{ID: 1}}}.View() }},
		{"browser nearby", func() tea.View {
			return browserModel{nearby: nearby, initial: nearbyFixture(at), interval: 10 * time.Second, generation: 1}.View()
		}},
		{"browser detail", func() tea.View {
			return browserModel{nearby: nearby, detail: newModel(flight.Snapshot{}, 30*time.Second), detailMode: true,
				initial: nearbyFixture(at), interval: 10 * time.Second, generation: 2}.View()
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			view := tc.view()
			if !view.AltScreen {
				t.Fatal("view must request the alternate screen")
			}
		})
	}
}

func TestPaletteSelectsLightDarkFromColorFGBG(t *testing.T) {
	for _, tc := range []struct {
		name, hint, accent string
	}{
		{"light", "0;15", "#007A80"},
		{"dark", "15;0", "#63E6DF"},
		{"deterministic dark fallback", "", "#63E6DF"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("COLORFGBG", tc.hint)
			palette := newPalette()
			if got, want := palette.accent.GetForeground(), lipgloss.Color(tc.accent); got != want {
				t.Fatalf("accent foreground = %v, want %v", got, want)
			}
		})
	}
}

func TestRadarLayoutsFitTerminalAndExposeCoreData(t *testing.T) {
	for _, size := range [][2]int{{140, 40}, {100, 30}, {80, 24}, {60, 24}, {38, 12}, {20, 5}, {1, 1}, {0, 0}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			at := time.Date(2026, 10, 17, 21, 9, 31, 0, time.UTC)
			m := newModel(flight.Snapshot{}, 30*time.Second)
			m = apply(m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			m = apply(m, snapshotMsg(fixture(at)))
			view := ansi.Strip(m.View().Content)
			lines := strings.Split(view, "\n")
			if view != "" && len(lines) > size[1] {
				t.Fatalf("view height %d exceeds %d", len(lines), size[1])
			}
			for _, line := range lines {
				if ansi.StringWidth(line) > size[0] {
					t.Fatalf("line too wide (%d > %d): %q", ansi.StringWidth(line), size[0], line)
				}
			}
			if size[0] >= 80 && size[1] >= 24 {
				for _, want := range []string{"AEROLATCH / TRACK", "NSZ4366", "LIVE", "SE-RTG", "300 ft", "125 kt", "ROUGH TOUCHDOWN", "~21:11 UTC", "2.7 nm · straight line", "FIX ", "CONTACT ", "TRACK ", "RECENT EVENTS", "adsbdb reference", "https://adsb.fi", "REFERENCE ROUTE", "Airport active"} {
					if !strings.Contains(view, want) {
						t.Errorf("missing %q:\n%s", want, view)
					}
				}
				if strings.Contains(view, "ADSB.fi https://") {
					t.Errorf("duplicated provider name and URL:\n%s", view)
				}
				if size[0] == 80 {
					t.Log("\n" + view)
				}
			}
			// Help and scrolling must fit too, including after an extreme scroll.
			m = apply(m, tea.KeyPressMsg{Code: '?', Text: "?"})
			for i := 0; i < 20; i++ {
				m = apply(m, tea.KeyPressMsg{Code: tea.KeyPgDown})
			}
			for _, line := range strings.Split(ansi.Strip(m.View().Content), "\n") {
				if ansi.StringWidth(line) > size[0] {
					t.Fatal("help overflowed terminal width")
				}
			}
		})
	}
}

func TestRadarProviderURLAttributionAndReadableNames(t *testing.T) {
	at := time.Now().UTC()
	s := fixture(at)
	s.Source = "ADSB.lol"
	m := newModel(s, 30*time.Second)
	m = apply(m, snapshotMsg(s))
	for _, size := range [][2]int{{80, 24}, {38, 12}} {
		m = apply(m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		view := ansi.Strip(m.View().Content)
		wantList := []string{"https://www.adsb.lol"}
		if size[0] >= 80 {
			wantList = append(wantList, "adsbdb reference")
		} else {
			wantList = append(wantList, "ADSB.lol")
		}
		for _, want := range wantList {
			if !strings.Contains(view, want) {
				t.Errorf("size %v missing %q:\n%s", size, want, view)
			}
		}
		if strings.Contains(view, "ADSB.lol · https://www.adsb.lol") && size[0] >= 80 {
			t.Errorf("size %v duplicated provider name and URL:\n%s", size, view)
		}
		if strings.Contains(view, "ADSB.lol https://") {
			t.Errorf("size %v duplicated provider name and URL:\n%s", size, view)
		}
		for _, line := range strings.Split(view, "\n") {
			if ansi.StringWidth(line) > size[0] {
				t.Errorf("size %v overflow: %q", size, line)
			}
		}
	}

	withAirport := fixture(at)
	withAirport.Source = "ADSB.lol"
	withAirport.AirportReport = &flight.AirportReport{Source: "Swedavia", Match: "matched", Airport: "ARN", Direction: "arrivals", Date: "2026-12-21"}
	m = newModel(withAirport, 30*time.Second)
	m = apply(m, snapshotMsg(withAirport))
	m = apply(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	view := ansi.Strip(m.View().Content)
	for _, want := range []string{"https://www.swedavia.se · https://www.adsb.lol", "fetched 0s ago", "poll 30s"} {
		if !strings.Contains(view, want) {
			t.Errorf("80-column airport view missing %q:\n%s", want, view)
		}
	}
	for _, line := range strings.Split(view, "\n") {
		if strings.Contains(line, "https://www.swedavia.se · https://www.adsb.lol") {
			if strings.Count(strings.ToLower(line), "adsb.lol") != 1 {
				t.Errorf("80-column airport footer duplicated provider attribution: %q", line)
			}
		}
	}
	help := ansi.Strip(m.help(78))
	if !strings.Contains(help, "AIRPORT REPORT — https://www.swedavia.se") || strings.Contains(help, "Swedavia https://") {
		t.Errorf("80-column airport help attribution is not URL-only:\n%s", help)
	}
	m = apply(m, tea.WindowSizeMsg{Width: 38, Height: 24})
	narrow := ansi.Strip(m.View().Content)
	if !strings.Contains(narrow, "Swedavia · ADSB.lol") || strings.Contains(narrow, "https://") {
		t.Errorf("38-column airport footer should fall back to readable names:\n%s", narrow)
	}
	narrowHelp := ansi.Strip(m.help(36))
	if !strings.Contains(narrowHelp, "AIRPORT REPORT") || !strings.Contains(narrowHelp, "https://www.swedavia.se") {
		t.Errorf("38-column airport help missing complete attribution:\n%s", narrowHelp)
	}
	for _, line := range strings.Split(narrowHelp, "\n") {
		if ansi.StringWidth(line) > 36 {
			t.Errorf("38-column airport help overflow: %q", line)
		}
		if strings.Contains(line, "http") && strings.Contains(line, "…") {
			t.Errorf("38-column airport help truncated a URL: %q", line)
		}
	}

	inspected := fixture(at)
	inspected.Source = "ADSB.fi"
	inspected.AirportReport = nil
	inspected.Inspection = &flight.InspectionInfo{UpdatedAt: at, RouteStatus: "available", SwedaviaStatus: "waiting_for_route"}
	m = newModel(inspected, 30*time.Second)
	m = apply(m, snapshotMsg(inspected))
	m = apply(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	view = ansi.Strip(m.View().Content)
	if !strings.Contains(view, "Swedavia: waiting for route + https://adsb.fi") || strings.Contains(view, "https://www.swedavia.se") {
		t.Errorf("inspection view should keep Swedavia status readable without attributing unused airport data:\n%s", view)
	}
	m = apply(m, tea.WindowSizeMsg{Width: 38, Height: 24})
	narrow = ansi.Strip(m.View().Content)
	if !strings.Contains(narrow, "Swedavia: waiting for route") || strings.Contains(narrow, "https://") {
		t.Errorf("38-column inspection footer should keep readable status without truncating a URL:\n%s", narrow)
	}
	for _, line := range strings.Split(narrow, "\n") {
		if ansi.StringWidth(line) > 38 {
			t.Errorf("38-column inspection overflow: %q", line)
		}
	}
}

func TestInspectionStatusFooterIsWidthAware(t *testing.T) {
	at := time.Date(2026, 12, 27, 15, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		width, height int
		want          string
	}{
		{
			width: 80, height: 24,
			want: "Swedavia: waiting for route + https://adsb.fi · fetched 0s ago · poll 30s",
		},
		{
			width: 38, height: 12,
			want: "Swedavia: waiting for route+ADSB.fi",
		},
		{
			width: 38, height: 24,
			want: "Swedavia: waiting for route+ADSB.fi",
		},
	} {
		t.Run(fmt.Sprintf("%dx%d", tc.width, tc.height), func(t *testing.T) {
			s := fixture(at)
			s.Source = "ADSB.fi"
			s.AirportReport = nil
			s.Inspection = &flight.InspectionInfo{
				UpdatedAt:      at,
				RouteStatus:    "available",
				SwedaviaStatus: "waiting_for_route",
			}
			m := newModel(s, 30*time.Second)
			m = apply(m, tea.WindowSizeMsg{Width: tc.width, Height: tc.height})
			m = apply(m, snapshotMsg(s))
			width := trackContentWidth(tc.width)
			footer := strings.TrimSpace(ansi.Strip(m.footerLine(width)))
			if footer != tc.want {
				t.Fatalf("inspection footer = %q, want %q", footer, tc.want)
			}
			if ansi.StringWidth(footer) > width || strings.Contains(footer, "…") {
				t.Fatalf("inspection footer overflowed or ellipsized: %q", footer)
			}
			if strings.Contains(footer, "ADSB.fi · Swedavia") {
				t.Fatalf("inspection footer duplicated provider attribution: %q", footer)
			}
			if tc.width == 80 {
				if !strings.Contains(footer, "https://adsb.fi") ||
					!strings.Contains(footer, "fetched 0s ago") ||
					!strings.Contains(footer, "poll 30s") ||
					strings.Contains(footer, at.Format("15:04:05")+" UTC") {
					t.Fatalf("80x24 inspection footer lost URL/fetched/poll or kept optional clock: %q", footer)
				}
				if strings.Count(strings.ToLower(footer), "adsb.fi") != 1 {
					t.Fatalf("80x24 inspection footer duplicated provider attribution: %q", footer)
				}
			} else if strings.Contains(footer, "https://") {
				t.Fatalf("38-column inspection footer emitted URLs: %q", footer)
			}
			view := ansi.Strip(m.View().Content)
			assertViewFits(t, view, tc.width, tc.height)
			if !containsTrimmedLine(trimmedViewLines(view), footer) {
				t.Fatalf("rendered view missing inspection footer %q:\n%s", footer, view)
			}
			for _, line := range trimmedViewLines(view) {
				if strings.Contains(line, "Swedavia: waiting for route") && strings.Contains(line, "…") {
					t.Fatalf("rendered inspection footer ellipsized: %q", line)
				}
			}
		})
	}
}

func TestTrackKeysFooterPrioritizesHelpAndQuitAcrossWidthsAndModes(t *testing.T) {
	at := time.Date(2026, 10, 17, 21, 9, 31, 0, time.UTC)
	type mode struct {
		name         string
		canReturn    bool
		recorder     bool
		active       bool
		web          bool
		replay       bool
		finish       bool
		expectedWide string
		expected80   string
	}
	modes := []mode{
		{name: "minimal", expectedWide: "[T] Theme   [?] Help   [q] Quit", expected80: "[m] Map   [T] Theme   [?] Help   [q] Quit"},
		{
			name: "controls inactive", canReturn: true, recorder: true, web: true,
			expectedWide: "[Esc] Nearby   [r] Record   [w] Web   [T] Theme   [?] Help   [q] Quit",
		},
		{
			name: "recording active", canReturn: true, recorder: true, active: true, web: true,
			expectedWide: "[Esc] Nearby   [r] Stop Recording   [w] Web   [T] Theme   [?] Help   [q] Quit",
		},
		{
			name: "replay", canReturn: true, web: true, replay: true,
			expectedWide: "[Esc] Nearby   [T] Theme   [?] Help   [q] Quit",
			expected80:   "[Esc] Nearby   [m] Map   [T] Theme   [?] Help   [q] Quit",
		},
		{
			name: "finished", canReturn: true, web: true, finish: true,
			expectedWide: "[Esc] Nearby   [T] Theme   [?] Help   [q] Quit",
			expected80:   "[Esc] Nearby   [m] Map   [T] Theme   [?] Help   [q] Quit",
		},
	}
	for _, size := range []struct{ width, height int }{{38, 12}, {38, 24}, {60, 18}, {80, 24}, {100, 24}, {120, 32}} {
		for _, tc := range modes {
			t.Run(fmt.Sprintf("%dx%d/%s", size.width, size.height, tc.name), func(t *testing.T) {
				m := newModel(flight.Snapshot{}, 30*time.Second)
				m.canReturn = tc.canReturn
				if tc.recorder {
					m.recorder = &fakeRecorder{}
					m.recording = RecorderStatus{Active: tc.active, Filename: "NSZ4366.ndjson"}
				}
				if tc.web {
					m.web = &fakeWebLauncher{url: "http://127.0.0.1:4321/s/session/"}
				}
				m.replay = tc.replay
				m = apply(m, tea.WindowSizeMsg{Width: size.width, Height: size.height})
				m = apply(m, snapshotMsg(fixture(at)))
				if tc.finish {
					m = apply(m, doneMsg{})
				}
				raw := m.View().Content
				view := ansi.Strip(raw)
				assertViewFits(t, view, size.width, size.height)
				rawLines := strings.Split(raw, "\n")
				rawKeys := rawLines[len(rawLines)-1]
				if ansi.StringWidth(rawKeys) > size.width || strings.Contains(ansi.Strip(rawKeys), "…") {
					t.Fatalf("keys line overflowed or ellipsized: %q", ansi.Strip(rawKeys))
				}
				keys := strings.TrimSpace(ansi.Strip(rawKeys))
				for _, want := range []string{"[?] Help", "[q] Quit"} {
					if !strings.Contains(keys, want) {
						t.Fatalf("keys line missing %q: %q\n%s", want, keys, view)
					}
				}
				width := trackContentWidth(size.width)
				available := m.viewAvailableBody()
				scrolled := len(m.trackBodyLines(width, available)) > available
				if scrolled && !strings.Contains(keys, "[1–") {
					// At the 38-column minimum, detail Esc takes priority over
					// secondary scroll range metadata.
					if size.width != 38 || !strings.Contains(keys, "[Esc] Nearby") {
						t.Fatalf("scrolled keys line lost range indicator: %q\n%s", keys, view)
					}
				}
				expectedWide := tc.expectedWide
				if size.width >= 90 {
					expectedWide = strings.Replace(expectedWide, "[T] Theme", "[m] Map   [T] Theme", 1)
				} else if size.width >= 80 && tc.expected80 != "" {
					expectedWide = tc.expected80
				}
				if width >= 78 && !scrolled && keys != expectedWide {
					t.Fatalf("wide keys line changed: %q, want %q", keys, expectedWide)
				}
				if size.width == 38 && size.height == 24 && !scrolled && tc.name == "controls inactive" {
					if keys != "[Esc] Nearby   [?] Help   [q] Quit" {
						t.Fatalf("narrow controls priority wrong: %q", keys)
					}
				}
			})
		}
	}
}

func TestCompactSwedaviaAirportLinePrioritizesMovementTime(t *testing.T) {
	at := time.Date(2026, 12, 27, 15, 0, 0, 0, time.UTC)
	day := time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
	actual := day.Add(14*time.Hour + 59*time.Minute + 53*time.Second)
	estimated := day.Add(15*time.Hour + 7*time.Minute)
	type compactCase struct {
		name   string
		mutate func(*flight.Snapshot)
		wants  map[int]string // content width -> expected compact line
	}
	cases := []compactCase{
		{
			name: "departure actual",
			wants: map[int]string{
				36: "Departed 14:59:53 UTC",
				58: "Scheduled 15:00 UTC · Departed 14:59:53 UTC",
				78: "Scheduled 15:00 UTC · Departed 14:59:53 UTC · Departure terminal T5 · Gate E5",
			},
		},
		{
			name: "departure estimated",
			mutate: func(s *flight.Snapshot) {
				s.AirportReport.Flight.Departure.Actual = nil
				s.AirportReport.Flight.Departure.Estimated = &estimated
			},
			wants: map[int]string{
				36: "Estimated 15:07 UTC",
				58: "Scheduled 15:00 UTC · Estimated 15:07 UTC",
				78: "Scheduled 15:00 UTC · Estimated 15:07 UTC · Departure terminal T5 · Gate E5",
			},
		},
		{
			name: "arrival actual",
			mutate: func(s *flight.Snapshot) {
				s.AirportReport.Airport = "CPH"
				s.AirportReport.Direction = "arrivals"
				f := s.AirportReport.Flight
				f.Departure = flight.FlightTimes{}
				f.Arrival = flight.FlightTimes{
					Scheduled: ptr(day.Add(15 * time.Hour)),
					Actual:    &actual,
				}
			},
			wants: map[int]string{
				36: "Arrived 14:59:53 UTC",
				58: "Scheduled 15:00 UTC · Arrived 14:59:53 UTC",
				78: "Scheduled 15:00 UTC · Arrived 14:59:53 UTC · Arrival terminal T5 · Gate E5",
			},
		},
		{
			name: "actual absent",
			mutate: func(s *flight.Snapshot) {
				s.AirportReport.Flight.Departure.Actual = nil
			},
			wants: map[int]string{
				36: "Scheduled 15:00 UTC",
				58: "Scheduled 15:00 UTC · Departure terminal T5 · Gate E5",
				78: "Scheduled 15:00 UTC · Departure terminal T5 · Gate E5",
			},
		},
	}
	for _, tc := range cases {
		for _, size := range []struct{ width, height int }{{38, 12}, {38, 24}, {60, 18}, {80, 24}} {
			t.Run(fmt.Sprintf("%s/%dx%d", tc.name, size.width, size.height), func(t *testing.T) {
				s := matchedSwedaviaFixture(at)
				if tc.mutate != nil {
					tc.mutate(&s)
				}
				m := newModel(s, 30*time.Second)
				m = apply(m, tea.WindowSizeMsg{Width: size.width, Height: size.height})
				m = apply(m, snapshotMsg(s))
				width := trackContentWidth(size.width)
				lines := m.airportHeaderLines(width)
				if len(lines) != 1 {
					t.Fatalf("compact airport header lines = %d, want 1", len(lines))
				}
				got := strings.TrimSpace(ansi.Strip(lines[0]))
				want := tc.wants[width]
				if got != want {
					t.Fatalf("compact airport line = %q, want %q", got, want)
				}
				if ansi.StringWidth(lines[0]) > width || strings.Contains(got, "…") {
					t.Fatalf("compact airport line overflowed or ellipsized: %q", got)
				}
				view := ansi.Strip(m.View().Content)
				assertViewFits(t, view, size.width, size.height)
				if !containsTrimmedLine(trimmedViewLines(view), want) {
					t.Fatalf("rendered view missing compact airport line %q:\n%s", want, view)
				}
			})
		}
	}
}

func TestTrackFooterPreservesSpecialStateSemantics(t *testing.T) {
	at := time.Date(2026, 12, 27, 15, 0, 0, 0, time.UTC)
	footer := func(t *testing.T, m model, width int) string {
		t.Helper()
		return strings.TrimSpace(ansi.Strip(m.footerLine(width)))
	}
	t.Run("retry", func(t *testing.T) {
		s := fixture(at)
		s.Status, s.Error = "retrying", "rate limited"
		s.RetryAt = ptr(at.Add(5 * time.Second))
		m := newModel(s, 30*time.Second)
		m = apply(m, snapshotMsg(s))
		got := footer(t, m, 200)
		if !strings.Contains(got, "ADSB.fi · https://adsb.fi · retry 15:00:05Z") {
			t.Fatalf("retry footer = %q", got)
		}
	})
	t.Run("waiting for provider", func(t *testing.T) {
		s := fixture(at)
		s.Inspection = &flight.InspectionInfo{
			UpdatedAt: at, RouteStatus: "available", SwedaviaStatus: "waiting_for_route",
			RequestState: "waiting", WaitUntil: ptr(at.Add(5 * time.Second)),
		}
		m := newModel(s, 30*time.Second)
		m = apply(m, snapshotMsg(s))
		got := footer(t, m, 200)
		if !strings.Contains(got, " · Waiting for provider: 5s   [Esc] Nearby   [q] Quit") {
			t.Fatalf("waiting footer = %q", got)
		}
	})
	t.Run("fetching", func(t *testing.T) {
		s := fixture(at)
		s.Inspection = &flight.InspectionInfo{
			UpdatedAt: at, RouteStatus: "available", SwedaviaStatus: "waiting_for_route",
			RequestState: "fetching", RequestStartedAt: &at,
		}
		m := newModel(s, 30*time.Second)
		m = apply(m, snapshotMsg(s))
		got := footer(t, m, 200)
		if !strings.Contains(got, " · Fetching aircraft… 0s") {
			t.Fatalf("fetching footer = %q", got)
		}
	})
	t.Run("finished", func(t *testing.T) {
		m := newModel(fixture(at), 30*time.Second)
		m = apply(m, snapshotMsg(fixture(at)))
		m = apply(m, doneMsg{})
		got := footer(t, m, 200)
		if !strings.Contains(got, "ADSB.fi · https://adsb.fi · TRACKING STOPPED   [q] Quit") {
			t.Fatalf("finished footer = %q", got)
		}
	})
}

func TestNormalFooterDeduplicatesProviderAndPreservesNarrowFallback(t *testing.T) {
	at := time.Date(2026, 12, 27, 15, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		source, domain string
		wants          map[int]string
	}{
		{
			source: "ADSB.fi",
			domain: "adsb.fi",
			wants: map[int]string{
				36:  "ADSB.fi · https://adsb.fi",
				58:  "https://adsb.fi · 15:00:00 UTC · fetched 0s ago · poll 30s",
				78:  "https://adsb.fi · 15:00:00 UTC · fetched 0s ago · poll 30s",
				118: "https://adsb.fi · 15:00:00 UTC · fetched 0s ago · poll 30s",
			},
		},
		{
			source: "ADSB.lol",
			domain: "adsb.lol",
			wants: map[int]string{
				36:  "ADSB.lol · https://www.adsb.lol",
				58:  "https://www.adsb.lol · fetched 0s ago · poll 30s",
				78:  "https://www.adsb.lol · 15:00:00 UTC · fetched 0s ago · poll 30s",
				118: "https://www.adsb.lol · 15:00:00 UTC · fetched 0s ago · poll 30s",
			},
		},
	} {
		for _, size := range []struct{ width, height int }{{38, 12}, {38, 24}, {60, 18}, {80, 24}, {120, 32}} {
			t.Run(fmt.Sprintf("%s/%dx%d", tc.source, size.width, size.height), func(t *testing.T) {
				s := fixture(at)
				s.Source = tc.source
				m := newModel(s, 30*time.Second)
				m = apply(m, tea.WindowSizeMsg{Width: size.width, Height: size.height})
				m = apply(m, snapshotMsg(s))
				width := viewportWidth(size.width)
				footer := strings.TrimSpace(ansi.Strip(m.footerLine(width)))
				want := tc.wants[width]
				if footer != want {
					t.Fatalf("normal footer = %q, want %q", footer, want)
				}
				if strings.Contains(footer, "…") || ansi.StringWidth(footer) > width {
					t.Fatalf("normal footer overflowed or ellipsized: %q", footer)
				}
				if width >= 58 && strings.Count(strings.ToLower(footer), tc.domain) != 1 {
					t.Fatalf("normal footer duplicated provider attribution: %q", footer)
				}
				view := ansi.Strip(m.View().Content)
				assertViewFits(t, view, size.width, size.height)
				if !containsTrimmedLine(trimmedViewLines(view), footer) {
					t.Fatalf("rendered view missing footer %q:\n%s", footer, view)
				}
			})
		}
	}
}

func TestAirportReportFooterResponsiveAttribution(t *testing.T) {
	at := time.Date(2026, 12, 27, 15, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		source, domain string
		wants          map[int]string
	}{
		{
			source: "ADSB.fi",
			domain: "adsb.fi",
			wants: map[int]string{
				36:  "Swedavia · ADSB.fi",
				58:  "Swedavia · ADSB.fi · fetched 0s ago · poll 30s",
				78:  "https://www.swedavia.se · https://adsb.fi · fetched 0s ago · poll 30s",
				118: "https://www.swedavia.se · https://adsb.fi · 15:00:00 UTC · fetched 0s ago · poll 30s",
			},
		},
		{
			source: "ADSB.lol",
			domain: "adsb.lol",
			wants: map[int]string{
				36:  "Swedavia · ADSB.lol",
				58:  "Swedavia · ADSB.lol · fetched 0s ago · poll 30s",
				78:  "https://www.swedavia.se · https://www.adsb.lol · fetched 0s ago · poll 30s",
				118: "https://www.swedavia.se · https://www.adsb.lol · 15:00:00 UTC · fetched 0s ago · poll 30s",
			},
		},
	} {
		for _, size := range []struct{ width, height int }{{38, 12}, {38, 24}, {60, 18}, {80, 24}, {120, 32}} {
			t.Run(fmt.Sprintf("%s/%dx%d", tc.source, size.width, size.height), func(t *testing.T) {
				s := fixture(at)
				s.Source = tc.source
				s.AirportReport = &flight.AirportReport{Source: "Swedavia", Match: "matched", Airport: "ARN", Direction: "arrivals", Date: "2026-12-21"}
				m := newModel(s, 30*time.Second)
				m = apply(m, tea.WindowSizeMsg{Width: size.width, Height: size.height})
				m = apply(m, snapshotMsg(s))
				width := viewportWidth(size.width)
				footer := strings.TrimSpace(ansi.Strip(m.footerLine(width)))
				want := tc.wants[width]
				if footer != want {
					t.Fatalf("airport footer = %q, want %q", footer, want)
				}
				if strings.Contains(footer, "…") || ansi.StringWidth(footer) > width {
					t.Fatalf("airport footer overflowed or ellipsized: %q", footer)
				}
				if strings.Count(strings.ToLower(footer), tc.domain) != 1 {
					t.Fatalf("airport footer duplicated provider attribution: %q", footer)
				}
				if width >= 58 {
					for _, wantPart := range []string{"fetched 0s ago", "poll 30s"} {
						if !strings.Contains(footer, wantPart) {
							t.Fatalf("airport footer missing %q: %q", wantPart, footer)
						}
					}
				}
				if width == 78 && !strings.Contains(footer, "https://www.swedavia.se") {
					t.Fatalf("airport footer lost mandatory Swedavia URL: %q", footer)
				}
				if width == 36 && strings.Contains(footer, "https://") {
					t.Fatalf("38-column airport footer emitted URLs: %q", footer)
				}
				view := ansi.Strip(m.View().Content)
				assertViewFits(t, view, size.width, size.height)
				if !containsTrimmedLine(trimmedViewLines(view), footer) {
					t.Fatalf("rendered view missing airport footer %q:\n%s", footer, view)
				}
			})
		}
	}
}

func TestFreshnessAndExpiredETAUpdateWithoutAnotherPoll(t *testing.T) {
	at := time.Now().UTC()
	m := newModel(flight.Snapshot{}, 30*time.Second)
	s := fixture(at)
	s.LandingEstimate.TouchdownAt = ptr(at.Add(5 * time.Second))
	m = apply(m, snapshotMsg(s))
	if m.state() != "LIVE" {
		t.Fatalf("unexpected state %s", m.state())
	}
	m = apply(m, tickMsg(at.Add(10*time.Second)))
	if !strings.Contains(ansi.Strip(m.View().Content), "awaiting fresh fix") {
		t.Fatal("expired ETA remained on screen as a current estimate")
	}
	m = apply(m, tickMsg(at.Add(100*time.Second)))
	if m.state() != "STALE" || !strings.Contains(ansi.Strip(m.View().Content), "STALE") {
		t.Fatal("local ticking failed to mark the data stale")
	}
	if !strings.Contains(ansi.Strip(m.View().Content), "Last phase: approach") || !strings.Contains(ansi.Strip(m.View().Content), "Last report: AIRBORNE") {
		t.Fatal("stale phase/airborne reports must not be presented as current")
	}
	if len(m.points) != 1 {
		t.Fatal("clock ticks created fake observations")
	}
}

func TestTrendIdentityCachedFixesMissingValuesAndGaps(t *testing.T) {
	at := time.Now().UTC()
	m := newModel(flight.Snapshot{}, 30*time.Second)
	s := fixture(at)
	m = apply(m, snapshotMsg(s))
	s.CheckedAt = at.Add(30 * time.Second)
	m = apply(m, snapshotMsg(s))
	if len(m.points) != 1 {
		t.Fatal("cached fix created another trend point")
	}
	next := fixture(at.Add(60 * time.Second))
	next.Aircraft[0].AltitudeFeet, next.Aircraft[0].GroundSpeed = ptr(0.0), nil
	m = apply(m, snapshotMsg(next))
	if len(m.points) != 2 || m.points[1].altitude == nil || *m.points[1].altitude != 0 || m.points[1].speed != nil {
		t.Fatal("known zero or missing speed was lost")
	}
	lost := flight.Snapshot{CheckedAt: at.Add(90 * time.Second), Status: "not_visible", Source: "ADSB.fi", LastObserved: next.Aircraft}
	m = apply(m, snapshotMsg(lost))
	lost.CheckedAt = at.Add(120 * time.Second)
	m = apply(m, snapshotMsg(lost))
	if len(m.points) != 3 || !m.points[2].gap {
		t.Fatal("coverage gap should be represented once")
	}
	if !strings.Contains(ansi.Strip(m.View().Content), "NOT CURRENT") {
		t.Fatal("retained observations were not clearly labeled")
	}
	if chart := sparkline(m.points, 20, false); chart != "▄··" {
		t.Fatalf("missing speed/gap became a fake number: %q", chart)
	}
	newAircraft := fixture(at.Add(150 * time.Second))
	newAircraft.Aircraft[0].Hex = "abc001"
	newAircraft.LandingEstimate = nil
	m = apply(m, snapshotMsg(newAircraft))
	if len(m.points) != 1 || m.hex != "abc001" || m.lastPhase != "" {
		t.Fatal("trend history leaked between aircraft identities")
	}
	newAircraft.Aircraft = append(newAircraft.Aircraft, newAircraft.Aircraft[0])
	newAircraft.Status = "multiple_matches"
	m = apply(m, snapshotMsg(newAircraft))
	if len(m.points) != 0 || m.state() != "AMBIGUOUS" {
		t.Fatal("ambiguous aircraft must not be selected for charting")
	}
}

func TestOutOfOrderFixesAndStaleFixesDoNotExtendTrends(t *testing.T) {
	at := time.Now().UTC()
	m := newModel(flight.Snapshot{}, 30*time.Second)
	m = apply(m, snapshotMsg(fixture(at)))
	old := fixture(at.Add(-30 * time.Second))
	old.CheckedAt = at.Add(30 * time.Second)
	m = apply(m, snapshotMsg(old))
	if len(m.points) != 1 {
		t.Fatal("out-of-order fix extended the chart")
	}
	old.CheckedAt = at.Add(3 * time.Minute)
	m = apply(m, snapshotMsg(old))
	if len(m.points) != 2 || !m.points[1].gap {
		t.Fatal("stale observation was plotted as current")
	}
}

func TestSparklineHandlesNegativeAltitudesAndFlatZeros(t *testing.T) {
	points := []trendPoint{{altitude: ptr(300.0)}, {altitude: ptr(-75.0)}, {altitude: ptr(-175.0)}}
	if got := sparkline(points, 20, true); got != "█▂▁" {
		t.Errorf("negative barometric altitudes plotted incorrectly: %q", got)
	}
	if got := sparkline([]trendPoint{{speed: ptr(0.0)}, {speed: ptr(0.0)}}, 20, false); got != "▄▄" {
		t.Errorf("zero-speed series is incorrect: %q", got)
	}
}

func TestEventsAreBoundedDeduplicatedAndScrollable(t *testing.T) {
	at := time.Now().UTC()
	m := newModel(flight.Snapshot{}, 30*time.Second)
	s := fixture(at)
	m = apply(m, snapshotMsg(s))
	count := len(m.events)
	for i := 0; i < 10; i++ {
		m = apply(m, snapshotMsg(s))
	}
	if len(m.events) != count {
		t.Fatal("identical polls duplicated transition events")
	}
	s.Status, s.Aircraft = "not_visible", nil
	s.Arrival = &flight.ArrivalAssessment{Status: "possible_landing", Reason: "low approach followed by coverage loss"}
	m = apply(m, snapshotMsg(s))
	if !strings.Contains(m.events[0].text, "possible landing") {
		t.Fatalf("arrival transition missing: %+v", m.events)
	}
	for i := 0; i < 150; i++ {
		m.addEvent(fmt.Sprintf("Event %d", i))
	}
	if len(m.events) != 100 {
		t.Fatal("event log grew without a bound")
	}
	m = apply(m, tea.KeyPressMsg{Code: tea.KeyUp})
	if m.eventOffset != 1 {
		t.Fatal("older-event scroll failed")
	}
	m = apply(m, tea.KeyPressMsg{Code: tea.KeyDown})
	if m.eventOffset != 0 {
		t.Fatal("newer-event scroll failed")
	}
	m = apply(m, tea.KeyPressMsg{Code: tea.KeyPgDown})
	if m.bodyOffset == 0 {
		t.Fatal("panel scrolling failed")
	}
	m = apply(m, tea.KeyPressMsg{Code: tea.KeyHome})
	if m.bodyOffset != 0 || m.eventOffset != 0 {
		t.Fatal("home did not reset scrolling")
	}
}

func TestArrivalEvidenceAndProviderErrorsInHelp(t *testing.T) {
	at := time.Now().UTC()
	m := newModel(flight.Snapshot{}, 30*time.Second)
	s := fixture(at)
	s.Status, s.Aircraft, s.Error = "retrying", nil, "ADSB.fi: rate limit reached (HTTP 429)"
	s.Arrival = &flight.ArrivalAssessment{Status: "possible_landing", Historical: true, Reason: "previous landing inference retained; live lookup failed", Approach: &flight.ApproachEvidence{LastPositionAt: at.Add(-3 * time.Minute), ObservationCount: 3}}
	m = apply(m, snapshotMsg(s))
	m = apply(m, tea.KeyPressMsg{Code: '?', Text: "?"})
	text := ansi.Strip(m.help(100))
	for _, want := range []string{"rate limit", "previous landing inference retained", "Last approach position:", "historical"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing detail %q: %s", want, text)
		}
	}
	if m.state() != "RETRYING" {
		t.Fatal("retry status was not shown")
	}
	m = apply(m, doneMsg{err: errors.New("forbidden")})
	if m.state() != "STOPPED" {
		t.Fatal("fatal tracker termination was not shown")
	}
	for _, key := range []tea.KeyPressMsg{{Code: 'q', Text: "q"}, {Code: 'c', Mod: tea.ModCtrl}} {
		_, cmd := m.Update(key)
		if cmd == nil {
			t.Fatal("exit key did not produce a command")
		}
		if _, ok := cmd().(tea.QuitMsg); !ok {
			t.Fatal("exit key did not request a clean exit")
		}
	}
}

func TestProviderStringsCannotInjectTerminalControls(t *testing.T) {
	if got := clean("flight\x1b[2J\n\tname"); got != "flight  name" {
		t.Fatalf("control characters leaked: %q", got)
	}
}

func TestNavigationSummaryAndEvidenceDetails(t *testing.T) {
	at := time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC)
	s := fixture(at)
	s.Aircraft[0].Navigation = &flight.NavigationIntegrity{
		NIC: ptr(8), RadiusM: ptr(186), NACp: ptr(9), SIL: ptr(3), SILType: "perhour",
		ADSBVersion: ptr(2), ReportType: "adsb_icao\x1b[2J", MLATFields: []string{"gs"}, TISBFields: []string{"track"},
	}
	m := newModel(flight.Snapshot{}, 30*time.Second)
	m = apply(m, tea.WindowSizeMsg{Width: 38, Height: 24})
	m = apply(m, snapshotMsg(s))
	view := ansi.Strip(m.View().Content)
	for _, want := range []string{"NAV NIC 8", "Rc 186 m", "NACp 9"} {
		if !strings.Contains(view, want) {
			t.Errorf("compact view missing %q:\n%s", want, view)
		}
	}
	for _, line := range strings.Split(view, "\n") {
		if ansi.StringWidth(line) > 38 {
			t.Fatal("navigation summary overflowed terminal width")
		}
	}
	help := m.help(100)
	for _, want := range []string{"FEED NAVIGATION", "SIL: 3", "SIL basis: perhour", "ADS-B version: 2", "Report type: adsb_icao", "MLAT fields: gs", "TIS-B fields: track", "no separate field timestamps"} {
		if !strings.Contains(ansi.Strip(help), want) {
			t.Errorf("evidence details missing %q:\n%s", want, help)
		}
	}
	if strings.Contains(help, "\x1b[2J") {
		t.Fatal("navigation metadata injected a terminal control")
	}
	m = apply(m, tickMsg(at.Add(100*time.Second)))
	if !strings.Contains(m.help(100), "FEED NAVIGATION / STALE FIX") {
		t.Fatal("stale navigation metadata was not labelled")
	}
	s.Status, s.LastObserved, s.Aircraft = "not_visible", s.Aircraft, nil
	m = apply(m, snapshotMsg(s))
	if !strings.Contains(m.help(100), "FEED NAVIGATION / LAST OBSERVATION") {
		t.Fatal("retained navigation metadata was not labelled")
	}
}

func calculatedFixtures(base time.Time) []flight.Snapshot {
	var processor kinematics.Processor
	var frames []flight.Snapshot
	for i := 0; i < 3; i++ {
		at := base.Add(time.Duration(i) * 30 * time.Second)
		s := fixture(at)
		s.Aircraft[0].GroundSpeed, s.Aircraft[0].Track, s.Aircraft[0].VerticalRate = nil, nil, nil
		s.Aircraft[0].Latitude, s.Aircraft[0].Longitude, s.Aircraft[0].AltitudeFeet = ptr(0.0), ptr(float64(i)*0.02), ptr(10000-float64(i)*500)
		s.Aircraft[0].OnGround = ptr(false)
		s.Aircraft[0].PositionUpdated, s.Aircraft[0].LastContact = &at, &at
		s.Aircraft = processor.Update(at, s.Aircraft)
		frames = append(frames, s)
	}
	return frames
}

func TestCalculatedTelemetryLabelsChartsAndDetails(t *testing.T) {
	base := time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC)
	m := newModel(flight.Snapshot{}, 30*time.Second)
	for _, s := range calculatedFixtures(base) {
		m = apply(m, snapshotMsg(s))
	}
	for _, size := range [][2]int{{80, 24}, {60, 24}, {110, 32}} {
		m = apply(m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		view := ansi.Strip(m.View().Content)
		for _, want := range []string{"~144 kt", "~90°", "~-1,000 ft/min", "SPD~", "~ calc"} {
			if !strings.Contains(view, want) {
				t.Errorf("size %v missing %q:\n%s", size, want, view)
			}
		}
		for _, line := range strings.Split(view, "\n") {
			if ansi.StringWidth(line) > size[0] {
				t.Fatal("calculated telemetry overflowed terminal width")
			}
		}
	}
	help := ansi.Strip(m.help(110))
	for _, want := range []string{"MEASUREMENT SOURCES", "3 samples", "least_squares_barometric_altitude_trend", "2026-10-20T12:01:00Z"} {
		if !strings.Contains(help, want) {
			t.Errorf("missing provenance detail %q:\n%s", want, help)
		}
	}
	a := m.snapshot.Aircraft[0]
	if a.GroundSpeed != nil || a.Track != nil || a.VerticalRate != nil {
		t.Fatal("dashboard mutated the raw feed values")
	}
}

func TestAirportReportedLandingIsSeparateFromAircraftInference(t *testing.T) {
	at := time.Now().UTC()
	actual := at.Add(-time.Hour)
	s := flight.Snapshot{Query: "D82602", Callsign: "NSZ2602", Source: "ADSB.fi", Status: "reported_landed", CheckedAt: at, Aircraft: []flight.Aircraft{}, Arrival: &flight.ArrivalAssessment{Status: "unknown"}, AirportReport: &flight.AirportReport{Source: "Swedavia", Match: "matched", Direction: "arrivals", Flight: &flight.ScheduledFlight{FlightID: "D82602", Airline: "Norwegian", Origin: flight.Airport{IATA: "HEL"}, Destination: flight.Airport{IATA: "ARN"}, StatusCode: "LAN", Arrival: flight.FlightTimes{Actual: &actual}, FetchedAt: at}}}
	m := newModel(s, 30*time.Second)
	m = apply(m, snapshotMsg(s))
	view := ansi.Strip(m.View().Content)
	arrived := "Arrived " + actual.UTC().Format("15:04:05") + " UTC"
	for _, want := range []string{"AIRPORT ROUTE · SWEDAVIA", "NSZ2602 · D82602", "HEL", "ARN", arrived, "Airport: LANDED (Swedavia)", "Inferred: UNKNOWN", "https://www.swedavia.se · https://adsb.fi"} {
		if !strings.Contains(view, want) {
			t.Errorf("missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "AIRPORT ROUTE · SWEDAVIA  ·  Swedavia") || strings.Contains(view, "Arrival actual:") {
		t.Errorf("duplicated or legacy primary airport time:\n%s", view)
	}
	if strings.Contains(view, "Swedavia https://") {
		t.Errorf("duplicated provider name and URL:\n%s", view)
	}
	help := ansi.Strip(m.help(110))
	for _, want := range []string{"AIRPORT REPORT — https://www.swedavia.se", "Airline: Norwegian", "Arrival reported actual: " + actual.UTC().Format(time.RFC3339)} {
		if !strings.Contains(help, want) {
			t.Errorf("help missing %q:\n%s", want, help)
		}
	}
	if strings.Contains(help, "Swedavia https://") {
		t.Errorf("airport help attribution is not URL-only:\n%s", help)
	}
	if strings.Contains(view, "● LIVE") || len(m.points) != 0 {
		t.Fatal("airport report created a live aircraft observation")
	}
	s.Status = "not_visible"
	s.AirportReport.Stale = true
	s.AirportReport.Match = "unavailable"
	m = apply(m, snapshotMsg(s))
	staleView := ansi.Strip(m.View().Content)
	if !strings.Contains(staleView, "Last airport: LANDED") {
		t.Fatal("stale airport status was presented as current")
	}
	for _, wrong := range []string{"AIRPORT ROUTE · SWEDAVIA", arrived, "NSZ2602 · D82602"} {
		if strings.Contains(staleView, wrong) {
			t.Errorf("stale or unmatched airport report showed matched Swedish block %q:\n%s", wrong, staleView)
		}
	}
}

func trimmedViewLines(view string) []string {
	lines := strings.Split(view, "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	return lines
}

func assertViewFits(t *testing.T, view string, width, height int) {
	t.Helper()
	lines := strings.Split(view, "\n")
	if len(lines) > height {
		t.Fatalf("view height %d exceeds %d:\n%s", len(lines), height, view)
	}
	for _, line := range lines {
		if ansi.StringWidth(line) > width {
			t.Fatalf("view overflow (%d > %d): %q", ansi.StringWidth(line), width, line)
		}
	}
}

func containsTrimmedLine(lines []string, want string) bool {
	for _, line := range lines {
		if line == want {
			return true
		}
	}
	return false
}

func TestMatchedSwedaviaDepartureBlock(t *testing.T) {
	at := time.Date(2026, 12, 27, 15, 0, 0, 0, time.UTC)
	s := matchedSwedaviaFixture(at)
	m := newModel(s, 30*time.Second)
	m = apply(m, tea.WindowSizeMsg{Width: 120, Height: 32})
	m = apply(m, snapshotMsg(s))
	view := ansi.Strip(m.View().Content)
	assertViewFits(t, view, 120, 32)
	lines := trimmedViewLines(view)

	routeHeader := -1
	for i, line := range lines {
		if line == "AIRPORT ROUTE · SWEDAVIA" {
			routeHeader = i
			break
		}
	}
	if routeHeader < 0 {
		t.Fatalf("missing matched Swedavia route label:\n%s", view)
	}
	routeLine := lines[routeHeader+1]
	if !strings.Contains(routeLine, "ARN") || !strings.Contains(routeLine, "CPH") || !strings.Contains(routeLine, "→") {
		t.Fatalf("route line did not show ARN to CPH: %q", routeLine)
	}
	if strings.Contains(routeLine, "Swedavia") || strings.Contains(routeLine, "ref ") {
		t.Fatalf("matched Swedavia route line had duplicated suffix: %q", routeLine)
	}
	airportLines := []string{
		"Scheduled 15:00 UTC",
		"Departed 14:59:53 UTC",
		"Departure terminal T5 · Gate E5",
	}
	for i, want := range airportLines {
		if got := lines[routeHeader+2+i]; got != want {
			t.Errorf("airport line %d = %q, want %q", i+1, got, want)
		}
	}
	if got := lines[routeHeader+5]; got != "" {
		t.Errorf("expected one blank line after airport block, got %q", got)
	}
	if !containsTrimmedLine(lines, "SAS409 · SK409  A20N · SE-ROO") {
		t.Errorf("matched identity line missing:\n%s", view)
	}
	if !containsTrimmedLine(lines, "Scandinavian Airlines") {
		t.Errorf("matched airline line missing:\n%s", view)
	}
	for _, want := range []string{"~15:02 UTC", "~2 min · 2.7 nm · straight line"} {
		if !strings.Contains(view, want) {
			t.Errorf("touchdown content missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "Departed 14:59:53 UTC · ~15:02 UTC") {
		t.Fatal("airport-reported time was merged with inferred touchdown")
	}
	arrival := lines[0]
	for _, line := range lines {
		if strings.HasPrefix(line, "ARRIVAL ") {
			arrival = line
			break
		}
	}
	if arrival != "ARRIVAL Airport: ACTIVE (Swedavia) · Phase: approach · Inferred: AIRBORNE" {
		t.Errorf("unexpected ARRIVAL summary: %q", arrival)
	}

	firstMetric, lastMetric := -1, -1
	for i, line := range lines {
		if firstMetric < 0 && strings.Contains(line, "ALTITUDE") {
			firstMetric = i
		}
		if strings.Contains(line, "~2 min · 2.7 nm · straight line") {
			lastMetric = i
		}
	}
	if firstMetric < 0 || lastMetric < 0 {
		t.Fatalf("metric content missing:\n%s", view)
	}
	above, below := countBlankLinesBefore(lines, firstMetric), countBlankLinesAfter(lines, lastMetric)
	if above != 2 || below != 2 {
		t.Errorf("matched block unbalanced metric spacing: above=%d below=%d:\n%s", above, below, view)
	}

	help := ansi.Strip(m.help(110))
	for _, want := range []string{
		"Airline: Scandinavian Airlines",
		"Departure scheduled: 2026-12-27T15:00:00Z",
		"Departure reported actual: 2026-12-27T14:59:53Z",
		"Terminal: T5 · Gate: E5",
		"Airport: ACTIVE (Swedavia) · Departure actual: 14:59:53Z · Inferred: AIRBORNE",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("help lost full airport evidence %q:\n%s", want, help)
		}
	}
}

func TestMatchedSwedaviaArrivalBlock(t *testing.T) {
	at := time.Date(2026, 12, 27, 15, 0, 0, 0, time.UTC)
	s := matchedSwedaviaFixture(at)
	day := time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, time.UTC)
	scheduled := day.Add(15 * time.Hour)
	actual := day.Add(14*time.Hour + 59*time.Minute + 53*time.Second)
	s.AirportReport.Airport = "CPH"
	s.AirportReport.Direction = "arrivals"
	f := s.AirportReport.Flight
	f.Departure = flight.FlightTimes{}
	f.Arrival = flight.FlightTimes{Scheduled: &scheduled, Actual: &actual}
	f.StatusCode = "LAN"
	f.StatusText = "Landed"

	m := newModel(s, 30*time.Second)
	m = apply(m, tea.WindowSizeMsg{Width: 120, Height: 32})
	m = apply(m, snapshotMsg(s))
	view := ansi.Strip(m.View().Content)
	assertViewFits(t, view, 120, 32)
	lines := trimmedViewLines(view)
	routeHeader := -1
	for i, line := range lines {
		if line == "AIRPORT ROUTE · SWEDAVIA" {
			routeHeader = i
			break
		}
	}
	if routeHeader < 0 {
		t.Fatalf("missing arrival route label:\n%s", view)
	}
	for i, want := range []string{
		"Scheduled 15:00 UTC",
		"Arrived 14:59:53 UTC",
		"Arrival terminal T5 · Gate E5",
	} {
		if got := lines[routeHeader+2+i]; got != want {
			t.Errorf("arrival line %d = %q, want %q", i+1, got, want)
		}
	}
	for _, forbidden := range []string{"Departed", "Departure terminal", "Arrival sched:", "Arrival actual:"} {
		if strings.Contains(view, forbidden) {
			t.Errorf("arrival view contained departure/legacy text %q:\n%s", forbidden, view)
		}
	}
	if !containsTrimmedLine(lines, "ARRIVAL Airport: LANDED (Swedavia) · Phase: approach · Inferred: AIRBORNE") {
		t.Errorf("arrival summary did not adapt airport status:\n%s", view)
	}
}

func TestMatchedSwedaviaAirlinePrecedence(t *testing.T) {
	at := time.Date(2026, 12, 27, 15, 0, 0, 0, time.UTC)
	cases := []struct {
		name         string
		route        string
		report       string
		missingRoute bool
		want         string
	}{
		{name: "airport airline overrides route", route: "Route Air", report: "Airport Air", want: "Airport Air"},
		{name: "route airline fallback", route: "Route Air", report: "", want: "Route Air"},
		{name: "both absent", route: "Route Air", report: "", missingRoute: true, want: "Airline unavailable"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := matchedSwedaviaFixture(at)
			if tc.missingRoute {
				s.Route = nil
			} else {
				s.Route.Airline = tc.route
			}
			s.AirportReport.Flight.Airline = tc.report
			m := newModel(s, 30*time.Second)
			m = apply(m, snapshotMsg(s))
			if got := strings.TrimSpace(ansi.Strip(m.airlineLine(78))); got != tc.want {
				t.Fatalf("matched Swedavia airline = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestStaleMatchedSwedaviaAirlineFallsBackToRoute(t *testing.T) {
	at := time.Date(2026, 12, 27, 15, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name   string
		mutate func(*flight.Snapshot)
		tick   bool
	}{
		{
			name:   "state stale",
			mutate: func(s *flight.Snapshot) {},
			tick:   true,
		},
		{
			name:   "report stale",
			mutate: func(s *flight.Snapshot) { s.AirportReport.Stale = true },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := matchedSwedaviaFixture(at)
			s.Route.Airline = "Route Air"
			s.AirportReport.Flight.Airline = "Airport Air"
			tc.mutate(&s)
			m := newModel(s, 30*time.Second)
			m = apply(m, tea.WindowSizeMsg{Width: 80, Height: 24})
			m = apply(m, snapshotMsg(s))
			if tc.tick {
				m = apply(m, tickMsg(at.Add(100*time.Second)))
			}
			if got := strings.TrimSpace(ansi.Strip(m.airlineLine(78))); got != "Route Air" {
				t.Fatalf("stale matched airline = %q, want route airline fallback", got)
			}
			view := ansi.Strip(m.View().Content)
			assertViewFits(t, view, 80, 24)
			if !containsTrimmedLine(trimmedViewLines(view), "Route Air") || strings.Contains(view, "Airport Air") {
				t.Fatalf("stale matched view did not consistently fall back to route airline:\n%s", view)
			}
		})
	}
}

func TestMatchedSwedaviaAirlineUnavailableWhenBothMissing(t *testing.T) {
	at := time.Date(2026, 12, 27, 15, 0, 0, 0, time.UTC)
	s := matchedSwedaviaFixture(at)
	s.Route = nil
	s.AirportReport.Flight.Airline = ""
	m := newModel(s, 30*time.Second)
	m = apply(m, snapshotMsg(s))
	if got := strings.TrimSpace(ansi.Strip(m.airlineLine(78))); got != "Airline unavailable" {
		t.Fatalf("airline = %q", got)
	}
}

func TestMatchedSwedaviaEstimatedHeaderDistinctFromTouchdown(t *testing.T) {
	at := time.Date(2026, 12, 27, 15, 0, 0, 0, time.UTC)
	estimated := time.Date(2026, 12, 27, 15, 7, 0, 0, time.UTC)
	directions := []struct {
		name       string
		direction  string
		expectLine string
	}{
		{"departure", "departures", "Departure terminal T5 · Gate E5"},
		{"arrival", "arrivals", "Arrival terminal T5 · Gate E5"},
	}
	for _, direction := range directions {
		t.Run(direction.name, func(t *testing.T) {
			s := matchedSwedaviaFixture(at)
			f := s.AirportReport.Flight
			scheduled := time.Date(2026, 12, 27, 15, 0, 0, 0, time.UTC)
			if direction.direction == "arrivals" {
				s.AirportReport.Airport = "CPH"
				s.AirportReport.Direction = "arrivals"
				f.Departure = flight.FlightTimes{}
				f.Arrival = flight.FlightTimes{Scheduled: &scheduled, Estimated: &estimated}
				f.StatusCode, f.StatusText = "LAN", "Landed"
			} else {
				f.Departure = flight.FlightTimes{Scheduled: &scheduled, Estimated: &estimated}
			}
			m := newModel(s, 30*time.Second)
			m = apply(m, tea.WindowSizeMsg{Width: 120, Height: 32})
			m = apply(m, snapshotMsg(s))
			view := ansi.Strip(m.View().Content)
			assertViewFits(t, view, 120, 32)
			lines := trimmedViewLines(view)
			routeHeader := -1
			for i, line := range lines {
				if line == "AIRPORT ROUTE · SWEDAVIA" {
					routeHeader = i
					break
				}
			}
			if routeHeader < 0 {
				t.Fatalf("missing route header:\n%s", view)
			}
			for i, want := range []string{"Scheduled 15:00 UTC", "Estimated 15:07 UTC", direction.expectLine} {
				if got := lines[routeHeader+2+i]; got != want {
					t.Errorf("airport line %d = %q, want %q", i+1, got, want)
				}
			}
			if strings.Contains(view, "Estimated ~") || strings.Contains(view, "~15:07 UTC") {
				t.Fatalf("airport estimate used calculated marker:\n%s", view)
			}
			if !strings.Contains(view, "~15:02 UTC") {
				t.Fatalf("Rough Touchdown estimate missing or merged:\n%s", view)
			}
			for _, line := range lines {
				if strings.Contains(line, "Estimated 15:07 UTC") && strings.Contains(line, "~15:02 UTC") {
					t.Fatalf("airport estimated time merged with Rough Touchdown: %q", line)
				}
			}
			help := ansi.Strip(m.help(110))
			helpLabel := "Departure"
			if direction.direction == "arrivals" {
				helpLabel = "Arrival"
			}
			for _, want := range []string{"Airport: ", helpLabel + " scheduled: 2026-12-27T15:00:00Z", helpLabel + " estimated: 2026-12-27T15:07:00Z"} {
				if !strings.Contains(help, want) {
					t.Errorf("help lost airport evidence %q:\n%s", want, help)
				}
			}
			m = apply(m, tea.WindowSizeMsg{Width: 60, Height: 18})
			compact := ansi.Strip(m.View().Content)
			assertViewFits(t, compact, 60, 18)
			if !strings.Contains(compact, "Scheduled 15:00 UTC · Estimated 15:07 UTC") {
				t.Fatalf("compact estimated header missing:\n%s", compact)
			}
			if strings.Contains(compact, "Departed") || strings.Contains(compact, "Estimated ~") {
				t.Fatalf("compact estimated header used actual or calculated marker:\n%s", compact)
			}
		})
	}
}

func TestMatchedSwedaviaActualHeaderPrecedenceOverEstimated(t *testing.T) {
	at := time.Date(2026, 12, 27, 15, 0, 0, 0, time.UTC)
	s := matchedSwedaviaFixture(at)
	s.AirportReport.Flight.Departure.Estimated = ptr(time.Date(2026, 12, 27, 15, 7, 0, 0, time.UTC))
	m := newModel(s, 30*time.Second)
	m = apply(m, tea.WindowSizeMsg{Width: 120, Height: 32})
	m = apply(m, snapshotMsg(s))
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "Departed 14:59:53 UTC") || strings.Contains(view, "Estimated 15:07 UTC") {
		t.Fatalf("actual did not take precedence in header:\n%s", view)
	}
	if help := ansi.Strip(m.help(110)); !strings.Contains(help, "Departure estimated: 2026-12-27T15:07:00Z") || !strings.Contains(help, "Departure reported actual: 2026-12-27T14:59:53Z") {
		t.Fatalf("help lost scheduled/estimated/actual evidence:\n%s", help)
	}
}

func TestSwedaviaIdentityCompositionAndOmissions(t *testing.T) {
	at := time.Date(2026, 12, 27, 15, 0, 0, 0, time.UTC)
	cases := []struct {
		name   string
		mutate func(*flight.Snapshot)
		want   string
	}{
		{
			name: "full identity",
			want: "SAS409 · SK409  A20N · SE-ROO",
		},
		{
			name: "snapshot callsign fallback",
			mutate: func(s *flight.Snapshot) {
				s.AirportReport.Flight.Callsign = ""
			},
			want: "SAS409 · SK409  A20N · SE-ROO",
		},
		{
			name: "missing callsigns omit identity prefix",
			mutate: func(s *flight.Snapshot) {
				s.AirportReport.Flight.Callsign = ""
				s.Callsign = ""
				s.Query = "abc001"
			},
			want: "SK409  A20N · SE-ROO",
		},
		{
			name: "duplicate callsign and flight id",
			mutate: func(s *flight.Snapshot) {
				s.AirportReport.Flight.Callsign = "SK409"
				s.Aircraft[0].Callsign = "SK409"
			},
			want: "SK409  A20N · SE-ROO",
		},
		{
			name: "missing flight id",
			mutate: func(s *flight.Snapshot) {
				s.AirportReport.Flight.FlightID = ""
			},
			want: "SAS409  A20N · SE-ROO",
		},
		{
			name: "telemetry missing uses flight registration",
			mutate: func(s *flight.Snapshot) {
				s.Aircraft = nil
			},
			want: "SAS409 · SK409  SE-ROO",
		},
		{
			name: "telemetry registration missing falls back to flight registration",
			mutate: func(s *flight.Snapshot) {
				s.Aircraft[0].Registration = ""
			},
			want: "SAS409 · SK409  A20N · SE-ROO",
		},
		{
			name: "telemetry registration preferred over flight registration",
			mutate: func(s *flight.Snapshot) {
				s.Aircraft[0].Registration = "SE-ABC"
			},
			want: "SAS409 · SK409  A20N · SE-ABC",
		},
		{
			name: "missing aircraft details",
			mutate: func(s *flight.Snapshot) {
				s.Aircraft[0].Type = ""
				s.Aircraft[0].Registration = ""
				s.AirportReport.Flight.Registration = ""
			},
			want: "SAS409 · SK409",
		},
		{
			name: "query only when flight identity absent",
			mutate: func(s *flight.Snapshot) {
				s.AirportReport.Flight.Callsign = ""
				s.AirportReport.Flight.FlightID = ""
				s.Callsign = ""
				s.Query = "SAS409"
			},
			want: "SAS409  A20N · SE-ROO",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := matchedSwedaviaFixture(at)
			if tc.mutate != nil {
				tc.mutate(&s)
			}
			m := newModel(s, 30*time.Second)
			m = apply(m, snapshotMsg(s))
			got := strings.TrimSpace(ansi.Strip(m.identityLine(78)))
			if got != tc.want {
				t.Fatalf("identity = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSwedaviaResponsiveAirportBlockBoundaries(t *testing.T) {
	at := time.Date(2026, 12, 27, 15, 0, 0, 0, time.UTC)
	type sizeExpectation struct {
		width, height int
		full          bool
		compact       string
	}
	cases := []sizeExpectation{
		{120, 32, true, ""},
		{120, 28, true, ""},
		{120, 27, false, "Scheduled 15:00 UTC · Departed 14:59:53 UTC · Departure terminal T5 · Gate E5"},
		{80, 24, false, "Scheduled 15:00 UTC · Departed 14:59:53 UTC · Departure terminal T5 · Gate E5"},
		{60, 18, false, "Scheduled 15:00 UTC · Departed 14:59:53 UTC"},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("%dx%d", tc.width, tc.height), func(t *testing.T) {
			s := matchedSwedaviaFixture(at)
			m := newModel(s, 30*time.Second)
			m = apply(m, tea.WindowSizeMsg{Width: tc.width, Height: tc.height})
			m = apply(m, snapshotMsg(s))
			view := ansi.Strip(m.View().Content)
			assertViewFits(t, view, tc.width, tc.height)
			lines := trimmedViewLines(view)
			if strings.Contains(view, "[1–") {
				t.Errorf("matched airport block caused scroll indicator at %dx%d:\n%s", tc.width, tc.height, view)
			}
			if tc.full {
				for _, want := range []string{"Scheduled 15:00 UTC", "Departed 14:59:53 UTC", "Departure terminal T5 · Gate E5"} {
					if !containsTrimmedLine(lines, want) {
						t.Errorf("full block missing %q at %dx%d:\n%s", want, tc.width, tc.height, view)
					}
				}
			} else {
				if !containsTrimmedLine(lines, tc.compact) {
					t.Errorf("compact airport line = %q missing at %dx%d:\n%s", tc.compact, tc.width, tc.height, view)
				}
				if strings.Contains(view, "Departure terminal T5") && tc.width == 60 {
					t.Errorf("60-column compact line retained terminal text:\n%s", view)
				}
			}
			if tc.width == 60 && tc.height == 18 {
				for _, want := range []string{"ALTITUDE      300 ft", "GROUND SPEED  125 kt", "VERTICAL RATE  -640 ft/min", "FIX ", "ARRIVAL ", "RECENT EVENTS"} {
					if !strings.Contains(view, want) {
						t.Errorf("60x18 matched view missing %q:\n%s", want, view)
					}
				}
				if !strings.Contains(view, "ARRIVAL Airborne · Approach | Swedavia: ACTIVE") {
					t.Errorf("60x18 compact Swedavia arrival summary missing:\n%s", view)
				}
				for _, border := range []string{"╭", "╮", "╰", "╯", "│"} {
					if strings.Contains(view, border) {
						t.Errorf("60x18 matched view rendered border %q:\n%s", border, view)
					}
				}
			}
		})
	}
}

func TestCompactSwedaviaArrivalSummary(t *testing.T) {
	at := time.Date(2026, 12, 27, 15, 0, 0, 0, time.UTC)
	arrivalLine := func(t *testing.T, m model) string {
		t.Helper()
		for _, line := range trimmedViewLines(ansi.Strip(m.View().Content)) {
			if strings.HasPrefix(line, "ARRIVAL ") {
				return line
			}
		}
		t.Fatalf("missing ARRIVAL summary:\n%s", ansi.Strip(m.View().Content))
		return ""
	}
	for _, size := range []struct{ width, height int }{{48, 18}, {60, 18}, {80, 24}, {120, 32}} {
		t.Run(fmt.Sprintf("widths/%dx%d", size.width, size.height), func(t *testing.T) {
			s := matchedSwedaviaFixture(at)
			m := newModel(s, 30*time.Second)
			m = apply(m, tea.WindowSizeMsg{Width: size.width, Height: size.height})
			m = apply(m, snapshotMsg(s))
			view := ansi.Strip(m.View().Content)
			assertViewFits(t, view, size.width, size.height)
			got := arrivalLine(t, m)
			want := "ARRIVAL Airport: ACTIVE (Swedavia) · Phase: approach · Inferred: AIRBORNE"
			if size.width <= 60 {
				want = "ARRIVAL Airborne · Approach | Swedavia: ACTIVE"
				if strings.Contains(got, "…") || strings.Contains(view, "[1–") {
					t.Fatalf("60x18 compact arrival truncated or scrolled:\n%s", view)
				}
				for _, field := range []string{"Airborne", "Approach", "Swedavia: ACTIVE"} {
					if !strings.Contains(got, field) {
						t.Errorf("60x18 compact arrival missing %q: %q", field, got)
					}
				}
			}
			if got != want {
				t.Fatalf("ARRIVAL = %q, want %q\n%s", got, want, view)
			}
		})
	}
	states := []struct {
		name   string
		mutate func(*flight.Snapshot)
		want   string
	}{
		{name: "active", want: "ARRIVAL Airborne · Approach | Swedavia: ACTIVE"},
		{
			name: "unknown inferred status",
			mutate: func(s *flight.Snapshot) {
				s.Arrival = &flight.ArrivalAssessment{Status: "unknown"}
			},
			want: "ARRIVAL Unknown · Approach | Swedavia: ACTIVE",
		},
		{
			name: "airport landed",
			mutate: func(s *flight.Snapshot) {
				s.AirportReport.Flight.StatusCode = "LAN"
			},
			want: "ARRIVAL Airborne · Approach | Swedavia: LANDED",
		},
		{
			name: "airport cancelled",
			mutate: func(s *flight.Snapshot) {
				s.AirportReport.Flight.StatusCode = "CAN"
			},
			want: "ARRIVAL Airborne · Approach | Swedavia: CANCELLED",
		},
		{
			name: "possible landing inferred",
			mutate: func(s *flight.Snapshot) {
				s.Arrival = &flight.ArrivalAssessment{Status: "possible_landing"}
			},
			want: "ARRIVAL Possible landing · Approach | Swedavia: ACTIVE",
		},
	}
	for _, tc := range states {
		t.Run("state/"+tc.name, func(t *testing.T) {
			s := matchedSwedaviaFixture(at)
			if tc.mutate != nil {
				tc.mutate(&s)
			}
			m := newModel(s, 30*time.Second)
			m = apply(m, tea.WindowSizeMsg{Width: 60, Height: 18})
			m = apply(m, snapshotMsg(s))
			view := ansi.Strip(m.View().Content)
			assertViewFits(t, view, 60, 18)
			got := arrivalLine(t, m)
			if got != tc.want {
				t.Fatalf("compact arrival = %q, want %q\n%s", got, tc.want, view)
			}
			if strings.Contains(got, "…") {
				t.Fatalf("compact state introduced ellipsis: %q", got)
			}
		})
	}
	t.Run("stale airport status wording", func(t *testing.T) {
		s := matchedSwedaviaFixture(at)
		s.AirportReport.Stale = true
		m := newModel(s, 30*time.Second)
		m = apply(m, snapshotMsg(s))
		d := m.arrivalDetails()
		got := compactAirportStatus(d)
		if got.text != "Last Swedavia: ACTIVE" || got.tone != d.airportLine.tone {
			t.Fatalf("stale compact airport status = %+v, want text %q tone %v", got, "Last Swedavia: ACTIVE", d.airportLine.tone)
		}
	})
	t.Run("stale inferred wording and phase", func(t *testing.T) {
		s := matchedSwedaviaFixture(at)
		m := newModel(s, 30*time.Second)
		m = apply(m, snapshotMsg(s))
		m = apply(m, tickMsg(at.Add(100*time.Second)))
		d := m.arrivalDetails()
		if got := compactInferredStatus(d); got.text != "Last report: Airborne" {
			t.Fatalf("stale compact inferred status = %q", got.text)
		}
		if got := m.compactArrivalPhase(d); got != "Last phase: Approach" {
			t.Fatalf("stale compact phase = %q", got)
		}
	})
	t.Run("phase unavailable fits full summary at 60x18", func(t *testing.T) {
		s := matchedSwedaviaFixture(at)
		s.LandingEstimate.Phase = ""
		m := newModel(s, 30*time.Second)
		m = apply(m, tea.WindowSizeMsg{Width: 60, Height: 18})
		m = apply(m, snapshotMsg(s))
		if got := arrivalLine(t, m); got != "ARRIVAL Airport: ACTIVE (Swedavia) · Inferred: AIRBORNE" {
			t.Fatalf("full summary could not fit 60x18: %q", got)
		}
	})
	t.Run("compact unavailable phase omitted", func(t *testing.T) {
		s := matchedSwedaviaFixture(at)
		s.LandingEstimate.Phase = ""
		m := newModel(s, 30*time.Second)
		m = apply(m, snapshotMsg(s))
		d := m.arrivalDetails()
		if got := m.compactArrivalPhase(d); got != "" {
			t.Fatalf("unavailable compact phase = %q", got)
		}
		line := strings.TrimSpace(ansi.Strip(renderInlineSpans(m.styles, 78, m.compactAirportArrivalSpans(d)...)))
		if line != "ARRIVAL Airborne | Swedavia: ACTIVE" {
			t.Fatalf("compact unavailable-phase summary = %q", line)
		}
	})
}

func TestCompactSwedaviaArrivalWidthSafeFallbacks(t *testing.T) {
	at := time.Date(2026, 12, 27, 15, 0, 0, 0, time.UTC)
	type arrivalState struct {
		name, inferred, airport string
		stale, possible, cancel bool
	}
	states := []arrivalState{
		{name: "active", inferred: "Airborne", airport: "ACTIVE"},
		{name: "possible landing", inferred: "Possible landing", airport: "ACTIVE", possible: true},
		{name: "cancelled", inferred: "Airborne", airport: "CANCELLED", cancel: true},
		{name: "stale", inferred: "Airborne", airport: "ACTIVE", stale: true},
		{name: "stale possible landing", inferred: "Possible landing", airport: "ACTIVE", stale: true, possible: true},
		{name: "stale cancelled", inferred: "Airborne", airport: "CANCELLED", stale: true, cancel: true},
		{name: "stale possible cancelled", inferred: "Possible landing", airport: "CANCELLED", stale: true, possible: true, cancel: true},
		{name: "possible landing cancelled", inferred: "Possible landing", airport: "CANCELLED", possible: true, cancel: true},
	}
	build := func(tc arrivalState, width, height int) model {
		s := matchedSwedaviaFixture(at)
		if tc.stale {
			s.AirportReport.Stale = true
		}
		if tc.cancel {
			s.AirportReport.Flight.StatusCode = "CAN"
		}
		if tc.possible {
			s.Arrival = &flight.ArrivalAssessment{Status: "possible_landing"}
		}
		m := newModel(s, 30*time.Second)
		m = apply(m, tea.WindowSizeMsg{Width: width, Height: height})
		m = apply(m, snapshotMsg(s))
		if tc.stale {
			m = apply(m, tickMsg(at.Add(100*time.Second)))
		}
		return m
	}
	summaryLines := func(t *testing.T, m model, width int) []string {
		t.Helper()
		d := m.arrivalDetails()
		rendered := m.arrivalLines(width)
		summary := rendered
		if len(rendered) > 0 && d.airportWhen != "" &&
			strings.TrimSpace(ansi.Strip(rendered[len(rendered)-1])) == d.airportWhen {
			summary = rendered[:len(rendered)-1]
		}
		lines := make([]string, 0, len(summary))
		for _, line := range summary {
			if ansi.StringWidth(line) > width {
				t.Fatalf("arrival line overflow: %q > %d", ansi.Strip(line), width)
			}
			stripped := strings.TrimSpace(ansi.Strip(line))
			if strings.Contains(stripped, "…") {
				t.Fatalf("arrival summary was ellipsized: %q", stripped)
			}
			lines = append(lines, stripped)
		}
		if len(lines) == 0 || len(lines) > 2 {
			t.Fatalf("arrival summary lines = %#v, want 1–2 compact lines", lines)
		}
		return lines
	}
	assertStateSummary := func(t *testing.T, tc arrivalState, lines []string) {
		t.Helper()
		inferred := tc.inferred
		currentAirport := "Swedavia: " + tc.airport
		airport := currentAirport
		if tc.stale {
			if tc.possible {
				inferred = "Last inferred: " + tc.inferred
			} else {
				inferred = "Last report: " + tc.inferred
			}
			airport = "Last Swedavia: " + tc.airport
		}
		joined := strings.Join(lines, "\n")
		if !strings.Contains(joined, inferred) {
			t.Fatalf("%s summary missing inferred status %q: %#v", tc.name, inferred, lines)
		}
		if !strings.Contains(joined, airport) {
			t.Fatalf("%s summary missing airport status %q: %#v", tc.name, airport, lines)
		}
		if len(lines) == 1 {
			if !strings.Contains(lines[0], " | ") {
				t.Fatalf("%s summary did not separate inferred and airport status: %q", tc.name, lines[0])
			}
		} else {
			if !strings.Contains(lines[0], inferred) || strings.Contains(lines[0], airport) {
				t.Fatalf("%s inferred line mixed statuses: %#v", tc.name, lines)
			}
			if !strings.Contains(lines[1], airport) || strings.Contains(lines[1], inferred) {
				t.Fatalf("%s airport line mixed statuses: %#v", tc.name, lines)
			}
		}
		if tc.stale {
			for _, line := range lines {
				if strings.Count(line, currentAirport) != strings.Count(line, "Last "+currentAirport) {
					t.Fatalf("%s rendered stale airport status as current: %q", tc.name, line)
				}
				if strings.Contains(line, "Swedavia: ") && !strings.Contains(line, "Last Swedavia: ") {
					t.Fatalf("%s rendered bare airport status line: %q", tc.name, line)
				}
			}
		}
	}
	assertView := func(t *testing.T, m model, width, height int, tc arrivalState, expectScroll bool) string {
		t.Helper()
		view := ansi.Strip(m.View().Content)
		assertViewFits(t, view, width, height)
		if got := strings.Contains(view, "[1–"); got != expectScroll {
			t.Fatalf("%s %dx%d scroll indicator = %v, want %v:\n%s", tc.name, width, height, got, expectScroll, view)
		}
		return view
	}
	assertStaleAirportTime := func(t *testing.T, view, want string) {
		t.Helper()
		if !strings.Contains(view, want) {
			t.Fatalf("stale view missing airport time wording %q:\n%s", want, view)
		}
		bare := []string{
			"Arrival sched:", "Arrival est:", "Arrival actual:",
			"Departure sched:", "Departure est:", "Departure actual:",
			"Time: unavailable",
		}
		for _, line := range trimmedViewLines(view) {
			for _, prefix := range bare {
				if strings.HasPrefix(line, prefix) {
					t.Fatalf("stale view rendered current-looking airport time %q:\n%s", line, view)
				}
			}
		}
	}

	t.Run("60x18 active unchanged", func(t *testing.T) {
		tc := states[0]
		m := build(tc, 60, 18)
		lines := summaryLines(t, m, 58)
		if len(lines) != 1 || lines[0] != "ARRIVAL Airborne · Approach | Swedavia: ACTIVE" {
			t.Fatalf("60x18 active arrival = %#v", lines)
		}
		view := assertView(t, m, 60, 18, tc, false)
		if !containsTrimmedLine(trimmedViewLines(view), "ARRIVAL Airborne · Approach | Swedavia: ACTIVE") {
			t.Fatalf("60x18 active arrival missing from view:\n%s", view)
		}
	})

	t.Run("60x18 stale matched width-safe", func(t *testing.T) {
		tc := states[4]
		m := build(tc, 60, 18)
		lines := summaryLines(t, m, 58)
		if len(lines) != 1 || lines[0] != "Last inferred: Possible landing | Last Swedavia: ACTIVE" {
			t.Fatalf("60x18 stale arrival = %#v", lines)
		}
		assertStateSummary(t, tc, lines)
		view := assertView(t, m, 60, 18, tc, false)
		for _, want := range []string{"Last inferred: Possible landing", "Last Swedavia: ACTIVE"} {
			if !containsTrimmedLine(trimmedViewLines(view), want) && !strings.Contains(view, want) {
				t.Fatalf("60x18 stale view missing %q:\n%s", want, view)
			}
		}
		for _, line := range trimmedViewLines(view) {
			if (strings.Contains(line, "Last inferred") || strings.Contains(line, "Last Swedavia") || strings.Contains(line, "ARRIVAL")) &&
				strings.Contains(line, "…") {
				t.Fatalf("60x18 stale arrival summary contains ellipsis: %q\n%s", line, view)
			}
		}
		if strings.Contains(view, "| Swedavia: ACTIVE") {
			t.Fatalf("60x18 stale view rendered current-looking airport status:\n%s", view)
		}
		assertStaleAirportTime(t, view, "Last departure actual: 14:59:53Z")

		onlyStateStale := states[0]
		onlyStateStale.stale = false
		s := matchedSwedaviaFixture(at)
		m = newModel(s, 30*time.Second)
		m = apply(m, tea.WindowSizeMsg{Width: 60, Height: 18})
		m = apply(m, snapshotMsg(s))
		m = apply(m, tickMsg(at.Add(100*time.Second)))
		lines = summaryLines(t, m, 58)
		if len(lines) != 1 || lines[0] != "Last report: Airborne | Last Swedavia: ACTIVE" {
			t.Fatalf("60x18 state-stale arrival = %#v", lines)
		}
		stateView := assertView(t, m, 60, 18, onlyStateStale, false)
		if strings.Contains(stateView, "| Swedavia: ACTIVE") {
			t.Fatalf("state-stale view rendered current-looking airport status:\n%s", stateView)
		}
		for _, line := range trimmedViewLines(stateView) {
			if (strings.Contains(line, "Last report") || strings.Contains(line, "Last Swedavia") || strings.Contains(line, "ARRIVAL")) &&
				strings.Contains(line, "…") {
				t.Fatalf("state-stale arrival summary was ellipsized: %q\n%s", line, stateView)
			}
		}
		assertStaleAirportTime(t, stateView, "Last departure actual: 14:59:53Z")
	})

	t.Run("wider stale keeps last wording and time", func(t *testing.T) {
		tc := states[3]
		want := "ARRIVAL Last report: Airborne · Last phase: Approach | Last Swedavia: ACTIVE"
		for _, size := range []struct{ width, height int }{{80, 24}, {120, 32}} {
			m := build(tc, size.width, size.height)
			lines := summaryLines(t, m, 78)
			if len(lines) != 1 || lines[0] != want {
				t.Fatalf("%dx%d stale arrival = %#v, want %q", size.width, size.height, lines, want)
			}
			view := assertView(t, m, size.width, size.height, tc, false)
			if !containsTrimmedLine(trimmedViewLines(view), want) {
				t.Fatalf("%dx%d stale arrival missing from view:\n%s", size.width, size.height, view)
			}
			assertStaleAirportTime(t, view, "Last departure actual: 14:59:53Z")
		}
	})

	t.Run("48x18 possible landing and cancelled", func(t *testing.T) {
		cases := []struct {
			tc   arrivalState
			want string
		}{
			{states[1], "Possible landing · Approach | Swedavia: ACTIVE"},
			{states[2], "Airborne · Approach | Swedavia: CANCELLED"},
		}
		for _, item := range cases {
			m := build(item.tc, 48, 18)
			lines := summaryLines(t, m, 46)
			if len(lines) != 1 || lines[0] != item.want {
				t.Fatalf("%s 48x18 arrival = %#v, want %q", item.tc.name, lines, item.want)
			}
			assertStateSummary(t, item.tc, lines)
			view := assertView(t, m, 48, 18, item.tc, false)
			if !containsTrimmedLine(trimmedViewLines(view), item.want) {
				t.Fatalf("%s 48x18 arrival missing from view:\n%s", item.tc.name, view)
			}
		}
	})

	t.Run("minimum 38-column width", func(t *testing.T) {
		for _, tc := range states {
			t.Run(tc.name, func(t *testing.T) {
				m := build(tc, 38, 18)
				for _, raw := range m.arrivalLines(36) {
					if ansi.StringWidth(raw) > 36 || strings.Contains(ansi.Strip(raw), "…") {
						t.Fatalf("arrivalLines(36) unsafe line: %q", ansi.Strip(raw))
					}
				}
				lines := summaryLines(t, m, 36)
				assertStateSummary(t, tc, lines)
				if tc.name == "possible landing cancelled" {
					if len(lines) != 2 || lines[0] != "Possible landing · Approach" || lines[1] != "Swedavia: CANCELLED" {
						t.Fatalf("38-column two-line fallback did not keep fitting phase: %#v", lines)
					}
				}
				view := assertView(t, m, 38, 18, tc, false)
				for _, token := range []string{strings.Split(lines[0], " | ")[0], strings.Split(lines[len(lines)-1], " | ")[len(strings.Split(lines[len(lines)-1], " | "))-1]} {
					if token == "" || !strings.Contains(view, token) {
						t.Fatalf("%s 38x18 view missing critical status %q:\n%s", tc.name, token, view)
					}
				}
				if tc.stale {
					assertStaleAirportTime(t, view, "Last departure actual: 14:59:53Z")
				}
				if tc.stale && strings.Contains(view, "| Swedavia: ") {
					t.Fatalf("%s 38x18 view rendered current-looking airport status:\n%s", tc.name, view)
				}

				short := build(tc, 38, 14)
				shortLines := summaryLines(t, short, 36)
				if len(shortLines) != len(lines) {
					t.Fatalf("%s 38x14 summary changed lines: %#v vs %#v", tc.name, shortLines, lines)
				}
				shortView := assertView(t, short, 38, 14, tc, true)
				available := max(1, 14-len(short.headerLines(36))-2)
				body := ansi.Strip(strings.Join(short.trackBodyLines(36, available), "\n"))
				for _, line := range shortLines {
					if !strings.Contains(body, line) {
						t.Fatalf("%s 38x14 scroll body lost arrival line %q:\n%s", tc.name, line, shortView)
					}
				}
			})
		}
	})

	t.Run("stale airport time labels", func(t *testing.T) {
		arrivalScheduled := at.Add(time.Hour + 15*time.Minute)
		estimated := at.Add(time.Hour + 7*time.Minute)
		actual := at.Add(59*time.Minute + 53*time.Second)
		cases := []struct {
			name      string
			direction string
			times     flight.FlightTimes
			want      string
		}{
			{"arrival scheduled", "arrivals", flight.FlightTimes{Scheduled: &arrivalScheduled}, "Last arrival sched: 27 Dec 16:15Z"},
			{"arrival estimated", "arrivals", flight.FlightTimes{Estimated: &estimated}, "Last arrival est: 16:07Z"},
			{"arrival actual", "arrivals", flight.FlightTimes{Actual: &actual}, "Last arrival actual: 15:59:53Z"},
			{"departure unavailable", "departures", flight.FlightTimes{}, "Last time: unavailable"},
		}
		for _, item := range cases {
			t.Run(item.name, func(t *testing.T) {
				s := matchedSwedaviaFixture(at)
				s.AirportReport.Stale = true
				s.AirportReport.Direction = item.direction
				f := s.AirportReport.Flight
				f.Departure, f.Arrival = flight.FlightTimes{}, flight.FlightTimes{}
				if item.direction == "arrivals" {
					f.Arrival = item.times
				} else {
					f.Departure = item.times
				}
				m := newModel(s, 30*time.Second)
				m = apply(m, tea.WindowSizeMsg{Width: 38, Height: 18})
				m = apply(m, snapshotMsg(s))
				m = apply(m, tickMsg(at.Add(100*time.Second)))
				view := assertView(t, m, 38, 18, states[3], false)
				assertStaleAirportTime(t, view, item.want)
			})
		}
	})

	t.Run("wider full summaries unchanged", func(t *testing.T) {
		tc := states[0]
		want := "ARRIVAL Airport: ACTIVE (Swedavia) · Phase: approach · Inferred: AIRBORNE"
		for _, size := range []struct{ width, height, contentWidth int }{{80, 24, 78}, {120, 32, 78}} {
			m := build(tc, size.width, size.height)
			lines := summaryLines(t, m, size.contentWidth)
			if len(lines) != 1 || lines[0] != want {
				t.Fatalf("%dx%d full arrival = %#v, want %q", size.width, size.height, lines, want)
			}
			view := assertView(t, m, size.width, size.height, tc, false)
			if !containsTrimmedLine(trimmedViewLines(view), want) {
				t.Fatalf("%dx%d full arrival missing from view:\n%s", size.width, size.height, view)
			}
		}
	})
}

func TestSwedaviaAirportBlockOmittedForNonCurrentOrMissingFlight(t *testing.T) {
	at := time.Date(2026, 12, 27, 15, 0, 0, 0, time.UTC)
	cases := []struct {
		name   string
		mutate func(*flight.Snapshot)
	}{
		{"stale", func(s *flight.Snapshot) { s.AirportReport.Stale = true }},
		{"unmatched", func(s *flight.Snapshot) { s.AirportReport.Match = "not_found" }},
		{"unavailable", func(s *flight.Snapshot) { s.AirportReport.Match = "unavailable" }},
		{"identity conflict", func(s *flight.Snapshot) { s.AirportReport.Match = "identity_conflict" }},
		{"missing flight", func(s *flight.Snapshot) { s.AirportReport.Flight = nil }},
		{"non-Swedavia source", func(s *flight.Snapshot) { s.AirportReport.Source = "Other" }},
		{"nil report", func(s *flight.Snapshot) { s.AirportReport = nil }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := matchedSwedaviaFixture(at)
			tc.mutate(&s)
			m := newModel(s, 30*time.Second)
			m = apply(m, tea.WindowSizeMsg{Width: 120, Height: 32})
			m = apply(m, snapshotMsg(s))
			view := ansi.Strip(m.View().Content)
			assertViewFits(t, view, 120, 32)
			lines := trimmedViewLines(view)
			for _, forbidden := range []string{
				"AIRPORT ROUTE · SWEDAVIA",
				"Scheduled 15:00 UTC",
				"Departed 14:59:53 UTC",
				"Departure terminal T5 · Gate E5",
				"SAS409 · SK409  A20N · SE-ROO",
			} {
				if strings.Contains(view, forbidden) {
					t.Errorf("non-current airport block rendered %q:\n%s", forbidden, view)
				}
			}
			if containsTrimmedLine(lines, "Scheduled 15:00 UTC") {
				t.Errorf("scheduled line present for %s:\n%s", tc.name, view)
			}
		})
	}
}

func TestSwedaviaAirportLinesOmitMissingFields(t *testing.T) {
	at := time.Date(2026, 12, 27, 15, 0, 0, 0, time.UTC)
	cases := []struct {
		name     string
		height   int
		mutate   func(*flight.ScheduledFlight)
		expected []string
	}{
		{
			name:   "all departure fields",
			height: 32,
			expected: []string{
				"Scheduled 15:00 UTC",
				"Departed 14:59:53 UTC",
				"Departure terminal T5 · Gate E5",
			},
		},
		{
			name:   "missing scheduled",
			height: 32,
			mutate: func(f *flight.ScheduledFlight) { f.Departure.Scheduled = nil },
			expected: []string{
				"Departed 14:59:53 UTC",
				"Departure terminal T5 · Gate E5",
			},
		},
		{
			name:   "missing actual",
			height: 32,
			mutate: func(f *flight.ScheduledFlight) { f.Departure.Actual = nil },
			expected: []string{
				"Scheduled 15:00 UTC",
				"Departure terminal T5 · Gate E5",
			},
		},
		{
			name:   "estimated replaces missing actual",
			height: 32,
			mutate: func(f *flight.ScheduledFlight) {
				f.Departure.Actual = nil
				f.Departure.Estimated = ptr(time.Date(2026, 12, 27, 15, 7, 0, 0, time.UTC))
			},
			expected: []string{
				"Scheduled 15:00 UTC",
				"Estimated 15:07 UTC",
				"Departure terminal T5 · Gate E5",
			},
		},
		{
			name:   "actual takes precedence over estimated",
			height: 32,
			mutate: func(f *flight.ScheduledFlight) {
				f.Departure.Estimated = ptr(time.Date(2026, 12, 27, 15, 7, 0, 0, time.UTC))
			},
			expected: []string{
				"Scheduled 15:00 UTC",
				"Departed 14:59:53 UTC",
				"Departure terminal T5 · Gate E5",
			},
		},
		{
			name:   "estimated without scheduled",
			height: 32,
			mutate: func(f *flight.ScheduledFlight) {
				f.Departure.Scheduled = nil
				f.Departure.Actual = nil
				f.Departure.Estimated = ptr(time.Date(2026, 12, 27, 15, 7, 0, 0, time.UTC))
			},
			expected: []string{
				"Estimated 15:07 UTC",
				"Departure terminal T5 · Gate E5",
			},
		},
		{
			name:   "terminal only",
			height: 32,
			mutate: func(f *flight.ScheduledFlight) { f.Gate = "" },
			expected: []string{
				"Scheduled 15:00 UTC",
				"Departed 14:59:53 UTC",
				"Departure terminal T5",
			},
		},
		{
			name:   "gate only",
			height: 32,
			mutate: func(f *flight.ScheduledFlight) { f.Terminal = "" },
			expected: []string{
				"Scheduled 15:00 UTC",
				"Departed 14:59:53 UTC",
				"Departure Gate E5",
			},
		},
		{
			name:   "no terminal or gate",
			height: 32,
			mutate: func(f *flight.ScheduledFlight) { f.Terminal, f.Gate = "", "" },
			expected: []string{
				"Scheduled 15:00 UTC",
				"Departed 14:59:53 UTC",
			},
		},
		{
			name:   "all fields missing",
			height: 32,
			mutate: func(f *flight.ScheduledFlight) {
				f.Departure = flight.FlightTimes{}
				f.Terminal, f.Gate = "", ""
			},
			expected: nil,
		},
		{
			name:   "compact all fields",
			height: 24,
			expected: []string{
				"Scheduled 15:00 UTC · Departed 14:59:53 UTC · Departure terminal T5 · Gate E5",
			},
		},
		{
			name:   "compact missing times",
			height: 24,
			mutate: func(f *flight.ScheduledFlight) { f.Departure = flight.FlightTimes{} },
			expected: []string{
				"Departure terminal T5 · Gate E5",
			},
		},
		{
			name:   "compact estimated replaces missing actual",
			height: 24,
			mutate: func(f *flight.ScheduledFlight) {
				f.Departure.Actual = nil
				f.Departure.Estimated = ptr(time.Date(2026, 12, 27, 15, 7, 0, 0, time.UTC))
			},
			expected: []string{
				"Scheduled 15:00 UTC · Estimated 15:07 UTC · Departure terminal T5 · Gate E5",
			},
		},
		{
			name:   "compact actual takes precedence over estimated",
			height: 24,
			mutate: func(f *flight.ScheduledFlight) {
				f.Departure.Estimated = ptr(time.Date(2026, 12, 27, 15, 7, 0, 0, time.UTC))
			},
			expected: []string{
				"Scheduled 15:00 UTC · Departed 14:59:53 UTC · Departure terminal T5 · Gate E5",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := matchedSwedaviaFixture(at)
			if tc.mutate != nil {
				tc.mutate(s.AirportReport.Flight)
			}
			m := newModel(s, 30*time.Second)
			m = apply(m, tea.WindowSizeMsg{Width: 120, Height: tc.height})
			m = apply(m, snapshotMsg(s))
			rendered := m.airportHeaderLines(78)
			got := make([]string, 0, len(rendered))
			for _, line := range rendered {
				got = append(got, strings.TrimRight(ansi.Strip(line), " "))
			}
			if len(got) != len(tc.expected) {
				t.Fatalf("airport lines = %#v, want %#v", got, tc.expected)
			}
			for i := range tc.expected {
				if got[i] != tc.expected[i] {
					t.Errorf("airport line %d = %q, want %q", i, got[i], tc.expected[i])
				}
			}
		})
	}
}

func TestArrivalSummaryIncludesCurrentPhaseAndAdaptsStates(t *testing.T) {
	at := time.Date(2026, 12, 27, 15, 0, 0, 0, time.UTC)
	arrivalLine := func(t *testing.T, m model) string {
		t.Helper()
		for _, line := range trimmedViewLines(ansi.Strip(m.View().Content)) {
			if strings.HasPrefix(line, "ARRIVAL ") {
				return line
			}
		}
		t.Fatalf("missing ARRIVAL summary:\n%s", ansi.Strip(m.View().Content))
		return ""
	}
	t.Run("live phase beside status", func(t *testing.T) {
		s := fixture(at)
		m := newModel(s, 30*time.Second)
		m = apply(m, tea.WindowSizeMsg{Width: 80, Height: 24})
		m = apply(m, snapshotMsg(s))
		if got := arrivalLine(t, m); got != "ARRIVAL Airborne · Phase: approach · Airport active" {
			t.Fatalf("live arrival = %q", got)
		}
	})
	t.Run("phase unavailable omitted", func(t *testing.T) {
		s := fixture(at)
		s.LandingEstimate.Phase = ""
		m := newModel(s, 30*time.Second)
		m = apply(m, tea.WindowSizeMsg{Width: 80, Height: 24})
		m = apply(m, snapshotMsg(s))
		got := arrivalLine(t, m)
		if got != "ARRIVAL Airborne · Airport active" || strings.Contains(got, "Phase:") {
			t.Fatalf("phase-unavailable arrival = %q", got)
		}
	})
	t.Run("stale uses last phase", func(t *testing.T) {
		s := fixture(at)
		m := newModel(s, 30*time.Second)
		m = apply(m, tea.WindowSizeMsg{Width: 80, Height: 24})
		m = apply(m, snapshotMsg(s))
		m = apply(m, tickMsg(at.Add(100*time.Second)))
		got := arrivalLine(t, m)
		if got != "ARRIVAL Last report: AIRBORNE · Last phase: approach" {
			t.Fatalf("stale arrival = %q", got)
		}
	})
	t.Run("live missing current phase omits stale last phase", func(t *testing.T) {
		s := fixture(at)
		m := newModel(s, 30*time.Second)
		m = apply(m, tea.WindowSizeMsg{Width: 80, Height: 24})
		m = apply(m, snapshotMsg(s))
		next := fixture(at.Add(time.Second))
		next.LandingEstimate = &flight.LandingEstimate{Status: "unavailable", Reason: "no current estimate"}
		m = apply(m, snapshotMsg(next))
		got := arrivalLine(t, m)
		if got != "ARRIVAL Airborne · Airport active" || strings.Contains(got, "Last phase:") || strings.Contains(got, "Phase:") {
			t.Fatalf("live unavailable phase arrival = %q", got)
		}
	})
	t.Run("unknown status adapts", func(t *testing.T) {
		s := fixture(at)
		s.Arrival = &flight.ArrivalAssessment{Status: "unknown"}
		s.LandingEstimate.Phase = "approach"
		m := newModel(s, 30*time.Second)
		m = apply(m, tea.WindowSizeMsg{Width: 80, Height: 24})
		m = apply(m, snapshotMsg(s))
		if got := arrivalLine(t, m); got != "ARRIVAL Unknown · Phase: approach · Airport active" {
			t.Fatalf("unknown arrival = %q", got)
		}
	})
	t.Run("airport status adapts with phase", func(t *testing.T) {
		s := matchedSwedaviaFixture(at)
		m := newModel(s, 30*time.Second)
		m = apply(m, tea.WindowSizeMsg{Width: 120, Height: 32})
		m = apply(m, snapshotMsg(s))
		if got := arrivalLine(t, m); got != "ARRIVAL Airport: ACTIVE (Swedavia) · Phase: approach · Inferred: AIRBORNE" {
			t.Fatalf("airport arrival = %q", got)
		}
	})
}

func TestRoughTouchdownMinutesRemainingDisplayAndOmission(t *testing.T) {
	at := time.Date(2026, 12, 27, 15, 0, 0, 0, time.UTC)
	render := func(t *testing.T, s flight.Snapshot, width, height int) string {
		t.Helper()
		m := newModel(s, 30*time.Second)
		m = apply(m, tea.WindowSizeMsg{Width: width, Height: height})
		m = apply(m, snapshotMsg(s))
		view := ansi.Strip(m.View().Content)
		assertViewFits(t, view, width, height)
		return view
	}
	t.Run("card caption includes minutes and straight line", func(t *testing.T) {
		s := fixture(at)
		s.LandingEstimate.MinutesRemaining = ptr(2.0)
		view := render(t, s, 120, 32)
		if !strings.Contains(view, "~2 min · 2.7 nm · straight line") {
			t.Fatalf("missing full touchdown caption:\n%s", view)
		}
	})
	t.Run("compact row trims caption to fit", func(t *testing.T) {
		s := fixture(at)
		s.LandingEstimate.MinutesRemaining = ptr(2.0)
		view := render(t, s, 60, 18)
		if !containsTrimmedLine(trimmedViewLines(view), "ROUGH TOUCHDOWN  ~15:02 UTC  ~2 min · 2.7 nm") {
			t.Fatalf("missing compact touchdown caption:\n%s", view)
		}
		if strings.Contains(view, "straight line") {
			t.Fatalf("60x18 compact caption did not drop extended suffix:\n%s", view)
		}
	})
	t.Run("long caption retains straight line by rounding distance", func(t *testing.T) {
		s := fixture(at)
		s.LandingEstimate.MinutesRemaining = ptr(244.0)
		s.LandingEstimate.DistanceNM = ptr(802.9)
		view := render(t, s, 110, 32)
		if !strings.Contains(view, "~244 min · 803 nm · straight line") {
			t.Fatalf("long touchdown caption did not adapt safely:\n%s", view)
		}
	})
	t.Run("sub-minute caption", func(t *testing.T) {
		s := fixture(at)
		s.LandingEstimate.MinutesRemaining = ptr(0.4)
		view := render(t, s, 120, 32)
		if !strings.Contains(view, "~<1 min · 2.7 nm · straight line") {
			t.Fatalf("missing sub-minute caption:\n%s", view)
		}
	})
	t.Run("missing minutes omitted", func(t *testing.T) {
		s := fixture(at)
		view := render(t, s, 120, 32)
		if strings.Contains(view, "~2 min") {
			t.Fatalf("nil minutes rendered a caption:\n%s", view)
		}
		if !strings.Contains(view, "2.7 nm · straight line") {
			t.Fatalf("distance caption lost:\n%s", view)
		}
	})
	t.Run("non-estimated omitted", func(t *testing.T) {
		s := fixture(at)
		s.LandingEstimate.Status = "unavailable"
		s.LandingEstimate.MinutesRemaining = ptr(2.0)
		view := render(t, s, 120, 32)
		if strings.Contains(view, "~2 min") {
			t.Fatalf("non-estimated minutes rendered:\n%s", view)
		}
	})
	t.Run("stale state omits live minutes", func(t *testing.T) {
		s := fixture(at)
		s.LandingEstimate.MinutesRemaining = ptr(2.0)
		m := newModel(s, 30*time.Second)
		m = apply(m, tea.WindowSizeMsg{Width: 120, Height: 32})
		m = apply(m, snapshotMsg(s))
		m = apply(m, tickMsg(at.Add(100*time.Second)))
		view := ansi.Strip(m.View().Content)
		assertViewFits(t, view, 120, 32)
		for _, wrong := range []string{"~2 min", "~15:02 UTC"} {
			if strings.Contains(view, wrong) {
				t.Fatalf("stale view kept live estimate %q:\n%s", wrong, view)
			}
		}
		if !strings.Contains(view, "last 2.7 nm · straight line") {
			t.Fatalf("stale fallback caption lost:\n%s", view)
		}
	})
	t.Run("expired touchdown omits minutes", func(t *testing.T) {
		s := fixture(at)
		expired := at.Add(-time.Minute)
		s.LandingEstimate.TouchdownAt = &expired
		s.LandingEstimate.MinutesRemaining = ptr(2.0)
		view := render(t, s, 120, 32)
		if strings.Contains(view, "~2 min") || !strings.Contains(view, "awaiting fresh fix") {
			t.Fatalf("expired touchdown displayed minutes or lost fallback:\n%s", view)
		}
	})
	t.Run("missing distance keeps minutes", func(t *testing.T) {
		s := fixture(at)
		s.LandingEstimate.MinutesRemaining = ptr(2.0)
		s.LandingEstimate.DistanceNM = nil
		view := render(t, s, 120, 32)
		if !strings.Contains(view, "~2 min") {
			t.Fatalf("minutes-only caption missing:\n%s", view)
		}
	})
}

func TestLockedAircraftShowsCallsignChangesAndNewLeg(t *testing.T) {
	at := time.Now().UTC()
	m := newModel(flight.Snapshot{}, 30*time.Second)
	s := fixture(at)
	s.Tracking = &flight.TrackingInfo{Lookup: flight.Target{Kind: flight.ByCallsign, Value: "NSZ4366"}, LockedHex: "4aca87", FlightState: "tracking"}
	m = apply(m, snapshotMsg(s))
	s = fixture(at.Add(30 * time.Second))
	s.Aircraft[0].Callsign = ""
	s.Tracking = &flight.TrackingInfo{Lookup: flight.Target{Kind: flight.ByHex, Value: "4aca87"}, LockedHex: "4aca87", FlightState: "tracking"}
	m = apply(m, snapshotMsg(s))
	if len(m.points) != 2 || !strings.Contains(ansi.Strip(m.View().Content), "hex 4aca87") {
		t.Fatal("identity lock or trend continuity lost")
	}
	// Fixture's original callsign is empty too, so first establish and then clear
	// a broadcast callsign to check the actual field rather than the query label.
	s = fixture(at.Add(60 * time.Second))
	s.Aircraft[0].Callsign = "NEW123"
	s.Tracking = &flight.TrackingInfo{LockedHex: "4aca87", FlightState: "tracking"}
	m = apply(m, snapshotMsg(s))
	if !strings.Contains(m.events[0].text, "Broadcast callsign: NEW123") {
		t.Fatalf("missing callsign-change event: %+v", m.events)
	}
	s.Tracking = &flight.TrackingInfo{LockedHex: "4aca87", FlightState: "subsequent_departure", Reason: "old route disabled"}
	s.LandingEstimate = &flight.LandingEstimate{Status: "unavailable"}
	m = apply(m, snapshotMsg(s))
	if !strings.Contains(ansi.Strip(m.View().Content), "SUBSEQUENT DEPARTURE") || m.lastPhase != "" {
		t.Fatal("subsequent departure retained the old flight phase or estimates")
	}
}

func TestCopenhagenSurfaceEvidenceRemainsVisibleAfterTrackingLoss(t *testing.T) {
	base := time.Date(2026, 10, 19, 21, 26, 1, 0, time.UTC)
	airport := &flight.Airport{IATA: "CPH", Latitude: ptr(55.6179), Longitude: ptr(12.656), ElevationFeet: ptr(17.0)}
	var detector arrival.Detector
	var last flight.Aircraft
	var assessment *flight.ArrivalAssessment
	for _, step := range []struct {
		offset                    int
		ground                    bool
		lat, lon, altitude, speed float64
	}{
		{-41, false, 55.57, 12.55, 700, 140}, {-11, false, 55.596, 12.602, 200, 130},
		{0, true, 55.6049, 12.6232, 0, 56}, {5, true, 55.60594, 12.62481, 0, 56},
	} {
		at := base.Add(time.Duration(step.offset) * time.Second)
		last = flight.Aircraft{Hex: "4787a0", Callsign: "NSZ3235", OnGround: ptr(step.ground), Latitude: ptr(step.lat), Longitude: ptr(step.lon), AltitudeFeet: ptr(step.altitude), GroundSpeed: ptr(step.speed), PositionUpdated: &at, LastContact: &at}
		assessment = detector.Update(at, airport, []flight.Aircraft{last})
	}
	if assessment.Status != "likely_landed" {
		t.Fatalf("fixture did not reproduce landing: %+v", assessment)
	}
	now := base.Add(8*time.Minute + 44*time.Second)
	assessment = detector.Update(now, airport, nil)
	s := flight.Snapshot{CheckedAt: now, Query: "NSZ3235", Callsign: "NSZ3235", Source: "ADSB.lol", Status: "not_visible", LastObserved: []flight.Aircraft{last}, Destination: &flight.Destination{Airport: *airport}, Arrival: assessment}
	m := newModel(s, 30*time.Second)
	m = apply(m, snapshotMsg(s))
	for _, size := range [][2]int{{110, 32}, {80, 24}, {60, 24}} {
		m = apply(m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		view := ansi.Strip(m.View().Content)
		for _, want := range []string{"Last inferred: LIKELY LANDED", "Retained surface: 2 fixes / 5s", "Last surface: 21:26:06Z", "NOT CURRENT", "NOT VISIBLE"} {
			if !strings.Contains(view, want) {
				t.Errorf("size %v missing %q:\n%s", size, want, view)
			}
		}
		for _, wrong := range []string{"Gathering observations", "Surface: unavailable", "Arrival: UNKNOWN"} {
			if strings.Contains(view, wrong) {
				t.Errorf("misleading %q remained in dashboard:\n%s", wrong, view)
			}
		}
	}
	if !strings.Contains(ansi.Strip(m.help(110)), "Surface reports: 2; last surface observation: 2026-10-19T21:26:06Z") {
		t.Fatal("help lost exact surface evidence timestamps")
	}
}

func TestRunCancelsTrackerOnQuitAndContextCancellation(t *testing.T) {
	for _, action := range []string{"q", "cancel"} {
		t.Run(action, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			input, keys := io.Pipe()
			defer input.Close()
			defer keys.Close()
			started, stopped := make(chan struct{}), make(chan struct{})
			result := make(chan error, 1)
			go func() {
				result <- Run(ctx, input, io.Discard, flight.Snapshot{Query: "TEST", Source: "ADSB.fi"}, 30*time.Second,
					func(ctx context.Context, emit func(flight.Snapshot) error) error {
						defer close(stopped)
						close(started)
						<-ctx.Done()
						return ctx.Err()
					})
			}()
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				t.Fatal("tracker failed to start")
			}
			if action == "q" {
				if _, err := io.WriteString(keys, "q"); err != nil {
					t.Fatal(err)
				}
			} else {
				cancel()
			}
			select {
			case err := <-result:
				if action == "q" && err != nil {
					t.Fatalf("quit returned an error: %v", err)
				}
				if action == "cancel" && !errors.Is(err, context.Canceled) {
					t.Fatalf("context cancellation lost: %v", err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("dashboard did not stop")
			}
			select {
			case <-stopped:
			default:
				t.Fatal("dashboard returned before tracker shutdown")
			}
		})
	}
}

func modernFixtures(at time.Time) []flight.Snapshot {
	altitudes := []float64{1100, 950, 820, 700, 580, 470, 380, 300}
	speeds := []float64{190, 175, 160, 148, 138, 131, 127, 125}
	rates := []float64{-1400, -1250, -1100, -980, -860, -760, -690, -640}
	tracks := []float64{4, 5, 6, 7, 8, 9, 10, 10}
	distances := []float64{8.5, 7.6, 6.8, 6.0, 5.2, 4.4, 3.5, 2.7}
	touchdown := at.Add(2 * time.Minute)
	frames := make([]flight.Snapshot, 0, len(altitudes))
	for i := range altitudes {
		t := at.Add(-time.Duration(len(altitudes)-1-i) * 5 * time.Second)
		s := fixture(t)
		s.Tracking = &flight.TrackingInfo{Lookup: flight.Target{Kind: flight.ByHex, Value: "4aca87"}, LockedHex: "4aca87", FlightState: "tracking", Reason: "fixture"}
		s.Aircraft[0].Callsign = "NSZ4366"
		s.Aircraft[0].AltitudeFeet = ptr(altitudes[i])
		s.Aircraft[0].GroundSpeed = ptr(speeds[i])
		s.Aircraft[0].VerticalRate = ptr(rates[i])
		s.Aircraft[0].Track = ptr(tracks[i])
		fraction := float64(i) / float64(len(altitudes)-1)
		s.Aircraft[0].Latitude = ptr(59.63 - 0.02172*fraction)
		s.Aircraft[0].Longitude = ptr(17.88 + 0.02298*fraction)
		s.LandingEstimate.TouchdownAt = &touchdown
		s.LandingEstimate.DistanceNM = ptr(distances[i])
		s.LandingEstimate.Phase = "descent"
		if i >= 5 {
			s.LandingEstimate.Phase = "approach"
		}
		frames = append(frames, s)
	}
	return frames
}

func longTrendFixtures(at time.Time, calculated, onGround bool) []flight.Snapshot {
	const count = 40
	touchdown := at.Add(2 * time.Minute)
	frames := make([]flight.Snapshot, 0, count)
	for i := 0; i < count; i++ {
		t := at.Add(-time.Duration(count-1-i) * time.Second)
		s := fixture(t)
		s.Tracking = &flight.TrackingInfo{Lookup: flight.Target{Kind: flight.ByHex, Value: "4aca87"}, LockedHex: "4aca87", FlightState: "tracking", Reason: "fixture"}
		s.Aircraft[0].Callsign = "NSZ4366"
		s.Aircraft[0].AltitudeFeet = ptr(300 + float64(i)*10)
		s.Aircraft[0].GroundSpeed = ptr(120 + float64(i%10))
		s.Aircraft[0].VerticalRate = ptr(-640.0)
		s.Aircraft[0].Track = ptr(10.0)
		if calculated {
			s.Aircraft[0].GroundSpeed = nil
			s.Aircraft[0].Calculated = &flight.CalculatedKinematics{GroundSpeed: &flight.CalculatedMeasurement{
				Value: 120 + float64(i%10), Unit: "kt", WindowStart: t.Add(-time.Minute), WindowEnd: t, Samples: 3, Method: "fixture",
			}}
		}
		if onGround {
			s.Aircraft[0].OnGround = ptr(true)
			s.Aircraft[0].AltitudeFeet = ptr(0.0)
		}
		fraction := float64(i) / float64(count-1)
		s.Aircraft[0].Latitude = ptr(59.63 - 0.02172*fraction)
		s.Aircraft[0].Longitude = ptr(17.88 + 0.02298*fraction)
		s.LandingEstimate.TouchdownAt = &touchdown
		s.LandingEstimate.DistanceNM = ptr(2.7)
		s.LandingEstimate.Phase = "approach"
		frames = append(frames, s)
	}
	return frames
}

// A separate process in a PTY exercises real terminal cleanup without changing
// the parent test runner's terminal. Enabled explicitly by the smoke harness.
func modernSwedaviaFixtures(at time.Time) []flight.Snapshot {
	frames := modernFixtures(at)
	day := time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, time.UTC)
	scheduled := day.Add(15 * time.Hour)
	actual := day.Add(14*time.Hour + 59*time.Minute + 53*time.Second)
	arrivalScheduled := day.Add(16*time.Hour + 15*time.Minute)
	for i := range frames {
		s := &frames[i]
		s.Query, s.Callsign = "SAS409", "SAS409"
		s.Route = &flight.Route{
			Airline: "Scandinavian Airlines",
			Origin:  flight.Airport{IATA: "ARN"}, Destination: flight.Airport{IATA: "CPH"},
		}
		s.Destination = &flight.Destination{Airport: flight.Airport{IATA: "CPH"}, Source: "adsbdb"}
		if len(s.Aircraft) > 0 {
			s.Aircraft[0].Callsign = "SAS409"
			s.Aircraft[0].Type = "A20N"
			s.Aircraft[0].Registration = "SE-ROO"
		}
		if s.LandingEstimate != nil {
			s.LandingEstimate.MinutesRemaining = ptr(2.0)
		}
		s.AirportReport = &flight.AirportReport{
			Source: "Swedavia", Airport: "ARN", Direction: "departures", Date: day.Format("2006-01-02"),
			Match: "matched", NextCheckAt: s.CheckedAt.Add(5 * time.Minute),
			Flight: &flight.ScheduledFlight{
				FlightID: "SK409", Callsign: "SAS409", Registration: "SE-ROO",
				Airline: "Scandinavian Airlines",
				Origin:  flight.Airport{IATA: "ARN"}, Destination: flight.Airport{IATA: "CPH"},
				Departure:  flight.FlightTimes{Scheduled: &scheduled, Actual: &actual},
				Arrival:    flight.FlightTimes{Scheduled: &arrivalScheduled},
				StatusCode: "ACT", StatusText: "Active",
				Terminal: "T5", Gate: "E5",
				FetchedAt: s.CheckedAt.Add(-5 * time.Second),
			},
		}
	}
	return frames
}

func modernSwedaviaEstimatedFixtures(at time.Time) []flight.Snapshot {
	frames := modernSwedaviaFixtures(at)
	day := time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, time.UTC)
	estimated := day.Add(15*time.Hour + 7*time.Minute)
	for i := range frames {
		f := frames[i].AirportReport.Flight
		f.Departure.Actual = nil
		f.Departure.Estimated = &estimated
	}
	return frames
}

func modernSwedaviaAirlineFallbackFixtures(at time.Time) []flight.Snapshot {
	frames := modernSwedaviaFixtures(at)
	for i := range frames {
		frames[i].Route.Airline = "Nordic Route Air"
		frames[i].AirportReport.Flight.Airline = ""
	}
	return frames
}

func TestDashboardTerminalHelper(t *testing.T) {
	mode := os.Getenv("AEROLATCH_TUI_TEST")
	if mode == "" {
		t.Skip("PTY smoke helper")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if mode == "cancel" {
		go func() { time.Sleep(400 * time.Millisecond); cancel() }()
	}
	theme, err := ResolveTheme(os.Getenv("AEROLATCH_THEME"))
	if err != nil {
		t.Fatal(err)
	}
	options := RunOptions{Theme: theme}
	if mode == "modern" || mode == "modern-swedavia" || mode == "modern-long" ||
		mode == "modern-long-calculated" || mode == "modern-swedavia-estimated" || mode == "modern-swedavia-airline" {
		options.Recorder = &fakeRecorder{status: RecorderStatus{Filename: "NSZ4366.ndjson"}}
		options.Web = &fakeWebLauncher{url: "http://127.0.0.1:4321/s/screenshot-preview/"}
	}
	err = RunWithOptions(ctx, os.Stdin, os.Stdout, flight.Snapshot{Query: "NSZ4366", Callsign: "NSZ4366", Source: "ADSB.fi"}, 30*time.Second,
		func(ctx context.Context, emit func(flight.Snapshot) error) error {
			frames := []flight.Snapshot{fixture(time.Now().UTC())}
			if mode == "calculated" {
				frames = calculatedFixtures(time.Now().UTC().Add(-time.Minute))
			}
			if mode == "modern" {
				frames = modernFixtures(time.Now().UTC())
			}
			if mode == "modern-swedavia" {
				frames = modernSwedaviaFixtures(time.Now().UTC())
			}
			if mode == "modern-long" {
				frames = longTrendFixtures(time.Now().UTC(), false, false)
			}
			if mode == "modern-long-calculated" {
				frames = longTrendFixtures(time.Now().UTC(), true, false)
			}
			if mode == "modern-swedavia-estimated" {
				frames = modernSwedaviaEstimatedFixtures(time.Now().UTC())
			}
			if mode == "modern-swedavia-airline" {
				frames = modernSwedaviaAirlineFallbackFixtures(time.Now().UTC())
			}
			if mode == "arrival-active" || mode == "arrival-stale" {
				at := time.Now().UTC()
				if mode == "arrival-stale" {
					at = at.Add(-100 * time.Second)
				}
				s := matchedSwedaviaFixture(at)
				if mode == "arrival-stale" {
					s.AirportReport.Stale = true
					s.Inspection = &flight.InspectionInfo{UpdatedAt: time.Now().UTC(), RouteStatus: "available"}
				}
				frames = []flight.Snapshot{s}
			}
			for _, s := range frames {
				if err := emit(s); err != nil {
					return err
				}
			}
			if mode == "fatal" {
				return errors.New("test provider failure")
			}
			<-ctx.Done()
			return ctx.Err()
		}, options)
	if mode == "fatal" {
		if err == nil || err.Error() != "test provider failure" {
			t.Fatalf("fatal error lost: %v", err)
		}
	} else if mode == "cancel" {
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation error lost: %v", err)
		}
	} else if err != nil {
		t.Fatal(err)
	}
}

func TestRadarResponsiveBoundariesFitAndSwitchMetrics(t *testing.T) {
	at := time.Date(2026, 10, 17, 21, 9, 31, 0, time.UTC)
	widths := []int{38, 59, 60, 75, 76, 99, 100, 111, 112, 140}
	heights := []int{24}
	type sizeCase struct {
		width, height int
	}
	var cases []sizeCase
	for _, width := range widths {
		for _, height := range heights {
			cases = append(cases, sizeCase{width, height})
		}
	}
	for _, height := range []int{12, 14, 18, 21, 22, 24, 32} {
		cases = append(cases, sizeCase{80, height})
	}
	for _, size := range cases {
		t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
			m := newModel(fixture(at), 30*time.Second)
			m = apply(m, tea.WindowSizeMsg{Width: size.width, Height: size.height})
			m = apply(m, snapshotMsg(fixture(at)))
			view := ansi.Strip(m.View().Content)
			lines := strings.Split(view, "\n")
			if len(lines) > size.height {
				t.Fatalf("view height %d exceeds %d", len(lines), size.height)
			}
			for _, line := range lines {
				if ansi.StringWidth(line) > size.width {
					t.Fatalf("line too wide (%d > %d): %q", ansi.StringWidth(line), size.width, line)
				}
			}
			for _, want := range []string{"AEROLATCH", "NSZ4366", "LIVE"} {
				if !strings.Contains(view, want) {
					t.Errorf("missing %q:\n%s", want, view)
				}
			}
			for _, want := range []string{"ALTITUDE", "GROUND SPEED", "VERTICAL RATE", "ROUGH TOUCHDOWN"} {
				if !strings.Contains(view, want) {
					t.Errorf("view missing %q:\n%s", want, view)
				}
			}
			for _, border := range []string{"╭", "╮", "╰", "╯", "│"} {
				if strings.Contains(view, border) {
					t.Errorf("view rendered card border %q:\n%s", border, view)
				}
			}
			hasSplitLabelValue := false
			hasJoinedLabelValue := false
			for _, line := range strings.Split(view, "\n") {
				if strings.Contains(line, "ALTITUDE") && strings.Contains(line, "300 ft") {
					hasJoinedLabelValue = true
				}
				if strings.Contains(line, "ALTITUDE") && !strings.Contains(line, "300 ft") {
					hasSplitLabelValue = true
				}
			}
			if chooseMetricLayout(size.width, size.height) == metricModeCards {
				if !hasSplitLabelValue || hasJoinedLabelValue {
					t.Errorf("card mode did not split label and value rows:\n%s", view)
				}
			} else if !hasJoinedLabelValue || hasSplitLabelValue {
				t.Errorf("row mode did not keep label and value on one row:\n%s", view)
			}
			helpView := ansi.Strip(apply(m, tea.KeyPressMsg{Code: '?', Text: "?"}).View().Content)
			helpLines := strings.Split(helpView, "\n")
			if len(helpLines) > size.height {
				t.Fatalf("help height %d exceeds %d", len(helpLines), size.height)
			}
			for _, line := range helpLines {
				if ansi.StringWidth(line) > size.width {
					t.Fatalf("help overflow (%d > %d): %q", ansi.StringWidth(line), size.width, line)
				}
			}
			fullHelp := ansi.Strip(m.help(size.width - 2))
			for _, line := range strings.Split(fullHelp, "\n") {
				if ansi.StringWidth(line) > size.width-2 {
					t.Fatalf("full help overflow (%d > %d): %q", ansi.StringWidth(line), size.width-2, line)
				}
			}
			for _, want := range []string{"HELP / EVIDENCE DETAILS", "Route: Reference: VCE → ARN", "Aircraft: SE-RTG · B38M", "Position:", "Fix:", "Arrival evidence:"} {
				if !strings.Contains(fullHelp, want) {
					t.Errorf("help missing %q:\n%s", want, fullHelp)
				}
			}
		})
	}
}

func TestRadarCriticalStatesVisibleWithoutHelp(t *testing.T) {
	at := time.Date(2026, 10, 17, 21, 9, 31, 0, time.UTC)
	type stateCase struct {
		name  string
		model func() model
		want  []string
		help  []string
	}
	cases := []stateCase{
		{
			name: "provider error",
			model: func() model {
				s := fixture(at)
				s.Status, s.Aircraft, s.Error = "retrying", nil, "ADSB.fi: rate limit reached (HTTP 429)"
				m := newModel(flight.Snapshot{}, 30*time.Second)
				return apply(m, snapshotMsg(s))
			},
			want: []string{"PROVIDER ERROR", "rate limit reached", "RETRYING", "FIX ", "POSITION ", "RECENT EVENTS"},
			help: []string{"Error: ADSB.fi: rate limit reached (HTTP 429)"},
		},
		{
			name: "stale observation",
			model: func() model {
				m := newModel(flight.Snapshot{}, 30*time.Second)
				m = apply(m, snapshotMsg(fixture(at)))
				return apply(m, tickMsg(at.Add(100*time.Second)))
			},
			want: []string{"STALE", "Last phase: approach", "Last report: AIRBORNE", "FIX ", "POSITION ", "RECENT EVENTS"},
			help: []string{"Arrival evidence: Last report: AIRBORNE"},
		},
		{
			name: "retained observation",
			model: func() model {
				s := fixture(at)
				observed := s.Aircraft
				first := at.Add(-10 * time.Second)
				last := at.Add(-5 * time.Second)
				s.Status, s.Aircraft = "not_visible", nil
				s.LastObserved = observed
				s.Arrival = &flight.ArrivalAssessment{
					Status: "likely_landed", Historical: true, Reason: "previous surface evidence retained",
					SurfaceReports: 2, FirstSurfaceAt: &first, LastSurfaceAt: &last,
				}
				m := newModel(flight.Snapshot{}, 30*time.Second)
				return apply(m, snapshotMsg(s))
			},
			want: []string{"NOT CURRENT", "NOT VISIBLE", "Last inferred: LIKELY LANDED", "Retained surface: 2 fixes / 5s", "Last surface:", "FIX ", "POSITION "},
			help: []string{"retained observation", "Surface reports: 2"},
		},
		{
			name: "clock skew",
			model: func() model {
				s := fixture(at)
				future := at.Add(10 * time.Second)
				s.Aircraft[0].PositionUpdated = &future
				m := newModel(flight.Snapshot{}, 30*time.Second)
				return apply(m, snapshotMsg(s))
			},
			want: []string{"CLOCK SKEW", "ahead of clock", "FIX ", "POSITION "},
			help: []string{"Fix: "},
		},
	}
	for _, tc := range cases {
		for _, size := range [][2]int{{80, 24}, {60, 24}} {
			t.Run(fmt.Sprintf("%s-%dx%d", tc.name, size[0], size[1]), func(t *testing.T) {
				m := apply(tc.model(), tea.WindowSizeMsg{Width: size[0], Height: size[1]})
				view := ansi.Strip(m.View().Content)
				lines := strings.Split(view, "\n")
				if len(lines) > size[1] {
					t.Fatalf("view height %d exceeds %d", len(lines), size[1])
				}
				for _, line := range lines {
					if ansi.StringWidth(line) > size[0] {
						t.Fatalf("line overflow (%d > %d): %q", ansi.StringWidth(line), size[0], line)
					}
				}
				for _, want := range tc.want {
					if !strings.Contains(view, want) {
						t.Errorf("primary view missing %q:\n%s", want, view)
					}
				}
				helpText := ansi.Strip(m.help(size[0] - 2))
				for _, want := range tc.help {
					if !strings.Contains(helpText, want) {
						t.Errorf("help missing %q:\n%s", want, helpText)
					}
				}
			})
		}
	}
}

func TestRadarMultipleMatchesStayAmbiguousInPrimaryView(t *testing.T) {
	at := time.Date(2026, 10, 17, 21, 9, 31, 0, time.UTC)
	s := fixture(at)
	s.Status = "multiple_matches"
	s.Aircraft = append(s.Aircraft, s.Aircraft[0])
	s.Aircraft[1].Hex = "abc002"
	m := newModel(flight.Snapshot{}, 30*time.Second)
	m = apply(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	m = apply(m, snapshotMsg(s))
	view := ansi.Strip(m.View().Content)
	for _, want := range []string{"AMBIGUOUS", "2 matches; no unique aircraft", "ALTITUDE", "FIX ", "POSITION "} {
		if !strings.Contains(view, want) {
			t.Errorf("multi-match view missing %q:\n%s", want, view)
		}
	}
}

func TestRadarNarrowHeaderFallbacksPreserveBrandAndState(t *testing.T) {
	at := time.Date(2026, 10, 17, 21, 9, 31, 0, time.UTC)
	m := newModel(fixture(at), 30*time.Second)
	m.recording = RecorderStatus{Active: true, Filename: "a-very-long-interactive-recording-name.ndjson"}
	m = apply(m, tea.WindowSizeMsg{Width: 38, Height: 24})
	m = apply(m, snapshotMsg(fixture(at)))
	view := ansi.Strip(m.View().Content)
	for _, want := range []string{"AEROLATCH", "REC ", "LIVE"} {
		if !strings.Contains(view, want) {
			t.Errorf("narrow active recording header missing %q:\n%s", want, view)
		}
	}
	for _, line := range strings.Split(view, "\n") {
		if ansi.StringWidth(line) > 38 {
			t.Fatalf("narrow active recording overflow: %q", line)
		}
	}

	replay := newModel(fixture(at), 30*time.Second)
	replay.replay = true
	replay = apply(replay, tea.WindowSizeMsg{Width: 38, Height: 24})
	replay = apply(replay, snapshotMsg(fixture(at)))
	replay = apply(replay, doneMsg{})
	view = ansi.Strip(replay.View().Content)
	for _, want := range []string{"AEROLATCH", "REPLAY · STOPPED"} {
		if !strings.Contains(view, want) {
			t.Errorf("narrow replay header missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "LIVE") {
		t.Errorf("narrow replay header advertised LIVE:\n%s", view)
	}
	for _, line := range strings.Split(view, "\n") {
		if ansi.StringWidth(line) > 38 {
			t.Fatalf("narrow replay overflow: %q", line)
		}
	}
}

func TestTrackHeaderFooterSpanViewportWhileBodyStaysCompact(t *testing.T) {
	at := time.Date(2026, 10, 17, 21, 9, 31, 0, time.UTC)
	for _, width := range []int{80, 100, 120, 140} {
		t.Run(fmt.Sprintf("%d", width), func(t *testing.T) {
			m := newModel(fixture(at), 30*time.Second)
			m = apply(m, tea.WindowSizeMsg{Width: width, Height: 24})
			m = apply(m, snapshotMsg(fixture(at)))
			lines := strings.Split(ansi.Strip(m.View().Content), "\n")
			viewport := viewportWidth(width)
			for _, line := range lines {
				if ansi.StringWidth(line) > width-1 {
					t.Fatalf("terminal %d overflowed viewport margins: %q", width, line)
				}
			}
			if got := ansi.StringWidth(lines[0]); got != viewport+1 || !strings.HasSuffix(lines[0], "● LIVE") {
				t.Fatalf("header did not align status to viewport edge at width %d: width=%d %q", width, got, lines[0])
			}
			bodyFound := false
			for _, line := range lines {
				if strings.Contains(line, "ALTITUDE") {
					bodyFound = true
					if got := ansi.StringWidth(line); got > maxTrackContentWidth+1 {
						t.Fatalf("track body exceeded compact cap at width %d: width=%d %q", width, got, line)
					}
				}
			}
			if !bodyFound {
				t.Fatal("metric body row not found")
			}
			if strings.Contains(strings.Join(lines, "\n"), "╭") {
				t.Fatal("track view rendered a card border")
			}
		})
	}
}

func countBlankLinesBefore(lines []string, index int) int {
	count := 0
	for i := index - 1; i >= 0 && strings.TrimSpace(lines[i]) == ""; i-- {
		count++
	}
	return count
}

func countBlankLinesAfter(lines []string, index int) int {
	count := 0
	for i := index + 1; i < len(lines) && strings.TrimSpace(lines[i]) == ""; i++ {
		count++
	}
	return count
}

func TestMetricGridPaddingAndSpacingAreBalanced(t *testing.T) {
	at := time.Date(2026, 10, 17, 21, 9, 31, 0, time.UTC)
	cases := []struct {
		width, height int
		wantBlanks    int
		wantMetric    int
	}{
		{120, 32, 2, 11}, // tall cards: top/bottom card padding plus gaps above/below grid
		{80, 24, 1, 7},   // compact cards: side gaps only, no card vertical padding
		{60, 24, 1, 7},
		{60, 18, 0, 4}, // condensed rows: no vertical padding or grid gap rows
		{38, 24, 1, 4},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("%dx%d", tc.width, tc.height), func(t *testing.T) {
			m := newModel(fixture(at), 30*time.Second)
			m = apply(m, tea.WindowSizeMsg{Width: tc.width, Height: tc.height})
			m = apply(m, snapshotMsg(fixture(at)))
			width := trackContentWidth(tc.width)
			if got := len(m.metricSection(width)); got != tc.wantMetric {
				t.Fatalf("metric section height = %d, want %d", got, tc.wantMetric)
			}
			view := ansi.Strip(m.View().Content)
			lines := strings.Split(view, "\n")
			if len(lines) > tc.height {
				t.Fatalf("view height %d exceeds %d", len(lines), tc.height)
			}
			for _, line := range lines {
				if ansi.StringWidth(line) > tc.width {
					t.Fatalf("view overflow (%d > %d): %q", ansi.StringWidth(line), tc.width, line)
				}
			}
			firstMetric := -1
			lastMetricLabel := -1
			for i, line := range lines {
				if strings.Contains(line, "ALTITUDE") && firstMetric < 0 {
					firstMetric = i
				}
				if strings.Contains(line, "ROUGH TOUCHDOWN") {
					lastMetricLabel = i
				}
			}
			if firstMetric < 0 || lastMetricLabel < 0 {
				t.Fatalf("metric grid missing:\n%s", view)
			}
			lastMetricContent := lastMetricLabel
			for lastMetricContent+1 < len(lines) && strings.TrimSpace(lines[lastMetricContent+1]) != "" {
				lastMetricContent++
			}
			above := countBlankLinesBefore(lines, firstMetric)
			below := countBlankLinesAfter(lines, lastMetricContent)
			if above != tc.wantBlanks || below != tc.wantBlanks || above != below {
				t.Fatalf("grid spacing unbalanced: above=%d below=%d want=%d\n%s", above, below, tc.wantBlanks, view)
			}
			if vertical := metricCardsVerticalPadding(tc.height) && chooseMetricLayout(tc.width, tc.height) == metricModeCards; vertical {
				if tc.height == 32 && above < 2 {
					t.Fatalf("tall card padding not visible: above=%d below=%d", above, below)
				}
			}
			if chooseMetricLayout(tc.width, tc.height) == metricModeRows && strings.Contains(view, "╭") {
				t.Fatalf("compact rows rendered card borders:\n%s", view)
			}
		})
	}
}

func TestMetricCardsEqualHeightWithUnavailableContent(t *testing.T) {
	at := time.Date(2026, 10, 17, 21, 9, 31, 0, time.UTC)
	s := flight.Snapshot{Query: "EMPTY1", Source: "ADSB.fi", Status: "connecting", CheckedAt: at}
	m := newModel(s, 30*time.Second)
	m = apply(m, tea.WindowSizeMsg{Width: 120, Height: 32})
	for _, width := range []int{34, 38} {
		cards := m.metricCards(width)
		if len(cards) != 4 {
			t.Fatalf("metric cards = %d, want 4", len(cards))
		}
		seen := -1
		for _, card := range cards {
			h := len(renderMetricCard(m.styles, card, width, m.height >= 28))
			if seen == -1 {
				seen = h
			} else if h != seen {
				t.Fatalf("card %q height = %d, want %d", card.Label, h, seen)
			}
		}
		if seen != 5 {
			t.Fatalf("tall unavailable cards height = %d, want 5", seen)
		}
	}
}

type sparklineRunSpan struct {
	start, end int
}

func sparklineRunSpans(line string) []sparklineRunSpan {
	const glyphs = "▁▂▃▄▅▆▇█"
	spans := []sparklineRunSpan{}
	column, start := 0, -1
	for _, r := range line {
		width := ansi.StringWidth(string(r))
		if strings.ContainsRune(glyphs, r) {
			if start < 0 {
				start = column
			}
		} else if start >= 0 {
			spans = append(spans, sparklineRunSpan{start: start, end: column})
			start = -1
		}
		column += width
	}
	if start >= 0 {
		spans = append(spans, sparklineRunSpan{start: start, end: column})
	}
	return spans
}

func sparklineRunWidths(line string) []int {
	spans := sparklineRunSpans(line)
	widths := make([]int, len(spans))
	for i, span := range spans {
		widths[i] = span.end - span.start
	}
	return widths
}

func metricRowLines(lines []string) (altitudeLine, speedLine string) {
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "ALTITUDE ") {
			altitudeLine = line
		}
		if strings.HasPrefix(trimmed, "GROUND S") {
			speedLine = line
		}
	}
	return altitudeLine, speedLine
}

func TestMetricSparklinesShareFullWidthWithLongTrends(t *testing.T) {
	at := time.Date(2026, 10, 17, 21, 9, 31, 0, time.UTC)
	states := []struct {
		name       string
		calculated bool
		onGround   bool
		cardWidth  int
		rowWidth   int
	}{
		{name: "normal", cardWidth: 34, rowWidth: 32},
		{name: "calculated speed", calculated: true, cardWidth: 34, rowWidth: 31},
		{name: "on-ground altitude", onGround: true, cardWidth: 15, rowWidth: 13},
	}
	sizes := []struct{ width, height int }{{120, 32}, {80, 24}, {60, 18}}
	for _, state := range states {
		for _, size := range sizes {
			t.Run(fmt.Sprintf("%s/%dx%d", state.name, size.width, size.height), func(t *testing.T) {
				m := newModel(flight.Snapshot{}, 30*time.Second)
				m = apply(m, tea.WindowSizeMsg{Width: size.width, Height: size.height})
				for _, s := range longTrendFixtures(at, state.calculated, state.onGround) {
					m = apply(m, snapshotMsg(s))
				}
				if len(m.points) != 40 {
					t.Fatalf("long-trend point count = %d, want 40", len(m.points))
				}
				view := ansi.Strip(m.View().Content)
				assertViewFits(t, view, size.width, size.height)
				lines := strings.Split(view, "\n")
				cards := chooseMetricLayout(size.width, size.height) == metricModeCards
				if state.calculated {
					if cards && !strings.Contains(view, "SPD~ · ~ calc") {
						t.Fatalf("calculated-speed heading note missing:\n%s", view)
					}
					if !cards && (!strings.Contains(view, "GROUND SPD~") || strings.Contains(view, "SPD~ · ~ calc")) {
						t.Fatalf("calculated-speed compact label marker incorrect:\n%s", view)
					}
				}
				if state.onGround && !strings.Contains(view, "surface report") {
					t.Fatalf("on-ground altitude caption missing:\n%s", view)
				}
				expected := state.rowWidth
				if cards {
					expected = state.cardWidth
				}
				var widths []int
				if cards {
					labelIndex := -1
					for i, line := range lines {
						if strings.Contains(line, "ALTITUDE") && strings.Contains(line, "GROUND SPEED") {
							labelIndex = i
							break
						}
					}
					if labelIndex < 0 || labelIndex+2 >= len(lines) {
						t.Fatalf("metric card detail row missing:\n%s", view)
					}
					widths = sparklineRunWidths(lines[labelIndex+2])
					if len(widths) != 2 {
						t.Fatalf("metric card detail sparkline runs = %v, want 2:\n%s", widths, lines[labelIndex+2])
					}
				} else {
					altLine, speedLine := metricRowLines(lines)
					altWidths, speedWidths := sparklineRunWidths(altLine), sparklineRunWidths(speedLine)
					if len(altWidths) != 1 || len(speedWidths) != 1 {
						t.Fatalf("metric row sparkline runs altitude=%v speed=%v\n%s", altWidths, speedWidths, view)
					}
					widths = []int{altWidths[0], speedWidths[0]}
				}
				if widths[0] != expected || widths[1] != expected {
					t.Fatalf("sparkline widths = %v, want both %d at %dx%d\n%s", widths, expected, size.width, size.height, view)
				}
				if state.name == "normal" && expected <= 20 {
					t.Fatalf("normal sparkline width still capped at 20 or less: %d", expected)
				}
			})
		}
	}
}

func TestCompactMetricSparklinesAlignColumns(t *testing.T) {
	at := time.Date(2026, 10, 17, 21, 9, 31, 0, time.UTC)
	states := []struct {
		name       string
		calculated bool
		onGround   bool
		longValues bool
	}{
		{name: "normal"},
		{name: "calculated speed", calculated: true},
		{name: "on-ground altitude", onGround: true},
		{name: "long values", longValues: true},
		{name: "long calculated values", calculated: true, longValues: true},
	}
	sizes := []struct{ width, height int }{{60, 18}, {38, 18}}
	for _, state := range states {
		for _, size := range sizes {
			t.Run(fmt.Sprintf("%s/%dx%d", state.name, size.width, size.height), func(t *testing.T) {
				frames := longTrendFixtures(at, state.calculated, state.onGround)
				if state.longValues {
					for i := range frames {
						frames[i].Aircraft[0].AltitudeFeet = ptr(123456.0)
						if state.calculated {
							frames[i].Aircraft[0].Calculated.GroundSpeed.Value = 1234
						} else {
							frames[i].Aircraft[0].GroundSpeed = ptr(1234.0)
						}
					}
				}
				m := newModel(flight.Snapshot{}, 30*time.Second)
				m = apply(m, tea.WindowSizeMsg{Width: size.width, Height: size.height})
				for _, s := range frames {
					m = apply(m, snapshotMsg(s))
				}
				view := ansi.Strip(m.View().Content)
				assertViewFits(t, view, size.width, size.height)
				if state.calculated && (!strings.Contains(view, "GROUND SPD~") || strings.Contains(view, "SPD~ · ~ calc")) {
					t.Fatalf("calculated-speed compact label marker incorrect:\n%s", view)
				}
				if size.width == 60 {
					if state.onGround && !strings.Contains(view, "surface report") {
						t.Fatalf("on-ground altitude caption missing:\n%s", view)
					}
					if state.longValues && !strings.Contains(view, "123,456 ft") {
						t.Fatalf("long altitude value missing:\n%s", view)
					}
				}
				altLine, speedLine := metricRowLines(strings.Split(view, "\n"))
				if altLine == "" || speedLine == "" {
					t.Fatalf("compact metric rows missing:\n%s", view)
				}
				altRuns, speedRuns := sparklineRunSpans(altLine), sparklineRunSpans(speedLine)
				if len(altRuns) != 1 || len(speedRuns) != 1 {
					t.Fatalf("unexpected sparkline glyph capture altitude=%v speed=%v\n%s", altRuns, speedRuns, view)
				}
				if altRuns[0] != speedRuns[0] {
					t.Fatalf("sparkline columns differ altitude=%+v speed=%+v\n%s", altRuns[0], speedRuns[0], view)
				}
				if altRuns[0].end <= altRuns[0].start {
					t.Fatalf("empty sparkline run: %+v", altRuns[0])
				}
			})
		}
	}
}

func longTrendWithCalculatedPoint(at time.Time, calculatedIndex int) []flight.Snapshot {
	frames := longTrendFixtures(at, false, false)
	if calculatedIndex >= 0 && calculatedIndex < len(frames) {
		t := frames[calculatedIndex].CheckedAt
		frames[calculatedIndex].Aircraft[0].GroundSpeed = nil
		frames[calculatedIndex].Aircraft[0].Calculated = &flight.CalculatedKinematics{GroundSpeed: &flight.CalculatedMeasurement{
			Value: 125, Unit: "kt", WindowStart: t.Add(-time.Minute), WindowEnd: t, Samples: 3, Method: "fixture",
		}}
	}
	return frames
}

func TestCalculatedSpeedMarkerFollowsRenderedSparklineWindow(t *testing.T) {
	at := time.Date(2026, 10, 17, 21, 9, 31, 0, time.UTC)
	sizes := []struct{ width, height int }{{120, 32}, {80, 24}, {60, 18}}
	for _, size := range sizes {
		cards := chooseMetricLayout(size.width, size.height) == metricModeCards
		t.Run(fmt.Sprintf("included-older-than-20/%dx%d", size.width, size.height), func(t *testing.T) {
			m := newModel(flight.Snapshot{}, 30*time.Second)
			m = apply(m, tea.WindowSizeMsg{Width: size.width, Height: size.height})
			for _, s := range longTrendWithCalculatedPoint(at, 15) {
				m = apply(m, snapshotMsg(s))
			}
			if calculatedSpeedSeries(m.points, 20) {
				t.Fatal("fixture calculated point should be outside the newest 20")
			}
			view := ansi.Strip(m.View().Content)
			assertViewFits(t, view, size.width, size.height)
			if cards {
				if !strings.Contains(view, "SPD~ · ~ calc") {
					t.Fatalf("card calculated marker missing:\n%s", view)
				}
				labels := strings.Split(view, "\n")
				labelIndex := -1
				for i, line := range labels {
					if strings.Contains(line, "ALTITUDE") && strings.Contains(line, "GROUND SPEED") {
						labelIndex = i
						break
					}
				}
				if labelIndex < 0 || labelIndex+2 >= len(labels) {
					t.Fatalf("metric card rows missing:\n%s", view)
				}
				if strings.Contains(labels[labelIndex+2], "SPD~") {
					t.Fatalf("calculated marker remained in sparkline detail row:\n%s", labels[labelIndex+2])
				}
				widths := sparklineRunWidths(labels[labelIndex+2])
				if len(widths) != 2 || widths[0] != 34 || widths[1] != 34 {
					t.Fatalf("card sparklines shrank after adding marker: %v\n%s", widths, view)
				}
			} else {
				if !strings.Contains(view, "GROUND SPD~") || strings.Contains(view, "SPD~ · ~ calc") {
					t.Fatalf("compact calculated label marker missing or caption present:\n%s", view)
				}
				altLine, speedLine := metricRowLines(strings.Split(view, "\n"))
				altRuns, speedRuns := sparklineRunSpans(altLine), sparklineRunSpans(speedLine)
				if len(altRuns) != 1 || len(speedRuns) != 1 || altRuns[0] != speedRuns[0] || altRuns[0].end-altRuns[0].start != 32 {
					t.Fatalf("compact sparklines misaligned or shrunk: altitude=%v speed=%v\n%s", altRuns, speedRuns, view)
				}
			}
		})
		t.Run(fmt.Sprintf("excluded-outside-window/%dx%d", size.width, size.height), func(t *testing.T) {
			m := newModel(flight.Snapshot{}, 30*time.Second)
			m = apply(m, tea.WindowSizeMsg{Width: size.width, Height: size.height})
			for _, s := range longTrendWithCalculatedPoint(at, 0) {
				m = apply(m, snapshotMsg(s))
			}
			view := ansi.Strip(m.View().Content)
			assertViewFits(t, view, size.width, size.height)
			if strings.Contains(view, "SPD~") || strings.Contains(view, "GROUND SPD~") {
				t.Fatalf("calculated marker shown outside rendered window:\n%s", view)
			}
			if cards && !strings.Contains(view, "GROUND SPEED") {
				t.Fatalf("normal Ground Speed label missing:\n%s", view)
			}
		})
	}
}

func TestCompact60x18PreservesBorderlessRowsAndCriticalInformation(t *testing.T) {
	at := time.Date(2026, 10, 17, 21, 9, 31, 0, time.UTC)
	m := newModel(fixture(at), 30*time.Second)
	m = apply(m, tea.WindowSizeMsg{Width: 60, Height: 18})
	m = apply(m, snapshotMsg(fixture(at)))
	if chooseMetricLayout(60, 18) != metricModeRows || metricCardsVerticalPadding(18) {
		t.Fatal("60x18 must use compact borderless metric rows without tall card padding")
	}
	view := ansi.Strip(m.View().Content)
	lines := strings.Split(view, "\n")
	if len(lines) > 18 {
		t.Fatalf("60x18 view height %d exceeds 18", len(lines))
	}
	for _, line := range lines {
		if ansi.StringWidth(line) > 60 {
			t.Fatalf("60x18 overflow: %q", line)
		}
	}
	for _, want := range []string{"ALTITUDE      300 ft", "GROUND SPEED  125 kt", "VERTICAL RATE  -640 ft/min", "ROUGH TOUCHDOWN  ~21:11 UTC  2.7 nm · straight line", "FIX 1s", "ARRIVAL Airborne · Phase: approach · Airport active", "RECENT EVENTS", "[q] Quit"} {
		if !strings.Contains(view, want) {
			t.Errorf("60x18 view missing %q:\n%s", want, view)
		}
	}
	for _, forbidden := range []string{"╭", "╮", "╰", "╯", "│", "[1–"} {
		if strings.Contains(view, forbidden) {
			t.Errorf("60x18 view contained %q unexpectedly:\n%s", forbidden, view)
		}
	}
	firstMetric, lastMetric := -1, -1
	for i, line := range lines {
		if strings.Contains(line, "ALTITUDE") {
			firstMetric = i
		}
		if strings.Contains(line, "ROUGH TOUCHDOWN") {
			lastMetric = i
		}
	}
	if firstMetric < 0 || lastMetric < firstMetric {
		t.Fatalf("compact metric rows missing:\n%s", view)
	}
	if firstMetric > 0 && strings.TrimSpace(lines[firstMetric-1]) == "" {
		t.Fatalf("compact 60x18 has extra spacing above metrics:\n%s", view)
	}
	if lastMetric+1 < len(lines) && strings.TrimSpace(lines[lastMetric+1]) == "" {
		t.Fatalf("compact 60x18 has extra spacing below metrics:\n%s", view)
	}
}

func TestTrackHeaderBadgesRightAlignAcrossStatesAndSizes(t *testing.T) {
	at := time.Date(2026, 10, 17, 21, 9, 31, 0, time.UTC)
	states := []struct {
		name  string
		badge string
		build func() model
	}{
		{
			name: "live", badge: "● LIVE",
			build: func() model {
				m := newModel(fixture(at), 30*time.Second)
				return apply(m, snapshotMsg(fixture(at)))
			},
		},
		{
			name: "stale", badge: "▲ STALE",
			build: func() model {
				m := newModel(fixture(at), 30*time.Second)
				m = apply(m, snapshotMsg(fixture(at)))
				return apply(m, tickMsg(at.Add(100*time.Second)))
			},
		},
		{
			name: "connecting", badge: "◆ CONNECTING",
			build: func() model {
				return newModel(flight.Snapshot{Source: "ADSB.fi"}, 30*time.Second)
			},
		},
		{
			name: "stopped", badge: "■ STOPPED",
			build: func() model {
				m := newModel(fixture(at), 30*time.Second)
				m = apply(m, snapshotMsg(fixture(at)))
				return apply(m, doneMsg{})
			},
		},
		{
			name: "replay stopped", badge: "■ REPLAY · STOPPED",
			build: func() model {
				m := newModel(fixture(at), 30*time.Second)
				m = apply(m, snapshotMsg(fixture(at)))
				m.replay = true
				return apply(m, doneMsg{})
			},
		},
	}
	for _, size := range []struct{ width, height int }{{38, 24}, {60, 24}, {80, 24}, {120, 32}, {140, 32}} {
		for _, state := range states {
			t.Run(fmt.Sprintf("%s/%dx%d", state.name, size.width, size.height), func(t *testing.T) {
				m := state.build()
				m = apply(m, tea.WindowSizeMsg{Width: size.width, Height: size.height})
				rawLines := strings.Split(m.View().Content, "\n")
				if len(rawLines) != size.height {
					t.Fatalf("view height = %d, want %d", len(rawLines), size.height)
				}
				header := ansi.Strip(rawLines[0])
				if got := ansi.StringWidth(header); got != size.width-1 {
					t.Fatalf("header width = %d, want %d for one-cell margins: %q", got, size.width-1, header)
				}
				if !strings.HasSuffix(header, state.badge) {
					t.Fatalf("header %q does not end with %q", header, state.badge)
				}
				if strings.HasPrefix(header, "AEROLATCH") {
					t.Fatalf("header lacks outer margin: %q", header)
				}
				keys := strings.TrimSpace(ansi.Strip(rawLines[len(rawLines)-1]))
				if !strings.Contains(keys, "[?] Help") || !strings.Contains(keys, "[q] Quit") {
					t.Fatalf("anchored key hints missing Help/Quit: %q", keys)
				}
				if attribution := strings.TrimSpace(ansi.Strip(rawLines[len(rawLines)-2])); attribution == "" {
					t.Fatal("anchored attribution row is empty")
				}
			})
		}
	}
}

func TestTrackFooterAnchorsAcrossModesAndMinimumWidths(t *testing.T) {
	at := time.Date(2026, 10, 17, 21, 9, 31, 0, time.UTC)
	base := func() model {
		m := newModel(fixture(at), 30*time.Second)
		return apply(m, snapshotMsg(fixture(at)))
	}
	modes := []struct {
		name  string
		build func() model
	}{
		{name: "normal", build: base},
		{
			name: "detail", build: func() model {
				m := base()
				m.canReturn = true
				return m
			},
		},
		{
			name: "help", build: func() model {
				m := base()
				m.showHelp = true
				return m
			},
		},
		{
			name: "picker", build: func() model {
				m := base()
				m.themeState.openPicker()
				m.styles = m.themeState.palette()
				return m
			},
		},
		{
			name: "replay stopped", build: func() model {
				m := base()
				m.replay = true
				return apply(m, doneMsg{})
			},
		},
	}
	for _, size := range []struct{ width, height int }{{38, 12}, {38, 24}, {60, 18}, {80, 24}, {120, 32}} {
		for _, mode := range modes {
			t.Run(fmt.Sprintf("%s/%dx%d", mode.name, size.width, size.height), func(t *testing.T) {
				m := mode.build()
				m = apply(m, tea.WindowSizeMsg{Width: size.width, Height: size.height})
				raw := m.View().Content
				rawLines := strings.Split(raw, "\n")
				if len(rawLines) != size.height {
					t.Fatalf("view height = %d, want %d", len(rawLines), size.height)
				}
				for _, line := range rawLines {
					if ansi.StringWidth(ansi.Strip(line)) > size.width-1 {
						t.Fatalf("row overflowed one-cell margins: %q", ansi.Strip(line))
					}
				}
				last := strings.TrimSpace(ansi.Strip(rawLines[len(rawLines)-1]))
				if last == "" {
					t.Fatalf("footer not anchored at bottom:\n%s", ansi.Strip(raw))
				}
				switch mode.name {
				case "help":
					if !strings.HasPrefix(last, "[?] Close Help   [q] Quit") || strings.Contains(last, "…") {
						t.Fatalf("help footer = %q", last)
					}
					if !strings.Contains(ansi.Strip(rawLines[len(rawLines)-2]), "http") {
						t.Fatal("help attribution footer not anchored above keys")
					}
				case "picker":
					viewport := viewportWidth(size.width)
					keyLines := pickerKeyLines(viewport, m.styles)
					if len(keyLines) == 0 || len(rawLines) < 1+len(keyLines) {
						t.Fatalf("picker key rows = %d, height=%d", len(keyLines), len(rawLines))
					}
					for i := range keyLines {
						index := len(rawLines) - len(keyLines) + i
						if strings.TrimSpace(ansi.Strip(rawLines[index])) == "" {
							t.Fatalf("empty picker key row %d", i)
						}
					}
					if size.width == 38 && size.height == 12 {
						if len(keyLines) != 2 {
							t.Fatalf("minimum picker key rows = %d, want 2", len(keyLines))
						}
						view := ansi.Strip(raw)
						for _, want := range []string{"[↑↓] Preview", "[Enter] Save", "[Esc] Cancel", "[q] Quit"} {
							if !strings.Contains(view, want) {
								t.Fatalf("minimum picker missing %q:\n%s", want, view)
							}
						}
					}
				default:
					if !strings.Contains(last, "[?] Help") || !strings.Contains(last, "[q] Quit") {
						t.Fatalf("keys footer = %q", last)
					}
					attribution := strings.TrimSpace(ansi.Strip(rawLines[len(rawLines)-2]))
					if attribution == "" {
						t.Fatal("attribution footer missing above keys")
					}
					if size.width == 38 && size.height == 12 && mode.name == "detail" {
						want := "[Esc] Nearby   [?] Help   [q] Quit"
						if last != want {
							t.Fatalf("minimum detail keys = %q, want %q", last, want)
						}
					}
				}
			})
		}
	}
}

func TestTrackHelpRetainsBracketShortcutAliases(t *testing.T) {
	at := time.Date(2026, 10, 17, 21, 9, 31, 0, time.UTC)
	m := newModel(fixture(at), 30*time.Second)
	m.recorder = &fakeRecorder{}
	m.web = &fakeWebLauncher{url: "http://127.0.0.1/s/"}
	m.canReturn = true
	help := ansi.Strip(m.help(trackContentWidth(120)))
	for _, want := range []string{
		"[q / Ctrl+C] Quit and cancel tracking",
		"[T] Choose, preview, and save TUI theme",
		"[r] Start/stop recording",
		"[w] Open live browser view",
		"[↑ / k] Older events",
		"[↓ / j] Newer events",
		"[PgUp/PgDn] Scroll panels",
		"[Home / g] Return to the top",
		"[? / Esc] Toggle / close this help",
		"[Esc] Return to nearby list",
	} {
		if !strings.Contains(help, want) {
			t.Fatalf("help missing alias/control %q:\n%s", want, help)
		}
	}
}

func TestTrackFooterStatusFallbacksAndTruncation(t *testing.T) {
	at := time.Date(2026, 12, 27, 15, 0, 0, 0, time.UTC)
	footer := func(t *testing.T, m model, width int) string {
		t.Helper()
		return strings.TrimSpace(ansi.Strip(m.footerLine(width)))
	}
	t.Run("truncated status", func(t *testing.T) {
		p := newPaletteFor(Theme{id: "nord"})
		line := renderTrackStatusFooter(p, 8, nil, "a very long status", nil)
		plain := ansi.Strip(line)
		if ansi.StringWidth(plain) != 8 || !strings.Contains(plain, "…") {
			t.Fatalf("truncated status footer = %q", plain)
		}
	})
	t.Run("retry with active request", func(t *testing.T) {
		s := fixture(at)
		s.Status, s.Error = "retrying", "rate limited"
		s.RetryAt = ptr(at.Add(5 * time.Second))
		s.Inspection = &flight.InspectionInfo{
			UpdatedAt: at, RouteStatus: "available", SwedaviaStatus: "waiting_for_route",
			RequestState: "waiting", WaitUntil: ptr(at.Add(5 * time.Second)),
		}
		m := newModel(s, 30*time.Second)
		m = apply(m, snapshotMsg(s))
		got := footer(t, m, 200)
		if !strings.Contains(got, "Waiting for provider: 5s") || strings.Contains(got, "retry 15:00:05Z") {
			t.Fatalf("retry with active request footer = %q", got)
		}
	})
	t.Run("retry finished", func(t *testing.T) {
		s := fixture(at)
		s.Status, s.Error = "retrying", "rate limited"
		s.RetryAt = ptr(at.Add(5 * time.Second))
		m := newModel(s, 30*time.Second)
		m = apply(m, snapshotMsg(s))
		m = apply(m, doneMsg{})
		got := footer(t, m, 200)
		if !strings.Contains(got, "TRACKING STOPPED   [q] Quit") || strings.Contains(got, "retry 15:00:05Z") {
			t.Fatalf("retry finished footer = %q", got)
		}
	})
	t.Run("active request finished", func(t *testing.T) {
		s := fixture(at)
		s.Inspection = &flight.InspectionInfo{
			UpdatedAt: at, RouteStatus: "available", SwedaviaStatus: "waiting_for_route",
			RequestState: "fetching", RequestStartedAt: &at,
		}
		m := newModel(s, 30*time.Second)
		m = apply(m, snapshotMsg(s))
		m = apply(m, doneMsg{})
		got := footer(t, m, 200)
		if !strings.Contains(got, "TRACKING STOPPED   [q] Quit") || strings.Contains(got, "Fetching aircraft") {
			t.Fatalf("active request finished footer = %q", got)
		}
	})
	t.Run("status-only fallback when attribution does not fit", func(t *testing.T) {
		p := newPaletteFor(Theme{id: "nord"})
		line := renderTrackStatusFooter(p, 20, []string{"https://very-long.example"}, "STOPPED", []keyHint{
			{Key: "q", Label: "Quit", Tone: toneMuted, Priority: 100},
		})
		if got := strings.TrimSpace(ansi.Strip(line)); got != "STOPPED   [q] Quit" {
			t.Fatalf("status-only fallback footer = %q", got)
		}
	})
	t.Run("scroll range metadata hidden when content fits", func(t *testing.T) {
		m := newModel(fixture(at), 30*time.Second)
		for _, tc := range []struct{ total, available int }{{5, 5}, {4, 5}} {
			if meta := m.scrollRangeMeta(0, tc.total, tc.available); meta != nil {
				t.Fatalf("scrollRangeMeta(0, %d, %d) = %+v, want nil", tc.total, tc.available, meta)
			}
		}
		if meta := m.scrollRangeMeta(0, 6, 5); len(meta) != 1 || meta[0].Text != "[1–5/6]" {
			t.Fatalf("scrolled scrollRangeMeta = %+v", meta)
		}
	})
}

func TestTrackNarrowStatusFooterPreservesAttribution(t *testing.T) {
	at := time.Date(2026, 12, 27, 15, 0, 0, 0, time.UTC)
	cases := []struct {
		name  string
		want  string
		build func() model
	}{
		{
			name: "waiting for provider",
			want: "ADSB.fi · Waiting for provider: 5s",
			build: func() model {
				s := fixture(at)
				s.Inspection = &flight.InspectionInfo{
					UpdatedAt: at, RouteStatus: "available", SwedaviaStatus: "waiting_for_route",
					RequestState: "waiting", WaitUntil: ptr(at.Add(5 * time.Second)),
				}
				m := newModel(s, 30*time.Second)
				return apply(m, snapshotMsg(s))
			},
		},
		{
			name: "stopped",
			want: "https://adsb.fi · TRACKING STOPPED",
			build: func() model {
				m := newModel(fixture(at), 30*time.Second)
				m = apply(m, snapshotMsg(fixture(at)))
				return apply(m, doneMsg{})
			},
		},
		{
			name: "replay stopped",
			want: "https://adsb.fi · TRACKING STOPPED",
			build: func() model {
				m := newModel(fixture(at), 30*time.Second)
				m = apply(m, snapshotMsg(fixture(at)))
				m.replay = true
				return apply(m, doneMsg{})
			},
		},
	}
	for _, width := range []int{38, 45} {
		for _, tc := range cases {
			t.Run(fmt.Sprintf("%s/%d", tc.name, width), func(t *testing.T) {
				m := tc.build()
				m = apply(m, tea.WindowSizeMsg{Width: width, Height: 12})
				plain := ansi.Strip(m.View().Content)
				assertViewFits(t, plain, width, 12)
				for _, line := range strings.Split(plain, "\n") {
					if ansi.StringWidth(line) > width-1 {
						t.Fatalf("row overflowed one-cell margins: %q", line)
					}
				}
				if footer := strings.TrimSpace(ansi.Strip(m.footerLine(viewportWidth(width)))); footer != tc.want {
					t.Fatalf("narrow footer = %q, want %q", footer, tc.want)
				}
				if !strings.Contains(plain, tc.want) {
					t.Fatalf("rendered view lost attribution %q:\n%s", tc.want, plain)
				}
				if tc.name == "replay stopped" && !strings.Contains(plain, "REPLAY · STOPPED") {
					t.Fatalf("replay stopped view lost status badge:\n%s", plain)
				}
			})
		}
	}
}
