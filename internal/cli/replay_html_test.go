package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aerolatch/internal/flight"
	"aerolatch/internal/recording"
)

func htmlCLITestTrackSnapshot(checkedAt time.Time, latitude, longitude float64) flight.Snapshot {
	position := time.Now().UTC()
	return flight.Snapshot{
		CheckedAt: checkedAt, Query: "D85373", Callsign: "TEST123", Source: "ADSB.fi", Status: "visible",
		Aircraft: []flight.Aircraft{{
			Hex: "abc001", Callsign: "TEST123", Registration: "SE-TST",
			Latitude: &latitude, Longitude: &longitude,
			AltitudeFeet: floatValue(8000), GroundSpeed: floatValue(400), Track: floatValue(90),
			PositionUpdated: &position, LastContact: &position,
		}},
		Tracking: &flight.TrackingInfo{Lookup: flight.Target{Kind: flight.ByCallsign, Value: "TEST123"}, LockedHex: "abc001", FlightState: "tracking", Reason: "fixture"},
	}
}

func htmlCLITestRecording(t *testing.T, snapshots []flight.Snapshot) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "flight.ndjson")
	writer, err := recording.CreateTrack(path, recording.TrackMetadata{
		Provider: "ADSB.fi", Interval: 10 * time.Second, Query: "D85373", Callsign: "TEST123",
		Lookup: &flight.Target{Kind: flight.ByCallsign, Value: "TEST123"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, snapshot := range snapshots {
		if err := writer.Write(snapshot); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReplayTrackHTMLCLIWrapperFlagsAndUsage(t *testing.T) {
	start := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	path := htmlCLITestRecording(t, []flight.Snapshot{htmlCLITestTrackSnapshot(start, 59.33, 18.07)})
	nearby := testRecording(t, []flight.NearbySnapshot{replayTestSnapshot(start, "abc001", "TEST123", 8)})
	output := filepath.Join(t.TempDir(), "viewer.html")

	t.Run("help", func(t *testing.T) {
		var out, stderr bytes.Buffer
		if err := Run(context.Background(), []string{"--help"}, &out, &stderr); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "replay FILE [--plain|--json|--tui|--summary|--html OUTPUT] [--basemap openfreemap]") ||
			!strings.Contains(out.String(), "--html flight.html") || !strings.Contains(out.String(), "--basemap openfreemap") {
			t.Errorf("main help missing --html/--basemap usage: %s", out.String())
		}
		out.Reset()
		stderr.Reset()
		if err := Run(context.Background(), []string{"replay", "--help"}, &out, &stderr); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(stderr.String(), "Usage: aerolatch replay FILE [--plain|--json|--tui|--summary|--html OUTPUT] [--basemap openfreemap]") ||
			!strings.Contains(stderr.String(), "export a tracked-flight recording") ||
			!strings.Contains(stderr.String(), "optional basemap for tracked-flight HTML export") {
			t.Errorf("replay help missing --html/--basemap usage: %s", stderr.String())
		}
	})

	cases := []struct {
		name string
		args []string
		want string
	}{
		{"plain conflict", []string{"replay", path, "--html", output, "--plain"}, "choose only one"},
		{"json conflict", []string{"replay", path, "--html", output, "--json"}, "choose only one"},
		{"summary conflict", []string{"replay", path, "--html", output, "--summary"}, "choose only one"},
		{"tui conflict", []string{"replay", path, "--html", output, "--tui"}, "choose only one"},
		{"speed conflict", []string{"replay", path, "--html", output, "--speed", "10"}, "only valid with --tui"},
		{"gnss conflict", []string{"replay", path, "--html", output, "--gnss-monitor"}, "only valid for nearby"},
		{"empty path", []string{"replay", path, "--html", ""}, "--html requires a file path"},
		{"basemap without html", []string{"replay", path, "--basemap", "openfreemap"}, "--basemap requires --html"},
		{"unsupported basemap", []string{"replay", path, "--html", output, "--basemap", "other"}, `--basemap must be "openfreemap"`},
		{"empty basemap flag", []string{"replay", path, "--html", output, "--basemap", ""}, `--basemap must be "openfreemap"`},
		{"nearby html", []string{"replay", nearby, "--html", output}, "nearby recordings are not supported"},
		{"nearby html basemap", []string{"replay", nearby, "--html", output, "--basemap", "openfreemap"}, "tracked-flight recording"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out, stderr bytes.Buffer
			err := Run(context.Background(), tc.args, &out, &stderr)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("args %v error=%v, want substring %q", tc.args, err, tc.want)
			}
			if _, statErr := os.Stat(output); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("invalid export left output file: %v", statErr)
			}
		})
	}
}

func TestReplayTrackHTMLCLIWrapperWritesAndPreservesModes(t *testing.T) {
	start := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	path := htmlCLITestRecording(t, []flight.Snapshot{
		htmlCLITestTrackSnapshot(start, 59.33, 18.07),
		htmlCLITestTrackSnapshot(start.Add(10*time.Second), 59.34, 18.08),
	})
	output := filepath.Join(t.TempDir(), "viewer.html")
	var out, stderr bytes.Buffer
	if err := Run(context.Background(), []string{"replay", path, "--html", output}, &out, &stderr); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf("unexpected wrapper output: stdout=%q stderr=%q", out.String(), stderr.String())
	}
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	html := string(data)
	for _, want := range []string{"Animated playback", `id="playback-play"`, `id="playback-timeline"`, "track-playback-data", "track-map-data"} {
		if strings.Contains(want, "track-map-data") {
			if strings.Contains(html, want) {
				t.Errorf("offline wrapper unexpectedly included %q", want)
			}
			continue
		}
		if !strings.Contains(html, want) {
			t.Errorf("wrapper HTML missing %q", want)
		}
	}

	mapOutput := filepath.Join(t.TempDir(), "map.html")
	var mapOut, mapErr bytes.Buffer
	if err := Run(context.Background(), []string{"replay", path, "--html", mapOutput, "--basemap", "openfreemap"}, &mapOut, &mapErr); err != nil {
		t.Fatal(err)
	}
	if mapOut.Len() != 0 || mapErr.Len() != 0 {
		t.Fatalf("unexpected map wrapper output: stdout=%q stderr=%q", mapOut.String(), mapErr.String())
	}
	mapData, err := os.ReadFile(mapOutput)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(mapData), `id="load-basemap"`) || !strings.Contains(string(mapData), "track-map-data") {
		t.Error("basemap wrapper output missing opt-in map markup")
	}
	if _, err := os.Stat(output); err != nil {
		t.Fatal(err)
	}
	if err := Run(context.Background(), []string{"replay", path, "--html", output}, io.Discard, io.Discard); err == nil ||
		!strings.Contains(err.Error(), "refusing to overwrite") {
		t.Fatalf("wrapper overwrite error = %v", err)
	}

	for _, args := range [][]string{{"replay", path, "--plain"}, {"replay", path, "--json"}, {"replay", path, "--summary"}} {
		var modeOut, modeErr bytes.Buffer
		if err := Run(context.Background(), args, &modeOut, &modeErr); err != nil {
			t.Fatalf("existing replay mode %v failed: %v", args, err)
		}
		if modeOut.Len() == 0 || modeErr.Len() != 0 {
			t.Fatalf("existing replay mode %v output=%q stderr=%q", args, modeOut.String(), modeErr.String())
		}
	}
}

func TestReplayTrackHTMLCLIWarningsAndErrors(t *testing.T) {
	start := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	snapshot := htmlCLITestTrackSnapshot(start, 59.33, 18.07)

	t.Run("incomplete footer warning", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "incomplete.ndjson")
		writer, err := recording.CreateTrack(path, recording.TrackMetadata{Provider: "ADSB.fi", Interval: 10 * time.Second, Query: "D85373"})
		if err != nil {
			t.Fatal(err)
		}
		if err := writer.Write(snapshot); err != nil {
			t.Fatal(err)
		}
		if err := writer.CloseIncomplete(); err != nil {
			t.Fatal(err)
		}
		output := filepath.Join(t.TempDir(), "viewer.html")
		var out, stderr bytes.Buffer
		if err := Run(context.Background(), []string{"replay", path, "--html", output}, &out, &stderr); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(stderr.String(), "replay: warning: recording footer marks the recording incomplete") {
			t.Errorf("incomplete warning missing from stderr: %q", stderr.String())
		}
		data, err := os.ReadFile(output)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), "Recording incomplete") {
			t.Errorf("incomplete note missing from HTML")
		}
	})

	t.Run("missing footer warning", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "footerless.ndjson")
		writer, err := recording.CreateTrack(path, recording.TrackMetadata{Provider: "ADSB.fi", Interval: 10 * time.Second, Query: "D85373"})
		if err != nil {
			t.Fatal(err)
		}
		if err := writer.Write(snapshot); err != nil {
			t.Fatal(err)
		}
		writer.Abort()
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		output := filepath.Join(t.TempDir(), "viewer.html")
		var stderr bytes.Buffer
		if err := Run(context.Background(), []string{"replay", path, "--html", output}, io.Discard, &stderr); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(stderr.String(), "replay: warning: recording has no footer; it may be incomplete") {
			t.Errorf("missing-footer warning absent: %q", stderr.String())
		}
	})

	t.Run("malformed recording", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "malformed.ndjson")
		content := `{"kind":"header","schema":"aerolatch.track/v1","created_at":"2026-12-19T12:00:00Z","provider":"ADSB.fi","interval":"10s","query":"D85373"}` + "\n" +
			`{"kind":"snapshot","seq":1,"snapshot":` + "\n"
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		output := filepath.Join(t.TempDir(), "viewer.html")
		err := Run(context.Background(), []string{"replay", path, "--html", output}, io.Discard, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "line 2") {
			t.Fatalf("malformed recording error = %v", err)
		}
		if _, statErr := os.Stat(output); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("malformed export left output: %v", statErr)
		}
	})

	t.Run("unsupported schema", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "unsupported.ndjson")
		content := `{"kind":"header","schema":"aerolatch.track/v2","provider":"ADSB.fi","query":"D85373","interval":"10s"}` + "\n"
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		err := Run(context.Background(), []string{"replay", path, "--html", filepath.Join(t.TempDir(), "viewer.html")}, io.Discard, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "unsupported recording schema") {
			t.Fatalf("unsupported schema error = %v", err)
		}
	})

	t.Run("cancellation leaves no partial output", func(t *testing.T) {
		path := htmlCLITestRecording(t, []flight.Snapshot{snapshot})
		output := filepath.Join(t.TempDir(), "viewer.html")
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		err := Run(ctx, []string{"replay", path, "--html", output}, io.Discard, io.Discard)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation error = %v", err)
		}
		if _, statErr := os.Stat(output); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("cancelled export left output: %v", statErr)
		}
	})
}
