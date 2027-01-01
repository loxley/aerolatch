package mapview

import (
	"math"
	"strconv"
	"strings"
)

const (
	ScaleMinWidth                  = 50
	ScaleMinBodyHeight             = 10
	ScaleMinBarCells               = 4
	ScaleMaxBarCells               = 10
	ScaleTargetBarCells            = 6
	ScaleApproxDistortionTolerance = 0.005
	ScaleOriginToleranceNM         = 1e-9
	ScaleHelpText                  = "AEQD scale is exact radially at the projection origin and approximate elsewhere; panning, long-haul routes and tangential distortion can make the scale approximate."
	mapScaleEarthRadiusNM          = 3440.065
)

// ScaleBar is a deterministic scale selection for the current camera and
// viewport, with unambiguous exact/approximate wording metadata.
type ScaleBar struct {
	QuantumNM   float64
	Cells       int
	Approximate bool
}

// ScaleVisible reports whether a compact scale line fits the map layout.
func ScaleVisible(width, bodyHeight int) bool {
	return width >= ScaleMinWidth && bodyHeight >= ScaleMinBodyHeight
}

// ScaleMaxCellsForWidth returns the compact bar cell limit for a width.
func ScaleMaxCellsForWidth(width int) int {
	if width <= 0 {
		return 0
	}
	cells := width / 6
	if cells > ScaleMaxBarCells {
		cells = ScaleMaxBarCells
	}
	if cells < ScaleMinBarCells {
		return 0
	}
	return cells
}

func formatMapScaleNM(nm float64) string {
	if !finite(nm) || nm <= 0 {
		return "0"
	}
	if nm >= 1 && math.Abs(nm-math.Round(nm)) < 1e-9 {
		if nm <= 1e15 {
			return strconv.FormatFloat(math.Round(nm), 'f', 0, 64)
		}
		return strconv.FormatFloat(nm, 'g', -1, 64)
	}
	exponent := int(math.Floor(math.Log10(nm)))
	decimals := 0
	if exponent < 0 {
		decimals = -exponent
	}
	if decimals > 6 {
		return strconv.FormatFloat(nm, 'g', -1, 64)
	}
	value := strconv.FormatFloat(nm, 'f', decimals, 64)
	if strings.Contains(value, ".") {
		value = strings.TrimRight(value, "0")
		value = strings.TrimRight(value, ".")
	}
	if value == "" || value == "0" {
		return strconv.FormatFloat(nm, 'g', -1, 64)
	}
	return value
}

func formatMapScaleBar(cells int) string {
	dashes := cells - 2
	if dashes < 1 {
		dashes = 1
	}
	return "├" + strings.Repeat("─", dashes) + "┤"
}

// Label returns the selected quantum with units, for example "20 nm".
func (s ScaleBar) Label() string {
	return formatMapScaleNM(s.QuantumNM) + " nm"
}

// Bar returns the compact bracketed scale bar for the selected cells.
func (s ScaleBar) Bar() string {
	return formatMapScaleBar(s.Cells)
}

// Wording returns unambiguous exact or approximate scale wording.
func (s ScaleBar) Wording() string {
	if s.Approximate {
		return "Scale ~" + s.Label()
	}
	return "Scale " + s.Label()
}

func chooseMapScale(scale float64, width int) (ScaleBar, bool) {
	if !finite(scale) || scale <= 0 {
		return ScaleBar{}, false
	}
	maxCells := ScaleMaxCellsForWidth(width)
	if maxCells < ScaleMinBarCells {
		return ScaleBar{}, false
	}
	targetCells := ScaleTargetBarCells
	if targetCells > maxCells {
		targetCells = maxCells
	}
	desiredNM := float64(targetCells) * 2 * scale
	if !finite(desiredNM) || desiredNM <= 0 {
		return ScaleBar{}, false
	}
	exponent := int(math.Floor(math.Log10(desiredNM)))
	best := ScaleBar{}
	bestScore := 0.0
	found := false
	for e := exponent - 2; e <= exponent+2; e++ {
		power := math.Pow(10, float64(e))
		for _, mantissa := range []float64{1, 2, 5} {
			nm := mantissa * power
			if !finite(nm) || nm <= 0 {
				continue
			}
			ratio := math.Round(nm / (2 * scale))
			if !finite(ratio) || ratio < float64(ScaleMinBarCells) || ratio > float64(maxCells) {
				continue
			}
			cells := int(ratio)
			score := math.Abs(math.Log(nm / desiredNM))
			if !found || score < bestScore-1e-12 || (math.Abs(score-bestScore) <= 1e-12 && nm < best.QuantumNM) {
				best = ScaleBar{QuantumNM: nm, Cells: cells}
				bestScore = score
				found = true
			}
		}
	}
	return best, found
}

func mapScaleApproximateWithCellAspect(camera Camera, viewport Viewport, cellAspect float64) bool {
	if !camera.valid() || !viewport.Valid() {
		return true
	}
	if math.Hypot(camera.CenterEastNM, camera.CenterNorthNM) > ScaleOriginToleranceNM {
		return true
	}
	metrics := metricsFor(viewport, cellAspect)
	radius := viewportCapRadiusNM(metrics, camera)
	if !finite(radius) || radius < 0 {
		return true
	}
	if radius == 0 {
		return false
	}
	theta := radius / mapScaleEarthRadiusNM
	if !finite(theta) || theta <= 0 {
		return false
	}
	if theta >= math.Pi-1e-9 {
		return true
	}
	tangential := theta / math.Sin(theta)
	return math.Abs(tangential-1) > ScaleApproxDistortionTolerance
}

// FitScaleBar selects a nice nautical-mile quantum and compact bar for the
// camera/viewport and reports whether AEQD scale is approximate. Widths below
// the compact threshold return ok=false; use FitScaleBarForLayout to include
// the body-height hiding threshold.
func FitScaleBar(camera Camera, viewport Viewport) (ScaleBar, bool) {
	return FitScaleBarWithCellAspect(camera, viewport, DefaultCellAspect)
}

// FitScaleBarWithCellAspect selects a scale quantum and exact/approximate
// classification using an explicit cell aspect (height/width). Non-positive or
// non-finite values use DefaultCellAspect.
func FitScaleBarWithCellAspect(camera Camera, viewport Viewport, cellAspect float64) (ScaleBar, bool) {
	if !viewport.Valid() || viewport.Width < ScaleMinWidth {
		return ScaleBar{}, false
	}
	bar, ok := chooseMapScale(camera.Scale, viewport.Width)
	if !ok {
		return ScaleBar{}, false
	}
	bar.Approximate = mapScaleApproximateWithCellAspect(camera, viewport, cellAspect)
	return bar, true
}

// FitScaleBarForLayout applies the compact visibility threshold and returns
// the camera scale selection when the map layout has enough room.
func FitScaleBarForLayout(camera Camera, viewport Viewport, bodyHeight int) (ScaleBar, bool) {
	return FitScaleBarForLayoutWithCellAspect(camera, viewport, bodyHeight, DefaultCellAspect)
}

// FitScaleBarForLayoutWithCellAspect applies the compact visibility threshold
// and uses an explicit terminal cell aspect for exact/approximate scale
// classification.
func FitScaleBarForLayoutWithCellAspect(camera Camera, viewport Viewport, bodyHeight int, cellAspect float64) (ScaleBar, bool) {
	if !ScaleVisible(viewport.Width, bodyHeight) {
		return ScaleBar{}, false
	}
	return FitScaleBarWithCellAspect(camera, viewport, cellAspect)
}
