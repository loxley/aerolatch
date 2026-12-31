package geodata

import (
	"os"
	"testing"
)

func benchmarkFixtureAsset(b *testing.B) []byte {
	b.Helper()
	land, err := os.ReadFile("testdata/land.geojson")
	if err != nil {
		b.Fatal(err)
	}
	boundaries, err := os.ReadFile("testdata/boundaries.geojson")
	if err != nil {
		b.Fatal(err)
	}
	asset, _, err := GenerateAsset(land, boundaries)
	if err != nil {
		b.Fatal(err)
	}
	return asset
}

func BenchmarkDecodeFixtureAsset(b *testing.B) {
	asset := benchmarkFixtureAsset(b)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		dataset, err := Decode(asset)
		if err != nil {
			b.Fatal(err)
		}
		if dataset.PointCount() == 0 {
			b.Fatal("empty dataset")
		}
	}
}

func BenchmarkLinePointAccess(b *testing.B) {
	asset := benchmarkFixtureAsset(b)
	dataset, err := Decode(asset)
	if err != nil {
		b.Fatal(err)
	}
	lines := dataset.Lines()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		var sum float64
		for i := range lines {
			for j := 0; j < lines[i].Len(); j++ {
				lon, lat, _ := lines[i].Point(j)
				sum += lon + lat
			}
		}
		if sum == 0 {
			b.Fatal("empty sum")
		}
	}
}

func BenchmarkEncodeFixture(b *testing.B) {
	lines := []encodedLine{
		{layer: LayerCoastline, coords: []int32{100000, 100000, 110000, 100000, 110000, 110000, 100000, 110000, 100000, 100000}},
		{layer: LayerBoundary, coords: []int32{200000, 200000, 210000, 200000, 210000, 210000}},
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := encodeLines(lines); err != nil {
			b.Fatal(err)
		}
	}
}
