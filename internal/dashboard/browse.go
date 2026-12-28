package dashboard

import (
	"context"
	"errors"
	"io"
	"time"

	"aerolatch/internal/flight"
	"aerolatch/internal/nearby"

	tea "charm.land/bubbletea/v2"
)

type NearbyRunner func(context.Context, func(flight.NearbySnapshot) error) error
type DetailRunner func(context.Context, flight.Selection, func(flight.Snapshot) error) error

type browserRequest struct {
	generation uint64
	hex        string // Empty means the nearby list.
	selection  flight.Selection
}

type browserData struct {
	generation uint64
	snapshot   any
}

type browserDone struct {
	generation uint64
	err        error
}

// BrowseOptions controls optional nearby detail hooks.
type BrowseOptions struct {
	// NewDetailRecorder creates one interactive recorder per detail session.
	NewDetailRecorder DetailRecorderFactory
	// NewDetailWeb creates one live web launcher per detail session.
	NewDetailWeb DetailWebLauncherFactory
	// Theme selects the TUI palette; zero means auto.
	Theme Theme
	// Catalog optionally injects an alternate theme catalog; nil uses built-ins.
	Catalog *ThemeCatalog
	// ThemePersister persists a theme chosen in the runtime picker; nil is in-memory only.
	ThemePersister ThemePersister
}

// Browse owns one terminal/input reader for the entire navigation session.
// A coordinator cancels and joins each poller before starting the next one.
// Generation tags prevent queued observations from a previous view leaking in.
func Browse(ctx context.Context, input io.Reader, output io.Writer, initial flight.NearbySnapshot, interval time.Duration, scan NearbyRunner, track DetailRunner) error {
	return BrowseWithOptions(ctx, input, output, initial, interval, scan, track, BrowseOptions{})
}

// BrowseWithRecorder is Browse with a per-detail-session recorder factory.
// The factory is invoked only when entering detail and controls interactive
// track recording independently of any nearby-list recording.
func BrowseWithRecorder(ctx context.Context, input io.Reader, output io.Writer, initial flight.NearbySnapshot, interval time.Duration, scan NearbyRunner, track DetailRunner, newDetailRecorder DetailRecorderFactory) error {
	return BrowseWithOptions(ctx, input, output, initial, interval, scan, track, BrowseOptions{NewDetailRecorder: newDetailRecorder})
}

// BrowseWithOptions is Browse with optional per-detail recorder and live web
// launcher factories. Factories are invoked only when entering detail.
func BrowseWithOptions(ctx context.Context, input io.Reader, output io.Writer, initial flight.NearbySnapshot, interval time.Duration, scan NearbyRunner, track DetailRunner, options BrowseOptions) error {
	return browse(ctx, input, output, initial, interval, scan, track, options)
}

func browse(ctx context.Context, input io.Reader, output io.Writer, initial flight.NearbySnapshot, interval time.Duration, scan NearbyRunner, track DetailRunner, options BrowseOptions) error {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	requests := make(chan browserRequest, 1)
	webCloser := newWebCloseTracker()
	m := browserModel{nearby: newNearbyWithTheme(initial, interval, options.Theme, options.Catalog, options.ThemePersister), initial: initial, interval: interval, generation: 1,
		newDetailRecorder: options.NewDetailRecorder, newDetailWeb: options.NewDetailWeb, webCloser: webCloser}
	m.nearby.detailDisabled = track == nil
	m.transition = func(req browserRequest) tea.Cmd {
		return func() tea.Msg {
			select {
			case requests <- req:
			case <-runCtx.Done():
			}
			return nil
		}
	}
	program := tea.NewProgram(m, tea.WithInput(input), tea.WithOutput(output),
		tea.WithWindowSize(80, 24), tea.WithContext(runCtx), tea.WithoutSignalHandler(), tea.WithFPS(15))
	ended := make(chan error, 1)
	go func() {
		current := browserRequest{generation: 1}
		var stop context.CancelFunc
		var result chan error
		start := func(req browserRequest) {
			workerCtx, workerCancel := context.WithCancel(runCtx)
			stop = workerCancel
			workerResult := make(chan error, 1)
			result = workerResult
			send := func(snapshot any) error {
				if err := workerCtx.Err(); err != nil {
					return err
				}
				program.Send(browserData{generation: req.generation, snapshot: snapshot})
				return workerCtx.Err()
			}
			go func() {
				var err error
				if req.hex == "" {
					err = scan(workerCtx, func(s flight.NearbySnapshot) error { return send(s) })
				} else {
					err = track(workerCtx, req.selection, func(s flight.Snapshot) error { return send(s) })
				}
				workerResult <- err
			}()
		}
		start(current)
		var lastErr error
		for {
			select {
			case req := <-requests:
				if req.generation <= current.generation {
					continue
				}
				stop()
				if result != nil {
					<-result
				}
				current, lastErr = req, nil
				start(req)
			case err := <-result:
				lastErr, result = err, nil
				program.Send(browserDone{generation: current.generation, err: err})
			case <-runCtx.Done():
				stop()
				if result != nil {
					lastErr = <-result
				}
				if errors.Is(lastErr, context.Canceled) {
					lastErr = nil
				}
				ended <- lastErr
				return
			}
		}
	}()
	finalModel, uiErr := program.Run()
	cancel()
	workerErr := <-ended
	closeBrowserDetailWeb(finalModel)
	webCloser.wait()
	recordErr := browserRecordingError(finalModel)
	if ctx.Err() != nil {
		if recordErr != nil {
			return errors.Join(ctx.Err(), recordErr)
		}
		return ctx.Err()
	}
	if uiErr != nil {
		if recordErr != nil {
			return errors.Join(uiErr, recordErr)
		}
		return uiErr
	}
	if recordErr != nil {
		if workerErr != nil && !errors.Is(workerErr, context.Canceled) {
			return errors.Join(workerErr, recordErr)
		}
		return recordErr
	}
	return workerErr
}

func browserRecordingError(final tea.Model) error {
	switch m := final.(type) {
	case browserModel:
		return m.detail.recordError
	case *browserModel:
		return m.detail.recordError
	default:
		return nil
	}
}

func closeBrowserDetailWeb(final tea.Model) {
	var closer *webCloseTracker
	switch m := final.(type) {
	case browserModel:
		m.closeDetailWeb()
		closer = m.webCloser
	case *browserModel:
		m.closeDetailWeb()
		closer = m.webCloser
	}
	if closer != nil {
		closer.wait()
	}
}

type browserModel struct {
	nearby            nearbyModel
	detail            model
	detailMode        bool
	initial           flight.NearbySnapshot
	interval          time.Duration
	generation        uint64
	transition        func(browserRequest) tea.Cmd
	newDetailRecorder DetailRecorderFactory
	newDetailWeb      DetailWebLauncherFactory
	detailWeb         WebLauncher
	detailWebSession  *webCloseSession
	webCloser         *webCloseTracker
}

// closeDetailWeb synchronously detaches the current detail launcher so stale
// w/events cannot remain visible, then schedules its Close asynchronously.
func (m *browserModel) closeDetailWeb() {
	if m.detailWebSession != nil {
		if m.webCloser == nil {
			m.webCloser = newWebCloseTracker()
		}
		m.webCloser.closeAsync(m.detailWebSession)
		m.detailWebSession = nil
	} else if m.detailWeb != nil {
		if m.webCloser == nil {
			m.webCloser = newWebCloseTracker()
		}
		session := m.webCloser.newSession(m.detailWeb)
		m.webCloser.closeAsync(session)
	}
	m.detailWeb = nil
	m.detail.web = nil
	m.detail.webSession = 0
	m.detail.webURL = ""
}

func (m *browserModel) attachDetailWeb(web WebLauncher) {
	if m.webCloser == nil {
		m.webCloser = newWebCloseTracker()
	}
	m.detailWeb = web
	m.detailWebSession = m.webCloser.newSession(web)
	m.detail.web = web
	m.detail.webSession = newWebSessionID()
	m.detail.webURL = ""
}

func (m browserModel) Init() tea.Cmd { return tick() }

func (m browserModel) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := message.(type) {
	case tea.WindowSizeMsg:
		n, _ := m.nearby.Update(msg)
		m.nearby = n.(nearbyModel)
		d, _ := m.detail.Update(msg)
		m.detail = d.(model)
		return m, nil
	case browserData:
		if msg.generation != m.generation {
			return m, nil
		}
		switch s := msg.snapshot.(type) {
		case flight.NearbySnapshot:
			message = nearbyMsg(s)
		case flight.Snapshot:
			message = snapshotMsg(s)
		}
	case browserDone:
		if msg.generation != m.generation {
			return m, nil
		}
		message = doneMsg{err: msg.err}
	}
	if m.detailMode {
		if key, ok := message.(tea.KeyPressMsg); ok {
			switch key.String() {
			case "q", "ctrl+c":
				m.closeDetailWeb()
			}
		}
		next, cmd := m.detail.Update(message)
		m.detail = next.(model)
		if m.detail.recordError != nil {
			m.closeDetailWeb()
			return m, tea.Quit
		}
		if m.detail.finished {
			m.closeDetailWeb()
		}
		if m.detail.returnToNearby {
			m.closeDetailWeb()
			selected := m.nearby.selected
			width, height := m.nearby.width, m.nearby.height
			disabled := m.nearby.detailDisabled
			m.nearby = newNearbyWithThemeState(m.initial, m.interval, m.detail.themeState, m.detail.styles)
			m.nearby.selected, m.nearby.width, m.nearby.height = selected, width, height
			m.nearby.detailDisabled = disabled
			m.detailMode = false
			m.generation++
			return m, m.transition(browserRequest{generation: m.generation})
		}
		return m, cmd
	}
	next, cmd := m.nearby.Update(message)
	m.nearby = next.(nearbyModel)
	if hex := m.nearby.picked; hex != "" {
		selection := flight.Selection{ObservedAt: m.nearby.snapshot.CheckedAt}
		for _, row := range m.nearby.rows() {
			if row.Hex == hex {
				selection.Aircraft = row.Aircraft
				break
			}
		}
		m.closeDetailWeb()
		var recorder Recorder
		if m.newDetailRecorder != nil {
			recorder = m.newDetailRecorder(selection)
		}
		var web WebLauncher
		if m.newDetailWeb != nil {
			web = m.newDetailWeb(selection)
		}
		m.detail = newModelWithThemeState(nearby.InitialInspection(selection, m.initial.Source), m.interval, m.nearby.themeState, m.nearby.styles)
		m.detail.canReturn = true
		m.attachDetailWeb(web)
		m.detail.recorder = recorder
		if recorder != nil {
			m.detail.recording = recorder.Status()
		}
		m.detail.width, m.detail.height = m.nearby.width, m.nearby.height
		m.detailMode = true
		m.generation++
		return m, m.transition(browserRequest{generation: m.generation, hex: hex, selection: selection})
	}
	return m, cmd
}

func (m browserModel) View() tea.View {
	if m.detailMode {
		return m.detail.View()
	}
	return m.nearby.View()
}
