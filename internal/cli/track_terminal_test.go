package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"aerolatch/internal/flight"
	"aerolatch/internal/recording"
)

// TestTrackCLITerminalHelper is run in a separate PTY by scripts/tui_smoke.py
// to verify tracked-flight replay renders its final snapshot and exits cleanly
// without network access.
func TestTrackCLITerminalHelper(t *testing.T) {
	mode := os.Getenv("AEROLATCH_TUI_TEST")
	useTestThemeConfigRoot(t)
	if mode == "track-record" || mode == "track-interactive-record" || mode == "track-web" || mode == "track-theme" || mode == "track-picker" {
		dir := t.TempDir()
		old, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chdir(dir); err != nil {
			t.Fatal(err)
		}
		defer os.Chdir(old)
		original := http.DefaultTransport
		t.Cleanup(func() { http.DefaultTransport = original })
		http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host != "api.adsb.lol" || r.URL.Path != "/v2/hex/abc001" {
				t.Errorf("unexpected track request: %s", r.URL)
			}
			return mockResponse(r, http.StatusOK, liveTrackBody()), nil
		})
		if mode == "track-web" {
			originalOpener := openTrackLiveBrowser
			t.Cleanup(func() { openTrackLiveBrowser = originalOpener })
			opened := make(chan string, 1)
			openTrackLiveBrowser = func(_ context.Context, rawURL string) error {
				select {
				case opened <- rawURL:
				default:
				}
				return nil
			}
			if err := Run(context.Background(), []string{"track", "--hex", "abc001", "--tui"}, os.Stdout, os.Stderr); err != nil {
				t.Fatal(err)
			}
			var rawURL string
			select {
			case rawURL = <-opened:
			case <-time.After(2 * time.Second):
				t.Fatal("w key did not launch the live browser view")
			}
			client := &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: time.Second}
			if response, err := client.Get(rawURL); err == nil {
				response.Body.Close()
				t.Fatal("live web server still accepted connections after TUI exit")
			}
			fmt.Fprintln(os.Stdout, "CLI_TRACK_WEB_OK")
			return
		}
		if mode == "track-theme" {
			if err := Run(context.Background(), []string{"track", "--hex", "abc001", "--tui", "--theme", "dracula"}, os.Stdout, os.Stderr); err != nil {
				t.Fatal(err)
			}
			fmt.Fprintln(os.Stdout, "CLI_TRACK_THEME_OK")
			return
		}
		if mode == "track-picker" {
			if err := Run(context.Background(), []string{"track", "--hex", "abc001", "--tui"}, os.Stdout, os.Stderr); err != nil {
				t.Fatal(err)
			}
			fmt.Fprintln(os.Stdout, "CLI_TRACK_PICKER_OK")
			return
		}
		if mode == "track-record" {
			path := filepath.Join(dir, "tui-track.ndjson")
			if err := Run(context.Background(), []string{"track", "--hex", "abc001", "--record", path, "--tui"}, os.Stdout, os.Stderr); err != nil {
				t.Fatal(err)
			}
			reader, err := recording.OpenTrack(path)
			if err != nil {
				t.Fatal(err)
			}
			count := 0
			for {
				if _, err := reader.Next(); err != nil {
					if !errors.Is(err, io.EOF) {
						t.Fatal(err)
					}
					break
				}
				count++
			}
			complete, warnings := reader.Complete(), reader.Warnings()
			reader.Close()
			if count < 1 || !complete || len(warnings) != 0 {
				t.Fatalf("TUI track recording incomplete: count=%d complete=%v warnings=%v", count, complete, warnings)
			}
			if _, err := os.Stat(filepath.Join(dir, "abc001.ndjson")); !os.IsNotExist(err) {
				t.Fatalf("--record TUI created a second interactive recording: %v", err)
			}
			fmt.Fprintln(os.Stdout, "CLI_TRACK_LIFECYCLE_OK")
			return
		}
		if err := Run(context.Background(), []string{"track", "--hex", "abc001", "--tui"}, os.Stdout, os.Stderr); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "abc001.ndjson")
		reader, err := recording.OpenTrack(path)
		if err != nil {
			t.Fatal(err)
		}
		header := reader.Header()
		if header.Provider != "ADSB.lol" || header.Interval != "30s" || header.Query != "abc001" ||
			header.Callsign != "" || header.Lookup == nil || header.Lookup.Kind != flight.ByHex || header.Lookup.Value != "abc001" {
			t.Fatalf("unexpected interactive track header: %+v", header)
		}
		count := 0
		var first flight.Snapshot
		for {
			snapshot, err := reader.Next()
			if err != nil {
				if !errors.Is(err, io.EOF) {
					t.Fatal(err)
				}
				break
			}
			if count == 0 {
				first = snapshot
			}
			count++
		}
		complete, warnings := reader.Complete(), reader.Warnings()
		reader.Close()
		if count < 1 || first.Status != "visible" || len(first.Aircraft) == 0 || !complete || len(warnings) != 0 {
			t.Fatalf("interactive track recording invalid: count=%d first=%+v complete=%v warnings=%v", count, first.Status, complete, warnings)
		}
		fmt.Fprintln(os.Stdout, "CLI_TRACK_INTERACTIVE_RECORD_OK")
		return
	}
	if mode != "track-replay" {
		t.Skip("PTY CLI smoke helper")
	}
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Errorf("track replay made a network request: %s", r.URL)
		return nil, errors.New("network disabled")
	})
	t.Setenv("SWEDAVIA_API_KEY", "track-replay-must-not-use-this-key")
	path := filepath.Join(t.TempDir(), "track.ndjson")
	writer, err := recording.CreateTrack(path, recording.TrackMetadata{
		Provider: "ADSB.fi", Interval: 10 * time.Second, Query: "D85373", Callsign: "REPLAY1",
		Lookup: &flight.Target{Kind: flight.ByCallsign, Value: "REPLAY1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Add(-30 * time.Second)
	lat, lon := 59.33, 18.07
	for i, callsign := range []string{"REPLAY1", "REPLAYFINAL"} {
		at := now.Add(time.Duration(i) * 10 * time.Second)
		fix := at.Add(-time.Second)
		snapshot := flight.Snapshot{
			CheckedAt: at, Query: "D85373", Callsign: callsign, Source: "ADSB.fi", Status: "visible",
			Aircraft: []flight.Aircraft{{Hex: "abc001", Callsign: callsign, Registration: "SE-FINAL", Latitude: &lat, Longitude: &lon, AltitudeFeet: floatValue(8000), PositionUpdated: &fix, LastContact: &fix}},
			Tracking: &flight.TrackingInfo{Lookup: flight.Target{Kind: flight.ByCallsign, Value: callsign}, LockedHex: "abc001", FlightState: "tracking", Reason: "replay fixture"},
		}
		if err := writer.Write(snapshot); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := Run(context.Background(), []string{"replay", path, "--tui", "--speed", "10"}, os.Stdout, os.Stderr); err != nil {
		t.Fatal(err)
	}
	fmt.Fprintln(os.Stdout, "CLI_TRACK_LIFECYCLE_OK")
}
