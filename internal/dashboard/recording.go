package dashboard

import "aerolatch/internal/flight"

// RecorderStatus describes the current interactive track recording state.
// Filename is the default or active single path component; Faulted marks a
// terminal write, seed or close failure that must stop tracking.
type RecorderStatus struct {
	Active   bool
	Filename string
	Faulted  bool
}

// Recorder is the small controller interface used by dashboard views. CLI
// implementations own path policy, recording metadata and the TrackWriter.
type Recorder interface {
	Status() RecorderStatus
	Toggle(current flight.Snapshot, hasSnapshot bool) (RecorderStatus, error)
	Write(snapshot flight.Snapshot) error
	CloseComplete() error
	CloseIncomplete() error
}

// DetailRecorderFactory creates one recorder controller for a new nearby
// detail session. Returning nil disables recording for that detail view.
type DetailRecorderFactory func(flight.Selection) Recorder
