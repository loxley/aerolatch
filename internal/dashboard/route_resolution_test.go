package dashboard

import (
	"strings"
	"testing"
	"time"

	"aerolatch/internal/flight"
	"aerolatch/internal/mapview"
	"aerolatch/internal/trackmap"

	"github.com/charmbracelet/x/ansi"
)

func resolutionAirport(code, name string, lat, lon float64) flight.Airport {
	return flight.Airport{IATA: code, Name: name, Latitude: ptr(lat), Longitude: ptr(lon)}
}

func matchedResolutionSnapshot(at time.Time) flight.Snapshot {
	s := matchedSwedaviaFixture(at)
	s.Route = &flight.Route{
		Airline:     "Reference Airline",
		Origin:      resolutionAirport("VCE", "Venice Marco Polo Airport", 45.505, 12.351),
		Destination: resolutionAirport("LHR", "London Heathrow Airport", 51.47, -0.4614),
	}
	s.Destination = &flight.Destination{Airport: resolutionAirport("LHR", "London Heathrow Airport", 51.47, -0.4614), Source: "adsbdb"}
	s.AirportReport.Flight.Origin = resolutionAirport("ARN", "Stockholm-Arlanda Airport", 59.652, 17.919)
	s.AirportReport.Flight.Destination = resolutionAirport("CPH", "Copenhagen Kastrup Airport", 55.618, 12.656)
	return s
}

func TestTrackMatchedSwedaviaStaleRouteAlignment(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

	t.Run("fresh matched Swedavia route stays active", func(t *testing.T) {
		s := matchedResolutionSnapshot(at)
		m := airportModel(t, s, 120, 32)
		if m.state() == "STALE" {
			t.Fatalf("fresh fixture unexpectedly stale: %s", m.state())
		}
		rp := m.routeState()
		if rp.label != "AIRPORT ROUTE · SWEDAVIA" || rp.originAirport.IATA != "ARN" || rp.destinationAirport.IATA != "CPH" {
			t.Fatalf("fresh matched routeState = %+v", rp)
		}
		if rp.sourceDetail != "ref VCE→LHR" {
			t.Fatalf("fresh matched sourceDetail = %q", rp.sourceDetail)
		}
		if _, ok := m.matchedSwedaviaAirport(); !ok {
			t.Fatal("fresh matched Swedavia airport block unexpectedly inactive")
		}
		summary := m.routeSummary()
		if !strings.Contains(summary, "Airport route: ARN → CPH") || !strings.Contains(summary, "ref VCE → LHR") {
			t.Fatalf("fresh matched route summary = %q", summary)
		}
		help := airportHelpReconstruct(m.help(110))
		for _, want := range []string{
			"Origin airport: ARN · Stockholm-Arlanda Airport",
			"Destination airport: CPH · Copenhagen Kastrup Airport",
			"Reference origin airport: VCE · Venice Marco Polo Airport",
			"Reference destination airport: LHR · London Heathrow Airport",
		} {
			if !strings.Contains(help, want) {
				t.Fatalf("fresh matched help missing %q:\n%s", want, help)
			}
		}
	})

	t.Run("state stale ignores matched route and uses snapshot route fallback", func(t *testing.T) {
		s := matchedResolutionSnapshot(at)
		m := airportModel(t, s, 120, 32)
		m = apply(m, tickMsg(at.Add(100*time.Second)))
		if m.state() != "STALE" {
			t.Fatalf("tick did not mark state STALE: %s", m.state())
		}
		assertStaleRouteFallback(t, m, "VCE", "LHR", "London Heathrow Airport")
		if strings.Contains(m.routeSummary(), "Airport route") {
			t.Fatalf("stale summary retained matched airport route: %q", m.routeSummary())
		}
		help := airportHelpReconstruct(m.help(110))
		if strings.Contains(help, "Reference origin airport:") || strings.Contains(help, "Reference destination airport:") {
			t.Fatalf("stale help retained matched reference mismatch metadata:\n%s", help)
		}
	})

	t.Run("report stale ignores matched route and uses snapshot route fallback", func(t *testing.T) {
		s := matchedResolutionSnapshot(at)
		s.AirportReport.Stale = true
		m := airportModel(t, s, 120, 32)
		assertStaleRouteFallback(t, m, "VCE", "LHR", "London Heathrow Airport")
	})

	t.Run("stale matched route with snapshot route absent falls back to destination", func(t *testing.T) {
		s := matchedResolutionSnapshot(at)
		s.Route = nil
		m := airportModel(t, s, 120, 32)
		m = apply(m, tickMsg(at.Add(100*time.Second)))
		rp := m.routeState()
		if rp.label != "DESTINATION" || rp.destinationAirport.IATA != "LHR" || rp.sourceDetail != "adsbdb reference" {
			t.Fatalf("stale destination-only routeState = %+v", rp)
		}
		if !strings.Contains(strings.TrimSpace(ansi.Strip(m.routeLine(78, rp))), "Destination: LHR (adsbdb reference)") {
			t.Fatalf("stale destination-only route line = %q", ansi.Strip(m.routeLine(78, rp)))
		}
		if _, ok := m.matchedSwedaviaAirport(); ok {
			t.Fatal("stale matched Swedavia airport block remained active")
		}
	})
}

func assertStaleRouteFallback(t *testing.T, m model, origin, destination, destinationName string) {
	t.Helper()
	rp := m.routeState()
	if rp.label != "REFERENCE ROUTE" || rp.originAirport.IATA != origin || rp.destinationAirport.IATA != destination {
		t.Fatalf("stale fallback routeState = %+v", rp)
	}
	if rp.sourceDetail != "adsbdb reference" {
		t.Fatalf("stale fallback sourceDetail = %q", rp.sourceDetail)
	}
	if _, ok := m.matchedSwedaviaAirport(); ok {
		t.Fatal("stale matched Swedavia airport block remained active")
	}
	line := strings.TrimSpace(ansi.Strip(m.routeLine(78, rp)))
	if !strings.Contains(line, origin) || !strings.Contains(line, destination) || !strings.Contains(line, "adsbdb reference") {
		t.Fatalf("stale fallback route line = %q", line)
	}
	summary := m.routeSummary()
	if !strings.Contains(summary, "Reference: "+origin+" → "+destination) {
		t.Fatalf("stale fallback summary = %q", summary)
	}
	help := airportHelpReconstruct(m.help(110))
	if !strings.Contains(help, "Origin airport: "+origin) || !strings.Contains(help, "Destination airport: "+destination+" · "+destinationName) {
		t.Fatalf("stale fallback help = %s", help)
	}
}

func TestTrackEffectiveOverridePrecedenceAndProgress(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

	t.Run("matched Swedavia plus override uses override destination", func(t *testing.T) {
		s := matchedResolutionSnapshot(at)
		s.Route = &flight.Route{
			Origin:      resolutionAirport("ARN", "Reference Stockholm-Arlanda", 59.652, 17.919),
			Destination: resolutionAirport("CPH", "Reference Copenhagen", 55.618, 12.656),
		}
		override := resolutionAirport("ALC", "Alicante Airport", 38.2822, -0.5582)
		s.Destination = &flight.Destination{Airport: override, Source: "user_override"}
		m := airportModel(t, s, 120, 32)
		rp := m.routeState()
		if rp.label != "AIRPORT ROUTE · SWEDAVIA" || rp.originAirport.IATA != "ARN" || rp.destinationAirport.IATA != "ALC" {
			t.Fatalf("matched override routeState = %+v", rp)
		}
		if rp.destination != "ALC" || rp.sourceDetail != "override" {
			t.Fatalf("matched override destination/detail = %q / %q", rp.destination, rp.sourceDetail)
		}
		summary := m.routeSummary()
		if !strings.Contains(summary, "Airport route: ARN → ALC") || !strings.Contains(summary, "override") {
			t.Fatalf("matched override summary = %q", summary)
		}
		m = apply(m, airportKey())
		if got := airportExpandedLines(t, m); strings.Join(got, "|") != "ARN · Stockholm-Arlanda Airport|ALC · Alicante Airport" {
			t.Fatalf("matched override expanded lines = %q", got)
		}
		help := airportHelpReconstruct(m.help(110))
		for _, want := range []string{
			"Origin airport: ARN · Stockholm-Arlanda Airport",
			"Destination airport: ALC · Alicante Airport",
			"Matched airport route destination: CPH · Copenhagen Kastrup Airport",
		} {
			if !strings.Contains(help, want) {
				t.Fatalf("matched override help missing %q:\n%s", want, help)
			}
		}
	})

	t.Run("matched Swedavia override with reference route mismatch keeps reference metadata", func(t *testing.T) {
		s := matchedResolutionSnapshot(at)
		override := resolutionAirport("ALC", "Alicante Airport", 38.2822, -0.5582)
		s.Destination = &flight.Destination{Airport: override, Source: "user_override"}
		m := airportModel(t, s, 120, 32)
		rp := m.routeState()
		if rp.destinationAirport.IATA != "ALC" || rp.sourceDetail != "override · ref VCE→LHR" {
			t.Fatalf("matched mismatch override routeState = %+v", rp)
		}
		help := airportHelpReconstruct(m.help(110))
		for _, want := range []string{
			"Destination airport: ALC · Alicante Airport",
			"Reference destination airport: LHR · London Heathrow Airport",
			"Matched airport route destination: CPH · Copenhagen Kastrup Airport",
		} {
			if !strings.Contains(help, want) {
				t.Fatalf("matched mismatch override help missing %q:\n%s", want, help)
			}
		}
	})

	t.Run("stale matched Swedavia plus override keeps override and route fallback", func(t *testing.T) {
		s := matchedResolutionSnapshot(at)
		override := resolutionAirport("ALC", "Alicante Airport", 38.2822, -0.5582)
		s.Destination = &flight.Destination{Airport: override, Source: "user_override"}
		m := airportModel(t, s, 120, 32)
		m = apply(m, tickMsg(at.Add(100*time.Second)))
		rp := m.routeState()
		if rp.label != "REFERENCE ROUTE" || rp.originAirport.IATA != "VCE" || rp.destinationAirport.IATA != "ALC" {
			t.Fatalf("stale matched override routeState = %+v", rp)
		}
		if rp.sourceDetail != "override" {
			t.Fatalf("stale matched override sourceDetail = %q", rp.sourceDetail)
		}
		summary := m.routeSummary()
		if !strings.Contains(summary, "Reference: VCE → ALC") || !strings.Contains(summary, "override") {
			t.Fatalf("stale matched override summary = %q", summary)
		}
		help := airportHelpReconstruct(m.help(110))
		if !strings.Contains(help, "Reference destination airport: LHR · London Heathrow Airport") {
			t.Fatalf("stale matched override help missing route reference destination:\n%s", help)
		}
	})

	t.Run("route progress uses effective override destination", func(t *testing.T) {
		s := progressFixture(at)
		override := progressAirport("CPH", 55.6181, 12.6561)
		s.Destination = &flight.Destination{Airport: override, Source: "user_override"}
		m := newModel(s, 30*time.Second)
		m = apply(m, snapshotMsg(s))
		rp := m.routeState()
		if rp.destinationAirport.IATA != "CPH" || rp.originAirport.IATA != "HEL" {
			t.Fatalf("override progress endpoints = %s -> %s", rp.originAirport.IATA, rp.destinationAirport.IATA)
		}
		aircraft, _ := m.aircraft()
		wantFraction, ok := estimatedRouteProgress(rp.originAirport, override, aircraft)
		if !ok {
			t.Fatal("override progress expected valid")
		}
		gotFraction, gotOK := m.routeProgress(rp)
		if !gotOK || gotFraction != wantFraction {
			t.Fatalf("override progress = %v/%v, want %v/true", gotFraction, gotOK, wantFraction)
		}
		line := strings.TrimSpace(ansi.Strip(m.routeLine(78, rp)))
		if !strings.Contains(line, "HEL") || !strings.Contains(line, "CPH") || !strings.Contains(line, "override") {
			t.Fatalf("override progress route line = %q", line)
		}
	})

	t.Run("destination-only sources stay explicit", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			source      string
			routeSource string
			wantLabel   string
		}{
			{"override", "user_override", "Swedavia", "override"},
			{"adsbdb", "adsbdb", "Swedavia", "adsbdb reference"},
			{"swedavia", "swedavia", "adsbdb", "Swedavia"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				s := fixture(at)
				s.Route = nil
				s.RouteSource = tc.routeSource
				s.Destination = &flight.Destination{Airport: resolutionAirport("ALC", "Alicante Airport", 38.2822, -0.5582), Source: tc.source}
				m := airportModel(t, s, 120, 32)
				rp := m.routeState()
				if rp.label != "DESTINATION" || rp.destinationAirport.IATA != "ALC" || rp.sourceDetail != tc.wantLabel {
					t.Fatalf("destination-only routeState = %+v, want label %q", rp, tc.wantLabel)
				}
				if got := strings.TrimSpace(ansi.Strip(m.routeLine(78, rp))); got != "Destination: ALC ("+tc.wantLabel+")" {
					t.Fatalf("destination-only route line = %q", got)
				}
			})
		}
	})
}

func TestTrackDestinationSourceWordingWhenRouteAndDestinationSourcesDiffer(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

	t.Run("alternate destination airport keeps snapshot source wording", func(t *testing.T) {
		s := trackMapRegionalSnapshot(at)
		s.RouteSource = "Swedavia"
		s.Destination = &flight.Destination{
			Airport: trackMapAirport("ALC", "Alicante Airport", 38.2822, -0.5582),
			Source:  "adsbdb",
		}
		m := airportModel(t, s, 120, 32)
		rp := m.routeState()
		if rp.originAirport.IATA != "CPH" || rp.destinationAirport.IATA != "ARN" {
			t.Fatalf("effective route endpoints = %s -> %s", rp.originAirport.IATA, rp.destinationAirport.IATA)
		}
		if rp.sourceDetail != "Using ALC · adsbdb reference" {
			t.Fatalf("alternate destination sourceDetail = %q", rp.sourceDetail)
		}
		if summary := m.routeSummary(); !strings.Contains(summary, "Dated route: CPH → ARN") ||
			!strings.Contains(summary, "Using ALC (adsbdb reference)") {
			t.Fatalf("alternate destination summary = %q", summary)
		}
		help := airportHelpReconstruct(m.help(110))
		if !strings.Contains(help, "Route: Dated route: CPH → ARN") ||
			!strings.Contains(help, "Using ALC (adsbdb reference)") {
			t.Fatalf("help obscured destination source wording:\n%s", help)
		}
	})

	t.Run("same airport different destination source keeps raw source label", func(t *testing.T) {
		s := trackMapRegionalSnapshot(at)
		s.RouteSource = "Swedavia"
		s.Destination = &flight.Destination{
			Airport: trackMapAirport("ARN", "Stockholm-Arlanda Airport", 59.652, 17.919),
			Source:  "adsbdb",
		}
		m := airportModel(t, s, 120, 32)
		rp := m.routeState()
		if rp.sourceDetail != "adsbdb reference" {
			t.Fatalf("same-airport destination sourceDetail = %q", rp.sourceDetail)
		}
		if summary := m.routeSummary(); !strings.Contains(summary, "Dated route: CPH → ARN") ||
			!strings.Contains(summary, "Using ARN (adsbdb reference)") {
			t.Fatalf("same-airport destination summary = %q", summary)
		}
	})
}

func TestTrackAndMapEffectiveRouteAgreement(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	viewport := mapview.Viewport{Width: 120, Height: 32}
	cases := []struct {
		name      string
		snapshot  func() flight.Snapshot
		staleTick bool
	}{
		{
			name: "reference route plus override",
			snapshot: func() flight.Snapshot {
				s := fixture(at)
				s.Route.Origin = resolutionAirport("VCE", "Venice", 45.505, 12.351)
				s.Route.Destination = resolutionAirport("ARN", "Stockholm", 59.652, 17.919)
				s.Destination = &flight.Destination{Airport: resolutionAirport("ALC", "Alicante", 38.2822, -0.5582), Source: "user_override"}
				return s
			},
		},
		{
			name: "matched Swedavia plus override",
			snapshot: func() flight.Snapshot {
				s := matchedResolutionSnapshot(at)
				s.Destination = &flight.Destination{Airport: resolutionAirport("ALC", "Alicante", 38.2822, -0.5582), Source: "user_override"}
				return s
			},
		},
		{
			name:     "fresh matched Swedavia",
			snapshot: func() flight.Snapshot { return matchedResolutionSnapshot(at) },
		},
		{
			name:      "stale state matched Swedavia fallback",
			snapshot:  func() flight.Snapshot { return matchedResolutionSnapshot(at) },
			staleTick: true,
		},
		{
			name: "stale report matched Swedavia fallback",
			snapshot: func() flight.Snapshot {
				s := matchedResolutionSnapshot(at)
				s.AirportReport.Stale = true
				return s
			},
		},
		{
			name: "destination-only override",
			snapshot: func() flight.Snapshot {
				s := fixture(at)
				s.Route = nil
				s.RouteSource = "Swedavia"
				s.Destination = &flight.Destination{Airport: resolutionAirport("ALC", "Alicante", 38.2822, -0.5582), Source: "user_override"}
				return s
			},
		},
		{
			name: "destination-only swedavia source",
			snapshot: func() flight.Snapshot {
				s := fixture(at)
				s.Route = nil
				s.RouteSource = "adsbdb"
				s.Destination = &flight.Destination{Airport: resolutionAirport("ALC", "Alicante", 38.2822, -0.5582), Source: "swedavia"}
				return s
			},
		},
		{
			name: "missing coordinates",
			snapshot: func() flight.Snapshot {
				s := fixture(at)
				s.Route = &flight.Route{Origin: flight.Airport{IATA: "VCE"}, Destination: flight.Airport{IATA: "ARN"}}
				s.Destination = &flight.Destination{Airport: flight.Airport{IATA: "ALC"}, Source: "user_override"}
				return s
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := tc.snapshot()
			m := airportModel(t, s, 120, 32)
			if tc.staleTick {
				m = apply(m, tickMsg(at.Add(100*time.Second)))
			}
			stale := m.state() == "STALE"
			resolved := flight.ResolveEffectiveRoute(s, flight.RouteResolutionOptions{Stale: stale})
			scene := trackmap.BuildScene(s, viewport, mapview.Camera{}, trackmap.BuildOptions{Stale: stale})
			rp := m.routeState()

			if rp.originAirport.IATA != scene.Route.Origin.Airport.IATA ||
				rp.originAirport.IATA != resolved.Origin.Airport.IATA {
				t.Fatalf("origin disagreement: track=%q map=%q resolver=%q",
					rp.originAirport.IATA, scene.Route.Origin.Airport.IATA, resolved.Origin.Airport.IATA)
			}
			if rp.destinationAirport.IATA != scene.Route.Destination.Airport.IATA ||
				rp.destinationAirport.IATA != resolved.Destination.Airport.IATA {
				t.Fatalf("destination disagreement: track=%q map=%q resolver=%q",
					rp.destinationAirport.IATA, scene.Route.Destination.Airport.IATA, resolved.Destination.Airport.IATA)
			}
			if scene.Route.RouteSource != resolved.RouteSource {
				t.Fatalf("route source disagreement: mapRouteSource=%q resolver=%q", scene.Route.RouteSource, resolved.RouteSource)
			}
			if resolved.DestinationOverridden && !strings.Contains(rp.sourceDetail, "override") {
				t.Fatalf("override source detail = %q", rp.sourceDetail)
			}
			if resolved.MatchedReferenceMismatch && !strings.Contains(rp.sourceDetail, "ref ") {
				t.Fatalf("matched mismatch source detail = %q", rp.sourceDetail)
			}
			if !resolved.MatchedSwedavia && resolved.RoutePresent && !resolved.DestinationOverridden && s.Destination != nil {
				label := resolved.Destination.TrackSourceLabel()
				want := label
				if rp.destination != scene.Route.Destination.Label() {
					want = "Using " + scene.Route.Destination.Label() + " · " + label
				}
				if rp.sourceDetail != want {
					t.Fatalf("route destination source detail = %q, want %q", rp.sourceDetail, want)
				}
			}
			if scene.Route.Destination.Source != resolved.Destination.Source ||
				scene.Route.Origin.Source != resolved.Origin.Source ||
				(scene.Route.ReferenceDestination != nil) != (resolved.ReferenceDestination != nil) {
				t.Fatalf("endpoint metadata disagreement: map=%+v resolver=%+v", scene.Route, resolved)
			}
			if !scene.Available && rp.destinationAirport.IATA != "" && tc.name != "missing coordinates" {
				t.Fatalf("map scene unavailable despite Track route: %+v", scene.Focus)
			}
		})
	}
}
