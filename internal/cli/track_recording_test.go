package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aerolatch/internal/flight"
	"aerolatch/internal/recording"
)

func liveTrackBody() string {
	return fmt.Sprintf(`{"now":%d,"ac":[{"hex":"abc001","flight":"TEST123","lat":0,"lon":0,"alt_baro":8000,"gs":400,"track":90,"seen":0,"seen_pos":0,"nic":8,"type":"adsb_icao"}]}`, time.Now().UnixMilli())
}

func writeTrackRecording(t *testing.T, snapshots []flight.Snapshot) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "flight.ndjson")
	w, err := recording.CreateTrack(path, recording.TrackMetadata{
		Provider: "ADSB.fi", Interval: 10 * time.Second, Query: "D85373", Callsign: "TEST123",
		Lookup: &flight.Target{Kind: flight.ByCallsign, Value: "TEST123"},
	})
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

func trackReplaySnapshot(at time.Time, callsign string) flight.Snapshot {
	lat, lon := 59.33, 18.07
	fix := at.Add(-time.Second)
	touchdown := at.Add(2 * time.Minute)
	return flight.Snapshot{
		CheckedAt: at, Query: "D85373", Callsign: callsign, Source: "ADSB.fi", Status: "visible",
		Route: &flight.Route{Callsign: callsign, Origin: flight.Airport{IATA: "ARN"}, Destination: flight.Airport{IATA: "LHR"}},
		Aircraft: []flight.Aircraft{{
			Hex: "abc001", Callsign: callsign, Registration: "SE-TST", Latitude: &lat, Longitude: &lon,
			AltitudeFeet: floatValue(8000), PositionUpdated: &fix, LastContact: &fix,
		}},
		LandingEstimate: &flight.LandingEstimate{Status: "recorded-estimate", Reason: "recorded reason", Phase: "approach", TouchdownAt: &touchdown},
		Arrival:         &flight.ArrivalAssessment{Status: "recorded-arrival", Reason: "recorded arrival reason"},
		Tracking:        &flight.TrackingInfo{Lookup: flight.Target{Kind: flight.ByCallsign, Value: callsign}, LockedHex: "abc001", FlightState: "tracking", Reason: "fixture"},
	}
}

func TestTrackRecordWritesReplayableSnapshots(t *testing.T) {
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	requests := 0
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests++
		if r.URL.Host != "api.adsb.lol" || r.URL.Path != "/v2/hex/abc001" {
			t.Errorf("unexpected request: %s", r.URL)
		}
		return mockResponse(r, http.StatusOK, liveTrackBody()), nil
	})
	path := filepath.Join(t.TempDir(), "flight.ndjson")
	var out, stderr bytes.Buffer
	if err := Run(context.Background(), []string{"track", "--hex", "abc001", "--once", "--json", "--record", path}, &out, &stderr); err != nil {
		t.Fatal(err)
	}
	if requests != 1 || stderr.Len() != 0 {
		t.Fatalf("requests=%d stderr=%q", requests, stderr.String())
	}
	var live flight.Snapshot
	if err := json.Unmarshal(out.Bytes(), &live); err != nil {
		t.Fatal(err)
	}
	reader, err := recording.OpenTrack(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	header := reader.Header()
	if header.Schema != recording.TrackSchema || header.Provider != "ADSB.lol" || header.Interval != "30s" || header.Query != "abc001" || header.Lookup == nil || header.Lookup.Kind != flight.ByHex || header.Lookup.Value != "abc001" {
		t.Fatalf("unexpected track header: %+v", header)
	}
	recorded, err := reader.Next()
	if err != nil {
		t.Fatal(err)
	}
	wantJSON, err := json.Marshal(live)
	if err != nil {
		t.Fatal(err)
	}
	gotJSON, err := json.Marshal(recorded)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotJSON) != string(wantJSON) {
		t.Fatalf("recorded snapshot differs from displayed snapshot:\n got %s\nwant %s", gotJSON, wantJSON)
	}
	if _, err := reader.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF, got %v", err)
	}
	if !reader.Complete() || len(reader.Warnings()) != 0 {
		t.Fatalf("recording not complete: complete=%v warnings=%v", reader.Complete(), reader.Warnings())
	}

	// Replay must not use the provider transport or read provider credentials.
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Errorf("replay made a network request: %s", r.URL)
		return nil, errors.New("network disabled")
	})
	t.Setenv("SWEDAVIA_API_KEY", "replay-must-not-use-this-key")
	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"replay", path, "--json"}, []string{`"hex":"abc001"`, `"query":"abc001"`}},
		{[]string{"replay", path}, []string{"Status: visible in live feed", "Following hex abc001"}},
		{[]string{"replay", path, "--summary"}, []string{"Query: abc001", "Snapshots: 1", "Recording complete: yes"}},
	} {
		var out, stderr bytes.Buffer
		if err := Run(context.Background(), tc.args, &out, &stderr); err != nil {
			t.Fatalf("replay %v: %v", tc.args, err)
		}
		for _, want := range tc.want {
			if !strings.Contains(out.String(), want) {
				t.Errorf("replay %v missing %q:\n%s", tc.args, want, out.String())
			}
		}
		if stderr.Len() != 0 {
			t.Errorf("replay %v wrote stderr: %s", tc.args, stderr.String())
		}
	}
}

func TestReplayTrackPreservesRecordedDerivedSnapshots(t *testing.T) {
	start := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	snapshots := []flight.Snapshot{
		trackReplaySnapshot(start, "RECORDED1"),
		trackReplaySnapshot(start.Add(10*time.Second), "RECORDED2"),
	}
	path := writeTrackRecording(t, snapshots)
	var out, stderr bytes.Buffer
	if err := Run(context.Background(), []string{"replay", path, "--json"}, &out, &stderr); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != len(snapshots) {
		t.Fatalf("expected %d snapshots, got %d", len(snapshots), len(lines))
	}
	for i, want := range snapshots {
		var got flight.Snapshot
		if err := json.Unmarshal([]byte(lines[i]), &got); err != nil {
			t.Fatal(err)
		}
		wantJSON, _ := json.Marshal(want)
		gotJSON, _ := json.Marshal(got)
		if string(gotJSON) != string(wantJSON) {
			t.Fatalf("replayed snapshot %d was altered:\n got %s\nwant %s", i, gotJSON, wantJSON)
		}
		if got.LandingEstimate == nil || got.LandingEstimate.Status != "recorded-estimate" || got.Arrival == nil || got.Arrival.Status != "recorded-arrival" {
			t.Fatalf("recorded derived fields were recomputed: %s", gotJSON)
		}
	}
	out.Reset()
	stderr.Reset()
	if err := Run(context.Background(), []string{"replay", path, "--plain"}, &out, &stderr); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "recorded reason") || strings.Contains(out.String(), "airborne observation") {
		t.Fatalf("plain replay changed the recorded estimate:\n%s", out.String())
	}
	out.Reset()
	stderr.Reset()
	if err := Run(context.Background(), []string{"replay", path, "--summary"}, &out, &stderr); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Snapshots: 2", "Landing estimates: recorded-estimate=2", "Arrival assessments: recorded-arrival=2", "Recording complete: yes"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("track summary missing %q:\n%s", want, out.String())
		}
	}
}

func TestTrackRecordClosesCleanlyOnCancellation(t *testing.T) {
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return mockResponse(r, http.StatusOK, liveTrackBody()), nil
	})
	path := filepath.Join(t.TempDir(), "cancelled-flight.ndjson")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := &signalWriter{wrote: make(chan struct{})}
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, []string{"track", "--hex", "abc001", "--record", path}, out, io.Discard)
	}()
	select {
	case <-out.wrote:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the first track poll")
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context cancellation, got %v", err)
	}
	reader, err := recording.OpenTrack(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	count := 0
	for {
		if _, err := reader.Next(); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		count++
	}
	if count < 1 || !reader.Complete() {
		t.Fatalf("cancelled track recording not closed cleanly: count=%d complete=%v warnings=%v", count, reader.Complete(), reader.Warnings())
	}
}

func TestTrackRecordMarksFatalErrorIncomplete(t *testing.T) {
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return mockResponse(r, http.StatusBadRequest, `{"error":"bad request"}`), nil
	})
	path := filepath.Join(t.TempDir(), "failed-flight.ndjson")
	var out, stderr bytes.Buffer
	if err := Run(context.Background(), []string{"track", "--hex", "abc001", "--once", "--record", path}, &out, &stderr); err == nil {
		t.Fatal("expected fatal provider error")
	}
	reader, err := recording.OpenTrack(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	snapshot, err := reader.Next()
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Status != "error" || snapshot.Error == "" {
		t.Fatalf("fatal error snapshot missing: %+v", snapshot)
	}
	if _, err := reader.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF, got %v", err)
	}
	if reader.Complete() || len(reader.Warnings()) == 0 || !strings.Contains(strings.Join(reader.Warnings(), " "), "incomplete") {
		t.Fatalf("fatal track recording not marked incomplete: complete=%v warnings=%v", reader.Complete(), reader.Warnings())
	}

	out.Reset()
	stderr.Reset()
	if err := Run(context.Background(), []string{"replay", path, "--summary"}, &out, &stderr); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Recording complete: no") {
		t.Fatalf("summary did not report incomplete track recording: %s", out.String())
	}
	if !strings.Contains(stderr.String(), "incomplete") {
		t.Fatalf("missing incomplete warning: %s", stderr.String())
	}
}

func TestTrackRecordFailsBeforeAircraftRequestForBadPath(t *testing.T) {
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	requests := 0
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests++
		return nil, errors.New("network disabled")
	})
	path := filepath.Join(t.TempDir(), "missing", "flight.ndjson")
	if err := Run(context.Background(), []string{"track", "--hex", "abc001", "--once", "--record", path}, io.Discard, io.Discard); err == nil {
		t.Fatal("accepted unusable track recording path")
	}
	if requests != 0 {
		t.Fatalf("made %d aircraft requests before reporting a bad path", requests)
	}
}

func TestReplayRejectsUnsupportedSchemasAndTrackGNSS(t *testing.T) {
	for _, schema := range []string{"aerolatch.nearby/v2", "aerolatch.track/v2", "other/v1"} {
		path := filepath.Join(t.TempDir(), "unsupported.ndjson")
		line := fmt.Sprintf(`{"kind":"header","schema":%q,"provider":"ADSB.fi","query":"D85373","interval":"30s"}`+"\n", schema)
		if err := os.WriteFile(path, []byte(line), 0600); err != nil {
			t.Fatal(err)
		}
		err := Run(context.Background(), []string{"replay", path, "--json"}, io.Discard, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "unsupported recording schema") || !strings.Contains(err.Error(), schema) {
			t.Fatalf("schema %q not rejected explicitly: %v", schema, err)
		}
	}
	start := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	path := writeTrackRecording(t, []flight.Snapshot{trackReplaySnapshot(start, "RECORDED1")})
	err := Run(context.Background(), []string{"replay", path, "--gnss-monitor", "--json"}, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "only valid for nearby") {
		t.Fatalf("track replay accepted --gnss-monitor: %v", err)
	}
}

func TestReplayRejectsInvalidSpeeds(t *testing.T) {
	for _, speed := range []string{"NaN", "Inf", "+Inf", "-Inf", "0", "-1"} {
		err := Run(context.Background(), []string{"replay", "missing.ndjson", "--tui", "--speed=" + speed}, io.Discard, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "speed") {
			t.Errorf("speed %q was not rejected: %v", speed, err)
		}
	}
	if validSpeed(math.NaN()) || validSpeed(math.Inf(1)) || validSpeed(math.Inf(-1)) || validSpeed(0) || validSpeed(-1) || !validSpeed(2) {
		t.Fatal("speed validation did not distinguish finite positive values")
	}
}
