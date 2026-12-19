package recording

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"aerolatch/internal/flight"
)

// TrackHeader is the first line of a tracked-flight recording.
type TrackHeader struct {
	Kind       string         `json:"kind"`
	Schema     string         `json:"schema"`
	CreatedAt  time.Time      `json:"created_at"`
	Provider   string         `json:"provider"`
	Interval   string         `json:"interval"`
	Query      string         `json:"query"`
	Callsign   string         `json:"callsign,omitempty"`
	Lookup     *flight.Target `json:"lookup,omitempty"`
	AppVersion string         `json:"app_version,omitempty"`
}

// TrackMetadata supplies the fixed header fields for a new track recording.
type TrackMetadata struct {
	Provider string
	Interval time.Duration
	Query    string
	Callsign string
	Lookup   *flight.Target
}

// TrackEntry is one recorded tracker emission. Seq starts at 1 and increments
// across the whole recording. Snapshot is the complete displayed snapshot;
// derived landing/arrival assessments are preserved as recorded.
type TrackEntry struct {
	Kind     string          `json:"kind"`
	Seq      uint64          `json:"seq"`
	Snapshot flight.Snapshot `json:"snapshot"`
}

// TrackWriter appends snapshots to a new tracked-flight recording file. It
// refuses to overwrite an existing file and serializes concurrent writes.
type TrackWriter struct {
	*streamWriter
}

// CreateTrack opens path for a new track recording and writes the header. The
// caller owns Close. Call CloseIncomplete when the run ended with an error, or
// Abort when the stream itself cannot be closed reliably.
func CreateTrack(path string, meta TrackMetadata) (*TrackWriter, error) {
	var lookup *flight.Target
	if meta.Lookup != nil {
		copied := *meta.Lookup
		lookup = &copied
	}
	header := TrackHeader{
		Kind:       kindHeader,
		Schema:     TrackSchema,
		CreatedAt:  time.Now().UTC(),
		Provider:   meta.Provider,
		Interval:   meta.Interval.String(),
		Query:      meta.Query,
		Callsign:   meta.Callsign,
		Lookup:     lookup,
		AppVersion: AppVersion(),
	}
	stream, err := createStream(path, header, kindFooter)
	if err != nil {
		return nil, err
	}
	return &TrackWriter{streamWriter: stream}, nil
}

// Write appends one displayed snapshot unchanged.
func (w *TrackWriter) Write(snapshot flight.Snapshot) error {
	return w.writeEntry(func(seq uint64) any {
		return TrackEntry{Kind: kindSnapshot, Seq: seq, Snapshot: snapshot}
	}, snapshot.CheckedAt)
}

// Abort prevents any footer from being written. Complete snapshots before the
// failure remain readable.
func (w *TrackWriter) Abort() { w.abort() }

// Close writes a complete footer and closes the file.
func (w *TrackWriter) Close() error { return w.close(true) }

// CloseIncomplete writes a footer marked incomplete and closes the file.
func (w *TrackWriter) CloseIncomplete() error { return w.close(false) }

// TrackReader streams a tracked-flight recording from disk. Snapshots are
// returned in file order with all recorded fields preserved.
type TrackReader struct {
	file        *os.File
	buffer      *bufio.Reader
	header      TrackHeader
	interval    time.Duration
	line        int
	seq         uint64
	count       uint64
	lastChecked time.Time
	footer      Footer
	sawFooter   bool
	eof         bool
	warnings    []string
}

// OpenTrack reads and validates the tracked-flight recording header.
func OpenTrack(path string) (*TrackReader, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	r := &TrackReader{file: file, buffer: bufio.NewReaderSize(file, 64*1024)}
	line, _, err := r.readLine()
	if len(bytes.TrimSpace(line)) == 0 {
		file.Close()
		if errors.Is(err, io.EOF) {
			return nil, ErrEmpty
		}
		if err != nil {
			return nil, err
		}
		return nil, errors.New("recording has no header")
	}
	if err != nil && !errors.Is(err, io.EOF) {
		file.Close()
		return nil, err
	}
	var header TrackHeader
	if err := json.Unmarshal(line, &header); err != nil {
		file.Close()
		return nil, fmt.Errorf("line %d: invalid header: %w", r.line, err)
	}
	if header.Kind != kindHeader {
		file.Close()
		return nil, fmt.Errorf("line %d: expected a header, found %q", r.line, header.Kind)
	}
	if header.Schema != TrackSchema {
		file.Close()
		return nil, fmt.Errorf("unsupported recording schema %q; expected %q", header.Schema, TrackSchema)
	}
	if header.Provider == "" {
		file.Close()
		return nil, errors.New("recording provider is missing")
	}
	if header.Query == "" {
		file.Close()
		return nil, errors.New("recording query is missing")
	}
	interval, err := time.ParseDuration(header.Interval)
	if err != nil || interval < 5*time.Second || interval > 24*time.Hour {
		file.Close()
		return nil, fmt.Errorf("recording interval %q is invalid", header.Interval)
	}
	r.header, r.interval = header, interval
	return r, nil
}

// Header returns the validated track header.
func (r *TrackReader) Header() TrackHeader { return r.header }

// Interval returns the parsed polling interval recorded in the header.
func (r *TrackReader) Interval() time.Duration { return r.interval }

// Next returns the next displayed snapshot. io.EOF marks the end of a valid
// stream. A truncated final line or missing footer produces a warning while
// retaining complete snapshots before it.
func (r *TrackReader) Next() (flight.Snapshot, error) {
	if r.eof {
		return flight.Snapshot{}, io.EOF
	}
	for {
		line, terminated, err := r.readLine()
		if err != nil && !errors.Is(err, io.EOF) {
			return flight.Snapshot{}, err
		}
		if len(bytes.TrimSpace(line)) == 0 {
			if errors.Is(err, io.EOF) {
				return r.finish()
			}
			continue
		}
		var envelope struct {
			Kind string `json:"kind"`
		}
		if parseErr := json.Unmarshal(line, &envelope); parseErr != nil {
			if !terminated {
				r.warnings = append(r.warnings, fmt.Sprintf("line %d is truncated; ignoring the incomplete final record", r.line))
				return r.finish()
			}
			return flight.Snapshot{}, fmt.Errorf("line %d: %w", r.line, parseErr)
		}
		switch envelope.Kind {
		case kindSnapshot:
			var entry TrackEntry
			if parseErr := json.Unmarshal(line, &entry); parseErr != nil {
				if !terminated {
					r.warnings = append(r.warnings, fmt.Sprintf("line %d is truncated; ignoring the incomplete final record", r.line))
					return r.finish()
				}
				return flight.Snapshot{}, fmt.Errorf("line %d: %w", r.line, parseErr)
			}
			if entry.Seq != r.seq+1 {
				return flight.Snapshot{}, fmt.Errorf("line %d: snapshot sequence %d follows %d", r.line, entry.Seq, r.seq)
			}
			if !r.lastChecked.IsZero() && entry.Snapshot.CheckedAt.Before(r.lastChecked) {
				return flight.Snapshot{}, fmt.Errorf("line %d: snapshot time %s is earlier than the previous snapshot", r.line, entry.Snapshot.CheckedAt.Format(time.RFC3339))
			}
			r.seq, r.count = entry.Seq, entry.Seq
			r.lastChecked = entry.Snapshot.CheckedAt
			if !terminated {
				r.warnings = append(r.warnings, "final record has no trailing newline; the recording may be incomplete")
				r.eof = true
			}
			return entry.Snapshot, nil
		case kindFooter:
			var footer Footer
			if parseErr := json.Unmarshal(line, &footer); parseErr != nil {
				if !terminated {
					r.warnings = append(r.warnings, fmt.Sprintf("line %d is truncated; ignoring the incomplete final record", r.line))
					return r.finish()
				}
				return flight.Snapshot{}, fmt.Errorf("line %d: %w", r.line, parseErr)
			}
			if err := validateFooter(footer, r.count, r.lastChecked, r.line); err != nil {
				if errors.Is(err, ErrNoSnapshots) {
					r.eof = true
				}
				return flight.Snapshot{}, err
			}
			if !footer.Complete {
				r.warnings = append(r.warnings, "recording footer marks the recording incomplete")
			}
			if err := ensureNoTrailingData(r.buffer, r.line); err != nil {
				return flight.Snapshot{}, err
			}
			r.footer, r.sawFooter, r.eof = footer, true, true
			return flight.Snapshot{}, io.EOF
		case kindHeader:
			return flight.Snapshot{}, fmt.Errorf("line %d: unexpected second header", r.line)
		default:
			return flight.Snapshot{}, fmt.Errorf("line %d: unknown record kind %q", r.line, envelope.Kind)
		}
	}
}

func (r *TrackReader) finish() (flight.Snapshot, error) {
	r.eof = true
	if r.count == 0 {
		return flight.Snapshot{}, ErrNoSnapshots
	}
	if !r.sawFooter {
		r.warnings = append(r.warnings, "recording has no footer; it may be incomplete")
	}
	return flight.Snapshot{}, io.EOF
}

// Complete reports whether a clean footer was read.
func (r *TrackReader) Complete() bool { return r.sawFooter && r.footer.Complete }

// Warnings returns non-fatal integrity warnings collected while reading.
func (r *TrackReader) Warnings() []string {
	return append([]string(nil), r.warnings...)
}

// Close closes the underlying file.
func (r *TrackReader) Close() error { return r.file.Close() }

func (r *TrackReader) readLine() ([]byte, bool, error) {
	return readLineFrom(r.buffer, &r.line)
}
