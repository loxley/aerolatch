package dashboard

import (
	"testing"
	"time"

	"aerolatch/internal/mapview"
	"aerolatch/internal/trackmap"

	tea "charm.land/bubbletea/v2"
)

func benchmarkTrackMapModel(b *testing.B, width, height int, mapMode bool) model {
	b.Helper()
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	snapshot := trackMapRegionalSnapshot(at)
	m := newModel(snapshot, 30*time.Second)
	m = apply(m, tea.WindowSizeMsg{Width: width, Height: height})
	m = apply(m, snapshotMsg(snapshot))
	if mapMode {
		m = apply(m, trackMapKey("m"))
	}
	return m
}

func benchmarkNearbyMapModel(b *testing.B, width, height int, mapMode bool) nearbyModel {
	b.Helper()
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	m := nearbyViewModel(nearbyMapMalmoSnapshot(now), width, height)
	if mapMode {
		next, _ := m.Update(tea.KeyPressMsg{Code: 'm', Text: "m"})
		m = next.(nearbyModel)
	}
	return m
}

func BenchmarkTrackViewRender(b *testing.B) {
	m := benchmarkTrackMapModel(b, 120, 32, false)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if m.View().Content == "" {
			b.Fatal("empty Track view")
		}
	}
}

func BenchmarkTrackMapViewRenderWide(b *testing.B) {
	m := benchmarkTrackMapModel(b, 120, 32, true)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if m.View().Content == "" {
			b.Fatal("empty Track Map view")
		}
	}
}

func BenchmarkTrackMapViewRenderNarrow(b *testing.B) {
	m := benchmarkTrackMapModel(b, 80, 24, true)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if m.View().Content == "" {
			b.Fatal("empty narrow Track Map view")
		}
	}
}

func BenchmarkTrackMapCameraPanZoomReset(b *testing.B) {
	m := benchmarkTrackMapModel(b, 120, 32, true)
	if !m.mapCameraReady {
		b.Fatal("Track Map camera not ready")
	}
	fit := m.mapFitCamera
	extent := m.mapExtentNM
	viewport := m.mapPaneViewport
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		camera := fit
		step := camera.Scale * nearbyMapPanDots
		camera = camera.Pan(step, -step)
		camera = clampTrackMapCamera(camera, fit, extent, viewport)
		camera = clampTrackMapCamera(camera.Zoom(nearbyMapZoomFactor), fit, extent, viewport)
		if !trackMapCameraValid(camera) {
			b.Fatal("invalid Track Map camera")
		}
	}
}

func BenchmarkTrackMapSceneBuildRender(b *testing.B) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	snapshot := trackMapRegionalSnapshot(at)
	viewport := mapview.Viewport{Width: 76, Height: 24}
	options := trackmap.BuildOptions{ScaleBodyHeight: 26}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		scene := trackmap.BuildScene(snapshot, viewport, mapview.Camera{}, options)
		if !scene.Available {
			b.Fatal("Track Map scene unavailable")
		}
		if _, err := mapview.RenderScene(scene.SceneOptions); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkTrackMapSignature(b *testing.B) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	snapshot := trackMapRegionalSnapshot(at)
	scene := trackmap.BuildScene(snapshot, mapview.Viewport{Width: 76, Height: 24}, mapview.Camera{}, trackmap.BuildOptions{})
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if trackMapGeometrySignature(scene) == "" {
			b.Fatal("empty Track Map signature")
		}
	}
}

func BenchmarkNearbyMapViewRenderWide(b *testing.B) {
	m := benchmarkNearbyMapModel(b, 120, 32, true)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if m.View().Content == "" {
			b.Fatal("empty Nearby Map view")
		}
	}
}

func BenchmarkNearbyListViewRender(b *testing.B) {
	m := benchmarkNearbyMapModel(b, 120, 32, false)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if m.View().Content == "" {
			b.Fatal("empty Nearby List view")
		}
	}
}

func BenchmarkTrackMapFollowCameraSync(b *testing.B) {
	m := benchmarkTrackMapModel(b, 120, 32, true)
	m = apply(m, trackMapKey("f"))
	if !m.mapFollow || m.mapFollowPaused || !trackMapCameraValid(m.mapCamera) {
		b.Fatal("follow benchmark model not active")
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		m.syncTrackMapCamera()
		if !m.mapFollow || m.mapFollowPaused || !trackMapCameraValid(m.mapCamera) {
			b.Fatal("follow camera sync lost state")
		}
	}
}

func BenchmarkTrackMapFollowViewRenderWide(b *testing.B) {
	m := benchmarkTrackMapModel(b, 120, 32, true)
	m = apply(m, trackMapKey("f"))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if m.View().Content == "" {
			b.Fatal("empty Track Map follow view")
		}
	}
}
