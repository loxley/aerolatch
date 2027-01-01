package mapview

import (
	"math"
	"sort"
	"sync"
	"unicode/utf8"

	"aerolatch/internal/geo"
	"aerolatch/internal/geodata"
)

const (
	maxCountryLabelCandidates = 128
	countryLabelMargin        = 1
	countryLabelEarthRadiusNM = 3440.065
	countryLabelCullMarginNM  = 1e-6
)

type countryLabelCandidate struct {
	Col       int
	Row       int
	Clearance int
	Proximity float64
	Anchor    bool
}

type countryLabelCountryPlan struct {
	Name       string
	Candidates []countryLabelCandidate
}

type countryLabelPlan struct {
	Countries []countryLabelCountryPlan
}

type countryLabelKey struct {
	countryIdentity uint64
	referenceLat    float64
	referenceLon    float64
	coverageNM      float64
	width           int
	height          int
	cellAspect      float64
	centerEastNM    float64
	centerNorthNM   float64
	scale           float64
	layers          LayerMask
}

func makeCountryLabelKey(countries *geodata.CountryDataset, opts StaticOptions, metrics rasterMetrics) countryLabelKey {
	return countryLabelKey{
		countryIdentity: countries.Identity(),
		referenceLat:    opts.ReferenceLat,
		referenceLon:    opts.ReferenceLon,
		coverageNM:      opts.CoverageNM,
		width:           opts.Viewport.Width,
		height:          opts.Viewport.Height,
		cellAspect:      metrics.cellAspect,
		centerEastNM:    opts.Camera.CenterEastNM,
		centerNorthNM:   opts.Camera.CenterNorthNM,
		scale:           opts.Camera.Scale,
		layers:          opts.Layers,
	}
}

// CountryLabelCacheStats is a snapshot of country label candidate cache counters.
type CountryLabelCacheStats struct {
	Entries    int
	MaxEntries int
	Hits       int
	Misses     int
	Evictions  int
}

type countryLabelCache struct {
	mu         sync.Mutex
	maxEntries int
	entries    map[countryLabelKey]countryLabelPlan
	order      []countryLabelKey
	hits       int
	misses     int
	evictions  int
}

func newCountryLabelCache(maxEntries int) *countryLabelCache {
	if maxEntries <= 0 {
		maxEntries = DefaultCacheEntries
	}
	return &countryLabelCache{
		maxEntries: maxEntries,
		entries:    make(map[countryLabelKey]countryLabelPlan, maxEntries),
	}
}

func (c *countryLabelCache) get(key countryLabelKey) (countryLabelPlan, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	plan, ok := c.entries[key]
	if !ok {
		c.misses++
		return countryLabelPlan{}, false
	}
	c.hits++
	c.touchLocked(key)
	return plan, true
}

func (c *countryLabelCache) put(key countryLabelKey, plan countryLabelPlan) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.entries[key]; exists {
		c.entries[key] = plan
		c.touchLocked(key)
		return
	}
	if len(c.entries) >= c.maxEntries {
		oldest := c.order[0]
		c.order = c.order[1:]
		delete(c.entries, oldest)
		c.evictions++
	}
	c.entries[key] = plan
	c.order = append(c.order, key)
}

func (c *countryLabelCache) touchLocked(key countryLabelKey) {
	for i, existing := range c.order {
		if existing == key {
			copy(c.order[i:], c.order[i+1:])
			c.order[len(c.order)-1] = key
			return
		}
	}
}

func (c *countryLabelCache) stats() CountryLabelCacheStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return CountryLabelCacheStats{
		Entries:    len(c.entries),
		MaxEntries: c.maxEntries,
		Hits:       c.hits,
		Misses:     c.misses,
		Evictions:  c.evictions,
	}
}

type projectedCellPoint struct {
	x float64
	y float64
}

func projectToCell(ring geodata.CountryRing, index int, opts StaticOptions, metrics rasterMetrics) (projectedCellPoint, bool) {
	lon, lat, ok := ring.Point(index)
	if !ok {
		return projectedCellPoint{}, false
	}
	east, north, ok := geo.ProjectAzimuthalEquidistant(lat, lon, opts.ReferenceLat, opts.ReferenceLon)
	if !ok || !finite(east) || !finite(north) {
		return projectedCellPoint{}, false
	}
	gx, gy := metrics.gridFromProjected(Point{EastNM: east, NorthNM: north}, opts.Camera)
	if !finite(gx) || !finite(gy) {
		return projectedCellPoint{}, false
	}
	return projectedCellPoint{x: gx / float64(brailleDotsX), y: gy / float64(brailleDotsY)}, true
}

func countryVisibleMask(country geodata.Country, opts StaticOptions, metrics rasterMetrics, viewportRadiusNM float64) ([]bool, bool) {
	width, height := opts.Viewport.Width, opts.Viewport.Height
	var mask []bool
	var points []projectedCellPoint
	hasGeometry := false
	for pi := 0; pi < country.PolygonCount(); pi++ {
		polygon, ok := country.Polygon(pi)
		if !ok {
			continue
		}
		for ri := 0; ri < polygon.RingCount(); ri++ {
			ring, ok := polygon.Ring(ri)
			if !ok || ring.Len() < 4 {
				return nil, false
			}
			if ringOutsideViewportCap(ring, opts, viewportRadiusNM) {
				continue
			}
			if cap(points) < ring.Len() {
				points = make([]projectedCellPoint, ring.Len())
			} else {
				points = points[:ring.Len()]
			}
			for i := 0; i < ring.Len(); i++ {
				point, ok := projectToCell(ring, i, opts, metrics)
				if !ok {
					return nil, false
				}
				points[i] = point
			}
			if mask == nil {
				mask = make([]bool, width*height)
			}
			rasterizeCountryRingMask(mask, width, height, points)
			hasGeometry = true
		}
	}
	if !hasGeometry || mask == nil {
		return nil, false
	}
	return mask, true
}

func rasterizeCountryRingMask(mask []bool, width, height int, points []projectedCellPoint) {
	if len(points) < 4 {
		return
	}
	minX, maxX := points[0].x, points[0].x
	minY, maxY := points[0].y, points[0].y
	for _, point := range points[1:] {
		if point.x < minX {
			minX = point.x
		}
		if point.x > maxX {
			maxX = point.x
		}
		if point.y < minY {
			minY = point.y
		}
		if point.y > maxY {
			maxY = point.y
		}
	}
	if maxX < 0.5 || minX > float64(width)-0.5 || maxY < 0.5 || minY > float64(height)-0.5 {
		return
	}
	startRow := int(math.Ceil(minY - 0.5))
	if startRow < 0 {
		startRow = 0
	}
	endRow := int(math.Floor(maxY - 0.5))
	if endRow >= height {
		endRow = height - 1
	}
	if startRow > endRow {
		return
	}
	var intersections []float64
	for row := startRow; row <= endRow; row++ {
		y := float64(row) + 0.5
		intersections = intersections[:0]
		for i := 0; i < len(points); i++ {
			j := i + 1
			if j == len(points) {
				j = 0
			}
			a, b := points[i], points[j]
			if (a.y > y) == (b.y > y) {
				continue
			}
			intersections = append(intersections, a.x+(y-a.y)*(b.x-a.x)/(b.y-a.y))
		}
		if len(intersections) < 2 {
			continue
		}
		sort.Float64s(intersections)
		for i := 0; i+1 < len(intersections); i += 2 {
			startX, endX := intersections[i], intersections[i+1]
			if endX <= 0.5 || startX >= float64(width)-0.5 {
				continue
			}
			startCol := 0
			if startX > 0.5 {
				startCol = int(math.Ceil(startX - 0.5))
			}
			endCol := width
			if endX < float64(width)-0.5 {
				endCol = int(math.Ceil(endX - 0.5))
			}
			if startCol < 0 {
				startCol = 0
			}
			if endCol > width {
				endCol = width
			}
			if endCol <= startCol {
				continue
			}
			for col := startCol; col < endCol; col++ {
				index := row*width + col
				mask[index] = !mask[index]
			}
		}
	}
}

func buildMaskPrefix(mask []bool, width, height int) []int {
	prefix := make([]int, (width+1)*(height+1))
	stride := width + 1
	for row := 0; row < height; row++ {
		rowSum := 0
		for col := 0; col < width; col++ {
			if mask[row*width+col] {
				rowSum++
			}
			prefix[(row+1)*stride+col+1] = prefix[row*stride+col+1] + rowSum
		}
	}
	return prefix
}

func rectAllInside(prefix []int, width, col, row, labelWidth, labelHeight int) bool {
	if col < 0 || row < 0 || labelWidth <= 0 || labelHeight <= 0 || col+labelWidth > width {
		return false
	}
	stride := width + 1
	height := (len(prefix) / stride) - 1
	if row+labelHeight > height {
		return false
	}
	sum := prefix[(row+labelHeight)*stride+col+labelWidth] -
		prefix[row*stride+col+labelWidth] -
		prefix[(row+labelHeight)*stride+col] +
		prefix[row*stride+col]
	return sum == labelWidth*labelHeight
}

func countryMaskClearance(mask []bool, width, height int) []int {
	maxDistance := width + height + 2
	dist := make([]int, len(mask))
	queue := make([]int, 0, len(mask))
	for index, inside := range mask {
		if inside {
			dist[index] = maxDistance
		} else {
			queue = append(queue, index)
		}
	}
	for head := 0; head < len(queue); head++ {
		index := queue[head]
		row, col := index/width, index%width
		nextDistance := dist[index] + 1
		if row > 0 {
			next := index - width
			if dist[next] > nextDistance {
				dist[next] = nextDistance
				queue = append(queue, next)
			}
		}
		if row+1 < height {
			next := index + width
			if dist[next] > nextDistance {
				dist[next] = nextDistance
				queue = append(queue, next)
			}
		}
		if col > 0 {
			next := index - 1
			if dist[next] > nextDistance {
				dist[next] = nextDistance
				queue = append(queue, next)
			}
		}
		if col+1 < width {
			next := index + 1
			if dist[next] > nextDistance {
				dist[next] = nextDistance
				queue = append(queue, next)
			}
		}
	}
	return dist
}

func countryContainsAntipode(country geodata.Country, opts StaticOptions) bool {
	lat := -opts.ReferenceLat
	lon := opts.ReferenceLon + 180
	if lon > 180 {
		lon -= 360
	} else if lon < -180 {
		lon += 360
	}
	return country.Contains(lat, lon)
}

func buildCountryLabelPlan(countries *geodata.CountryDataset, opts StaticOptions, metrics rasterMetrics) countryLabelPlan {
	if countries == nil {
		return countryLabelPlan{}
	}
	width, height := opts.Viewport.Width, opts.Viewport.Height
	viewportRadiusNM := viewportCapRadiusNM(metrics, opts.Camera)
	var plan countryLabelPlan
	for ci := 0; ci < countries.CountryCount(); ci++ {
		country, ok := countries.Country(ci)
		if !ok {
			continue
		}
		// A polygon containing the projection antipode maps around the viewport
		// and would rasterize as a false label over unrelated cells.
		if countryContainsAntipode(country, opts) {
			continue
		}
		name := country.Name()
		labelWidth := utf8.RuneCountInString(name)
		if labelWidth == 0 || labelWidth > width {
			continue
		}
		mask, ok := countryVisibleMask(country, opts, metrics, viewportRadiusNM)
		if !ok {
			continue
		}
		insideCount := 0
		sumX, sumY := 0.0, 0.0
		for row := 0; row < height; row++ {
			for col := 0; col < width; col++ {
				if mask[row*width+col] {
					insideCount++
					sumX += float64(col) + 0.5
					sumY += float64(row) + 0.5
				}
			}
		}
		if insideCount == 0 {
			continue
		}
		centroidX, centroidY := sumX/float64(insideCount), sumY/float64(insideCount)
		anchorLon, anchorLat := country.Anchor()
		anchorX, anchorY, anchorOK := 0.0, 0.0, false
		if east, north, projected := geo.ProjectAzimuthalEquidistant(anchorLat, anchorLon,
			opts.ReferenceLat, opts.ReferenceLon); projected && finite(east) && finite(north) {
			gx, gy := metrics.gridFromProjected(Point{EastNM: east, NorthNM: north}, opts.Camera)
			if finite(gx) && finite(gy) {
				anchorX, anchorY = gx/float64(brailleDotsX), gy/float64(brailleDotsY)
				anchorCellCol, anchorCellRow := int(math.Floor(anchorX)), int(math.Floor(anchorY))
				if anchorCellCol >= 0 && anchorCellCol < width && anchorCellRow >= 0 && anchorCellRow < height &&
					mask[anchorCellRow*width+anchorCellCol] && country.Contains(anchorLat, anchorLon) {
					anchorOK = true
				}
			}
		}
		targetX, targetY := centroidX, centroidY
		if anchorOK {
			targetX, targetY = anchorX, anchorY
		}
		prefix := buildMaskPrefix(mask, width, height)
		clearance := countryMaskClearance(mask, width, height)

		var candidates []countryLabelCandidate
		anchorCol := 0
		if anchorOK {
			anchorCol = int(math.Round(anchorX - float64(labelWidth)/2))
			anchorRow := int(math.Floor(anchorY))
			if rectAllInside(prefix, width, anchorCol, anchorRow, labelWidth, 1) {
				clear := clearanceAt(clearance, width, height, anchorCol, anchorRow, labelWidth)
				candidates = append(candidates, countryLabelCandidate{
					Col:       anchorCol,
					Row:       anchorRow,
					Clearance: clear,
					Proximity: 0,
					Anchor:    true,
				})
			}
		}
		for row := 0; row < height; row++ {
			for col := 0; col+labelWidth <= width; col++ {
				if anchorOK && col == anchorCol && row == int(math.Floor(anchorY)) {
					continue
				}
				if !rectAllInside(prefix, width, col, row, labelWidth, 1) {
					continue
				}
				clear := clearanceAt(clearance, width, height, col, row, labelWidth)
				centerX := float64(col) + float64(labelWidth)/2
				centerY := float64(row) + 0.5
				dx, dy := centerX-targetX, centerY-targetY
				candidates = append(candidates, countryLabelCandidate{
					Col:       col,
					Row:       row,
					Clearance: clear,
					Proximity: dx*dx + dy*dy,
				})
			}
		}
		if len(candidates) == 0 {
			continue
		}
		sort.SliceStable(candidates, func(i, j int) bool {
			a, b := candidates[i], candidates[j]
			if a.Anchor != b.Anchor {
				return a.Anchor
			}
			if a.Clearance != b.Clearance {
				return a.Clearance > b.Clearance
			}
			if a.Proximity != b.Proximity {
				return a.Proximity < b.Proximity
			}
			if a.Row != b.Row {
				return a.Row < b.Row
			}
			return a.Col < b.Col
		})
		if len(candidates) > maxCountryLabelCandidates {
			candidates = candidates[:maxCountryLabelCandidates]
		}
		plan.Countries = append(plan.Countries, countryLabelCountryPlan{
			Name:       name,
			Candidates: candidates,
		})
	}
	return plan
}

func clearanceAt(clearance []int, width, height, col, row, labelWidth int) int {
	countryClear := clearance[row*width+col]
	for c := 1; c < labelWidth; c++ {
		if d := clearance[row*width+col+c]; d < countryClear {
			countryClear = d
		}
	}
	viewportClear := col
	if right := width - (col + labelWidth); right < viewportClear {
		viewportClear = right
	}
	if row < viewportClear {
		viewportClear = row
	}
	if bottom := height - 1 - row; bottom < viewportClear {
		viewportClear = bottom
	}
	if viewportClear < countryClear {
		return viewportClear
	}
	return countryClear
}
