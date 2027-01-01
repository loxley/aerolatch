package geodata

import (
	"testing"
)

func TestDatasetAccessorsDoNotExposeMutableStorage(t *testing.T) {
	asset, _, err := GenerateAsset(loadFixture(t, "land.geojson"), loadFixture(t, "boundaries.geojson"))
	if err != nil {
		t.Fatalf("GenerateAsset() error = %v", err)
	}
	dataset, err := Decode(asset)
	if err != nil {
		t.Fatalf("Decode() error = %v", err)
	}
	lines := dataset.Lines()
	original, _ := dataset.Line(0)
	originalLayer := original.Layer()
	originalPoints := original.Len()
	lines[0] = Line{layer: LayerBoundary}
	if lines[0].Layer() == originalLayer && originalLayer != LayerBoundary {
		t.Fatal("mutating Lines slice affected dataset")
	}
	again, _ := dataset.Line(0)
	if again.Layer() != originalLayer || again.Len() != originalPoints {
		t.Fatal("dataset changed after mutating copy of line descriptors")
	}
	if _, _, ok := again.Point(-1); ok {
		t.Fatal("Point(-1) returned ok")
	}
	if _, _, ok := again.Point(again.Len()); ok {
		t.Fatal("Point(Len) returned ok")
	}
	if _, ok := dataset.Line(-1); ok {
		t.Fatal("Line(-1) returned ok")
	}
	if _, ok := dataset.Line(dataset.LineCount()); ok {
		t.Fatal("Line(count) returned ok")
	}
	var nilDataset *Dataset
	if nilDataset.LineCount() != 0 || nilDataset.PointCount() != 0 || nilDataset.Lines() != nil {
		t.Fatal("nil dataset accessors did not return zero values")
	}
	if _, ok := nilDataset.Line(0); ok {
		t.Fatal("nil dataset Line returned ok")
	}
}

func TestQuantizedCoordinateBoundaries(t *testing.T) {
	if !validQuantized(-180*coordScale, -90*coordScale) || !validQuantized(180*coordScale, 90*coordScale) {
		t.Fatal("boundary coordinates rejected")
	}
	if validQuantized(-180*coordScale-1, 0) || validQuantized(0, 90*coordScale+1) {
		t.Fatal("out-of-range coordinates accepted")
	}
	if got := unzigzag(zigzag(-12345)); got != -12345 {
		t.Fatalf("zigzag roundtrip = %d, want -12345", got)
	}
	if got := unzigzag(zigzag(12345)); got != 12345 {
		t.Fatalf("zigzag roundtrip = %d, want 12345", got)
	}
}
