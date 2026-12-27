package cli

import (
	"context"
	"errors"
	"sync"
	"time"

	"aerolatch/internal/dashboard"
	"aerolatch/internal/flight"
	"aerolatch/internal/nearby"
	"aerolatch/internal/trackweb"
)

// liveWebController lazily owns one loopback live browser server and its
// browser-opening attempts for a single track or nearby-detail session.
type liveWebController struct {
	options trackweb.LiveOptions

	mu             sync.Mutex
	ctx            context.Context
	cancel         context.CancelFunc
	server         liveBrowserServer
	serveDone      chan struct{}
	startAttempted bool
	lastErr        error
	lastURL        string
	closed         bool
	closeDone      chan struct{}
	onClose        func()
	activeOpens    map[chan struct{}]struct{}
}

var _ dashboard.WebLauncher = (*liveWebController)(nil)

func newLiveWebController(parent context.Context, options trackweb.LiveOptions) *liveWebController {
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	return &liveWebController{
		options:     options,
		ctx:         ctx,
		cancel:      cancel,
		closeDone:   make(chan struct{}),
		activeOpens: make(map[chan struct{}]struct{}),
	}
}

// Publish records a tracker snapshot from session start without blocking on
// browser opening or SSE clients. The first snapshot lazily starts the server.
func (c *liveWebController) Publish(snapshot flight.Snapshot) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	server := c.server
	if server == nil && !c.startAttempted {
		server, _ = c.ensureStartedLocked()
	}
	c.mu.Unlock()
	if server != nil {
		server.Publish(snapshot)
	}
}

// Launch returns the capability URL and attempts to open it in the local
// browser. Repeated calls reuse the same session URL and retry opening.
func (c *liveWebController) Launch() (string, error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return "", errors.New("live browser view session is closed")
	}
	server, err := c.ensureStartedLocked()
	if err != nil {
		rawURL := c.lastURL
		c.mu.Unlock()
		return "", redactLiveBrowserError(rawURL, err)
	}
	url := server.URL()
	c.lastURL = url
	done := make(chan struct{})
	c.activeOpens[done] = struct{}{}
	ctx := c.ctx
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		delete(c.activeOpens, done)
		c.mu.Unlock()
		close(done)
	}()
	if openErr := openTrackLiveBrowser(ctx, url); openErr != nil {
		return url, redactLiveBrowserError(url, openErr)
	}
	return url, nil
}

// setOnClose registers a one-shot callback run when Close completes cleanup.
// A hook registered after Close started runs once closeDone is closed.
func (c *liveWebController) setOnClose(hook func()) {
	if hook == nil {
		return
	}
	c.mu.Lock()
	if c.closed {
		done := c.closeDone
		c.mu.Unlock()
		if done != nil {
			<-done
		}
		hook()
		return
	}
	c.onClose = hook
	c.mu.Unlock()
}

// Close cancels the opener and server, waits for bounded opener cleanup and
// graceful server shutdown/closed SSE delivery, and is idempotent.
func (c *liveWebController) Close() {
	c.mu.Lock()
	if c.closed {
		done := c.closeDone
		c.mu.Unlock()
		if done != nil {
			<-done
		}
		return
	}
	if c.closeDone == nil {
		c.closeDone = make(chan struct{})
	}
	c.closed = true
	c.cancel()
	serveDone := c.serveDone
	active := make([]chan struct{}, 0, len(c.activeOpens))
	for done := range c.activeOpens {
		active = append(active, done)
	}
	closeDone := c.closeDone
	onClose := c.onClose
	c.onClose = nil
	c.mu.Unlock()

	if serveDone != nil {
		<-serveDone
	}
	if len(active) > 0 {
		timer := time.NewTimer(liveOpenCleanupGrace)
		defer timer.Stop()
	waitOpeners:
		for _, done := range active {
			select {
			case <-done:
			case <-timer.C:
				break waitOpeners
			}
		}
	}
	if onClose != nil {
		onClose()
	}
	close(closeDone)
}

func (c *liveWebController) ensureStartedLocked() (liveBrowserServer, error) {
	if c.closed {
		return nil, errors.New("live browser view session is closed")
	}
	if c.server != nil {
		return c.server, nil
	}
	if err := c.ctx.Err(); err != nil {
		c.lastErr = err
		return nil, err
	}
	c.startAttempted = true
	server, err := newTrackLiveServer(c.options)
	if err != nil {
		c.lastErr = err
		return nil, err
	}
	c.server = server
	c.lastErr = nil
	c.lastURL = server.URL()
	serveDone := make(chan struct{})
	c.serveDone = serveDone
	serveCtx := c.ctx
	go func() {
		serveErr := server.Serve(serveCtx)
		_ = server.Close()
		c.mu.Lock()
		if c.server == server {
			c.server = nil
			if !c.closed {
				switch {
				case serveErr != nil && !errors.Is(serveErr, context.Canceled):
					c.lastErr = serveErr
				case serveCtx.Err() == nil:
					c.lastErr = errors.New("live browser server stopped unexpectedly")
				default:
					c.lastErr = serveCtx.Err()
				}
			}
		}
		close(serveDone)
		c.mu.Unlock()
	}()
	return server, nil
}

type nearbyDetailWebSlot struct {
	mu          sync.Mutex
	controllers []*liveWebController
	latest      *liveWebController
}

func (s *nearbyDetailWebSlot) add(controller *liveWebController) {
	if controller == nil {
		return
	}
	s.mu.Lock()
	s.controllers = append(s.controllers, controller)
	s.latest = controller
	s.mu.Unlock()
	controller.setOnClose(func() { s.remove(controller) })
}

func (s *nearbyDetailWebSlot) remove(controller *liveWebController) {
	if controller == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, existing := range s.controllers {
		if existing != controller {
			continue
		}
		copy(s.controllers[i:], s.controllers[i+1:])
		s.controllers[len(s.controllers)-1] = nil
		s.controllers = s.controllers[:len(s.controllers)-1]
		break
	}
	if s.latest == controller {
		s.latest = nil
	}
}

func (s *nearbyDetailWebSlot) current() *liveWebController {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.latest
}

func (s *nearbyDetailWebSlot) finalize() {
	s.mu.Lock()
	controllers := append([]*liveWebController(nil), s.controllers...)
	s.controllers = nil
	s.latest = nil
	s.mu.Unlock()
	for _, controller := range controllers {
		controller.Close()
	}
}

func newNearbyDetailWebFactory(ctx context.Context, provider string, interval, timeout time.Duration, slot *nearbyDetailWebSlot) dashboard.DetailWebLauncherFactory {
	return func(selection flight.Selection) dashboard.WebLauncher {
		normalized := selection
		hex := selection.Aircraft.Hex
		if target, err := flight.NewTarget(flight.ByHex, hex); err == nil {
			hex = target.Value
			normalized.Aircraft.Hex = hex
		}
		controller := newLiveWebController(ctx, trackweb.LiveOptions{
			Query:    hex,
			Callsign: selection.Aircraft.Callsign,
			Provider: provider,
			Interval: interval,
			Timeout:  timeout,
			Initial:  nearby.InitialInspection(normalized, provider),
		})
		slot.add(controller)
		return controller
	}
}
