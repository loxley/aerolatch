package mapview

import (
	"math"
	"testing"
)

func TestRasterMetricsAndProjectionConversions(t *testing.T) {
	metrics := metricsFor(Viewport{10, 5}, 0)
	if metrics.cellAspect != DefaultCellAspect || metrics.unitsX != 20 || metrics.unitsY != 20 {
		t.Fatalf("default metrics = %+v", metrics)
	}
	if metrics.verticalRatio != 1 {
		t.Fatalf("default vertical ratio = %v, want 1", metrics.verticalRatio)
	}
	custom := metricsFor(Viewport{10, 5}, 2.4)
	if custom.verticalRatio != 1.2 {
		t.Fatalf("custom vertical ratio = %v, want 1.2", custom.verticalRatio)
	}
	invalidAspect := metricsFor(Viewport{10, 5}, math.NaN())
	if invalidAspect.cellAspect != DefaultCellAspect {
		t.Fatalf("invalid aspect fallback = %v", invalidAspect.cellAspect)
	}

	cam := Camera{Scale: 10}
	p := Point{EastNM: 20, NorthNM: 15}
	x, y := metrics.gridFromProjected(p, cam)
	if math.Abs(x-12) > 1e-9 || math.Abs(y-8.5) > 1e-9 {
		t.Fatalf("gridFromProjected = (%v, %v), want (12, 8.5)", x, y)
	}
	back := metrics.projectedFromGrid(x, y, cam)
	if math.Abs(back.EastNM-p.EastNM) > 1e-9 || math.Abs(back.NorthNM-p.NorthNM) > 1e-9 {
		t.Fatalf("projectedFromGrid = %+v, want %+v", back, p)
	}
	col, row, ok := metrics.cellFromGrid(5.5, 3.2)
	if !ok || col != 2 || row != 0 {
		t.Fatalf("cellFromGrid = (%d, %d, %v)", col, row, ok)
	}
	if _, _, ok := metrics.cellFromGrid(-1, 0); ok {
		t.Fatal("cellFromGrid accepted negative column")
	}
	if _, _, ok := metrics.cellFromGrid(100, 0); ok {
		t.Fatal("cellFromGrid accepted out-of-range column")
	}
	if _, _, ok := metrics.cellFromGrid(0, 100); ok {
		t.Fatal("cellFromGrid accepted out-of-range row")
	}
}

func TestFitCameraFitsCoverageCircleWithMargin(t *testing.T) {
	viewports := []Viewport{{120, 32}, {80, 24}, {60, 18}, {38, 14}}
	for _, viewport := range viewports {
		cam := FitCamera(viewport, 50)
		if !cam.valid() || cam.CenterEastNM != 0 || cam.CenterNorthNM != 0 {
			t.Fatalf("FitCamera(%v) = %+v", viewport, cam)
		}
		metrics := metricsFor(viewport, DefaultCellAspect)
		radiusX := 50 / cam.Scale
		radiusY := 50 / (cam.Scale * metrics.verticalRatio)
		halfX := float64(metrics.unitsX) / 2
		halfY := float64(metrics.unitsY) / 2
		if radiusX > halfX || radiusY > halfY {
			t.Fatalf("%v circle does not fit: rx=%v/%v ry=%v/%v", viewport, radiusX, halfX, radiusY, halfY)
		}
		if math.Abs(radiusX-radiusY) > 1e-9 {
			t.Fatalf("braille dots not square: rx=%v ry=%v", radiusX, radiusY)
		}
		fillX := radiusX / halfX
		fillY := radiusY / halfY
		if math.Abs(math.Max(fillX, fillY)-1/defaultFitMargin) > 1e-9 {
			t.Fatalf("%v margin fill = (%v, %v), want %v", viewport, fillX, fillY, 1/defaultFitMargin)
		}
	}
}

func TestFitCameraCustomBrailleAspect(t *testing.T) {
	viewport := Viewport{80, 24}
	const aspect = 2.4
	metrics := metricsFor(viewport, aspect)
	cam := fitCamera(viewport, 50, aspect)
	if !cam.valid() {
		t.Fatal("custom-aspect fit camera invalid")
	}
	radiusX := 50 / cam.Scale
	radiusY := 50 / (cam.Scale * metrics.verticalRatio)
	halfX := float64(metrics.unitsX) / 2
	halfY := float64(metrics.unitsY) / 2
	if math.Abs(radiusX-radiusY*metrics.verticalRatio) > 1e-9 {
		t.Fatalf("physical dots not square: rx=%v ry=%v ratio=%v", radiusX, radiusY, metrics.verticalRatio)
	}
	if radiusX > halfX || radiusY > halfY {
		t.Fatalf("custom-aspect circle does not fit: rx=%v/%v ry=%v/%v", radiusX, halfX, radiusY, halfY)
	}
}

func TestFitCameraRejectsInvalidInputs(t *testing.T) {
	tests := []struct {
		name       string
		viewport   Viewport
		coverageNM float64
	}{
		{"zero width", Viewport{0, 10}, 50},
		{"negative height", Viewport{10, -1}, 50},
		{"zero coverage", Viewport{10, 10}, 0},
		{"negative coverage", Viewport{10, 10}, -1},
		{"nan coverage", Viewport{10, 10}, math.NaN()},
		{"inf coverage", Viewport{10, 10}, math.Inf(1)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := FitCamera(tc.viewport, tc.coverageNM); got != (Camera{}) {
				t.Fatalf("FitCamera = %+v, want zero", got)
			}
		})
	}
}

func TestCameraPanZoomClampReset(t *testing.T) {
	viewport := Viewport{80, 24}
	const coverage = 50.0
	fit := FitCamera(viewport, coverage)
	if !fit.valid() {
		t.Fatal("fit camera invalid")
	}
	pan := fit.Pan(3, 4)
	if pan.CenterEastNM != 3 || pan.CenterNorthNM != 4 || pan.Scale != fit.Scale {
		t.Fatalf("Pan() = %+v", pan)
	}
	if got := fit.Pan(math.NaN(), 1); got != fit {
		t.Fatalf("Pan(NaN) changed camera: %+v", got)
	}
	if got := fit.Pan(1, math.Inf(1)); got != fit {
		t.Fatalf("Pan(Inf) changed camera: %+v", got)
	}
	zoomed := fit.Zoom(2)
	if zoomed.Scale != fit.Scale/2 {
		t.Fatalf("Zoom(2) scale = %v, want %v", zoomed.Scale, fit.Scale/2)
	}
	if got := fit.Zoom(0); got != fit {
		t.Fatalf("Zoom(0) changed camera: %+v", got)
	}
	if got := fit.Zoom(math.NaN()); got != fit {
		t.Fatalf("Zoom(NaN) changed camera: %+v", got)
	}

	clampedLow := fit.Zoom(1000).Clamp(viewport, coverage)
	if clampedLow.Scale != fit.Scale/maxZoomIn {
		t.Fatalf("clamped low scale = %v, want %v", clampedLow.Scale, fit.Scale/maxZoomIn)
	}
	clampedHigh := fit.Zoom(0.001).Clamp(viewport, coverage)
	if clampedHigh.Scale != fit.Scale*maxZoomOut {
		t.Fatalf("clamped high scale = %v, want %v", clampedHigh.Scale, fit.Scale*maxZoomOut)
	}
	inside := fit.Pan(10, 20).Clamp(viewport, coverage)
	if inside.CenterEastNM != 10 || inside.CenterNorthNM != 20 {
		t.Fatalf("inside center was clamped: %+v", inside)
	}
	outside := Camera{CenterEastNM: 300, CenterNorthNM: 400, Scale: fit.Scale}.Clamp(viewport, coverage)
	if math.Abs(math.Hypot(outside.CenterEastNM, outside.CenterNorthNM)-coverage) > 1e-9 {
		t.Fatalf("outside center radius = %v, want %v", math.Hypot(outside.CenterEastNM, outside.CenterNorthNM), coverage)
	}
	invalid := Camera{Scale: -1}.Clamp(viewport, coverage)
	if invalid != fit {
		t.Fatalf("invalid camera clamp = %+v, want fit %+v", invalid, fit)
	}
	if got := fit.Clamp(Viewport{}, coverage); got != (Camera{}) {
		t.Fatalf("invalid viewport clamp = %+v", got)
	}
	if got := fit.Reset(viewport, coverage); got != fit {
		t.Fatalf("Reset() = %+v, want %+v", got, fit)
	}
	if got := fit.Pan(1, 0).Reset(viewport, coverage); got != fit {
		t.Fatalf("Reset after pan = %+v, want %+v", got, fit)
	}
}
