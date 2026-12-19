package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"aerolatch/internal/flight"
	"aerolatch/internal/recording"
)

type signalWriter struct {
	once  sync.Once
	wrote chan struct{}
}

func (w *signalWriter) Write(p []byte) (int, error) {
	w.once.Do(func() { close(w.wrote) })
	return len(p), nil
}

func intValue(value int) *int { return &value }

func floatValue(value float64) *float64 { return &value }

func testRecording(t *testing.T, snapshots []flight.NearbySnapshot) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "nearby.ndjson")
	w, err := recording.Create(path, recording.Metadata{
		Provider: "ADSB.fi",
		Location: flight.Location{Name: "Test point", Latitude: 0, Longitude: 0, Source: "coordinates"},
		RadiusNM: 25,
		Interval: 10 * time.Second,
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

func replayTestSnapshot(at time.Time, hex, callsign string, nic int) flight.NearbySnapshot {
	lat, lon := 0.0, 0.0
	position := at.Add(-time.Second)
	return flight.NearbySnapshot{
		CheckedAt: at,
		Location:  flight.Location{Name: "Test point", Latitude: 0, Longitude: 0, Source: "coordinates"},
		RadiusNM:  25,
		Source:    "ADSB.fi",
		Status:    "visible",
		Aircraft: []flight.NearbyAircraft{{
			Aircraft: flight.Aircraft{
				Hex: hex, Callsign: callsign, Latitude: &lat, Longitude: &lon, PositionUpdated: &position,
				AltitudeFeet: floatValue(8000), Navigation: &flight.NavigationIntegrity{NIC: intValue(nic), ReportType: "adsb_icao"},
			},
			DistanceNM: 0, BearingDegrees: 0, Direction: "N",
		}},
	}
}

func monitorReplaySnapshots(t0 time.Time) []flight.NearbySnapshot {
	hexes := []string{"abc001", "abc002", "abc003"}
	times := []time.Time{t0, t0.Add(10 * time.Second), t0.Add(35 * time.Second)}
	nic := []int{8, 5, 5}
	var snapshots []flight.NearbySnapshot
	for i, at := range times {
		snapshot := flight.NearbySnapshot{
			CheckedAt: at,
			Location:  flight.Location{Name: "Test point", Latitude: 0, Longitude: 0, Source: "coordinates"},
			RadiusNM:  25, Source: "ADSB.fi", Status: "visible",
		}
		for j, hex := range hexes {
			lat, lon := float64(j)*0.01, 0.0
			position := at.Add(-time.Second)
			snapshot.Aircraft = append(snapshot.Aircraft, flight.NearbyAircraft{
				Aircraft: flight.Aircraft{
					Hex: hex, Callsign: fmt.Sprintf("TEST%d", j+1), Latitude: &lat, Longitude: &lon, PositionUpdated: &position,
					Navigation: &flight.NavigationIntegrity{NIC: intValue(nic[i]), ReportType: "adsb_icao"},
				},
				DistanceNM: float64(j) * 0.6, BearingDegrees: 0, Direction: "N",
			})
		}
		snapshots = append(snapshots, snapshot)
	}
	return snapshots
}

func TestNearbyRecordWritesReplayableFile(t *testing.T) {
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "api.adsb.lol" || r.URL.Path != "/v2/point/0/0/25" {
			t.Errorf("unexpected request: %s", r.URL)
		}
		body := fmt.Sprintf(`{"ac":[{"hex":"abc001","flight":"TEST123","lat":0,"lon":0,"alt_baro":8000,"seen":0,"seen_pos":0,"nic":8,"type":"adsb_icao"}],"now":%d}`, time.Now().UnixMilli())
		return mockResponse(r, 200, body), nil
	})
	path := filepath.Join(t.TempDir(), "nearby.ndjson")
	var out, stderr bytes.Buffer
	err := Run(context.Background(), []string{"nearby", "--lat", "0", "--lon", "0", "--once", "--json", "--record", path}, &out, &stderr)
	if err != nil {
		t.Fatal(err)
	}
	var live flight.NearbySnapshot
	if err := json.Unmarshal(out.Bytes(), &live); err != nil {
		t.Fatal(err)
	}
	reader, err := recording.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	recorded, err := reader.Next()
	if err != nil {
		t.Fatal(err)
	}
	if !recorded.CheckedAt.Equal(live.CheckedAt) || len(recorded.Aircraft) != 1 || recorded.Aircraft[0].Hex != "abc001" {
		t.Fatalf("recorded snapshot differs: %+v vs %+v", recorded, live)
	}
	if recorded.Interference != nil {
		t.Fatal("recording stored an assessment")
	}
	if _, err := reader.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF, got %v", err)
	}
	if !reader.Complete() {
		t.Fatal("recording was not completed")
	}
}

func TestNearbyRecordFailsBeforeAircraftRequest(t *testing.T) {
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	requests := 0
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests++
		return nil, errors.New("network disabled")
	})
	path := filepath.Join(t.TempDir(), "missing", "nearby.ndjson")
	var out, stderr bytes.Buffer
	if err := Run(context.Background(), []string{"nearby", "--lat", "0", "--lon", "0", "--once", "--record", path}, &out, &stderr); err == nil {
		t.Fatal("accepted an unusable recording path")
	}
	if requests != 0 {
		t.Fatalf("made %d aircraft requests before reporting the bad path", requests)
	}
}

func TestNearbyRecordClosesCleanlyOnCancellation(t *testing.T) {
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Errorf("cancelled recording made a request: %s", r.URL)
		return nil, errors.New("network disabled")
	})
	path := filepath.Join(t.TempDir(), "cancelled.ndjson")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out, stderr bytes.Buffer
	err := Run(ctx, []string{"nearby", "--lat", "0", "--lon", "0", "--record", path}, &out, &stderr)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context cancellation, got %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"kind":"footer"`) || !strings.Contains(string(raw), `"complete":true`) {
		t.Fatalf("cancelled recording was not closed cleanly: %s", raw)
	}
}

func TestNearbyRecordClosesCleanlyAfterCtrlC(t *testing.T) {
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		body := fmt.Sprintf(`{"ac":[{"hex":"abc001","flight":"TEST123","lat":0,"lon":0,"alt_baro":8000,"seen":0,"seen_pos":0,"nic":8,"type":"adsb_icao"}],"now":%d}`, time.Now().UnixMilli())
		return mockResponse(r, http.StatusOK, body), nil
	})
	path := filepath.Join(t.TempDir(), "ctrl-c.ndjson")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := &signalWriter{wrote: make(chan struct{})}
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, []string{"nearby", "--lat", "0", "--lon", "0", "--record", path}, out, io.Discard)
	}()
	select {
	case <-out.wrote:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the first nearby poll")
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context cancellation, got %v", err)
	}

	reader, err := recording.Open(path)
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
	if count < 1 {
		t.Fatal("no snapshots were recorded before cancellation")
	}
	if !reader.Complete() {
		t.Fatalf("Ctrl+C recording was not closed cleanly: %v", reader.Warnings())
	}
}

func TestNearbyRecordMarksRunErrorIncomplete(t *testing.T) {
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return mockResponse(r, http.StatusBadRequest, `{"error":"bad request"}`), nil
	})
	path := filepath.Join(t.TempDir(), "failed.ndjson")
	var out, stderr bytes.Buffer
	if err := Run(context.Background(), []string{"nearby", "--lat", "0", "--lon", "0", "--once", "--record", path}, &out, &stderr); err == nil {
		t.Fatal("expected the fatal feed error")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"kind":"footer"`) || !strings.Contains(string(raw), `"complete":false`) {
		t.Fatalf("fatal run did not write an incomplete footer: %s", raw)
	}

	out.Reset()
	stderr.Reset()
	if err := Run(context.Background(), []string{"replay", path, "--summary"}, &out, &stderr); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Recording complete: no") {
		t.Fatalf("summary did not report an incomplete recording: %s", out.String())
	}
	if !strings.Contains(stderr.String(), "incomplete") {
		t.Fatalf("missing incomplete warning: %s", stderr.String())
	}
}

func TestReplayJSONRoundTrip(t *testing.T) {
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Errorf("replay made a network request: %s", r.URL)
		return nil, errors.New("network disabled")
	})
	t.Setenv("SWEDAVIA_API_KEY", "replay-must-not-use-this-key")
	start := time.Date(2026, 12, 5, 19, 20, 0, 0, time.UTC)
	path := testRecording(t, []flight.NearbySnapshot{
		replayTestSnapshot(start, "abc001", "TEST123", 8),
		replayTestSnapshot(start.Add(10*time.Second), "abc002", "TEST456", 8),
	})
	var out, stderr bytes.Buffer
	if err := Run(context.Background(), []string{"replay", path, "--json"}, &out, &stderr); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected two JSON snapshots, got %q", out.String())
	}
	for i, want := range []struct {
		at  time.Time
		hex string
	}{{start, "abc001"}, {start.Add(10 * time.Second), "abc002"}} {
		var snapshot flight.NearbySnapshot
		if err := json.Unmarshal([]byte(lines[i]), &snapshot); err != nil {
			t.Fatal(err)
		}
		if !snapshot.CheckedAt.Equal(want.at) || snapshot.Aircraft[0].Hex != want.hex {
			t.Fatalf("snapshot %d mismatch: %+v", i, snapshot)
		}
		if snapshot.Interference != nil {
			t.Fatal("assessment emitted without --gnss-monitor")
		}
	}
	if stderr.Len() != 0 {
		t.Fatalf("unexpected stderr: %s", stderr.String())
	}
}

func TestReplayPlainRendersSnapshots(t *testing.T) {
	start := time.Date(2026, 12, 5, 19, 20, 0, 0, time.UTC)
	path := testRecording(t, []flight.NearbySnapshot{replayTestSnapshot(start, "abc001", "TEST123", 8)})
	var out, stderr bytes.Buffer
	if err := Run(context.Background(), []string{"replay", path}, &out, &stderr); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Nearby Test point", "TEST123", "Status: visible", "0 excluded fixes"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("plain replay missing %q: %s", want, out.String())
		}
	}
}

func TestReplayGNSSMonitorAndSummary(t *testing.T) {
	start := time.Date(2026, 12, 5, 19, 20, 0, 0, time.UTC)
	path := testRecording(t, monitorReplaySnapshots(start))

	var out, stderr bytes.Buffer
	if err := Run(context.Background(), []string{"replay", path, "--json", "--gnss-monitor"}, &out, &stderr); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected three snapshots, got %q", out.String())
	}
	var last flight.NearbySnapshot
	if err := json.Unmarshal([]byte(lines[2]), &last); err != nil {
		t.Fatal(err)
	}
	if last.Interference == nil || last.Interference.State != flight.InterferencePossible || last.Interference.Cluster != 3 {
		t.Fatalf("monitor did not reproduce the possible state: %+v", last.Interference)
	}

	out.Reset()
	stderr.Reset()
	if err := Run(context.Background(), []string{"replay", path, "--summary"}, &out, &stderr); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Snapshots: 3",
		"Monitor states: insufficient_data=1 no_degradation=1 degradation_observed=0 possible_interference=1",
		"Monitor transitions: 2",
		"Peak comparable/degraded/cluster: 3/3/3",
		"Possible interference: first ",
		"Recording complete: yes",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("summary missing %q:\n%s", want, out.String())
		}
	}
}

func TestReplayWarnsOnTruncatedRecording(t *testing.T) {
	start := time.Date(2026, 12, 5, 19, 20, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "nearby.ndjson")
	w, err := recording.Create(path, recording.Metadata{
		Provider: "ADSB.fi",
		Location: flight.Location{Name: "Test point", Latitude: 0, Longitude: 0, Source: "coordinates"},
		RadiusNM: 25, Interval: 10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Write(replayTestSnapshot(start, "abc001", "TEST123", 8)); err != nil {
		t.Fatal(err)
	}
	w.Abort()
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString(`{"kind":"snapshot","seq":2,"snapshot":`); err != nil {
		t.Fatal(err)
	}
	file.Close()
	var out, stderr bytes.Buffer
	if err := Run(context.Background(), []string{"replay", path, "--json"}, &out, &stderr); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"hex":"abc001"`) {
		t.Fatalf("complete snapshot was lost: %s", out.String())
	}
	if !strings.Contains(stderr.String(), "truncated") {
		t.Fatalf("missing truncation warning: %s", stderr.String())
	}
}

func TestReplayRejectsInvalidOptions(t *testing.T) {
	for _, args := range [][]string{
		{},
		{"one.ndjson", "two.ndjson"},
		{"one.ndjson", "--json", "--plain"},
		{"one.ndjson", "--speed", "2"},
		{"one.ndjson", "--tui", "--speed", "0"},
		{"one.ndjson", "--tui"},
		{"one.ndjson", "--summary", "--json"},
	} {
		var out, stderr bytes.Buffer
		if err := Run(context.Background(), append([]string{"replay"}, args...), &out, &stderr); err == nil {
			t.Errorf("accepted invalid replay arguments %v", args)
		}
	}
}

func TestReplayHeaderOnlyFileIsAnError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "header.ndjson")
	w, err := recording.Create(path, recording.Metadata{
		Provider: "ADSB.fi",
		Location: flight.Location{Name: "Test point", Latitude: 0, Longitude: 0, Source: "coordinates"},
		RadiusNM: 25, Interval: 10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	if err := Run(context.Background(), []string{"replay", path, "--json"}, &out, &stderr); !errors.Is(err, recording.ErrNoSnapshots) {
		t.Fatalf("expected ErrNoSnapshots, got %v", err)
	}
}
