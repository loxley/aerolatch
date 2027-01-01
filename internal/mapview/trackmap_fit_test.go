package mapview

import (
	"math"
	"testing"
)

func TestFitBoundsRegionalAndCellAspect(t *testing.T) {
	viewport := Viewport{120, 32}
	camera := FitBounds(viewport, -100, -30, 300, 90)
	if !camera.valid() {
		t.Fatalf("FitBounds() = %+v", camera)
	}
	if camera.CenterEastNM != 100 || camera.CenterNorthNM != 30 {
		t.Fatalf("FitBounds center = (%v, %v), want (100, 30)", camera.CenterEastNM, camera.CenterNorthNM)
	}
	metrics := metricsFor(viewport, DefaultCellAspect)
	for _, point := range []Point{{EastNM: -100, NorthNM: -30}, {EastNM: 300, NorthNM: 90}} {
		x, y := metrics.gridFromProjected(point, camera)
		if x < 0 || x > float64(metrics.unitsX) || y < 0 || y > float64(metrics.unitsY) {
			t.Fatalf("point %+v outside viewport at grid (%v,%v)", point, x, y)
		}
	}
	fitSphere := FitCamera(viewport, 50)
	boundsSphere := FitBounds(viewport, -50, -50, 50, 50)
	if fitSphere != boundsSphere {
		t.Fatalf("FitBounds circle = %+v, FitCamera = %+v", boundsSphere, fitSphere)
	}
	verticalBounds := [4]float64{-100, -100, 100, 100}
	defaultVertical := FitBounds(viewport, verticalBounds[0], verticalBounds[1], verticalBounds[2], verticalBounds[3])
	custom := fitBounds(viewport, verticalBounds[0], verticalBounds[1], verticalBounds[2], verticalBounds[3], 2.4)
	if !custom.valid() {
		t.Fatal("custom aspect FitBounds invalid")
	}
	if math.Abs(custom.Scale-defaultVertical.Scale) < 1e-12 {
		t.Fatal("custom cell aspect did not change scale")
	}
	// Reversed bounds normalise deterministically.
	if reversed := FitBounds(viewport, 300, 90, -100, -30); reversed != camera {
		t.Fatalf("reversed FitBounds = %+v, want %+v", reversed, camera)
	}
}

func TestFitBoundsAndPointsWithCellAspect(t *testing.T) {
	viewport := Viewport{120, 32}
	bounds := [4]float64{-100, -100, 100, 100}
	if got := FitBoundsWithCellAspect(viewport, bounds[0], bounds[1], bounds[2], bounds[3], DefaultCellAspect); got != FitBounds(viewport, bounds[0], bounds[1], bounds[2], bounds[3]) {
		t.Fatalf("default aspect FitBoundsWithCellAspect = %+v, want FitBounds", got)
	}
	if got := FitCameraWithCellAspect(viewport, 50, DefaultCellAspect); got != FitCamera(viewport, 50) {
		t.Fatalf("default aspect FitCameraWithCellAspect = %+v, want FitCamera", got)
	}
	points := []Point{{EastNM: -120, NorthNM: -80}, {EastNM: 120, NorthNM: 80}}
	if got := FitPointsWithCellAspect(viewport, points, DefaultCellAspect); got != FitPoints(viewport, points) {
		t.Fatalf("default aspect FitPointsWithCellAspect = %+v, want FitPoints", got)
	}
	for _, aspect := range []float64{1.5, 2.4} {
		got := FitBoundsWithCellAspect(viewport, bounds[0], bounds[1], bounds[2], bounds[3], aspect)
		want := fitBounds(viewport, bounds[0], bounds[1], bounds[2], bounds[3], aspect)
		if got != want || !got.valid() {
			t.Fatalf("aspect %.1f FitBoundsWithCellAspect = %+v, want %+v", aspect, got, want)
		}
		metrics := metricsFor(viewport, aspect)
		for _, point := range points {
			x, y := metrics.gridFromProjected(point, got)
			if x < 0 || x > float64(metrics.unitsX) || y < 0 || y > float64(metrics.unitsY) {
				t.Fatalf("aspect %.1f point %+v outside viewport at (%v,%v)", aspect, point, x, y)
			}
		}
		fitPoints := FitPointsWithCellAspect(viewport, points, aspect)
		if !fitPoints.valid() || fitPoints.CenterEastNM != 0 || fitPoints.CenterNorthNM != 0 {
			t.Fatalf("aspect %.1f FitPointsWithCellAspect = %+v", aspect, fitPoints)
		}
		camera := FitCameraWithCellAspect(viewport, 50, aspect)
		if !camera.valid() || camera != fitCamera(viewport, 50, aspect) {
			t.Fatalf("aspect %.1f FitCameraWithCellAspect = %+v", aspect, camera)
		}
	}
	defaultCamera := FitCamera(viewport, 50)
	if fit15 := FitCameraWithCellAspect(viewport, 50, 1.5); fit15.Scale == defaultCamera.Scale {
		t.Fatal("aspect 1.5 did not change FitCamera scale")
	}
	if fit24 := FitCameraWithCellAspect(viewport, 50, 2.4); fit24.Scale == defaultCamera.Scale {
		t.Fatal("aspect 2.4 did not change FitCamera scale")
	}
}

func TestFitPointsLongHaulAndAntimeridianProjectedBounds(t *testing.T) {
	viewport := Viewport{120, 32}
	points := []Point{
		{EastNM: -2400, NorthNM: -700},
		{EastNM: 2300, NorthNM: 600},
		{EastNM: 0, NorthNM: 100},
	}
	camera := FitPoints(viewport, points)
	if !camera.valid() {
		t.Fatalf("FitPoints() = %+v", camera)
	}
	if camera.CenterEastNM != -50 || camera.CenterNorthNM != -50 {
		t.Fatalf("FitPoints center = (%+v), want (-50,-50)", camera)
	}
	metrics := metricsFor(viewport, DefaultCellAspect)
	for _, point := range points {
		x, y := metrics.gridFromProjected(point, camera)
		if x < 0 || x > float64(metrics.unitsX) || y < 0 || y > float64(metrics.unitsY) {
			t.Fatalf("point %+v outside viewport at (%v,%v)", point, x, y)
		}
	}
	// Antimeridian-projected coordinates are just planar values; point order and
	// explicit bounds must agree.
	antimeridian := []Point{{EastNM: 1700, NorthNM: -300}, {EastNM: -1900, NorthNM: 400}}
	fromPoints := FitPoints(viewport, antimeridian)
	fromBounds := FitBounds(viewport, -1900, -300, 1700, 400)
	if fromPoints != fromBounds {
		t.Fatalf("FitPoints antimeridian = %+v, FitBounds = %+v", fromPoints, fromBounds)
	}
	if again := FitPoints(viewport, []Point{antimeridian[1], antimeridian[0]}); again != fromPoints {
		t.Fatal("FitPoints changed when point order changed")
	}
}

func TestFitPointsSingleDegenerateAndInvalidInputs(t *testing.T) {
	viewport := Viewport{80, 24}
	single := FitPoints(viewport, []Point{{EastNM: 12, NorthNM: -7}})
	if !single.valid() || single.CenterEastNM != 12 || single.CenterNorthNM != -7 {
		t.Fatalf("single FitPoints = %+v", single)
	}
	if again := FitBounds(viewport, 12, -7, 12, -7); again != single {
		t.Fatal("single FitPoints not deterministic")
	}
	coincident := FitPoints(viewport, []Point{{EastNM: 12, NorthNM: -7}, {EastNM: 12, NorthNM: -7}})
	if coincident != single {
		t.Fatalf("coincident FitPoints = %+v, want %+v", coincident, single)
	}
	horizontal := FitPoints(viewport, []Point{{EastNM: -100, NorthNM: 5}, {EastNM: 100, NorthNM: 5}})
	if !horizontal.valid() || horizontal.CenterEastNM != 0 || horizontal.CenterNorthNM != 5 {
		t.Fatalf("horizontal FitPoints = %+v", horizontal)
	}
	vertical := FitPoints(viewport, []Point{{EastNM: 5, NorthNM: -100}, {EastNM: 5, NorthNM: 100}})
	if !vertical.valid() || vertical.CenterEastNM != 5 || vertical.CenterNorthNM != 0 {
		t.Fatalf("vertical FitPoints = %+v", vertical)
	}

	if got := FitPoints(viewport, nil); got != (Camera{}) {
		t.Fatalf("nil FitPoints = %+v, want zero", got)
	}
	if got := FitPoints(Viewport{}, []Point{{EastNM: 1, NorthNM: 1}}); got != (Camera{}) {
		t.Fatalf("invalid viewport FitPoints = %+v, want zero", got)
	}
	for _, bad := range []Point{{EastNM: math.NaN(), NorthNM: 0}, {EastNM: 0, NorthNM: math.Inf(1)}, {EastNM: 1e12, NorthNM: 0}} {
		if got := FitPoints(viewport, []Point{{EastNM: 0, NorthNM: 0}, bad}); got != (Camera{}) {
			t.Fatalf("invalid point %+v FitPoints = %+v, want zero", bad, got)
		}
	}
	for _, args := range [][4]float64{
		{math.NaN(), 0, 1, 1}, {0, math.Inf(1), 1, 1}, {-1e12, 0, 1, 1}, {0, 0, 1e12, 1},
	} {
		if got := FitBounds(viewport, args[0], args[1], args[2], args[3]); got != (Camera{}) {
			t.Fatalf("invalid bounds %v FitBounds = %+v, want zero", args, got)
		}
	}
}

func TestFitPointsPanZoomResetCompatibility(t *testing.T) {
	viewport := Viewport{80, 24}
	fit := FitPoints(viewport, []Point{{EastNM: -100, NorthNM: -50}, {EastNM: 100, NorthNM: 50}})
	if !fit.valid() {
		t.Fatalf("fit = %+v", fit)
	}
	pan := fit.Pan(10, -5)
	if pan.CenterEastNM != fit.CenterEastNM+10 || pan.CenterNorthNM != fit.CenterNorthNM-5 {
		t.Fatalf("pan = %+v", pan)
	}
	zoomed := pan.Zoom(2)
	if math.Abs(zoomed.Scale-pan.Scale/2) > 1e-12 {
		t.Fatalf("zoom scale = %v, want %v", zoomed.Scale, pan.Scale/2)
	}
	clamped := zoomed.Clamp(viewport, 50)
	if !clamped.valid() {
		t.Fatalf("clamped = %+v", clamped)
	}
	reset := pan.Reset(viewport, 50)
	if reset != FitCamera(viewport, 50) {
		t.Fatalf("Reset = %+v, want FitCamera", reset)
	}
}

func BenchmarkFitPointsRoute(b *testing.B) {
	points := []Point{{EastNM: -1600, NorthNM: -800}, {EastNM: 1200, NorthNM: 200}, {EastNM: 1800, NorthNM: 900}}
	for b.Loop() {
		if camera := FitPoints(Viewport{120, 32}, points); !camera.valid() {
			b.Fatal("invalid camera")
		}
	}
}

func BenchmarkFitBounds(b *testing.B) {
	for b.Loop() {
		if camera := FitBounds(Viewport{80, 24}, -500, -250, 700, 600); !camera.valid() {
			b.Fatal("invalid camera")
		}
	}
}
