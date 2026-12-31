package mapview

import "math"

const (
	// DefaultCellAspect is the physical height/width ratio of a terminal cell.
	DefaultCellAspect = 2.0
	brailleDotsX      = 2
	brailleDotsY      = 4
	defaultFitMargin  = 1.12
	maxZoomIn         = 16.0
	maxZoomOut        = 2.0
)

// Camera maps projected nautical-mile coordinates to the Braille dot grid.
// Scale is nautical miles per horizontal dot; vertical dots use the cell
// aspect correction.
type Camera struct {
	CenterEastNM  float64
	CenterNorthNM float64
	Scale         float64
}

func (c Camera) valid() bool {
	return finite(c.CenterEastNM) && finite(c.CenterNorthNM) &&
		finite(c.Scale) && c.Scale > 0
}

type rasterMetrics struct {
	viewport      Viewport
	cellAspect    float64
	unitsX        int
	unitsY        int
	verticalRatio float64
}

func metricsFor(viewport Viewport, cellAspect float64) rasterMetrics {
	if cellAspect <= 0 || !finite(cellAspect) {
		cellAspect = DefaultCellAspect
	}
	return rasterMetrics{
		viewport:      viewport,
		cellAspect:    cellAspect,
		unitsX:        viewport.Width * brailleDotsX,
		unitsY:        viewport.Height * brailleDotsY,
		verticalRatio: cellAspect * float64(brailleDotsX) / float64(brailleDotsY),
	}
}

func (m rasterMetrics) gridFromProjected(p Point, cam Camera) (x, y float64) {
	x = float64(m.unitsX)/2 + (p.EastNM-cam.CenterEastNM)/cam.Scale
	y = float64(m.unitsY)/2 - (p.NorthNM-cam.CenterNorthNM)/(cam.Scale*m.verticalRatio)
	return x, y
}

func (m rasterMetrics) projectedFromGrid(x, y float64, cam Camera) Point {
	return Point{
		EastNM:  cam.CenterEastNM + (x-float64(m.unitsX)/2)*cam.Scale,
		NorthNM: cam.CenterNorthNM - (y-float64(m.unitsY)/2)*cam.Scale*m.verticalRatio,
	}
}

func (m rasterMetrics) cellFromGrid(x, y float64) (col, row int, ok bool) {
	col = int(math.Floor(x / brailleDotsX))
	row = int(math.Floor(y / brailleDotsY))
	if col < 0 || col >= m.viewport.Width || row < 0 || row >= m.viewport.Height {
		return 0, 0, false
	}
	return col, row, true
}

// FitCamera builds a north-up camera centered on the reference point that fits
// the coverage circle into the Braille viewport with a margin.
func FitCamera(viewport Viewport, coverageNM float64) Camera {
	return fitCamera(viewport, coverageNM, DefaultCellAspect)
}

func fitCamera(viewport Viewport, coverageNM, cellAspect float64) Camera {
	if !viewport.Valid() || !finite(coverageNM) || coverageNM <= 0 {
		return Camera{}
	}
	metrics := metricsFor(viewport, cellAspect)
	halfWidth := float64(metrics.unitsX) / 2
	halfHeight := float64(metrics.unitsY) / 2 * metrics.verticalRatio
	halfExtent := math.Min(halfWidth, halfHeight)
	if halfExtent <= 0 {
		return Camera{}
	}
	return Camera{Scale: coverageNM * defaultFitMargin / halfExtent}
}

// Pan moves the camera center by projected nautical miles.
func (c Camera) Pan(eastNM, northNM float64) Camera {
	if !finite(eastNM) || !finite(northNM) {
		return c
	}
	c.CenterEastNM += eastNM
	c.CenterNorthNM += northNM
	return c
}

// Zoom zooms in for factors above one and out for factors below one. It leaves
// the camera unchanged for invalid factors.
func (c Camera) Zoom(factor float64) Camera {
	if !finite(factor) || factor <= 0 {
		return c
	}
	c.Scale /= factor
	return c
}

// Clamp bounds the camera scale and center relative to the fit view for the
// coverage circle. Invalid cameras reset to the fit view.
func (c Camera) Clamp(viewport Viewport, coverageNM float64) Camera {
	fit := FitCamera(viewport, coverageNM)
	if !fit.valid() {
		return Camera{}
	}
	if !c.valid() {
		return fit
	}
	minScale := fit.Scale / maxZoomIn
	maxScale := fit.Scale * maxZoomOut
	if c.Scale < minScale {
		c.Scale = minScale
	} else if c.Scale > maxScale {
		c.Scale = maxScale
	}
	if radius := math.Hypot(c.CenterEastNM, c.CenterNorthNM); radius > coverageNM && radius > 0 {
		scale := coverageNM / radius
		c.CenterEastNM *= scale
		c.CenterNorthNM *= scale
	}
	return c
}

// Reset returns the fit camera for the viewport and coverage radius.
func (c Camera) Reset(viewport Viewport, coverageNM float64) Camera {
	return FitCamera(viewport, coverageNM)
}

func finite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}
