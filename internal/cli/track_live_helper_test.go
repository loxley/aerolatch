package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"aerolatch/internal/flight"
	"aerolatch/internal/recording"
	"aerolatch/internal/trackweb"
)

// TestTrackLiveCLIHelper is an env-gated deterministic live-server fixture for
// headless browser tests. It is normally run from a compiled test binary with
// AEROLATCH_TRACK_WEB_TEST=1 and a scenario environment. Documented variables:
// AEROLATCH_TRACK_WEB_TEST_SCENARIO (live, no-current or stream),
// AEROLATCH_TRACK_WEB_TEST_STEP_MS, AEROLATCH_TRACK_WEB_TEST_MAX_FIXES,
// AEROLATCH_TRACK_WEB_TEST_STALE_AFTER_MS and
// AEROLATCH_TRACK_WEB_TEST_RECORD (new NDJSON path).
func TestTrackLiveCLIHelper(t *testing.T) {
	if os.Getenv("AEROLATCH_TRACK_WEB_TEST") != "1" {
		t.Skip("live browser fixture helper; run the compiled test binary with AEROLATCH_TRACK_WEB_TEST=1")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	scenario := strings.TrimSpace(os.Getenv("AEROLATCH_TRACK_WEB_TEST_SCENARIO"))
	if scenario == "" {
		scenario = "live"
	}
	step := liveHelperMilliseconds(t, "AEROLATCH_TRACK_WEB_TEST_STEP_MS", 120)
	maxFixes := liveHelperPositiveInt(t, "AEROLATCH_TRACK_WEB_TEST_MAX_FIXES")
	staleAfter := liveHelperMilliseconds(t, "AEROLATCH_TRACK_WEB_TEST_STALE_AFTER_MS", 0)
	const interval = 10 * time.Second

	initial := flight.Snapshot{
		Query:    "abc001",
		Callsign: "TEST123",
		Source:   "ADSB.lol",
		Status:   "connecting",
		Tracking: liveFixtureTracking(),
	}
	options := trackweb.LiveOptions{
		Query:      "abc001",
		Callsign:   "TEST123",
		Provider:   "ADSB.lol",
		Interval:   interval,
		Timeout:    5 * time.Second,
		Initial:    initial,
		MaxFixes:   maxFixes,
		StaleAfter: staleAfter,
	}
	server, err := trackweb.NewLiveServer(options)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()

	var recorder *recording.TrackWriter
	var liveRecorder liveSnapshotRecorder
	if path := strings.TrimSpace(os.Getenv("AEROLATCH_TRACK_WEB_TEST_RECORD")); path != "" {
		recorder, err = recording.CreateTrack(path, trackRecordingMetadata(
			"ADSB.lol", interval, "abc001", "TEST123",
			flight.Target{Kind: flight.ByHex, Value: "abc001"},
		))
		if err != nil {
			t.Fatal(err)
		}
		liveRecorder = recorder
	}
	runErr := runTrackWeb(ctx, os.Stderr, server, liveRecorder, nil, func(ctx context.Context, emit func(flight.Snapshot) error) error {
		return runLiveTestSequence(ctx, scenario, step, emit)
	})
	if recorder != nil {
		runErr = finishRecordingExit(runErr, recorder.Close, recorder.CloseIncomplete)
	}
	if runErr != nil && !errors.Is(runErr, context.Canceled) {
		t.Fatal(runErr)
	}
}

func liveHelperMilliseconds(t *testing.T, name string, fallback time.Duration) time.Duration {
	t.Helper()
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value <= 0 {
		t.Fatalf("%s must be a positive integer millisecond value, got %q", name, raw)
	}
	return time.Duration(value) * time.Millisecond
}

func liveHelperPositiveInt(t *testing.T, name string) int {
	t.Helper()
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return 0
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value <= 0 {
		t.Fatalf("%s must be a positive integer, got %q", name, raw)
	}
	return value
}

func liveFixtureTracking() *flight.TrackingInfo {
	return &flight.TrackingInfo{
		Lookup:      flight.Target{Kind: flight.ByHex, Value: "abc001"},
		LockedHex:   "abc001",
		FlightState: "tracking",
		Reason:      "fixture",
	}
}

func liveFixtureSnapshot(status string, fixTime time.Time, latitude, longitude float64, altitude, speed, track, vertical *float64, onGround *bool, calculated *flight.CalculatedKinematics) flight.Snapshot {
	checkedAt := time.Now().UTC()
	positionUpdated := fixTime
	lastContact := fixTime
	aircraft := flight.Aircraft{
		Hex:             "abc001",
		Callsign:        "TEST123",
		Registration:    "SE-TST",
		Type:            "B738",
		Latitude:        &latitude,
		Longitude:       &longitude,
		AltitudeFeet:    altitude,
		GroundSpeed:     speed,
		Track:           track,
		VerticalRate:    vertical,
		OnGround:        onGround,
		PositionUpdated: &positionUpdated,
		LastContact:     &lastContact,
		Calculated:      calculated,
	}
	return flight.Snapshot{
		CheckedAt: checkedAt,
		Query:     "abc001",
		Callsign:  "TEST123",
		Source:    "ADSB.lol",
		Status:    status,
		Aircraft:  []flight.Aircraft{aircraft},
		Tracking:  liveFixtureTracking(),
	}
}

func runLiveTestSequence(ctx context.Context, scenario string, step time.Duration, emit func(flight.Snapshot) error) error {
	if step <= 0 {
		step = time.Millisecond
	}
	wait := func() error {
		timer := time.NewTimer(step)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return nil
		}
	}
	send := func(snapshot flight.Snapshot) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return emit(snapshot)
	}
	hold := func() error {
		<-ctx.Done()
		return ctx.Err()
	}

	if err := wait(); err != nil {
		return err
	}
	fix1 := liveFixtureSnapshot("visible", time.Now().UTC().Add(-2*time.Second), 59.60, 17.90,
		floatValue(8000), floatValue(400), floatValue(90), floatValue(500), boolValue(false), nil)
	if err := send(fix1); err != nil {
		return err
	}
	if err := wait(); err != nil {
		return err
	}
	fix2 := liveFixtureSnapshot("visible", time.Now().UTC().Add(-time.Second), 59.62, 18.02,
		floatValue(8500), floatValue(420), floatValue(135), floatValue(800), boolValue(false), nil)
	if err := send(fix2); err != nil {
		return err
	}
	if err := wait(); err != nil {
		return err
	}
	duplicate := fix2
	duplicate.CheckedAt = time.Now().UTC()
	if err := send(duplicate); err != nil {
		return err
	}
	if err := wait(); err != nil {
		return err
	}
	calculatedFix := liveFixtureSnapshot("visible", time.Now().UTC().Add(-time.Second), 59.64, 18.14,
		nil, nil, nil, nil, boolValue(false), &flight.CalculatedKinematics{
			GroundSpeed:  &flight.CalculatedMeasurement{Value: 450, Unit: "kt", Samples: 3, Method: "fixture"},
			GroundTrack:  &flight.CalculatedMeasurement{Value: 45, Unit: "deg", Samples: 3, Method: "fixture"},
			VerticalRate: &flight.CalculatedMeasurement{Value: -600, Unit: "ft/min", Samples: 3, Method: "fixture"},
		})
	if err := send(calculatedFix); err != nil {
		return err
	}
	if err := wait(); err != nil {
		return err
	}
	neutralFix := liveFixtureSnapshot("visible", time.Now().UTC().Add(-time.Second), 59.66, 18.22,
		floatValue(9000), nil, nil, nil, nil, nil)
	if err := send(neutralFix); err != nil {
		return err
	}
	if err := wait(); err != nil {
		return err
	}
	notVisible := flight.Snapshot{
		CheckedAt: time.Now().UTC(),
		Query:     "abc001",
		Callsign:  "TEST123",
		Source:    "ADSB.lol",
		Status:    "not_visible",
		Aircraft:  []flight.Aircraft{},
		Tracking:  liveFixtureTracking(),
	}
	if err := send(notVisible); err != nil {
		return err
	}
	if err := wait(); err != nil {
		return err
	}
	retryAt := time.Now().UTC().Add(5 * time.Second)
	retrying := flight.Snapshot{
		CheckedAt: time.Now().UTC(),
		Query:     "abc001",
		Callsign:  "TEST123",
		Source:    "ADSB.lol",
		Status:    "retrying",
		Error:     "fixture feed error",
		RetryAt:   &retryAt,
		Aircraft:  []flight.Aircraft{},
		Tracking:  liveFixtureTracking(),
	}
	if err := send(retrying); err != nil {
		return err
	}
	if err := wait(); err != nil {
		return err
	}
	recovery := liveFixtureSnapshot("visible", time.Now().UTC().Add(-time.Second), 59.68, 18.30,
		floatValue(9000), floatValue(430), floatValue(180), floatValue(-700), boolValue(false), nil)
	if err := send(recovery); err != nil {
		return err
	}
	if err := wait(); err != nil {
		return err
	}
	final := liveFixtureSnapshot("visible", time.Now().UTC().Add(-time.Second), 59.70, 18.40,
		floatValue(9500), floatValue(440), floatValue(225), floatValue(-500), boolValue(false), nil)
	if err := send(final); err != nil {
		return err
	}

	switch scenario {
	case "live", "evict":
		return hold()
	case "no-current":
		if err := wait(); err != nil {
			return err
		}
		retryAt := time.Now().UTC().Add(5 * time.Second)
		finalError := flight.Snapshot{
			CheckedAt: time.Now().UTC(),
			Query:     "abc001",
			Callsign:  "TEST123",
			Source:    "ADSB.lol",
			Status:    "retrying",
			Error:     "fixture feed error",
			RetryAt:   &retryAt,
			Aircraft:  []flight.Aircraft{},
			Tracking:  liveFixtureTracking(),
		}
		if err := send(finalError); err != nil {
			return err
		}
		return hold()
	case "stream":
		for index := 0; ; index++ {
			if err := wait(); err != nil {
				return err
			}
			latitude := 59.70 + float64(index+1)*0.01
			longitude := 18.40 + float64(index+1)*0.02
			altitude := 9500 + float64((index+1)%5)*100
			speed := 440 + float64((index+1)%3)*5
			track := float64(((index + 1) * 30) % 360)
			vertical := float64(-500 + ((index+1)%3)*100)
			snapshot := liveFixtureSnapshot("visible", time.Now().UTC().Add(-time.Second), latitude, longitude,
				&altitude, &speed, &track, &vertical, boolValue(false), nil)
			if err := send(snapshot); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("unknown live test scenario %q", scenario)
	}
}

func boolValue(value bool) *bool { return &value }
