package flight

import "strings"

// UniqueAircraft returns the authoritative unique aircraft for a snapshot:
// one current aircraft first, otherwise one retained LastObserved aircraft.
// Multiple current/retained observations are not resolved arbitrarily.
func (s Snapshot) UniqueAircraft() (*Aircraft, bool) {
	if len(s.Aircraft) == 1 {
		return &s.Aircraft[0], false
	}
	if len(s.Aircraft) == 0 && len(s.LastObserved) == 1 {
		return &s.LastObserved[0], true
	}
	return nil, false
}

// MatchedSwedaviaFlight returns the active matched Swedavia scheduled flight
// when the airport report is non-stale and structurally valid.
func (s Snapshot) MatchedSwedaviaFlight() (*ScheduledFlight, bool) {
	r := s.AirportReport
	if r == nil || r.Match != "matched" || r.Source != "Swedavia" || r.Stale || r.Flight == nil {
		return nil, false
	}
	return r.Flight, true
}

// DestinationSourceName returns the canonical source label for an effective
// destination source.
func DestinationSourceName(source string) string {
	switch source {
	case "user_override", "override":
		return "override"
	case "swedavia", "Swedavia":
		return "Swedavia"
	case "adsbdb":
		return "adsbdb"
	case "":
		return ""
	default:
		return strings.Join(strings.Fields(source), " ")
	}
}

// DestinationSourceLabel returns the existing Track presentation label for a
// destination source.
func DestinationSourceLabel(source string) string {
	switch source {
	case "user_override", "override":
		return "override"
	case "swedavia", "Swedavia":
		return "Swedavia"
	default:
		return "adsbdb reference"
	}
}

// RouteSourceName returns the canonical source label for a reference route.
func RouteSourceName(source string) string {
	switch source {
	case "Swedavia", "swedavia":
		return "Swedavia"
	case "adsbdb":
		return "adsbdb"
	case "":
		return ""
	default:
		return strings.Join(strings.Fields(source), " ")
	}
}
