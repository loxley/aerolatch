package trackweb

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"aerolatch/internal/flight"
)

func liveTestAircraft(hex string, fixTime time.Time, latitude, longitude float64) flight.Aircraft {
	lat := latitude
	lon := longitude
	altitude := 8000.0
	speed := 400.0
	heading := 90.0
	vertical := 500.0
	onGround := false
	positionUpdated := fixTime
	lastContact := fixTime
	return flight.Aircraft{
		Hex:             hex,
		Callsign:        "TEST123",
		Registration:    "SE-TST",
		Type:            "B738",
		Latitude:        &lat,
		Longitude:       &lon,
		AltitudeFeet:    &altitude,
		GroundSpeed:     &speed,
		Track:           &heading,
		VerticalRate:    &vertical,
		OnGround:        &onGround,
		PositionUpdated: &positionUpdated,
		LastContact:     &lastContact,
	}
}

func liveTestSnapshot(checkedAt, fixTime time.Time, hex string, latitude, longitude float64) flight.Snapshot {
	return flight.Snapshot{
		CheckedAt: checkedAt,
		Query:     "D85373",
		Callsign:  "TEST123",
		Source:    "ADSB.fi",
		Status:    "visible",
		Aircraft:  []flight.Aircraft{liveTestAircraft(hex, fixTime, latitude, longitude)},
		Tracking: &flight.TrackingInfo{
			Lookup:      flight.Target{Kind: flight.ByCallsign, Value: "TEST123"},
			LockedHex:   hex,
			FlightState: "tracking",
			Reason:      "fixture",
		},
	}
}

func liveTestOptions() LiveOptions {
	return LiveOptions{
		Query:    "D85373",
		Callsign: "TEST123",
		Provider: "ADSB.fi",
		Interval: 10 * time.Second,
		Timeout:  5 * time.Second,
		MaxFixes: 10,
	}
}

func TestLiveOptionsDefaultsAndInitialState(t *testing.T) {
	defaults := normalizeLiveOptions(LiveOptions{Interval: 10 * time.Second, Timeout: 5 * time.Second})
	if defaults.MaxFixes != defaultLiveMaxFixes {
		t.Fatalf("Default MaxFixes = %d, want %d", defaults.MaxFixes, defaultLiveMaxFixes)
	}
	if defaults.MaxSubscribers != defaultLiveMaxSubscribers {
		t.Fatalf("Default MaxSubscribers = %d, want %d", defaults.MaxSubscribers, defaultLiveMaxSubscribers)
	}
	if defaults.Heartbeat != defaultLiveHeartbeat {
		t.Fatalf("Default Heartbeat = %s, want %s", defaults.Heartbeat, defaultLiveHeartbeat)
	}
	if defaults.StaleAfter != 30*time.Second {
		t.Fatalf("Default StaleAfter = %s, want 30s", defaults.StaleAfter)
	}
	minStale := normalizeLiveOptions(LiveOptions{Interval: -1, Timeout: -1})
	if minStale.StaleAfter != 15*time.Second {
		t.Fatalf("Negative interval/timeout StaleAfter = %s, want 15s", minStale.StaleAfter)
	}
	tiny := normalizeLiveOptions(LiveOptions{StaleAfter: time.Millisecond})
	if tiny.StaleAfter != time.Millisecond {
		t.Fatalf("Explicit StaleAfter override = %s, want 1ms", tiny.StaleAfter)
	}

	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	initial := flight.Snapshot{Query: "Q1", Callsign: "INIT1", Source: "ADSB.lol", Status: ""}
	state := newLiveState(LiveOptions{
		Interval:   10 * time.Second,
		Timeout:    5 * time.Second,
		MaxFixes:   4,
		StaleAfter: 2 * time.Second,
		Initial:    initial,
	}, initial, now)
	if state.Schema != liveStateSchema || state.Revision != 0 {
		t.Fatalf("initial schema/revision = %q/%d", state.Schema, state.Revision)
	}
	if !state.AwaitingFirstSnapshot || state.Status != "connecting" {
		t.Fatalf("initial waiting state = awaiting:%v status:%q", state.AwaitingFirstSnapshot, state.Status)
	}
	if state.Query != "Q1" || state.Callsign != "INIT1" || state.Provider != "ADSB.lol" {
		t.Fatalf("initial metadata = %q %q %q", state.Query, state.Callsign, state.Provider)
	}
	if state.MaxFixes != 4 || state.StaleAfterMs != 2000 || state.RetryHintMs != liveRetryHintMilliseconds {
		t.Fatalf("initial options in state = max:%d stale:%d retry:%d", state.MaxFixes, state.StaleAfterMs, state.RetryHintMs)
	}
	if len(state.Fixes) != 0 || len(state.Segments) != 0 || len(state.Gaps) != 0 || len(state.Projection.GridLines) != 0 {
		t.Fatal("initial state must have empty retained collections")
	}
	if state.Projection.Fitted {
		t.Fatal("initial projection must not be fitted")
	}
	if state.Telemetry.HasCurrentFix || state.Telemetry.MarkerVisible {
		t.Fatal("initial telemetry must not claim a current fix")
	}
	if state.Telemetry.Callsign != "INIT1" || state.Telemetry.AltitudeText != "unavailable" ||
		state.Telemetry.LastRecordedFixTimeUTC != "unavailable" || state.Telemetry.LastRecordedFixTimeMs != nil ||
		state.Telemetry.FixTimeMs != nil {
		t.Fatalf("initial telemetry = %+v", state.Telemetry)
	}
	if state.latest == nil || state.latest.Query != "Q1" {
		t.Fatal("initial state did not retain latest snapshot metadata")
	}
}

func TestLiveStateFixesGapsProjectionAndTelemetry(t *testing.T) {
	base := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	now := base.Add(time.Minute)
	options := liveTestOptions()
	initial := newLiveState(options, flight.Snapshot{}, base)
	state := nextLiveState(initial, options, liveTestSnapshot(base, base.Add(-2*time.Second), "abc001", 10, 179.8), now)
	if state.Revision != 1 || state.AwaitingFirstSnapshot {
		t.Fatalf("first publish revision/awaiting = %d/%v", state.Revision, state.AwaitingFirstSnapshot)
	}
	if len(state.Fixes) != 1 || state.Fixes[0].ID != 1 || state.Fixes[0].Index != 0 || state.Fixes[0].Segment != 0 {
		t.Fatalf("first fix = %+v", state.Fixes)
	}
	if len(state.Segments) != 1 || state.Segments[0].StartFix != 0 || state.Segments[0].EndFix != 0 || len(state.Segments[0].MapLines) != 0 {
		t.Fatalf("single-fix segment = %+v", state.Segments)
	}
	if len(state.Gaps) != 0 {
		t.Fatalf("unexpected gap = %+v", state.Gaps)
	}
	if !state.Projection.Fitted || len(state.Projection.GridLines) == 0 {
		t.Fatalf("projection not fitted/gridded: %+v", state.Projection)
	}
	if state.Fixes[0].SvgX < trackHTMLPlotLeft || state.Fixes[0].SvgX > trackHTMLPlotLeft+trackHTMLPlotWidth {
		t.Fatalf("fix svg_x outside plot: %v", state.Fixes[0].SvgX)
	}
	if state.Fixes[0].Aircraft != "abc001 · TEST123 · SE-TST" || state.Fixes[0].Altitude != "8000 ft" ||
		state.Fixes[0].Speed != "400 kt" || state.Fixes[0].Heading != "90°" || state.Fixes[0].VerticalRate != "500 ft/min" {
		t.Fatalf("fix formatting = %+v", state.Fixes[0])
	}
	telemetry := state.Telemetry
	if !telemetry.HasCurrentFix || !telemetry.MarkerVisible || telemetry.CurrentFixID != 1 {
		t.Fatalf("current telemetry flags = %+v", telemetry)
	}
	if telemetry.Callsign != "TEST123" || telemetry.Registration != "SE-TST" || telemetry.Hex != "abc001" || telemetry.Type != "B738" {
		t.Fatalf("telemetry identity = %+v", telemetry)
	}
	if telemetry.OnGround == nil || *telemetry.OnGround || telemetry.AltitudeText != "8000 ft" ||
		telemetry.SpeedText != "400 kt" || telemetry.HeadingText != "90°" || telemetry.VerticalRateText != "500 ft/min" {
		t.Fatalf("telemetry measurements = %+v", telemetry)
	}
	if telemetry.FixTimeUTC != base.Add(-2*time.Second).Format(time.RFC3339Nano) || telemetry.FixTimeMs == nil ||
		telemetry.FixAgeMs == nil || *telemetry.FixAgeMs != (62*time.Second).Milliseconds() {
		t.Fatalf("telemetry fix time/age = %+v", telemetry)
	}
	if telemetry.DataAgeMs == nil || *telemetry.DataAgeMs != (60*time.Second).Milliseconds() {
		t.Fatalf("telemetry data age = %+v", telemetry.DataAgeMs)
	}
	if telemetry.SvgX == nil || telemetry.SvgY == nil || telemetry.Position != "10.00000, 179.80000" {
		t.Fatalf("telemetry position/svg = %+v", telemetry)
	}
	if state.CheckedAtUTC != base.Format(time.RFC3339Nano) || state.CheckedAtMs == nil || *state.CheckedAtMs != base.UnixMilli() {
		t.Fatalf("checked timestamps = %q %v", state.CheckedAtUTC, state.CheckedAtMs)
	}
	if state.Status != "visible" || state.TrackingState != "tracking" || state.TrackingReason != "fixture" {
		t.Fatalf("status/tracking = %q %q %q", state.Status, state.TrackingState, state.TrackingReason)
	}
	if len(initial.Fixes) != 0 || initial.Revision != 0 {
		t.Fatal("previous state was mutated")
	}

	// Antimeridian segment splitting and changing projection bounds.
	state = nextLiveState(state, options, liveTestSnapshot(base.Add(10*time.Second), base.Add(10*time.Second), "abc001", 10, -179.8), now)
	if len(state.Fixes) != 2 || len(state.Segments) != 1 || len(state.Gaps) != 0 {
		t.Fatalf("antimeridian state fixes=%d segments=%d gaps=%d", len(state.Fixes), len(state.Segments), len(state.Gaps))
	}
	if len(state.Segments[0].MapLines) != 2 {
		t.Fatalf("antimeridian map lines = %+v", state.Segments[0].MapLines)
	}
	for _, line := range state.Segments[0].MapLines {
		for index := 1; index < len(line); index++ {
			if math.Abs(line[index][0]-line[index-1][0]) > 180 {
				t.Fatalf("map line crosses world: %+v", line)
			}
		}
	}
	if state.Fixes[0].SvgX == 0 || state.Fixes[1].SvgX == 0 || state.Fixes[0].SvgX == state.Fixes[1].SvgX {
		t.Fatalf("distinct projected coordinates expected: %+v", state.Fixes)
	}
	if state.Telemetry.Longitude == nil || math.Abs(*state.Telemetry.Longitude+179.8) > 1e-9 {
		t.Fatalf("current telemetry longitude = %v", state.Telemetry.Longitude)
	}

	// Non-current snapshots do not append route points and establish a pending gap.
	missing := flight.Snapshot{CheckedAt: base.Add(15 * time.Second), Status: "not_visible", Callsign: "TEST123", Source: "ADSB.fi"}
	state = nextLiveState(state, options, missing, now)
	if len(state.Fixes) != 2 || state.Telemetry.HasCurrentFix || state.Telemetry.MarkerVisible {
		t.Fatalf("not_visible altered fixes/current: fixes=%d telemetry=%+v", len(state.Fixes), state.Telemetry)
	}
	if state.Telemetry.Callsign != "TEST123" || state.Telemetry.Position != "unavailable" {
		t.Fatalf("not_visible telemetry fallback = %+v", state.Telemetry)
	}
	latestRetainedTime := base.Add(10 * time.Second)
	if state.Telemetry.FixTimeUTC != latestRetainedTime.Format(time.RFC3339Nano) || state.Telemetry.FixTimeMs == nil ||
		*state.Telemetry.FixTimeMs != latestRetainedTime.UnixMilli() || state.Telemetry.FixAgeMs == nil ||
		*state.Telemetry.FixAgeMs != now.Sub(latestRetainedTime).Milliseconds() ||
		state.Telemetry.LastRecordedFixTimeUTC != latestRetainedTime.Format(time.RFC3339Nano) ||
		state.Telemetry.LastRecordedFixTimeMs == nil || *state.Telemetry.LastRecordedFixTimeMs != latestRetainedTime.UnixMilli() ||
		state.Telemetry.LastRecordedFixAgeMs == nil || *state.Telemetry.LastRecordedFixAgeMs != now.Sub(latestRetainedTime).Milliseconds() {
		t.Fatalf("not_visible last recorded fix fallback = %+v", state.Telemetry)
	}

	// Pending missing fix, aircraft change, non-positive delta and long gap reasons.
	state = nextLiveState(state, options, liveTestSnapshot(base.Add(20*time.Second), base.Add(20*time.Second), "abc002", 12, 170), now)
	state = nextLiveState(state, options, liveTestSnapshot(base.Add(30*time.Second), base.Add(30*time.Second), "abc002", 13, 171), now)
	state = nextLiveState(state, options, liveTestSnapshot(base.Add(40*time.Second), base.Add(40*time.Second), "abc003", 14, 172), now)
	state = nextLiveState(state, options, liveTestSnapshot(base.Add(50*time.Second), base.Add(35*time.Second), "abc003", 14.5, 172.5), now)
	state = nextLiveState(state, options, liveTestSnapshot(base.Add(60*time.Second), base.Add(80*time.Second), "abc003", 15, 173), now)
	if len(state.Fixes) != 7 {
		t.Fatalf("fix count = %d, want 7", len(state.Fixes))
	}
	for index, fix := range state.Fixes {
		if fix.ID != index+1 {
			t.Fatalf("fix ID[%d] = %d, want %d", index, fix.ID, index+1)
		}
	}
	wantReasons := []string{"missing_fix", "aircraft_change", "non_positive_interval", "long_gap"}
	if len(state.Gaps) != len(wantReasons) {
		t.Fatalf("gaps = %+v", state.Gaps)
	}
	for index, reason := range wantReasons {
		if state.Gaps[index].Reason != reason {
			t.Fatalf("gap[%d] reason = %q, want %q", index, state.Gaps[index].Reason, reason)
		}
		if state.Gaps[index].AfterFixID+1 != state.Gaps[index].BeforeFixID {
			t.Fatalf("gap IDs not monotonic: %+v", state.Gaps[index])
		}
	}
	if len(state.Segments) != 5 {
		t.Fatalf("segments = %+v, want 5", state.Segments)
	}
	if state.Gaps[2].RecordedDeltaMs >= 0 {
		t.Fatalf("non-positive gap delta = %d", state.Gaps[2].RecordedDeltaMs)
	}

	// Duplicate collapse preserves fix IDs and telemetry without appending.
	before := len(state.Fixes)
	state = nextLiveState(state, options, liveTestSnapshot(base.Add(60*time.Second), base.Add(80*time.Second), "abc003", 15, 173), now)
	if len(state.Fixes) != before || state.Fixes[len(state.Fixes)-1].ID != 7 || state.Telemetry.CurrentFixID != 7 {
		t.Fatalf("duplicate handling = fixes %d current %d", len(state.Fixes), state.Telemetry.CurrentFixID)
	}
	if state.Revision != 9 {
		t.Fatalf("revision after 9 publishes = %d, want 9", state.Revision)
	}
}

func TestLiveStateCalculatedMeasurementsNeutralHeadingAndStatuses(t *testing.T) {
	base := time.Date(2026, 12, 26, 13, 0, 0, 0, time.UTC)
	now := base.Add(time.Second)
	options := liveTestOptions()
	initial := newLiveState(options, flight.Snapshot{}, base)
	lat := 55.0
	lon := 12.0
	fixTime := base
	aircraft := flight.Aircraft{
		Hex:             "calc01",
		Callsign:        "",
		Registration:    "SE-CALC",
		Latitude:        &lat,
		Longitude:       &lon,
		PositionUpdated: &fixTime,
		Calculated: &flight.CalculatedKinematics{
			GroundSpeed:  &flight.CalculatedMeasurement{Value: 420, Unit: "kt", Samples: 3, Method: "fixture"},
			GroundTrack:  &flight.CalculatedMeasurement{Value: 45, Unit: "deg", Samples: 3, Method: "fixture"},
			VerticalRate: &flight.CalculatedMeasurement{Value: -500, Unit: "ft/min", Samples: 3, Method: "fixture"},
		},
	}
	snapshot := flight.Snapshot{CheckedAt: base, Status: "visible", Callsign: "CALC1", Source: "ADSB.fi", Aircraft: []flight.Aircraft{aircraft}}
	state := nextLiveState(initial, options, snapshot, now)
	if len(state.Fixes) != 1 {
		t.Fatalf("calculated fix count = %d", len(state.Fixes))
	}
	fix := state.Fixes[0]
	if fix.Speed != "~420 kt" || !fix.CalculatedSpeed || fix.Heading != "~45°" || !fix.CalculatedHeading ||
		fix.VerticalRate != "~-500 ft/min" || !fix.CalculatedVerticalRate || fix.Altitude != "unavailable" {
		t.Fatalf("calculated fix text/flags = %+v", fix)
	}
	if state.Telemetry.SpeedText != "~420 kt" || !state.Telemetry.CalculatedSpeed ||
		state.Telemetry.HeadingText != "~45°" || !state.Telemetry.CalculatedHeading ||
		state.Telemetry.VerticalRateText != "~-500 ft/min" || !state.Telemetry.CalculatedVerticalRate {
		t.Fatalf("calculated telemetry = %+v", state.Telemetry)
	}
	if state.Telemetry.Callsign != "CALC1" {
		t.Fatalf("fallback callsign = %q", state.Telemetry.Callsign)
	}

	missingLatLon := aircraft
	missingLatLon.Hex = "miss01"
	missingLatLon.Calculated = nil
	missingLatLon.PositionUpdated = &fixTime
	missingSnapshot := flight.Snapshot{CheckedAt: base.Add(10 * time.Second), Status: "visible", Callsign: "MISS1", Aircraft: []flight.Aircraft{missingLatLon}}
	state = nextLiveState(state, options, missingSnapshot, now)
	if len(state.Fixes) != 2 {
		t.Fatalf("missing-measurement fix count = %d", len(state.Fixes))
	}
	missingFix := state.Fixes[1]
	if missingFix.Speed != "unavailable" || missingFix.Heading != "unavailable" || missingFix.VerticalRate != "unavailable" ||
		missingFix.CalculatedSpeed || missingFix.CalculatedHeading || missingFix.CalculatedVerticalRate {
		t.Fatalf("missing measurements retained calculated values: %+v", missingFix)
	}

	// Truly missing calculations produce neutral/unavailable text.
	noCalc := flight.Aircraft{Hex: "neutral", Latitude: &lat, Longitude: &lon, PositionUpdated: &fixTime}
	noCalcSnapshot := flight.Snapshot{CheckedAt: base.Add(20 * time.Second), Status: "visible", Callsign: "NEUT1", Aircraft: []flight.Aircraft{noCalc}}
	state = nextLiveState(initial, options, noCalcSnapshot, now)
	noCalcTelemetry := state.Telemetry
	if noCalcTelemetry.HeadingDeg != nil || noCalcTelemetry.HeadingText != "unavailable" ||
		noCalcTelemetry.SpeedText != "unavailable" || noCalcTelemetry.VerticalRateText != "unavailable" ||
		noCalcTelemetry.CalculatedHeading || noCalcTelemetry.CalculatedSpeed || noCalcTelemetry.CalculatedVerticalRate {
		t.Fatalf("neutral telemetry = %+v", noCalcTelemetry)
	}

	// Non-current statuses with error/retry and ambiguous aircraft do not append.
	retryAt := base.Add(30 * time.Second)
	ambiguous := []flight.Aircraft{
		liveTestAircraft("aaa001", fixTime, 50, 10),
		liveTestAircraft("aaa002", fixTime, 51, 11),
	}
	statusCases := []struct {
		name     string
		status   string
		aircraft []flight.Aircraft
		error    string
		retry    *time.Time
	}{
		{name: "multiple_matches", status: "multiple_matches", aircraft: ambiguous},
		{name: "retrying", status: "retrying", error: "rate limited", retry: &retryAt},
		{name: "error", status: "error", error: "feed down"},
		{name: "waiting", status: "waiting"},
		{name: "missing", status: "missing"},
	}
	for index, tc := range statusCases {
		copyState := nextLiveState(initial, options, liveTestSnapshot(base, fixTime, "seed01", 50, 10), now)
		nonCurrent := flight.Snapshot{CheckedAt: base.Add(time.Duration(index+1) * 10 * time.Second), Status: tc.status, Error: tc.error, RetryAt: tc.retry, Aircraft: tc.aircraft, Callsign: "TOP"}
		state = nextLiveState(copyState, options, nonCurrent, now)
		if len(state.Fixes) != 1 || state.Telemetry.HasCurrentFix || state.Telemetry.MarkerVisible {
			t.Fatalf("%s appended/current: fixes=%d telemetry=%+v", tc.name, len(state.Fixes), state.Telemetry)
		}
		if state.Status != tc.status || state.Error != tc.error {
			t.Fatalf("%s status/error = %q/%q", tc.name, state.Status, state.Error)
		}
		if tc.retry != nil && (state.RetryAtMs == nil || *state.RetryAtMs != tc.retry.UnixMilli() || state.RetryAtUTC == "unavailable") {
			t.Fatalf("%s retry fields = %q/%v", tc.name, state.RetryAtUTC, state.RetryAtMs)
		}
		if tc.name == "multiple_matches" && state.Telemetry.Hex != "unavailable" && strings.Contains(state.Telemetry.Hex, "aaa") {
			t.Fatalf("multiple matches selected an arbitrary aircraft: %+v", state.Telemetry)
		}
	}
}

func TestLiveStateBoundedEvictionAndHistoryMetadata(t *testing.T) {
	base := time.Date(2026, 12, 26, 14, 0, 0, 0, time.UTC)
	options := liveTestOptions()
	options.MaxFixes = 3
	initial := newLiveState(options, flight.Snapshot{}, base)
	first := nextLiveState(initial, options, liveTestSnapshot(base, base, "abc001", 50, 10), base)
	state := first
	for index := 1; index < 8; index++ {
		state = nextLiveState(state, options, liveTestSnapshot(base.Add(time.Duration(index)*10*time.Second), base.Add(time.Duration(index)*10*time.Second), "abc001", 50+float64(index)*0.1, 10+float64(index)*0.1), base)
	}
	if len(state.Fixes) != 3 {
		t.Fatalf("retained fixes = %d, want 3", len(state.Fixes))
	}
	if state.Fixes[0].ID != 6 || state.Fixes[1].ID != 7 || state.Fixes[2].ID != 8 || state.LatestFixID != 8 {
		t.Fatalf("retained IDs/latest = %d,%d,%d latest %d", state.Fixes[0].ID, state.Fixes[1].ID, state.Fixes[2].ID, state.LatestFixID)
	}
	if !state.HistoryTruncated || state.EvictedBeforeFixID != 6 || state.MaxFixes != 3 {
		t.Fatalf("history metadata truncated=%v evicted=%d max=%d", state.HistoryTruncated, state.EvictedBeforeFixID, state.MaxFixes)
	}
	if len(state.Segments) != 1 || state.Segments[0].StartFix != 0 || state.Segments[0].EndFix != 2 {
		t.Fatalf("bounded segments = %+v", state.Segments)
	}
	if len(state.Fixes) > state.MaxFixes || len(state.Segments) > state.MaxFixes || len(state.Gaps) > state.MaxFixes {
		t.Fatal("derived route data exceeded max_fixes")
	}
	if len(first.Fixes) != 1 || first.Fixes[0].ID != 1 || first.Revision != 1 {
		t.Fatal("earlier immutable state was mutated")
	}
	payload, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(payload), `"schema":"aerolatch.track-live/v1"`) ||
		!strings.Contains(string(payload), `"history_truncated":true`) ||
		!strings.Contains(string(payload), `"evicted_before_fix_id":6`) {
		t.Fatalf("JSON metadata missing: %s", payload)
	}

	// Eviction prunes stale gaps and keeps only references to retained IDs.
	gapOptions := liveTestOptions()
	gapOptions.MaxFixes = 2
	gapState := newLiveState(gapOptions, flight.Snapshot{}, base)
	gapState = nextLiveState(gapState, gapOptions, liveTestSnapshot(base, base, "abc001", 50, 10), base)
	gapState = nextLiveState(gapState, gapOptions, flight.Snapshot{CheckedAt: base.Add(10 * time.Second), Status: "not_visible"}, base)
	gapState = nextLiveState(gapState, gapOptions, liveTestSnapshot(base.Add(20*time.Second), base.Add(20*time.Second), "abc001", 51, 11), base)
	if len(gapState.Fixes) != 2 || len(gapState.Gaps) != 1 || gapState.Gaps[0].Reason != "missing_fix" {
		t.Fatalf("gap state = fixes %d gaps %+v", len(gapState.Fixes), gapState.Gaps)
	}
	gapState = nextLiveState(gapState, gapOptions, flight.Snapshot{CheckedAt: base.Add(30 * time.Second), Status: "not_visible"}, base)
	gapState = nextLiveState(gapState, gapOptions, liveTestSnapshot(base.Add(40*time.Second), base.Add(40*time.Second), "abc001", 52, 12), base)
	if len(gapState.Fixes) != 2 || gapState.Fixes[0].ID != 2 || gapState.Fixes[1].ID != 3 {
		t.Fatalf("evicted gap fixes = %+v", gapState.Fixes)
	}
	if len(gapState.Gaps) != 1 || gapState.Gaps[0].AfterFixID < 2 || gapState.Gaps[0].BeforeFixID != 3 {
		t.Fatalf("evicted gaps = %+v", gapState.Gaps)
	}
	if len(gapState.Segments) != 2 || gapState.Segments[0].StartFix != 0 || gapState.Segments[0].EndFix != 0 ||
		gapState.Segments[1].StartFix != 1 || gapState.Segments[1].EndFix != 1 {
		t.Fatalf("evicted segments = %+v", gapState.Segments)
	}
	if !gapState.HistoryTruncated || gapState.EvictedBeforeFixID != 2 {
		t.Fatalf("evicted history metadata = %v/%d", gapState.HistoryTruncated, gapState.EvictedBeforeFixID)
	}
}

func TestLiveStateManyPublishesRemainBounded(t *testing.T) {
	base := time.Date(2026, 12, 26, 15, 0, 0, 0, time.UTC)
	options := liveTestOptions()
	options.MaxFixes = 5
	state := newLiveState(options, flight.Snapshot{}, base)
	for index := 0; index < 400; index++ {
		snapshot := liveTestSnapshot(base.Add(time.Duration(index)*10*time.Second), base.Add(time.Duration(index)*10*time.Second), "abc001", 50+float64(index%17)*0.01, 10+float64(index%13)*0.01)
		if index%7 == 0 {
			snapshot = flight.Snapshot{CheckedAt: base.Add(time.Duration(index) * 10 * time.Second), Status: "not_visible", Error: "fixture"}
		}
		state = nextLiveState(state, options, snapshot, base.Add(time.Duration(index)*time.Second))
		if len(state.Fixes) > 5 || len(state.Segments) > 5 || len(state.Gaps) > 4 {
			t.Fatalf("unbounded state at publish %d: fixes=%d segments=%d gaps=%d", index, len(state.Fixes), len(state.Segments), len(state.Gaps))
		}
	}
	if len(state.Fixes) != 5 || state.LatestFixID != state.Fixes[4].ID || !state.HistoryTruncated {
		t.Fatalf("final bounded state = fixes %d latest %d truncated %v", len(state.Fixes), state.LatestFixID, state.HistoryTruncated)
	}
	if state.Projection.Fitted != (len(state.Fixes) > 0) {
		t.Fatalf("projection fitted = %v", state.Projection.Fitted)
	}
}

func TestLiveProjectionFixtureMatchesClientCore(t *testing.T) {
	base := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	options := liveTestOptions()
	state := newLiveState(options, flight.Snapshot{}, base)
	state = nextLiveState(state, options, liveTestSnapshot(base, base, "abc001", 10, 179.8), base.Add(time.Minute))
	state = nextLiveState(state, options, liveTestSnapshot(base.Add(10*time.Second), base.Add(10*time.Second), "abc001", 10, -179.8), base.Add(time.Minute))
	if len(state.Fixes) != 2 || len(state.Segments) != 1 || len(state.Segments[0].MapLines) != 2 {
		t.Fatalf("fixture geometry = fixes:%d segments:%+v", len(state.Fixes), state.Segments)
	}
	projection := state.Projection
	checks := []struct {
		name string
		got  float64
		want float64
	}{
		{"min_lat", projection.MinLat, 9.995},
		{"max_lat", projection.MaxLat, 10.005},
		{"min_lon", projection.MinLon, 179.768},
		{"max_lon", projection.MaxLon, 180.232},
		{"mid_lat", projection.MidLat, 10},
		{"mid_lon", projection.MidLon, 180},
		{"cos_lat", projection.CosLat, 0.984807753012208},
		{"scale", projection.Scale, 1882.0407030641018},
		{"center_x", projection.CenterX, 500},
		{"center_y", projection.CenterY, 305},
		{"fix1_svg_x", state.Fixes[0].SvgX, 129.31034482760623},
		{"fix2_svg_x", state.Fixes[1].SvgX, 870.6896551723937},
		{"fix1_svg_y", state.Fixes[0].SvgY, 305},
		{"fix2_svg_y", state.Fixes[1].SvgY, 305},
	}
	for _, check := range checks {
		if math.Abs(check.got-check.want) > 1e-6 {
			t.Errorf("%s = %.12f, want %.12f", check.name, check.got, check.want)
		}
	}
}
