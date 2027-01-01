package mapview

import (
	"math"
	"strings"
	"testing"

	"aerolatch/internal/geo"
)

func routeOverlayForTest(t *testing.T, kind PathKind, lat1, lon1, lat2, lon2, step float64) PathOverlay {
	t.Helper()
	points, ok := geo.SampleGreatCircleRoute(lat1, lon1, lat2, lon2, step)
	if !ok {
		t.Fatalf("SampleGreatCircleRoute(%v,%v -> %v,%v) failed", lat1, lon1, lat2, lon2)
	}
	return PathOverlay{Kind: kind, Points: points}
}

func projectRoutePointsForCamera(t *testing.T, referenceLat, referenceLon float64, points []geo.RoutePoint) []Point {
	t.Helper()
	projected := make([]Point, 0, len(points))
	for _, p := range points {
		east, north, ok := geo.ProjectAzimuthalEquidistant(p.Lat, p.Lon, referenceLat, referenceLon)
		if !ok {
			t.Fatalf("projection failed for %+v", p)
		}
		projected = append(projected, Point{EastNM: east, NorthNM: north})
	}
	return projected
}

func TestPathOverlayConstructorsAndInvalidInputs(t *testing.T) {
	path, ok := NewReferenceRoutePath(55.618, 12.656, 59.652, 17.919, 20)
	if !ok || path.Kind != PathReferenceRoute || len(path.Points) < 2 {
		t.Fatalf("NewReferenceRoutePath = %+v, %v", path, ok)
	}
	if path.Points[0].Lat != 55.618 || path.Points[len(path.Points)-1].Lon != 17.919 {
		t.Fatalf("reference route endpoints changed: %+v", path.Points)
	}
	if _, ok := NewReferenceRoutePath(91, 0, 0, 0, 20); ok {
		t.Fatal("invalid reference route accepted")
	}
	if _, ok := NewReferenceRoutePath(0, 0, 0, 180, 20); ok {
		t.Fatal("antipodal reference route accepted")
	}
	observed := NewObservedFlightPath([]geo.RoutePoint{{Lat: 1, Lon: 2}, {Lat: 3, Lon: 4}})
	if observed.Kind != PathObservedFlight || len(observed.Points) != 2 || observed.Points[1].Lon != 4 {
		t.Fatalf("NewObservedFlightPath = %+v", observed)
	}
}

func TestRenderSceneReferenceRoutePatternVersusObservedPath(t *testing.T) {
	renderer := NewSceneRenderer(emptyBaseDataset(t), emptyCountryDataset(t), 8)
	opts := StaticOptions{
		ReferenceLat: 0, ReferenceLon: 0, CoverageNM: 120,
		Viewport: Viewport{80, 24}, Layers: LayerReference,
	}
	reference := routeOverlayForTest(t, PathReferenceRoute, 0, -1, 0, 1, 20)
	observed := PathOverlay{Kind: PathObservedFlight, Points: reference.Points}

	referenceOnly, err := renderer.Render(SceneOptions{StaticOptions: opts, Paths: []PathOverlay{reference}})
	if err != nil {
		t.Fatal(err)
	}
	observedOnly, err := renderer.Render(SceneOptions{StaticOptions: opts, Paths: []PathOverlay{observed}})
	if err != nil {
		t.Fatal(err)
	}
	referenceCount := roleCounts(referenceOnly)[RoleReferenceRoute]
	observedCount := roleCounts(observedOnly)[RoleObservedFlightPath]
	if referenceCount == 0 || observedCount == 0 {
		t.Fatalf("path roles missing: reference=%d observed=%d", referenceCount, observedCount)
	}
	if referenceCount >= observedCount {
		t.Fatalf("dashed reference route cells %d should be fewer than continuous observed path %d", referenceCount, observedCount)
	}
	if roleCounts(referenceOnly)[RoleObservedFlightPath] != 0 || roleCounts(observedOnly)[RoleReferenceRoute] != 0 {
		t.Fatal("path roles are not distinct")
	}
	if countRune(referenceOnly, referenceGlyph) != 1 {
		t.Fatal("reference crosshair missing from reference-route scene")
	}

	both, err := renderer.Render(SceneOptions{
		StaticOptions: opts,
		Paths:         []PathOverlay{reference, observed},
	})
	if err != nil {
		t.Fatal(err)
	}
	bothCounts := roleCounts(both)
	if bothCounts[RoleReferenceRoute] == 0 || bothCounts[RoleObservedFlightPath] == 0 {
		t.Fatalf("combined scene roles = reference:%d observed:%d", bothCounts[RoleReferenceRoute], bothCounts[RoleObservedFlightPath])
	}
	ansi := monochromeANSI(both)
	if !strings.Contains(ansi, "\x1b[2m") || !strings.Contains(ansi, "\x1b[1m") {
		t.Fatalf("monochrome ANSI does not distinguish route roles: %q", ansi)
	}
	// Both reference and observed paths preserve the reference crosshair.
	if countRune(both, referenceGlyph) != 1 || roleCounts(both)[RoleReference] != 1 {
		t.Fatal("route paths overwrote reference crosshair")
	}
}

func TestRenderSceneEndpointMarkersLabelsPatternsAndCollisionPriority(t *testing.T) {
	renderer := NewSceneRenderer(emptyBaseDataset(t), emptyCountryDataset(t), 8)
	base := StaticOptions{
		ReferenceLat: 0, ReferenceLon: 0, CoverageNM: 120,
		Viewport: Viewport{80, 24}, Layers: LayerReference | LayerCoastlines,
	}
	frame, err := renderer.Render(SceneOptions{
		StaticOptions: base,
		Markers: []MarkerOverlay{
			{Kind: MarkerOrigin, Lat: 0, Lon: -1, Label: "ORIGIN"},
			{Kind: MarkerDestination, Lat: 0, Lon: 1, Label: "DEST"},
			{Kind: MarkerEndpoint, Lat: 1, Lon: 0, Label: "END"},
			{Kind: MarkerDestination, Lat: -1, Lon: 0, Glyph: 'X', Label: "OVERRIDE"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	text := frame.String()
	for _, want := range []string{"ORIGIN", "DEST", "END", "X"} {
		if !strings.Contains(text, want) {
			t.Fatalf("marker/label %q missing:\n%s", want, text)
		}
	}
	if countRune(frame, DefaultRouteOriginGlyph) != 1 ||
		countRune(frame, DefaultRouteDestinationGlyph) != 1 ||
		countRune(frame, DefaultRouteEndpointGlyph) != 1 ||
		countRune(frame, 'X') != 1 {
		t.Fatalf("default endpoint glyphs counts = origin:%d dest:%d endpoint:%d",
			countRune(frame, DefaultRouteOriginGlyph), countRune(frame, DefaultRouteDestinationGlyph), countRune(frame, DefaultRouteEndpointGlyph))
	}
	if roleCounts(frame)[RoleRouteEndpoint] != 4 || roleCounts(frame)[RoleRouteLabel] != 21 {
		t.Fatalf("route marker/label roles = %v", roleCounts(frame))
	}

	// Aircraft marker and callsign have priority over an endpoint marker/label.
	collision, err := renderer.Render(SceneOptions{
		StaticOptions: base,
		Markers:       []MarkerOverlay{{Kind: MarkerOrigin, Lat: 0.3, Lon: 0.3, Label: "APT"}},
		Aircraft: []Aircraft{
			{Hex: "A1", Label: "SEL1", Lat: 0.3, Lon: 0.3, Current: true, Selected: true},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	collisionText := collision.String()
	if !strings.Contains(collisionText, "SEL1") || !strings.Contains(collisionText, "[SEL1]") {
		if !strings.Contains(collisionText, "[SEL1]") {
			t.Fatalf("aircraft callsign lost during endpoint collision:\n%s", collisionText)
		}
	}
	if countRune(collision, '◉') != 1 {
		t.Fatalf("selected aircraft marker overwritten by endpoint marker:\n%s", collisionText)
	}
	if countRune(collision, DefaultRouteOriginGlyph) != 0 {
		t.Fatalf("endpoint marker overwrote selected aircraft:\n%s", collisionText)
	}
	// Reference crosshair has priority over a marker at the origin.
	if countRune(collision, referenceGlyph) != 1 || roleCounts(collision)[RoleReference] != 1 {
		t.Fatalf("reference crosshair missing in marker collision scene:\n%s", collisionText)
	}

	// Invalid marker coordinates are ignored safely and cannot overwrite cells.
	invalid, err := renderer.Render(SceneOptions{
		StaticOptions: base,
		Markers: []MarkerOverlay{
			{Kind: MarkerOrigin, Lat: 91, Lon: 0, Label: "BAD"},
			{Kind: MarkerDestination, Lat: 0, Lon: math.NaN(), Label: "BAD2"},
			{Kind: MarkerOrigin, Lat: 0, Lon: 180, Label: "ANTIPODE"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if roleCounts(invalid)[RoleRouteEndpoint] != 0 || roleCounts(invalid)[RoleRouteLabel] != 0 {
		t.Fatalf("invalid markers rendered roles: %v", roleCounts(invalid))
	}
}

func TestRenderSceneRouteOverlaysPreserveAircraftAndCountryLabelPriority(t *testing.T) {
	base := emptyBaseDataset(t)
	countryJSON := syntheticCountryJSON("Overlayland", "OVL", [4]float64{-10, -10, 10, 10}, 0, 0)
	countries := syntheticCountryDataset(t, countryJSON)
	countriesRenderer := NewSceneRenderer(base, countries, 8)
	emptyCountriesRenderer := NewSceneRenderer(base, emptyCountryDataset(t), 8)
	opts := StaticOptions{
		ReferenceLat: 0, ReferenceLon: 0, CoverageNM: 120,
		Viewport: Viewport{80, 24}, Layers: LayerReference | LayerCoastlines,
	}
	route := routeOverlayForTest(t, PathReferenceRoute, -1, -1, 1, 1, 30)
	observed := routeOverlayForTest(t, PathObservedFlight, -1, -0.6, 1, 0.6, 30)
	paths := []PathOverlay{route, observed}

	withCountry, err := countriesRenderer.Render(SceneOptions{StaticOptions: opts, Paths: paths})
	if err != nil {
		t.Fatal(err)
	}
	withoutCountry, err := emptyCountriesRenderer.Render(SceneOptions{StaticOptions: opts, Paths: paths})
	if err != nil {
		t.Fatal(err)
	}
	if roleCounts(withCountry)[RoleCountryLabel] == 0 {
		t.Fatal("country label unexpectedly absent from free space")
	}
	if roleCounts(withCountry)[RoleReferenceRoute] != roleCounts(withoutCountry)[RoleReferenceRoute] ||
		roleCounts(withCountry)[RoleObservedFlightPath] != roleCounts(withoutCountry)[RoleObservedFlightPath] {
		t.Fatalf("country labels overwrote route/path cells: with=%v without=%v", roleCounts(withCountry), roleCounts(withoutCountry))
	}

	// Route marker/label paths must not overwrite aircraft or reference cells.
	combined, err := countriesRenderer.Render(SceneOptions{
		StaticOptions: opts,
		Paths:         paths,
		Markers:       []MarkerOverlay{{Kind: MarkerOrigin, Lat: 0, Lon: 0, Label: "HUB"}},
		Aircraft: []Aircraft{
			{Hex: "A1", Label: "SEL1", Lat: 0.5, Lon: 0.5, Current: true, Selected: true},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	text := combined.String()
	if countRune(combined, '◉') != 1 || !strings.Contains(text, "[SEL1]") {
		t.Fatalf("aircraft marker/callsign overwritten by route overlays:\n%s", text)
	}
	if roleCounts(combined)[RoleReference] != 1 || countRune(combined, referenceGlyph) != 1 {
		t.Fatalf("reference crosshair overwritten by route marker/path overlays:\n%s", text)
	}
	if countRune(combined, DefaultRouteOriginGlyph) != 0 {
		t.Fatalf("route marker overwrote reference crosshair cell:\n%s", text)
	}
	if roleCounts(combined)[RoleReferenceRoute] == 0 || roleCounts(combined)[RoleObservedFlightPath] == 0 {
		t.Fatalf("route/path roles missing in combined scene: %v", roleCounts(combined))
	}
}

func TestRenderSceneRoutePathsAntimeridianHighLatitudeAndLongHaul(t *testing.T) {
	renderer := NewSceneRenderer(emptyBaseDataset(t), emptyCountryDataset(t), 8)
	cases := []struct {
		name                   string
		refLat, refLon         float64
		lat1, lon1, lat2, lon2 float64
		step                   float64
	}{
		{"antimeridian", 0, 179.5, 0, 179.4, 0, -179.4, 20},
		{"high-latitude", 78.22, 15.63, 78.22, 15.63, 80.0, 40.0, 20},
		{"long-haul", 47.0, -30.0, 40.6413, -73.7781, 51.47, -0.4614, 50},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			route := routeOverlayForTest(t, PathReferenceRoute, tc.lat1, tc.lon1, tc.lat2, tc.lon2, tc.step)
			projected := projectRoutePointsForCamera(t, tc.refLat, tc.refLon, route.Points)
			camera := FitPoints(Viewport{80, 24}, projected)
			if !camera.valid() {
				t.Fatalf("route camera invalid for %s", tc.name)
			}
			frame, err := renderer.Render(SceneOptions{
				StaticOptions: StaticOptions{
					ReferenceLat: tc.refLat, ReferenceLon: tc.refLon,
					CoverageNM: math.Max(100, camera.Scale*float64(80*2)/defaultFitMargin),
					Viewport:   Viewport{80, 24},
					Camera:     camera,
					Layers:     LayerReference,
				},
				Paths: []PathOverlay{route},
			})
			if err != nil {
				t.Fatalf("render %s: %v", tc.name, err)
			}
			if roleCounts(frame)[RoleReferenceRoute] == 0 {
				t.Fatalf("%s route path missing:\n%s", tc.name, frame.String())
			}
			if len(frame.Cells) != 80*24 {
				t.Fatalf("%s frame size = %d", tc.name, len(frame.Cells))
			}
		})
	}
}

func TestRenderSceneRoutePathInvalidGapAntipodalAndLongChordSafety(t *testing.T) {
	renderer := NewSceneRenderer(emptyBaseDataset(t), emptyCountryDataset(t), 8)
	opts := StaticOptions{
		ReferenceLat: 0, ReferenceLon: 0, CoverageNM: 120,
		Viewport: Viewport{60, 20}, Layers: LayerReference,
	}
	// A gap through the projection antipode/invalid point breaks the path and
	// never draws a misleading chord.
	frame, err := renderer.Render(SceneOptions{
		StaticOptions: opts,
		Paths: []PathOverlay{{
			Kind: PathObservedFlight,
			Points: []geo.RoutePoint{
				{Lat: 0, Lon: 0},
				{Lat: 0, Lon: 180},
				{Lat: 0, Lon: 1},
				{Lat: math.NaN(), Lon: 1},
				{Lat: 0, Lon: -1},
			},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if roleCounts(frame)[RoleObservedFlightPath] != 0 {
		t.Fatalf("invalid/antipodal gap produced path cells: %v", roleCounts(frame))
	}
	unknownKind, err := renderer.Render(SceneOptions{
		StaticOptions: opts,
		Paths: []PathOverlay{
			{Kind: PathKind(99), Points: []geo.RoutePoint{{Lat: 0, Lon: 0}, {Lat: 0, Lon: 1}}},
			{Kind: PathReferenceRoute},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if roleCounts(unknownKind)[RoleReferenceRoute] != 0 || roleCounts(unknownKind)[RoleObservedFlightPath] != 0 {
		t.Fatalf("unknown/empty path produced cells: %v", roleCounts(unknownKind))
	}
	// A direct unsampled long chord is rejected rather than drawn across the map.
	longChord, err := renderer.Render(SceneOptions{
		StaticOptions: opts,
		Paths: []PathOverlay{{
			Kind: PathReferenceRoute,
			Points: []geo.RoutePoint{
				{Lat: 0, Lon: -70},
				{Lat: 0, Lon: 70},
			},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if roleCounts(longChord)[RoleReferenceRoute] != 0 {
		t.Fatalf("long unsampled chord produced path cells: %v", roleCounts(longChord))
	}
	// Ample sampled route across the same span is drawn safely.
	sampled := routeOverlayForTest(t, PathReferenceRoute, 0, -70, 0, 70, 100)
	camera := FitPoints(Viewport{60, 20}, projectRoutePointsForCamera(t, 0, 0, sampled.Points))
	opts.Camera = camera
	opts.CoverageNM = 5000
	frame, err = renderer.Render(SceneOptions{StaticOptions: opts, Paths: []PathOverlay{sampled}})
	if err != nil {
		t.Fatal(err)
	}
	if roleCounts(frame)[RoleReferenceRoute] == 0 {
		t.Fatal("sampled long route missing after fitting camera")
	}
}

func TestRenderSceneRoutePathNearAntipodeChordProtection(t *testing.T) {
	renderer := NewSceneRenderer(emptyBaseDataset(t), emptyCountryDataset(t), 8)
	viewport := Viewport{60, 20}
	camera := FitCamera(viewport, 15000)
	if !camera.valid() {
		t.Fatalf("fit camera invalid: %+v", camera)
	}
	opts := StaticOptions{
		ReferenceLat: 0, ReferenceLon: 0, CoverageNM: 15000,
		Viewport: viewport, Camera: camera, Layers: LayerReference,
	}
	// Points ~486 NM apart geographically straddle the projection antipode and
	// project ~14,800 NM apart. The chord must break instead of drawing across
	// the map merely because the geographic segment is under 750 NM.
	frame, err := renderer.Render(SceneOptions{
		StaticOptions: opts,
		Paths: []PathOverlay{{
			Kind: PathReferenceRoute,
			Points: []geo.RoutePoint{
				{Lat: 4.05, Lon: 175.94},
				{Lat: 4.05, Lon: -175.94},
			},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if cells := roleCounts(frame)[RoleReferenceRoute]; cells != 0 {
		t.Fatalf("near-antipode chord produced %d route cells:\n%s", cells, frame.String())
	}
}

func TestRenderSceneRouteMarkerCollisionAndLabelFallback(t *testing.T) {
	renderer := NewSceneRenderer(emptyBaseDataset(t), emptyCountryDataset(t), 8)
	opts := StaticOptions{
		ReferenceLat: 0, ReferenceLon: 0, CoverageNM: 120,
		Viewport: Viewport{20, 8}, Layers: LayerReference,
	}
	// Conflicting markers at the same point produce deterministic first-marker
	// output and a label placed nearby only if it fits.
	frame, err := renderer.Render(SceneOptions{
		StaticOptions: opts,
		Markers: []MarkerOverlay{
			{Kind: MarkerOrigin, Lat: 0.2, Lon: 0.2, Label: "ABC"},
			{Kind: MarkerDestination, Lat: 0.2, Lon: 0.2, Label: "DEF"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	text := frame.String()
	if countRune(frame, DefaultRouteOriginGlyph) != 1 || countRune(frame, DefaultRouteDestinationGlyph) != 0 {
		t.Fatalf("conflicting marker resolution unexpected:\n%s", text)
	}
	if !strings.Contains(text, "ABC") {
		t.Fatalf("first marker label missing:\n%s", text)
	}
	again, err := renderer.Render(SceneOptions{
		StaticOptions: opts,
		Markers: []MarkerOverlay{
			{Kind: MarkerOrigin, Lat: 0.2, Lon: 0.2, Label: "ABC"},
			{Kind: MarkerDestination, Lat: 0.2, Lon: 0.2, Label: "DEF"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if again.String() != text {
		t.Fatal("marker collision placement not deterministic")
	}
}

func TestRolePriorityPreservesNearbyAndRouteOrdering(t *testing.T) {
	if !(RoleCountryLabel < RoleObservedFlightPath && RoleObservedFlightPath < RoleReferenceRoute &&
		RoleReferenceRoute < RoleRouteEndpoint && RoleRouteEndpoint < RoleRouteLabel &&
		RoleRouteLabel < RoleAircraftRetained && RoleAircraftRetained < RoleAircraftCurrent &&
		RoleAircraftCurrent < RoleAircraftSelected) {
		t.Fatalf("route/aircraft role ordering changed: country=%d observed=%d reference=%d endpoint=%d label=%d aircraft=%d/%d/%d",
			RoleCountryLabel, RoleObservedFlightPath, RoleReferenceRoute, RoleRouteEndpoint, RoleRouteLabel,
			RoleAircraftRetained, RoleAircraftCurrent, RoleAircraftSelected)
	}
}
