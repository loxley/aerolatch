package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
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
	if mode == "track-record" || mode == "track-interactive-record" || mode == "track-web" ||
		mode == "track-theme" || mode == "track-picker" || mode == "track-map-live" ||
		mode == "track-map-photo" || mode == "track-map-resize" {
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
			if mode == "track-map-live" || mode == "track-map-photo" || mode == "track-map-resize" {
				switch {
				case r.URL.Host == "api.adsb.lol" && r.URL.Path == "/v2/callsign/TEST123":
					return mockResponse(r, http.StatusOK, fmt.Sprintf(`{"now":%d,"ac":[{"hex":"abc001","flight":"TEST123","r":"SE-TST","t":"A320","lat":57.45,"lon":14.55,"alt_baro":8000,"gs":200,"track":35,"baro_rate":-640,"seen":0,"seen_pos":0}],"msg":"No error"}`, time.Now().UnixMilli())), nil
				case r.URL.Host == "api.adsbdb.com" && r.URL.Path == "/v0/callsign/TEST123":
					return mockResponse(r, http.StatusOK, `{"response":{"flightroute":{"callsign_icao":"TEST123","callsign_iata":"TT123","airline":{"name":"Fixture Air"},"origin":{"iata_code":"CPH","name":"Copenhagen Kastrup Airport","latitude":55.618,"longitude":12.656,"elevation":17},"destination":{"iata_code":"ARN","name":"Stockholm-Arlanda Airport","latitude":59.652,"longitude":17.919,"elevation":137}}}}`), nil
				case strings.Contains(r.URL.Host, "airport-data.com"):
					return mockResponse(r, http.StatusNotFound, `{}`), nil
				default:
					t.Errorf("unexpected track map request: %s", r.URL)
					return nil, fmt.Errorf("unexpected track map request: %s", r.URL)
				}
			}
			if r.URL.Host != "api.adsb.lol" || r.URL.Path != "/v2/hex/abc001" {
				t.Errorf("unexpected track request: %s", r.URL)
			}
			return mockResponse(r, http.StatusOK, liveTrackBody()), nil
		})
		if mode == "track-map-live" || mode == "track-map-photo" || mode == "track-map-resize" {
			originalOpener := openTrackLiveBrowser
			t.Cleanup(func() { openTrackLiveBrowser = originalOpener })
			opened := make(chan string, 2)
			openTrackLiveBrowser = func(_ context.Context, rawURL string) error {
				opened <- rawURL
				return nil
			}
			args := []string{"track", "TEST123", "--tui"}
			if mode == "track-map-photo" {
				args = append(args, "--photo")
			}
			if err := Run(context.Background(), args, os.Stdout, os.Stderr); err != nil {
				t.Fatal(err)
			}
			recordPath := filepath.Join(dir, "TEST123.ndjson")
			if mode == "track-map-resize" {
				if _, err := os.Stat(recordPath); !os.IsNotExist(err) {
					t.Fatalf("Track Map resize scenario unexpectedly created recording: %v", err)
				}
				select {
				case rawURL := <-opened:
					t.Fatalf("Track Map resize scenario unexpectedly opened web view: %q", rawURL)
				default:
				}
				fmt.Fprintln(os.Stdout, "CLI_TRACK_MAP_OK")
				return
			}
			if mode == "track-map-live" {
				reader, err := recording.OpenTrack(recordPath)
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
					t.Fatalf("Track Map interactive recording invalid: count=%d complete=%v warnings=%v", count, complete, warnings)
				}
				select {
				case rawURL := <-opened:
					if !strings.HasPrefix(rawURL, "http://127.0.0.1:") {
						t.Fatalf("Track Map live web URL invalid: %q", rawURL)
					}
					closedCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
					err := waitNearbyServerClosed(closedCtx, rawURL)
					cancel()
					if err != nil {
						t.Fatalf("Track Map live web server still open: %v", err)
					}
				default:
					t.Fatal("Track Map w key did not launch the live browser view")
				}
			} else {
				if _, err := os.Stat(recordPath); !os.IsNotExist(err) {
					t.Fatalf("Track Map photo scenario unexpectedly created recording: %v", err)
				}
				select {
				case rawURL := <-opened:
					t.Fatalf("Track Map photo scenario unexpectedly opened web view: %q", rawURL)
				default:
				}
			}
			fmt.Fprintln(os.Stdout, "CLI_TRACK_MAP_OK")
			return
		}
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
	if mode != "track-replay" && mode != "track-map-replay" && mode != "track-map-follow-replay" {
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
	interval := 10 * time.Second
	if mode == "track-map-follow-replay" {
		interval = 5 * time.Second
	}
	writer, err := recording.CreateTrack(path, recording.TrackMetadata{
		Provider: "ADSB.fi", Interval: interval, Query: "D85373", Callsign: "REPLAY1",
		Lookup: &flight.Target{Kind: flight.ByCallsign, Value: "REPLAY1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Add(-30 * time.Second)
	lat, lon := 59.33, 18.07
	if mode == "track-map-replay" {
		lat, lon = 57.45, 14.55
		originLat, originLon := 55.618, 12.656
		destLat, destLon := 59.652, 17.919
		for i, callsign := range []string{"REPLAY1", "REPLAYFINAL"} {
			at := now.Add(time.Duration(i) * 20 * time.Second)
			fix := at.Add(-time.Second)
			snapshot := flight.Snapshot{
				CheckedAt: at, Query: "D85373", Callsign: callsign, Source: "ADSB.fi", Status: "visible", RouteSource: "adsbdb",
				Route: &flight.Route{
					Callsign:    callsign,
					Origin:      flight.Airport{IATA: "CPH", Name: "Copenhagen Kastrup Airport", Latitude: &originLat, Longitude: &originLon},
					Destination: flight.Airport{IATA: "ARN", Name: "Stockholm-Arlanda Airport", Latitude: &destLat, Longitude: &destLon},
				},
				Destination: &flight.Destination{Airport: flight.Airport{IATA: "ARN", Latitude: &destLat, Longitude: &destLon}, Source: "adsbdb"},
				Aircraft:    []flight.Aircraft{{Hex: "abc001", Callsign: callsign, Registration: "SE-FINAL", Type: "A320", Latitude: &lat, Longitude: &lon, AltitudeFeet: floatValue(8000), GroundSpeed: floatValue(200), Track: floatValue(35), PositionUpdated: &fix, LastContact: &fix}},
				Tracking:    &flight.TrackingInfo{Lookup: flight.Target{Kind: flight.ByCallsign, Value: callsign}, LockedHex: "abc001", FlightState: "tracking", Reason: "replay fixture"},
			}
			if err := writer.Write(snapshot); err != nil {
				t.Fatal(err)
			}
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		if err := Run(context.Background(), []string{"replay", path, "--tui", "--speed", "0.1"}, os.Stdout, os.Stderr); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintln(os.Stdout, "CLI_TRACK_LIFECYCLE_OK")
		return
	}
	if mode == "track-map-follow-replay" {
		originLat, originLon := 55.618, 12.656
		destLat, destLon := 59.652, 17.919
		for i := 0; i < 18; i++ {
			at := now.Add(time.Duration(i) * 5 * time.Second)
			fix := at.Add(-time.Second)
			lat := 57.45 + float64(i)*0.03
			lon := 14.55 + float64(i)*0.02
			var latPtr, lonPtr *float64
			if i != 1 && i != 2 {
				latPtr, lonPtr = &lat, &lon
			}
			snapshot := flight.Snapshot{
				CheckedAt: at, Query: "D85373", Callsign: "REPLAY1", Source: "ADSB.fi", Status: "visible", RouteSource: "adsbdb",
				Route: &flight.Route{
					Callsign:    "REPLAY1",
					Origin:      flight.Airport{IATA: "CPH", Name: "Copenhagen Kastrup Airport", Latitude: &originLat, Longitude: &originLon},
					Destination: flight.Airport{IATA: "ARN", Name: "Stockholm-Arlanda Airport", Latitude: &destLat, Longitude: &destLon},
				},
				Destination: &flight.Destination{Airport: flight.Airport{IATA: "ARN", Latitude: &destLat, Longitude: &destLon}, Source: "adsbdb"},
				Aircraft:    []flight.Aircraft{{Hex: "abc001", Callsign: "REPLAY1", Registration: "SE-FOLLOW", Type: "A320", Latitude: latPtr, Longitude: lonPtr, AltitudeFeet: floatValue(8000), GroundSpeed: floatValue(200), Track: floatValue(35), PositionUpdated: &fix, LastContact: &fix}},
				Tracking:    &flight.TrackingInfo{Lookup: flight.Target{Kind: flight.ByCallsign, Value: "REPLAY1"}, LockedHex: "abc001", FlightState: "tracking", Reason: "replay follow fixture"},
			}
			if err := writer.Write(snapshot); err != nil {
				t.Fatal(err)
			}
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		if err := Run(context.Background(), []string{"replay", path, "--tui", "--speed", "5"}, os.Stdout, os.Stderr); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintln(os.Stdout, "CLI_TRACK_LIFECYCLE_OK")
		return
	}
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
