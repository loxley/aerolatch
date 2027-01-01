package geodata

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func loadFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return data
}

func TestGenerateAssetFromFixtures(t *testing.T) {
	land := loadFixture(t, "land.geojson")
	boundaries := loadFixture(t, "boundaries.geojson")
	first, stats, err := GenerateAsset(land, boundaries)
	if err != nil {
		t.Fatalf("GenerateAsset() error = %v", err)
	}
	second, secondStats, err := GenerateAsset(land, boundaries)
	if err != nil {
		t.Fatalf("GenerateAsset() second error = %v", err)
	}
	if !bytes.Equal(first, second) || stats != secondStats {
		t.Fatal("generation is not deterministic")
	}
	if stats.CoastlineLines != 6 || stats.BoundaryLines != 5 || stats.Lines != 11 || stats.Points != 35 {
		t.Fatalf("stats = %+v, want 6 coastlines, 5 boundaries, 11 lines, 35 points", stats)
	}
	if stats.EncodedBytes != len(first) || stats.RawBytes <= 0 || stats.SourceBytes != len(land)+len(boundaries) {
		t.Fatalf("inconsistent stats: %+v", stats)
	}
	sum := sha256.Sum256(first)
	if stats.EncodedSHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("EncodedSHA256 = %s, want %x", stats.EncodedSHA256, sum)
	}

	dataset, err := Decode(first)
	if err != nil {
		t.Fatalf("Decode() error = %v", err)
	}
	if dataset.LineCount() != 11 || dataset.PointCount() != 35 {
		t.Fatalf("decoded counts = (%d, %d)", dataset.LineCount(), dataset.PointCount())
	}
	line, _ := dataset.Line(0)
	if line.Layer() != LayerCoastline || line.Len() != 5 {
		t.Fatalf("first polygon line = layer %d, %d points", line.Layer(), line.Len())
	}
	lon, lat, _ := line.Point(0)
	if lon != 10 || lat != 10 {
		t.Fatalf("first point = (%v, %v)", lon, lat)
	}
	secondLine, _ := dataset.Line(1)
	if secondLine.Len() != 5 {
		t.Fatalf("open duplicate ring was not closed and deduplicated: %d points", secondLine.Len())
	}

	// Lines 2-4 are the antimeridian fragments of the crossing polygon ring.
	wantLengths := map[int]int{2: 2, 3: 4, 4: 3}
	for index, wantLen := range wantLengths {
		fragment, _ := dataset.Line(index)
		if fragment.Layer() != LayerCoastline || fragment.Len() != wantLen {
			t.Fatalf("fragment %d = layer %d, %d points; want 2, %d", index, fragment.Layer(), fragment.Len(), wantLen)
		}
		for point := 1; point < fragment.Len(); point++ {
			prevLon, prevLat, _ := fragment.Point(point - 1)
			lon, lat, _ := fragment.Point(point)
			if math.Abs(prevLon) == 180 && prevLon == lon && prevLat != lat {
				t.Fatalf("fragment %d contains synthetic dateline segment between %v and %v", index, point-1, point)
			}
		}
	}
	firstFragment, _ := dataset.Line(2)
	if lon, lat, _ := firstFragment.Point(1); lon != 180 || lat != 0 {
		t.Fatalf("first fragment crossing endpoint = (%v, %v)", lon, lat)
	}
	secondFragment, _ := dataset.Line(3)
	if lon, lat, _ := secondFragment.Point(0); lon != -180 || lat != 0 {
		t.Fatalf("second fragment start = (%v, %v)", lon, lat)
	}
	trueDateline, _ := dataset.Line(10)
	if trueDateline.Layer() != LayerBoundary || trueDateline.Len() != 2 {
		t.Fatalf("true dateline boundary = layer %d, %d points", trueDateline.Layer(), trueDateline.Len())
	}
}

func TestGenerateAssetRejectsInvalidSources(t *testing.T) {
	empty := []byte(`{"type":"FeatureCollection","features":[]}`)
	asset, stats, err := GenerateAsset(empty, empty)
	if err != nil {
		t.Fatalf("GenerateAsset(empty) error = %v", err)
	}
	if len(asset) == 0 || stats.Lines != 0 || stats.Points != 0 {
		t.Fatalf("empty generation stats = %+v", stats)
	}
	dataset, err := Decode(asset)
	if err != nil || dataset.LineCount() != 0 {
		t.Fatalf("Decode(empty) = %v, %v", dataset, err)
	}

	invalidLand := []struct {
		name string
		data string
	}{
		{"malformed json", `{`},
		{"wrong type", `{"type":"Feature","features":[]}`},
		{"missing geometry", `{"type":"FeatureCollection","features":[{}]}`},
		{"unsupported land geometry", `{"type":"FeatureCollection","features":[{"geometry":{"type":"Point","coordinates":[0,0]}}]}`},
		{"malformed polygon", `{"type":"FeatureCollection","features":[{"geometry":{"type":"Polygon","coordinates":"x"}}]}`},
		{"malformed multipolygon", `{"type":"FeatureCollection","features":[{"geometry":{"type":"MultiPolygon","coordinates":"x"}}]}`},
		{"short position", `{"type":"FeatureCollection","features":[{"geometry":{"type":"Polygon","coordinates":[[[1]]]}}]}`},
		{"coordinate out of range", `{"type":"FeatureCollection","features":[{"geometry":{"type":"Polygon","coordinates":[[[181,0],[1,0],[1,1],[181,0]]]}}]}`},
	}
	for _, tc := range invalidLand {
		t.Run("land "+tc.name, func(t *testing.T) {
			if _, _, err := GenerateAsset([]byte(tc.data), empty); err == nil {
				t.Fatal("GenerateAsset() accepted invalid land source")
			}
		})
	}

	invalidBoundaries := []struct {
		name string
		data string
	}{
		{"malformed json", `{`},
		{"wrong type", `{"type":"Feature","features":[]}`},
		{"missing geometry", `{"type":"FeatureCollection","features":[{}]}`},
		{"unsupported boundary geometry", `{"type":"FeatureCollection","features":[{"geometry":{"type":"Polygon","coordinates":[[[0,0],[1,0],[1,1],[0,0]]]}}]}`},
		{"malformed linestring", `{"type":"FeatureCollection","features":[{"geometry":{"type":"LineString","coordinates":"x"}}]}`},
		{"malformed multilinestring", `{"type":"FeatureCollection","features":[{"geometry":{"type":"MultiLineString","coordinates":"x"}}]}`},
		{"coordinate out of range", `{"type":"FeatureCollection","features":[{"geometry":{"type":"LineString","coordinates":[[0,91],[0,0]]}}]}`},
	}
	for _, tc := range invalidBoundaries {
		t.Run("boundaries "+tc.name, func(t *testing.T) {
			if _, _, err := GenerateAsset(empty, []byte(tc.data)); err == nil {
				t.Fatal("GenerateAsset() accepted invalid boundary source")
			}
		})
	}
}

func TestDecodePositionsAndProcessShapeValidation(t *testing.T) {
	if _, err := decodePositions([][]float64{{math.NaN(), 0}}); err == nil {
		t.Fatal("decodePositions accepted NaN")
	}
	if _, err := decodePositions([][]float64{{0, math.Inf(1)}}); err == nil {
		t.Fatal("decodePositions accepted Inf")
	}
	if _, err := decodePositions([][]float64{{0}}); err == nil {
		t.Fatal("decodePositions accepted short position")
	}
	lines, err := processShape(nil, LayerCoastline, true)
	if err != nil || len(lines) != 0 {
		t.Fatalf("processShape(nil) = %v, %v", lines, err)
	}
	if _, err := processShape([]rawPoint{{lon: 180.001, lat: 0}, {lon: 180.001, lat: 1}}, LayerCoastline, false); err == nil {
		t.Fatal("processShape accepted quantized out-of-range coordinate")
	}
	if lines := splitAntimeridian(nil, true); lines != nil {
		t.Fatalf("splitAntimeridian(nil) = %v", lines)
	}
	if lines := splitAntimeridian([]rawPoint{{lon: 0, lat: 0}}, false); lines != nil {
		t.Fatalf("splitAntimeridian(single point) = %v", lines)
	}
}

func TestSplitAntimeridianCrossings(t *testing.T) {
	eastward := splitAntimeridian([]rawPoint{{lon: 179, lat: 10}, {lon: -179, lat: 12}}, false)
	if len(eastward) != 2 {
		t.Fatalf("eastward fragments = %d, want 2", len(eastward))
	}
	if got := eastward[0].points[len(eastward[0].points)-1]; got != (rawPoint{lon: 180, lat: 11}) {
		t.Fatalf("eastward first crossing = %+v", got)
	}
	if got := eastward[1].points[0]; got != (rawPoint{lon: -180, lat: 11}) {
		t.Fatalf("eastward second start = %+v", got)
	}
	westward := splitAntimeridian([]rawPoint{{lon: -179, lat: 0}, {lon: 179, lat: 2}}, false)
	if len(westward) != 2 {
		t.Fatalf("westward fragments = %d, want 2", len(westward))
	}
	if got := westward[0].points[len(westward[0].points)-1]; got != (rawPoint{lon: -180, lat: 1}) {
		t.Fatalf("westward first crossing = %+v", got)
	}
	if got := westward[1].points[0]; got != (rawPoint{lon: 180, lat: 1}) {
		t.Fatalf("westward second start = %+v", got)
	}
	atBoundary := splitAntimeridian([]rawPoint{{lon: 180, lat: 0}, {lon: -179, lat: 0}}, false)
	if len(atBoundary) != 2 || atBoundary[1].points[0] != (rawPoint{lon: -180, lat: 0}) {
		t.Fatalf("boundary crossing = %+v", atBoundary)
	}
	ring := splitAntimeridian([]rawPoint{
		{lon: 179, lat: 0}, {lon: -179, lat: 0}, {lon: -179, lat: 1},
		{lon: 179, lat: 1}, {lon: 179, lat: 0},
	}, true)
	if len(ring) != 3 {
		t.Fatalf("ring fragments = %d, want 3", len(ring))
	}
	for _, fragment := range ring {
		if fragment.closed {
			t.Fatal("antimeridian ring fragment marked closed")
		}
	}
}

func TestVerifySourceAndWriteAsset(t *testing.T) {
	data := loadFixture(t, "land.geojson")
	sum := sha256.Sum256(data)
	spec := SourceSpec{
		Filename: "fixture.geojson",
		Size:     int64(len(data)),
		SHA256:   hex.EncodeToString(sum[:]),
	}
	if err := verifySource(spec, data); err != nil {
		t.Fatalf("verifySource(valid) error = %v", err)
	}
	if err := verifySource(spec, append(data, ' ')); err == nil {
		t.Fatal("verifySource accepted wrong size")
	}
	spec.Size = int64(len(data))
	if err := verifySource(spec, bytes.Repeat([]byte{'x'}, len(data))); err == nil {
		t.Fatal("verifySource accepted wrong hash")
	}

	tempDir := t.TempDir()
	out := filepath.Join(tempDir, "nested", "asset.bin")
	asset := []byte("asset-data")
	if err := writeAsset(out, asset); err != nil {
		t.Fatalf("writeAsset() error = %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil || !bytes.Equal(got, asset) {
		t.Fatalf("written asset = %q, %v", got, err)
	}
	if err := writeAsset(tempDir, asset); err == nil {
		t.Fatal("writeAsset accepted directory as output path")
	}
}

func TestPinnedSourceVerificationFailures(t *testing.T) {
	land := loadFixture(t, "land.geojson")
	boundaries := loadFixture(t, "boundaries.geojson")
	dir := t.TempDir()
	landPath := filepath.Join(dir, "land.geojson")
	boundaryPath := filepath.Join(dir, "boundaries.geojson")
	outPath := filepath.Join(dir, "out.bin")
	if err := os.WriteFile(landPath, land, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(boundaryPath, boundaries, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := WritePinnedAsset(filepath.Join(dir, "missing.geojson"), boundaryPath, outPath); err == nil {
		t.Fatal("WritePinnedAsset accepted missing land source")
	}
	if _, err := WritePinnedAsset(landPath, boundaryPath, outPath); err == nil {
		t.Fatal("WritePinnedAsset accepted unpinned land source")
	}
	if len(PinnedSources) != 2 || PinnedSources[0].Filename != "ne_50m_land.geojson" ||
		PinnedSources[1].Size != 760189 {
		t.Fatalf("unexpected pinned source metadata: %+v", PinnedSources)
	}
	if _, err := os.Stat(outPath); !os.IsNotExist(err) {
		t.Fatalf("failed generation created output: %v", err)
	}
	_ = fmt.Sprintf("pins=%d", len(PinnedSources))
}
