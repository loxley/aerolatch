package interference

import (
	"fmt"
	"testing"
	"time"

	"aerolatch/internal/flight"
)

var epoch = time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

func at(seconds int) time.Time { return epoch.Add(time.Duration(seconds) * time.Second) }

func reports(seconds int, quality ...int) []flight.NearbyAircraft {
	rows := make([]flight.NearbyAircraft, 0, len(quality))
	for i, value := range quality {
		fix, lat, lon, nic := at(seconds), 55.0, 12.0, 8
		rows = append(rows, flight.NearbyAircraft{Aircraft: flight.Aircraft{
			Hex: fmt.Sprintf("%06x", i+1), Latitude: &lat, Longitude: &lon, PositionUpdated: &fix,
			Navigation: &flight.NavigationIntegrity{ReportType: "adsb_icao", NACp: &value, NIC: &nic},
		}})
	}
	return rows
}

func expectAssessment(t *testing.T, a *flight.InterferenceAssessment, state flight.InterferenceState, comparable, degraded, cluster int) {
	t.Helper()
	if a.State != state || a.Comparable != comparable || a.Degraded != degraded || a.Cluster != cluster {
		t.Fatalf("want %s, %d comparable, %d degraded, %d overlapping; got %+v", state, comparable, degraded, cluster, a)
	}
}

func TestMonitorRequiresBaselineAndDistinctSustainedFixes(t *testing.T) {
	var m Monitor
	expectAssessment(t, m.Observe(at(0), reports(0, 11, 11, 11, 11)), flight.InterferenceInsufficient, 0, 0, 0)
	expectAssessment(t, m.Observe(at(10), reports(10, 11, 11, 11, 11)), flight.InterferenceNone, 4, 0, 0)
	firstDrop := reports(20, 8, 8, 8, 11)
	expectAssessment(t, m.Observe(at(20), firstDrop), flight.InterferenceNone, 4, 0, 0)
	expectAssessment(t, m.Observe(at(41), firstDrop), flight.InterferenceNone, 4, 0, 0)
	expectAssessment(t, m.Observe(at(42), reports(39, 8, 8, 8, 11)), flight.InterferenceNone, 4, 0, 0)
	result := m.Observe(at(43), reports(40, 8, 8, 8, 11))
	expectAssessment(t, result, flight.InterferencePossible, 4, 3, 3)
	if !result.WindowFrom.Equal(at(-77)) || !result.WindowTo.Equal(at(43)) ||
		result.ValidUntil == nil || !result.ValidUntil.Equal(at(130)) {
		t.Fatalf("unexpected assessment window/expiry: %+v", result)
	}
	for i, e := range result.Evidence {
		want := flight.InterferenceChange{Field: "nac_p", Baseline: 11, Current: 8}
		if !e.InCluster || e.Hex != fmt.Sprintf("%06x", i+1) || !e.FirstFix.Equal(at(20)) ||
			!e.LastFix.Equal(at(40)) || len(e.Changes) != 1 || e.Changes[0] != want {
			t.Errorf("incorrect cluster evidence: %+v", e)
		}
	}
	// Clearing a sustained drop takes effect as soon as a recovery is observed.
	expectAssessment(t, m.Observe(at(50), reports(50, 11, 8, 8, 11)), flight.InterferenceDegradation, 4, 2, 0)
	expectAssessment(t, m.Observe(at(51), nil), flight.InterferenceInsufficient, 0, 0, 0)
	expectAssessment(t, m.Observe(at(71), reports(71, 8, 8, 8, 11)), flight.InterferenceNone, 4, 0, 0)
	// A gap longer than the observation window also breaks persistence.
	expectAssessment(t, m.Observe(at(192), reports(192, 8, 8, 8, 11)), flight.InterferenceNone, 4, 0, 0)
}

func TestMonitorCountsComparableAircraftRatherThanJustEligible(t *testing.T) {
	var m Monitor
	expectAssessment(t, m.Observe(at(0), reports(0, 11, 11)), flight.InterferenceInsufficient, 0, 0, 0)
	expectAssessment(t, m.Observe(at(10), reports(10, 8, 8, 0)), flight.InterferenceInsufficient, 2, 0, 0)
	expectAssessment(t, m.Observe(at(30), reports(30, 8, 8, 0)), flight.InterferenceDegradation, 3, 2, 0)
	// Losing the third aircraft also means losing the minimum coverage.
	expectAssessment(t, m.Observe(at(40), reports(40, 8, 8)), flight.InterferenceInsufficient, 2, 2, 0)

	m = Monitor{}
	rows := reports(0, 0, 0, 0)
	for i := range rows {
		rows[i].Navigation.NIC = nil
	}
	m.Observe(at(0), rows)
	rows = reports(20, 0, 0, 0)
	for i := range rows {
		rows[i].Navigation.NIC = nil
	}
	expectAssessment(t, m.Observe(at(20), rows), flight.InterferenceInsufficient, 0, 0, 0)
}

func TestMonitorRejectsUnsuitableReportsWithoutDiscardingUnrelatedAttribution(t *testing.T) {
	var m Monitor
	m.Observe(at(0), reports(0, 11, 11, 11, 11, 11, 11, 11, 11, 11, 11))
	rows := reports(91, 8, 8, 8, 8, 8, 8, 8, 8, 8, 8)
	stale, future := at(0), at(92)
	rows[0].PositionUpdated = &stale
	rows[1].PositionUpdated = &future
	rows[2].LastContact = &stale
	rows[3].Navigation = nil
	rows[4].Navigation.ReportType = "mlat"
	rows[5].Navigation.ReportType = "" // Unknown source is not inferred.
	rows[6].Navigation.TISBFields = []string{"lon"}
	rows[7].Navigation.MLATFields = []string{"gs"}
	rows[8].Navigation.MLATFields = []string{"nac_p"}
	rows[8].Navigation.NIC = nil
	rows[9].Navigation.TISBFields = []string{"rc"}
	result := m.Observe(at(91), rows)
	expectAssessment(t, result, flight.InterferenceInsufficient, 2, 0, 0)
	if result.Observed != 10 || result.Eligible != 2 {
		t.Fatalf("incorrect source/freshness filtering: %+v", result)
	}
}

func TestMonitorAppliesFieldThresholdsAndDoesNotCombineTransientDrops(t *testing.T) {
	var m Monitor
	quality := func(seconds, nic, nacp, radius int) []flight.NearbyAircraft {
		rows := reports(seconds, nacp, nacp, nacp)
		for i := range rows {
			rows[i].Navigation.NIC = &nic
			rows[i].Navigation.RadiusM = &radius
		}
		return rows
	}
	m.Observe(at(0), quality(0, 8, 11, 250))
	expectAssessment(t, m.Observe(at(20), quality(20, 6, 9, 499)), flight.InterferenceNone, 3, 0, 0)
	expectAssessment(t, m.Observe(at(40), quality(40, 7, 8, 0)), flight.InterferenceNone, 3, 0, 0)
	expectAssessment(t, m.Observe(at(60), quality(60, 7, 9, 500)), flight.InterferenceNone, 3, 0, 0)
	result := m.Observe(at(80), quality(80, 7, 9, 500))
	expectAssessment(t, result, flight.InterferencePossible, 3, 3, 3)
	if got := result.Evidence[0].Changes; len(got) != 1 || got[0] != (flight.InterferenceChange{Field: "rc_m", Baseline: 250, Current: 500}) {
		t.Fatalf("incorrect radius evidence: %+v", got)
	}
	expectAssessment(t, m.Observe(at(90), quality(90, 6, 0, 0)), flight.InterferenceNone, 3, 0, 0)
	result = m.Observe(at(110), quality(110, 6, 0, 0))
	expectAssessment(t, result, flight.InterferencePossible, 3, 3, 3)
	if got := result.Evidence[0].Changes; len(got) != 2 || got[0].Field != "nic" || got[1].Field != "nac_p" || got[1].Current != 0 {
		t.Fatalf("incorrect threshold or zero handling: %+v", got)
	}
}

func TestMonitorRejectsOutOfOrderFixesAndMetadataChangesOnSameFix(t *testing.T) {
	var m Monitor
	m.Observe(at(0), reports(0, 11, 11, 11))
	m.Observe(at(20), reports(20, 8, 8, 8))
	expectAssessment(t, m.Observe(at(30), reports(20, 7, 7, 7)), flight.InterferenceInsufficient, 0, 0, 0)
	expectAssessment(t, m.Observe(at(40), reports(40, 8, 8, 8)), flight.InterferenceNone, 3, 0, 0)
	expectAssessment(t, m.Observe(at(50), reports(39, 8, 8, 8)), flight.InterferenceInsufficient, 0, 0, 0)
	expectAssessment(t, m.Observe(at(60), reports(60, 8, 8, 8)), flight.InterferenceNone, 3, 0, 0)
	expectAssessment(t, m.Observe(at(60), reports(60, 8, 8, 8)), flight.InterferenceInsufficient, 0, 0, 0)
	expectAssessment(t, m.Observe(at(80), reports(80, 8, 8, 8)), flight.InterferencePossible, 3, 3, 3)
}

func TestClusterRequiresCommonTimeInsideWindow(t *testing.T) {
	for _, tt := range []struct {
		name      string
		intervals [][2]int
		cutoff    int
		count     int
	}{
		{"staggered", [][2]int{{0, 35}, {10, 45}, {20, 55}, {50, 70}}, 0, 3},
		{"chained", [][2]int{{0, 22}, {20, 42}, {40, 62}}, 0, 2},
		{"separate", [][2]int{{0, 20}, {21, 41}, {42, 62}}, 0, 1},
		{"expired", [][2]int{{0, 40}, {3, 42}, {12, 52}}, 41, 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var evidence []flight.InterferenceEvidence
			for _, interval := range tt.intervals {
				evidence = append(evidence, flight.InterferenceEvidence{FirstFix: at(interval[0]), LastFix: at(interval[1])})
			}
			if got := markCluster(evidence, at(tt.cutoff)); got != tt.count {
				t.Fatalf("got %d overlapping, want %d", got, tt.count)
			}
			for i, e := range evidence {
				if e.InCluster != (tt.count >= minAircraft && i < 3) {
					t.Errorf("evidence %d incorrectly marked: %+v", i, e)
				}
			}
		})
	}
}

func TestMonitorDoesNotClusterLaggedFixesSeenInTheSamePoll(t *testing.T) {
	var m Monitor
	for _, seconds := range []int{0, 20, 40} {
		quality := 8
		if seconds == 0 {
			quality = 11
		}
		rows := reports(seconds, quality, quality, quality)
		for i := range rows {
			fix := at(seconds - (2-i)*40)
			rows[i].PositionUpdated = &fix
		}
		result := m.Observe(at(seconds), rows)
		if seconds == 40 {
			expectAssessment(t, result, flight.InterferenceDegradation, 3, 3, 0)
		}
	}
}

func TestMonitorBoundsHistoryAndExpiresBaselines(t *testing.T) {
	var m Monitor
	values := make([]int, maxAircraft+1)
	for i := range values {
		values[i] = 11
	}
	m.Observe(at(0), reports(0, values...))
	if len(m.aircraft) != maxAircraft {
		t.Fatalf("aircraft cap not applied: %d", len(m.aircraft))
	}
	for i := 1; i <= 601; i++ {
		// Stress the sample cap independently of the CLI's minimum poll interval.
		m.Observe(at(i), reports(i, 8))
	}
	h := m.aircraft["000001"]
	if len(m.aircraft) != 1 || len(h.samples) > maxSamples || h.samples[0].fix.Before(at(1)) {
		t.Fatalf("history not bounded: %d aircraft, %d samples", len(m.aircraft), len(h.samples))
	}
	m = Monitor{}
	m.Observe(at(0), reports(0, 11, 11, 11))
	for i := 60; i <= 600; i += 60 {
		m.Observe(at(i), reports(i, 8, 8, 8))
	}
	expectAssessment(t, m.Observe(at(601), reports(601, 8, 8, 8)), flight.InterferenceNone, 3, 0, 0)
	expectAssessment(t, m.Observe(at(902), reports(902, 8, 8, 8)), flight.InterferenceInsufficient, 0, 0, 0)
}
