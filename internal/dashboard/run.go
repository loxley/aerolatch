// Package dashboard presents tracker snapshots in an interactive terminal.
// All flight interpretation and network polling remain in the tracker.
package dashboard

import (
	"context"
	"errors"
	"io"
	"time"

	"aerolatch/internal/flight"

	tea "charm.land/bubbletea/v2"
)

// Runner must honor cancellation, including while emitting snapshots.
type Runner func(context.Context, func(flight.Snapshot) error) error

// Run owns the terminal and joins the tracker before returning. Backpressure
// preserves status transitions; cancellation unblocks sends and HTTP requests.
func Run(ctx context.Context, input io.Reader, output io.Writer, initial flight.Snapshot, interval time.Duration, track Runner) error {
	return run(ctx, input, output, initial, interval, track, false, nil)
}

// RunWithRecorder runs a live tracked-flight dashboard with an optional
// interactive recording controller. A nil recorder disables recording keys.
func RunWithRecorder(ctx context.Context, input io.Reader, output io.Writer, initial flight.Snapshot, interval time.Duration, track Runner, recorder Recorder) error {
	return run(ctx, input, output, initial, interval, track, false, recorder)
}

// RunReplay runs a finite recorded snapshot stream and exits cleanly after the
// final snapshot has been rendered and the runner returns. The final view is
// still flushed by the renderer during shutdown.
func RunReplay(ctx context.Context, input io.Reader, output io.Writer, initial flight.Snapshot, interval time.Duration, track Runner) error {
	return run(ctx, input, output, initial, interval, track, true, nil)
}

func run(ctx context.Context, input io.Reader, output io.Writer, initial flight.Snapshot, interval time.Duration, track Runner, quitWhenDone bool, recorder Recorder) error {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	m := newModel(initial, interval)
	m.quitOnDone = quitWhenDone
	m.recorder = recorder
	if recorder != nil {
		m.recording = recorder.Status()
	}
	program := tea.NewProgram(m,
		tea.WithInput(input), tea.WithOutput(output), tea.WithWindowSize(80, 24),
		tea.WithContext(runCtx), tea.WithoutSignalHandler(), tea.WithFPS(15))
	result := make(chan error, 1)
	go func() {
		err := track(runCtx, func(s flight.Snapshot) error {
			if err := runCtx.Err(); err != nil {
				return err
			}
			program.Send(snapshotMsg(s))
			return runCtx.Err()
		})
		result <- err
		program.Send(doneMsg{err: err})
	}()
	finalModel, uiErr := program.Run()
	cancel()
	trackErr := <-result
	recordErr := trackRecordingError(finalModel)
	if err := ctx.Err(); err != nil {
		if recordErr != nil {
			return errors.Join(err, recordErr)
		}
		return err
	}
	if uiErr != nil {
		if recordErr != nil {
			return errors.Join(uiErr, recordErr)
		}
		return uiErr
	}
	if trackErr != nil && !errors.Is(trackErr, context.Canceled) {
		if recordErr != nil {
			return errors.Join(trackErr, recordErr)
		}
		return trackErr
	}
	return recordErr
}

func trackRecordingError(final tea.Model) error {
	switch m := final.(type) {
	case model:
		return m.recordError
	case *model:
		return m.recordError
	default:
		return nil
	}
}
