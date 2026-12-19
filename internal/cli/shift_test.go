package cli

import (
	"testing"
	"time"

	"aerolatch/internal/flight"
)

func TestShiftTrackSnapshotShiftsEveryTimestamp(t *testing.T) {
	base := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	delta := 2*time.Hour + 30*time.Minute
	pt := func(offset time.Duration) *time.Time {
		value := base.Add(offset)
		return &value
	}
	zero := time.Time{}
	snapshot := flight.Snapshot{
		CheckedAt: base, LastSeenAt: pt(1 * time.Minute), RetryAt: pt(2 * time.Minute),
		Aircraft: []flight.Aircraft{{
			PositionUpdated: pt(3 * time.Minute), LastContact: pt(4 * time.Minute),
			Calculated: &flight.CalculatedKinematics{
				GroundSpeed: &flight.CalculatedMeasurement{WindowStart: base.Add(5 * time.Minute), WindowEnd: base.Add(6 * time.Minute)},
				GroundTrack: &flight.CalculatedMeasurement{WindowStart: zero, WindowEnd: zero},
			},
		}},
		LastObserved: []flight.Aircraft{{PositionUpdated: pt(7 * time.Minute)}},
		LandingEstimate: &flight.LandingEstimate{
			TouchdownAt: pt(8 * time.Minute), BasedOnPositionAt: pt(9 * time.Minute),
		},
		Arrival: &flight.ArrivalAssessment{
			LastAirborneAt: pt(10 * time.Minute), FirstSurfaceAt: pt(11 * time.Minute), LastSurfaceAt: pt(12 * time.Minute),
			CorroboratedAt: pt(13 * time.Minute), LastObservedAt: pt(14 * time.Minute), MissingSince: pt(15 * time.Minute),
			AssessedAt: pt(16 * time.Minute),
			Approach:   &flight.ApproachEvidence{StartedAt: base.Add(17 * time.Minute), LastPositionAt: base.Add(18 * time.Minute)},
		},
		Tracking: &flight.TrackingInfo{LockedAt: pt(19 * time.Minute)},
		AirportReport: &flight.AirportReport{
			NextCheckAt: base.Add(20 * time.Minute),
			Flight: &flight.ScheduledFlight{
				DepartureDate: pt(21 * time.Minute),
				Departure: flight.FlightTimes{
					Scheduled: pt(22 * time.Minute), Estimated: pt(23 * time.Minute), Actual: pt(24 * time.Minute),
				},
				Arrival:   flight.FlightTimes{Scheduled: pt(25 * time.Minute)},
				FetchedAt: base.Add(26 * time.Minute), DataUpdatedAt: pt(27 * time.Minute),
			},
		},
		Inspection: &flight.InspectionInfo{
			UpdatedAt: base.Add(28 * time.Minute), CallsignObservedAt: pt(29 * time.Minute),
			RequestStartedAt: pt(30 * time.Minute), WaitUntil: pt(31 * time.Minute),
		},
	}
	shiftTrackSnapshot(&snapshot, delta)

	want := func(offset time.Duration) time.Time { return base.Add(offset).Add(delta) }
	expect := func(name string, got *time.Time, offset time.Duration) {
		t.Helper()
		if got == nil || !got.Equal(want(offset)) {
			t.Fatalf("%s = %v, want %v", name, got, want(offset))
		}
	}
	expect("CheckedAt", &snapshot.CheckedAt, 0)
	expect("LastSeenAt", snapshot.LastSeenAt, 1*time.Minute)
	expect("RetryAt", snapshot.RetryAt, 2*time.Minute)
	expect("PositionUpdated", snapshot.Aircraft[0].PositionUpdated, 3*time.Minute)
	expect("LastContact", snapshot.Aircraft[0].LastContact, 4*time.Minute)
	expect("window start", &snapshot.Aircraft[0].Calculated.GroundSpeed.WindowStart, 5*time.Minute)
	expect("window end", &snapshot.Aircraft[0].Calculated.GroundSpeed.WindowEnd, 6*time.Minute)
	if !snapshot.Aircraft[0].Calculated.GroundTrack.WindowStart.IsZero() || !snapshot.Aircraft[0].Calculated.GroundTrack.WindowEnd.IsZero() {
		t.Fatal("zero calculated window timestamps were shifted")
	}
	expect("last observed position", snapshot.LastObserved[0].PositionUpdated, 7*time.Minute)
	expect("TouchdownAt", snapshot.LandingEstimate.TouchdownAt, 8*time.Minute)
	expect("BasedOnPositionAt", snapshot.LandingEstimate.BasedOnPositionAt, 9*time.Minute)
	expect("LastAirborneAt", snapshot.Arrival.LastAirborneAt, 10*time.Minute)
	expect("FirstSurfaceAt", snapshot.Arrival.FirstSurfaceAt, 11*time.Minute)
	expect("LastSurfaceAt", snapshot.Arrival.LastSurfaceAt, 12*time.Minute)
	expect("CorroboratedAt", snapshot.Arrival.CorroboratedAt, 13*time.Minute)
	expect("LastObservedAt", snapshot.Arrival.LastObservedAt, 14*time.Minute)
	expect("MissingSince", snapshot.Arrival.MissingSince, 15*time.Minute)
	expect("AssessedAt", snapshot.Arrival.AssessedAt, 16*time.Minute)
	expect("Approach.StartedAt", &snapshot.Arrival.Approach.StartedAt, 17*time.Minute)
	expect("Approach.LastPositionAt", &snapshot.Arrival.Approach.LastPositionAt, 18*time.Minute)
	expect("LockedAt", snapshot.Tracking.LockedAt, 19*time.Minute)
	expect("AirportReport.NextCheckAt", &snapshot.AirportReport.NextCheckAt, 20*time.Minute)
	flightReport := snapshot.AirportReport.Flight
	expect("DepartureDate", flightReport.DepartureDate, 21*time.Minute)
	expect("Departure.Scheduled", flightReport.Departure.Scheduled, 22*time.Minute)
	expect("Departure.Estimated", flightReport.Departure.Estimated, 23*time.Minute)
	expect("Departure.Actual", flightReport.Departure.Actual, 24*time.Minute)
	expect("Arrival.Scheduled", flightReport.Arrival.Scheduled, 25*time.Minute)
	expect("FetchedAt", &flightReport.FetchedAt, 26*time.Minute)
	expect("DataUpdatedAt", flightReport.DataUpdatedAt, 27*time.Minute)
	expect("Inspection.UpdatedAt", &snapshot.Inspection.UpdatedAt, 28*time.Minute)
	expect("CallsignObservedAt", snapshot.Inspection.CallsignObservedAt, 29*time.Minute)
	expect("RequestStartedAt", snapshot.Inspection.RequestStartedAt, 30*time.Minute)
	expect("WaitUntil", snapshot.Inspection.WaitUntil, 31*time.Minute)
}

func TestShiftReplayToNowAnchorsWallClock(t *testing.T) {
	wall := time.Date(2026, 12, 19, 15, 0, 0, 0, time.UTC)
	recorded := wall.Add(-90 * time.Minute)
	fix, contact := recorded.Add(-time.Second), recorded.Add(-time.Second)
	track := flight.Snapshot{
		CheckedAt: recorded,
		Aircraft:  []flight.Aircraft{{PositionUpdated: &fix, LastContact: &contact}},
	}
	shiftTrackToNow(&track, wall)
	if !track.CheckedAt.Equal(wall) {
		t.Fatalf("track CheckedAt = %s, want %s", track.CheckedAt, wall)
	}
	if got := track.Aircraft[0].PositionUpdated; got == nil || !got.Equal(wall.Add(-time.Second)) {
		t.Fatalf("track fix = %v, want %s", got, wall.Add(-time.Second))
	}
	zero := time.Time{}
	trackZero := flight.Snapshot{CheckedAt: zero, Aircraft: []flight.Aircraft{{PositionUpdated: &zero}}}
	shiftTrackToNow(&trackZero, wall)
	if !trackZero.CheckedAt.IsZero() || trackZero.Aircraft[0].PositionUpdated == nil || !trackZero.Aircraft[0].PositionUpdated.IsZero() {
		t.Fatal("shiftTrackToNow changed zero timestamps")
	}

	nearbyFix := recorded.Add(-time.Second)
	nearby := flight.NearbySnapshot{
		CheckedAt: recorded,
		Aircraft:  []flight.NearbyAircraft{{Aircraft: flight.Aircraft{PositionUpdated: &nearbyFix}}},
	}
	shiftNearbyToNow(&nearby, wall)
	if !nearby.CheckedAt.Equal(wall) || nearby.Aircraft[0].PositionUpdated == nil || !nearby.Aircraft[0].PositionUpdated.Equal(wall.Add(-time.Second)) {
		t.Fatalf("nearby shifted incorrectly: checked=%s fix=%v", nearby.CheckedAt, nearby.Aircraft[0].PositionUpdated)
	}
	nearbyZero := flight.NearbySnapshot{CheckedAt: zero, Aircraft: []flight.NearbyAircraft{{Aircraft: flight.Aircraft{PositionUpdated: &zero}}}}
	shiftNearbyToNow(&nearbyZero, wall)
	if !nearbyZero.CheckedAt.IsZero() || nearbyZero.Aircraft[0].PositionUpdated == nil || !nearbyZero.Aircraft[0].PositionUpdated.IsZero() {
		t.Fatal("shiftNearbyToNow changed zero timestamps")
	}
}

func TestShiftTrackAndNearbyPreserveZeroAndNilTimestamps(t *testing.T) {
	delta := 90 * time.Minute
	zero := time.Time{}

	track := flight.Snapshot{
		CheckedAt: zero, LastSeenAt: nil, RetryAt: &zero,
		Aircraft: []flight.Aircraft{{
			PositionUpdated: &zero, LastContact: &zero,
			Calculated: &flight.CalculatedKinematics{
				GroundSpeed: &flight.CalculatedMeasurement{WindowStart: zero, WindowEnd: zero},
			},
		}},
		LandingEstimate: &flight.LandingEstimate{TouchdownAt: &zero, BasedOnPositionAt: nil},
		Arrival: &flight.ArrivalAssessment{
			LastAirborneAt: &zero, FirstSurfaceAt: nil, LastSurfaceAt: nil, CorroboratedAt: nil,
			LastObservedAt: nil, MissingSince: nil, AssessedAt: &zero,
			Approach: &flight.ApproachEvidence{StartedAt: zero, LastPositionAt: zero},
		},
		Tracking: &flight.TrackingInfo{LockedAt: nil},
		AirportReport: &flight.AirportReport{
			NextCheckAt: zero,
			Flight: &flight.ScheduledFlight{
				DepartureDate: &zero,
				Departure:     flight.FlightTimes{Scheduled: &zero, Estimated: nil, Actual: &zero},
				Arrival:       flight.FlightTimes{Scheduled: &zero, Estimated: nil, Actual: nil},
				FetchedAt:     zero, DataUpdatedAt: nil,
			},
		},
		Inspection: &flight.InspectionInfo{
			UpdatedAt: zero, CallsignObservedAt: &zero, RequestStartedAt: nil, WaitUntil: &zero,
		},
	}
	shiftTrackSnapshot(&track, delta)
	if !track.CheckedAt.IsZero() || track.LastSeenAt != nil || track.RetryAt == nil || !track.RetryAt.IsZero() {
		t.Fatal("zero top-level track timestamps changed")
	}
	aircraft := track.Aircraft[0]
	if aircraft.PositionUpdated == nil || !aircraft.PositionUpdated.IsZero() || aircraft.LastContact == nil || !aircraft.LastContact.IsZero() {
		t.Fatal("zero aircraft track timestamps changed")
	}
	if !aircraft.Calculated.GroundSpeed.WindowStart.IsZero() || !aircraft.Calculated.GroundSpeed.WindowEnd.IsZero() {
		t.Fatal("zero calculated window timestamps changed")
	}
	if track.LandingEstimate.TouchdownAt == nil || !track.LandingEstimate.TouchdownAt.IsZero() || track.LandingEstimate.BasedOnPositionAt != nil {
		t.Fatal("zero/nil landing estimate timestamps changed")
	}
	arrival := track.Arrival
	if arrival.LastAirborneAt == nil || !arrival.LastAirborneAt.IsZero() || arrival.AssessedAt == nil || !arrival.AssessedAt.IsZero() ||
		arrival.FirstSurfaceAt != nil || arrival.LastSurfaceAt != nil || arrival.CorroboratedAt != nil || arrival.LastObservedAt != nil || arrival.MissingSince != nil {
		t.Fatal("zero/nil arrival timestamps changed")
	}
	if !arrival.Approach.StartedAt.IsZero() || !arrival.Approach.LastPositionAt.IsZero() || track.Tracking.LockedAt != nil {
		t.Fatal("zero/nil approach or tracking timestamps changed")
	}
	report := track.AirportReport
	if !report.NextCheckAt.IsZero() || !report.Flight.FetchedAt.IsZero() || report.Flight.DataUpdatedAt != nil ||
		report.Flight.DepartureDate == nil || !report.Flight.DepartureDate.IsZero() ||
		report.Flight.Departure.Scheduled == nil || !report.Flight.Departure.Scheduled.IsZero() ||
		report.Flight.Departure.Estimated != nil || report.Flight.Departure.Actual == nil || !report.Flight.Departure.Actual.IsZero() ||
		report.Flight.Arrival.Scheduled == nil || !report.Flight.Arrival.Scheduled.IsZero() || report.Flight.Arrival.Estimated != nil {
		t.Fatal("zero/nil airport report timestamps changed")
	}
	inspection := track.Inspection
	if !inspection.UpdatedAt.IsZero() || inspection.CallsignObservedAt == nil || !inspection.CallsignObservedAt.IsZero() ||
		inspection.RequestStartedAt != nil || inspection.WaitUntil == nil || !inspection.WaitUntil.IsZero() {
		t.Fatal("zero/nil inspection timestamps changed")
	}

	nearby := flight.NearbySnapshot{
		CheckedAt: zero, LastSeenAt: &zero, RetryAt: nil,
		Aircraft: []flight.NearbyAircraft{{Aircraft: flight.Aircraft{
			PositionUpdated: &zero, LastContact: &zero,
			Calculated: &flight.CalculatedKinematics{
				GroundSpeed: &flight.CalculatedMeasurement{WindowStart: zero, WindowEnd: zero},
			},
		}}},
		Interference: &flight.InterferenceAssessment{
			WindowFrom: zero, WindowTo: zero, ValidUntil: &zero,
			Evidence: []flight.InterferenceEvidence{{FirstFix: zero, LastFix: zero}},
		},
	}
	shiftNearby(&nearby, delta)
	if !nearby.CheckedAt.IsZero() || nearby.LastSeenAt == nil || !nearby.LastSeenAt.IsZero() || nearby.RetryAt != nil {
		t.Fatal("zero/nil nearby top-level timestamps changed")
	}
	if nearby.Aircraft[0].PositionUpdated == nil || !nearby.Aircraft[0].PositionUpdated.IsZero() ||
		nearby.Aircraft[0].LastContact == nil || !nearby.Aircraft[0].LastContact.IsZero() ||
		!nearby.Aircraft[0].Calculated.GroundSpeed.WindowStart.IsZero() || !nearby.Aircraft[0].Calculated.GroundSpeed.WindowEnd.IsZero() {
		t.Fatal("zero nearby aircraft timestamps changed")
	}
	assessment := nearby.Interference
	if !assessment.WindowFrom.IsZero() || !assessment.WindowTo.IsZero() || assessment.ValidUntil == nil || !assessment.ValidUntil.IsZero() ||
		!assessment.Evidence[0].FirstFix.IsZero() || !assessment.Evidence[0].LastFix.IsZero() {
		t.Fatal("zero/nil interference timestamps changed")
	}
}
