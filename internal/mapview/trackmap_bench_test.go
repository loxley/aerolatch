package mapview

import (
	"math"
	"testing"

	"aerolatch/internal/geo"
)

func trackMapBenchmarkOptions(b *testing.B) SceneOptions {
	b.Helper()
	viewport := Viewport{120, 32}
	refLat, refLon, ok := geo.GreatCircleMidpoint(40.6413, -73.7781, 51.47, -0.4614)
	if !ok {
		b.Fatal("route midpoint failed")
	}
	route, ok := geo.SampleGreatCircleRoute(40.6413, -73.7781, 51.47, -0.4614, 50)
	if !ok {
		b.Fatal("route sampling failed")
	}
	observed, ok := geo.SampleGreatCircleRoute(40.0, -73.5, 50.8, -0.6, 50)
	if !ok {
		b.Fatal("observed path sampling failed")
	}
	markers := []MarkerOverlay{
		{Kind: MarkerOrigin, Lat: 40.6413, Lon: -73.7781, Label: "JFK"},
		{Kind: MarkerDestination, Lat: 51.47, Lon: -0.4614, Label: "LHR"},
	}
	aircraft := []Aircraft{
		{Hex: "BENCH1", Label: "BENCH1", Lat: 46.1, Lon: -37.0, Track: float64Ptr(72), Current: true, Selected: true},
	}
	points := make([]Point, 0, len(route)+len(observed)+len(aircraft))
	for _, p := range append(append([]geo.RoutePoint{}, route...), observed...) {
		east, north, ok := geo.ProjectAzimuthalEquidistant(p.Lat, p.Lon, refLat, refLon)
		if !ok {
			b.Fatal("projection failed")
		}
		points = append(points, Point{EastNM: east, NorthNM: north})
	}
	air := aircraft[0]
	east, north, ok := geo.ProjectAzimuthalEquidistant(air.Lat, air.Lon, refLat, refLon)
	if !ok {
		b.Fatal("aircraft projection failed")
	}
	points = append(points, Point{EastNM: east, NorthNM: north})
	camera := FitPoints(viewport, points)
	if !camera.valid() {
		b.Fatal("fit points failed")
	}
	coverage := math.Max(100, camera.Scale*float64(viewport.Width*2)/defaultFitMargin)
	return SceneOptions{
		StaticOptions: StaticOptions{
			ReferenceLat: refLat, ReferenceLon: refLon,
			CoverageNM: coverage, Viewport: viewport, Camera: camera,
			Layers: LayerCoastlines | LayerBoundaries | LayerReference,
		},
		Aircraft: aircraft,
		Paths: []PathOverlay{
			{Kind: PathObservedFlight, Points: observed},
			{Kind: PathReferenceRoute, Points: route},
		},
		Markers: markers,
	}
}

func BenchmarkTrackMapSceneRenderCold(b *testing.B) {
	opts := trackMapBenchmarkOptions(b)
	b.ReportAllocs()
	for b.Loop() {
		renderer := NewSceneRenderer(nil, nil, 4)
		frame, err := renderer.Render(opts)
		if err != nil {
			b.Fatal(err)
		}
		if roleCountsBench(frame)[RoleReferenceRoute] == 0 {
			b.Fatal("route missing")
		}
	}
}

func BenchmarkTrackMapSceneRenderCached(b *testing.B) {
	opts := trackMapBenchmarkOptions(b)
	renderer := NewSceneRenderer(nil, nil, 8)
	if _, err := renderer.Render(opts); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		frame, err := renderer.Render(opts)
		if err != nil {
			b.Fatal(err)
		}
		if roleCountsBench(frame)[RoleReferenceRoute] == 0 {
			b.Fatal("route missing")
		}
	}
}

func roleCountsBench(frame Frame) map[Role]int {
	counts := make(map[Role]int)
	for _, cell := range frame.Cells {
		if cell.Role != RoleNone {
			counts[cell.Role]++
		}
	}
	return counts
}
