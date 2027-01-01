package mapview

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"

	"aerolatch/internal/geo"
)

type trackMapPreviewSpec struct {
	name     string
	viewport Viewport
	options  SceneOptions
	camera   Camera
}

type trackMapPreviewInput struct {
	refLat, refLon             float64
	originLat, originLon       float64
	destLat, destLon           float64
	obsOriginLat, obsOriginLon float64
	obsDestLat, obsDestLon     float64
	stepNM                     float64
	originLabel                string
	destLabel                  string
	aircraftLat                float64
	aircraftLon                float64
	aircraftLabel              string
	aircraftTrack              float64
	coverageNM                 float64
	layers                     LayerMask
}

func buildTrackMapPreview(t *testing.T, name string, input trackMapPreviewInput) trackMapPreviewSpec {
	t.Helper()
	viewport := Viewport{120, 32}
	route, ok := geo.SampleGreatCircleRoute(input.originLat, input.originLon, input.destLat, input.destLon, input.stepNM)
	if !ok {
		t.Fatalf("%s reference route sampling failed", name)
	}
	observed, ok := geo.SampleGreatCircleRoute(input.obsOriginLat, input.obsOriginLon, input.obsDestLat, input.obsDestLon, input.stepNM)
	if !ok {
		t.Fatalf("%s observed path sampling failed", name)
	}
	markers := []MarkerOverlay{
		{Kind: MarkerOrigin, Lat: input.originLat, Lon: input.originLon, Label: input.originLabel},
		{Kind: MarkerDestination, Lat: input.destLat, Lon: input.destLon, Label: input.destLabel},
	}
	aircraft := []Aircraft{{
		Hex: "PREVIEW1", Label: input.aircraftLabel,
		Lat: input.aircraftLat, Lon: input.aircraftLon,
		Track: float64Ptr(input.aircraftTrack), Current: true, Selected: true,
	}}
	projPoints := make([]Point, 0, len(route)+len(observed)+len(aircraft)+2)
	for _, p := range append(append(append([]geo.RoutePoint{}, route...), observed...), []geo.RoutePoint{{Lat: input.aircraftLat, Lon: input.aircraftLon}, {Lat: input.originLat, Lon: input.originLon}, {Lat: input.destLat, Lon: input.destLon}}...) {
		east, north, ok := geo.ProjectAzimuthalEquidistant(p.Lat, p.Lon, input.refLat, input.refLon)
		if !ok {
			t.Fatalf("%s projection failed for %+v", name, p)
		}
		projPoints = append(projPoints, Point{EastNM: east, NorthNM: north})
	}
	maxEastAbs, maxNorthAbs := 0.0, 0.0
	for _, p := range projPoints {
		if abs := math.Abs(p.EastNM); abs > maxEastAbs {
			maxEastAbs = abs
		}
		if abs := math.Abs(p.NorthNM); abs > maxNorthAbs {
			maxNorthAbs = abs
		}
	}
	camera := FitBounds(viewport, -maxEastAbs, -maxNorthAbs, maxEastAbs, maxNorthAbs)
	if !camera.valid() {
		t.Fatalf("%s FitBounds failed", name)
	}
	coverage := input.coverageNM
	if coverage <= 0 {
		coverage = math.Max(100, camera.Scale*float64(viewport.Width*2)/defaultFitMargin)
	}
	layers := input.layers
	if layers == 0 {
		layers = LayerCoastlines | LayerBoundaries | LayerReference
	}
	return trackMapPreviewSpec{
		name: name, viewport: viewport, camera: camera,
		options: SceneOptions{
			StaticOptions: StaticOptions{
				ReferenceLat: input.refLat, ReferenceLon: input.refLon,
				CoverageNM: coverage, Viewport: viewport, Camera: camera,
				Layers: layers,
			},
			Aircraft: aircraft,
			Paths: []PathOverlay{
				{Kind: PathObservedFlight, Points: observed},
				{Kind: PathReferenceRoute, Points: route},
			},
			Markers: markers,
		},
	}
}

func trackMapPreviewSpecs(t *testing.T) []trackMapPreviewSpec {
	t.Helper()
	regionalLat, regionalLon, ok := geo.GreatCircleMidpoint(55.618, 12.656, 59.652, 17.919)
	if !ok {
		t.Fatal("regional midpoint failed")
	}
	longLat, longLon, ok := geo.GreatCircleMidpoint(40.6413, -73.7781, 51.47, -0.4614)
	if !ok {
		t.Fatal("long-haul midpoint failed")
	}
	antiLat, antiLon, ok := geo.GreatCircleMidpoint(35.772, 140.392, 34.052, -118.244)
	if !ok {
		t.Fatal("antimeridian midpoint failed")
	}
	highLat, highLon, ok := geo.GreatCircleMidpoint(78.246, 15.466, 81.6, -16.67)
	if !ok {
		t.Fatal("high-latitude midpoint failed")
	}
	return []trackMapPreviewSpec{
		buildTrackMapPreview(t, "regional-route", trackMapPreviewInput{
			refLat: regionalLat, refLon: regionalLon,
			originLat: 55.618, originLon: 12.656, destLat: 59.652, destLon: 17.919,
			obsOriginLat: 55.50, obsOriginLon: 12.55, obsDestLat: 59.42, obsDestLon: 17.42,
			stepNM: 15, originLabel: "CPH", destLabel: "ARN",
			aircraftLat: 57.45, aircraftLon: 14.55, aircraftLabel: "SAS123", aircraftTrack: 35,
		}),
		buildTrackMapPreview(t, "long-haul-route", trackMapPreviewInput{
			refLat: longLat, refLon: longLon,
			originLat: 40.6413, originLon: -73.7781, destLat: 51.47, destLon: -0.4614,
			obsOriginLat: 40.0, obsOriginLon: -73.5, obsDestLat: 50.8, obsDestLon: -0.6,
			stepNM: 100, originLabel: "JFK", destLabel: "LHR",
			aircraftLat: 46.4, aircraftLon: -36.8, aircraftLabel: "DAL101", aircraftTrack: 70,
		}),
		buildTrackMapPreview(t, "antimeridian-route", trackMapPreviewInput{
			refLat: antiLat, refLon: antiLon,
			originLat: 35.772, originLon: 140.392, destLat: 34.052, destLon: -118.244,
			obsOriginLat: 35.2, obsOriginLon: 140.2, obsDestLat: 33.6, obsDestLon: -118.0,
			stepNM: 100, originLabel: "NRT", destLabel: "LAX",
			aircraftLat: 40.0, aircraftLon: -170.0, aircraftLabel: "ANA008", aircraftTrack: 85,
		}),
		buildTrackMapPreview(t, "high-latitude-route", trackMapPreviewInput{
			refLat: highLat, refLon: highLon,
			originLat: 78.246, originLon: 15.466, destLat: 81.6, destLon: -16.67,
			obsOriginLat: 78.0, obsOriginLon: 15.0, obsDestLat: 81.2, obsDestLon: -16.0,
			stepNM: 25, originLabel: "LYR", destLabel: "NORD",
			aircraftLat: 80.0, aircraftLon: -2.0, aircraftLabel: "ARC1", aircraftTrack: 300,
		}),
	}
}

func TestTrackMapPreviewSnapshots(t *testing.T) {
	dir := os.Getenv("MAPVIEW_TRACKMAP_PREVIEW_DIR")
	if dir == "" {
		t.Skip("set MAPVIEW_TRACKMAP_PREVIEW_DIR to write Track Map preview snapshots")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create preview directory: %v", err)
	}
	for _, spec := range trackMapPreviewSpecs(t) {
		frame, err := RenderScene(spec.options)
		if err != nil {
			t.Fatalf("%s: RenderScene() error = %v", spec.name, err)
		}
		counts := roleCounts(frame)
		if counts[RoleReferenceRoute] == 0 || counts[RoleObservedFlightPath] == 0 ||
			counts[RoleRouteEndpoint] != 2 || counts[RoleRouteLabel] == 0 ||
			counts[RoleReference] != 1 || counts[RoleAircraftSelected] == 0 {
			t.Fatalf("%s: preview roles missing: %v", spec.name, counts)
		}
		if err := os.WriteFile(filepath.Join(dir, spec.name+".txt"), []byte(frame.String()+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, spec.name+".ansi"), []byte(monochromeANSI(frame)), 0o644); err != nil {
			t.Fatal(err)
		}
		bar, ok := FitScaleBar(spec.camera, spec.viewport)
		if !ok {
			t.Fatalf("%s: FitScaleBar failed", spec.name)
		}
		scaleText := fmt.Sprintf("wording=%s\nbar=%s\napproximate=%v\nhelp=%s\n", bar.Wording(), bar.Bar(), bar.Approximate, ScaleHelpText)
		if err := os.WriteFile(filepath.Join(dir, spec.name+".scale.txt"), []byte(scaleText), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	localViewport := Viewport{120, 32}
	localCamera := FitCamera(localViewport, 50)
	longHaulCamera := FitBounds(localViewport, -2000, -400, 2000, 400)
	pannedCamera := localCamera.Pan(25, 0)
	examples := []struct {
		name   string
		camera Camera
	}{
		{"scale-local", localCamera},
		{"scale-longhaul", longHaulCamera},
		{"scale-panned", pannedCamera},
	}
	for _, tc := range examples {
		bar, ok := FitScaleBar(tc.camera, localViewport)
		if !ok {
			t.Fatalf("%s: FitScaleBar failed", tc.name)
		}
		text := fmt.Sprintf("camera=center(%v,%v) scale=%v\nwording=%s\nbar=%s\napproximate=%v\nhelp=%s\n",
			tc.camera.CenterEastNM, tc.camera.CenterNorthNM, tc.camera.Scale, bar.Wording(), bar.Bar(), bar.Approximate, ScaleHelpText)
		if err := os.WriteFile(filepath.Join(dir, tc.name+".txt"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
