package dashboard

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aerolatch/internal/flight"
	"aerolatch/internal/mapview"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func nearbyMapMalmoSnapshot(now time.Time) flight.NearbySnapshot {
	fix := func(seconds int) *time.Time {
		t := now.Add(-time.Duration(seconds) * time.Second)
		return &t
	}
	return flight.NearbySnapshot{
		CheckedAt: now,
		Location: flight.Location{
			Name: "Malmö", Region: "Skåne County", Country: "Sweden",
			Latitude: 55.6050, Longitude: 13.0038, Source: "city",
		},
		RadiusNM: 50, Source: "ADSB.fi", Status: "visible", Excluded: 2,
		Aircraft: []flight.NearbyAircraft{
			{Aircraft: flight.Aircraft{Hex: "45ac1", Callsign: "SAS123", Registration: "SE-ABC", Type: "A320",
				Latitude: ptr(55.78), Longitude: ptr(13.30), AltitudeFeet: ptr(8400.0), GroundSpeed: ptr(125.0),
				Track: ptr(95.0), PositionUpdated: fix(2), LastContact: fix(2)},
				DistanceNM: 14.8, BearingDegrees: 45, Direction: "NE"},
			{Aircraft: flight.Aircraft{Hex: "4ca2", Callsign: "BAW456", Registration: "G-ABC", Type: "A20N",
				Latitude: ptr(55.45), Longitude: ptr(12.75), AltitudeFeet: ptr(12100.0), GroundSpeed: ptr(210.0),
				Track: ptr(250.0), PositionUpdated: fix(4), LastContact: fix(4)},
				DistanceNM: 13.4, BearingDegrees: 220, Direction: "SW"},
			{Aircraft: flight.Aircraft{Hex: "4ca3", Callsign: "RYR789", Registration: "EI-ABC", Type: "B738",
				Latitude: ptr(55.83), Longitude: ptr(12.80), AltitudeFeet: ptr(5200.0), GroundSpeed: ptr(180.0),
				Track: ptr(180.0), PositionUpdated: fix(1), LastContact: fix(1)},
				DistanceNM: 15.4, BearingDegrees: 305, Direction: "NW"},
			{Aircraft: flight.Aircraft{Hex: "4ca4", Callsign: "OXY12", Registration: "SE-XYZ", Type: "PC12",
				Latitude: ptr(55.42), Longitude: ptr(13.60), OnGround: ptr(true), AltitudeFeet: ptr(0.0),
				GroundSpeed: ptr(18.0), PositionUpdated: fix(3), LastContact: fix(3)},
				DistanceNM: 12.0, BearingDegrees: 160, Direction: "S"},
		},
	}
}

func nearbyMapDenseSnapshot(now time.Time) flight.NearbySnapshot {
	fix := now.Add(-2 * time.Second)
	snapshot := nearbyMapMalmoSnapshot(now)
	snapshot.Aircraft = nil
	for i := 0; i < 24; i++ {
		// Cluster north of the reference so dense aircraft labels collide while
		// keeping the ⊕ search-centre marker visible.
		lat := 55.605 + 0.16 + float64(i/4)*0.08
		lon := 13.004 + (float64(i%4)-1.5)*0.08
		callsign := fmt.Sprintf("DENSE%02d", i)
		snapshot.Aircraft = append(snapshot.Aircraft, flight.NearbyAircraft{
			Aircraft: flight.Aircraft{
				Hex: fmt.Sprintf("d%04d", i), Callsign: callsign, Type: "A320",
				Latitude: ptr(lat), Longitude: ptr(lon), AltitudeFeet: ptr(6000.0), GroundSpeed: ptr(180.0),
				Track: ptr(float64((i * 37) % 360)), OnGround: ptr(i%7 == 0),
				PositionUpdated: &fix, LastContact: &fix,
			},
			DistanceNM: float64(i%9) + 1, BearingDegrees: float64((i * 23) % 360),
		})
	}
	snapshot.Aircraft[5].Callsign = "SEL005"
	return snapshot
}

func nearbyMapScenarioSnapshot(scenario string, now time.Time) flight.NearbySnapshot {
	switch scenario {
	case "malmo25":
		s := nearbyMapMalmoSnapshot(now)
		s.RadiusNM = 25
		return s
	case "malmo100":
		s := nearbyMapMalmoSnapshot(now)
		s.RadiusNM = 100
		return s
	case "europe150":
		return flight.NearbySnapshot{
			CheckedAt: now,
			Location:  flight.Location{Name: "Europe", Country: "Germany", Latitude: 52.5, Longitude: 10.0, Source: "city"},
			RadiusNM:  150, Source: "ADSB.fi", Status: "visible",
			Aircraft: []flight.NearbyAircraft{
				{Aircraft: flight.Aircraft{Hex: "3c1", Callsign: "DLH123", Registration: "D-AIZA", Type: "A320",
					Latitude: ptr(53.1), Longitude: ptr(10.9), AltitudeFeet: ptr(32000.0), GroundSpeed: ptr(420.0),
					Track: ptr(70.0), PositionUpdated: ptr(now.Add(-2 * time.Second))}, DistanceNM: 36.4, BearingDegrees: 22},
				{Aircraft: flight.Aircraft{Hex: "3c2", Callsign: "KLM45", Registration: "PH-ABC", Type: "B738",
					Latitude: ptr(51.9), Longitude: ptr(9.2), AltitudeFeet: ptr(29000.0), GroundSpeed: ptr(390.0),
					Track: ptr(210.0), PositionUpdated: ptr(now.Add(-3 * time.Second))}, DistanceNM: 42.7, BearingDegrees: 200},
				{Aircraft: flight.Aircraft{Hex: "3c3", Callsign: "BAW9", Registration: "G-ABC", Type: "A20N",
					Latitude: ptr(52.9), Longitude: ptr(8.9), AltitudeFeet: ptr(18000.0), GroundSpeed: ptr(300.0),
					Track: ptr(300.0), PositionUpdated: ptr(now.Add(-4 * time.Second))}, DistanceNM: 38.2, BearingDegrees: 280},
			},
		}
	case "fiji":
		return flight.NearbySnapshot{
			CheckedAt: now,
			Location:  flight.Location{Name: "Fiji", Country: "Fiji", Latitude: -17.8, Longitude: 179.5, Source: "city"},
			RadiusNM:  120, Source: "ADSB.fi", Status: "visible",
			Aircraft: []flight.NearbyAircraft{
				{Aircraft: flight.Aircraft{Hex: "f1", Callsign: "FJI1", Registration: "DQ-ABC", Type: "AT76",
					Latitude: ptr(-17.3), Longitude: ptr(179.9), AltitudeFeet: ptr(12000.0), GroundSpeed: ptr(180.0),
					Track: ptr(120.0), PositionUpdated: ptr(now.Add(-2 * time.Second))}, DistanceNM: 34.0, BearingDegrees: 30},
				{Aircraft: flight.Aircraft{Hex: "f2", Callsign: "FJI2", Registration: "DQ-DEF", Type: "A320",
					Latitude: ptr(-18.3), Longitude: ptr(179.1), AltitudeFeet: ptr(24000.0), GroundSpeed: ptr(420.0),
					Track: ptr(300.0), PositionUpdated: ptr(now.Add(-3 * time.Second))}, DistanceNM: 42.0, BearingDegrees: 210},
			},
		}
	case "svalbard":
		return flight.NearbySnapshot{
			CheckedAt: now,
			Location:  flight.Location{Name: "Svalbard", Country: "Norway", Latitude: 78.22, Longitude: 15.63, Source: "city"},
			RadiusNM:  100, Source: "ADSB.fi", Status: "visible",
			Aircraft: []flight.NearbyAircraft{
				{Aircraft: flight.Aircraft{Hex: "sv1", Callsign: "SAS1", Registration: "LN-ABC", Type: "A320",
					Latitude: ptr(78.8), Longitude: ptr(17.0), AltitudeFeet: ptr(30000.0), GroundSpeed: ptr(430.0),
					Track: ptr(45.0), PositionUpdated: ptr(now.Add(-2 * time.Second))}, DistanceNM: 36.0, BearingDegrees: 32},
				{Aircraft: flight.Aircraft{Hex: "sv2", Callsign: "NOR2", Registration: "LN-DEF", Type: "B738",
					Latitude: ptr(77.6), Longitude: ptr(14.0), AltitudeFeet: ptr(21000.0), GroundSpeed: ptr(380.0),
					Track: ptr(200.0), PositionUpdated: ptr(now.Add(-3 * time.Second))}, DistanceNM: 39.0, BearingDegrees: 190},
			},
		}
	case "dense":
		return nearbyMapDenseSnapshot(now)
	default:
		return nearbyMapMalmoSnapshot(now)
	}
}

func nearbyMapModel(snapshot flight.NearbySnapshot, width, height int) nearbyModel {
	m := nearbyViewModel(snapshot, width, height)
	next, _ := m.Update(tea.KeyPressMsg{Code: 'm', Text: "m"})
	return next.(nearbyModel)
}

func pressNearby(m nearbyModel, msg tea.Msg) nearbyModel {
	next, _ := m.Update(msg)
	return next.(nearbyModel)
}

func TestNearbyMapListDefaultToggleAndCommands(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	snapshot := nearbyMapMalmoSnapshot(now)
	m := nearbyViewModel(snapshot, 120, 32)
	if m.mapMode {
		t.Fatal("map mode must not be default")
	}
	listView := ansi.Strip(m.View().Content)
	if strings.Contains(listView, "Map · 50 nm search radius") || !strings.Contains(listView, "AIRCRAFT / NEAREST FIRST") {
		t.Fatalf("list default view incorrect:\n%s", listView)
	}
	if !strings.Contains(listView, "[m] Map") {
		t.Fatalf("list footer missing [m] Map:\n%s", listView)
	}

	next, cmd := m.Update(tea.KeyPressMsg{Code: 'm', Text: "m"})
	m = next.(nearbyModel)
	if !m.mapMode || cmd != nil {
		t.Fatalf("m toggle mapMode=%v cmd=%v, want true/nil", m.mapMode, cmd)
	}
	mapView := ansi.Strip(m.View().Content)
	for _, want := range []string{"Map · 50 nm search radius", "Sweden", "Denmark", "⊕", "[SAS123]", "[m] List"} {
		if !strings.Contains(mapView, want) {
			t.Fatalf("map view missing %q:\n%s", want, mapView)
		}
	}
	if m.selected != "45ac1" {
		t.Fatalf("selection changed by map toggle: %q", m.selected)
	}
	camera := m.mapCamera
	m = pressNearby(m, tea.KeyPressMsg{Code: 'l', Text: "l"})
	if m.mapCamera == camera {
		t.Fatal("map pan did not change camera")
	}
	panned := m.mapCamera
	m = pressNearby(m, tea.KeyPressMsg{Code: 'm', Text: "m"})
	if m.mapMode || m.selected != "45ac1" || m.mapCamera != panned {
		t.Fatalf("list toggle lost state: mode=%v selected=%q camera=%+v", m.mapMode, m.selected, m.mapCamera)
	}
	m = pressNearby(m, tea.KeyPressMsg{Code: 'm', Text: "m"})
	if !m.mapMode || m.mapCamera != panned {
		t.Fatalf("map camera was not preserved across toggle: %+v", m.mapCamera)
	}
}

func TestNearbyMapCameraControlsClampAndSelection(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	snapshot := nearbyMapMalmoSnapshot(now)
	base := nearbyMapModel(snapshot, 120, 32)
	if !base.mapCameraReady || base.mapCameraUser {
		t.Fatalf("initial map camera state ready=%v user=%v", base.mapCameraReady, base.mapCameraUser)
	}
	pane := base.mapPaneSize()
	fit := base.effectiveMapCamera(pane)
	if base.mapCamera != fit {
		t.Fatalf("initial map camera = %+v, want fit %+v", base.mapCamera, fit)
	}

	panCases := []struct {
		name      string
		msg       tea.KeyPressMsg
		wantEast  int
		wantNorth int
	}{
		{"h west", tea.KeyPressMsg{Code: 'h', Text: "h"}, -1, 0},
		{"left west", tea.KeyPressMsg{Code: tea.KeyLeft}, -1, 0},
		{"l east", tea.KeyPressMsg{Code: 'l', Text: "l"}, 1, 0},
		{"right east", tea.KeyPressMsg{Code: tea.KeyRight}, 1, 0},
		{"k north", tea.KeyPressMsg{Code: 'k', Text: "k"}, 0, 1},
		{"up north", tea.KeyPressMsg{Code: tea.KeyUp}, 0, 1},
		{"j south", tea.KeyPressMsg{Code: 'j', Text: "j"}, 0, -1},
		{"down south", tea.KeyPressMsg{Code: tea.KeyDown}, 0, -1},
	}
	for _, tc := range panCases {
		t.Run(tc.name, func(t *testing.T) {
			m := base
			next, cmd := m.Update(tc.msg)
			m = next.(nearbyModel)
			if cmd != nil {
				t.Fatal("pan key returned a command")
			}
			if !m.mapCameraUser {
				t.Fatal("pan did not mark user camera")
			}
			if (tc.wantEast < 0 && m.mapCamera.CenterEastNM >= 0) ||
				(tc.wantEast > 0 && m.mapCamera.CenterEastNM <= 0) ||
				(tc.wantNorth < 0 && m.mapCamera.CenterNorthNM >= 0) ||
				(tc.wantNorth > 0 && m.mapCamera.CenterNorthNM <= 0) {
				t.Fatalf("camera after %s = %+v", tc.name, m.mapCamera)
			}
			if m.selected != base.selected {
				t.Fatal("pan changed selection")
			}
		})
	}

	zoomCases := []struct {
		name   string
		msg    tea.KeyPressMsg
		zoomIn bool
	}{
		{"plus in", tea.KeyPressMsg{Code: '+', Text: "+"}, true},
		{"equals in", tea.KeyPressMsg{Code: '=', Text: "="}, true},
		{"minus out", tea.KeyPressMsg{Code: '-', Text: "-"}, false},
		{"underscore out", tea.KeyPressMsg{Code: '_', Text: "_"}, false},
	}
	for _, tc := range zoomCases {
		t.Run(tc.name, func(t *testing.T) {
			m := pressNearby(base, tc.msg)
			if tc.zoomIn && m.mapCamera.Scale >= base.mapCamera.Scale {
				t.Fatalf("zoom in scale = %v, want < %v", m.mapCamera.Scale, base.mapCamera.Scale)
			}
			if !tc.zoomIn && m.mapCamera.Scale <= base.mapCamera.Scale {
				t.Fatalf("zoom out scale = %v, want > %v", m.mapCamera.Scale, base.mapCamera.Scale)
			}
		})
	}

	m := base
	for i := 0; i < 40; i++ {
		m = pressNearby(m, tea.KeyPressMsg{Code: '+', Text: "+"})
	}
	if m.mapCamera.Scale < fit.Scale/16-1e-12 {
		t.Fatalf("zoom in exceeded clamp: %v", m.mapCamera.Scale)
	}
	for i := 0; i < 40; i++ {
		m = pressNearby(m, tea.KeyPressMsg{Code: '-', Text: "-"})
	}
	if m.mapCamera.Scale > fit.Scale*2+1e-12 {
		t.Fatalf("zoom out exceeded clamp: %v", m.mapCamera.Scale)
	}
	m = pressNearby(m, tea.KeyPressMsg{Code: '0', Text: "0"})
	if m.mapCamera != fit || m.mapCameraUser {
		t.Fatalf("reset camera = %+v user=%v, want fit %+v", m.mapCamera, m.mapCameraUser, fit)
	}
	if m.mapCameraReady != true {
		t.Fatal("reset cleared camera ready state")
	}

	// Pan clamping keeps the camera centre within the coverage radius.
	m = base
	for i := 0; i < 40; i++ {
		m = pressNearby(m, tea.KeyPressMsg{Code: 'l', Text: "l"})
	}
	if radius := math.Hypot(m.mapCamera.CenterEastNM, m.mapCamera.CenterNorthNM); radius > 50+1e-9 {
		t.Fatalf("pan clamp radius = %v", radius)
	}

	// Tab and Shift+Tab cycle rows order and selection hex.
	rows := m.rows()
	m = base
	m = pressNearby(m, tea.KeyPressMsg{Code: tea.KeyTab})
	if m.selected != rows[1].Hex {
		t.Fatalf("Tab selected %q, want %q", m.selected, rows[1].Hex)
	}
	m = pressNearby(m, tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	if m.selected != rows[0].Hex {
		t.Fatalf("Shift+Tab selected %q, want %q", m.selected, rows[0].Hex)
	}
	for i := 0; i < len(rows); i++ {
		m = pressNearby(m, tea.KeyPressMsg{Code: tea.KeyTab})
	}
	if m.selected != rows[0].Hex {
		t.Fatalf("Tab wrap selected %q, want %q", m.selected, rows[0].Hex)
	}
	m = pressNearby(m, tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	if m.selected != rows[len(rows)-1].Hex {
		t.Fatalf("Shift+Tab wrap selected %q, want %q", m.selected, rows[len(rows)-1].Hex)
	}
	m = base
	m.selected, m.selectionLost = "", true
	m = pressNearby(m, tea.KeyPressMsg{Code: tea.KeyTab})
	if m.selected != rows[0].Hex || m.selectionLost {
		t.Fatalf("Tab from lost selection = %q lost=%v", m.selected, m.selectionLost)
	}
}

func TestNearbyMapEnterHandoffAndHelpPrecedence(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	snapshot := nearbyMapMalmoSnapshot(now)
	m := nearbyMapModel(snapshot, 120, 32)
	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(nearbyModel)
	if m.picked != "45ac1" {
		t.Fatalf("map Enter picked %q, want 45ac1", m.picked)
	}
	if !m.detailReady() {
		t.Fatal("detailReady false for fresh selected map row")
	}

	m = nearbyMapModel(snapshot, 120, 32)
	m.detailDisabled = true
	if m.detailReady() {
		t.Fatal("replay map detailReady should be false")
	}
	m = pressNearby(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.picked != "" {
		t.Fatalf("replay map Enter picked %q", m.picked)
	}

	m = nearbyMapModel(snapshot, 120, 32)
	m = pressNearby(m, tea.KeyPressMsg{Code: '?', Text: "?"})
	if !m.help || !strings.Contains(ansi.Strip(m.View().Content), "NEARBY HELP") {
		t.Fatal("map help did not open")
	}
	helpMode := m.mapMode
	camera := m.mapCamera
	m = pressNearby(m, tea.KeyPressMsg{Code: 'm', Text: "m"})
	if m.mapMode != helpMode || m.mapCamera != camera {
		t.Fatal("m toggled map mode while help open")
	}
	m = pressNearby(m, tea.KeyPressMsg{Code: tea.KeyLeft})
	if m.mapCamera != camera {
		t.Fatal("map pan key affected camera while help open")
	}
	m = pressNearby(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.picked != "" {
		t.Fatal("Enter activated detail while help open")
	}
	m = pressNearby(m, tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.help || !m.mapMode {
		t.Fatal("Esc did not close help while preserving map mode")
	}

	// Theme picker precedence: T opens picker from Map and m does not toggle map.
	m = pressNearby(m, tea.KeyPressMsg{Code: 'T', Text: "T"})
	if !m.themeState.picker.open || !m.mapMode {
		t.Fatal("T did not open theme picker from Map")
	}
	m = pressNearby(m, tea.KeyPressMsg{Code: 'm', Text: "m"})
	if !m.mapMode {
		t.Fatal("m toggled map while theme picker open")
	}
	m = pressNearby(m, tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.themeState.picker.open || !m.mapMode {
		t.Fatalf("Esc picker open=%v mapMode=%v", m.themeState.picker.open, m.mapMode)
	}
	next, cmd := m.Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
	if next.(nearbyModel).mapMode == false || cmd == nil {
		t.Fatal("q did not request quit from Map")
	}
}

func TestNearbyMapRowsSharedStateAndRetainedSemantics(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	snapshot := nearbyMapMalmoSnapshot(now)
	m := nearbyMapModel(snapshot, 120, 32)
	rows := m.rows()
	aircraft := m.mapAircraft(rows)
	if len(aircraft) != len(rows) {
		t.Fatalf("map aircraft count = %d, want %d", len(aircraft), len(rows))
	}
	for i, item := range aircraft {
		if item.Hex != rows[i].Hex || item.Label != nearbyCallsign(rows[i].Aircraft) {
			t.Fatalf("aircraft %d identity = %+v", i, item)
		}
		if !item.Current {
			t.Fatalf("fresh row %d not current", i)
		}
		if item.Selected != (i == 0) {
			t.Fatalf("row %d Selected=%v", i, item.Selected)
		}
	}
	if !aircraft[3].OnGround || aircraft[0].OnGround {
		t.Fatal("on-ground flag mapping wrong")
	}
	if aircraft[0].Track == nil || *aircraft[0].Track != 95 {
		t.Fatalf("reported track mapping = %v", aircraft[0].Track)
	}

	// Calculated track must not be used as reported track.
	calculated := rows[1]
	calculated.Track = nil
	calculated.Calculated = &flight.CalculatedKinematics{GroundTrack: &flight.CalculatedMeasurement{Value: 123}}
	calculatedMap := m.mapAircraft([]flight.NearbyAircraft{calculated})
	if calculatedMap[0].Track != nil {
		t.Fatal("map used calculated heading instead of reported Track")
	}

	// Error/retained rows are non-current, non-selected and rendered with ○.
	retained := nearbyMapMalmoSnapshot(now)
	retained.Status, retained.Error = "retrying", "rate limited"
	retained.LastObserved = retained.Aircraft
	retained.Aircraft = nil
	retained.LastObserved[0].OnGround = ptr(true)
	m = nearbyMapModel(retained, 120, 32)
	m = pressNearby(m, nearbyMsg(retained))
	retainedRows := m.rows()
	if len(retainedRows) != len(retained.LastObserved) {
		t.Fatalf("retained rows = %d", len(retainedRows))
	}
	for _, item := range m.mapAircraft(retainedRows) {
		if item.Current || item.Selected {
			t.Fatalf("retained map aircraft current/selected: %+v", item)
		}
	}
	view := ansi.Strip(m.View().Content)
	if strings.Contains(view, "◉") || !strings.Contains(view, "○") {
		t.Fatalf("retained map markers not ○:\n%s", view)
	}
	if !strings.Contains(view, "NOT CURRENT") || !strings.Contains(view, "Retained observations are not selectable") {
		t.Fatalf("retained wording missing:\n%s", view)
	}
	m = pressNearby(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.picked != "" {
		t.Fatal("retained map row was selectable by Enter")
	}

	// Stopped state marks fresh rows non-current/non-selectable too.
	stopped := nearbyMapModel(snapshot, 120, 32)
	stopped.finished = true
	for _, item := range stopped.mapAircraft(stopped.rows()) {
		if item.Current || item.Selected {
			t.Fatalf("stopped map aircraft current/selected: %+v", item)
		}
	}
	if stopped.detailReady() {
		t.Fatal("STOPPED map detailReady true")
	}

	// Loading/empty wording remains consistent with the List.
	loading := newNearbyModel(flight.NearbySnapshot{Location: snapshot.Location, RadiusNM: 50, Source: "ADSB.fi"}, 10*time.Second)
	loading = pressNearby(loading, tea.WindowSizeMsg{Width: 120, Height: 32})
	loading = pressNearby(loading, tea.KeyPressMsg{Code: 'm', Text: "m"})
	if !strings.Contains(ansi.Strip(loading.View().Content), "Waiting for aircraft") {
		t.Fatalf("loading map wording missing:\n%s", ansi.Strip(loading.View().Content))
	}
	empty := nearbyMapModel(snapshot, 120, 32)
	empty.snapshot.Aircraft = nil
	empty.received = true
	if !strings.Contains(ansi.Strip(empty.View().Content), "No fresh positions in radius") {
		t.Fatalf("empty map wording missing:\n%s", ansi.Strip(empty.View().Content))
	}
}

func TestNearbyMapSelectionGuidanceUsesMapKeys(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	snapshot := nearbyMapMalmoSnapshot(now)
	t.Run("wide Map absent selection", func(t *testing.T) {
		m := nearbyMapModel(snapshot, 120, 32)
		m.selected, m.selectionLost = "", false
		view := ansi.Strip(m.View().Content)
		assertNearbyFits(t, view, 120, 32)
		if !strings.Contains(view, "Select an aircraft with Tab / Shift+Tab") {
			t.Fatalf("wide Map absent selection missing Tab guidance:\n%s", view)
		}
		if strings.Contains(view, "Select an aircraft with ↑↓ / j k") || strings.Contains(view, "↑↓ / j k") {
			t.Fatalf("wide Map absent selection reused List arrows:\n%s", view)
		}
	})
	t.Run("wide Map lost selection", func(t *testing.T) {
		m := nearbyMapModel(snapshot, 120, 32)
		m.selected, m.selectionLost = "", true
		view := ansi.Strip(m.View().Content)
		assertNearbyFits(t, view, 120, 32)
		for _, want := range []string{"Selected aircraft left the fresh list", "Use Tab / Shift+Tab to select again"} {
			if !strings.Contains(view, want) {
				t.Fatalf("wide Map lost selection missing %q:\n%s", want, view)
			}
		}
		if strings.Contains(view, "Use arrows to select again") {
			t.Fatalf("wide Map lost selection reused List arrows:\n%s", view)
		}
		m = pressNearby(m, tea.KeyPressMsg{Code: 'm', Text: "m"})
		listView := ansi.Strip(m.View().Content)
		if !strings.Contains(listView, "Use arrows to select again") ||
			strings.Contains(listView, "Use Tab / Shift+Tab to select again") {
			t.Fatalf("List lost selection wording changed:\n%s", listView)
		}
	})
	t.Run("compact Map guidance", func(t *testing.T) {
		m := nearbyMapModel(snapshot, 60, 18)
		m.selected, m.selectionLost = "", true
		view := ansi.Strip(m.View().Content)
		assertNearbyFits(t, view, 60, 18)
		if !strings.Contains(view, "Selection lost · use Tab / Shift+Tab to select again") {
			t.Fatalf("compact Map lost selection missing Tab guidance:\n%s", view)
		}
		m.selected, m.selectionLost = "", false
		view = ansi.Strip(m.View().Content)
		if !strings.Contains(view, "Select an aircraft with Tab / Shift+Tab") {
			t.Fatalf("compact Map absent selection missing Tab guidance:\n%s", view)
		}
	})
}

func TestNearbyMapLayoutsDetailSplitCompactAndPlaceholder(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	snapshot := nearbyMapMalmoSnapshot(now)
	for _, size := range []struct{ width, height int }{{120, 32}, {80, 24}, {60, 18}, {38, 14}} {
		t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
			m := nearbyMapModel(snapshot, size.width, size.height)
			view := ansi.Strip(m.View().Content)
			assertNearbyFits(t, view, size.width, size.height)
			for _, want := range []string{"Map · 50 nm search radius", "Sweden", "Denmark", "⊕", "[SAS123]", "[m] List"} {
				if !strings.Contains(view, want) {
					t.Fatalf("map layout missing %q:\n%s", want, view)
				}
			}
			if size.width >= 60 && !strings.Contains(view, "outside search radius not sampled") {
				t.Fatalf("coverage wording missing at %dx%d:\n%s", size.width, size.height, view)
			}
			if size.width >= 60 && !strings.Contains(view, "Scale ") {
				t.Fatalf("scale indicator missing at %dx%d:\n%s", size.width, size.height, view)
			}
			if size.width < 50 && strings.Contains(view, "Scale ") {
				t.Fatalf("compact map rendered scale indicator at %dx%d:\n%s", size.width, size.height, view)
			}
			if m.layoutKind() == nearbyWide {
				for _, want := range []string{"SELECTED AIRCRAFT", "ALTITUDE", "GROUND SPEED", "BEARING", "FIX AGE", "A320 · SE-ABC · hex 45ac1"} {
					if !strings.Contains(view, want) {
						t.Fatalf("wide map detail split missing %q:\n%s", want, view)
					}
				}
			} else {
				if strings.Contains(view, "ALTITUDE") || strings.Contains(view, "GROUND SPEED") {
					t.Fatalf("non-wide map unexpectedly rendered metric cards:\n%s", view)
				}
				if !strings.Contains(view, "▸ SAS123") {
					t.Fatalf("map selected strip missing:\n%s", view)
				}
			}
		})
	}

	// 38x14 with extra status lines leaves too little map pane: placeholder, anchored footer.
	problem := nearbyMapMalmoSnapshot(now)
	problem.Status, problem.Error = "retrying", "rate limited"
	problem.LastObserved, problem.Aircraft = problem.Aircraft, nil
	problem.Interference = &flight.InterferenceAssessment{State: flight.InterferenceInsufficient, Reason: "Awaiting data."}
	m := nearbyMapModel(problem, 38, 14)
	m = pressNearby(m, nearbyMsg(problem))
	view := ansi.Strip(m.View().Content)
	assertNearbyFits(t, view, 38, 14)
	if !strings.Contains(view, "Map pane too small") {
		t.Fatalf("expected map placeholder at 38x14 with extra header lines:\n%s", view)
	}
	if !strings.Contains(view, "[m] List") || !strings.Contains(view, "[q] Quit") {
		t.Fatalf("placeholder view lost anchored map footer:\n%s", view)
	}

	// Footer priority at each width preserves list toggle and key controls where space permits.
	m120 := nearbyMapModel(snapshot, 120, 32)
	footer120 := strings.Split(ansi.Strip(m120.View().Content), "\n")
	last120 := footer120[len(footer120)-1]
	for _, want := range []string{"[m] List", "[←↑↓→] Pan", "[+/-] Zoom", "[0] Reset", "[Tab] Aircraft", "[Enter] Track", "[T] Theme", "[?] Help", "[q] Quit"} {
		if !strings.Contains(last120, want) {
			t.Fatalf("wide map footer missing %q: %q", want, last120)
		}
	}
	m38 := nearbyMapModel(snapshot, 38, 14)
	footer38 := strings.Split(ansi.Strip(m38.View().Content), "\n")
	last38 := strings.TrimSpace(footer38[len(footer38)-1])
	if last38 != "[m] List   [?] Help   [q] Quit" {
		t.Fatalf("minimum map footer = %q", last38)
	}
}

func TestNearbyMapWordingHelpReferenceAndThemes(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	snapshot := nearbyMapMalmoSnapshot(now)
	m := nearbyMapModel(snapshot, 120, 32)
	view := ansi.Strip(m.View().Content)
	for _, want := range []string{
		"City reference point — not your exact position",
		"Map · 50 nm search radius",
		"outside search radius not sampled",
	} {
		if !strings.Contains(view, want) {
			t.Fatalf("map wording missing %q:\n%s", want, view)
		}
	}

	help := pressNearby(m, tea.KeyPressMsg{Code: '?', Text: "?"})
	helpView := ansi.Strip(help.View().Content)
	for _, want := range []string{
		"[m] List", "[←↑↓→ / h j k l] Pan", "[+ / =] Zoom In", "[- / _] Zoom Out",
		"[0] Reset", "[Tab] Aircraft", "[Shift+Tab] Previous", "[Enter] Track",
		"⊕ is the search-centre crosshair — not your position.",
		"Scale reflects current zoom; search radius stays fixed.",
		"outside search radius not sampled",
		"Observations may be incomplete",
		"Natural Earth",
		"Braille", "U+2800", "Nerd Fonts are not required",
		"selected then current", "retained/error rows are not selectable",
	} {
		if !strings.Contains(helpView, want) {
			t.Fatalf("map help missing %q:\n%s", want, helpView)
		}
	}
	assertNearbyFits(t, helpView, 120, 32)
	// List help advertises Map and keeps existing controls.
	listHelp := pressNearby(nearbyViewModel(snapshot, 120, 32), tea.KeyPressMsg{Code: '?', Text: "?"})
	listHelpView := ansi.Strip(listHelp.View().Content)
	for _, want := range []string{"[m] Map", "[↑↓ / j k] Select", "[PgUp/PgDn] Page", "[Enter] Track"} {
		if !strings.Contains(listHelpView, want) {
			t.Fatalf("list help missing %q:\n%s", want, listHelpView)
		}
	}

	// Compact map help still explains the reference crosshair and fixed search radius.
	help60 := pressNearby(nearbyMapModel(snapshot, 60, 18), tea.KeyPressMsg{Code: '?', Text: "?"})
	help60View := ansi.Strip(help60.View().Content)
	for _, want := range []string{
		"⊕ is the search-centre crosshair — not your position.",
		"Scale reflects current zoom; search radius stays fixed.",
		"[m] List", "Natural Earth",
	} {
		if !strings.Contains(help60View, want) {
			t.Fatalf("60x18 map help missing %q:\n%s", want, help60View)
		}
	}
	assertNearbyFits(t, help60View, 60, 18)

	// Header keeps supplied-coordinate wording while the map has no on-map reference name.
	coords := nearbyMapMalmoSnapshot(now)
	coords.Location = flight.Location{Name: "Supplied coordinates", Latitude: 55.6, Longitude: 13.0, Source: "coordinates"}
	coordMap := nearbyMapModel(coords, 120, 32)
	coordView := ansi.Strip(coordMap.View().Content)
	if !strings.Contains(coordView, "Supplied coordinate reference point") {
		t.Fatalf("coordinate header wording incorrect:\n%s", coordView)
	}
	if strings.Contains(coordView, "Reference point") || strings.Contains(coordView, "Malmö · reference") {
		t.Fatalf("coordinate map rendered on-map reference text:\n%s", coordView)
	}
	malmoView := view
	for _, forbidden := range []string{"Malmö · reference", "Reference point", "· reference"} {
		if strings.Contains(malmoView, forbidden) {
			t.Fatalf("city map rendered on-map reference text %q:\n%s", forbidden, malmoView)
		}
	}
	if !strings.Contains(malmoView, "Malmö, Skåne County, Sweden") || !strings.Contains(malmoView, "55.60500, 13.00380") {
		t.Fatalf("header location/coordinates missing:\n%s", malmoView)
	}

	// Built-in/auto/custom palettes render same content, with canvas only for explicit themes.
	catalog := LoadThemeCatalog(filepath.Join("..", "..", "docs", "themes", "examples")).Catalog
	customEntry, ok := catalog.Lookup("harbor-night")
	if !ok {
		t.Fatal("custom harbor-night theme missing")
	}
	stylesCases := []struct {
		name         string
		styles       palette
		expectCanvas bool
	}{
		{"auto-dark", func() palette { t.Setenv("COLORFGBG", "15;0"); return newPalette() }(), false},
		{"auto-light", func() palette { t.Setenv("COLORFGBG", "0;15"); return newPalette() }(), false},
		{"nord", paletteForEntry(mustThemeEntry(t, "nord")), true},
		{"gruvbox-light", paletteForEntry(mustThemeEntry(t, "gruvbox-light")), true},
		{"custom-harbor-night", paletteForEntry(customEntry), true},
	}
	for _, tc := range stylesCases {
		t.Run(tc.name, func(t *testing.T) {
			styles := tc.styles
			model := newNearbyWithPalette(snapshot, 10*time.Second, styles)
			model = pressNearby(model, nearbyMsg(snapshot))
			model = pressNearby(model, tea.WindowSizeMsg{Width: 120, Height: 32})
			model = pressNearby(model, tea.KeyPressMsg{Code: 'm', Text: "m"})
			raw := model.View().Content
			plain := ansi.Strip(raw)
			assertNearbyFits(t, plain, 120, 32)
			for _, want := range []string{"Map · 50 nm search radius", "Sweden", "Denmark", "⊕", "[SAS123]", "Scale "} {
				if !strings.Contains(plain, want) {
					t.Fatalf("theme %s map missing %q", tc.name, want)
				}
			}
			rawLines := strings.Split(raw, "\n")
			plainLines := strings.Split(plain, "\n")
			scaleIndex := -1
			for i, line := range plainLines {
				if strings.Contains(line, "Scale ") {
					scaleIndex = i
					break
				}
			}
			if scaleIndex < 0 {
				t.Fatalf("theme %s map missing scale line:\n%s", tc.name, plain)
			}
			if tc.expectCanvas {
				if !strings.Contains(raw, sgrColor("48", styles.tokens.canvas)) {
					t.Fatalf("theme %s map missing explicit canvas background", tc.name)
				}
				rawLine := rawLines[scaleIndex]
				if !strings.Contains(rawLine, sgrColor("38", styles.tokens.subtle)) && !strings.Contains(rawLine, sgrColor("38", styles.tokens.muted)) {
					t.Fatalf("theme %s scale line missing semantic foreground style: %q", tc.name, rawLine)
				}
			} else if !placeAllBackgroundsEmpty(t, strings.Split(raw, "\n")[0]) {
				t.Fatalf("theme %s auto header unexpectedly painted canvas background", tc.name)
			}
		})
	}

	t.Run("NO_COLOR strips color while preserving map content", func(t *testing.T) {
		t.Setenv("TERM", "xterm-256color")
		t.Setenv("COLORTERM", "truecolor")
		t.Setenv("TTY_FORCE", "1")
		t.Setenv("CLICOLOR_FORCE", "1")
		t.Setenv("CLICOLOR", "")
		for _, theme := range []Theme{{}, {id: "nord"}, {id: "gruvbox-light"}} {
			p := newPaletteFor(theme)
			model := newNearbyWithPalette(snapshot, 10*time.Second, p)
			model = pressNearby(model, nearbyMsg(snapshot))
			model = pressNearby(model, tea.WindowSizeMsg{Width: 120, Height: 32})
			model = pressNearby(model, tea.KeyPressMsg{Code: 'm', Text: "m"})
			raw := model.View().Content
			t.Setenv("NO_COLOR", "")
			control := airportRenderThroughColorProfile(t, raw)
			colors := airportSGRColors(control)
			if !colors.foreground || !colors.background {
				t.Fatalf("theme %s map control lacks foreground/background", theme.Name())
			}
			t.Setenv("NO_COLOR", "1")
			noColor := airportRenderThroughColorProfile(t, raw)
			airportAssertNoColorSGR(t, fmt.Sprintf("map %s", theme.Name()), noColor)
			plain := ansi.Strip(noColor)
			for _, want := range []string{"Map · 50 nm search radius", "Sweden", "Denmark", "⊕", "[SAS123]", "Scale "} {
				if !strings.Contains(plain, want) {
					t.Fatalf("NO_COLOR map missing %q:\n%s", want, plain)
				}
			}
		}
	})
}

func mustThemeEntry(t *testing.T, name string) ThemeEntry {
	t.Helper()
	entry, ok := BuiltInThemeCatalog().Lookup(name)
	if !ok {
		t.Fatalf("theme %q missing", name)
	}
	return entry
}

func TestNearbyMapRegionsAntimeridianHighLatitudeAndAntipode(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	cases := []struct {
		scenario string
		want     []string
	}{
		{"europe150", []string{"Map · 150 nm search radius", "Germany", "Netherlands", "DLH123", "Europe, Germany", "52.50000, 10.00000"}},
		{"fiji", []string{"Map · 120 nm search radius", "Fiji", "FJI1", "Fiji, Fiji", "-17.80000, 179.50000"}},
		{"svalbard", []string{"Map · 100 nm search radius", "Norway", "SAS1", "Svalbard, Norway", "78.22000, 15.63000"}},
	}
	for _, tc := range cases {
		t.Run(tc.scenario, func(t *testing.T) {
			snapshot := nearbyMapScenarioSnapshot(tc.scenario, now)
			m := nearbyMapModel(snapshot, 120, 32)
			view := ansi.Strip(m.View().Content)
			assertNearbyFits(t, view, 120, 32)
			for _, want := range tc.want {
				if !strings.Contains(view, want) {
					t.Fatalf("%s map missing %q:\n%s", tc.scenario, want, view)
				}
			}
			if strings.Contains(view, "· reference") || strings.Contains(view, "Reference point") {
				t.Fatalf("%s map rendered on-map reference text:\n%s", tc.scenario, view)
			}
			if tc.scenario == "fiji" && strings.Contains(view, "Mali") {
				t.Fatalf("fiji map rendered antipodal Mali label:\n%s", view)
			}
		})
	}
	t.Run("antipode aircraft is skipped without stray artifacts", func(t *testing.T) {
		snapshot := flight.NearbySnapshot{
			CheckedAt: now,
			Location:  flight.Location{Name: "Equator", Latitude: 0, Longitude: 0, Source: "city"},
			RadiusNM:  120, Source: "ADSB.fi", Status: "visible",
			Aircraft: []flight.NearbyAircraft{
				{Aircraft: flight.Aircraft{Hex: "bad1", Callsign: "ANTI", Latitude: ptr(0.0), Longitude: ptr(180.0), PositionUpdated: ptr(now.Add(-time.Second))}},
				{Aircraft: flight.Aircraft{Hex: "ok1", Callsign: "VALID1", Latitude: ptr(0.5), Longitude: ptr(0.5), Track: ptr(90.0), PositionUpdated: ptr(now.Add(-time.Second))}},
			},
		}
		m := nearbyMapModel(snapshot, 120, 32)
		m.selected = "ok1"
		view := ansi.Strip(m.View().Content)
		assertNearbyFits(t, view, 120, 32)
		if !strings.Contains(view, "VALID1") || strings.Contains(view, "ANTI") {
			t.Fatalf("antipode map aircraft handling incorrect:\n%s", view)
		}
	})
}

func TestNearbyMapReplayAndResizePreserveBehavior(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	snapshot := nearbyMapMalmoSnapshot(now)
	m := nearbyMapModel(snapshot, 120, 32)
	m.detailDisabled = true
	m = pressNearby(m, tea.KeyPressMsg{Code: '?'})
	help := ansi.Strip(m.View().Content)
	for _, want := range []string{"Enter unavailable in replay.", "[m] List", "⊕ is the search-centre crosshair"} {
		if !strings.Contains(help, want) {
			t.Fatalf("replay map help missing %q:\n%s", want, help)
		}
	}
	m = pressNearby(m, tea.KeyPressMsg{Code: tea.KeyEsc})
	m = pressNearby(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.picked != "" {
		t.Fatal("replay map Enter selected detail")
	}

	// Resize refits untouched camera and clamps user-adjusted camera.
	m = nearbyMapModel(snapshot, 120, 32)
	fit := m.mapCamera
	m = pressNearby(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	expected := m.mapPaneSize()
	if m.mapCamera != m.effectiveMapCamera(expected) || m.mapCamera == fit {
		t.Fatalf("resize did not refit map camera: %+v vs %+v", m.mapCamera, fit)
	}
	m = pressNearby(m, tea.KeyPressMsg{Code: 'l', Text: "l"})
	m = pressNearby(m, tea.KeyPressMsg{Code: '=', Text: "="})
	userEast := m.mapCamera.CenterEastNM
	m = pressNearby(m, tea.WindowSizeMsg{Width: 60, Height: 18})
	if m.mapCamera.CenterEastNM != userEast || !m.mapCameraUser {
		t.Fatalf("resize lost user camera: %+v", m.mapCamera)
	}
	// Reference location change resets camera to new fit.
	changed := nearbyMapMalmoSnapshot(now)
	changed.Location.Latitude, changed.Location.Longitude = 59.33, 18.07
	m = pressNearby(m, nearbyMsg(changed))
	pane := m.mapPaneSize()
	if m.mapCamera != m.effectiveMapCamera(pane) || m.mapCameraUser {
		t.Fatalf("reference change did not reset map camera: %+v", m.mapCamera)
	}
}

func TestNearbyMapScaleNiceSelectionAndBar(t *testing.T) {
	numberCases := map[float64]string{
		1: "1", 2: "2", 5: "5", 10: "10", 20: "20", 50: "50", 500: "500",
		0.5: "0.5", 0.2: "0.2", 0.05: "0.05", 0.005: "0.005",
	}
	for nm, want := range numberCases {
		if got := formatNearbyMapScaleNM(nm); got != want {
			t.Fatalf("formatNearbyMapScaleNM(%v) = %q, want %q", nm, got, want)
		}
	}
	barCases := map[int]string{
		4: "├──┤",
		6: "├────┤",
		8: "├──────┤",
	}
	for cells, want := range barCases {
		if got := formatNearbyMapScaleBar(cells); got != want {
			t.Fatalf("formatNearbyMapScaleBar(%d) = %q, want %q", cells, got, want)
		}
	}

	choiceCases := []struct {
		scale     float64
		width     int
		wantNM    float64
		wantCells int
	}{
		{1.0, 55, 10, 5},
		{1.3333333333333333, 55, 20, 8},
		{0.5, 55, 5, 5},
		{2.5, 55, 20, 4},
	}
	for _, tc := range choiceCases {
		choice, ok := chooseNearbyMapScale(tc.scale, tc.width)
		if !ok || choice.NM != tc.wantNM || choice.Cells != tc.wantCells {
			t.Fatalf("chooseNearbyMapScale(%v, %d) = %+v ok=%v, want NM %v cells %d", tc.scale, tc.width, choice, ok, tc.wantNM, tc.wantCells)
		}
	}

	model := nearbyMapModel(nearbyMapMalmoSnapshot(time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)), 120, 32)
	viewports := []mapview.Viewport{{Width: 50, Height: 8}, {Width: 55, Height: 12}, {Width: 78, Height: 14}, {Width: 116, Height: 20}}
	scales := []float64{0.05, 0.2, 0.75, 1.0, 1.3333, 2.5, 8.0}
	for _, viewport := range viewports {
		maxCells := nearbyMapScaleMaxCellsForWidth(viewport.Width)
		if maxCells < nearbyMapScaleMinBarCells {
			t.Fatalf("viewport width %d has maxCells %d", viewport.Width, maxCells)
		}
		for _, scale := range scales {
			choice, ok := chooseNearbyMapScale(scale, viewport.Width)
			if !ok {
				t.Fatalf("no scale choice for scale=%v width=%d", scale, viewport.Width)
			}
			mantissa := choice.NM / math.Pow(10, math.Floor(math.Log10(choice.NM)))
			if math.Abs(mantissa-1) > 1e-9 && math.Abs(mantissa-2) > 1e-9 && math.Abs(mantissa-5) > 1e-9 {
				t.Fatalf("scale %v selected non-nice NM %v", scale, choice.NM)
			}
			wantCells := int(math.Round(choice.NM / (2 * scale)))
			if choice.Cells != wantCells || choice.Cells < nearbyMapScaleMinBarCells || choice.Cells > maxCells {
				t.Fatalf("scale %v width %d choose %+v max=%d", scale, viewport.Width, choice, maxCells)
			}
			line, ok := model.mapScaleLine(mapview.Camera{Scale: scale}, viewport.Width)
			if !ok {
				t.Fatalf("missing scale line for scale=%v width=%d", scale, viewport.Width)
			}
			plain := strings.TrimSpace(ansi.Strip(line))
			if !strings.HasPrefix(plain, "Scale ") || !strings.Contains(plain, " nm ") || !strings.Contains(plain, "├") || !strings.Contains(plain, "┤") {
				t.Fatalf("scale line format = %q", plain)
			}
			if ansiWidth(plain) > viewport.Width {
				t.Fatalf("scale line %q width %d > viewport %d", plain, ansiWidth(plain), viewport.Width)
			}
			if gotDashes := strings.Count(plain, "─"); gotDashes != choice.Cells-2 {
				t.Fatalf("scale bar dashes = %d, want %d for %q", gotDashes, choice.Cells-2, plain)
			}
		}
	}
}

func TestNearbyMapScaleVisibilityAndUpdates(t *testing.T) {
	for _, tc := range []struct {
		width, bodyHeight int
		want              bool
	}{
		{49, 20, false},
		{50, 9, false},
		{50, 10, true},
		{55, 12, true},
		{58, 12, true},
		{78, 16, true},
	} {
		if got := nearbyMapScaleVisible(tc.width, tc.bodyHeight); got != tc.want {
			t.Fatalf("nearbyMapScaleVisible(%d, %d) = %v, want %v", tc.width, tc.bodyHeight, got, tc.want)
		}
	}

	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	snapshot := nearbyMapMalmoSnapshot(now)
	findScaleLine := func(view string) string {
		t.Helper()
		for _, line := range strings.Split(view, "\n") {
			trimmed := strings.TrimSpace(ansi.Strip(line))
			if strings.HasPrefix(trimmed, "Scale ") {
				return trimmed
			}
		}
		return ""
	}

	base := nearbyMapModel(snapshot, 120, 32)
	baseView := ansi.Strip(base.View().Content)
	baseLine := findScaleLine(baseView)
	if baseLine == "" {
		t.Fatalf("120x32 missing scale line:\n%s", baseView)
	}
	if strings.Contains(baseView, "Malmö · reference") || strings.Contains(baseView, "Reference point") {
		t.Fatalf("120x32 rendered on-map reference text:\n%s", baseView)
	}
	// Scale updates on zoom and returns to the base label after reset.
	zoomed := pressNearby(base, tea.KeyPressMsg{Code: '+', Text: "+"})
	zoomedLine := findScaleLine(ansi.Strip(zoomed.View().Content))
	if zoomedLine == "" || zoomedLine == baseLine {
		t.Fatalf("zoom did not visibly update scale: base=%q zoomed=%q", baseLine, zoomedLine)
	}
	reset := pressNearby(zoomed, tea.KeyPressMsg{Code: '0', Text: "0"})
	if got := findScaleLine(ansi.Strip(reset.View().Content)); got != baseLine {
		t.Fatalf("reset scale = %q, want base %q", got, baseLine)
	}
	// Resize refits/recomputes the scale line and still fits the map column.
	resized := pressNearby(base, tea.WindowSizeMsg{Width: 60, Height: 18})
	resizedView := ansi.Strip(resized.View().Content)
	resizedLine := findScaleLine(resizedView)
	if resizedLine == "" {
		t.Fatalf("60x18 missing scale line:\n%s", resizedView)
	}
	resizedPane := resized.mapPaneSize()
	expectedLine, ok := resized.mapScaleLine(resized.effectiveMapCamera(resizedPane), resizedPane.Width)
	if !ok || !strings.Contains(resizedView, strings.TrimRight(ansi.Strip(expectedLine), " ")) {
		t.Fatalf("60x18 scale line %q not recomputed from resized camera %+v pane %+v", resizedLine, resized.effectiveMapCamera(resizedPane), resizedPane)
	}
	if resizedLine == baseLine {
		t.Fatalf("resize did not update scale line %q", resizedLine)
	}

	// Compact 38x14 hides the scale and keeps the map/labels/selected strip.
	compact := nearbyMapModel(snapshot, 38, 14)
	compactView := ansi.Strip(compact.View().Content)
	if strings.Contains(compactView, "Scale ") || !strings.Contains(compactView, "Sweden") || !strings.Contains(compactView, "Denmark") || !strings.Contains(compactView, "▸ SAS123") {
		t.Fatalf("38x14 compact map/scale wrong:\n%s", compactView)
	}

	// Extreme zoom stays within the pane and preserves the selected strip/header.
	for _, size := range []struct{ width, height int }{{120, 32}, {80, 24}, {60, 18}} {
		m := nearbyMapModel(snapshot, size.width, size.height)
		for i := 0; i < 20; i++ {
			m = pressNearby(m, tea.KeyPressMsg{Code: '-', Text: "-"})
		}
		for i := 0; i < 40; i++ {
			m = pressNearby(m, tea.KeyPressMsg{Code: '+', Text: "+"})
		}
		view := ansi.Strip(m.View().Content)
		assertNearbyFits(t, view, size.width, size.height)
		line := findScaleLine(view)
		if line == "" {
			t.Fatalf("%dx%d lost scale at extreme zoom:\n%s", size.width, size.height, view)
		}
		pane := m.mapPaneSize()
		expected, ok := m.mapScaleLine(m.effectiveMapCamera(pane), pane.Width)
		if !ok || ansiWidth(strings.TrimSpace(ansi.Strip(expected))) > pane.Width {
			t.Fatalf("%dx%d extreme zoom scale overflow pane %+v", size.width, size.height, pane)
		}
		if !strings.Contains(view, "Map · 50 nm search radius") || !strings.Contains(view, "outside search radius not sampled") {
			t.Fatalf("%dx%d extreme zoom lost coverage/header:\n%s", size.width, size.height, view)
		}
		if m.layoutKind() != nearbyWide && !strings.Contains(view, "▸ SAS123") {
			t.Fatalf("%dx%d extreme zoom lost selected strip:\n%s", size.width, size.height, view)
		}
	}
}

func TestNearbyMapListBehaviorUnchanged(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	snapshot := nearbyMapMalmoSnapshot(now)
	m := nearbyViewModel(snapshot, 120, 32)
	rows := m.rows()
	m = pressNearby(m, tea.KeyPressMsg{Code: tea.KeyDown})
	if m.selected != rows[1].Hex {
		t.Fatalf("List down selected %q", m.selected)
	}
	m = pressNearby(m, tea.KeyPressMsg{Code: 'j', Text: "j"})
	if m.selected != rows[2].Hex {
		t.Fatalf("List j selected %q", m.selected)
	}
	m = pressNearby(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.picked != rows[2].Hex {
		t.Fatalf("List Enter picked %q", m.picked)
	}
	if strings.Contains(ansi.Strip(m.View().Content), "Map · 50 nm search radius") {
		t.Fatal("List view unexpectedly rendered Map")
	}
	// Map keys do nothing in List mode.
	before := m.selected
	m = pressNearby(m, tea.KeyPressMsg{Code: 'l', Text: "l"})
	m = pressNearby(m, tea.KeyPressMsg{Code: '=', Text: "="})
	if m.selected != before || m.mapMode || m.mapCameraReady {
		t.Fatal("Map controls affected List mode or initialized map camera")
	}
}

func TestNearbyMapRichTerminalHelper(t *testing.T) {
	if os.Getenv("AEROLATCH_TUI_TEST") != "nearby-map-rich" {
		t.Skip("PTY screenshot helper")
	}
	theme, err := ResolveTheme(os.Getenv("AEROLATCH_THEME"))
	if err != nil {
		t.Fatal(err)
	}
	scenario := os.Getenv("AEROLATCH_MAP_SCENARIO")
	if scenario == "" {
		scenario = "malmo50"
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	initial := nearbyMapScenarioSnapshot(scenario, time.Now().UTC())
	scan := func(ctx context.Context, emit func(flight.NearbySnapshot) error) error {
		if err := emit(nearbyMapScenarioSnapshot(scenario, time.Now().UTC())); err != nil {
			return err
		}
		<-ctx.Done()
		return ctx.Err()
	}
	track := func(ctx context.Context, selection flight.Selection, emit func(flight.Snapshot) error) error {
		s := fixture(time.Now().UTC())
		s.Query = selection.Aircraft.Hex
		if err := emit(s); err != nil {
			return err
		}
		<-ctx.Done()
		return ctx.Err()
	}
	if err := BrowseWithOptions(ctx, os.Stdin, os.Stdout, initial, 10*time.Second, scan, track,
		BrowseOptions{Theme: theme}); err != nil {
		t.Fatal(err)
	}
	fmt.Fprintln(os.Stdout, "NEARBY_MAP_RICH_OK")
}
