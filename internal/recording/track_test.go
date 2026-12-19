package recording

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"aerolatch/internal/flight"
)

func testTrackMeta() TrackMetadata {
	lookup := flight.Target{Kind: flight.ByCallsign, Value: "TEST123"}
	return TrackMetadata{
		Provider: "ADSB.fi",
		Interval: 30 * time.Second,
		Query:    "D85373",
		Callsign: "TEST123",
		Lookup:   &lookup,
	}
}

func trackTestSnapshot(at time.Time, hex string) flight.Snapshot {
	lat, lon := 59.34, 18.08
	fix := at.Add(-time.Second)
	touchdown := at.Add(time.Minute)
	assessed := at.Add(-time.Second)
	distance := 12.5
	approachStart := at.Add(-2 * time.Minute)
	departure := at.Add(-time.Hour)
	fetched := at.Add(-5 * time.Second)
	nextCheck := at.Add(10 * time.Minute)
	locked := at.Add(-30 * time.Second)
	delayed := at.Add(15 * time.Second)
	scheduled := at.Add(time.Hour)
	updated := at.Add(2 * time.Second)
	return flight.Snapshot{
		CheckedAt: at, Query: "D85373", Callsign: "TEST123", Source: "ADSB.fi", Status: "visible",
		Route: &flight.Route{
			FlightNumber: "D85373", Callsign: "TEST123", Airline: "Test Air",
			Origin:      flight.Airport{IATA: "ARN", ICAO: "ESSA", Name: "Stockholm-Arlanda"},
			Destination: flight.Airport{IATA: "LHR", ICAO: "EGLL", Name: "London Heathrow"},
		},
		Destination: &flight.Destination{Airport: flight.Airport{IATA: "LHR"}, Source: "adsbdb", DataSource: "adsbdb"},
		Aircraft: []flight.Aircraft{{
			Hex: hex, Callsign: "TEST123", Registration: "SE-TST", Type: "A320",
			Latitude: &lat, Longitude: &lon, AltitudeFeet: floatPtr(10000), GroundSpeed: floatPtr(440),
			Track: floatPtr(250), VerticalRate: floatPtr(-640), PositionUpdated: &fix, LastContact: &fix,
			Calculated: &flight.CalculatedKinematics{GroundSpeed: &flight.CalculatedMeasurement{
				Value: 430, Unit: "kt", WindowStart: fix, WindowEnd: at, Samples: 3, Method: "average",
			}},
		}},
		LandingEstimate: &flight.LandingEstimate{
			Status: "estimated", Reason: "descent toward destination", Quality: "rough", Phase: "approach",
			DistanceNM: &distance, TouchdownAt: &touchdown, MinutesRemaining: floatPtr(4), BasedOnPositionAt: &fix,
			SmoothedGroundSpeed: floatPtr(420), CalculatedInputs: []string{"ground_speed"},
		},
		Arrival: &flight.ArrivalAssessment{
			Status: "airborne", Reason: "airborne observation; no landing inferred", AircraftHex: hex,
			DistanceNM: &distance, LastAirborneAt: &fix, LastObservedAt: &fix, AssessedAt: &assessed,
			Approach: &flight.ApproachEvidence{
				StartedAt: approachStart, LastPositionAt: fix, ObservationCount: 3,
				LastDistanceNM: 1.2, LastHeightFeet: 800, LastSpeedKnots: 140, AltitudeDropFeet: 1200,
				ProgressNM: 8.5, SpeedSource: "reported",
			},
		},
		Tracking: &flight.TrackingInfo{
			Lookup: flight.Target{Kind: flight.ByCallsign, Value: "TEST123"}, LockedHex: hex, LockedAt: &locked,
			FlightState: "tracking", Reason: "locked to observed aircraft", LiveLookupPerformed: true,
		},
		AirportReport: &flight.AirportReport{
			Source: "Swedavia", Airport: "ARN", Direction: "departures", Date: "2026-12-19", Match: "matched",
			NextCheckAt: nextCheck, Stale: false,
			Flight: &flight.ScheduledFlight{
				FlightID: "20261219-D85373", Callsign: "NSZ5373", Registration: "SE-TST",
				Origin: flight.Airport{IATA: "ARN"}, Destination: flight.Airport{IATA: "LHR"},
				Departure: flight.FlightTimes{Scheduled: &scheduled, Estimated: &delayed, Actual: &departure},
				Arrival:   flight.FlightTimes{Scheduled: &scheduled}, DepartureDate: &departure,
				StatusCode: "A", StatusText: "Airborne", FetchedAt: fetched, DataUpdatedAt: &updated,
			},
		},
		Inspection: &flight.InspectionInfo{
			UpdatedAt: updated, CallsignObservedAt: &fix, RouteStatus: "resolved", RouteCallsign: "TEST123",
			RequestStartedAt: &locked, WaitUntil: &delayed, SwedaviaStatus: "matched",
		},
	}
}

func floatPtr(value float64) *float64 { return &value }

func rawTrackHeader(t *testing.T, schema string) string {
	t.Helper()
	line, err := json.Marshal(TrackHeader{
		Kind: kindHeader, Schema: schema, CreatedAt: time.Now().UTC(), Provider: "ADSB.fi",
		Interval: "30s", Query: "D85373",
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(line)
}

func rawTrackSnapshot(t *testing.T, seq uint64, snapshot flight.Snapshot) string {
	t.Helper()
	line, err := json.Marshal(TrackEntry{Kind: kindSnapshot, Seq: seq, Snapshot: snapshot})
	if err != nil {
		t.Fatal(err)
	}
	return string(line)
}

func rawFooter(t *testing.T, snapshots uint64, last *time.Time, complete bool) string {
	t.Helper()
	line, err := json.Marshal(Footer{Kind: kindFooter, Snapshots: snapshots, LastCheckedAt: last, Complete: complete})
	if err != nil {
		t.Fatal(err)
	}
	return string(line)
}

func TestTrackRoundTripPreservesCompleteSnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "flight.ndjson")
	w, err := CreateTrack(path, testTrackMeta())
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	first, second := trackTestSnapshot(start, "abc001"), trackTestSnapshot(start.Add(30*time.Second), "abc001")
	if err := w.Write(first); err != nil {
		t.Fatal(err)
	}
	if err := w.Write(second); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := OpenTrack(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	header := r.Header()
	if header.Schema != TrackSchema || header.Provider != "ADSB.fi" || header.Interval != "30s" || header.Query != "D85373" || header.Callsign != "TEST123" || header.Lookup == nil || header.Lookup.Value != "TEST123" {
		t.Fatalf("unexpected track header: %+v", header)
	}
	if r.Interval() != 30*time.Second {
		t.Fatalf("unexpected interval: %s", r.Interval())
	}
	for i, want := range []flight.Snapshot{first, second} {
		got, err := r.Next()
		if err != nil {
			t.Fatalf("snapshot %d: %v", i, err)
		}
		wantJSON, err := json.Marshal(want)
		if err != nil {
			t.Fatal(err)
		}
		gotJSON, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		if string(gotJSON) != string(wantJSON) {
			t.Fatalf("snapshot %d changed during recording:\n got %s\nwant %s", i, gotJSON, wantJSON)
		}
	}
	if _, err := r.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF, got %v", err)
	}
	if !r.Complete() || len(r.Warnings()) != 0 {
		t.Fatalf("unexpected completion state: complete=%v warnings=%v", r.Complete(), r.Warnings())
	}
}

func TestTrackCreateRefusesOverwriteAndCloseIncomplete(t *testing.T) {
	path := filepath.Join(t.TempDir(), "flight.ndjson")
	w, err := CreateTrack(path, testTrackMeta())
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC()
	if err := w.Write(trackTestSnapshot(start, "abc001")); err != nil {
		t.Fatal(err)
	}
	if err := w.CloseIncomplete(); err != nil {
		t.Fatal(err)
	}
	if _, err := CreateTrack(path, testTrackMeta()); err == nil {
		t.Fatal("overwrote an existing track recording")
	}
	r, err := OpenTrack(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := r.Next(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF, got %v", err)
	}
	if r.Complete() || len(r.Warnings()) == 0 || !strings.Contains(strings.Join(r.Warnings(), " "), "incomplete") {
		t.Fatalf("incomplete footer not reported: complete=%v warnings=%v", r.Complete(), r.Warnings())
	}
}

func TestTrackOpenRejectsInvalidHeaders(t *testing.T) {
	validHeader := rawTrackHeader(t, TrackSchema)
	for name, content := range map[string]string{
		"empty":            "",
		"wrong kind":       `{"kind":"snapshot","schema":"aerolatch.track/v1"}`,
		"wrong schema":     `{"kind":"header","schema":"aerolatch.track/v2","provider":"ADSB.fi","query":"D85373","interval":"30s"}`,
		"missing query":    strings.Replace(validHeader, `,"query":"D85373"`, "", 1),
		"missing provider": strings.Replace(validHeader, `"provider":"ADSB.fi",`, "", 1),
		"bad interval":     strings.Replace(validHeader, `"interval":"30s"`, `"interval":"1s"`, 1),
		"long interval":    strings.Replace(validHeader, `"interval":"30s"`, `"interval":"25h"`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "bad.ndjson")
			writeRaw(t, path, content)
			_, err := OpenTrack(path)
			if err == nil {
				t.Fatalf("accepted invalid track header: %s", content)
			}
			if name == "wrong schema" && !strings.Contains(err.Error(), "unsupported recording schema") {
				t.Fatalf("schema error was not explicit: %v", err)
			}
		})
	}
	empty := filepath.Join(t.TempDir(), "empty.ndjson")
	writeRaw(t, empty)
	if _, err := OpenTrack(empty); !errors.Is(err, ErrEmpty) {
		t.Fatalf("expected ErrEmpty, got %v", err)
	}
	wrongVersion := filepath.Join(t.TempDir(), "v2.ndjson")
	writeRaw(t, wrongVersion, rawHeader(t))
	if _, err := OpenTrack(wrongVersion); err == nil || !strings.Contains(err.Error(), "expected \"aerolatch.track/v1\"") {
		t.Fatalf("accepted nearby schema as track: %v", err)
	}
	trackInNearby := filepath.Join(t.TempDir(), "track-in-nearby.ndjson")
	writeRaw(t, trackInNearby, rawTrackHeader(t, TrackSchema))
	if _, err := Open(trackInNearby); err == nil || !strings.Contains(err.Error(), "expected \"aerolatch.nearby/v1\"") {
		t.Fatalf("accepted track schema as nearby: %v", err)
	}
}

func TestDetectSchema(t *testing.T) {
	start := time.Now().UTC()
	nearby := testRecording(t, []flight.NearbySnapshot{testSnapshot(start, "abc001")})
	track := filepath.Join(t.TempDir(), "track.ndjson")
	w, err := CreateTrack(track, testTrackMeta())
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Write(trackTestSnapshot(start, "abc001")); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{nearby: Schema, track: TrackSchema} {
		got, err := DetectSchema(path)
		if err != nil || got != want {
			t.Fatalf("DetectSchema(%s) = %q, %v; want %q", path, got, err, want)
		}
	}
	empty := filepath.Join(t.TempDir(), "empty.ndjson")
	writeRaw(t, empty)
	if _, err := DetectSchema(empty); !errors.Is(err, ErrEmpty) {
		t.Fatalf("expected ErrEmpty, got %v", err)
	}
	malformed := filepath.Join(t.TempDir(), "malformed.ndjson")
	writeRaw(t, malformed, `{`)
	if _, err := DetectSchema(malformed); err == nil {
		t.Fatal("accepted malformed header")
	}
	unknown := filepath.Join(t.TempDir(), "unknown.ndjson")
	writeRaw(t, unknown, `{"kind":"header","schema":"aerolatch.track/v9"}`)
	if got, err := DetectSchema(unknown); err != nil || got != "aerolatch.track/v9" {
		t.Fatalf("unexpected unknown schema result: %q, %v", got, err)
	}
}

func TestTrackReaderValidatesSequenceTimeAndFooterConsistency(t *testing.T) {
	start := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	first := trackTestSnapshot(start, "abc001")
	next := trackTestSnapshot(start.Add(30*time.Second), "abc001")
	matchingFooter := rawFooter(t, 1, &start, true)
	badLast := start.Add(time.Second)
	for name, lines := range map[string][]string{
		"sequence gap":       {rawTrackHeader(t, TrackSchema), rawTrackSnapshot(t, 1, first), rawTrackSnapshot(t, 3, next)},
		"duplicate sequence": {rawTrackHeader(t, TrackSchema), rawTrackSnapshot(t, 1, first), rawTrackSnapshot(t, 1, next)},
		"time order":         {rawTrackHeader(t, TrackSchema), rawTrackSnapshot(t, 1, first), rawTrackSnapshot(t, 2, trackTestSnapshot(start.Add(-time.Second), "abc001"))},
		"footer count":       {rawTrackHeader(t, TrackSchema), rawTrackSnapshot(t, 1, first), rawFooter(t, 2, &start, true)},
		"footer timestamp":   {rawTrackHeader(t, TrackSchema), rawTrackSnapshot(t, 1, first), rawFooter(t, 1, &badLast, true)},
		"trailing data":      {rawTrackHeader(t, TrackSchema), rawTrackSnapshot(t, 1, first), matchingFooter, rawTrackSnapshot(t, 2, next)},
		"second header":      {rawTrackHeader(t, TrackSchema), rawTrackSnapshot(t, 1, first), rawTrackHeader(t, TrackSchema)},
		"unknown kind":       {rawTrackHeader(t, TrackSchema), rawTrackSnapshot(t, 1, first), `{"kind":"bogus"}`},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "bad.ndjson")
			writeRaw(t, path, lines...)
			r, err := OpenTrack(path)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			for {
				_, err := r.Next()
				if err == nil {
					continue
				}
				if errors.Is(err, io.EOF) {
					t.Fatal("accepted inconsistent track recording")
				}
				return
			}
		})
	}
	valid := filepath.Join(t.TempDir(), "valid.ndjson")
	writeRaw(t, valid, rawTrackHeader(t, TrackSchema), rawTrackSnapshot(t, 1, first), matchingFooter)
	r, err := OpenTrack(valid)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := r.Next(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF, got %v", err)
	}
	if !r.Complete() {
		t.Fatal("valid track footer was not accepted")
	}
}

func TestTrackReaderWarningsForIncompleteMissingAndTruncated(t *testing.T) {
	start := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	snapshot := rawTrackSnapshot(t, 1, trackTestSnapshot(start, "abc001"))
	for name, content := range map[string]string{
		"incomplete footer": rawTrackHeader(t, TrackSchema) + "\n" + snapshot + "\n" + rawFooter(t, 1, &start, false) + "\n",
		"missing footer":    rawTrackHeader(t, TrackSchema) + "\n" + snapshot + "\n",
		"truncated final":   rawTrackHeader(t, TrackSchema) + "\n" + snapshot + "\n" + `{"kind":"snapshot","seq":2,"snapshot":`,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "warn.ndjson")
			if err := os.WriteFile(path, []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
			r, err := OpenTrack(path)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			if _, err := r.Next(); err != nil {
				t.Fatal(err)
			}
			if _, err := r.Next(); !errors.Is(err, io.EOF) {
				t.Fatalf("expected EOF, got %v", err)
			}
			if r.Complete() || len(r.Warnings()) == 0 {
				t.Fatalf("warning missing: complete=%v warnings=%v", r.Complete(), r.Warnings())
			}
		})
	}
}

func TestNearbyReaderValidatesFooterConsistency(t *testing.T) {
	start := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	badLast := start.Add(time.Second)
	for name, lines := range map[string][]string{
		"count":         {rawHeader(t), rawSnapshot(t, 1, testSnapshot(start, "abc001")), rawFooter(t, 2, &start, true)},
		"timestamp":     {rawHeader(t), rawSnapshot(t, 1, testSnapshot(start, "abc001")), rawFooter(t, 1, &badLast, true)},
		"trailing data": {rawHeader(t), rawSnapshot(t, 1, testSnapshot(start, "abc001")), rawFooter(t, 1, &start, true), rawSnapshot(t, 2, testSnapshot(start.Add(time.Second), "abc002"))},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "bad.ndjson")
			writeRaw(t, path, lines...)
			r, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			if _, err := r.Next(); err != nil {
				t.Fatal(err)
			}
			if _, err := r.Next(); err == nil || errors.Is(err, io.EOF) {
				t.Fatalf("accepted inconsistent nearby footer: %v", err)
			}
		})
	}
}

func TestSnapshotLinesLargerThan64KiB(t *testing.T) {
	start := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	payload := strings.Repeat("x", 70<<10)

	t.Run("nearby", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "large.ndjson")
		w, err := Create(path, testMeta())
		if err != nil {
			t.Fatal(err)
		}
		snapshot := testSnapshot(start, "abc001")
		snapshot.Error = payload
		if err := w.Write(snapshot); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if len(raw) <= 64<<10 {
			t.Fatalf("fixture line was not larger than 64 KiB: %d bytes", len(raw))
		}
		r, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		got, err := r.Next()
		if err != nil {
			t.Fatal(err)
		}
		if got.Error != payload {
			t.Fatalf("large nearby snapshot changed: %d bytes", len(got.Error))
		}
	})

	t.Run("track", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "large.ndjson")
		w, err := CreateTrack(path, testTrackMeta())
		if err != nil {
			t.Fatal(err)
		}
		snapshot := trackTestSnapshot(start, "abc001")
		snapshot.Error = payload
		if err := w.Write(snapshot); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if len(raw) <= 64<<10 {
			t.Fatalf("fixture line was not larger than 64 KiB: %d bytes", len(raw))
		}
		r, err := OpenTrack(path)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		got, err := r.Next()
		if err != nil {
			t.Fatal(err)
		}
		if got.Error != payload {
			t.Fatalf("large track snapshot changed: %d bytes", len(got.Error))
		}
	})
}

func TestConcurrentWritesAreSerialized(t *testing.T) {
	start := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	const goroutines, perGoroutine = 8, 10
	const total = goroutines * perGoroutine

	t.Run("nearby", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "concurrent.ndjson")
		w, err := Create(path, testMeta())
		if err != nil {
			t.Fatal(err)
		}
		errs := make(chan error, total)
		var wg sync.WaitGroup
		for g := 0; g < goroutines; g++ {
			wg.Add(1)
			go func(g int) {
				defer wg.Done()
				for i := 0; i < perGoroutine; i++ {
					hex := fmt.Sprintf("%06x", g*perGoroutine+i)
					errs <- w.Write(testSnapshot(start, hex))
				}
			}(g)
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		r, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		count := 0
		for {
			_, err := r.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			count++
		}
		if count != total || !r.Complete() {
			t.Fatalf("concurrent nearby writes lost data: count=%d complete=%v warnings=%v", count, r.Complete(), r.Warnings())
		}
	})

	t.Run("track", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "concurrent.ndjson")
		w, err := CreateTrack(path, testTrackMeta())
		if err != nil {
			t.Fatal(err)
		}
		errs := make(chan error, total)
		var wg sync.WaitGroup
		for g := 0; g < goroutines; g++ {
			wg.Add(1)
			go func(g int) {
				defer wg.Done()
				for i := 0; i < perGoroutine; i++ {
					hex := fmt.Sprintf("%06x", g*perGoroutine+i)
					errs <- w.Write(trackTestSnapshot(start, hex))
				}
			}(g)
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		r, err := OpenTrack(path)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		count := 0
		for {
			_, err := r.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			count++
		}
		if count != total || !r.Complete() {
			t.Fatalf("concurrent track writes lost data: count=%d complete=%v warnings=%v", count, r.Complete(), r.Warnings())
		}
	})
}

type failingFile struct {
	mu         sync.Mutex
	data       bytes.Buffer
	writes     int
	failWrite  func(call int) error
	closeErr   error
	closeCalls int
}

func (f *failingFile) Write(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.writes++
	if f.failWrite != nil {
		if err := f.failWrite(f.writes); err != nil {
			return 0, err
		}
	}
	return f.data.Write(p)
}

func (f *failingFile) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closeCalls++
	return f.closeErr
}

func (f *failingFile) content() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.data.String()
}

func replaceStreamFile(t *testing.T, w *streamWriter, next io.WriteCloser) {
	t.Helper()
	if err := w.file.Close(); err != nil {
		t.Fatal(err)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.file = next
	w.buffer = bufio.NewWriter(next)
}

func TestTrackWriterHandlesWriteFlushAndCloseFailures(t *testing.T) {
	start := time.Now().UTC()
	writeErr := errors.New("write failed")
	closeErr := errors.New("close failed")

	for _, tc := range []struct {
		name  string
		large bool
	}{
		{"flush failure suppresses footer", false},
		{"write failure suppresses footer", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "failed.ndjson")
			w, err := CreateTrack(path, testTrackMeta())
			if err != nil {
				t.Fatal(err)
			}
			fake := &failingFile{failWrite: func(call int) error { return writeErr }}
			replaceStreamFile(t, w.streamWriter, fake)
			snapshot := trackTestSnapshot(start, "abc001")
			if tc.large {
				snapshot.Error = strings.Repeat("x", 70<<10)
			}
			if err := w.Write(snapshot); !errors.Is(err, writeErr) {
				t.Fatalf("expected write error, got %v", err)
			}
			if err := w.Close(); !errors.Is(err, writeErr) {
				t.Fatalf("close lost write error: %v", err)
			}
			if fake.closeCalls != 1 {
				t.Fatalf("close calls = %d", fake.closeCalls)
			}
			if strings.Contains(fake.content(), `"kind":"footer"`) {
				t.Fatalf("write failure wrote a footer: %s", fake.content())
			}
			if err := w.Write(trackTestSnapshot(start, "abc002")); err == nil {
				t.Fatal("write succeeded after close")
			}
		})
	}

	t.Run("footer flush failure", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "footer-failed.ndjson")
		w, err := CreateTrack(path, testTrackMeta())
		if err != nil {
			t.Fatal(err)
		}
		fake := &failingFile{failWrite: func(call int) error {
			if call == 2 {
				return writeErr
			}
			return nil
		}}
		replaceStreamFile(t, w.streamWriter, fake)
		if err := w.Write(trackTestSnapshot(start, "abc001")); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); !errors.Is(err, writeErr) {
			t.Fatalf("expected footer flush error, got %v", err)
		}
		if strings.Contains(fake.content(), `"kind":"footer"`) {
			t.Fatalf("failed footer flush left a footer: %s", fake.content())
		}
	})

	t.Run("close failure is surfaced", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "close-failed.ndjson")
		w, err := CreateTrack(path, testTrackMeta())
		if err != nil {
			t.Fatal(err)
		}
		fake := &failingFile{closeErr: closeErr}
		replaceStreamFile(t, w.streamWriter, fake)
		if err := w.Write(trackTestSnapshot(start, "abc001")); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); !errors.Is(err, closeErr) {
			t.Fatalf("close error lost: %v", err)
		}
		if !strings.Contains(fake.content(), `"kind":"footer"`) || !strings.Contains(fake.content(), `"complete":true`) {
			t.Fatalf("successful footer flush missing before close failure: %s", fake.content())
		}
		if err := w.Close(); !errors.Is(err, closeErr) {
			t.Fatalf("repeated close lost error: %v", err)
		}
		if fake.closeCalls != 1 {
			t.Fatalf("repeated close called file close %d times", fake.closeCalls)
		}
	})

	t.Run("aborted recording has no footer", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "aborted.ndjson")
		w, err := CreateTrack(path, testTrackMeta())
		if err != nil {
			t.Fatal(err)
		}
		fake := &failingFile{}
		replaceStreamFile(t, w.streamWriter, fake)
		if err := w.Write(trackTestSnapshot(start, "abc001")); err != nil {
			t.Fatal(err)
		}
		w.Abort()
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(fake.content(), `"kind":"footer"`) {
			t.Fatalf("aborted recording wrote a footer: %s", fake.content())
		}
	})
}

func testRecording(t *testing.T, snapshots []flight.NearbySnapshot) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "nearby.ndjson")
	w, err := Create(path, testMeta())
	if err != nil {
		t.Fatal(err)
	}
	for _, snapshot := range snapshots {
		if err := w.Write(snapshot); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}
