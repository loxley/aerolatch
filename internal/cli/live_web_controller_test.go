package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"aerolatch/internal/dashboard"
	"aerolatch/internal/flight"
	"aerolatch/internal/recording"
	"aerolatch/internal/trackweb"
)

func controllerSnapshot(at time.Time, latitude, longitude float64) flight.Snapshot {
	fix := at.Add(-time.Second)
	altitude, speed, track := 8000.0, 400.0, 90.0
	return flight.Snapshot{
		CheckedAt: at, Query: "abc001", Callsign: "TEST123", Source: "ADSB.lol", Status: "visible",
		Aircraft: []flight.Aircraft{{
			Hex: "abc001", Callsign: "TEST123", Registration: "SE-TST", Type: "B738",
			Latitude: &latitude, Longitude: &longitude, AltitudeFeet: &altitude, GroundSpeed: &speed, Track: &track,
			PositionUpdated: &fix, LastContact: &fix,
		}},
		Tracking: &flight.TrackingInfo{Lookup: flight.Target{Kind: flight.ByHex, Value: "abc001"}, LockedHex: "abc001", FlightState: "tracking", Reason: "fixture"},
	}
}

func TestLiveWebControllerLazyPublishLaunchAndClose(t *testing.T) {
	originalServer := newTrackLiveServer
	t.Cleanup(func() { newTrackLiveServer = originalServer })
	originalOpener := openTrackLiveBrowser
	t.Cleanup(func() { openTrackLiveBrowser = originalOpener })

	var optionsList []trackweb.LiveOptions
	factoryCalls := 0
	serveStarted := make(chan struct{})
	serveStopped := make(chan struct{})
	published := make(chan flight.Snapshot, 4)
	server := &fakeLiveBrowserServer{
		url: "http://127.0.0.1:4567/s/controller-token/",
		serve: func(ctx context.Context) error {
			close(serveStarted)
			<-ctx.Done()
			close(serveStopped)
			return nil
		},
		publish: func(snapshot flight.Snapshot) { published <- snapshot },
	}
	newTrackLiveServer = func(options trackweb.LiveOptions) (liveBrowserServer, error) {
		factoryCalls++
		optionsList = append(optionsList, options)
		return server, nil
	}
	openerURLs := make(chan string, 4)
	openTrackLiveBrowser = func(_ context.Context, rawURL string) error {
		openerURLs <- rawURL
		return nil
	}
	initial := flight.Snapshot{Query: "abc001", Callsign: "TEST123", Source: "ADSB.lol", Status: "connecting"}
	options := trackweb.LiveOptions{
		Query: "abc001", Callsign: "TEST123", Provider: "ADSB.lol",
		Interval: 10 * time.Second, Timeout: 5 * time.Second, Initial: initial,
	}
	controller := newLiveWebController(context.Background(), options)
	if factoryCalls != 0 {
		t.Fatal("controller started server eagerly")
	}
	now := time.Now().UTC()
	first := controllerSnapshot(now, 59.6, 18.0)
	controller.Publish(first)
	if factoryCalls != 1 {
		t.Fatalf("factory calls after first Publish = %d, want 1", factoryCalls)
	}
	if len(optionsList) != 1 || optionsList[0].Query != "abc001" || optionsList[0].Callsign != "TEST123" ||
		optionsList[0].Provider != "ADSB.lol" || optionsList[0].Interval != 10*time.Second ||
		optionsList[0].Timeout != 5*time.Second || !reflect.DeepEqual(optionsList[0].Initial, initial) {
		t.Fatalf("captured options = %+v", optionsList)
	}
	waitTestSignal(t, serveStarted, "controller server start")
	select {
	case got := <-published:
		if !reflect.DeepEqual(got, first) {
			t.Fatalf("published snapshot = %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("first Publish did not reach server")
	}
	second := controllerSnapshot(now.Add(time.Second), 59.61, 18.01)
	controller.Publish(second)
	select {
	case got := <-published:
		if !reflect.DeepEqual(got, second) {
			t.Fatalf("second published snapshot = %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("second Publish did not reach server")
	}
	if factoryCalls != 1 {
		t.Fatalf("Publish restarted server: %d", factoryCalls)
	}

	url1, err := controller.Launch()
	if err != nil || url1 != server.url {
		t.Fatalf("Launch = %q, %v", url1, err)
	}
	select {
	case got := <-openerURLs:
		if got != server.url {
			t.Fatalf("opener URL = %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("opener not called")
	}
	url2, err := controller.Launch()
	if err != nil || url2 != url1 || factoryCalls != 1 {
		t.Fatalf("repeated Launch = %q, %v factory=%d", url2, err, factoryCalls)
	}
	select {
	case <-openerURLs:
	case <-time.After(2 * time.Second):
		t.Fatal("repeated Launch did not retry opener")
	}

	start := time.Now()
	controller.Close()
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("Close took %s", elapsed)
	}
	select {
	case <-serveStopped:
	default:
		t.Fatal("Close returned before Serve stopped")
	}
	if _, closes := server.counts(); closes == 0 {
		t.Fatal("controller Close did not close server")
	}
	controller.Close()
	controller.Close() // idempotent concurrent/repeated close
	if url, err := controller.Launch(); url != "" || err == nil {
		t.Fatalf("Launch after Close = %q, %v", url, err)
	}
}

func TestLiveWebControllerLaunchStartsServerAndRedactsOpenerError(t *testing.T) {
	originalServer := newTrackLiveServer
	t.Cleanup(func() { newTrackLiveServer = originalServer })
	originalOpener := openTrackLiveBrowser
	t.Cleanup(func() { openTrackLiveBrowser = originalOpener })

	factoryCalls := 0
	server := &fakeLiveBrowserServer{
		url:   "http://127.0.0.1:4567/s/secret-token-123/",
		serve: func(ctx context.Context) error { <-ctx.Done(); return nil },
	}
	newTrackLiveServer = func(trackweb.LiveOptions) (liveBrowserServer, error) {
		factoryCalls++
		return server, nil
	}
	openerCalls := 0
	openTrackLiveBrowser = func(_ context.Context, rawURL string) error {
		openerCalls++
		if openerCalls == 1 {
			return fmt.Errorf("cannot open %s with token %s", rawURL, liveCapabilityToken(rawURL))
		}
		return nil
	}
	controller := newLiveWebController(context.Background(), trackweb.LiveOptions{Query: "abc001", Provider: "ADSB.lol", Interval: time.Second, Timeout: time.Second})
	defer controller.Close()
	rawURL, err := controller.Launch()
	if rawURL != server.url || err == nil {
		t.Fatalf("Launch = %q, %v", rawURL, err)
	}
	if strings.Contains(err.Error(), "secret-token-123") || strings.Contains(err.Error(), rawURL) ||
		!strings.Contains(err.Error(), "[redacted]") || !strings.Contains(err.Error(), "live browser view URL") {
		t.Fatalf("opener error not safely redacted: %v", err)
	}
	if factoryCalls != 1 || openerCalls != 1 {
		t.Fatalf("factory/opener calls = %d/%d", factoryCalls, openerCalls)
	}
	rawURL2, err := controller.Launch()
	if rawURL2 != rawURL || err != nil || factoryCalls != 1 || openerCalls != 2 {
		t.Fatalf("retry Launch = %q, %v factory=%d opener=%d", rawURL2, err, factoryCalls, openerCalls)
	}
}

func TestLiveWebControllerServerFailureIsNonFatalAndRetries(t *testing.T) {
	originalServer := newTrackLiveServer
	t.Cleanup(func() { newTrackLiveServer = originalServer })
	originalOpener := openTrackLiveBrowser
	t.Cleanup(func() { openTrackLiveBrowser = originalOpener })
	openTrackLiveBrowser = func(context.Context, string) error { return nil }

	t.Run("listener creation failure", func(t *testing.T) {
		calls := 0
		created := make(chan string, 1)
		newTrackLiveServer = func(options trackweb.LiveOptions) (liveBrowserServer, error) {
			calls++
			if calls <= 2 {
				return nil, errors.New("listener bind denied")
			}
			return &fakeLiveBrowserServer{
				url:   "http://127.0.0.1:4567/s/retried-token/",
				serve: func(ctx context.Context) error { <-ctx.Done(); return nil },
				publish: func(flight.Snapshot) {
					select {
					case created <- "published":
					default:
					}
				},
			}, nil
		}
		controller := newLiveWebController(context.Background(), trackweb.LiveOptions{Query: "abc001", Provider: "ADSB.lol", Interval: time.Second, Timeout: time.Second})
		defer controller.Close()
		controller.Publish(controllerSnapshot(time.Now().UTC(), 59.6, 18.0))
		if calls != 1 {
			t.Fatalf("factory calls after failed Publish = %d", calls)
		}
		if url, err := controller.Launch(); url != "" || err == nil || !strings.Contains(err.Error(), "listener bind denied") || calls != 2 {
			t.Fatalf("Launch after bind failure = %q, %v calls=%d", url, err, calls)
		}
		// The next Launch retries lazily and recovers.
		url, err := controller.Launch()
		if url != "http://127.0.0.1:4567/s/retried-token/" || err != nil || calls != 3 {
			t.Fatalf("retry Launch = %q, %v calls=%d", url, err, calls)
		}
		controller.Publish(controllerSnapshot(time.Now().UTC(), 59.61, 18.01))
		select {
		case <-created:
		case <-time.After(2 * time.Second):
			t.Fatal("publish after recovery did not reach new server")
		}
	})

	t.Run("server serve failure retries on next launch", func(t *testing.T) {
		calls := 0
		serveFailed := errors.New("serve failed")
		served := make(chan struct{})
		newTrackLiveServer = func(trackweb.LiveOptions) (liveBrowserServer, error) {
			calls++
			if calls == 1 {
				return &fakeLiveBrowserServer{
					url: "http://127.0.0.1:4568/s/failed-serve/",
					serve: func(context.Context) error {
						close(served)
						return serveFailed
					},
				}, nil
			}
			return &fakeLiveBrowserServer{
				url:   "http://127.0.0.1:4569/s/recovered-serve/",
				serve: func(ctx context.Context) error { <-ctx.Done(); return nil },
			}, nil
		}
		controller := newLiveWebController(context.Background(), trackweb.LiveOptions{Query: "abc001", Provider: "ADSB.lol", Interval: time.Second, Timeout: time.Second})
		defer controller.Close()
		controller.Publish(controllerSnapshot(time.Now().UTC(), 59.6, 18.0))
		waitTestSignal(t, served, "failed Serve start")
		deadline := time.Now().Add(time.Second)
		for {
			controller.mu.Lock()
			active := controller.server
			lastErr := controller.lastErr
			controller.mu.Unlock()
			if active == nil && lastErr != nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("Serve failure not recorded: server=%v err=%v", active, lastErr)
			}
			time.Sleep(time.Millisecond)
		}
		url, err := controller.Launch()
		if url != "http://127.0.0.1:4569/s/recovered-serve/" || err != nil || calls != 2 {
			t.Fatalf("recovery Launch = %q, %v calls=%d", url, err, calls)
		}
	})
}

func TestLiveWebControllerPublishDoesNotBlockOnOpener(t *testing.T) {
	originalServer := newTrackLiveServer
	t.Cleanup(func() { newTrackLiveServer = originalServer })
	originalOpener := openTrackLiveBrowser
	t.Cleanup(func() { openTrackLiveBrowser = originalOpener })
	published := make(chan flight.Snapshot, 2)
	server := &fakeLiveBrowserServer{
		url:   "http://127.0.0.1:4570/s/nonblocking/",
		serve: func(ctx context.Context) error { <-ctx.Done(); return nil },
		publish: func(snapshot flight.Snapshot) {
			published <- snapshot
		},
	}
	newTrackLiveServer = func(trackweb.LiveOptions) (liveBrowserServer, error) { return server, nil }
	openerStarted := make(chan struct{})
	release := make(chan struct{})
	openTrackLiveBrowser = func(context.Context, string) error {
		close(openerStarted)
		<-release
		return nil
	}
	controller := newLiveWebController(context.Background(), trackweb.LiveOptions{Query: "abc001", Provider: "ADSB.lol", Interval: time.Second, Timeout: time.Second})
	defer controller.Close()
	launchDone := make(chan struct {
		url string
		err error
	}, 1)
	go func() {
		url, err := controller.Launch()
		launchDone <- struct {
			url string
			err error
		}{url, err}
	}()
	waitTestSignal(t, openerStarted, "blocking opener start")
	snapshot := controllerSnapshot(time.Now().UTC(), 59.6, 18.0)
	publishDone := make(chan struct{})
	go func() {
		controller.Publish(snapshot)
		close(publishDone)
	}()
	select {
	case <-publishDone:
	case <-time.After(2 * time.Second):
		t.Fatal("Publish blocked while opener was running")
	}
	select {
	case got := <-published:
		if !reflect.DeepEqual(got, snapshot) {
			t.Fatalf("published snapshot = %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Publish did not reach server while opener blocked")
	}
	close(release)
	select {
	case result := <-launchDone:
		if result.err != nil || result.url != server.url {
			t.Fatalf("Launch = %q, %v", result.url, result.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Launch did not complete after release")
	}
}

func TestLiveWebControllerCloseCancelsBlockingOpenerAndIsIdempotent(t *testing.T) {
	originalServer := newTrackLiveServer
	t.Cleanup(func() { newTrackLiveServer = originalServer })
	originalOpener := openTrackLiveBrowser
	t.Cleanup(func() { openTrackLiveBrowser = originalOpener })
	serveStopped := make(chan struct{})
	server := &fakeLiveBrowserServer{
		url: "http://127.0.0.1:4571/s/cancel-token/",
		serve: func(ctx context.Context) error {
			<-ctx.Done()
			close(serveStopped)
			return nil
		},
	}
	newTrackLiveServer = func(trackweb.LiveOptions) (liveBrowserServer, error) { return server, nil }
	openerStarted := make(chan struct{})
	openerDone := make(chan struct{})
	openTrackLiveBrowser = func(ctx context.Context, rawURL string) error {
		close(openerStarted)
		<-ctx.Done()
		close(openerDone)
		return fmt.Errorf("launcher killed for %s", rawURL)
	}
	controller := newLiveWebController(context.Background(), trackweb.LiveOptions{Query: "abc001", Provider: "ADSB.lol", Interval: time.Second, Timeout: time.Second})
	type launchResult struct {
		url string
		err error
	}
	launchResults := make(chan launchResult, 1)
	go func() {
		url, err := controller.Launch()
		launchResults <- launchResult{url: url, err: err}
	}()
	waitTestSignal(t, openerStarted, "blocking opener start")
	closeDone := make(chan struct{})
	start := time.Now()
	go func() {
		controller.Close()
		close(closeDone)
	}()
	select {
	case <-closeDone:
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("Close waited %s for blocked opener", elapsed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close hung on blocked opener")
	}
	select {
	case <-openerDone:
	default:
		t.Fatal("Close returned before blocked opener was canceled and exited")
	}
	select {
	case result := <-launchResults:
		if result.url != server.url || result.err == nil {
			t.Fatalf("canceled Launch = %q, %v", result.url, result.err)
		}
		if strings.Contains(result.err.Error(), "cancel-token") {
			t.Fatalf("canceled Launch leaked token: %v", result.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Launch did not return after Close canceled opener")
	}
	select {
	case <-serveStopped:
	default:
		t.Fatal("server not stopped before Close returned")
	}
	secondDone := make(chan struct{})
	go func() {
		controller.Close()
		close(secondDone)
	}()
	select {
	case <-secondDone:
	case <-time.After(time.Second):
		t.Fatal("repeated Close blocked")
	}
}

func TestLiveWebControllerRealServerHistoryAndClosedEvent(t *testing.T) {
	originalOpener := openTrackLiveBrowser
	t.Cleanup(func() { openTrackLiveBrowser = originalOpener })
	openerURLs := make(chan string, 1)
	openTrackLiveBrowser = func(_ context.Context, rawURL string) error {
		openerURLs <- rawURL
		return nil
	}
	initial := flight.Snapshot{Query: "abc001", Callsign: "TEST123", Source: "ADSB.lol", Status: "connecting"}
	controller := newLiveWebController(context.Background(), trackweb.LiveOptions{
		Query: "abc001", Callsign: "TEST123", Provider: "ADSB.lol",
		Interval: 10 * time.Second, Timeout: 5 * time.Second, Initial: initial,
	})
	now := time.Now().UTC()
	controller.Publish(controllerSnapshot(now, 59.6, 18.0))
	controller.Publish(controllerSnapshot(now.Add(time.Second), 59.61, 18.01))
	rawURL, err := controller.Launch()
	if err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-openerURLs:
		if got != rawURL {
			t.Fatalf("opener URL = %q, want %q", got, rawURL)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("opener not called")
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Scheme != "http" || parsed.Hostname() != "127.0.0.1" || parsed.Port() == "" ||
		!strings.HasPrefix(parsed.Path, "/s/") || len(liveCapabilityToken(rawURL)) != 43 {
		t.Fatalf("real controller URL = %q (%v)", rawURL, err)
	}

	response, err := (&http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 5 * time.Second}).Get(rawURL + "events")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	reader := bufio.NewReader(response.Body)
	event, data := readControllerSSE(t, reader)
	if event != "state" {
		t.Fatalf("initial SSE event = %q data=%s", event, data)
	}
	var state struct {
		Schema   string `json:"schema"`
		Revision uint64 `json:"revision"`
		Query    string `json:"query"`
		Callsign string `json:"callsign"`
		Provider string `json:"provider"`
		Fixes    []struct {
			ID int `json:"id"`
		} `json:"fixes"`
		Telemetry struct {
			HasCurrentFix bool `json:"has_current_fix"`
		} `json:"telemetry"`
	}
	if err := json.Unmarshal([]byte(data), &state); err != nil {
		t.Fatal(err)
	}
	if state.Schema != "aerolatch.track-live/v1" || state.Revision != 2 || state.Query != "abc001" ||
		state.Callsign != "TEST123" || state.Provider != "ADSB.lol" || len(state.Fixes) != 2 ||
		state.Fixes[0].ID != 1 || state.Fixes[1].ID != 2 || !state.Telemetry.HasCurrentFix {
		t.Fatalf("initial live state from before Launch = %+v", state)
	}

	controller.Publish(controllerSnapshot(now.Add(2*time.Second), 59.62, 18.02))
	event, data = readControllerSSE(t, reader)
	if event != "update" {
		t.Fatalf("update SSE event = %q data=%s", event, data)
	}
	var update struct {
		Revision uint64 `json:"revision"`
		Fixes    []struct {
			ID  int     `json:"id"`
			Lat float64 `json:"lat"`
		} `json:"fixes"`
	}
	if err := json.Unmarshal([]byte(data), &update); err != nil {
		t.Fatal(err)
	}
	if update.Revision != 3 || len(update.Fixes) != 1 || update.Fixes[0].ID != 3 || update.Fixes[0].Lat != 59.62 {
		t.Fatalf("update payload = %+v", update)
	}

	closeDone := make(chan struct{})
	go func() {
		controller.Close()
		close(closeDone)
	}()
	event, data = readControllerSSE(t, reader)
	if event != "closed" {
		t.Fatalf("final SSE event = %q data=%s", event, data)
	}
	var closed struct {
		Schema string `json:"schema"`
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(data), &closed); err != nil || closed.Schema != "aerolatch.track-live/v1" || closed.Reason != "session_closed" {
		t.Fatalf("closed payload = %+v err=%v", closed, err)
	}
	select {
	case <-closeDone:
	case <-time.After(3 * time.Second):
		t.Fatal("controller Close did not finish after SSE closed")
	}
	controller.Close()
}

func readControllerSSE(t *testing.T, reader *bufio.Reader) (string, string) {
	t.Helper()
	type result struct {
		event string
		data  string
		err   error
	}
	results := make(chan result, 1)
	go func() {
		event, data := "", ""
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				results <- result{err: err}
				return
			}
			line = strings.TrimRight(line, "\r\n")
			if line == "" {
				if event != "" || data != "" {
					results <- result{event: event, data: data}
					return
				}
				continue
			}
			if strings.HasPrefix(line, "event:") {
				event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			} else if strings.HasPrefix(line, "data:") {
				value := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
				if data != "" {
					data += "\n"
				}
				data += value
			}
		}
	}()
	select {
	case got := <-results:
		if got.err != nil {
			t.Fatal(got.err)
		}
		return got.event, got.data
	case <-time.After(3 * time.Second):
		t.Fatal("timed out reading controller SSE")
		return "", ""
	}
}

func TestNewNearbyDetailWebFactoryMetadataAndSlotCleanup(t *testing.T) {
	originalServer := newTrackLiveServer
	t.Cleanup(func() { newTrackLiveServer = originalServer })
	originalOpener := openTrackLiveBrowser
	t.Cleanup(func() { openTrackLiveBrowser = originalOpener })
	openTrackLiveBrowser = func(context.Context, string) error { return nil }
	var optionsList []trackweb.LiveOptions
	serveStarted := make(chan struct{})
	serveStopped := make(chan struct{})
	server := &fakeLiveBrowserServer{
		url: "http://127.0.0.1:4580/s/detail-token/",
		serve: func(ctx context.Context) error {
			select {
			case <-serveStarted:
			default:
				close(serveStarted)
			}
			<-ctx.Done()
			close(serveStopped)
			return nil
		},
	}
	calls := 0
	newTrackLiveServer = func(options trackweb.LiveOptions) (liveBrowserServer, error) {
		calls++
		optionsList = append(optionsList, options)
		return server, nil
	}
	observed := time.Now().UTC().Add(-3 * time.Second)
	lat, lon := 60.0, 18.0
	selection := flight.Selection{
		Aircraft: flight.Aircraft{Hex: "ABC001", Callsign: "TEST123", Registration: "SE-TST", Latitude: &lat, Longitude: &lon,
			PositionUpdated: &observed, LastContact: &observed},
		ObservedAt: observed,
	}
	slot := &nearbyDetailWebSlot{}
	factory := newNearbyDetailWebFactory(context.Background(), "ADSB.fi", 12*time.Second, 4*time.Second, slot)
	launcher := factory(selection)
	controller, ok := launcher.(*liveWebController)
	if !ok || controller == nil || slot.current() != controller {
		t.Fatalf("factory launcher = %T %v current=%v", launcher, controller, slot.current())
	}
	if calls != 0 {
		t.Fatal("factory created server eagerly")
	}
	// Publish a selected-flight update to start and verify metadata.
	snapshot := controllerSnapshot(time.Now().UTC(), 60.01, 18.01)
	snapshot.Query = "abc001"
	controller.Publish(snapshot)
	if calls != 1 {
		t.Fatalf("server calls after Publish = %d", calls)
	}
	options := optionsList[0]
	if options.Query != "abc001" || options.Callsign != "TEST123" || options.Provider != "ADSB.fi" ||
		options.Interval != 12*time.Second || options.Timeout != 4*time.Second {
		t.Fatalf("detail live options = %+v", options)
	}
	initial := options.Initial
	if initial.Query != "abc001" || initial.Source != "ADSB.fi" || initial.Status != "connecting" ||
		len(initial.Aircraft) != 0 || len(initial.LastObserved) != 1 || initial.LastObserved[0].Hex != "abc001" ||
		initial.Tracking == nil || initial.Tracking.Lookup.Kind != flight.ByHex || initial.Tracking.Lookup.Value != "abc001" ||
		initial.Tracking.LockedHex != "abc001" || initial.Inspection == nil || initial.Inspection.LastKnownCallsign != "TEST123" ||
		!initial.LastObserved[0].PositionUpdated.Equal(observed) {
		t.Fatalf("initial inspection snapshot = %+v", initial)
	}
	// A second controller created but never started is still cleaned up by finalize.
	second := factory(flight.Selection{Aircraft: flight.Aircraft{Hex: "abc002"}, ObservedAt: observed})
	if second == nil || slot.current() == controller {
		t.Fatal("new detail did not replace current controller")
	}
	waitTestSignal(t, serveStarted, "detail server start")
	slot.finalize()
	select {
	case <-serveStopped:
	default:
		t.Fatal("slot finalize did not close started controller")
	}
	if url, err := second.(*liveWebController).Launch(); url != "" || err == nil {
		t.Fatalf("finalized second controller Launch = %q, %v", url, err)
	}
	slot.finalize()
}

func TestTrackTUIWebEmitOrderAndRecordingCoexistence(t *testing.T) {
	snapshot := controllerSnapshot(time.Now().UTC(), 59.6, 18.0)
	var order []string
	recordErr := errors.New("record failed")
	err := trackTUIWebEmit(func(flight.Snapshot) error {
		order = append(order, "record")
		return recordErr
	}, func(flight.Snapshot) { order = append(order, "publish") }, func(flight.Snapshot) error {
		order = append(order, "emit")
		return nil
	})(snapshot)
	if !errors.Is(err, recordErr) || fmt.Sprint(order) != "[record]" {
		t.Fatalf("record failure order=%v err=%v", order, err)
	}
	order = nil
	err = trackTUIWebEmit(func(flight.Snapshot) error {
		order = append(order, "record")
		return nil
	}, func(flight.Snapshot) { order = append(order, "publish") }, func(flight.Snapshot) error {
		order = append(order, "emit")
		return nil
	})(snapshot)
	if err != nil || fmt.Sprint(order) != "[record publish emit]" {
		t.Fatalf("success order=%v err=%v", order, err)
	}
	order = nil
	emitErr := errors.New("ui emit failed")
	err = trackTUIWebEmit(nil, func(flight.Snapshot) { order = append(order, "publish") }, func(flight.Snapshot) error {
		order = append(order, "emit")
		return emitErr
	})(snapshot)
	if !errors.Is(err, emitErr) || fmt.Sprint(order) != "[publish emit]" {
		t.Fatalf("emit failure order=%v err=%v", order, err)
	}

	// Explicit track recording and live web publication coexist for one snapshot.
	originalServer := newTrackLiveServer
	t.Cleanup(func() { newTrackLiveServer = originalServer })
	published := make(chan flight.Snapshot, 1)
	server := &fakeLiveBrowserServer{
		url:   "http://127.0.0.1:4581/s/record-coexist/",
		serve: func(ctx context.Context) error { <-ctx.Done(); return nil },
		publish: func(snapshot flight.Snapshot) {
			published <- snapshot
		},
	}
	newTrackLiveServer = func(trackweb.LiveOptions) (liveBrowserServer, error) { return server, nil }
	controller := newLiveWebController(context.Background(), trackweb.LiveOptions{Query: "abc001", Provider: "ADSB.lol", Interval: time.Second, Timeout: time.Second})
	defer controller.Close()
	path := t.TempDir() + "/tui-web.ndjson"
	writer, err := recording.CreateTrack(path, trackRecordingMetadata("ADSB.lol", 10*time.Second, "abc001", "TEST123", flight.Target{Kind: flight.ByHex, Value: "abc001"}))
	if err != nil {
		t.Fatal(err)
	}
	emitted := make(chan flight.Snapshot, 1)
	err = trackTUIWebEmit(writer.Write, controller.Publish, func(got flight.Snapshot) error {
		emitted <- got
		return nil
	})(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-emitted:
		if !reflect.DeepEqual(got, snapshot) {
			t.Fatalf("UI emit snapshot = %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("UI emit missing")
	}
	select {
	case got := <-published:
		if !reflect.DeepEqual(got, snapshot) {
			t.Fatalf("web published snapshot = %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("web publish missing")
	}
	reader, err := recording.OpenTrack(path)
	if err != nil {
		t.Fatal(err)
	}
	recorded, err := reader.Next()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reader.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("expected recording EOF, got %v", err)
	}
	complete, warnings := reader.Complete(), reader.Warnings()
	reader.Close()
	if !reflect.DeepEqual(recorded, snapshot) || !complete || len(warnings) != 0 {
		t.Fatalf("recording = %+v complete=%v warnings=%v", recorded, complete, warnings)
	}
}

func TestRunTrackTUIWithWebWKeyAndClosedController(t *testing.T) {
	originalServer := newTrackLiveServer
	t.Cleanup(func() { newTrackLiveServer = originalServer })
	originalOpener := openTrackLiveBrowser
	t.Cleanup(func() { openTrackLiveBrowser = originalOpener })
	serveStopped := make(chan struct{})
	server := &fakeLiveBrowserServer{
		url: "http://127.0.0.1:4582/s/tui-web-token/",
		serve: func(ctx context.Context) error {
			<-ctx.Done()
			close(serveStopped)
			return nil
		},
	}
	newTrackLiveServer = func(trackweb.LiveOptions) (liveBrowserServer, error) { return server, nil }
	openerURLs := make(chan string, 4)
	openTrackLiveBrowser = func(_ context.Context, rawURL string) error {
		openerURLs <- rawURL
		return nil
	}
	initial := flight.Snapshot{Query: "abc001", Callsign: "TEST123", Source: "ADSB.lol", Status: "connecting"}
	controller := newLiveWebController(context.Background(), trackweb.LiveOptions{
		Query: "abc001", Callsign: "TEST123", Provider: "ADSB.lol",
		Interval: 10 * time.Second, Timeout: 5 * time.Second, Initial: initial,
	})
	input, keys := io.Pipe()
	defer input.Close()
	defer keys.Close()
	output := &syncBuffer{}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		result <- runTrackTUIWithWeb(ctx, input, output, initial, 10*time.Second, nil, controller,
			func(ctx context.Context, emit func(flight.Snapshot) error) error {
				snapshot := controllerSnapshot(time.Now().UTC(), 59.6, 18.0)
				if err := trackTUIWebEmit(nil, controller.Publish, emit)(snapshot); err != nil {
					return err
				}
				<-ctx.Done()
				return ctx.Err()
			})
	}()
	waitForOutput(t, output, "TEST123", 5*time.Second)
	if _, err := io.WriteString(keys, "w"); err != nil {
		t.Fatal(err)
	}
	waitForOutput(t, output, "Web view: "+server.url, 5*time.Second)
	select {
	case got := <-openerURLs:
		if got != server.url {
			t.Fatalf("opener URL = %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("TUI w did not invoke opener")
	}
	if _, err := io.WriteString(keys, "w"); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-openerURLs:
		if got != server.url {
			t.Fatalf("repeated opener URL = %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("repeated TUI w did not retry opener")
	}
	if _, err := io.WriteString(keys, "q"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("runTrackTUIWithWeb after q = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("runTrackTUIWithWeb did not exit after q")
	}
	controller.Close()
	select {
	case <-serveStopped:
	default:
		t.Fatal("controller Close did not stop server")
	}
}

func TestNearbyDetailWebPublicationEscCloseAndNewSession(t *testing.T) {
	originalServer := newTrackLiveServer
	t.Cleanup(func() { newTrackLiveServer = originalServer })
	originalOpener := openTrackLiveBrowser
	t.Cleanup(func() { openTrackLiveBrowser = originalOpener })
	openTrackLiveBrowser = func(context.Context, string) error { return nil }

	var mu sync.Mutex
	type detailServer struct {
		server    *fakeLiveBrowserServer
		options   trackweb.LiveOptions
		stopped   chan struct{}
		publishes chan flight.Snapshot
	}
	var servers []*detailServer
	newTrackLiveServer = func(options trackweb.LiveOptions) (liveBrowserServer, error) {
		mu.Lock()
		defer mu.Unlock()
		index := len(servers) + 1
		ds := &detailServer{options: options, stopped: make(chan struct{}), publishes: make(chan flight.Snapshot, 10)}
		ds.server = &fakeLiveBrowserServer{
			url: fmt.Sprintf("http://127.0.0.1:%d/s/detail-session-%d/", 4600+index, index),
			serve: func(ctx context.Context) error {
				<-ctx.Done()
				close(ds.stopped)
				return nil
			},
			publish: func(snapshot flight.Snapshot) { ds.publishes <- snapshot },
		}
		servers = append(servers, ds)
		return ds.server, nil
	}
	slot := &nearbyDetailWebSlot{}
	factory := newNearbyDetailWebFactory(context.Background(), "ADSB.fi", 10*time.Second, 6*time.Second, slot)
	now := time.Now().UTC()
	lat, lon := 59.6, 18.0
	nearbySnapshot := flight.NearbySnapshot{CheckedAt: now, Location: flight.Location{Name: "Stockholm", Source: "city", Latitude: 59.33, Longitude: 18.07}, RadiusNM: 25, Source: "ADSB.fi", Status: "visible",
		Aircraft: []flight.NearbyAircraft{{Aircraft: flight.Aircraft{Hex: "abc001", Callsign: "TEST123", Registration: "SE-TST", Latitude: &lat, Longitude: &lon, PositionUpdated: &now}, DistanceNM: 0.5, Direction: "N"}}}
	input, keys := io.Pipe()
	defer input.Close()
	defer keys.Close()
	scanReady := make(chan struct{}, 2)
	scan := func(ctx context.Context, emit func(flight.NearbySnapshot) error) error {
		if err := emit(nearbySnapshot); err != nil {
			return err
		}
		scanReady <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	}
	detailUpdate := make(chan struct{}, 1)
	detailSecond := make(chan struct{}, 1)
	detailStarted := make(chan struct{}, 2)
	track := func(ctx context.Context, selection flight.Selection, emit func(flight.Snapshot) error) error {
		controller := slot.current()
		detailStarted <- struct{}{}
		first := controllerSnapshot(time.Now().UTC(), 59.6, 18.0)
		if err := trackTUIWebEmit(nil, controller.Publish, emit)(first); err != nil {
			return err
		}
		detailUpdate <- struct{}{}
		select {
		case <-detailSecond:
			second := controllerSnapshot(time.Now().UTC().Add(time.Second), 59.61, 18.01)
			if err := trackTUIWebEmit(nil, controller.Publish, emit)(second); err != nil {
				return err
			}
		case <-ctx.Done():
			return ctx.Err()
		}
		<-ctx.Done()
		return ctx.Err()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		err := dashboard.BrowseWithOptions(ctx, input, io.Discard, nearbySnapshot, 10*time.Second, scan, track, dashboard.BrowseOptions{
			NewDetailRecorder: newNearbyDetailRecorderFactory("ADSB.fi", 10*time.Second, &nearbyDetailRecorderSlot{}),
			NewDetailWeb:      factory,
		})
		slot.finalize()
		result <- err
	}()
	waitTestSignal(t, scanReady, "nearby scan start")
	mu.Lock()
	if len(servers) != 0 {
		t.Fatalf("nearby list started %d web servers before detail", len(servers))
	}
	mu.Unlock()
	if _, err := io.WriteString(keys, "\r"); err != nil {
		t.Fatal(err)
	}
	waitTestSignal(t, detailStarted, "first detail start")
	waitTestSignal(t, detailUpdate, "first detail publish")
	mu.Lock()
	if len(servers) != 1 {
		t.Fatalf("detail servers = %d, want 1", len(servers))
	}
	firstServer := servers[0]
	mu.Unlock()
	select {
	case got := <-firstServer.publishes:
		if got.Query != "abc001" {
			t.Fatalf("first detail publish = %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("first detail snapshot not published")
	}
	close(detailSecond)
	select {
	case got := <-firstServer.publishes:
		if got.Query != "abc001" || got.Aircraft[0].Latitude == nil || *got.Aircraft[0].Latitude != 59.61 {
			t.Fatalf("updated detail publish = %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("updated detail snapshot not published")
	}
	if firstServer.options.Query != "abc001" || firstServer.options.Callsign != "TEST123" || firstServer.options.Provider != "ADSB.fi" {
		t.Fatalf("first detail live options = %+v", firstServer.options)
	}
	if _, err := io.WriteString(keys, "\x1b"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-firstServer.stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("Esc did not close first detail web server")
	}
	waitTestSignal(t, scanReady, "scan restart after Esc")
	if _, err := io.WriteString(keys, "\r"); err != nil {
		t.Fatal(err)
	}
	waitTestSignal(t, detailStarted, "second detail start")
	waitTestSignal(t, detailUpdate, "second detail publish")
	mu.Lock()
	if len(servers) != 2 || servers[1] == servers[0] || servers[1].server.url == servers[0].server.url {
		t.Fatalf("new detail did not get a new web session: %d", len(servers))
	}
	secondServer := servers[1]
	mu.Unlock()
	select {
	case <-secondServer.publishes:
	case <-time.After(2 * time.Second):
		t.Fatal("second detail snapshot not published")
	}
	if _, err := io.WriteString(keys, "q"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("nearby web browse after q = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("nearby web browse did not exit after q")
	}
	select {
	case <-secondServer.stopped:
	default:
		t.Fatal("quit did not close second detail web server")
	}
}

func TestNearbyDetailWebSlotRemovesClosedAndFinalizeCleansUnstarted(t *testing.T) {
	originalServer := newTrackLiveServer
	t.Cleanup(func() { newTrackLiveServer = originalServer })
	originalOpener := openTrackLiveBrowser
	t.Cleanup(func() { openTrackLiveBrowser = originalOpener })
	openTrackLiveBrowser = func(context.Context, string) error { return nil }

	type serverRecord struct {
		server  *fakeLiveBrowserServer
		started chan struct{}
		stopped chan struct{}
	}
	var mu sync.Mutex
	var records []*serverRecord
	newTrackLiveServer = func(trackweb.LiveOptions) (liveBrowserServer, error) {
		mu.Lock()
		defer mu.Unlock()
		index := len(records) + 1
		rec := &serverRecord{started: make(chan struct{}), stopped: make(chan struct{})}
		rec.server = &fakeLiveBrowserServer{
			url: fmt.Sprintf("http://127.0.0.1:%d/s/slot-close-%d/", 4700+index, index),
			serve: func(ctx context.Context) error {
				close(rec.started)
				<-ctx.Done()
				close(rec.stopped)
				return nil
			},
		}
		records = append(records, rec)
		return rec.server, nil
	}
	observed := time.Now().UTC()
	lat, lon := 59.6, 18.0
	selection := func(hex string) flight.Selection {
		return flight.Selection{
			Aircraft:   flight.Aircraft{Hex: hex, Callsign: "TEST123", Latitude: &lat, Longitude: &lon},
			ObservedAt: observed,
		}
	}
	slot := &nearbyDetailWebSlot{}
	factory := newNearbyDetailWebFactory(context.Background(), "ADSB.fi", 10*time.Second, 6*time.Second, slot)
	first, ok := factory(selection("abc001")).(*liveWebController)
	if !ok || first == nil || slot.current() != first {
		t.Fatalf("first factory launcher = %T current=%v", first, slot.current())
	}
	first.Publish(controllerSnapshot(time.Now().UTC(), 59.6, 18.0))
	mu.Lock()
	if len(records) != 1 {
		mu.Unlock()
		t.Fatalf("started detail server count = %d, want 1", len(records))
	}
	rec := records[0]
	mu.Unlock()
	waitTestSignal(t, rec.started, "slot detail server start")

	first.Close()
	select {
	case <-rec.stopped:
	default:
		t.Fatal("Close returned before detail server stopped")
	}
	if slot.current() != nil {
		t.Fatal("closed controller remained current in slot")
	}
	slot.mu.Lock()
	retained := len(slot.controllers)
	slot.mu.Unlock()
	if retained != 0 {
		t.Fatalf("closed controller retained in slot: %d", retained)
	}
	if _, closes := rec.server.counts(); closes != 1 {
		t.Fatalf("started detail server closes = %d, want 1", closes)
	}
	first.Close()

	// Controllers created but never started remain tracked until closed or finalize.
	second, ok := factory(selection("abc002")).(*liveWebController)
	if !ok || second == nil || slot.current() != second {
		t.Fatalf("second factory launcher = %T current=%v", second, slot.current())
	}
	third, ok := factory(selection("abc003")).(*liveWebController)
	if !ok || third == nil || third == second || slot.current() != third {
		t.Fatalf("third factory launcher = %T current=%v", third, slot.current())
	}
	second.Close()
	if slot.current() != third {
		t.Fatalf("closing an older controller cleared current: %v", slot.current())
	}
	slot.mu.Lock()
	if len(slot.controllers) != 1 || slot.controllers[0] != third {
		slot.mu.Unlock()
		t.Fatal("closed older controller retained or wrong controller removed")
	}
	slot.mu.Unlock()
	slot.finalize()
	if slot.current() != nil {
		t.Fatal("finalized slot retained current controller")
	}
	slot.mu.Lock()
	retained = len(slot.controllers)
	slot.mu.Unlock()
	if retained != 0 {
		t.Fatalf("finalized slot retained controllers: %d", retained)
	}
	if url, err := third.Launch(); url != "" || err == nil {
		t.Fatalf("finalized unstarted controller Launch = %q, %v", url, err)
	}
	if url, err := second.Launch(); url != "" || err == nil {
		t.Fatalf("closed unstarted controller Launch = %q, %v", url, err)
	}
	mu.Lock()
	after := len(records)
	mu.Unlock()
	if after != 1 {
		t.Fatalf("finalize/Launch created %d servers, want 1", after)
	}
	if _, closes := rec.server.counts(); closes != 1 {
		t.Fatalf("slot finalize reclosed removed server: %d", closes)
	}
	slot.finalize()
	slot.add(nil)
	slot.remove(nil)
}

func TestNearbyDetailWebSlotConcurrentCloseAndFinalize(t *testing.T) {
	originalServer := newTrackLiveServer
	t.Cleanup(func() { newTrackLiveServer = originalServer })
	originalOpener := openTrackLiveBrowser
	t.Cleanup(func() { openTrackLiveBrowser = originalOpener })
	openTrackLiveBrowser = func(context.Context, string) error { return nil }
	started := make(chan struct{})
	stopped := make(chan struct{})
	server := &fakeLiveBrowserServer{
		url: "http://127.0.0.1:4710/s/slot-concurrent/",
		serve: func(ctx context.Context) error {
			close(started)
			<-ctx.Done()
			close(stopped)
			return nil
		},
	}
	newTrackLiveServer = func(trackweb.LiveOptions) (liveBrowserServer, error) { return server, nil }
	observed := time.Now().UTC()
	lat, lon := 59.6, 18.0
	slot := &nearbyDetailWebSlot{}
	factory := newNearbyDetailWebFactory(context.Background(), "ADSB.fi", 10*time.Second, 6*time.Second, slot)
	controller, ok := factory(flight.Selection{Aircraft: flight.Aircraft{Hex: "abc001", Callsign: "TEST123", Latitude: &lat, Longitude: &lon}, ObservedAt: observed}).(*liveWebController)
	if !ok || controller == nil {
		t.Fatalf("factory launcher = %T", controller)
	}
	controller.Publish(controllerSnapshot(time.Now().UTC(), 59.6, 18.0))
	waitTestSignal(t, started, "concurrent slot server start")

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			controller.Close()
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		slot.finalize()
	}()
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("concurrent Close/finalize deadlocked")
	}
	select {
	case <-stopped:
	default:
		t.Fatal("concurrent Close returned before server stopped")
	}
	if _, closes := server.counts(); closes != 1 {
		t.Fatalf("concurrent close closed server %d times, want 1", closes)
	}
	if slot.current() != nil {
		t.Fatal("slot retained controller after concurrent Close/finalize")
	}
	slot.mu.Lock()
	retained := len(slot.controllers)
	slot.mu.Unlock()
	if retained != 0 {
		t.Fatalf("slot retained %d controllers after concurrent Close/finalize", retained)
	}
	if url, err := controller.Launch(); url != "" || err == nil {
		t.Fatalf("concurrently closed controller Launch = %q, %v", url, err)
	}

	// The close-completion hook runs once even under concurrent and repeated Close.
	hooked := newLiveWebController(context.Background(), trackweb.LiveOptions{Query: "abc001", Provider: "ADSB.fi", Interval: time.Second, Timeout: time.Second})
	hooked.setOnClose(nil)
	hookCalls := make(chan struct{}, 8)
	hooked.setOnClose(func() { hookCalls <- struct{}{} })
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			hooked.Close()
		}()
	}
	wg.Wait()
	hooked.Close()
	if len(hookCalls) != 1 {
		t.Fatalf("close hook calls = %d, want 1", len(hookCalls))
	}
	late := make(chan struct{}, 1)
	hooked.setOnClose(func() { late <- struct{}{} })
	if len(late) != 1 {
		t.Fatal("hook registered after Close did not run")
	}
}
