package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"aerolatch/internal/dashboard"
	"aerolatch/internal/flight"
	"aerolatch/internal/recording"

	"github.com/charmbracelet/x/ansi"
)

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

func waitForOutput(t *testing.T, buffer *syncBuffer, text string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if strings.Contains(ansi.Strip(buffer.String()), text) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %q in output:\n%s", text, ansi.Strip(buffer.String()))
		}
		time.Sleep(5 * time.Millisecond)
	}
}

type fakeTrackWriter struct {
	mu                   sync.Mutex
	writes               []flight.Snapshot
	writeErr             error
	closeErr             error
	closeIncompleteErr   error
	writeCalls           int
	closeCalls           int
	closeIncompleteCalls int
	closed               bool
}

func (w *fakeTrackWriter) Write(snapshot flight.Snapshot) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.writeCalls++
	if w.closed {
		return errors.New("recording is closed")
	}
	if w.writeErr != nil {
		return w.writeErr
	}
	w.writes = append(w.writes, snapshot)
	return nil
}

func (w *fakeTrackWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closeCalls++
	w.closed = true
	return w.closeErr
}

func (w *fakeTrackWriter) CloseIncomplete() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closeIncompleteCalls++
	w.closed = true
	return w.closeIncompleteErr
}

func (w *fakeTrackWriter) counts() (writes, complete, incomplete int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.writeCalls, w.closeCalls, w.closeIncompleteCalls
}

func interactiveSnapshot(at time.Time, callsign string) flight.Snapshot {
	lat, lon := 59.33, 18.07
	fix := at.Add(-time.Second)
	return flight.Snapshot{
		CheckedAt: at, Query: "D85373", Callsign: callsign, Source: "ADSB.fi", Status: "visible",
		Aircraft: []flight.Aircraft{{Hex: "abc001", Callsign: callsign, Registration: "SE-TST", Latitude: &lat, Longitude: &lon, AltitudeFeet: floatValue(8000), PositionUpdated: &fix, LastContact: &fix}},
		Tracking: &flight.TrackingInfo{Lookup: flight.Target{Kind: flight.ByCallsign, Value: callsign}, LockedHex: "abc001", FlightState: "tracking", Reason: "fixture"},
	}
}

func TestDefaultTrackRecordingFilename(t *testing.T) {
	for _, tc := range []struct {
		query string
		want  string
		ok    bool
	}{
		{"D85373", "D85373.ndjson", true},
		{"abc001", "abc001.ndjson", true},
		{"SE-RTG", "SE-RTG.ndjson", true},
		{"D 85373", "D_85373.ndjson", true},
		{"a:b?c", "a_b_c.ndjson", true},
		{"", "", false},
		{"   ", "", false},
		{".", "", false},
		{"..", "", false},
		{".hidden", "", false},
		{"../flight", "", false},
		{"dir/flight", "", false},
		{`dir\flight`, "", false},
		{"a\x00b", "", false},
		{"a\x01b", "", false},
		{"???", "", false},
	} {
		t.Run(fmt.Sprintf("%q", tc.query), func(t *testing.T) {
			got, err := defaultTrackRecordingFilename(tc.query)
			if tc.ok {
				if err != nil || got != tc.want {
					t.Fatalf("defaultTrackRecordingFilename(%q) = %q, %v; want %q", tc.query, got, err, tc.want)
				}
				if filepath.Base(got) != got || strings.ContainsAny(got, `/\`) || got == "." || got == ".." {
					t.Fatalf("unsafe filename component: %q", got)
				}
				return
			}
			if err == nil || got != "" {
				t.Fatalf("defaultTrackRecordingFilename(%q) = %q, %v; want error", tc.query, got, err)
			}
		})
	}
}

func TestInteractiveTrackRecorderRealFileMetadataSeedToggleCollision(t *testing.T) {
	dir := t.TempDir()
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(old)

	metadata := trackRecordingMetadata("ADSB.fi", 30*time.Second, "D85373", "TEST123",
		flight.Target{Kind: flight.ByCallsign, Value: "TEST123"})
	recorder := newInteractiveTrackRecorder(metadata)
	if status := recorder.Status(); status.Active || status.Faulted || status.Filename != "D85373.ndjson" {
		t.Fatalf("initial status = %+v", status)
	}
	at := time.Now().UTC()
	first := interactiveSnapshot(at, "TEST123")
	second := interactiveSnapshot(at.Add(time.Second), "NEXT456")
	status, err := recorder.Toggle(first, true)
	if err != nil || !status.Active || status.Filename != "D85373.ndjson" || status.Faulted {
		t.Fatalf("start status=%+v err=%v", status, err)
	}
	if err := recorder.Write(second); err != nil {
		t.Fatal(err)
	}
	status, err = recorder.Toggle(second, false)
	if err != nil || status.Active || status.Filename != "D85373.ndjson" {
		t.Fatalf("stop status=%+v err=%v", status, err)
	}
	if err := recorder.Write(second); err == nil || !strings.Contains(err.Error(), "not active") {
		t.Fatalf("write after stop error = %v", err)
	}
	path := filepath.Join(dir, "D85373.ndjson")
	beforeCollision, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	reader, err := recording.OpenTrack(path)
	if err != nil {
		t.Fatal(err)
	}
	header := reader.Header()
	if header.Schema != recording.TrackSchema || header.Provider != "ADSB.fi" || header.Interval != "30s" ||
		header.Query != "D85373" || header.Callsign != "TEST123" || header.Lookup == nil ||
		header.Lookup.Kind != flight.ByCallsign || header.Lookup.Value != "TEST123" {
		t.Fatalf("unexpected track header: %+v", header)
	}
	for i, want := range []flight.Snapshot{first, second} {
		got, err := reader.Next()
		if err != nil {
			t.Fatalf("snapshot %d: %v", i+1, err)
		}
		gotJSON, _ := json.Marshal(got)
		wantJSON, _ := json.Marshal(want)
		if string(gotJSON) != string(wantJSON) {
			t.Fatalf("snapshot %d changed:\n got %s\nwant %s", i+1, gotJSON, wantJSON)
		}
	}
	if _, err := reader.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF, got %v", err)
	}
	if !reader.Complete() || len(reader.Warnings()) != 0 {
		t.Fatalf("recording incomplete: complete=%v warnings=%v", reader.Complete(), reader.Warnings())
	}
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}

	status, err = recorder.Toggle(first, true)
	if err == nil || !strings.Contains(err.Error(), "D85373.ndjson") || status.Active || status.Faulted {
		t.Fatalf("collision toggle status=%+v err=%v", status, err)
	}
	afterCollision, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(beforeCollision, afterCollision) {
		t.Fatal("failed restart overwrote or changed existing recording")
	}
}

func TestInteractiveTrackRecorderFailuresAndFinalize(t *testing.T) {
	metadata := trackRecordingMetadata("ADSB.fi", 30*time.Second, "D85373", "TEST123", flight.Target{Kind: flight.ByCallsign, Value: "TEST123"})
	snapshot := interactiveSnapshot(time.Now().UTC(), "TEST123")

	t.Run("invalid default filename fails start without fault", func(t *testing.T) {
		recorder := newInteractiveTrackRecorder(trackRecordingMetadata("ADSB.fi", time.Second, "../escape", "", flight.Target{}))
		called := false
		recorder.create = func(string, recording.TrackMetadata) (trackRecordingWriter, error) {
			called = true
			return &fakeTrackWriter{}, nil
		}
		status, err := recorder.Toggle(snapshot, true)
		if err == nil || called || status.Active || status.Faulted {
			t.Fatalf("invalid filename status=%+v called=%v err=%v", status, called, err)
		}
		rootErr := errors.New("invalid detail hex")
		invalid := newInvalidInteractiveTrackRecorder(metadata, rootErr)
		status, err = invalid.Toggle(snapshot, true)
		if !errors.Is(err, rootErr) || status.Filename != "" || status.Active || status.Faulted {
			t.Fatalf("invalid detail recorder status=%+v err=%v", status, err)
		}
	})

	t.Run("create failure keeps retry possible", func(t *testing.T) {
		recorder := newInteractiveTrackRecorder(metadata)
		attempts := 0
		writer := &fakeTrackWriter{}
		recorder.create = func(string, recording.TrackMetadata) (trackRecordingWriter, error) {
			attempts++
			if attempts == 1 {
				return nil, errors.New("file exists")
			}
			return writer, nil
		}
		status, err := recorder.Toggle(snapshot, false)
		if err == nil || status.Active || status.Faulted || !strings.Contains(err.Error(), "file exists") {
			t.Fatalf("create failure status=%+v err=%v", status, err)
		}
		status, err = recorder.Toggle(snapshot, false)
		if err != nil || !status.Active || status.Faulted || attempts != 2 {
			t.Fatalf("retry status=%+v attempts=%d err=%v", status, attempts, err)
		}
	})

	t.Run("seed write failure joins distinct close error", func(t *testing.T) {
		recorder := newInteractiveTrackRecorder(metadata)
		writeErr := errors.New("seed write failed")
		closeErr := errors.New("seed close failed")
		writer := &fakeTrackWriter{writeErr: writeErr, closeIncompleteErr: closeErr}
		recorder.create = func(string, recording.TrackMetadata) (trackRecordingWriter, error) { return writer, nil }
		status, err := recorder.Toggle(snapshot, true)
		if err == nil || status.Active || !status.Faulted || !errors.Is(err, writeErr) || !errors.Is(err, closeErr) {
			t.Fatalf("seed failure join status=%+v err=%v", status, err)
		}
		if _, complete, incomplete := writer.counts(); complete != 0 || incomplete != 1 {
			t.Fatalf("seed close calls=%d/%d", complete, incomplete)
		}
	})

	t.Run("seed write failure closes incomplete once and stays faulted", func(t *testing.T) {
		recorder := newInteractiveTrackRecorder(metadata)
		writer := &fakeTrackWriter{writeErr: errors.New("seed write failed")}
		writer.closeIncompleteErr = writer.writeErr
		createCalls := 0
		recorder.create = func(string, recording.TrackMetadata) (trackRecordingWriter, error) {
			createCalls++
			return writer, nil
		}
		status, err := recorder.Toggle(snapshot, true)
		if err == nil || status.Active || !status.Faulted || !strings.Contains(err.Error(), "seed write failed") {
			t.Fatalf("seed failure status=%+v err=%v", status, err)
		}
		writes, complete, incomplete := writer.counts()
		if writes != 1 || complete != 0 || incomplete != 1 || createCalls != 1 {
			t.Fatalf("seed failure calls writes=%d complete=%d incomplete=%d creates=%d", writes, complete, incomplete, createCalls)
		}
		if _, retryErr := recorder.Toggle(snapshot, true); !errors.Is(retryErr, writer.writeErr) || createCalls != 1 {
			t.Fatalf("faulted recorder retried create: %v creates=%d", retryErr, createCalls)
		}
		if closeErr := recorder.CloseIncomplete(); !errors.Is(closeErr, writer.writeErr) {
			t.Fatalf("repeated close lost error: %v", closeErr)
		}
		_, complete, incomplete = writer.counts()
		if complete != 0 || incomplete != 1 {
			t.Fatalf("repeated close called writer: complete=%d incomplete=%d", complete, incomplete)
		}
	})

	t.Run("active write failure is terminal and closes incomplete once", func(t *testing.T) {
		recorder := newInteractiveTrackRecorder(metadata)
		writer := &fakeTrackWriter{}
		recorder.create = func(string, recording.TrackMetadata) (trackRecordingWriter, error) { return writer, nil }
		if _, err := recorder.Toggle(snapshot, false); err != nil {
			t.Fatal(err)
		}
		writer.mu.Lock()
		writer.writeErr = errors.New("disk full")
		writer.mu.Unlock()
		if err := recorder.Write(snapshot); err == nil || !strings.Contains(err.Error(), "disk full") {
			t.Fatalf("write error lost: %v", err)
		}
		status := recorder.Status()
		if status.Active || !status.Faulted {
			t.Fatalf("write failure status=%+v", status)
		}
		writer.mu.Lock()
		writer.closeIncompleteErr = writer.writeErr
		writer.mu.Unlock()
		if err := recorder.CloseIncomplete(); err == nil {
			t.Fatal("close incomplete lost write error")
		}
		if _, complete, incomplete := writer.counts(); complete != 0 || incomplete != 1 {
			t.Fatalf("write failure close calls=%d/%d", complete, incomplete)
		}
		if again := recorder.Write(snapshot); !errors.Is(again, writer.writeErr) {
			t.Fatalf("write after fault lost terminal error: %v", again)
		}
	})

	t.Run("stop close failure is terminal and closes complete once", func(t *testing.T) {
		recorder := newInteractiveTrackRecorder(metadata)
		writer := &fakeTrackWriter{closeErr: errors.New("close failed")}
		recorder.create = func(string, recording.TrackMetadata) (trackRecordingWriter, error) { return writer, nil }
		if _, err := recorder.Toggle(snapshot, false); err != nil {
			t.Fatal(err)
		}
		status, err := recorder.Toggle(snapshot, false)
		if err == nil || status.Active || !status.Faulted || !strings.Contains(err.Error(), "close failed") {
			t.Fatalf("stop close status=%+v err=%v", status, err)
		}
		if err := recorder.CloseIncomplete(); !errors.Is(err, writer.closeErr) {
			t.Fatalf("repeated close lost error: %v", err)
		}
		if _, complete, incomplete := writer.counts(); complete != 1 || incomplete != 0 {
			t.Fatalf("stop close calls=%d/%d", complete, incomplete)
		}
	})

	for _, tc := range []struct {
		name       string
		runErr     error
		writerErr  error
		wantErr    error
		wantMethod string
	}{
		{"finalize nil completes", nil, nil, nil, "complete"},
		{"finalize cancellation completes", context.Canceled, nil, context.Canceled, "complete"},
		{"finalize fatal closes incomplete", errors.New("fatal"), nil, nil, "incomplete"},
		{"finalize close error surfaces", nil, errors.New("close error"), nil, "complete"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := newInteractiveTrackRecorder(metadata)
			writer := &fakeTrackWriter{closeErr: tc.writerErr, closeIncompleteErr: tc.writerErr}
			recorder.create = func(string, recording.TrackMetadata) (trackRecordingWriter, error) { return writer, nil }
			if _, err := recorder.Toggle(snapshot, false); err != nil {
				t.Fatal(err)
			}
			got := recorder.finalize(tc.runErr)
			if tc.wantErr != nil && !errors.Is(got, tc.wantErr) {
				t.Fatalf("finalize error = %v, want %v", got, tc.wantErr)
			}
			if tc.writerErr != nil && !errors.Is(got, tc.writerErr) {
				t.Fatalf("finalize lost close error: %v", got)
			}
			if tc.name == "finalize fatal closes incomplete" && !strings.Contains(fmt.Sprint(got), "fatal") {
				t.Fatalf("finalize lost run error: %v", got)
			}
			_, complete, incomplete := writer.counts()
			if tc.wantMethod == "complete" && (complete != 1 || incomplete != 0) {
				t.Fatalf("finalize close calls = %d/%d", complete, incomplete)
			}
			if tc.wantMethod == "incomplete" && (complete != 0 || incomplete != 1) {
				t.Fatalf("finalize close calls = %d/%d", complete, incomplete)
			}
			if again := recorder.finalize(tc.runErr); again == nil && tc.writerErr != nil {
				t.Fatalf("repeated finalize lost close error: %v", again)
			}
			_, completeAfter, incompleteAfter := writer.counts()
			if completeAfter != complete || incompleteAfter != incomplete {
				t.Fatalf("repeated finalize closed again: %d/%d vs %d/%d", completeAfter, incompleteAfter, complete, incomplete)
			}
		})
	}
	t.Run("finalize never-started returns run error", func(t *testing.T) {
		recorder := newInteractiveTrackRecorder(metadata)
		runErr := errors.New("setup failed")
		if got := recorder.finalize(runErr); !errors.Is(got, runErr) {
			t.Fatalf("never-started finalize = %v", got)
		}
	})
	t.Run("finalize already closed combines distinct errors", func(t *testing.T) {
		closeErr := errors.New("close failed")
		recorder := newInteractiveTrackRecorder(metadata)
		writer := &fakeTrackWriter{closeErr: closeErr}
		recorder.create = func(string, recording.TrackMetadata) (trackRecordingWriter, error) { return writer, nil }
		if _, err := recorder.Toggle(snapshot, false); err != nil {
			t.Fatal(err)
		}
		if _, err := recorder.Toggle(snapshot, false); !errors.Is(err, closeErr) {
			t.Fatalf("stop close error = %v", err)
		}
		if got := recorder.finalize(context.Canceled); !errors.Is(got, closeErr) || errors.Is(got, context.Canceled) {
			t.Fatalf("closed cancellation finalize = %v", got)
		}
		fatal := errors.New("later failure")
		if got := recorder.finalize(fatal); !errors.Is(got, fatal) || !errors.Is(got, closeErr) {
			t.Fatalf("closed fatal finalize = %v", got)
		}
		if got := recorder.finalize(closeErr); !errors.Is(got, closeErr) {
			t.Fatalf("closed matching finalize = %v", got)
		}
		if _, complete, incomplete := writer.counts(); complete != 1 || incomplete != 0 {
			t.Fatalf("closed finalize repeated close calls=%d/%d", complete, incomplete)
		}
	})
	t.Run("finalize fatal joins incomplete close error", func(t *testing.T) {
		closeErr := errors.New("incomplete close failed")
		fatal := errors.New("tracking failed")
		recorder := newInteractiveTrackRecorder(metadata)
		writer := &fakeTrackWriter{closeIncompleteErr: closeErr}
		recorder.create = func(string, recording.TrackMetadata) (trackRecordingWriter, error) { return writer, nil }
		if _, err := recorder.Toggle(snapshot, false); err != nil {
			t.Fatal(err)
		}
		got := recorder.finalize(fatal)
		if !errors.Is(got, fatal) || !errors.Is(got, closeErr) {
			t.Fatalf("fatal finalize join = %v", got)
		}
	})
	t.Run("finalize matching close error not duplicated", func(t *testing.T) {
		fatal := errors.New("same recording failure")
		recorder := newInteractiveTrackRecorder(metadata)
		writer := &fakeTrackWriter{closeIncompleteErr: fatal}
		recorder.create = func(string, recording.TrackMetadata) (trackRecordingWriter, error) { return writer, nil }
		if _, err := recorder.Toggle(snapshot, false); err != nil {
			t.Fatal(err)
		}
		got := recorder.finalize(fatal)
		if got != fatal {
			t.Fatalf("matching finalize error was rewritten: %v", got)
		}
	})
}

func TestInteractiveTrackRecorderConcurrentWritesAndClose(t *testing.T) {
	metadata := trackRecordingMetadata("ADSB.fi", time.Second, "D85373", "", flight.Target{})
	snapshot := interactiveSnapshot(time.Now().UTC(), "TEST123")
	recorder := newInteractiveTrackRecorder(metadata)
	writer := &fakeTrackWriter{}
	recorder.create = func(string, recording.TrackMetadata) (trackRecordingWriter, error) { return writer, nil }
	if _, err := recorder.Toggle(snapshot, false); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 25; j++ {
				_ = recorder.Write(snapshot)
			}
		}()
	}
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = recorder.CloseComplete()
			_ = recorder.CloseIncomplete()
			_ = recorder.finalize(nil)
		}()
	}
	wg.Wait()
	if _, complete, incomplete := writer.counts(); complete+incomplete != 1 {
		t.Fatalf("writer close calls complete=%d incomplete=%d", complete, incomplete)
	}
}

func TestInteractiveTrackRecorderConcurrentToggleAndWrite(t *testing.T) {
	metadata := trackRecordingMetadata("ADSB.fi", time.Second, "D85373", "", flight.Target{})
	snapshot := interactiveSnapshot(time.Now().UTC(), "TEST123")
	recorder := newInteractiveTrackRecorder(metadata)
	var mu sync.Mutex
	var writers []*fakeTrackWriter
	recorder.create = func(string, recording.TrackMetadata) (trackRecordingWriter, error) {
		writer := &fakeTrackWriter{}
		mu.Lock()
		writers = append(writers, writer)
		mu.Unlock()
		return writer, nil
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 10; i++ {
			_, _ = recorder.Toggle(snapshot, i%2 == 0)
		}
	}()
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				_ = recorder.Write(snapshot)
			}
		}()
	}
	wg.Wait()
	_ = recorder.finalize(nil)
	mu.Lock()
	defer mu.Unlock()
	if len(writers) == 0 {
		t.Fatal("no recordings were created")
	}
	for i, writer := range writers {
		if _, complete, incomplete := writer.counts(); complete+incomplete != 1 {
			t.Fatalf("writer %d close calls complete=%d incomplete=%d", i, complete, incomplete)
		}
	}
}

func TestTrackTUIHelpersAndDetailRecorderFactory(t *testing.T) {
	metadata := trackRecordingMetadata("ADSB.fi", 10*time.Second, "abc001", "", flight.Target{Kind: flight.ByHex, Value: "abc001"})
	if rec := newTrackTUIInteractiveRecorder(false, false, metadata); rec != nil {
		t.Fatal("non-TUI created an interactive recorder")
	}
	if rec := newTrackTUIInteractiveRecorder(true, true, metadata); rec != nil {
		t.Fatal("--record TUI created a second interactive recorder")
	}
	if rec := newTrackTUIInteractiveRecorder(true, false, metadata); rec == nil || rec.Status().Filename != "abc001.ndjson" {
		t.Fatal("TUI did not create expected interactive recorder")
	}

	slot := &nearbyDetailRecorderSlot{}
	factory := newNearbyDetailRecorderFactory("ADSB.fi", 10*time.Second, slot)
	valid := factory(flight.Selection{Aircraft: flight.Aircraft{Hex: "ABC001"}})
	validRecorder := valid.(*interactiveTrackRecorder)
	if validRecorder.metadata.Provider != "ADSB.fi" || validRecorder.metadata.Query != "abc001" ||
		validRecorder.metadata.Callsign != "" || validRecorder.filename != "abc001.ndjson" ||
		validRecorder.metadata.Lookup == nil || validRecorder.metadata.Lookup.Kind != flight.ByHex ||
		validRecorder.metadata.Lookup.Value != "abc001" {
		t.Fatalf("detail metadata mismatch: %+v filename=%s", validRecorder.metadata, validRecorder.filename)
	}
	invalid := factory(flight.Selection{Aircraft: flight.Aircraft{Hex: "bad"}})
	if _, err := invalid.Toggle(interactiveSnapshot(time.Now().UTC(), "TEST123"), false); err == nil {
		t.Fatal("invalid detail hex did not fail recording start")
	}
	if err := slot.finalize(errors.New("detail failure")); err == nil {
		t.Fatal("slot finalize lost run error")
	}
	valid = factory(flight.Selection{Aircraft: flight.Aircraft{Hex: "abc001"}})
	validRecorder = valid.(*interactiveTrackRecorder)
	writer := &fakeTrackWriter{}
	validRecorder.create = func(string, recording.TrackMetadata) (trackRecordingWriter, error) { return writer, nil }
	if _, err := validRecorder.Toggle(interactiveSnapshot(time.Now().UTC(), "TEST123"), false); err != nil {
		t.Fatal(err)
	}
	if err := slot.finalize(nil); err != nil {
		t.Fatalf("slot finalize close error: %v", err)
	}
	if _, complete, incomplete := writer.counts(); complete != 1 || incomplete != 0 {
		t.Fatalf("slot finalize close calls=%d/%d", complete, incomplete)
	}
	if err := (&nearbyDetailRecorderSlot{}).finalize(nil); err != nil {
		t.Fatalf("empty slot finalize = %v", err)
	}
}

func TestRunTrackTUITracksAndFinalizes(t *testing.T) {
	metadata := trackRecordingMetadata("ADSB.fi", 10*time.Second, "D85373", "TEST123", flight.Target{Kind: flight.ByCallsign, Value: "TEST123"})
	t.Run("with recorder", func(t *testing.T) {
		recorder := newInteractiveTrackRecorder(metadata)
		input, keys := io.Pipe()
		defer input.Close()
		defer keys.Close()
		result := make(chan error, 1)
		go func() {
			result <- runTrackTUI(context.Background(), input, io.Discard, flight.Snapshot{Query: "D85373", Source: "ADSB.fi"}, 10*time.Second, recorder,
				func(ctx context.Context, emit func(flight.Snapshot) error) error {
					<-ctx.Done()
					return ctx.Err()
				})
		}()
		if _, err := io.WriteString(keys, "q"); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-result:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("runTrackTUI did not stop after quit")
		}
	})
	t.Run("without recorder", func(t *testing.T) {
		input, keys := io.Pipe()
		defer input.Close()
		defer keys.Close()
		result := make(chan error, 1)
		go func() {
			result <- runTrackTUI(context.Background(), input, io.Discard, flight.Snapshot{Query: "D85373", Source: "ADSB.fi"}, 10*time.Second, nil,
				func(ctx context.Context, emit func(flight.Snapshot) error) error {
					<-ctx.Done()
					return ctx.Err()
				})
		}()
		if _, err := io.WriteString(keys, "q"); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-result:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("runTrackTUI without recorder did not stop after quit")
		}
	})
}

func TestTrackTUIInteractiveRecordingSeedsAndPreservesSnapshots(t *testing.T) {
	dir := t.TempDir()
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(old)

	metadata := trackRecordingMetadata("ADSB.fi", 30*time.Second, "D85373", "TEST123",
		flight.Target{Kind: flight.ByCallsign, Value: "TEST123"})
	recorder := newInteractiveTrackRecorder(metadata)
	input, keys := io.Pipe()
	defer input.Close()
	defer keys.Close()
	output := &syncBuffer{}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	at := time.Now().UTC()
	first := interactiveSnapshot(at, "FIRST123")
	second := interactiveSnapshot(at.Add(time.Second), "SECOND456")
	third := interactiveSnapshot(at.Add(2*time.Second), "AFTERSTOP3")
	emitSecond := make(chan struct{})
	emitAfterStop := make(chan struct{})
	initial := flight.Snapshot{Query: "D85373", Callsign: "TEST123", Source: "ADSB.fi", Tracking: &flight.TrackingInfo{Lookup: flight.Target{Kind: flight.ByCallsign, Value: "TEST123"}, FlightState: "tracking"}}
	track := func(ctx context.Context, emit func(flight.Snapshot) error) error {
		if err := emit(first); err != nil {
			return err
		}
		select {
		case <-emitSecond:
			if err := emit(second); err != nil {
				return err
			}
		case <-ctx.Done():
			return ctx.Err()
		}
		select {
		case <-emitAfterStop:
			if err := emit(third); err != nil {
				return err
			}
		case <-ctx.Done():
			return ctx.Err()
		}
		<-ctx.Done()
		return ctx.Err()
	}
	result := make(chan error, 1)
	go func() {
		result <- runTrackTUI(ctx, input, output, initial, 30*time.Second, recorder, track)
	}()
	waitForOutput(t, output, "FIRST123", 5*time.Second)
	if _, err := io.WriteString(keys, "r"); err != nil {
		t.Fatal(err)
	}
	waitForOutput(t, output, "REC D85373.ndjson", 5*time.Second)
	waitForOutput(t, output, "Recording started: D85373.ndjson", 5*time.Second)
	close(emitSecond)
	waitForOutput(t, output, "SECOND456", 5*time.Second)
	if _, err := io.WriteString(keys, "r"); err != nil {
		t.Fatal(err)
	}
	waitForOutput(t, output, "Recording stopped: D85373.ndjson", 5*time.Second)
	close(emitAfterStop)
	waitForOutput(t, output, "AFTERSTOP3", 5*time.Second)
	if _, err := io.WriteString(keys, "r"); err != nil {
		t.Fatal(err)
	}
	waitForOutput(t, output, "Recording failed:", 5*time.Second)
	failureText := ansi.Strip(output.String())
	if index := strings.LastIndex(failureText, "Recording failed:"); index < 0 ||
		!strings.Contains(failureText[index:], "D85373.ndjson") {
		t.Fatalf("failure event did not identify the colliding recording:\n%s", failureText)
	}
	if _, err := io.WriteString(keys, "q"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("interactive track run failed: %v\n%s", err, ansi.Strip(output.String()))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("interactive track did not exit after q")
	}
	if err := recorder.finalize(nil); err != nil {
		t.Fatal(err)
	}
	reader, err := recording.OpenTrack(filepath.Join(dir, "D85373.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	header := reader.Header()
	if header.Provider != "ADSB.fi" || header.Interval != "30s" || header.Query != "D85373" ||
		header.Callsign != "TEST123" || header.Lookup == nil || header.Lookup.Value != "TEST123" {
		t.Fatalf("header = %+v", header)
	}
	for i, want := range []flight.Snapshot{first, second} {
		got, err := reader.Next()
		if err != nil {
			t.Fatalf("snapshot %d: %v", i+1, err)
		}
		gotJSON, _ := json.Marshal(got)
		wantJSON, _ := json.Marshal(want)
		if string(gotJSON) != string(wantJSON) {
			t.Fatalf("snapshot %d changed:\n got %s\nwant %s", i+1, gotJSON, wantJSON)
		}
	}
	if _, err := reader.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF, got %v", err)
	}
	if !reader.Complete() || len(reader.Warnings()) != 0 {
		t.Fatalf("recording incomplete: complete=%v warnings=%v", reader.Complete(), reader.Warnings())
	}
}

func TestNearbyDetailInteractiveRecordingIndependentOfListRecording(t *testing.T) {
	dir := t.TempDir()
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(old)

	now := time.Now().UTC()
	location := flight.Location{Name: "Stockholm", Country: "Sweden", Latitude: 59.33, Longitude: 18.07, Source: "city"}
	nearbySnapshot := func(at time.Time, callsign string) flight.NearbySnapshot {
		lat, lon := 59.33, 18.07
		fix := at.Add(-time.Second)
		return flight.NearbySnapshot{CheckedAt: at, Location: location, RadiusNM: 25, Source: "ADSB.fi", Status: "visible",
			Aircraft: []flight.NearbyAircraft{{Aircraft: flight.Aircraft{Hex: "abc001", Callsign: callsign, Latitude: &lat, Longitude: &lon, PositionUpdated: &fix},
				DistanceNM: 0.5, BearingDegrees: 0, Direction: "N"}}}
	}
	listWriter, err := recording.Create("list.ndjson", recording.Metadata{Provider: "ADSB.fi", Location: location, RadiusNM: 25, Interval: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	scanCalls := 0
	events := make(chan string, 8)
	scan := func(ctx context.Context, emit func(flight.NearbySnapshot) error) error {
		scanCalls++
		s := nearbySnapshot(now.Add(time.Duration(scanCalls-1)*time.Second), fmt.Sprintf("LIST%d", scanCalls))
		if err := listWriter.Write(s); err != nil {
			return err
		}
		if err := emit(s); err != nil {
			return err
		}
		events <- fmt.Sprintf("scan%d-ready", scanCalls)
		<-ctx.Done()
		return ctx.Err()
	}
	var controllersMu sync.Mutex
	var controllers []*interactiveTrackRecorder
	factory := func(selection flight.Selection) dashboard.Recorder {
		var rec *interactiveTrackRecorder
		target, err := flight.NewTarget(flight.ByHex, selection.Aircraft.Hex)
		if err != nil {
			metadata := trackRecordingMetadata("ADSB.fi", 10*time.Second, selection.Aircraft.Hex, "", flight.Target{Kind: flight.ByHex, Value: selection.Aircraft.Hex})
			rec = newInvalidInteractiveTrackRecorder(metadata, err)
		} else {
			rec = newInteractiveTrackRecorder(trackRecordingMetadata("ADSB.fi", 10*time.Second, target.Value, "", target))
		}
		controllersMu.Lock()
		controllers = append(controllers, rec)
		controllersMu.Unlock()
		return rec
	}
	emitSecond := make(chan struct{})
	detailFirst := interactiveSnapshot(now, "DETAIL1")
	detailFirst.Query = "abc001"
	detailSecond := interactiveSnapshot(now.Add(time.Second), "DETAIL2")
	detailSecond.Query = "abc001"
	track := func(ctx context.Context, selection flight.Selection, emit func(flight.Snapshot) error) error {
		if err := emit(detailFirst); err != nil {
			return err
		}
		select {
		case <-emitSecond:
			if err := emit(detailSecond); err != nil {
				return err
			}
		case <-ctx.Done():
			return ctx.Err()
		}
		<-ctx.Done()
		return ctx.Err()
	}
	input, keys := io.Pipe()
	defer input.Close()
	defer keys.Close()
	output := &syncBuffer{}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	result := make(chan error, 1)
	initial := nearbySnapshot(now, "INITIAL")
	go func() {
		result <- dashboard.BrowseWithRecorder(ctx, input, output, initial, 10*time.Second, scan, track, factory)
	}()
	<-events
	if _, err := io.WriteString(keys, "r\r"); err != nil {
		t.Fatal(err)
	}
	waitForOutput(t, output, "DETAIL1", 5*time.Second)
	if entries, err := os.ReadDir(dir); err != nil {
		t.Fatal(err)
	} else {
		for _, entry := range entries {
			if entry.Name() != "list.ndjson" {
				t.Fatalf("nearby list r created unexpected file %q", entry.Name())
			}
		}
	}
	controllersMu.Lock()
	controllerCount := len(controllers)
	var firstController *interactiveTrackRecorder
	if controllerCount > 0 {
		firstController = controllers[0]
	}
	controllersMu.Unlock()
	if controllerCount != 1 || firstController == nil || firstController.Status().Active {
		t.Fatalf("detail controller state before r: %d controllers", controllerCount)
	}
	if _, err := io.WriteString(keys, "r"); err != nil {
		t.Fatal(err)
	}
	waitForOutput(t, output, "REC abc001.ndjson", 5*time.Second)
	close(emitSecond)
	waitForOutput(t, output, "DETAIL2", 5*time.Second)
	if _, err := io.WriteString(keys, "\x1b"); err != nil {
		t.Fatal(err)
	}
	select {
	case event := <-events:
		if event != "scan2-ready" {
			t.Fatalf("unexpected event after Esc: %s", event)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for nearby scan after Esc")
	}
	if firstController.Status().Active {
		t.Fatal("Esc did not close detail recording")
	}
	if _, err := io.WriteString(keys, "q"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("nearby browse failed: %v\n%s", err, ansi.Strip(output.String()))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("nearby browse did not exit after q")
	}
	err = finishRecordingExit(nil, listWriter.Close, listWriter.CloseIncomplete)
	if err != nil {
		t.Fatal(err)
	}

	nearbyReader, err := recording.Open("list.ndjson")
	if err != nil {
		t.Fatal(err)
	}
	nearbyCount := 0
	for {
		snapshot, err := nearbyReader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		nearbyCount++
		if snapshot.Source != "ADSB.fi" {
			t.Fatalf("unexpected nearby snapshot: %+v", snapshot)
		}
	}
	if nearbyCount < 2 || !nearbyReader.Complete() || len(nearbyReader.Warnings()) != 0 {
		t.Fatalf("nearby recording count=%d complete=%v warnings=%v", nearbyCount, nearbyReader.Complete(), nearbyReader.Warnings())
	}
	nearbyReader.Close()

	trackReader, err := recording.OpenTrack("abc001.ndjson")
	if err != nil {
		t.Fatal(err)
	}
	header := trackReader.Header()
	if header.Schema != recording.TrackSchema || header.Provider != "ADSB.fi" || header.Interval != "10s" ||
		header.Query != "abc001" || header.Callsign != "" || header.Lookup == nil ||
		header.Lookup.Kind != flight.ByHex || header.Lookup.Value != "abc001" {
		t.Fatalf("detail track header = %+v", header)
	}
	for i, want := range []flight.Snapshot{detailFirst, detailSecond} {
		got, err := trackReader.Next()
		if err != nil {
			t.Fatalf("detail snapshot %d: %v", i+1, err)
		}
		gotJSON, _ := json.Marshal(got)
		wantJSON, _ := json.Marshal(want)
		if string(gotJSON) != string(wantJSON) {
			t.Fatalf("detail snapshot %d changed:\n got %s\nwant %s", i+1, gotJSON, wantJSON)
		}
	}
	if _, err := trackReader.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("expected track EOF, got %v", err)
	}
	if !trackReader.Complete() || len(trackReader.Warnings()) != 0 {
		t.Fatalf("detail recording incomplete: complete=%v warnings=%v", trackReader.Complete(), trackReader.Warnings())
	}
	trackReader.Close()
}
