package dashboard

import (
	"context"
	"errors"
	"strings"
	"time"

	"aerolatch/internal/flight"

	"aerolatch/internal/mapview"

	tea "charm.land/bubbletea/v2"
)

type snapshotMsg flight.Snapshot
type tickMsg time.Time
type doneMsg struct{ err error }

type event struct {
	at   time.Time
	text string
}

type model struct {
	snapshot                     flight.Snapshot
	interval                     time.Duration
	now                          time.Time
	width, height                int
	received, finished, showHelp bool
	showAirportNames             bool
	quitOnDone                   bool
	replay                       bool
	liveDotOn                    bool
	events                       []event // Newest first; bounded for long-running sessions.
	eventOffset, bodyOffset      int
	points                       []trendPoint
	hex                          string
	lastFix                      time.Time
	lastState, lastPhase         string
	styles                       palette
	canReturn, returnToNearby    bool
	recorder                     Recorder
	recording                    RecorderStatus
	recordError                  error
	web                          WebLauncher
	webSession                   webSessionID
	webURL                       string
	themeState                   themeState
	photoEnabled                 bool
	photoLoader                  PhotoLoader
	photoContext                 context.Context
	photoProtocol                tea.ImageProtocol
	photoCellWidth               int
	photoCellHeight              int
	photoCache                   map[string]photoCacheEntry
	photoCacheOrder              []string
	photoStore                   *photoCacheStore
	photoLoadingKey              string
	photoSession                 uint64
	mapMode                      bool
	mapCamera                    mapview.Camera
	mapCameraReady               bool
	mapCameraUser                bool
	mapCameraSignature           string
	mapPaneViewport              mapview.Viewport
	mapFitCamera                 mapview.Camera
	mapExtentNM                  float64
	mapFollow                    bool
	mapFollowPaused              bool
}

func newModel(initial flight.Snapshot, interval time.Duration) model {
	return newModelWithPalette(initial, interval, newPalette())
}

func newModelWithPalette(initial flight.Snapshot, interval time.Duration, styles palette) model {
	return model{snapshot: initial, interval: interval, now: time.Now().UTC(),
		width: 80, height: 24, liveDotOn: true, styles: styles, webSession: newWebSessionID(),
		themeState: newThemeState(styles.theme, nil, nil)}
}

func newModelWithThemeState(initial flight.Snapshot, interval time.Duration, state themeState, styles palette) model {
	state.picker = themePickerState{}
	m := newModelWithPalette(initial, interval, styles)
	m.themeState = state
	return m
}

func newModelWithTheme(initial flight.Snapshot, interval time.Duration, theme Theme, catalog *ThemeCatalog, persister ThemePersister) model {
	state := newThemeState(theme, catalog, persister)
	return newModelWithThemeState(initial, interval, state, newPaletteForCatalog(state.applied, state.catalog))
}

func tick() tea.Cmd {
	return tea.Tick(time.Second, func(at time.Time) tea.Msg { return tickMsg(at) })
}

func (m model) Init() tea.Cmd {
	if m.photoEnabled && m.photoLoader != nil && !m.replay {
		return tea.Batch(tick(), tea.RequestImageSupport)
	}
	return tick()
}

func (m model) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := message.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.bodyOffset = 0
		if m.mapMode {
			m.syncTrackMapCamera()
		}
	case tea.ImageSupportMsg:
		m.photoProtocol = msg.Protocol
		m.photoCellWidth = msg.CellWidth
		m.photoCellHeight = msg.CellHeight
	case photoResultMsg:
		m.acceptPhotoResult(msg)
	case tea.KeyPressMsg:
		if m.themeState.picker.open {
			key := msg.String()
			if key != "q" && key != "ctrl+c" {
				m.themeState.handlePickerKey(key)
				m.styles = m.themeState.palette()
				return m, m.maybePhotoCommand()
			}
		}
		switch msg.String() {
		case "q", "ctrl+c":
			if err := m.closeRecording(true, "Recording stopped: "); err != nil {
				return m, tea.Quit
			}
			return m, tea.Quit
		case "r":
			if m.recorder != nil && !m.finished {
				if err := m.toggleRecording(); err != nil {
					return m, tea.Quit
				}
			}
		case "w":
			if m.webEnabled() {
				return m, launchWebCommand(m.webSession, m.web)
			}
		case "m":
			if !m.showHelp {
				m.toggleTrackMapMode()
			}
		case "a":
			m.showAirportNames = !m.showAirportNames
			if m.mapMode {
				m.syncTrackMapCamera()
			}
		case "left", "h":
			if m.mapMode && !m.showHelp {
				m.panTrackMap(-1, 0)
			}
		case "right", "l":
			if m.mapMode && !m.showHelp {
				m.panTrackMap(1, 0)
			}
		case "+", "=":
			if m.mapMode && !m.showHelp {
				m.zoomTrackMap(nearbyMapZoomFactor)
			}
		case "-", "_":
			if m.mapMode && !m.showHelp {
				m.zoomTrackMap(1 / nearbyMapZoomFactor)
			}
		case "f":
			if m.mapMode && !m.showHelp {
				m.toggleTrackMapFollow()
			}
		case "0":
			if m.mapMode && !m.showHelp {
				m.resetTrackMapCamera()
			}
		case "T":
			m.showHelp = false
			m.bodyOffset = 0
			m.themeState.openPicker()
			m.styles = m.themeState.palette()
		case "?":
			m.showHelp = !m.showHelp
			m.bodyOffset = 0
		case "esc":
			if m.canReturn && !m.showHelp {
				if err := m.closeRecording(true, "Recording stopped: "); err != nil {
					return m, tea.Quit
				}
				m.returnToNearby = true
				return m, tea.Quit
			}
			m.showHelp = false
			m.bodyOffset = 0
		case "up", "k":
			if m.mapMode && !m.showHelp {
				m.panTrackMap(0, 1)
			} else {
				m.eventOffset = min(max(0, len(m.events)-1), m.eventOffset+1)
			}
		case "down", "j":
			if m.mapMode && !m.showHelp {
				m.panTrackMap(0, -1)
			} else {
				m.eventOffset = max(0, m.eventOffset-1)
			}
		case "pgdown", "ctrl+f":
			m.bodyOffset += max(1, m.height-8)
		case "pgup", "ctrl+b":
			m.bodyOffset = max(0, m.bodyOffset-max(1, m.height-8))
		case "home", "g":
			m.bodyOffset, m.eventOffset = 0, 0
		}
	case snapshotMsg:
		snapshot := flight.Snapshot(msg)
		m.accept(snapshot)
		if m.mapMode {
			m.syncTrackMapCamera()
		}
		if err := m.recordSnapshot(snapshot); err != nil {
			return m, tea.Quit
		}
	case webLaunchMsg:
		if m.finished || m.web == nil || msg.session != m.webSession {
			return m, nil
		}
		if msg.url != "" && msg.url != m.webURL {
			m.webURL = msg.url
			m.addEvent("Web view: " + msg.url)
		}
		if msg.err != nil {
			m.addEvent("Web open warning: " + msg.err.Error())
		}
	case tickMsg:
		m.now = time.Time(msg).UTC()
		m.liveDotOn = !m.liveDotOn
		m.stateEvent()
		if m.mapMode {
			m.syncTrackMapCamera()
		}
		return m, tick()
	case doneMsg:
		m.finished = true
		if msg.err != nil {
			m.addEvent("Tracking stopped: " + msg.err.Error())
		} else {
			m.addEvent("Tracking finished")
		}
		if m.recording.Active {
			prefix := "Recording stopped: "
			if msg.err != nil {
				prefix = "Recording incomplete: "
			}
			if err := m.closeRecording(msg.err == nil, prefix); err != nil {
				m.stateEvent()
				return m, tea.Quit
			}
		}
		m.stateEvent()
		if m.mapMode {
			m.syncTrackMapCamera()
		}
		if m.quitOnDone {
			return m, tea.Quit
		}
	}
	return m, m.maybePhotoCommand()
}

func (m *model) toggleRecording() error {
	previous := m.recording
	status, err := m.recorder.Toggle(m.snapshot, m.received)
	m.recording = status
	if err != nil {
		m.addEvent("Recording failed: " + err.Error())
		if status.Faulted || previous.Active {
			m.recordError = err
			return err
		}
		return nil
	}
	if status.Active {
		m.addEvent("Recording started: " + status.Filename)
	} else {
		name := status.Filename
		if name == "" {
			name = previous.Filename
		}
		m.addEvent("Recording stopped: " + name)
	}
	return nil
}

func (m *model) recordSnapshot(snapshot flight.Snapshot) error {
	if m.recorder == nil || !m.recording.Active {
		return nil
	}
	if err := m.recorder.Write(snapshot); err != nil {
		closeErr := m.recorder.CloseIncomplete()
		if closeErr != nil && !errors.Is(closeErr, err) {
			err = errors.Join(err, closeErr)
		}
		m.recording = m.recorder.Status()
		m.recording.Active = false
		m.recordError = err
		m.addEvent("Recording failed: " + err.Error())
		return err
	}
	return nil
}

func (m *model) closeRecording(complete bool, prefix string) error {
	if m.recorder == nil || !m.recording.Active {
		return nil
	}
	var err error
	if complete {
		err = m.recorder.CloseComplete()
	} else {
		err = m.recorder.CloseIncomplete()
	}
	m.recording = m.recorder.Status()
	if err != nil {
		m.recordError = err
		m.addEvent("Recording failed: " + err.Error())
		return err
	}
	m.addEvent(prefix + m.recording.Filename)
	return nil
}

func (m *model) accept(s flight.Snapshot) {
	previous, hadPrevious := m.snapshot, m.received
	m.snapshot, m.received, m.now = s, true, s.CheckedAt
	if s.Inspection != nil {
		// Metadata/request progress must not refresh or rewind feed/fix timestamps.
		m.now = s.Inspection.UpdatedAt
	}
	if hadPrevious && previous.Source != s.Source {
		m.resetTrends()
		m.addEvent("Live feed changed to " + s.Source)
	}
	m.recordTrends()
	m.stateEvent()
	if r := s.AirportReport; r != nil && r.Flight != nil && (r.Match == "matched" || r.Stale) {
		old := previous.AirportReport
		if old == nil || old.Flight == nil || old.Flight.StatusCode != r.Flight.StatusCode || old.Stale != r.Stale {
			label := "Airport report: " + r.Flight.StatusCode + " (Swedavia)"
			if r.Stale {
				label += " — stale"
			}
			m.addEvent(label)
		}
	}
	if s.Tracking != nil {
		if s.Tracking.LockedHex != "" && (previous.Tracking == nil || previous.Tracking.LockedHex != s.Tracking.LockedHex) {
			m.addEvent("Identity locked: " + s.Tracking.LockedHex + "; following hex address")
		}
		if s.Tracking.FlightState == "subsequent_departure" && (previous.Tracking == nil || previous.Tracking.FlightState != s.Tracking.FlightState) {
			m.lastPhase = ""
			m.addEvent("Subsequent departure detected; previous-flight estimates disabled")
		}
	}
	if len(s.Aircraft) == 1 && len(previous.Aircraft) == 1 && s.Aircraft[0].Hex == previous.Aircraft[0].Hex && s.Aircraft[0].Callsign != previous.Aircraft[0].Callsign {
		label := s.Aircraft[0].Callsign
		if label == "" {
			label = "not broadcast"
		}
		m.addEvent("Broadcast callsign: " + label + "; same aircraft")
	}
	if s.LandingEstimate != nil && s.LandingEstimate.Phase != "" && s.LandingEstimate.Phase != m.lastPhase {
		m.lastPhase = s.LandingEstimate.Phase
		m.addEvent("Flight phase: " + human(m.lastPhase))
	}
	if s.Error != "" && (!hadPrevious || previous.Error != s.Error) {
		m.addEvent("Feed error: " + s.Error)
	}
	var old *flight.ArrivalAssessment
	if hadPrevious {
		old = previous.Arrival
	}
	if a := s.Arrival; a != nil && (old == nil || a.Status != old.Status || a.Historical != old.Historical) {
		switch a.Status {
		case "possible_landing", "likely_landed":
			label := human(a.Status)
			if a.Historical {
				label += " (retained inference)"
			}
			m.addEvent(label)
		case "on_ground_near_destination":
			if a.Historical {
				m.addEvent("Previous surface observation retained; arrival remains unconfirmed")
			} else {
				m.addEvent("Surface report near destination; arrival unconfirmed")
			}
		case "airborne":
			if old != nil && (old.Status == "possible_landing" || old.Status == "likely_landed") {
				m.addEvent("Airborne again; previous arrival assessment superseded")
			}
		}
	}
}

func (m model) webEnabled() bool {
	return m.web != nil && !m.finished && !m.replay
}

func (m *model) addEvent(text string) {
	if m.eventOffset > 0 {
		m.eventOffset++
	}
	m.events = append([]event{{at: m.now, text: clean(text)}}, m.events...)
	if len(m.events) > 100 {
		m.events = m.events[:100]
	}
	m.eventOffset = min(m.eventOffset, len(m.events)-1)
}

func (m *model) stateEvent() {
	state := m.state()
	if state != m.lastState {
		m.lastState = state
		if m.received {
			m.addEvent("Feed: " + strings.ToLower(state))
		}
	}
}

func (m model) state() string {
	if m.finished {
		return "STOPPED"
	}
	if !m.received {
		return "CONNECTING"
	}
	if m.now.Sub(m.snapshot.CheckedAt) > 90*time.Second && (m.snapshot.Status == "visible" || m.snapshot.Status == "not_visible" || m.snapshot.Status == "multiple_matches") {
		return "STALE"
	}
	switch m.snapshot.Status {
	case "connecting":
		if info := m.snapshot.Inspection; info != nil && info.WaitUntil != nil && info.WaitUntil.After(m.now) {
			return "PROVIDER WAIT"
		}
		return "CONNECTING"
	case "scheduled":
		return "SCHEDULED"
	case "waiting_for_schedule":
		return "WAITING / SCHEDULE"
	case "cancelled":
		return "CANCELLED"
	case "reported_landed":
		return "LANDED / AIRPORT"
	case "deleted":
		return "REMOVED / AIRPORT"
	case "visible":
		a, _ := m.aircraft()
		if a == nil || a.PositionUpdated == nil || a.Latitude == nil || a.Longitude == nil {
			return "VISIBLE / NO FIX"
		}
		age := m.now.Sub(*a.PositionUpdated)
		if age < -5*time.Second {
			return "CLOCK SKEW"
		}
		if age > 90*time.Second || m.now.Sub(m.snapshot.CheckedAt) > 90*time.Second {
			return "STALE"
		}
		return "LIVE"
	case "not_visible":
		return "NOT VISIBLE"
	case "multiple_matches":
		return "AMBIGUOUS"
	case "retrying":
		return "RETRYING"
	case "error":
		return "ERROR"
	default:
		return "WAITING"
	}
}

func (m model) aircraft() (*flight.Aircraft, bool) {
	return m.snapshot.UniqueAircraft()
}

func human(value string) string {
	return strings.ReplaceAll(value, "_", " ")
}
