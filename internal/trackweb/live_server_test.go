package trackweb

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"aerolatch/internal/flight"
)

func liveLocalClient() *http.Client {
	return &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 5 * time.Second}
}

func liveSSEClient() *http.Client {
	return &http.Client{Transport: &http.Transport{Proxy: nil}}
}

func startLiveTestServer(t *testing.T, options LiveOptions) (*LiveServer, string, func() error) {
	t.Helper()
	server, err := NewLiveServer(options)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- server.Serve(ctx)
	}()
	var once sync.Once
	var serveErr error
	stop := func() error {
		once.Do(func() {
			cancel()
			select {
			case serveErr = <-done:
			case <-time.After(10 * time.Second):
				serveErr = errors.New("timed out waiting for live server shutdown")
				_ = server.Close()
			}
			_ = server.Close()
		})
		return serveErr
	}
	t.Cleanup(func() {
		_ = stop()
	})
	return server, server.URL(), stop
}

type liveSSEBlock struct {
	Retry    string
	Event    string
	Data     string
	Comments []string
}

type liveSSEBlockResult struct {
	block liveSSEBlock
	err   error
}

type liveSSEStream struct {
	reader      *bufio.Reader
	blocks      chan liveSSEBlockResult
	stop        chan struct{}
	done        chan struct{}
	closeOnce   sync.Once
	terminalErr error
}

var errLiveSSEStreamClosed = errors.New("live SSE stream closed")

func newLiveSSEStream(reader *bufio.Reader) *liveSSEStream {
	stream := &liveSSEStream{
		reader: reader,
		blocks: make(chan liveSSEBlockResult, 1),
		stop:   make(chan struct{}),
		done:   make(chan struct{}),
	}
	go stream.pump()
	return stream
}

func (s *liveSSEStream) pump() {
	defer close(s.done)
	for {
		select {
		case <-s.stop:
			s.terminalErr = errLiveSSEStreamClosed
			return
		default:
		}
		block, err := readLiveSSEBlockSync(s.reader)
		if err != nil {
			s.terminalErr = err
		}
		select {
		case s.blocks <- liveSSEBlockResult{block: block, err: err}:
		case <-s.stop:
			s.terminalErr = errLiveSSEStreamClosed
			return
		}
		if err != nil {
			return
		}
	}
}

func (s *liveSSEStream) next(timeout time.Duration) (liveSSEBlock, error) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case result := <-s.blocks:
		return result.block, result.err
	case <-s.done:
		select {
		case result := <-s.blocks:
			return result.block, result.err
		default:
			return liveSSEBlock{}, s.terminalErr
		}
	case <-timer.C:
		return liveSSEBlock{}, errors.New("timed out reading SSE block")
	}
}

func (s *liveSSEStream) Close() {
	s.closeOnce.Do(func() { close(s.stop) })
	<-s.done
}

func readLiveSSEBlockSync(reader *bufio.Reader) (liveSSEBlock, error) {
	block := liveSSEBlock{}
	for {
		line, err := reader.ReadString('\n')
		if err != nil && len(line) == 0 {
			return block, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			if block.Event != "" || block.Data != "" || block.Retry != "" || len(block.Comments) > 0 {
				return block, nil
			}
			if err != nil {
				return block, err
			}
			continue
		}
		switch {
		case strings.HasPrefix(line, ":"):
			block.Comments = append(block.Comments, strings.TrimSpace(strings.TrimPrefix(line, ":")))
		case strings.HasPrefix(line, "retry:"):
			block.Retry = strings.TrimSpace(strings.TrimPrefix(line, "retry:"))
		case strings.HasPrefix(line, "event:"):
			block.Event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			value := strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " ")
			if block.Data != "" {
				block.Data += "\n"
			}
			block.Data += value
		}
		if err != nil {
			return block, err
		}
	}
}

func readLiveSSEBlock(stream *liveSSEStream, timeout time.Duration) (liveSSEBlock, error) {
	return stream.next(timeout)
}

func openLiveSSE(t *testing.T, baseURL string) (*http.Response, *liveSSEStream, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(baseURL, "/")+"/events", nil)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	response, err := liveSSEClient().Do(request)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		cancel()
		t.Fatalf("SSE status = %d, want 200", response.StatusCode)
	}
	stream := newLiveSSEStream(bufio.NewReader(response.Body))
	cleanup := func() {
		cancel()
		response.Body.Close()
		stream.Close()
	}
	return response, stream, cleanup
}

func readLiveStateEvent(t *testing.T, reader *liveSSEStream) liveState {
	t.Helper()
	block, err := readLiveSSEBlock(reader, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if block.Event != "state" {
		t.Fatalf("event = %q, want state; data=%s", block.Event, block.Data)
	}
	var state liveState
	if err := json.Unmarshal([]byte(block.Data), &state); err != nil {
		t.Fatalf("state JSON: %v (%s)", err, block.Data)
	}
	return state
}

func readLiveUpdateEvent(t *testing.T, reader *liveSSEStream) liveUpdate {
	t.Helper()
	block, err := readLiveSSEBlock(reader, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if block.Event != "update" {
		t.Fatalf("event = %q, want update; data=%s", block.Event, block.Data)
	}
	var update liveUpdate
	if err := json.Unmarshal([]byte(block.Data), &update); err != nil {
		t.Fatalf("update JSON: %v (%s)", err, block.Data)
	}
	return update
}

func assertLiveSecurityHeaders(t *testing.T, header http.Header, sse bool) {
	t.Helper()
	if got := header.Get("Content-Security-Policy"); got != liveCSP {
		t.Fatalf("CSP = %q, want %q", got, liveCSP)
	}
	if got := header.Get("Referrer-Policy"); got != "no-referrer" {
		t.Fatalf("Referrer-Policy = %q", got)
	}
	if got := header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q", got)
	}
	if got := header.Get("X-Frame-Options"); got != "DENY" {
		t.Fatalf("X-Frame-Options = %q", got)
	}
	if got := header.Get("Cross-Origin-Opener-Policy"); got != "same-origin" {
		t.Fatalf("COOP = %q", got)
	}
	if got := header.Get("Cross-Origin-Resource-Policy"); got != "same-origin" {
		t.Fatalf("CORP = %q", got)
	}
	if got := header.Get("Permissions-Policy"); got != "geolocation=(), camera=(), microphone=()" {
		t.Fatalf("Permissions-Policy = %q", got)
	}
	cache := header.Get("Cache-Control")
	if !strings.Contains(cache, "no-store") || (sse && !strings.Contains(cache, "no-cache")) {
		t.Fatalf("Cache-Control = %q (sse=%v)", cache, sse)
	}
	if header.Get("Access-Control-Allow-Origin") != "" || header.Get("Set-Cookie") != "" {
		t.Fatalf("unexpected CORS/cookie headers: %v", header)
	}
	if sse {
		if header.Get("Content-Type") != "text/event-stream" {
			t.Fatalf("SSE Content-Type = %q", header.Get("Content-Type"))
		}
		if header.Get("X-Accel-Buffering") != "no" {
			t.Fatalf("X-Accel-Buffering = %q", header.Get("X-Accel-Buffering"))
		}
	}
}

func getLiveHTTP(t *testing.T, method, target string) *http.Response {
	t.Helper()
	request, err := http.NewRequest(method, target, nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := liveLocalClient().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	return response
}

func serveLiveDirect(server *LiveServer, method, host, path string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, "http://"+server.addr+path, nil)
	request.Host = host
	recorder := httptest.NewRecorder()
	server.serveHTTP(recorder, request)
	return recorder
}

type liveSSETrackedBlockingReader struct {
	started chan struct{}
	release chan struct{}
	mu      sync.Mutex
	active  int
	max     int
	reads   int
}

func (r *liveSSETrackedBlockingReader) Read([]byte) (int, error) {
	r.mu.Lock()
	r.active++
	r.reads++
	if r.active > r.max {
		r.max = r.active
	}
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.active--
		r.mu.Unlock()
	}()
	select {
	case r.started <- struct{}{}:
	default:
	}
	<-r.release
	return 0, io.EOF
}

func (r *liveSSETrackedBlockingReader) snapshot() (active, max, reads int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.active, r.max, r.reads
}

func TestLiveSSEStreamTimeoutsDoNotSpawnConcurrentReadersAndCloseJoinsPump(t *testing.T) {
	tracked := &liveSSETrackedBlockingReader{
		started: make(chan struct{}, 1),
		release: make(chan struct{}),
	}
	stream := newLiveSSEStream(bufio.NewReader(tracked))
	select {
	case <-tracked.started:
	case <-time.After(time.Second):
		t.Fatal("live SSE pump did not start reading")
	}
	for attempt := 0; attempt < 5; attempt++ {
		block, err := readLiveSSEBlock(stream, 20*time.Millisecond)
		if err == nil || !strings.Contains(err.Error(), "timed out") {
			t.Fatalf("timeout %d: block = %+v, err = %v", attempt, block, err)
		}
	}
	active, maxActive, reads := tracked.snapshot()
	if maxActive != 1 || reads != 1 || active != 1 {
		t.Fatalf("timeouts spawned concurrent readers: active=%d max=%d reads=%d", active, maxActive, reads)
	}
	close(tracked.release)
	stream.Close()
	select {
	case <-stream.done:
	default:
		t.Fatal("stream pump was not joined on close")
	}
	if active, _, _ := tracked.snapshot(); active != 0 {
		t.Fatalf("reader still active after close: %d", active)
	}
}

func TestLiveServerURLTokenRoutingAssetsAndHeaders(t *testing.T) {
	server, baseURL, _ := startLiveTestServer(t, liveTestOptions())
	parsed, err := url.Parse(baseURL)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Scheme != "http" || parsed.Hostname() != "127.0.0.1" || parsed.Port() == "" {
		t.Fatalf("URL = %q", baseURL)
	}
	if !strings.HasPrefix(parsed.Path, "/s/") || !strings.HasSuffix(parsed.Path, "/") {
		t.Fatalf("URL path = %q", parsed.Path)
	}
	token := strings.TrimSuffix(strings.TrimPrefix(parsed.Path, "/s/"), "/")
	if len(token) != 43 || !regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`).MatchString(token) {
		t.Fatalf("token format/length = %q (%d)", token, len(token))
	}
	second, err := NewLiveServer(liveTestOptions())
	if err != nil {
		t.Fatal(err)
	}
	if second.URL() == baseURL {
		t.Fatal("two servers generated the same capability URL")
	}
	if err := second.Close(); err != nil {
		t.Fatalf("early Close = %v", err)
	}
	if err := second.Close(); err != nil {
		t.Fatalf("second Close = %v", err)
	}

	response := getLiveHTTP(t, http.MethodGet, baseURL)
	body, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatalf("page status/type = %d/%q", response.StatusCode, response.Header.Get("Content-Type"))
	}
	assertLiveSecurityHeaders(t, response.Header, false)
	html := string(body)
	for _, want := range []string{
		`id="live-connection"`, `id="live-plot"`, `id="live-marker"`, `id="live-telemetry-callsign"`,
		`id="live-telemetry-vertical-rate"`, `id="live-fix-details-values"`, `id="live-fix-details-values" hidden`,
		`id="live-follow"`, `id="live-follow-note"`, `id="live-reduced-motion-note"`,
		`id="load-basemap"`, `id="basemap-map"`, `id="basemap-status"`, `id="basemap-notice"`,
		`src="assets/live_core.js"`, `src="assets/live_app.js"`, `src="assets/live_map_app.js"`, `href="assets/LICENSE-maplibre-gl.txt"`,
		"Load OpenFreeMap basemap", "reveal your IP address and the map area you view",
		"loopback-only", "Before basemap opt-in this viewer makes no external requests",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("page missing %q", want)
		}
	}
	if strings.Contains(html, token) {
		t.Error("page body unexpectedly contains capability token")
	}
	if strings.Contains(html, `src="https://`) || strings.Contains(html, `href="https://`) {
		t.Error("page loads an external script or stylesheet before basemap opt-in")
	}

	headRequest, _ := http.NewRequest(http.MethodHead, baseURL, nil)
	headResponse, err := liveLocalClient().Do(headRequest)
	if err != nil {
		t.Fatal(err)
	}
	headBody, _ := io.ReadAll(headResponse.Body)
	headResponse.Body.Close()
	if headResponse.StatusCode != http.StatusOK || len(headBody) != 0 {
		t.Fatalf("HEAD page status/body = %d/%d", headResponse.StatusCode, len(headBody))
	}
	assertLiveSecurityHeaders(t, headResponse.Header, false)

	for _, method := range []string{http.MethodPost, http.MethodPut} {
		methodResponse := getLiveHTTP(t, method, baseURL)
		methodBody, _ := io.ReadAll(methodResponse.Body)
		methodResponse.Body.Close()
		if methodResponse.StatusCode != http.StatusMethodNotAllowed || methodResponse.Header.Get("Allow") != "GET, HEAD" {
			t.Fatalf("%s page = %d Allow=%q body=%s", method, methodResponse.StatusCode, methodResponse.Header.Get("Allow"), methodBody)
		}
		assertLiveSecurityHeaders(t, methodResponse.Header, false)
	}
	eventsPath := strings.TrimSuffix(baseURL, "/") + "/events"
	postEvents := getLiveHTTP(t, http.MethodPost, eventsPath)
	postEvents.Body.Close()
	if postEvents.StatusCode != http.StatusMethodNotAllowed || postEvents.Header.Get("Allow") != "GET" {
		t.Fatalf("POST events = %d Allow=%q", postEvents.StatusCode, postEvents.Header.Get("Allow"))
	}
	headEvents := getLiveHTTP(t, http.MethodHead, eventsPath)
	headEvents.Body.Close()
	if headEvents.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("HEAD events = %d, want 405", headEvents.StatusCode)
	}

	assets := map[string]string{
		"live_app.js":             liveAppJS,
		"live_map_app.js":         liveMapAppJS,
		"maplibre-gl.js":          strings.ReplaceAll(mapLibreGLJS, "</script", "<\\/script"),
		"maplibre-gl.css":         mapLibreGLCSS,
		"LICENSE-maplibre-gl.txt": mapLibreGLLicense,
	}
	for name, expected := range assets {
		assetResponse := getLiveHTTP(t, http.MethodGet, strings.TrimSuffix(baseURL, "/")+"/assets/"+name)
		assetBody, _ := io.ReadAll(assetResponse.Body)
		assetResponse.Body.Close()
		if assetResponse.StatusCode != http.StatusOK || string(assetBody) != expected {
			t.Fatalf("asset %s status=%d len=%d want=%d", name, assetResponse.StatusCode, len(assetBody), len(expected))
		}
		if assetResponse.Header.Get("Content-Length") != fmt.Sprintf("%d", len(expected)) {
			t.Fatalf("asset %s content length = %q", name, assetResponse.Header.Get("Content-Length"))
		}
		assertLiveSecurityHeaders(t, assetResponse.Header, false)
		headAsset, _ := http.NewRequest(http.MethodHead, strings.TrimSuffix(baseURL, "/")+"/assets/"+name, nil)
		headAssetResp, err := liveLocalClient().Do(headAsset)
		if err != nil {
			t.Fatal(err)
		}
		headAssetBody, _ := io.ReadAll(headAssetResp.Body)
		headAssetResp.Body.Close()
		if headAssetResp.StatusCode != http.StatusOK || len(headAssetBody) != 0 {
			t.Fatalf("HEAD asset %s = %d/%d", name, headAssetResp.StatusCode, len(headAssetBody))
		}
	}
	postAsset := getLiveHTTP(t, http.MethodPost, strings.TrimSuffix(baseURL, "/")+"/assets/live_app.js")
	postAsset.Body.Close()
	if postAsset.StatusCode != http.StatusMethodNotAllowed || postAsset.Header.Get("Allow") != "GET, HEAD" {
		t.Fatalf("POST asset = %d Allow=%q", postAsset.StatusCode, postAsset.Header.Get("Allow"))
	}

	// Uniform generic 404s for wrong/missing token and unknown/traversal paths.
	notFoundBodies := []string{}
	for _, target := range []string{
		"/", "/s/", "/s/wrongtoken/", "/s/wrongtoken/events", "/s/wrongtoken/assets/live_app.js",
		parsed.Path + "unknown", parsed.Path + "assets/unknown.js",
		parsed.Path + "assets/../live_app.js", parsed.Path + "assets/%2e%2e/live_app.js",
	} {
		recorder := serveLiveDirect(server, http.MethodGet, server.addr, target)
		if recorder.Code != http.StatusNotFound {
			t.Fatalf("path %q status = %d, want 404", target, recorder.Code)
		}
		assertLiveSecurityHeaders(t, recorder.Header(), false)
		body := recorder.Body.String()
		if strings.Contains(body, token) {
			t.Fatalf("404 body leaked token for %q", target)
		}
		notFoundBodies = append(notFoundBodies, body)
	}
	for index := 1; index < len(notFoundBodies); index++ {
		if notFoundBodies[index] != notFoundBodies[0] {
			t.Fatalf("404 bodies differ: %q vs %q", notFoundBodies[0], notFoundBodies[index])
		}
	}

	// Foreign Host header is rejected with security headers.
	foreignRequest, _ := http.NewRequest(http.MethodGet, baseURL, nil)
	foreignRequest.Host = "evil.example"
	foreignResponse, err := liveLocalClient().Do(foreignRequest)
	if err != nil {
		t.Fatal(err)
	}
	foreignBody, _ := io.ReadAll(foreignResponse.Body)
	foreignResponse.Body.Close()
	if foreignResponse.StatusCode != http.StatusForbidden || strings.Contains(string(foreignBody), token) {
		t.Fatalf("foreign host = %d body=%q", foreignResponse.StatusCode, foreignBody)
	}
	assertLiveSecurityHeaders(t, foreignResponse.Header, false)
	localhostURL := strings.Replace(baseURL, "127.0.0.1", "localhost", 1)
	localhostRequest, _ := http.NewRequest(http.MethodGet, localhostURL, nil)
	localhostResponse, err := liveLocalClient().Do(localhostRequest)
	if err != nil {
		t.Fatal(err)
	}
	localhostResponse.Body.Close()
	if localhostResponse.StatusCode != http.StatusForbidden {
		t.Fatalf("localhost Host status = %d, want 403", localhostResponse.StatusCode)
	}
}

func TestLiveServerHTMLEscapingAndAttribution(t *testing.T) {
	options := liveTestOptions()
	options.Query = `<script>alert("query")</script>`
	options.Callsign = `CALL<&>"'marker`
	options.Provider = `provider<script>marker</script>`
	server, baseURL, _ := startLiveTestServer(t, options)
	response := getLiveHTTP(t, http.MethodGet, baseURL)
	body, _ := io.ReadAll(response.Body)
	response.Body.Close()
	html := string(body)
	if strings.Contains(html, `<script>alert("query")</script>`) || strings.Contains(html, `<script>marker</script>`) {
		t.Fatal("hostile metadata was not HTML-escaped")
	}
	if !strings.Contains(html, `&lt;script&gt;alert(&#34;query&#34;)&lt;/script&gt;`) {
		t.Fatalf("escaped query missing from page: %s", html)
	}
	if !strings.Contains(html, `CALL&lt;&amp;&gt;&#34;&#39;marker`) && !strings.Contains(html, `CALL&lt;&amp;&gt;`) {
		t.Fatalf("escaped callsign missing from page")
	}

	attrs, ok := liveAssetFor("live_app.js")
	if !ok || !strings.Contains(attrs.body, "textContent") || strings.Contains(attrs.body, "innerHTML") {
		t.Fatal("live_app.js must use safe DOM text APIs only")
	}
	mapAttrs, ok := liveAssetFor("live_map_app.js")
	if !ok || !strings.Contains(mapAttrs.body, "setData") || strings.Contains(mapAttrs.body, "innerHTML") {
		t.Fatal("live_map_app.js must be allowlisted and use safe DOM APIs")
	}

	// Recording/snapshot-derived text stays escaped in SSE JSON and rendered as text.
	sseResponse, reader, closeSSE := openLiveSSE(t, baseURL)
	defer closeSSE()
	assertLiveSecurityHeaders(t, sseResponse.Header, true)
	_ = readLiveStateEvent(t, reader)
	hostile := liveTestSnapshot(time.Now().UTC(), time.Now().UTC(), "abc001", 50, 10)
	hostile.Aircraft[0].Callsign = `<script>alert("callsign")</script>`
	hostile.Aircraft[0].Registration = `<img src=x onerror=alert(1)>`
	hostile.Tracking.Reason = `<b>reason</b>`
	server.Publish(hostile)
	block, err := readLiveSSEBlock(reader, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if block.Event != "update" || strings.Contains(block.Data, "<script>") || strings.Contains(block.Data, "<img") ||
		!strings.Contains(block.Data, `\u003cscript\u003e`) || !strings.Contains(block.Data, `\u003cimg`) {
		t.Fatalf("hostile snapshot JSON was not escaped: %s", block.Data)
	}
}

func TestLiveServerProviderAttribution(t *testing.T) {
	for _, tc := range []struct {
		name     string
		provider string
		want     []string
	}{
		{name: "adsb.lol", provider: "ADSB.lol", want: []string{"ADSB.lol", "Open Database License (ODbL)", "https://www.adsb.lol", "https://opendatacommons.org/licenses/odbl/1-0/"}},
		{name: "adsb.fi", provider: "ADSB.fi", want: []string{"ADSB.fi", "https://adsb.fi"}},
		{name: "other", provider: "ExampleProvider", want: []string{"ExampleProvider"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			options := liveTestOptions()
			options.Provider = tc.provider
			_, baseURL, _ := startLiveTestServer(t, options)
			response := getLiveHTTP(t, http.MethodGet, baseURL)
			body, _ := io.ReadAll(response.Body)
			response.Body.Close()
			for _, want := range tc.want {
				if !strings.Contains(string(body), want) {
					t.Errorf("page missing attribution %q", want)
				}
			}
		})
	}
}

func TestLiveServerSSEInitialStateUpdatesCoalescingAndResync(t *testing.T) {
	// Coalescing itself is opportunistic at the HTTP subscriber boundary:
	// verify revision progression and coalesced delta construction directly
	// without relying on subscriber scheduling.
	t.Run("deterministic coalesced state and delta construction", func(t *testing.T) {
		options := liveTestOptions()
		options.MaxFixes = 3
		base := time.Date(2026, 12, 26, 16, 0, 0, 0, time.UTC)
		now := base.Add(time.Second)
		initial := newLiveState(options, flight.Snapshot{}, base)
		state1 := nextLiveState(initial, options, liveTestSnapshot(base, base, "abc001", 50, 10), now)
		state2 := nextLiveState(state1, options, liveTestSnapshot(base.Add(10*time.Second), base.Add(10*time.Second), "abc001", 50.1, 10.1), now.Add(10*time.Second))
		state3 := nextLiveState(state2, options, liveTestSnapshot(base.Add(20*time.Second), base.Add(20*time.Second), "abc001", 50.2, 10.2), now.Add(20*time.Second))
		if state1.Revision != 1 || state2.Revision != 2 || state3.Revision != 3 {
			t.Fatalf("state revisions = %d/%d/%d, want 1/2/3", state1.Revision, state2.Revision, state3.Revision)
		}
		fixIDs := func(fixes []liveFix) []int {
			ids := make([]int, len(fixes))
			for i, fix := range fixes {
				ids[i] = fix.ID
			}
			return ids
		}
		if got := fixIDs(state1.Fixes); len(got) != 1 || got[0] != 1 {
			t.Fatalf("state1 fixes = %v", got)
		}
		if got := fixIDs(state2.Fixes); len(got) != 2 || got[0] != 1 || got[1] != 2 {
			t.Fatalf("state2 fixes = %v", got)
		}
		if got := fixIDs(state3.Fixes); len(got) != 3 || got[0] != 1 || got[1] != 2 || got[2] != 3 {
			t.Fatalf("state3 fixes = %v", got)
		}
		// A subscriber that last observed revision 1 receives both new fixes
		// in one coalesced delta when it reads after both publishes.
		coalesced := buildLiveUpdate(latestFixID(state1.Fixes), state3)
		if coalesced.Revision != 3 || len(coalesced.Fixes) != 2 ||
			coalesced.Fixes[0].ID != 2 || coalesced.Fixes[1].ID != 3 ||
			coalesced.Segments == nil || coalesced.Gaps == nil || coalesced.Projection == nil ||
			!coalesced.Projection.Fitted || coalesced.Telemetry.CurrentFixID != 3 {
			t.Fatalf("deterministic coalesced delta = %+v", coalesced)
		}
		// The split delta path (revision 2 then revision 3) delivers the same
		// ordered fixes with full view payloads for each new fix.
		second := buildLiveUpdate(latestFixID(state1.Fixes), state2)
		third := buildLiveUpdate(latestFixID(state2.Fixes), state3)
		if second.Revision != 2 || len(second.Fixes) != 1 || second.Fixes[0].ID != 2 ||
			second.Segments == nil || second.Gaps == nil || second.Projection == nil {
			t.Fatalf("deterministic revision-2 delta = %+v", second)
		}
		if third.Revision != 3 || len(third.Fixes) != 1 || third.Fixes[0].ID != 3 ||
			third.Segments == nil || third.Gaps == nil || third.Projection == nil {
			t.Fatalf("deterministic revision-3 delta = %+v", third)
		}
		if got := append(fixIDs(second.Fixes), fixIDs(third.Fixes)...); len(got) != 2 || got[0] != 2 || got[1] != 3 {
			t.Fatalf("split delta fix progression = %v, want [2 3]", got)
		}
	})

	options := liveTestOptions()
	options.MaxFixes = 3
	server, baseURL, _ := startLiveTestServer(t, options)
	response, reader, closeSSE := openLiveSSE(t, baseURL)
	defer closeSSE()
	assertLiveSecurityHeaders(t, response.Header, true)
	initialBlock, err := readLiveSSEBlock(reader, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if initialBlock.Retry != fmt.Sprintf("%d", liveRetryHintMilliseconds) || initialBlock.Event != "state" {
		t.Fatalf("initial SSE block = %+v", initialBlock)
	}
	var initialState liveState
	if err := json.Unmarshal([]byte(initialBlock.Data), &initialState); err != nil {
		t.Fatal(err)
	}
	if initialState.Schema != liveStateSchema || initialState.Revision != 0 || !initialState.AwaitingFirstSnapshot ||
		len(initialState.Fixes) != 0 || initialState.Telemetry.HasCurrentFix {
		t.Fatalf("initial SSE state = %+v", initialState)
	}

	base := time.Date(2026, 12, 26, 16, 0, 0, 0, time.UTC)
	server.Publish(liveTestSnapshot(base, base, "abc001", 50, 10))
	update := readLiveUpdateEvent(t, reader)
	if update.Revision != 1 || len(update.Fixes) != 1 || update.Fixes[0].ID != 1 ||
		update.Segments == nil || len(*update.Segments) != 1 || update.Projection == nil ||
		update.Projection.Fitted != true || !update.Telemetry.HasCurrentFix {
		t.Fatalf("first update = %+v", update)
	}
	if update.Status != "visible" {
		t.Fatalf("update status = %q", update.Status)
	}

	// Publish two fixes back-to-back. Depending on subscriber scheduling the
	// HTTP stream may legitimately deliver either one coalesced revision-3
	// update or a rev-2 fix-2 update followed by a rev-3 fix-3 update.
	server.Publish(liveTestSnapshot(base.Add(10*time.Second), base.Add(10*time.Second), "abc001", 50.1, 10.1))
	server.Publish(liveTestSnapshot(base.Add(20*time.Second), base.Add(20*time.Second), "abc001", 50.2, 10.2))
	coalesced := readLiveUpdateEvent(t, reader)
	var coalescedFixes []int
	switch coalesced.Revision {
	case 2:
		if len(coalesced.Fixes) != 1 || coalesced.Fixes[0].ID != 2 ||
			coalesced.Segments == nil || coalesced.Gaps == nil || coalesced.Projection == nil {
			t.Fatalf("intermediate coalesced update = revision %d fixes %+v", coalesced.Revision, coalesced.Fixes)
		}
		coalescedFixes = append(coalescedFixes, coalesced.Fixes[0].ID)
		coalesced = readLiveUpdateEvent(t, reader)
		if coalesced.Revision != 3 || len(coalesced.Fixes) != 1 || coalesced.Fixes[0].ID != 3 ||
			coalesced.Segments == nil || coalesced.Gaps == nil || coalesced.Projection == nil {
			t.Fatalf("resumed coalesced update = revision %d fixes %+v", coalesced.Revision, coalesced.Fixes)
		}
		coalescedFixes = append(coalescedFixes, coalesced.Fixes[0].ID)
	case 3:
		if len(coalesced.Fixes) != 2 || coalesced.Fixes[0].ID != 2 || coalesced.Fixes[1].ID != 3 ||
			coalesced.Segments == nil || coalesced.Gaps == nil || coalesced.Projection == nil {
			t.Fatalf("coalesced update = revision %d fixes %+v", coalesced.Revision, coalesced.Fixes)
		}
		coalescedFixes = append(coalescedFixes, coalesced.Fixes[0].ID, coalesced.Fixes[1].ID)
	default:
		t.Fatalf("unexpected coalesced revision %d fixes %+v", coalesced.Revision, coalesced.Fixes)
	}
	if len(coalescedFixes) != 2 || coalescedFixes[0] != 2 || coalescedFixes[1] != 3 {
		t.Fatalf("coalesced fix progression = %v, want [2 3]", coalescedFixes)
	}

	// Telemetry-only duplicate update has no new fixes and no full view payload.
	server.Publish(liveTestSnapshot(base.Add(20*time.Second), base.Add(20*time.Second), "abc001", 50.2, 10.2))
	duplicateUpdate := readLiveUpdateEvent(t, reader)
	if duplicateUpdate.Revision != 4 || len(duplicateUpdate.Fixes) != 0 ||
		duplicateUpdate.Segments != nil || duplicateUpdate.Projection != nil {
		t.Fatalf("telemetry-only update = %+v", duplicateUpdate)
	}
	retryAt := base.Add(30 * time.Second)
	server.Publish(flight.Snapshot{CheckedAt: base.Add(25 * time.Second), Status: "error", Error: "feed down", RetryAt: &retryAt})
	errorUpdate := readLiveUpdateEvent(t, reader)
	if errorUpdate.Revision != 5 || len(errorUpdate.Fixes) != 0 ||
		errorUpdate.Status != "error" || errorUpdate.Error != "feed down" ||
		errorUpdate.RetryAtUTC == "unavailable" || errorUpdate.RetryAtMs == nil || *errorUpdate.RetryAtMs != retryAt.UnixMilli() ||
		errorUpdate.Telemetry.HasCurrentFix {
		t.Fatalf("error update = %+v", errorUpdate)
	}

	// Within-window eviction continues as a delta with eviction metadata.
	server.Publish(liveTestSnapshot(base.Add(30*time.Second), base.Add(30*time.Second), "abc001", 50.3, 10.3))
	deltaAfterError := readLiveUpdateEvent(t, reader)
	if deltaAfterError.Revision != 6 || len(deltaAfterError.Fixes) != 1 || deltaAfterError.Fixes[0].ID != 4 ||
		deltaAfterError.EvictedBeforeFixID != 2 || !deltaAfterError.HistoryTruncated {
		t.Fatalf("eviction delta = %+v", deltaAfterError)
	}
	closeSSE()

	// Reconnect always starts with a full state event.
	reconnectResponse, reconnectReader, closeReconnect := openLiveSSE(t, baseURL)
	defer closeReconnect()
	assertLiveSecurityHeaders(t, reconnectResponse.Header, true)
	reconnected := readLiveStateEvent(t, reconnectReader)
	if reconnected.Revision != 6 || len(reconnected.Fixes) != 3 ||
		reconnected.Fixes[0].ID != 2 || reconnected.Fixes[1].ID != 3 || reconnected.Fixes[2].ID != 4 ||
		!reconnected.HistoryTruncated || reconnected.EvictedBeforeFixID != 2 {
		t.Fatalf("reconnected state = revision %d fixes %+v", reconnected.Revision, reconnected.Fixes)
	}
}

type liveBlockingResponseWriter struct {
	header      http.Header
	status      int
	buffer      bytes.Buffer
	mu          sync.Mutex
	writeCount  int
	blockNumber int
	blocked     chan struct{}
	unblock     chan struct{}
	blockedOnce sync.Once
}

func newLiveBlockingResponseWriter(blockNumber int) *liveBlockingResponseWriter {
	return &liveBlockingResponseWriter{
		header:      make(http.Header),
		blockNumber: blockNumber,
		blocked:     make(chan struct{}),
		unblock:     make(chan struct{}),
	}
}
func (w *liveBlockingResponseWriter) Header() http.Header    { return w.header }
func (w *liveBlockingResponseWriter) WriteHeader(status int) { w.status = status }
func (w *liveBlockingResponseWriter) Flush()                 {}
func (w *liveBlockingResponseWriter) Write(data []byte) (int, error) {
	w.mu.Lock()
	w.writeCount++
	count := w.writeCount
	w.mu.Unlock()
	if count == w.blockNumber {
		w.blockedOnce.Do(func() { close(w.blocked) })
		<-w.unblock
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buffer.Write(data)
}
func (w *liveBlockingResponseWriter) bytesCopy() []byte {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]byte(nil), w.buffer.Bytes()...)
}

func TestLiveServerSSEEvictionResyncWhenClientBlocked(t *testing.T) {
	options := liveTestOptions()
	options.MaxFixes = 3
	server, err := NewLiveServer(options)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	writer := newLiveBlockingResponseWriter(2)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	request := httptest.NewRequest(http.MethodGet, server.URL()+"events", nil)
	request = request.WithContext(ctx)
	request.Host = server.addr
	handlerDone := make(chan struct{})
	go func() {
		server.handleLiveEvents(writer, request)
		close(handlerDone)
	}()
	deadline := time.Now().Add(2 * time.Second)
	for server.subscriberCount() != 1 && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	if server.subscriberCount() != 1 {
		t.Fatal("subscriber was not registered")
	}
	base := time.Date(2026, 12, 26, 18, 0, 0, 0, time.UTC)
	server.Publish(liveTestSnapshot(base, base, "abc001", 50, 10))
	select {
	case <-writer.blocked:
	case <-time.After(2 * time.Second):
		t.Fatal("subscriber did not begin first update write")
	}
	// While the subscriber is blocked mid-write, advance beyond its eviction window.
	for index := 1; index <= 5; index++ {
		server.Publish(liveTestSnapshot(
			base.Add(time.Duration(index+1)*time.Second),
			base.Add(time.Duration(index+1)*time.Second),
			"abc001",
			50+float64(index)*0.1,
			10+float64(index)*0.1,
		))
	}
	close(writer.unblock)
	deadline = time.Now().Add(2 * time.Second)
	for {
		writer.mu.Lock()
		count := writer.writeCount
		writer.mu.Unlock()
		if count >= 3 || time.Now().After(deadline) {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	cancel()
	select {
	case <-handlerDone:
	case <-time.After(2 * time.Second):
		t.Fatal("SSE handler did not exit after cancellation")
	}
	reader := newLiveSSEStream(bufio.NewReader(bytes.NewReader(writer.bytesCopy())))
	defer reader.Close()
	initialBlock, err := readLiveSSEBlock(reader, time.Second)
	if err != nil || initialBlock.Event != "state" {
		t.Fatalf("initial block = %+v err=%v", initialBlock, err)
	}
	firstUpdate, err := readLiveSSEBlock(reader, time.Second)
	if err != nil || firstUpdate.Event != "update" {
		t.Fatalf("first update block = %+v err=%v", firstUpdate, err)
	}
	resyncBlock, err := readLiveSSEBlock(reader, time.Second)
	if err != nil || resyncBlock.Event != "state" {
		t.Fatalf("resync block = %+v err=%v", resyncBlock, err)
	}
	var resynced liveState
	if err := json.Unmarshal([]byte(resyncBlock.Data), &resynced); err != nil {
		t.Fatal(err)
	}
	if resynced.Revision != 6 || len(resynced.Fixes) != 3 || resynced.EvictedBeforeFixID != 4 ||
		resynced.Fixes[0].ID != 4 || resynced.Fixes[2].ID != 6 || !resynced.HistoryTruncated {
		t.Fatalf("resynced state = %+v", resynced)
	}
}

func TestLiveServerClosedEventHeartbeatDisconnectAndSubscriberLimit(t *testing.T) {
	options := liveTestOptions()
	options.Heartbeat = 20 * time.Millisecond
	options.MaxSubscribers = 2
	server, baseURL, stop := startLiveTestServer(t, options)

	response1, reader1, close1 := openLiveSSE(t, baseURL)
	defer close1()
	assertLiveSecurityHeaders(t, response1.Header, true)
	_ = readLiveStateEvent(t, reader1)
	if server.subscriberCount() != 1 {
		t.Fatalf("subscribers after first connect = %d", server.subscriberCount())
	}
	heartbeat, err := readLiveSSEBlock(reader1, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if len(heartbeat.Comments) == 0 || heartbeat.Comments[0] != "heartbeat" {
		t.Fatalf("heartbeat block = %+v", heartbeat)
	}

	_, reader2, close2 := openLiveSSE(t, baseURL)
	defer close2()
	_ = readLiveStateEvent(t, reader2)
	if server.subscriberCount() != 2 {
		t.Fatalf("subscribers after second connect = %d", server.subscriberCount())
	}
	thirdContext, cancelThird := context.WithTimeout(context.Background(), 3*time.Second)
	thirdRequest, _ := http.NewRequestWithContext(thirdContext, http.MethodGet, strings.TrimSuffix(baseURL, "/")+"/events", nil)
	thirdResponse, err := liveSSEClient().Do(thirdRequest)
	if err != nil {
		t.Fatal(err)
	}
	thirdBody, _ := io.ReadAll(thirdResponse.Body)
	thirdResponse.Body.Close()
	cancelThird()
	if thirdResponse.StatusCode != http.StatusServiceUnavailable || thirdResponse.Header.Get("Retry-After") != "1" {
		t.Fatalf("subscriber limit response = %d Retry-After=%q body=%q", thirdResponse.StatusCode, thirdResponse.Header.Get("Retry-After"), thirdBody)
	}
	assertLiveSecurityHeaders(t, thirdResponse.Header, false)
	if strings.Contains(string(thirdBody), server.token) {
		t.Fatal("503 body leaked token")
	}
	close2()
	deadline := time.Now().Add(2 * time.Second)
	for server.subscriberCount() != 1 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if server.subscriberCount() != 1 {
		t.Fatalf("disconnect cleanup subscriber count = %d, want 1", server.subscriberCount())
	}
	response3, reader3, close3 := openLiveSSE(t, baseURL)
	_ = readLiveStateEvent(t, reader3)
	if response3.StatusCode != http.StatusOK || server.subscriberCount() != 2 {
		t.Fatalf("connect after disconnect = %d subscribers=%d", response3.StatusCode, server.subscriberCount())
	}
	close3()
	close1()
	deadline = time.Now().Add(2 * time.Second)
	for server.subscriberCount() != 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if server.subscriberCount() != 0 {
		t.Fatalf("subscriber cleanup after all disconnects = %d", server.subscriberCount())
	}

	// Final closed event and normal cancellation return nil.
	closedResponse, closedReader, closeClosed := openLiveSSE(t, baseURL)
	defer closeClosed()
	_ = readLiveStateEvent(t, closedReader)
	if err := stop(); err != nil {
		t.Fatalf("Serve after cancellation = %v", err)
	}
	_ = closedResponse
	closedBlock, err := readLiveSSEBlock(closedReader, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if closedBlock.Event != "closed" {
		t.Fatalf("closed event = %+v", closedBlock)
	}
	var closedPayload map[string]any
	if err := json.Unmarshal([]byte(closedBlock.Data), &closedPayload); err != nil {
		t.Fatal(err)
	}
	if closedPayload["reason"] != "session_closed" || closedPayload["schema"] != liveStateSchema {
		t.Fatalf("closed payload = %+v", closedPayload)
	}
}

func TestLiveServerPublishNonBlockingConcurrentReadersAndSlowClient(t *testing.T) {
	options := liveTestOptions()
	options.MaxFixes = 10
	server, baseURL, _ := startLiveTestServer(t, options)
	response, reader, closeSSE := openLiveSSE(t, baseURL)
	defer closeSSE()
	_ = readLiveStateEvent(t, reader)
	base := time.Date(2026, 12, 26, 17, 0, 0, 0, time.UTC)
	publishDone := make(chan struct{})
	go func() {
		for index := 0; index < 300; index++ {
			server.Publish(liveTestSnapshot(base.Add(time.Duration(index)*time.Second), base.Add(time.Duration(index)*time.Second), "abc001", 50+float64(index)*0.001, 10+float64(index)*0.001))
		}
		close(publishDone)
	}()
	select {
	case <-publishDone:
	case <-time.After(3 * time.Second):
		t.Fatal("Publish blocked with a slow/non-reading SSE client")
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("slow client response = %d", response.StatusCode)
	}
	state := server.currentState()
	if state.Revision != 300 || len(state.Fixes) != 10 || state.LatestFixID != 300 || !state.HistoryTruncated {
		t.Fatalf("slow client state = revision %d fixes %d latest %d truncated %v", state.Revision, len(state.Fixes), state.LatestFixID, state.HistoryTruncated)
	}

	// Multiple concurrent publishers and readers remain race-free and joined.
	var readersWG sync.WaitGroup
	readerDone := make(chan struct{})
	for readerIndex := 0; readerIndex < 3; readerIndex++ {
		_, clientReader, clientClose := openLiveSSE(t, baseURL)
		_ = readLiveStateEvent(t, clientReader)
		readersWG.Add(1)
		go func(index int) {
			defer readersWG.Done()
			defer clientClose()
			for {
				select {
				case <-readerDone:
					return
				default:
				}
				_, err := readLiveSSEBlock(clientReader, 20*time.Millisecond)
				if err != nil {
					if strings.Contains(err.Error(), "timed out") {
						continue
					}
					return
				}
			}
		}(readerIndex)
	}
	var publishersWG sync.WaitGroup
	for publisherIndex := 0; publisherIndex < 2; publisherIndex++ {
		publishersWG.Add(1)
		go func(index int) {
			defer publishersWG.Done()
			for count := 0; count < 40; count++ {
				offset := time.Duration(index*100+count) * time.Second
				server.Publish(liveTestSnapshot(base.Add(1000*time.Second+offset), base.Add(1000*time.Second+offset), "abc002", 60+float64(index)*0.1+float64(count)*0.001, 20))
				time.Sleep(time.Millisecond)
			}
		}(publisherIndex)
	}
	publishersWG.Wait()
	close(readerDone)
	readersWG.Wait()
	if server.currentState().Revision < 300 {
		t.Fatalf("revision decreased: %d", server.currentState().Revision)
	}
}

func TestLiveServerLegacyStatusAndNoLoggingOrTokenLeak(t *testing.T) {
	options := liveTestOptions()
	options.MaxSubscribers = 1
	server, baseURL, _ := startLiveTestServer(t, options)
	// Verify no response leaks the token outside the URL path itself.
	parsed, err := url.Parse(baseURL)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/", "/s/bad/", parsed.Path + "missing"} {
		recorder := serveLiveDirect(server, http.MethodGet, server.addr, path)
		if strings.Contains(recorder.Body.String(), server.token) {
			t.Fatalf("response body leaked token for path %q", path)
		}
	}
	response := getLiveHTTP(t, http.MethodGet, baseURL)
	body, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if strings.Contains(string(body), server.token) {
		t.Fatal("page body leaked capability token")
	}
	if server.server.ErrorLog == nil {
		t.Fatal("server ErrorLog should be configured")
	}
}

func TestLiveTokenGenerationFailure(t *testing.T) {
	original := liveRandomReader
	liveRandomReader = errorReader{}
	defer func() { liveRandomReader = original }()
	if _, err := NewLiveServer(liveTestOptions()); err == nil {
		t.Fatal("NewLiveServer succeeded with failing randomness")
	}
	liveRandomReader = original
	token, err := generateLiveToken()
	if err != nil || len(token) != 43 {
		t.Fatalf("generateLiveToken = %q, %v", token, err)
	}
}

type errorReader struct{}

func (errorReader) Read([]byte) (int, error) {
	return 0, errors.New("entropy unavailable")
}

func TestLiveServerCloseBeforeServeAndServeNilContext(t *testing.T) {
	server, err := NewLiveServer(liveTestOptions())
	if err != nil {
		t.Fatal(err)
	}
	var nilContext context.Context
	if err := server.Serve(nilContext); err == nil {
		t.Fatal("Serve(nil) succeeded")
	}
	if err := server.Close(); err != nil {
		t.Fatalf("Close = %v", err)
	}
	if err := server.Close(); err != nil {
		t.Fatalf("second Close = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	server2, err := NewLiveServer(liveTestOptions())
	if err != nil {
		t.Fatal(err)
	}
	if err := server2.Serve(ctx); err != nil {
		t.Fatalf("Serve with cancelled context = %v", err)
	}
	if err := server2.Close(); err != nil {
		t.Fatalf("Close after Serve = %v", err)
	}
}

func TestLiveServerServeCancellationWithBlockedSSEWriter(t *testing.T) {
	options := liveTestOptions()
	options.MaxFixes = 1
	server, err := NewLiveServer(options)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	server.shutdownTimeout = 100 * time.Millisecond
	server.closedWriteDeadline = 50 * time.Millisecond
	now := time.Now().UTC()
	huge := strings.Repeat("A", 2<<20)
	snapshot := liveTestSnapshot(now, now, "abc001", 50, 10)
	snapshot.Aircraft[0].Callsign = huge
	server.Publish(snapshot)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- server.Serve(ctx) }()

	parsed, err := url.Parse(server.URL())
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.DialTimeout("tcp", parsed.Host, 2*time.Second)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	defer conn.Close()
	request := fmt.Sprintf("GET %sevents HTTP/1.1\r\nHost: %s\r\nAccept: text/event-stream\r\n\r\n", parsed.Path, server.addr)
	if _, err := conn.Write([]byte(request)); err != nil {
		cancel()
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for server.subscriberCount() != 1 && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	if server.subscriberCount() != 1 {
		cancel()
		t.Fatal("blocked SSE subscriber was not registered")
	}
	// Give the handler a moment to block while writing the large initial state,
	// then cancel the serve context while the client never reads.
	time.Sleep(100 * time.Millisecond)
	start := time.Now()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve returned %v after forced close on cancellation", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Serve did not return after cancellation with blocked SSE client")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("Serve forced close took %s, want bounded", elapsed)
	}
}

func TestLiveAssetsUseSharedCoreAndBoundedCallHistory(t *testing.T) {
	coreAsset, ok := liveAssetFor("live_core.js")
	if !ok || !strings.Contains(coreAsset.body, "reprojectFixes") || !strings.Contains(coreAsset.body, "effectiveLastFix") {
		t.Fatal("live_core.js asset missing shared helpers")
	}
	for _, want := range []string{"liveCore.reprojectFixes", "liveCore.effectiveLastFix", "liveCore.formatAge"} {
		if !strings.Contains(liveAppJS, want) {
			t.Errorf("live_app.js missing %q", want)
		}
	}
	if strings.Contains(liveAppJS, "eventSource.onopen") {
		t.Error("connection must become Live only after a valid state/update event")
	}
	if !strings.Contains(liveMapAppJS, "pushBoundedCall") || !strings.Contains(liveMapAppJS, "CALL_HISTORY_LIMIT") {
		t.Error("live_map_app.js must bound call history with the shared ring helper")
	}
	if strings.Contains(liveAppJS, "innerHTML") || strings.Contains(liveMapAppJS, "innerHTML") || strings.Contains(liveCoreJS, "innerHTML") {
		t.Error("live assets must not use innerHTML")
	}
}

func TestLiveServerUnexpectedServeErrorSignalsClosedAndStopsHandlers(t *testing.T) {
	server, err := NewLiveServer(liveTestOptions())
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	server.shutdownTimeout = 2 * time.Second

	serveDone := make(chan error, 1)
	go func() {
		serveDone <- server.Serve(context.Background())
	}()
	response, reader, closeSSE := openLiveSSE(t, server.URL())
	defer closeSSE()
	assertLiveSecurityHeaders(t, response.Header, true)
	_ = readLiveStateEvent(t, reader)

	// Fail the underlying HTTP listener unexpectedly while SSE is connected.
	if err := server.listener.Close(); err != nil {
		t.Fatal(err)
	}
	closedBlock, err := readLiveSSEBlock(reader, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if closedBlock.Event != "closed" {
		t.Fatalf("unexpected serve error SSE block = %+v", closedBlock)
	}
	var closedPayload map[string]any
	if err := json.Unmarshal([]byte(closedBlock.Data), &closedPayload); err != nil {
		t.Fatal(err)
	}
	if closedPayload["reason"] != "session_closed" || closedPayload["schema"] != liveStateSchema {
		t.Fatalf("unexpected closed payload: %+v", closedPayload)
	}
	var serveErr error
	select {
	case serveErr = <-serveDone:
	case <-time.After(3 * time.Second):
		t.Fatal("Serve did not return after unexpected listener error")
	}
	if serveErr == nil || errors.Is(serveErr, http.ErrServerClosed) {
		t.Fatalf("Serve error = %v, want unexpected listener error", serveErr)
	}
	if !errors.Is(serveErr, net.ErrClosed) {
		t.Fatalf("Serve error = %v, want wrapped net.ErrClosed", serveErr)
	}
	if count := server.subscriberCount(); count != 0 {
		t.Fatalf("subscribers after Serve returned = %d, want 0", count)
	}
}
