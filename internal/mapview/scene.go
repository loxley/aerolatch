package mapview

import (
	"fmt"
	"math"
	"unicode/utf8"

	"aerolatch/internal/geo"
	"aerolatch/internal/geodata"
	"aerolatch/internal/geodata/embedded"
)

const trackVectorLengthDots = 10.0

// Aircraft is the dynamic aircraft input for a map scene. Label must already
// be a cleaned callsign or fallback; Track is the reported ground track in
// degrees clockwise from north, or nil when no vector should be drawn.
type Aircraft struct {
	Hex      string
	Label    string
	Lat      float64
	Lon      float64
	Track    *float64
	OnGround bool
	Current  bool
	Selected bool
}

// SceneOptions describes a complete dynamic map scene.
type SceneOptions struct {
	StaticOptions
	Aircraft []Aircraft
	Paths    []PathOverlay
	Markers  []MarkerOverlay
}

// SceneRenderer renders dynamic scenes on top of cached static masks and
// cached country-label candidates. It is safe for concurrent use.
type SceneRenderer struct {
	static    *StaticRenderer
	countries *geodata.CountryDataset
	labels    *countryLabelCache
}

var defaultSceneRenderer = NewSceneRenderer(nil, nil, DefaultCacheEntries)

// NewSceneRenderer creates a scene renderer. Nil datasets use the embedded
// Natural Earth datasets. Non-positive cache sizes use DefaultCacheEntries.
func NewSceneRenderer(dataset *geodata.Dataset, countries *geodata.CountryDataset, maxCacheEntries int) *SceneRenderer {
	if maxCacheEntries <= 0 {
		maxCacheEntries = DefaultCacheEntries
	}
	return &SceneRenderer{
		static:    NewStaticRenderer(dataset, maxCacheEntries),
		countries: countries,
		labels:    newCountryLabelCache(maxCacheEntries),
	}
}

// RenderScene renders a dynamic scene using the package default bounded cache.
func RenderScene(opts SceneOptions) (Frame, error) {
	return defaultSceneRenderer.Render(opts)
}

// CacheStats returns a snapshot of the scene renderer's static mask cache.
func (r *SceneRenderer) CacheStats() StaticCacheStats {
	return r.static.CacheStats()
}

// LabelCacheStats returns a snapshot of the country-label candidate cache.
func (r *SceneRenderer) LabelCacheStats() CountryLabelCacheStats {
	return r.labels.stats()
}

// Render renders a complete static plus dynamic scene.
func (r *SceneRenderer) Render(opts SceneOptions) (Frame, error) {
	normalized, metrics, err := normalizeStaticOptions(opts.StaticOptions)
	if err != nil {
		return Frame{}, err
	}
	countries := r.countries
	if countries == nil {
		countries, err = embedded.LoadCountries()
		if err != nil {
			return Frame{}, fmt.Errorf("mapview: load country geodata: %w", err)
		}
	}
	baseOptions := normalized
	baseOptions.Layers &^= LayerReference
	baseMask, err := r.static.renderNormalizedMask(baseOptions, metrics)
	if err != nil {
		return Frame{}, err
	}
	canvas := newSceneCanvas(baseMask)
	ink := buildCanvasInkPrefix(canvas)

	referenceVisible := false
	referenceCol, referenceRow := 0, 0
	if normalized.Layers&LayerReference != 0 {
		referenceCol, referenceRow, referenceVisible = canvas.referenceCell(metrics, normalized.Camera)
		if referenceVisible {
			canvas.putGlyph(referenceCol, referenceRow, referenceGlyph, RoleReference)
		}
	}

	projected := projectAircraft(metrics, normalized, opts.Aircraft)
	antipode := antipodeVector(normalized.ReferenceLat, normalized.ReferenceLon)
	renderTrackVectors(canvas, metrics, normalized, projected, antipode)
	if len(opts.Paths) > 0 {
		renderPathOverlays(canvas, metrics, normalized, opts.Paths, antipode)
	}
	placeAircraft(canvas, projected)
	if len(opts.Markers) > 0 {
		renderMarkerOverlays(canvas, metrics, normalized, opts.Markers)
	}
	if len(opts.Paths) > 0 {
		canvas.blockPathCellsFromLabels()
	}

	labelKey := makeCountryLabelKey(countries, normalized, metrics)
	plan, ok := r.labels.get(labelKey)
	if !ok {
		plan = buildCountryLabelPlan(countries, normalized, metrics)
		r.labels.put(labelKey, plan)
	}
	placeCountryLabels(canvas, plan, ink)
	return canvas.frame(), nil
}

type sceneCanvas struct {
	width    int
	height   int
	dots     []uint8
	roles    []Role
	glyphs   []rune
	occupied []bool
}

func newSceneCanvas(mask staticMask) *sceneCanvas {
	cellCount := mask.width * mask.height
	return &sceneCanvas{
		width:    mask.width,
		height:   mask.height,
		dots:     append([]uint8(nil), mask.dots...),
		roles:    append([]Role(nil), mask.roles[:cellCount]...),
		glyphs:   make([]rune, cellCount),
		occupied: make([]bool, cellCount),
	}
}

func (c *sceneCanvas) index(col, row int) (int, bool) {
	if col < 0 || row < 0 || col >= c.width || row >= c.height {
		return 0, false
	}
	return row*c.width + col, true
}

func (c *sceneCanvas) putGlyph(col, row int, glyph rune, role Role) bool {
	index, ok := c.index(col, row)
	if !ok {
		return false
	}
	c.glyphs[index] = glyph
	c.roles[index] = role
	c.occupied[index] = true
	return true
}

func (c *sceneCanvas) writeText(text string, col, row int, role Role) bool {
	runes := []rune(text)
	if len(runes) == 0 || col < 0 || row < 0 || row >= c.height || col+len(runes) > c.width {
		return false
	}
	for i, glyph := range runes {
		index := row*c.width + col + i
		c.glyphs[index] = glyph
		c.roles[index] = role
		c.occupied[index] = true
	}
	return true
}

func (c *sceneCanvas) labelFits(textWidth, col, row, margin int) bool {
	if textWidth <= 0 || col < 0 || row < 0 || row >= c.height || col+textWidth > c.width {
		return false
	}
	startCol := col - margin
	if startCol < 0 {
		startCol = 0
	}
	endCol := col + textWidth - 1 + margin
	if endCol >= c.width {
		endCol = c.width - 1
	}
	startRow := row - margin
	if startRow < 0 {
		startRow = 0
	}
	endRow := row + margin
	if endRow >= c.height {
		endRow = c.height - 1
	}
	for rr := startRow; rr <= endRow; rr++ {
		base := rr * c.width
		for cc := startCol; cc <= endCol; cc++ {
			if c.occupied[base+cc] {
				return false
			}
		}
	}
	return true
}

func (c *sceneCanvas) plotGridDot(metrics rasterMetrics, x, y float64, role Role) {
	gx := int(math.Floor(x))
	gy := int(math.Floor(y))
	if gx < 0 {
		gx = 0
	} else if gx >= metrics.unitsX {
		gx = metrics.unitsX - 1
	}
	if gy < 0 {
		gy = 0
	} else if gy >= metrics.unitsY {
		gy = metrics.unitsY - 1
	}
	col := gx / brailleDotsX
	row := gy / brailleDotsY
	index := row*c.width + col
	if index < 0 || index >= len(c.roles) {
		return
	}
	if (role == RoleTrackVector || role == RoleObservedFlightPath || role == RoleReferenceRoute) &&
		c.roles[index] == RoleReference && c.glyphs[index] == referenceGlyph {
		return
	}
	if role.Priority() > c.roles[index].Priority() {
		c.roles[index] = role
	}
	c.dots[index] |= brailleBit(gx%brailleDotsX, gy%brailleDotsY)
	if c.glyphs[index] != 0 {
		c.glyphs[index] = 0
		c.occupied[index] = false
	}
}

func (c *sceneCanvas) blockPathCellsFromLabels() {
	for index, role := range c.roles {
		if role == RoleObservedFlightPath || role == RoleReferenceRoute {
			c.occupied[index] = true
		}
	}
}

func (c *sceneCanvas) referenceCell(metrics rasterMetrics, camera Camera) (col, row int, ok bool) {
	x, y := metrics.gridFromProjected(Point{}, camera)
	return metrics.cellFromGrid(x, y)
}

func (c *sceneCanvas) frame() Frame {
	cells := make([]Cell, len(c.roles))
	for index, role := range c.roles {
		if c.glyphs[index] != 0 {
			cells[index] = Cell{Rune: c.glyphs[index], Role: role}
			continue
		}
		if c.dots[index] != 0 {
			cells[index] = Cell{Rune: rune(0x2800 + int(c.dots[index])), Role: role}
			continue
		}
		cells[index] = Cell{}
	}
	return Frame{Width: c.width, Height: c.height, Cells: cells}
}

type canvasInkPrefix struct {
	width  int
	height int
	sums   []int
}

func buildCanvasInkPrefix(canvas *sceneCanvas) canvasInkPrefix {
	stride := canvas.width + 1
	sums := make([]int, stride*(canvas.height+1))
	for row := 0; row < canvas.height; row++ {
		rowSum := 0
		for col := 0; col < canvas.width; col++ {
			if canvas.dots[row*canvas.width+col] != 0 {
				rowSum++
			}
			sums[(row+1)*stride+col+1] = sums[row*stride+col+1] + rowSum
		}
	}
	return canvasInkPrefix{width: canvas.width, height: canvas.height, sums: sums}
}

func (p canvasInkPrefix) rectInk(col, row, width int) int {
	if width <= 0 || col < 0 || row < 0 || row >= p.height || col+width > p.width {
		return 0
	}
	stride := p.width + 1
	return p.sums[(row+1)*stride+col+width] -
		p.sums[row*stride+col+width] -
		p.sums[(row+1)*stride+col] +
		p.sums[row*stride+col]
}

type projectedAircraft struct {
	aircraft Aircraft
	point    Point
	col      int
	row      int
	visible  bool
}

func projectAircraft(metrics rasterMetrics, opts StaticOptions, aircraft []Aircraft) []projectedAircraft {
	projected := make([]projectedAircraft, 0, len(aircraft))
	for _, item := range aircraft {
		entry := projectedAircraft{aircraft: item}
		if !validCoordinates(item.Lat, item.Lon) {
			projected = append(projected, entry)
			continue
		}
		east, north, ok := geo.ProjectAzimuthalEquidistant(
			item.Lat, item.Lon, opts.ReferenceLat, opts.ReferenceLon,
		)
		if !ok || !finite(east) || !finite(north) {
			projected = append(projected, entry)
			continue
		}
		point := Point{EastNM: east, NorthNM: north}
		x, y := metrics.gridFromProjected(point, opts.Camera)
		col, row, visible := metrics.cellFromGrid(x, y)
		entry.point = point
		entry.col, entry.row, entry.visible = col, row, visible
		projected = append(projected, entry)
	}
	return projected
}

func renderTrackVectors(canvas *sceneCanvas, metrics rasterMetrics, opts StaticOptions,
	projected []projectedAircraft, antipode unitVector) {
	for _, entry := range projected {
		item := entry.aircraft
		if !entry.visible || item.OnGround || !item.Current || item.Track == nil {
			continue
		}
		track := *item.Track
		if !finite(track) || track < 0 || track > 360 {
			continue
		}
		distanceNM := trackVectorLengthDots * opts.Camera.Scale
		destLat, destLon, ok := geo.DestinationPoint(item.Lat, item.Lon, track, distanceNM)
		if !ok {
			continue
		}
		if segmentApproachesAntipode(item.Lat, item.Lon, destLat, destLon, antipode) {
			continue
		}
		east, north, ok := geo.ProjectAzimuthalEquidistant(
			destLat, destLon, opts.ReferenceLat, opts.ReferenceLon,
		)
		if !ok || !finite(east) || !finite(north) {
			continue
		}
		x0, y0 := metrics.gridFromProjected(entry.point, opts.Camera)
		x1, y1 := metrics.gridFromProjected(Point{EastNM: east, NorthNM: north}, opts.Camera)
		rasterizeClippedSegmentWith(metrics, x0, y0, x1, y1, 0, dashPattern{},
			func(float64, float64) Role { return RoleTrackVector },
			func(metrics rasterMetrics, x, y float64, role Role) {
				canvas.plotGridDot(metrics, x, y, role)
			})
	}
}

func aircraftMarkerGlyph(item Aircraft) rune {
	if item.Selected {
		return '◉'
	}
	if !item.Current {
		return '○'
	}
	if item.OnGround {
		return '■'
	}
	return '●'
}

func aircraftRole(item Aircraft) Role {
	if item.Selected {
		return RoleAircraftSelected
	}
	if item.Current {
		return RoleAircraftCurrent
	}
	return RoleAircraftRetained
}

func placeAircraft(canvas *sceneCanvas, projected []projectedAircraft) {
	for _, wantSelected := range []bool{false, true} {
		for _, entry := range projected {
			if !entry.visible || entry.aircraft.Selected != wantSelected {
				continue
			}
			canvas.putGlyph(entry.col, entry.row,
				aircraftMarkerGlyph(entry.aircraft), aircraftRole(entry.aircraft))
		}
	}
	for _, wantSelected := range []bool{true, false} {
		for _, entry := range projected {
			if !entry.visible || entry.aircraft.Selected != wantSelected {
				continue
			}
			placeCallsign(canvas, entry)
		}
	}
}

func placeCallsign(canvas *sceneCanvas, entry projectedAircraft) {
	text := entry.aircraft.Label
	if text == "" {
		return
	}
	if entry.aircraft.Selected {
		text = "[" + text + "]"
	}
	width := utf8.RuneCountInString(text)
	if width == 0 {
		return
	}
	candidates := [][2]int{
		{entry.col + 1, entry.row},
		{entry.col - width, entry.row},
		{entry.col, entry.row - 1},
		{entry.col, entry.row + 1},
	}
	role := aircraftRole(entry.aircraft)
	for _, candidate := range candidates {
		if canvas.labelFits(width, candidate[0], candidate[1], 0) {
			canvas.writeText(text, candidate[0], candidate[1], role)
			return
		}
	}
}

func placeCountryLabels(canvas *sceneCanvas, plan countryLabelPlan, ink canvasInkPrefix) {
	for _, country := range plan.Countries {
		width := utf8.RuneCountInString(country.Name)
		if width == 0 {
			continue
		}
		best := -1
		for index, candidate := range country.Candidates {
			if !canvas.labelFits(width, candidate.Col, candidate.Row, countryLabelMargin) {
				continue
			}
			if best == -1 || countryCandidateBetter(candidate, country.Candidates[best], width, ink) {
				best = index
			}
		}
		if best < 0 {
			continue
		}
		chosen := country.Candidates[best]
		canvas.writeText(country.Name, chosen.Col, chosen.Row, RoleCountryLabel)
	}
}

func countryCandidateBetter(candidate, current countryLabelCandidate, width int, ink canvasInkPrefix) bool {
	if candidate.Anchor != current.Anchor {
		return candidate.Anchor
	}
	if candidate.Clearance != current.Clearance {
		return candidate.Clearance > current.Clearance
	}
	if candidate.Proximity != current.Proximity {
		return candidate.Proximity < current.Proximity
	}
	candidateInk := ink.rectInk(candidate.Col, candidate.Row, width)
	currentInk := ink.rectInk(current.Col, current.Row, width)
	if candidateInk != currentInk {
		return candidateInk < currentInk
	}
	if candidate.Row != current.Row {
		return candidate.Row < current.Row
	}
	return candidate.Col < current.Col
}
