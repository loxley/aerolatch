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
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"aerolatch/internal/flight"
	"aerolatch/internal/recording"
	"aerolatch/internal/trackweb"
)

type observedLiveServer struct {
	*trackweb.LiveServer
	mu        sync.Mutex
	published []flight.Snapshot
	onPublish func(flight.Snapshot)
}

func (s *observedLiveServer) Publish(snapshot flight.Snapshot) {
	s.mu.Lock()
	s.published = append(s.published, snapshot)
	s.mu.Unlock()
	s.LiveServer.Publish(snapshot)
	if s.onPublish != nil {
		s.onPublish(snapshot)
	}
}

func (s *observedLiveServer) snapshots() []flight.Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]flight.Snapshot(nil), s.published...)
}

type fakeLiveBrowserServer struct {
	url        string
	serve      func(context.Context) error
	publish    func(flight.Snapshot)
	closeFn    func() error
	mu         sync.Mutex
	serveCalls int
	closed     int
	published  []flight.Snapshot
}

func (s *fakeLiveBrowserServer) URL() string { return s.url }

func (s *fakeLiveBrowserServer) Publish(snapshot flight.Snapshot) {
	s.mu.Lock()
	s.published = append(s.published, snapshot)
	s.mu.Unlock()
	if s.publish != nil {
		s.publish(snapshot)
	}
}

func (s *fakeLiveBrowserServer) Serve(ctx context.Context) error {
	s.mu.Lock()
	s.serveCalls++
	s.mu.Unlock()
	if s.serve != nil {
		return s.serve(ctx)
	}
	<-ctx.Done()
	return nil
}

func (s *fakeLiveBrowserServer) Close() error {
	s.mu.Lock()
	s.closed++
	s.mu.Unlock()
	if s.closeFn != nil {
		return s.closeFn()
	}
	return nil
}

func (s *fakeLiveBrowserServer) counts() (serve, close int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.serveCalls, s.closed
}

type fakeLiveSnapshotRecorder struct {
	mu       sync.Mutex
	order    *[]string
	writes   []flight.Snapshot
	writeErr error
}

func (r *fakeLiveSnapshotRecorder) Write(snapshot flight.Snapshot) error {
	if r.order != nil {
		*r.order = append(*r.order, "record")
	}
	if r.writeErr != nil {
		return r.writeErr
	}
	r.mu.Lock()
	r.writes = append(r.writes, snapshot)
	r.mu.Unlock()
	return nil
}

func (r *fakeLiveSnapshotRecorder) written() []flight.Snapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]flight.Snapshot(nil), r.writes...)
}

type failingWriter struct {
	err error
}

func (w failingWriter) Write([]byte) (int, error) { return 0, w.err }

func TestTrackWebValidationAndHelpBeforeNetwork(t *testing.T) {
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	requests := 0
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests++
		return nil, fmt.Errorf("unexpected network request: %s", r.URL)
	})
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"web tui", []string{"track", "--hex", "abc001", "--web", "--tui"}, "--web requires continuous tracking"},
		{"web json", []string{"track", "--hex", "abc001", "--web", "--json"}, "--web requires continuous tracking"},
		{"web once", []string{"track", "--hex", "abc001", "--web", "--once"}, "--web requires continuous tracking"},
		{"web tui json", []string{"track", "--hex", "abc001", "--web", "--tui", "--json"}, "--web requires continuous tracking"},
		{"no open without web", []string{"track", "--hex", "abc001", "--no-open"}, "--no-open requires --web"},
		{"no open with tui", []string{"track", "--hex", "abc001", "--tui", "--no-open"}, "--no-open requires --web"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, stderr bytes.Buffer
			err := Run(context.Background(), tc.args, &out, &stderr)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Run(%v) error = %v, want %q", tc.args, err, tc.want)
			}
			if out.Len() != 0 || stderr.Len() != 0 {
				t.Fatalf("validation wrote output=%q stderr=%q", &out, &stderr)
			}
		})
	}
	if requests != 0 {
		t.Fatalf("invalid --web invocations made %d network requests", requests)
	}

	var out, stderr bytes.Buffer
	if err := Run(context.Background(), []string{"--help"}, &out, &stderr); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"track D85373 --web", "track D85373 --web --no-open", "Live browser view: --web", "loopback-only", "--no-open", "stdout\nempty", "OpenFreeMap"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("main help missing %q:\n%s", want, out.String())
		}
	}
	if stderr.Len() != 0 {
		t.Fatalf("main help wrote stderr: %s", &stderr)
	}
	out.Reset()
	stderr.Reset()
	if err := Run(context.Background(), []string{"track", "--help"}, &out, &stderr); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 {
		t.Fatalf("track help wrote stdout: %s", &out)
	}
	for _, want := range []string{"-web", "-no-open", "loopback-only live browser view", "do not open", "Live browser view: --web", "stdout\nempty"} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("track help missing %q:\n%s", want, stderr.String())
		}
	}
}

func TestLiveBrowserOpenCommandAndDefaultFailure(t *testing.T) {
	cases := []struct {
		goos string
		name string
		args []string
	}{
		{"linux", "xdg-open", []string{"http://127.0.0.1:1234/s/token/"}},
		{"darwin", "open", []string{"http://127.0.0.1:1234/s/token/"}},
		{"windows", "rundll32", []string{"url.dll,FileProtocolHandler", "http://127.0.0.1:1234/s/token/"}},
	}
	for _, tc := range cases {
		name, args := liveBrowserOpenCommand(tc.goos, tc.args[len(tc.args)-1])
		if name != tc.name || fmt.Sprint(args) != fmt.Sprint(tc.args) {
			t.Errorf("liveBrowserOpenCommand(%q) = %q %v, want %q %v", tc.goos, name, args, tc.name, tc.args)
		}
		if strings.Contains(name, "sh") || strings.Contains(name, "cmd") {
			t.Errorf("browser opener must not use a shell: %q", name)
		}
	}
	parsed, err := url.Parse("http://127.0.0.1:1234/s/token/extra/")
	if err != nil {
		t.Fatal(err)
	}
	if got := liveCapabilityToken(parsed.String()); got != "token/extra" {
		t.Fatalf("liveCapabilityToken = %q", got)
	}
	if got := liveCapabilityToken("http://127.0.0.1:1234/not-capability"); got != "" {
		t.Fatalf("invalid capability token = %q", got)
	}
	if got := liveCapabilityToken("://bad"); got != "" {
		t.Fatalf("malformed URL token = %q", got)
	}

	// With an empty PATH the default launcher fails without invoking a shell
	// or echoing the URL in its error.
	t.Setenv("PATH", t.TempDir())
	rawURL := "http://127.0.0.1:4321/s/secret-token/"
	err = defaultOpenTrackLiveBrowser(context.Background(), rawURL)
	if err == nil {
		t.Fatal("default browser opener unexpectedly succeeded with empty PATH")
	}
	if strings.Contains(err.Error(), "secret-token") {
		t.Fatalf("default opener error echoed capability token: %v", err)
	}

	var stderr bytes.Buffer
	warnLiveBrowserOpenFailure(&stderr, rawURL, errors.New("open "+rawURL+" failed for secret-token"))
	if !strings.Contains(stderr.String(), "warning: could not open the live browser view automatically") ||
		strings.Contains(stderr.String(), "secret-token") ||
		!strings.Contains(stderr.String(), "[redacted]") {
		t.Fatalf("warning did not redact capability token: %s", stderr.String())
	}
	stderr.Reset()
	warnLiveBrowserOpenFailure(&stderr, rawURL, errors.New(""))
	if !strings.Contains(stderr.String(), "browser opener failed") {
		t.Fatalf("empty opener failure warning = %s", stderr.String())
	}
}

func TestNewTrackLiveServerDefaultFactory(t *testing.T) {
	server, err := newTrackLiveServer(trackweb.LiveOptions{
		Query:    "abc001",
		Callsign: "TEST123",
		Provider: "ADSB.lol",
		Interval: 10 * time.Second,
		Timeout:  5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(server.URL())
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Scheme != "http" || parsed.Hostname() != "127.0.0.1" || !strings.HasPrefix(parsed.Path, "/s/") ||
		len(liveCapabilityToken(server.URL())) != 43 {
		t.Fatalf("default live server URL = %q", server.URL())
	}
	if err := server.Close(); err != nil {
		t.Fatalf("Close = %v", err)
	}
}

func TestTrackWebRunPrintsURLStderrOnlyAndRecordsSnapshots(t *testing.T) {
	originalTransport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = originalTransport })
	originalServer := newTrackLiveServer
	t.Cleanup(func() { newTrackLiveServer = originalServer })
	originalOpener := openTrackLiveBrowser
	t.Cleanup(func() { openTrackLiveBrowser = originalOpener })

	requests := 0
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests++
		if r.URL.Host != "api.adsb.lol" || r.URL.Path != "/v2/hex/abc001" {
			return nil, fmt.Errorf("unexpected request: %s", r.URL)
		}
		return mockResponse(r, http.StatusOK, liveTrackBody()), nil
	})
	var capturedOptions trackweb.LiveOptions
	var capturedServer *observedLiveServer
	publishedCh := make(chan flight.Snapshot, 8)
	newTrackLiveServer = func(options trackweb.LiveOptions) (liveBrowserServer, error) {
		capturedOptions = options
		server, err := trackweb.NewLiveServer(options)
		if err != nil {
			return nil, err
		}
		capturedServer = &observedLiveServer{LiveServer: server, onPublish: func(snapshot flight.Snapshot) {
			select {
			case publishedCh <- snapshot:
			default:
			}
		}}
		return capturedServer, nil
	}
	opened := make(chan string, 1)
	var openerCalls atomic.Int32
	openTrackLiveBrowser = func(_ context.Context, rawURL string) error {
		openerCalls.Add(1)
		opened <- rawURL
		return nil
	}

	path := filepath.Join(t.TempDir(), "flight.ndjson")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var out, stderr syncBuffer
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, []string{"track", "--hex", "abc001", "--web", "--record", path}, &out, &stderr)
	}()

	var openedURL string
	select {
	case openedURL = <-opened:
	case err := <-done:
		t.Fatalf("Run returned before opening browser: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for browser opener")
	}
	var published flight.Snapshot
	select {
	case published = <-publishedCh:
	case err := <-done:
		t.Fatalf("Run returned before publishing snapshot: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for live snapshot publish")
	}

	if openedURL == "" || capturedServer == nil {
		t.Fatal("browser opener/server not invoked")
	}
	parsed, err := url.Parse(openedURL)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Scheme != "http" || parsed.Hostname() != "127.0.0.1" || parsed.Port() == "" ||
		!strings.HasPrefix(parsed.Path, "/s/") || !strings.HasSuffix(parsed.Path, "/") {
		t.Fatalf("capability URL shape invalid: %q", openedURL)
	}
	token := liveCapabilityToken(openedURL)
	if len(token) != 43 || !regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`).MatchString(token) {
		t.Fatalf("capability token shape invalid: %q (%d)", token, len(token))
	}
	if openerCalls.Load() != 1 {
		t.Fatalf("opener calls = %d, want 1", openerCalls.Load())
	}
	if capturedOptions.Query != "abc001" || capturedOptions.Callsign != "" || capturedOptions.Provider != "ADSB.lol" ||
		capturedOptions.Interval != 30*time.Second || capturedOptions.Timeout != 15*time.Second {
		t.Fatalf("live options = %+v", capturedOptions)
	}
	initial := capturedOptions.Initial
	if initial.Query != "abc001" || initial.Source != "ADSB.lol" || initial.Route != nil || initial.Destination != nil ||
		initial.RouteSource != "adsbdb" || initial.Tracking == nil ||
		initial.Tracking.Lookup.Kind != flight.ByHex || initial.Tracking.Lookup.Value != "abc001" ||
		initial.Tracking.LockedHex != "abc001" || initial.Tracking.FlightState != "tracking" {
		t.Fatalf("live initial snapshot = %+v", initial)
	}
	if published.Status != "visible" || len(published.Aircraft) != 1 || published.Aircraft[0].Hex != "abc001" {
		t.Fatalf("published snapshot = %+v", published)
	}

	response, err := (&http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 5 * time.Second}).Get(openedURL)
	if err != nil {
		t.Fatal(err)
	}
	pageBody, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK || !strings.Contains(string(pageBody), `id="live-connection"`) || strings.Contains(string(pageBody), token) {
		t.Fatalf("live page status=%d body=%s", response.StatusCode, pageBody)
	}

	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Run after cancellation = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after cancellation")
	}
	if out.String() != "" {
		t.Fatalf("--web wrote to stdout: %q", out.String())
	}
	if strings.Count(stderr.String(), "Live browser view: ") != 1 {
		t.Fatalf("stderr must print capability URL exactly once: %q", stderr.String())
	}
	if !strings.Contains(stderr.String(), "Live browser view: "+openedURL+"\n") || strings.Contains(stderr.String(), "warning:") {
		t.Fatalf("unexpected stderr: %q", stderr.String())
	}
	if len(capturedServer.snapshots()) < 1 {
		t.Fatal("server wrapper did not observe the published snapshot")
	}

	reader, err := recording.OpenTrack(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	header := reader.Header()
	if header.Provider != "ADSB.lol" || header.Interval != "30s" || header.Query != "abc001" ||
		header.Lookup == nil || header.Lookup.Kind != flight.ByHex || header.Lookup.Value != "abc001" {
		t.Fatalf("recorded header = %+v", header)
	}
	count := 0
	var recorded flight.Snapshot
	for {
		snapshot, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		recorded = snapshot
		count++
	}
	if count != 1 || !reader.Complete() || len(reader.Warnings()) != 0 || requests != 1 {
		t.Fatalf("recording count=%d complete=%v warnings=%v requests=%d", count, reader.Complete(), reader.Warnings(), requests)
	}
	wantJSON, _ := json.Marshal(published)
	gotJSON, _ := json.Marshal(recorded)
	if string(gotJSON) != string(wantJSON) {
		t.Fatalf("recorded snapshot differs from published snapshot:\n got %s\nwant %s", gotJSON, wantJSON)
	}
}

func TestTrackWebNoOpenAndOpenerFailureWarning(t *testing.T) {
	originalTransport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = originalTransport })
	originalOpener := openTrackLiveBrowser
	t.Cleanup(func() { openTrackLiveBrowser = originalOpener })
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "api.adsb.lol" || r.URL.Path != "/v2/hex/abc001" {
			return nil, fmt.Errorf("unexpected request: %s", r.URL)
		}
		return mockResponse(r, http.StatusOK, liveTrackBody()), nil
	})

	for _, tc := range []struct {
		name       string
		args       []string
		openerErr  bool
		wantCalled bool
	}{
		{"no-open", []string{"track", "--hex", "abc001", "--web", "--no-open"}, false, false},
		{"opener failure", []string{"track", "--hex", "abc001", "--web"}, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			openedCh := make(chan string, 2)
			openTrackLiveBrowser = func(_ context.Context, rawURL string) error {
				calls.Add(1)
				openedCh <- rawURL
				if tc.openerErr {
					return fmt.Errorf("cannot open %s with token %s", rawURL, liveCapabilityToken(rawURL))
				}
				return nil
			}
			publishedCh := make(chan struct{}, 1)
			originalServer := newTrackLiveServer
			t.Cleanup(func() { newTrackLiveServer = originalServer })
			newTrackLiveServer = func(options trackweb.LiveOptions) (liveBrowserServer, error) {
				server, err := trackweb.NewLiveServer(options)
				if err != nil {
					return nil, err
				}
				return &observedLiveServer{LiveServer: server, onPublish: func(flight.Snapshot) {
					select {
					case publishedCh <- struct{}{}:
					default:
					}
				}}, nil
			}

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var out, stderr syncBuffer
			done := make(chan error, 1)
			go func() {
				done <- Run(ctx, tc.args, &out, &stderr)
			}()
			select {
			case <-publishedCh:
			case err := <-done:
				t.Fatalf("Run returned before publish: %v", err)
			case <-time.After(5 * time.Second):
				t.Fatal("timed out waiting for publish")
			}
			if tc.wantCalled {
				select {
				case <-openedCh:
				case <-time.After(2 * time.Second):
					t.Fatal("opener was not called")
				}
			}
			if tc.openerErr {
				waitForOutput(t, &stderr, "warning: could not open the live browser view automatically:", 2*time.Second)
			}
			cancel()
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("Run = %v, want context.Canceled", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("Run did not return")
			}
			if out.String() != "" {
				t.Fatalf("--web wrote to stdout: %q", out.String())
			}
			if tc.wantCalled && calls.Load() != 1 {
				t.Fatalf("opener calls = %d, want 1", calls.Load())
			}
			if !tc.wantCalled && calls.Load() != 0 {
				t.Fatalf("--no-open still called opener %d times", calls.Load())
			}
			text := stderr.String()
			lines := strings.Split(strings.TrimSpace(text), "\n")
			if len(lines) == 0 || !strings.HasPrefix(lines[0], "Live browser view: http://127.0.0.1:") {
				t.Fatalf("missing capability URL line: %q", text)
			}
			token := liveCapabilityToken(strings.TrimPrefix(lines[0], "Live browser view: "))
			if tc.openerErr {
				if len(lines) != 2 || !strings.HasPrefix(lines[1], "warning: could not open the live browser view automatically: ") ||
					strings.Contains(lines[1], token) || !strings.Contains(lines[1], "[redacted]") {
					t.Fatalf("opener warning leaked token or malformed: %q", text)
				}
				if strings.Count(text, token) != 1 {
					t.Fatalf("capability token echoed outside URL line: %q", text)
				}
			} else if len(lines) != 1 || strings.Contains(text, "warning:") {
				t.Fatalf("unexpected stderr for --no-open: %q", text)
			}
		})
	}
}

func TestTrackWebStartupFailureAndRecorderCleanup(t *testing.T) {
	originalTransport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = originalTransport })
	originalServer := newTrackLiveServer
	t.Cleanup(func() { newTrackLiveServer = originalServer })
	originalOpener := openTrackLiveBrowser
	t.Cleanup(func() { openTrackLiveBrowser = originalOpener })
	requests := 0
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests++
		return nil, errors.New("network disabled")
	})
	openerCalls := 0
	openTrackLiveBrowser = func(context.Context, string) error {
		openerCalls++
		return nil
	}
	sentinel := errors.New("loopback bind denied")
	var captured trackweb.LiveOptions
	newTrackLiveServer = func(options trackweb.LiveOptions) (liveBrowserServer, error) {
		captured = options
		return nil, sentinel
	}
	recordPath := filepath.Join(t.TempDir(), "must-not-exist.ndjson")
	var out, stderr bytes.Buffer
	err := Run(context.Background(), []string{
		"track", "--hex", "abc001", "--provider", "adsb.fi", "--web", "--record", recordPath,
		"--interval", "12s", "--timeout", "4s",
	}, &out, &stderr)
	if !errors.Is(err, sentinel) || !strings.Contains(err.Error(), "start live browser view") {
		t.Fatalf("startup error = %v, want wrapped sentinel", err)
	}
	if requests != 0 || openerCalls != 0 || out.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf("startup failure side effects requests=%d opener=%d out=%q stderr=%q", requests, openerCalls, &out, &stderr)
	}
	if _, err := os.Stat(recordPath); !os.IsNotExist(err) {
		t.Fatalf("startup failure created recording file: %v", err)
	}
	if captured.Query != "abc001" || captured.Provider != "ADSB.fi" || captured.Interval != 12*time.Second ||
		captured.Timeout != 4*time.Second || captured.Initial.Source != "ADSB.fi" ||
		captured.Initial.Tracking == nil || captured.Initial.Tracking.LockedHex != "abc001" {
		t.Fatalf("captured live options = %+v", captured)
	}

	// Listener succeeds but recording path is unusable: the bound server must
	// be closed without starting the tracker, opening a browser or polling.
	closed := make(chan struct{}, 1)
	newTrackLiveServer = func(options trackweb.LiveOptions) (liveBrowserServer, error) {
		server, err := trackweb.NewLiveServer(options)
		if err != nil {
			return nil, err
		}
		return &observedCloseServer{LiveServer: server, closed: closed}, nil
	}
	badPath := filepath.Join(t.TempDir(), "missing", "flight.ndjson")
	out.Reset()
	stderr.Reset()
	err = Run(context.Background(), []string{"track", "--hex", "abc001", "--web", "--record", badPath}, &out, &stderr)
	if err == nil {
		t.Fatal("bad recording path unexpectedly succeeded")
	}
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("bound live server was not closed after recorder failure")
	}
	if requests != 0 || openerCalls != 0 || out.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf("recorder failure side effects requests=%d opener=%d out=%q stderr=%q", requests, openerCalls, &out, &stderr)
	}
}

type observedCloseServer struct {
	*trackweb.LiveServer
	closed chan struct{}
}

func (s *observedCloseServer) Close() error {
	select {
	case s.closed <- struct{}{}:
	default:
	}
	return s.LiveServer.Close()
}

func TestRunTrackWebServerAndTrackerCancellation(t *testing.T) {
	baseContext := context.Background()
	urlFor := func(name string) string { return "http://127.0.0.1:9000/s/" + name + "/" }

	t.Run("server failure cancels tracker and returns server error", func(t *testing.T) {
		serveErr := errors.New("live server failed")
		server := &fakeLiveBrowserServer{
			url:   urlFor("server-error"),
			serve: func(context.Context) error { return serveErr },
		}
		trackerStopped := make(chan struct{})
		var stderr bytes.Buffer
		err := runTrackWeb(baseContext, &stderr, server, nil, nil, func(ctx context.Context, emit func(flight.Snapshot) error) error {
			<-ctx.Done()
			close(trackerStopped)
			return ctx.Err()
		})
		select {
		case <-trackerStopped:
		default:
			t.Fatal("server failure did not cancel tracker")
		}
		if !errors.Is(err, serveErr) || errors.Is(err, context.Canceled) {
			t.Fatalf("server failure error = %v", err)
		}
		if serveCalls, _ := server.counts(); serveCalls != 1 {
			t.Fatalf("Serve calls = %d", serveCalls)
		}
		if stderr.String() != "Live browser view: "+server.url+"\n" {
			t.Fatalf("stderr = %q", stderr.String())
		}
	})

	t.Run("tracker failure cancels server and waits", func(t *testing.T) {
		trackerErr := errors.New("tracker stopped")
		serveStarted := make(chan struct{})
		serveStopped := make(chan struct{})
		server := &fakeLiveBrowserServer{
			url: urlFor("tracker-error"),
			serve: func(ctx context.Context) error {
				close(serveStarted)
				<-ctx.Done()
				close(serveStopped)
				return nil
			},
		}
		var stderr bytes.Buffer
		err := runTrackWeb(baseContext, &stderr, server, nil, nil, func(ctx context.Context, emit func(flight.Snapshot) error) error {
			<-serveStarted
			return trackerErr
		})
		if !errors.Is(err, trackerErr) {
			t.Fatalf("tracker failure error = %v", err)
		}
		select {
		case <-serveStopped:
		default:
			t.Fatal("runTrackWeb returned before server shutdown completed")
		}
		if serveCalls, _ := server.counts(); serveCalls != 1 {
			t.Fatalf("Serve calls = %d", serveCalls)
		}
	})

	t.Run("parent cancellation is clean and waited", func(t *testing.T) {
		ctx, cancel := context.WithCancel(baseContext)
		serveStarted := make(chan struct{})
		serveStopped := make(chan struct{})
		trackerStarted := make(chan struct{})
		trackerStopped := make(chan struct{})
		server := &fakeLiveBrowserServer{
			url: urlFor("cancel"),
			serve: func(ctx context.Context) error {
				close(serveStarted)
				<-ctx.Done()
				close(serveStopped)
				return nil
			},
		}
		var stderr bytes.Buffer
		done := make(chan error, 1)
		go func() {
			done <- runTrackWeb(ctx, &stderr, server, nil, nil, func(ctx context.Context, emit func(flight.Snapshot) error) error {
				close(trackerStarted)
				<-ctx.Done()
				close(trackerStopped)
				return ctx.Err()
			})
		}()
		<-serveStarted
		<-trackerStarted
		cancel()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("cancellation error = %v, want context.Canceled", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("runTrackWeb did not return after cancellation")
		}
		select {
		case <-serveStopped:
		default:
			t.Fatal("server not stopped before return")
		}
		select {
		case <-trackerStopped:
		default:
			t.Fatal("tracker not stopped before return")
		}
	})

	t.Run("tracker normal completion stops server", func(t *testing.T) {
		serveStarted := make(chan struct{})
		serveStopped := make(chan struct{})
		server := &fakeLiveBrowserServer{
			url: urlFor("complete"),
			serve: func(ctx context.Context) error {
				close(serveStarted)
				<-ctx.Done()
				close(serveStopped)
				return nil
			},
		}
		var stderr bytes.Buffer
		err := runTrackWeb(baseContext, &stderr, server, nil, nil, func(ctx context.Context, emit func(flight.Snapshot) error) error {
			<-serveStarted
			return nil
		})
		if err != nil {
			t.Fatalf("normal completion error = %v", err)
		}
		select {
		case <-serveStopped:
		default:
			t.Fatal("server not stopped on tracker completion")
		}
	})

	t.Run("cancelled context skips startup", func(t *testing.T) {
		ctx, cancel := context.WithCancel(baseContext)
		cancel()
		server := &fakeLiveBrowserServer{url: urlFor("early-cancel")}
		if err := runTrackWeb(ctx, io.Discard, server, nil, nil, func(context.Context, func(flight.Snapshot) error) error {
			t.Fatal("tracker must not run with cancelled context")
			return nil
		}); !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled startup = %v", err)
		}
		if serveCalls, _ := server.counts(); serveCalls != 0 {
			t.Fatalf("Serve calls = %d, want 0", serveCalls)
		}
	})

	t.Run("nil arguments and output failure clean up", func(t *testing.T) {
		if err := runTrackWeb(baseContext, io.Discard, nil, nil, nil, func(context.Context, func(flight.Snapshot) error) error { return nil }); err == nil {
			t.Fatal("nil server accepted")
		}
		server := &fakeLiveBrowserServer{url: urlFor("nil-tracker")}
		if err := runTrackWeb(baseContext, io.Discard, server, nil, nil, nil); err == nil {
			t.Fatal("nil tracker accepted")
		}
		writeErr := errors.New("stderr unavailable")
		serveStarted := make(chan struct{})
		serveStopped := make(chan struct{})
		server = &fakeLiveBrowserServer{
			url: urlFor("write-error"),
			serve: func(ctx context.Context) error {
				close(serveStarted)
				<-ctx.Done()
				close(serveStopped)
				return nil
			},
		}
		err := runTrackWeb(baseContext, failingWriter{err: writeErr}, server, nil, nil, func(context.Context, func(flight.Snapshot) error) error {
			t.Fatal("tracker must not run when URL printing fails")
			return nil
		})
		if !errors.Is(err, writeErr) {
			t.Fatalf("output failure = %v", err)
		}
		select {
		case <-serveStopped:
		case <-time.After(2 * time.Second):
			t.Fatal("server not stopped after output failure")
		}
	})

	t.Run("server error plus tracker error joins both", func(t *testing.T) {
		serveErr := errors.New("serve broke")
		trackerErr := errors.New("track broke")
		server := &fakeLiveBrowserServer{
			url: urlFor("both"),
			serve: func(ctx context.Context) error {
				return serveErr
			},
		}
		err := runTrackWeb(baseContext, io.Discard, server, nil, nil, func(ctx context.Context, emit func(flight.Snapshot) error) error {
			<-ctx.Done()
			return trackerErr
		})
		if !errors.Is(err, serveErr) {
			t.Fatalf("serve error not reported: %v", err)
		}
		// Tracker returned a non-cancelled error only if it raced before
		// cancellation; ensure server errors are never hidden by cancellation.
		if errors.Is(err, context.Canceled) {
			t.Fatalf("server failure was masked by cancellation: %v", err)
		}
	})
}

func TestTrackWebEmitterOrderingRecordingAndEvictionIndependence(t *testing.T) {
	t.Run("recorder runs before publish and errors block publish", func(t *testing.T) {
		order := []string{}
		server := &fakeLiveBrowserServer{
			url: "http://127.0.0.1:9000/s/order/",
			publish: func(flight.Snapshot) {
				order = append(order, "publish")
			},
		}
		recorder := &fakeLiveSnapshotRecorder{order: &order}
		emitter := newLiveEmitter(server, recorder)
		snapshot := flight.Snapshot{Query: "abc001", Source: "ADSB.lol"}
		if err := emitter(snapshot); err != nil {
			t.Fatal(err)
		}
		if fmt.Sprint(order) != "[record publish]" {
			t.Fatalf("ordering = %v", order)
		}
		order = order[:0]
		writeErr := errors.New("recording write failed")
		recorder = &fakeLiveSnapshotRecorder{order: &order, writeErr: writeErr}
		failingServer := &fakeLiveBrowserServer{
			url: "http://127.0.0.1:9000/s/order-fail/",
			publish: func(flight.Snapshot) {
				order = append(order, "publish")
			},
		}
		emitter = newLiveEmitter(failingServer, recorder)
		if err := emitter(snapshot); !errors.Is(err, writeErr) {
			t.Fatalf("write error = %v", err)
		}
		if fmt.Sprint(order) != "[record]" {
			t.Fatalf("publish occurred after recorder error: %v", order)
		}
		if len(failingServer.published) != 0 {
			t.Fatalf("server received snapshot after recorder error: %+v", failingServer.published)
		}
	})

	t.Run("nil recorder publishes directly", func(t *testing.T) {
		var published []flight.Snapshot
		server := &fakeLiveBrowserServer{
			url: "http://127.0.0.1:9000/s/nil/",
			publish: func(snapshot flight.Snapshot) {
				published = append(published, snapshot)
			},
		}
		if err := newLiveEmitter(server, nil)(flight.Snapshot{Query: "Q"}); err != nil {
			t.Fatal(err)
		}
		if len(published) != 1 || published[0].Query != "Q" {
			t.Fatalf("published = %+v", published)
		}
	})

	t.Run("recording keeps all snapshots even when live server retains one", func(t *testing.T) {
		options := trackweb.LiveOptions{
			Query:    "abc001",
			Callsign: "TEST123",
			Provider: "ADSB.lol",
			Interval: 10 * time.Second,
			Timeout:  5 * time.Second,
			MaxFixes: 1,
		}
		server, err := trackweb.NewLiveServer(options)
		if err != nil {
			t.Fatal(err)
		}
		defer server.Close()
		recorder := &fakeLiveSnapshotRecorder{}
		emitter := newLiveEmitter(server, recorder)
		base := time.Date(2026, 12, 26, 18, 0, 0, 0, time.UTC)
		for index := 0; index < 3; index++ {
			lat, lon := 59.0+float64(index)*0.1, 18.0+float64(index)*0.1
			fixTime := base.Add(time.Duration(index) * 10 * time.Second)
			snapshot := flight.Snapshot{
				CheckedAt: fixTime, Query: "abc001", Callsign: "TEST123", Source: "ADSB.lol", Status: "visible",
				Aircraft: []flight.Aircraft{{Hex: "abc001", Callsign: "TEST123", Latitude: &lat, Longitude: &lon, PositionUpdated: &fixTime}},
			}
			if err := emitter(snapshot); err != nil {
				t.Fatal(err)
			}
		}
		if got := len(recorder.written()); got != 3 {
			t.Fatalf("recorded snapshots = %d, want 3", got)
		}
		var stderr bytes.Buffer
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := runTrackWeb(ctx, &stderr, server, nil, nil, func(context.Context, func(flight.Snapshot) error) error {
			return nil
		}); !errors.Is(err, context.Canceled) {
			t.Fatalf("runTrackWeb with cancelled context = %v", err)
		}
	})

	t.Run("tracker emit failure stops and is returned", func(t *testing.T) {
		writeErr := errors.New("disk full")
		server := &fakeLiveBrowserServer{url: "http://127.0.0.1:9000/s/emit/"}
		recorder := &fakeLiveSnapshotRecorder{writeErr: writeErr}
		var stderr bytes.Buffer
		err := runTrackWeb(context.Background(), &stderr, server, recorder, nil, func(ctx context.Context, emit func(flight.Snapshot) error) error {
			return emit(flight.Snapshot{Query: "abc001"})
		})
		if !errors.Is(err, writeErr) {
			t.Fatalf("emit failure = %v", err)
		}
		if len(server.published) != 0 {
			t.Fatalf("server published failed snapshot: %+v", server.published)
		}
	})
}

func TestTrackInitialSnapshotSharedByTUIAndWeb(t *testing.T) {
	now := time.Date(2026, 12, 26, 18, 0, 0, 0, time.UTC)
	origin := flight.Airport{IATA: "ARN", Name: "Stockholm-Arlanda"}
	destination := flight.Airport{IATA: "LHR", Name: "London Heathrow"}
	route := &flight.Route{Callsign: "TEST123", Origin: origin, Destination: destination}
	override := flight.Airport{IATA: "ALC", Name: "Alicante"}
	report := &flight.AirportReport{Source: "Swedavia", Airport: "ARN", Match: "matched", NextCheckAt: now}
	target := flight.Target{Kind: flight.ByCallsign, Value: "TEST123"}

	withoutOverride := trackInitialSnapshot(report, "D85373", "TEST123", target, route, "Swedavia", nil, "ADSB.fi")
	if withoutOverride.Query != "D85373" || withoutOverride.Callsign != "TEST123" || withoutOverride.Source != "ADSB.fi" ||
		withoutOverride.Route != route || withoutOverride.RouteSource != "Swedavia" || withoutOverride.AirportReport != report ||
		withoutOverride.Destination == nil || withoutOverride.Destination.Airport.IATA != "LHR" ||
		withoutOverride.Destination.Source != "adsbdb" || withoutOverride.Destination.DataSource != "adsbdb" ||
		withoutOverride.Tracking == nil || withoutOverride.Tracking.Lookup != target || withoutOverride.Tracking.LockedHex != "" {
		t.Fatalf("route initial snapshot = %+v", withoutOverride)
	}
	withOverride := trackInitialSnapshot(nil, "abc001", "", flight.Target{Kind: flight.ByHex, Value: "abc001"}, nil, "adsbdb", &override, "ADSB.lol")
	if withOverride.Destination == nil || withOverride.Destination.Airport.IATA != "ALC" ||
		withOverride.Destination.Source != "user_override" || withOverride.Destination.DataSource != "OurAirports" ||
		withOverride.Tracking == nil || withOverride.Tracking.LockedHex != "abc001" {
		t.Fatalf("override initial snapshot = %+v", withOverride)
	}
}

func waitTestSignal(t *testing.T, channel <-chan struct{}, label string) {
	t.Helper()
	select {
	case <-channel:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for %s", label)
	}
}

func TestTrackWebBlockingOpenerDoesNotDelayRunOrRecording(t *testing.T) {
	originalTransport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = originalTransport })
	originalServer := newTrackLiveServer
	t.Cleanup(func() { newTrackLiveServer = originalServer })
	originalOpener := openTrackLiveBrowser
	t.Cleanup(func() { openTrackLiveBrowser = originalOpener })

	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "api.adsb.lol" || r.URL.Path != "/v2/hex/abc001" {
			return nil, fmt.Errorf("unexpected request: %s", r.URL)
		}
		return mockResponse(r, http.StatusOK, liveTrackBody()), nil
	})
	publishedCh := make(chan flight.Snapshot, 4)
	newTrackLiveServer = func(options trackweb.LiveOptions) (liveBrowserServer, error) {
		server, err := trackweb.NewLiveServer(options)
		if err != nil {
			return nil, err
		}
		return &observedLiveServer{LiveServer: server, onPublish: func(snapshot flight.Snapshot) {
			select {
			case publishedCh <- snapshot:
			default:
			}
		}}, nil
	}
	openStarted := make(chan struct{})
	openResult := make(chan error, 1)
	var openOnce sync.Once
	openTrackLiveBrowser = func(ctx context.Context, _ string) error {
		openOnce.Do(func() { close(openStarted) })
		<-ctx.Done()
		err := ctx.Err()
		openResult <- err
		return err
	}

	path := filepath.Join(t.TempDir(), "blocked-opener-flight.ndjson")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var out, stderr syncBuffer
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, []string{"track", "--hex", "abc001", "--web", "--record", path}, &out, &stderr)
	}()

	waitTestSignal(t, openStarted, "blocking opener start")
	select {
	case snapshot := <-publishedCh:
		if snapshot.Status != "visible" {
			t.Fatalf("published snapshot = %+v", snapshot)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("tracker did not publish promptly while opener was blocked")
	case err := <-done:
		t.Fatalf("Run ended early while opener was blocked: %v", err)
	}
	select {
	case err := <-openResult:
		t.Fatalf("opener returned before cancellation: %v", err)
	default:
	}
	recordedData, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(recordedData), `"kind":"snapshot"`) || !strings.Contains(string(recordedData), `"seq":1`) {
		t.Fatalf("recording was not written promptly while opener was blocked: %s", recordedData)
	}

	start := time.Now()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Run after cancellation = %v, want context.Canceled", err)
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("Run cancellation waited %s for blocking opener", elapsed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run hung on blocking opener during cancellation")
	}
	select {
	case err := <-openResult:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("opener cancellation error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("blocking opener goroutine was not cleaned up")
	}
	if out.String() != "" {
		t.Fatalf("--web wrote stdout: %q", out.String())
	}
	if strings.Count(stderr.String(), "Live browser view: ") != 1 || strings.Contains(stderr.String(), "warning:") {
		t.Fatalf("unexpected stderr after canceled blocking opener: %q", stderr.String())
	}
	reader, err := recording.OpenTrack(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	count := 0
	for {
		if _, err := reader.Next(); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		count++
	}
	if count != 1 || !reader.Complete() || len(reader.Warnings()) != 0 {
		t.Fatalf("recording after blocked opener count=%d complete=%v warnings=%v", count, reader.Complete(), reader.Warnings())
	}
}

func TestRunTrackWebBlockedOpenerErrorsAndCancellation(t *testing.T) {
	t.Run("server error completes promptly with blocked opener", func(t *testing.T) {
		openStarted := make(chan struct{})
		release := make(chan struct{})
		openerExited := make(chan struct{})
		var releaseOnce sync.Once
		releaseOpener := func() { releaseOnce.Do(func() { close(release) }) }
		defer releaseOpener()
		opener := func(context.Context, string) error {
			close(openStarted)
			<-release
			close(openerExited)
			return nil
		}
		serveErr := errors.New("serve failed")
		server := &fakeLiveBrowserServer{
			url: "http://127.0.0.1:9000/s/blocked-server/",
			serve: func(context.Context) error {
				<-openStarted
				return serveErr
			},
		}
		trackerStopped := make(chan struct{})
		var stderr syncBuffer
		done := make(chan error, 1)
		start := time.Now()
		go func() {
			done <- runTrackWeb(context.Background(), &stderr, server, nil, opener, func(ctx context.Context, _ func(flight.Snapshot) error) error {
				<-ctx.Done()
				close(trackerStopped)
				return ctx.Err()
			})
		}()
		select {
		case err := <-done:
			if !errors.Is(err, serveErr) || errors.Is(err, context.Canceled) {
				t.Fatalf("server failure error = %v", err)
			}
			if elapsed := time.Since(start); elapsed > 2*time.Second {
				t.Fatalf("server failure waited %s for blocked opener", elapsed)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("runTrackWeb hung on blocked opener after server error")
		}
		waitTestSignal(t, trackerStopped, "tracker cancellation after server error")
		releaseOpener()
		waitTestSignal(t, openerExited, "opener cleanup after server error")
		if stderr.String() != "Live browser view: "+server.url+"\n" {
			t.Fatalf("unexpected stderr after server error: %q", stderr.String())
		}
	})

	t.Run("tracker error completes promptly with blocked opener", func(t *testing.T) {
		openStarted := make(chan struct{})
		release := make(chan struct{})
		openerExited := make(chan struct{})
		var releaseOnce sync.Once
		releaseOpener := func() { releaseOnce.Do(func() { close(release) }) }
		defer releaseOpener()
		opener := func(context.Context, string) error {
			close(openStarted)
			<-release
			close(openerExited)
			return nil
		}
		trackerErr := errors.New("tracker failed")
		serveStopped := make(chan struct{})
		server := &fakeLiveBrowserServer{
			url: "http://127.0.0.1:9000/s/blocked-tracker/",
			serve: func(ctx context.Context) error {
				<-openStarted
				<-ctx.Done()
				close(serveStopped)
				return nil
			},
		}
		var stderr syncBuffer
		done := make(chan error, 1)
		start := time.Now()
		go func() {
			done <- runTrackWeb(context.Background(), &stderr, server, nil, opener, func(ctx context.Context, _ func(flight.Snapshot) error) error {
				<-openStarted
				return trackerErr
			})
		}()
		select {
		case err := <-done:
			if !errors.Is(err, trackerErr) {
				t.Fatalf("tracker failure error = %v", err)
			}
			if elapsed := time.Since(start); elapsed > 2*time.Second {
				t.Fatalf("tracker failure waited %s for blocked opener", elapsed)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("runTrackWeb hung on blocked opener after tracker error")
		}
		waitTestSignal(t, serveStopped, "server shutdown after tracker error")
		releaseOpener()
		waitTestSignal(t, openerExited, "opener cleanup after tracker error")
		if stderr.String() != "Live browser view: "+server.url+"\n" {
			t.Fatalf("unexpected stderr after tracker error: %q", stderr.String())
		}
	})

	t.Run("parent cancellation completes promptly with blocked opener", func(t *testing.T) {
		openStarted := make(chan struct{})
		release := make(chan struct{})
		openerExited := make(chan struct{})
		var releaseOnce sync.Once
		releaseOpener := func() { releaseOnce.Do(func() { close(release) }) }
		defer releaseOpener()
		opener := func(context.Context, string) error {
			close(openStarted)
			<-release
			close(openerExited)
			return nil
		}
		serveStarted := make(chan struct{})
		serveStopped := make(chan struct{})
		trackerStarted := make(chan struct{})
		trackerStopped := make(chan struct{})
		server := &fakeLiveBrowserServer{
			url: "http://127.0.0.1:9000/s/blocked-cancel/",
			serve: func(ctx context.Context) error {
				close(serveStarted)
				<-ctx.Done()
				close(serveStopped)
				return nil
			},
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var stderr syncBuffer
		done := make(chan error, 1)
		go func() {
			done <- runTrackWeb(ctx, &stderr, server, nil, opener, func(ctx context.Context, _ func(flight.Snapshot) error) error {
				close(trackerStarted)
				<-ctx.Done()
				close(trackerStopped)
				return ctx.Err()
			})
		}()
		waitTestSignal(t, openStarted, "blocking opener start")
		waitTestSignal(t, serveStarted, "server start")
		waitTestSignal(t, trackerStarted, "tracker start")
		start := time.Now()
		cancel()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("cancellation error = %v, want context.Canceled", err)
			}
			if elapsed := time.Since(start); elapsed > 2*time.Second {
				t.Fatalf("cancellation waited %s for blocked opener", elapsed)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("runTrackWeb hung on blocked opener during cancellation")
		}
		select {
		case <-serveStopped:
		default:
			t.Fatal("server not stopped before cancellation return")
		}
		select {
		case <-trackerStopped:
		default:
			t.Fatal("tracker not stopped before cancellation return")
		}
		releaseOpener()
		waitTestSignal(t, openerExited, "opener cleanup after cancellation")
		if stderr.String() != "Live browser view: "+server.url+"\n" {
			t.Fatalf("unexpected stderr after cancellation: %q", stderr.String())
		}
	})

	t.Run("blocking opener failure warns while tracker remains active", func(t *testing.T) {
		openCalled := make(chan string, 1)
		failOpen := make(chan struct{})
		opener := func(_ context.Context, rawURL string) error {
			openCalled <- rawURL
			<-failOpen
			return fmt.Errorf("launcher failed for %s token %s", rawURL, liveCapabilityToken(rawURL))
		}
		emitted := make(chan struct{})
		trackerStopped := make(chan struct{})
		server := &fakeLiveBrowserServer{url: "http://127.0.0.1:9000/s/blocked-warning/"}
		recorder := &fakeLiveSnapshotRecorder{}
		var stderr syncBuffer
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			done <- runTrackWeb(ctx, &stderr, server, recorder, opener, func(ctx context.Context, emit func(flight.Snapshot) error) error {
				if err := emit(flight.Snapshot{Query: "abc001", Source: "ADSB.lol"}); err != nil {
					return err
				}
				close(emitted)
				<-ctx.Done()
				close(trackerStopped)
				return ctx.Err()
			})
		}()
		var rawURL string
		select {
		case rawURL = <-openCalled:
		case <-time.After(2 * time.Second):
			t.Fatal("blocking opener was not called")
		}
		waitTestSignal(t, emitted, "tracker emission while opener blocked")
		waitForOutput(t, &stderr, "Live browser view: "+rawURL, 2*time.Second)
		if len(recorder.written()) != 1 {
			t.Fatalf("recorded snapshots while opener blocked = %d, want 1", len(recorder.written()))
		}
		close(failOpen)
		waitForOutput(t, &stderr, "warning: could not open the live browser view automatically:", 2*time.Second)
		lines := strings.Split(strings.TrimSpace(stderr.String()), "\n")
		token := liveCapabilityToken(rawURL)
		if len(lines) != 2 || lines[0] != "Live browser view: "+rawURL ||
			!strings.HasPrefix(lines[1], "warning: could not open the live browser view automatically: ") ||
			strings.Contains(lines[1], token) || !strings.Contains(lines[1], "[redacted]") {
			t.Fatalf("warning malformed or leaked token: %q", stderr.String())
		}
		if strings.Count(stderr.String(), token) != 1 {
			t.Fatalf("capability token echoed outside URL line: %q", stderr.String())
		}
		select {
		case <-trackerStopped:
			t.Fatal("tracker stopped before warning failure scenario finished")
		default:
		}
		cancel()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("run after warning cancellation = %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("run hung after warning cancellation")
		}
		waitTestSignal(t, trackerStopped, "tracker cleanup after warning scenario")
	})
}

func TestTrackWebNoOpenSkipsBlockingOpener(t *testing.T) {
	originalTransport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = originalTransport })
	originalServer := newTrackLiveServer
	t.Cleanup(func() { newTrackLiveServer = originalServer })
	originalOpener := openTrackLiveBrowser
	t.Cleanup(func() { openTrackLiveBrowser = originalOpener })

	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "api.adsb.lol" || r.URL.Path != "/v2/hex/abc001" {
			return nil, fmt.Errorf("unexpected request: %s", r.URL)
		}
		return mockResponse(r, http.StatusOK, liveTrackBody()), nil
	})
	publishedCh := make(chan struct{}, 1)
	newTrackLiveServer = func(options trackweb.LiveOptions) (liveBrowserServer, error) {
		server, err := trackweb.NewLiveServer(options)
		if err != nil {
			return nil, err
		}
		return &observedLiveServer{LiveServer: server, onPublish: func(flight.Snapshot) {
			select {
			case publishedCh <- struct{}{}:
			default:
			}
		}}, nil
	}
	openerCalled := make(chan struct{}, 1)
	openTrackLiveBrowser = func(ctx context.Context, _ string) error {
		select {
		case openerCalled <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var out, stderr syncBuffer
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, []string{"track", "--hex", "abc001", "--web", "--no-open"}, &out, &stderr)
	}()
	select {
	case <-publishedCh:
	case err := <-done:
		t.Fatalf("Run ended before publish: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for publish with --no-open")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Run with --no-open after cancellation = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run hung with --no-open")
	}
	if len(openerCalled) != 0 {
		t.Fatal("--no-open invoked the blocking opener")
	}
	if out.String() != "" || strings.Count(stderr.String(), "Live browser view: ") != 1 || strings.Contains(stderr.String(), "warning:") {
		t.Fatalf("unexpected output with --no-open: out=%q stderr=%q", out.String(), stderr.String())
	}
}

func TestRunTrackWebSuppressesNonContextOpenerErrorOnShutdown(t *testing.T) {
	openerStarted := make(chan struct{})
	openerDone := make(chan struct{})
	openerErr := errors.New("signal: killed")
	opener := func(ctx context.Context, _ string) error {
		close(openerStarted)
		<-ctx.Done()
		close(openerDone)
		return openerErr
	}
	serveStarted := make(chan struct{})
	serveStopped := make(chan struct{})
	trackerStarted := make(chan struct{})
	trackerStopped := make(chan struct{})
	server := &fakeLiveBrowserServer{
		url: "http://127.0.0.1:9000/s/canceled-opener-error/",
		serve: func(ctx context.Context) error {
			close(serveStarted)
			<-ctx.Done()
			close(serveStopped)
			return nil
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stderr syncBuffer
	done := make(chan error, 1)
	go func() {
		done <- runTrackWeb(ctx, &stderr, server, nil, opener, func(ctx context.Context, _ func(flight.Snapshot) error) error {
			close(trackerStarted)
			<-ctx.Done()
			close(trackerStopped)
			return ctx.Err()
		})
	}()
	waitTestSignal(t, openerStarted, "opener start")
	waitTestSignal(t, serveStarted, "server start")
	waitTestSignal(t, trackerStarted, "tracker start")
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("runTrackWeb did not return after cancellation")
	}
	waitTestSignal(t, openerDone, "opener cleanup")
	select {
	case <-serveStopped:
	default:
		t.Fatal("server did not stop")
	}
	select {
	case <-trackerStopped:
	default:
		t.Fatal("tracker did not stop")
	}
	if stderr.String() != "Live browser view: "+server.url+"\n" {
		t.Fatalf("canceled opener error produced unexpected stderr: %q", stderr.String())
	}
}

func TestLiveBrowserOpenerHelperProcess(t *testing.T) {
	if os.Getenv("AEROLATCH_LIVE_OPENER_HELPER") != "1" {
		t.Skip("live browser opener helper process")
	}
	_, _ = fmt.Fprintln(os.Stdout, "AEROLATCH_OPENER_READY")
	time.Sleep(time.Hour)
}

func TestDefaultOpenTrackLiveBrowserCancellationNormalizesError(t *testing.T) {
	originalCommand := newLiveBrowserCommand
	t.Cleanup(func() { newLiveBrowserCommand = originalCommand })
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = reader.Close()
		_ = writer.Close()
	})
	ready := make(chan bool, 1)
	go func() {
		scanner := bufio.NewScanner(reader)
		for scanner.Scan() {
			if strings.Contains(scanner.Text(), "AEROLATCH_OPENER_READY") {
				ready <- true
				return
			}
		}
		ready <- false
	}()
	newLiveBrowserCommand = func(ctx context.Context, _ string, _ ...string) *exec.Cmd {
		command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestLiveBrowserOpenerHelperProcess$")
		command.Env = append(os.Environ(), "AEROLATCH_LIVE_OPENER_HELPER=1")
		command.Stdout = writer
		return command
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- defaultOpenTrackLiveBrowser(ctx, "http://127.0.0.1:9000/s/secret-opener-token/")
	}()
	select {
	case ok := <-ready:
		if !ok {
			t.Fatal("opener helper exited before signaling readiness")
		}
	case <-time.After(10 * time.Second):
		cancel()
		t.Fatal("opener helper did not signal readiness")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled default opener error = %v, want context.Canceled", err)
		}
		if strings.Contains(err.Error(), "secret-opener-token") {
			t.Fatalf("canceled default opener error leaked token: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("default opener did not return after cancellation")
	}
}
