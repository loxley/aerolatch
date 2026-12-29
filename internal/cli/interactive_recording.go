package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"aerolatch/internal/dashboard"
	"aerolatch/internal/flight"
	"aerolatch/internal/recording"
)

type trackRecordingWriter interface {
	Write(flight.Snapshot) error
	Close() error
	CloseIncomplete() error
}

type createTrackRecordingFunc func(string, recording.TrackMetadata) (trackRecordingWriter, error)

type interactiveTrackRecorder struct {
	mu          sync.Mutex
	metadata    recording.TrackMetadata
	filename    string
	filenameErr error
	create      createTrackRecordingFunc
	writer      trackRecordingWriter
	active      bool
	closed      bool
	faulted     bool
	closeErr    error
	terminalErr error
}

var _ dashboard.Recorder = (*interactiveTrackRecorder)(nil)

func defaultTrackRecordingFilename(query string) (string, error) {
	normalized := strings.TrimSpace(query)
	if normalized == "" {
		return "", errors.New("cannot derive default recording filename: query is empty")
	}
	if normalized == "." || normalized == ".." || strings.HasPrefix(normalized, ".") {
		return "", fmt.Errorf("cannot derive safe default recording filename from %q", query)
	}
	if strings.ContainsAny(normalized, `/\`) || strings.ContainsRune(normalized, 0) {
		return "", fmt.Errorf("cannot derive safe default recording filename from %q: path separators are not allowed", query)
	}
	var name strings.Builder
	for _, r := range normalized {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			name.WriteRune(r)
		case r < 0x20 || r == 0x7f:
			return "", fmt.Errorf("cannot derive safe default recording filename from %q: control characters are not allowed", query)
		default:
			name.WriteByte('_')
		}
	}
	sanitized := name.String()
	if strings.Trim(sanitized, "._-") == "" || strings.HasPrefix(sanitized, ".") ||
		filepath.Base(sanitized) != sanitized || strings.ContainsAny(sanitized, `/\`) || len(sanitized) > 128 {
		return "", fmt.Errorf("cannot derive safe default recording filename from %q", query)
	}
	return sanitized + ".ndjson", nil
}

func trackRecordingMetadata(provider string, interval time.Duration, query, callsign string, target flight.Target) recording.TrackMetadata {
	var lookup *flight.Target
	if target.Value != "" {
		copied := target
		lookup = &copied
	}
	return recording.TrackMetadata{
		Provider: provider,
		Interval: interval,
		Query:    query,
		Callsign: callsign,
		Lookup:   lookup,
	}
}

func newTrackTUIInteractiveRecorder(tui, explicitRecord bool, metadata recording.TrackMetadata) *interactiveTrackRecorder {
	if !tui || explicitRecord {
		return nil
	}
	return newInteractiveTrackRecorder(metadata)
}

func runTrackTUI(
	ctx context.Context,
	input io.Reader,
	output io.Writer,
	initial flight.Snapshot,
	interval time.Duration,
	interactive *interactiveTrackRecorder,
	track dashboard.Runner,
) error {
	return runTrackTUIWithWeb(ctx, input, output, initial, interval, interactive, nil, track)
}

func runTrackTUIWithWeb(
	ctx context.Context,
	input io.Reader,
	output io.Writer,
	initial flight.Snapshot,
	interval time.Duration,
	interactive *interactiveTrackRecorder,
	web dashboard.WebLauncher,
	track dashboard.Runner,
) error {
	return runTrackTUIWithWebTheme(ctx, input, output, initial, interval, interactive, web, track, dashboard.Theme{}, nil, nil)
}

func runTrackTUIWithWebTheme(
	ctx context.Context,
	input io.Reader,
	output io.Writer,
	initial flight.Snapshot,
	interval time.Duration,
	interactive *interactiveTrackRecorder,
	web dashboard.WebLauncher,
	track dashboard.Runner,
	theme dashboard.Theme,
	catalog *dashboard.ThemeCatalog,
	persister dashboard.ThemePersister,
) error {
	return runTrackTUIWithWebThemePhoto(ctx, input, output, initial, interval, interactive, web, track, theme, catalog, persister, nil)
}

func runTrackTUIWithWebThemePhoto(
	ctx context.Context,
	input io.Reader,
	output io.Writer,
	initial flight.Snapshot,
	interval time.Duration,
	interactive *interactiveTrackRecorder,
	web dashboard.WebLauncher,
	track dashboard.Runner,
	theme dashboard.Theme,
	catalog *dashboard.ThemeCatalog,
	persister dashboard.ThemePersister,
	photoLoader dashboard.PhotoLoader,
) error {
	var recorder dashboard.Recorder
	if interactive != nil {
		recorder = interactive
	}
	runErr := dashboard.RunWithOptions(ctx, input, output, initial, interval, track, dashboard.RunOptions{
		Recorder: recorder, Web: web, Theme: theme, Catalog: catalog, ThemePersister: persister, Photo: photoLoader,
	})
	if interactive != nil {
		runErr = interactive.finalize(runErr)
	}
	return runErr
}

type nearbyDetailRecorderSlot struct {
	mu     sync.Mutex
	latest *interactiveTrackRecorder
}

func (s *nearbyDetailRecorderSlot) set(recorder *interactiveTrackRecorder) {
	s.mu.Lock()
	s.latest = recorder
	s.mu.Unlock()
}

func (s *nearbyDetailRecorderSlot) finalize(runErr error) error {
	s.mu.Lock()
	latest := s.latest
	s.mu.Unlock()
	if latest != nil {
		return latest.finalize(runErr)
	}
	return runErr
}

func newNearbyDetailRecorderFactory(provider string, interval time.Duration, slot *nearbyDetailRecorderSlot) dashboard.DetailRecorderFactory {
	return func(selection flight.Selection) dashboard.Recorder {
		target, targetErr := flight.NewTarget(flight.ByHex, selection.Aircraft.Hex)
		var detailRecorder *interactiveTrackRecorder
		if targetErr != nil {
			metadata := trackRecordingMetadata(provider, interval, selection.Aircraft.Hex, "", flight.Target{Kind: flight.ByHex, Value: selection.Aircraft.Hex})
			detailRecorder = newInvalidInteractiveTrackRecorder(metadata, fmt.Errorf("invalid detail hex %q: %w", selection.Aircraft.Hex, targetErr))
		} else {
			detailRecorder = newInteractiveTrackRecorder(trackRecordingMetadata(provider, interval, target.Value, "", target))
		}
		slot.set(detailRecorder)
		return detailRecorder
	}
}

func newInteractiveTrackRecorder(metadata recording.TrackMetadata) *interactiveTrackRecorder {
	filename, filenameErr := defaultTrackRecordingFilename(metadata.Query)
	return &interactiveTrackRecorder{
		metadata:    metadata,
		filename:    filename,
		filenameErr: filenameErr,
		create: func(path string, meta recording.TrackMetadata) (trackRecordingWriter, error) {
			writer, err := recording.CreateTrack(path, meta)
			if err != nil {
				return nil, err
			}
			return writer, nil
		},
	}
}

func newInvalidInteractiveTrackRecorder(metadata recording.TrackMetadata, err error) *interactiveTrackRecorder {
	recorder := newInteractiveTrackRecorder(metadata)
	recorder.filename = ""
	recorder.filenameErr = err
	return recorder
}

func (r *interactiveTrackRecorder) statusLocked() dashboard.RecorderStatus {
	return dashboard.RecorderStatus{Active: r.active, Filename: r.filename, Faulted: r.faulted}
}

func (r *interactiveTrackRecorder) Status() dashboard.RecorderStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.statusLocked()
}

func (r *interactiveTrackRecorder) Toggle(current flight.Snapshot, hasSnapshot bool) (dashboard.RecorderStatus, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.active && r.writer != nil {
		if err := r.closeWriterLocked(true); err != nil {
			return r.statusLocked(), fmt.Errorf("stop recording %s: %w", r.filename, err)
		}
		return r.statusLocked(), nil
	}
	if r.faulted && r.terminalErr != nil {
		return r.statusLocked(), r.terminalErr
	}
	if r.filenameErr != nil {
		return r.statusLocked(), r.filenameErr
	}
	writer, err := r.create(r.filename, r.metadata)
	if err != nil {
		if strings.Contains(err.Error(), r.filename) {
			return r.statusLocked(), err
		}
		return r.statusLocked(), fmt.Errorf("record %s: %w", r.filename, err)
	}
	r.writer = writer
	r.active = true
	r.closed = false
	r.faulted = false
	r.closeErr = nil
	r.terminalErr = nil
	if hasSnapshot {
		if err := writer.Write(current); err != nil {
			r.active = false
			r.faulted = true
			r.terminalErr = err
			closeErr := r.closeWriterLocked(false)
			if closeErr != nil && !errors.Is(closeErr, err) {
				r.terminalErr = errors.Join(err, closeErr)
			}
			return r.statusLocked(), fmt.Errorf("seed recording %s: %w", r.filename, r.terminalErr)
		}
	}
	return r.statusLocked(), nil
}

func (r *interactiveTrackRecorder) Write(snapshot flight.Snapshot) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.writer == nil || r.closed || !r.active {
		if r.terminalErr != nil {
			return r.terminalErr
		}
		return errors.New("recording is not active")
	}
	if err := r.writer.Write(snapshot); err != nil {
		r.active = false
		r.faulted = true
		r.terminalErr = err
		return err
	}
	return nil
}

func (r *interactiveTrackRecorder) closeWriterLocked(complete bool) error {
	if r.writer == nil || r.closed {
		return r.closeErr
	}
	r.closed = true
	r.active = false
	var err error
	if complete {
		err = r.writer.Close()
	} else {
		err = r.writer.CloseIncomplete()
	}
	r.closeErr = err
	if err != nil {
		r.faulted = true
		if r.terminalErr == nil {
			r.terminalErr = err
		}
	}
	return err
}

func (r *interactiveTrackRecorder) CloseComplete() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.closeWriterLocked(true)
}

func (r *interactiveTrackRecorder) CloseIncomplete() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.closeWriterLocked(false)
}

func (r *interactiveTrackRecorder) finalize(runErr error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		if r.closeErr != nil {
			switch {
			case errors.Is(runErr, context.Canceled), runErr == nil:
				return r.closeErr
			case !errors.Is(runErr, r.closeErr):
				return errors.Join(runErr, r.closeErr)
			}
		}
		return runErr
	}
	if r.writer == nil {
		return runErr
	}
	complete := runErr == nil || errors.Is(runErr, context.Canceled)
	closeErr := r.closeWriterLocked(complete)
	if closeErr == nil {
		return runErr
	}
	switch {
	case errors.Is(runErr, context.Canceled), runErr == nil:
		return closeErr
	case errors.Is(runErr, closeErr):
		return runErr
	default:
		return errors.Join(runErr, closeErr)
	}
}
