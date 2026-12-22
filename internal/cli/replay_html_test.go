package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"aerolatch/internal/flight"
	"aerolatch/internal/recording"
)

func writeHTMLTrackRecording(t *testing.T, meta recording.TrackMetadata, snapshots []flight.Snapshot) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "flight.ndjson")
	writer, err := recording.CreateTrack(path, meta)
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

func trackHTMLTestMeta() recording.TrackMetadata {
	return recording.TrackMetadata{Provider: "ADSB.fi", Interval: 10 * time.Second, Query: "D85373", Callsign: "TEST123", Lookup: &flight.Target{Kind: flight.ByCallsign, Value: "TEST123"}}
}

func trackHTMLTestSnapshot(checkedAt time.Time, hex string, latitude, longitude float64, fix time.Time, altitude, speed *float64) flight.Snapshot {
	lat := latitude
	lon := longitude
	positionUpdated := fix
	return flight.Snapshot{
		CheckedAt: checkedAt, Query: "D85373", Callsign: "TEST123", Source: "ADSB.fi", Status: "visible",
		Aircraft: []flight.Aircraft{{
			Hex: hex, Callsign: "TEST123", Registration: "SE-TST", Latitude: &lat, Longitude: &lon,
			AltitudeFeet: altitude, GroundSpeed: speed, PositionUpdated: &positionUpdated, LastContact: &positionUpdated,
		}},
		Tracking: &flight.TrackingInfo{Lookup: flight.Target{Kind: flight.ByCallsign, Value: "TEST123"}, LockedHex: hex, FlightState: "tracking", Reason: "fixture"},
	}
}

func runReplayHTML(t *testing.T, ctx context.Context, input, output string) (string, string, error) {
	t.Helper()
	var out, stderr bytes.Buffer
	err := Run(ctx, []string{"replay", input, "--html", output}, &out, &stderr)
	return out.String(), stderr.String(), err
}

func TestReplayTrackHTMLSuccessAndOfflineAssets(t *testing.T) {
	start := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	lat1, lon1 := 59.33, 18.07
	lat2, lon2 := 59.35, 18.10
	lat3, lon3 := 59.38, 18.14
	snapshots := []flight.Snapshot{
		trackHTMLTestSnapshot(start, "abc001", lat1, lon1, start, floatValue(8000), floatValue(400)),
		trackHTMLTestSnapshot(start.Add(10*time.Second), "abc001", lat2, lon2, start.Add(10*time.Second), floatValue(8200), floatValue(410)),
		trackHTMLTestSnapshot(start.Add(20*time.Second), "abc001", lat3, lon3, start.Add(20*time.Second), floatValue(8400), floatValue(420)),
	}
	path := writeHTMLTrackRecording(t, trackHTMLTestMeta(), snapshots)
	output := filepath.Join(t.TempDir(), "viewer.html")
	out, stderr, err := runReplayHTML(t, context.Background(), path, output)
	if err != nil {
		t.Fatal(err)
	}
	if out != "" || stderr != "" {
		t.Fatalf("unexpected replay output: stdout=%q stderr=%q", out, stderr)
	}
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	html := string(data)
	for _, want := range []string{
		"<!DOCTYPE html>", `<svg viewBox="0 0 960 640"`, "Offline track viewer",
		"Query: <strong>D85373</strong>", "Callsign: <strong>TEST123</strong>",
		"Fixes: 3 (repeated fixes collapsed)",
		"2026-12-19T12:00:00Z", "59.33000, 18.07000", "59.38000, 18.14000",
		"8000 ft", "400 kt", "8400 ft", "420 kt",
		"Start", "End", "ADSB.fi", "https://adsb.fi",
		"Sharing this HTML file shares recorded flight identity and query, positions, timestamps, altitude, speed, and other location data.",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("HTML missing %q", want)
		}
	}
	if strings.Count(html, `<circle class="point`) != 3 || strings.Count(html, `<polyline class="track-line"`) != 1 {
		t.Errorf("unexpected point/segment markup: points=%d lines=%d", strings.Count(html, `<circle class="point`), strings.Count(html, `<polyline class="track-line"`))
	}
	if strings.Count(html, "<title>Fix ") != 3 {
		t.Errorf("expected inspectable SVG titles for all fixes: %d", strings.Count(html, "<title>Fix "))
	}
	for _, forbidden := range []string{"<script", "<link", "<img", "src=", "href=", "@import", "url(", "http://", "https://www.adsb.lol", "https://openstreetmap"} {
		if strings.Contains(html, forbidden) {
			t.Errorf("self-contained HTML contains forbidden external/resource text %q", forbidden)
		}
	}
	remainingURLs := strings.ReplaceAll(html, "https://adsb.fi", "")
	if strings.Contains(remainingURLs, "https://") || strings.Contains(remainingURLs, "http://") {
		t.Errorf("HTML contains unexpected external URL")
	}

	// Existing replay modes must continue to work on the same recording.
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

func TestReplayTrackHTMLProviderAttribution(t *testing.T) {
	start := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		provider string
		want     []string
	}{
		{"ADSB.lol", []string{"ADSB.lol", "Open Database License (ODbL)", "https://www.adsb.lol", "https://opendatacommons.org/licenses/odbl/1-0/"}},
		{"ADSB.fi", []string{"ADSB.fi", "https://adsb.fi"}},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			meta := trackHTMLTestMeta()
			meta.Provider = tc.provider
			path := writeHTMLTrackRecording(t, meta, []flight.Snapshot{trackHTMLTestSnapshot(start, "abc001", 59.33, 18.07, start, nil, nil)})
			output := filepath.Join(t.TempDir(), "viewer.html")
			if _, _, err := runReplayHTML(t, context.Background(), path, output); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(output)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range tc.want {
				if !strings.Contains(string(data), want) {
					t.Errorf("provider attribution missing %q", want)
				}
			}
		})
	}
}

func TestReplayTrackHTMLDuplicateFixes(t *testing.T) {
	start := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	snapshots := []flight.Snapshot{
		trackHTMLTestSnapshot(start, "abc001", 59.33, 18.07, start, floatValue(8000), floatValue(400)),
		trackHTMLTestSnapshot(start.Add(10*time.Second), "abc001", 59.33, 18.07, start, floatValue(8100), floatValue(410)),
		trackHTMLTestSnapshot(start.Add(20*time.Second), "abc001", 59.34, 18.08, start.Add(10*time.Second), floatValue(8200), floatValue(420)),
	}
	path := writeHTMLTrackRecording(t, trackHTMLTestMeta(), snapshots)
	output := filepath.Join(t.TempDir(), "viewer.html")
	if _, _, err := runReplayHTML(t, context.Background(), path, output); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	html := string(data)
	if !strings.Contains(html, "Fixes: 2 (repeated fixes collapsed)") {
		t.Errorf("duplicate fix was not collapsed")
	}
	if strings.Count(html, `<circle class="point`) != 2 || strings.Count(html, `<polyline class="track-line"`) != 1 {
		t.Errorf("duplicate fix produced extra points or segment breaks")
	}
	if !strings.Contains(html, "8000 ft") || strings.Contains(html, "8100 ft") {
		t.Errorf("duplicate fix did not retain the first occurrence")
	}
}

func TestReplayTrackHTMLGapsAndFixTimeJumps(t *testing.T) {
	start := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	points := []flight.Snapshot{
		trackHTMLTestSnapshot(start, "abc001", 59.33, 18.07, start, nil, nil),
		trackHTMLTestSnapshot(start.Add(10*time.Second), "abc001", 59.34, 18.08, start.Add(10*time.Second), nil, nil),
		trackHTMLTestSnapshot(start.Add(30*time.Second), "abc001", 59.35, 18.09, start.Add(30*time.Second), nil, nil),
	}
	gap := trackHTMLTestSnapshot(start.Add(40*time.Second), "retained1", 59.36, 18.10, start.Add(40*time.Second), nil, nil)
	gap.Aircraft = nil
	gap.LastObserved = trackHTMLTestSnapshot(start.Add(39*time.Second), "retained1", 59.36, 18.10, start.Add(39*time.Second), nil, nil).Aircraft
	points = append(points,
		gap,
		trackHTMLTestSnapshot(start.Add(40*time.Second), "abc001", 59.36, 18.10, start.Add(40*time.Second), nil, nil),
		trackHTMLTestSnapshot(start.Add(50*time.Second), "abc001", 59.37, 18.11, start.Add(50*time.Second), nil, nil),
		trackHTMLTestSnapshot(start.Add(71*time.Second), "abc001", 59.38, 18.12, start.Add(71*time.Second), nil, nil),
		trackHTMLTestSnapshot(start.Add(81*time.Second), "abc001", 59.39, 18.13, start.Add(81*time.Second), nil, nil),
	)
	path := writeHTMLTrackRecording(t, trackHTMLTestMeta(), points)
	output := filepath.Join(t.TempDir(), "viewer.html")
	if _, _, err := runReplayHTML(t, context.Background(), path, output); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	html := string(data)
	if !strings.Contains(html, "Fixes: 7 (repeated fixes collapsed)") {
		t.Errorf("missing-observation or duplicate handling produced wrong fix count")
	}
	if strings.Contains(html, "retained1") {
		t.Errorf("retained last_observed row was plotted")
	}
	if lines := strings.Count(html, `<polyline class="track-line"`); lines != 3 {
		t.Errorf("expected 3 line segments for 2x-interval boundary, missing observation, and >2x jump; got %d\n%s", lines, polylineMarkup(html))
	}
}

func polylineMarkup(html string) string {
	re := regexp.MustCompile(`<polyline class="track-line" points="([^"]*)"`)
	matches := re.FindAllStringSubmatch(html, -1)
	var lines []string
	for _, match := range matches {
		lines = append(lines, match[0])
	}
	return strings.Join(lines, "\n")
}

func TestReplayTrackHTMLOnePoint(t *testing.T) {
	start := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	path := writeHTMLTrackRecording(t, trackHTMLTestMeta(), []flight.Snapshot{
		trackHTMLTestSnapshot(start, "abc001", 59.33, 18.07, start, floatValue(8000), nil),
	})
	output := filepath.Join(t.TempDir(), "viewer.html")
	if _, _, err := runReplayHTML(t, context.Background(), path, output); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	html := string(data)
	if !strings.Contains(html, "Fixes: 1 (repeated fixes collapsed)") || !strings.Contains(html, `class="point start end"`) {
		t.Errorf("one-point track missing single start/end marker")
	}
	if strings.Contains(html, `<polyline class="track-line"`) {
		t.Errorf("one-point track drew a line")
	}
	if !strings.Contains(html, "Start / End") || !strings.Contains(html, "unavailable") {
		t.Errorf("one-point track missing start/end or unavailable inspectability")
	}
}

func TestReplayTrackHTMLAntimeridian(t *testing.T) {
	start := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	path := writeHTMLTrackRecording(t, trackHTMLTestMeta(), []flight.Snapshot{
		trackHTMLTestSnapshot(start, "abc001", 10, 179.8, start, nil, nil),
		trackHTMLTestSnapshot(start.Add(10*time.Second), "abc001", 10, -179.8, start.Add(10*time.Second), nil, nil),
		trackHTMLTestSnapshot(start.Add(20*time.Second), "abc001", 10, -179.0, start.Add(20*time.Second), nil, nil),
	})
	output := filepath.Join(t.TempDir(), "viewer.html")
	if _, _, err := runReplayHTML(t, context.Background(), path, output); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	html := string(data)
	re := regexp.MustCompile(`<polyline class="track-line" points="([^"]*)"`)
	match := re.FindStringSubmatch(html)
	if len(match) != 2 {
		t.Fatalf("missing antimeridian track line:\n%s", html)
	}
	fields := strings.Fields(match[1])
	if len(fields) != 3 {
		t.Fatalf("expected 3 plotted points, got %v", fields)
	}
	xValues := make([]float64, 3)
	for i, field := range fields {
		parts := strings.Split(field, ",")
		if len(parts) != 2 {
			t.Fatalf("invalid point %q", field)
		}
		xValues[i], err = strconv.ParseFloat(parts[0], 64)
		if err != nil {
			t.Fatal(err)
		}
	}
	if !(xValues[0] < xValues[1] && xValues[1] < xValues[2]) {
		t.Errorf("antimeridian track coordinates were not unwrapped continuously: %v", xValues)
	}
	if strings.Contains(match[1], "NaN") || strings.Contains(match[1], "Inf") {
		t.Errorf("invalid projected antimeridian coordinates: %s", match[1])
	}
}

func TestReplayTrackHTMLPoleGridBounds(t *testing.T) {
	start := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	labelPattern := regexp.MustCompile(`<text class="grid-label"[^>]*>([^<]+)</text>`)
	latitudePattern := regexp.MustCompile(`^([0-9]+(?:\.[0-9]+)?)°([NS])$`)
	for _, tc := range []struct {
		name       string
		latitude   float64
		wantLabels []string
	}{
		{"north pole", 90, []string{"90.000°N"}},
		{"south pole", -90, []string{"90.000°S"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := writeHTMLTrackRecording(t, trackHTMLTestMeta(), []flight.Snapshot{
				trackHTMLTestSnapshot(start, "abc001", tc.latitude, 18.07, start, nil, nil),
			})
			output := filepath.Join(t.TempDir(), "viewer.html")
			if _, _, err := runReplayHTML(t, context.Background(), input, output); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(output)
			if err != nil {
				t.Fatal(err)
			}
			html := string(data)
			latitudeTicks := 0
			for _, match := range labelPattern.FindAllStringSubmatch(html, -1) {
				parts := latitudePattern.FindStringSubmatch(match[1])
				if parts == nil {
					continue
				}
				latitudeTicks++
				value, err := strconv.ParseFloat(parts[1], 64)
				if err != nil {
					t.Fatal(err)
				}
				if value > 90 {
					t.Errorf("latitude grid tick outside [-90, 90]: %q", match[1])
				}
			}
			if latitudeTicks == 0 {
				t.Fatal("no latitude grid labels rendered")
			}
			for _, want := range tc.wantLabels {
				if !strings.Contains(html, ">"+want+"</text>") {
					t.Errorf("pole boundary label %q missing", want)
				}
			}
		})
	}
}

func TestReplayTrackHTMLLegendDarkModeStyle(t *testing.T) {
	start := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	input := writeHTMLTrackRecording(t, trackHTMLTestMeta(), []flight.Snapshot{
		trackHTMLTestSnapshot(start, "abc001", 59.33, 18.07, start, nil, nil),
	})
	output := filepath.Join(t.TempDir(), "viewer.html")
	if _, _, err := runReplayHTML(t, context.Background(), input, output); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	html := string(data)
	darkIndex := strings.Index(html, "@media (prefers-color-scheme: dark)")
	if darkIndex < 0 {
		t.Fatal("dark-mode stylesheet block missing")
	}
	if !strings.Contains(html[:darkIndex], ".legend { font-size: 12px; font-family: system-ui, sans-serif; fill: #17212b; }") {
		t.Errorf("light-mode legend fill changed")
	}
	if !strings.Contains(html[darkIndex:], ".legend text { fill: #e6edf3; }") {
		t.Errorf("dark-mode legend text fill missing")
	}
}

func TestReplayTrackHTMLIncompleteMalformedAndUnsupported(t *testing.T) {
	start := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	snapshot := trackHTMLTestSnapshot(start, "abc001", 59.33, 18.07, start, nil, nil)

	t.Run("incomplete footer warning", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "incomplete.ndjson")
		writer, err := recording.CreateTrack(path, trackHTMLTestMeta())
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
		_, stderr, err := runReplayHTML(t, context.Background(), path, output)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(stderr, "replay: warning: recording footer marks the recording incomplete") {
			t.Errorf("incomplete warning missing from stderr: %q", stderr)
		}
		data, err := os.ReadFile(output)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), "Recording incomplete") {
			t.Errorf("incomplete recording note missing from HTML")
		}
	})

	t.Run("missing footer warning", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "footerless.ndjson")
		writer, err := recording.CreateTrack(path, trackHTMLTestMeta())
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
		_, stderr, err := runReplayHTML(t, context.Background(), path, output)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(stderr, "replay: warning: recording has no footer; it may be incomplete") {
			t.Errorf("missing-footer warning absent from stderr: %q", stderr)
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
		_, _, err := runReplayHTML(t, context.Background(), path, output)
		if err == nil || !strings.Contains(err.Error(), "line 2") {
			t.Fatalf("malformed recording was not rejected clearly: %v", err)
		}
		if _, statErr := os.Stat(output); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("malformed export left output file: %v", statErr)
		}
	})

	t.Run("nearby recording", func(t *testing.T) {
		path := testRecording(t, []flight.NearbySnapshot{replayTestSnapshot(start, "abc001", "TEST123", 8)})
		output := filepath.Join(t.TempDir(), "viewer.html")
		_, _, err := runReplayHTML(t, context.Background(), path, output)
		if err == nil || !strings.Contains(err.Error(), "tracked-flight recording") || !strings.Contains(err.Error(), "nearby recordings are not supported") {
			t.Fatalf("nearby recording not rejected clearly: %v", err)
		}
	})

	t.Run("unsupported schema", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "unsupported.ndjson")
		content := `{"kind":"header","schema":"aerolatch.track/v2","provider":"ADSB.fi","query":"D85373","interval":"10s"}` + "\n"
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		output := filepath.Join(t.TempDir(), "viewer.html")
		_, _, err := runReplayHTML(t, context.Background(), path, output)
		if err == nil || !strings.Contains(err.Error(), "unsupported recording schema") {
			t.Fatalf("unsupported schema not rejected clearly: %v", err)
		}
	})
}

func TestReplayTrackHTMLEscaping(t *testing.T) {
	start := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	meta := trackHTMLTestMeta()
	meta.Provider = `ADSB.fi<img src=x onerror=provider_marker>`
	meta.Query = `D85373<script>query_marker</script>`
	meta.Callsign = `TEST<&>"'callsign_marker`
	snapshot := trackHTMLTestSnapshot(start, `abc<svg onload=hex_marker>`, 59.33, 18.07, start, floatValue(8000), floatValue(400))
	snapshot.Aircraft[0].Callsign = `CALL<&>"'callsign_marker`
	snapshot.Aircraft[0].Registration = `SE-<b>registration_marker</b>`
	path := writeHTMLTrackRecording(t, meta, []flight.Snapshot{snapshot})
	output := filepath.Join(t.TempDir(), "viewer.html")
	if _, _, err := runReplayHTML(t, context.Background(), path, output); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	html := string(data)
	for _, raw := range []string{
		"<script>query_marker", "<script", "<img src=x",
		"<svg onload=hex_marker", "<b>registration_marker",
	} {
		if strings.Contains(html, raw) {
			t.Errorf("recording-derived text was not escaped: found raw %q", raw)
		}
	}
	for _, escaped := range []string{
		"&lt;script&gt;query_marker&lt;/script&gt;", "&lt;img src=x onerror=provider_marker&gt;",
		"&lt;svg onload=hex_marker&gt;", "&lt;b&gt;registration_marker&lt;/b&gt;",
		"callsign_marker",
	} {
		if !strings.Contains(html, escaped) {
			t.Errorf("escaped recording text missing %q", escaped)
		}
	}
}

func TestReplayTrackHTMLOutputErrorsAndCancellation(t *testing.T) {
	start := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	path := writeHTMLTrackRecording(t, trackHTMLTestMeta(), []flight.Snapshot{
		trackHTMLTestSnapshot(start, "abc001", 59.33, 18.07, start, nil, nil),
	})

	t.Run("refuses overwrite", func(t *testing.T) {
		output := filepath.Join(t.TempDir(), "existing.html")
		if err := os.WriteFile(output, []byte("keep this"), 0600); err != nil {
			t.Fatal(err)
		}
		_, _, err := runReplayHTML(t, context.Background(), path, output)
		if err == nil || !strings.Contains(err.Error(), "already exists") || !strings.Contains(err.Error(), "refusing to overwrite") {
			t.Fatalf("existing output not refused clearly: %v", err)
		}
		data, readErr := os.ReadFile(output)
		if readErr != nil || string(data) != "keep this" {
			t.Fatalf("existing output was modified: data=%q err=%v", data, readErr)
		}
	})

	t.Run("missing parent directory", func(t *testing.T) {
		output := filepath.Join(t.TempDir(), "missing", "viewer.html")
		_, _, err := runReplayHTML(t, context.Background(), path, output)
		if err == nil {
			t.Fatal("write to missing directory succeeded")
		}
		if _, statErr := os.Stat(output); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("failed export left an output file: %v", statErr)
		}
	})

	t.Run("empty output path", func(t *testing.T) {
		_, _, err := runReplayHTML(t, context.Background(), path, "")
		if err == nil || !strings.Contains(err.Error(), "--html requires a file path") {
			t.Fatalf("empty output path not rejected: %v", err)
		}
	})

	t.Run("cancellation leaves no partial output", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		output := filepath.Join(t.TempDir(), "viewer.html")
		_, _, err := runReplayHTML(t, ctx, path, output)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation not propagated: %v", err)
		}
		if _, statErr := os.Stat(output); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("cancelled export left output file: %v", statErr)
		}
	})

	t.Run("no plottable fix", func(t *testing.T) {
		for name, mutate := range map[string]func(*flight.Snapshot){
			"no aircraft": func(s *flight.Snapshot) { s.Aircraft = nil },
			"last observed only": func(s *flight.Snapshot) {
				s.LastObserved = s.Aircraft
				s.Aircraft = nil
			},
			"invalid coordinates": func(s *flight.Snapshot) {
				invalid := 200.0
				s.Aircraft[0].Longitude = &invalid
			},
			"missing position time": func(s *flight.Snapshot) { s.Aircraft[0].PositionUpdated = nil },
			"zero position time":    func(s *flight.Snapshot) { zero := time.Time{}; s.Aircraft[0].PositionUpdated = &zero },
		} {
			t.Run(name, func(t *testing.T) {
				snapshot := trackHTMLTestSnapshot(start, "abc001", 59.33, 18.07, start, nil, nil)
				mutate(&snapshot)
				input := writeHTMLTrackRecording(t, trackHTMLTestMeta(), []flight.Snapshot{snapshot})
				output := filepath.Join(t.TempDir(), "viewer.html")
				_, _, err := runReplayHTML(t, context.Background(), input, output)
				if err == nil || !strings.Contains(err.Error(), "no plottable fixes found") {
					t.Fatalf("missing plottable fix not reported clearly: %v", err)
				}
				if _, statErr := os.Stat(output); !errors.Is(statErr, os.ErrNotExist) {
					t.Fatalf("no-fix export left output file: %v", statErr)
				}
			})
		}
	})
}

func TestReplayTrackHTMLOutputModeAndCancellationCleanup(t *testing.T) {
	start := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	t.Run("owner-only mode", func(t *testing.T) {
		input := writeHTMLTrackRecording(t, trackHTMLTestMeta(), []flight.Snapshot{
			trackHTMLTestSnapshot(start, "abc001", 59.33, 18.07, start, nil, nil),
		})
		output := filepath.Join(t.TempDir(), "viewer.html")
		if _, _, err := runReplayHTML(t, context.Background(), input, output); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(output)
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
			t.Errorf("HTML output mode = %o, want 600", info.Mode().Perm())
		}
	})

	data := []byte("<!DOCTYPE html><html>partial export</html>")
	openTestFile := func(path string) (*os.File, error) {
		return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	}

	t.Run("cancel after output creation", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		output := filepath.Join(t.TempDir(), "viewer.html")
		opened := false
		err := writeHTMLNoOverwriteWith(ctx, output, data, func(path string) (io.WriteCloser, error) {
			file, err := openTestFile(path)
			if err != nil {
				return nil, err
			}
			opened = true
			cancel()
			return file, nil
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation after creation error = %v, want context.Canceled", err)
		}
		if !opened {
			t.Fatal("output file was not created before cancellation")
		}
		if _, statErr := os.Stat(output); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("cancelled output was not removed: %v", statErr)
		}
	})

	t.Run("cancel while writing", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		output := filepath.Join(t.TempDir(), "viewer.html")
		wrapper := &htmlTestWriteCloser{cancel: cancel}
		err := writeHTMLNoOverwriteWith(ctx, output, data, func(path string) (io.WriteCloser, error) {
			file, err := openTestFile(path)
			if err != nil {
				return nil, err
			}
			wrapper.file = file
			return wrapper, nil
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation while writing error = %v, want context.Canceled", err)
		}
		if !wrapper.wrote {
			t.Fatal("output file was not written before cancellation")
		}
		if _, statErr := os.Stat(output); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("cancelled partial output was not removed: %v", statErr)
		}
	})

	t.Run("write error removes partial output", func(t *testing.T) {
		output := filepath.Join(t.TempDir(), "viewer.html")
		writeErr := errors.New("write failed")
		wrapper := &htmlTestWriteCloser{writeErr: writeErr}
		err := writeHTMLNoOverwriteWith(context.Background(), output, data, func(path string) (io.WriteCloser, error) {
			file, err := openTestFile(path)
			if err != nil {
				return nil, err
			}
			wrapper.file = file
			return wrapper, nil
		})
		if !errors.Is(err, writeErr) {
			t.Fatalf("write error = %v, want %v", err, writeErr)
		}
		if !wrapper.wrote {
			t.Fatal("partial output was not written before write failure")
		}
		if _, statErr := os.Stat(output); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("partial output after write error was not removed: %v", statErr)
		}
	})

	t.Run("close error removes output", func(t *testing.T) {
		output := filepath.Join(t.TempDir(), "viewer.html")
		closeErr := errors.New("close failed")
		wrapper := &htmlTestWriteCloser{closeErr: closeErr}
		err := writeHTMLNoOverwriteWith(context.Background(), output, data, func(path string) (io.WriteCloser, error) {
			file, err := openTestFile(path)
			if err != nil {
				return nil, err
			}
			wrapper.file = file
			return wrapper, nil
		})
		if !errors.Is(err, closeErr) {
			t.Fatalf("close error = %v, want %v", err, closeErr)
		}
		if _, statErr := os.Stat(output); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("output after close error was not removed: %v", statErr)
		}
	})
}

type htmlTestWriteCloser struct {
	file     *os.File
	cancel   context.CancelFunc
	writeErr error
	closeErr error
	wrote    bool
}

func (f *htmlTestWriteCloser) Write(p []byte) (int, error) {
	if f.cancel != nil {
		cancel := f.cancel
		f.cancel = nil
		n, err := f.file.Write(p)
		if n > 0 {
			f.wrote = true
		}
		cancel()
		return n, err
	}
	if f.writeErr != nil {
		n := 0
		if len(p) > 0 {
			var err error
			n, err = f.file.Write(p[:1])
			if n > 0 {
				f.wrote = true
			}
			if err != nil {
				return n, err
			}
		}
		return n, f.writeErr
	}
	n, err := f.file.Write(p)
	if n > 0 {
		f.wrote = true
	}
	return n, err
}

func (f *htmlTestWriteCloser) Close() error {
	err := f.file.Close()
	if f.closeErr != nil {
		return f.closeErr
	}
	return err
}

func TestReplayTrackHTMLBasemapFlagValidation(t *testing.T) {
	start := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	path := writeHTMLTrackRecording(t, trackHTMLTestMeta(), []flight.Snapshot{
		trackHTMLTestSnapshot(start, "abc001", 59.33, 18.07, start, nil, nil),
	})
	nearby := testRecording(t, []flight.NearbySnapshot{replayTestSnapshot(start, "abc001", "TEST123", 8)})
	output := filepath.Join(t.TempDir(), "viewer.html")
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"basemap without html", []string{"replay", path, "--basemap", "openfreemap"}, "--basemap requires --html"},
		{"unsupported basemap", []string{"replay", path, "--html", output, "--basemap", "other"}, `--basemap must be "openfreemap"`},
		{"empty basemap", []string{"replay", path, "--html", output, "--basemap", ""}, `--basemap must be "openfreemap"`},
		{"nearby html basemap", []string{"replay", nearby, "--html", output, "--basemap", "openfreemap"}, "tracked-flight recording"},
		{"conflicting mode", []string{"replay", path, "--html", output, "--json", "--basemap", "openfreemap"}, "choose only one"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out, stderr bytes.Buffer
			err := Run(context.Background(), tc.args, &out, &stderr)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("args %v error=%v, want substring %q", tc.args, err, tc.want)
			}
			if _, statErr := os.Stat(output); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("invalid map export left output file: %v", statErr)
			}
		})
	}
}

func TestReplayTrackHTMLBasemapExportAndData(t *testing.T) {
	start := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	snapshots := []flight.Snapshot{
		trackHTMLTestSnapshot(start, "abc001", 59.30, 179.8, start, floatValue(1000), floatValue(140)),
		trackHTMLTestSnapshot(start.Add(10*time.Second), "abc001", 59.32, -179.8, start.Add(10*time.Second), floatValue(1100), floatValue(141)),
		trackHTMLTestSnapshot(start.Add(200*time.Second), "abc001", 59.40, -179.0, start.Add(200*time.Second), floatValue(1200), floatValue(142)),
		trackHTMLTestSnapshot(start.Add(210*time.Second), "abc001", 59.42, -178.8, start.Add(210*time.Second), floatValue(1300), floatValue(143)),
	}
	path := writeHTMLTrackRecording(t, trackHTMLTestMeta(), snapshots)
	output := filepath.Join(t.TempDir(), "map-viewer.html")
	var stdout, stderr bytes.Buffer
	if err := Run(context.Background(), []string{"replay", path, "--html", output, "--basemap", "openfreemap"}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf("unexpected map export output: stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	html := string(data)
	for _, want := range []string{
		"MapLibre GL JS 5.24.2", "BSD-3-Clause", "Copyright (c) 2023, MapLibre contributors",
		"Copyright (c) 2020, Mapbox", "Contains code from glfx.js", "Contains a portion of d3-color",
		`id="load-basemap"`, "Load OpenFreeMap basemap (external tile requests)",
		"reveal your IP address and the map area you view", "https://tiles.openfreemap.org/styles/liberty",
		"OpenFreeMap", "OpenMapTiles", "OpenStreetMap", "OpenFreeMap © OpenMapTiles Data from OpenStreetMap",
		`id="basemap-map"`, `id="fix-details-values"`, `id="offline-plot"`, "offline plot remains usable",
		"[hidden] { display: none !important; }",
		".notice { background: #2b2110; border-left-color: #d29922; color: #f4e3ba; }",
		".status { color: #b9c7d4; }",
		"details pre { background: #0d1117; color: #e6edf3; border: 1px solid #30363d; }",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("map HTML missing %q", want)
		}
	}
	if !strings.Contains(html, ".maplibregl-map{") || !strings.Contains(html, "AttributionControl") {
		t.Errorf("map HTML missing embedded MapLibre assets")
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(output)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("map HTML output mode = %o, want 600", info.Mode().Perm())
		}
	}

	cspPattern := regexp.MustCompile(`<meta http-equiv="Content-Security-Policy" content="([^"]*)"`)
	cspMatch := cspPattern.FindStringSubmatch(html)
	if len(cspMatch) != 2 {
		t.Fatal("map HTML missing Content-Security-Policy")
	}
	csp := cspMatch[1]
	originPattern := regexp.MustCompile(`https?://[^\s;'"]+`)
	origins := originPattern.FindAllString(csp, -1)
	if len(origins) == 0 {
		t.Fatal("map CSP does not permit the approved tile service")
	}
	for _, origin := range origins {
		if origin != "https://tiles.openfreemap.org" {
			t.Errorf("map CSP permits an unexpected external origin %q: %s", origin, csp)
		}
	}
	for _, directive := range []string{"default-src 'none'", "script-src 'unsafe-inline' blob:", "style-src 'unsafe-inline'", "img-src data: blob: https://tiles.openfreemap.org", "font-src https://tiles.openfreemap.org", "connect-src https://tiles.openfreemap.org", "worker-src blob:"} {
		if !strings.Contains(csp, directive) {
			t.Errorf("map CSP missing %q: %s", directive, csp)
		}
	}

	mapDataPattern := regexp.MustCompile(`(?s)<script type="application/json" id="track-map-data">(.*?)</script>`)
	mapDataMatch := mapDataPattern.FindStringSubmatch(html)
	if len(mapDataMatch) != 2 {
		t.Fatal("map HTML missing embedded map data")
	}
	var mapData struct {
		Points []struct {
			ID        int     `json:"id"`
			Time      string  `json:"time"`
			Aircraft  string  `json:"aircraft"`
			Position  string  `json:"position"`
			Altitude  string  `json:"altitude"`
			Speed     string  `json:"speed"`
			Latitude  float64 `json:"lat"`
			Longitude float64 `json:"lon"`
			Title     string  `json:"title"`
		} `json:"points"`
		Segments [][][]float64 `json:"segments"`
	}
	if err := json.Unmarshal([]byte(mapDataMatch[1]), &mapData); err != nil {
		t.Fatalf("invalid embedded map data: %v", err)
	}
	if len(mapData.Points) != 4 || len(mapData.Segments) != 3 {
		t.Fatalf("map data points=%d segments=%d, want 4 points and 3 antimeridian/gap segments", len(mapData.Points), len(mapData.Segments))
	}
	if mapData.Points[0].ID != 1 || mapData.Points[0].Aircraft == "" || mapData.Points[0].Altitude != "1000 ft" || mapData.Points[0].Speed != "140 kt" {
		t.Fatalf("map point details missing: %+v", mapData.Points[0])
	}
	if len(mapData.Segments[0]) != 2 || mapData.Segments[0][1][0] != 180 || len(mapData.Segments[1]) != 2 || mapData.Segments[1][0][0] != -180 || len(mapData.Segments[2]) != 2 {
		t.Fatalf("map segments were not split at antimeridian/gap: %+v", mapData.Segments)
	}
	for index, segment := range mapData.Segments {
		for pointIndex := 1; pointIndex < len(segment); pointIndex++ {
			delta := math.Abs(segment[pointIndex][0] - segment[pointIndex-1][0])
			if delta > 180 {
				t.Errorf("map segment %d crosses the world: longitude delta %.2f", index, delta)
			}
		}
	}

	if strings.Contains(trackHTMLMapAppJS, "innerHTML") {
		t.Error("map fix details script must use plain text, not innerHTML")
	}
	for _, want := range []string{"textContent", "selectFix", "track-route-points", "style.load", "offline plot above remains usable if requests fail.", "Basemap unavailable; offline plot and fix details remain usable", "reportBasemapUnavailable", "catch (error)", "Retry OpenFreeMap basemap", "Basemap tile request failed; loaded map remains usable and offline plot remains available", "if (state.mapReady)", "Array.isArray(data.segments)"} {
		if !strings.Contains(trackHTMLMapAppJS, want) {
			t.Errorf("map script missing %q", want)
		}
	}

	defaultOutput := filepath.Join(t.TempDir(), "offline-viewer.html")
	if _, _, err := runReplayHTML(t, context.Background(), path, defaultOutput); err != nil {
		t.Fatal(err)
	}
	defaultData, err := os.ReadFile(defaultOutput)
	if err != nil {
		t.Fatal(err)
	}
	defaultHTML := string(defaultData)
	for _, forbidden := range []string{"track-map-data", "basemap-map", "load-basemap", "maplibregl", "tiles.openfreemap.org", "<script"} {
		if strings.Contains(defaultHTML, forbidden) {
			t.Errorf("default HTML changed to include map feature %q", forbidden)
		}
	}
}

func TestReplayTrackHTMLBasemapDetailsHiddenUntilSelection(t *testing.T) {
	start := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	path := writeHTMLTrackRecording(t, trackHTMLTestMeta(), []flight.Snapshot{
		trackHTMLTestSnapshot(start, "abc001", 59.30, 18.00, start, floatValue(1000), floatValue(140)),
	})
	output := filepath.Join(t.TempDir(), "map-details.html")
	if err := Run(context.Background(), []string{"replay", path, "--html", output, "--basemap", "openfreemap"}, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	html := string(data)
	for _, want := range []string{
		`id="fix-details-empty"`,
		`<dl id="fix-details-values" hidden>`,
		"[hidden] { display: none !important; }",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("map HTML missing hidden-until-selection markup or style %q", want)
		}
	}
	if strings.Index(html, `id="fix-details-empty"`) > strings.Index(html, `<dl id="fix-details-values" hidden>`) {
		t.Error("fix details placeholder must precede the hidden details values")
	}
	for _, want := range []string{
		"detailsEmpty.hidden = true;",
		"detailsValues.hidden = false;",
		"fields.number.textContent = String(point.id);",
	} {
		if !strings.Contains(trackHTMLMapAppJS, want) {
			t.Errorf("fix selection script missing reveal behavior %q", want)
		}
	}
	if strings.Index(trackHTMLMapAppJS, "function selectFix") > strings.Index(trackHTMLMapAppJS, "detailsValues.hidden = false;") {
		t.Error("details must only be revealed inside selectFix")
	}
	if strings.Count(trackHTMLMapAppJS, "detailsValues.hidden = false;") != 1 {
		t.Error("details values must only be revealed by fix selection")
	}
}

func TestReplayTrackHTMLBasemapDarkModeStyles(t *testing.T) {
	start := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	path := writeHTMLTrackRecording(t, trackHTMLTestMeta(), []flight.Snapshot{
		trackHTMLTestSnapshot(start, "abc001", 59.30, 18.00, start, floatValue(1000), floatValue(140)),
	})
	output := filepath.Join(t.TempDir(), "map-dark.html")
	if err := Run(context.Background(), []string{"replay", path, "--html", output, "--basemap", "openfreemap"}, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	html := string(data)
	darkStart := strings.Index(html, "@media (prefers-color-scheme: dark) {\n  .notice")
	if darkStart < 0 {
		t.Fatal("map HTML missing dark-mode basemap style block")
	}
	darkBlock := html[darkStart:]
	if end := strings.Index(darkBlock, "\n}\n"); end >= 0 {
		darkBlock = darkBlock[:end]
	}
	for _, want := range []string{
		`.notice { background: #2b2110; border-left-color: #d29922; color: #f4e3ba; }`,
		`.status { color: #b9c7d4; }`,
		`details pre { background: #0d1117; color: #e6edf3; border: 1px solid #30363d; }`,
	} {
		if !strings.Contains(darkBlock, want) {
			t.Errorf("dark-mode basemap block missing %q", want)
		}
	}
}

func TestReplayTrackHTMLBasemapRetryAndTileFailureContracts(t *testing.T) {
	script := trackHTMLMapAppJS
	for _, want := range []string{
		// Initial asynchronous failures discard the map and enable a retry.
		"reportBasemapUnavailable(message);",
		"state.mapInitialized = false;",
		`loadButton.textContent = "Retry OpenFreeMap basemap (external tile requests)";`,
		"Basemap unavailable; offline plot and fix details remain usable: ",
		// Retry preserves/restores the selected fix and shared details panel.
		"if (state.selectedFixID !== null) selectFix(state.selectedFixID);",
		// A loaded map stays usable when an individual tile request fails.
		"if (state.mapReady) {",
		`offlineStatus.textContent = "Basemap tile request failed; loaded map remains usable and offline plot remains available: " + message;`,
		// Stale removed-map events are ignored.
		"if (state.map !== map) return;",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("map failure/retry script missing %q", want)
		}
	}
	if strings.Count(script, "if (state.map !== map) return;") < 3 {
		t.Error("map event handlers must ignore stale events after map replacement/removal")
	}
	readyAt := strings.Index(script, "if (state.mapReady) {")
	statusAt := strings.Index(script, "Basemap tile request failed; loaded map remains usable and offline plot remains available: ")
	fallbackAt := strings.Index(script, "reportBasemapUnavailable(message);")
	if readyAt < 0 || statusAt < readyAt || fallbackAt < statusAt {
		t.Error("loaded-map tile failure handling must return before unavailable fallback")
	}
	retryAt := strings.Index(script, "Retry OpenFreeMap basemap (external tile requests)")
	reapplyAt := strings.Index(script, "if (state.selectedFixID !== null) selectFix(state.selectedFixID);")
	if retryAt < 0 || reapplyAt < 0 {
		t.Fatal("retry/reapply contract missing")
	}
	if strings.Contains(script, "state.selectedFixID = null") || strings.Contains(script, "detailsValues.hidden = true") {
		t.Error("failure recovery must preserve the selected fix and rendered details")
	}
}

func TestReplayTrackHTMLBasemapIsolatedFixes(t *testing.T) {
	start := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	snapshots := []flight.Snapshot{
		trackHTMLTestSnapshot(start, "abc001", 59.30, 18.00, start, floatValue(1000), floatValue(140)),
		trackHTMLTestSnapshot(start.Add(100*time.Second), "abc001", 59.32, 18.05, start.Add(100*time.Second), floatValue(1100), floatValue(141)),
		trackHTMLTestSnapshot(start.Add(200*time.Second), "abc001", 59.34, 18.10, start.Add(200*time.Second), floatValue(1200), floatValue(142)),
	}
	path := writeHTMLTrackRecording(t, trackHTMLTestMeta(), snapshots)
	output := filepath.Join(t.TempDir(), "isolated-map.html")
	if err := Run(context.Background(), []string{"replay", path, "--html", output, "--basemap", "openfreemap"}, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	html := string(data)
	mapDataPattern := regexp.MustCompile(`(?s)<script type="application/json" id="track-map-data">(.*?)</script>`)
	match := mapDataPattern.FindStringSubmatch(html)
	if len(match) != 2 {
		t.Fatal("isolated-fix map HTML missing embedded map data")
	}
	if !strings.Contains(match[1], `"segments":[]`) || strings.Contains(match[1], `"segments":null`) {
		t.Errorf("isolated-fix map data must encode an empty segment array: %s", match[1])
	}
	var mapData struct {
		Points   []trackHTMLMapPoint `json:"points"`
		Segments [][][2]float64      `json:"segments"`
	}
	if err := json.Unmarshal([]byte(match[1]), &mapData); err != nil {
		t.Fatal(err)
	}
	if len(mapData.Points) != 3 || len(mapData.Segments) != 0 {
		t.Fatalf("isolated fixes points=%d segments=%d, want 3 points and 0 segments", len(mapData.Points), len(mapData.Segments))
	}
	if !strings.Contains(html, `id="offline-plot"`) || !strings.Contains(html, `id="fix-details-values" hidden`) {
		t.Errorf("isolated-fix map HTML missing offline plot or hidden details panel")
	}
}

func TestReplayTrackHTMLBasemapEscaping(t *testing.T) {
	start := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	meta := trackHTMLTestMeta()
	meta.Query = `D85373<script>query_marker</script>`
	meta.Callsign = `TEST<&>"'callsign_marker`
	snapshot := trackHTMLTestSnapshot(start, `abc001`, 59.33, 18.07, start, floatValue(8000), floatValue(400))
	snapshot.Aircraft[0].Callsign = `CALL<script>point_marker</script>`
	snapshot.Aircraft[0].Registration = `SE-<b>registration_marker</b>`
	path := writeHTMLTrackRecording(t, meta, []flight.Snapshot{snapshot})
	output := filepath.Join(t.TempDir(), "map-viewer.html")
	if err := Run(context.Background(), []string{"replay", path, "--html", output, "--basemap", "openfreemap"}, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	html := string(data)
	for _, raw := range []string{
		"<script>query_marker</script>", "<script>point_marker</script>",
		"<b>registration_marker</b>", "<img src=x",
	} {
		if strings.Contains(html, raw) {
			t.Errorf("map HTML contains unescaped recording-derived text %q", raw)
		}
	}
	if !strings.Contains(html, `&lt;script&gt;query_marker&lt;/script&gt;`) {
		t.Errorf("map HTML did not escape query detail text")
	}
	if !strings.Contains(html, `\u003cscript\u003e`) {
		t.Errorf("map data JSON did not escape HTML-sensitive recording text")
	}
}

func TestReplayTrackHTMLCLIValidation(t *testing.T) {
	start := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	path := writeHTMLTrackRecording(t, trackHTMLTestMeta(), []flight.Snapshot{
		trackHTMLTestSnapshot(start, "abc001", 59.33, 18.07, start, nil, nil),
	})
	t.Run("help", func(t *testing.T) {
		var out, stderr bytes.Buffer
		if err := Run(context.Background(), []string{"--help"}, &out, &stderr); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "replay FILE [--plain|--json|--tui|--summary|--html OUTPUT] [--basemap openfreemap]") || !strings.Contains(out.String(), "--html flight.html") || !strings.Contains(out.String(), "--basemap openfreemap") {
			t.Errorf("main help missing --html/--basemap usage: %s", out.String())
		}
		out.Reset()
		stderr.Reset()
		if err := Run(context.Background(), []string{"replay", "--help"}, &out, &stderr); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(stderr.String(), "Usage: aerolatch replay FILE [--plain|--json|--tui|--summary|--html OUTPUT] [--basemap openfreemap]") || !strings.Contains(stderr.String(), "export a tracked-flight recording") || !strings.Contains(stderr.String(), "optional basemap for tracked-flight HTML export") {
			t.Errorf("replay help missing --html/--basemap usage: %s", stderr.String())
		}
	})
	output := filepath.Join(t.TempDir(), "viewer.html")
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
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out, stderr bytes.Buffer
			err := Run(context.Background(), tc.args, &out, &stderr)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("args %v error=%v, want substring %q", tc.args, err, tc.want)
			}
		})
	}
}
