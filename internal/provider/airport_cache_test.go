package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"aerolatch/internal/flight"
)

const cacheAirportCSV = `ident,type,name,latitude_deg,longitude_deg,elevation_ft,gps_code,iata_code
LEAL,large_airport,"Alicante, Spain",38.2822,-0.55816,142,LEAL,ALC
EGPH,large_airport,Edinburgh,55.95,-3.37,135,EGPH,EDI
CLSD,closed,Closed Field,1,1,0,CLSD,CLS
`

type cacheTestClock struct {
	mu sync.Mutex
	at time.Time
}

func (c *cacheTestClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *cacheTestClock) Set(at time.Time) {
	c.mu.Lock()
	c.at = at
	c.mu.Unlock()
}

func testCacheMetadata(sourceURL string, fetched, validated time.Time, etag, lastModified string, payload []byte) airportCacheMetadata {
	return airportCacheMetadata{
		SchemaVersion: airportCacheSchemaVersion,
		SourceURL:     sourceURL,
		FetchedAt:     fetched.UTC().Format(time.RFC3339),
		ValidatedAt:   validated.UTC().Format(time.RFC3339),
		ETag:          etag,
		LastModified:  lastModified,
		PayloadBytes:  int64(len(payload)),
		PayloadSHA256: sha256Hex(payload),
	}
}

func writeTestCacheFile(t *testing.T, dir string, metadata airportCacheMetadata, payload []byte) string {
	t.Helper()
	path := filepath.Join(dir, airportCacheFileName)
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

func readTestCacheFile(t *testing.T, path string) (airportCacheMetadata, []byte, []byte) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	newline := bytes.IndexByte(data, '\n')
	if newline < 0 {
		t.Fatalf("cache file has no metadata newline: %q", data)
	}
	var metadata airportCacheMetadata
	if err := json.Unmarshal(data[:newline], &metadata); err != nil {
		t.Fatalf("decode metadata: %v", err)
	}
	return metadata, data[:newline], data[newline+1:]
}

func cacheTempFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		t.Fatal(err)
	}
	var paths []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), airportCacheTempPrefix) && strings.HasSuffix(entry.Name(), airportCacheTempSuffix) {
			paths = append(paths, filepath.Join(dir, entry.Name()))
		}
	}
	return paths
}

func lookupWithCache(ctx context.Context, cache *AirportCache, client *http.Client, endpoint, code string) (*flight.Airport, error) {
	return (Airports{Client: client, URL: endpoint, Cache: cache}).Lookup(ctx, code)
}

type cacheRoundTripFunc func(*http.Request) (*http.Response, error)

func (f cacheRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestAirportCacheFreshHitTTLBoundaryAndFileFormat(t *testing.T) {
	t.Setenv("COLORFGBG", "")
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	clock := &cacheTestClock{at: at}
	dir := filepath.Join(t.TempDir(), "aerolatch", "ourairports")
	var requests atomic.Int32
	var unauthorized atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("Accept") != "text/csv" || r.Header.Get("User-Agent") != "aerolatch-cli/0.1" {
			unauthorized.Store(true)
		}
		fmt.Fprint(w, cacheAirportCSV)
	}))
	defer server.Close()
	var warnings []string
	cache := NewAirportCache(AirportCacheOptions{Dir: dir, Now: clock.Now, Warn: func(message string) { warnings = append(warnings, message) }})
	airport, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "ALC")
	if err != nil {
		t.Fatal(err)
	}
	if airport.IATA != "ALC" || airport.ICAO != "LEAL" || airport.Name != "Alicante, Spain" || airport.ElevationFeet == nil || *airport.ElevationFeet != 142 {
		t.Fatalf("unexpected airport: %+v", airport)
	}
	if requests.Load() != 1 || unauthorized.Load() {
		t.Fatalf("requests=%d unauthorized=%v", requests.Load(), unauthorized.Load())
	}
	if len(warnings) != 0 {
		t.Fatalf("fresh fetch emitted warnings: %v", warnings)
	}
	path := filepath.Join(dir, airportCacheFileName)
	metadata, rawLine, payload := readTestCacheFile(t, path)
	if metadata.SchemaVersion != 1 || metadata.SourceURL != server.URL || metadata.PayloadBytes != int64(len(cacheAirportCSV)) ||
		metadata.PayloadSHA256 != sha256Hex([]byte(cacheAirportCSV)) || metadata.FetchedAt != at.Format(time.RFC3339) ||
		metadata.ValidatedAt != at.Format(time.RFC3339) || metadata.ETag != "" || metadata.LastModified != "" {
		t.Fatalf("unexpected cache metadata: %+v", metadata)
	}
	if string(payload) != cacheAirportCSV {
		t.Fatalf("cache payload changed: %q", payload)
	}
	if bytes.Contains(rawLine, []byte("aircraft")) || bytes.Contains(rawLine, []byte("callsign")) || bytes.Contains(rawLine, []byte("key")) {
		t.Fatalf("metadata contains non-reference fields: %s", rawLine)
	}
	if temp := cacheTempFiles(t, dir); len(temp) != 0 {
		t.Fatalf("temp files left: %v", temp)
	}
	if runtime.GOOS != "windows" {
		dirInfo, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if dirInfo.Mode().Perm() != 0o700 {
			t.Fatalf("cache dir mode = %o, want 700", dirInfo.Mode().Perm())
		}
		fileInfo, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if fileInfo.Mode().Perm() != 0o600 {
			t.Fatalf("cache file mode = %o, want 600", fileInfo.Mode().Perm())
		}
	}

	// Fresh hits, including immediately before the 24h boundary, make no request.
	clock.Set(at.Add(24*time.Hour - time.Nanosecond))
	second := NewAirportCache(AirportCacheOptions{Dir: dir, Now: clock.Now, Warn: func(message string) { warnings = append(warnings, message) }})
	airport, err = lookupWithCache(context.Background(), second, server.Client(), server.URL, "LEAL")
	if err != nil {
		t.Fatal(err)
	}
	if airport.IATA != "ALC" || requests.Load() != 1 || len(warnings) != 0 {
		t.Fatalf("fresh cache was not reused: %+v requests=%d warnings=%v", airport, requests.Load(), warnings)
	}

	// At 24h the cache is expired and revalidates.
	clock.Set(at.Add(24 * time.Hour))
	third := NewAirportCache(AirportCacheOptions{Dir: dir, Now: clock.Now})
	if _, err := lookupWithCache(context.Background(), third, server.Client(), server.URL, "EDI"); err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 2 {
		t.Fatalf("24h boundary did not refresh: requests=%d", requests.Load())
	}
	metadata, _, _ = readTestCacheFile(t, path)
	if metadata.ValidatedAt != clock.Now().Format(time.RFC3339) || metadata.FetchedAt != clock.Now().Format(time.RFC3339) {
		t.Fatalf("refreshed metadata timestamps = %+v", metadata)
	}
}

func TestAirportCacheConditionalHeaders304And200Replacement(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	expired := at.Add(25 * time.Hour)
	cases := []struct {
		name               string
		etag, lastModified string
		wantETagHeader     string
		wantModifiedHeader string
		status             int
		responseETag       string
		responseLastMod    string
		payload            string
	}{
		{"etag only 304", `"old-etag"`, "", `"old-etag"`, "", http.StatusNotModified, `"new-etag"`, "", ""},
		{"last-modified only 304", "", "Wed, 23 Dec 2026 12:00:00 GMT", "", "Wed, 23 Dec 2026 12:00:00 GMT", http.StatusNotModified, "", "", ""},
		{"both 304 with updated validators", `"old-etag"`, "Wed, 23 Dec 2026 12:00:00 GMT", `"old-etag"`, "Wed, 23 Dec 2026 12:00:00 GMT", http.StatusNotModified, `"new-etag"`, "Thu, 24 Dec 2026 12:00:00 GMT", ""},
		{"neither full 200", "", "", "", "", http.StatusOK, `"fresh-etag"`, "Fri, 25 Dec 2026 12:00:00 GMT", cacheAirportCSV + "LGAV,large_airport,Athens,37.9364,23.9445,308,LGAV,ATH\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			clock := &cacheTestClock{at: at}
			oldPayload := []byte(cacheAirportCSV)
			meta := testCacheMetadata("placeholder", at, at, tc.etag, tc.lastModified, oldPayload)
			// Update source URL once the server exists below; helper writes raw
			// metadata after server creation so exact URL validation is exercised.
			var requests atomic.Int32
			var gotETag, gotModified string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				gotETag = r.Header.Get("If-None-Match")
				gotModified = r.Header.Get("If-Modified-Since")
				if tc.responseETag != "" {
					w.Header().Set("ETag", tc.responseETag)
				}
				if tc.responseLastMod != "" {
					w.Header().Set("Last-Modified", tc.responseLastMod)
				}
				w.WriteHeader(tc.status)
				if tc.status == http.StatusOK {
					fmt.Fprint(w, tc.payload)
				}
			}))
			defer server.Close()
			meta.SourceURL = server.URL
			path := writeTestCacheFile(t, dir, meta, oldPayload)
			clock.Set(expired)
			cache := NewAirportCache(AirportCacheOptions{Dir: dir, Now: clock.Now})
			airport, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "ALC")
			if err != nil {
				t.Fatal(err)
			}
			if requests.Load() != 1 || gotETag != tc.wantETagHeader || gotModified != tc.wantModifiedHeader {
				t.Fatalf("conditional request = count %d etag %q modified %q; want %q/%q", requests.Load(), gotETag, gotModified, tc.wantETagHeader, tc.wantModifiedHeader)
			}
			if tc.status == http.StatusNotModified {
				if airport.IATA != "ALC" || airport.Name != "Alicante, Spain" {
					t.Fatalf("304 changed cached airport: %+v", airport)
				}
				updated, _, payload := readTestCacheFile(t, path)
				if updated.ValidatedAt != expired.Format(time.RFC3339) || updated.FetchedAt != at.Format(time.RFC3339) {
					t.Fatalf("304 timestamps = %+v", updated)
				}
				if string(payload) != cacheAirportCSV {
					t.Fatalf("304 payload changed: %q", payload)
				}
				if tc.responseETag != "" && updated.ETag != tc.responseETag {
					t.Fatalf("304 ETag = %q, want %q", updated.ETag, tc.responseETag)
				}
				if tc.responseLastMod != "" && updated.LastModified != tc.responseLastMod {
					t.Fatalf("304 Last-Modified = %q, want %q", updated.LastModified, tc.responseLastMod)
				}
				if tc.responseETag == "" && updated.ETag != tc.etag {
					t.Fatalf("304 lost existing ETag: %q", updated.ETag)
				}
				if tc.responseLastMod == "" && updated.LastModified != tc.lastModified {
					t.Fatalf("304 lost existing Last-Modified: %q", updated.LastModified)
				}
				clock.Set(expired.Add(time.Hour))
				next := NewAirportCache(AirportCacheOptions{Dir: dir, Now: clock.Now})
				if _, err := lookupWithCache(context.Background(), next, server.Client(), server.URL, "EDI"); err != nil {
					t.Fatal(err)
				}
				if requests.Load() != 1 {
					t.Fatalf("304 did not refresh validated cache: requests=%d", requests.Load())
				}
				return
			}
			if airport.IATA != "ALC" || airport.Name != "Alicante, Spain" {
				t.Fatalf("unexpected 200 airport: %+v", airport)
			}
			updated, _, payload := readTestCacheFile(t, path)
			if string(payload) != tc.payload || updated.PayloadBytes != int64(len(tc.payload)) || updated.PayloadSHA256 != sha256Hex([]byte(tc.payload)) {
				t.Fatalf("200 replacement metadata/payload mismatch: %+v", updated)
			}
			if updated.FetchedAt != expired.Format(time.RFC3339) || updated.ValidatedAt != expired.Format(time.RFC3339) ||
				updated.ETag != tc.responseETag || updated.LastModified != tc.responseLastMod {
				t.Fatalf("200 metadata = %+v", updated)
			}
			clock.Set(expired.Add(2 * time.Hour))
			next := NewAirportCache(AirportCacheOptions{Dir: dir, Now: clock.Now})
			airport, err = lookupWithCache(context.Background(), next, server.Client(), server.URL, "ATH")
			if err != nil || airport.IATA != "ATH" || requests.Load() != 1 {
				t.Fatalf("new 200 payload not reused: airport=%+v err=%v requests=%d", airport, err, requests.Load())
			}
		})
	}
}

func TestAirportCacheStaleFallbackLimitDiagnosticAndFailurePreservation(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	newServer := func(status int, body string, retryAfter string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if retryAfter != "" {
				w.Header().Set("Retry-After", retryAfter)
			}
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
		}))
	}
	t.Run("stale within seven days falls back once and preserves bytes", func(t *testing.T) {
		server := newServer(http.StatusServiceUnavailable, "down", "")
		defer server.Close()
		dir := t.TempDir()
		path := writeTestCacheFile(t, dir, testCacheMetadata(server.URL, at, at, `"etag"`, "", []byte(cacheAirportCSV)), []byte(cacheAirportCSV))
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		clock := &cacheTestClock{at: at.Add(48 * time.Hour)}
		var warnings []string
		cache := NewAirportCache(AirportCacheOptions{Dir: dir, Now: clock.Now, Warn: func(message string) { warnings = append(warnings, message) }})
		first, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "ALC")
		if err != nil || first.Name != "Alicante, Spain" {
			t.Fatalf("stale fallback failed: %+v %v", first, err)
		}
		second, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "LEAL")
		if err != nil || second.IATA != "ALC" {
			t.Fatalf("stale in-memory reuse failed: %+v %v", second, err)
		}
		if len(warnings) != 1 || !strings.Contains(warnings[0], "stale cached") || !strings.Contains(warnings[0], at.Format(time.RFC3339)) ||
			!strings.Contains(warnings[0], "HTTP 503") || strings.Contains(warnings[0], "\n") {
			t.Fatalf("stale warning = %q", warnings)
		}
		after, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(before, after) {
			t.Fatalf("failed refresh modified cache file")
		}
	})
	t.Run("exact seven day boundary may use stale data", func(t *testing.T) {
		server := newServer(http.StatusServiceUnavailable, "down", "")
		defer server.Close()
		dir := t.TempDir()
		writeTestCacheFile(t, dir, testCacheMetadata(server.URL, at, at, "", "", []byte(cacheAirportCSV)), []byte(cacheAirportCSV))
		clock := &cacheTestClock{at: at.Add(7 * 24 * time.Hour)}
		var warnings []string
		cache := NewAirportCache(AirportCacheOptions{Dir: dir, Now: clock.Now, Warn: func(message string) { warnings = append(warnings, message) }})
		if airport, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "ALC"); err != nil || airport.IATA != "ALC" {
			t.Fatalf("7d boundary fallback = %+v %v", airport, err)
		}
		if len(warnings) != 1 {
			t.Fatalf("warnings = %v", warnings)
		}
	})
	t.Run("beyond seven days returns rate-limit error without retry and no warning", func(t *testing.T) {
		var requests atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		defer server.Close()
		dir := t.TempDir()
		path := writeTestCacheFile(t, dir, testCacheMetadata(server.URL, at, at, `"etag"`, "", []byte(cacheAirportCSV)), []byte(cacheAirportCSV))
		before, _ := os.ReadFile(path)
		clock := &cacheTestClock{at: at.Add(7*24*time.Hour + time.Second)}
		var warnings []string
		cache := NewAirportCache(AirportCacheOptions{Dir: dir, Now: clock.Now, Warn: func(message string) { warnings = append(warnings, message) }})
		for i := 0; i < 2; i++ {
			_, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "ALC")
			var httpErr *HTTPError
			if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusTooManyRequests || httpErr.RetryAfter != 2*time.Minute {
				t.Fatalf("lookup %d error = %v", i, err)
			}
		}
		if requests.Load() != 1 || len(warnings) != 0 {
			t.Fatalf("requests=%d warnings=%v", requests.Load(), warnings)
		}
		after, _ := os.ReadFile(path)
		if !bytes.Equal(before, after) {
			t.Fatal("rate-limited refresh changed cache")
		}
	})
	t.Run("forced refresh failure on fresh cache uses cached data with warning", func(t *testing.T) {
		server := newServer(http.StatusBadGateway, "bad gateway", "")
		defer server.Close()
		dir := t.TempDir()
		path := writeTestCacheFile(t, dir, testCacheMetadata(server.URL, at, at, "", "", []byte(cacheAirportCSV)), []byte(cacheAirportCSV))
		before, _ := os.ReadFile(path)
		clock := &cacheTestClock{at: at.Add(time.Hour)}
		var warnings []string
		cache := NewAirportCache(AirportCacheOptions{Dir: dir, Now: clock.Now, Refresh: true, Warn: func(message string) { warnings = append(warnings, message) }})
		if airport, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "ALC"); err != nil || airport.IATA != "ALC" {
			t.Fatalf("forced refresh fallback = %+v %v", airport, err)
		}
		if len(warnings) != 1 || !strings.Contains(warnings[0], "using cached airport data") || strings.Contains(warnings[0], "stale cached") {
			t.Fatalf("forced refresh warning = %q", warnings)
		}
		after, _ := os.ReadFile(path)
		if !bytes.Equal(before, after) {
			t.Fatal("forced refresh fallback changed cache")
		}
	})
	t.Run("no warning callback is safe", func(t *testing.T) {
		server := newServer(http.StatusServiceUnavailable, "down", "")
		defer server.Close()
		dir := t.TempDir()
		writeTestCacheFile(t, dir, testCacheMetadata(server.URL, at, at, "", "", []byte(cacheAirportCSV)), []byte(cacheAirportCSV))
		cache := NewAirportCache(AirportCacheOptions{Dir: dir, Now: func() time.Time { return at.Add(48 * time.Hour) }})
		if airport, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "ALC"); err != nil || airport.IATA != "ALC" {
			t.Fatalf("fallback without warning callback = %+v %v", airport, err)
		}
	})
}

func TestAirportCacheInvalidResponsesUseStaleOrReturnRefreshError(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name        string
		status      int
		body        string
		contentType string
		wantError   string
	}{
		{"missing column", http.StatusOK, "ident,name\nLEAL,Alicante\n", "", "missing CSV column"},
		{"empty body", http.StatusOK, "", "", "read CSV header"},
		{"invalid csv", http.StatusOK, "ident,type,name,latitude_deg,longitude_deg,elevation_ft,gps_code,iata_code\nLEAL,large_airport,\"unterminated\n", "", "invalid CSV"},
		{"invalid utf8", http.StatusOK, "type,name,latitude_deg,longitude_deg,elevation_ft,gps_code,iata_code\nlarge_airport,\xff,1,2,0,LEAL,ALC\n", "", "invalid UTF-8"},
		{"oversize", http.StatusOK, strings.Repeat("x", 1024), "", "airport dataset exceeds"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			// With a valid stale cache the failure falls back to old data and preserves the file.
			dir := t.TempDir()
			path := writeTestCacheFile(t, dir, testCacheMetadata(server.URL, at, at, "", "", []byte(cacheAirportCSV)), []byte(cacheAirportCSV))
			before, _ := os.ReadFile(path)
			clock := &cacheTestClock{at: at.Add(26 * time.Hour)}
			var warnings []string
			cache := NewAirportCache(AirportCacheOptions{Dir: dir, Now: clock.Now, MaxPayloadBytes: 512, Warn: func(message string) { warnings = append(warnings, message) }})
			airport, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "ALC")
			if err != nil || airport.Name != "Alicante, Spain" || len(warnings) != 1 || requests.Load() != 1 {
				t.Fatalf("stale fallback = airport=%+v err=%v warnings=%v requests=%d", airport, err, warnings, requests.Load())
			}
			after, _ := os.ReadFile(path)
			if !bytes.Equal(before, after) {
				t.Fatal("invalid refresh overwrote prior cache")
			}

			// Without usable stale data the validation error is returned.
			noCacheDir := t.TempDir()
			clock.Set(at.Add(26 * time.Hour))
			fresh := NewAirportCache(AirportCacheOptions{Dir: noCacheDir, Now: clock.Now, MaxPayloadBytes: 512})
			_, err = lookupWithCache(context.Background(), fresh, server.Client(), server.URL, "ALC")
			if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("error = %v, want %q", err, tc.wantError)
			}
		})
	}
}

func TestAirportCacheCorruptMetadataPayloadAndFileRecovery(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	basePayload := []byte(cacheAirportCSV)
	type corruption func(t *testing.T, path, sourceURL string, payload []byte)
	writeRaw := func(t *testing.T, path string, data []byte) {
		t.Helper()
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	metaJSON := func(meta airportCacheMetadata) []byte {
		data, err := json.Marshal(meta)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	cases := []struct {
		name  string
		apply corruption
	}{
		{"malformed json", func(t *testing.T, path, _ string, _ []byte) { writeRaw(t, path, []byte("{bad\npayload")) }},
		{"empty metadata", func(t *testing.T, path, _ string, payload []byte) {
			writeRaw(t, path, append([]byte("\n"), payload...))
		}},
		{"missing newline", func(t *testing.T, path, _ string, _ []byte) { writeRaw(t, path, []byte(`{"schema":1}`)) }},
		{"unknown metadata field", func(t *testing.T, path, sourceURL string, payload []byte) {
			meta := testCacheMetadata(sourceURL, at, at, "", "", payload)
			data := append(metaJSON(meta), []byte(`{"extra":true}`)...)
			writeRaw(t, path, append(append(data, '\n'), payload...))
		}},
		{"unsupported schema", func(t *testing.T, path, sourceURL string, payload []byte) {
			meta := testCacheMetadata(sourceURL, at, at, "", "", payload)
			meta.SchemaVersion = 2
			writeRaw(t, path, append(append(metaJSON(meta), '\n'), payload...))
		}},
		{"source URL mismatch", func(t *testing.T, path, _ string, payload []byte) {
			meta := testCacheMetadata("https://example.invalid/other.csv", at, at, "", "", payload)
			writeRaw(t, path, append(append(metaJSON(meta), '\n'), payload...))
		}},
		{"payload bytes mismatch", func(t *testing.T, path, sourceURL string, payload []byte) {
			meta := testCacheMetadata(sourceURL, at, at, "", "", payload)
			meta.PayloadBytes++
			writeRaw(t, path, append(append(metaJSON(meta), '\n'), payload...))
		}},
		{"hash mismatch", func(t *testing.T, path, sourceURL string, payload []byte) {
			meta := testCacheMetadata(sourceURL, at, at, "", "", payload)
			meta.PayloadSHA256 = strings.Repeat("0", 64)
			writeRaw(t, path, append(append(metaJSON(meta), '\n'), payload...))
		}},
		{"malformed hash", func(t *testing.T, path, sourceURL string, payload []byte) {
			meta := testCacheMetadata(sourceURL, at, at, "", "", payload)
			meta.PayloadSHA256 = "not-a-hash"
			writeRaw(t, path, append(append(metaJSON(meta), '\n'), payload...))
		}},
		{"malformed timestamp", func(t *testing.T, path, sourceURL string, payload []byte) {
			meta := testCacheMetadata(sourceURL, at, at, "", "", payload)
			meta.ValidatedAt = "not-time"
			writeRaw(t, path, append(append(metaJSON(meta), '\n'), payload...))
		}},
		{"non-UTC timestamp", func(t *testing.T, path, sourceURL string, payload []byte) {
			meta := testCacheMetadata(sourceURL, at, at, "", "", payload)
			meta.ValidatedAt = at.In(time.FixedZone("CET", 3600)).Format(time.RFC3339)
			writeRaw(t, path, append(append(metaJSON(meta), '\n'), payload...))
		}},
		{"future timestamp", func(t *testing.T, path, sourceURL string, payload []byte) {
			meta := testCacheMetadata(sourceURL, at, at, "", "", payload)
			meta.ValidatedAt = at.Add(time.Hour).Format(time.RFC3339)
			writeRaw(t, path, append(append(metaJSON(meta), '\n'), payload...))
		}},
		{"validation before fetch", func(t *testing.T, path, sourceURL string, payload []byte) {
			meta := testCacheMetadata(sourceURL, at, at.Add(-time.Hour), "", "", payload)
			writeRaw(t, path, append(append(metaJSON(meta), '\n'), payload...))
		}},
		{"oversized etag", func(t *testing.T, path, sourceURL string, payload []byte) {
			meta := testCacheMetadata(sourceURL, at, at, strings.Repeat("e", 17), "", payload)
			writeRaw(t, path, append(append(metaJSON(meta), '\n'), payload...))
		}},
		{"invalid last-modified", func(t *testing.T, path, sourceURL string, payload []byte) {
			meta := testCacheMetadata(sourceURL, at, at, "", "bad\nvalue", payload)
			writeRaw(t, path, append(append(metaJSON(meta), '\n'), payload...))
		}},
		{"missing required column", func(t *testing.T, path, sourceURL string, _ []byte) {
			bad := []byte("type,name\nlarge_airport,Test\n")
			meta := testCacheMetadata(sourceURL, at, at, "", "", bad)
			writeRaw(t, path, append(append(metaJSON(meta), '\n'), bad...))
		}},
		{"malformed csv payload", func(t *testing.T, path, sourceURL string, _ []byte) {
			bad := []byte("type,name,latitude_deg,longitude_deg,elevation_ft,gps_code,iata_code\nlarge_airport,\"bad\n")
			meta := testCacheMetadata(sourceURL, at, at, "", "", bad)
			writeRaw(t, path, append(append(metaJSON(meta), '\n'), bad...))
		}},
		{"invalid utf8 payload", func(t *testing.T, path, sourceURL string, _ []byte) {
			bad := []byte("type,name,latitude_deg,longitude_deg,elevation_ft,gps_code,iata_code\nlarge_airport,\xff,1,2,0,LEAL,ALC\n")
			meta := testCacheMetadata(sourceURL, at, at, "", "", bad)
			writeRaw(t, path, append(append(metaJSON(meta), '\n'), bad...))
		}},
		{"oversized metadata header", func(t *testing.T, path, sourceURL string, payload []byte) {
			meta := testCacheMetadata(sourceURL, at, at, strings.Repeat("e", 16350), "", payload)
			writeRaw(t, path, append(append(metaJSON(meta), '\n'), payload...))
		}},
		{"metadata payload size over limit", func(t *testing.T, path, sourceURL string, payload []byte) {
			meta := testCacheMetadata(sourceURL, at, at, "", "", payload)
			meta.PayloadBytes = 600
			writeRaw(t, path, append(append(metaJSON(meta), '\n'), payload...))
		}},
		{"oversized payload after open", func(t *testing.T, path, sourceURL string, _ []byte) {
			bad := bytes.Repeat([]byte("x"), 513)
			meta := testCacheMetadata(sourceURL, at, at, "", "", bad)
			writeRaw(t, path, append(append(metaJSON(meta), '\n'), bad...))
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				fmt.Fprint(w, cacheAirportCSV)
			}))
			defer server.Close()
			dir := t.TempDir()
			path := filepath.Join(dir, airportCacheFileName)
			tc.apply(t, path, server.URL, basePayload)
			clock := &cacheTestClock{at: at}
			var warnings []string
			cache := NewAirportCache(AirportCacheOptions{Dir: dir, Now: clock.Now, MaxPayloadBytes: 512, MaxValidatorBytes: 16, Warn: func(message string) { warnings = append(warnings, message) }})
			airport, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "ALC")
			if err != nil || airport.Name != "Alicante, Spain" || requests.Load() != 1 {
				t.Fatalf("corrupt cache recovery = %+v %v requests=%d", airport, err, requests.Load())
			}
			if len(warnings) != 0 {
				t.Fatalf("corrupt cache fallback emitted warnings: %v", warnings)
			}
			updated, _, payload := readTestCacheFile(t, path)
			if string(payload) != cacheAirportCSV || updated.SchemaVersion != 1 || updated.SourceURL != server.URL {
				t.Fatalf("cache was not replaced after corruption: %+v payload=%q", updated, payload)
			}
		})
	}

	t.Run("invalid cache file removal with refresh failure", func(t *testing.T) {
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var requests atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					requests.Add(1)
					w.WriteHeader(http.StatusServiceUnavailable)
				}))
				defer server.Close()
				dir := t.TempDir()
				path := filepath.Join(dir, airportCacheFileName)
				tc.apply(t, path, server.URL, basePayload)
				var warnings []string
				cache := NewAirportCache(AirportCacheOptions{
					Dir: dir, Now: func() time.Time { return at }, MaxPayloadBytes: 512, MaxValidatorBytes: 16,
					Warn: func(message string) { warnings = append(warnings, message) },
				})
				_, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "ALC")
				if err == nil || !strings.Contains(err.Error(), "OurAirports: HTTP 503") {
					t.Fatalf("refresh failure error = %v", err)
				}
				if requests.Load() != 1 || len(warnings) != 0 {
					t.Fatalf("requests=%d warnings=%v", requests.Load(), warnings)
				}
				if _, statErr := os.Lstat(path); !errors.Is(statErr, os.ErrNotExist) {
					t.Fatalf("invalid cache file was not removed after close: %v", statErr)
				}
			})
		}
	})

	t.Run("oversized cache file is rejected before read", func(t *testing.T) {
		var requests atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			fmt.Fprint(w, cacheAirportCSV)
		}))
		defer server.Close()
		dir := t.TempDir()
		path := filepath.Join(dir, airportCacheFileName)
		if err := os.WriteFile(path, []byte(cacheAirportCSV), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(path, 2048); err != nil {
			t.Fatal(err)
		}
		cache := NewAirportCache(AirportCacheOptions{Dir: dir, Now: func() time.Time { return at }, MaxPayloadBytes: 512, MaxMetadataBytes: 64})
		if airport, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "ALC"); err != nil || airport.IATA != "ALC" || requests.Load() != 1 {
			t.Fatalf("oversized cache did not recover: %+v %v requests=%d", airport, err, requests.Load())
		}
	})

	t.Run("corrupt cache with network failure returns provider error without stale warning", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		defer server.Close()
		dir := t.TempDir()
		path := filepath.Join(dir, airportCacheFileName)
		if err := os.WriteFile(path, []byte("malformed\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		var warnings []string
		cache := NewAirportCache(AirportCacheOptions{Dir: dir, Now: func() time.Time { return at }, Warn: func(message string) { warnings = append(warnings, message) }})
		_, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "ALC")
		if err == nil || !strings.Contains(err.Error(), "OurAirports: HTTP 503") || len(warnings) != 0 {
			t.Fatalf("error=%v warnings=%v", err, warnings)
		}
		if _, statErr := os.Stat(path); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("invalid regular cache was not removed best effort: %v", statErr)
		}
	})
}

func TestAirportCacheSymlinkNonRegularAndTempSafety(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	t.Run("symlink cache path is rejected and target is untouched", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("symlink creation may require privileges on Windows")
		}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, cacheAirportCSV)
		}))
		defer server.Close()
		dir := t.TempDir()
		target := filepath.Join(t.TempDir(), "target.cache")
		targetBytes := append(append([]byte(`{"schema":1}`), '\n'), []byte("old")...)
		if err := os.WriteFile(target, targetBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, airportCacheFileName)
		if err := os.Symlink(target, path); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		requests := 0
		client := &http.Client{Transport: cacheRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			requests++
			return server.Client().Transport.RoundTrip(r)
		})}
		var warnings []string
		cache := NewAirportCache(AirportCacheOptions{Dir: dir, Now: func() time.Time { return at }, Warn: func(message string) { warnings = append(warnings, message) }})
		airport, err := lookupWithCache(context.Background(), cache, client, server.URL, "ALC")
		if err != nil || airport.IATA != "ALC" || requests != 1 {
			t.Fatalf("symlink cache path handling = %+v %v requests=%d", airport, err, requests)
		}
		if len(warnings) != 0 {
			t.Fatalf("invalid cache file recovery emitted warning: %v", warnings)
		}
		still, err := os.ReadFile(target)
		if err != nil || !bytes.Equal(still, targetBytes) {
			t.Fatalf("symlink target changed: %q %v", still, err)
		}
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			t.Fatalf("cache path was not replaced with regular file: %v %v", info, err)
		}
	})
	t.Run("non-regular cache path is rejected", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, cacheAirportCSV)
		}))
		defer server.Close()
		dir := t.TempDir()
		path := filepath.Join(dir, airportCacheFileName)
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
		var warnings []string
		cache := NewAirportCache(AirportCacheOptions{Dir: dir, Now: func() time.Time { return at }, Warn: func(message string) { warnings = append(warnings, message) }})
		airport, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "ALC")
		if err != nil || airport.IATA != "ALC" {
			t.Fatalf("non-regular cache path handling = %+v %v", airport, err)
		}
		if len(warnings) != 1 || !strings.Contains(warnings[0], "cache write failed") {
			t.Fatalf("non-regular cache path warnings = %v", warnings)
		}
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() {
			t.Fatalf("non-regular path was unexpectedly replaced: %v %v", info, err)
		}
	})
	t.Run("write rejects symlink target and symlink temp files", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("symlink creation may require privileges on Windows")
		}
		dir := t.TempDir()
		target := filepath.Join(t.TempDir(), "target.cache")
		if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, airportCacheFileName)
		if err := os.Symlink(target, path); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		cache := NewAirportCache(AirportCacheOptions{Dir: dir, Now: func() time.Time { return at }})
		metadata := testCacheMetadata("https://example.invalid/airports.csv", at, at, "", "", []byte(cacheAirportCSV))
		if err := cache.writeCache(path, metadata, []byte(cacheAirportCSV)); err == nil {
			t.Fatal("writeCache accepted symlink target")
		}
		if data, _ := os.ReadFile(target); string(data) != "keep" {
			t.Fatalf("symlink target modified: %q", data)
		}
		if temp := cacheTempFiles(t, dir); len(temp) != 0 {
			t.Fatalf("temp files left after rejected write: %v", temp)
		}
	})
	t.Run("stale temp cleanup removes only old regular cache temps", func(t *testing.T) {
		dir := t.TempDir()
		now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
		oldTemp := filepath.Join(dir, airportCacheTempPrefix+"old"+airportCacheTempSuffix)
		freshTemp := filepath.Join(dir, airportCacheTempPrefix+"fresh"+airportCacheTempSuffix)
		unrelated := filepath.Join(dir, "unrelated.tmp")
		for _, path := range []string{oldTemp, freshTemp, unrelated} {
			if err := os.WriteFile(path, []byte("temp"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		oldTime := now.Add(-25 * time.Hour)
		if err := os.Chtimes(oldTemp, oldTime, oldTime); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(unrelated, oldTime, oldTime); err != nil {
			t.Fatal(err)
		}
		var symlinkTemp string
		if runtime.GOOS != "windows" {
			target := filepath.Join(t.TempDir(), "target")
			if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
				t.Fatal(err)
			}
			symlinkTemp = filepath.Join(dir, airportCacheTempPrefix+"link"+airportCacheTempSuffix)
			if err := os.Symlink(target, symlinkTemp); err != nil {
				t.Skipf("symlink unavailable: %v", err)
			}
			if err := os.Chtimes(target, oldTime, oldTime); err != nil {
				t.Fatal(err)
			}
		}
		cache := NewAirportCache(AirportCacheOptions{Dir: dir, Now: func() time.Time { return now }})
		cache.cleanupStaleTemps(dir, now)
		if _, err := os.Stat(oldTemp); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("old temp not removed: %v", err)
		}
		if _, err := os.Stat(freshTemp); err != nil {
			t.Fatalf("fresh temp removed: %v", err)
		}
		if _, err := os.Stat(unrelated); err != nil {
			t.Fatalf("unrelated file removed: %v", err)
		}
		if symlinkTemp != "" {
			if _, err := os.Lstat(symlinkTemp); err != nil {
				t.Fatalf("symlink temp removed: %v", err)
			}
			if data, err := os.ReadFile(symlinkTemp); err != nil || string(data) != "keep" {
				t.Fatalf("symlink temp target changed: %q %v", data, err)
			}
		}
	})
}

func TestAirportCacheAtomicWriteFailureAndPermissions(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	t.Run("rename failure preserves prior cache and uses fetched dataset", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, "type,name,latitude_deg,longitude_deg,elevation_ft,gps_code,iata_code\nlarge_airport,New Alicante,38.2822,-0.55816,142,LEAL,ALC\n")
		}))
		defer server.Close()
		dir := t.TempDir()
		path := writeTestCacheFile(t, dir, testCacheMetadata(server.URL, at, at, "", "", []byte(cacheAirportCSV)), []byte(cacheAirportCSV))
		before, _ := os.ReadFile(path)
		originalRename := renameAirportCache
		renameAirportCache = func(oldpath, newpath string) error { return errors.New("rename injected failure") }
		t.Cleanup(func() { renameAirportCache = originalRename })
		clock := &cacheTestClock{at: at.Add(25 * time.Hour)}
		var warnings []string
		cache := NewAirportCache(AirportCacheOptions{Dir: dir, Now: clock.Now, Warn: func(message string) { warnings = append(warnings, message) }})
		airport, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "ALC")
		if err != nil || airport.Name != "New Alicante" {
			t.Fatalf("rename failure lost fetched data: %+v %v", airport, err)
		}
		if len(warnings) != 1 || !strings.Contains(warnings[0], "persistent airport cache degraded") || !strings.Contains(warnings[0], "cache write failed") {
			t.Fatalf("rename failure warnings = %v", warnings)
		}
		after, _ := os.ReadFile(path)
		if !bytes.Equal(before, after) {
			t.Fatal("rename failure modified prior cache")
		}
		if temp := cacheTempFiles(t, dir); len(temp) != 0 {
			t.Fatalf("temp files left after rename failure: %v", temp)
		}
	})
	t.Run("304 rewrite failure preserves prior cache", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("ETag", `"new"`)
			w.WriteHeader(http.StatusNotModified)
		}))
		defer server.Close()
		dir := t.TempDir()
		path := writeTestCacheFile(t, dir, testCacheMetadata(server.URL, at, at, `"old"`, "", []byte(cacheAirportCSV)), []byte(cacheAirportCSV))
		before, _ := os.ReadFile(path)
		originalRename := renameAirportCache
		renameAirportCache = func(oldpath, newpath string) error { return errors.New("rename injected failure") }
		t.Cleanup(func() { renameAirportCache = originalRename })
		clock := &cacheTestClock{at: at.Add(25 * time.Hour)}
		var warnings []string
		cache := NewAirportCache(AirportCacheOptions{Dir: dir, Now: clock.Now, Warn: func(message string) { warnings = append(warnings, message) }})
		airport, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "ALC")
		if err != nil || airport.IATA != "ALC" {
			t.Fatalf("304 rewrite failure lost dataset: %+v %v", airport, err)
		}
		if len(warnings) != 1 || !strings.Contains(warnings[0], "persistent airport cache degraded") || !strings.Contains(warnings[0], "cache write failed") {
			t.Fatalf("304 rewrite failure warnings = %v", warnings)
		}
		after, _ := os.ReadFile(path)
		if !bytes.Equal(before, after) {
			t.Fatal("304 rewrite failure modified prior cache")
		}
		if temp := cacheTempFiles(t, dir); len(temp) != 0 {
			t.Fatalf("temp files left after 304 rewrite failure: %v", temp)
		}
	})
	t.Run("cache directory unavailable degrades without failing lookup", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, cacheAirportCSV)
		}))
		defer server.Close()
		blocker := filepath.Join(t.TempDir(), "blocker")
		if err := os.WriteFile(blocker, []byte("not a directory"), 0o600); err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(blocker, "ourairports")
		var warnings []string
		cache := NewAirportCache(AirportCacheOptions{Dir: dir, Now: func() time.Time { return at }, Warn: func(message string) { warnings = append(warnings, message) }})
		airport, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "ALC")
		if err != nil || airport.IATA != "ALC" {
			t.Fatalf("unavailable cache dir failed lookup: %+v %v", airport, err)
		}
		if len(warnings) != 1 || !strings.Contains(warnings[0], "persistent airport cache degraded") {
			t.Fatalf("unavailable cache dir warnings = %v", warnings)
		}
		if data, err := os.ReadFile(blocker); err != nil || string(data) != "not a directory" {
			t.Fatalf("blocker file changed: %q %v", data, err)
		}
		if _, err := os.Stat(dir); err == nil {
			t.Fatal("unavailable cache path created storage")
		}
	})
	t.Run("metadata limit write failure still returns fetched data", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, cacheAirportCSV)
		}))
		defer server.Close()
		dir := t.TempDir()
		var warnings []string
		cache := NewAirportCache(AirportCacheOptions{Dir: dir, Now: func() time.Time { return at }, MaxMetadataBytes: 32, Warn: func(message string) { warnings = append(warnings, message) }})
		airport, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "ALC")
		if err != nil || airport.IATA != "ALC" {
			t.Fatalf("metadata write limit failed lookup: %+v %v", airport, err)
		}
		if len(warnings) != 1 || !strings.Contains(warnings[0], "cache write failed") {
			t.Fatalf("metadata write limit warnings = %v", warnings)
		}
		if _, err := os.Stat(filepath.Join(dir, airportCacheFileName)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("cache file unexpectedly written despite metadata limit: %v", err)
		}
	})
}

func TestAirportCacheUserCacheDirectoryDefaultsAndUnavailable(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	t.Run("default path uses user cache directory", func(t *testing.T) {
		root := t.TempDir()
		original := userCacheDir
		userCacheDir = func() (string, error) { return root, nil }
		t.Cleanup(func() { userCacheDir = original })
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, cacheAirportCSV)
		}))
		defer server.Close()
		var warnings []string
		cache := NewAirportCache(AirportCacheOptions{Now: func() time.Time { return at }, Warn: func(message string) { warnings = append(warnings, message) }})
		if _, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "ALC"); err != nil {
			t.Fatal(err)
		}
		if len(warnings) != 0 {
			t.Fatalf("default path fresh write warnings = %v", warnings)
		}
		path := filepath.Join(root, "aerolatch", "ourairports", airportCacheFileName)
		if _, _, payload := readTestCacheFile(t, path); string(payload) != cacheAirportCSV {
			t.Fatalf("default path payload = %q", payload)
		}
	})
	t.Run("unavailable user cache directory degrades to network only", func(t *testing.T) {
		root := t.TempDir()
		original := userCacheDir
		userCacheDir = func() (string, error) { return "", errors.New("no cache root") }
		t.Cleanup(func() { userCacheDir = original })
		var requests atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			fmt.Fprint(w, cacheAirportCSV)
		}))
		defer server.Close()
		var warnings []string
		cache := NewAirportCache(AirportCacheOptions{Now: func() time.Time { return at }, Warn: func(message string) { warnings = append(warnings, message) }})
		for _, code := range []string{"ALC", "EDI"} {
			if airport, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, code); err != nil || airport.IATA == "" {
				t.Fatalf("lookup %s = %+v %v", code, airport, err)
			}
		}
		if requests.Load() != 1 {
			t.Fatalf("in-memory reuse failed without user cache dir: requests=%d", requests.Load())
		}
		if len(warnings) != 1 || !strings.Contains(warnings[0], "cache directory unavailable") {
			t.Fatalf("unavailable user cache dir warnings = %v", warnings)
		}
		if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
			t.Fatalf("unavailable user cache dir created fallback files: %v %v", entries, err)
		}
	})
}

func TestAirportCacheInMemoryReuseNoCacheAndLookupSemantics(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	t.Run("one fetch and index reuse across codes and failures", func(t *testing.T) {
		var requests atomic.Int32
		var block atomic.Bool
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			if block.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			fmt.Fprint(w, cacheAirportCSV)
		}))
		defer server.Close()
		dir := t.TempDir()
		cache := NewAirportCache(AirportCacheOptions{Dir: dir, Now: func() time.Time { return at }})
		for _, tc := range []struct {
			code     string
			wantCode string
			errPart  string
		}{
			{"ALC", "ALC", ""},
			{"LEAL", "ALC", ""},
			{"EDI", "EDI", ""},
			{"EGPH", "EDI", ""},
			{"CLS", "", "not found"},
			{"CLSD", "", "not found"},
			{"XYZ", "", "not found"},
		} {
			airport, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, tc.code)
			if tc.errPart != "" {
				if err == nil || !strings.Contains(err.Error(), tc.errPart) {
					t.Fatalf("%s error = %v, want %q", tc.code, err, tc.errPart)
				}
				continue
			}
			if err != nil || airport.IATA != tc.wantCode {
				t.Fatalf("%s = %+v %v", tc.code, airport, err)
			}
		}
		if requests.Load() != 1 {
			t.Fatalf("index was refetched: requests=%d", requests.Load())
		}
		// Invalid code validation happens before any lookup/load.
		freshDir := t.TempDir()
		before := requests.Load()
		fresh := NewAirportCache(AirportCacheOptions{Dir: freshDir, Now: func() time.Time { return at }})
		for _, tc := range []struct{ code, reason string }{
			{"AB", "3 or 4 letters"},
			{"ABCDE", "3 or 4 letters"},
			{"A1C", "only letters"},
		} {
			if _, err := lookupWithCache(context.Background(), fresh, server.Client(), server.URL, tc.code); err == nil || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("invalid code %q error = %v", tc.code, err)
			}
		}
		if requests.Load() != before {
			t.Fatal("invalid code triggered network lookup")
		}
		// In-memory reuse works even if the cache file disappears and the network fails.
		if err := os.Remove(filepath.Join(dir, airportCacheFileName)); err != nil {
			t.Fatal(err)
		}
		block.Store(true)
		if airport, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "ALC"); err != nil || airport.IATA != "ALC" {
			t.Fatalf("in-memory reuse after cache deletion/network failure = %+v %v", airport, err)
		}
		if requests.Load() != 1 {
			t.Fatalf("in-memory lookup hit network: requests=%d", requests.Load())
		}
	})
	t.Run("no-cache fetches once without disk access", func(t *testing.T) {
		var requests atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			fmt.Fprint(w, cacheAirportCSV)
		}))
		defer server.Close()
		dir := t.TempDir()
		// Seed a valid fresh cache that must not be read or rewritten.
		path := writeTestCacheFile(t, dir, testCacheMetadata(server.URL, at, at, "", "", []byte(cacheAirportCSV)), []byte(cacheAirportCSV))
		before, _ := os.ReadFile(path)
		cache := NewAirportCache(AirportCacheOptions{Dir: dir, Now: func() time.Time { return at }, NoCache: true})
		for _, code := range []string{"ALC", "LEAL"} {
			if airport, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, code); err != nil || airport.IATA != "ALC" {
				t.Fatalf("%s = %+v %v", code, airport, err)
			}
		}
		if requests.Load() != 1 {
			t.Fatalf("no-cache not reused in memory: requests=%d", requests.Load())
		}
		after, _ := os.ReadFile(path)
		if !bytes.Equal(before, after) {
			t.Fatal("no-cache modified existing cache file")
		}
	})
	t.Run("duplicate invalid and unrelated bad rows preserve semantics", func(t *testing.T) {
		payload := `ident,type,name,latitude_deg,longitude_deg,elevation_ft,gps_code,iata_code,icao_code
DUP1,large_airport,First Duplicate,1,2,0,DUP1,DUP,
DUP2,large_airport,Second Duplicate,1,2,0,DUP2,DUP,
BADC,large_airport,Bad Coordinates,NaN,2,0,BADC,BAD,
BADE,large_airport,Bad Elevation,1,2,NaN,BADE,BAE,
GOOD,large_airport,Good Fallback,1,2,0,GPSX,GDX,
GOOD2,large_airport,Good Explicit ICAO,1,2,0,OTHER,GEX,ICAO
`
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, payload)
		}))
		defer server.Close()
		cache := NewAirportCache(AirportCacheOptions{Dir: t.TempDir(), Now: func() time.Time { return at }})
		if airport, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "GDX"); err != nil || airport.ICAO != "GPSX" {
			t.Fatalf("gps fallback = %+v %v", airport, err)
		}
		if airport, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "ICAO"); err != nil || airport.IATA != "GEX" || airport.ICAO != "ICAO" {
			t.Fatalf("explicit icao_code = %+v %v", airport, err)
		}
		if airport, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "GEX"); err != nil || airport.IATA != "GEX" {
			t.Fatalf("explicit ICAO row by IATA = %+v %v", airport, err)
		}
		if _, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "DUP"); err == nil || !strings.Contains(err.Error(), "ambiguous") {
			t.Fatalf("duplicate error = %v", err)
		}
		if _, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "BAD"); err == nil || !strings.Contains(err.Error(), "invalid coordinates") {
			t.Fatalf("bad coordinates error = %v", err)
		}
		if _, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "BAE"); err == nil || !strings.Contains(err.Error(), "invalid elevation") {
			t.Fatalf("bad elevation error = %v", err)
		}
	})
}

func TestAirportCacheConcurrentSingleFlightAndMultipleInstances(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	t.Run("concurrent lookups share one refresh", func(t *testing.T) {
		var requests atomic.Int32
		started := make(chan struct{}, 1)
		release := make(chan struct{})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
			fmt.Fprint(w, cacheAirportCSV)
		}))
		defer server.Close()
		dir := t.TempDir()
		cache := NewAirportCache(AirportCacheOptions{Dir: dir, Now: func() time.Time { return at }})
		codes := []string{"ALC", "LEAL", "EDI", "EGPH", "ALC", "EDI", "LEAL", "EGPH"}
		var wg sync.WaitGroup
		errs := make(chan error, len(codes))
		results := make(chan *flight.Airport, len(codes))
		for _, code := range codes {
			code := code
			wg.Add(1)
			go func() {
				defer wg.Done()
				airport, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, code)
				if err != nil {
					errs <- err
					return
				}
				results <- airport
			}()
		}
		<-started
		close(release)
		wg.Wait()
		close(errs)
		close(results)
		for err := range errs {
			t.Fatalf("concurrent lookup error: %v", err)
		}
		count := 0
		for airport := range results {
			if airport == nil || airport.IATA == "" {
				t.Fatalf("empty concurrent result: %+v", airport)
			}
			count++
		}
		if count != len(codes) || requests.Load() != 1 {
			t.Fatalf("results=%d requests=%d", count, requests.Load())
		}
	})
	t.Run("context cancellation is safe and does not poison cache", func(t *testing.T) {
		var requests atomic.Int32
		firstStarted := make(chan struct{}, 1)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			if requests.Load() == 1 {
				firstStarted <- struct{}{}
				<-r.Context().Done()
				return
			}
			fmt.Fprint(w, cacheAirportCSV)
		}))
		defer server.Close()
		dir := t.TempDir()
		cache := NewAirportCache(AirportCacheOptions{Dir: dir, Now: func() time.Time { return at }})
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, err := lookupWithCache(ctx, cache, server.Client(), server.URL, "ALC")
			done <- err
		}()
		<-firstStarted
		cancel()
		err := <-done
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled leader error = %v", err)
		}
		airport, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "ALC")
		if err != nil || airport.IATA != "ALC" || requests.Load() != 2 {
			t.Fatalf("retry after cancellation = %+v %v requests=%d", airport, err, requests.Load())
		}
	})
	t.Run("waiter cancellation does not wait for leader", func(t *testing.T) {
		started := make(chan struct{}, 1)
		release := make(chan struct{})
		var requests atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
			fmt.Fprint(w, cacheAirportCSV)
		}))
		defer server.Close()
		cache := NewAirportCache(AirportCacheOptions{Dir: t.TempDir(), Now: func() time.Time { return at }})
		leader := make(chan error, 1)
		go func() {
			_, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "ALC")
			leader <- err
		}()
		<-started
		ctx, cancel := context.WithCancel(context.Background())
		waiter := make(chan error, 1)
		go func() {
			_, err := lookupWithCache(ctx, cache, server.Client(), server.URL, "EDI")
			waiter <- err
		}()
		// Ensure waiter is blocked before cancellation.
		time.Sleep(10 * time.Millisecond)
		cancel()
		if err := <-waiter; !errors.Is(err, context.Canceled) {
			t.Fatalf("waiter error = %v", err)
		}
		close(release)
		if err := <-leader; err != nil {
			t.Fatalf("leader error = %v", err)
		}
		if requests.Load() != 1 {
			t.Fatalf("waiter cancellation triggered extra request: requests=%d", requests.Load())
		}
	})
	t.Run("multiple cache instances share persistent file atomically", func(t *testing.T) {
		var requests atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			fmt.Fprint(w, cacheAirportCSV)
		}))
		defer server.Close()
		dir := t.TempDir()
		first := NewAirportCache(AirportCacheOptions{Dir: dir, Now: func() time.Time { return at }})
		if airport, err := lookupWithCache(context.Background(), first, server.Client(), server.URL, "ALC"); err != nil || airport.IATA != "ALC" {
			t.Fatalf("first instance = %+v %v", airport, err)
		}
		second := NewAirportCache(AirportCacheOptions{Dir: dir, Now: func() time.Time { return at.Add(time.Hour) }})
		if airport, err := lookupWithCache(context.Background(), second, server.Client(), server.URL, "EDI"); err != nil || airport.IATA != "EDI" || requests.Load() != 1 {
			t.Fatalf("second instance = %+v %v requests=%d", airport, err, requests.Load())
		}
		if temp := cacheTempFiles(t, dir); len(temp) != 0 {
			t.Fatalf("temp files after multiple instances: %v", temp)
		}
	})
	t.Run("concurrent separate instances both write atomic valid files", func(t *testing.T) {
		var requests atomic.Int32
		two := make(chan struct{}, 2)
		release := make(chan struct{})
		payloads := []string{
			"type,name,latitude_deg,longitude_deg,elevation_ft,gps_code,iata_code\nlarge_airport,First,1,2,0,LEAL,ALC\n",
			"type,name,latitude_deg,longitude_deg,elevation_ft,gps_code,iata_code\nlarge_airport,Second,3,4,0,LEAL,ALC\n",
		}
		var mu sync.Mutex
		call := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			mu.Lock()
			index := call
			call++
			mu.Unlock()
			two <- struct{}{}
			<-release
			fmt.Fprint(w, payloads[index%len(payloads)])
		}))
		defer server.Close()
		dir := t.TempDir()
		cacheA := NewAirportCache(AirportCacheOptions{Dir: dir, Now: func() time.Time { return at }})
		cacheB := NewAirportCache(AirportCacheOptions{Dir: dir, Now: func() time.Time { return at }})
		var wg sync.WaitGroup
		errs := make(chan error, 2)
		names := make(chan string, 2)
		for _, cache := range []*AirportCache{cacheA, cacheB} {
			cache := cache
			wg.Add(1)
			go func() {
				defer wg.Done()
				airport, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "ALC")
				if err != nil {
					errs <- err
					return
				}
				names <- airport.Name
			}()
		}
		<-two
		<-two
		close(release)
		wg.Wait()
		close(errs)
		close(names)
		for err := range errs {
			t.Fatal(err)
		}
		got := map[string]bool{}
		for name := range names {
			got[name] = true
		}
		if !got["First"] && !got["Second"] {
			t.Fatalf("unexpected airport names: %v", got)
		}
		if temp := cacheTempFiles(t, dir); len(temp) != 0 {
			t.Fatalf("concurrent instances left temp files: %v", temp)
		}
		// Final atomic file must validate and be usable fresh without HTTP.
		requestsBefore := requests.Load()
		readBack := NewAirportCache(AirportCacheOptions{Dir: dir, Now: func() time.Time { return at.Add(time.Minute) }})
		if airport, err := lookupWithCache(context.Background(), readBack, server.Client(), server.URL, "ALC"); err != nil || airport.Name == "" || requests.Load() != requestsBefore {
			t.Fatalf("final concurrent cache invalid: %+v %v requests=%d/%d", airport, err, requests.Load(), requestsBefore)
		}
	})
}

func requireAirportSymlinkTests(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation may require privileges on Windows")
	}
}

func requireAirportPermissionTests(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission checks are not applicable on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores Unix permission bits")
	}
}

func assertAirportWarningSafe(t *testing.T, warnings []string, paths ...string) {
	t.Helper()
	for _, warning := range warnings {
		if strings.ContainsAny(warning, "\r\n") {
			t.Fatalf("warning is not single-line: %q", warning)
		}
		for _, r := range warning {
			if r < 0x20 || r > 0x7e {
				t.Fatalf("warning is not printable ASCII: %q", warning)
			}
		}
		for _, path := range paths {
			if path != "" && strings.Contains(warning, path) {
				t.Fatalf("warning leaked path %q: %q", path, warning)
			}
		}
	}
}

func TestAirportCacheDirectorySafetyAndBestEffort(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	freshCSV := strings.ReplaceAll(cacheAirportCSV, "Alicante, Spain", "Fresh Alicante")
	newServer := func(counter *atomic.Int32, body string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if counter != nil {
				counter.Add(1)
			}
			fmt.Fprint(w, body)
		}))
	}
	seedLinkedCache := func(t *testing.T, dir, sourceURL string, payload string) string {
		t.Helper()
		return writeTestCacheFile(t, dir, testCacheMetadata(sourceURL, at, at, "", "", []byte(payload)), []byte(payload))
	}

	t.Run("default aerolatch app directory symlink is rejected", func(t *testing.T) {
		requireAirportSymlinkTests(t)
		var requests atomic.Int32
		server := newServer(&requests, freshCSV)
		defer server.Close()
		root := t.TempDir()
		target := t.TempDir()
		targetCache := seedLinkedCache(t, filepath.Join(target, "ourairports"), server.URL, cacheAirportCSV)
		before, err := os.ReadFile(targetCache)
		if err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(root, "aerolatch")
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		original := userCacheDir
		userCacheDir = func() (string, error) { return root, nil }
		t.Cleanup(func() { userCacheDir = original })
		var warnings []string
		cache := NewAirportCache(AirportCacheOptions{Now: func() time.Time { return at }, Warn: func(message string) { warnings = append(warnings, message) }})
		airport, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "ALC")
		if err != nil || airport.Name != "Fresh Alicante" || requests.Load() != 1 {
			t.Fatalf("app directory symlink result = %+v %v requests=%d", airport, err, requests.Load())
		}
		if len(warnings) != 1 || !strings.Contains(warnings[0], "persistent airport cache degraded") || !strings.Contains(warnings[0], "symlink") {
			t.Fatalf("app directory symlink warnings = %v", warnings)
		}
		assertAirportWarningSafe(t, warnings, root, target, link)
		after, err := os.ReadFile(targetCache)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatalf("symlink target cache changed: %q %v", after, err)
		}
		if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("aerolatch symlink was removed or replaced: %v %v", info, err)
		}
		if _, err := os.Lstat(filepath.Join(target, "ourairports", airportCacheFileName)); err != nil {
			t.Fatalf("target cache disappeared: %v", err)
		}
	})

	t.Run("default ourairports app directory symlink is rejected", func(t *testing.T) {
		requireAirportSymlinkTests(t)
		var requests atomic.Int32
		server := newServer(&requests, freshCSV)
		defer server.Close()
		root := t.TempDir()
		base := filepath.Join(root, "aerolatch")
		if err := os.MkdirAll(base, 0o700); err != nil {
			t.Fatal(err)
		}
		target := t.TempDir()
		targetCache := seedLinkedCache(t, target, server.URL, cacheAirportCSV)
		before, err := os.ReadFile(targetCache)
		if err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(base, "ourairports")
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		original := userCacheDir
		userCacheDir = func() (string, error) { return root, nil }
		t.Cleanup(func() { userCacheDir = original })
		var warnings []string
		cache := NewAirportCache(AirportCacheOptions{Now: func() time.Time { return at }, Warn: func(message string) { warnings = append(warnings, message) }})
		airport, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "ALC")
		if err != nil || airport.Name != "Fresh Alicante" || requests.Load() != 1 {
			t.Fatalf("ourairports symlink result = %+v %v requests=%d", airport, err, requests.Load())
		}
		if len(warnings) != 1 || !strings.Contains(warnings[0], "persistent airport cache degraded") || !strings.Contains(warnings[0], "symlink") {
			t.Fatalf("ourairports symlink warnings = %v", warnings)
		}
		assertAirportWarningSafe(t, warnings, root, target, link)
		after, err := os.ReadFile(targetCache)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatalf("ourairports symlink target changed: %q %v", after, err)
		}
		if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("ourairports symlink was removed or replaced: %v %v", info, err)
		}
	})

	t.Run("explicit Dir symlink is rejected", func(t *testing.T) {
		requireAirportSymlinkTests(t)
		var requests atomic.Int32
		server := newServer(&requests, freshCSV)
		defer server.Close()
		target := t.TempDir()
		targetCache := seedLinkedCache(t, target, server.URL, cacheAirportCSV)
		before, err := os.ReadFile(targetCache)
		if err != nil {
			t.Fatal(err)
		}
		parent := t.TempDir()
		link := filepath.Join(parent, "cache-link")
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		var warnings []string
		cache := NewAirportCache(AirportCacheOptions{Dir: link, Now: func() time.Time { return at }, Warn: func(message string) { warnings = append(warnings, message) }})
		airport, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "ALC")
		if err != nil || airport.Name != "Fresh Alicante" || requests.Load() != 1 {
			t.Fatalf("explicit Dir symlink result = %+v %v requests=%d", airport, err, requests.Load())
		}
		if len(warnings) != 1 || !strings.Contains(warnings[0], "persistent airport cache degraded") || !strings.Contains(warnings[0], "symlink") {
			t.Fatalf("explicit Dir symlink warnings = %v", warnings)
		}
		assertAirportWarningSafe(t, warnings, parent, target, link)
		after, err := os.ReadFile(targetCache)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatalf("explicit Dir symlink target changed: %q %v", after, err)
		}
		if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("explicit Dir symlink was removed or replaced: %v %v", info, err)
		}
		if entries, err := os.ReadDir(target); err != nil || len(entries) != 1 || entries[0].Name() != airportCacheFileName {
			t.Fatalf("explicit Dir symlink target received new files: %v %v", entries, err)
		}
	})

	t.Run("explicit Dir non-directory is rejected", func(t *testing.T) {
		var requests atomic.Int32
		server := newServer(&requests, cacheAirportCSV)
		defer server.Close()
		dir := filepath.Join(t.TempDir(), "app-cache")
		if err := os.WriteFile(dir, []byte("keep-file"), 0o600); err != nil {
			t.Fatal(err)
		}
		var warnings []string
		cache := NewAirportCache(AirportCacheOptions{Dir: dir, Now: func() time.Time { return at }, Warn: func(message string) { warnings = append(warnings, message) }})
		airport, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "ALC")
		if err != nil || airport.IATA != "ALC" || requests.Load() != 1 {
			t.Fatalf("explicit Dir non-directory result = %+v %v requests=%d", airport, err, requests.Load())
		}
		if len(warnings) != 1 || !strings.Contains(warnings[0], "persistent airport cache degraded") || !strings.Contains(warnings[0], "not a directory") {
			t.Fatalf("explicit Dir non-directory warnings = %v", warnings)
		}
		assertAirportWarningSafe(t, warnings, dir)
		if data, err := os.ReadFile(dir); err != nil || string(data) != "keep-file" {
			t.Fatalf("explicit Dir non-directory file changed: %q %v", data, err)
		}
	})

	t.Run("symlinked user cache root is accepted", func(t *testing.T) {
		requireAirportSymlinkTests(t)
		var requests atomic.Int32
		server := newServer(&requests, cacheAirportCSV)
		defer server.Close()
		realRoot := t.TempDir()
		linkRoot := filepath.Join(t.TempDir(), "cache-root-link")
		if err := os.Symlink(realRoot, linkRoot); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		original := userCacheDir
		userCacheDir = func() (string, error) { return linkRoot, nil }
		t.Cleanup(func() { userCacheDir = original })
		var warnings []string
		cache := NewAirportCache(AirportCacheOptions{Now: func() time.Time { return at }, Warn: func(message string) { warnings = append(warnings, message) }})
		airport, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "ALC")
		if err != nil || airport.IATA != "ALC" || requests.Load() != 1 {
			t.Fatalf("symlinked root result = %+v %v requests=%d", airport, err, requests.Load())
		}
		if len(warnings) != 0 {
			t.Fatalf("symlinked root warnings = %v", warnings)
		}
		path := filepath.Join(realRoot, "aerolatch", "ourairports", airportCacheFileName)
		if _, _, payload := readTestCacheFile(t, path); string(payload) != cacheAirportCSV {
			t.Fatalf("symlinked root cache payload = %q", payload)
		}
		if info, err := os.Lstat(linkRoot); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("user cache root symlink was replaced: %v %v", info, err)
		}
		if runtime.GOOS != "windows" {
			for _, dir := range []string{filepath.Join(realRoot, "aerolatch"), filepath.Join(realRoot, "aerolatch", "ourairports")} {
				info, err := os.Stat(dir)
				if err != nil || info.Mode().Perm() != 0o700 {
					t.Fatalf("created root dir %s mode = %v %v", dir, info, err)
				}
			}
		}
		second := NewAirportCache(AirportCacheOptions{Now: func() time.Time { return at.Add(time.Hour) }, Warn: func(message string) { warnings = append(warnings, message) }})
		if airport, err := lookupWithCache(context.Background(), second, server.Client(), server.URL, "EDI"); err != nil || airport.IATA != "EDI" || requests.Load() != 1 || len(warnings) != 0 {
			t.Fatalf("symlinked root fresh reuse = %+v %v requests=%d warnings=%v", airport, err, requests.Load(), warnings)
		}
	})

	t.Run("explicit Dir symlinked ancestor is accepted", func(t *testing.T) {
		requireAirportSymlinkTests(t)
		var requests atomic.Int32
		server := newServer(&requests, cacheAirportCSV)
		defer server.Close()
		realRoot := t.TempDir()
		linkRoot := filepath.Join(t.TempDir(), "ancestor-link")
		if err := os.Symlink(realRoot, linkRoot); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		dir := filepath.Join(linkRoot, "app-cache")
		var warnings []string
		cache := NewAirportCache(AirportCacheOptions{Dir: dir, Now: func() time.Time { return at }, Warn: func(message string) { warnings = append(warnings, message) }})
		if airport, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "ALC"); err != nil || airport.IATA != "ALC" || requests.Load() != 1 {
			t.Fatalf("symlinked ancestor result = %+v %v requests=%d", airport, err, requests.Load())
		}
		if len(warnings) != 0 {
			t.Fatalf("symlinked ancestor warnings = %v", warnings)
		}
		path := filepath.Join(realRoot, "app-cache", airportCacheFileName)
		if _, _, payload := readTestCacheFile(t, path); string(payload) != cacheAirportCSV {
			t.Fatalf("symlinked ancestor cache payload = %q", payload)
		}
		if info, err := os.Lstat(linkRoot); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("ancestor symlink was replaced: %v %v", info, err)
		}
	})
}

func TestAirportCacheReadOnlyAndReadIOSafety(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	freshCSV := strings.ReplaceAll(cacheAirportCSV, "Alicante, Spain", "Fresh Alicante")

	t.Run("fresh readable cache in read-only directory is used silently", func(t *testing.T) {
		requireAirportPermissionTests(t)
		var requests atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			fmt.Fprint(w, freshCSV)
		}))
		defer server.Close()
		dir := filepath.Join(t.TempDir(), "cache")
		path := writeTestCacheFile(t, dir, testCacheMetadata(server.URL, at, at, "", "", []byte(cacheAirportCSV)), []byte(cacheAirportCSV))
		beforeFile, _ := os.ReadFile(path)
		if err := os.Chmod(dir, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
		var warnings []string
		cache := NewAirportCache(AirportCacheOptions{Dir: dir, Now: func() time.Time { return at }, Warn: func(message string) { warnings = append(warnings, message) }})
		airport, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "ALC")
		if err != nil || airport.Name != "Alicante, Spain" || requests.Load() != 0 || len(warnings) != 0 {
			t.Fatalf("read-only fresh cache = %+v %v requests=%d warnings=%v", airport, err, requests.Load(), warnings)
		}
		afterFile, _ := os.ReadFile(path)
		if !bytes.Equal(beforeFile, afterFile) {
			t.Fatal("read-only fresh cache file changed")
		}
		info, err := os.Stat(dir)
		if err != nil || info.Mode().Perm() != 0o555 {
			t.Fatalf("read-only cache dir mode changed: %v %v", info, err)
		}
	})

	t.Run("expired cache in read-only directory returns network data warns once and preserves cache", func(t *testing.T) {
		requireAirportPermissionTests(t)
		var requests atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			fmt.Fprint(w, freshCSV)
		}))
		defer server.Close()
		parent := t.TempDir()
		dir := filepath.Join(parent, "cache")
		path := writeTestCacheFile(t, dir, testCacheMetadata(server.URL, at, at, "", "", []byte(cacheAirportCSV)), []byte(cacheAirportCSV))
		before, _ := os.ReadFile(path)
		if err := os.Chmod(dir, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
		var warnings []string
		cache := NewAirportCache(AirportCacheOptions{Dir: dir, Now: func() time.Time { return at.Add(48 * time.Hour) }, Warn: func(message string) { warnings = append(warnings, message) }})
		airport, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "ALC")
		if err != nil || airport.Name != "Fresh Alicante" || requests.Load() != 1 {
			t.Fatalf("read-only expired cache = %+v %v requests=%d", airport, err, requests.Load())
		}
		if len(warnings) != 1 || !strings.Contains(warnings[0], "persistent airport cache degraded") || !strings.Contains(warnings[0], "cache write failed") {
			t.Fatalf("read-only expired warnings = %v", warnings)
		}
		assertAirportWarningSafe(t, warnings, parent, dir, path)
		after, _ := os.ReadFile(path)
		if !bytes.Equal(before, after) {
			t.Fatal("read-only expired refresh changed prior cache")
		}
		if temp := cacheTempFiles(t, dir); len(temp) != 0 {
			t.Fatalf("read-only expired refresh left temp files: %v", temp)
		}
		info, err := os.Stat(dir)
		if err != nil || info.Mode().Perm() != 0o555 {
			t.Fatalf("read-only expired dir mode changed: %v %v", info, err)
		}
		entries, err := os.ReadDir(parent)
		if err != nil || len(entries) != 1 || entries[0].Name() != "cache" {
			t.Fatalf("read-only expired refresh created fallback files: %v %v", entries, err)
		}
		// Repeated lookup in the same invocation reuses the in-memory dataset.
		if airport, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "EDI"); err != nil || airport.IATA != "EDI" || requests.Load() != 1 || len(warnings) != 1 {
			t.Fatalf("read-only in-memory reuse = %+v %v requests=%d warnings=%v", airport, err, requests.Load(), warnings)
		}
	})

	t.Run("unreadable cache file warns once and falls back to network", func(t *testing.T) {
		requireAirportPermissionTests(t)
		var requests atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			fmt.Fprint(w, freshCSV)
		}))
		defer server.Close()
		dir := filepath.Join(t.TempDir(), "cache")
		path := writeTestCacheFile(t, dir, testCacheMetadata(server.URL, at, at, "", "", []byte(cacheAirportCSV)), []byte(cacheAirportCSV))
		if err := os.Chmod(path, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
		var warnings []string
		cache := NewAirportCache(AirportCacheOptions{Dir: dir, Now: func() time.Time { return at }, Warn: func(message string) { warnings = append(warnings, message) }})
		airport, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "ALC")
		if err != nil || airport.Name != "Fresh Alicante" || requests.Load() != 1 {
			t.Fatalf("unreadable cache fallback = %+v %v requests=%d", airport, err, requests.Load())
		}
		if len(warnings) != 1 || !strings.Contains(warnings[0], "persistent airport cache degraded") || !strings.Contains(warnings[0], "cache read failed") {
			t.Fatalf("unreadable cache warnings = %v", warnings)
		}
		assertAirportWarningSafe(t, warnings, dir, path)
		if airport, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "EDI"); err != nil || airport.IATA != "EDI" || requests.Load() != 1 || len(warnings) != 1 {
			t.Fatalf("unreadable cache repeated lookup = %+v %v requests=%d warnings=%v", airport, err, requests.Load(), warnings)
		}
	})
}

func TestAirportCachePermissionsInitialAndReplacementModes(t *testing.T) {
	requireAirportPermissionTests(t)
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if requests.Load() == 1 {
			fmt.Fprint(w, cacheAirportCSV)
			return
		}
		fmt.Fprint(w, strings.ReplaceAll(cacheAirportCSV, "Alicante, Spain", "Replacement Alicante"))
	}))
	defer server.Close()
	dir := filepath.Join(t.TempDir(), "ourairports")
	first := NewAirportCache(AirportCacheOptions{Dir: dir, Now: func() time.Time { return at }})
	if airport, err := lookupWithCache(context.Background(), first, server.Client(), server.URL, "ALC"); err != nil || airport.Name != "Alicante, Spain" {
		t.Fatalf("initial fetch = %+v %v", airport, err)
	}
	path := filepath.Join(dir, airportCacheFileName)
	assertModes := func(label string) {
		t.Helper()
		dirInfo, err := os.Stat(dir)
		if err != nil || dirInfo.Mode().Perm() != 0o700 {
			t.Fatalf("%s dir mode = %v %v", label, dirInfo, err)
		}
		fileInfo, err := os.Stat(path)
		if err != nil || fileInfo.Mode().Perm() != 0o600 {
			t.Fatalf("%s file mode = %v %v", label, fileInfo, err)
		}
	}
	assertModes("initial")
	replacement := NewAirportCache(AirportCacheOptions{Dir: dir, Now: func() time.Time { return at.Add(25 * time.Hour) }})
	if airport, err := lookupWithCache(context.Background(), replacement, server.Client(), server.URL, "ALC"); err != nil || airport.Name != "Replacement Alicante" {
		t.Fatalf("replacement fetch = %+v %v", airport, err)
	}
	if requests.Load() != 2 {
		t.Fatalf("replacement requests = %d", requests.Load())
	}
	assertModes("replacement")
	if temp := cacheTempFiles(t, dir); len(temp) != 0 {
		t.Fatalf("replacement left temp files: %v", temp)
	}
}

func TestAirportCacheErrorBranchesAndHelpers(t *testing.T) {
	at := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	t.Run("injected TTL and stale limit options", func(t *testing.T) {
		var requests atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			if requests.Load() == 1 {
				fmt.Fprint(w, cacheAirportCSV)
				return
			}
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		defer server.Close()
		dir := t.TempDir()
		clock := &cacheTestClock{at: at}
		first := NewAirportCache(AirportCacheOptions{Dir: dir, Now: clock.Now, TTL: time.Hour, StaleLimit: 2 * time.Hour})
		if _, err := lookupWithCache(context.Background(), first, server.Client(), server.URL, "ALC"); err != nil {
			t.Fatal(err)
		}
		clock.Set(at.Add(30 * time.Minute))
		fresh := NewAirportCache(AirportCacheOptions{Dir: dir, Now: clock.Now, TTL: time.Hour, StaleLimit: 2 * time.Hour})
		if _, err := lookupWithCache(context.Background(), fresh, server.Client(), server.URL, "ALC"); err != nil || requests.Load() != 1 {
			t.Fatalf("custom fresh TTL hit: requests=%d err=%v", requests.Load(), err)
		}
		clock.Set(at.Add(2 * time.Hour))
		var warnings []string
		stale := NewAirportCache(AirportCacheOptions{Dir: dir, Now: clock.Now, TTL: time.Hour, StaleLimit: 2 * time.Hour, Warn: func(message string) { warnings = append(warnings, message) }})
		if airport, err := lookupWithCache(context.Background(), stale, server.Client(), server.URL, "ALC"); err != nil || airport.IATA != "ALC" || requests.Load() != 2 || len(warnings) != 1 {
			t.Fatalf("custom stale limit fallback: airport=%+v err=%v requests=%d warnings=%v", airport, err, requests.Load(), warnings)
		}
		clock.Set(at.Add(2*time.Hour + time.Second))
		expired := NewAirportCache(AirportCacheOptions{Dir: dir, Now: clock.Now, TTL: time.Hour, StaleLimit: 2 * time.Hour})
		if _, err := lookupWithCache(context.Background(), expired, server.Client(), server.URL, "ALC"); err == nil {
			t.Fatal("stale limit beyond configured window did not fail")
		}
	})
	t.Run("canceled context before cached lookup", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, cacheAirportCSV)
		}))
		defer server.Close()
		cache := NewAirportCache(AirportCacheOptions{Dir: t.TempDir(), Now: func() time.Time { return at }})
		if _, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "ALC"); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := lookupWithCache(ctx, cache, server.Client(), server.URL, "ALC"); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled cached lookup error = %v", err)
		}
	})
	t.Run("new request error", func(t *testing.T) {
		cache := NewAirportCache(AirportCacheOptions{Dir: t.TempDir(), Now: func() time.Time { return at }})
		if _, err := lookupWithCache(context.Background(), cache, http.DefaultClient, "http://example.com/\n", "ALC"); err == nil {
			t.Fatal("expected invalid endpoint request error")
		}
	})
	t.Run("transport errors are memoized without retry", func(t *testing.T) {
		var calls atomic.Int32
		client := &http.Client{Transport: cacheRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls.Add(1)
			return nil, errors.New("network down")
		})}
		cache := NewAirportCache(AirportCacheOptions{Dir: t.TempDir(), Now: func() time.Time { return at }})
		for i := 0; i < 2; i++ {
			_, err := lookupWithCache(context.Background(), cache, client, "https://example.invalid/airports.csv", "ALC")
			if err == nil || !strings.Contains(err.Error(), "OurAirports:") {
				t.Fatalf("lookup %d error = %v", i, err)
			}
		}
		if calls.Load() != 1 {
			t.Fatalf("transport failure was retried: calls=%d", calls.Load())
		}
	})
	t.Run("304 without cache returns HTTP error", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotModified)
		}))
		defer server.Close()
		cache := NewAirportCache(AirportCacheOptions{Dir: t.TempDir(), Now: func() time.Time { return at }})
		_, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "ALC")
		var httpErr *HTTPError
		if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusNotModified {
			t.Fatalf("304 without cache error = %v", err)
		}
	})
	t.Run("body read error returns wrapped error", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		defer server.Close()
		client := &http.Client{Transport: cacheRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Body: errorReadCloser{}, Header: make(http.Header), Request: r}, nil
		})}
		cache := NewAirportCache(AirportCacheOptions{Dir: t.TempDir(), Now: func() time.Time { return at }})
		_, err := lookupWithCache(context.Background(), cache, client, "https://example.invalid/airports.csv", "ALC")
		if err == nil || !strings.Contains(err.Error(), "OurAirports: read response") {
			t.Fatalf("read error = %v", err)
		}
	})
	t.Run("429 retry-after preserved without retry", func(t *testing.T) {
		var requests atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		defer server.Close()
		cache := NewAirportCache(AirportCacheOptions{Dir: t.TempDir(), Now: func() time.Time { return at }})
		for i := 0; i < 2; i++ {
			_, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "ALC")
			var httpErr *HTTPError
			if !errors.As(err, &httpErr) || httpErr.RetryAfter != 30*time.Second || httpErr.StatusCode != http.StatusTooManyRequests {
				t.Fatalf("429 attempt %d error = %v", i, err)
			}
		}
		if requests.Load() != 1 {
			t.Fatalf("429 retried: requests=%d", requests.Load())
		}
	})
	t.Run("oversized validator headers are ignored", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("ETag", strings.Repeat("x", 40))
			w.Header().Set("Last-Modified", "Wed, 23 Dec 2026 12:00:00 GMT")
			fmt.Fprint(w, cacheAirportCSV)
		}))
		defer server.Close()
		dir := t.TempDir()
		cache := NewAirportCache(AirportCacheOptions{Dir: dir, Now: func() time.Time { return at }, MaxValidatorBytes: 32})
		if _, err := lookupWithCache(context.Background(), cache, server.Client(), server.URL, "ALC"); err != nil {
			t.Fatal(err)
		}
		metadata, _, _ := readTestCacheFile(t, filepath.Join(dir, airportCacheFileName))
		if metadata.ETag != "" || metadata.LastModified != "Wed, 23 Dec 2026 12:00:00 GMT" {
			t.Fatalf("validator cap metadata = %+v", metadata)
		}
	})
	t.Run("warning sanitization is ASCII safe single line", func(t *testing.T) {
		err := errors.New("bad\x1b[31m value\nnext\tline café " + strings.Repeat("z", 400))
		message := sanitizeAirportWarning(err)
		if message == "" || strings.ContainsAny(message, "\n\r\t\x1b") || len(message) > 243 {
			t.Fatalf("sanitized warning = %q", message)
		}
		for _, r := range message {
			if r > 0x7e || r < 0x20 {
				t.Fatalf("warning is not printable ASCII: %q", message)
			}
		}
		if sanitizeAirportWarning(nil) == "" {
			t.Fatal("nil error warning empty")
		}
	})
	t.Run("nil client uses default client", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, cacheAirportCSV)
		}))
		defer server.Close()
		cache := NewAirportCache(AirportCacheOptions{Dir: t.TempDir(), Now: func() time.Time { return at }})
		if airport, err := lookupWithCache(context.Background(), cache, nil, server.URL, "ALC"); err != nil || airport.IATA != "ALC" {
			t.Fatalf("nil client lookup = %+v %v", airport, err)
		}
	})
	t.Run("negative limits normalized", func(t *testing.T) {
		cache := NewAirportCache(AirportCacheOptions{Dir: t.TempDir(), Now: func() time.Time { return at }, TTL: -time.Hour, StaleLimit: -time.Hour, MaxPayloadBytes: -1, MaxMetadataBytes: -1, MaxValidatorBytes: -1})
		if cache.ttl != airportCacheDefaultTTL || cache.staleLimit != airportCacheDefaultStale || cache.maxPayload != airportCacheDefaultMaxBytes ||
			cache.maxMetadata != airportCacheDefaultMetadata || cache.maxValidator != airportCacheDefaultValidator {
			t.Fatalf("defaults not applied: %+v", cache)
		}
	})
}

type errorReadCloser struct{}

func (errorReadCloser) Read([]byte) (int, error) { return 0, errors.New("read failed") }
func (errorReadCloser) Close() error             { return nil }
