package dashboard

import (
	"fmt"
	"strings"
	"time"

	"aerolatch/internal/flight"
	"aerolatch/internal/nearby"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type nearbyMsg flight.NearbySnapshot

type nearbyModel struct {
	snapshot                 flight.NearbySnapshot
	interval                 time.Duration
	now                      time.Time
	width, height            int
	selected, picked         string
	received, finished, help bool
	selectionLost            bool
	detailDisabled           bool
	styles                   palette
	themeState               themeState
}

func newNearbyModel(s flight.NearbySnapshot, interval time.Duration) nearbyModel {
	return newNearbyWithPalette(s, interval, newPalette())
}

func newNearbyWithPalette(s flight.NearbySnapshot, interval time.Duration, styles palette) nearbyModel {
	return nearbyModel{snapshot: s, interval: interval, now: time.Now().UTC(), width: 80, height: 24,
		styles: styles, themeState: newThemeState(styles.theme, nil, nil)}
}

func newNearbyWithThemeState(s flight.NearbySnapshot, interval time.Duration, state themeState, styles palette) nearbyModel {
	state.picker = themePickerState{}
	m := newNearbyWithPalette(s, interval, styles)
	m.themeState = state
	return m
}

func newNearbyWithTheme(s flight.NearbySnapshot, interval time.Duration, theme Theme, catalog *ThemeCatalog, persister ThemePersister) nearbyModel {
	state := newThemeState(theme, catalog, persister)
	return newNearbyWithThemeState(s, interval, state, newPaletteForCatalog(state.applied, state.catalog))
}

func (m nearbyModel) Init() tea.Cmd { return tick() }

func (m nearbyModel) rows() []flight.NearbyAircraft {
	if !m.received {
		return nil
	}
	if m.snapshot.Error != "" {
		return m.snapshot.LastObserved
	}
	rows := make([]flight.NearbyAircraft, 0, len(m.snapshot.Aircraft))
	for _, row := range m.snapshot.Aircraft {
		if nearby.Fresh(row.Aircraft, m.now) {
			rows = append(rows, row)
		}
	}
	return rows
}

func (m nearbyModel) index(rows []flight.NearbyAircraft) int {
	for i, row := range rows {
		if row.Hex == m.selected {
			return i
		}
	}
	return -1
}

func (m nearbyModel) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := message.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tickMsg:
		m.now = time.Time(msg).UTC()
		return m, tick()
	case nearbyMsg:
		m.snapshot, m.now = flight.NearbySnapshot(msg), msg.CheckedAt
		m.received = true
		rows := m.rows()
		if m.selected != "" && m.index(rows) < 0 {
			m.selected, m.selectionLost = "", true
		}
		if m.selected == "" && !m.selectionLost && len(rows) > 0 {
			m.selected = rows[0].Hex
		}
	case doneMsg:
		m.finished = true
		if msg.err != nil && m.snapshot.Error == "" {
			m.snapshot.Error = msg.err.Error()
		}
	case tea.KeyPressMsg:
		if m.themeState.picker.open {
			key := msg.String()
			if key != "q" && key != "ctrl+c" {
				m.themeState.handlePickerKey(key)
				m.styles = m.themeState.palette()
				return m, nil
			}
		}
		switch msg.String() {
		case "q", "ctrl+c":
			return m, tea.Quit
		case "T":
			m.help = false
			m.themeState.openPicker()
			m.styles = m.themeState.palette()
		case "?":
			m.help = !m.help
		case "esc":
			m.help = false
		case "up", "k", "down", "j", "pgup", "pgdown", "home", "end":
			rows := m.rows()
			if m.help || len(rows) == 0 {
				break
			}
			i := m.index(rows)
			switch msg.String() {
			case "up", "k":
				i = max(0, i-1)
			case "down", "j":
				i = min(len(rows)-1, i+1)
			case "pgup":
				i = max(0, i-m.pageSize())
			case "pgdown":
				i = min(len(rows)-1, max(0, i)+m.pageSize())
			case "home":
				i = 0
			case "end":
				i = len(rows) - 1
			}
			m.selected, m.selectionLost = rows[i].Hex, false
		case "enter":
			if !m.detailDisabled && !m.help && !m.finished && m.received && m.snapshot.Status == "visible" && m.snapshot.Error == "" && m.index(m.rows()) >= 0 {
				m.picked = m.selected
				return m, tea.Quit
			}
		}
	}
	return m, nil
}

func nearbyCallsign(a flight.Aircraft) string {
	for _, value := range []string{a.Callsign, a.Registration, a.Hex} {
		if strings.TrimSpace(value) != "" {
			return clean(value)
		}
	}
	return "unknown"
}

func (m nearbyModel) interferenceStatus(width int) (string, []string) {
	a := m.snapshot.Interference
	state, reason := a.State, a.Reason
	contributing, comparable := a.Degraded, a.Comparable
	if state == flight.InterferencePossible {
		contributing = a.Cluster
	}
	current := !m.finished && (a.ValidUntil == nil || !m.now.After(*a.ValidUntil))
	if !current {
		state, reason = flight.InterferenceInsufficient, "Nearby assessment is no longer current."
		contributing, comparable = 0, 0
	}
	label := state.Label()
	if state != flight.InterferencePossible {
		label = "GNSS: " + label
	}
	summary := fmt.Sprintf("%s (experimental) · %d/%d", label, contributing, comparable)
	if ansi.StringWidth(summary) > width {
		summary = fmt.Sprintf("%s (exp) · %d/%d", label, contributing, comparable)
	}
	if ansi.StringWidth(summary) > width {
		switch state {
		case flight.InterferencePossible:
			summary = fmt.Sprintf("GNSS? (exp) · %d/%d", contributing, comparable)
		case flight.InterferenceDegradation:
			summary = fmt.Sprintf("GNSS drops (exp) · %d/%d", contributing, comparable)
		case flight.InterferenceNone:
			summary = "GNSS (exp): no sustained drops"
		default:
			summary = "GNSS (exp): insufficient data"
		}
	}
	if !m.help {
		return summary, nil
	}
	details := []string{"Feed pattern; cause unknown."}
	if !current || a.WindowTo.IsZero() {
		return summary, append(details, reason)
	}
	details = append(details, fmt.Sprintf("Aircraft: %d seen · %d eligible", a.Observed, a.Eligible),
		fmt.Sprintf("Window: %s–%sZ", a.WindowFrom.Format("15:04:05"), a.WindowTo.Format("15:04:05")))
	shown := 0
	for _, e := range a.Evidence {
		if state == flight.InterferencePossible && !e.InCluster {
			continue
		}
		if shown == 3 {
			details = append(details, "See --json for all evidence.")
			break
		}
		var row strings.Builder
		row.WriteString(clean(e.Hex))
		for _, change := range e.Changes {
			fmt.Fprintf(&row, " · %s %d→%d", clean(change.Field), change.Baseline, change.Current)
		}
		details = append(details, row.String())
		shown++
	}
	return summary, append(details, reason)
}
