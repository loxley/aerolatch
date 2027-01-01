package trackmap

import (
	"errors"
	"io"
	"math"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"aerolatch/internal/flight"
	"aerolatch/internal/geo"
	"aerolatch/internal/mapview"
	"aerolatch/internal/recording"
)

func trackMapPtr[T any](value T) *T { return &value }

func trackMapAirport(code string, lat, lon float64) flight.Airport {
	return flight.Airport{IATA: code, Latitude: trackMapPtr(lat), Longitude: trackMapPtr(lon)}
}

func trackMapTime() time.Time {
	return time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
}

func trackMapAircraft(hex, callsign string, lat, lon float64, track *float64) flight.Aircraft {
	at := trackMapTime().Add(-time.Second)
	return flight.Aircraft{
		Hex: hex, Callsign: callsign, Registration: "SE-ABC", Type: "A320",
		Latitude: trackMapPtr(lat), Longitude: trackMapPtr(lon),
		AltitudeFeet: trackMapPtr(8000.0), GroundSpeed: trackMapPtr(200.0),
		Track: track, PositionUpdated: &at, LastContact: &at,
	}
}

func trackMapRegionalSnapshot() flight.Snapshot {
	at := trackMapTime()
	return flight.Snapshot{
		CheckedAt: at, Query: "SAS123", Callsign: "SAS123", Source: "ADSB.fi", Status: "visible",
		RouteSource: "adsbdb",
		Route: &flight.Route{
			Callsign: "SAS123", Origin: trackMapAirport("CPH", 55.618, 12.656),
			Destination: trackMapAirport("ARN", 59.652, 17.919),
		},
		Destination: &flight.Destination{
			Airport: trackMapAirport("ARN", 59.652, 17.919), Source: "adsbdb", DataSource: "adsbdb",
		},
		Aircraft: []flight.Aircraft{
			trackMapAircraft("abc001", "SAS123", 57.45, 14.55, trackMapPtr(35.0)),
		},
	}
}

func trackMapLongHaulSnapshot() flight.Snapshot {
	at := trackMapTime()
	return flight.Snapshot{
		CheckedAt: at, Query: "DAL101", Callsign: "DAL101", Source: "ADSB.fi", Status: "visible",
		RouteSource: "adsbdb",
		Route: &flight.Route{
			Callsign: "DAL101", Origin: trackMapAirport("JFK", 40.6413, -73.7781),
			Destination: trackMapAirport("LHR", 51.47, -0.4614),
		},
		Destination: &flight.Destination{
			Airport: trackMapAirport("LHR", 51.47, -0.4614), Source: "adsbdb", DataSource: "adsbdb",
		},
		Aircraft: []flight.Aircraft{
			trackMapAircraft("abc002", "DAL101", 46.4, -36.8, trackMapPtr(70.0)),
		},
	}
}

func frameRoleCounts(frame mapview.Frame) map[mapview.Role]int {
	counts := make(map[mapview.Role]int)
	for _, cell := range frame.Cells {
		counts[cell.Role]++
	}
	return counts
}

func renderTrackMapFrame(t *testing.T, scene Scene) mapview.Frame {
	t.Helper()
	if !scene.Available {
		t.Fatal("scene unexpectedly unavailable")
	}
	frame, err := mapview.RenderScene(scene.SceneOptions)
	if err != nil {
		t.Fatalf("RenderScene error: %v", err)
	}
	return frame
}

func assertNoRingReferenceOrObservedPath(t *testing.T, scene Scene, frame mapview.Frame) {
	t.Helper()
	if scene.SceneOptions.StaticOptions.Layers&(mapview.LayerCoverageRing|mapview.LayerReference) != 0 {
		t.Fatalf("track map layers include coverage/reference: %v", scene.SceneOptions.StaticOptions.Layers)
	}
	if scene.SceneOptions.StaticOptions.Layers != mapview.LayerCoastlines|mapview.LayerBoundaries {
		t.Fatalf("track map layers = %v, want coastlines|boundaries", scene.SceneOptions.StaticOptions.Layers)
	}
	for _, path := range scene.SceneOptions.Paths {
		if path.Kind != mapview.PathReferenceRoute {
			t.Fatalf("track map path kind = %v, want reference route only", path.Kind)
		}
	}
	counts := frameRoleCounts(frame)
	if counts[mapview.RoleCoverageRing] != 0 || counts[mapview.RoleReference] != 0 ||
		counts[mapview.RoleObservedFlightPath] != 0 {
		t.Fatalf("rendered frame contains forbidden roles: %v", counts)
	}
	if strings.ContainsRune(frame.String(), '⊕') {
		t.Fatal("rendered frame contains reference crosshair")
	}
}

func TestEndpointResolutionPrecedenceAndSources(t *testing.T) {
	viewport := mapview.Viewport{Width: 120, Height: 32}
	t.Run("reference route adsbdb fallback", func(t *testing.T) {
		s := trackMapRegionalSnapshot()
		s.Destination = nil
		scene := BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
		if !scene.Route.Origin.Present || !scene.Route.Origin.CoordinatesAvailable || scene.Route.Origin.Source != SourceAdsbdb {
			t.Fatalf("origin = %+v", scene.Route.Origin)
		}
		if !scene.Route.Destination.Present || !scene.Route.Destination.CoordinatesAvailable || scene.Route.Destination.Source != SourceAdsbdb {
			t.Fatalf("destination = %+v", scene.Route.Destination)
		}
		if scene.Route.Overridden || scene.Route.ReferenceDestination != nil || !scene.RouteAvailable || len(scene.SceneOptions.Paths) != 1 {
			t.Fatalf("route state = %+v paths=%d", scene.Route, len(scene.SceneOptions.Paths))
		}
	})

	t.Run("user override destination takes priority over reference destination", func(t *testing.T) {
		s := trackMapRegionalSnapshot()
		override := trackMapAirport("ALC", 38.2822, -0.5582)
		s.Destination = &flight.Destination{Airport: override, Source: "user_override", DataSource: "OurAirports"}
		scene := BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
		if !scene.Route.Overridden {
			t.Fatal("override not marked overridden")
		}
		if scene.Route.Destination.Airport.IATA != "ALC" || scene.Route.Destination.Source != SourceOverride || !scene.Route.Destination.CoordinatesAvailable {
			t.Fatalf("effective destination = %+v", scene.Route.Destination)
		}
		if scene.Route.ReferenceDestination == nil || scene.Route.ReferenceDestination.Airport.IATA != "ARN" {
			t.Fatalf("reference destination = %+v", scene.Route.ReferenceDestination)
		}
		if len(scene.SceneOptions.Paths) != 1 || len(scene.SceneOptions.Paths[0].Points) == 0 {
			t.Fatalf("override route paths = %+v", scene.SceneOptions.Paths)
		}
		points := scene.SceneOptions.Paths[0].Points
		first, last := points[0], points[len(points)-1]
		if first.Lat != 55.618 || first.Lon != 12.656 || last.Lat != 38.2822 || last.Lon != -0.5582 {
			t.Fatalf("route path endpoints = %+v -> %+v", first, last)
		}
		markers := scene.SceneOptions.Markers
		if len(markers) != 2 || markers[1].Kind != mapview.MarkerDestination || markers[1].Label != "ALC" || markers[1].Lat != 38.2822 {
			t.Fatalf("override destination marker = %+v", markers)
		}
		base := BuildScene(trackMapRegionalSnapshot(), viewport, mapview.Camera{}, BuildOptions{})
		if scene.RouteKey == base.RouteKey {
			t.Fatal("route key did not change for override")
		}
	})

	t.Run("override missing coordinates does not fall back to reference destination", func(t *testing.T) {
		s := trackMapRegionalSnapshot()
		s.Destination = &flight.Destination{Airport: flight.Airport{IATA: "ALC"}, Source: "user_override"}
		scene := BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
		if !scene.Route.Overridden || !scene.Route.Destination.Present || scene.Route.Destination.Airport.IATA != "ALC" {
			t.Fatalf("destination = %+v overridden=%v", scene.Route.Destination, scene.Route.Overridden)
		}
		if scene.Route.Destination.CoordinatesAvailable || scene.Route.Destination.MissingReason != "missing destination coordinates" {
			t.Fatalf("destination coordinate availability = %+v", scene.Route.Destination)
		}
		if scene.RouteAvailable || len(scene.SceneOptions.Paths) != 0 {
			t.Fatalf("override without coords produced path: %+v", scene.SceneOptions.Paths)
		}
		for _, marker := range scene.SceneOptions.Markers {
			if marker.Kind == mapview.MarkerDestination {
				t.Fatal("destination marker fabricated without coordinates")
			}
		}
		if !containsMessage(scene.Messages, "destination override coordinates unavailable") {
			t.Fatalf("missing destination override coordinate message: %v", scene.Messages)
		}
		if scene.Route.ReferenceDestination == nil || scene.Route.ReferenceDestination.Airport.IATA != "ARN" {
			t.Fatalf("reference destination not retained: %+v", scene.Route.ReferenceDestination)
		}
	})

	t.Run("swedavia sources and adsbdb sources", func(t *testing.T) {
		s := trackMapRegionalSnapshot()
		s.RouteSource = "Swedavia"
		s.Destination.Source = "swedavia"
		scene := BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
		if scene.Route.Origin.Source != SourceSwedavia || scene.Route.Destination.Source != SourceSwedavia {
			t.Fatalf("Swedavia endpoint sources = %+v / %+v", scene.Route.Origin, scene.Route.Destination)
		}
		s = trackMapRegionalSnapshot()
		s.RouteSource = "adsbdb"
		s.Destination.Source = "adsbdb"
		scene = BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
		if scene.Route.Origin.Source != SourceAdsbdb || scene.Route.Destination.Source != SourceAdsbdb {
			t.Fatalf("adsbdb endpoint sources = %+v / %+v", scene.Route.Origin, scene.Route.Destination)
		}
		// Matched Swedavia airport flight provides endpoint identity even when route is absent.
		s = trackMapRegionalSnapshot()
		s.Route = nil
		s.RouteSource = ""
		s.Destination = nil
		s.AirportReport = &flight.AirportReport{
			Source: "Swedavia", Match: "matched", Direction: "arrivals",
			Flight: &flight.ScheduledFlight{
				FlightID: "SK1", Callsign: "SAS1",
				Origin: flight.Airport{IATA: "ARN"}, Destination: flight.Airport{IATA: "CPH"},
			},
		}
		scene = BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
		if scene.Route.Origin.Source != SourceSwedavia || !scene.Route.Origin.Present || scene.Route.Origin.CoordinatesAvailable {
			t.Fatalf("matched Swedavia origin = %+v", scene.Route.Origin)
		}
		if scene.Route.Destination.Source != SourceSwedavia || !scene.Route.Destination.Present || scene.Route.Destination.CoordinatesAvailable {
			t.Fatalf("matched Swedavia destination = %+v", scene.Route.Destination)
		}
		if !containsMessage(scene.Messages, "origin coordinates unavailable") ||
			!containsMessage(scene.Messages, "destination coordinates unavailable") {
			t.Fatalf("missing coordinate messages = %v", scene.Messages)
		}
	})

	t.Run("matched Swedavia airport route takes precedence over reference route", func(t *testing.T) {
		s := trackMapRegionalSnapshot()
		s.Route = &flight.Route{
			Origin:      trackMapAirport("LHR", 51.47, -0.4614),
			Destination: trackMapAirport("JFK", 40.6413, -73.7781),
		}
		s.RouteSource = "Swedavia"
		s.Destination = &flight.Destination{Airport: trackMapAirport("CPH", 55.618, 12.656), Source: "swedavia"}
		s.AirportReport = &flight.AirportReport{
			Source: "Swedavia", Match: "matched", Direction: "departures",
			Flight: &flight.ScheduledFlight{
				FlightID: "SK409", Callsign: "SAS409", Airline: "Scandinavian Airlines",
				Origin: trackMapAirport("ARN", 59.652, 17.919), Destination: trackMapAirport("CPH", 55.618, 12.656),
			},
		}
		scene := BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
		if scene.Route.RouteSource != SourceSwedavia || scene.Route.Origin.Airport.IATA != "ARN" ||
			scene.Route.Destination.Airport.IATA != "CPH" || scene.Route.Origin.Source != SourceSwedavia ||
			scene.Route.Destination.Source != SourceSwedavia || scene.Route.Overridden {
			t.Fatalf("matched Swedavia route precedence = %+v", scene.Route)
		}
		if !scene.RouteAvailable || len(scene.SceneOptions.Paths) != 1 {
			t.Fatalf("matched Swedavia route geometry = path:%v paths:%d", scene.RouteAvailable, len(scene.SceneOptions.Paths))
		}
	})

	t.Run("matched Swedavia route reuses matching reference coordinates", func(t *testing.T) {
		s := trackMapRegionalSnapshot()
		s.Route.Origin = trackMapAirport("CPH", 55.618, 12.656)
		s.Route.Destination = trackMapAirport("ARN", 59.652, 17.919)
		s.RouteSource = "Swedavia"
		s.Destination = &flight.Destination{Airport: trackMapAirport("ARN", 59.652, 17.919), Source: "swedavia"}
		s.AirportReport = &flight.AirportReport{
			Source: "Swedavia", Match: "matched", Direction: "departures",
			Flight: &flight.ScheduledFlight{
				FlightID: "SK409", Callsign: "SAS409",
				Origin: flight.Airport{IATA: "CPH"}, Destination: flight.Airport{IATA: "ARN"},
			},
		}
		scene := BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
		if !scene.Route.Origin.CoordinatesAvailable || !scene.Route.Destination.CoordinatesAvailable ||
			scene.Route.Origin.Source != SourceSwedavia || !scene.RouteAvailable {
			t.Fatalf("merged matched Swedavia route = %+v routeAvailable=%v", scene.Route, scene.RouteAvailable)
		}
		if len(scene.SceneOptions.Paths) != 1 {
			t.Fatalf("merged matched Swedavia paths = %+v", scene.SceneOptions.Paths)
		}
		points := scene.SceneOptions.Paths[0].Points
		if first, last := points[0], points[len(points)-1]; first.Lat != 55.618 || last.Lat != 59.652 {
			t.Fatalf("merged route path endpoints = %+v -> %+v", first, last)
		}
	})

	t.Run("partial endpoints and none", func(t *testing.T) {
		s := trackMapRegionalSnapshot()
		s.Destination = nil
		s.Route.Destination = flight.Airport{}
		s.Aircraft = nil
		scene := BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
		if !scene.Route.Origin.Present || !scene.Route.Origin.CoordinatesAvailable || scene.Route.Destination.Present {
			t.Fatalf("origin-only route = %+v", scene.Route)
		}
		if scene.RouteAvailable || len(scene.SceneOptions.Paths) != 0 {
			t.Fatal("origin-only route produced a path")
		}
		if !containsMessage(scene.Messages, "route destination unavailable") {
			t.Fatalf("origin-only messages = %v", scene.Messages)
		}

		s = trackMapRegionalSnapshot()
		s.Route = nil
		s.Aircraft = nil
		scene = BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
		if scene.Route.Origin.Present || !scene.Route.Destination.Present || !scene.Route.Destination.CoordinatesAvailable {
			t.Fatalf("destination-only route = %+v", scene.Route)
		}
		if !containsMessage(scene.Messages, "route origin unavailable") {
			t.Fatalf("destination-only messages = %v", scene.Messages)
		}

		s = flight.Snapshot{CheckedAt: trackMapTime(), Status: "visible", Aircraft: []flight.Aircraft{}}
		scene = BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
		if scene.Available || scene.Route.Origin.Present || scene.Route.Destination.Present {
			t.Fatalf("empty snapshot produced geometry: %+v", scene)
		}
		if !containsMessage(scene.Messages, "route unavailable: no route endpoints") ||
			!containsMessage(scene.Messages, "no unique aircraft") {
			t.Fatalf("empty snapshot messages = %v", scene.Messages)
		}
	})
}

func containsMessage(messages []string, want string) bool {
	for _, message := range messages {
		if strings.Contains(message, want) {
			return true
		}
	}
	return false
}

func TestAircraftResolutionUniqueRetainedMultipleAndMissingPosition(t *testing.T) {
	viewport := mapview.Viewport{Width: 120, Height: 32}
	t.Run("current unique uses reported track only", func(t *testing.T) {
		s := trackMapRegionalSnapshot()
		s.Aircraft[0].Track = trackMapPtr(240.0)
		s.Aircraft[0].Calculated = &flight.CalculatedKinematics{
			GroundTrack: &flight.CalculatedMeasurement{Value: 10.0},
		}
		scene := BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
		if scene.Aircraft.Status != AircraftCurrent || !scene.Aircraft.Present || !scene.Aircraft.Current ||
			scene.Aircraft.Retained || !scene.Aircraft.Included || !scene.Aircraft.TrackAvailable {
			t.Fatalf("current aircraft state = %+v", scene.Aircraft)
		}
		if len(scene.SceneOptions.Aircraft) != 1 {
			t.Fatalf("scene aircraft = %+v", scene.SceneOptions.Aircraft)
		}
		overlay := scene.SceneOptions.Aircraft[0]
		if overlay.Track == nil || *overlay.Track != 240.0 {
			t.Fatalf("track = %v, want reported 240", overlay.Track)
		}
		if !overlay.Current || !overlay.Selected || overlay.Label != "SAS123" || overlay.Hex != "abc001" {
			t.Fatalf("aircraft overlay = %+v", overlay)
		}
	})

	t.Run("calculated heading not used when reported track absent", func(t *testing.T) {
		s := trackMapRegionalSnapshot()
		s.Aircraft[0].Track = nil
		s.Aircraft[0].Calculated = &flight.CalculatedKinematics{
			GroundTrack: &flight.CalculatedMeasurement{Value: 123.0},
		}
		scene := BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
		if scene.Aircraft.TrackAvailable || len(scene.SceneOptions.Aircraft) != 1 || scene.SceneOptions.Aircraft[0].Track != nil {
			t.Fatalf("calculated heading leaked: state=%+v overlay=%+v", scene.Aircraft, scene.SceneOptions.Aircraft)
		}
	})

	t.Run("invalid reported track is not drawn", func(t *testing.T) {
		s := trackMapRegionalSnapshot()
		s.Aircraft[0].Track = trackMapPtr(400.0)
		scene := BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
		if scene.Aircraft.TrackAvailable || scene.SceneOptions.Aircraft[0].Track != nil {
			t.Fatalf("invalid track included: %+v", scene.SceneOptions.Aircraft[0])
		}
	})

	t.Run("retained LastObserved is marked retained not current", func(t *testing.T) {
		s := trackMapRegionalSnapshot()
		retained := s.Aircraft[0]
		retained.Track = trackMapPtr(90.0)
		s.Aircraft = nil
		s.LastObserved = []flight.Aircraft{retained}
		scene := BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
		if scene.Aircraft.Status != AircraftRetained || !scene.Aircraft.Present || scene.Aircraft.Current ||
			!scene.Aircraft.Retained || !scene.Aircraft.Included {
			t.Fatalf("retained aircraft state = %+v", scene.Aircraft)
		}
		if len(scene.SceneOptions.Aircraft) != 1 {
			t.Fatalf("retained aircraft overlay = %+v", scene.SceneOptions.Aircraft)
		}
		overlay := scene.SceneOptions.Aircraft[0]
		if overlay.Current || overlay.Selected || !scene.Aircraft.TrackAvailable ||
			overlay.Track == nil || *overlay.Track != 90.0 {
			t.Fatalf("retained overlay = %+v trackAvailable=%v", overlay, scene.Aircraft.TrackAvailable)
		}
		frame := renderTrackMapFrame(t, scene)
		if counts := frameRoleCounts(frame); counts[mapview.RoleAircraftRetained] == 0 ||
			counts[mapview.RoleAircraftCurrent] != 0 || counts[mapview.RoleAircraftSelected] != 0 {
			t.Fatalf("retained roles = %v", counts)
		}
		if !containsMessage(scene.Messages, "retained aircraft observation is not current") {
			t.Fatalf("retained message missing: %v", scene.Messages)
		}
	})

	t.Run("multiple current and retained aircraft are not guessed", func(t *testing.T) {
		s := trackMapRegionalSnapshot()
		second := trackMapAircraft("abc009", "OTHER9", 56.0, 15.0, nil)
		s.Aircraft = append(s.Aircraft, second)
		scene := BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
		if scene.Aircraft.Status != AircraftMultiple || scene.Aircraft.Present || scene.Aircraft.Included {
			t.Fatalf("multiple current state = %+v", scene.Aircraft)
		}
		if len(scene.SceneOptions.Aircraft) != 0 {
			t.Fatalf("multiple current produced aircraft: %+v", scene.SceneOptions.Aircraft)
		}
		if !containsMessage(scene.Messages, "2 aircraft matches; no unique aircraft") {
			t.Fatalf("multiple message = %v", scene.Messages)
		}

		s = trackMapRegionalSnapshot()
		s.Aircraft = nil
		s.LastObserved = []flight.Aircraft{
			trackMapAircraft("abc001", "SAS123", 57.0, 14.0, nil),
			trackMapAircraft("abc002", "SAS124", 58.0, 15.0, nil),
		}
		scene = BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
		if scene.Aircraft.Status != AircraftMultiple || scene.Aircraft.Present || len(scene.SceneOptions.Aircraft) != 0 {
			t.Fatalf("multiple retained state = %+v aircraft=%+v", scene.Aircraft, scene.SceneOptions.Aircraft)
		}
		if !containsMessage(scene.Messages, "2 retained aircraft matches; no unique aircraft") {
			t.Fatalf("multiple retained message = %v", scene.Messages)
		}
	})

	t.Run("missing unique aircraft and missing position", func(t *testing.T) {
		s := trackMapRegionalSnapshot()
		s.Aircraft = nil
		scene := BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
		if scene.Aircraft.Status != AircraftNone || scene.Aircraft.Present || scene.Aircraft.Included {
			t.Fatalf("missing aircraft state = %+v", scene.Aircraft)
		}
		if !containsMessage(scene.Messages, "no unique aircraft") {
			t.Fatalf("missing aircraft message = %v", scene.Messages)
		}
		s = trackMapRegionalSnapshot()
		s.Aircraft[0].Latitude = nil
		s.Aircraft[0].Longitude = nil
		scene = BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
		if !scene.Aircraft.Present || scene.Aircraft.HasPosition || scene.Aircraft.Included ||
			len(scene.SceneOptions.Aircraft) != 0 || scene.Aircraft.MissingReason != "aircraft position unavailable" {
			t.Fatalf("missing position state = %+v options=%+v", scene.Aircraft, scene.SceneOptions.Aircraft)
		}
		if !containsMessage(scene.Messages, "aircraft position unavailable") {
			t.Fatalf("missing position message = %v", scene.Messages)
		}
	})
}

func TestFocusFramingEndpointsAircraftAndLocalFallbacks(t *testing.T) {
	viewport := mapview.Viewport{Width: 120, Height: 32}
	t.Run("both endpoints and aircraft fit all three", func(t *testing.T) {
		s := trackMapRegionalSnapshot()
		s.Aircraft[0].Latitude = trackMapPtr(56.8)
		s.Aircraft[0].Longitude = trackMapPtr(15.8)
		scene := BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
		if !scene.Available || scene.Focus.Mode != FocusRoute || scene.Focus.FitPoints != 3 {
			t.Fatalf("focus = %+v available=%v", scene.Focus, scene.Available)
		}
		midLat, midLon, ok := geo.GreatCircleMidpoint(55.618, 12.656, 59.652, 17.919)
		if !ok || math.Abs(scene.OriginLat-midLat) > 1e-9 || math.Abs(scene.OriginLon-midLon) > 1e-9 {
			t.Fatalf("origin = (%v,%v), want (%v,%v)", scene.OriginLat, scene.OriginLon, midLat, midLon)
		}
		points := []mapview.Point{}
		for _, coordinate := range [][2]float64{{55.618, 12.656}, {59.652, 17.919}, {56.8, 15.8}} {
			east, north, ok := geo.ProjectAzimuthalEquidistant(coordinate[0], coordinate[1], scene.OriginLat, scene.OriginLon)
			if !ok {
				t.Fatal("projection failed")
			}
			points = append(points, mapview.Point{EastNM: east, NorthNM: north})
		}
		if scene.Camera != mapview.FitPoints(viewport, points) {
			t.Fatalf("camera = %+v, want FitPoints", scene.Camera)
		}
		if !scene.RouteAvailable || len(scene.SceneOptions.Paths) != 1 || len(scene.SceneOptions.Markers) != 2 || len(scene.SceneOptions.Aircraft) != 1 {
			t.Fatalf("scene geometry = paths:%d markers:%d aircraft:%d routeAvail:%v",
				len(scene.SceneOptions.Paths), len(scene.SceneOptions.Markers), len(scene.SceneOptions.Aircraft), scene.RouteAvailable)
		}
	})

	t.Run("one endpoint and aircraft fit both without route path", func(t *testing.T) {
		s := trackMapRegionalSnapshot()
		s.Route.Destination = flight.Airport{IATA: "ARN"}
		s.Destination = &flight.Destination{Airport: flight.Airport{IATA: "ARN"}, Source: "adsbdb"}
		s.Aircraft[0].Latitude = trackMapPtr(59.652)
		s.Aircraft[0].Longitude = trackMapPtr(17.919)
		scene := BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
		if !scene.Available || scene.Focus.Mode != FocusEndpointAircraft || scene.Focus.FitPoints != 2 {
			t.Fatalf("focus = %+v available=%v", scene.Focus, scene.Available)
		}
		midLat, midLon, ok := geo.GreatCircleMidpoint(55.618, 12.656, 59.652, 17.919)
		if !ok || scene.OriginLat != midLat || scene.OriginLon != midLon {
			t.Fatalf("origin = (%v,%v), want midpoint (%v,%v)", scene.OriginLat, scene.OriginLon, midLat, midLon)
		}
		if scene.RouteAvailable || len(scene.SceneOptions.Paths) != 0 {
			t.Fatal("one-endpoint scene fabricated a route path")
		}
		if len(scene.SceneOptions.Markers) != 1 || scene.SceneOptions.Markers[0].Kind != mapview.MarkerOrigin {
			t.Fatalf("one-endpoint markers = %+v", scene.SceneOptions.Markers)
		}
		if len(scene.SceneOptions.Aircraft) != 1 || !scene.Aircraft.Included {
			t.Fatalf("one-endpoint aircraft = %+v", scene.Aircraft)
		}
		if !containsMessage(scene.Messages, "destination coordinates unavailable") {
			t.Fatalf("missing destination message = %v", scene.Messages)
		}
	})

	t.Run("missing route uses neutral 50 nm aircraft local extent", func(t *testing.T) {
		s := trackMapRegionalSnapshot()
		s.Route = nil
		s.Destination = nil
		scene := BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
		if !scene.Available || scene.Focus.Mode != FocusAircraftLocal || !scene.Focus.NeutralLocalExtent ||
			scene.Focus.ExtentNM != 50 || scene.Focus.FitPoints != 1 {
			t.Fatalf("local fallback focus = %+v available=%v", scene.Focus, scene.Available)
		}
		if scene.OriginLat != 57.45 || scene.OriginLon != 14.55 {
			t.Fatalf("local fallback origin = (%v,%v)", scene.OriginLat, scene.OriginLon)
		}
		if scene.Camera != mapview.FitCamera(viewport, 50) {
			t.Fatalf("local camera = %+v, want FitCamera(50)", scene.Camera)
		}
		if scene.SceneOptions.StaticOptions.CoverageNM != 50 ||
			len(scene.SceneOptions.Paths) != 0 || len(scene.SceneOptions.Markers) != 0 {
			t.Fatalf("local fallback options = %+v", scene.SceneOptions)
		}
		if len(scene.SceneOptions.Aircraft) != 1 {
			t.Fatalf("local fallback aircraft = %+v", scene.SceneOptions.Aircraft)
		}
		if !containsMessage(scene.Messages, "no route endpoints available; using neutral 50 nm local extent around aircraft") {
			t.Fatalf("local fallback messages = %v", scene.Messages)
		}
		frame := renderTrackMapFrame(t, scene)
		assertNoRingReferenceOrObservedPath(t, scene, frame)
		if counts := frameRoleCounts(frame); counts[mapview.RoleAircraftSelected] == 0 {
			t.Fatalf("local fallback aircraft marker missing: %v", counts)
		}
		if scene.Scale.Available && strings.Contains(scene.Scale.Wording, "~") {
			t.Fatalf("local fallback scale unexpectedly approximate: %q", scene.Scale.Wording)
		}
	})

	t.Run("neither route nor aircraft is unavailable", func(t *testing.T) {
		s := flight.Snapshot{CheckedAt: trackMapTime(), Status: "visible", Aircraft: []flight.Aircraft{}}
		scene := BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
		if scene.Available || scene.Focus.Mode != FocusNone {
			t.Fatalf("empty scene marked available: %+v", scene)
		}
		if !reflect.DeepEqual(scene.SceneOptions, mapview.SceneOptions{}) {
			t.Fatalf("empty scene options = %+v", scene.SceneOptions)
		}
		if len(scene.Messages) == 0 || !containsMessage(scene.Messages, "no route endpoints or aircraft position available") {
			t.Fatalf("empty scene messages = %v", scene.Messages)
		}
		if scene.Scale.Available || scene.Scale.Help == "" || scene.RouteKey == "" {
			t.Fatalf("empty scene metadata = scale:%+v key:%q", scene.Scale, scene.RouteKey)
		}
	})

	t.Run("one endpoint without aircraft uses neutral endpoint local extent", func(t *testing.T) {
		s := trackMapRegionalSnapshot()
		s.Aircraft = nil
		s.Route.Destination = flight.Airport{IATA: "ARN"}
		s.Destination = &flight.Destination{Airport: flight.Airport{IATA: "ARN"}, Source: "adsbdb"}
		scene := BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
		if scene.Focus.Mode != FocusEndpointLocal || !scene.Focus.NeutralLocalExtent || scene.Focus.ExtentNM != 50 {
			t.Fatalf("endpoint local focus = %+v", scene.Focus)
		}
		if scene.OriginLat != 55.618 || scene.OriginLon != 12.656 {
			t.Fatalf("endpoint local origin = (%v,%v)", scene.OriginLat, scene.OriginLon)
		}
		if len(scene.SceneOptions.Markers) != 1 || len(scene.SceneOptions.Paths) != 0 {
			t.Fatalf("endpoint local geometry = %+v", scene.SceneOptions)
		}
	})

	t.Run("invalid camera is ignored in favor of fit", func(t *testing.T) {
		s := trackMapRegionalSnapshot()
		scene := BuildScene(s, viewport, mapview.Camera{CenterEastNM: math.NaN(), Scale: 1}, BuildOptions{})
		if !scene.Available || !finiteFloat(scene.Camera.CenterEastNM) {
			t.Fatalf("invalid supplied camera accepted: %+v", scene.Camera)
		}
	})
}

func TestBuildSceneStaleMatchedSwedaviaAndRouteSourceMetadata(t *testing.T) {
	viewport := mapview.Viewport{Width: 120, Height: 32}
	t.Run("fresh matched Swedavia route is active", func(t *testing.T) {
		s := trackMapRegionalSnapshot()
		s.RouteSource = "adsbdb"
		s.Destination = nil
		s.AirportReport = &flight.AirportReport{
			Source: "Swedavia", Match: "matched", Direction: "departures",
			Flight: &flight.ScheduledFlight{
				FlightID: "SK1", Callsign: "SAS1",
				Origin:      trackMapAirport("ARN", 59.652, 17.919),
				Destination: trackMapAirport("CPH", 55.618, 12.656),
			},
		}
		scene := BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
		if !scene.Route.MatchedSwedavia || scene.Route.MatchedSwedaviaIgnoredStale ||
			scene.Route.Origin.Airport.IATA != "ARN" || scene.Route.Destination.Airport.IATA != "CPH" ||
			scene.Route.Origin.Source != SourceSwedavia || scene.Route.Destination.Source != SourceSwedavia ||
			scene.Route.RouteSource != SourceSwedavia {
			t.Fatalf("fresh matched route = %+v", scene.Route)
		}
		if containsMessage(scene.Messages, "matched Swedavia airport route ignored") {
			t.Fatalf("fresh matched route unexpectedly reported stale ignore: %v", scene.Messages)
		}
	})

	disabledSnapshot := func() flight.Snapshot {
		s := trackMapRegionalSnapshot()
		s.RouteSource = "adsbdb"
		s.Destination = nil
		s.AirportReport = &flight.AirportReport{
			Source: "Swedavia", Match: "matched", Direction: "departures",
			Flight: &flight.ScheduledFlight{
				FlightID: "SK1", Callsign: "SAS1",
				Origin:      trackMapAirport("ARN", 59.652, 17.919),
				Destination: trackMapAirport("CPH", 55.618, 12.656),
			},
		}
		return s
	}

	for _, tc := range []struct {
		name    string
		options BuildOptions
		mutate  func(*flight.Snapshot)
	}{
		{"caller stale option", BuildOptions{Stale: true}, func(*flight.Snapshot) {}},
		{"report stale", BuildOptions{}, func(s *flight.Snapshot) { s.AirportReport.Stale = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := disabledSnapshot()
			tc.mutate(&s)
			scene := BuildScene(s, viewport, mapview.Camera{}, tc.options)
			if scene.Route.MatchedSwedavia || !scene.Route.MatchedSwedaviaIgnoredStale {
				t.Fatalf("stale matched route flags = %+v", scene.Route)
			}
			if scene.Route.RouteSource != SourceAdsbdb || scene.Route.Origin.Airport.IATA != "CPH" ||
				scene.Route.Destination.Airport.IATA != "ARN" || scene.Route.Origin.Source != SourceAdsbdb {
				t.Fatalf("stale snapshot route fallback = %+v", scene.Route)
			}
			if !containsMessage(scene.Messages, "matched Swedavia airport route ignored: stale data") {
				t.Fatalf("stale matched route messages = %v", scene.Messages)
			}
			if !scene.RouteAvailable || len(scene.SceneOptions.Paths) != 1 {
				t.Fatalf("stale route geometry = available:%v paths:%d", scene.RouteAvailable, len(scene.SceneOptions.Paths))
			}
			points := scene.SceneOptions.Paths[0].Points
			if first := points[0]; first.Lat != 55.618 || first.Lon != 12.656 {
				t.Fatalf("stale fallback path starts at %+v, want CPH", first)
			}
			fresh := BuildScene(disabledSnapshot(), viewport, mapview.Camera{}, BuildOptions{})
			if scene.RouteKey == fresh.RouteKey {
				t.Fatal("stale matched route key matches fresh matched route key")
			}
		})
	}

	t.Run("route source stays empty without effective route", func(t *testing.T) {
		cases := []struct {
			name       string
			mutate     func(*flight.Snapshot)
			wantDest   string
			wantSource string
		}{
			{
				name: "destination-only",
				mutate: func(s *flight.Snapshot) {
					s.Route = nil
					s.RouteSource = "Swedavia"
					s.Destination = &flight.Destination{Airport: trackMapAirport("ALC", 38.2822, -0.5582), Source: "adsbdb"}
				},
				wantDest: "ALC", wantSource: SourceAdsbdb,
			},
			{
				name: "route-less aircraft local fallback",
				mutate: func(s *flight.Snapshot) {
					s.Route = nil
					s.RouteSource = "Swedavia"
					s.Destination = nil
				},
				wantDest: "", wantSource: "",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				s := trackMapRegionalSnapshot()
				tc.mutate(&s)
				scene := BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
				if scene.Route.RouteSource != "" {
					t.Fatalf("route source = %q, want empty", scene.Route.RouteSource)
				}
				if scene.Route.Destination.Airport.IATA != tc.wantDest || scene.Route.Destination.Source != tc.wantSource {
					t.Fatalf("destination metadata = %+v", scene.Route.Destination)
				}
			})
		}
	})
}

func TestFocusUnsafeAntipodalAndOffMapExclusions(t *testing.T) {
	viewport := mapview.Viewport{Width: 120, Height: 32}
	t.Run("antipodal route excludes destination and draws no path", func(t *testing.T) {
		s := flight.Snapshot{
			CheckedAt: trackMapTime(), Status: "visible",
			RouteSource: "adsbdb",
			Route: &flight.Route{
				Origin:      trackMapAirport("ORI", 0, 0),
				Destination: trackMapAirport("DST", 0, 180),
			},
			Destination: &flight.Destination{Airport: trackMapAirport("DST", 0, 180), Source: "adsbdb"},
			Aircraft:    []flight.Aircraft{},
		}
		scene := BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
		if scene.RouteAvailable || len(scene.SceneOptions.Paths) != 0 {
			t.Fatal("antipodal route created geometry")
		}
		if len(scene.SceneOptions.Markers) != 1 || scene.SceneOptions.Markers[0].Kind != mapview.MarkerOrigin {
			t.Fatalf("antipodal markers = %+v", scene.SceneOptions.Markers)
		}
		if !containsMessage(scene.Messages, "route unavailable: endpoints near projection antipode") ||
			!containsMessage(scene.Messages, "destination endpoint excluded: near projection antipode") {
			t.Fatalf("antipodal messages = %v", scene.Messages)
		}
		frame := renderTrackMapFrame(t, scene)
		assertNoRingReferenceOrObservedPath(t, scene, frame)
		if counts := frameRoleCounts(frame); counts[mapview.RoleReferenceRoute] != 0 {
			t.Fatalf("antipodal route drew path role: %v", counts)
		}
	})

	t.Run("aircraft near projection antipode is excluded from framing and overlay", func(t *testing.T) {
		s := trackMapRegionalSnapshot()
		s.Aircraft[0].Latitude = trackMapPtr(0.0)
		s.Aircraft[0].Longitude = trackMapPtr(179.5)
		// Route around origin so its midpoint is the projection origin.
		s.Route.Origin = trackMapAirport("W", 0, -1)
		s.Route.Destination = trackMapAirport("E", 0, 1)
		s.Destination = &flight.Destination{Airport: trackMapAirport("E", 0, 1), Source: "adsbdb"}
		scene := BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
		if !scene.Available || scene.Focus.Mode != FocusRoute {
			t.Fatalf("focus = %+v", scene.Focus)
		}
		if scene.Aircraft.PositionSafe || scene.Aircraft.Included || len(scene.SceneOptions.Aircraft) != 0 {
			t.Fatalf("unsafe aircraft was included: %+v options=%+v", scene.Aircraft, scene.SceneOptions.Aircraft)
		}
		if !containsMessage(scene.Messages, "aircraft position excluded: near projection antipode") {
			t.Fatalf("unsafe aircraft messages = %v", scene.Messages)
		}
		if scene.Focus.FitPoints != 2 {
			t.Fatalf("fit points = %d, want route endpoints only", scene.Focus.FitPoints)
		}
		frame := renderTrackMapFrame(t, scene)
		assertNoRingReferenceOrObservedPath(t, scene, frame)
		if counts := frameRoleCounts(frame); counts[mapview.RoleAircraftSelected] != 0 || counts[mapview.RoleReferenceRoute] == 0 {
			t.Fatalf("unsafe aircraft overlay roles = %v", counts)
		}
	})

	t.Run("unsafe endpoint with aircraft falls back safely", func(t *testing.T) {
		s := flight.Snapshot{
			CheckedAt: trackMapTime(), Status: "visible",
			RouteSource: "adsbdb",
			Route: &flight.Route{
				Origin:      trackMapAirport("ORI", 0, 0),
				Destination: trackMapAirport("DST", 0, 180),
			},
			Destination: &flight.Destination{Airport: trackMapAirport("DST", 0, 180), Source: "adsbdb"},
			Aircraft: []flight.Aircraft{
				trackMapAircraft("abc001", "SAFE1", 1, 1, nil),
			},
		}
		scene := BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
		if scene.Focus.Mode != FocusEndpointAircraft || !scene.Available {
			t.Fatalf("focus = %+v", scene.Focus)
		}
		if len(scene.SceneOptions.Markers) != 1 || scene.SceneOptions.Markers[0].Kind != mapview.MarkerOrigin {
			t.Fatalf("safe markers = %+v", scene.SceneOptions.Markers)
		}
		if len(scene.SceneOptions.Aircraft) != 1 {
			t.Fatalf("safe aircraft missing: %+v", scene.SceneOptions.Aircraft)
		}
		if !containsMessage(scene.Messages, "destination endpoint excluded: near projection antipode") {
			t.Fatalf("unsafe endpoint message = %v", scene.Messages)
		}
	})
	t.Run("near-antipodal endpoint and aircraft fall back to aircraft local focus", func(t *testing.T) {
		s := flight.Snapshot{
			CheckedAt: trackMapTime(), Status: "visible", RouteSource: "adsbdb",
			Route: &flight.Route{
				Origin:      trackMapAirport("ORI", 0, 0),
				Destination: flight.Airport{},
			},
			Aircraft: []flight.Aircraft{
				trackMapAircraft("abc001", "SAFE1", 0, 180.0, trackMapPtr(200.0)),
			},
		}
		scene := BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
		if !scene.Available || scene.Focus.Mode != FocusAircraftLocal || !scene.Focus.NeutralLocalExtent ||
			scene.Focus.ExtentNM != 50 {
			t.Fatalf("near-antipodal endpoint/aircraft focus = %+v", scene.Focus)
		}
		if scene.OriginLat != 0 || scene.OriginLon != 180 {
			t.Fatalf("expected aircraft focus origin, got (%v,%v)", scene.OriginLat, scene.OriginLon)
		}
		if len(scene.SceneOptions.Markers) != 0 || len(scene.SceneOptions.Paths) != 0 {
			t.Fatalf("near-antipodal endpoint produced geometry: %+v", scene.SceneOptions)
		}
		if !containsMessage(scene.Messages, "endpoint and aircraft near projection antipode") ||
			!containsMessage(scene.Messages, "origin endpoint excluded: near projection antipode") {
			t.Fatalf("near-antipodal endpoint messages = %v", scene.Messages)
		}
	})
}

func TestBuildSceneAircraftPriorityAndCollisionPreserved(t *testing.T) {
	viewport := mapview.Viewport{Width: 120, Height: 32}
	s := trackMapRegionalSnapshot()
	// Coincide aircraft with origin endpoint to exercise label/marker priority.
	s.Aircraft[0].Latitude = trackMapPtr(55.618)
	s.Aircraft[0].Longitude = trackMapPtr(12.656)
	scene := BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
	if !scene.Available || !scene.Aircraft.Included {
		t.Fatalf("coincident scene = %+v", scene.Focus)
	}
	frame := renderTrackMapFrame(t, scene)
	assertNoRingReferenceOrObservedPath(t, scene, frame)
	counts := frameRoleCounts(frame)
	if counts[mapview.RoleAircraftSelected] == 0 || counts[mapview.RoleReferenceRoute] == 0 ||
		counts[mapview.RoleRouteLabel] == 0 {
		t.Fatalf("overlay priority roles = %v", counts)
	}
	text := frame.String()
	if !strings.Contains(text, "[SAS123]") || !strings.Contains(text, "CPH") || !strings.Contains(text, "ARN") {
		t.Fatalf("coincident labels missing:\n%s", text)
	}
}

func TestBuildSceneCoincidentEndpointAndAircraftFocusMetadata(t *testing.T) {
	viewport := mapview.Viewport{Width: 120, Height: 32}
	s := trackMapRegionalSnapshot()
	s.Route.Destination = flight.Airport{}
	s.Destination = nil
	s.Aircraft[0].Latitude = trackMapPtr(55.618)
	s.Aircraft[0].Longitude = trackMapPtr(12.656)
	scene := BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
	if !scene.Available || scene.Focus.Mode != FocusEndpointAircraft {
		t.Fatalf("coincident focus = %+v available=%v", scene.Focus, scene.Available)
	}
	if !scene.Focus.NeutralLocalExtent || scene.Focus.ExtentNM != DefaultLocalExtentNM ||
		scene.Focus.FitPoints != 2 {
		t.Fatalf("coincident focus metadata = %+v", scene.Focus)
	}
	if !containsMessage(scene.Messages, "endpoint and aircraft coincide; using neutral local extent") {
		t.Fatalf("coincident focus messages = %v", scene.Messages)
	}
	if scene.Camera != mapview.FitCamera(viewport, DefaultLocalExtentNM) {
		t.Fatalf("coincident camera = %+v", scene.Camera)
	}
	if len(scene.SceneOptions.Markers) != 1 || len(scene.SceneOptions.Aircraft) != 1 || len(scene.SceneOptions.Paths) != 0 {
		t.Fatalf("coincident geometry = markers:%d aircraft:%d paths:%d",
			len(scene.SceneOptions.Markers), len(scene.SceneOptions.Aircraft), len(scene.SceneOptions.Paths))
	}
}

func TestBuildSceneStaticLayersNoRingNoReferenceNoObservedPath(t *testing.T) {
	viewport := mapview.Viewport{Width: 120, Height: 32}
	scene := BuildScene(trackMapRegionalSnapshot(), viewport, mapview.Camera{}, BuildOptions{})
	if !scene.Available {
		t.Fatal("regional scene unavailable")
	}
	if scene.SceneOptions.StaticOptions.Layers != mapview.LayerCoastlines|mapview.LayerBoundaries {
		t.Fatalf("layers = %v", scene.SceneOptions.StaticOptions.Layers)
	}
	if len(scene.SceneOptions.Paths) != 1 || scene.SceneOptions.Paths[0].Kind != mapview.PathReferenceRoute {
		t.Fatalf("paths = %+v", scene.SceneOptions.Paths)
	}
	frame := renderTrackMapFrame(t, scene)
	assertNoRingReferenceOrObservedPath(t, scene, frame)
	counts := frameRoleCounts(frame)
	if counts[mapview.RoleReferenceRoute] == 0 || counts[mapview.RoleRouteEndpoint] != 2 ||
		counts[mapview.RoleRouteLabel] == 0 || counts[mapview.RoleAircraftSelected] == 0 {
		t.Fatalf("regional scene roles = %v", counts)
	}
	if counts[mapview.RoleCoastlineInside] == 0 && counts[mapview.RoleCoastlineOutside] == 0 {
		t.Fatalf("coastline roles missing alongside route: %v", counts)
	}
	// Route labels and callsigns remain visible in plain frame text.
	text := frame.String()
	for _, want := range []string{"CPH", "ARN", "[SAS123]"} {
		if !strings.Contains(text, want) {
			t.Fatalf("rendered frame missing %q:\n%s", want, text)
		}
	}
}

func TestBuildSceneRouteFramingLongHaulAntimeridianHighLatitudeAndScale(t *testing.T) {
	viewport := mapview.Viewport{Width: 120, Height: 32}
	t.Run("regional exact scale and route framing", func(t *testing.T) {
		s := trackMapRegionalSnapshot()
		midLat, midLon, _ := geo.GreatCircleMidpoint(55.618, 12.656, 59.652, 17.919)
		s.Aircraft[0].Latitude = trackMapPtr(midLat)
		s.Aircraft[0].Longitude = trackMapPtr(midLon)
		scene := BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
		if !scene.Available || !scene.RouteAvailable || scene.Focus.Mode != FocusRoute {
			t.Fatalf("regional scene = %+v", scene.Focus)
		}
		if !scene.Scale.Available || scene.Scale.Wording == "" || strings.Contains(scene.Scale.Wording, "~") {
			t.Fatalf("regional scale should be exact: %+v", scene.Scale)
		}
		frame := renderTrackMapFrame(t, scene)
		assertNoRingReferenceOrObservedPath(t, scene, frame)
		if frameRoleCounts(frame)[mapview.RoleReferenceRoute] == 0 {
			t.Fatal("regional route role missing")
		}
	})

	t.Run("long-haul approximate scale", func(t *testing.T) {
		scene := BuildScene(trackMapLongHaulSnapshot(), viewport, mapview.Camera{}, BuildOptions{})
		if !scene.Available || !scene.RouteAvailable || scene.Focus.Mode != FocusRoute {
			t.Fatalf("long-haul scene = %+v", scene.Focus)
		}
		if !scene.Scale.Available || !scene.Scale.Bar.Approximate || !strings.Contains(scene.Scale.Wording, "~") {
			t.Fatalf("long-haul scale should be approximate: %+v", scene.Scale)
		}
		if scene.Scale.Help != mapview.ScaleHelpText {
			t.Fatal("scale help metadata missing")
		}
		frame := renderTrackMapFrame(t, scene)
		assertNoRingReferenceOrObservedPath(t, scene, frame)
		if frameRoleCounts(frame)[mapview.RoleReferenceRoute] == 0 {
			t.Fatal("long-haul route role missing")
		}
	})

	t.Run("antimeridian route", func(t *testing.T) {
		s := flight.Snapshot{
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
		scene := BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
		if !scene.Available || !scene.RouteAvailable {
			t.Fatalf("antimeridian scene unavailable: %+v", scene.Focus)
		}
		if len(scene.SceneOptions.Paths) != 1 {
			t.Fatalf("antimeridian paths = %+v", scene.SceneOptions.Paths)
		}
		crosses := false
		for _, point := range scene.SceneOptions.Paths[0].Points {
			if math.Abs(point.Lon) > 179 {
				crosses = true
			}
		}
		if !crosses {
			t.Fatal("antimeridian route path did not cross the dateline")
		}
		if !scene.Scale.Available || !scene.Scale.Bar.Approximate {
			t.Fatalf("antimeridian scale should be approximate: %+v", scene.Scale)
		}
		frame := renderTrackMapFrame(t, scene)
		assertNoRingReferenceOrObservedPath(t, scene, frame)
		if frameRoleCounts(frame)[mapview.RoleReferenceRoute] == 0 {
			t.Fatal("antimeridian route role missing")
		}
	})

	t.Run("high latitude route", func(t *testing.T) {
		s := flight.Snapshot{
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
		scene := BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
		if !scene.Available || !scene.RouteAvailable || len(scene.SceneOptions.Paths) != 1 {
			t.Fatalf("high-latitude scene = %+v", scene.Focus)
		}
		if !scene.Scale.Available || scene.Scale.Wording == "" {
			t.Fatalf("high-latitude scale metadata = %+v", scene.Scale)
		}
		frame := renderTrackMapFrame(t, scene)
		assertNoRingReferenceOrObservedPath(t, scene, frame)
		if frameRoleCounts(frame)[mapview.RoleReferenceRoute] == 0 {
			t.Fatal("high-latitude route role missing")
		}
	})

	t.Run("panned supplied camera carries approximate scale", func(t *testing.T) {
		s := trackMapRegionalSnapshot()
		scene := BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
		panned := scene.Camera.Pan(25, 0)
		scene = BuildScene(s, viewport, panned, BuildOptions{})
		if scene.Camera != panned {
			t.Fatalf("supplied camera not preserved: %+v vs %+v", scene.Camera, panned)
		}
		if !scene.Scale.Available || !scene.Scale.Bar.Approximate || !strings.Contains(scene.Scale.Wording, "~") {
			t.Fatalf("panned scale = %+v", scene.Scale)
		}
	})

	t.Run("compact viewport hides scale metadata", func(t *testing.T) {
		scene := BuildScene(trackMapRegionalSnapshot(), mapview.Viewport{Width: 38, Height: 14}, mapview.Camera{}, BuildOptions{})
		if !scene.Available || scene.Scale.Available {
			t.Fatalf("compact viewport scene=%v scale=%+v", scene.Available, scene.Scale)
		}
		if scene.SceneOptions.StaticOptions.Layers != mapview.LayerCoastlines|mapview.LayerBoundaries {
			t.Fatalf("compact layers = %v", scene.SceneOptions.StaticOptions.Layers)
		}
	})

	t.Run("scale visibility resolves width and body height", func(t *testing.T) {
		cases := []struct {
			name     string
			viewport mapview.Viewport
			options  BuildOptions
			want     bool
		}{
			{"short width", mapview.Viewport{Width: 49, Height: 32}, BuildOptions{}, false},
			{"short height falls back to viewport", mapview.Viewport{Width: 120, Height: 9}, BuildOptions{}, false},
			{"invalid body height falls back to viewport", mapview.Viewport{Width: 120, Height: 9}, BuildOptions{ScaleBodyHeight: -1}, false},
			{"explicit usable body height", mapview.Viewport{Width: 120, Height: 9}, BuildOptions{ScaleBodyHeight: 10}, true},
			{"explicit short body height on tall viewport", mapview.Viewport{Width: 120, Height: 32}, BuildOptions{ScaleBodyHeight: 9}, false},
			{"normal layout", mapview.Viewport{Width: 120, Height: 32}, BuildOptions{}, true},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				scene := BuildScene(trackMapRegionalSnapshot(), tc.viewport, mapview.Camera{}, tc.options)
				if !scene.Available {
					t.Fatalf("scene unavailable: %+v", scene.Focus)
				}
				if scene.Scale.Available != tc.want {
					t.Fatalf("scale available = %v, want %v (scale=%+v)", scene.Scale.Available, tc.want, scene.Scale)
				}
				if tc.want {
					if scene.Scale.Wording == "" || scene.Scale.Bar.Cells == 0 || scene.Scale.Help != mapview.ScaleHelpText {
						t.Fatalf("visible scale metadata = %+v", scene.Scale)
					}
				} else if scene.Scale.Wording != "" || scene.Scale.Bar != (mapview.ScaleBar{}) || scene.Scale.Help != mapview.ScaleHelpText {
					t.Fatalf("hidden scale metadata = %+v", scene.Scale)
				}
			})
		}
	})
}

func TestBuildSceneOfflineReplaySnapshotsUnchangedNoHistoricalTrail(t *testing.T) {
	viewport := mapview.Viewport{Width: 120, Height: 32}
	at := trackMapTime()
	first := trackMapRegionalSnapshot()
	first.CheckedAt = at
	first.Destination = &flight.Destination{Airport: trackMapAirport("ALC", 38.2822, -0.5582), Source: "user_override"}
	first.Aircraft[0].Track = trackMapPtr(240.0)
	second := first
	second.CheckedAt = at.Add(10 * time.Second)
	second.Aircraft = nil
	second.LastObserved = []flight.Aircraft{first.Aircraft[0]}
	third := flight.Snapshot{CheckedAt: at.Add(60 * time.Second), Status: "not_visible", Aircraft: []flight.Aircraft{}}

	path := filepath.Join(t.TempDir(), "track.ndjson")
	writer, err := recording.CreateTrack(path, recording.TrackMetadata{
		Provider: "ADSB.fi", Interval: 10 * time.Second, Query: first.Query, Callsign: first.Callsign,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, snapshot := range []flight.Snapshot{first, second, third} {
		if err := writer.Write(snapshot); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	reader, err := recording.OpenTrack(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()

	expected := []struct {
		check func(t *testing.T, scene Scene)
	}{
		{func(t *testing.T, scene Scene) {
			if scene.Route.Destination.Airport.IATA != "ALC" || scene.Route.Destination.Source != SourceOverride || !scene.RouteAvailable {
				t.Fatalf("recorded override scene route = %+v", scene.Route)
			}
			if scene.Aircraft.Status != AircraftCurrent || !scene.Aircraft.Included || !scene.Aircraft.TrackAvailable {
				t.Fatalf("recorded current aircraft = %+v", scene.Aircraft)
			}
			if len(scene.SceneOptions.Paths) != 1 || scene.SceneOptions.Paths[0].Kind != mapview.PathReferenceRoute {
				t.Fatalf("recorded paths = %+v", scene.SceneOptions.Paths)
			}
		}},
		{func(t *testing.T, scene Scene) {
			if scene.Aircraft.Status != AircraftRetained || !scene.Aircraft.Included || scene.Aircraft.Current {
				t.Fatalf("recorded retained aircraft = %+v", scene.Aircraft)
			}
			if len(scene.SceneOptions.Paths) != 1 || scene.SceneOptions.Paths[0].Kind != mapview.PathReferenceRoute {
				t.Fatalf("recorded retained paths = %+v", scene.SceneOptions.Paths)
			}
		}},
		{func(t *testing.T, scene Scene) {
			if scene.Available || scene.Aircraft.Status != AircraftNone {
				t.Fatalf("recorded empty snapshot scene = %+v", scene)
			}
		}},
	}
	for index := 0; index < 3; index++ {
		snapshot, err := reader.Next()
		if err != nil {
			t.Fatalf("recording snapshot %d: %v", index, err)
		}
		before := snapshot
		scene := BuildScene(snapshot, viewport, mapview.Camera{}, BuildOptions{})
		if !reflect.DeepEqual(snapshot, before) {
			t.Fatalf("snapshot %d mutated by adapter", index)
		}
		if !snapshot.CheckedAt.Equal([3]time.Time{at, at.Add(10 * time.Second), at.Add(60 * time.Second)}[index]) {
			t.Fatalf("snapshot %d timestamp recalculated: %v", index, snapshot.CheckedAt)
		}
		for _, path := range scene.SceneOptions.Paths {
			if path.Kind == mapview.PathObservedFlight {
				t.Fatalf("snapshot %d produced historical/observed path", index)
			}
		}
		expected[index].check(t, scene)
	}
	if _, err := reader.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("recording expected EOF, got %v", err)
	}
}

func TestEndpointLabelsSourcesAndBuildOptions(t *testing.T) {
	t.Run("airport label fallback ICAO and name", func(t *testing.T) {
		viewport := mapview.Viewport{Width: 120, Height: 32}
		icaoSnapshot := trackMapRegionalSnapshot()
		icaoSnapshot.Route.Origin = flight.Airport{ICAO: "ESSA"}
		icaoSnapshot.Destination = nil
		icao := BuildScene(icaoSnapshot, viewport, mapview.Camera{}, BuildOptions{}).Route.Origin
		if !icao.Present || icao.Label() != "ESSA" || icao.MissingReason != "missing origin coordinates" {
			t.Fatalf("ICAO endpoint = %+v label=%q", icao, icao.Label())
		}
		if _, _, ok := icao.Coordinates(); ok {
			t.Fatal("icao endpoint without coordinates reported coordinates")
		}
		nameSnapshot := trackMapRegionalSnapshot()
		nameSnapshot.Route.Origin = flight.Airport{Name: "  Stockholm\nArlanda  "}
		nameSnapshot.Destination = nil
		name := BuildScene(nameSnapshot, viewport, mapview.Camera{}, BuildOptions{}).Route.Origin
		if !name.Present || name.Label() != "Stockholm Arlanda" || name.CoordinatesAvailable {
			t.Fatalf("name endpoint = %+v label=%q", name, name.Label())
		}
		emptySnapshot := trackMapRegionalSnapshot()
		emptySnapshot.Route.Destination = flight.Airport{}
		emptySnapshot.Destination = nil
		empty := BuildScene(emptySnapshot, viewport, mapview.Camera{}, BuildOptions{}).Route.Destination
		if empty.Present || empty.Label() != "" || empty.MissingReason != "missing destination" {
			t.Fatalf("empty endpoint = %+v", empty)
		}
		if _, _, ok := empty.Coordinates(); ok {
			t.Fatal("empty endpoint reported coordinates")
		}
	})

	t.Run("route source defaults to adsbdb and before matched Swedavia", func(t *testing.T) {
		s := trackMapRegionalSnapshot()
		s.RouteSource = ""
		s.Destination = nil
		route, messages := resolveRoute(s, BuildOptions{})
		if route.RouteSource != SourceAdsbdb || route.Origin.Source != SourceAdsbdb ||
			route.Destination.Source != SourceAdsbdb || len(messages) != 0 {
			t.Fatalf("default route source = %+v messages=%v", route, messages)
		}
	})

	t.Run("destination source falls back when unset", func(t *testing.T) {
		s := trackMapRegionalSnapshot()
		s.Destination = &flight.Destination{Airport: trackMapAirport("ARN", 59.652, 17.919)}
		route, _ := resolveRoute(s, BuildOptions{})
		if route.Destination.Source != SourceAdsbdb || route.Overridden {
			t.Fatalf("default destination source = %+v", route.Destination)
		}
	})

	t.Run("reported track label and locked hex fallback", func(t *testing.T) {
		s := trackMapRegionalSnapshot()
		s.Aircraft[0].Callsign = ""
		s.Aircraft[0].Registration = ""
		s.Aircraft[0].Hex = ""
		s.Callsign = "SAS999"
		s.Tracking = &flight.TrackingInfo{LockedHex: "locked"}
		scene := BuildScene(s, mapview.Viewport{Width: 120, Height: 32}, mapview.Camera{}, BuildOptions{})
		if len(scene.SceneOptions.Aircraft) != 1 {
			t.Fatalf("aircraft overlays = %+v", scene.SceneOptions.Aircraft)
		}
		overlay := scene.SceneOptions.Aircraft[0]
		if overlay.Label != "SAS999" || overlay.Hex != "locked" {
			t.Fatalf("fallback identity = %+v", overlay)
		}
	})

	t.Run("invalid position is reported and not mapped", func(t *testing.T) {
		s := trackMapRegionalSnapshot()
		s.Aircraft[0].Latitude = trackMapPtr(math.NaN())
		scene := BuildScene(s, mapview.Viewport{Width: 120, Height: 32}, mapview.Camera{}, BuildOptions{})
		if !scene.Aircraft.Present || scene.Aircraft.HasPosition || scene.Aircraft.Included ||
			len(scene.SceneOptions.Aircraft) != 0 {
			t.Fatalf("invalid aircraft position state = %+v", scene.Aircraft)
		}
		if !containsMessage(scene.Messages, "aircraft position unavailable") {
			t.Fatalf("invalid position messages = %v", scene.Messages)
		}
	})

	t.Run("custom local extent and route sample step", func(t *testing.T) {
		s := trackMapRegionalSnapshot()
		s.Route = nil
		s.Destination = nil
		scene := BuildScene(s, mapview.Viewport{Width: 120, Height: 32}, mapview.Camera{}, BuildOptions{LocalExtentNM: 12})
		if scene.Focus.ExtentNM != 12 || scene.SceneOptions.StaticOptions.CoverageNM != 12 {
			t.Fatalf("custom local extent = %+v coverage=%v", scene.Focus, scene.SceneOptions.StaticOptions.CoverageNM)
		}
		if !containsMessage(scene.Messages, "neutral 12 nm local extent") {
			t.Fatalf("custom local extent messages = %v", scene.Messages)
		}
		routeScene := BuildScene(trackMapRegionalSnapshot(), mapview.Viewport{Width: 120, Height: 32}, mapview.Camera{}, BuildOptions{RouteSampleStepNM: 100})
		if !routeScene.RouteAvailable || len(routeScene.SceneOptions.Paths) != 1 || len(routeScene.SceneOptions.Paths[0].Points) != 4 {
			t.Fatalf("custom route sample points = %+v", routeScene.SceneOptions.Paths)
		}
	})
}

func TestBuildSceneMessagesAndRouteKeyDeterminism(t *testing.T) {
	viewport := mapview.Viewport{Width: 120, Height: 32}
	s := trackMapRegionalSnapshot()
	scene1 := BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
	scene2 := BuildScene(s, viewport, mapview.Camera{}, BuildOptions{})
	if !reflect.DeepEqual(scene1, scene2) {
		t.Fatal("BuildScene is not deterministic")
	}
	if scene1.RouteKey == "" || scene1.Camera != scene2.Camera {
		t.Fatalf("determinism failures key=%q camera=%+v/%+v", scene1.RouteKey, scene1.Camera, scene2.Camera)
	}
	// Invalid viewport returns metadata without fabricated geometry.
	bad := BuildScene(s, mapview.Viewport{}, mapview.Camera{}, BuildOptions{})
	if bad.Available || !reflect.DeepEqual(bad.SceneOptions, mapview.SceneOptions{}) ||
		!containsMessage(bad.Messages, "viewport unavailable") {
		t.Fatalf("invalid viewport scene = %+v", bad)
	}
}

func TestBuildSceneCellAspectFittingAndScale(t *testing.T) {
	viewport := mapview.Viewport{Width: 120, Height: 32}
	snapshot := trackMapRegionalSnapshot()
	snapshot.Route.Origin = trackMapAirport("NORTH", 70, 0)
	snapshot.Route.Destination = trackMapAirport("SOUTH", 50, 0)
	snapshot.Destination = &flight.Destination{
		Airport: trackMapAirport("SOUTH", 50, 0), Source: "adsbdb", DataSource: "adsbdb",
	}
	snapshot.Aircraft[0].Latitude = trackMapPtr(60.0)
	snapshot.Aircraft[0].Longitude = trackMapPtr(0.0)
	base := BuildScene(snapshot, viewport, mapview.Camera{}, BuildOptions{ScaleBodyHeight: 20})
	explicitDefault := BuildScene(snapshot, viewport, mapview.Camera{}, BuildOptions{ScaleBodyHeight: 20, CellAspect: mapview.DefaultCellAspect})
	if base.Camera != explicitDefault.Camera || base.Scale != explicitDefault.Scale || base.Focus != explicitDefault.Focus {
		t.Fatalf("explicit default aspect changed default scene: base=%+v/%+v default=%+v/%+v", base.Camera, base.Scale, explicitDefault.Camera, explicitDefault.Scale)
	}
	if base.SceneOptions.StaticOptions.CellAspect != 0 || explicitDefault.SceneOptions.StaticOptions.CellAspect != 0 {
		t.Fatalf("default scene CellAspect changed: base=%v explicit=%v", base.SceneOptions.StaticOptions.CellAspect, explicitDefault.SceneOptions.StaticOptions.CellAspect)
	}
	for _, aspect := range []float64{1.5, 2.4} {
		scene := BuildScene(snapshot, viewport, mapview.Camera{}, BuildOptions{ScaleBodyHeight: 20, CellAspect: aspect})
		if scene.SceneOptions.StaticOptions.CellAspect != aspect {
			t.Fatalf("aspect %.1f scene CellAspect = %v", aspect, scene.SceneOptions.StaticOptions.CellAspect)
		}
		bar, ok := mapview.FitScaleBarForLayoutWithCellAspect(scene.Camera, viewport, 20, aspect)
		if ok != scene.Scale.Available || (ok && (bar != scene.Scale.Bar || bar.Wording() != scene.Scale.Wording)) {
			t.Fatalf("aspect %.1f scene scale = %+v, want %+v ok=%v", aspect, scene.Scale, bar, ok)
		}
		if scene.Camera == base.Camera {
			t.Fatalf("aspect %.1f did not change Track Map fit camera", aspect)
		}
	}
	small := BuildScene(snapshot, mapview.Viewport{Width: 80, Height: 24}, mapview.Camera{}, BuildOptions{CellAspect: 2.4})
	if !small.Available || !validTrackMapCamera(small.Camera) || small.SceneOptions.StaticOptions.CellAspect != 2.4 {
		t.Fatalf("small aspect scene = available:%v camera:%+v aspect:%v", small.Available, small.Camera, small.SceneOptions.StaticOptions.CellAspect)
	}
}
