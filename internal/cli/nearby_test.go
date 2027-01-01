package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"aerolatch/internal/flight"
	"aerolatch/internal/provider"
	"aerolatch/internal/recording"
)

func TestNearbyCLIResolvesOnceAndUsesProviderAreaEndpoints(t *testing.T) {
	for _, tc := range []struct {
		name, host, path string
		args             []string
		locationRequests int
	}{
		{"city lol", "api.adsb.lol", "/v2/point/59.33/18.07/25", []string{"--city", "Stockholm", "--country", "SE"}, 1},
		{"city fi", "opendata.adsb.fi", "/api/v3/lat/59.33/lon/18.07/dist/25", []string{"--city", "Stockholm", "--provider", "adsb.fi"}, 1},
		{"coordinates", "api.adsb.lol", "/v2/point/0/0/25", []string{"--lat", "0", "--lon", "0"}, 0},
		{"selected place", "api.adsb.lol", "/v2/point/59.33/18.07/25", []string{"--place-id", "42"}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := http.DefaultTransport
			t.Cleanup(func() { http.DefaultTransport = original })
			locations, areas := 0, 0
			http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				body := ""
				if r.URL.Host == "geocoding-api.open-meteo.com" {
					locations++
					body = `{"id":42,"name":"Stockholm","admin1":"Stockholm County","country":"Sweden","country_code":"SE","latitude":59.33,"longitude":18.07}`
					if r.URL.Path == "/v1/search" {
						if r.URL.Query().Get("name") != "Stockholm" {
							t.Errorf("incorrect city query: %s", r.URL)
						}
						body = `{"results":[` + body + `]}`
					} else if r.URL.Path != "/v1/get" || r.URL.Query().Get("id") != "42" {
						t.Errorf("unexpected geocoding request: %s", r.URL)
					}
				} else {
					areas++
					if r.URL.Host != tc.host || r.URL.Path != tc.path {
						t.Errorf("unexpected area request: %s", r.URL)
					}
					lat, lon := 59.33, 18.07
					if tc.name == "coordinates" {
						lat, lon = 0, 0
					}
					body = fmt.Sprintf(`{"ac":[{"hex":"abc001","flight":"TEST123 ","r":"SE-ABC","t":"A320","lat":%f,"lon":%f,"alt_baro":8000,"gs":0,"seen":0,"seen_pos":0,"nic":8,"type":"adsb_icao"}],"now":%d,"msg":"No error"}`, lat, lon, time.Now().UnixMilli())
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header), Request: r}, nil
			})
			args := append([]string{"nearby"}, tc.args...)
			args = append(args, "--once", "--json")
			var out, stderr bytes.Buffer
			if err := Run(context.Background(), args, &out, &stderr); err != nil {
				t.Fatal(err)
			}
			var snapshot flight.NearbySnapshot
			if err := json.Unmarshal(out.Bytes(), &snapshot); err != nil {
				t.Fatalf("JSON polluted by interactive output: %q: %v", out.String(), err)
			}
			if locations != tc.locationRequests || areas != 1 || len(snapshot.Aircraft) != 1 || snapshot.Status != "visible" || snapshot.RadiusNM != 25 {
				t.Fatalf("incorrect lookups or snapshot: locations=%d, areas=%d, %+v", locations, areas, snapshot)
			}
			if strings.Contains(out.String(), `"interference"`) {
				t.Fatal("GNSS monitor changed JSON without being enabled")
			}
			if snapshot.Aircraft[0].GroundSpeed == nil || *snapshot.Aircraft[0].GroundSpeed != 0 {
				t.Fatalf("reported zero speed lost: %v", snapshot.Aircraft[0].GroundSpeed)
			}
			if n := snapshot.Aircraft[0].Navigation; n == nil || n.NIC == nil || *n.NIC != 8 || n.ReportType != "adsb_icao" {
				t.Fatalf("nearby JSON lost navigation metadata: %+v", n)
			}
			if distance := snapshot.Aircraft[0].DistanceNM; distance != 0 {
				t.Fatalf("identical coordinates must have zero distance; got %.17g nm", distance)
			}
			if stderr.Len() != 0 {
				t.Fatalf("unexpected stderr: %s", &stderr)
			}
		})
	}
}

func TestNearbyGNSSMonitorCLIUsesExistingPollAndStartsWithInsufficientData(t *testing.T) {
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	requests := 0
	status := http.StatusOK
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests++
		if r.URL.Host != "api.adsb.lol" || r.URL.Path != "/v2/point/0/0/25" {
			t.Errorf("unexpected request: %s", r.URL)
		}
		report := `{"hex":"%s","lat":0,"lon":0,"seen":1,"seen_pos":1,"nac_p":11,"type":"adsb_icao"}`
		body := fmt.Sprintf(`{"ac":[%s,%s,%s],"now":%d}`, fmt.Sprintf(report, "abc001"),
			fmt.Sprintf(report, "abc002"), fmt.Sprintf(report, "abc003"), time.Now().UnixMilli())
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header), Request: r}, nil
	})
	args := []string{"nearby", "--lat", "0", "--lon", "0", "--once", "--gnss-monitor"}
	var out bytes.Buffer
	if err := Run(context.Background(), append(args, "--json"), &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	var snapshot flight.NearbySnapshot
	if err := json.Unmarshal(out.Bytes(), &snapshot); err != nil {
		t.Fatal(err)
	}
	if a := snapshot.Interference; a == nil || a.State != flight.InterferenceInsufficient ||
		a.Observed != 3 || a.Eligible != 3 || a.Comparable != 0 || !a.WindowTo.Equal(snapshot.CheckedAt) {
		t.Fatalf("bad one-shot JSON assessment: %s", out.String())
	}
	out.Reset()
	if err := Run(context.Background(), args, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "GNSS monitor: Insufficient data (experimental)") {
		t.Fatalf("missing plain monitor summary: %s", out.String())
	}
	out.Reset()
	status = http.StatusTooManyRequests
	if err := Run(context.Background(), args, &out, io.Discard); err == nil {
		t.Fatal("monitor swallowed the nearby feed error")
	}
	if !strings.Contains(out.String(), "Nearby feed unavailable; retained fixes are excluded.") || requests != 3 {
		t.Fatalf("unexpected requests or error assessment: requests=%d, output=%s", requests, out.String())
	}
}

func TestNearbyCLIRejectsInvalidOptionsBeforeNetwork(t *testing.T) {
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Errorf("invalid input made request: %s", r.URL)
		return nil, fmt.Errorf("network disabled")
	})
	for _, args := range [][]string{
		{}, {"--lat", "0"}, {"--lon", "0"}, {"--lat", "NaN", "--lon", "0"},
		{"--lat", "91", "--lon", "0"}, {"--city", "X"}, {"--city", "Stockholm", "--country", "Sweden"},
		{"--city", "Stockholm", "--lat", "0", "--lon", "0"}, {"--place-id", "0"},
		{"--place-id", "1", "--country", "SE"}, {"--city", "Stockholm", "--radius", "251"},
		{"--city", "Stockholm", "--radius", "0"}, {"--city", "Stockholm", "--interval", "1s"},
		{"--city", "Stockholm", "--timeout", "0"}, {"--city", "Stockholm", "--provider", "unknown"},
		{"--city", "Stockholm", "--tui", "--json"}, {"--city", "Stockholm", "--tui"},
	} {
		var out, stderr bytes.Buffer
		if err := Run(context.Background(), append([]string{"nearby"}, args...), &out, &stderr); err == nil {
			t.Errorf("accepted invalid args %v", args)
		}
	}
}

func TestNearbyAmbiguityIsActionableAndDoesNotPoll(t *testing.T) {
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	requests := 0
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests++
		if r.URL.Host != "geocoding-api.open-meteo.com" {
			t.Errorf("ambiguous search polled aircraft: %s", r.URL)
		}
		body := `{"results":[{"id":1,"name":"Cambridge","country":"UK","latitude":52.2,"longitude":0.1},{"id":2,"name":"Cambridge","country":"USA","latitude":42.4,"longitude":-71.1}]}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header), Request: r}, nil
	})
	var out, stderr bytes.Buffer
	err := Run(context.Background(), []string{"nearby", "--city", "Cambridge", "--once", "--json"}, &out, &stderr)
	if err == nil || !strings.Contains(err.Error(), "--place-id 1") || !strings.Contains(err.Error(), "--place-id 2") || requests != 1 || out.Len() != 0 {
		t.Fatalf("ambiguity not handled safely: %v, output=%q, requests=%d", err, out.String(), requests)
	}
}

func TestNearbyPlainRetainedRowsAreNotCurrent(t *testing.T) {
	now := time.Now().UTC()
	ground := true
	var out bytes.Buffer
	s := flight.NearbySnapshot{CheckedAt: now, Location: flight.Location{Name: "Test city", Source: "city"}, Source: "ADSB.fi", RadiusNM: 25, Status: "retrying", Error: "HTTP 429",
		LastObserved: []flight.NearbyAircraft{{Aircraft: flight.Aircraft{Hex: "abc001", Callsign: "TEST123", OnGround: &ground, PositionUpdated: &now}, DistanceNM: 2, Direction: "N"}}}
	if err := renderNearby(&out, s); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"NOT CURRENT", "city reference point", "Location data: https://open-meteo.com · https://www.geonames.org", "Data: https://adsb.fi |", "on ground", "TEST123"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("plain output missing %q: %s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "ADSB.fi https://") || strings.Contains(out.String(), "Open-Meteo / GeoNames") {
		t.Errorf("plain output duplicated provider names and URLs: %s", out.String())
	}
}

func TestNearbyPlainAttributionByLocation(t *testing.T) {
	now := time.Now().UTC()
	for _, tc := range []struct {
		source, url string
	}{
		{"ADSB.fi", "https://adsb.fi"},
		{"ADSB.lol", "https://www.adsb.lol"},
	} {
		t.Run("city "+tc.source, func(t *testing.T) {
			city := flight.NearbySnapshot{CheckedAt: now, Location: flight.Location{Name: "Stockholm", Source: "city"}, RadiusNM: 25, Source: tc.source, Status: "visible"}
			var out bytes.Buffer
			if err := renderNearby(&out, city); err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"Location data: https://open-meteo.com · https://www.geonames.org", "Data: " + tc.url + " |"} {
				if !strings.Contains(out.String(), want) {
					t.Errorf("city output missing %q: %s", want, out.String())
				}
			}
			if strings.Contains(out.String(), tc.source+" https://") || strings.Contains(out.String(), "Open-Meteo / GeoNames") {
				t.Errorf("city output duplicated provider names and URLs: %s", out.String())
			}
		})

		t.Run("coordinates "+tc.source, func(t *testing.T) {
			coords := flight.NearbySnapshot{CheckedAt: now, Location: flight.Location{Name: "Supplied coordinates", Source: "coordinates"}, RadiusNM: 25, Source: tc.source, Status: "visible"}
			var out bytes.Buffer
			if err := renderNearby(&out, coords); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.String(), "Data: "+tc.url+" |") {
				t.Errorf("coordinate output missing provider URL: %s", out.String())
			}
			if strings.Contains(out.String(), "Open-Meteo") || strings.Contains(out.String(), "GeoNames") {
				t.Errorf("coordinate output attributed location providers that were not used: %s", out.String())
			}
			if strings.Contains(out.String(), tc.source+" https://") {
				t.Errorf("coordinate output duplicated provider name and URL: %s", out.String())
			}
		})
	}
}

func TestBrowsingSourcePreservesCooldownAcrossViewsAndCancelsWait(t *testing.T) {
	for _, name := range []string{"adsb.lol", "adsb.fi"} {
		live, _ := provider.NewLive(name, nil)
		source := &browsingSource{Live: live}
		source.cooldown(&provider.HTTPError{StatusCode: 429, RetryAfter: 20 * time.Second})
		if time.Until(source.next) < 19*time.Second {
			t.Fatalf("%s lost server cooldown", name)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := source.Lookup(ctx, flight.Target{Kind: flight.ByHex, Value: "abc001"}); !errors.Is(err, context.Canceled) {
			t.Fatalf("%s cooldown was not cancellable: %v", name, err)
		}
	}
}

// A PTY harness can exercise city selection and the complete CLI navigation
// without spending API quota or relying on live aircraft availability.
func TestNearbyCLITerminalHelper(t *testing.T) {
	mode := os.Getenv("AEROLATCH_TUI_TEST")
	useTestThemeConfigRoot(t)
	if mode == "nearby-replay" {
		path := filepath.Join(t.TempDir(), "nearby.ndjson")
		location := flight.Location{Name: "Replay fixture", Latitude: 0, Longitude: 0, Source: "coordinates"}
		writer, err := recording.Create(path, recording.Metadata{Provider: "ADSB.fi", Location: location, RadiusNM: 25, Interval: 10 * time.Second})
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC()
		lat, lon := 0.0, 0.0
		position := now.Add(-time.Second)
		snapshot := flight.NearbySnapshot{CheckedAt: now, Location: location, RadiusNM: 25, Source: "ADSB.fi", Status: "visible",
			Aircraft: []flight.NearbyAircraft{{Aircraft: flight.Aircraft{Hex: "abc001", Callsign: "REPLAY1", Latitude: &lat, Longitude: &lon, PositionUpdated: &position},
				DistanceNM: 0, BearingDegrees: 0, Direction: "N"}}}
		if err := writer.Write(snapshot); err != nil {
			t.Fatal(err)
		}
		next := snapshot
		next.CheckedAt = now.Add(10 * time.Second)
		next.Aircraft = append([]flight.NearbyAircraft(nil), snapshot.Aircraft...)
		next.Aircraft[0].Callsign = "REPLAY2"
		if err := writer.Write(next); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		if err := Run(context.Background(), []string{"replay", path, "--tui", "--speed", "10"}, os.Stdout, os.Stderr); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintln(os.Stdout, "CLI_NEARBY_LIFECYCLE_OK")
		return
	}
	webMode := mode == "nearby-cli-web"
	themeMode := mode == "nearby-cli-theme"
	pickerMode := mode == "nearby-cli-picker"
	swedavia := mode == "nearby-cli-swedavia" || mode == "nearby-cli-swedavia-slow" || mode == "nearby-cli-swedavia-off"
	if mode != "nearby-cli" && mode != "nearby-cli-map" && mode != "nearby-cli-map-record" && mode != "nearby-cli-slow" && mode != "nearby-cli-cooldown" && mode != "nearby-cli-record" && !themeMode && !pickerMode && !swedavia && !webMode {
		t.Skip("PTY CLI smoke helper")
	}
	recordDir := ""
	if mode == "nearby-cli-record" || mode == "nearby-cli-map-record" {
		recordDir = t.TempDir()
		old, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chdir(recordDir); err != nil {
			t.Fatal(err)
		}
		defer os.Chdir(old)
	}
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	var requests []string
	var mu sync.Mutex
	record := func(name string) { mu.Lock(); requests = append(requests, name); mu.Unlock() }
	fixtureTime := time.Now().UTC()
	if swedavia {
		t.Setenv("SWEDAVIA_API_KEY", "fixture-nearby-airport-key")
	}
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		body := ""
		status, headers := http.StatusOK, make(http.Header)
		if r.Header.Get("Ocp-Apim-Subscription-Key") != "" && r.URL.Host != "api.swedavia.se" {
			t.Error("airport credential sent to another provider")
		}
		if r.URL.Host == "api.swedavia.se" {
			record("airport")
			if !swedavia || r.Header.Get("Ocp-Apim-Subscription-Key") != "fixture-nearby-airport-key" || !strings.Contains(r.URL.Path, "/ARN/arrivals/") {
				t.Error("incorrect selected-aircraft airport request")
			}
			if mode == "nearby-cli-swedavia-slow" {
				<-r.Context().Done()
				return nil, r.Context().Err()
			}
			body = fmt.Sprintf(`{"flights":[{"flightId":"SK1021","airlineOperator":{"name":"Scandinavian Airlines System"},"arrivalTime":{"scheduledUtc":%q,"actualUtc":%q},"locationAndStatus":{"flightLegStatus":"LAN"},"flightLegIdentifier":{"flightId":"SK1021","callsign":"SAS1021","aircraftRegistration":"SE-MKF","departureAirportIata":"SFT","arrivalAirportIata":"ARN","flightDepartureDateUtc":%q}}]}`,
				fixtureTime.Format(time.RFC3339), fixtureTime.Add(-time.Minute).Format(time.RFC3339), fixtureTime.Truncate(24*time.Hour).Format(time.RFC3339))
			return mockResponse(r, 200, body), nil
		}
		switch r.URL.Path {
		case "/v1/search":
			record("search")
			body = `{"results":[{"id":1,"name":"Cambridge","country":"First country","latitude":59,"longitude":18},{"id":2,"name":"Cambridge","country":"Second country","latitude":60,"longitude":18}]}`
		case "/v2/point/60/18/25":
			record("area")
		case "/v2/hex/abc001":
			record("hex")
			if mode == "nearby-cli-slow" {
				<-r.Context().Done()
				return nil, r.Context().Err()
			}
			if mode == "nearby-cli-cooldown" {
				status = http.StatusTooManyRequests
				headers.Set("Retry-After", "60")
			}
		case "/v2/hex/4ab566":
			record("hex")
			body = fmt.Sprintf(`{"ac":[],"now":%d}`, time.Now().UnixMilli())
		case "/v0/callsign/TEST123":
			record("route")
			if mode == "nearby-cli-slow" {
				<-r.Context().Done()
				return nil, r.Context().Err()
			}
			body = `{"response":{"flightroute":{"callsign_icao":"TEST123","callsign_iata":"TT123","origin":{"iata_code":"ARN"},"destination":{"iata_code":"LHR","latitude":51.4706,"longitude":-0.46194,"elevation":83},"airline":{"name":"Fixture Air"}}}}`
		case "/v0/callsign/SAS1021":
			record("route")
			body = `{"response":{"flightroute":{"callsign_icao":"SAS1021","callsign_iata":"SK1021","origin":{"iata_code":"SFT"},"destination":{"iata_code":"ARN","icao_code":"ESSA","latitude":59.6519,"longitude":17.9186,"elevation":137}}}}`
		default:
			return nil, fmt.Errorf("unexpected request: %s", r.URL)
		}
		if body == "" {
			if swedavia {
				body = fmt.Sprintf(`{"ac":[{"hex":"4ab566","flight":"SAS1021","r":"SE-MKF","t":"AT76","lat":59.63319,"lon":17.91165,"alt_baro":300,"gs":107,"track":10,"baro_rate":-640,"seen":0,"seen_pos":0}],"now":%d}`, time.Now().UnixMilli())
			} else if mode == "nearby-cli-map" || mode == "nearby-cli-map-record" {
				body = fmt.Sprintf(`{"ac":[{"hex":"abc001","flight":"TEST123","t":"A320","lat":60.01,"lon":18,"alt_baro":8000,"gs":200,"track":240,"baro_rate":-640,"seen":0,"seen_pos":0},{"hex":"abc002","flight":"TEST456","t":"B738","lat":60.02,"lon":18.02,"alt_baro":10000,"gs":210,"track":90,"baro_rate":0,"seen":0,"seen_pos":0}],"now":%d,"msg":"No error"}`, time.Now().UnixMilli())
			} else {
				body = fmt.Sprintf(`{"ac":[{"hex":"abc001","flight":"TEST123","t":"A320","lat":60.01,"lon":18,"alt_baro":8000,"gs":200,"track":240,"baro_rate":-640,"seen":0,"seen_pos":0}],"now":%d,"msg":"No error"}`, time.Now().UnixMilli())
			}
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: headers, Request: r}, nil
	})
	var mapWebURLs chan string
	if mode == "nearby-cli-map-record" {
		mapWebURLs = make(chan string, 2)
		originalOpener := openTrackLiveBrowser
		t.Cleanup(func() { openTrackLiveBrowser = originalOpener })
		openTrackLiveBrowser = func(_ context.Context, rawURL string) error {
			mapWebURLs <- rawURL
			return nil
		}
	}
	var webMu sync.Mutex
	var webURLs []string
	var webErrors []error
	if webMode {
		originalOpener := openTrackLiveBrowser
		t.Cleanup(func() { openTrackLiveBrowser = originalOpener })
		openTrackLiveBrowser = func(ctx context.Context, rawURL string) error {
			webMu.Lock()
			prior := append([]string(nil), webURLs...)
			webURLs = append(webURLs, rawURL)
			webMu.Unlock()
			var verifyErr error
			for _, oldURL := range prior {
				if verifyErr = waitNearbyServerClosed(ctx, oldURL); verifyErr != nil {
					break
				}
			}
			if verifyErr == nil {
				verifyErr = waitNearbyLiveTelemetry(ctx, rawURL)
			}
			if verifyErr != nil {
				webMu.Lock()
				webErrors = append(webErrors, verifyErr)
				webMu.Unlock()
				return verifyErr
			}
			return nil
		}
	}
	args := []string{"nearby", "--city", "Cambridge", "--tui"}
	if themeMode {
		args = append(args, "--theme", "dracula")
	}
	if mode == "nearby-cli-swedavia-off" {
		args = append(args, "--swedavia", "off")
	}
	if mode == "nearby-cli-record" {
		args = append(args, "--record", "nearby.ndjson")
	}
	if err := Run(context.Background(), args, os.Stdout, os.Stderr); err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, request := range requests {
		counts[request]++
	}
	cycles := 1
	if value := os.Getenv("AEROLATCH_TUI_CYCLES"); value != "" {
		var err error
		cycles, err = strconv.Atoi(value)
		if err != nil || cycles < 1 || cycles > 5 {
			t.Fatal("invalid PTY cycle count")
		}
	}
	wantAreas := cycles + 1
	if os.Getenv("AEROLATCH_TUI_RETURN") == "0" {
		wantAreas = cycles
	}
	if mode == "nearby-cli-cooldown" {
		wantAreas = 1
	}
	expectedDetails := cycles
	if webMode {
		expectedDetails = 2
	}
	if pickerMode {
		wantAreas = 1
		expectedDetails = 0
	}
	exactRoute := mode == "nearby-cli" || mode == "nearby-cli-map" || mode == "nearby-cli-map-record" || mode == "nearby-cli-record" || webMode || themeMode
	if counts["search"] != 1 || counts["area"] != wantAreas || counts["hex"] != expectedDetails || counts["route"] > expectedDetails || (exactRoute && counts["route"] != expectedDetails) {
		t.Fatalf("incorrect location or navigation requests: %v", requests)
	}
	if mode == "nearby-cli-swedavia" && counts["airport"] != 2 {
		t.Fatalf("airport cache was not shared across selections: %v", requests)
	}
	if mode == "nearby-cli-swedavia-slow" && counts["airport"] < 1 {
		t.Fatal("slow airport request was not exercised")
	}
	if mode == "nearby-cli-swedavia-off" && counts["airport"] != 0 {
		t.Fatal("explicit opt-out made airport requests")
	}
	if mode == "nearby-cli-map-record" {
		trackReader, err := recording.OpenTrack(filepath.Join(recordDir, "abc001.ndjson"))
		if err != nil {
			t.Fatal(err)
		}
		trackCount := 0
		for {
			if _, err := trackReader.Next(); err != nil {
				if !errors.Is(err, io.EOF) {
					t.Fatal(err)
				}
				break
			}
			trackCount++
		}
		trackComplete, trackWarnings := trackReader.Complete(), trackReader.Warnings()
		trackReader.Close()
		if trackCount < 1 || !trackComplete || len(trackWarnings) != 0 {
			t.Fatalf("Track Map detail recording invalid: count=%d complete=%v warnings=%v", trackCount, trackComplete, trackWarnings)
		}
		select {
		case rawURL := <-mapWebURLs:
			if !strings.HasPrefix(rawURL, "http://127.0.0.1:") || len(liveCapabilityToken(rawURL)) != 43 {
				t.Fatalf("invalid Track Map detail live URL: %q", rawURL)
			}
			closedCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			err := waitNearbyServerClosed(closedCtx, rawURL)
			cancel()
			if err != nil {
				t.Fatalf("Track Map detail live server still open after %s: %v", rawURL, err)
			}
		default:
			t.Fatal("Track Map detail w key did not launch the live browser view")
		}
	}
	if mode == "nearby-cli-record" {
		entries, err := os.ReadDir(recordDir)
		if err != nil {
			t.Fatal(err)
		}
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		if len(names) != 2 || names[0] != "abc001.ndjson" || names[1] != "nearby.ndjson" {
			t.Fatalf("unexpected interactive recording files: %v", names)
		}
		nearbyReader, err := recording.Open(filepath.Join(recordDir, "nearby.ndjson"))
		if err != nil {
			t.Fatal(err)
		}
		nearbyCount := 0
		for {
			if _, err := nearbyReader.Next(); err != nil {
				if !errors.Is(err, io.EOF) {
					t.Fatal(err)
				}
				break
			}
			nearbyCount++
		}
		nearbyComplete, nearbyWarnings := nearbyReader.Complete(), nearbyReader.Warnings()
		nearbyReader.Close()
		if nearbyCount < 2 || !nearbyComplete || len(nearbyWarnings) != 0 {
			t.Fatalf("nearby list recording invalid: count=%d complete=%v warnings=%v", nearbyCount, nearbyComplete, nearbyWarnings)
		}
		trackReader, err := recording.OpenTrack(filepath.Join(recordDir, "abc001.ndjson"))
		if err != nil {
			t.Fatal(err)
		}
		header := trackReader.Header()
		if header.Schema != recording.TrackSchema || header.Provider != "ADSB.lol" || header.Interval != "10s" ||
			header.Query != "abc001" || header.Callsign != "" || header.Lookup == nil ||
			header.Lookup.Kind != flight.ByHex || header.Lookup.Value != "abc001" {
			t.Fatalf("unexpected detail track header: %+v", header)
		}
		trackCount := 0
		for {
			if _, err := trackReader.Next(); err != nil {
				if !errors.Is(err, io.EOF) {
					t.Fatal(err)
				}
				break
			}
			trackCount++
		}
		trackComplete, trackWarnings := trackReader.Complete(), trackReader.Warnings()
		trackReader.Close()
		if trackCount < 1 || !trackComplete || len(trackWarnings) != 0 {
			t.Fatalf("nearby detail recording invalid: count=%d complete=%v warnings=%v", trackCount, trackComplete, trackWarnings)
		}
		fmt.Fprintln(os.Stdout, "CLI_NEARBY_RECORD_OK")
		return
	}
	if webMode {
		webMu.Lock()
		urls := append([]string(nil), webURLs...)
		errs := append([]error(nil), webErrors...)
		webMu.Unlock()
		if len(errs) != 0 {
			t.Fatalf("nearby detail web verification failed: %v", errs)
		}
		if len(urls) != 2 || urls[0] == urls[1] {
			t.Fatalf("expected two distinct detail web URLs: %v", urls)
		}
		for _, rawURL := range urls {
			if !strings.HasPrefix(rawURL, "http://127.0.0.1:") || len(liveCapabilityToken(rawURL)) != 43 {
				t.Fatalf("invalid detail live URL: %q", rawURL)
			}
			closedCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			err := waitNearbyServerClosed(closedCtx, rawURL)
			cancel()
			if err != nil {
				t.Fatalf("detail live server still open after %s: %v", rawURL, err)
			}
		}
		fmt.Fprintln(os.Stdout, "CLI_NEARBY_WEB_OK")
		return
	}
	fmt.Fprintln(os.Stdout, "CLI_NEARBY_LIFECYCLE_OK")
}

type nearbyWebTelemetry struct {
	Callsign      string `json:"callsign"`
	Hex           string `json:"hex"`
	AltitudeText  string `json:"altitude_text"`
	SpeedText     string `json:"speed_text"`
	HeadingText   string `json:"heading_text"`
	Position      string `json:"position"`
	HasCurrentFix bool   `json:"has_current_fix"`
}

func waitNearbyLiveTelemetry(ctx context.Context, rawURL string) error {
	requestCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(requestCtx, http.MethodGet, rawURL+"events", nil)
	if err != nil {
		return err
	}
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("open live SSE: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("live SSE status %d", response.StatusCode)
	}
	reader := bufio.NewReader(response.Body)
	event, data := "", ""
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return fmt.Errorf("read live SSE: %w", err)
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			if (event == "state" || event == "update") && data != "" {
				var payload struct {
					Schema    string             `json:"schema"`
					Query     string             `json:"query"`
					Callsign  string             `json:"callsign"`
					Telemetry nearbyWebTelemetry `json:"telemetry"`
				}
				if err := json.Unmarshal([]byte(data), &payload); err == nil &&
					payload.Schema == "aerolatch.track-live/v1" && payload.Query == "abc001" &&
					strings.TrimSpace(payload.Callsign) == "TEST123" {
					telemetry := payload.Telemetry
					if telemetry.HasCurrentFix && strings.TrimSpace(telemetry.Callsign) == "TEST123" &&
						telemetry.Hex == "abc001" && telemetry.AltitudeText == "8000 ft" &&
						telemetry.SpeedText == "200 kt" && telemetry.HeadingText == "240°" &&
						telemetry.Position == "60.01000, 18.00000" {
						return nil
					}
				}
			}
			event, data = "", ""
			continue
		}
		switch {
		case strings.HasPrefix(line, "event:"):
			event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			value := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if data != "" {
				data += "\n"
			}
			data += value
		}
	}
}

func waitNearbyServerClosed(ctx context.Context, rawURL string) error {
	waitCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	client := &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 200 * time.Millisecond}
	for {
		request, err := http.NewRequestWithContext(waitCtx, http.MethodGet, rawURL, nil)
		if err != nil {
			return err
		}
		response, err := client.Do(request)
		if err != nil {
			if waitCtx.Err() != nil {
				return fmt.Errorf("live server still open or timed out: %w", err)
			}
			return nil
		}
		_ = response.Body.Close()
		timer := time.NewTimer(5 * time.Millisecond)
		select {
		case <-waitCtx.Done():
			timer.Stop()
			return fmt.Errorf("live server still accepting connections at %s", rawURL)
		case <-timer.C:
		}
	}
}

func TestNearbySwedaviaConfigurationAndAreaOptOut(t *testing.T) {
	t.Setenv("SWEDAVIA_API_KEY", "")
	if config := nearbyInspectionOptions(&http.Client{}, "auto"); config.Airports != nil || config.SwedaviaStatus != "no_key" {
		t.Fatal("missing-key configuration incorrect")
	}
	t.Setenv("SWEDAVIA_API_KEY", "fixture-key")
	if config := nearbyInspectionOptions(&http.Client{}, "off"); config.Airports != nil || config.SwedaviaStatus != "off" {
		t.Fatal("opt-out still configured airport access")
	}
	if config := nearbyInspectionOptions(&http.Client{}, "auto"); config.Airports == nil {
		t.Fatal("exported key did not enable selected-aircraft enrichment")
	}
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "api.adsb.lol" {
			t.Errorf("area listing called airport provider: %s", r.URL.Host)
		}
		return mockResponse(r, 200, fmt.Sprintf(`{"ac":[],"now":%d}`, time.Now().UnixMilli())), nil
	})
	if err := Run(context.Background(), []string{"nearby", "--lat", "0", "--lon", "0", "--once", "--swedavia", "auto"}, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := Run(context.Background(), []string{"nearby", "--lat", "0", "--lon", "0", "--once", "--swedavia", "invalid"}, io.Discard, io.Discard); err == nil {
		t.Fatal("invalid Swedavia mode accepted")
	}
}

func TestNearbyForwardsADSBLOLLAPIKeyOnlyForADSBLOLL(t *testing.T) {
	const dummyKey = "unit-test-key"
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	cases := []struct {
		name, env, provider, host, path, wantKey string
	}{
		{"lol trimmed key", " \t" + dummyKey + " \n", "adsb.lol", "api.adsb.lol", "/v2/point/0/0/25", dummyKey},
		{"lol blank key", " \t\n ", "adsb.lol", "api.adsb.lol", "/v2/point/0/0/25", ""},
		{"fi ignores configured key", " \t" + dummyKey + " \n", "adsb.fi", "opendata.adsb.fi", "/api/v3/lat/0/lon/0/dist/25", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ADSB_LOL_API_KEY", tc.env)
			var gotHeader, gotURL string
			requests := 0
			http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				requests++
				gotHeader, gotURL = r.Header.Get("x-api-key"), r.URL.String()
				if r.URL.Host != tc.host || r.URL.Path != tc.path {
					t.Errorf("unexpected request: %s", r.URL)
				}
				body := fmt.Sprintf(`{"ac":[],"now":%d}`, time.Now().UnixMilli())
				return mockResponse(r, http.StatusOK, body), nil
			})
			recordPath := filepath.Join(t.TempDir(), "nearby-key-test.ndjson")
			var out, stderr bytes.Buffer
			err := Run(context.Background(), []string{
				"nearby", "--lat", "0", "--lon", "0", "--provider", tc.provider,
				"--once", "--json", "--record", recordPath,
			}, &out, &stderr)
			if err != nil {
				t.Fatal(err)
			}
			if requests != 1 || gotHeader != tc.wantKey {
				t.Fatalf("requests=%d header=%q, want header %q", requests, gotHeader, tc.wantKey)
			}
			if strings.Contains(gotURL, dummyKey) {
				t.Fatalf("API key leaked into URL: %s", gotURL)
			}
			for name, value := range map[string]string{"stdout": out.String(), "stderr": stderr.String()} {
				if strings.Contains(value, dummyKey) {
					t.Fatalf("API key leaked into %s: %s", name, value)
				}
			}
			recordingBytes, err := os.ReadFile(recordPath)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(recordingBytes), dummyKey) {
				t.Fatalf("API key leaked into recording: %s", recordingBytes)
			}
		})
	}
}
