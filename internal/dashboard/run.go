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

// RunOptions controls optional tracked-flight dashboard hooks.
type RunOptions struct {
	// Recorder enables the interactive r recording key when non-nil.
	Recorder Recorder
	// Web enables the w loopback live browser view key when non-nil.
	Web WebLauncher
	// Theme selects the TUI palette; zero means auto.
	Theme Theme
	// Catalog optionally injects an alternate theme catalog; nil uses built-ins.
	Catalog *ThemeCatalog
	// ThemePersister persists a theme chosen in the runtime picker; nil is in-memory only.
	ThemePersister ThemePersister
	// Photo enables optional live Track TUI aircraft photos when non-nil.
	Photo PhotoLoader
}

// ReplayOptions controls replay presentation options.
type ReplayOptions struct {
	// Theme selects the TUI palette; zero means auto.
	Theme Theme
	// Catalog optionally injects an alternate theme catalog; nil uses built-ins.
	Catalog *ThemeCatalog
	// ThemePersister persists a theme chosen in the runtime picker; nil is in-memory only.
	ThemePersister ThemePersister
}

// Run owns the terminal and joins the tracker before returning. Backpressure
// preserves status transitions; cancellation unblocks sends and HTTP requests.
func Run(ctx context.Context, input io.Reader, output io.Writer, initial flight.Snapshot, interval time.Duration, track Runner) error {
	return RunWithOptions(ctx, input, output, initial, interval, track, RunOptions{})
}

// RunWithRecorder runs a live tracked-flight dashboard with an optional
// interactive recording controller. A nil recorder disables recording keys.
func RunWithRecorder(ctx context.Context, input io.Reader, output io.Writer, initial flight.Snapshot, interval time.Duration, track Runner, recorder Recorder) error {
	return RunWithOptions(ctx, input, output, initial, interval, track, RunOptions{Recorder: recorder})
}

// RunWithOptions runs a live tracked-flight dashboard with optional recording
// and live browser-view launcher hooks.
func RunWithOptions(ctx context.Context, input io.Reader, output io.Writer, initial flight.Snapshot, interval time.Duration, track Runner, options RunOptions) error {
	return run(ctx, input, output, initial, interval, track, false, options.Recorder, options.Web, options.Theme, options.Catalog, options.ThemePersister, options.Photo)
}

// RunReplay runs a finite recorded snapshot stream and exits cleanly after the
// final snapshot has been rendered and the runner returns. The final view is
// still flushed by the renderer during shutdown.
func RunReplay(ctx context.Context, input io.Reader, output io.Writer, initial flight.Snapshot, interval time.Duration, track Runner) error {
	return RunReplayWithOptions(ctx, input, output, initial, interval, track, ReplayOptions{})
}

// RunReplayWithOptions runs a finite replay dashboard with optional presentation settings.
func RunReplayWithOptions(ctx context.Context, input io.Reader, output io.Writer, initial flight.Snapshot, interval time.Duration, track Runner, options ReplayOptions) error {
	return run(ctx, input, output, initial, interval, track, true, nil, nil, options.Theme, options.Catalog, options.ThemePersister, nil)
}

func run(ctx context.Context, input io.Reader, output io.Writer, initial flight.Snapshot, interval time.Duration, track Runner, quitWhenDone bool, recorder Recorder, web WebLauncher, theme Theme, catalog *ThemeCatalog, persister ThemePersister, photoLoader PhotoLoader) error {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	m := newModelWithTheme(initial, interval, theme, catalog, persister)
	m.quitOnDone = quitWhenDone
	// Replay is the only finite run mode and must never present as LIVE.
	m.replay = quitWhenDone
	m.recorder = recorder
	m.web = web
	m.photoEnabled = photoLoader != nil && !quitWhenDone
	m.photoLoader = photoLoader
	m.photoContext = runCtx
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
