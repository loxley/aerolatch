package embedded

import (
	"testing"

	"aerolatch/internal/geodata"
)

func BenchmarkDecodeEmbeddedAsset(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		dataset, err := geodata.Decode(embeddedAsset)
		if err != nil {
			b.Fatal(err)
		}
		if dataset.PointCount() == 0 {
			b.Fatal("empty dataset")
		}
	}
}
