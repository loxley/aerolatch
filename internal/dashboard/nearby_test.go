package dashboard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"aerolatch/internal/flight"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func nearbyFixture(now time.Time) flight.NearbySnapshot {
	return flight.NearbySnapshot{CheckedAt: now, Location: flight.Location{Name: "Stockholm", Country: "Sweden", Latitude: 59.33, Longitude: 18.07, Source: "city"}, RadiusNM: 25, Source: "ADSB.fi", Status: "visible",
		Aircraft: []flight.NearbyAircraft{
			{Aircraft: flight.Aircraft{Hex: "abc001", Callsign: "SAS123", Type: "A320", Latitude: ptr(59.34), Longitude: ptr(18.07), PositionUpdated: &now, AltitudeFeet: ptr(8400.0)}, DistanceNM: 0.6, Direction: "N"},
			{Aircraft: flight.Aircraft{Hex: "abc002", Callsign: "NSZ4366", Type: "B38M", Latitude: ptr(59.36), Longitude: ptr(18.07), PositionUpdated: &now, AltitudeFeet: ptr(12100.0)}, DistanceNM: 1.8, Direction: "N"},
		}}
}

func updateNearby(m nearbyModel, msg tea.Msg) nearbyModel {
	next, _ := m.Update(msg)
	return next.(nearbyModel)
}

func TestNearbySelectionFollowsHexAndNeverSwitchesSilently(t *testing.T) {
	now := time.Now().UTC()
	s := nearbyFixture(now)
	m := newNearbyModel(s, 10*time.Second)
	m = updateNearby(m, nearbyMsg(s))
	m = updateNearby(m, tea.KeyPressMsg{Code: tea.KeyDown})
	if m.selected != "abc002" {
		t.Fatal("failed to select second aircraft")
	}
	s.Aircraft[0], s.Aircraft[1] = s.Aircraft[1], s.Aircraft[0]
	m = updateNearby(m, nearbyMsg(s))
	if m.selected != "abc002" || m.index(m.rows()) != 0 {
		t.Fatal("selection moved with row index instead of aircraft identity")
	}
	s.Aircraft = s.Aircraft[1:]
	m = updateNearby(m, nearbyMsg(s))
	m = updateNearby(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.selected != "" || m.picked != "" || !m.selectionLost {
		t.Fatal("removed aircraft silently selected/followed another aircraft")
	}
	m = updateNearby(m, tea.KeyPressMsg{Code: tea.KeyDown})
	m = updateNearby(m, tickMsg(now.Add(91*time.Second)))
	m = updateNearby(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if len(m.rows()) != 0 || m.picked != "" {
		t.Fatal("expired fixes remained selectable between polls")
	}
}

func TestNearbyLayoutsAndHistoricalResults(t *testing.T) {
	now := time.Now().UTC()
	s := nearbyFixture(now)
	m := newNearbyModel(s, 10*time.Second)
	m = updateNearby(m, nearbyMsg(s))
	for _, size := range [][2]int{{110, 32}, {80, 24}, {60, 24}, {38, 14}, {30, 10}} {
		m = updateNearby(m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		view := m.View().Content
		lines := strings.Split(view, "\n")
		if len(lines) > size[1] {
			t.Errorf("layout overflow at %v: %d lines", size, len(lines))
		}
		for _, line := range lines {
			if ansi.StringWidth(line) > size[0] {
				t.Errorf("width overflow at %v: %q", size, line)
			}
		}
		if size[0] >= 60 && !strings.Contains(ansi.Strip(view), "SAS123") {
			t.Errorf("aircraft missing at %v: %s", size, view)
		}
	}
	m = updateNearby(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	footerView := ansi.Strip(m.View().Content)
	for _, want := range []string{"https://adsb.fi", "https://open-meteo.com", "https://www.geonames.org"} {
		if !strings.Contains(footerView, want) {
			t.Errorf("nearby footer missing %q: %s", want, footerView)
		}
	}
	if strings.Contains(footerView, "ADSB.fi https://") || strings.Contains(footerView, "Open-Meteo https://") {
		t.Errorf("nearby footer duplicated provider names and URLs: %s", footerView)
	}
	s.Status, s.Error, s.LastObserved, s.Aircraft = "retrying", "rate limited", s.Aircraft, nil
	m = updateNearby(m, nearbyMsg(s))
	m = updateNearby(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	m = updateNearby(m, tea.WindowSizeMsg{Width: 110, Height: 32})
	if m.picked != "" || !strings.Contains(ansi.Strip(m.View().Content), "NOT CURRENT") {
		t.Fatal("retained observations presented as current/selectable")
	}
}

func TestNearbyAttributionNormalAndNarrow(t *testing.T) {
	now := time.Now().UTC()
	for _, tc := range []struct {
		source, name, url string
	}{
		{"ADSB.fi", "ADSB.fi", "https://adsb.fi"},
		{"ADSB.lol", "ADSB.lol", "https://www.adsb.lol"},
	} {
		t.Run(tc.source, func(t *testing.T) {
			s := nearbyFixture(now)
			s.Source = tc.source
			m := updateNearby(newNearbyModel(s, 10*time.Second), nearbyMsg(s))
			m = updateNearby(m, tea.WindowSizeMsg{Width: 80, Height: 24})
			view := ansi.Strip(m.View().Content)
			for _, want := range []string{tc.name + " · fetched", "● 2 FRESH", tc.url + " · https://open-meteo.com · https://www.geonames.org"} {
				if !strings.Contains(view, want) {
					t.Errorf("normal view missing %q:\n%s", want, view)
				}
			}
			if strings.Contains(view, "FRESH AIRCRAFT") {
				t.Errorf("normal provider line retained redundant fresh count:\n%s", view)
			}
			if strings.Contains(view, tc.name+" "+tc.url) {
				t.Errorf("normal view duplicated provider name and URL:\n%s", view)
			}

			m = updateNearby(m, tea.WindowSizeMsg{Width: 60, Height: 24})
			mid := ansi.Strip(m.View().Content)
			for _, want := range []string{tc.name + " · fetched", tc.name + " · https://open-meteo.com · GeoNames", "● 2 FRESH"} {
				if !strings.Contains(mid, want) {
					t.Errorf("60-column view missing %q:\n%s", want, mid)
				}
			}
			if strings.Contains(mid, "FRESH AIRCRAFT") {
				t.Errorf("60-column provider line retained redundant fresh count:\n%s", mid)
			}
			if strings.Contains(mid, tc.url) {
				t.Errorf("60-column fallback emitted a URL for %q:\n%s", tc.name, mid)
			}
			for _, line := range strings.Split(mid, "\n") {
				if ansi.StringWidth(line) > 60 {
					t.Errorf("60-column view overflow: %q", line)
				}
			}

			m = updateNearby(m, tea.WindowSizeMsg{Width: 38, Height: 14})
			narrow := ansi.Strip(m.View().Content)
			for _, want := range []string{tc.name + " · fetched", "● 2 FRESH", "https://open-meteo.com · GeoNames"} {
				if !strings.Contains(narrow, want) {
					t.Errorf("narrow view missing %q:\n%s", want, narrow)
				}
			}
			if strings.Contains(narrow, "FRESH AIRCRAFT") {
				t.Errorf("narrow provider line retained redundant fresh count:\n%s", narrow)
			}
			if strings.Contains(narrow, tc.url) {
				t.Errorf("narrow fallback emitted a truncated provider URL %q:\n%s", tc.url, narrow)
			}
			for _, line := range strings.Split(narrow, "\n") {
				if ansi.StringWidth(line) > 38 {
					t.Errorf("narrow view overflow: %q", line)
				}
			}

			m = updateNearby(m, tea.WindowSizeMsg{Width: 80, Height: 24})
			help := ansi.Strip(updateNearby(m, tea.KeyPressMsg{Code: '?', Text: "?"}).View().Content)
			for _, want := range []string{"https://open-meteo.com · https://www.geonames.org", "https://adsb.fi · https://www.adsb.lol"} {
				if !strings.Contains(help, want) {
					t.Errorf("help missing %q:\n%s", want, help)
				}
			}
			if strings.Contains(help, "Open-Meteo https://") || strings.Contains(help, "ADSB.fi https://") {
				t.Errorf("help duplicated provider names and URLs:\n%s", help)
			}

			m = updateNearby(m, tea.WindowSizeMsg{Width: 38, Height: 24})
			narrowHelp := ansi.Strip(updateNearby(m, tea.KeyPressMsg{Code: '?', Text: "?"}).View().Content)
			for _, want := range []string{"https://open-meteo.com", "https://www.geonames.org", "https://adsb.fi", "https://www.adsb.lol"} {
				if !strings.Contains(narrowHelp, want) {
					t.Errorf("narrow help missing %q:\n%s", want, narrowHelp)
				}
			}
			for _, line := range strings.Split(narrowHelp, "\n") {
				if ansi.StringWidth(line) > 38 {
					t.Errorf("narrow help overflow: %q", line)
				}
				if strings.Contains(line, "http") && strings.Contains(line, "…") {
					t.Errorf("narrow help truncated a URL: %q", line)
				}
			}
		})
	}

	for _, tc := range []struct {
		source, url string
	}{
		{"ADSB.fi", "https://adsb.fi"},
		{"ADSB.lol", "https://www.adsb.lol"},
	} {
		t.Run("coordinates "+tc.source, func(t *testing.T) {
			s := nearbyFixture(now)
			s.Location = flight.Location{Name: "Supplied coordinates", Latitude: 59.33, Longitude: 18.07, Source: "coordinates"}
			s.Source = tc.source
			m := updateNearby(newNearbyModel(s, 10*time.Second), nearbyMsg(s))
			m = updateNearby(m, tea.WindowSizeMsg{Width: 80, Height: 24})
			view := ansi.Strip(m.View().Content)
			if !strings.Contains(view, tc.url) || strings.Contains(view, "Open-Meteo") || strings.Contains(view, "GeoNames") {
				t.Errorf("coordinate view attribution mismatch:\n%s", view)
			}
			if strings.Contains(view, tc.source+" "+tc.url) {
				t.Errorf("coordinate view duplicated provider name and URL:\n%s", view)
			}
		})
	}
}

func TestNearbyReplayDisablesDetailNavigation(t *testing.T) {
	now := time.Now().UTC()
	s := nearbyFixture(now)
	m := newNearbyModel(s, 10*time.Second)
	m.detailDisabled = true
	m = updateNearby(m, nearbyMsg(s))
	m = updateNearby(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.picked != "" {
		t.Fatal("replay selected an aircraft for tracking")
	}
	m = updateNearby(m, tea.KeyPressMsg{Code: '?', Text: "?"})
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "Enter unavailable in replay") {
		t.Fatalf("replay help did not explain the disabled action: %s", view)
	}
}

func TestNearbyGNSSMonitorStatusEvidenceAndExpiry(t *testing.T) {
	now := time.Now().UTC()
	s := nearbyFixture(now)
	expiry := now.Add(30 * time.Second)
	s.Interference = &flight.InterferenceAssessment{
		State: flight.InterferencePossible, Reason: "Sustained drops overlapped across at least three aircraft.",
		Observed: 6, Eligible: 5, Comparable: 4, Degraded: 4, Cluster: 3,
		WindowFrom: now.Add(-2 * time.Minute), WindowTo: now, ValidUntil: &expiry,
		Evidence: []flight.InterferenceEvidence{
			{Hex: "abc001", InCluster: true, Changes: []flight.InterferenceChange{{Field: "nac_p", Baseline: 11, Current: 8}}},
			{Hex: "abc002", InCluster: true, Changes: []flight.InterferenceChange{{Field: "nic", Baseline: 8, Current: 5}}},
			{Hex: "abc003", InCluster: true, Changes: []flight.InterferenceChange{{Field: "rc_m", Baseline: 186, Current: 500}}},
			{Hex: "abc004", Changes: []flight.InterferenceChange{{Field: "nic", Baseline: 8, Current: 5}}},
		},
	}
	m := updateNearby(newNearbyModel(s, 10*time.Second), nearbyMsg(s))
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "Possible GNSS interference (experimental) · 3/4") ||
		!strings.Contains(view, "Ctrl+C quit") {
		t.Fatalf("missing summary or controls: %s", view)
	}
	m = updateNearby(m, tea.KeyPressMsg{Code: '?', Text: "?"})
	view := ansi.Strip(m.View().Content)
	for _, want := range []string{"Feed pattern; cause unknown.", "6 seen · 5 eligible", "Window:", "abc001 · nac_p 11→8", "abc002 · nic 8→5", "abc003 · rc_m 186→500"} {
		if !strings.Contains(view, want) {
			t.Errorf("help missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "abc004") {
		t.Fatal("help included non-cluster evidence in the cluster summary")
	}
	m = updateNearby(m, tea.WindowSizeMsg{Width: 38, Height: 14})
	for _, help := range []bool{true, false} {
		m.help = help
		view = ansi.Strip(m.View().Content)
		if !strings.Contains(view, "GNSS? (exp) · 3/4") || !strings.Contains(view, "q quit") {
			t.Fatalf("narrow display lost status or quit control: %s", view)
		}
		if help && !strings.Contains(view, "abc001 · nac_p 11→8") {
			t.Fatalf("narrow help lost evidence: %s", view)
		}
		if lines := strings.Split(view, "\n"); len(lines) > 14 {
			t.Fatalf("narrow display overflow: %s", view)
		}
		for _, line := range strings.Split(view, "\n") {
			if ansi.StringWidth(line) > 38 {
				t.Fatalf("narrow display line overflow: %s", line)
			}
		}
	}
	for _, stale := range []nearbyModel{
		updateNearby(m, tickMsg(expiry.Add(time.Second))),
		updateNearby(m, doneMsg{}),
	} {
		if view := ansi.Strip(stale.View().Content); strings.Contains(view, "GNSS?") || !strings.Contains(strings.ToLower(view), "insufficient data") {
			t.Fatalf("expired/stopped assessment still shown as current: %s", view)
		}
	}
}

func TestDetailEscapeClosesHelpThenReturnsToNearby(t *testing.T) {
	m := newModel(flight.Snapshot{}, time.Second)
	m.canReturn, m.showHelp = true, true
	m = apply(m, tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.returnToNearby || m.showHelp {
		t.Fatal("Escape did not just close help first")
	}
	m = apply(m, tea.KeyPressMsg{Code: tea.KeyEsc})
	if !m.returnToNearby {
		t.Fatal("Escape did not request return to nearby")
	}
}

func TestNonBlockingThemeHints(t *testing.T) {
	for _, tc := range []struct {
		hint string
		dark bool
	}{{"", true}, {"15;0", true}, {"0;15", false}, {"0;7", false}, {"invalid", true}} {
		if got := darkBackground(tc.hint); got != tc.dark {
			t.Errorf("hint %q: dark=%v", tc.hint, got)
		}
	}
}

func TestSelectedObservationIsVisibleWithoutInventingFreshData(t *testing.T) {
	s := nearbyFixture(time.Now().UTC().Add(-20 * time.Second))
	m := browserModel{nearby: newNearbyModel(s, 10*time.Second), initial: s,
		interval: 10 * time.Second, generation: 1, transition: func(browserRequest) tea.Cmd { return nil }}
	next, _ := m.Update(browserData{generation: 1, snapshot: s})
	next, _ = next.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(browserModel)
	if m.detail.received || len(m.detail.snapshot.Aircraft) != 0 || len(m.detail.snapshot.LastObserved) != 1 {
		t.Fatal("selection seed was promoted to a fresh detail response")
	}
	if !m.detail.snapshot.LastObserved[0].PositionUpdated.Equal(*s.Aircraft[0].PositionUpdated) {
		t.Fatal("seed timestamp was refreshed")
	}
	view := ansi.Strip(m.View().Content)
	for _, want := range []string{"SAS123", "last known", "8,400 ft", "NOT CURRENT", "CONNECTING"} {
		if !strings.Contains(view, want) {
			t.Errorf("initial detail missing %q: %s", want, view)
		}
	}
}

func TestBrowserDiscardsQueuedSnapshotsFromPreviousView(t *testing.T) {
	s := nearbyFixture(time.Now().UTC())
	m := browserModel{nearby: newNearbyModel(s, 10*time.Second), initial: s,
		interval: 10 * time.Second, generation: 1,
		transition: func(browserRequest) tea.Cmd { return nil }}
	update := func(msg tea.Msg) {
		next, _ := m.Update(msg)
		m = next.(browserModel)
	}
	update(browserData{generation: 1, snapshot: s})
	update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !m.detailMode || m.generation != 2 {
		t.Fatal("detail view not entered")
	}
	update(browserData{generation: 1, snapshot: flight.Snapshot{Query: "WRONG AIRCRAFT"}})
	update(browserDone{generation: 1, err: errors.New("old poll failed")})
	if m.detail.received || m.detail.finished {
		t.Fatal("old worker overwrote or stopped the new view")
	}
	update(browserData{generation: 2, snapshot: flight.Snapshot{Query: "abc001", CheckedAt: time.Now()}})
	if !m.detail.received || m.detail.snapshot.Query != "abc001" {
		t.Fatal("current worker snapshot not delivered")
	}
	update(tea.KeyPressMsg{Code: tea.KeyEsc})
	update(browserDone{generation: 2, err: errors.New("late detail error")})
	if m.detailMode || m.generation != 3 || m.nearby.finished || m.nearby.received {
		t.Fatal("return did not start an independent fresh nearby view")
	}
}

func TestBrowseJoinsEachPollerBeforeChangingViews(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	input, keys := io.Pipe()
	defer input.Close()
	defer keys.Close()
	events := make(chan string, 10)
	scan := func(ctx context.Context, emit func(flight.NearbySnapshot) error) error {
		if err := emit(nearbyFixture(time.Now().UTC())); err != nil {
			return err
		}
		events <- "scan-ready"
		<-ctx.Done()
		events <- "scan-stopped"
		return ctx.Err()
	}
	track := func(ctx context.Context, selection flight.Selection, emit func(flight.Snapshot) error) error {
		events <- "track:" + selection.Aircraft.Hex
		<-ctx.Done()
		events <- "track-stopped"
		return ctx.Err()
	}
	result := make(chan error, 1)
	go func() {
		result <- Browse(ctx, input, io.Discard, nearbyFixture(time.Now()), 10*time.Second, scan, track)
	}()
	expect := func(want string) {
		t.Helper()
		select {
		case got := <-events:
			if got != want {
				t.Fatalf("lifecycle event %q, want %q", got, want)
			}
		case <-ctx.Done():
			t.Fatalf("timed out waiting for %s", want)
		}
	}
	expect("scan-ready")
	if _, err := io.WriteString(keys, "j\r"); err != nil {
		t.Fatal(err)
	}
	expect("scan-stopped")
	expect("track:abc002")
	if _, err := io.WriteString(keys, "\x1b"); err != nil {
		t.Fatal(err)
	}
	expect("track-stopped")
	expect("scan-ready")
	if _, err := io.WriteString(keys, "q"); err != nil {
		t.Fatal(err)
	}
	expect("scan-stopped")
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("browsing did not return after quit")
	}
}

func TestPlacePickerKeepsDistinctLocationIDs(t *testing.T) {
	m := placeModel{places: []flight.Location{{ID: 1}, {ID: 2}}}
	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	next, _ = next.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	selected := next.(placeModel)
	if !selected.chosen || selected.places[selected.index].ID != 2 {
		t.Fatal("picker selected the wrong place")
	}
}

// Opt-in fixture for real PTY navigation, screen cleanup, and signal checks.
func TestNearbyTerminalHelper(t *testing.T) {
	mode := os.Getenv("AEROLATCH_TUI_TEST")
	if mode != "nearby" && mode != "nearby-cancel" {
		t.Skip("PTY smoke helper")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if mode == "nearby-cancel" {
		go func() { time.Sleep(600 * time.Millisecond); cancel() }()
	}
	var scans, details atomic.Int32
	err := Browse(ctx, os.Stdin, os.Stdout, nearbyFixture(time.Now()), 10*time.Second,
		func(ctx context.Context, emit func(flight.NearbySnapshot) error) error {
			scans.Add(1)
			if err := emit(nearbyFixture(time.Now().UTC())); err != nil {
				return err
			}
			<-ctx.Done()
			return ctx.Err()
		}, func(ctx context.Context, selection flight.Selection, emit func(flight.Snapshot) error) error {
			details.Add(1)
			s := fixture(time.Now().UTC())
			s.Query = selection.Aircraft.Hex
			if err := emit(s); err != nil {
				return err
			}
			<-ctx.Done()
			return ctx.Err()
		})
	if mode == "nearby-cancel" {
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation lost: %v", err)
		}
	} else if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(os.Stdout, "NEARBY_LIFECYCLE_OK scan=%d detail=%d\n", scans.Load(), details.Load())
}
