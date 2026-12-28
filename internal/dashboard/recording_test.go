package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"aerolatch/internal/flight"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type fakeRecorder struct {
	mu                   sync.Mutex
	status               RecorderStatus
	toggles              []fakeRecorderToggle
	writes               []flight.Snapshot
	writeErr             error
	closeCompleteErr     error
	closeIncompleteErr   error
	closeCompleteCalls   int
	closeIncompleteCalls int
	nextToggle           func(flight.Snapshot, bool) (RecorderStatus, error)
}

type fakeRecorderToggle struct {
	snapshot flight.Snapshot
	has      bool
}

func (f *fakeRecorder) Status() RecorderStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status
}

func (f *fakeRecorder) Toggle(current flight.Snapshot, hasSnapshot bool) (RecorderStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.toggles = append(f.toggles, fakeRecorderToggle{snapshot: current, has: hasSnapshot})
	if f.nextToggle != nil {
		status, err := f.nextToggle(current, hasSnapshot)
		f.status = status
		return status, err
	}
	if f.status.Active {
		f.closeCompleteCalls++
		f.status.Active = false
		if f.closeCompleteErr != nil {
			f.status.Faulted = true
			return f.status, f.closeCompleteErr
		}
		return f.status, nil
	}
	f.status.Active = true
	return f.status, nil
}

func (f *fakeRecorder) Write(snapshot flight.Snapshot) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.writeErr != nil {
		f.status.Active = false
		f.status.Faulted = true
		return f.writeErr
	}
	f.writes = append(f.writes, snapshot)
	return nil
}

func (f *fakeRecorder) CloseComplete() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closeCompleteCalls++
	f.status.Active = false
	if f.closeCompleteErr != nil {
		f.status.Faulted = true
	}
	return f.closeCompleteErr
}

func (f *fakeRecorder) CloseIncomplete() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closeIncompleteCalls++
	f.status.Active = false
	if f.closeIncompleteErr != nil {
		f.status.Faulted = true
	}
	return f.closeIncompleteErr
}

func (f *fakeRecorder) counts() (toggles, writes, complete, incomplete int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.toggles), len(f.writes), f.closeCompleteCalls, f.closeIncompleteCalls
}

func withRecorder(m model, recorder Recorder) model {
	m.recorder = recorder
	if recorder != nil {
		m.recording = recorder.Status()
	}
	return m
}

func rKey() tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: 'r', Text: "r"}
}

func snapshotJSON(t *testing.T, snapshot flight.Snapshot) string {
	t.Helper()
	raw, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestTrackRecordingToggleStateEventsHelpAndLayout(t *testing.T) {
	at := time.Now().UTC()
	initial := flight.Snapshot{Query: "D85373", Source: "ADSB.fi"}
	recorder := &fakeRecorder{status: RecorderStatus{Filename: "D85373.ndjson"}}
	m := withRecorder(newModel(initial, 30*time.Second), recorder)
	m = apply(m, tea.WindowSizeMsg{Width: 80, Height: 24})

	m = apply(m, rKey())
	toggles, writes, _, incomplete := recorder.counts()
	if toggles != 1 || writes != 0 || incomplete != 0 {
		t.Fatalf("initial toggle calls=%d writes=%d incomplete=%d", toggles, writes, incomplete)
	}
	if recorder.toggles[0].has {
		t.Fatal("initial placeholder was treated as a received tracker snapshot")
	}
	if !m.recording.Active || m.recording.Filename != "D85373.ndjson" || m.recordError != nil {
		t.Fatalf("recording start state: %+v err=%v", m.recording, m.recordError)
	}
	if len(m.events) == 0 || !strings.Contains(m.events[0].text, "Recording started: D85373.ndjson") {
		t.Fatalf("missing recording start event: %+v", m.events)
	}

	snapshot := fixture(at)
	snapshot.Query, snapshot.Callsign, snapshot.Source = "D85373", "TEST123", "ADSB.fi"
	m = apply(m, snapshotMsg(snapshot))
	_, writes, _, _ = recorder.counts()
	if writes != 1 || snapshotJSON(t, recorder.writes[0]) != snapshotJSON(t, snapshot) {
		t.Fatalf("subsequent displayed snapshot was not preserved: writes=%d", writes)
	}
	view := ansi.Strip(m.View().Content)
	for _, want := range []string{"REC D85373.ndjson", "[r] Stop Recording", "TEST123"} {
		if !strings.Contains(view, want) {
			t.Errorf("active view missing %q:\n%s", want, view)
		}
	}
	help := ansi.Strip(m.help(78))
	for _, want := range []string{"Stop recording and close D85373.ndjson", "no API request is made", "current displayed snapshot"} {
		if !strings.Contains(help, want) {
			t.Errorf("help missing %q:\n%s", want, help)
		}
	}
	for _, size := range [][2]int{{80, 24}, {60, 24}, {38, 12}} {
		m = apply(m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		for _, helpOpen := range []bool{false, true} {
			probe := m
			probe.showHelp = helpOpen
			rendered := ansi.Strip(probe.View().Content)
			if helpOpen {
				rendered = ansi.Strip(probe.help(probe.width - 2))
				for _, line := range strings.Split(rendered, "\n") {
					if ansi.StringWidth(line) > probe.width-2 {
						t.Fatalf("%v help overflow: %q", size, line)
					}
				}
				continue
			}
			lines := strings.Split(rendered, "\n")
			if len(lines) > size[1] {
				t.Fatalf("%v active view height %d exceeds %d", size, len(lines), size[1])
			}
			for _, line := range lines {
				if ansi.StringWidth(line) > size[0] {
					t.Fatalf("%v active view width overflow: %q", size, line)
				}
			}
			if !strings.Contains(rendered, "REC D85373.ndjson") {
				t.Errorf("%v active view lost REC state:\n%s", size, rendered)
			}
		}
		m = apply(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	}

	m = apply(m, rKey())
	_, _, complete, _ := recorder.counts()
	if complete != 1 || m.recording.Active || m.recordError != nil {
		t.Fatalf("r stop should close cleanly without fatal error: state=%+v calls=%d err=%v", m.recording, complete, m.recordError)
	}
	if len(m.events) == 0 || !strings.Contains(m.events[0].text, "Recording stopped: D85373.ndjson") {
		t.Fatalf("missing stop event: %+v", m.events)
	}
	if view := ansi.Strip(m.View().Content); strings.Contains(view, "REC ") || !strings.Contains(view, "[r] Record") {
		t.Fatalf("inactive view still shows REC or lost r key:\n%s", view)
	}
	if help := ansi.Strip(m.help(78)); !strings.Contains(help, "Start/stop recording (D85373.ndjson)") {
		t.Fatalf("inactive help lost default recording filename:\n%s", help)
	}

	fallback := &fakeRecorder{status: RecorderStatus{Active: true, Filename: "D85373.ndjson"}}
	fallback.nextToggle = func(flight.Snapshot, bool) (RecorderStatus, error) { return RecorderStatus{}, nil }
	mFallback := withRecorder(newModel(initial, 30*time.Second), fallback)
	mFallback.recording.Active = true
	mFallback = apply(mFallback, rKey())
	if !containsEvent(mFallback.events, "Recording stopped: D85373.ndjson") {
		t.Fatalf("stop with empty status filename did not use previous filename: %+v", mFallback.events)
	}

	midSession := &fakeRecorder{status: RecorderStatus{Filename: "D85373.ndjson"}}
	m2 := withRecorder(newModel(initial, 30*time.Second), midSession)
	m2 = apply(m2, snapshotMsg(snapshot))
	m2 = apply(m2, rKey())
	if len(midSession.toggles) != 1 || !midSession.toggles[0].has ||
		!reflect.DeepEqual(midSession.toggles[0].snapshot, snapshot) || !m2.recording.Active {
		t.Fatalf("mid-session start did not seed current displayed snapshot: %+v", midSession.toggles)
	}
}

func TestTrackRecordingStartFailureKeepsTrackingAndActiveFailuresStop(t *testing.T) {
	at := time.Now().UTC()
	snapshot := fixture(at)
	snapshot.Query, snapshot.Callsign = "D85373", "TEST123"

	t.Run("start failure keeps tracking", func(t *testing.T) {
		recorder := &fakeRecorder{
			status: RecorderStatus{Filename: "D85373.ndjson"},
			nextToggle: func(flight.Snapshot, bool) (RecorderStatus, error) {
				return RecorderStatus{Filename: "D85373.ndjson"}, errors.New("open D85373.ndjson: file exists")
			},
		}
		m := withRecorder(newModel(flight.Snapshot{Query: "D85373", Source: "ADSB.fi"}, 30*time.Second), recorder)
		m = apply(m, tea.WindowSizeMsg{Width: 80, Height: 24})
		updated, cmd := m.Update(rKey())
		m = updated.(model)
		if cmd != nil || m.recordError != nil || m.finished || m.recording.Active || m.recording.Faulted {
			t.Fatalf("start failure was treated as fatal: cmd=%v state=%+v err=%v", cmd != nil, m.recording, m.recordError)
		}
		if len(m.events) == 0 || !strings.Contains(m.events[0].text, "Recording failed") || !strings.Contains(m.events[0].text, "file exists") {
			t.Fatalf("start failure event missing: %+v", m.events)
		}
		if view := ansi.Strip(m.View().Content); strings.Contains(view, "REC ") {
			t.Fatalf("failed start displayed REC state:\n%s", view)
		}
		m = apply(m, snapshotMsg(snapshot))
		if !m.received || m.snapshot.Callsign != "TEST123" {
			t.Fatal("tracking did not continue after start failure")
		}
	})

	t.Run("write failure closes incomplete and stops", func(t *testing.T) {
		recorder := &fakeRecorder{
			status:   RecorderStatus{Active: true, Filename: "D85373.ndjson"},
			writeErr: errors.New("write failed"),
		}
		m := withRecorder(newModel(snapshot, 30*time.Second), recorder)
		m.received = true
		updated, cmd := m.Update(snapshotMsg(snapshot))
		m = updated.(model)
		if cmd == nil || m.recordError == nil || !strings.Contains(m.recordError.Error(), "write failed") {
			t.Fatalf("write failure did not stop with error: cmd=%v err=%v", cmd != nil, m.recordError)
		}
		_, _, complete, incomplete := recorder.counts()
		if complete != 0 || incomplete != 1 || m.recording.Active {
			t.Fatalf("write failure completion calls=%d/%d state=%+v", complete, incomplete, m.recording)
		}
		if len(m.events) == 0 || !strings.Contains(m.events[0].text, "Recording failed: write failed") {
			t.Fatalf("write failure event missing: %+v", m.events)
		}
	})

	t.Run("write failure joins incomplete close failure", func(t *testing.T) {
		closeErr := errors.New("incomplete close failed")
		recorder := &fakeRecorder{
			status:             RecorderStatus{Active: true, Filename: "D85373.ndjson"},
			writeErr:           errors.New("write failed"),
			closeIncompleteErr: closeErr,
		}
		m := withRecorder(newModel(snapshot, 30*time.Second), recorder)
		m.received = true
		updated, cmd := m.Update(snapshotMsg(snapshot))
		m = updated.(model)
		if cmd == nil || m.recordError == nil || !errors.Is(m.recordError, recorder.writeErr) ||
			!errors.Is(m.recordError, closeErr) {
			t.Fatalf("write/close errors not joined: cmd=%v err=%v", cmd != nil, m.recordError)
		}
		if _, _, complete, incomplete := recorder.counts(); complete != 0 || incomplete != 1 {
			t.Fatalf("write failure close calls=%d/%d", complete, incomplete)
		}
	})

	t.Run("seed failure is faulted", func(t *testing.T) {
		recorder := &fakeRecorder{
			status: RecorderStatus{Filename: "D85373.ndjson"},
			nextToggle: func(flight.Snapshot, bool) (RecorderStatus, error) {
				return RecorderStatus{Filename: "D85373.ndjson", Faulted: true}, errors.New("seed failed")
			},
		}
		m := withRecorder(newModel(snapshot, 30*time.Second), recorder)
		m.received = true
		updated, cmd := m.Update(rKey())
		m = updated.(model)
		if cmd == nil || m.recordError == nil || !m.recording.Faulted {
			t.Fatalf("faulted start error did not stop: cmd=%v state=%+v err=%v", cmd != nil, m.recording, m.recordError)
		}
	})

	t.Run("stop close failure is faulted", func(t *testing.T) {
		recorder := &fakeRecorder{
			status:           RecorderStatus{Active: true, Filename: "D85373.ndjson"},
			closeCompleteErr: errors.New("close failed"),
		}
		m := withRecorder(newModel(snapshot, 30*time.Second), recorder)
		m.received = true
		updated, cmd := m.Update(rKey())
		m = updated.(model)
		if cmd == nil || m.recordError == nil || !strings.Contains(m.recordError.Error(), "close failed") {
			t.Fatalf("close failure did not stop: cmd=%v err=%v", cmd != nil, m.recordError)
		}
		_, _, complete, _ := recorder.counts()
		if complete != 1 || m.recording.Active {
			t.Fatalf("stop close call count=%d state=%+v", complete, m.recording)
		}
	})

	t.Run("quit close failure is recorded", func(t *testing.T) {
		recorder := &fakeRecorder{
			status:           RecorderStatus{Active: true, Filename: "D85373.ndjson"},
			closeCompleteErr: errors.New("quit close failed"),
		}
		m := withRecorder(newModel(snapshot, 30*time.Second), recorder)
		m.received = true
		updated, cmd := m.Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
		m = updated.(model)
		if cmd == nil || m.recordError == nil || !strings.Contains(m.recordError.Error(), "quit close failed") {
			t.Fatalf("quit close failure lost: cmd=%v err=%v", cmd != nil, m.recordError)
		}
		_, _, complete, _ := recorder.counts()
		if complete != 1 {
			t.Fatalf("quit close calls=%d", complete)
		}
	})

	t.Run("normal and fatal done close once", func(t *testing.T) {
		normal := &fakeRecorder{status: RecorderStatus{Active: true, Filename: "D85373.ndjson"}}
		m := withRecorder(newModel(snapshot, 30*time.Second), normal)
		m.received = true
		m = apply(m, doneMsg{})
		_, _, complete, incomplete := normal.counts()
		if !m.finished || complete != 1 || incomplete != 0 || m.recording.Active || m.recordError != nil {
			t.Fatalf("normal done close=%d/%d finished=%v state=%+v err=%v", complete, incomplete, m.finished, m.recording, m.recordError)
		}
		if !containsEvent(m.events, "Recording stopped: D85373.ndjson") {
			t.Fatalf("normal done missing recording event: %+v", m.events)
		}

		fatal := &fakeRecorder{status: RecorderStatus{Active: true, Filename: "D85373.ndjson"}}
		m = withRecorder(newModel(snapshot, 30*time.Second), fatal)
		m.received = true
		m = apply(m, doneMsg{err: errors.New("tracking failed")})
		_, _, complete, incomplete = fatal.counts()
		if !m.finished || complete != 0 || incomplete != 1 || m.recording.Active || m.recordError != nil {
			t.Fatalf("fatal done close=%d/%d finished=%v state=%+v err=%v", complete, incomplete, m.finished, m.recording, m.recordError)
		}
		if !containsEvent(m.events, "Recording incomplete: D85373.ndjson") ||
			!containsEvent(m.events, "Tracking stopped: tracking failed") {
			t.Fatalf("fatal done missing events: %+v", m.events)
		}
	})
}

func containsEvent(events []event, text string) bool {
	for _, item := range events {
		if item.text == text {
			return true
		}
	}
	return false
}

func TestNearbyDetailRecordingLifecycleAndNoListOrReplayRecording(t *testing.T) {
	at := time.Now().UTC()
	nearby := nearbyFixture(at)
	var selections []flight.Selection
	recorders := []*fakeRecorder{
		{status: RecorderStatus{Filename: "abc001.ndjson"}},
		{status: RecorderStatus{Filename: "abc001.ndjson"}},
	}
	m := browserModel{
		nearby: newNearbyModel(nearby, 10*time.Second), initial: nearby, interval: 10 * time.Second,
		generation: 1, transition: func(browserRequest) tea.Cmd { return nil },
		newDetailRecorder: func(selection flight.Selection) Recorder {
			selections = append(selections, selection)
			return recorders[len(selections)-1]
		},
	}
	update := func(msg tea.Msg) {
		next, _ := m.Update(msg)
		m = next.(browserModel)
	}
	update(browserData{generation: 1, snapshot: nearby})
	update(rKey())
	if len(recorders[0].toggles) != 0 || len(selections) != 0 {
		t.Fatal("nearby list handled r or created a detail recorder")
	}

	update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !m.detailMode || len(selections) != 1 || m.detail.recorder != recorders[0] {
		t.Fatal("entering detail did not create its dedicated recorder")
	}
	if m.detail.received || m.detail.recording.Active {
		t.Fatal("detail initial placeholder was treated as received or active")
	}
	update(rKey())
	if len(recorders[0].toggles) != 1 || recorders[0].toggles[0].has || !m.detail.recording.Active {
		t.Fatalf("detail start did not avoid synthetic initial placeholder: %+v", recorders[0].toggles)
	}
	detailSnapshot := fixture(at)
	detailSnapshot.Query = "abc001"
	update(browserData{generation: 2, snapshot: detailSnapshot})
	if len(recorders[0].writes) != 1 || snapshotJSON(t, recorders[0].writes[0]) != snapshotJSON(t, detailSnapshot) {
		t.Fatal("detail subsequent snapshot was not preserved")
	}
	update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if _, _, complete, incomplete := recorders[0].counts(); complete != 1 || incomplete != 0 || m.detailMode {
		t.Fatalf("Esc detail close calls=%d/%d detailMode=%v", complete, incomplete, m.detailMode)
	}
	update(browserData{generation: 3, snapshot: nearby})
	update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if len(selections) != 2 || m.detail.recorder != recorders[1] || m.detail.recorder == recorders[0] {
		t.Fatal("new detail session reused the prior recorder")
	}
	update(rKey())
	update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if _, _, complete, _ := recorders[0].counts(); complete != 1 {
		t.Fatal("prior detail recorder was closed again")
	}
	if _, _, complete, _ := recorders[1].counts(); complete != 1 {
		t.Fatal("new detail recorder was not closed on Esc")
	}

	replay := nearbyFixture(at)
	// A replay-style browser has no detail recorder factory and detail navigation disabled.
	m = browserModel{nearby: newNearbyModel(replay, 10*time.Second), initial: replay, interval: 10 * time.Second, generation: 1}
	m.nearby.detailDisabled = true
	update(browserData{generation: 1, snapshot: replay})
	update(rKey())
	update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.detailMode || m.detail.recorder != nil {
		t.Fatal("replay/list model accepted recording or detail recording")
	}
}

func TestNearbyDetailEscCloseFailureStaysInDetailAndRecordsError(t *testing.T) {
	at := time.Now().UTC()
	nearby := nearbyFixture(at)
	recorder := &fakeRecorder{
		status:           RecorderStatus{Active: true, Filename: "abc001.ndjson"},
		closeCompleteErr: errors.New("detail close failed"),
	}
	m := browserModel{
		nearby: newNearbyModel(nearby, 10*time.Second), initial: nearby, interval: 10 * time.Second,
		generation: 1, transition: func(browserRequest) tea.Cmd { return nil },
		newDetailRecorder: func(flight.Selection) Recorder { return recorder },
	}
	update := func(msg tea.Msg) tea.Cmd {
		next, cmd := m.Update(msg)
		m = next.(browserModel)
		return cmd
	}
	update(browserData{generation: 1, snapshot: nearby})
	update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !m.detailMode || !m.detail.recording.Active {
		t.Fatalf("detail setup failed: mode=%v recording=%+v", m.detailMode, m.detail.recording)
	}
	cmd := update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if cmd == nil || !m.detailMode || m.detail.returnToNearby || m.detail.recordError == nil ||
		!strings.Contains(m.detail.recordError.Error(), "detail close failed") {
		t.Fatalf("Esc close failure misrepresented: cmd=%v mode=%v return=%v err=%v", cmd != nil, m.detailMode, m.detail.returnToNearby, m.detail.recordError)
	}
	if _, _, complete, _ := recorder.counts(); complete != 1 {
		t.Fatalf("Esc close calls=%d", complete)
	}
}

func TestRecordingRunPropagatesFailures(t *testing.T) {
	snapshot := fixture(time.Now().UTC())
	t.Run("quit close failure", func(t *testing.T) {
		closeErr := errors.New("quit close failed")
		recorder := &fakeRecorder{status: RecorderStatus{Active: true, Filename: "D85373.ndjson"}, closeCompleteErr: closeErr}
		input, keys := io.Pipe()
		defer input.Close()
		defer keys.Close()
		result := make(chan error, 1)
		go func() {
			result <- RunWithRecorder(context.Background(), input, io.Discard, snapshot, time.Second,
				func(ctx context.Context, emit func(flight.Snapshot) error) error {
					<-ctx.Done()
					return ctx.Err()
				}, recorder)
		}()
		if _, err := io.WriteString(keys, "q"); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-result:
			if !errors.Is(err, closeErr) {
				t.Fatalf("close failure lost: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("dashboard did not stop after quit")
		}
		if _, _, complete, _ := recorder.counts(); complete != 1 {
			t.Fatalf("quit close calls=%d", complete)
		}
	})

	t.Run("write failure quits and returns joined error", func(t *testing.T) {
		writeErr := errors.New("write failed")
		closeErr := errors.New("incomplete close failed")
		recorder := &fakeRecorder{
			status:             RecorderStatus{Active: true, Filename: "D85373.ndjson"},
			writeErr:           writeErr,
			closeIncompleteErr: closeErr,
		}
		input, keys := io.Pipe()
		defer input.Close()
		defer keys.Close()
		result := make(chan error, 1)
		go func() {
			result <- RunWithRecorder(context.Background(), input, io.Discard, snapshot, time.Second,
				func(ctx context.Context, emit func(flight.Snapshot) error) error {
					if err := emit(snapshot); err != nil {
						return err
					}
					<-ctx.Done()
					return ctx.Err()
				}, recorder)
		}()
		select {
		case err := <-result:
			if !errors.Is(err, writeErr) || !errors.Is(err, closeErr) {
				t.Fatalf("joined recording error lost: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("dashboard did not stop after write failure")
		}
	})

	t.Run("track error and close failure are joined", func(t *testing.T) {
		trackErr := errors.New("track failed")
		closeErr := errors.New("close failed")
		recorder := &fakeRecorder{
			status:             RecorderStatus{Active: true, Filename: "D85373.ndjson"},
			closeCompleteErr:   closeErr,
			closeIncompleteErr: closeErr,
		}
		input, keys := io.Pipe()
		defer input.Close()
		defer keys.Close()
		returned := make(chan struct{})
		result := make(chan error, 1)
		go func() {
			result <- RunWithRecorder(context.Background(), input, io.Discard, snapshot, time.Second,
				func(ctx context.Context, emit func(flight.Snapshot) error) error {
					close(returned)
					return trackErr
				}, recorder)
		}()
		<-returned
		if _, err := io.WriteString(keys, "q"); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-result:
			if !errors.Is(err, trackErr) || !errors.Is(err, closeErr) {
				t.Fatalf("track/close errors not joined: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("dashboard did not stop after track failure")
		}
	})

	t.Run("track error without recording error", func(t *testing.T) {
		trackErr := errors.New("track only failed")
		input, keys := io.Pipe()
		defer input.Close()
		defer keys.Close()
		returned := make(chan struct{})
		result := make(chan error, 1)
		go func() {
			result <- RunWithRecorder(context.Background(), input, io.Discard, snapshot, time.Second,
				func(ctx context.Context, emit func(flight.Snapshot) error) error {
					close(returned)
					return trackErr
				}, nil)
		}()
		<-returned
		if _, err := io.WriteString(keys, "q"); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-result:
			if !errors.Is(err, trackErr) {
				t.Fatalf("track error lost: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("dashboard did not stop after track-only failure")
		}
	})
}

func TestBrowsePropagatesDetailRecorderError(t *testing.T) {
	writeErr := errors.New("detail write failed")
	recorder := &fakeRecorder{status: RecorderStatus{Active: true, Filename: "abc001.ndjson"}, writeErr: writeErr}
	now := time.Now().UTC()
	nearby := nearbyFixture(now)
	detail := fixture(now)
	detail.Query = "abc001"
	factoryCalled := make(chan struct{}, 1)
	factory := func(flight.Selection) Recorder {
		factoryCalled <- struct{}{}
		return recorder
	}
	input, keys := io.Pipe()
	defer input.Close()
	defer keys.Close()
	scanReady := make(chan struct{}, 1)
	scan := func(ctx context.Context, emit func(flight.NearbySnapshot) error) error {
		if err := emit(nearby); err != nil {
			return err
		}
		scanReady <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	}
	track := func(ctx context.Context, selection flight.Selection, emit func(flight.Snapshot) error) error {
		if err := emit(detail); err != nil {
			return err
		}
		<-ctx.Done()
		return ctx.Err()
	}
	result := make(chan error, 1)
	go func() {
		result <- BrowseWithRecorder(context.Background(), input, io.Discard, nearby, 10*time.Second, scan, track, factory)
	}()
	select {
	case <-scanReady:
	case <-time.After(3 * time.Second):
		t.Fatal("scan did not start")
	}
	if _, err := io.WriteString(keys, "\r"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-factoryCalled:
	case <-time.After(3 * time.Second):
		t.Fatal("detail recorder factory was not called")
	}
	select {
	case err := <-result:
		if !errors.Is(err, writeErr) {
			t.Fatalf("detail recorder error lost: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("browse did not stop after detail recording failure")
	}
	if _, _, complete, incomplete := recorder.counts(); complete != 0 || incomplete != 1 {
		t.Fatalf("detail write failure close calls=%d/%d", complete, incomplete)
	}
}

func TestRecordingDisabledWithoutRecorder(t *testing.T) {
	at := time.Now().UTC()
	snapshot := fixture(at)
	m := newModel(snapshot, 30*time.Second)
	m = apply(m, snapshotMsg(snapshot))
	before := len(m.events)
	updated, cmd := m.Update(rKey())
	m = updated.(model)
	if cmd != nil || m.recordError != nil || m.recording.Active || len(m.events) != before {
		t.Fatalf("r without a recorder changed state: cmd=%v state=%+v err=%v events=%+v", cmd != nil, m.recording, m.recordError, m.events)
	}
	view := ansi.Strip(m.View().Content)
	help := ansi.Strip(m.help(78))
	if strings.Contains(view, "[r]") || strings.Contains(view, "REC ") || strings.Contains(help, "Start/stop recording") {
		t.Fatalf("recording controls advertised without a recorder:\n%s\n%s", view, help)
	}
}
