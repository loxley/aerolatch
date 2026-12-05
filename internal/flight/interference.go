package flight

import "time"

type InterferenceState string

const (
	InterferenceInsufficient InterferenceState = "insufficient_data"
	InterferenceNone         InterferenceState = "no_degradation"
	InterferenceDegradation  InterferenceState = "degradation_observed"
	InterferencePossible     InterferenceState = "possible_interference"
)

func (s InterferenceState) Label() string {
	switch s {
	case InterferencePossible:
		return "Possible GNSS interference"
	case InterferenceDegradation:
		return "Degradation observed"
	case InterferenceNone:
		return "No sustained degradation"
	default:
		return "Insufficient data"
	}
}

// InterferenceAssessment is experimental, relative to this session's nearby
// ADS-B observations. It never establishes the cause of degradation.
type InterferenceAssessment struct {
	State      InterferenceState      `json:"state"`
	Reason     string                 `json:"reason"`
	Caveat     string                 `json:"caveat"`
	Observed   int                    `json:"observed_aircraft"`
	Eligible   int                    `json:"eligible_aircraft"`
	Comparable int                    `json:"comparable_aircraft"`
	Degraded   int                    `json:"degraded_aircraft"`
	Cluster    int                    `json:"cluster_aircraft"`
	WindowFrom time.Time              `json:"window_start"`
	WindowTo   time.Time              `json:"window_end"`
	ValidUntil *time.Time             `json:"valid_until,omitempty"`
	Evidence   []InterferenceEvidence `json:"evidence,omitempty"`
}

type InterferenceEvidence struct {
	Hex       string               `json:"hex"`
	FirstFix  time.Time            `json:"first_degraded_fix"`
	LastFix   time.Time            `json:"last_degraded_fix"`
	InCluster bool                 `json:"in_cluster"`
	Changes   []InterferenceChange `json:"changes"`
}

type InterferenceChange struct {
	Field    string `json:"field"`
	Baseline int    `json:"baseline"`
	Current  int    `json:"current"`
}
