package dashboard

import (
	"math"
	"strings"

	"aerolatch/internal/flight"
	"aerolatch/internal/geo"
)

// minimumRouteProgressDistanceNM is the inclusive minimum great-circle
// distance between route endpoints required to show an estimated progress
// indicator. Routes strictly shorter than 1 NM (including equal/degenerate
// endpoints) are omitted.
const minimumRouteProgressDistanceNM = 1.0

// estimatedRouteProgress returns the approximate reduction in straight-line
// distance from the route origin to the destination based only on the latest
// valid aircraft position. It is not flight-path completion and never
// extrapolates or animates between fixes.
func estimatedRouteProgress(origin, destination flight.Airport, aircraft *flight.Aircraft) (float64, bool) {
	if aircraft == nil ||
		!geo.ValidCoordinates(origin.Latitude, origin.Longitude) ||
		!geo.ValidCoordinates(destination.Latitude, destination.Longitude) ||
		!geo.ValidCoordinates(aircraft.Latitude, aircraft.Longitude) {
		return 0, false
	}
	total := geo.DistanceNM(*origin.Latitude, *origin.Longitude, *destination.Latitude, *destination.Longitude)
	if total < minimumRouteProgressDistanceNM {
		return 0, false
	}
	remaining := geo.DistanceNM(*aircraft.Latitude, *aircraft.Longitude, *destination.Latitude, *destination.Longitude)
	fraction := 1 - remaining/total
	if fraction < 0 {
		return 0, true
	}
	if fraction >= 1 {
		return 1, true
	}
	return fraction, true
}

// routeProgressDisplayPercent rounds to a whole percentage capped at 99%.
func routeProgressDisplayPercent(fraction float64) int {
	if math.IsNaN(fraction) || fraction <= 0 {
		return 0
	}
	if fraction >= 1 {
		return 99
	}
	percent := int(math.Round(fraction * 100))
	if percent > 99 {
		return 99
	}
	return percent
}

// routeProgressMarkerIndex maps a fraction to one track cell. All cells before
// the returned index are filled, the cell at the index is the marker, and all
// cells after it remain.
func routeProgressMarkerIndex(fraction float64, trackCells int) int {
	if trackCells <= 0 {
		return 0
	}
	if math.IsNaN(fraction) || fraction <= 0 {
		return 0
	}
	if fraction >= 1 {
		return trackCells - 1
	}
	return int(math.Round(fraction * float64(trackCells-1)))
}

func routeProgressTrackSpans(fraction float64, trackCells int) []inlineSpan {
	if trackCells <= 0 {
		return nil
	}
	marker := routeProgressMarkerIndex(fraction, trackCells)
	spans := make([]inlineSpan, 0, 4)
	if marker > 0 {
		spans = append(spans, inlineSpan{text: strings.Repeat("━", marker), tone: toneAccent})
	}
	spans = append(spans, inlineSpan{text: "●", tone: toneAccent})
	if remaining := trackCells - marker - 1; remaining > 0 {
		spans = append(spans, inlineSpan{text: strings.Repeat("─", remaining), tone: toneSubtle})
	}
	return spans
}

func (m model) routeProgress(rp routePresentation) (float64, bool) {
	aircraft, _ := m.aircraft()
	return estimatedRouteProgress(rp.originAirport, rp.destinationAirport, aircraft)
}
