package flight

import (
	"strings"
	"unicode"

	"aerolatch/internal/geo"
)

const (
	sourceOverride = "override"
	sourceSwedavia = "Swedavia"
	sourceAdsbdb   = "adsbdb"
)

// RouteResolutionOptions carries caller-supplied freshness context. The pure
// resolver never reads a clock; Track callers pass stale when their existing
// presentation state is STALE, and map callers pass the equivalent option.
type RouteResolutionOptions struct {
	Stale bool
}

// EffectiveEndpoint describes one resolved route endpoint and whether valid
// coordinates are available. Source is the canonical source label
// ("override", "Swedavia", "adsbdb", ...).
type EffectiveEndpoint struct {
	Airport              Airport
	Present              bool
	Source               string
	CoordinatesAvailable bool
	MissingReason        string
}

// TrackSourceLabel returns the existing Track presentation source label.
func (e EffectiveEndpoint) TrackSourceLabel() string {
	return DestinationSourceLabel(e.Source)
}

// EffectiveRoute is the shared pure effective-route resolution used by both
// Track presentation and the Track Map adapter. Precedence:
//   - active matched Swedavia airport route supplies origin/destination;
//   - otherwise the snapshot reference route supplies origin/destination;
//   - destination-only snapshots use the destination;
//   - an explicit user destination override always wins for effective
//     destination, retaining the overridden route destination as reference
//     metadata.
type EffectiveRoute struct {
	Origin               EffectiveEndpoint
	Destination          EffectiveEndpoint
	ReferenceDestination *EffectiveEndpoint
	// ReferenceRouteOrigin and ReferenceRouteDestination expose the snapshot
	// reference route when one exists, for mismatch/reference help metadata.
	ReferenceRouteOrigin        *EffectiveEndpoint
	ReferenceRouteDestination   *EffectiveEndpoint
	RouteSource                 string
	RoutePresent                bool
	DestinationOverridden       bool
	MatchedSwedavia             bool
	MatchedSwedaviaIgnoredStale bool
	MatchedReferenceMismatch    bool
}

func cleanRouteText(value string) string {
	value = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, value)
	return strings.Join(strings.Fields(value), " ")
}

func airportIdentityPresent(a Airport) bool {
	if cleanRouteText(a.IATA) != "" || cleanRouteText(a.ICAO) != "" || cleanRouteText(a.Name) != "" {
		return true
	}
	return a.Latitude != nil || a.Longitude != nil
}

func sameAirportIdentity(a, b Airport) bool {
	if aIATA, bIATA := cleanRouteText(a.IATA), cleanRouteText(b.IATA); aIATA != "" && bIATA != "" {
		return strings.EqualFold(aIATA, bIATA)
	}
	if aICAO, bICAO := cleanRouteText(a.ICAO), cleanRouteText(b.ICAO); aICAO != "" && bICAO != "" {
		return strings.EqualFold(aICAO, bICAO)
	}
	return false
}

func mergeRouteCoordinates(airport, reference Airport) Airport {
	if !sameAirportIdentity(airport, reference) {
		return airport
	}
	if !geo.ValidCoordinates(airport.Latitude, airport.Longitude) &&
		geo.ValidCoordinates(reference.Latitude, reference.Longitude) {
		airport.Latitude = reference.Latitude
		airport.Longitude = reference.Longitude
	}
	if airport.ElevationFeet == nil {
		airport.ElevationFeet = reference.ElevationFeet
	}
	return airport
}

func effectiveEndpoint(airport Airport, source, role string) EffectiveEndpoint {
	endpoint := EffectiveEndpoint{Airport: airport, Source: strings.TrimSpace(source)}
	if !airportIdentityPresent(airport) {
		endpoint.MissingReason = "missing " + role
		return endpoint
	}
	endpoint.Present = true
	if !geo.ValidCoordinates(airport.Latitude, airport.Longitude) {
		endpoint.MissingReason = "missing " + role + " coordinates"
		return endpoint
	}
	endpoint.CoordinatesAvailable = true
	return endpoint
}

func canonicalRouteSource(routeSource string) string {
	if source := RouteSourceName(routeSource); source != "" {
		return source
	}
	return sourceAdsbdb
}

func destinationOverride(destination *Destination) bool {
	if destination == nil {
		return false
	}
	source := strings.TrimSpace(destination.Source)
	return source == "user_override" || source == sourceOverride
}

func canonicalDestinationSource(source string) string {
	if canonical := DestinationSourceName(source); canonical != "" {
		return canonical
	}
	return sourceAdsbdb
}

// ResolveEffectiveRoute resolves the authoritative effective route endpoints
// from a recorded snapshot without mutating it or reading a clock.
func ResolveEffectiveRoute(snapshot Snapshot, options RouteResolutionOptions) EffectiveRoute {
	var result EffectiveRoute
	report := snapshot.AirportReport
	matchedFlight, matchedFresh := snapshot.MatchedSwedaviaFlight()
	rawMatched := report != nil && report.Match == "matched" && report.Source == "Swedavia" && report.Flight != nil
	activeMatched := matchedFresh && !options.Stale
	if rawMatched && !activeMatched {
		result.MatchedSwedaviaIgnoredStale = true
	}

	var referenceSource string
	if snapshot.Route != nil {
		referenceSource = canonicalRouteSource(snapshot.RouteSource)
		origin := effectiveEndpoint(snapshot.Route.Origin, referenceSource, "reference origin")
		destination := effectiveEndpoint(snapshot.Route.Destination, referenceSource, "reference destination")
		result.ReferenceRouteOrigin = &origin
		result.ReferenceRouteDestination = &destination
	}

	var route *Route
	routeSource := ""
	if activeMatched {
		result.MatchedSwedavia = true
		routeSource = sourceSwedavia
		origin, destination := matchedFlight.Origin, matchedFlight.Destination
		if snapshot.Route != nil {
			origin = mergeRouteCoordinates(origin, snapshot.Route.Origin)
			destination = mergeRouteCoordinates(destination, snapshot.Route.Destination)
		}
		route = &Route{
			FlightNumber: matchedFlight.FlightID,
			Callsign:     matchedFlight.Callsign,
			Airline:      matchedFlight.Airline,
			Origin:       origin,
			Destination:  destination,
		}
	} else if snapshot.Route != nil {
		route = snapshot.Route
		routeSource = referenceSource
	}

	if route != nil {
		result.RoutePresent = true
		result.RouteSource = routeSource
		result.Origin = effectiveEndpoint(route.Origin, routeSource, "origin")
		baseDestination := effectiveEndpoint(route.Destination, routeSource, "destination")
		result.Destination = baseDestination
		if result.MatchedSwedavia && snapshot.Route != nil &&
			(snapshot.Route.Origin.IATA != route.Origin.IATA || snapshot.Route.Destination.IATA != route.Destination.IATA) {
			result.MatchedReferenceMismatch = true
		}
		if destinationOverride(snapshot.Destination) {
			result.DestinationOverridden = true
			if baseDestination.Present {
				reference := baseDestination
				result.ReferenceDestination = &reference
			}
			result.Destination = effectiveEndpoint(snapshot.Destination.Airport, sourceOverride, "destination")
		}
		return result
	}

	if destinationOverride(snapshot.Destination) {
		result.DestinationOverridden = true
		result.Destination = effectiveEndpoint(snapshot.Destination.Airport, sourceOverride, "destination")
	} else if snapshot.Destination != nil {
		source := canonicalDestinationSource(snapshot.Destination.Source)
		result.Destination = effectiveEndpoint(snapshot.Destination.Airport, source, "destination")
	}
	return result
}
