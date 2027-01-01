package mapview

import (
	"math"
	"strings"
	"unicode/utf8"

	"aerolatch/internal/geo"
)

const (
	// DefaultRouteEndpointGlyph marks a generic route endpoint.
	DefaultRouteEndpointGlyph rune = '◇'
	// DefaultRouteOriginGlyph marks a route origin.
	DefaultRouteOriginGlyph rune = '△'
	// DefaultRouteDestinationGlyph marks a route destination.
	DefaultRouteDestinationGlyph rune = '▲'

	referenceRouteDashOn         = 1.6
	referenceRouteDashOff        = 2.4
	maxPathSegmentNM             = 750.0
	maxPathProjectedToGeographic = 4.0
	maxPathGridCoordinate        = 1e7
)

// PathKind selects reference-route versus observed-flight-path rendering.
type PathKind uint8

const (
	// PathReferenceRoute is a dashed reference/great-circle route.
	PathReferenceRoute PathKind = iota
	// PathObservedFlight is a continuous actual observed flight path.
	PathObservedFlight
)

// PathOverlay is a geographic polyline rendered as a map path. Callers should
// provide bounded route samples (for example from geo.SampleGreatCircleRoute);
// the renderer still breaks projection discontinuities and invalid gaps.
type PathOverlay struct {
	Kind   PathKind
	Points []geo.RoutePoint
}

// NewReferenceRoutePath samples a deterministic great-circle reference route
// between valid endpoints using the geo route helper.
func NewReferenceRoutePath(lat1, lon1, lat2, lon2, maxStepNM float64) (PathOverlay, bool) {
	points, ok := geo.SampleGreatCircleRoute(lat1, lon1, lat2, lon2, maxStepNM)
	if !ok {
		return PathOverlay{}, false
	}
	return PathOverlay{Kind: PathReferenceRoute, Points: points}, true
}

// NewObservedFlightPath builds a continuous observed-path overlay from
// recorded geographic points.
func NewObservedFlightPath(points []geo.RoutePoint) PathOverlay {
	return PathOverlay{Kind: PathObservedFlight, Points: points}
}

// MarkerKind selects default endpoint marker wording/glyph semantics.
type MarkerKind uint8

const (
	// MarkerEndpoint is a generic endpoint marker.
	MarkerEndpoint MarkerKind = iota
	// MarkerOrigin marks a route origin.
	MarkerOrigin
	// MarkerDestination marks a route destination.
	MarkerDestination
)

// MarkerOverlay is a geographic marker with an optional text label. Glyph
// zero selects the deterministic default for Kind.
type MarkerOverlay struct {
	Kind  MarkerKind
	Lat   float64
	Lon   float64
	Glyph rune
	Label string
}

var referenceRoutePattern = dashPattern{on: referenceRouteDashOn, off: referenceRouteDashOff}

func pathOverlayStyle(kind PathKind) (Role, dashPattern, bool) {
	switch kind {
	case PathReferenceRoute:
		return RoleReferenceRoute, referenceRoutePattern, true
	case PathObservedFlight:
		return RoleObservedFlightPath, dashPattern{}, true
	default:
		return RoleNone, dashPattern{}, false
	}
}

func renderPathOverlays(canvas *sceneCanvas, metrics rasterMetrics, opts StaticOptions,
	paths []PathOverlay, antipode unitVector) {
	// Draw the continuous observed path first, then the dashed reference route,
	// so overlapping reference-route annotations remain visible and retain
	// their distinct role/pattern.
	for _, pass := range []PathKind{PathObservedFlight, PathReferenceRoute} {
		for _, path := range paths {
			if path.Kind != pass {
				continue
			}
			role, pattern, ok := pathOverlayStyle(path.Kind)
			if !ok {
				continue
			}
			renderPathOverlay(canvas, metrics, opts, path.Points, role, pattern, antipode)
		}
	}
}

func pathSegmentUnsafe(
	prevLat, prevLon, lat, lon, prevEast, prevNorth, east, north float64,
	antipode unitVector,
) bool {
	if segmentApproachesAntipode(prevLat, prevLon, lat, lon, antipode) {
		return true
	}
	geographic := geo.DistanceNM(prevLat, prevLon, lat, lon)
	if !finite(geographic) || geographic > maxPathSegmentNM {
		return true
	}
	projected := math.Hypot(east-prevEast, north-prevNorth)
	if !finite(projected) {
		return true
	}
	if geographic <= 0 {
		return projected > 0
	}
	return projected > geographic*maxPathProjectedToGeographic
}

func renderPathOverlay(canvas *sceneCanvas, metrics rasterMetrics, opts StaticOptions,
	points []geo.RoutePoint, role Role, pattern dashPattern, antipode unitVector) {
	havePrev := false
	var prevLat, prevLon float64
	var prevEast, prevNorth float64
	var prevX, prevY float64
	arc := 0.0
	for _, point := range points {
		if !validCoordinates(point.Lat, point.Lon) {
			havePrev = false
			arc = 0
			continue
		}
		east, north, ok := geo.ProjectAzimuthalEquidistant(
			point.Lat, point.Lon, opts.ReferenceLat, opts.ReferenceLon,
		)
		if !ok || !finite(east) || !finite(north) {
			havePrev = false
			arc = 0
			continue
		}
		x, y := metrics.gridFromProjected(Point{EastNM: east, NorthNM: north}, opts.Camera)
		if !finite(x) || !finite(y) || math.Abs(x) > maxPathGridCoordinate || math.Abs(y) > maxPathGridCoordinate {
			havePrev = false
			arc = 0
			continue
		}
		if havePrev {
			if pathSegmentUnsafe(
				prevLat, prevLon, point.Lat, point.Lon,
				prevEast, prevNorth, east, north, antipode,
			) {
				arc = 0
			} else {
				arc += rasterizeClippedSegmentWith(metrics, prevX, prevY, x, y, arc, pattern,
					func(float64, float64) Role { return role },
					func(metrics rasterMetrics, x, y float64, role Role) {
						canvas.plotGridDot(metrics, x, y, role)
					})
			}
		} else {
			arc = 0
		}
		prevLat, prevLon = point.Lat, point.Lon
		prevEast, prevNorth = east, north
		prevX, prevY = x, y
		havePrev = true
	}
}

func defaultMarkerGlyph(kind MarkerKind) rune {
	switch kind {
	case MarkerOrigin:
		return DefaultRouteOriginGlyph
	case MarkerDestination:
		return DefaultRouteDestinationGlyph
	default:
		return DefaultRouteEndpointGlyph
	}
}

func renderMarkerOverlays(canvas *sceneCanvas, metrics rasterMetrics, opts StaticOptions, markers []MarkerOverlay) {
	for _, marker := range markers {
		if !validCoordinates(marker.Lat, marker.Lon) {
			continue
		}
		east, north, ok := geo.ProjectAzimuthalEquidistant(
			marker.Lat, marker.Lon, opts.ReferenceLat, opts.ReferenceLon,
		)
		if !ok || !finite(east) || !finite(north) {
			continue
		}
		x, y := metrics.gridFromProjected(Point{EastNM: east, NorthNM: north}, opts.Camera)
		if !finite(x) || !finite(y) || math.Abs(x) > maxPathGridCoordinate || math.Abs(y) > maxPathGridCoordinate {
			continue
		}
		col, row, visible := metrics.cellFromGrid(x, y)
		if !visible {
			continue
		}
		glyph := marker.Glyph
		if glyph == 0 {
			glyph = defaultMarkerGlyph(marker.Kind)
		}
		if index, ok := canvas.index(col, row); ok && !canvas.occupied[index] {
			canvas.putGlyph(col, row, glyph, RoleRouteEndpoint)
		}
		if label := strings.TrimSpace(marker.Label); label != "" {
			placeRouteLabel(canvas, label, col, row)
		}
	}
}

func placeRouteLabel(canvas *sceneCanvas, text string, anchorCol, anchorRow int) {
	width := utf8.RuneCountInString(text)
	if width == 0 {
		return
	}
	candidates := [][2]int{
		{anchorCol + 2, anchorRow},
		{anchorCol - width - 1, anchorRow},
		{anchorCol - width/2, anchorRow - 2},
		{anchorCol - width/2, anchorRow + 2},
		{anchorCol + 2, anchorRow - 1},
		{anchorCol + 2, anchorRow + 1},
		{anchorCol - width - 1, anchorRow - 1},
		{anchorCol - width - 1, anchorRow + 1},
	}
	for _, candidate := range candidates {
		if canvas.labelFits(width, candidate[0], candidate[1], 0) {
			canvas.writeText(text, candidate[0], candidate[1], RoleRouteLabel)
			return
		}
	}
}
