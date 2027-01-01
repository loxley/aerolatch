package trackmap

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"aerolatch/internal/flight"
	"aerolatch/internal/mapview"
)

type trackMapPreviewCase struct {
	name     string
	snapshot flight.Snapshot
	viewport mapview.Viewport
	camera   mapview.Camera
	options  BuildOptions
}

func trackMapPreviewCases() []trackMapPreviewCase {
	viewport := mapview.Viewport{Width: 120, Height: 32}
	overrideSnapshot := trackMapRegionalSnapshot()
	overrideSnapshot.Destination = &flight.Destination{
		Airport: trackMapAirport("ALC", 38.2822, -0.5582),
		Source:  "user_override", DataSource: "OurAirports",
	}
	overrideSnapshot.Aircraft[0].Latitude = trackMapPtr(45.5)
	overrideSnapshot.Aircraft[0].Longitude = trackMapPtr(5.0)

	oneEndpoint := trackMapRegionalSnapshot()
	oneEndpoint.Route.Destination = flight.Airport{IATA: "ARN"}
	oneEndpoint.Destination = &flight.Destination{Airport: flight.Airport{IATA: "ARN"}, Source: "adsbdb"}
	oneEndpoint.Aircraft[0].Latitude = trackMapPtr(59.652)
	oneEndpoint.Aircraft[0].Longitude = trackMapPtr(17.919)

	missingRoute := trackMapRegionalSnapshot()
	missingRoute.Route = nil
	missingRoute.Destination = nil

	missingAircraft := trackMapRegionalSnapshot()
	missingAircraft.Aircraft = nil

	unavailable := flight.Snapshot{CheckedAt: trackMapTime(), Status: "not_visible", Aircraft: []flight.Aircraft{}}

	antimeridian := flight.Snapshot{
		CheckedAt: trackMapTime(), Status: "visible", RouteSource: "adsbdb",
		Route: &flight.Route{
			Origin:      trackMapAirport("NRT", 35.772, 140.392),
			Destination: trackMapAirport("LAX", 34.052, -118.244),
		},
		Destination: &flight.Destination{Airport: trackMapAirport("LAX", 34.052, -118.244), Source: "adsbdb"},
		Aircraft: []flight.Aircraft{
			trackMapAircraft("abc003", "ANA008", 40.0, -170.0, trackMapPtr(85.0)),
		},
	}

	highLatitude := flight.Snapshot{
		CheckedAt: trackMapTime(), Status: "visible", RouteSource: "adsbdb",
		Route: &flight.Route{
			Origin:      trackMapAirport("LYR", 78.246, 15.466),
			Destination: trackMapAirport("NORD", 81.6, -16.67),
		},
		Destination: &flight.Destination{Airport: trackMapAirport("NORD", 81.6, -16.67), Source: "adsbdb"},
		Aircraft: []flight.Aircraft{
			trackMapAircraft("abc004", "ARC1", 80.0, -2.0, trackMapPtr(300.0)),
		},
	}

	destinationOnly := trackMapRegionalSnapshot()
	destinationOnly.Route = nil
	destinationOnly.RouteSource = "Swedavia"
	destinationOnly.Destination = &flight.Destination{
		Airport: trackMapAirport("ALC", 38.2822, -0.5582),
		Source:  "user_override", DataSource: "OurAirports",
	}

	matched := trackMapRegionalSnapshot()
	matched.RouteSource = "adsbdb"
	matched.Destination = nil
	matched.AirportReport = &flight.AirportReport{
		Source: "Swedavia", Match: "matched", Direction: "departures",
		Flight: &flight.ScheduledFlight{
			FlightID: "SK1", Callsign: "SAS1",
			Origin:      trackMapAirport("ARN", 59.652, 17.919),
			Destination: trackMapAirport("CPH", 55.618, 12.656),
		},
	}

	shortHeight := mapview.Viewport{Width: 120, Height: 9}

	return []trackMapPreviewCase{
		{name: "regional-route", snapshot: trackMapRegionalSnapshot(), viewport: viewport},
		{name: "long-haul-route", snapshot: trackMapLongHaulSnapshot(), viewport: viewport},
		{name: "antimeridian-route", snapshot: antimeridian, viewport: viewport},
		{name: "high-latitude-route", snapshot: highLatitude, viewport: viewport},
		{name: "destination-override", snapshot: overrideSnapshot, viewport: viewport},
		{name: "destination-only-override", snapshot: destinationOnly, viewport: viewport},
		{name: "matched-swedavia-route", snapshot: matched, viewport: viewport},
		{name: "stale-matched-swedavia-fallback", snapshot: matched, viewport: viewport, options: BuildOptions{Stale: true}},
		{name: "one-endpoint-aircraft", snapshot: oneEndpoint, viewport: viewport},
		{name: "missing-route-aircraft-local", snapshot: missingRoute, viewport: viewport},
		{name: "missing-aircraft-route", snapshot: missingAircraft, viewport: viewport},
		{name: "missing-route-aircraft-unavailable", snapshot: unavailable, viewport: viewport},
		{name: "short-height-scale-hidden", snapshot: trackMapRegionalSnapshot(), viewport: shortHeight},
		{name: "explicit-scale-body-height", snapshot: trackMapRegionalSnapshot(), viewport: shortHeight, options: BuildOptions{ScaleBodyHeight: 10}},
	}
}

func trackMapMonochromeANSI(frame mapview.Frame) string {
	var b strings.Builder
	for row := 0; row < frame.Height; row++ {
		if row > 0 {
			b.WriteByte('\n')
		}
		for col := 0; col < frame.Width; col++ {
			cell := frame.CellAt(col, row)
			r := cell.Rune
			if r == 0 {
				r = ' '
			}
			style := ""
			switch cell.Role {
			case mapview.RoleReference, mapview.RoleAircraftSelected, mapview.RoleRouteEndpoint:
				style = "\x1b[1;7m"
			case mapview.RoleCoverageRing, mapview.RoleAircraftCurrent, mapview.RoleObservedFlightPath:
				style = "\x1b[1m"
			case mapview.RoleCoastlineOutside, mapview.RoleBoundaryOutside, mapview.RoleCountryLabel,
				mapview.RoleAircraftRetained, mapview.RoleReferenceRoute, mapview.RoleRouteLabel:
				style = "\x1b[2m"
			}
			if style == "" {
				b.WriteRune(r)
				continue
			}
			b.WriteString(style)
			b.WriteRune(r)
			b.WriteString("\x1b[0m")
		}
	}
	b.WriteByte('\n')
	return b.String()
}

func previewSceneMetadata(scene Scene, options BuildOptions) string {
	var b strings.Builder
	fmt.Fprintf(&b, "available=%t\n", scene.Available)
	fmt.Fprintf(&b, "origin=%.6f,%.6f\n", scene.OriginLat, scene.OriginLon)
	fmt.Fprintf(&b, "camera=center(%.6f,%.6f) scale=%.6f\n", scene.Camera.CenterEastNM, scene.Camera.CenterNorthNM, scene.Camera.Scale)
	fmt.Fprintf(&b, "layers=%d\n", scene.SceneOptions.StaticOptions.Layers)
	fmt.Fprintf(&b, "coverage_nm=%.6f\n", scene.SceneOptions.StaticOptions.CoverageNM)
	fmt.Fprintf(&b, "options=stale:%t scale_body_height:%d\n", options.Stale, options.ScaleBodyHeight)
	fmt.Fprintf(&b, "route_source=%s overridden:%t matched_swedavia:%t ignored_stale:%t path_available:%t\n",
		scene.Route.RouteSource, scene.Route.Overridden, scene.Route.MatchedSwedavia,
		scene.Route.MatchedSwedaviaIgnoredStale, scene.RouteAvailable)
	fmt.Fprintf(&b, "origin_endpoint=present:%t source:%s label:%s coordinates:%t\n",
		scene.Route.Origin.Present, scene.Route.Origin.Source, scene.Route.Origin.Label(), scene.Route.Origin.CoordinatesAvailable)
	fmt.Fprintf(&b, "destination_endpoint=present:%t source:%s label:%s coordinates:%t\n",
		scene.Route.Destination.Present, scene.Route.Destination.Source, scene.Route.Destination.Label(), scene.Route.Destination.CoordinatesAvailable)
	if scene.Route.ReferenceDestination != nil {
		fmt.Fprintf(&b, "reference_destination=present:%t source:%s label:%s coordinates:%t\n",
			scene.Route.ReferenceDestination.Present, scene.Route.ReferenceDestination.Source,
			scene.Route.ReferenceDestination.Label(), scene.Route.ReferenceDestination.CoordinatesAvailable)
	}
	fmt.Fprintf(&b, "aircraft=status:%s present:%t current:%t retained:%t position:%t safe:%t included:%t track:%t\n",
		scene.Aircraft.Status, scene.Aircraft.Present, scene.Aircraft.Current, scene.Aircraft.Retained, scene.Aircraft.HasPosition,
		scene.Aircraft.PositionSafe, scene.Aircraft.Included, scene.Aircraft.TrackAvailable)
	fmt.Fprintf(&b, "focus=mode:%s extent_nm:%.3f neutral_local:%t fit_points:%d\n",
		scene.Focus.Mode, scene.Focus.ExtentNM, scene.Focus.NeutralLocalExtent, scene.Focus.FitPoints)
	fmt.Fprintf(&b, "scale=available:%t wording:%s approximate:%t\n", scene.Scale.Available, scene.Scale.Wording,
		scene.Scale.Available && scene.Scale.Bar.Approximate)
	fmt.Fprintf(&b, "scale_help=%s\n", scene.Scale.Help)
	fmt.Fprintf(&b, "paths=%d markers=%d aircraft_overlays=%d\n",
		len(scene.SceneOptions.Paths), len(scene.SceneOptions.Markers), len(scene.SceneOptions.Aircraft))
	for index, path := range scene.SceneOptions.Paths {
		fmt.Fprintf(&b, "path[%d]=kind:%d points:%d\n", index, path.Kind, len(path.Points))
	}
	for index, marker := range scene.SceneOptions.Markers {
		fmt.Fprintf(&b, "marker[%d]=kind:%d label:%s lat:%.6f lon:%.6f\n", index, marker.Kind, marker.Label, marker.Lat, marker.Lon)
	}
	for index, overlay := range scene.SceneOptions.Aircraft {
		track := "none"
		if overlay.Track != nil {
			track = fmt.Sprintf("%.1f", *overlay.Track)
		}
		fmt.Fprintf(&b, "aircraft_overlay[%d]=hex:%s label:%s current:%t selected:%t track:%s\n",
			index, overlay.Hex, overlay.Label, overlay.Current, overlay.Selected, track)
	}
	for _, message := range scene.Messages {
		fmt.Fprintf(&b, "message=%s\n", message)
	}
	return b.String()
}

var previewRoleNames = []string{
	"none", "boundary_outside", "coastline_outside", "boundary_inside", "coastline_inside",
	"coverage_ring", "reference", "track_vector", "country_label", "observed_flight_path",
	"reference_route", "route_endpoint", "route_label", "aircraft_retained", "aircraft_current",
	"aircraft_selected",
}

func previewRoleCounts(frame mapview.Frame) string {
	counts := frameRoleCounts(frame)
	var b strings.Builder
	for index, name := range previewRoleNames {
		if count := counts[mapview.Role(index)]; count > 0 {
			fmt.Fprintf(&b, "%s=%d\n", name, count)
		}
	}
	return b.String()
}

func TestTrackMapPreviewSnapshots(t *testing.T) {
	dir := os.Getenv("TRACKMAP_PREVIEW_DIR")
	if dir == "" {
		t.Skip("set TRACKMAP_PREVIEW_DIR to write Track Map adapter preview snapshots")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create preview directory: %v", err)
	}
	for _, spec := range trackMapPreviewCases() {
		scene := BuildScene(spec.snapshot, spec.viewport, spec.camera, spec.options)
		if err := os.WriteFile(filepath.Join(dir, spec.name+".meta.txt"), []byte(previewSceneMetadata(scene, spec.options)), 0o644); err != nil {
			t.Fatal(err)
		}
		if !scene.Available {
			if scene.Focus.Mode != FocusNone || len(scene.SceneOptions.Paths) != 0 ||
				len(scene.SceneOptions.Markers) != 0 || len(scene.SceneOptions.Aircraft) != 0 {
				t.Fatalf("%s: unavailable scene fabricated geometry", spec.name)
			}
			continue
		}
		frame, err := mapview.RenderScene(scene.SceneOptions)
		if err != nil {
			t.Fatalf("%s: RenderScene() error = %v", spec.name, err)
		}
		counts := frameRoleCounts(frame)
		if counts[mapview.RoleCoverageRing] != 0 || counts[mapview.RoleReference] != 0 ||
			counts[mapview.RoleObservedFlightPath] != 0 {
			t.Fatalf("%s: forbidden roles present: %v", spec.name, counts)
		}
		text := frame.String()
		if strings.ContainsRune(text, '⊕') {
			t.Fatalf("%s: reference crosshair present", spec.name)
		}
		for _, path := range scene.SceneOptions.Paths {
			if path.Kind != mapview.PathReferenceRoute {
				t.Fatalf("%s: non-reference path kind %v", spec.name, path.Kind)
			}
		}
		if strings.Contains(text, "VERIFY") {
			t.Fatalf("%s: unexpected helper text", spec.name)
		}
		if err := os.WriteFile(filepath.Join(dir, spec.name+".txt"), []byte(text+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, spec.name+".ansi"), []byte(trackMapMonochromeANSI(frame)), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, spec.name+".roles.txt"), []byte(previewRoleCounts(frame)), 0o644); err != nil {
			t.Fatal(err)
		}
		scaleText := fmt.Sprintf("wording=%s\napproximate=%t\nhelp=%s\n",
			scene.Scale.Wording, scene.Scale.Available && scene.Scale.Bar.Approximate, scene.Scale.Help)
		if err := os.WriteFile(filepath.Join(dir, spec.name+".scale.txt"), []byte(scaleText), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTrackMapPreviewMetadataDeterministic(t *testing.T) {
	for _, spec := range trackMapPreviewCases() {
		first := BuildScene(spec.snapshot, spec.viewport, spec.camera, spec.options)
		second := BuildScene(spec.snapshot, spec.viewport, spec.camera, spec.options)
		if previewSceneMetadata(first, spec.options) != previewSceneMetadata(second, spec.options) {
			t.Fatalf("%s: non-deterministic metadata", spec.name)
		}
		if first.Available {
			bodyHeight := spec.options.ScaleBodyHeight
			if bodyHeight <= 0 {
				bodyHeight = spec.viewport.Height
			}
			bar, ok := mapview.FitScaleBarForLayout(first.Camera, first.Viewport, bodyHeight)
			if ok != first.Scale.Available {
				t.Fatalf("%s: scale availability = %v, want %v", spec.name, first.Scale.Available, ok)
			}
			if ok && (first.Scale.Bar != bar || first.Scale.Wording != bar.Wording()) {
				t.Fatalf("%s: scale metadata mismatch: %+v vs %+v", spec.name, first.Scale, bar)
			}
			if first.SceneOptions.StaticOptions.CoverageNM <= 0 || math.IsNaN(first.SceneOptions.StaticOptions.CoverageNM) {
				t.Fatalf("%s: invalid extent %v", spec.name, first.SceneOptions.StaticOptions.CoverageNM)
			}
		}
	}
}
