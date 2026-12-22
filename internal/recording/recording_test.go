package recording

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aerolatch/internal/flight"
)

func testMeta() Metadata {
	return Metadata{
		Provider: "ADSB.fi",
		Location: flight.Location{Name: "Stockholm", Country: "Sweden", Latitude: 59.33, Longitude: 18.07, Source: "city"},
		RadiusNM: 25,
		Interval: 10 * time.Second,
	}
}

func testSnapshot(at time.Time, hex string) flight.NearbySnapshot {
	lat, lon := 59.34, 18.08
	position := at.Add(-time.Second)
	return flight.NearbySnapshot{
		CheckedAt: at,
		Location:  testMeta().Location,
		RadiusNM:  25,
		Source:    "ADSB.fi",
		Status:    "visible",
		Aircraft: []flight.NearbyAircraft{{
			Aircraft: flight.Aircraft{
				Hex: hex, Callsign: "TEST123", Latitude: &lat, Longitude: &lon, PositionUpdated: &position,
				Navigation: &flight.NavigationIntegrity{NIC: intPtr(8), ReportType: "adsb_icao"},
			},
			DistanceNM: 0.6, BearingDegrees: 0, Direction: "N",
		}},
	}
}

func intPtr(value int) *int { return &value }

func writeRaw(t *testing.T, path string, lines ...string) {
	t.Helper()
	content := strings.Join(lines, "\n")
	if content != "" {
		content += "\n"
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func rawHeader(t *testing.T) string {
	t.Helper()
	line, err := json.Marshal(Header{
		Kind: kindHeader, Schema: Schema, CreatedAt: time.Now().UTC(), Provider: "ADSB.fi",
		Location: testMeta().Location, RadiusNM: 25, Interval: "10s",
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(line)
}

func rawSnapshot(t *testing.T, seq uint64, snapshot flight.NearbySnapshot) string {
	t.Helper()
	line, err := json.Marshal(Entry{Kind: kindSnapshot, Seq: seq, Snapshot: snapshot})
	if err != nil {
		t.Fatal(err)
	}
	return string(line)
}

func TestAppVersion(t *testing.T) {
	original := Version
	t.Cleanup(func() { Version = original })

	Version = "v9.8.7-test"
	if got := AppVersion(); got != "v9.8.7-test" {
		t.Fatalf("AppVersion() with injected Version = %q, want %q", got, "v9.8.7-test")
	}

	Version = ""
	if got := AppVersion(); got != "devel" {
		t.Fatalf("AppVersion() fallback = %q, want %q", got, "devel")
	}
}

func TestRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nearby.ndjson")
	w, err := Create(path, testMeta())
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 5, 19, 20, 0, 0, time.UTC)
	first, second := testSnapshot(start, "abc001"), testSnapshot(start.Add(10*time.Second), "abc002")
	if err := w.Write(first); err != nil {
		t.Fatal(err)
	}
	if err := w.Write(second); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if header := r.Header(); header.Schema != Schema || header.Provider != "ADSB.fi" || header.RadiusNM != 25 || header.Interval != "10s" {
		t.Fatalf("unexpected header: %+v", header)
	}
	if r.Interval() != 10*time.Second {
		t.Fatalf("unexpected parsed interval: %s", r.Interval())
	}
	for i, want := range []flight.NearbySnapshot{first, second} {
		got, err := r.Next()
		if err != nil {
			t.Fatalf("snapshot %d: %v", i, err)
		}
		if !got.CheckedAt.Equal(want.CheckedAt) || len(got.Aircraft) != 1 || got.Aircraft[0].Hex != want.Aircraft[0].Hex {
			t.Fatalf("snapshot %d mismatch: %+v", i, got)
		}
	}
	if _, err := r.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF, got %v", err)
	}
	if !r.Complete() {
		t.Fatal("clean recording not marked complete")
	}
	if len(r.Warnings()) != 0 {
		t.Fatalf("unexpected warnings: %v", r.Warnings())
	}
}

func TestCreateRefusesOverwrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nearby.ndjson")
	w, err := Create(path, testMeta())
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Create(path, testMeta()); err == nil {
		t.Fatal("overwrote an existing recording")
	}
}

func TestWriterAndReaderStripInterference(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nearby.ndjson")
	w, err := Create(path, testMeta())
	if err != nil {
		t.Fatal(err)
	}
	s := testSnapshot(time.Now().UTC(), "abc001")
	s.Interference = &flight.InterferenceAssessment{State: flight.InterferencePossible, Reason: "should not be stored"}
	if err := w.Write(s); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"interference"`) {
		t.Fatalf("derived assessment was stored: %s", raw)
	}

	// A hand-written file may still contain one; the reader must clear it.
	manual := filepath.Join(t.TempDir(), "manual.ndjson")
	writeRaw(t, manual, rawHeader(t), rawSnapshot(t, 1, s))
	r, err := Open(manual)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	got, err := r.Next()
	if err != nil {
		t.Fatal(err)
	}
	if got.Interference != nil {
		t.Fatal("reader did not clear a stored assessment")
	}
}

func TestOpenRejectsInvalidHeaders(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"empty":        "",
		"wrong kind":   `{"kind":"snapshot","schema":"aerolatch.nearby/v1"}`,
		"wrong schema": `{"kind":"header","schema":"aerolatch.nearby/v2","radius_nm":25,"interval":"10s"}`,
		"bad radius":   `{"kind":"header","schema":"aerolatch.nearby/v1","radius_nm":0,"interval":"10s"}`,
		"bad interval": `{"kind":"header","schema":"aerolatch.nearby/v1","radius_nm":25,"interval":"1s"}`,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(dir, strings.ReplaceAll(name, " ", "-")+".ndjson")
			writeRaw(t, path, content)
			if _, err := Open(path); err == nil {
				t.Fatalf("accepted invalid header: %s", content)
			}
		})
	}
}

func TestReaderRejectsUnknownKindsAndSecondHeader(t *testing.T) {
	for name, line := range map[string]string{
		"unknown": `{"kind":"bogus"}`,
		"header":  `{"kind":"header","schema":"aerolatch.nearby/v1"}`,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "bad.ndjson")
			writeRaw(t, path, rawHeader(t), line)
			r, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			if _, err := r.Next(); err == nil {
				t.Fatal("accepted invalid record")
			}
		})
	}
}

func TestReaderValidatesSequenceAndTimeOrder(t *testing.T) {
	start := time.Date(2026, 12, 5, 19, 20, 0, 0, time.UTC)
	for name, lines := range map[string][]string{
		"sequence": {rawHeader(t), rawSnapshot(t, 1, testSnapshot(start, "abc001")), rawSnapshot(t, 3, testSnapshot(start.Add(time.Second), "abc002"))},
		"time":     {rawHeader(t), rawSnapshot(t, 1, testSnapshot(start, "abc001")), rawSnapshot(t, 2, testSnapshot(start.Add(-time.Second), "abc002"))},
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
			if _, err := r.Next(); err == nil {
				t.Fatal("accepted inconsistent stream")
			}
		})
	}
}

func TestTruncatedFinalLineIsAWarning(t *testing.T) {
	start := time.Now().UTC()
	path := filepath.Join(t.TempDir(), "truncated.ndjson")
	writeRaw(t, path, rawHeader(t), rawSnapshot(t, 1, testSnapshot(start, "abc001")))
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString(`{"kind":"snapshot","seq":2,"snapshot":`); err != nil {
		t.Fatal(err)
	}
	file.Close()

	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := r.Next(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF after a truncated record, got %v", err)
	}
	if len(r.Warnings()) == 0 || r.Complete() {
		t.Fatalf("truncation not reported: warnings=%v complete=%v", r.Warnings(), r.Complete())
	}
}

func TestEmptyAndHeaderOnlyFilesAreErrors(t *testing.T) {
	empty := filepath.Join(t.TempDir(), "empty.ndjson")
	writeRaw(t, empty)
	if _, err := Open(empty); !errors.Is(err, ErrEmpty) {
		t.Fatalf("expected ErrEmpty, got %v", err)
	}

	headerOnly := filepath.Join(t.TempDir(), "header.ndjson")
	writeRaw(t, headerOnly, rawHeader(t))
	r, err := Open(headerOnly)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := r.Next(); !errors.Is(err, ErrNoSnapshots) {
		t.Fatalf("expected ErrNoSnapshots, got %v", err)
	}
}

func TestOversizedLineIsRejected(t *testing.T) {
	original := maxLine
	maxLine = 256
	t.Cleanup(func() { maxLine = original })
	path := filepath.Join(t.TempDir(), "oversized.ndjson")
	writeRaw(t, path, rawHeader(t), strings.Repeat("x", 300))
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := r.Next(); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("expected an oversized-line error, got %v", err)
	}
}

func TestIncompleteFooterAndAbort(t *testing.T) {
	start := time.Now().UTC()
	path := filepath.Join(t.TempDir(), "incomplete.ndjson")
	writeRaw(t, path, rawHeader(t), rawSnapshot(t, 1, testSnapshot(start, "abc001")),
		`{"kind":"footer","snapshots":1,"complete":false}`)
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Next(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF, got %v", err)
	}
	if r.Complete() || len(r.Warnings()) == 0 {
		t.Fatalf("incomplete footer not reported: complete=%v warnings=%v", r.Complete(), r.Warnings())
	}
	r.Close()

	aborted := filepath.Join(t.TempDir(), "aborted.ndjson")
	w, err := Create(aborted, testMeta())
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Write(testSnapshot(start, "abc001")); err != nil {
		t.Fatal(err)
	}
	w.Abort()
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(aborted)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"kind":"footer"`) {
		t.Fatal("aborted recording wrote a clean footer")
	}
}

func TestCloseIncompleteWritesIncompleteFooter(t *testing.T) {
	start := time.Now().UTC()
	path := filepath.Join(t.TempDir(), "run-error.ndjson")
	w, err := Create(path, testMeta())
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Write(testSnapshot(start, "abc001")); err != nil {
		t.Fatal(err)
	}
	if err := w.CloseIncomplete(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"kind":"footer"`) || !strings.Contains(string(raw), `"complete":false`) {
		t.Fatalf("expected an incomplete footer: %s", raw)
	}

	r, err := Open(path)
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
	if r.Complete() {
		t.Fatal("incomplete footer reported complete")
	}
	if warnings := strings.Join(r.Warnings(), " "); !strings.Contains(warnings, "incomplete") {
		t.Fatalf("missing incomplete warning: %v", r.Warnings())
	}
}

func TestWriteFailurePreventsFooter(t *testing.T) {
	for name, closeWriter := range map[string]func(*Writer) error{
		"clean":      func(w *Writer) error { return w.Close() },
		"incomplete": func(w *Writer) error { return w.CloseIncomplete() },
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "failed.ndjson")
			w, err := Create(path, testMeta())
			if err != nil {
				t.Fatal(err)
			}
			if err := w.file.Close(); err != nil {
				t.Fatal(err)
			}
			if err := w.Write(testSnapshot(time.Now().UTC(), "abc001")); err == nil {
				t.Fatal("write succeeded after the file was closed")
			}
			if err := closeWriter(w); err == nil {
				t.Fatal("close hid the write failure")
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), `"kind":"footer"`) {
				t.Fatalf("failed recording wrote a footer: %s", raw)
			}
		})
	}
}
