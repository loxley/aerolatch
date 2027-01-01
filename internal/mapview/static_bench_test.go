package mapview

import (
	"testing"

	"aerolatch/internal/geodata/embedded"
)

func benchmarkOptions() StaticOptions {
	return StaticOptions{
		ReferenceLat: 55.6050,
		ReferenceLon: 13.0038,
		CoverageNM:   50,
		Viewport:     Viewport{120, 32},
		Layers:       LayerAll,
	}
}

func BenchmarkStaticRenderBraille(b *testing.B) {
	dataset, err := embedded.Load()
	if err != nil {
		b.Fatal(err)
	}
	opts, metrics, err := normalizeStaticOptions(benchmarkOptions())
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		mask := renderStaticMask(dataset, opts, metrics)
		if mask == nil || len(mask.roles) == 0 {
			b.Fatal("empty mask")
		}
	}
}

func BenchmarkStaticRenderCacheHitFrame(b *testing.B) {
	renderer := NewStaticRenderer(nil, 8)
	opts := benchmarkOptions()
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
