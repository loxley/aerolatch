package mapview

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"sync"
	"testing"

	"aerolatch/internal/geo"
	"aerolatch/internal/geodata"
	"aerolatch/internal/geodata/embedded"
)

func float64Ptr(v float64) *float64 { return &v }

func emptyBaseDataset(t *testing.T) *geodata.Dataset {
	t.Helper()
	empty := []byte(`{"type":"FeatureCollection","features":[]}`)
	asset, _, err := geodata.GenerateAsset(empty, empty)
	if err != nil {
		t.Fatal(err)
	}
	dataset, err := geodata.Decode(asset)
	if err != nil {
		t.Fatal(err)
	}
	return dataset
}

func emptyCountryDataset(t *testing.T) *geodata.CountryDataset {
	t.Helper()
	asset, _, err := geodata.GenerateCountriesAsset([]byte(`{"type":"FeatureCollection","features":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	dataset, err := geodata.DecodeCountries(asset)
	if err != nil {
		t.Fatal(err)
	}
	return dataset
}

func syntheticCountryJSON(name, id string, bounds [4]float64, anchorLon, anchorLat float64) string {
	minLon, minLat, maxLon, maxLat := bounds[0], bounds[1], bounds[2], bounds[3]
	return fmt.Sprintf(`{
  "type":"FeatureCollection",
  "features":[{
    "type":"Feature",
    "properties":{"NAME":%q,"ADMIN":%q,"ADM0_A3":%q,"ISO_A3":%q,"LABEL_X":%g,"LABEL_Y":%g},
    "geometry":{"type":"Polygon","coordinates":[[[%g,%g],[%g,%g],[%g,%g],[%g,%g],[%g,%g]]]}
  }]
}`, name, name, id, id, anchorLon, anchorLat,
		minLon, minLat, maxLon, minLat, maxLon, maxLat, minLon, maxLat, minLon, minLat)
}

func syntheticCountryDataset(t *testing.T, features ...string) *geodata.CountryDataset {
	t.Helper()
	type rawCollection struct {
		Type     string            `json:"type"`
		Features []json.RawMessage `json:"features"`
	}
	combined := rawCollection{Type: "FeatureCollection"}
	for _, collection := range features {
		var doc rawCollection
		if err := json.Unmarshal([]byte(collection), &doc); err != nil {
			t.Fatal(err)
		}
		combined.Features = append(combined.Features, doc.Features...)
	}
	data, err := json.Marshal(combined)
	if err != nil {
		t.Fatal(err)
	}
	asset, _, err := geodata.GenerateCountriesAsset(data)
	if err != nil {
		t.Fatal(err)
	}
	dataset, err := geodata.DecodeCountries(asset)
	if err != nil {
		t.Fatal(err)
	}
	return dataset
}

func countRune(frame Frame, target rune) int {
	count := 0
	for _, cell := range frame.Cells {
		if cell.Rune == target {
			count++
		}
	}
	return count
}

func TestRenderSceneEmbeddedMalmoLabelsAndReference(t *testing.T) {
	for _, coverage := range []float64{25, 50, 100} {
		t.Run(fmt.Sprintf("%gnm", coverage), func(t *testing.T) {
			frame, err := RenderScene(SceneOptions{
				StaticOptions: StaticOptions{
					ReferenceLat: 55.6050, ReferenceLon: 13.0038,
					CoverageNM: coverage, Viewport: Viewport{120, 32},
				},
			})
			if err != nil {
				t.Fatalf("RenderScene() error = %v", err)
			}
			text := frame.String()
			if !strings.Contains(text, "Sweden") || !strings.Contains(text, "Denmark") {
				t.Fatalf("Malmö %gnm missing country labels", coverage)
			}
			if center := frame.CellAt(60, 16); center.Role != RoleReference || center.Rune != referenceGlyph {
				t.Fatalf("center = %+v, want reference crosshair", center)
			}
			if countRune(frame, referenceGlyph) != 1 {
				t.Fatalf("reference glyph count = %d", countRune(frame, referenceGlyph))
			}
			counts := roleCounts(frame)
			if counts[RoleCountryLabel] == 0 {
				t.Fatalf("missing country label role: %v", counts)
			}
			if strings.ContainsRune(text, '@') {
				t.Fatal("old @ reference glyph still present")
			}
		})
	}
}

func TestRenderSceneEmbeddedOtherRegionsAndResponsiveViewports(t *testing.T) {
	cases := []struct {
		name               string
		lat, lon, coverage float64
		viewport           Viewport
		wantLabel          string
	}{
		{"malmo-25-38x14", 55.605, 13.0038, 25, Viewport{38, 14}, "Sweden"},
		{"malmo-50-80x24", 55.605, 13.0038, 50, Viewport{80, 24}, "Denmark"},
		{"malmo-50-60x18", 55.605, 13.0038, 50, Viewport{60, 18}, "Sweden"},
		{"europe-150", 52.5, 10, 150, Viewport{120, 32}, "Germany"},
		{"fiji-120", -17.8, 179.5, 120, Viewport{120, 32}, "Fiji"},
		{"svalbard-100", 78.22, 15.63, 100, Viewport{120, 32}, "Norway"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			frame, err := RenderScene(SceneOptions{
				StaticOptions: StaticOptions{
					ReferenceLat: tc.lat, ReferenceLon: tc.lon,
					CoverageNM: tc.coverage, Viewport: tc.viewport,
				},
			})
			if err != nil {
				t.Fatalf("RenderScene() error = %v", err)
			}
			if frame.Width != tc.viewport.Width || frame.Height != tc.viewport.Height {
				t.Fatalf("frame dims = %dx%d", frame.Width, frame.Height)
			}
			text := frame.String()
			if !strings.Contains(text, tc.wantLabel) {
				t.Fatalf("missing expected country label %q", tc.wantLabel)
			}
			if countRune(frame, referenceGlyph) != 1 {
				t.Fatalf("reference glyph count = %d", countRune(frame, referenceGlyph))
			}
		})
	}
	t.Run("europe-neighbors", func(t *testing.T) {
		frame, err := RenderScene(SceneOptions{StaticOptions: StaticOptions{
			ReferenceLat: 52.5, ReferenceLon: 10, CoverageNM: 150, Viewport: Viewport{120, 32},
		}})
		if err != nil {
			t.Fatal(err)
		}
		text := frame.String()
		for _, label := range []string{"Germany", "Netherlands", "Denmark"} {
			if !strings.Contains(text, label) {
				t.Fatalf("Europe scene missing %q", label)
			}
		}
	})
}

func TestRenderSceneSkipsCountryContainingProjectionAntipode(t *testing.T) {
	frame, err := RenderScene(SceneOptions{
		StaticOptions: StaticOptions{
			ReferenceLat: -17.8, ReferenceLon: 179.5,
			CoverageNM: 120, Viewport: Viewport{120, 32},
		},
	})
	if err != nil {
		t.Fatalf("RenderScene() error = %v", err)
	}
	text := frame.String()
	if !strings.Contains(text, "Fiji") {
		t.Fatalf("Fiji scene missing country label:\n%s", text)
	}
	if strings.Contains(text, "Mali") {
		t.Fatal("antipodal country Mali was falsely labelled in Fiji scene")
	}
}

func TestRenderSceneAircraftMarkersCallsignsAndTrackVectors(t *testing.T) {
	renderer := NewSceneRenderer(emptyBaseDataset(t), emptyCountryDataset(t), 8)
	frame, err := renderer.Render(SceneOptions{
		StaticOptions: StaticOptions{
			ReferenceLat: 0, ReferenceLon: 0, CoverageNM: 120,
			Viewport: Viewport{60, 20}, Layers: LayerReference,
		},
		Aircraft: []Aircraft{
			{Hex: "A1", Label: "SEL123", Lat: 0.5, Lon: 0.5, Track: float64Ptr(90), Current: true, Selected: true},
			{Hex: "A2", Label: "CUR456", Lat: 0.5, Lon: -0.5, Track: float64Ptr(0), Current: true},
			{Hex: "A3", Label: "RET789", Lat: -0.5, Lon: 0.5},
			{Hex: "A4", Label: "GND000", Lat: -0.5, Lon: -0.5, Track: float64Ptr(180), OnGround: true, Current: true},
		},
	})
	if err != nil {
		t.Fatalf("Render() error = %v", err)
	}
	text := frame.String()
	for _, glyph := range []rune{'◉', '●', '○', '■'} {
		if countRune(frame, glyph) != 1 {
			t.Fatalf("marker glyph %q count = %d", glyph, countRune(frame, glyph))
		}
	}
	for _, label := range []string{"[SEL123]", "CUR456", "RET789", "GND000"} {
		if !strings.Contains(text, label) {
			t.Fatalf("missing callsign label %q", label)
		}
	}
	counts := roleCounts(frame)
	for _, role := range []Role{RoleAircraftSelected, RoleAircraftCurrent, RoleAircraftRetained, RoleTrackVector} {
		if counts[role] == 0 {
			t.Fatalf("missing role %d: %v", role, counts)
		}
	}
}

func TestRenderSceneTrackVectorRulesAndDirection(t *testing.T) {
	renderer := NewSceneRenderer(emptyBaseDataset(t), emptyCountryDataset(t), 8)
	base := StaticOptions{
		ReferenceLat: 0, ReferenceLon: 0, CoverageNM: 120,
		Viewport: Viewport{40, 12}, Layers: LayerCoastlines,
	}
	render := func(item Aircraft) Frame {
		t.Helper()
		frame, err := renderer.Render(SceneOptions{
			StaticOptions: base,
			Aircraft:      []Aircraft{item},
		})
		if err != nil {
			t.Fatal(err)
		}
		return frame
	}
	east := render(Aircraft{Label: "E", Lat: 0, Lon: 0, Track: float64Ptr(90), Current: true})
	if roleCounts(east)[RoleTrackVector] == 0 {
		t.Fatal("east track vector missing")
	}
	markerCol := -1
	for col := 0; col < east.Width; col++ {
		if east.CellAt(col, east.Height/2).Rune == '●' {
			markerCol = col
		}
	}
	if markerCol < 0 {
		t.Fatal("aircraft marker not found")
	}
	eastTrackRight := false
	for _, cell := range east.Cells {
		if cell.Role == RoleTrackVector {
			// Track vector must extend somewhere to the east of center for a 90-degree track.
			for row := 0; row < east.Height; row++ {
				for col := 0; col < east.Width; col++ {
					if east.CellAt(col, row).Role == RoleTrackVector && col > markerCol {
						eastTrackRight = true
					}
				}
			}
		}
	}
	if !eastTrackRight {
		t.Fatal("eastward track vector did not extend east of marker")
	}
	north := render(Aircraft{Label: "N", Lat: 0, Lon: 0, Track: float64Ptr(0), Current: true})
	if roleCounts(north)[RoleTrackVector] == 0 {
		t.Fatal("north track vector missing")
	}
	markerRow := -1
	for row := 0; row < north.Height; row++ {
		if north.CellAt(north.Width/2, row).Rune == '●' {
			markerRow = row
		}
	}
	northTrackAbove := false
	for row := 0; row < markerRow; row++ {
		for col := 0; col < north.Width; col++ {
			if north.CellAt(col, row).Role == RoleTrackVector {
				northTrackAbove = true
			}
		}
	}
	if !northTrackAbove {
		t.Fatal("northward track vector did not extend north of marker")
	}

	absenceCases := []Aircraft{
		{Label: "NIL", Lat: 0, Lon: 0, Current: true},
		{Label: "GND", Lat: 0, Lon: 0, Track: float64Ptr(45), Current: true, OnGround: true},
		{Label: "OLD", Lat: 0, Lon: 0, Track: float64Ptr(45)},
		{Label: "BAD", Lat: 0, Lon: 0, Track: float64Ptr(math.NaN()), Current: true},
		{Label: "RANGE", Lat: 0, Lon: 0, Track: float64Ptr(400), Current: true},
	}
	for _, tc := range absenceCases {
		frame := render(tc)
		if roleCounts(frame)[RoleTrackVector] != 0 {
			t.Fatalf("track vector rendered for %+v: %v", tc, roleCounts(frame))
		}
	}
}

func TestRenderSceneReferenceCrosshairSurvivesTrackVectorIntersection(t *testing.T) {
	renderer := NewSceneRenderer(emptyBaseDataset(t), emptyCountryDataset(t), 4)
	viewport := Viewport{40, 12}
	frame, err := renderer.Render(SceneOptions{
		StaticOptions: StaticOptions{
			ReferenceLat: 0, ReferenceLon: 0, CoverageNM: 120,
			Viewport: viewport, Layers: LayerReference,
		},
		Aircraft: []Aircraft{{
			Hex: "TRK1", Label: "CROSS", Lat: 0, Lon: 0.5,
			Track: float64Ptr(270), Current: true,
		}},
	})
	if err != nil {
		t.Fatalf("Render() error = %v", err)
	}
	// Reference cell is the centre cell of the viewport; the westward track
	// segment crosses it on its way past the aircraft's marker.
	referenceCol, referenceRow := viewport.Width/2, viewport.Height/2
	center := frame.CellAt(referenceCol, referenceRow)
	if center.Rune != referenceGlyph || center.Role != RoleReference {
		text := frame.String()
		t.Fatalf("reference cell after track intersection = %+v, want glyph %q RoleReference; frame:\n%s", center, referenceGlyph, text)
	}
	if countRune(frame, referenceGlyph) != 1 || roleCounts(frame)[RoleReference] != 1 {
		t.Fatalf("reference glyph/role counts = %d/%v", countRune(frame, referenceGlyph), roleCounts(frame))
	}
	if roleCounts(frame)[RoleTrackVector] == 0 {
		t.Fatal("track vector dots disappeared around reference cell")
	}
}

func TestRenderSceneCallsignPrioritySuppressionAndBounds(t *testing.T) {
	renderer := NewSceneRenderer(emptyBaseDataset(t), emptyCountryDataset(t), 4)
	frame, err := renderer.Render(SceneOptions{
		StaticOptions: StaticOptions{
			ReferenceLat: 0, ReferenceLon: 0, CoverageNM: 60,
			Viewport: Viewport{10, 1}, Layers: LayerCoastlines,
		},
		Aircraft: []Aircraft{
			{Hex: "B", Label: "OTHER", Lat: 0, Lon: 0, Current: true},
			{Hex: "A", Label: "SEL", Lat: 0, Lon: 0, Current: true, Selected: true},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	text := frame.String()
	if !strings.Contains(text, "[SEL]") {
		t.Fatalf("selected callsign missing: %q", text)
	}
	if strings.Contains(text, "OTHER") {
		t.Fatalf("colliding later callsign was not suppressed: %q", text)
	}
	if countRune(frame, '◉') != 1 {
		t.Fatalf("selected marker missing: %q", text)
	}

	// Marker remains visible when the callsign cannot fit within the pane.
	frame, err = renderer.Render(SceneOptions{
		StaticOptions: StaticOptions{
			ReferenceLat: 0, ReferenceLon: 0, CoverageNM: 60,
			Viewport: Viewport{4, 1}, Layers: LayerCoastlines,
		},
		Aircraft: []Aircraft{{Label: "LONG", Lat: 0, Lon: 0, Current: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	text = frame.String()
	if countRune(frame, '●') != 1 {
		t.Fatalf("marker missing when callsign suppressed: %q", text)
	}
	if strings.Contains(text, "LONG") {
		t.Fatalf("callsign should not fit in 4x1 viewport: %q", text)
	}
}

func TestRenderSceneReferenceMarkerWithoutOnMapLabel(t *testing.T) {
	renderer := NewSceneRenderer(emptyBaseDataset(t), emptyCountryDataset(t), 4)
	frame, err := renderer.Render(SceneOptions{
		StaticOptions: StaticOptions{
			ReferenceLat: 0, ReferenceLon: 0, CoverageNM: 60,
			Viewport: Viewport{40, 12}, Layers: LayerReference,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	text := frame.String()
	if countRune(frame, referenceGlyph) != 1 || roleCounts(frame)[RoleReference] != 1 {
		t.Fatalf("reference marker/role = %q / %v", text, roleCounts(frame))
	}
	if strings.Contains(text, "reference") || strings.Contains(text, "Reference") {
		t.Fatalf("unexpected on-map reference text: %q", text)
	}
	// Too-narrow viewport keeps the crosshair and adds no reference text.
	frame, err = renderer.Render(SceneOptions{
		StaticOptions: StaticOptions{
			ReferenceLat: 0, ReferenceLon: 0, CoverageNM: 60,
			Viewport: Viewport{3, 1}, Layers: LayerReference,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if countRune(frame, referenceGlyph) != 1 || roleCounts(frame)[RoleReference] != 1 {
		t.Fatalf("narrow reference marker/role = %q / %v", frame.String(), roleCounts(frame))
	}
	// Reference marker is absent when the reference layer is hidden.
	frame, err = renderer.Render(SceneOptions{
		StaticOptions: StaticOptions{
			ReferenceLat: 0, ReferenceLon: 0, CoverageNM: 60,
			Viewport: Viewport{40, 12}, Layers: LayerCoastlines,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if countRune(frame, referenceGlyph) != 0 || roleCounts(frame)[RoleReference] != 0 {
		t.Fatalf("reference layer hidden but marker present: %v", roleCounts(frame))
	}
}

func TestRenderSceneCountryLabelsSuppressionPriorityAndCollision(t *testing.T) {
	emptyBase := emptyBaseDataset(t)
	country := syntheticCountryJSON("Testland", "TST", [4]float64{-10, -10, 10, 10}, 0, 0)
	dataset := syntheticCountryDataset(t, country)
	renderer := NewSceneRenderer(emptyBase, dataset, 4)

	// Exactly one row and width matching label; aircraft marker blocks the only slot.
	frame, err := renderer.Render(SceneOptions{
		StaticOptions: StaticOptions{
			ReferenceLat: 0, ReferenceLon: 0, CoverageNM: 60,
			Viewport: Viewport{8, 1}, Layers: LayerCoastlines,
		},
		Aircraft: []Aircraft{{Label: "X", Lat: 0, Lon: 0, Current: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(frame.String(), "Testland") || roleCounts(frame)[RoleCountryLabel] != 0 {
		t.Fatalf("colliding country label was not suppressed: %q", frame.String())
	}
	if countRune(frame, '●') != 1 {
		t.Fatal("aircraft marker missing while country label suppressed")
	}

	// Reference crosshair takes priority over country label.
	referenceRenderer := NewSceneRenderer(emptyBase, dataset, 4)
	frame, err = referenceRenderer.Render(SceneOptions{
		StaticOptions: StaticOptions{
			ReferenceLat: 0, ReferenceLon: 0, CoverageNM: 60,
			Viewport: Viewport{10, 1},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	text := frame.String()
	if !strings.ContainsRune(text, referenceGlyph) {
		t.Fatalf("reference crosshair missing: %q", text)
	}
	if strings.Contains(text, "Testland") || roleCounts(frame)[RoleCountryLabel] != 0 {
		t.Fatalf("country label overwrote reference elements: %q", text)
	}

	// Full name too long for the viewport is suppressed.
	wideRenderer := NewSceneRenderer(emptyBase, dataset, 4)
	frame, err = wideRenderer.Render(SceneOptions{
		StaticOptions: StaticOptions{
			ReferenceLat: 0, ReferenceLon: 0, CoverageNM: 60,
			Viewport: Viewport{5, 3}, Layers: LayerCoastlines,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(frame.String(), "Testland") || roleCounts(frame)[RoleCountryLabel] != 0 {
		t.Fatalf("too-wide country label was not suppressed: %q", frame.String())
	}

	// Two competing countries in a single-row pane: second label must not overwrite first.
	first := syntheticCountryJSON("Alpha", "ALP", [4]float64{-10, -10, 10, 10}, 0, 0)
	second := syntheticCountryJSON("Bravo", "BRV", [4]float64{-10, -10, 10, 10}, 0, 0)
	competing := syntheticCountryDataset(t, first, second)
	competeRenderer := NewSceneRenderer(emptyBase, competing, 4)
	frame, err = competeRenderer.Render(SceneOptions{
		StaticOptions: StaticOptions{
			ReferenceLat: 0, ReferenceLon: 0, CoverageNM: 60,
			Viewport: Viewport{5, 1}, Layers: LayerCoastlines,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	text = frame.String()
	if !strings.Contains(text, "Alpha") || strings.Contains(text, "Bravo") {
		t.Fatalf("competing country labels = %q, want only Alpha", text)
	}
}

func TestRenderSceneDenseAircraftSuppression(t *testing.T) {
	renderer := NewSceneRenderer(emptyBaseDataset(t), emptyCountryDataset(t), 4)
	aircraft := make([]Aircraft, 0, 20)
	for i := 0; i < 20; i++ {
		aircraft = append(aircraft, Aircraft{
			Hex:      fmt.Sprintf("H%02d", i),
			Label:    fmt.Sprintf("CALL%02d", i),
			Lat:      0.1 * float64(i%5),
			Lon:      0.1 * float64(i/5),
			Track:    float64Ptr(float64(i * 17)),
			Current:  i%2 == 0,
			Selected: i == 7,
		})
	}
	frame, err := renderer.Render(SceneOptions{
		StaticOptions: StaticOptions{
			ReferenceLat: 0, ReferenceLon: 0, CoverageNM: 120,
			Viewport: Viewport{60, 20}, Layers: LayerCoastlines,
		},
		Aircraft: aircraft,
	})
	if err != nil {
		t.Fatal(err)
	}
	if countRune(frame, '◉') != 1 {
		t.Fatalf("selected marker count = %d", countRune(frame, '◉'))
	}
	if !strings.Contains(frame.String(), "[CALL07]") {
		t.Fatal("selected callsign was not prioritized")
	}
	if len(frame.Cells) != 60*20 {
		t.Fatal("unexpected dense scene frame size")
	}
}

func TestSceneRendererConcurrent(t *testing.T) {
	countries := syntheticCountryDataset(t, syntheticCountryJSON("Concurrent", "CON",
		[4]float64{-5, -5, 5, 5}, 0, 0))
	renderer := NewSceneRenderer(emptyBaseDataset(t), countries, 4)
	const workers = 8
	const iterations = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers*iterations)
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < iterations; i++ {
				frame, err := renderer.Render(SceneOptions{
					StaticOptions: StaticOptions{
						ReferenceLat: float64(worker) * 0.01,
						ReferenceLon: float64(i) * 0.01,
						CoverageNM:   60 + float64((worker+i)%3)*10,
						Viewport:     Viewport{30, 8},
						Layers:       LayerCoastlines | LayerReference,
					},
					Aircraft: []Aircraft{{Label: "TEST", Lat: 0, Lon: 0, Current: true}},
				})
				if err != nil {
					errs <- err
					continue
				}
				if frame.Width != 30 || frame.Height != 8 {
					errs <- fmt.Errorf("unexpected frame size %dx%d", frame.Width, frame.Height)
				}
			}
		}(worker)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if stats := renderer.LabelCacheStats(); stats.Entries > 4 || stats.MaxEntries != 4 {
		t.Fatalf("label cache bounds violated: %+v", stats)
	}
}

func TestEmbeddedCountryAnchorsOutsideMalmoViewportFallback(t *testing.T) {
	countries, err := embedded.LoadCountries()
	if err != nil {
		t.Fatal(err)
	}
	anchors := map[string][2]float64{}
	for i := 0; i < countries.CountryCount(); i++ {
		country, ok := countries.Country(i)
		if !ok {
			continue
		}
		if country.Name() == "Sweden" || country.Name() == "Denmark" {
			lon, lat := country.Anchor()
			anchors[country.Name()] = [2]float64{lon, lat}
		}
	}
	if len(anchors) != 2 {
		t.Fatalf("missing Sweden/Denmark anchors: %v", anchors)
	}
	for _, coverage := range []float64{25, 50, 100} {
		for name, anchor := range anchors {
			distance := geo.DistanceNM(55.6050, 13.0038, anchor[1], anchor[0])
			if distance <= coverage {
				t.Fatalf("%s anchor distance %v should be outside %v coverage", name, distance, coverage)
			}
		}
		opts := StaticOptions{
			ReferenceLat: 55.6050, ReferenceLon: 13.0038,
			CoverageNM: coverage, Viewport: Viewport{120, 32},
		}
		normalized, metrics, err := normalizeStaticOptions(opts)
		if err != nil {
			t.Fatal(err)
		}
		if coverage < 100 {
			for name, anchor := range anchors {
				east, north, ok := geo.ProjectAzimuthalEquidistant(anchor[1], anchor[0], 55.6050, 13.0038)
				if !ok {
					continue
				}
				x, y := metrics.gridFromProjected(Point{EastNM: east, NorthNM: north}, normalized.Camera)
				if _, _, visible := metrics.cellFromGrid(x, y); visible {
					t.Fatalf("%s default anchor unexpectedly visible at %gnm: %s", name, coverage, name)
				}
			}
		}
		frame, err := RenderScene(SceneOptions{StaticOptions: opts})
		if err != nil {
			t.Fatal(err)
		}
		text := frame.String()
		if !strings.Contains(text, "Sweden") || !strings.Contains(text, "Denmark") {
			t.Fatalf("labels missing at %gnm despite visible-region fallback", coverage)
		}
	}
}
