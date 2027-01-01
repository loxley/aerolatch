package dashboard

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"aerolatch/internal/flight"
	"aerolatch/internal/geo"
	"aerolatch/internal/mapview"
	"aerolatch/internal/recording"
	"aerolatch/internal/trackmap"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func trackMapAirport(code, name string, lat, lon float64) flight.Airport {
	return flight.Airport{IATA: code, Name: name, Latitude: ptr(lat), Longitude: ptr(lon)}
}

func trackMapRegionalSnapshot(at time.Time) flight.Snapshot {
	fix := at.Add(-2 * time.Second)
	return flight.Snapshot{
		CheckedAt: at, Query: "SAS123", Callsign: "SAS123", Source: "ADSB.fi", Status: "visible",
		RouteSource: "adsbdb",
		Route: &flight.Route{
			Airline:     "Scandinavian Airlines",
			Origin:      trackMapAirport("CPH", "Copenhagen Kastrup Airport", 55.618, 12.656),
			Destination: trackMapAirport("ARN", "Stockholm-Arlanda Airport", 59.652, 17.919),
		},
		Destination: &flight.Destination{
			Airport: trackMapAirport("ARN", "Stockholm-Arlanda Airport", 59.652, 17.919),
			Source:  "adsbdb", DataSource: "adsbdb",
		},
		Aircraft: []flight.Aircraft{{
			Hex: "abc001", Callsign: "SAS123", Registration: "SE-ABC", Type: "A320",
			Latitude: ptr(57.45), Longitude: ptr(14.55),
			AltitudeFeet: ptr(8000.0), GroundSpeed: ptr(200.0), Track: ptr(35.0),
			PositionUpdated: &fix, LastContact: &fix,
		}},
	}
}

func trackMapLongHaulSnapshot(at time.Time) flight.Snapshot {
	fix := at.Add(-2 * time.Second)
	return flight.Snapshot{
		CheckedAt: at, Query: "DAL101", Callsign: "DAL101", Source: "ADSB.fi", Status: "visible",
		RouteSource: "adsbdb",
		Route: &flight.Route{
			Airline:     "Delta Air Lines",
			Origin:      trackMapAirport("JFK", "John F. Kennedy International Airport", 40.6413, -73.7781),
			Destination: trackMapAirport("LHR", "London Heathrow Airport", 51.47, -0.4614),
		},
		Destination: &flight.Destination{Airport: trackMapAirport("LHR", "London Heathrow Airport", 51.47, -0.4614), Source: "adsbdb"},
		Aircraft: []flight.Aircraft{{
			Hex: "abc002", Callsign: "DAL101", Registration: "N101DL", Type: "B772",
			Latitude: ptr(46.4), Longitude: ptr(-36.8),
			AltitudeFeet: ptr(36000.0), GroundSpeed: ptr(480.0), Track: ptr(70.0),
			PositionUpdated: &fix, LastContact: &fix,
		}},
	}
}

func cloneTrackMapSnapshot(s flight.Snapshot) flight.Snapshot {
	out := s
	if s.Route != nil {
		route := *s.Route
		out.Route = &route
	}
	if s.Destination != nil {
		destination := *s.Destination
		out.Destination = &destination
	}
	if s.AirportReport != nil {
		report := *s.AirportReport
		if s.AirportReport.Flight != nil {
			flightCopy := *s.AirportReport.Flight
			report.Flight = &flightCopy
		}
		out.AirportReport = &report
	}
	out.Aircraft = append([]flight.Aircraft(nil), s.Aircraft...)
	out.LastObserved = append([]flight.Aircraft(nil), s.LastObserved...)
	return out
}

func trackMapKey(key string) tea.KeyPressMsg {
	switch key {
	case "?":
		return tea.KeyPressMsg{Code: '?', Text: "?"}
	case "m":
		return tea.KeyPressMsg{Code: 'm', Text: "m"}
	case "a":
		return tea.KeyPressMsg{Code: 'a', Text: "a"}
	case "T":
		return tea.KeyPressMsg{Code: 'T', Text: "T"}
	case "0":
		return tea.KeyPressMsg{Code: '0', Text: "0"}
	case "+":
		return tea.KeyPressMsg{Code: '+', Text: "+"}
	case "-":
		return tea.KeyPressMsg{Code: '-', Text: "-"}
	case "left":
		return tea.KeyPressMsg{Code: tea.KeyLeft}
	case "right":
		return tea.KeyPressMsg{Code: tea.KeyRight}
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEsc}
	default:
		return tea.KeyPressMsg{Code: []rune(key)[0], Text: key}
	}
}

func trackMapModel(t *testing.T, snapshot flight.Snapshot, width, height int) model {
	t.Helper()
	m := newModel(snapshot, 30*time.Second)
	m = apply(m, tea.WindowSizeMsg{Width: width, Height: height})
	m = apply(m, snapshotMsg(snapshot))
	m = apply(m, trackMapKey("m"))
	return m
}

func normalizedPlain(view string) string {
	return strings.Join(strings.Fields(ansi.Strip(view)), " ")
}

func trackMapSceneForTest(t *testing.T, m model) (trackMapLayout, trackmap.Scene, int) {
	t.Helper()
	layout, bodyHeight := m.trackMapLayoutInfo()
	scene := m.trackMapSceneFor(layout, bodyHeight)
	return layout, scene, bodyHeight
}

func trackMapSidebarText(m model) string {
	layout, bodyHeight := m.trackMapLayoutInfo()
	scene := m.trackMapSceneFor(m.trackMapLayoutFor(layout.bodyWidth, bodyHeight), bodyHeight)
	lines := m.trackMapSidebarLines(layout.sidebarWidth, layout.bodyHeight, scene)
	return normalizedPlain(strings.Join(lines, "\n"))
}

func assertTrackMapNoForbiddenMarkers(t *testing.T, view string) {
	t.Helper()
	plain := ansi.Strip(view)
	if strings.ContainsRune(plain, '⊕') {
		t.Fatalf("Track Map rendered reference crosshair:\n%s", plain)
	}
	for _, banned := range []string{"Map · 50 nm search radius", "outside search radius not sampled"} {
		if strings.Contains(plain, banned) {
			t.Fatalf("Track Map rendered Nearby radius wording %q:\n%s", banned, plain)
		}
	}
}

func TestTrackMapDefaultToggleModalAndAirportNames(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	snapshot := trackMapRegionalSnapshot(at)

	m := newModel(snapshot, 30*time.Second)
	m = apply(m, tea.WindowSizeMsg{Width: 120, Height: 32})
	m = apply(m, snapshotMsg(snapshot))
	if m.mapMode {
		t.Fatal("Track Map must not be default")
	}
	trackPlain := ansi.Strip(m.View().Content)
	for _, want := range []string{"ALTITUDE", "ROUGH TOUCHDOWN", "RECENT EVENTS", "[m] Map"} {
		if !strings.Contains(trackPlain, want) {
			t.Fatalf("default Track view missing %q:\n%s", want, trackPlain)
		}
	}
	trackHelp := ansi.Strip(m.help(116))
	for _, want := range []string{"[m] Switch to Map view", "TRACK MAP", "Track Map reference route is dashed", "not a flown or historical path", "Braille U+2800–U+28FF", "Nerd Fonts are not required", "NO_COLOR", "dashed Braille pattern", "AEQD"} {
		if !strings.Contains(trackHelp, want) {
			t.Fatalf("Track help missing %q:\n%s", want, trackHelp)
		}
	}

	next, cmd := m.Update(trackMapKey("m"))
	m = next.(model)
	if !m.mapMode || cmd != nil {
		t.Fatalf("m toggle mapMode=%v cmd=%v", m.mapMode, cmd)
	}
	mapPlain := ansi.Strip(m.View().Content)
	for _, want := range []string{"MAP STATUS", "ALTITUDE", "GROUND SPEED", "REPORTED TRACK", "Dashed = reference", "[m] Track", "[←↑↓→] Pan", "[+/-] Zoom", "[0] Reset"} {
		if !strings.Contains(mapPlain, want) {
			t.Fatalf("Track Map view missing %q:\n%s", want, mapPlain)
		}
	}
	if strings.Contains(mapPlain, "RECENT EVENTS") || strings.Contains(mapPlain, "ROUGH TOUCHDOWN") {
		t.Fatalf("Map mode retained full Track body:\n%s", mapPlain)
	}
	assertViewFits(t, mapPlain, 120, 32)
	assertTrackMapNoForbiddenMarkers(t, mapPlain)

	// Airport names work in both modes.
	m = apply(m, trackMapKey("a"))
	if !m.showAirportNames || !m.mapMode {
		t.Fatalf("a in Map mode names=%v map=%v", m.showAirportNames, m.mapMode)
	}
	if plain := ansi.Strip(m.View().Content); !strings.Contains(plain, "Copenhagen Kastrup Airport") && !strings.Contains(plain, "CPH · Copenhagen Kastrup Airport") {
		t.Fatalf("Map mode airport names missing:\n%s", plain)
	}
	assertViewFits(t, ansi.Strip(m.View().Content), 120, 32)
	m = apply(m, trackMapKey("a"))
	if m.showAirportNames {
		t.Fatal("second a did not disable airport names in Map")
	}
	m = apply(m, trackMapKey("m"))
	if m.mapMode {
		t.Fatal("m did not return to Track")
	}
	if plain := ansi.Strip(m.View().Content); !strings.Contains(plain, "RECENT EVENTS") {
		t.Fatalf("Track body not restored:\n%s", plain)
	}
	m = apply(m, trackMapKey("a"))
	if !m.showAirportNames {
		t.Fatal("a did not toggle airport names in Track")
	}
	m = apply(m, trackMapKey("a"))
	if m.showAirportNames {
		t.Fatal("second a did not disable airport names in Track")
	}

	// Help precedence: m and map controls do not affect map while Help is open.
	m = trackMapModel(t, snapshot, 120, 32)
	m = apply(m, trackMapKey("?"))
	if !m.showHelp || !m.mapMode {
		t.Fatal("Help did not open in Map mode")
	}
	helpPlain := ansi.Strip(m.View().Content)
	for _, want := range []string{"TRACK MAP", "[m] Switch to Track view", "Pan map", "Zoom in", "Zoom out", "Reset map camera", "reference route is dashed", "not a flown or historical path", "No search-radius ring", "Braille U+2800–U+28FF", "Nerd Fonts are not required", "NO_COLOR", "dashed Braille pattern", "Reported track vector uses reported Track only", "Scale: AEQD scale is exact radially"} {
		if !strings.Contains(helpPlain, want) {
			t.Fatalf("Map help missing %q:\n%s", want, helpPlain)
		}
	}
	if strings.Contains(helpPlain, "⊕") {
		t.Fatalf("Map help rendered reference crosshair:\n%s", helpPlain)
	}
	camera := m.mapCamera
	m = apply(m, trackMapKey("m"))
	if !m.mapMode {
		t.Fatal("m toggled Map while Help open")
	}
	m = apply(m, trackMapKey("left"))
	m = apply(m, trackMapKey("+"))
	if m.mapCamera != camera {
		t.Fatalf("map controls affected camera while Help open: %+v vs %+v", m.mapCamera, camera)
	}
	// PgDown scrolls help body, Esc closes help while preserving Map mode.
	m = apply(m, tea.KeyPressMsg{Code: tea.KeyPgDown})
	m = apply(m, trackMapKey("esc"))
	if m.showHelp || !m.mapMode {
		t.Fatalf("Esc did not close Help in Map mode: help=%v map=%v", m.showHelp, m.mapMode)
	}

	// Return-to-nearby cleanup precedence in Map mode.
	m.canReturn = true
	m = apply(m, trackMapKey("?"))
	m = apply(m, trackMapKey("esc"))
	if m.showHelp || m.returnToNearby || !m.mapMode {
		t.Fatalf("Esc with help open did not close help first: help=%v return=%v map=%v", m.showHelp, m.returnToNearby, m.mapMode)
	}
	updated, cmd := m.Update(trackMapKey("esc"))
	m = updated.(model)
	if !m.returnToNearby || cmd == nil || !m.mapMode {
		t.Fatalf("Esc without help did not preserve map/return: return=%v cmd=%v map=%v", m.returnToNearby, cmd != nil, m.mapMode)
	}

	// Theme picker intercepts m and preserves Map mode across cancel.
	m = trackMapModel(t, snapshot, 120, 32)
	m = apply(m, trackMapKey("T"))
	if !m.themeState.picker.open || !m.mapMode {
		t.Fatal("T did not open theme picker from Map mode")
	}
	m = apply(m, trackMapKey("m"))
	if !m.mapMode || !m.themeState.picker.open {
		t.Fatal("m affected Map mode while theme picker open")
	}
	m = apply(m, trackMapKey("esc"))
	if !m.mapMode || m.themeState.picker.open {
		t.Fatal("Esc picker did not restore Map mode")
	}

	// Replay uses the same Map toggle.
	replay := newModel(snapshot, 30*time.Second)
	replay.replay = true
	replay = apply(replay, tea.WindowSizeMsg{Width: 120, Height: 32})
	replay = apply(replay, snapshotMsg(snapshot))
	replay = apply(replay, trackMapKey("m"))
	if !replay.mapMode {
		t.Fatal("m did not toggle Map in replay")
	}
	if plain := ansi.Strip(replay.View().Content); !strings.Contains(plain, "REPLAY") || strings.Contains(plain, "LIVE") {
		t.Fatalf("replay Map badge incorrect:\n%s", plain)
	}
}

func TestTrackMapControlsCameraClampingAndStableSignature(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	snapshot := trackMapRegionalSnapshot(at)
	m := trackMapModel(t, snapshot, 120, 32)
	if !m.mapCameraReady || m.mapCameraUser {
		t.Fatalf("initial camera ready=%v user=%v", m.mapCameraReady, m.mapCameraUser)
	}
	layout, _, bodyHeight := trackMapSceneForTest(t, m)
	fitScene := trackmap.BuildScene(snapshot, layout.paneViewport, mapview.Camera{}, m.trackMapBuildOptions(bodyHeight))
	if m.mapCamera != fitScene.Camera {
		t.Fatalf("initial map camera = %+v, want fit %+v", m.mapCamera, fitScene.Camera)
	}

	panCases := []struct {
		name      string
		key       string
		wantEast  int
		wantNorth int
	}{
		{"left west", "left", -1, 0},
		{"h west", "h", -1, 0},
		{"right east", "right", 1, 0},
		{"l east", "l", 1, 0},
		{"up north", "up", 0, 1},
		{"k north", "k", 0, 1},
		{"down south", "down", 0, -1},
		{"j south", "j", 0, -1},
	}
	for _, tc := range panCases {
		t.Run(tc.name, func(t *testing.T) {
			base := trackMapModel(t, snapshot, 120, 32)
			panned := apply(base, trackMapKey(tc.key))
			if !panned.mapCameraUser {
				t.Fatal("pan did not mark camera user-adjusted")
			}
			if (tc.wantEast < 0 && panned.mapCamera.CenterEastNM >= base.mapCamera.CenterEastNM) ||
				(tc.wantEast > 0 && panned.mapCamera.CenterEastNM <= base.mapCamera.CenterEastNM) ||
				(tc.wantNorth < 0 && panned.mapCamera.CenterNorthNM >= base.mapCamera.CenterNorthNM) ||
				(tc.wantNorth > 0 && panned.mapCamera.CenterNorthNM <= base.mapCamera.CenterNorthNM) {
				t.Fatalf("pan %s camera = %+v from %+v", tc.name, panned.mapCamera, base.mapCamera)
			}
		})
	}
	for _, tc := range []struct {
		name   string
		key    string
		zoomIn bool
	}{
		{"plus in", "+", true}, {"equals in", "=", true},
		{"minus out", "-", false}, {"underscore out", "_", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := trackMapModel(t, snapshot, 120, 32)
			changed := apply(base, trackMapKey(tc.key))
			if !changed.mapCameraUser {
				t.Fatal("zoom did not mark camera user-adjusted")
			}
			if tc.zoomIn && changed.mapCamera.Scale >= base.mapCamera.Scale {
				t.Fatalf("zoom in scale = %v, want < %v", changed.mapCamera.Scale, base.mapCamera.Scale)
			}
			if !tc.zoomIn && changed.mapCamera.Scale <= base.mapCamera.Scale {
				t.Fatalf("zoom out scale = %v, want > %v", changed.mapCamera.Scale, base.mapCamera.Scale)
			}
		})
	}

	// Zoom and pan clamps stay bounded around the route/projection fit.
	clamped := trackMapModel(t, snapshot, 120, 32)
	fit := clamped.mapCamera
	for i := 0; i < 40; i++ {
		clamped = apply(clamped, trackMapKey("+"))
	}
	if clamped.mapCamera.Scale < fit.Scale/trackMapMaxZoomIn-1e-12 {
		t.Fatalf("zoom in exceeded clamp: %v < %v", clamped.mapCamera.Scale, fit.Scale/trackMapMaxZoomIn)
	}
	for i := 0; i < 40; i++ {
		clamped = apply(clamped, trackMapKey("-"))
	}
	if clamped.mapCamera.Scale > fit.Scale*trackMapMaxZoomOut+1e-12 {
		t.Fatalf("zoom out exceeded clamp: %v > %v", clamped.mapCamera.Scale, fit.Scale*trackMapMaxZoomOut)
	}
	for i := 0; i < 40; i++ {
		clamped = apply(clamped, trackMapKey("l"))
	}
	if clamped.mapCamera.CenterEastNM > clamped.mapExtentNM+1e-9 {
		t.Fatalf("pan clamp exceeded extent: center=%v extent=%v", clamped.mapCamera.CenterEastNM, clamped.mapExtentNM)
	}
	reset := apply(clamped, trackMapKey("0"))
	if reset.mapCameraUser || !reset.mapCameraReady || reset.mapCamera != fit {
		t.Fatalf("reset camera = %+v ready=%v user=%v want %+v", reset.mapCamera, reset.mapCameraReady, reset.mapCameraUser, fit)
	}

	// Callsign, aircraft position, fix age and ticking do not reset a user camera.
	panned := apply(trackMapModel(t, snapshot, 120, 32), trackMapKey("l"))
	panned = apply(panned, trackMapKey("+"))
	userCamera := panned.mapCamera
	updated := cloneTrackMapSnapshot(snapshot)
	updated.Callsign = "SAS999"
	updated.Aircraft[0].Callsign = "SAS999"
	updated.Aircraft[0].Latitude = ptr(58.2)
	updated.Aircraft[0].Longitude = ptr(15.7)
	updated.CheckedAt = at.Add(10 * time.Second)
	updated.Aircraft[0].PositionUpdated = ptr(at.Add(9 * time.Second))
	updated.Aircraft[0].LastContact = ptr(at.Add(9 * time.Second))
	next := apply(panned, snapshotMsg(updated))
	if next.mapCamera != userCamera || !next.mapCameraUser {
		t.Fatalf("stable route snapshot reset/user camera changed: %+v -> %+v user=%v", userCamera, next.mapCamera, next.mapCameraUser)
	}
	next = apply(next, tickMsg(at.Add(20*time.Second)))
	if next.mapCamera != userCamera || !next.mapCameraUser {
		t.Fatalf("tick reset user camera: %+v -> %+v", userCamera, next.mapCamera)
	}

	// LIVE -> STALE with an unchanged reference route/projection keeps a
	// user-adjusted camera instead of refitting.
	stale := trackMapModel(t, snapshot, 120, 32)
	if stale.state() != "LIVE" {
		t.Fatalf("initial state = %q, want LIVE", stale.state())
	}
	stale = apply(stale, trackMapKey("l"))
	stale = apply(stale, trackMapKey("+"))
	staleCamera := stale.mapCamera
	stale = apply(stale, tickMsg(at.Add(100*time.Second)))
	if stale.state() != "STALE" {
		t.Fatalf("state after 100s tick = %q, want STALE", stale.state())
	}
	if stale.mapCamera != staleCamera || !stale.mapCameraUser {
		t.Fatalf("LIVE->STALE reset user camera: %+v -> %+v user=%v", staleCamera, stale.mapCamera, stale.mapCameraUser)
	}

	// Route override changes projection and refits, clearing user adjustment.
	override := updated
	override.Destination = &flight.Destination{Airport: trackMapAirport("ALC", "Alicante Airport", 38.2822, -0.5582), Source: "user_override"}
	changedRoute := apply(next, snapshotMsg(override))
	if changedRoute.mapCameraUser {
		t.Fatal("route override did not clear user camera adjustment")
	}
	overrideLayout, _, overrideHeight := trackMapSceneForTest(t, changedRoute)
	overrideScene := trackmap.BuildScene(override, overrideLayout.paneViewport, mapview.Camera{}, changedRoute.trackMapBuildOptions(overrideHeight))
	if changedRoute.mapCamera != overrideScene.Camera {
		t.Fatalf("route override camera = %+v, want fit %+v", changedRoute.mapCamera, overrideScene.Camera)
	}

	// Resize refits untouched camera and preserves/clamps user camera.
	resized := apply(trackMapModel(t, snapshot, 120, 32), tea.WindowSizeMsg{Width: 80, Height: 24})
	if resized.mapCameraUser || resized.mapCameraReady != true {
		t.Fatalf("untouched resize camera flags user=%v ready=%v", resized.mapCameraUser, resized.mapCameraReady)
	}
	resizedLayout, _, resizedHeight := trackMapSceneForTest(t, resized)
	resizedFit := trackmap.BuildScene(snapshot, resizedLayout.paneViewport, mapview.Camera{}, resized.trackMapBuildOptions(resizedHeight))
	if resized.mapCamera != resizedFit.Camera {
		t.Fatalf("untouched resize camera = %+v, want fit %+v", resized.mapCamera, resizedFit.Camera)
	}
	userResize := apply(panned, tea.WindowSizeMsg{Width: 80, Height: 24})
	if !userResize.mapCameraUser {
		t.Fatal("user resize lost camera user flag")
	}
	if userResize.mapCamera.Scale <= 0 || math.IsNaN(userResize.mapCamera.Scale) || math.IsInf(userResize.mapCamera.Scale, 0) {
		t.Fatalf("user resize produced invalid camera: %+v", userResize.mapCamera)
	}

	// STALE matched Swedavia route fallback changes route/projection and refits.
	matched := matchedResolutionSnapshot(at)
	matchedMap := trackMapModel(t, matched, 120, 32)
	if !matchedMap.mapCameraReady {
		t.Fatal("matched Swedavia map camera not ready")
	}
	matchedMap = apply(matchedMap, trackMapKey("l"))
	matchedMap = apply(matchedMap, tickMsg(at.Add(100*time.Second)))
	if matchedMap.mapCameraUser {
		t.Fatal("stale matched route fallback did not clear user camera")
	}
	if !strings.Contains(trackMapSidebarText(matchedMap), "matched Swedavia airport route ignored: stale data") {
		t.Fatalf("stale matched message missing from Map sidebar:\n%s", trackMapSidebarText(matchedMap))
	}

	// Unavailable -> available auto-fits when scene returns.
	unavailable := flight.Snapshot{CheckedAt: at, Status: "not_visible", Source: "ADSB.fi"}
	noScene := trackMapModel(t, unavailable, 120, 32)
	if noScene.mapCameraReady || noScene.mapCamera != (mapview.Camera{}) {
		t.Fatalf("unavailable scene kept camera metadata: %+v ready=%v", noScene.mapCamera, noScene.mapCameraReady)
	}
	recovered := apply(noScene, snapshotMsg(snapshot))
	if !recovered.mapCameraReady || recovered.mapCameraUser {
		t.Fatalf("available recovery camera flags ready=%v user=%v", recovered.mapCameraReady, recovered.mapCameraUser)
	}
	recoveredLayout, _, recoveredHeight := trackMapSceneForTest(t, recovered)
	recoveredFit := trackmap.BuildScene(snapshot, recoveredLayout.paneViewport, mapview.Camera{}, recovered.trackMapBuildOptions(recoveredHeight))
	if recovered.mapCamera != recoveredFit.Camera {
		t.Fatalf("recovered camera = %+v, want fit %+v", recovered.mapCamera, recoveredFit.Camera)
	}
}

func TestTrackMapLayoutsStatusAndFallbacks(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	snapshot := trackMapRegionalSnapshot(at)
	for _, size := range []struct{ width, height int }{
		{38, 12}, {60, 18}, {80, 24}, {100, 24}, {120, 32}, {140, 32}, {120, 14},
	} {
		t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
			m := trackMapModel(t, snapshot, size.width, size.height)
			plain := ansi.Strip(m.View().Content)
			assertViewFits(t, plain, size.width, size.height)
			assertTrackMapNoForbiddenMarkers(t, plain)
			if !strings.Contains(plain, "AEROLATCH / TRACK") || !strings.Contains(plain, "SAS123") ||
				!strings.Contains(plain, "CPH") || !strings.Contains(plain, "ARN") {
				t.Fatalf("layout lost Track header content:\n%s", plain)
			}
			hasBraille := false
			for _, r := range plain {
				if r >= 0x2800 && r <= 0x28FF {
					hasBraille = true
					break
				}
			}
			if !hasBraille {
				t.Fatalf("map layout rendered no Braille geometry:\n%s", plain)
			}
			if !strings.Contains(plain, "[m] Track") || !strings.Contains(plain, "[?] Help") || !strings.Contains(plain, "[q] Quit") {
				t.Fatalf("map footer missing essential controls:\n%s", plain)
			}
			if size.width >= 100 && size.height >= 24 {
				normalized := normalizedPlain(plain)
				for _, want := range []string{"MAP STATUS", "ALTITUDE", "GROUND SPEED", "VERTICAL RATE", "REPORTED TRACK", "FIX", "POSITION", "Scale ", "Dashed = reference"} {
					if !strings.Contains(normalized, want) {
						t.Fatalf("wide map missing %q:\n%s", want, plain)
					}
				}
				layout, _ := m.trackMapLayoutInfo()
				ratio := float64(layout.mapColumnWidth) / float64(layout.bodyWidth)
				if ratio < 0.62 || ratio > 0.72 || layout.sidebarWidth < 20 {
					t.Fatalf("wide map column ratio %.3f sidebar=%d body=%d", ratio, layout.sidebarWidth, layout.bodyWidth)
				}
			} else {
				if strings.Contains(plain, "MAP STATUS") {
					t.Fatalf("non-wide layout rendered wide sidebar:\n%s", plain)
				}
				if size.width >= 60 && !strings.Contains(plain, "ALT 8,000 ft") {
					t.Fatalf("wide-enough narrow layout missing compact metrics strip:\n%s", plain)
				}
			}
			if size.height <= 14 || size.width == 38 {
				if strings.Contains(plain, "Scale ") {
					t.Fatalf("short/compact layout rendered scale:\n%s", plain)
				}
			}
		})
	}

	t.Run("wide sidebar does not duplicate header content", func(t *testing.T) {
		m := trackMapModel(t, snapshot, 120, 32)
		layout, scene, _ := trackMapSceneForTest(t, m)
		sidebar := strings.Join(m.trackMapSidebarLines(layout.sidebarWidth, layout.bodyHeight, scene), "\n")
		plainSidebar := ansi.Strip(sidebar)
		for _, forbidden := range []string{"SAS123", "Scandinavian Airlines", "REFERENCE ROUTE", "CPH", "ARN"} {
			if strings.Contains(plainSidebar, forbidden) {
				t.Fatalf("sidebar duplicated header content %q:\n%s", forbidden, plainSidebar)
			}
		}
		assertViewFits(t, strings.ReplaceAll(plainSidebar, "\n", "\n")+"", layout.sidebarWidth, layout.bodyHeight)
	})

	t.Run("placeholder when map pane too small", func(t *testing.T) {
		s := snapshot
		s.Error = "rate limit exceeded while refreshing route and airport data"
		m := trackMapModel(t, s, 38, 12)
		plain := ansi.Strip(m.View().Content)
		assertViewFits(t, plain, 38, 12)
		if !strings.Contains(normalizedPlain(plain), "Map pane too small") {
			t.Fatalf("short layout with extra header did not show pane placeholder:\n%s", plain)
		}
		if !strings.Contains(plain, "[m] Track") || !strings.Contains(plain, "[q] Quit") {
			t.Fatalf("placeholder lost anchored map footer:\n%s", plain)
		}
	})

	t.Run("unavailable scene placeholder with explicit messages", func(t *testing.T) {
		empty := flight.Snapshot{CheckedAt: at, Status: "not_visible", Source: "ADSB.fi"}
		m := trackMapModel(t, empty, 120, 32)
		plain := normalizedPlain(m.View().Content)
		for _, want := range []string{"Map unavailable", "route unavailable: no route endpoints", "no unique aircraft"} {
			if !strings.Contains(plain, want) {
				t.Fatalf("unavailable Map missing %q:\n%s", want, ansi.Strip(m.View().Content))
			}
		}
		if strings.Contains(plain, "Scale ") || strings.ContainsRune(plain, '◉') || strings.ContainsRune(plain, '△') || strings.ContainsRune(plain, '▲') {
			t.Fatalf("unavailable Map fabricated scale/geometry:\n%s", ansi.Strip(m.View().Content))
		}
		_, scene, _ := trackMapSceneForTest(t, m)
		if scene.Available || len(scene.SceneOptions.Paths) != 0 || len(scene.SceneOptions.Markers) != 0 || len(scene.SceneOptions.Aircraft) != 0 {
			t.Fatalf("unavailable scene fabricated geometry: %+v", scene)
		}
	})

	t.Run("partial and missing status messages visible in Map", func(t *testing.T) {
		cases := []struct {
			name     string
			snapshot func() flight.Snapshot
			want     []string
		}{
			{
				name: "missing destination coordinates",
				snapshot: func() flight.Snapshot {
					s := cloneTrackMapSnapshot(snapshot)
					s.Route.Destination = flight.Airport{IATA: "ARN"}
					s.Destination = &flight.Destination{Airport: flight.Airport{IATA: "ARN"}, Source: "adsbdb"}
					return s
				},
				want: []string{"destination coordinates unavailable"},
			},
			{
				name: "missing aircraft position",
				snapshot: func() flight.Snapshot {
					s := cloneTrackMapSnapshot(snapshot)
					s.Aircraft[0].Latitude, s.Aircraft[0].Longitude = nil, nil
					return s
				},
				want: []string{"aircraft position unavailable"},
			},
			{
				name: "retained aircraft",
				snapshot: func() flight.Snapshot {
					s := cloneTrackMapSnapshot(snapshot)
					s.Aircraft, s.LastObserved = nil, s.Aircraft
					return s
				},
				want: []string{"retained aircraft observation is not current", "retained · NOT CURRENT"},
			},
			{
				name: "multiple aircraft",
				snapshot: func() flight.Snapshot {
					s := cloneTrackMapSnapshot(snapshot)
					second := s.Aircraft[0]
					second.Hex, second.Callsign = "abc002", "SAS124"
					s.Aircraft = append(s.Aircraft, second)
					return s
				},
				want: []string{"2 aircraft matches; no unique aircraft"},
			},
			{
				name: "no unique aircraft",
				snapshot: func() flight.Snapshot {
					s := cloneTrackMapSnapshot(snapshot)
					s.Aircraft = nil
					return s
				},
				want: []string{"no unique aircraft"},
			},
			{
				name: "near antipode exclusion",
				snapshot: func() flight.Snapshot {
					s := cloneTrackMapSnapshot(snapshot)
					s.Route.Origin = trackMapAirport("ORI", "Origin", 0, 0)
					s.Route.Destination = trackMapAirport("DST", "Destination", 0, 180)
					s.Destination = &flight.Destination{Airport: s.Route.Destination, Source: "adsbdb"}
					s.Aircraft[0].Latitude, s.Aircraft[0].Longitude = ptr(1.0), ptr(1.0)
					return s
				},
				want: []string{"destination endpoint excluded: near projection antipode", "route path unavailable"},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				m := trackMapModel(t, tc.snapshot(), 120, 32)
				sidebar := trackMapSidebarText(m)
				for _, want := range tc.want {
					if !strings.Contains(sidebar, want) {
						t.Fatalf("Map status missing %q in sidebar %q", want, sidebar)
					}
				}
				layout, scene, _ := trackMapSceneForTest(t, m)
				help := normalizedPlain(ansi.Strip(m.help(layout.bodyWidth)))
				for _, message := range scene.Messages {
					if !strings.Contains(help, message) {
						t.Fatalf("Map help missing scene message %q:\n%s", message, ansi.Strip(m.help(layout.bodyWidth)))
					}
				}
			})
		}
	})

	t.Run("missing route uses neutral local extent message without coverage wording", func(t *testing.T) {
		s := snapshot
		s.Route = nil
		s.Destination = nil
		m := trackMapModel(t, s, 120, 32)
		sidebar := trackMapSidebarText(m)
		if !strings.Contains(sidebar, "no route endpoints available; using neutral 50 nm local extent around aircraft") {
			t.Fatalf("missing-route local fallback message missing: %q", sidebar)
		}
		if strings.Contains(strings.ToLower(sidebar), "provider coverage") || strings.Contains(sidebar, "search radius") {
			t.Fatalf("local fallback mislabeled as provider coverage: %q", sidebar)
		}
		layout, scene, _ := trackMapSceneForTest(t, m)
		if !scene.Available || scene.Focus.Mode != trackmap.FocusAircraftLocal || !scene.Focus.NeutralLocalExtent ||
			scene.Focus.ExtentNM != trackmap.DefaultLocalExtentNM {
			t.Fatalf("missing-route map scene = focus:%+v layout:%+v", scene.Focus, layout)
		}
		plain := strings.Join(strings.Fields(ansi.Strip(m.View().Content)), " ")
		if strings.ContainsRune(plain, '⊕') || strings.Contains(plain, "search radius") {
			t.Fatalf("missing-route map rendered forbidden reference: %s", plain)
		}
	})

	t.Run("scale exact approximate and panned wording", func(t *testing.T) {
		regional := trackMapModel(t, snapshot, 120, 32)
		_, regionalScene, _ := trackMapSceneForTest(t, regional)
		if !regionalScene.Scale.Available || strings.Contains(regionalScene.Scale.Wording, "~") {
			t.Fatalf("regional scale = %+v", regionalScene.Scale)
		}
		if plain := normalizedPlain(regional.View().Content); !strings.Contains(plain, regionalScene.Scale.Wording) {
			t.Fatalf("regional view missing scale wording %q:\n%s", regionalScene.Scale.Wording, ansi.Strip(regional.View().Content))
		}
		longHaul := trackMapModel(t, trackMapLongHaulSnapshot(at), 120, 32)
		_, longScene, _ := trackMapSceneForTest(t, longHaul)
		if !longScene.Scale.Available || !longScene.Scale.Bar.Approximate || !strings.Contains(longScene.Scale.Wording, "~") {
			t.Fatalf("long-haul scale = %+v", longScene.Scale)
		}
		if plain := normalizedPlain(longHaul.View().Content); !strings.Contains(plain, longScene.Scale.Wording) {
			t.Fatalf("long-haul view missing approximate scale %q:\n%s", longScene.Scale.Wording, ansi.Strip(longHaul.View().Content))
		}
		panned := apply(regional, trackMapKey("l"))
		_, pannedScene, _ := trackMapSceneForTest(t, panned)
		if !pannedScene.Scale.Available || !pannedScene.Scale.Bar.Approximate || !strings.Contains(pannedScene.Scale.Wording, "~") {
			t.Fatalf("panned scale = %+v", pannedScene.Scale)
		}
	})
}

func trackMapRegions(t *testing.T, m model) (trackMapLayout, trackmap.Scene, string, string, string) {
	t.Helper()
	layout, scene, _ := trackMapSceneForTest(t, m)
	mapText := normalizedPlain(strings.Join(m.trackMapColumnLines(layout, scene), "\n"))
	sidebarText := normalizedPlain(strings.Join(m.trackMapSidebarLines(layout.sidebarWidth, layout.bodyHeight, scene), "\n"))
	stripText := normalizedPlain(strings.Join(m.trackMapStripLines(layout.bodyWidth, layout.stripHeight, scene), "\n"))
	return layout, scene, mapText, sidebarText, stripText
}

func trackMapTechnicalLegendTokens() []string {
	return []string{
		"Braille", "U+2800", "Nerd Fonts", "search ring", "search-radius",
		"crosshair", "Vector: reported", "reported track only",
		"Reported track vector", "Not a flown path", "Dashed route: reference only",
	}
}

func TestTrackMapSidebarStripSimplifiedAndHelpTechnicalContent(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	snapshot := trackMapRegionalSnapshot(at)

	m := trackMapModel(t, snapshot, 120, 32)
	layout, _, mapText, sidebarText, stripText := trackMapRegions(t, m)
	if !layout.wide || layout.stripHeight != 0 {
		t.Fatalf("wide layout unexpected: %+v", layout)
	}
	for _, want := range []string{"MAP STATUS", "ALTITUDE", "GROUND SPEED", "VERTICAL RATE", "REPORTED TRACK", "FIX", "CONTACT", "POSITION", "Scale ", trackMapRouteNote} {
		if !strings.Contains(sidebarText, want) {
			t.Fatalf("simplified sidebar missing %q:\n%s", want, sidebarText)
		}
	}
	for _, banned := range trackMapTechnicalLegendTokens() {
		if strings.Contains(sidebarText, banned) {
			t.Fatalf("sidebar retained technical legend %q:\n%s", banned, sidebarText)
		}
		if strings.Contains(mapText, banned) {
			t.Fatalf("map column retained technical legend %q:\n%s", banned, mapText)
		}
	}
	if stripText != "" {
		t.Fatalf("wide layout unexpectedly rendered strip: %q", stripText)
	}

	narrow := trackMapModel(t, snapshot, 60, 18)
	narrowLayout, _, _, _, narrowStrip := trackMapRegions(t, narrow)
	if narrowLayout.wide || narrowLayout.stripHeight == 0 {
		t.Fatalf("narrow layout unexpected: %+v", narrowLayout)
	}
	for _, want := range []string{"ALT 8,000 ft", "Scale ", trackMapRouteNote} {
		if !strings.Contains(narrowStrip, want) {
			t.Fatalf("compact strip missing %q: %q", want, narrowStrip)
		}
	}
	for _, banned := range trackMapTechnicalLegendTokens() {
		if strings.Contains(narrowStrip, banned) {
			t.Fatalf("compact strip retained technical legend %q: %q", banned, narrowStrip)
		}
	}

	// Technical explanations moved to Help in both modes, with explicit
	// color/NO_COLOR wording.
	mapHelp := ansi.Strip(m.help(500))
	for _, want := range trackMapOverviewLines() {
		if !strings.Contains(mapHelp, want) {
			t.Fatalf("Map help missing overview/technical line %q:\n%s", want, mapHelp)
		}
	}
	for _, want := range []string{"Braille U+2800–U+28FF", "Nerd Fonts are not required", "No search-radius ring or reference crosshair", "Reported track vector uses reported Track only", "not a flown or historical path", "NO_COLOR or monochrome", "dashed Braille pattern"} {
		if !strings.Contains(mapHelp, want) {
			t.Fatalf("Map help missing technical wording %q", want)
		}
	}
	track := trackMapModel(t, snapshot, 120, 32)
	track = apply(track, trackMapKey("m"))
	if track.mapMode {
		t.Fatal("failed to return to Track mode")
	}
	trackHelp := ansi.Strip(track.help(500))
	for _, want := range append([]string{"[m] Switch to Map view", "TRACK MAP"}, trackMapOverviewLines()...) {
		if !strings.Contains(trackHelp, want) {
			t.Fatalf("Track help missing %q", want)
		}
	}
	if strings.Contains(trackHelp, "[m] Switch to Track view") {
		t.Fatalf("Track help rendered Map-mode toggle label")
	}
	// Track footer keeps m visible where space permits; Map footer uses Track.
	trackView := ansi.Strip(track.View().Content)
	if !strings.Contains(trackView, "[m] Map") || strings.Contains(trackView, "[m] Track") {
		t.Fatalf("Track footer missing m discoverability:\n%s", trackView)
	}
	mapView := ansi.Strip(m.View().Content)
	if !strings.Contains(mapView, "[m] Track") {
		t.Fatalf("Map footer missing m Track:\n%s", mapView)
	}
}

func TestTrackMapUnavailableMessagesNotDuplicatedAndCompactWarningsVisible(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	snapshot := trackMapRegionalSnapshot(at)
	sizes := []struct{ width, height int }{
		{38, 12}, {60, 18}, {80, 24}, {100, 24}, {120, 32}, {120, 14},
	}

	unavailable := flight.Snapshot{CheckedAt: at, Status: "not_visible", Source: "ADSB.fi"}
	for _, size := range sizes {
		t.Run(fmt.Sprintf("unavailable/%dx%d", size.width, size.height), func(t *testing.T) {
			m := trackMapModel(t, unavailable, size.width, size.height)
			layout, scene, mapText, sidebarText, stripText := trackMapRegions(t, m)
			if scene.Available || len(scene.Messages) == 0 {
				t.Fatalf("unavailable scene = available:%v messages:%v", scene.Available, scene.Messages)
			}
			if !strings.Contains(mapText, "Map unavailable") {
				t.Fatalf("unavailable map placeholder missing title:\n%s", mapText)
			}
			for _, message := range scene.Messages {
				count := strings.Count(mapText, message) + strings.Count(sidebarText, message) + strings.Count(stripText, message)
				if count != 1 {
					t.Fatalf("unavailable message %q rendered %d times (map=%q sidebar=%q strip=%q)", message, count, mapText, sidebarText, stripText)
				}
				if layout.wide || layout.stripHeight > 0 {
					if strings.Contains(mapText, message) {
						t.Fatalf("unavailable map column duplicated message %q:\n%s", message, mapText)
					}
				} else if !strings.Contains(mapText, message) {
					t.Fatalf("tight unavailable placeholder lost message %q:\n%s", message, mapText)
				}
			}
		})
	}

	type warningCase struct {
		name  string
		build func(width, height int) model
	}
	missingRoute := snapshot
	missingRoute.Route = nil
	missingRoute.Destination = nil
	missingAircraft := snapshot
	missingAircraft.Aircraft = nil
	retained := snapshot
	retained.Aircraft, retained.LastObserved = nil, snapshot.Aircraft
	warningCases := []warningCase{
		{name: "missing route local", build: func(width, height int) model {
			return trackMapModel(t, missingRoute, width, height)
		}},
		{name: "missing aircraft", build: func(width, height int) model {
			return trackMapModel(t, missingAircraft, width, height)
		}},
		{name: "stale matched Swedavia", build: func(width, height int) model {
			m := trackMapModel(t, matchedResolutionSnapshot(at), width, height)
			return apply(m, tickMsg(at.Add(100*time.Second)))
		}},
		{name: "retained aircraft", build: func(width, height int) model {
			return trackMapModel(t, retained, width, height)
		}},
	}
	for _, tc := range warningCases {
		for _, size := range sizes[:5] {
			t.Run(fmt.Sprintf("%s/%dx%d", tc.name, size.width, size.height), func(t *testing.T) {
				m := tc.build(size.width, size.height)
				if tc.name == "stale matched Swedavia" && m.state() != "STALE" {
					t.Fatalf("stale fixture state = %q", m.state())
				}
				layout, scene, mapText, sidebarText, stripText := trackMapRegions(t, m)
				if len(scene.Messages) == 0 {
					t.Fatalf("%s produced no warnings", tc.name)
				}
				var visible string
				switch {
				case layout.wide:
					visible = sidebarText
				case layout.stripHeight > 0:
					visible = stripText
				default:
					visible = mapText
				}
				for _, message := range scene.Messages {
					if !strings.Contains(visible, message) {
						t.Fatalf("%s warning %q not visible (layout=%+v map=%q sidebar=%q strip=%q)", tc.name, message, layout, mapText, sidebarText, stripText)
					}
					count := strings.Count(mapText, message) + strings.Count(sidebarText, message) + strings.Count(stripText, message)
					if count != 1 {
						t.Fatalf("%s warning %q rendered %d times (map=%q sidebar=%q strip=%q)", tc.name, message, count, mapText, sidebarText, stripText)
					}
				}
			})
		}
	}
}

func TestTrackMapNoObservedPathRingOrCrosshairRoles(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	m := trackMapModel(t, trackMapRegionalSnapshot(at), 120, 32)
	_, scene, _ := trackMapSceneForTest(t, m)
	if scene.SceneOptions.StaticOptions.Layers != mapview.LayerCoastlines|mapview.LayerBoundaries {
		t.Fatalf("Track Map layers = %v", scene.SceneOptions.StaticOptions.Layers)
	}
	if len(scene.SceneOptions.Paths) != 1 || scene.SceneOptions.Paths[0].Kind != mapview.PathReferenceRoute {
		t.Fatalf("Track Map paths = %+v, want reference route only", scene.SceneOptions.Paths)
	}
	frame, err := mapview.RenderScene(scene.SceneOptions)
	if err != nil {
		t.Fatal(err)
	}
	counts := make(map[mapview.Role]int)
	for _, cell := range frame.Cells {
		counts[cell.Role]++
	}
	for _, forbidden := range []mapview.Role{mapview.RoleCoverageRing, mapview.RoleReference, mapview.RoleObservedFlightPath} {
		if counts[forbidden] != 0 {
			t.Fatalf("Track Map rendered forbidden role %v: %v", forbidden, counts[forbidden])
		}
	}
	for _, want := range []mapview.Role{mapview.RoleReferenceRoute, mapview.RoleRouteEndpoint, mapview.RoleRouteLabel, mapview.RoleAircraftSelected} {
		if counts[want] == 0 {
			t.Fatalf("Track Map missing role %v: %v", want, counts)
		}
	}
	if strings.ContainsRune(ansi.Strip(m.View().Content), '⊕') {
		t.Fatal("Track Map rendered reference crosshair")
	}
}

func TestTrackMapPhotoRecordingWebReturnReplayCompatibility(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	snapshot := trackMapRegionalSnapshot(at)

	t.Run("photo hidden in Map mode, cached in-flight results, restored on return", func(t *testing.T) {
		loader := &fakePhotoLoader{}
		m := newModel(snapshot, 30*time.Second)
		m.photoEnabled = true
		m.photoLoader = loader
		m.photoContext = context.Background()
		m = apply(m, tea.WindowSizeMsg{Width: 120, Height: 32})
		m = apply(m, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 20})
		m = apply(m, snapshotMsg(snapshot))
		// Enter Map mode before any lookup is executed.
		m = apply(m, trackMapKey("m"))
		if got := m.maybePhotoCommand(); got != nil {
			t.Fatal("Map mode issued a new photo request")
		}
		if view := m.View(); len(view.Images) != 0 || strings.Contains(ansi.Strip(view.Content), "Photo:") {
			t.Fatalf("Map mode rendered photo panel: images=%d:\n%s", len(view.Images), ansi.Strip(view.Content))
		}
		// An in-flight result may cache but must not show in Map mode.
		_, _, key, ok := m.photoIdentity()
		if !ok {
			t.Fatal("photo identity missing")
		}
		m = apply(m, photoResultMsg{key: key, session: m.photoSession, result: syntheticPhoto("Alice Map")})
		if view := m.View(); len(view.Images) != 0 || strings.Contains(ansi.Strip(view.Content), "Photo:") {
			t.Fatalf("in-flight photo result appeared in Map mode: images=%d", len(view.Images))
		}
		if help := ansi.Strip(m.help(110)); strings.Contains(help, "AIRCRAFT PHOTO") {
			t.Fatalf("Map help showed photo section:\n%s", help)
		}
		// Returning to Track restores the cached photo without another request.
		m = apply(m, trackMapKey("m"))
		if cmd := m.maybePhotoCommand(); cmd != nil {
			t.Fatal("returning to Track requested a cached photo")
		}
		view := m.View()
		if len(view.Images) != 1 || !strings.Contains(ansi.Strip(view.Content), "Photo: Alice Map") {
			t.Fatalf("returning to Track did not restore cached photo: images=%d\n%s", len(view.Images), ansi.Strip(view.Content))
		}
		if loader.count() != 0 {
			t.Fatalf("photo loader unexpectedly called: %d", loader.count())
		}
		m = apply(m, trackMapKey("m"))
		m = apply(m, trackMapKey("m"))
		if len(m.View().Images) != 1 {
			t.Fatal("cached photo lost after second Map toggle")
		}
	})

	t.Run("recording and web remain active in Map mode", func(t *testing.T) {
		recorder := &fakeRecorder{status: RecorderStatus{Filename: "SAS123.ndjson"}}
		launcher := &fakeWebLauncher{url: "http://127.0.0.1:4321/s/map/"}
		m := trackMapModel(t, snapshot, 120, 32)
		m.recorder = recorder
		m.web = launcher
		m = apply(m, trackMapKey("r"))
		if !m.recording.Active {
			t.Fatal("r did not start recording in Map mode")
		}
		m = apply(m, snapshotMsg(snapshot))
		if _, writes, _, _ := recorder.counts(); writes != 1 {
			t.Fatalf("Map snapshot recording writes = %d, want 1", writes)
		}
		updated, cmd := m.Update(trackMapKey("r"))
		m = updated.(model)
		if cmd != nil || m.recording.Active {
			t.Fatalf("r did not stop recording in Map mode: active=%v cmd=%v", m.recording.Active, cmd != nil)
		}
		updated, cmd = m.Update(webKey())
		m = updated.(model)
		if cmd == nil || !m.mapMode {
			t.Fatalf("w did not launch web view from Map mode: cmd=%v map=%v", cmd != nil, m.mapMode)
		}
		message := executeWebCommand(t, cmd)
		m = apply(m, message)
		if m.webURL != launcher.url || !m.mapMode {
			t.Fatalf("web launch result lost/map changed: url=%q map=%v", m.webURL, m.mapMode)
		}
	})

	t.Run("return cleanup and replay snapshots remain compatible", func(t *testing.T) {
		recorder := &fakeRecorder{status: RecorderStatus{Active: true, Filename: "SAS123.ndjson"}}
		m := trackMapModel(t, snapshot, 120, 32)
		m.recorder = recorder
		m.recording = recorder.Status()
		m.canReturn = true
		updated, cmd := m.Update(trackMapKey("esc"))
		m = updated.(model)
		if !m.returnToNearby || cmd == nil {
			t.Fatalf("Esc did not return from Map mode: return=%v cmd=%v", m.returnToNearby, cmd != nil)
		}
		if _, _, complete, _ := recorder.counts(); complete != 1 {
			t.Fatalf("Esc from Map did not close recording cleanly: complete=%d", complete)
		}

		replay := newModel(snapshot, 30*time.Second)
		replay.replay = true
		replay = apply(replay, tea.WindowSizeMsg{Width: 120, Height: 32})
		replay = apply(replay, snapshotMsg(snapshot))
		replay = apply(replay, trackMapKey("m"))
		// Map works offline with override/stale/retained/missing states.
		override := snapshot
		override.Destination = &flight.Destination{Airport: trackMapAirport("ALC", "Alicante Airport", 38.2822, -0.5582), Source: "user_override"}
		replay = apply(replay, snapshotMsg(override))
		if plain := normalizedPlain(replay.View().Content); !strings.Contains(plain, "ALC") || !strings.Contains(plain, "REPLAY") {
			t.Fatalf("replay override map missing state:\n%s", ansi.Strip(replay.View().Content))
		}
		retained := snapshot
		retained.Aircraft, retained.LastObserved = nil, retained.Aircraft
		replay = apply(replay, snapshotMsg(retained))
		if plain := normalizedPlain(replay.View().Content); !strings.Contains(plain, "retained") || !strings.Contains(plain, "NOT CURRENT") {
			t.Fatalf("replay retained map missing state:\n%s", ansi.Strip(replay.View().Content))
		}
		missing := flight.Snapshot{CheckedAt: at, Status: "not_visible", Source: "ADSB.fi"}
		replay = apply(replay, snapshotMsg(missing))
		if plain := normalizedPlain(replay.View().Content); !strings.Contains(plain, "Map unavailable") {
			t.Fatalf("replay missing map state:\n%s", ansi.Strip(replay.View().Content))
		}
		replay = apply(replay, doneMsg{})
		if !strings.Contains(ansi.Strip(replay.View().Content), "REPLAY · STOPPED") {
			t.Fatalf("replay Map lost stopped badge:\n%s", ansi.Strip(replay.View().Content))
		}
	})
}

func TestTrackMapRoleStylesThemeMatrixAndNoColor(t *testing.T) {
	p := newPaletteFor(Theme{id: "nord"})
	route := mapRoleStyle(p, mapview.RoleReferenceRoute)
	if route.GetForeground() != p.tokens.accent {
		t.Fatalf("reference route foreground = %v, want accent %v", route.GetForeground(), p.tokens.accent)
	}
	endpoint := mapRoleStyle(p, mapview.RoleRouteEndpoint)
	if endpoint.GetForeground() != p.tokens.accent || !endpoint.GetBold() {
		t.Fatalf("route endpoint style = fg %v bold %v", endpoint.GetForeground(), endpoint.GetBold())
	}
	label := mapRoleStyle(p, mapview.RoleRouteLabel)
	if label.GetForeground() != p.tokens.accent || label.GetBold() {
		t.Fatalf("airport label style = fg %v bold %v, want accent regular", label.GetForeground(), label.GetBold())
	}
	trackVector := mapRoleStyle(p, mapview.RoleTrackVector)
	if trackVector.GetForeground() != p.tokens.good || trackVector.GetForeground() == route.GetForeground() {
		t.Fatalf("track vector style not distinct from reference route: %v vs %v", trackVector.GetForeground(), route.GetForeground())
	}
	selected := mapRoleStyle(p, mapview.RoleAircraftSelected)
	if selected.GetForeground() != p.tokens.accent || !selected.GetBold() {
		t.Fatalf("selected aircraft style = %+v", selected)
	}
	current := mapRoleStyle(p, mapview.RoleAircraftCurrent)
	if current.GetForeground() != p.tokens.good || !current.GetBold() {
		t.Fatalf("current aircraft style = %+v", current)
	}
	retained := mapRoleStyle(p, mapview.RoleAircraftRetained)
	if retained.GetForeground() != p.tokens.muted || retained.GetBold() {
		t.Fatalf("retained aircraft style = fg %v bold %v, want muted regular", retained.GetForeground(), retained.GetBold())
	}
	for _, role := range []mapview.Role{mapview.RoleCoastlineInside, mapview.RoleCoastlineOutside, mapview.RoleBoundaryInside, mapview.RoleBoundaryOutside, mapview.RoleCountryLabel} {
		style := mapRoleStyle(p, role)
		if style.GetForeground() == route.GetForeground() && !style.GetBold() {
			t.Fatalf("geography role %v indistinguishable from reference route", role)
		}
	}

	catalog := LoadThemeCatalog(filepath.Join("..", "..", "docs", "themes", "examples")).Catalog
	customEntry, ok := catalog.Lookup("harbor-night")
	if !ok {
		t.Fatal("custom harbor-night theme missing")
	}
	themeCases := []struct {
		name    string
		palette palette
	}{
		{"auto-dark", func() palette { t.Setenv("COLORFGBG", "15;0"); return newPalette() }()},
		{"auto-light", func() palette { t.Setenv("COLORFGBG", "0;15"); return newPalette() }()},
		{"custom-harbor-night", paletteForEntry(customEntry)},
	}
	for _, entry := range BuiltInThemeCatalog().Entries() {
		if entry.Classification == ThemeClassAdaptive {
			continue
		}
		themeCases = append(themeCases, struct {
			name    string
			palette palette
		}{entry.ID, paletteForEntry(entry)})
	}
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	snapshot := trackMapRegionalSnapshot(at)
	for _, tc := range themeCases {
		t.Run(tc.name, func(t *testing.T) {
			styles := tc.palette
			if mapRoleStyle(styles, mapview.RoleReferenceRoute).GetForeground() != styles.tokens.accent {
				t.Fatalf("%s reference route does not use semantic accent", tc.name)
			}
			if mapRoleStyle(styles, mapview.RoleTrackVector).GetForeground() == mapRoleStyle(styles, mapview.RoleReferenceRoute).GetForeground() {
				t.Fatalf("%s track vector collides with reference route accent", tc.name)
			}
			themeLabel := mapRoleStyle(styles, mapview.RoleRouteLabel)
			if themeLabel.GetForeground() != styles.tokens.accent || themeLabel.GetBold() {
				t.Fatalf("%s airport label style = fg %v bold %v", tc.name, themeLabel.GetForeground(), themeLabel.GetBold())
			}
			m := newModelWithPalette(snapshot, 30*time.Second, styles)
			m = apply(m, tea.WindowSizeMsg{Width: 120, Height: 32})
			m = apply(m, snapshotMsg(snapshot))
			m = apply(m, trackMapKey("m"))
			raw := m.View().Content
			plain := ansi.Strip(raw)
			assertViewFits(t, plain, 120, 32)
			for _, want := range []string{"AEROLATCH / TRACK", "MAP STATUS", "SAS123", "CPH", "ARN", "Scale ", "Dashed = reference"} {
				if !strings.Contains(plain, want) {
					t.Fatalf("%s Map missing %q:\n%s", tc.name, want, plain)
				}
			}
			if strings.ContainsRune(plain, '⊕') {
				t.Fatalf("%s Map rendered crosshair", tc.name)
			}
			if sgrColor("38", styles.tokens.accent) != "" && !strings.Contains(raw, sgrColor("38", styles.tokens.accent)) &&
				!strings.Contains(raw, sgrColor("38", styles.tokens.good)) {
				t.Fatalf("%s Map lacks semantic role styling", tc.name)
			}
		})
	}

	t.Run("theme picker preview and apply while in Map mode", func(t *testing.T) {
		persister := &fakeThemePersister{savedCh: make(chan string, 4)}
		state := newThemeState(Theme{id: "nord"}, BuiltInThemeCatalog(), persister)
		styles := newPaletteForCatalog(state.applied, state.catalog)
		m := newModelWithThemeState(snapshot, 30*time.Second, state, styles)
		m = apply(m, tea.WindowSizeMsg{Width: 120, Height: 32})
		m = apply(m, snapshotMsg(snapshot))
		m = apply(m, trackMapKey("m"))
		if !m.mapMode {
			t.Fatal("map mode not active")
		}
		m = apply(m, trackMapKey("T"))
		if !m.themeState.picker.open || !m.mapMode {
			t.Fatal("theme picker did not open in Map mode")
		}
		if plain := ansi.Strip(m.View().Content); !strings.Contains(plain, "THEME PICKER") {
			t.Fatalf("theme picker not rendered in Map mode:\n%s", plain)
		}
		m = apply(m, trackMapKey("m"))
		m = apply(m, trackMapKey("j"))
		if m.themeState.picker.open != true || strings.Contains(ansi.Strip(m.View().Content), "THEME PICKER") == false {
			t.Fatal("picker keys affected map/toggle")
		}
		updated, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		m = updated.(model)
		_ = cmd
		if m.themeState.picker.open || !m.mapMode {
			t.Fatalf("apply picker left open=%v map=%v", m.themeState.picker.open, m.mapMode)
		}
		if plain := ansi.Strip(m.View().Content); !strings.Contains(plain, "MAP STATUS") || strings.Contains(plain, "THEME PICKER") {
			t.Fatalf("applying theme did not return to Map:\n%s", plain)
		}
		select {
		case saved := <-persister.savedCh:
			if saved != "gruvbox-dark" {
				t.Fatalf("saved theme = %q", saved)
			}
		default:
		}
	})

	t.Run("NO_COLOR strips color while preserving Map content and route glyphs", func(t *testing.T) {
		t.Setenv("TERM", "xterm-256color")
		t.Setenv("COLORTERM", "truecolor")
		t.Setenv("TTY_FORCE", "1")
		t.Setenv("CLICOLOR_FORCE", "1")
		t.Setenv("CLICOLOR", "")
		for _, theme := range []Theme{{}, {id: "nord"}, {id: "gruvbox-light"}} {
			p := newPaletteFor(theme)
			m := newModelWithPalette(snapshot, 30*time.Second, p)
			m = apply(m, tea.WindowSizeMsg{Width: 120, Height: 32})
			m = apply(m, snapshotMsg(snapshot))
			m = apply(m, trackMapKey("m"))
			raw := m.View().Content
			t.Setenv("NO_COLOR", "")
			control := airportRenderThroughColorProfile(t, raw)
			colors := airportSGRColors(control)
			if !colors.foreground || (theme.Name() != "auto" && !colors.background) {
				t.Fatalf("theme %s Map control lacks foreground/background", theme.Name())
			}
			t.Setenv("NO_COLOR", "1")
			noColor := airportRenderThroughColorProfile(t, raw)
			airportAssertNoColorSGR(t, fmt.Sprintf("track map %s", theme.Name()), noColor)
			plain := ansi.Strip(noColor)
			for _, want := range []string{"AEROLATCH / TRACK", "MAP STATUS", "SAS123", "CPH", "ARN", "Scale ", "Dashed = reference"} {
				if !strings.Contains(plain, want) {
					t.Fatalf("NO_COLOR track map missing %q:\n%s", want, plain)
				}
			}
			if strings.ContainsRune(plain, '⊕') {
				t.Fatalf("NO_COLOR track map rendered crosshair")
			}
		}
	})
}

func TestTrackMapRenderFrameRolePriority(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	m := trackMapModel(t, trackMapRegionalSnapshot(at), 120, 32)
	_, scene, _ := trackMapSceneForTest(t, m)
	frame, err := mapview.RenderScene(scene.SceneOptions)
	if err != nil {
		t.Fatal(err)
	}
	p := newPaletteFor(Theme{id: "nord"})
	lines := renderMapFrame(p, frame, scene.SceneOptions.Viewport.Width, scene.SceneOptions.Viewport.Height)
	if len(lines) != scene.SceneOptions.Viewport.Height {
		t.Fatalf("renderMapFrame lines = %d, want %d", len(lines), scene.SceneOptions.Viewport.Height)
	}
	if got := ansi.Strip(strings.Join(lines, "\n")); !strings.Contains(got, "SAS123") && !strings.Contains(got, "CPH") {
		t.Fatalf("renderMapFrame lost labels:\n%s", got)
	}
	// Map role hierarchy priority matches mapview semantics (aircraft > route > geography).
	if mapview.RoleAircraftSelected.Priority() <= mapview.RoleRouteEndpoint.Priority() ||
		mapview.RoleRouteEndpoint.Priority() <= mapview.RoleCoastlineInside.Priority() ||
		mapview.RoleTrackVector.Priority() <= mapview.RoleCoastlineInside.Priority() {
		t.Fatal("map role priority hierarchy unexpected")
	}
}

func trackMapFollowProjected(t *testing.T, m model, snapshot flight.Snapshot) (float64, float64) {
	t.Helper()
	layout, bodyHeight := m.trackMapLayoutInfo()
	fit := trackmap.BuildScene(snapshot, layout.paneViewport, mapview.Camera{}, m.trackMapBuildOptions(bodyHeight))
	aircraft, _ := snapshot.UniqueAircraft()
	if aircraft == nil || aircraft.Latitude == nil || aircraft.Longitude == nil {
		t.Fatal("follow fixture missing unique aircraft position")
	}
	east, north, ok := geo.ProjectAzimuthalEquidistant(*aircraft.Latitude, *aircraft.Longitude, fit.OriginLat, fit.OriginLon)
	if !ok {
		t.Fatal("follow fixture projection failed")
	}
	return east, north
}

func assertTrackMapCameraNear(t *testing.T, got, want mapview.Camera) {
	t.Helper()
	if math.Abs(got.CenterEastNM-want.CenterEastNM) > 1e-6 ||
		math.Abs(got.CenterNorthNM-want.CenterNorthNM) > 1e-6 ||
		math.Abs(got.Scale-want.Scale) > 1e-9 {
		t.Fatalf("camera = %+v, want %+v", got, want)
	}
}

func TestTrackMapFollowToggleCenterZoomPanAndReset(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	snapshot := trackMapRegionalSnapshot(at)

	m := trackMapModel(t, snapshot, 120, 32)
	if m.mapFollow || m.mapFollowPaused {
		t.Fatal("follow must default off")
	}
	initialCamera := m.mapCamera
	initialScale := m.mapCamera.Scale
	centerEast, centerNorth := trackMapFollowProjected(t, m, snapshot)
	if math.Abs(centerEast-initialCamera.CenterEastNM) < 1e-3 && math.Abs(centerNorth-initialCamera.CenterNorthNM) < 1e-3 {
		t.Fatal("fixture aircraft unexpectedly already at route-fit center")
	}

	// f centers on the current aircraft and preserves zoom.
	m = apply(m, trackMapKey("f"))
	if !m.mapFollow || m.mapFollowPaused {
		t.Fatalf("f on flags follow=%v paused=%v", m.mapFollow, m.mapFollowPaused)
	}
	wantCamera := mapview.Camera{CenterEastNM: centerEast, CenterNorthNM: centerNorth, Scale: initialScale}
	assertTrackMapCameraNear(t, m.mapCamera, wantCamera)
	if !m.mapCameraReady || !m.mapCameraUser {
		t.Fatalf("f on camera flags ready=%v user=%v", m.mapCameraReady, m.mapCameraUser)
	}

	// Position updates recenter even while route/projection signature is unchanged.
	moved := cloneTrackMapSnapshot(snapshot)
	moved.CheckedAt = at.Add(10 * time.Second)
	moved.Aircraft[0].Latitude = ptr(58.1)
	moved.Aircraft[0].Longitude = ptr(16.2)
	moved.Aircraft[0].PositionUpdated = ptr(at.Add(9 * time.Second))
	moved.Aircraft[0].LastContact = ptr(at.Add(9 * time.Second))
	moveEast, moveNorth := trackMapFollowProjected(t, m, moved)
	m = apply(m, snapshotMsg(moved))
	if !m.mapFollow || m.mapFollowPaused {
		t.Fatalf("position update flags follow=%v paused=%v", m.mapFollow, m.mapFollowPaused)
	}
	assertTrackMapCameraNear(t, m.mapCamera, mapview.Camera{CenterEastNM: moveEast, CenterNorthNM: moveNorth, Scale: initialScale})

	// Zoom preserves follow and aircraft center, and clamps scale only.
	zoomedIn := apply(m, trackMapKey("+"))
	if !zoomedIn.mapFollow || zoomedIn.mapFollowPaused {
		t.Fatalf("zoom-in follow flags = %v/%v", zoomedIn.mapFollow, zoomedIn.mapFollowPaused)
	}
	if zoomedIn.mapCamera.Scale >= m.mapCamera.Scale {
		t.Fatalf("zoom in scale = %v, want < %v", zoomedIn.mapCamera.Scale, m.mapCamera.Scale)
	}
	assertTrackMapCameraNear(t, zoomedIn.mapCamera, mapview.Camera{CenterEastNM: moveEast, CenterNorthNM: moveNorth, Scale: zoomedIn.mapCamera.Scale})
	zoomedOut := apply(zoomedIn, trackMapKey("-"))
	if zooped := zoomedOut.mapCamera.Scale; math.Abs(zooped-initialScale) > 1e-9 {
		t.Fatalf("zoom out scale = %v, want %v", zooped, initialScale)
	}
	if !zoomedOut.mapFollow || zoomedOut.mapFollowPaused {
		t.Fatal("zoom-out lost follow state")
	}

	// Manual pan disables follow and preserves a user-adjusted view from the current camera.
	beforePan := zoomedIn.mapCamera
	panned := apply(zoomedIn, trackMapKey("l"))
	if panned.mapFollow || panned.mapFollowPaused {
		t.Fatalf("pan did not disable follow: follow=%v paused=%v", panned.mapFollow, panned.mapFollowPaused)
	}
	if !panned.mapCameraUser || panned.mapCamera.CenterEastNM <= beforePan.CenterEastNM ||
		math.Abs(panned.mapCamera.Scale-beforePan.Scale) > 1e-9 {
		t.Fatalf("pan from follow = %+v from %+v user=%v", panned.mapCamera, beforePan, panned.mapCameraUser)
	}

	// f off preserves current center/zoom without restoring route overview.
	followed := apply(m, trackMapKey("+"))
	beforeOff := followed.mapCamera
	off := apply(followed, trackMapKey("f"))
	if off.mapFollow || off.mapFollowPaused {
		t.Fatalf("f off flags follow=%v paused=%v", off.mapFollow, off.mapFollowPaused)
	}
	assertTrackMapCameraNear(t, off.mapCamera, beforeOff)
	if math.Abs(off.mapCamera.CenterEastNM-initialCamera.CenterEastNM) < 1e-3 &&
		math.Abs(off.mapCamera.CenterNorthNM-initialCamera.CenterNorthNM) < 1e-3 {
		t.Fatal("f off restored route overview instead of preserving camera")
	}

	// 0 disables follow/pause and restores the route auto-fit overview.
	reset := apply(followed, trackMapKey("0"))
	if reset.mapFollow || reset.mapFollowPaused || reset.mapCameraUser {
		t.Fatalf("0 reset flags follow=%v paused=%v user=%v", reset.mapFollow, reset.mapFollowPaused, reset.mapCameraUser)
	}
	expectedFit := trackMapModel(t, moved, 120, 32).mapCamera
	assertTrackMapCameraNear(t, reset.mapCamera, expectedFit)

	// f is a no-op in Track mode.
	track := newModel(snapshot, 30*time.Second)
	track = apply(track, tea.WindowSizeMsg{Width: 120, Height: 32})
	track = apply(track, snapshotMsg(snapshot))
	track = apply(track, trackMapKey("f"))
	if track.mapFollow || track.mapMode {
		t.Fatalf("f changed Track mode: follow=%v map=%v", track.mapFollow, track.mapMode)
	}
}

func TestTrackMapFollowModalToggleAndReplayState(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	snapshot := trackMapRegionalSnapshot(at)
	m := trackMapModel(t, snapshot, 120, 32)

	// Help and theme picker block f in Map mode.
	m = apply(m, trackMapKey("?"))
	m = apply(m, trackMapKey("f"))
	if m.mapFollow {
		t.Fatal("f acted while Help open")
	}
	m = apply(m, trackMapKey("esc"))
	m = apply(m, trackMapKey("T"))
	m = apply(m, trackMapKey("f"))
	if m.mapFollow {
		t.Fatal("f acted while theme picker open")
	}
	m = apply(m, trackMapKey("esc"))

	// m toggle preserves follow state and recenters when returning; zoom preserved.
	m = apply(m, trackMapKey("f"))
	m = apply(m, trackMapKey("+"))
	scale := m.mapCamera.Scale
	m = apply(m, trackMapKey("m"))
	if m.mapMode || !m.mapFollow {
		t.Fatalf("m off lost follow state: map=%v follow=%v", m.mapMode, m.mapFollow)
	}
	m = apply(m, trackMapKey("m"))
	if !m.mapMode || !m.mapFollow || m.mapFollowPaused {
		t.Fatalf("m on follow state = map:%v follow:%v paused:%v", m.mapMode, m.mapFollow, m.mapFollowPaused)
	}
	east, north := trackMapFollowProjected(t, m, snapshot)
	if math.Abs(m.mapCamera.CenterEastNM-east) > 1e-6 || math.Abs(m.mapCamera.CenterNorthNM-north) > 1e-6 ||
		math.Abs(m.mapCamera.Scale-scale) > 1e-9 {
		t.Fatalf("m-on camera = %+v, want center %v,%v scale %v", m.mapCamera, east, north, scale)
	}

	// Replay follow works without mutating snapshots.
	replay := newModel(flight.Snapshot{Query: snapshot.Query, Source: snapshot.Source}, 30*time.Second)
	replay.replay = true
	replay = apply(replay, tea.WindowSizeMsg{Width: 120, Height: 32})
	replay = apply(replay, snapshotMsg(snapshot))
	replay = apply(replay, trackMapKey("m"))
	replay = apply(replay, trackMapKey("f"))
	if !replay.mapMode || !replay.mapFollow || replay.mapFollowPaused {
		t.Fatalf("replay follow state = map:%v follow:%v paused:%v", replay.mapMode, replay.mapFollow, replay.mapFollowPaused)
	}
	before := cloneTrackMapSnapshot(snapshot)
	next := apply(replay, snapshotMsg(snapshot))
	if !reflect.DeepEqual(next.snapshot, before) {
		t.Fatal("follow mutated replay snapshot")
	}
}

func assertTrackMapFollowPaused(t *testing.T, m model, before mapview.Camera) {
	t.Helper()
	if !m.mapFollow || !m.mapFollowPaused {
		t.Fatalf("follow pause flags = follow:%v paused:%v", m.mapFollow, m.mapFollowPaused)
	}
	if m.mapCamera != before {
		t.Fatalf("paused camera changed: %+v -> %+v", before, m.mapCamera)
	}
	plain := ansi.Strip(m.View().Content)
	if strings.Count(plain, "FOLLOWING PAUSED") != 1 || strings.Count(plain, "FOLLOWING") != 1 {
		t.Fatalf("paused indicator count/status wrong:\n%s", plain)
	}
}

func assertTrackMapFollowResumed(t *testing.T, m model, snapshot flight.Snapshot, wantScale float64) {
	t.Helper()
	if !m.mapFollow || m.mapFollowPaused {
		t.Fatalf("follow resume flags = follow:%v paused:%v", m.mapFollow, m.mapFollowPaused)
	}
	east, north := trackMapFollowProjected(t, m, snapshot)
	assertTrackMapCameraNear(t, m.mapCamera, mapview.Camera{CenterEastNM: east, CenterNorthNM: north, Scale: wantScale})
	plain := ansi.Strip(m.View().Content)
	if strings.Count(plain, "FOLLOWING") != 1 || strings.Contains(plain, "FOLLOWING PAUSED") {
		t.Fatalf("active indicator wrong:\n%s", plain)
	}
}

func TestTrackMapFollowPauseResumeAndStaleHandling(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	snapshot := trackMapRegionalSnapshot(at)

	t.Run("missing position pauses, preserves camera, allows paused zoom and resumes", func(t *testing.T) {
		m := apply(trackMapModel(t, snapshot, 120, 32), trackMapKey("f"))
		m = apply(m, trackMapKey("+"))
		pausedCamera := m.mapCamera
		missing := cloneTrackMapSnapshot(snapshot)
		missing.Aircraft[0].Latitude, missing.Aircraft[0].Longitude = nil, nil
		m = apply(m, snapshotMsg(missing))
		assertTrackMapFollowPaused(t, m, pausedCamera)
		if m.state() == "STALE" {
			t.Fatal("missing-position fixture unexpectedly STALE")
		}
		zoomedPaused := apply(m, trackMapKey("+"))
		if !zoomedPaused.mapFollow || !zoomedPaused.mapFollowPaused {
			t.Fatal("zoom while paused lost follow/pause state")
		}
		if zoomedPaused.mapCamera.Scale >= pausedCamera.Scale ||
			math.Abs(zoomedPaused.mapCamera.CenterEastNM-pausedCamera.CenterEastNM) > 1e-9 ||
			math.Abs(zoomedPaused.mapCamera.CenterNorthNM-pausedCamera.CenterNorthNM) > 1e-9 {
			t.Fatalf("paused zoom camera = %+v, was %+v", zoomedPaused.mapCamera, pausedCamera)
		}
		resume := cloneTrackMapSnapshot(snapshot)
		resume.CheckedAt = at.Add(10 * time.Second)
		resume.Aircraft[0].Latitude = ptr(58.0)
		resume.Aircraft[0].Longitude = ptr(16.0)
		resume.Aircraft[0].PositionUpdated = ptr(at.Add(9 * time.Second))
		resume.Aircraft[0].LastContact = ptr(at.Add(9 * time.Second))
		zoomedPaused = apply(zoomedPaused, snapshotMsg(resume))
		assertTrackMapFollowResumed(t, zoomedPaused, resume, zoomedPaused.mapCamera.Scale)
		if zoomedPaused.mapCamera.Scale >= pausedCamera.Scale {
			t.Fatal("resume did not preserve zoom changed while paused")
		}
		if math.Abs(zoomedPaused.mapCamera.CenterEastNM-pausedCamera.CenterEastNM) < 1e-6 &&
			math.Abs(zoomedPaused.mapCamera.CenterNorthNM-pausedCamera.CenterNorthNM) < 1e-6 {
			t.Fatal("resume did not recenter on moved aircraft")
		}
	})

	t.Run("panning while paused disables follow", func(t *testing.T) {
		m := apply(trackMapModel(t, snapshot, 120, 32), trackMapKey("f"))
		retained := cloneTrackMapSnapshot(snapshot)
		retained.Aircraft, retained.LastObserved = nil, retained.Aircraft
		m = apply(m, snapshotMsg(retained))
		if !m.mapFollow || !m.mapFollowPaused {
			t.Fatal("retained snapshot did not pause follow")
		}
		before := m.mapCamera
		panned := apply(m, trackMapKey("l"))
		if panned.mapFollow || panned.mapFollowPaused {
			t.Fatalf("pan while paused did not disable follow: %v/%v", panned.mapFollow, panned.mapFollowPaused)
		}
		if !panned.mapCameraUser || panned.mapCamera.CenterEastNM <= before.CenterEastNM ||
			math.Abs(panned.mapCamera.Scale-before.Scale) > 1e-9 {
			t.Fatalf("pan while paused camera = %+v from %+v user=%v", panned.mapCamera, before, panned.mapCameraUser)
		}
	})

	t.Run("f off while paused preserves camera and clears paused status", func(t *testing.T) {
		m := apply(trackMapModel(t, snapshot, 120, 32), trackMapKey("f"))
		retained := cloneTrackMapSnapshot(snapshot)
		retained.Aircraft, retained.LastObserved = nil, retained.Aircraft
		m = apply(m, snapshotMsg(retained))
		before := m.mapCamera
		m = apply(m, trackMapKey("f"))
		if m.mapFollow || m.mapFollowPaused {
			t.Fatalf("f off while paused flags = %v/%v", m.mapFollow, m.mapFollowPaused)
		}
		if m.mapCamera != before {
			t.Fatalf("f off while paused changed camera: %+v -> %+v", before, m.mapCamera)
		}
		if plain := ansi.Strip(m.View().Content); strings.Contains(plain, "FOLLOWING") || !strings.Contains(plain, "[f] Follow") {
			t.Fatalf("f off while paused indicator/footer wrong:\n%s", plain)
		}
	})

	pauseSnapshots := []struct {
		name   string
		mutate func(flight.Snapshot) flight.Snapshot
	}{
		{
			name: "retained-only",
			mutate: func(s flight.Snapshot) flight.Snapshot {
				s.Aircraft, s.LastObserved = nil, s.Aircraft
				return s
			},
		},
		{
			name: "ambiguous multiple",
			mutate: func(s flight.Snapshot) flight.Snapshot {
				second := s.Aircraft[0]
				second.Hex, second.Callsign = "abc999", "SAS999"
				s.Aircraft = append(s.Aircraft, second)
				return s
			},
		},
		{
			name: "invalid coordinates",
			mutate: func(s flight.Snapshot) flight.Snapshot {
				s.Aircraft[0].Latitude = ptr(95.0)
				s.Aircraft[0].Longitude = ptr(200.0)
				return s
			},
		},
	}
	for _, tc := range pauseSnapshots {
		t.Run(tc.name+" pause and restore", func(t *testing.T) {
			m := apply(trackMapModel(t, snapshot, 120, 32), trackMapKey("f"))
			before := m.mapCamera
			paused := tc.mutate(cloneTrackMapSnapshot(snapshot))
			m = apply(m, snapshotMsg(paused))
			assertTrackMapFollowPaused(t, m, before)
			m = apply(m, snapshotMsg(snapshot))
			assertTrackMapFollowResumed(t, m, snapshot, before.Scale)
		})
	}

	t.Run("projection-unsafe near antipode pauses and resumes", func(t *testing.T) {
		routeSnap := trackMapRegionalSnapshot(at)
		routeSnap.Route.Origin = trackMapAirport("ORI", "Origin", 0, 0)
		routeSnap.Route.Destination = trackMapAirport("DST", "Destination", 0, 1)
		routeSnap.Destination = &flight.Destination{Airport: routeSnap.Route.Destination, Source: "adsbdb"}
		routeSnap.Aircraft[0].Latitude = ptr(0.0)
		routeSnap.Aircraft[0].Longitude = ptr(0.5)
		m := apply(trackMapModel(t, routeSnap, 120, 32), trackMapKey("f"))
		if !m.mapFollow || m.mapFollowPaused {
			t.Fatalf("near-antipode start follow = %v/%v", m.mapFollow, m.mapFollowPaused)
		}
		before := m.mapCamera
		unsafe := cloneTrackMapSnapshot(routeSnap)
		unsafe.Aircraft[0].Latitude = ptr(0.0)
		unsafe.Aircraft[0].Longitude = ptr(180.0)
		m = apply(m, snapshotMsg(unsafe))
		assertTrackMapFollowPaused(t, m, before)
		restored := cloneTrackMapSnapshot(routeSnap)
		restored.Aircraft[0].Latitude = ptr(0.0)
		restored.Aircraft[0].Longitude = ptr(0.2)
		m = apply(m, snapshotMsg(restored))
		assertTrackMapFollowResumed(t, m, restored, before.Scale)
	})

	t.Run("STALE state pauses without reset; fresh snapshot resumes preserving paused zoom", func(t *testing.T) {
		m := apply(trackMapModel(t, snapshot, 120, 32), trackMapKey("f"))
		m = apply(m, trackMapKey("+"))
		before := m.mapCamera
		m = apply(m, tickMsg(at.Add(100*time.Second)))
		if m.state() != "STALE" {
			t.Fatalf("state = %q, want STALE", m.state())
		}
		assertTrackMapFollowPaused(t, m, before)
		zoomed := apply(m, trackMapKey("+"))
		pausedScale := zoomed.mapCamera.Scale
		if !zoomed.mapFollow || !zoomed.mapFollowPaused || pausedScale >= before.Scale {
			t.Fatalf("paused stale zoom = %+v flags %v/%v", zoomed.mapCamera, zoomed.mapFollow, zoomed.mapFollowPaused)
		}
		fresh := cloneTrackMapSnapshot(snapshot)
		fresh.CheckedAt = at.Add(100 * time.Second)
		fresh.Aircraft[0].Latitude = ptr(58.3)
		fresh.Aircraft[0].Longitude = ptr(16.0)
		fresh.Aircraft[0].PositionUpdated = ptr(at.Add(99 * time.Second))
		fresh.Aircraft[0].LastContact = ptr(at.Add(99 * time.Second))
		zoomed = apply(zoomed, snapshotMsg(fresh))
		assertTrackMapFollowResumed(t, zoomed, fresh, pausedScale)
	})

	t.Run("stale matched Swedavia alone does not pause follow", func(t *testing.T) {
		matched := matchedResolutionSnapshot(at)
		m := apply(trackMapModel(t, matched, 120, 32), trackMapKey("f"))
		if !m.mapFollow || m.mapFollowPaused {
			t.Fatalf("matched follow start = %v/%v", m.mapFollow, m.mapFollowPaused)
		}
		m = apply(m, trackMapKey("+"))
		scale := m.mapCamera.Scale
		staleRoute := cloneTrackMapSnapshot(matched)
		staleRoute.AirportReport.Stale = true
		m = apply(m, snapshotMsg(staleRoute))
		if m.state() == "STALE" {
			t.Fatal("stale airport route alone made overall state STALE")
		}
		if !m.mapFollow || m.mapFollowPaused {
			t.Fatalf("stale matched route paused follow: follow=%v paused=%v", m.mapFollow, m.mapFollowPaused)
		}
		east, north := trackMapFollowProjected(t, m, staleRoute)
		if math.Abs(m.mapCamera.CenterEastNM-east) > 1e-6 || math.Abs(m.mapCamera.CenterNorthNM-north) > 1e-6 {
			t.Fatalf("stale matched route did not recenter relative to new projection: camera=%+v want %v,%v", m.mapCamera, east, north)
		}
		if m.mapCamera.Scale > scale*trackMapMaxZoomOut+1e-9 || m.mapCamera.Scale < scale/trackMapMaxZoomIn-1e-9 {
			t.Fatalf("stale matched route lost zoom unexpectedly: %v from %v", m.mapCamera.Scale, scale)
		}
	})

	t.Run("unavailable scene pauses and resumes; starting follow while unavailable resumes later", func(t *testing.T) {
		unavailable := flight.Snapshot{CheckedAt: at, Status: "not_visible", Source: "ADSB.fi"}
		m := apply(trackMapModel(t, unavailable, 120, 32), trackMapKey("f"))
		if !m.mapFollow || !m.mapFollowPaused {
			t.Fatalf("unavailable start follow = %v/%v", m.mapFollow, m.mapFollowPaused)
		}
		if cam := m.mapCamera; cam != (mapview.Camera{}) {
			t.Fatalf("unavailable start follow camera = %+v, want zero", cam)
		}
		m = apply(m, snapshotMsg(snapshot))
		fitScale := trackMapModel(t, snapshot, 120, 32).mapCamera.Scale
		assertTrackMapFollowResumed(t, m, snapshot, fitScale)

		// Live follow pauses when the scene becomes unavailable and keeps camera.
		before := m.mapCamera
		m = apply(m, snapshotMsg(unavailable))
		assertTrackMapFollowPaused(t, m, before)
		if plain := ansi.Strip(m.View().Content); !strings.Contains(plain, "Map unavailable") {
			t.Fatalf("unavailable follow view lost placeholder:\n%s", plain)
		}
		m = apply(m, snapshotMsg(snapshot))
		assertTrackMapFollowResumed(t, m, snapshot, before.Scale)
	})
}

func TestTrackMapFollowRouteResizeIndicatorsAndHelp(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	snapshot := trackMapRegionalSnapshot(at)

	t.Run("route override recenters and preserves follow and zoom", func(t *testing.T) {
		m := apply(trackMapModel(t, snapshot, 120, 32), trackMapKey("f"))
		m = apply(m, trackMapKey("+"))
		oldScale := m.mapCamera.Scale
		override := cloneTrackMapSnapshot(snapshot)
		override.Destination = &flight.Destination{Airport: trackMapAirport("ALC", "Alicante Airport", 38.2822, -0.5582), Source: "user_override"}
		m = apply(m, snapshotMsg(override))
		if !m.mapFollow || m.mapFollowPaused {
			t.Fatalf("override lost follow state: %v/%v", m.mapFollow, m.mapFollowPaused)
		}
		layout, bodyHeight := m.trackMapLayoutInfo()
		fit := trackmap.BuildScene(override, layout.paneViewport, mapview.Camera{}, m.trackMapBuildOptions(bodyHeight))
		east, north := trackMapFollowProjected(t, m, override)
		wantScale := oldScale
		if wantScale < fit.Camera.Scale/trackMapMaxZoomIn {
			wantScale = fit.Camera.Scale / trackMapMaxZoomIn
		} else if wantScale > fit.Camera.Scale*trackMapMaxZoomOut {
			wantScale = fit.Camera.Scale * trackMapMaxZoomOut
		}
		assertTrackMapCameraNear(t, m.mapCamera, mapview.Camera{CenterEastNM: east, CenterNorthNM: north, Scale: wantScale})
	})

	t.Run("route override while paused preserves camera and resumes with new projection", func(t *testing.T) {
		m := apply(trackMapModel(t, snapshot, 120, 32), trackMapKey("f"))
		m = apply(m, trackMapKey("+"))
		missing := cloneTrackMapSnapshot(snapshot)
		missing.Aircraft[0].Latitude, missing.Aircraft[0].Longitude = nil, nil
		m = apply(m, snapshotMsg(missing))
		before := m.mapCamera
		overridePaused := cloneTrackMapSnapshot(missing)
		overridePaused.Destination = &flight.Destination{Airport: trackMapAirport("ALC", "Alicante Airport", 38.2822, -0.5582), Source: "user_override"}
		m = apply(m, snapshotMsg(overridePaused))
		if !m.mapFollow || !m.mapFollowPaused || m.mapCamera != before {
			t.Fatalf("override while paused changed camera/state: camera %+v -> %+v follow=%v paused=%v", before, m.mapCamera, m.mapFollow, m.mapFollowPaused)
		}
		resumed := cloneTrackMapSnapshot(overridePaused)
		resumed.Aircraft[0].Latitude, resumed.Aircraft[0].Longitude = snapshot.Aircraft[0].Latitude, snapshot.Aircraft[0].Longitude
		scale := m.mapCamera.Scale
		m = apply(m, snapshotMsg(resumed))
		assertTrackMapFollowResumed(t, m, resumed, m.mapCamera.Scale)
		if m.mapCamera.Scale > scale+1e-12 {
			t.Fatalf("resume while paused increased zoom: %v > %v", m.mapCamera.Scale, scale)
		}
	})

	t.Run("resize and airport names preserve follow and recenter safely", func(t *testing.T) {
		m := apply(trackMapModel(t, snapshot, 120, 32), trackMapKey("f"))
		m = apply(m, trackMapKey("+"))
		scale := m.mapCamera.Scale
		m = apply(m, tea.WindowSizeMsg{Width: 80, Height: 24})
		if !m.mapFollow || m.mapFollowPaused {
			t.Fatalf("resize lost follow state: %v/%v", m.mapFollow, m.mapFollowPaused)
		}
		east, north := trackMapFollowProjected(t, m, snapshot)
		layout, bodyHeight := m.trackMapLayoutInfo()
		fit := trackmap.BuildScene(snapshot, layout.paneViewport, mapview.Camera{}, m.trackMapBuildOptions(bodyHeight))
		wantScale := scale
		if wantScale < fit.Camera.Scale/trackMapMaxZoomIn {
			wantScale = fit.Camera.Scale / trackMapMaxZoomIn
		} else if wantScale > fit.Camera.Scale*trackMapMaxZoomOut {
			wantScale = fit.Camera.Scale * trackMapMaxZoomOut
		}
		assertTrackMapCameraNear(t, m.mapCamera, mapview.Camera{CenterEastNM: east, CenterNorthNM: north, Scale: wantScale})
		nameScale := m.mapCamera.Scale
		m = apply(m, trackMapKey("a"))
		if !m.showAirportNames || !m.mapFollow || m.mapFollowPaused {
			t.Fatalf("airport names lost follow state: names=%v follow=%v/%v", m.showAirportNames, m.mapFollow, m.mapFollowPaused)
		}
		east, north = trackMapFollowProjected(t, m, snapshot)
		if math.Abs(m.mapCamera.CenterEastNM-east) > 1e-6 || math.Abs(m.mapCamera.CenterNorthNM-north) > 1e-6 {
			t.Fatalf("airport names resize lost follow center: %+v want %v,%v", m.mapCamera, east, north)
		}
		if m.mapCamera.Scale > nameScale+1e-9 && m.mapCamera.Scale > fit.Camera.Scale*trackMapMaxZoomOut {
			t.Fatalf("airport names resize invalid zoom: %v", m.mapCamera.Scale)
		}
	})

	t.Run("indicators wide narrow compact zero-strip and unavailable", func(t *testing.T) {
		wide := apply(trackMapModel(t, snapshot, 120, 32), trackMapKey("f"))
		_, _, _, sidebarText, _ := trackMapRegions(t, wide)
		if !strings.Contains(sidebarText, "FOLLOWING") || strings.Count(sidebarText, "FOLLOWING") != 1 {
			t.Fatalf("wide sidebar indicator = %q", sidebarText)
		}
		if !strings.Contains(sidebarText, trackMapRouteNote) {
			t.Fatalf("wide sidebar lost route note while following: %q", sidebarText)
		}
		widePlain := ansi.Strip(wide.View().Content)
		if strings.Count(widePlain, "FOLLOWING") != 1 {
			t.Fatalf("wide view duplicated/missed FOLLOWING:\n%s", widePlain)
		}
		widePaused := apply(wide, tickMsg(at.Add(100*time.Second)))
		widePausedPlain := ansi.Strip(widePaused.View().Content)
		if strings.Count(widePausedPlain, "FOLLOWING PAUSED") != 1 || strings.Count(widePausedPlain, "FOLLOWING") != 1 {
			t.Fatalf("wide paused indicator wrong:\n%s", widePausedPlain)
		}

		for _, size := range []struct{ width, height int }{{80, 24}, {60, 18}} {
			narrow := apply(trackMapModel(t, snapshot, size.width, size.height), trackMapKey("f"))
			layout, _, mapText, _, stripText := trackMapRegions(t, narrow)
			if layout.wide || layout.stripHeight == 0 {
				t.Fatalf("narrow layout unexpected at %dx%d: %+v", size.width, size.height, layout)
			}
			if !strings.Contains(stripText, "FOLLOWING") || strings.Count(stripText, "FOLLOWING") != 1 ||
				strings.Contains(mapText, "FOLLOWING") {
				t.Fatalf("narrow %dx%d indicator strip=%q map=%q", size.width, size.height, stripText, mapText)
			}
			narrowPaused := apply(narrow, tickMsg(at.Add(100*time.Second)))
			_, _, mapText, _, stripText = trackMapRegions(t, narrowPaused)
			if !strings.Contains(stripText, "FOLLOWING PAUSED") || strings.Count(stripText, "FOLLOWING") != 1 ||
				strings.Contains(mapText, "FOLLOWING") {
				t.Fatalf("narrow paused %dx%d indicator strip=%q map=%q", size.width, size.height, stripText, mapText)
			}
		}

		// Warning scenes keep warnings and the follow indicator on compact strips.
		missingRoute := cloneTrackMapSnapshot(snapshot)
		missingRoute.Route, missingRoute.Destination = nil, nil
		warnFollow := apply(trackMapModel(t, missingRoute, 60, 18), trackMapKey("f"))
		_, scene, mapText, _, stripText := trackMapRegions(t, warnFollow)
		if len(scene.Messages) == 0 || !strings.Contains(stripText, "FOLLOWING") || strings.Contains(mapText, "FOLLOWING") {
			t.Fatalf("warning follow strip=%q map=%q messages=%v", stripText, mapText, scene.Messages)
		}
		for _, message := range scene.Messages {
			count := strings.Count(mapText, message) + strings.Count(stripText, message)
			if count != 1 {
				t.Fatalf("warning follow message %q count=%d strip=%q map=%q", message, count, stripText, mapText)
			}
		}

		zeroStrip := apply(trackMapModel(t, snapshot, 38, 12), trackMapKey("f"))
		layout, _, mapText, _, stripText := trackMapRegions(t, zeroStrip)
		if layout.stripHeight != 0 || !strings.Contains(mapText, "FOLLOWING") || strings.Contains(stripText, "FOLLOWING") ||
			strings.Count(mapText, "FOLLOWING") != 1 {
			t.Fatalf("zero-strip follow indicator map=%q strip=%q layout=%+v", mapText, stripText, layout)
		}

		unavailable := flight.Snapshot{CheckedAt: at, Status: "not_visible", Source: "ADSB.fi"}
		unavailableFollow := apply(trackMapModel(t, unavailable, 38, 12), trackMapKey("f"))
		layout, scene, mapText, sidebarText, stripText = trackMapRegions(t, unavailableFollow)
		if layout.stripHeight != 0 || !strings.Contains(mapText, "FOLLOWING PAUSED") ||
			strings.Count(mapText, "FOLLOWING") != 1 || strings.Contains(sidebarText, "FOLLOWING") ||
			strings.Contains(stripText, "FOLLOWING") {
			t.Fatalf("zero-strip unavailable pause indicator map=%q sidebar=%q strip=%q", mapText, sidebarText, stripText)
		}
		for _, message := range scene.Messages {
			if strings.Count(mapText, message) != 1 {
				t.Fatalf("unavailable follow lost/duplicated %q: %q", message, mapText)
			}
		}
	})

	t.Run("100x24 wide follow indicator keeps warnings", func(t *testing.T) {
		unavailable := flight.Snapshot{CheckedAt: at, Status: "not_visible", Source: "ADSB.fi"}
		m := apply(trackMapModel(t, unavailable, 100, 24), trackMapKey("f"))
		layout, scene, mapText, sidebarText, stripText := trackMapRegions(t, m)
		if !layout.wide || layout.stripHeight != 0 {
			t.Fatalf("100x24 layout = %+v", layout)
		}
		if strings.Count(sidebarText, "FOLLOWING PAUSED") != 1 || strings.Count(sidebarText, "FOLLOWING") != 1 {
			t.Fatalf("100x24 sidebar indicator = %q", sidebarText)
		}
		for _, message := range scene.Messages {
			count := strings.Count(mapText, message) + strings.Count(sidebarText, message) + strings.Count(stripText, message)
			if count != 1 {
				t.Fatalf("100x24 follow warning %q count=%d sidebar=%q map=%q", message, count, sidebarText, mapText)
			}
		}
	})

	t.Run("NO_COLOR preserves follow indicator without color SGR leaks", func(t *testing.T) {
		t.Setenv("TERM", "xterm-256color")
		t.Setenv("COLORTERM", "truecolor")
		t.Setenv("TTY_FORCE", "1")
		t.Setenv("CLICOLOR_FORCE", "1")
		t.Setenv("CLICOLOR", "")
		m := apply(trackMapModel(t, snapshot, 120, 32), trackMapKey("f"))
		raw := m.View().Content
		t.Setenv("NO_COLOR", "")
		control := airportRenderThroughColorProfile(t, raw)
		colors := airportSGRColors(control)
		if !colors.foreground {
			t.Fatal("follow Map control lacks foreground")
		}
		t.Setenv("NO_COLOR", "1")
		noColor := airportRenderThroughColorProfile(t, raw)
		airportAssertNoColorSGR(t, "track map follow", noColor)
		plain := ansi.Strip(noColor)
		if strings.Count(plain, "FOLLOWING") != 1 {
			t.Fatalf("NO_COLOR follow indicator wrong:\n%s", plain)
		}
	})

	t.Run("Help and footer discoverability for f", func(t *testing.T) {
		m := trackMapModel(t, snapshot, 120, 32)
		mapHelp := ansi.Strip(m.help(500))
		for _, want := range []string{"[f] Follow aircraft", "keep zoom", "pauses if current position unavailable or STALE", "pan or 0 exits"} {
			if !strings.Contains(mapHelp, want) {
				t.Fatalf("Map help missing follow wording %q", want)
			}
		}
		track := apply(m, trackMapKey("m"))
		trackHelp := ansi.Strip(track.help(500))
		for _, want := range []string{"[f] Follow aircraft", "preserves zoom", "pauses when the current position is unavailable or the track is STALE", "pan or 0 exits follow"} {
			if !strings.Contains(trackHelp, want) {
				t.Fatalf("Track help missing follow wording %q", want)
			}
		}
		if footer := ansi.Strip(m.View().Content); !strings.Contains(footer, "[f] Follow") || !strings.Contains(footer, "[m] Track") {
			t.Fatalf("default Map footer missing follow/track hints:\n%s", footer)
		}
		active := apply(m, trackMapKey("f"))
		if footer := ansi.Strip(active.View().Content); !strings.Contains(footer, "[f] Following") {
			t.Fatalf("active follow footer missing hint:\n%s", footer)
		}
		// At 100 columns the active footer still fits the Following wording.
		active100 := apply(trackMapModel(t, snapshot, 100, 24), trackMapKey("f"))
		if footer := ansi.Strip(active100.View().Content); !strings.Contains(footer, "[f] Following") {
			t.Fatalf("100-col active follow footer missing hint:\n%s", footer)
		}
		paused := apply(active, tickMsg(at.Add(100*time.Second)))
		if footer := ansi.Strip(paused.View().Content); !strings.Contains(footer, "[f] Paused") {
			t.Fatalf("paused follow footer missing hint:\n%s", footer)
		}
		if trackFooter := ansi.Strip(track.View().Content); strings.Contains(trackFooter, "[f]") {
			t.Fatalf("Track footer unexpectedly rendered follow hint:\n%s", trackFooter)
		}
	})
}

func TestTrackMapRecordedReplaySnapshotsUnchanged(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	first := trackMapRegionalSnapshot(at)
	first.Destination = &flight.Destination{Airport: trackMapAirport("ALC", "Alicante Airport", 38.2822, -0.5582), Source: "user_override"}
	second := trackMapRegionalSnapshot(at.Add(10 * time.Second))
	second.Aircraft, second.LastObserved = nil, second.Aircraft
	path := filepath.Join(t.TempDir(), "track.ndjson")
	writer, err := recording.CreateTrack(path, recording.TrackMetadata{
		Provider: "ADSB.fi", Interval: 10 * time.Second, Query: first.Query, Callsign: first.Callsign,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, snapshot := range []flight.Snapshot{first, second} {
		if err := writer.Write(snapshot); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	reader, err := recording.OpenTrack(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()

	m := newModel(flight.Snapshot{Query: first.Query, Source: "ADSB.fi"}, 10*time.Second)
	m.replay = true
	m = apply(m, tea.WindowSizeMsg{Width: 120, Height: 32})
	m = apply(m, trackMapKey("m"))
	for index, wantRetained := range []bool{false, true} {
		snapshot, err := reader.Next()
		if err != nil {
			t.Fatalf("replay snapshot %d: %v", index, err)
		}
		before := snapshot
		m = apply(m, snapshotMsg(snapshot))
		if !reflect.DeepEqual(snapshot, before) {
			t.Fatalf("replay snapshot %d mutated by Map mode", index)
		}
		if !m.mapMode || !m.mapCameraReady {
			t.Fatalf("replay snapshot %d lost Map mode/camera", index)
		}
		plain := normalizedPlain(m.View().Content)
		if !strings.Contains(plain, "REPLAY") {
			t.Fatalf("replay snapshot %d lost REPLAY badge", index)
		}
		if strings.ContainsRune(plain, '⊕') {
			t.Fatalf("replay snapshot %d rendered crosshair", index)
		}
		if index == 0 {
			if !strings.Contains(plain, "ALC") || !strings.Contains(plain, "override") {
				t.Fatalf("replay override destination missing in Map/Track header:\n%s", ansi.Strip(m.View().Content))
			}
			if !strings.Contains(trackMapSidebarText(m), "REPORTED TRACK") {
				t.Fatalf("replay current aircraft track status missing")
			}
		}
		if index == 1 {
			if !strings.Contains(trackMapSidebarText(m), "retained · NOT CURRENT") ||
				!strings.Contains(trackMapSidebarText(m), "retained aircraft observation is not current") {
				t.Fatalf("replay retained state missing: %s", trackMapSidebarText(m))
			}
			if wantRetained != true {
				t.Fatal("unreachable")
			}
		}
	}
}

func TestTrackMapWarningStatusSpansPreserveWordTones(t *testing.T) {
	messages := []string{
		"route unavailable: no route endpoints",
		"no route endpoints available; using neutral 50 nm local extent around aircraft",
	}
	for _, status := range []string{"FOLLOWING", "FOLLOWING PAUSED"} {
		for _, width := range []int{36, 58, 78} {
			lines := trackMapWarningStatusSpans(width, messages, status)
			if len(lines) == 0 {
				t.Fatalf("status %q width %d produced no spans", status, width)
			}
			var texts []string
			following, paused := false, false
			for _, line := range lines {
				var lineText strings.Builder
				for _, span := range line {
					if ansiWidth(span.text) > width {
						t.Fatalf("status %q width %d span too wide: %q", status, width, span.text)
					}
					lineText.WriteString(span.text)
					switch {
					case strings.Contains(span.text, "FOLLOWING"):
						following = true
						if span.tone != toneSubtle {
							t.Fatalf("status %q width %d FOLLOWING tone = %v, want subtle: %+v", status, width, span.tone, span)
						}
					case strings.Contains(span.text, "PAUSED"):
						paused = true
						if span.tone != toneSubtle {
							t.Fatalf("status %q width %d PAUSED tone = %v, want subtle: %+v", status, width, span.tone, span)
						}
					case strings.Contains(span.text, "route") || strings.Contains(span.text, "aircraft"):
						if span.tone != toneWarn {
							t.Fatalf("status %q width %d warning span tone = %v, want warn: %+v", status, width, span.tone, span)
						}
					}
				}
				if got := ansiWidth(lineText.String()); got > width {
					t.Fatalf("status %q width %d line width = %d: %q", status, width, got, lineText.String())
				}
				texts = append(texts, lineText.String())
			}
			if !following || (strings.Contains(status, "PAUSED") && !paused) {
				t.Fatalf("status %q width %d missing status spans: following=%v paused=%v lines=%q", status, width, following, paused, texts)
			}
			want := strings.Join(strings.Fields(strings.Join(messages, "; ")+"; "+status), " ")
			got := strings.Join(strings.Fields(strings.Join(texts, " ")), " ")
			if got != want {
				t.Fatalf("status %q width %d text = %q, want %q", status, width, got, want)
			}
		}
	}
	only := trackMapWarningStatusSpans(36, nil, "FOLLOWING PAUSED")
	if len(only) == 0 {
		t.Fatal("status-only spans empty")
	}
	for _, line := range only {
		for _, span := range line {
			if span.tone != toneSubtle {
				t.Fatalf("status-only span tone = %v, want subtle: %+v", span.tone, span)
			}
		}
	}
}

func TestTrackMapStripAndOverlayWarningFollowSuffixStyling(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("COLORTERM", "truecolor")
	t.Setenv("TTY_FORCE", "1")
	t.Setenv("CLICOLOR_FORCE", "1")
	t.Setenv("CLICOLOR", "")
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	snapshot := trackMapRegionalSnapshot(at)
	snapshot.Route, snapshot.Destination = nil, nil
	p := newPaletteFor(Theme{id: "nord"})
	build := func(width, height int) model {
		m := newModelWithPalette(snapshot, 30*time.Second, p)
		m = apply(m, tea.WindowSizeMsg{Width: width, Height: height})
		m = apply(m, snapshotMsg(snapshot))
		m = apply(m, trackMapKey("m"))
		return apply(m, trackMapKey("f"))
	}
	checkStyledLine := func(label string, lines []string, status string) {
		t.Helper()
		matched := false
		for _, raw := range lines {
			plain := ansi.Strip(raw)
			if !strings.Contains(plain, status) {
				continue
			}
			matched = true
			if !strings.Contains(plain, "aircraft;") && !strings.Contains(plain, "route") {
				t.Fatalf("%s line %q did not include warning text with status", label, plain)
			}
			if !strings.Contains(raw, sgrColor("38", p.tokens.warn)) {
				t.Fatalf("%s line lost warning tone: %q", label, raw)
			}
			if !strings.Contains(raw, sgrColor("38", p.tokens.subtle)) {
				t.Fatalf("%s line rendered status without subtle tone: %q", label, raw)
			}
			break
		}
		if !matched {
			t.Fatalf("%s lines missing status line %q:\n%q", label, status, lines)
		}
	}

	active := build(60, 18)
	layout, scene, _ := trackMapSceneForTest(t, active)
	strip := active.trackMapStripLines(layout.bodyWidth, layout.stripHeight, scene)
	checkStyledLine("compact active strip", strip, "FOLLOWING")

	paused := apply(active, tickMsg(at.Add(100*time.Second)))
	layout, scene, _ = trackMapSceneForTest(t, paused)
	strip = paused.trackMapStripLines(layout.bodyWidth, layout.stripHeight, scene)
	checkStyledLine("compact paused strip", strip, "FOLLOWING PAUSED")

	overlay := build(38, 12)
	layout, scene, _ = trackMapSceneForTest(t, overlay)
	mapLines := overlay.trackMapColumnLines(layout, scene)
	checkStyledLine("zero-strip active overlay", mapLines, "FOLLOWING")
}
