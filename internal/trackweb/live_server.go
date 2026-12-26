package trackweb

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"aerolatch/internal/flight"
)

const (
	liveCSP                 = "default-src 'none'; script-src 'self' blob:; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob: https://tiles.openfreemap.org; font-src https://tiles.openfreemap.org; connect-src 'self' https://tiles.openfreemap.org; worker-src blob:; base-uri 'none'; form-action 'none'"
	liveReadHeaderTimeout   = 5 * time.Second
	liveIdleTimeout         = 60 * time.Second
	liveMaxHeaderBytes      = 16 * 1024
	liveWriteDeadline       = 5 * time.Second
	liveClosedWriteDeadline = 1 * time.Second
	liveShutdownTimeout     = 5 * time.Second
)

var liveRandomReader io.Reader = rand.Reader

type liveSubscriber struct {
	wake chan struct{}
}

// LiveServer serves a capability-scoped loopback live page and SSE updates.
type LiveServer struct {
	options             LiveOptions
	listener            net.Listener
	server              *http.Server
	addr                string
	token               string
	maxSubscribers      int
	heartbeat           time.Duration
	writeDeadline       time.Duration
	closedWriteDeadline time.Duration
	shutdownTimeout     time.Duration

	mu          sync.RWMutex
	state       *liveState
	subscribers map[*liveSubscriber]struct{}

	closed       atomic.Bool
	closedCh     chan struct{}
	closeOnce    sync.Once
	resourceOnce sync.Once
	closeErr     error
}

// NewLiveServer binds a loopback listener and creates a live browser server.
func NewLiveServer(options LiveOptions) (*LiveServer, error) {
	options = normalizeLiveOptions(options)
	token, err := generateLiveToken()
	if err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	server := &LiveServer{
		options:             options,
		listener:            listener,
		addr:                listener.Addr().String(),
		token:               token,
		maxSubscribers:      options.MaxSubscribers,
		heartbeat:           options.Heartbeat,
		writeDeadline:       liveWriteDeadline,
		closedWriteDeadline: liveClosedWriteDeadline,
		shutdownTimeout:     liveShutdownTimeout,
		state:               newLiveState(options, options.Initial, now),
		subscribers:         make(map[*liveSubscriber]struct{}),
		closedCh:            make(chan struct{}),
	}
	server.server = &http.Server{
		Handler:           http.HandlerFunc(server.serveHTTP),
		ReadHeaderTimeout: liveReadHeaderTimeout,
		IdleTimeout:       liveIdleTimeout,
		MaxHeaderBytes:    liveMaxHeaderBytes,
		ErrorLog:          log.New(io.Discard, "", 0),
	}
	return server, nil
}

func generateLiveToken() (string, error) {
	raw := make([]byte, 32)
	if _, err := io.ReadFull(liveRandomReader, raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// URL returns the capability URL for the live page.
func (s *LiveServer) URL() string {
	return "http://" + s.addr + "/s/" + s.token + "/"
}

// Publish normalizes one tracker snapshot and wakes subscribers without
// blocking on client reads or writes.
func (s *LiveServer) Publish(snapshot flight.Snapshot) {
	now := time.Now().UTC()
	s.mu.Lock()
	s.state = nextLiveState(s.state, s.options, snapshot, now)
	for subscriber := range s.subscribers {
		select {
		case subscriber.wake <- struct{}{}:
		default:
		}
	}
	s.mu.Unlock()
}

func (s *LiveServer) signalClosed() {
	s.closeOnce.Do(func() {
		s.closed.Store(true)
		close(s.closedCh)
	})
}

func (s *LiveServer) shutdown() {
	s.signalClosed()
	shutdownTimeout := s.shutdownTimeout
	if shutdownTimeout <= 0 {
		shutdownTimeout = liveShutdownTimeout
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	shutdownErr := s.server.Shutdown(shutdownCtx)
	cancel()
	if shutdownErr != nil {
		_ = s.server.Close()
	}
}

// Serve serves until ctx is cancelled, sends the final closed SSE event, and
// shuts down active handlers gracefully.
func (s *LiveServer) Serve(ctx context.Context) error {
	if ctx == nil {
		return errors.New("live server requires a context")
	}
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- s.server.Serve(s.listener)
	}()
	select {
	case <-ctx.Done():
		s.shutdown()
		err := <-serveErr
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case err := <-serveErr:
		s.shutdown()
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}

// Close releases the listener and active connections. It is idempotent and is
// intended for early cleanup before or alongside Serve shutdown.
func (s *LiveServer) Close() error {
	s.signalClosed()
	s.resourceOnce.Do(func() {
		s.closeErr = s.listener.Close()
		if errors.Is(s.closeErr, net.ErrClosed) {
			s.closeErr = nil
		}
		if err := s.server.Close(); err != nil && !errors.Is(err, http.ErrServerClosed) && s.closeErr == nil {
			s.closeErr = err
		}
	})
	return s.closeErr
}

func (s *LiveServer) currentState() *liveState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state
}

func (s *LiveServer) subscriberCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.subscribers)
}

func (s *LiveServer) serveHTTP(w http.ResponseWriter, r *http.Request) {
	setLiveSecurityHeaders(w)
	if r.Host != s.addr {
		writeLiveStatus(w, r, http.StatusForbidden, "Forbidden\n", nil)
		return
	}
	path := r.URL.Path
	if !strings.HasPrefix(path, "/s/") {
		writeLiveGenericNotFound(w, r)
		return
	}
	rest := strings.TrimPrefix(path, "/s/")
	slash := strings.IndexByte(rest, '/')
	if slash < 0 {
		writeLiveGenericNotFound(w, r)
		return
	}
	gotToken := rest[:slash]
	remainder := rest[slash+1:]
	if subtle.ConstantTimeCompare([]byte(gotToken), []byte(s.token)) != 1 {
		writeLiveGenericNotFound(w, r)
		return
	}
	switch {
	case remainder == "":
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeLiveStatus(w, r, http.StatusMethodNotAllowed, "Method not allowed\n", map[string]string{"Allow": "GET, HEAD"})
			return
		}
		s.handleLivePage(w, r)
	case remainder == "events":
		if r.Method != http.MethodGet {
			writeLiveStatus(w, r, http.StatusMethodNotAllowed, "Method not allowed\n", map[string]string{"Allow": "GET"})
			return
		}
		s.handleLiveEvents(w, r)
	case strings.HasPrefix(remainder, "assets/"):
		name := strings.TrimPrefix(remainder, "assets/")
		asset, ok := liveAssetFor(name)
		if !ok || strings.Contains(name, "/") || name == "" || name == "." || name == ".." {
			writeLiveGenericNotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeLiveStatus(w, r, http.StatusMethodNotAllowed, "Method not allowed\n", map[string]string{"Allow": "GET, HEAD"})
			return
		}
		s.handleLiveAsset(w, r, asset)
	default:
		writeLiveGenericNotFound(w, r)
	}
}

func setLiveSecurityHeaders(w http.ResponseWriter) {
	header := w.Header()
	header.Set("Content-Security-Policy", liveCSP)
	header.Set("Referrer-Policy", "no-referrer")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("X-Frame-Options", "DENY")
	header.Set("Cross-Origin-Opener-Policy", "same-origin")
	header.Set("Cross-Origin-Resource-Policy", "same-origin")
	header.Set("Permissions-Policy", "geolocation=(), camera=(), microphone=()")
	header.Set("Cache-Control", "no-store")
}

func writeLiveStatus(w http.ResponseWriter, r *http.Request, status int, body string, extra map[string]string) {
	for name, value := range extra {
		w.Header().Set(name, value)
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, body)
	}
}

func writeLiveGenericNotFound(w http.ResponseWriter, r *http.Request) {
	writeLiveStatus(w, r, http.StatusNotFound, "Not found\n", nil)
}

func (s *LiveServer) handleLivePage(w http.ResponseWriter, r *http.Request) {
	state := s.currentState()
	query := valueOrUnavailable(state.Query)
	callsign := state.Callsign
	provider := valueOrUnavailable(state.Provider)
	interval := time.Duration(state.IntervalMs) * time.Millisecond
	document := livePageDocument{
		Query:               query,
		Callsign:            callsign,
		Provider:            provider,
		Interval:            interval.String(),
		Attribution:         trackHTMLAttributionFor(state.Provider),
		MapLibreVersion:     mapLibreGLVersion,
		MapLibreLicenseName: mapLibreGLLicenseName,
		MapLibreAttribution: mapLibreGLAttribution,
	}
	var output bytes.Buffer
	if err := livePageTemplate.Execute(&output, document); err != nil {
		writeLiveStatus(w, r, http.StatusInternalServerError, "Internal server error\n", nil)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(output.Len()))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(output.Bytes())
	}
}

func (s *LiveServer) handleLiveAsset(w http.ResponseWriter, r *http.Request, asset liveAsset) {
	w.Header().Set("Content-Type", asset.contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(asset.body)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, asset.body)
	}
}

func (s *LiveServer) handleLiveEvents(w http.ResponseWriter, r *http.Request) {
	if s.closed.Load() {
		writeLiveStatus(w, r, http.StatusServiceUnavailable, "Service unavailable\n", nil)
		return
	}
	subscriber := &liveSubscriber{wake: make(chan struct{}, 1)}
	s.mu.Lock()
	if len(s.subscribers) >= s.maxSubscribers {
		s.mu.Unlock()
		writeLiveStatus(w, r, http.StatusServiceUnavailable, "Service unavailable\n", map[string]string{"Retry-After": "1"})
		return
	}
	s.subscribers[subscriber] = struct{}{}
	initial := s.state
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.subscribers, subscriber)
		s.mu.Unlock()
	}()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store, no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher, ok := w.(http.Flusher)
	if !ok {
		return
	}
	controller := http.NewResponseController(w)
	writeBlock := func(block string, deadline time.Duration) error {
		if deadline <= 0 {
			deadline = s.writeDeadline
		}
		_ = controller.SetWriteDeadline(time.Now().Add(deadline))
		_, err := io.WriteString(w, block)
		if err == nil {
			flusher.Flush()
		}
		_ = controller.SetWriteDeadline(time.Time{})
		return err
	}
	initialJSON, err := json.Marshal(initial)
	if err != nil {
		return
	}
	if err := writeBlock(fmt.Sprintf("retry: %d\nevent: state\ndata: %s\n\n", liveRetryHintMilliseconds, initialJSON), s.writeDeadline); err != nil {
		return
	}
	lastRevision := initial.Revision
	lastFixID := latestFixID(initial.Fixes)
	ticker := time.NewTicker(s.heartbeat)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.closedCh:
			closedJSON, _ := json.Marshal(liveClosedEvent{Schema: liveStateSchema, Reason: "session_closed"})
			_ = writeBlock(fmt.Sprintf("event: closed\ndata: %s\n\n", closedJSON), s.closedWriteDeadline)
			return
		case <-subscriber.wake:
			s.mu.RLock()
			current := s.state
			s.mu.RUnlock()
			if current.Revision == lastRevision {
				continue
			}
			block := ""
			if current.EvictedBeforeFixID > 0 && lastFixID+1 < current.EvictedBeforeFixID {
				stateJSON, err := json.Marshal(current)
				if err != nil {
					return
				}
				block = fmt.Sprintf("retry: %d\nevent: state\ndata: %s\n\n", liveRetryHintMilliseconds, stateJSON)
			} else {
				update := buildLiveUpdate(lastFixID, current)
				updateJSON, err := json.Marshal(update)
				if err != nil {
					return
				}
				block = fmt.Sprintf("event: update\ndata: %s\n\n", updateJSON)
			}
			if err := writeBlock(block, s.writeDeadline); err != nil {
				return
			}
			lastRevision = current.Revision
			lastFixID = latestFixID(current.Fixes)
		case <-ticker.C:
			if err := writeBlock(": heartbeat\n\n", s.writeDeadline); err != nil {
				return
			}
		}
	}
}
