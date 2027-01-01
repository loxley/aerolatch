package trackmap

import (
	"math"
	"strconv"

	"aerolatch/internal/geo"
	"aerolatch/internal/mapview"
)

const (
	// DefaultLocalExtentNM is the neutral local framing radius used only when
	// no route geometry is available. It is not provider coverage and never
	// renders a coverage ring.
	DefaultLocalExtentNM = 50.0
	// DefaultRouteSampleStepNM is the default maximum route-sample spacing.
	DefaultRouteSampleStepNM = geo.DefaultRouteSampleStepNM
	// AntipodeSafetyMarginRadians excludes points near the AEQD singularity
	// from focus fitting and overlay markers.
	AntipodeSafetyMarginRadians = 2e-2
	focusEarthRadiusNM          = 3440.065
)

// FocusMode describes why and how the Track Map scene was centered.
type FocusMode string

const (
	FocusNone             FocusMode = "unavailable"
	FocusRoute            FocusMode = "route"
	FocusEndpointAircraft FocusMode = "endpoint_aircraft"
	FocusEndpointLocal    FocusMode = "endpoint_local"
	FocusAircraftLocal    FocusMode = "aircraft_local"
)

// FocusState reports the chosen projection focus and fit extent metadata.
type FocusState struct {
	Mode               FocusMode
	ExtentNM           float64
	NeutralLocalExtent bool
	FitPoints          int
}

type coordinate struct {
	lat float64
	lon float64
}

type focusResult struct {
	hasOrigin               bool
	origin                  coordinate
	mode                    FocusMode
	neutralLocal            bool
	extentNM                float64
	fitPoints               int
	camera                  mapview.Camera
	routePath               *mapview.PathOverlay
	originEndpointSafe      bool
	destinationEndpointSafe bool
	aircraftSafe            bool
	messages                []string
}

func finiteFloat(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func validTrackMapCamera(camera mapview.Camera) bool {
	return finiteFloat(camera.CenterEastNM) && finiteFloat(camera.CenterNorthNM) &&
		finiteFloat(camera.Scale) && camera.Scale > 0
}

func trackAircraftCoordinate(state AircraftState) (coordinate, bool) {
	if !state.Present || !state.HasPosition {
		return coordinate{}, false
	}
	a := state.Aircraft
	if !geo.ValidCoordinates(a.Latitude, a.Longitude) {
		return coordinate{}, false
	}
	return coordinate{lat: *a.Latitude, lon: *a.Longitude}, true
}

func pointProjectionSafe(point, origin coordinate) bool {
	if !geo.ValidCoordinates(&point.lat, &point.lon) || !geo.ValidCoordinates(&origin.lat, &origin.lon) {
		return false
	}
	if _, _, ok := geo.ProjectAzimuthalEquidistant(point.lat, point.lon, origin.lat, origin.lon); !ok {
		return false
	}
	distance := geo.DistanceNM(origin.lat, origin.lon, point.lat, point.lon)
	if !finiteFloat(distance) {
		return false
	}
	return distance < focusEarthRadiusNM*(math.Pi-AntipodeSafetyMarginRadians)
}

func projectFocusPoint(origin, point coordinate) (mapview.Point, bool) {
	east, north, ok := geo.ProjectAzimuthalEquidistant(point.lat, point.lon, origin.lat, origin.lon)
	if !ok || !finiteFloat(east) || !finiteFloat(north) {
		return mapview.Point{}, false
	}
	return mapview.Point{EastNM: east, NorthNM: north}, true
}

func appendFocusMessage(messages []string, text string) []string {
	if text == "" {
		return messages
	}
	for _, existing := range messages {
		if existing == text {
			return messages
		}
	}
	return append(messages, text)
}

func routeStepNM(options BuildOptions) float64 {
	if finiteFloat(options.RouteSampleStepNM) && options.RouteSampleStepNM > 0 {
		return options.RouteSampleStepNM
	}
	return DefaultRouteSampleStepNM
}

func cellAspect(options BuildOptions) float64 {
	if finiteFloat(options.CellAspect) && options.CellAspect > 0 {
		return options.CellAspect
	}
	return mapview.DefaultCellAspect
}

func localExtentNM(options BuildOptions) float64 {
	if finiteFloat(options.LocalExtentNM) && options.LocalExtentNM > 0 {
		return options.LocalExtentNM
	}
	return DefaultLocalExtentNM
}

func computeFocus(route RouteState, aircraft AircraftState, viewport mapview.Viewport,
	suppliedCamera mapview.Camera, options BuildOptions) focusResult {
	var result focusResult
	originEndpoint, hasOriginEndpoint := endpointCoordinates(route.Origin)
	destinationEndpoint, hasDestinationEndpoint := endpointCoordinates(route.Destination)
	aircraftCoordinate, hasAircraftCoordinate := trackAircraftCoordinate(aircraft)

	var origin coordinate
	haveOrigin := false
	switch {
	case hasOriginEndpoint && hasDestinationEndpoint:
		if midLat, midLon, ok := geo.GreatCircleMidpoint(originEndpoint.lat, originEndpoint.lon,
			destinationEndpoint.lat, destinationEndpoint.lon); ok {
			origin = coordinate{lat: midLat, lon: midLon}
			haveOrigin = true
		} else {
			origin = originEndpoint
			haveOrigin = true
			result.messages = appendFocusMessage(result.messages,
				"route unavailable: endpoints near projection antipode")
		}
	case (hasOriginEndpoint || hasDestinationEndpoint) && hasAircraftCoordinate:
		endpoint := originEndpoint
		if !hasOriginEndpoint {
			endpoint = destinationEndpoint
		}
		if midLat, midLon, ok := geo.GreatCircleMidpoint(endpoint.lat, endpoint.lon,
			aircraftCoordinate.lat, aircraftCoordinate.lon); ok {
			origin = coordinate{lat: midLat, lon: midLon}
			haveOrigin = true
		} else {
			origin = aircraftCoordinate
			haveOrigin = true
			result.messages = appendFocusMessage(result.messages,
				"endpoint and aircraft near projection antipode; using aircraft focus")
		}
	case hasOriginEndpoint || hasDestinationEndpoint:
		origin = originEndpoint
		if !hasOriginEndpoint {
			origin = destinationEndpoint
		}
		haveOrigin = true
	case hasAircraftCoordinate:
		origin = aircraftCoordinate
		haveOrigin = true
	default:
		result.mode = FocusNone
		result.messages = appendFocusMessage(result.messages,
			"no route endpoints or aircraft position available")
		return result
	}
	if !haveOrigin || !geo.ValidCoordinates(&origin.lat, &origin.lon) {
		result.mode = FocusNone
		result.messages = appendFocusMessage(result.messages,
			"no route endpoints or aircraft position available")
		return result
	}
	result.hasOrigin = true
	result.origin = origin

	result.originEndpointSafe = hasOriginEndpoint && pointProjectionSafe(originEndpoint, origin)
	result.destinationEndpointSafe = hasDestinationEndpoint && pointProjectionSafe(destinationEndpoint, origin)
	result.aircraftSafe = hasAircraftCoordinate && pointProjectionSafe(aircraftCoordinate, origin)

	if hasOriginEndpoint && !result.originEndpointSafe {
		result.messages = appendFocusMessage(result.messages,
			"origin endpoint excluded: near projection antipode")
	}
	if hasDestinationEndpoint && !result.destinationEndpointSafe {
		result.messages = appendFocusMessage(result.messages,
			"destination endpoint excluded: near projection antipode")
	}
	if hasAircraftCoordinate && !result.aircraftSafe {
		result.messages = appendFocusMessage(result.messages,
			"aircraft position excluded: near projection antipode")
	}

	if hasOriginEndpoint && hasDestinationEndpoint &&
		result.originEndpointSafe && result.destinationEndpointSafe {
		if path, ok := mapview.NewReferenceRoutePath(originEndpoint.lat, originEndpoint.lon,
			destinationEndpoint.lat, destinationEndpoint.lon, routeStepNM(options)); ok {
			result.routePath = &path
		} else {
			result.messages = appendFocusMessage(result.messages, "route path unavailable")
		}
	} else if hasOriginEndpoint && hasDestinationEndpoint &&
		!(result.originEndpointSafe && result.destinationEndpointSafe) {
		result.messages = appendFocusMessage(result.messages, "route path unavailable")
	}

	safeEndpointCount := 0
	if result.originEndpointSafe {
		safeEndpointCount++
	}
	if result.destinationEndpointSafe {
		safeEndpointCount++
	}
	switch {
	case result.originEndpointSafe && result.destinationEndpointSafe:
		result.mode = FocusRoute
	case safeEndpointCount == 1 && result.aircraftSafe:
		result.mode = FocusEndpointAircraft
	case safeEndpointCount == 1:
		result.mode = FocusEndpointLocal
	case safeEndpointCount == 0 && result.aircraftSafe:
		result.mode = FocusAircraftLocal
	default:
		result.mode = FocusNone
	}

	safePoints := make([]coordinate, 0, 3)
	if result.originEndpointSafe {
		safePoints = append(safePoints, originEndpoint)
	}
	if result.destinationEndpointSafe {
		safePoints = append(safePoints, destinationEndpoint)
	}
	if result.aircraftSafe {
		safePoints = append(safePoints, aircraftCoordinate)
	}
	if result.mode == FocusNone || len(safePoints) == 0 {
		result.mode = FocusNone
		result.messages = appendFocusMessage(result.messages, "no safe focusing geometry available")
		return result
	}

	projected := make([]mapview.Point, 0, len(safePoints))
	for _, point := range safePoints {
		projectedPoint, ok := projectFocusPoint(origin, point)
		if !ok {
			result.messages = appendFocusMessage(result.messages,
				"focus point excluded: projection unavailable")
			continue
		}
		projected = append(projected, projectedPoint)
	}
	if len(projected) == 0 {
		result.mode = FocusNone
		result.messages = appendFocusMessage(result.messages, "no safe focusing geometry available")
		return result
	}
	result.fitPoints = len(projected)

	unique := false
	for i := 1; i < len(projected); i++ {
		if math.Abs(projected[i].EastNM-projected[0].EastNM) > 1e-6 ||
			math.Abs(projected[i].NorthNM-projected[0].NorthNM) > 1e-6 {
			unique = true
			break
		}
	}
	coincident := len(projected) > 1 && !unique
	aspect := cellAspect(options)
	if len(projected) == 1 || !unique {
		result.neutralLocal = true
		result.extentNM = localExtentNM(options)
		result.camera = mapview.FitCameraWithCellAspect(viewport, result.extentNM, aspect)
	} else {
		fitted := mapview.FitPointsWithCellAspect(viewport, projected, aspect)
		if !validTrackMapCamera(fitted) {
			result.neutralLocal = true
			result.extentNM = localExtentNM(options)
			result.camera = mapview.FitCameraWithCellAspect(viewport, result.extentNM, aspect)
			result.messages = appendFocusMessage(result.messages, "unable to fit map points; using neutral local extent")
		} else {
			result.camera = fitted
			maxRadius := 0.0
			for _, point := range projected {
				if radius := math.Hypot(point.EastNM, point.NorthNM); radius > maxRadius {
					maxRadius = radius
				}
			}
			if maxRadius > 0 && finiteFloat(maxRadius) {
				result.extentNM = maxRadius
			} else {
				result.extentNM = localExtentNM(options)
				result.neutralLocal = true
			}
		}
	}
	if validTrackMapCamera(suppliedCamera) {
		result.camera = suppliedCamera
	}
	if !validTrackMapCamera(result.camera) || result.extentNM <= 0 || !finiteFloat(result.extentNM) {
		result.mode = FocusNone
		result.messages = appendFocusMessage(result.messages, "unable to frame map safely")
		return result
	}

	localNM := strconv.FormatFloat(result.extentNM, 'f', -1, 64)
	switch {
	case result.mode == FocusAircraftLocal && result.neutralLocal:
		if hasOriginEndpoint || hasDestinationEndpoint {
			result.messages = appendFocusMessage(result.messages,
				"no safe route endpoints; using neutral "+localNM+" nm local extent around aircraft")
		} else {
			result.messages = appendFocusMessage(result.messages,
				"no route endpoints available; using neutral "+localNM+" nm local extent around aircraft")
		}
	case result.mode == FocusEndpointLocal && result.neutralLocal:
		result.messages = appendFocusMessage(result.messages,
			"only one safe route endpoint available; using neutral "+localNM+" nm local extent")
	case result.mode == FocusEndpointAircraft:
		if coincident {
			result.messages = appendFocusMessage(result.messages,
				"endpoint and aircraft coincide; using neutral local extent")
		}
	case result.mode == FocusRoute && result.neutralLocal:
		result.messages = appendFocusMessage(result.messages,
			"route endpoints coincide; using neutral "+localNM+" nm local extent")
	}
	return result
}
