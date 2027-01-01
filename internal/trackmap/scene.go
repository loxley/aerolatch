package trackmap

import (
	"fmt"

	"aerolatch/internal/flight"
	"aerolatch/internal/geo"
	"aerolatch/internal/mapview"
)

// BuildOptions controls optional Track Map adapter inputs.
type BuildOptions struct {
	// RouteSampleStepNM bounds great-circle route sample spacing. A zero or
	// invalid value uses geo.DefaultRouteSampleStepNM.
	RouteSampleStepNM float64
	// LocalExtentNM is the neutral local framing radius when no route is
	// available. A zero or invalid value uses DefaultLocalExtentNM (50 nm).
	LocalExtentNM float64
	// Stale supplies the caller's overall freshness state. When true, matched
	// Swedavia airport route/report data is inactive, matching Track's STALE
	// behavior; the adapter never reads a clock itself.
	Stale bool
	// ScaleBodyHeight supplies the map layout body height used for scale
	// visibility. Zero or invalid values fall back to viewport.Height.
	ScaleBodyHeight int
	// CellAspect supplies the terminal cell height/width ratio used for map
	// fitting and exact/approximate scale classification. Zero or invalid
	// values use mapview.DefaultCellAspect.
	CellAspect float64
}

// AircraftStatus describes the authoritative unique-aircraft match state.
type AircraftStatus string

const (
	AircraftNone     AircraftStatus = "none"
	AircraftCurrent  AircraftStatus = "current"
	AircraftRetained AircraftStatus = "retained"
	AircraftMultiple AircraftStatus = "multiple"
)

// AircraftState reports the resolved unique aircraft and whether its map
// marker was included in the scene.
type AircraftState struct {
	Status         AircraftStatus
	Present        bool
	Current        bool
	Retained       bool
	HasPosition    bool
	PositionSafe   bool
	Included       bool
	TrackAvailable bool
	MissingReason  string
	Aircraft       flight.Aircraft
}

// ScaleState exposes Phase 3A exact/approximate scale metadata for Phase 3C.
type ScaleState struct {
	Available bool
	Bar       mapview.ScaleBar
	Wording   string
	Help      string
}

// Scene is the pure Track Map scene adapter result.
type Scene struct {
	SceneOptions      mapview.SceneOptions
	OriginLat         float64
	OriginLon         float64
	Camera            mapview.Camera
	Viewport          mapview.Viewport
	Available         bool
	Route             RouteState
	RouteAvailable    bool
	Aircraft          AircraftState
	AircraftAvailable bool
	AircraftRetained  bool
	Focus             FocusState
	Scale             ScaleState
	RouteKey          string
	Messages          []string
}

func resolveAircraft(snapshot flight.Snapshot) (AircraftState, []string) {
	state := AircraftState{Status: AircraftNone}
	var messages []string
	switch {
	case len(snapshot.Aircraft) > 1:
		state.Status = AircraftMultiple
		state.MissingReason = fmt.Sprintf("%d aircraft matches; no unique aircraft", len(snapshot.Aircraft))
		return state, []string{state.MissingReason}
	case len(snapshot.Aircraft) == 0 && len(snapshot.LastObserved) > 1:
		state.Status = AircraftMultiple
		state.MissingReason = fmt.Sprintf("%d retained aircraft matches; no unique aircraft", len(snapshot.LastObserved))
		return state, []string{state.MissingReason}
	}
	aircraft, retained := snapshot.UniqueAircraft()
	if aircraft == nil {
		state.MissingReason = "no unique aircraft"
		return state, []string{state.MissingReason}
	}
	state.Present = true
	state.Retained = retained
	state.Current = !retained
	if retained {
		state.Status = AircraftRetained
		messages = append(messages, "retained aircraft observation is not current")
	} else {
		state.Status = AircraftCurrent
	}
	state.Aircraft = *aircraft
	if geo.ValidCoordinates(aircraft.Latitude, aircraft.Longitude) {
		state.HasPosition = true
	} else {
		state.HasPosition = false
		state.MissingReason = "aircraft position unavailable"
		messages = append(messages, state.MissingReason)
	}
	return state, messages
}

func aircraftLabel(a flight.Aircraft, snapshot flight.Snapshot) string {
	for _, candidate := range []string{a.Callsign, a.Registration, a.Hex, snapshot.Callsign, snapshot.Query} {
		if value := cleanEndpointText(candidate); value != "" {
			return value
		}
	}
	return ""
}

func aircraftHex(a flight.Aircraft, snapshot flight.Snapshot) string {
	if value := cleanEndpointText(a.Hex); value != "" {
		return value
	}
	if snapshot.Tracking != nil {
		return cleanEndpointText(snapshot.Tracking.LockedHex)
	}
	return ""
}

func mapAircraftOverlay(a flight.Aircraft, snapshot flight.Snapshot, coordinate coordinate, retained bool) (mapview.Aircraft, bool) {
	trackAvailable := false
	var track *float64
	if a.Track != nil && finiteFloat(*a.Track) && *a.Track >= 0 && *a.Track <= 360 {
		value := *a.Track
		track = &value
		trackAvailable = true
	}
	overlay := mapview.Aircraft{
		Hex:      aircraftHex(a, snapshot),
		Label:    aircraftLabel(a, snapshot),
		Lat:      coordinate.lat,
		Lon:      coordinate.lon,
		Track:    track,
		OnGround: a.OnGround != nil && *a.OnGround,
		Current:  !retained,
		Selected: !retained,
	}
	return overlay, trackAvailable
}

func dedupeMessages(messages []string) []string {
	seen := make(map[string]struct{}, len(messages))
	out := make([]string, 0, len(messages))
	for _, message := range messages {
		if message == "" {
			continue
		}
		if _, ok := seen[message]; ok {
			continue
		}
		seen[message] = struct{}{}
		out = append(out, message)
	}
	return out
}

// BuildScene resolves route/destination/aircraft semantics, chooses a safe
// projection focus, fits a camera unless supplied, and constructs additive
// mapview.SceneOptions plus metadata for Phase 3C. Snapshot values are read
// unchanged; no network or historical trail geometry is produced.
func BuildScene(snapshot flight.Snapshot, viewport mapview.Viewport, camera mapview.Camera, options BuildOptions) Scene {
	route, routeMessages := resolveRoute(snapshot, options)
	aircraft, aircraftMessages := resolveAircraft(snapshot)
	scene := Scene{
		Viewport: viewport,
		Route:    route,
		Aircraft: aircraft,
		RouteKey: routeKey(snapshot, route),
		Scale:    ScaleState{Help: mapview.ScaleHelpText},
	}
	messages := append(append([]string{}, routeMessages...), aircraftMessages...)
	if !viewport.Valid() {
		messages = append(messages, "viewport unavailable")
		scene.Messages = dedupeMessages(messages)
		return scene
	}

	focus := computeFocus(route, aircraft, viewport, camera, options)
	messages = append(messages, focus.messages...)
	if aircraft.Present && aircraft.HasPosition {
		if focus.hasOrigin {
			if focus.aircraftSafe {
				aircraft.PositionSafe = true
			} else {
				aircraft.PositionSafe = false
				aircraft.MissingReason = "aircraft position near projection antipode"
			}
		}
	}

	route.PathAvailable = focus.routePath != nil
	scene.Route = route
	if focus.mode == FocusNone || !focus.hasOrigin || !validTrackMapCamera(focus.camera) {
		scene.Aircraft = aircraft
		scene.Focus = FocusState{Mode: FocusNone}
		scene.Messages = dedupeMessages(messages)
		return scene
	}

	scene.Available = true
	scene.OriginLat = focus.origin.lat
	scene.OriginLon = focus.origin.lon
	scene.Camera = focus.camera
	scene.Focus = FocusState{
		Mode:               focus.mode,
		ExtentNM:           focus.extentNM,
		NeutralLocalExtent: focus.neutralLocal,
		FitPoints:          focus.fitPoints,
	}
	sceneOptions := mapview.SceneOptions{
		StaticOptions: mapview.StaticOptions{
			ReferenceLat: focus.origin.lat,
			ReferenceLon: focus.origin.lon,
			CoverageNM:   focus.extentNM,
			Viewport:     viewport,
			Camera:       focus.camera,
			Layers:       mapview.LayerCoastlines | mapview.LayerBoundaries,
		},
	}
	if focus.routePath != nil {
		sceneOptions.Paths = []mapview.PathOverlay{*focus.routePath}
	}
	if focus.originEndpointSafe {
		if coordinate, ok := endpointCoordinates(route.Origin); ok {
			sceneOptions.Markers = append(sceneOptions.Markers, mapview.MarkerOverlay{
				Kind:  mapview.MarkerOrigin,
				Lat:   coordinate.lat,
				Lon:   coordinate.lon,
				Label: route.Origin.Label(),
			})
		}
	}
	if focus.destinationEndpointSafe {
		if coordinate, ok := endpointCoordinates(route.Destination); ok {
			sceneOptions.Markers = append(sceneOptions.Markers, mapview.MarkerOverlay{
				Kind:  mapview.MarkerDestination,
				Lat:   coordinate.lat,
				Lon:   coordinate.lon,
				Label: route.Destination.Label(),
			})
		}
	}
	if focus.aircraftSafe && aircraft.Present {
		if coordinate, ok := trackAircraftCoordinate(aircraft); ok {
			overlay, trackAvailable := mapAircraftOverlay(aircraft.Aircraft, snapshot, coordinate, aircraft.Retained)
			sceneOptions.Aircraft = []mapview.Aircraft{overlay}
			aircraft.Included = true
			aircraft.PositionSafe = true
			aircraft.TrackAvailable = trackAvailable
		}
	} else if aircraft.Present && aircraft.HasPosition {
		aircraft.PositionSafe = false
		aircraft.Included = false
	}

	scene.SceneOptions = sceneOptions
	scene.Aircraft = aircraft
	scene.RouteAvailable = route.PathAvailable
	scene.AircraftAvailable = aircraft.Included
	scene.AircraftRetained = aircraft.Retained
	scaleBodyHeight := options.ScaleBodyHeight
	if scaleBodyHeight <= 0 {
		scaleBodyHeight = viewport.Height
	}
	aspect := cellAspect(options)
	if aspect != mapview.DefaultCellAspect {
		scene.SceneOptions.StaticOptions.CellAspect = aspect
	}
	if bar, ok := mapview.FitScaleBarForLayoutWithCellAspect(focus.camera, viewport, scaleBodyHeight, aspect); ok {
		scene.Scale.Available = true
		scene.Scale.Bar = bar
		scene.Scale.Wording = bar.Wording()
	}
	scene.Messages = dedupeMessages(messages)
	return scene
}
