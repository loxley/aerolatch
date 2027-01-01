package flight

import "testing"

func routeTestPtr[T any](value T) *T { return &value }

func routeTestAirport(code string, lat, lon float64) Airport {
	return Airport{IATA: code, Latitude: routeTestPtr(lat), Longitude: routeTestPtr(lon)}
}

func matchedRouteTestSnapshot() Snapshot {
	return Snapshot{
		RouteSource: "Swedavia",
		Route: &Route{
			Origin:      routeTestAirport("VCE", 45.5, 12.3),
			Destination: routeTestAirport("LHR", 51.47, -0.4614),
		},
		Destination: &Destination{Airport: routeTestAirport("LHR", 51.47, -0.4614), Source: "adsbdb"},
		AirportReport: &AirportReport{
			Source: "Swedavia", Match: "matched", Direction: "departures",
			Flight: &ScheduledFlight{
				FlightID: "SK409", Callsign: "SAS409",
				Origin: Airport{IATA: "ARN"}, Destination: Airport{IATA: "CPH"},
			},
		},
	}
}

func TestResolveEffectiveRouteReferenceOverrideAndSources(t *testing.T) {
	t.Run("reference route plus user override differing from reference destination", func(t *testing.T) {
		s := Snapshot{
			RouteSource: "adsbdb",
			Route: &Route{
				Origin:      routeTestAirport("CPH", 55.618, 12.656),
				Destination: routeTestAirport("ARN", 59.652, 17.919),
			},
			Destination: &Destination{Airport: routeTestAirport("ALC", 38.2822, -0.5582), Source: "user_override"},
		}
		got := ResolveEffectiveRoute(s, RouteResolutionOptions{})
		if !got.RoutePresent || got.RouteSource != "adsbdb" || !got.DestinationOverridden {
			t.Fatalf("route metadata = %+v", got)
		}
		if !got.Origin.Present || got.Origin.Airport.IATA != "CPH" || got.Origin.Source != "adsbdb" || !got.Origin.CoordinatesAvailable {
			t.Fatalf("origin = %+v", got.Origin)
		}
		if !got.Destination.Present || got.Destination.Airport.IATA != "ALC" || got.Destination.Source != "override" || !got.Destination.CoordinatesAvailable {
			t.Fatalf("destination = %+v", got.Destination)
		}
		if got.ReferenceDestination == nil || got.ReferenceDestination.Airport.IATA != "ARN" || got.ReferenceDestination.Source != "adsbdb" {
			t.Fatalf("reference destination = %+v", got.ReferenceDestination)
		}
		if got.ReferenceRouteOrigin == nil || got.ReferenceRouteOrigin.Airport.IATA != "CPH" ||
			got.ReferenceRouteDestination == nil || got.ReferenceRouteDestination.Airport.IATA != "ARN" {
			t.Fatalf("reference route endpoints = %+v / %+v", got.ReferenceRouteOrigin, got.ReferenceRouteDestination)
		}
	})

	t.Run("matched Swedavia route plus user override", func(t *testing.T) {
		s := matchedRouteTestSnapshot()
		s.Route.Origin = routeTestAirport("ARN", 59.652, 17.919)
		override := routeTestAirport("ALC", 38.2822, -0.5582)
		s.Destination = &Destination{Airport: override, Source: "user_override"}
		got := ResolveEffectiveRoute(s, RouteResolutionOptions{})
		if !got.MatchedSwedavia || !got.RoutePresent || got.RouteSource != "Swedavia" || !got.DestinationOverridden {
			t.Fatalf("matched override metadata = %+v", got)
		}
		if got.Origin.Airport.IATA != "ARN" || got.Origin.Airport.Latitude == nil || got.Origin.Source != "Swedavia" {
			t.Fatalf("matched merged origin = %+v", got.Origin)
		}
		if got.Destination.Airport.IATA != "ALC" || got.Destination.Source != "override" {
			t.Fatalf("overridden matched destination = %+v", got.Destination)
		}
		if got.ReferenceDestination == nil || got.ReferenceDestination.Airport.IATA != "CPH" {
			t.Fatalf("matched reference destination = %+v", got.ReferenceDestination)
		}
		if !got.MatchedReferenceMismatch {
			t.Fatal("matched reference mismatch not reported")
		}
	})

	t.Run("stale matched Swedavia falls back to snapshot route and destination", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			options RouteResolutionOptions
			mutate  func(*Snapshot)
		}{
			{"overall stale option", RouteResolutionOptions{Stale: true}, func(*Snapshot) {}},
			{"report stale", RouteResolutionOptions{}, func(s *Snapshot) { s.AirportReport.Stale = true }},
		} {
			t.Run(tc.name, func(t *testing.T) {
				s := matchedRouteTestSnapshot()
				tc.mutate(&s)
				got := ResolveEffectiveRoute(s, tc.options)
				if got.MatchedSwedavia || !got.MatchedSwedaviaIgnoredStale || got.MatchedReferenceMismatch {
					t.Fatalf("stale matched flags = %+v", got)
				}
				if !got.RoutePresent || got.RouteSource != "Swedavia" || got.Origin.Airport.IATA != "VCE" || got.Destination.Airport.IATA != "LHR" {
					t.Fatalf("stale route fallback = %+v", got)
				}
				if got.ReferenceDestination != nil {
					t.Fatalf("stale fallback unexpectedly kept override reference destination: %+v", got.ReferenceDestination)
				}
			})
		}
	})

	t.Run("stale matched Swedavia without route uses destination", func(t *testing.T) {
		s := matchedRouteTestSnapshot()
		s.Route = nil
		got := ResolveEffectiveRoute(s, RouteResolutionOptions{Stale: true})
		if got.MatchedSwedavia || !got.MatchedSwedaviaIgnoredStale || got.RoutePresent || got.RouteSource != "" {
			t.Fatalf("stale destination-only metadata = %+v", got)
		}
		if got.Origin.Present || !got.Destination.Present || got.Destination.Airport.IATA != "LHR" || got.Destination.Source != "adsbdb" {
			t.Fatalf("stale destination fallback = %+v", got)
		}
	})

	t.Run("destination-only preserves destination source and clears route source", func(t *testing.T) {
		cases := []struct {
			name        string
			source      string
			routeSource string
			wantSource  string
		}{
			{"user override", "user_override", "Swedavia", "override"},
			{"adsbdb", "adsbdb", "Swedavia", "adsbdb"},
			{"swedavia", "swedavia", "adsbdb", "Swedavia"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				s := Snapshot{
					RouteSource: tc.routeSource,
					Destination: &Destination{Airport: routeTestAirport("ALC", 38.2822, -0.5582), Source: tc.source},
				}
				got := ResolveEffectiveRoute(s, RouteResolutionOptions{})
				if got.RoutePresent || got.RouteSource != "" || got.Origin.Present {
					t.Fatalf("destination-only route metadata = %+v", got)
				}
				if !got.Destination.Present || got.Destination.Source != tc.wantSource || !got.Destination.CoordinatesAvailable {
					t.Fatalf("destination-only endpoint = %+v", got.Destination)
				}
				if got.ReferenceDestination != nil {
					t.Fatalf("destination-only reference destination = %+v", got.ReferenceDestination)
				}
			})
		}
	})

	t.Run("matched Swedavia without reference route supplies endpoints", func(t *testing.T) {
		s := matchedRouteTestSnapshot()
		s.Route = nil
		got := ResolveEffectiveRoute(s, RouteResolutionOptions{})
		if !got.MatchedSwedavia || !got.RoutePresent || got.RouteSource != "Swedavia" || got.MatchedSwedaviaIgnoredStale {
			t.Fatalf("matched-only metadata = %+v", got)
		}
		if got.Origin.Airport.IATA != "ARN" || got.Destination.Airport.IATA != "CPH" ||
			got.Origin.Source != "Swedavia" || got.Destination.Source != "Swedavia" {
			t.Fatalf("matched-only endpoints = %+v / %+v", got.Origin, got.Destination)
		}
		if got.Origin.CoordinatesAvailable || got.Destination.CoordinatesAvailable ||
			got.Origin.MissingReason != "missing origin coordinates" || got.Destination.MissingReason != "missing destination coordinates" {
			t.Fatalf("matched-only coordinate metadata = %+v / %+v", got.Origin, got.Destination)
		}
	})

	t.Run("missing coordinates and empty override do not fall back", func(t *testing.T) {
		s := matchedRouteTestSnapshot()
		s.Route.Origin = Airport{IATA: "ARN"}
		s.Route.Destination = Airport{IATA: "CPH"}
		s.Destination = &Destination{Airport: Airport{IATA: "ALC"}, Source: "user_override"}
		got := ResolveEffectiveRoute(s, RouteResolutionOptions{})
		if !got.DestinationOverridden || !got.Destination.Present || got.Destination.CoordinatesAvailable ||
			got.Destination.Airport.IATA != "ALC" || got.Destination.MissingReason != "missing destination coordinates" {
			t.Fatalf("override missing coordinates = %+v", got.Destination)
		}
		if got.ReferenceDestination == nil || got.ReferenceDestination.Airport.IATA != "CPH" || got.ReferenceDestination.CoordinatesAvailable {
			t.Fatalf("reference destination metadata = %+v", got.ReferenceDestination)
		}

		empty := matchedRouteTestSnapshot()
		empty.Destination = &Destination{Airport: Airport{}, Source: "user_override"}
		got = ResolveEffectiveRoute(empty, RouteResolutionOptions{})
		if !got.DestinationOverridden || got.Destination.Present || got.Destination.Airport.IATA != "" ||
			got.Destination.MissingReason != "missing destination" {
			t.Fatalf("empty override did not win: %+v", got.Destination)
		}
	})

	t.Run("empty snapshot has no route or destination source", func(t *testing.T) {
		got := ResolveEffectiveRoute(Snapshot{RouteSource: "Swedavia"}, RouteResolutionOptions{})
		if got.RoutePresent || got.RouteSource != "" || got.DestinationOverridden || got.Destination.Present ||
			got.Origin.Present || got.ReferenceDestination != nil || got.MatchedSwedavia || got.MatchedSwedaviaIgnoredStale {
			t.Fatalf("empty resolution = %+v", got)
		}
	})
}

func TestResolveEffectiveRouteMatchedMismatchAndSourceLabels(t *testing.T) {
	s := matchedRouteTestSnapshot()
	s.Route = &Route{
		Origin:      routeTestAirport("ARN", 59.652, 17.919),
		Destination: routeTestAirport("LHR", 51.47, -0.4614),
	}
	got := ResolveEffectiveRoute(s, RouteResolutionOptions{})
	if !got.MatchedSwedavia || !got.MatchedReferenceMismatch {
		t.Fatalf("matched mismatch metadata = %+v", got)
	}
	if got.Origin.Airport.IATA != "ARN" || got.Destination.Airport.IATA != "CPH" {
		t.Fatalf("matched endpoints = %+v / %+v", got.Origin, got.Destination)
	}
	if got.ReferenceRouteOrigin == nil || got.ReferenceRouteDestination == nil ||
		got.ReferenceRouteDestination.Airport.IATA != "LHR" {
		t.Fatalf("reference route endpoints = %+v / %+v", got.ReferenceRouteOrigin, got.ReferenceRouteDestination)
	}
	if got.Destination.TrackSourceLabel() != "Swedavia" ||
		(EffectiveEndpoint{Source: "override"}).TrackSourceLabel() != "override" ||
		(EffectiveEndpoint{Source: "adsbdb"}).TrackSourceLabel() != "adsbdb reference" {
		t.Fatalf("track source labels = %q / %q / %q",
			got.Destination.TrackSourceLabel(),
			(EffectiveEndpoint{Source: "override"}).TrackSourceLabel(),
			(EffectiveEndpoint{Source: "adsbdb"}).TrackSourceLabel())
	}
}
