package mapview

import "testing"

func benchmarkSceneOptions() SceneOptions {
	return SceneOptions{
		StaticOptions: StaticOptions{
			ReferenceLat: 55.6050,
			ReferenceLon: 13.0038,
			CoverageNM:   50,
			Viewport:     Viewport{120, 32},
			Layers:       LayerAll,
		},
		Aircraft: []Aircraft{
			{Hex: "45AC1", Label: "SAS123", Lat: 55.78, Lon: 13.30, Track: float64Ptr(95), Current: true, Selected: true},
			{Hex: "4CA2", Label: "BAW456", Lat: 55.45, Lon: 12.75, Track: float64Ptr(250), Current: true},
			{Hex: "4CA3", Label: "RYR789", Lat: 55.83, Lon: 12.80, Track: float64Ptr(180)},
			{Hex: "4CA4", Label: "OXY12", Lat: 55.42, Lon: 13.25, OnGround: true, Current: true},
		},
	}
}

func BenchmarkSceneRenderCold(b *testing.B) {
	opts := benchmarkSceneOptions()
	b.ReportAllocs()
	for b.Loop() {
		renderer := NewSceneRenderer(nil, nil, 4)
		frame, err := renderer.Render(opts)
		if err != nil {
			b.Fatal(err)
		}
		if len(frame.Cells) == 0 {
			b.Fatal("empty frame")
		}
	}
}

func BenchmarkSceneRenderCachedStaticDynamicLabels(b *testing.B) {
	opts := benchmarkSceneOptions()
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
		if len(frame.Cells) == 0 {
			b.Fatal("empty frame")
		}
	}
}
