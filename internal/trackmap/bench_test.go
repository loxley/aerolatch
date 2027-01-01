package trackmap

import (
	"testing"

	"aerolatch/internal/flight"
	"aerolatch/internal/mapview"
)

func flightDestinationOverrideFixture() flight.Destination {
	return flight.Destination{Airport: trackMapAirport("ALC", 38.2822, -0.5582), Source: "user_override"}
}

func benchmarkScene(b *testing.B, snapshotFactory func() Scene) Scene {
	b.Helper()
	scene := snapshotFactory()
	if !scene.Available {
		b.Fatal("benchmark scene unexpectedly unavailable")
	}
	return scene
}

func benchmarkTrackMapSceneOptions(b *testing.B) mapview.SceneOptions {
	b.Helper()
	scene := benchmarkScene(b, func() Scene {
		return BuildScene(trackMapRegionalSnapshot(), mapview.Viewport{Width: 120, Height: 32}, mapview.Camera{}, BuildOptions{})
	})
	return scene.SceneOptions
}

func benchmarkRoleCounts(frame mapview.Frame) map[mapview.Role]int {
	counts := make(map[mapview.Role]int)
	for _, cell := range frame.Cells {
		if cell.Role != mapview.RoleNone {
			counts[cell.Role]++
		}
	}
	return counts
}

func BenchmarkEndpointResolutionReference(b *testing.B) {
	snapshot := trackMapRegionalSnapshot()
	b.ReportAllocs()
	for b.Loop() {
		route, messages := resolveRoute(snapshot, BuildOptions{})
		if !route.Origin.CoordinatesAvailable || !route.Destination.CoordinatesAvailable || len(messages) != 0 {
			b.Fatalf("unexpected route resolution: %+v messages=%v", route, messages)
		}
	}
}

func BenchmarkEndpointResolutionOverride(b *testing.B) {
	snapshot := trackMapRegionalSnapshot()
	override := flightDestinationOverrideFixture()
	snapshot.Destination = &override
	b.ReportAllocs()
	for b.Loop() {
		route, _ := resolveRoute(snapshot, BuildOptions{})
		if !route.Overridden || route.Destination.Airport.IATA != "ALC" || route.ReferenceDestination == nil {
			b.Fatalf("unexpected override resolution: %+v", route)
		}
	}
}

func BenchmarkBuildSceneRegional(b *testing.B) {
	snapshot := trackMapRegionalSnapshot()
	viewport := mapview.Viewport{Width: 120, Height: 32}
	b.ReportAllocs()
	for b.Loop() {
		scene := BuildScene(snapshot, viewport, mapview.Camera{}, BuildOptions{})
		if !scene.Available || !scene.RouteAvailable || !scene.AircraftAvailable {
			b.Fatalf("unexpected scene: %+v", scene)
		}
	}
}

func BenchmarkComputeFocusRouteAndAircraftFit(b *testing.B) {
	snapshot := trackMapRegionalSnapshot()
	route, _ := resolveRoute(snapshot, BuildOptions{})
	aircraft, _ := resolveAircraft(snapshot)
	viewport := mapview.Viewport{Width: 120, Height: 32}
	b.ReportAllocs()
	for b.Loop() {
		focus := computeFocus(route, aircraft, viewport, mapview.Camera{}, BuildOptions{})
		if focus.mode != FocusRoute || focus.fitPoints != 3 || focus.routePath == nil {
			b.Fatalf("unexpected focus: %+v", focus)
		}
	}
}

func BenchmarkTrackMapSceneRenderCold(b *testing.B) {
	options := benchmarkTrackMapSceneOptions(b)
	b.ReportAllocs()
	for b.Loop() {
		renderer := mapview.NewSceneRenderer(nil, nil, 4)
		frame, err := renderer.Render(options)
		if err != nil {
			b.Fatal(err)
		}
		if benchmarkRoleCounts(frame)[mapview.RoleReferenceRoute] == 0 {
			b.Fatal("route missing")
		}
	}
}

func BenchmarkTrackMapSceneRenderCached(b *testing.B) {
	options := benchmarkTrackMapSceneOptions(b)
	renderer := mapview.NewSceneRenderer(nil, nil, 8)
	if _, err := renderer.Render(options); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		frame, err := renderer.Render(options)
		if err != nil {
			b.Fatal(err)
		}
		if benchmarkRoleCounts(frame)[mapview.RoleReferenceRoute] == 0 {
			b.Fatal("route missing")
		}
	}
}
