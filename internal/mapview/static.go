package mapview

import (
	"errors"
	"fmt"
	"math"

	"aerolatch/internal/geo"
	"aerolatch/internal/geodata"
	"aerolatch/internal/geodata/embedded"
)

// ErrInvalidOptions is returned for invalid static renderer options.
var ErrInvalidOptions = errors.New("mapview: invalid options")

// StaticOptions describes a static basemap render request.
type StaticOptions struct {
	ReferenceLat float64
	ReferenceLon float64
	CoverageNM   float64
	Viewport     Viewport
	Camera       Camera
	Layers       LayerMask
	CellAspect   float64
}

// StaticRenderer renders static basemap masks and caches them in a bounded
// cache. It is safe for concurrent use.
type StaticRenderer struct {
	dataset *geodata.Dataset
	cache   *StaticCache
}

// StaticCacheStats is a snapshot of cache counters.
type StaticCacheStats struct {
	Entries    int
	MaxEntries int
	Hits       int
	Misses     int
	Evictions  int
}

var defaultRenderer = NewStaticRenderer(nil, DefaultCacheEntries)

// NewStaticRenderer creates a renderer. A nil dataset uses the embedded
// Natural Earth dataset. Non-positive cache sizes use DefaultCacheEntries.
func NewStaticRenderer(dataset *geodata.Dataset, maxCacheEntries int) *StaticRenderer {
	return &StaticRenderer{
		dataset: dataset,
		cache:   NewStaticCache(maxCacheEntries),
	}
}

// RenderStatic renders using the package default bounded cache.
func RenderStatic(opts StaticOptions) (Frame, error) {
	return defaultRenderer.Render(opts)
}

// CacheStats returns a snapshot of the renderer's cache counters.
func (r *StaticRenderer) CacheStats() StaticCacheStats {
	return r.cache.Stats()
}

// Render renders a static frame, reusing a cached mask when available.
func (r *StaticRenderer) Render(opts StaticOptions) (Frame, error) {
	normalized, metrics, err := normalizeStaticOptions(opts)
	if err != nil {
		return Frame{}, err
	}
	mask, err := r.renderNormalizedMask(normalized, metrics)
	if err != nil {
		return Frame{}, err
	}
	return mask.frame(), nil
}

func (r *StaticRenderer) renderNormalizedMask(normalized StaticOptions, metrics rasterMetrics) (staticMask, error) {
	key := makeStaticKey(normalized)
	if mask, ok := r.cache.get(key); ok {
		return mask, nil
	}
	dataset := r.dataset
	if dataset == nil {
		var err error
		dataset, err = embedded.Load()
		if err != nil {
			return staticMask{}, fmt.Errorf("mapview: load geodata: %w", err)
		}
	}
	mask := renderStaticMask(dataset, normalized, metrics)
	r.cache.put(key, mask)
	return *mask, nil
}

func normalizeStaticOptions(opts StaticOptions) (StaticOptions, rasterMetrics, error) {
	if !opts.Viewport.Valid() {
		return StaticOptions{}, rasterMetrics{}, fmt.Errorf("%w: viewport must be positive", ErrInvalidOptions)
	}
	if !validCoordinates(opts.ReferenceLat, opts.ReferenceLon) {
		return StaticOptions{}, rasterMetrics{}, fmt.Errorf("%w: invalid reference coordinates", ErrInvalidOptions)
	}
	if !finite(opts.CoverageNM) || opts.CoverageNM <= 0 {
		return StaticOptions{}, rasterMetrics{}, fmt.Errorf("%w: coverage must be finite and positive", ErrInvalidOptions)
	}
	if opts.CellAspect == 0 {
		opts.CellAspect = DefaultCellAspect
	}
	if !finite(opts.CellAspect) || opts.CellAspect < 0 {
		return StaticOptions{}, rasterMetrics{}, fmt.Errorf("%w: invalid cell aspect", ErrInvalidOptions)
	}
	if opts.Layers == 0 {
		opts.Layers = LayerAll
	}
	if opts.Layers & ^LayerAll != 0 {
		return StaticOptions{}, rasterMetrics{}, fmt.Errorf("%w: unknown layer mask bits", ErrInvalidOptions)
	}
	if opts.Camera == (Camera{}) {
		opts.Camera = fitCamera(opts.Viewport, opts.CoverageNM, opts.CellAspect)
	}
	if !opts.Camera.valid() {
		return StaticOptions{}, rasterMetrics{}, fmt.Errorf("%w: invalid camera", ErrInvalidOptions)
	}
	return opts, metricsFor(opts.Viewport, opts.CellAspect), nil
}

func validCoordinates(lat, lon float64) bool {
	return finite(lat) && finite(lon) && lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180
}

func renderStaticMask(dataset *geodata.Dataset, opts StaticOptions, metrics rasterMetrics) *staticMask {
	mask := newStaticMask(opts.Viewport)
	if opts.Layers&(LayerCoastlines|LayerBoundaries) != 0 && dataset != nil {
		for _, line := range dataset.Lines() {
			switch line.Layer() {
			case geodata.LayerCoastline:
				if opts.Layers&LayerCoastlines == 0 {
					continue
				}
			case geodata.LayerBoundary:
				if opts.Layers&LayerBoundaries == 0 {
					continue
				}
			default:
				continue
			}
			renderDatasetLine(mask, metrics, opts, line)
		}
	}
	if opts.Layers&LayerCoverageRing != 0 {
		renderCoverageRing(mask, metrics, opts)
	}
	if opts.Layers&LayerReference != 0 {
		renderReferenceMarker(mask, metrics, opts)
	}
	return mask
}

func renderDatasetLine(mask *staticMask, metrics rasterMetrics, opts StaticOptions, line geodata.Line) {
	layer := line.Layer()
	pattern := dashPattern{}
	if layer == geodata.LayerBoundary {
		unit := float64(brailleDotsX)
		pattern = dashPattern{on: 0.9 * unit, off: 0.9 * unit}
	}
	roleAt := func(x, y float64) Role {
		projected := metrics.projectedFromGrid(x, y, opts.Camera)
		inside := projected.EastNM*projected.EastNM+projected.NorthNM*projected.NorthNM <= opts.CoverageNM*opts.CoverageNM
		if layer == geodata.LayerCoastline {
			if inside {
				return RoleCoastlineInside
			}
			return RoleCoastlineOutside
		}
		if inside {
			return RoleBoundaryInside
		}
		return RoleBoundaryOutside
	}

	antipode := antipodeVector(opts.ReferenceLat, opts.ReferenceLon)
	var prev Point
	var prevLat, prevLon float64
	havePrev := false
	arc := 0.0
	for i := 0; i < line.Len(); i++ {
		lon, lat, ok := line.Point(i)
		if !ok {
			havePrev = false
			arc = 0
			continue
		}
		east, north, projectedOK := geo.ProjectAzimuthalEquidistant(
			lat, lon, opts.ReferenceLat, opts.ReferenceLon,
		)
		if !projectedOK || !finite(east) || !finite(north) {
			havePrev = false
			arc = 0
			continue
		}
		current := Point{EastNM: east, NorthNM: north}
		if havePrev {
			x0, y0 := metrics.gridFromProjected(prev, opts.Camera)
			x1, y1 := metrics.gridFromProjected(current, opts.Camera)
			if segmentMayTouchViewport(x0, y0, x1, y1, float64(metrics.unitsX), float64(metrics.unitsY)) &&
				segmentApproachesAntipode(prevLat, prevLon, lat, lon, antipode) {
				arc = 0
			} else {
				arc += mask.rasterizeClippedSegment(metrics, x0, y0, x1, y1, arc, pattern, roleAt)
			}
		} else {
			arc = 0
		}
		prev = current
		prevLat, prevLon = lat, lon
		havePrev = true
	}
}

func renderCoverageRing(mask *staticMask, metrics rasterMetrics, opts StaticOptions) {
	originX, originY := metrics.gridFromProjected(Point{}, opts.Camera)
	radiusX := opts.CoverageNM / opts.Camera.Scale
	radiusY := opts.CoverageNM / (opts.Camera.Scale * metrics.verticalRatio)
	maxRadius := math.Max(radiusX, radiusY)
	if !finite(maxRadius) || maxRadius <= 0 {
		return
	}
	steps := int(math.Ceil(2 * math.Pi * maxRadius / rasterSampleStep))
	if steps < 180 {
		steps = 180
	}
	if steps > 100000 {
		steps = 100000
	}
	unit := float64(brailleDotsX)
	pattern := dashPattern{on: 6.0 * unit, off: 3.5 * unit}
	roleAt := func(_, _ float64) Role { return RoleCoverageRing }
	var prevX, prevY float64
	arc := 0.0
	for i := 0; i <= steps; i++ {
		theta := 2 * math.Pi * float64(i) / float64(steps)
		x := originX + radiusX*math.Cos(theta)
		y := originY - radiusY*math.Sin(theta)
		if i > 0 {
			arc += mask.rasterizeClippedSegment(metrics, prevX, prevY, x, y, arc, pattern, roleAt)
		}
		prevX, prevY = x, y
	}
}

func renderReferenceMarker(mask *staticMask, metrics rasterMetrics, opts StaticOptions) {
	x, y := metrics.gridFromProjected(Point{}, opts.Camera)
	col, row, ok := metrics.cellFromGrid(x, y)
	if !ok {
		return
	}
	index := row*mask.width + col
	if index < 0 || index >= len(mask.roles) {
		return
	}
	mask.roles[index] = RoleReference
}

// projectionDiscontinuityToleranceRadians bounds how close a geodesic segment
// may approach the projection antipode before the polyline is broken. The
// azimuthal-equidistant projection is singular at the antipode; straight
// chords between nearby projected endpoints can otherwise cross the map.
const projectionDiscontinuityToleranceRadians = 2e-2

type unitVector struct {
	x float64
	y float64
	z float64
}

func unitVectorFromLatLon(lat, lon float64) unitVector {
	const radians = math.Pi / 180
	sinLat, cosLat := math.Sincos(lat * radians)
	sinLon, cosLon := math.Sincos(lon * radians)
	return unitVector{
		x: cosLat * cosLon,
		y: cosLat * sinLon,
		z: sinLat,
	}
}

func antipodeVector(originLat, originLon float64) unitVector {
	origin := unitVectorFromLatLon(originLat, originLon)
	return unitVector{x: -origin.x, y: -origin.y, z: -origin.z}
}

func dotProduct(a, b unitVector) float64 {
	return a.x*b.x + a.y*b.y + a.z*b.z
}

func crossProduct(a, b unitVector) unitVector {
	return unitVector{
		x: a.y*b.z - a.z*b.y,
		y: a.z*b.x - a.x*b.z,
		z: a.x*b.y - a.y*b.x,
	}
}

func vectorNorm(v unitVector) float64 {
	return math.Hypot(math.Hypot(v.x, v.y), v.z)
}

func segmentMayTouchViewport(x0, y0, x1, y1, maxX, maxY float64) bool {
	if !finite(x0) || !finite(y0) || !finite(x1) || !finite(y1) {
		return false
	}
	return math.Max(x0, x1) >= 0 && math.Min(x0, x1) <= maxX &&
		math.Max(y0, y1) >= 0 && math.Min(y0, y1) <= maxY
}

// segmentApproachesAntipode reports whether the shorter great-circle arc
// between two coordinates passes within projectionDiscontinuityToleranceRadians
// of the projection antipode. It uses unit vectors so the decision is
// independent of geographic region or asset features.
func segmentApproachesAntipode(lat0, lon0, lat1, lon1 float64, antipode unitVector) bool {
	p0 := unitVectorFromLatLon(lat0, lon0)
	p1 := unitVectorFromLatLon(lat1, lon1)
	cross := crossProduct(p0, p1)
	crossNorm := vectorNorm(cross)
	dot := dotProduct(p0, p1)
	theta := math.Atan2(crossNorm, dot)
	threshold := math.Cos(projectionDiscontinuityToleranceRadians)
	if theta <= 1e-15 || crossNorm <= 1e-15 {
		endpoint0 := dotProduct(p0, antipode)
		endpoint1 := dotProduct(p1, antipode)
		return math.Max(endpoint0, endpoint1) >= threshold
	}
	tangent := unitVector{
		x: p1.x - dot*p0.x,
		y: p1.y - dot*p0.y,
		z: p1.z - dot*p0.z,
	}
	c0 := dotProduct(antipode, p0)
	s0 := dotProduct(antipode, tangent) / crossNorm
	maxDot := math.Max(c0, dotProduct(antipode, p1))
	amplitude := math.Hypot(c0, s0)
	if amplitude > 0 {
		phi := math.Atan2(s0, c0)
		if phi < 0 {
			phi += 2 * math.Pi
		}
		if phi <= theta {
			maxDot = math.Max(maxDot, amplitude)
		}
	}
	return maxDot >= threshold
}
