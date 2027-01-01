package mapview

import (
	"fmt"
	"math"
	"os"
	"reflect"
	"strings"
	"testing"

	"aerolatch/internal/geo"
	"aerolatch/internal/geodata"
	"aerolatch/internal/geodata/embedded"
)

func labelPlanForTest(t *testing.T, dataset *geodata.CountryDataset, opts StaticOptions) countryLabelPlan {
	t.Helper()
	normalized, metrics, err := normalizeStaticOptions(opts)
	if err != nil {
		t.Fatal(err)
	}
	return buildCountryLabelPlan(dataset, normalized, metrics)
}

func TestCountryLabelPlanDefaultAnchorAndVisibleRegion(t *testing.T) {
	viewport := Viewport{80, 24}
	opts := StaticOptions{
		ReferenceLat: 0, ReferenceLon: 0, CoverageNM: 120,
		Viewport: viewport,
	}
	country := syntheticCountryDataset(t, syntheticCountryJSON("Anchorland", "ANC",
		[4]float64{-2, -2, 2, 2}, 0, 0))
	plan := labelPlanForTest(t, country, opts)
	if len(plan.Countries) != 1 || len(plan.Countries[0].Candidates) == 0 {
		t.Fatalf("anchor plan = %+v", plan)
	}
	first := plan.Countries[0].Candidates[0]
	if !first.Anchor {
		t.Fatalf("default anchor candidate not preferred: %+v", first)
	}
	if first.Col != 35 || first.Row != 12 {
		t.Fatalf("default anchor placement = (%d,%d), want (35,12)", first.Col, first.Row)
	}
	again := labelPlanForTest(t, country, opts)
	if !reflect.DeepEqual(plan, again) {
		t.Fatal("country label plan is not deterministic")
	}

	outsideAnchor := syntheticCountryDataset(t, syntheticCountryJSON("Fallback", "FBK",
		[4]float64{-2, -2, 2, 2}, 50, 50))
	plan = labelPlanForTest(t, outsideAnchor, opts)
	if len(plan.Countries) != 1 || len(plan.Countries[0].Candidates) == 0 {
		t.Fatalf("fallback plan = %+v", plan)
	}
	if plan.Countries[0].Candidates[0].Anchor {
		t.Fatalf("unusable default anchor was preferred: %+v", plan.Countries[0].Candidates[0])
	}
	for _, candidate := range plan.Countries[0].Candidates {
		if candidate.Anchor {
			t.Fatalf("unexpected anchor candidate: %+v", candidate)
		}
	}

	offscreen := syntheticCountryDataset(t, syntheticCountryJSON("Hidden", "HID",
		[4]float64{100, 10, 102, 12}, 101, 11))
	if plan := labelPlanForTest(t, offscreen, opts); len(plan.Countries) != 0 {
		t.Fatalf("offscreen country produced plan: %+v", plan)
	}

	tooWide := syntheticCountryDataset(t, syntheticCountryJSON("LongCountryName", "LNG",
		[4]float64{-2, -2, 2, 2}, 0, 0))
	small := opts
	small.Viewport = Viewport{5, 3}
	if plan := labelPlanForTest(t, tooWide, small); len(plan.Countries) != 0 {
		t.Fatalf("too-wide label produced plan: %+v", plan)
	}

	antipodal := `{"type":"FeatureCollection","features":[{"type":"Feature","properties":{"NAME":"Antipodal","ADM0_A3":"ANT","LABEL_X":-160,"LABEL_Y":-40},"geometry":{"type":"Polygon","coordinates":[[[-170,-45],[-150,-45],[-160,-40],[-170,-45]]]}}]}`
	antipodalDataset := syntheticCountryDataset(t, antipodal)
	antipodalOpts := opts
	antipodalOpts.ReferenceLat, antipodalOpts.ReferenceLon = 40, 20
	if plan := labelPlanForTest(t, antipodalDataset, antipodalOpts); len(plan.Countries) != 0 {
		t.Fatalf("country with invalid projection produced plan: %+v", plan)
	}
}

func TestCountryViewportCullingBoundsAndCandidates(t *testing.T) {
	viewport := Viewport{80, 24}
	opts := StaticOptions{
		ReferenceLat: 0, ReferenceLon: 0, CoverageNM: 120,
		Viewport: viewport,
	}
	normalized, metrics, err := normalizeStaticOptions(opts)
	if err != nil {
		t.Fatal(err)
	}
	capRadius := viewportCapRadiusNM(metrics, normalized.Camera)
	if capRadius <= opts.CoverageNM {
		t.Fatalf("viewport cap radius %v should cover map corners beyond %v", capRadius, opts.CoverageNM)
	}

	visible := syntheticCountryDataset(t, syntheticCountryJSON("Visible", "VIS",
		[4]float64{-2, -2, 2, 2}, 0, 0))
	hidden := syntheticCountryDataset(t, syntheticCountryJSON("Hidden", "HID",
		[4]float64{100, 10, 102, 12}, 101, 11))
	visibleOnly := labelPlanForTest(t, visible, opts)
	if len(visibleOnly.Countries) != 1 || len(visibleOnly.Countries[0].Candidates) == 0 {
		t.Fatalf("visible country plan = %+v", visibleOnly)
	}
	first := visibleOnly.Countries[0].Candidates[0]
	if !first.Anchor || first.Col != 37 || first.Row != 12 {
		t.Fatalf("visible candidate anchor placement changed: %+v", first)
	}
	mixed := syntheticCountryDataset(t,
		syntheticCountryJSON("Visible", "VIS", [4]float64{-2, -2, 2, 2}, 0, 0),
		syntheticCountryJSON("Hidden", "HID", [4]float64{100, 10, 102, 12}, 101, 11),
	)
	plan := labelPlanForTest(t, mixed, opts)
	if len(plan.Countries) != 1 || plan.Countries[0].Name != "Visible" {
		t.Fatalf("mixed plan should retain only visible country: %+v", plan)
	}
	if !reflect.DeepEqual(plan, visibleOnly) {
		t.Fatalf("offscreen culling altered visible candidates: %+v vs %+v", plan, visibleOnly)
	}

	visibleRing := firstCountryRing(t, visible)
	if ringOutsideViewportCap(visibleRing, normalized, capRadius) {
		t.Fatal("visible country ring was culled")
	}
	hiddenRing := firstCountryRing(t, hidden)
	if !ringOutsideViewportCap(hiddenRing, normalized, capRadius) {
		t.Fatal("offscreen country ring was not culled")
	}

	// Antimeridian: nearest bbox longitude may be across the date line.
	antimeridian := syntheticCountryDataset(t, syntheticCountryJSON("DateLine", "DLN",
		[4]float64{179, -1, -179, 1}, 179.5, 0))
	antiOpts := opts
	antiOpts.ReferenceLon = 179.5
	antiPlan := labelPlanForTest(t, antimeridian, antiOpts)
	if len(antiPlan.Countries) != 1 || antiPlan.Countries[0].Name != "DateLine" {
		t.Fatalf("antimeridian visible plan missing: %+v", antiPlan)
	}
	again := labelPlanForTest(t, antimeridian, antiOpts)
	if !reflect.DeepEqual(antiPlan, again) {
		t.Fatal("antimeridian plan is not deterministic")
	}

	// High latitude: accurate culling near the pole and rejection far south.
	highLat := syntheticCountryDataset(t, syntheticCountryJSON("Highland", "HGH",
		[4]float64{14, 77, 18, 79}, 16, 78))
	highOpts := opts
	highOpts.ReferenceLat, highOpts.ReferenceLon, highOpts.CoverageNM = 78.22, 15.63, 100
	highOpts.Viewport = Viewport{120, 32}
	highPlan := labelPlanForTest(t, highLat, highOpts)
	if len(highPlan.Countries) != 1 || len(highPlan.Countries[0].Candidates) == 0 {
		t.Fatalf("high-latitude visible plan missing: %+v", highPlan)
	}
	highNorm, highMetrics, err := normalizeStaticOptions(highOpts)
	if err != nil {
		t.Fatal(err)
	}
	highRadius := viewportCapRadiusNM(highMetrics, highNorm.Camera)
	if ringOutsideViewportCap(firstCountryRing(t, highLat), highNorm, highRadius) {
		t.Fatal("high-latitude visible ring was culled")
	}
	highFar := syntheticCountryDataset(t, syntheticCountryJSON("FarSouth", "FAR",
		[4]float64{14, -50, 18, -48}, 16, -49))
	if plan := labelPlanForTest(t, highFar, highOpts); len(plan.Countries) != 0 {
		t.Fatalf("far-from-high-latitude country was not culled: %+v", plan)
	}
}

func firstCountryRing(t *testing.T, dataset *geodata.CountryDataset) geodata.CountryRing {
	t.Helper()
	country, ok := dataset.Country(0)
	if !ok {
		t.Fatal("missing synthetic country")
	}
	polygon, ok := country.Polygon(0)
	if !ok {
		t.Fatal("missing synthetic polygon")
	}
	ring, ok := polygon.Ring(0)
	if !ok {
		t.Fatal("missing synthetic ring")
	}
	return ring
}

func TestEmbeddedCountryLabelPlansPreserveVisibleRegions(t *testing.T) {
	countries, err := embedded.LoadCountries()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name       string
		lat, lon   float64
		coverage   float64
		viewport   Viewport
		wantLabels []string
		forbid     []string
	}{
		{"malmo-50", 55.605, 13.0038, 50, Viewport{120, 32}, []string{"Sweden", "Denmark"}, nil},
		{"europe-150", 52.5, 10.0, 150, Viewport{120, 32}, []string{"Germany", "Netherlands"}, nil},
		{"fiji-120", -17.8, 179.5, 120, Viewport{120, 32}, []string{"Fiji"}, []string{"Mali"}},
		{"svalbard-100", 78.22, 15.63, 100, Viewport{120, 32}, []string{"Norway"}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := StaticOptions{
				ReferenceLat: tc.lat, ReferenceLon: tc.lon,
				CoverageNM: tc.coverage, Viewport: tc.viewport,
			}
			normalized, metrics, err := normalizeStaticOptions(opts)
			if err != nil {
				t.Fatal(err)
			}
			plan := buildCountryLabelPlan(countries, normalized, metrics)
			names := map[string]countryLabelCountryPlan{}
			for _, country := range plan.Countries {
				names[country.Name] = country
				if len(country.Candidates) == 0 {
					t.Fatalf("country %q has no candidates", country.Name)
				}
			}
			for _, want := range tc.wantLabels {
				if _, ok := names[want]; !ok {
					t.Fatalf("visible country %q missing from plan: %v", want, planNames(plan))
				}
			}
			for _, forbidden := range tc.forbid {
				if _, ok := names[forbidden]; ok {
					t.Fatalf("forbidden country %q present in plan: %v", forbidden, planNames(plan))
				}
			}
			again := buildCountryLabelPlan(countries, normalized, metrics)
			if !reflect.DeepEqual(plan, again) {
				t.Fatal("embedded plan is not deterministic")
			}
		})
	}
}

func planNames(plan countryLabelPlan) []string {
	names := make([]string, 0, len(plan.Countries))
	for _, country := range plan.Countries {
		names = append(names, country.Name)
	}
	return names
}

func TestMinimumDistanceToRectNMBounds(t *testing.T) {
	const radians = math.Pi / 180
	oneDegreeNM := countryLabelEarthRadiusNM * radians
	if got := minimumDistanceToRectNM(55.605, 13.0038, 12, 55, 14, 56); got != 0 {
		t.Fatalf("inside rectangle distance = %v, want 0", got)
	}
	if got := minimumDistanceToRectNM(0, 0, -1, 10, 1, 20); math.Abs(got-10*oneDegreeNM) > 1e-6 {
		t.Fatalf("south rectangle distance = %v, want %v", got, 10*oneDegreeNM)
	}
	if got := minimumDistanceToRectNM(0, 0, 90, -10, 100, 10); math.Abs(got-90*oneDegreeNM) > 1e-6 {
		t.Fatalf("quarter-globe rectangle distance = %v, want %v", got, 90*oneDegreeNM)
	}
	// Dateline wrapping must use the short way around.
	anti := minimumDistanceToRectNM(0, -179.5, 179, -1, 180, 1)
	wantAnti := 0.5 * oneDegreeNM
	if math.Abs(anti-wantAnti) > 1e-6 {
		t.Fatalf("antimeridian rectangle distance = %v, want %v", anti, wantAnti)
	}
	// Computed distance must be a conservative lower bound versus dense samples.
	refLat, refLon := 55.605, 13.0038
	minLon, minLat, maxLon, maxLat := 8.0, 52.0, 12.0, 58.0
	lower := minimumDistanceToRectNM(refLat, refLon, minLon, minLat, maxLon, maxLat)
	sampledMin := math.Inf(1)
	for lat := minLat; lat <= maxLat+1e-9; lat += 0.25 {
		for lon := minLon; lon <= maxLon+1e-9; lon += 0.25 {
			d := geo.DistanceNM(refLat, refLon, lat, lon)
			if d < sampledMin {
				sampledMin = d
			}
		}
	}
	if lower > sampledMin+1e-6 {
		t.Fatalf("minimum distance %v exceeds sampled minimum %v", lower, sampledMin)
	}
}

func TestCountryLabelPlanAmbiguousAnchorFallsBack(t *testing.T) {
	viewport := Viewport{80, 24}
	opts := StaticOptions{
		ReferenceLat: 0, ReferenceLon: 0, CoverageNM: 120,
		Viewport: viewport,
	}
	country := syntheticCountryDataset(t, syntheticCountryJSON("VeryLongAnchorland", "VLA",
		[4]float64{-1, -1, 1, 1}, 0.98, 0))
	plan := labelPlanForTest(t, country, opts)
	if len(plan.Countries) != 1 || len(plan.Countries[0].Candidates) == 0 {
		t.Fatalf("plan = %+v", plan)
	}
	if plan.Countries[0].Candidates[0].Anchor {
		t.Fatalf("anchor candidate should not fit near country edge: %+v", plan.Countries[0].Candidates[0])
	}
}

func TestCountryVisibleMaskEvenOddAndHole(t *testing.T) {
	points := []projectedCellPoint{{0, 0}, {10, 0}, {10, 10}, {0, 10}, {0, 0}}
	mask := make([]bool, 10*10)
	rasterizeCountryRingMask(mask, 10, 10, points)
	for index, inside := range mask {
		if !inside {
			t.Fatalf("outer square cell %d not filled", index)
		}
	}
	hole := []projectedCellPoint{{2, 2}, {8, 2}, {8, 8}, {2, 8}, {2, 2}}
	rasterizeCountryRingMask(mask, 10, 10, hole)
	if mask[5*10+5] {
		t.Fatal("hole center was not toggled out by even-odd fill")
	}
	if !mask[0] {
		t.Fatal("hole toggle affected outside cell")
	}
	outside := make([]bool, 10*10)
	rasterizeCountryRingMask(outside, 10, 10, []projectedCellPoint{{20, 20}, {30, 20}, {30, 30}, {20, 30}, {20, 20}})
	for index, inside := range outside {
		if inside {
			t.Fatalf("offscreen ring marked cell %d", index)
		}
	}
	rasterizeCountryRingMask(outside, 10, 10, []projectedCellPoint{{1, 1}, {2, 1}, {2, 2}})
	prefix := buildMaskPrefix(mask, 10, 10)
	if !rectAllInside(prefix, 10, 0, 0, 2, 2) || rectAllInside(prefix, 10, 4, 4, 2, 2) ||
		rectAllInside(prefix, 10, -1, 0, 2, 2) || rectAllInside(prefix, 10, 9, 9, 2, 2) {
		t.Fatal("rectAllInside behavior unexpected")
	}
	clear := countryMaskClearance(mask, 10, 10)
	if clear[0] <= 0 || clear[5*10+5] != 0 {
		t.Fatalf("clearance values unexpected: %d %d", clear[0], clear[5*10+5])
	}
}

func TestCountryLabelCacheKeysEvictionAndStats(t *testing.T) {
	base := emptyBaseDataset(t)
	country := syntheticCountryDataset(t, syntheticCountryJSON("Keyland", "KEY",
		[4]float64{-2, -2, 2, 2}, 0, 0))
	baseOpts := StaticOptions{
		ReferenceLat: 0, ReferenceLon: 0, CoverageNM: 120,
		Viewport: Viewport{30, 8}, Layers: LayerAll,
	}
	renderBase := func(t *testing.T, renderer *SceneRenderer, opts StaticOptions) {
		t.Helper()
		if _, err := renderer.Render(SceneOptions{StaticOptions: opts}); err != nil {
			t.Fatalf("Render() error = %v", err)
		}
	}
	renderer := NewSceneRenderer(base, country, 8)
	renderBase(t, renderer, baseOpts)
	stats := renderer.LabelCacheStats()
	if stats.Misses != 1 || stats.Hits != 0 || stats.Entries != 1 {
		t.Fatalf("initial label cache stats = %+v", stats)
	}
	renderBase(t, renderer, baseOpts)
	stats = renderer.LabelCacheStats()
	if stats.Hits != 1 || stats.Misses != 1 {
		t.Fatalf("hit label cache stats = %+v", stats)
	}

	camera := FitCamera(baseOpts.Viewport, baseOpts.CoverageNM)
	tests := []struct {
		name   string
		mutate func(*StaticOptions)
	}{
		{"reference latitude", func(o *StaticOptions) { o.ReferenceLat = 0.1 }},
		{"reference longitude", func(o *StaticOptions) { o.ReferenceLon = 0.1 }},
		{"coverage radius", func(o *StaticOptions) { o.CoverageNM = 130 }},
		{"viewport width", func(o *StaticOptions) { o.Viewport.Width++ }},
		{"viewport height", func(o *StaticOptions) { o.Viewport.Height++ }},
		{"cell aspect", func(o *StaticOptions) { o.CellAspect = 2.2 }},
		{"camera center", func(o *StaticOptions) { o.Camera = camera.Pan(2, 0) }},
		{"camera scale", func(o *StaticOptions) { o.Camera = camera.Zoom(1.5) }},
		{"layers", func(o *StaticOptions) { o.Layers = LayerCoastlines }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := NewSceneRenderer(base, country, 4)
			renderBase(t, r, baseOpts)
			changed := baseOpts
			tc.mutate(&changed)
			renderBase(t, r, changed)
			stats := r.LabelCacheStats()
			if stats.Misses != 2 || stats.Hits != 0 || stats.Entries != 2 {
				t.Fatalf("changed key reused candidate cache: %+v", stats)
			}
			renderBase(t, r, baseOpts)
			stats = r.LabelCacheStats()
			if stats.Hits != 1 || stats.Misses != 2 {
				t.Fatalf("base key not cached: %+v", stats)
			}
		})
	}

	t.Run("country dataset identity", func(t *testing.T) {
		other := syntheticCountryDataset(t, syntheticCountryJSON("Otherland", "OTH",
			[4]float64{-2, -2, 2, 2}, 0, 0))
		r := NewSceneRenderer(base, country, 4)
		renderBase(t, r, baseOpts)
		r.countries = other
		renderBase(t, r, baseOpts)
		if stats := r.LabelCacheStats(); stats.Misses != 2 || stats.Hits != 0 || stats.Entries != 2 {
			t.Fatalf("dataset identity did not isolate cache: %+v", stats)
		}
		r.countries = country
		renderBase(t, r, baseOpts)
		if stats := r.LabelCacheStats(); stats.Hits != 1 || stats.Misses != 2 {
			t.Fatalf("original dataset key not cached: %+v", stats)
		}
	})
}

func TestCountryLabelCacheEvictionAndBounds(t *testing.T) {
	cache := newCountryLabelCache(0)
	if cache.maxEntries != DefaultCacheEntries {
		t.Fatalf("default label cache entries = %d", cache.maxEntries)
	}
	cache = newCountryLabelCache(-1)
	if cache.maxEntries != DefaultCacheEntries {
		t.Fatalf("negative label cache entries = %d", cache.maxEntries)
	}
	cache = newCountryLabelCache(2)
	keys := []countryLabelKey{{countryIdentity: 1}, {countryIdentity: 2}, {countryIdentity: 3}}
	for i, key := range keys[:2] {
		cache.put(key, countryLabelPlan{Countries: []countryLabelCountryPlan{{Name: fmt.Sprintf("C%d", i)}}})
	}
	plan, ok := cache.get(keys[0])
	if !ok || plan.Countries[0].Name != "C0" {
		t.Fatalf("cache get = (%+v, %v)", plan, ok)
	}
	cache.put(keys[1], countryLabelPlan{Countries: []countryLabelCountryPlan{{Name: "updated"}}})
	if updated, _ := cache.get(keys[1]); updated.Countries[0].Name != "updated" {
		t.Fatalf("existing cache entry not updated: %+v", updated)
	}
	cache.put(keys[0], countryLabelPlan{Countries: []countryLabelCountryPlan{{Name: "C0b"}}})
	cache.put(keys[2], countryLabelPlan{Countries: []countryLabelCountryPlan{{Name: "C2"}}})
	stats := cache.stats()
	if stats.Entries != 2 || stats.MaxEntries != 2 || stats.Evictions != 1 {
		t.Fatalf("label cache eviction stats = %+v", stats)
	}
	if _, ok := cache.get(keys[1]); ok {
		t.Fatal("evicted label cache key still present")
	}
	if stats := cache.stats(); stats.Misses != 1 || stats.Hits != 2 {
		t.Fatalf("label cache final stats = %+v", stats)
	}
}

func TestSceneCanvasHelpers(t *testing.T) {
	canvas := newSceneCanvas(*newStaticMask(Viewport{3, 2}))
	if _, ok := canvas.index(-1, 0); ok {
		t.Fatal("negative index accepted")
	}
	if _, ok := canvas.index(3, 0); ok {
		t.Fatal("out-of-range index accepted")
	}
	if canvas.putGlyph(-1, 0, 'X', RoleReference) {
		t.Fatal("putGlyph out of bounds accepted")
	}
	if !canvas.putGlyph(0, 0, 'X', RoleReference) {
		t.Fatal("putGlyph valid failed")
	}
	if canvas.writeText("", 0, 0, RoleCountryLabel) || canvas.writeText("abcd", 0, 0, RoleCountryLabel) {
		t.Fatal("invalid writeText accepted")
	}
	if !canvas.writeText("ab", 1, 0, RoleCountryLabel) {
		t.Fatal("valid writeText failed")
	}
	if canvas.labelFits(0, 0, 0, 0) || !canvas.labelFits(1, 2, 1, 0) {
		t.Fatal("labelFits behavior unexpected")
	}
	canvas.occupied[1*3+1] = true
	if canvas.labelFits(1, 2, 1, 1) {
		t.Fatal("labelFits ignored margin collision")
	}
	canvas.plotGridDot(metricsFor(Viewport{3, 2}, DefaultCellAspect), -5, 100, RoleTrackVector)
	canvas.plotGridDot(metricsFor(Viewport{3, 2}, DefaultCellAspect), 100, -5, RoleTrackVector)
	frame := canvas.frame()
	if len(frame.Cells) != 6 || frame.Width != 3 || frame.Height != 2 {
		t.Fatalf("canvas frame = %+v", frame)
	}
	metrics := metricsFor(Viewport{3, 2}, DefaultCellAspect)
	if _, _, ok := canvas.referenceCell(metrics, Camera{CenterEastNM: 1e9, Scale: 1}); ok {
		t.Fatal("offscreen reference cell reported visible")
	}
	prefix := buildCanvasInkPrefix(canvas)
	if prefix.rectInk(-1, 0, 1) != 0 || prefix.rectInk(0, 0, 4) != 0 || prefix.rectInk(0, 0, 0) != 0 {
		t.Fatal("ink prefix invalid bounds returned nonzero")
	}
}

func TestRenderSceneCountryLabelQuietnessAndNoHardcodedNames(t *testing.T) {
	frame, err := RenderScene(SceneOptions{
		StaticOptions: StaticOptions{
			ReferenceLat: 0, ReferenceLon: 0, CoverageNM: 120,
			Viewport: Viewport{80, 24},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(frame.Cells) != 80*24 {
		t.Fatalf("unexpected frame size: %dx%d", frame.Width, frame.Height)
	}
	forbidden := []string{"Sweden", "Denmark", "Fiji", "Svalbard", "Germany", "Netherlands", "Norway", "Malmö"}
	for _, directory := range []string{".", "../geodata"} {
		entries, err := os.ReadDir(directory)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			data, err := os.ReadFile(directory + "/" + name)
			if err != nil {
				t.Fatal(err)
			}
			for _, word := range forbidden {
				if strings.Contains(string(data), word) {
					t.Fatalf("production file %s/%s hardcodes %q", directory, name, word)
				}
			}
		}
	}
}
