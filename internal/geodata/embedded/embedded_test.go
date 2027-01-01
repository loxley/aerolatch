package embedded

import (
	"crypto/sha256"
	"encoding/hex"
	"math"
	"sync"
	"testing"

	"aerolatch/internal/geodata"
)

const expectedAssetSHA256 = "0409b8b8ef545ee174f6bfb2c7ad411846d15728a31b14b883b8cd56bcfd583e"

func TestLoadEmbeddedAsset(t *testing.T) {
	if size := len(embeddedAsset); size != 283573 || size > 500*1024 {
		t.Fatalf("embedded asset size = %d bytes, want 283573 and <= %d", size, 500*1024)
	}
	sum := sha256.Sum256(embeddedAsset)
	if got := hex.EncodeToString(sum[:]); got != expectedAssetSHA256 {
		t.Fatalf("embedded asset sha256 = %s, want %s", got, expectedAssetSHA256)
	}

	dataset, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if dataset.LineCount() != 1815 || dataset.PointCount() != 80433 {
		t.Fatalf("dataset counts = (%d lines, %d points), want (1815, 80433)",
			dataset.LineCount(), dataset.PointCount())
	}
	coastlines, boundaries := 0, 0
	for i := 0; i < dataset.LineCount(); i++ {
		line, ok := dataset.Line(i)
		if !ok {
			t.Fatalf("Line(%d) not found", i)
		}
		if line.Len() < 2 {
			t.Fatalf("line %d has %d points", i, line.Len())
		}
		switch line.Layer() {
		case geodata.LayerCoastline:
			coastlines++
		case geodata.LayerBoundary:
			boundaries++
		default:
			t.Fatalf("line %d has unknown layer %d", i, line.Layer())
		}
		for j := 0; j < line.Len(); j++ {
			lon, lat, ok := line.Point(j)
			if !ok || math.IsNaN(lon) || math.IsNaN(lat) || lon < -180 || lon > 180 || lat < -90 || lat > 90 {
				t.Fatalf("line %d point %d invalid: (%v, %v, %v)", i, j, lon, lat, ok)
			}
		}
	}
	if coastlines != 1422 || boundaries != 393 {
		t.Fatalf("layer counts = (%d coastlines, %d boundaries), want (1422, 393)", coastlines, boundaries)
	}
}

func TestLoadEmbeddedAssetDeterministic(t *testing.T) {
	first, err := geodata.Decode(embeddedAsset)
	if err != nil {
		t.Fatalf("Decode() error = %v", err)
	}
	second, err := geodata.Decode(embeddedAsset)
	if err != nil {
		t.Fatalf("Decode() second error = %v", err)
	}
	if first.LineCount() != second.LineCount() || first.PointCount() != second.PointCount() {
		t.Fatal("decoded dataset counts are not deterministic")
	}
	for i := 0; i < first.LineCount(); i++ {
		lineA, _ := first.Line(i)
		lineB, _ := second.Line(i)
		if lineA.Layer() != lineB.Layer() || lineA.Len() != lineB.Len() {
			t.Fatalf("line %d differs between decodes", i)
		}
		for j := 0; j < lineA.Len(); j++ {
			lonA, latA, _ := lineA.Point(j)
			lonB, latB, _ := lineB.Point(j)
			if lonA != lonB || latA != latB {
				t.Fatalf("line %d point %d differs", i, j)
			}
		}
	}
}

func TestLoadConcurrentReaders(t *testing.T) {
	first, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan string, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			dataset, err := Load()
			if err != nil {
				errs <- err.Error()
				return
			}
			if dataset != first {
				errs <- "Load returned different dataset instances"
				return
			}
			lines := dataset.Lines()
			if len(lines) != dataset.LineCount() {
				errs <- "Lines length mismatch"
				return
			}
			if len(lines) > id {
				line := lines[id%len(lines)]
				if line.Len() > 0 {
					if _, _, ok := line.Point(0); !ok {
						errs <- "Point(0) failed"
					}
				}
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

func TestLoaderErrorIsCached(t *testing.T) {
	broken := loader{data: []byte("not a geodata asset")}
	first, err := broken.load()
	if err == nil || first != nil {
		t.Fatalf("load(corrupt) = (%v, %v), want error", first, err)
	}
	second, err := broken.load()
	if err == nil || second != nil {
		t.Fatalf("second load(corrupt) = (%v, %v), want cached error", second, err)
	}
	if first != nil || second != nil {
		t.Fatal("corrupt loader returned dataset")
	}
}
