package mapview

import "math"

const (
	minimumFitSpanNM   = 1.0
	maxFitCoordinateNM = 1e9
)

// FitBounds returns a north-up camera that fits projected east/north bounds
// with the standard viewport margin and Braille cell-aspect correction. The
// bounds are normalised if reversed. Degenerate bounds use a small deterministic
// minimum span; invalid, empty or absurd inputs return the zero Camera.
func FitBounds(viewport Viewport, minEast, minNorth, maxEast, maxNorth float64) Camera {
	return fitBounds(viewport, minEast, minNorth, maxEast, maxNorth, DefaultCellAspect)
}

// FitBoundsWithCellAspect returns FitBounds using an explicit terminal cell
// aspect (height/width). Non-positive or non-finite values use
// DefaultCellAspect, preserving the default FitBounds output.
func FitBoundsWithCellAspect(viewport Viewport, minEast, minNorth, maxEast, maxNorth, cellAspect float64) Camera {
	return fitBounds(viewport, minEast, minNorth, maxEast, maxNorth, cellAspect)
}

// FitCameraWithCellAspect returns a coverage-circle fit using an explicit
// terminal cell aspect. Non-positive or non-finite values use
// DefaultCellAspect.
func FitCameraWithCellAspect(viewport Viewport, coverageNM, cellAspect float64) Camera {
	return fitCamera(viewport, coverageNM, cellAspect)
}

func fitBounds(viewport Viewport, minEast, minNorth, maxEast, maxNorth, cellAspect float64) Camera {
	if !viewport.Valid() {
		return Camera{}
	}
	for _, value := range []float64{minEast, minNorth, maxEast, maxNorth} {
		if !finite(value) || math.Abs(value) > maxFitCoordinateNM {
			return Camera{}
		}
	}
	if minEast > maxEast {
		minEast, maxEast = maxEast, minEast
	}
	if minNorth > maxNorth {
		minNorth, maxNorth = maxNorth, minNorth
	}
	spanEast := maxEast - minEast
	spanNorth := maxNorth - minNorth
	if !finite(spanEast) || !finite(spanNorth) || spanEast < 0 || spanNorth < 0 {
		return Camera{}
	}
	centerEast := minEast + spanEast/2
	centerNorth := minNorth + spanNorth/2
	if spanEast == 0 && spanNorth == 0 {
		spanEast, spanNorth = minimumFitSpanNM, minimumFitSpanNM
	}
	metrics := metricsFor(viewport, cellAspect)
	horizontal := spanEast / float64(metrics.unitsX)
	vertical := spanNorth / (float64(metrics.unitsY) * metrics.verticalRatio)
	scale := math.Max(horizontal, vertical) * defaultFitMargin
	if !finite(scale) || scale <= 0 {
		return Camera{}
	}
	if !finite(centerEast) || !finite(centerNorth) {
		return Camera{}
	}
	camera := Camera{CenterEastNM: centerEast, CenterNorthNM: centerNorth, Scale: scale}
	if !camera.valid() {
		return Camera{}
	}
	return camera
}

// FitPoints returns a north-up camera that fits all provided projected points
// with the standard viewport margin and Braille cell-aspect correction. Empty
// or invalid point sets return the zero Camera; one-point or coincident sets
// return a deterministic valid camera centered on that point.
func FitPoints(viewport Viewport, points []Point) Camera {
	return FitPointsWithCellAspect(viewport, points, DefaultCellAspect)
}

// FitPointsWithCellAspect returns FitPoints using an explicit terminal cell
// aspect (height/width). Non-positive or non-finite values use
// DefaultCellAspect.
func FitPointsWithCellAspect(viewport Viewport, points []Point, cellAspect float64) Camera {
	if len(points) == 0 || !viewport.Valid() {
		return Camera{}
	}
	minEast, maxEast := points[0].EastNM, points[0].EastNM
	minNorth, maxNorth := points[0].NorthNM, points[0].NorthNM
	for _, point := range points {
		if !finite(point.EastNM) || !finite(point.NorthNM) ||
			math.Abs(point.EastNM) > maxFitCoordinateNM || math.Abs(point.NorthNM) > maxFitCoordinateNM {
			return Camera{}
		}
		if point.EastNM < minEast {
			minEast = point.EastNM
		}
		if point.EastNM > maxEast {
			maxEast = point.EastNM
		}
		if point.NorthNM < minNorth {
			minNorth = point.NorthNM
		}
		if point.NorthNM > maxNorth {
			maxNorth = point.NorthNM
		}
	}
	return FitBoundsWithCellAspect(viewport, minEast, minNorth, maxEast, maxNorth, cellAspect)
}
