// Package trackmap builds pure Track Map scene descriptions from recorded
// flight snapshots. It has no terminal, theme, network or dashboard dependencies.
package trackmap

import (
	"fmt"
	"strings"
	"unicode"

	"aerolatch/internal/flight"
	"aerolatch/internal/geo"
)

const (
	SourceOverride  = "override"
	SourceSwedavia  = "Swedavia"
	SourceAdsbdb    = "adsbdb"
	SourceReference = "reference"
)

// Endpoint is one resolved route endpoint and its coordinate availability.
type Endpoint struct {
	Present              bool
	Airport              flight.Airport
	Source               string
	CoordinatesAvailable bool
	MissingReason        string
}

// Label returns the short deterministic endpoint label used on map overlays.
func (e Endpoint) Label() string {
	return endpointLabel(e.Airport)
}

// Coordinates returns valid endpoint coordinates when available.
func (e Endpoint) Coordinates() (lat, lon float64, ok bool) {
	if !e.Present || !e.CoordinatesAvailable {
		return 0, 0, false
	}
	if !geo.ValidCoordinates(e.Airport.Latitude, e.Airport.Longitude) {
		return 0, 0, false
	}
	return *e.Airport.Latitude, *e.Airport.Longitude, true
}

// RouteState is the effective route/destination resolution for the scene.
type RouteState struct {
	Origin                      Endpoint
	Destination                 Endpoint
	ReferenceDestination        *Endpoint
	RouteSource                 string
	Overridden                  bool
	MatchedSwedavia             bool
	MatchedSwedaviaIgnoredStale bool
	PathAvailable               bool
}

func cleanEndpointText(value string) string {
	value = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, value)
	return strings.Join(strings.Fields(value), " ")
}

func endpointLabel(a flight.Airport) string {
	for _, candidate := range []string{a.IATA, a.ICAO, a.Name} {
		if value := cleanEndpointText(candidate); value != "" {
			return value
		}
	}
	return ""
}

func endpointFromEffective(endpoint flight.EffectiveEndpoint) Endpoint {
	return Endpoint{
		Present:              endpoint.Present,
		Airport:              endpoint.Airport,
		Source:               endpoint.Source,
		CoordinatesAvailable: endpoint.CoordinatesAvailable,
		MissingReason:        endpoint.MissingReason,
	}
}

func endpointCoordinates(e Endpoint) (coordinate, bool) {
	if !e.Present || !e.CoordinatesAvailable {
		return coordinate{}, false
	}
	lat, lon, ok := e.Coordinates()
	if !ok {
		return coordinate{}, false
	}
	return coordinate{lat: lat, lon: lon}, true
}

func resolveRoute(snapshot flight.Snapshot, options BuildOptions) (RouteState, []string) {
	effective := flight.ResolveEffectiveRoute(snapshot, flight.RouteResolutionOptions{Stale: options.Stale})
	state := RouteState{
		Origin:                      endpointFromEffective(effective.Origin),
		Destination:                 endpointFromEffective(effective.Destination),
		RouteSource:                 effective.RouteSource,
		Overridden:                  effective.DestinationOverridden,
		MatchedSwedavia:             effective.MatchedSwedavia,
		MatchedSwedaviaIgnoredStale: effective.MatchedSwedaviaIgnoredStale,
	}
	if effective.ReferenceDestination != nil {
		reference := endpointFromEffective(*effective.ReferenceDestination)
		state.ReferenceDestination = &reference
	}
	var messages []string
	if effective.MatchedSwedaviaIgnoredStale {
		messages = append(messages, "matched Swedavia airport route ignored: stale data")
	}
	switch {
	case !state.Origin.Present && !state.Destination.Present:
		messages = append(messages, "route unavailable: no route endpoints")
	default:
		if !state.Origin.Present {
			messages = append(messages, "route origin unavailable")
		} else if !state.Origin.CoordinatesAvailable {
			messages = append(messages, "origin coordinates unavailable")
		}
		if !state.Destination.Present {
			messages = append(messages, "route destination unavailable")
		} else if !state.Destination.CoordinatesAvailable {
			if state.Overridden {
				messages = append(messages, "destination override coordinates unavailable")
			} else {
				messages = append(messages, "destination coordinates unavailable")
			}
		}
	}
	return state, messages
}

func routeKey(snapshot flight.Snapshot, route RouteState) string {
	part := func(name string, endpoint Endpoint) string {
		if !endpoint.Present {
			return name + "=-"
		}
		lat, lon, hasCoords := endpoint.Coordinates()
		coords := "-"
		if hasCoords {
			coords = fmt.Sprintf("%.6f,%.6f", lat, lon)
		}
		return fmt.Sprintf("%s=%s:%s:%s", name, endpoint.Source, endpoint.Label(), coords)
	}
	reference := "-"
	if route.ReferenceDestination != nil {
		reference = part("reference", *route.ReferenceDestination)
	}
	return strings.Join([]string{
		part("origin", route.Origin),
		part("destination", route.Destination),
		reference,
		fmt.Sprintf("source=%s", route.RouteSource),
		fmt.Sprintf("override=%t", route.Overridden),
		fmt.Sprintf("matched=%t", route.MatchedSwedavia),
		fmt.Sprintf("ignored_stale=%t", route.MatchedSwedaviaIgnoredStale),
		fmt.Sprintf("callsign=%s", cleanEndpointText(snapshot.Callsign)),
	}, ";")
}
