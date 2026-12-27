package dashboard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"aerolatch/internal/flight"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type fakeWebLauncher struct {
	mu            sync.Mutex
	calls         int
	closes        int
	url           string
	err           error
	started       chan struct{}
	start         sync.Once
	release       chan struct{}
	closeStarted  chan struct{}
	closeStart    sync.Once
	closeRelease  chan struct{}
	closeFinished chan struct{}
	closeFinish   sync.Once
}

func (f *fakeWebLauncher) Launch() (string, error) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	if f.started != nil {
		f.start.Do(func() { close(f.started) })
	}
	if f.release != nil {
		<-f.release
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.url, f.err
}

func (f *fakeWebLauncher) Close() {
	f.mu.Lock()
	f.closes++
	f.mu.Unlock()
	if f.closeStarted != nil {
		f.closeStart.Do(func() { close(f.closeStarted) })
	}
	if f.closeRelease != nil {
		<-f.closeRelease
	}
	if f.closeFinished != nil {
		f.closeFinish.Do(func() { close(f.closeFinished) })
	}
}

func waitWebChannel(t *testing.T, channel <-chan struct{}, label string) {
	t.Helper()
	if channel == nil {
		t.Fatalf("missing %s channel", label)
	}
	select {
	case <-channel:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for %s", label)
	}
}

func waitWebTracker(m browserModel) {
	if m.webCloser != nil {
		m.webCloser.wait()
	}
}

func (f *fakeWebLauncher) counts() (calls, closes int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls, f.closes
}

func (f *fakeWebLauncher) setResult(url string, err error) {
	f.mu.Lock()
	f.url, f.err = url, err
	f.mu.Unlock()
}

func webKey() tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: 'w', Text: "w"}
}

func executeWebCommand(t *testing.T, cmd tea.Cmd) tea.Msg {
	t.Helper()
	if cmd == nil {
		t.Fatal("expected a web launch command")
	}
	messages := make(chan tea.Msg, 1)
	go func() { messages <- cmd() }()
	select {
	case message := <-messages:
		return message
	case <-time.After(2 * time.Second):
		t.Fatal("web launch command timed out")
		return nil
	}
}

func countEventPrefix(m model, prefix string) int {
	count := 0
	for _, item := range m.events {
		if strings.HasPrefix(item.text, prefix) {
			count++
		}
	}
	return count
}

func TestTrackWebKeyLaunchEventsDedupFailureAndFinishedNoOp(t *testing.T) {
	at := time.Now().UTC()
	launcher := &fakeWebLauncher{url: "http://127.0.0.1:4321/s/token/"}
	m := newModel(fixture(at), 30*time.Second)
	m.web = launcher
	m = apply(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "[w] Web") {
		t.Fatalf("web launcher view missing w key:\n%s", view)
	}
	help := ansi.Strip(m.help(98))
	for _, want := range []string{"Open live browser view", "loopback capability URL", "Sharing the URL or token grants live access", "OpenFreeMap"} {
		if !strings.Contains(help, want) {
			t.Errorf("web help missing %q:\n%s", want, help)
		}
	}
	for _, size := range [][2]int{{80, 24}, {38, 12}} {
		probe := apply(m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		for _, text := range []string{ansi.Strip(probe.View().Content), ansi.Strip(probe.help(size[0] - 2))} {
			for _, line := range strings.Split(text, "\n") {
				if ansi.StringWidth(line) > size[0] {
					t.Fatalf("%v web help/view overflow: %q", size, line)
				}
			}
		}
	}
	m = apply(m, tea.WindowSizeMsg{Width: 100, Height: 30})

	updated, cmd := m.Update(webKey())
	m = updated.(model)
	if cmd == nil {
		t.Fatal("w with launcher returned no command")
	}
	if calls, _ := launcher.counts(); calls != 0 {
		t.Fatalf("w invoked Launch synchronously: calls=%d", calls)
	}
	if countEventPrefix(m, "Web view: ") != 0 {
		t.Fatalf("w added event before command result: %+v", m.events)
	}
	m = apply(m, executeWebCommand(t, cmd))
	if calls, _ := launcher.counts(); calls != 1 {
		t.Fatalf("Launch calls = %d, want 1", calls)
	}
	if countEventPrefix(m, "Web view: "+launcher.url) != 1 {
		t.Fatalf("missing deduplicated Web view event: %+v", m.events)
	}
	if m.finished || m.recordError != nil {
		t.Fatalf("web launch changed session state: finished=%v recordError=%v", m.finished, m.recordError)
	}

	// Repeated w reuses the same URL, retries opening the browser, and does not
	// duplicate the Web view event when the launch succeeds.
	updated, cmd = m.Update(webKey())
	m = updated.(model)
	m = apply(m, executeWebCommand(t, cmd))
	if calls, _ := launcher.counts(); calls != 2 {
		t.Fatalf("repeated w Launch calls = %d, want 2", calls)
	}
	if countEventPrefix(m, "Web view: "+launcher.url) != 1 {
		t.Fatalf("repeated w duplicated Web view event: %+v", m.events)
	}

	// Browser opener failure returns the URL plus a safe error; it is a
	// non-fatal warning event and the URL event stays deduplicated.
	launcher.setResult(launcher.url, errors.New("browser opener failed safely"))
	updated, cmd = m.Update(webKey())
	m = updated.(model)
	m = apply(m, executeWebCommand(t, cmd))
	if countEventPrefix(m, "Web open warning: browser opener failed safely") != 1 {
		t.Fatalf("missing web warning event: %+v", m.events)
	}
	if countEventPrefix(m, "Web view: "+launcher.url) != 1 {
		t.Fatalf("opener retry duplicated Web view event: %+v", m.events)
	}
	if m.finished {
		t.Fatal("opener failure finished dashboard")
	}

	// Server failure without a URL adds only the warning event.
	launcher.setResult("", errors.New("live browser server unavailable"))
	updated, cmd = m.Update(webKey())
	m = updated.(model)
	m = apply(m, executeWebCommand(t, cmd))
	if countEventPrefix(m, "Web open warning: live browser server unavailable") != 1 ||
		countEventPrefix(m, "Web view: ") != 1 {
		t.Fatalf("server failure events unexpected: %+v", m.events)
	}

	// Snapshot updates continue after web failures.
	m = apply(m, snapshotMsg(fixture(at.Add(time.Second))))
	if !m.received {
		t.Fatal("tracking stopped after web failure")
	}

	m = apply(m, doneMsg{})
	callsBefore, _ := launcher.counts()
	updated, cmd = m.Update(webKey())
	m = updated.(model)
	if cmd != nil {
		t.Fatal("finished model handled w")
	}
	if callsAfter, _ := launcher.counts(); callsAfter != callsBefore {
		t.Fatalf("finished w invoked Launch: %d -> %d", callsBefore, callsAfter)
	}
	if strings.Contains(ansi.Strip(m.View().Content), "[w] Web") || strings.Contains(ansi.Strip(m.help(98)), "Open live browser view") {
		t.Fatal("finished web model advertised w key")
	}
}

func TestTrackWebKeyDoesNotBlockUpdateWhileLaunchBlocked(t *testing.T) {
	launcher := &fakeWebLauncher{
		url:     "http://127.0.0.1:4321/s/blocked/",
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	m := newModel(flight.Snapshot{Query: "D85373", Source: "ADSB.fi"}, 30*time.Second)
	m.web = launcher
	updated, cmd := m.Update(webKey())
	m = updated.(model)
	if cmd == nil {
		t.Fatal("missing launch command")
	}
	messages := make(chan tea.Msg, 1)
	go func() { messages <- cmd() }()
	select {
	case <-launcher.started:
	case <-time.After(2 * time.Second):
		t.Fatal("Launch did not start")
	}
	// UI updates continue while Launch blocks in the command goroutine.
	done := make(chan model, 1)
	go func() {
		done <- apply(m, tickMsg(time.Now().UTC()))
	}()
	select {
	case next := <-done:
		m = next
	case <-time.After(time.Second):
		t.Fatal("Update blocked while Launch was blocked")
	}
	if countEventPrefix(m, "Web view: ") != 0 {
		t.Fatal("blocked launch produced an early event")
	}
	close(launcher.release)
	select {
	case message := <-messages:
		m = apply(m, message)
	case <-time.After(2 * time.Second):
		t.Fatal("blocked Launch did not complete after release")
	}
	if countEventPrefix(m, "Web view: "+launcher.url) != 1 {
		t.Fatalf("blocked launch result missing event: %+v", m.events)
	}
}

func TestTrackWebKeyNilLauncherAndNearbyListAbsent(t *testing.T) {
	at := time.Now().UTC()
	m := newModel(fixture(at), 30*time.Second)
	m = apply(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	before := len(m.events)
	updated, cmd := m.Update(webKey())
	m = updated.(model)
	if cmd != nil || len(m.events) != before {
		t.Fatalf("nil launcher handled w: cmd=%v events=%+v", cmd != nil, m.events)
	}
	if strings.Contains(ansi.Strip(m.View().Content), "[w] Web") ||
		strings.Contains(ansi.Strip(m.help(98)), "Open live browser view") {
		t.Fatal("nil launcher advertised web controls")
	}

	nearby := nearbyFixture(at)
	nm := updateNearby(newNearbyModel(nearby, 10*time.Second), nearbyMsg(nearby))
	nm = updateNearby(nm, tea.WindowSizeMsg{Width: 100, Height: 30})
	nearbyView := ansi.Strip(nm.View().Content)
	nearbyHelp := ansi.Strip(updateNearby(nm, tea.KeyPressMsg{Code: '?', Text: "?"}).View().Content)
	if strings.Contains(nearbyView, "[w] Web") || strings.Contains(nearbyHelp, "[w] Web") || strings.Contains(nearbyHelp, "Open live browser view") {
		t.Fatal("nearby list advertised detail web key")
	}
}

func TestNearbyDetailWebFactoryLifecycleAndVisibility(t *testing.T) {
	now := time.Now().UTC()
	nearby := nearbyFixture(now)
	var launchers []*fakeWebLauncher
	var selections []flight.Selection
	factoryCalls := 0
	m := browserModel{
		nearby: newNearbyModel(nearby, 10*time.Second), initial: nearby, interval: 10 * time.Second,
		generation: 1, transition: func(browserRequest) tea.Cmd { return nil },
		newDetailWeb: func(selection flight.Selection) WebLauncher {
			factoryCalls++
			selections = append(selections, selection)
			launcher := &fakeWebLauncher{url: fmt.Sprintf("http://127.0.0.1:%d/s/detail-%d/", 5000+factoryCalls, factoryCalls)}
			launchers = append(launchers, launcher)
			return launcher
		},
	}
	update := func(msg tea.Msg) tea.Cmd {
		next, cmd := m.Update(msg)
		m = next.(browserModel)
		return cmd
	}
	update(tea.WindowSizeMsg{Width: 100, Height: 30})
	update(browserData{generation: 1, snapshot: nearby})
	if factoryCalls != 0 {
		t.Fatalf("nearby list created detail web launcher: %d", factoryCalls)
	}
	if strings.Contains(ansi.Strip(m.View().Content), "[w] Web") {
		t.Fatal("nearby list view advertised w")
	}
	update(webKey())
	if factoryCalls != 0 {
		t.Fatal("w on nearby list created a web launcher")
	}

	update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !m.detailMode || factoryCalls != 1 || len(launchers) != 1 || m.detail.web != launchers[0] || m.detailWeb != launchers[0] {
		t.Fatalf("detail web wiring failed: mode=%v calls=%d launchers=%d web=%v", m.detailMode, factoryCalls, len(launchers), m.detail.web)
	}
	if selections[0].Aircraft.Hex != "abc001" || !selections[0].ObservedAt.Equal(nearby.CheckedAt) {
		t.Fatalf("detail web selection = %+v", selections[0])
	}
	detailView := ansi.Strip(m.View().Content)
	detailHelp := ansi.Strip(m.detail.help(98))
	if !strings.Contains(detailView, "[w] Web") || !strings.Contains(detailHelp, "Open live browser view") {
		t.Fatalf("detail missing web controls:\n%s\n%s", detailView, detailHelp)
	}
	cmd := update(webKey())
	if cmd == nil {
		t.Fatal("detail w returned no command")
	}
	update(executeWebCommand(t, cmd))
	if countEventPrefix(m.detail, "Web view: "+launchers[0].url) != 1 {
		t.Fatalf("detail web event missing: %+v", m.detail.events)
	}

	update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.detailMode || m.detailWeb != nil || m.detail.web != nil {
		t.Fatalf("Esc did not clear detail web state: mode=%v web=%v", m.detailMode, m.detailWeb)
	}
	waitWebTracker(m)
	if _, closes := launchers[0].counts(); closes != 1 {
		t.Fatalf("old detail web closes = %d, want 1", closes)
	}
	if strings.Contains(ansi.Strip(m.View().Content), "[w] Web") {
		t.Fatal("nearby list retained w after detail exit")
	}

	update(browserData{generation: m.generation, snapshot: nearby})
	update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if factoryCalls != 2 || len(launchers) != 2 || launchers[1] == launchers[0] || m.detail.web != launchers[1] {
		t.Fatalf("new detail did not get a new web launcher: calls=%d", factoryCalls)
	}
	if _, closes := launchers[0].counts(); closes != 1 {
		t.Fatalf("previous detail web closed again: %d", closes)
	}
	if closes := launchers[1].closes; closes != 0 {
		t.Fatal("new detail web already closed")
	}

	// Worker fatal error closes the current detail web launcher and hides w.
	generation := m.generation
	update(browserDone{generation: generation, err: errors.New("detail worker failed")})
	if !m.detail.finished {
		t.Fatal("detail fatal error did not finish detail")
	}
	waitWebTracker(m)
	if _, closes := launchers[1].counts(); closes != 1 {
		t.Fatalf("fatal detail web closes = %d, want 1", closes)
	}
	if strings.Contains(ansi.Strip(m.View().Content), "[w] Web") {
		t.Fatal("finished detail advertised w")
	}

	// Returning to nearby then quitting in detail closes the active launcher.
	update(tea.KeyPressMsg{Code: tea.KeyEsc})
	update(browserData{generation: m.generation, snapshot: nearby})
	update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if len(launchers) != 3 {
		t.Fatalf("third detail launchers = %d, want 3", len(launchers))
	}
	update(webKey())
	update(tea.KeyPressMsg{Code: 'q', Text: "q"})
	waitWebTracker(m)
	if _, closes := launchers[2].counts(); closes != 1 {
		t.Fatalf("quit detail web closes = %d, want 1", closes)
	}
}

func TestBrowseWithOptionsDetailWebLifecycleAndFinalCleanup(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	input, keys := io.Pipe()
	defer input.Close()
	defer keys.Close()
	nearby := nearbyFixture(time.Now().UTC())
	detail := fixture(time.Now().UTC())
	detail.Query = "abc001"
	var mu sync.Mutex
	var launchers []*fakeWebLauncher
	factory := func(selection flight.Selection) WebLauncher {
		mu.Lock()
		defer mu.Unlock()
		launcher := &fakeWebLauncher{url: fmt.Sprintf("http://127.0.0.1:%d/s/detail-%d/", 6000+len(launchers)+1, len(launchers)+1), closeFinished: make(chan struct{})}
		launchers = append(launchers, launcher)
		return launcher
	}
	events := make(chan string, 12)
	scan := func(ctx context.Context, emit func(flight.NearbySnapshot) error) error {
		if err := emit(nearby); err != nil {
			return err
		}
		events <- "scan-ready"
		<-ctx.Done()
		events <- "scan-stopped"
		return ctx.Err()
	}
	track := func(ctx context.Context, selection flight.Selection, emit func(flight.Snapshot) error) error {
		events <- "detail:" + selection.Aircraft.Hex
		if err := emit(detail); err != nil {
			return err
		}
		<-ctx.Done()
		events <- "detail-stopped"
		return ctx.Err()
	}
	result := make(chan error, 1)
	go func() {
		result <- BrowseWithOptions(ctx, input, io.Discard, nearby, 10*time.Second, scan, track,
			BrowseOptions{NewDetailWeb: factory})
	}()
	expect := func(want string) {
		t.Helper()
		select {
		case got := <-events:
			if got != want {
				t.Fatalf("browse lifecycle event %q, want %q", got, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for %s", want)
		}
	}
	expect("scan-ready")
	if _, err := io.WriteString(keys, "\r"); err != nil {
		t.Fatal(err)
	}
	expect("scan-stopped")
	expect("detail:abc001")
	mu.Lock()
	if len(launchers) != 1 {
		t.Fatalf("detail launchers = %d, want 1", len(launchers))
	}
	first := launchers[0]
	mu.Unlock()
	if _, err := io.WriteString(keys, "w"); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(keys, "\x1b"); err != nil {
		t.Fatal(err)
	}
	expect("detail-stopped")
	expect("scan-ready")
	waitWebChannel(t, first.closeFinished, "first launch close finished")
	if _, closes := first.counts(); closes != 1 {
		t.Fatalf("first detail web closes = %d, want 1", closes)
	}
	if _, err := io.WriteString(keys, "\r"); err != nil {
		t.Fatal(err)
	}
	expect("scan-stopped")
	expect("detail:abc001")
	mu.Lock()
	if len(launchers) != 2 || launchers[1] == first {
		t.Fatalf("new detail launcher not independent: %d", len(launchers))
	}
	second := launchers[1]
	mu.Unlock()
	if _, err := io.WriteString(keys, "q"); err != nil {
		t.Fatal(err)
	}
	expect("detail-stopped")
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("browse after quit = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("BrowseWithOptions did not return after quit")
	}
	waitWebChannel(t, second.closeFinished, "second launch close finished")
	if _, closes := second.counts(); closes != 1 {
		t.Fatalf("second detail web closes = %d, want 1", closes)
	}
}

func TestBrowseWithOptionsClosesDetailWebOnContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	input, keys := io.Pipe()
	defer input.Close()
	defer keys.Close()
	nearby := nearbyFixture(time.Now().UTC())
	launcher := &fakeWebLauncher{url: "http://127.0.0.1:7000/s/cancel/", closeFinished: make(chan struct{})}
	events := make(chan string, 8)
	scan := func(ctx context.Context, emit func(flight.NearbySnapshot) error) error {
		if err := emit(nearby); err != nil {
			return err
		}
		events <- "scan-ready"
		<-ctx.Done()
		events <- "scan-stopped"
		return ctx.Err()
	}
	track := func(ctx context.Context, selection flight.Selection, emit func(flight.Snapshot) error) error {
		events <- "detail-started"
		<-ctx.Done()
		events <- "detail-stopped"
		return ctx.Err()
	}
	result := make(chan error, 1)
	go func() {
		result <- BrowseWithOptions(ctx, input, io.Discard, nearby, 10*time.Second, scan, track,
			BrowseOptions{NewDetailWeb: func(flight.Selection) WebLauncher { return launcher }})
	}()
	expect := func(want string) {
		t.Helper()
		select {
		case got := <-events:
			if got != want {
				t.Fatalf("browse lifecycle event %q, want %q", got, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for %s", want)
		}
	}
	expect("scan-ready")
	if _, err := io.WriteString(keys, "\r"); err != nil {
		t.Fatal(err)
	}
	expect("scan-stopped")
	expect("detail-started")
	if _, closes := launcher.counts(); closes != 0 {
		t.Fatal("detail web closed before cancellation")
	}
	cancel()
	expect("detail-stopped")
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled BrowseWithOptions = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("BrowseWithOptions did not stop after cancellation")
	}
	waitWebChannel(t, launcher.closeFinished, "canceled launch close finished")
	if _, closes := launcher.counts(); closes != 1 {
		t.Fatalf("canceled detail web closes = %d, want 1", closes)
	}
}

func timedBrowserUpdate(t *testing.T, m browserModel, message tea.Msg) (browserModel, tea.Cmd) {
	t.Helper()
	type result struct {
		model browserModel
		cmd   tea.Cmd
	}
	results := make(chan result, 1)
	go func() {
		next, cmd := m.Update(message)
		results <- result{model: next.(browserModel), cmd: cmd}
	}()
	select {
	case got := <-results:
		return got.model, got.cmd
	case <-time.After(time.Second):
		t.Fatal("browser Update blocked while detail web Close was blocked")
		return browserModel{}, nil
	}
}

func TestNearbyDetailWebCloseDoesNotBlockUpdate(t *testing.T) {
	now := time.Now().UTC()
	nearby := nearbyFixture(now)
	type actionCase struct {
		name  string
		apply func(t *testing.T, m browserModel, generation uint64) (browserModel, tea.Cmd)
	}
	cases := []actionCase{
		{
			name: "Esc",
			apply: func(t *testing.T, m browserModel, generation uint64) (browserModel, tea.Cmd) {
				next, cmd := timedBrowserUpdate(t, m, tea.KeyPressMsg{Code: tea.KeyEsc})
				if next.detailMode || next.detailWeb != nil || next.detail.web != nil {
					t.Fatalf("Esc did not detach detail web synchronously: mode=%v web=%v", next.detailMode, next.detailWeb)
				}
				if cmd == nil {
					t.Fatal("Esc did not return transition command")
				}
				return next, cmd
			},
		},
		{
			name: "quit",
			apply: func(t *testing.T, m browserModel, generation uint64) (browserModel, tea.Cmd) {
				next, cmd := timedBrowserUpdate(t, m, tea.KeyPressMsg{Code: 'q', Text: "q"})
				if next.detailWeb != nil || next.detail.web != nil || cmd == nil {
					t.Fatalf("quit did not detach detail web synchronously: web=%v cmd=%v", next.detailWeb, cmd != nil)
				}
				return next, cmd
			},
		},
		{
			name: "finished",
			apply: func(t *testing.T, m browserModel, generation uint64) (browserModel, tea.Cmd) {
				next, cmd := timedBrowserUpdate(t, m, browserDone{generation: generation, err: errors.New("detail failed")})
				if !next.detail.finished || next.detailWeb != nil || next.detail.web != nil {
					t.Fatalf("finished detail web state not detached: finished=%v web=%v", next.detail.finished, next.detailWeb)
				}
				return next, cmd
			},
		},
		{
			name: "recordError",
			apply: func(t *testing.T, m browserModel, generation uint64) (browserModel, tea.Cmd) {
				next, cmd := timedBrowserUpdate(t, m, browserData{generation: generation, snapshot: fixture(now.Add(time.Second))})
				if next.detail.recordError == nil || next.detailWeb != nil || next.detail.web != nil || cmd == nil {
					t.Fatalf("record error detail web state not detached: err=%v web=%v cmd=%v", next.detail.recordError, next.detailWeb, cmd != nil)
				}
				return next, cmd
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			launcher := &fakeWebLauncher{
				url:           "http://127.0.0.1:5100/s/blocking-close/",
				closeStarted:  make(chan struct{}),
				closeRelease:  make(chan struct{}),
				closeFinished: make(chan struct{}),
			}
			recorder := &fakeRecorder{status: RecorderStatus{Active: true, Filename: "abc001.ndjson"}, writeErr: errors.New("write failed")}
			m := browserModel{
				nearby: newNearbyModel(nearby, 10*time.Second), initial: nearby, interval: 10 * time.Second,
				generation: 1, transition: func(browserRequest) tea.Cmd {
					return func() tea.Msg { return nil }
				},
				newDetailWeb: func(flight.Selection) WebLauncher { return launcher },
			}
			if tc.name == "recordError" {
				m.newDetailRecorder = func(flight.Selection) Recorder { return recorder }
			}
			update := func(msg tea.Msg) tea.Cmd {
				next, cmd := m.Update(msg)
				m = next.(browserModel)
				return cmd
			}
			update(browserData{generation: 1, snapshot: nearby})
			update(tea.KeyPressMsg{Code: tea.KeyEnter})
			if !m.detailMode || m.detailWeb != launcher {
				t.Fatal("detail web launcher not attached")
			}
			generation := m.generation
			next, _ := tc.apply(t, m, generation)
			m = next
			waitWebChannel(t, launcher.closeStarted, "blocking detail web close start")
			if view := ansi.Strip(m.View().Content); strings.Contains(view, "[w] Web") {
				t.Fatal("detached detail still advertised w")
			}
			if _, closes := launcher.counts(); closes != 1 {
				t.Fatalf("Close calls while blocked = %d, want 1", closes)
			}
			select {
			case <-launcher.closeFinished:
				t.Fatal("blocking Close returned before release")
			default:
			}
			close(launcher.closeRelease)
			waitWebChannel(t, launcher.closeFinished, "blocking detail web close finish")
			waitWebTracker(m)
			if _, closes := launcher.counts(); closes != 1 {
				t.Fatalf("Close calls after join = %d, want 1", closes)
			}
		})
	}
}

func TestNearbyDetailWebStaleCloseDoesNotClearNewDetail(t *testing.T) {
	now := time.Now().UTC()
	nearby := nearbyFixture(now)
	first := &fakeWebLauncher{
		url:           "http://127.0.0.1:5200/s/first/",
		closeStarted:  make(chan struct{}),
		closeRelease:  make(chan struct{}),
		closeFinished: make(chan struct{}),
	}
	second := &fakeWebLauncher{
		url:           "http://127.0.0.1:5201/s/second/",
		closeFinished: make(chan struct{}),
	}
	created := 0
	m := browserModel{
		nearby: newNearbyModel(nearby, 10*time.Second), initial: nearby, interval: 10 * time.Second,
		generation: 1, transition: func(browserRequest) tea.Cmd { return nil },
		newDetailWeb: func(flight.Selection) WebLauncher {
			created++
			if created == 1 {
				return first
			}
			return second
		},
	}
	update := func(msg tea.Msg) tea.Cmd {
		next, cmd := m.Update(msg)
		m = next.(browserModel)
		return cmd
	}
	update(browserData{generation: 1, snapshot: nearby})
	update(tea.KeyPressMsg{Code: tea.KeyEnter})
	update(tea.KeyPressMsg{Code: tea.KeyEsc})
	waitWebChannel(t, first.closeStarted, "first stale close start")
	if m.detailWeb != nil || m.detail.web != nil {
		t.Fatal("Esc did not clear first detail web synchronously")
	}
	update(browserData{generation: m.generation, snapshot: nearby})
	update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !m.detailMode || m.detailWeb != second || m.detail.web != second || created != 2 {
		t.Fatalf("new detail did not attach fresh launcher: created=%d web=%v", created, m.detailWeb)
	}
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "[w] Web") {
		t.Fatalf("new detail lost w while old close blocked:\n%s", view)
	}
	close(first.closeRelease)
	waitWebChannel(t, first.closeFinished, "second detail stale close finish")
	if m.detailWeb != second || m.detail.web != second {
		t.Fatal("stale close cleared the new detail launcher")
	}
	if _, closes := first.counts(); closes != 1 {
		t.Fatalf("old launcher closes = %d, want 1", closes)
	}
	if _, closes := second.counts(); closes != 0 {
		t.Fatalf("new launcher closed early: %d", closes)
	}
	update(webKey())
	update(tea.KeyPressMsg{Code: 'q', Text: "q"})
	waitWebChannel(t, second.closeFinished, "new detail close finish")
	waitWebTracker(m)
	if _, closes := second.counts(); closes != 1 {
		t.Fatalf("new launcher closes = %d, want 1", closes)
	}
	if _, closes := first.counts(); closes != 1 {
		t.Fatalf("old launcher closed twice: %d", closes)
	}
}

func TestBrowseWithOptionsWaitsForBlockingDetailWebClose(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	input, keys := io.Pipe()
	defer input.Close()
	defer keys.Close()
	nearby := nearbyFixture(time.Now().UTC())
	first := &fakeWebLauncher{
		url:           "http://127.0.0.1:5300/s/blocked-browse/",
		closeStarted:  make(chan struct{}),
		closeRelease:  make(chan struct{}),
		closeFinished: make(chan struct{}),
	}
	second := &fakeWebLauncher{
		url:           "http://127.0.0.1:5301/s/second-browse/",
		closeFinished: make(chan struct{}),
	}
	created := 0
	factory := func(flight.Selection) WebLauncher {
		created++
		if created == 1 {
			return first
		}
		return second
	}
	events := make(chan string, 16)
	scan := func(ctx context.Context, emit func(flight.NearbySnapshot) error) error {
		if err := emit(nearby); err != nil {
			return err
		}
		events <- "scan-ready"
		<-ctx.Done()
		events <- "scan-stopped"
		return ctx.Err()
	}
	track := func(ctx context.Context, selection flight.Selection, emit func(flight.Snapshot) error) error {
		events <- "detail-started"
		<-ctx.Done()
		events <- "detail-stopped"
		return ctx.Err()
	}
	result := make(chan error, 1)
	go func() {
		result <- BrowseWithOptions(ctx, input, io.Discard, nearby, 10*time.Second, scan, track,
			BrowseOptions{NewDetailWeb: factory})
	}()
	expect := func(want string) {
		t.Helper()
		select {
		case got := <-events:
			if got != want {
				t.Fatalf("browse event %q, want %q", got, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for %s", want)
		}
	}
	expect("scan-ready")
	if _, err := io.WriteString(keys, "\r"); err != nil {
		t.Fatal(err)
	}
	expect("scan-stopped")
	expect("detail-started")
	if _, err := io.WriteString(keys, "\x1b"); err != nil {
		t.Fatal(err)
	}
	expect("detail-stopped")
	expect("scan-ready")
	waitWebChannel(t, first.closeStarted, "first Browse close start")
	if _, err := io.WriteString(keys, "\r"); err != nil {
		t.Fatal(err)
	}
	expect("scan-stopped")
	expect("detail-started")
	if created != 2 {
		t.Fatalf("new detail created %d launchers", created)
	}
	if _, err := io.WriteString(keys, "q"); err != nil {
		t.Fatal(err)
	}
	expect("detail-stopped")
	waitWebChannel(t, second.closeFinished, "second Browse close finish")
	select {
	case err := <-result:
		t.Fatalf("BrowseWithOptions returned before blocking detail close finished: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(first.closeRelease)
	waitWebChannel(t, first.closeFinished, "first Browse close finish")
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("BrowseWithOptions after releasing close = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("BrowseWithOptions did not return after close released")
	}
	if _, closes := first.counts(); closes != 1 {
		t.Fatalf("first Browse launcher closes = %d, want 1", closes)
	}
	if _, closes := second.counts(); closes != 1 {
		t.Fatalf("second Browse launcher closes = %d, want 1", closes)
	}
}

type errorCloseLauncher struct {
	mu     sync.Mutex
	closes int
	err    error
}

func (l *errorCloseLauncher) Launch() (string, error) {
	return "http://127.0.0.1:5400/s/error-close/", nil
}

func (l *errorCloseLauncher) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closes++
	return l.err
}

func (l *errorCloseLauncher) count() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.closes
}

func TestWebCloseTrackerNilAndErrorCloser(t *testing.T) {
	tracker := newWebCloseTracker()
	if tracker.newSession(nil) != nil {
		t.Fatal("nil launcher created a close session")
	}
	tracker.closeAsync(nil)
	tracker.wait()

	var nilTracker *webCloseTracker
	if nilTracker.newSession(&fakeWebLauncher{}) != nil {
		t.Fatal("nil tracker created session")
	}
	nilTracker.closeAsync(nil)
	nilTracker.wait()
	closeWebLauncher(nil)

	launcher := &errorCloseLauncher{err: errors.New("close failure ignored")}
	session := tracker.newSession(launcher)
	tracker.closeAsync(session)
	tracker.closeAsync(session)
	tracker.wait()
	tracker.wait()
	if count := launcher.count(); count != 1 {
		t.Fatalf("error-closer Close calls = %d, want 1", count)
	}
}

func TestTrackWebStaleLaunchSessionIgnored(t *testing.T) {
	at := time.Now().UTC()
	launcher := &fakeWebLauncher{url: "http://127.0.0.1:4321/s/current/"}
	m := newModel(fixture(at), 30*time.Second)
	m.web = launcher
	updated, cmd := m.Update(webKey())
	m = updated.(model)
	if cmd == nil {
		t.Fatal("w returned no launch command")
	}

	staleSuccess := webLaunchMsg{session: newWebSessionID(), url: "http://127.0.0.1:4321/s/stale/"}
	m = apply(m, staleSuccess)
	if m.webURL != "" || len(m.events) != 0 {
		t.Fatalf("stale success changed track state: url=%q events=%+v", m.webURL, m.events)
	}
	staleWarning := webLaunchMsg{session: newWebSessionID(), err: errors.New("stale opener warning")}
	m = apply(m, staleWarning)
	if m.webURL != "" || len(m.events) != 0 {
		t.Fatalf("stale warning changed track state: url=%q events=%+v", m.webURL, m.events)
	}

	m = apply(m, executeWebCommand(t, cmd))
	if m.webURL != launcher.url || countEventPrefix(m, "Web view: "+launcher.url) != 1 {
		t.Fatalf("same-session result not accepted: url=%q events=%+v", m.webURL, m.events)
	}
	events := len(m.events)
	m = apply(m, staleSuccess)
	m = apply(m, staleWarning)
	if m.webURL != launcher.url || len(m.events) != events ||
		countEventPrefix(m, "Web view: "+launcher.url) != 1 {
		t.Fatalf("stale results changed accepted session: url=%q events=%+v", m.webURL, m.events)
	}
}

func TestNearbyDetailStaleWebLaunchResultsIgnored(t *testing.T) {
	cases := []struct {
		name string
		url  string
		err  error
	}{
		{name: "success", url: "http://127.0.0.1:5999/s/retired/"},
		{name: "server warning", err: errors.New("retired server warning")},
		{name: "opener warning", url: "http://127.0.0.1:5998/s/retired-opener/", err: errors.New("retired opener warning")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now().UTC()
			nearby := nearbyFixture(now)
			first := &fakeWebLauncher{url: tc.url, err: tc.err}
			second := &fakeWebLauncher{url: "http://127.0.0.1:5502/s/current/"}
			created := 0
			m := browserModel{
				nearby: newNearbyModel(nearby, 10*time.Second), initial: nearby, interval: 10 * time.Second,
				generation: 1, transition: func(browserRequest) tea.Cmd { return nil },
				newDetailWeb: func(flight.Selection) WebLauncher {
					created++
					if created == 1 {
						return first
					}
					return second
				},
			}
			update := func(msg tea.Msg) tea.Cmd {
				next, cmd := m.Update(msg)
				m = next.(browserModel)
				return cmd
			}
			update(browserData{generation: 1, snapshot: nearby})
			update(tea.KeyPressMsg{Code: tea.KeyEnter})
			if !m.detailMode || created != 1 {
				t.Fatalf("first detail setup failed: mode=%v created=%d", m.detailMode, created)
			}
			cmd := update(webKey())
			if cmd == nil {
				t.Fatal("detail w returned no launch command")
			}
			stale := executeWebCommand(t, cmd)
			if _, ok := stale.(webLaunchMsg); !ok {
				t.Fatalf("detail w command result = %T", stale)
			}

			// A stale result arriving in the nearby list is ignored.
			update(tea.KeyPressMsg{Code: tea.KeyEsc})
			if m.detailMode || m.detailWeb != nil || m.detail.web != nil {
				t.Fatalf("Esc did not detach first detail web state: mode=%v web=%v", m.detailMode, m.detailWeb)
			}
			detailEvents := len(m.detail.events)
			nearbyView := ansi.Strip(m.View().Content)
			update(stale)
			if got := ansi.Strip(m.View().Content); got != nearbyView {
				t.Fatalf("stale web result changed nearby list:\n%s\n%s", nearbyView, got)
			}
			if len(m.detail.events) != detailEvents || m.detail.webURL != "" {
				t.Fatalf("stale result changed retired detail: events=%+v url=%q", m.detail.events, m.detail.webURL)
			}

			// A stale result arriving after a new detail attaches is also ignored.
			update(browserData{generation: m.generation, snapshot: nearby})
			update(tea.KeyPressMsg{Code: tea.KeyEnter})
			if !m.detailMode || created != 2 || m.detailWeb != second || m.detail.web != second {
				t.Fatalf("new detail setup failed: mode=%v created=%d web=%v", m.detailMode, created, m.detailWeb)
			}
			detailEvents = len(m.detail.events)
			detailView := ansi.Strip(m.View().Content)
			update(stale)
			if got := ansi.Strip(m.View().Content); got != detailView {
				t.Fatalf("stale web result changed new detail:\n%s\n%s", detailView, got)
			}
			if len(m.detail.events) != detailEvents || m.detail.webURL != "" ||
				m.detailWeb != second || m.detail.web != second {
				t.Fatalf("stale result changed new detail state: events=%+v url=%q web=%v", m.detail.events, m.detail.webURL, m.detail.web)
			}
			for _, item := range m.detail.events {
				if tc.url != "" && strings.Contains(item.text, tc.url) {
					t.Fatalf("stale web URL appeared in new detail events: %+v", m.detail.events)
				}
				if tc.err != nil && strings.Contains(item.text, tc.err.Error()) {
					t.Fatalf("stale web warning appeared in new detail events: %+v", m.detail.events)
				}
			}

			// Same-session results for the new detail remain accepted.
			freshCmd := update(webKey())
			if freshCmd == nil {
				t.Fatal("new detail w returned no launch command")
			}
			update(executeWebCommand(t, freshCmd))
			if m.detail.webURL != second.url || countEventPrefix(m.detail, "Web view: "+second.url) != 1 {
				t.Fatalf("fresh detail result not accepted: url=%q events=%+v", m.detail.webURL, m.detail.events)
			}
			if tc.url != "" && countEventPrefix(m.detail, "Web view: "+tc.url) != 0 {
				t.Fatalf("stale URL event appeared: %+v", m.detail.events)
			}
			if tc.err != nil {
				for _, item := range m.detail.events {
					if strings.Contains(item.text, tc.err.Error()) {
						t.Fatalf("stale warning appeared: %+v", m.detail.events)
					}
				}
			}
			update(tea.KeyPressMsg{Code: 'q', Text: "q"})
			waitWebTracker(m)
		})
	}
}
