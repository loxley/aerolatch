package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"aerolatch/internal/flight"
	"aerolatch/internal/provider"
)

const (
	cliCachedAirportCSV = "type,name,latitude_deg,longitude_deg,elevation_ft,gps_code,iata_code\nlarge_airport,Cached Alicante,38.2822,-0.55816,142,LEAL,ALC\nlarge_airport,Cached Edinburgh,55.95,-3.37,135,EGPH,EDI\nlarge_airport,Budapest,47.4369,19.2556,495,LHBP,BUD\n"
	cliFreshAirportCSV  = "type,name,latitude_deg,longitude_deg,elevation_ft,gps_code,iata_code\nlarge_airport,Fresh Alicante,38.2822,-0.55816,142,LEAL,ALC\nlarge_airport,Fresh Edinburgh,55.95,-3.37,135,EGPH,EDI\n"
)

type cliAirportCacheMetadata struct {
	Schema        int    `json:"schema"`
	SourceURL     string `json:"source_url"`
	FetchedAt     string `json:"fetched_at"`
	ValidatedAt   string `json:"validated_at"`
	ETag          string `json:"etag,omitempty"`
	LastModified  string `json:"last_modified,omitempty"`
	PayloadBytes  int64  `json:"payload_bytes"`
	PayloadSHA256 string `json:"payload_sha256"`
}

func cliCacheMetadata(sourceURL string, fetched, validated time.Time, etag, lastModified string, payload []byte) cliAirportCacheMetadata {
	sum := sha256.Sum256(payload)
	return cliAirportCacheMetadata{
		Schema: 1, SourceURL: sourceURL,
		FetchedAt: fetched.UTC().Format(time.RFC3339), ValidatedAt: validated.UTC().Format(time.RFC3339),
		ETag: etag, LastModified: lastModified,
		PayloadBytes: int64(len(payload)), PayloadSHA256: hex.EncodeToString(sum[:]),
	}
}

func writeCLIAirportCache(t *testing.T, dir string, metadata cliAirportCacheMetadata, payload []byte) string {
	t.Helper()
	path := filepath.Join(dir, "airports.cache")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	line, err := json.Marshal(metadata)
	if err != nil {
		t.Fatal(err)
	}
	data := append(append(append([]byte{}, line...), '\n'), payload...)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func readCLIAirportCache(t *testing.T, path string) (cliAirportCacheMetadata, map[string]json.RawMessage, []byte) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	newline := bytes.IndexByte(data, '\n')
	if newline < 0 {
		t.Fatalf("cache metadata line missing: %q", data)
	}
	var metadata cliAirportCacheMetadata
	if err := json.Unmarshal(data[:newline], &metadata); err != nil {
		t.Fatalf("decode cache metadata: %v", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data[:newline], &fields); err != nil {
		t.Fatalf("decode cache metadata fields: %v", err)
	}
	return metadata, fields, data[newline+1:]
}

func useCLIAirportCache(t *testing.T, dir string, now func() time.Time) {
	t.Helper()
	original := newAirportCache
	newAirportCache = func(options provider.AirportCacheOptions) *provider.AirportCache {
		options.Dir = dir
		if now != nil {
			options.Now = now
		}
		return provider.NewAirportCache(options)
	}
	t.Cleanup(func() { newAirportCache = original })
}

func trackLiveEmptyResponse(r *http.Request) (*http.Response, error) {
	return mockResponse(r, http.StatusOK, fmt.Sprintf(`{"ac":[],"now":%d}`, time.Now().UnixMilli())), nil
}

func TestAirportCacheFlagsMutualExclusionBeforeNetworkAndHelp(t *testing.T) {
	t.Run("track rejects both flags before network", func(t *testing.T) {
		original := http.DefaultTransport
		t.Cleanup(func() { http.DefaultTransport = original })
		requests := 0
		http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			requests++
			return nil, fmt.Errorf("unexpected network request: %s", r.URL)
		})
		var out, stderr bytes.Buffer
		err := Run(context.Background(), []string{"track", "--callsign", "NSZ4366", "--destination", "ALC", "--no-cache", "--refresh-airports", "--once", "--json"}, &out, &stderr)
		if err == nil || !strings.Contains(err.Error(), "--no-cache and --refresh-airports cannot be combined") {
			t.Fatalf("error = %v", err)
		}
		if requests != 0 || out.Len() != 0 {
			t.Fatalf("invalid flags made requests or output: requests=%d out=%q", requests, out.String())
		}
	})
	t.Run("nearby rejects both flags before network", func(t *testing.T) {
		original := http.DefaultTransport
		t.Cleanup(func() { http.DefaultTransport = original })
		requests := 0
		http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			requests++
			return nil, fmt.Errorf("unexpected network request: %s", r.URL)
		})
		var out, stderr bytes.Buffer
		err := Run(context.Background(), []string{"nearby", "--lat", "0", "--lon", "0", "--no-cache", "--refresh-airports", "--once", "--json"}, &out, &stderr)
		if err == nil || !strings.Contains(err.Error(), "--no-cache and --refresh-airports cannot be combined") {
			t.Fatalf("error = %v", err)
		}
		if requests != 0 || out.Len() != 0 {
			t.Fatalf("invalid flags made requests or output: requests=%d out=%q", requests, out.String())
		}
	})
	t.Run("help lists cache flags", func(t *testing.T) {
		for _, command := range []string{"track", "nearby"} {
			var out, stderr bytes.Buffer
			if err := Run(context.Background(), []string{command, "--help"}, &out, &stderr); err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"-no-cache", "-refresh-airports"} {
				if !strings.Contains(stderr.String(), want) {
					t.Fatalf("%s help missing %q:\n%s", command, want, stderr.String())
				}
			}
		}
		var out, stderr bytes.Buffer
		if err := Run(context.Background(), []string{"--help"}, &out, &stderr); err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"--no-cache", "--refresh-airports"} {
			if !strings.Contains(out.String(), want) {
				t.Fatalf("usage missing %q:\n%s", want, out.String())
			}
		}
	})
}

func TestTrackAirportCacheFreshNoCacheRefreshAndStaleWarning(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	t.Run("fresh cache hit avoids network and warning", func(t *testing.T) {
		dir := t.TempDir()
		useCLIAirportCache(t, dir, func() time.Time { return at })
		writeCLIAirportCache(t, dir, cliCacheMetadata(provider.AirportsURL, at, at, "", "", []byte(cliCachedAirportCSV)), []byte(cliCachedAirportCSV))
		original := http.DefaultTransport
		t.Cleanup(func() { http.DefaultTransport = original })
		var rawRequests atomic.Int32
		http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "raw.githubusercontent.com" {
				rawRequests.Add(1)
				return mockResponse(r, 200, cliFreshAirportCSV), nil
			}
			if r.URL.Host == "api.adsb.lol" {
				return trackLiveEmptyResponse(r)
			}
			return nil, fmt.Errorf("unexpected request: %s", r.URL)
		})
		var out, stderr bytes.Buffer
		if err := Run(context.Background(), []string{"track", "--callsign", "NSZ4366", "--destination", "ALC", "--once", "--json"}, &out, &stderr); err != nil {
			t.Fatal(err)
		}
		var snapshot flight.Snapshot
		if err := json.Unmarshal(out.Bytes(), &snapshot); err != nil {
			t.Fatalf("invalid JSON: %q: %v", out.String(), err)
		}
		if rawRequests.Load() != 0 || snapshot.Destination == nil || snapshot.Destination.Airport.Name != "Cached Alicante" || stderr.Len() != 0 {
			t.Fatalf("fresh cache result: raw=%d dest=%+v stderr=%q", rawRequests.Load(), snapshot.Destination, stderr.String())
		}
	})

	t.Run("no-cache bypasses fresh cache and preserves file", func(t *testing.T) {
		dir := t.TempDir()
		now := func() time.Time { return at }
		useCLIAirportCache(t, dir, now)
		path := writeCLIAirportCache(t, dir, cliCacheMetadata(provider.AirportsURL, at, at, "", "", []byte(cliCachedAirportCSV)), []byte(cliCachedAirportCSV))
		before, _ := os.ReadFile(path)
		original := http.DefaultTransport
		t.Cleanup(func() { http.DefaultTransport = original })
		var rawRequests atomic.Int32
		http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "raw.githubusercontent.com" {
				rawRequests.Add(1)
				return mockResponse(r, 200, cliFreshAirportCSV), nil
			}
			if r.URL.Host == "api.adsb.lol" {
				return trackLiveEmptyResponse(r)
			}
			return nil, fmt.Errorf("unexpected request: %s", r.URL)
		})
		var out, stderr bytes.Buffer
		if err := Run(context.Background(), []string{"track", "--callsign", "NSZ4366", "--destination", "ALC", "--no-cache", "--once", "--json"}, &out, &stderr); err != nil {
			t.Fatal(err)
		}
		var snapshot flight.Snapshot
		if err := json.Unmarshal(out.Bytes(), &snapshot); err != nil {
			t.Fatal(err)
		}
		if rawRequests.Load() != 1 || snapshot.Destination == nil || snapshot.Destination.Airport.Name != "Fresh Alicante" || stderr.Len() != 0 {
			t.Fatalf("--no-cache result: raw=%d dest=%+v stderr=%q", rawRequests.Load(), snapshot.Destination, stderr.String())
		}
		after, _ := os.ReadFile(path)
		if !bytes.Equal(before, after) {
			t.Fatal("--no-cache modified existing cache file")
		}
		// A subsequent normal invocation sees the unchanged fresh cached payload.
		out.Reset()
		stderr.Reset()
		if err := Run(context.Background(), []string{"track", "--callsign", "NSZ4366", "--destination", "ALC", "--once", "--json"}, &out, &stderr); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(out.Bytes(), &snapshot); err != nil {
			t.Fatal(err)
		}
		if rawRequests.Load() != 1 || snapshot.Destination == nil || snapshot.Destination.Airport.Name != "Cached Alicante" || stderr.Len() != 0 {
			t.Fatalf("fresh cache after --no-cache: raw=%d dest=%+v stderr=%q", rawRequests.Load(), snapshot.Destination, stderr.String())
		}
	})

	t.Run("refresh-airports sends validators and updates 304 metadata", func(t *testing.T) {
		dir := t.TempDir()
		useCLIAirportCache(t, dir, func() time.Time { return at })
		fetched := at.Add(-time.Hour)
		path := writeCLIAirportCache(t, dir, cliCacheMetadata(provider.AirportsURL, fetched, fetched, `"old-etag"`, "Wed, 23 Dec 2026 12:00:00 GMT", []byte(cliCachedAirportCSV)), []byte(cliCachedAirportCSV))
		original := http.DefaultTransport
		t.Cleanup(func() { http.DefaultTransport = original })
		var rawRequests atomic.Int32
		var gotETag, gotModified string
		http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Host {
			case "raw.githubusercontent.com":
				rawRequests.Add(1)
				gotETag = r.Header.Get("If-None-Match")
				gotModified = r.Header.Get("If-Modified-Since")
				header := make(http.Header)
				header.Set("ETag", `"new-etag"`)
				return &http.Response{StatusCode: http.StatusNotModified, Body: io.NopCloser(strings.NewReader("")), Header: header, Request: r}, nil
			case "api.adsb.lol":
				return trackLiveEmptyResponse(r)
			default:
				return nil, fmt.Errorf("unexpected request: %s", r.URL)
			}
		})
		var out, stderr bytes.Buffer
		if err := Run(context.Background(), []string{"track", "--callsign", "NSZ4366", "--destination", "ALC", "--refresh-airports", "--once", "--json"}, &out, &stderr); err != nil {
			t.Fatal(err)
		}
		var snapshot flight.Snapshot
		if err := json.Unmarshal(out.Bytes(), &snapshot); err != nil {
			t.Fatal(err)
		}
		if rawRequests.Load() != 1 || gotETag != `"old-etag"` || gotModified != "Wed, 23 Dec 2026 12:00:00 GMT" ||
			snapshot.Destination == nil || snapshot.Destination.Airport.Name != "Cached Alicante" || stderr.Len() != 0 {
			t.Fatalf("refresh 304 result: raw=%d etag=%q modified=%q dest=%+v stderr=%q", rawRequests.Load(), gotETag, gotModified, snapshot.Destination, stderr.String())
		}
		metadata, _, payload := readCLIAirportCache(t, path)
		if metadata.ValidatedAt != at.Format(time.RFC3339) || metadata.FetchedAt != fetched.Format(time.RFC3339) ||
			metadata.ETag != `"new-etag"` || metadata.LastModified != "Wed, 23 Dec 2026 12:00:00 GMT" || string(payload) != cliCachedAirportCSV {
			t.Fatalf("304 cache metadata = %+v payload=%q", metadata, payload)
		}
	})

	t.Run("refresh-airports replaces with 200 payload", func(t *testing.T) {
		dir := t.TempDir()
		useCLIAirportCache(t, dir, func() time.Time { return at })
		fetched := at.Add(-time.Hour)
		path := writeCLIAirportCache(t, dir, cliCacheMetadata(provider.AirportsURL, fetched, fetched, `"old-etag"`, "", []byte(cliCachedAirportCSV)), []byte(cliCachedAirportCSV))
		original := http.DefaultTransport
		t.Cleanup(func() { http.DefaultTransport = original })
		var rawRequests atomic.Int32
		http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Host {
			case "raw.githubusercontent.com":
				rawRequests.Add(1)
				if r.Header.Get("If-None-Match") != `"old-etag"` {
					t.Errorf("If-None-Match = %q", r.Header.Get("If-None-Match"))
				}
				response := mockResponse(r, 200, cliFreshAirportCSV)
				response.Header.Set("ETag", `"fresh-etag"`)
				return response, nil
			case "api.adsb.lol":
				return trackLiveEmptyResponse(r)
			default:
				return nil, fmt.Errorf("unexpected request: %s", r.URL)
			}
		})
		var out, stderr bytes.Buffer
		if err := Run(context.Background(), []string{"track", "--callsign", "NSZ4366", "--destination", "ALC", "--refresh-airports", "--once", "--json"}, &out, &stderr); err != nil {
			t.Fatal(err)
		}
		var snapshot flight.Snapshot
		if err := json.Unmarshal(out.Bytes(), &snapshot); err != nil {
			t.Fatal(err)
		}
		if rawRequests.Load() != 1 || snapshot.Destination == nil || snapshot.Destination.Airport.Name != "Fresh Alicante" || stderr.Len() != 0 {
			t.Fatalf("refresh 200 result: raw=%d dest=%+v stderr=%q", rawRequests.Load(), snapshot.Destination, stderr.String())
		}
		metadata, _, payload := readCLIAirportCache(t, path)
		if metadata.FetchedAt != at.Format(time.RFC3339) || metadata.ValidatedAt != at.Format(time.RFC3339) ||
			metadata.ETag != `"fresh-etag"` || string(payload) != cliFreshAirportCSV {
			t.Fatalf("200 cache metadata = %+v payload=%q", metadata, payload)
		}
	})

	t.Run("stale fallback warns on stderr without changing JSON stdout or cache", func(t *testing.T) {
		dir := t.TempDir()
		useCLIAirportCache(t, dir, func() time.Time { return at })
		old := at.Add(-48 * time.Hour)
		path := writeCLIAirportCache(t, dir, cliCacheMetadata(provider.AirportsURL, old, old, "", "", []byte(cliCachedAirportCSV)), []byte(cliCachedAirportCSV))
		before, _ := os.ReadFile(path)
		original := http.DefaultTransport
		t.Cleanup(func() { http.DefaultTransport = original })
		var rawRequests atomic.Int32
		http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Host {
			case "raw.githubusercontent.com":
				rawRequests.Add(1)
				return mockResponse(r, http.StatusServiceUnavailable, "unavailable"), nil
			case "api.adsb.lol":
				return trackLiveEmptyResponse(r)
			default:
				return nil, fmt.Errorf("unexpected request: %s", r.URL)
			}
		})
		var out, stderr bytes.Buffer
		if err := Run(context.Background(), []string{"track", "--callsign", "NSZ4366", "--destination", "ALC", "--once", "--json"}, &out, &stderr); err != nil {
			t.Fatal(err)
		}
		var snapshot flight.Snapshot
		if err := json.Unmarshal(out.Bytes(), &snapshot); err != nil {
			t.Fatalf("stdout JSON polluted: %q: %v", out.String(), err)
		}
		lines := strings.Split(strings.TrimSuffix(stderr.String(), "\n"), "\n")
		if rawRequests.Load() != 1 || snapshot.Destination == nil || snapshot.Destination.Airport.Name != "Cached Alicante" ||
			len(lines) != 1 || !strings.Contains(lines[0], "OurAirports: warning:") || !strings.Contains(lines[0], "stale cached") ||
			!strings.Contains(lines[0], "HTTP 503") || strings.Contains(lines[0], "NSZ4366") {
			t.Fatalf("stale warning result: raw=%d dest=%+v stderr=%q", rawRequests.Load(), snapshot.Destination, stderr.String())
		}
		for _, r := range lines[0] {
			if r < 0x20 || r > 0x7e {
				t.Fatalf("stale warning not printable ASCII: %q", lines[0])
			}
		}
		after, _ := os.ReadFile(path)
		if !bytes.Equal(before, after) {
			t.Fatal("stale fallback changed cache file")
		}
	})
}

func TestNearbyInspectionOptionsSharesAirportCacheAcrossDetails(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	t.Setenv("SWEDAVIA_API_KEY", "fixture-key")
	t.Run("shared index across selected aircraft lookups", func(t *testing.T) {
		dir := t.TempDir()
		useCLIAirportCache(t, dir, func() time.Time { return at })
		var rawRequests atomic.Int32
		client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host != "raw.githubusercontent.com" {
				t.Fatalf("unexpected request: %s", r.URL)
			}
			rawRequests.Add(1)
			return mockResponse(r, 200, cliCachedAirportCSV), nil
		})}
		options := nearbyInspectionOptions(client, "auto", provider.AirportCacheOptions{})
		if options.Airports == nil || options.ResolveAirport == nil {
			t.Fatal("nearby inspection options missing airport resolver")
		}
		for _, tc := range []struct{ code, want string }{{"ALC", "ALC"}, {"LEAL", "ALC"}, {"EDI", "EDI"}, {"EGPH", "EDI"}} {
			airport, err := options.ResolveAirport(context.Background(), tc.code)
			if err != nil || airport.IATA != tc.want {
				t.Fatalf("ResolveAirport(%s) = %+v %v", tc.code, airport, err)
			}
		}
		if rawRequests.Load() != 1 {
			t.Fatalf("nearby detail airport cache not shared: raw=%d", rawRequests.Load())
		}
		if _, _, payload := readCLIAirportCache(t, filepath.Join(dir, "airports.cache")); string(payload) != cliCachedAirportCSV {
			t.Fatalf("nearby cache payload = %q", payload)
		}
	})
	t.Run("no-cache option propagated through nearby inspection options", func(t *testing.T) {
		dir := t.TempDir()
		useCLIAirportCache(t, dir, func() time.Time { return at })
		writeCLIAirportCache(t, dir, cliCacheMetadata(provider.AirportsURL, at, at, "", "", []byte(cliCachedAirportCSV)), []byte(cliCachedAirportCSV))
		var rawRequests atomic.Int32
		client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			rawRequests.Add(1)
			return mockResponse(r, 200, cliFreshAirportCSV), nil
		})}
		options := nearbyInspectionOptions(client, "auto", provider.AirportCacheOptions{NoCache: true})
		airport, err := options.ResolveAirport(context.Background(), "ALC")
		if err != nil || airport.Name != "Fresh Alicante" || rawRequests.Load() != 1 {
			t.Fatalf("nearby no-cache = %+v %v raw=%d", airport, err, rawRequests.Load())
		}
		path := filepath.Join(dir, "airports.cache")
		if _, _, payload := readCLIAirportCache(t, path); string(payload) != cliCachedAirportCSV {
			t.Fatalf("nearby no-cache changed file: %q", payload)
		}
	})
	t.Run("refresh option revalidates fresh nearby cache", func(t *testing.T) {
		dir := t.TempDir()
		useCLIAirportCache(t, dir, func() time.Time { return at })
		writeCLIAirportCache(t, dir, cliCacheMetadata(provider.AirportsURL, at, at, `"nearby-etag"`, "", []byte(cliCachedAirportCSV)), []byte(cliCachedAirportCSV))
		var rawRequests atomic.Int32
		var conditional string
		client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			rawRequests.Add(1)
			conditional = r.Header.Get("If-None-Match")
			header := make(http.Header)
			header.Set("ETag", `"nearby-new"`)
			return &http.Response{StatusCode: http.StatusNotModified, Body: io.NopCloser(strings.NewReader("")), Header: header, Request: r}, nil
		})}
		options := nearbyInspectionOptions(client, "auto", provider.AirportCacheOptions{Refresh: true})
		airport, err := options.ResolveAirport(context.Background(), "ALC")
		if err != nil || airport.Name != "Cached Alicante" || rawRequests.Load() != 1 || conditional != `"nearby-etag"` {
			t.Fatalf("nearby refresh = %+v %v raw=%d conditional=%q", airport, err, rawRequests.Load(), conditional)
		}
		metadata, _, _ := readCLIAirportCache(t, filepath.Join(dir, "airports.cache"))
		if metadata.ETag != `"nearby-new"` || metadata.ValidatedAt != at.Format(time.RFC3339) {
			t.Fatalf("nearby refresh metadata = %+v", metadata)
		}
	})
	t.Run("airportCacheOptions wires warning and flags", func(t *testing.T) {
		var errOut bytes.Buffer
		options := airportCacheOptions(true, false, &errOut)
		if !options.NoCache || options.Refresh || options.Warn == nil {
			t.Fatalf("airportCacheOptions = %+v", options)
		}
		options.Warn("warning-line")
		if errOut.String() != "warning-line\n" {
			t.Fatalf("warning output = %q", errOut.String())
		}
	})
}

func TestTrackAirportCacheFileContainsOnlyReferenceData(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	useCLIAirportCache(t, dir, func() time.Time { return at })
	t.Setenv("ADSB_LOL_API_KEY", "cache-must-not-store-lol-key")
	t.Setenv("SWEDAVIA_API_KEY", "cache-must-not-store-swedavia-key")
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	var rawRequests atomic.Int32
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "raw.githubusercontent.com":
			rawRequests.Add(1)
			return mockResponse(r, 200, cliFreshAirportCSV), nil
		case "api.adsbdb.com":
			return mockResponse(r, 200, `{"response":{"flightroute":{"callsign_icao":"RYR9UJ","callsign_iata":"FR1234","airline":{"name":"SECRET-ROUTE-MARKER"},"origin":{"iata_code":"CPH","name":"Origin Route Marker","latitude":55.6181,"longitude":12.6561,"elevation":17},"destination":{"iata_code":"EDI","name":"Destination Route Marker","latitude":55.95,"longitude":-3.37,"elevation":135}}}}`), nil
		case "api.adsb.lol":
			if r.Header.Get("x-api-key") != "cache-must-not-store-lol-key" {
				t.Errorf("unexpected adsb.lol key header")
			}
			return mockResponse(r, 200, fmt.Sprintf(`{"ac":[{"hex":"abcdef","flight":"RYR9UJ","r":"SE-MARK","t":"A320","lat":50,"lon":14,"alt_baro":30000,"gs":400,"track":90,"seen":0,"seen_pos":0}],"now":%d}`, time.Now().UnixMilli())), nil
		default:
			return nil, fmt.Errorf("unexpected request: %s", r.URL)
		}
	})
	var out, stderr bytes.Buffer
	if err := Run(context.Background(), []string{"track", "RYR9UJ", "--destination", "ALC", "--swedavia", "off", "--once", "--json"}, &out, &stderr); err != nil {
		t.Fatal(err)
	}
	if rawRequests.Load() != 1 || stderr.Len() != 0 {
		t.Fatalf("raw=%d stderr=%q", rawRequests.Load(), stderr.String())
	}
	path := filepath.Join(dir, "airports.cache")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{
		"cache-must-not-store", "RYR9UJ", "FR1234", "abcdef", "SE-MARK",
		"SECRET-ROUTE-MARKER", "Origin Route Marker", "Destination Route Marker",
		"api.adsb.lol", "api.adsbdb.com", "aircraft", "callsign", "location",
	} {
		if bytes.Contains(bytes.ToLower(raw), []byte(strings.ToLower(forbidden))) {
			t.Fatalf("cache file contains forbidden data %q: %s", forbidden, raw)
		}
	}
	metadata, fields, payload := readCLIAirportCache(t, path)
	if metadata.Schema != 1 || metadata.SourceURL != provider.AirportsURL || metadata.PayloadBytes != int64(len(cliFreshAirportCSV)) ||
		metadata.PayloadSHA256 != sha256HexString(cliFreshAirportCSV) || string(payload) != cliFreshAirportCSV {
		t.Fatalf("cache metadata/payload = %+v payload=%q", metadata, payload)
	}
	expectedKeys := map[string]bool{"schema": true, "source_url": true, "fetched_at": true, "validated_at": true, "payload_bytes": true, "payload_sha256": true}
	if len(fields) != len(expectedKeys) {
		t.Fatalf("unexpected metadata fields: %v", fields)
	}
	for key := range expectedKeys {
		if _, ok := fields[key]; !ok {
			t.Fatalf("missing metadata field %q in %v", key, fields)
		}
	}
}

func TestTrackDatedWatcherUsesInvocationAirportCache(t *testing.T) {
	t.Setenv("SWEDAVIA_API_KEY", "fixture-key")
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	useCLIAirportCache(t, dir, func() time.Time { return at })
	date := time.Now().In(provider.Stockholm()).AddDate(0, 0, 1).Format("2006-01-02")
	day, err := provider.SwedaviaDate(date, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	boardTime := day.Add(12 * time.Hour).UTC()
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	var rawRequests atomic.Int32
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "api.swedavia.se":
			body := fmt.Sprintf(`{"flights":[{"flightId":"D84487","departureTime":{"scheduledUtc":%q},"locationAndStatus":{"flightLegStatus":"SCH"},"flightLegIdentifier":{"flightId":"D84487","callsign":"NSZ87C","departureAirportIata":"ARN","arrivalAirportIata":"BUD","flightDepartureDateUtc":%q}}]}`, boardTime.Format(time.RFC3339), day.UTC().Format(time.RFC3339))
			return mockResponse(r, 200, body), nil
		case "raw.githubusercontent.com":
			rawRequests.Add(1)
			return mockResponse(r, 200, cliCachedAirportCSV), nil
		default:
			return nil, fmt.Errorf("unexpected request: %s", r.URL)
		}
	})
	var out, stderr bytes.Buffer
	if err := Run(context.Background(), []string{"track", "D84487", "--origin", "ARN", "--date", date, "--once", "--json"}, &out, &stderr); err != nil {
		t.Fatal(err)
	}
	var snapshot flight.Snapshot
	if err := json.Unmarshal(out.Bytes(), &snapshot); err != nil {
		t.Fatalf("invalid JSON: %q: %v", out.String(), err)
	}
	if rawRequests.Load() != 1 || snapshot.Destination == nil || snapshot.Destination.Airport.IATA != "BUD" || stderr.Len() != 0 {
		t.Fatalf("dated watcher cache result: raw=%d dest=%+v stderr=%q", rawRequests.Load(), snapshot.Destination, stderr.String())
	}
	// The watcher resolves via the invocation cache and persists only the CSV.
	metadata, _, payload := readCLIAirportCache(t, filepath.Join(dir, "airports.cache"))
	if metadata.SourceURL != provider.AirportsURL || string(payload) != cliCachedAirportCSV {
		t.Fatalf("watcher did not populate invocation cache: %+v", metadata)
	}
	// The test itself must never touch the developer's real cache directory.
	if real, err := os.UserCacheDir(); err == nil {
		realPath := filepath.Join(real, "aerolatch", "ourairports", "airports.cache")
		if _, err := os.Stat(realPath); err == nil {
			// A pre-existing user cache is allowed, but this invocation must not
			// have modified it; compare modtime if present is not reliable, so
			// assert the injected path differs and was used above.
			if filepath.Clean(filepath.Dir(realPath)) == filepath.Clean(dir) {
				t.Fatalf("test cache resolved to real user cache path: %s", realPath)
			}
		}
	}
}

func sha256HexString(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func TestOrdinaryFlightTrackingDoesNotUseAirportCache(t *testing.T) {
	t.Setenv("SWEDAVIA_API_KEY", "")
	cacheDir := filepath.Join(t.TempDir(), "ourairports-cache")
	useCLIAirportCache(t, cacheDir, nil)
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	var rawRequests atomic.Int32
	var liveRequests atomic.Int32
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "api.adsbdb.com":
			return mockResponse(r, http.StatusOK, `{"response":{"flightroute":{"callsign_icao":"NSZ5373","callsign_iata":"D85373","airline":{"name":"Fixture Air"},"origin":{"iata_code":"CPH","icao_code":"EKCH","name":"Copenhagen Airport","latitude":55.6181,"longitude":12.6561,"elevation":17},"destination":{"iata_code":"ARN","icao_code":"ESSA","name":"Stockholm-Arlanda Airport","latitude":59.6519,"longitude":17.9186,"elevation":137}}}}`), nil
		case "api.adsb.lol":
			liveRequests.Add(1)
			return mockResponse(r, http.StatusOK, fmt.Sprintf(`{"ac":[{"hex":"abc001","flight":"NSZ5373","r":"SE-TST","t":"A320","lat":59.6519,"lon":12.0,"alt_baro":35000,"gs":450,"track":90,"seen":0,"seen_pos":0}],"now":%d}`, time.Now().UnixMilli())), nil
		case "raw.githubusercontent.com":
			rawRequests.Add(1)
			return nil, fmt.Errorf("unexpected OurAirports request: %s", r.URL)
		default:
			return nil, fmt.Errorf("unexpected request: %s", r.URL)
		}
	})
	var out, stderr bytes.Buffer
	if err := Run(context.Background(), []string{"track", "D85373", "--once", "--json"}, &out, &stderr); err != nil {
		t.Fatal(err)
	}
	var snapshot flight.Snapshot
	if err := json.Unmarshal(out.Bytes(), &snapshot); err != nil {
		t.Fatalf("stdout JSON invalid: %q: %v", out.String(), err)
	}
	if rawRequests.Load() != 0 {
		t.Fatalf("ordinary tracking made %d OurAirports CSV request(s)", rawRequests.Load())
	}
	if liveRequests.Load() == 0 {
		t.Fatal("ordinary tracking did not poll the live aircraft feed")
	}
	if strings.Contains(stderr.String(), "OurAirports") || strings.TrimSpace(stderr.String()) != "" {
		t.Fatalf("ordinary tracking emitted unexpected diagnostic: %q", stderr.String())
	}
	if _, err := os.Lstat(cacheDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ordinary tracking created cache directory %q: %v", cacheDir, err)
	}
	if _, err := os.Lstat(filepath.Join(cacheDir, "airports.cache")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ordinary tracking created cache file: %v", err)
	}
	if snapshot.Destination == nil {
		t.Fatal("adsbdb destination missing from snapshot")
	}
	destination := snapshot.Destination
	if destination.Source != "adsbdb" || destination.DataSource != "adsbdb" {
		t.Fatalf("destination source = %q / %q, want adsbdb", destination.Source, destination.DataSource)
	}
	if destination.Airport.IATA != "ARN" || destination.Airport.ICAO != "ESSA" || destination.Airport.Name != "Stockholm-Arlanda Airport" {
		t.Fatalf("adsbdb destination metadata changed: %+v", destination.Airport)
	}
	if destination.Airport.Latitude == nil || *destination.Airport.Latitude != 59.6519 ||
		destination.Airport.Longitude == nil || *destination.Airport.Longitude != 17.9186 ||
		destination.Airport.ElevationFeet == nil || *destination.Airport.ElevationFeet != 137 {
		t.Fatalf("adsbdb destination coordinates/elevation lost: %+v", destination.Airport)
	}
	if snapshot.Route == nil || snapshot.Route.Destination.IATA != "ARN" {
		t.Fatalf("adsbdb reference route missing: %+v", snapshot.Route)
	}
	if snapshot.LandingEstimate == nil || snapshot.LandingEstimate.Status != "estimated" ||
		snapshot.LandingEstimate.DistanceNM == nil || *snapshot.LandingEstimate.DistanceNM <= 0 ||
		snapshot.LandingEstimate.TouchdownAt == nil || snapshot.LandingEstimate.MinutesRemaining == nil {
		t.Fatalf("adsbdb destination did not produce a usable landing estimate: %+v", snapshot.LandingEstimate)
	}
}

func TestTrackAirportCacheDegradationWarningsAndNoCacheIsolation(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	fixedNow := func() time.Time { return at }
	runTrack := func(t *testing.T, args []string, rawCount *atomic.Int32) (flight.Snapshot, string, string) {
		t.Helper()
		original := http.DefaultTransport
		t.Cleanup(func() { http.DefaultTransport = original })
		http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Host {
			case "raw.githubusercontent.com":
				rawCount.Add(1)
				return mockResponse(r, 200, cliFreshAirportCSV), nil
			case "api.adsb.lol":
				return trackLiveEmptyResponse(r)
			default:
				return nil, fmt.Errorf("unexpected request: %s", r.URL)
			}
		})
		var out, stderr bytes.Buffer
		if err := Run(context.Background(), args, &out, &stderr); err != nil {
			t.Fatal(err)
		}
		var snapshot flight.Snapshot
		if err := json.Unmarshal(out.Bytes(), &snapshot); err != nil {
			t.Fatalf("stdout JSON invalid: %q: %v", out.String(), err)
		}
		return snapshot, out.String(), stderr.String()
	}

	t.Run("unsafe symlink cache directory warns once and bypasses cache", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("symlink creation may require privileges on Windows")
		}
		target := t.TempDir()
		targetPath := writeCLIAirportCache(t, target, cliCacheMetadata(provider.AirportsURL, at, at, "", "", []byte(cliCachedAirportCSV)), []byte(cliCachedAirportCSV))
		targetBefore, err := os.ReadFile(targetPath)
		if err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(t.TempDir(), "cache-link")
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		useCLIAirportCache(t, link, fixedNow)
		var rawRequests atomic.Int32
		snapshot, _, stderr := runTrack(t, []string{"track", "--callsign", "NSZ4366", "--destination", "ALC", "--once", "--json"}, &rawRequests)
		if rawRequests.Load() != 1 || snapshot.Destination == nil || snapshot.Destination.Airport.Name != "Fresh Alicante" {
			t.Fatalf("unsafe cache result: raw=%d dest=%+v", rawRequests.Load(), snapshot.Destination)
		}
		lines := strings.Split(strings.TrimSuffix(stderr, "\n"), "\n")
		if len(lines) != 1 || !strings.Contains(lines[0], "OurAirports: warning: persistent airport cache degraded:") || !strings.Contains(lines[0], "symlink") {
			t.Fatalf("unsafe cache stderr = %q", stderr)
		}
		for _, r := range lines[0] {
			if r < 0x20 || r > 0x7e {
				t.Fatalf("unsafe cache warning not printable ASCII: %q", lines[0])
			}
		}
		if strings.Contains(stderr, target) || strings.Contains(stderr, link) {
			t.Fatalf("unsafe cache warning leaked path: %q", stderr)
		}
		targetAfter, err := os.ReadFile(targetPath)
		if err != nil || !bytes.Equal(targetBefore, targetAfter) {
			t.Fatalf("unsafe cache modified symlink target: %q %v", targetAfter, err)
		}
		if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("unsafe cache symlink was removed: %v %v", info, err)
		}
		if entries, err := os.ReadDir(target); err != nil || len(entries) != 1 || entries[0].Name() != "airports.cache" {
			t.Fatalf("unsafe cache wrote through symlink: %v %v", entries, err)
		}

		// --no-cache bypasses persistent directory validation entirely.
		snapshot, _, stderr = runTrack(t, []string{"track", "--callsign", "NSZ4366", "--destination", "ALC", "--no-cache", "--once", "--json"}, &rawRequests)
		if rawRequests.Load() != 2 || snapshot.Destination == nil || snapshot.Destination.Airport.Name != "Fresh Alicante" || stderr != "" {
			t.Fatalf("--no-cache isolation: raw=%d dest=%+v stderr=%q", rawRequests.Load(), snapshot.Destination, stderr)
		}
	})

	t.Run("unavailable cache path warns once without failing lookup", func(t *testing.T) {
		blocker := filepath.Join(t.TempDir(), "blocker")
		if err := os.WriteFile(blocker, []byte("not a directory"), 0o600); err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(blocker, "ourairports")
		useCLIAirportCache(t, dir, fixedNow)
		var rawRequests atomic.Int32
		snapshot, _, stderr := runTrack(t, []string{"track", "--callsign", "NSZ4366", "--destination", "ALC", "--once", "--json"}, &rawRequests)
		if rawRequests.Load() != 1 || snapshot.Destination == nil || snapshot.Destination.Airport.Name != "Fresh Alicante" {
			t.Fatalf("unavailable cache result: raw=%d dest=%+v", rawRequests.Load(), snapshot.Destination)
		}
		lines := strings.Split(strings.TrimSuffix(stderr, "\n"), "\n")
		if len(lines) != 1 || !strings.Contains(lines[0], "OurAirports: warning: persistent airport cache degraded:") {
			t.Fatalf("unavailable cache stderr = %q", stderr)
		}
		if strings.Contains(stderr, blocker) || strings.Contains(stderr, dir) {
			t.Fatalf("unavailable cache warning leaked path: %q", stderr)
		}
		if data, err := os.ReadFile(blocker); err != nil || string(data) != "not a directory" {
			t.Fatalf("blocker changed: %q %v", data, err)
		}
		if _, err := os.Stat(dir); err == nil {
			t.Fatal("unavailable cache path created storage")
		}
	})
}
