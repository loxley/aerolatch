package mapview

import (
	"errors"
	"sync"
	"testing"
)

func cacheTestOptions(coverage float64) StaticOptions {
	return StaticOptions{
		ReferenceLat: 0,
		ReferenceLon: 0,
		CoverageNM:   coverage,
		Viewport:     Viewport{60, 18},
	}
}

func TestStaticCacheHitAndFrameIsolation(t *testing.T) {
	dataset := syntheticDataset(t, syntheticLand, syntheticBoundaries)
	renderer := NewStaticRenderer(dataset, 4)
	opts := cacheTestOptions(60)
	first, err := renderer.Render(opts)
	if err != nil {
		t.Fatalf("first Render() error = %v", err)
	}
	stats := renderer.CacheStats()
	if stats.Misses != 1 || stats.Hits != 0 || stats.Entries != 1 {
		t.Fatalf("stats after first render = %+v", stats)
	}
	second, err := renderer.Render(opts)
	if err != nil {
		t.Fatalf("second Render() error = %v", err)
	}
	stats = renderer.CacheStats()
	if stats.Misses != 1 || stats.Hits != 1 || stats.Entries != 1 {
		t.Fatalf("stats after second render = %+v", stats)
	}
	first.Cells[0].Rune = 'X'
	if second.Cells[0].Rune == 'X' {
		t.Fatal("cached frame shares mutable cell backing with earlier frame")
	}
	third, err := renderer.Render(opts)
	if err != nil {
		t.Fatalf("third Render() error = %v", err)
	}
	if third.Cells[0].Rune == 'X' {
		t.Fatal("mutating returned frame poisoned cached mask")
	}
}

func TestStaticCacheKeyIsolation(t *testing.T) {
	dataset := syntheticDataset(t, syntheticLand, syntheticBoundaries)
	base := cacheTestOptions(60)
	baseCamera := FitCamera(base.Viewport, base.CoverageNM)
	tests := []struct {
		name   string
		mutate func(*StaticOptions)
	}{
		{"reference latitude", func(o *StaticOptions) { o.ReferenceLat = 0.1 }},
		{"reference longitude", func(o *StaticOptions) { o.ReferenceLon = 0.1 }},
		{"coverage radius", func(o *StaticOptions) { o.CoverageNM = 70 }},
		{"viewport width", func(o *StaticOptions) { o.Viewport.Width++ }},
		{"viewport height", func(o *StaticOptions) { o.Viewport.Height++ }},
		{"cell aspect metric", func(o *StaticOptions) { o.CellAspect = 2.2 }},
		{"camera center", func(o *StaticOptions) { o.Camera = baseCamera.Pan(2, 0) }},
		{"camera scale", func(o *StaticOptions) { o.Camera = baseCamera.Zoom(1.5) }},
		{"layer mask", func(o *StaticOptions) { o.Layers = LayerCoastlines }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			renderer := NewStaticRenderer(dataset, 4)
			if _, err := renderer.Render(base); err != nil {
				t.Fatalf("base Render() error = %v", err)
			}
			changed := base
			tc.mutate(&changed)
			if _, err := renderer.Render(changed); err != nil {
				t.Fatalf("changed Render() error = %v", err)
			}
			stats := renderer.CacheStats()
			if stats.Misses != 2 || stats.Hits != 0 || stats.Entries != 2 {
				t.Fatalf("changed key reused cache: %+v", stats)
			}
			if _, err := renderer.Render(base); err != nil {
				t.Fatalf("repeat base Render() error = %v", err)
			}
			stats = renderer.CacheStats()
			if stats.Misses != 2 || stats.Hits != 1 {
				t.Fatalf("base key not cached: %+v", stats)
			}
		})
	}
}

func TestStaticCacheEvictionAndLRU(t *testing.T) {
	dataset := syntheticDataset(t, syntheticLand, syntheticBoundaries)
	renderer := NewStaticRenderer(dataset, 2)
	for _, coverage := range []float64{50, 60, 70} {
		if _, err := renderer.Render(cacheTestOptions(coverage)); err != nil {
			t.Fatalf("Render(%v) error = %v", coverage, err)
		}
	}
	stats := renderer.CacheStats()
	if stats.Entries != 2 || stats.MaxEntries != 2 || stats.Misses != 3 || stats.Evictions != 1 {
		t.Fatalf("eviction stats = %+v", stats)
	}
	if _, err := renderer.Render(cacheTestOptions(50)); err != nil {
		t.Fatal(err)
	}
	stats = renderer.CacheStats()
	if stats.Misses != 4 || stats.Evictions != 2 || stats.Entries != 2 {
		t.Fatalf("second eviction stats = %+v", stats)
	}

	lru := NewStaticRenderer(dataset, 2)
	render := func(coverage float64) {
		if _, err := lru.Render(cacheTestOptions(coverage)); err != nil {
			t.Fatal(err)
		}
	}
	render(50)
	render(60)
	render(50)
	render(70)
	stats = lru.CacheStats()
	if stats.Evictions != 1 || stats.Hits != 1 || stats.Misses != 3 {
		t.Fatalf("lru setup stats = %+v", stats)
	}
	render(50)
	render(60)
	stats = lru.CacheStats()
	if stats.Hits != 2 || stats.Misses != 4 || stats.Evictions != 2 || stats.Entries != 2 {
		t.Fatalf("lru stats = %+v", stats)
	}
}

func TestStaticCacheBoundsAndInternalPutUpdate(t *testing.T) {
	cache := NewStaticCache(0)
	if cache.maxEntries != DefaultCacheEntries {
		t.Fatalf("default max entries = %d", cache.maxEntries)
	}
	cache = NewStaticCache(-3)
	if cache.maxEntries != DefaultCacheEntries {
		t.Fatalf("negative max entries = %d", cache.maxEntries)
	}
	cache = NewStaticCache(2)
	metrics := metricsFor(Viewport{4, 2}, DefaultCellAspect)
	first := newStaticMask(Viewport{4, 2})
	first.markGrid(metrics, 0, 0, RoleCoastlineInside)
	key := staticKey{referenceLat: 1}
	cache.put(key, first)
	first.roles[0] = RoleNone
	first.dots[0] = 0
	got, ok := cache.get(key)
	if !ok || got.roles[0] != RoleCoastlineInside || got.dots[0] == 0 {
		t.Fatalf("put did not clone mask: %+v, %v", got, ok)
	}
	updated := newStaticMask(Viewport{4, 2})
	updated.markGrid(metrics, 1, 0, RoleBoundaryOutside)
	cache.put(key, updated)
	if stats := cache.Stats(); stats.Entries != 1 || stats.Evictions != 0 || stats.Misses != 0 || stats.Hits != 1 {
		t.Fatalf("put update stats = %+v", stats)
	}
	got, _ = cache.get(key)
	if got.roles[0] != RoleBoundaryOutside {
		t.Fatalf("put update was not stored: %+v", got)
	}
	if stats := cache.Stats(); stats.Hits != 2 || stats.Misses != 0 {
		t.Fatalf("final stats = %+v", stats)
	}
}

func TestStaticCacheConcurrentRenderers(t *testing.T) {
	dataset := syntheticDataset(t, syntheticLand, syntheticBoundaries)
	renderer := NewStaticRenderer(dataset, 4)
	const workers = 10
	const iterations = 12
	var wg sync.WaitGroup
	errs := make(chan error, workers*iterations)
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < iterations; i++ {
				opts := cacheTestOptions(float64(50 + (worker+i)%3*10))
				frame, err := renderer.Render(opts)
				if err != nil {
					errs <- err
					continue
				}
				if frame.Width != opts.Viewport.Width || frame.Height != opts.Viewport.Height {
					errs <- errInvalidFrame
				}
			}
		}(worker)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent Render() error = %v", err)
	}
	stats := renderer.CacheStats()
	if stats.Entries > 4 || stats.MaxEntries != 4 {
		t.Fatalf("cache bounds violated: %+v", stats)
	}
}

var errInvalidFrame = errors.New("invalid frame dimensions")
