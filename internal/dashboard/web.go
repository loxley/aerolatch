package dashboard

import (
	"sync"
	"sync/atomic"

	"aerolatch/internal/flight"

	tea "charm.land/bubbletea/v2"
)

// WebLauncher opens the loopback live browser view for the current tracking
// session. Launch returns the capability URL even when opening the local
// browser fails; the error is UI-safe and token-redacted.
type WebLauncher interface {
	Launch() (url string, openerErr error)
}

// DetailWebLauncherFactory creates one web launcher for a new nearby detail
// session. Returning nil disables the web key for that detail view.
type DetailWebLauncherFactory func(flight.Selection) WebLauncher

// webSessionID identifies one model attachment to a web launcher without
// comparing interfaces (whose dynamic concrete types may be uncomparable).
type webSessionID uint64

var webSessionSeq atomic.Uint64

func newWebSessionID() webSessionID { return webSessionID(webSessionSeq.Add(1)) }

type webLaunchMsg struct {
	session webSessionID
	url     string
	err     error
}

func launchWebCommand(session webSessionID, launcher WebLauncher) tea.Cmd {
	return func() tea.Msg {
		if launcher == nil {
			return webLaunchMsg{session: session}
		}
		url, err := launcher.Launch()
		return webLaunchMsg{session: session, url: url, err: err}
	}
}

func closeWebLauncher(launcher WebLauncher) {
	if launcher == nil {
		return
	}
	switch closer := launcher.(type) {
	case interface{ Close() }:
		closer.Close()
	case interface{ Close() error }:
		_ = closer.Close()
	}
}

type webCloseSession struct {
	launcher WebLauncher
	once     sync.Once
	done     chan struct{}
}

type webCloseTracker struct {
	mu       sync.Mutex
	sessions []*webCloseSession
}

func newWebCloseTracker() *webCloseTracker {
	return &webCloseTracker{}
}

func (t *webCloseTracker) newSession(launcher WebLauncher) *webCloseSession {
	if launcher == nil || t == nil {
		return nil
	}
	session := &webCloseSession{launcher: launcher, done: make(chan struct{})}
	t.mu.Lock()
	t.sessions = append(t.sessions, session)
	t.mu.Unlock()
	return session
}

// closeAsync starts one goroutine per session; repeated calls are no-ops and
// never close the same session twice.
func (t *webCloseTracker) closeAsync(session *webCloseSession) {
	if session == nil {
		return
	}
	session.once.Do(func() {
		go func() {
			defer close(session.done)
			closeWebLauncher(session.launcher)
		}()
	})
}

// wait starts any unclosed sessions and joins every close operation started
// for this browse session.
func (t *webCloseTracker) wait() {
	if t == nil {
		return
	}
	t.mu.Lock()
	sessions := append([]*webCloseSession(nil), t.sessions...)
	t.mu.Unlock()
	for _, session := range sessions {
		t.closeAsync(session)
	}
	for _, session := range sessions {
		<-session.done
	}
}
