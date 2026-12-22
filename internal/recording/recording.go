// Package recording stores nearby and tracked-flight snapshots as versioned
// NDJSON streams so they can be replayed without network access. Nearby
// interference assessments are not stored; nearby plain, JSON, and TUI replay
// recomputes them from recorded observations only when --gnss-monitor is
// supplied, and nearby summary computes them internally. Track recordings
// preserve displayed snapshots.
package recording

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"sync"
	"time"

	"aerolatch/internal/flight"
)

// Schema identifies the nearby recording format. Replay rejects other versions.
const Schema = "aerolatch.nearby/v1"

// TrackSchema identifies the tracked-flight recording format.
const TrackSchema = "aerolatch.track/v1"

const (
	kindHeader   = "header"
	kindSnapshot = "snapshot"
	kindFooter   = "footer"
)

// Version is set at build time for release binaries. Development builds fall
// back to the Go build information or "devel".
var Version = ""

var (
	ErrEmpty       = errors.New("recording is empty")
	ErrNoSnapshots = errors.New("recording contains no snapshots")
)

// maxLine bounds one NDJSON record. Nearby snapshots are far smaller; track
// snapshots can exceed 64 KiB with routes, evidence, and airport reports. This
// is a corruption guard, not a normal size limit.
var maxLine = 16 << 20

// AppVersion returns the release version when known, otherwise the Go build
// information, otherwise "devel".
func AppVersion() string {
	if Version != "" {
		return Version
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		if version := info.Main.Version; version != "" && version != "(devel)" {
			return version
		}
	}
	return "devel"
}

// Header is the first line of a nearby recording.
type Header struct {
	Kind       string          `json:"kind"`
	Schema     string          `json:"schema"`
	CreatedAt  time.Time       `json:"created_at"`
	Provider   string          `json:"provider"`
	Location   flight.Location `json:"location"`
	RadiusNM   int             `json:"radius_nm"`
	Interval   string          `json:"interval"`
	AppVersion string          `json:"app_version,omitempty"`
}

// Entry is one recorded nearby poll. Seq starts at 1 and increments across the
// whole recording, including after returning from the nearby detail view.
type Entry struct {
	Kind     string                `json:"kind"`
	Seq      uint64                `json:"seq"`
	Snapshot flight.NearbySnapshot `json:"snapshot"`
}

// Footer marks the end of a recording. Complete is true when the run closed
// normally, including a user-requested stop, and false when the run ended with
// an error. A missing footer means the stream was truncated or the process was
// killed before it could close.
type Footer struct {
	Kind          string     `json:"kind"`
	Snapshots     uint64     `json:"snapshots"`
	LastCheckedAt *time.Time `json:"last_checked_at,omitempty"`
	Complete      bool       `json:"complete"`
}

// Metadata supplies the fixed header fields for a new nearby recording.
type Metadata struct {
	Provider string
	Location flight.Location
	RadiusNM int
	Interval time.Duration
}

// streamWriter serializes NDJSON writes and owns the footer/close lifecycle.
// The mutex makes Write/Abort/Close safe to call concurrently.
type streamWriter struct {
	mu          sync.Mutex
	file        io.WriteCloser
	buffer      *bufio.Writer
	footerKind  string
	seq         uint64
	lastChecked time.Time
	err         error
	closed      bool
	aborted     bool
}

func createStream(path string, header any, footerKind string) (*streamWriter, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	w := &streamWriter{file: file, buffer: bufio.NewWriter(file), footerKind: footerKind}
	if err := w.writeHeader(header); err != nil {
		if closeErr := file.Close(); closeErr != nil {
			err = errors.Join(err, closeErr)
		}
		return nil, err
	}
	return w, nil
}

func (w *streamWriter) writeHeader(header any) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.writeLine(header); err != nil {
		w.err = err
		return err
	}
	return nil
}

func (w *streamWriter) writeEntry(build func(seq uint64) any, checkedAt time.Time) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return errors.New("recording is closed")
	}
	if w.err != nil {
		return w.err
	}
	seq := w.seq + 1
	if err := w.writeLine(build(seq)); err != nil {
		w.err = err
		return err
	}
	w.seq = seq
	w.lastChecked = checkedAt
	return nil
}

func (w *streamWriter) writeLine(value any) error {
	line, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if _, err := w.buffer.Write(line); err != nil {
		return err
	}
	if err := w.buffer.WriteByte('\n'); err != nil {
		return err
	}
	return w.buffer.Flush()
}

func (w *streamWriter) abort() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.aborted = true
}

func (w *streamWriter) close(complete bool) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return w.err
	}
	w.closed = true
	if w.err == nil && !w.aborted {
		footer := Footer{Kind: w.footerKind, Snapshots: w.seq, Complete: complete}
		if !w.lastChecked.IsZero() {
			footer.LastCheckedAt = &w.lastChecked
		}
		if err := w.writeLine(footer); err != nil {
			w.err = err
		}
	}
	if err := w.buffer.Flush(); err != nil && w.err == nil {
		w.err = err
	}
	if err := w.file.Close(); err != nil {
		if w.err == nil {
			w.err = err
		} else {
			w.err = errors.Join(w.err, err)
		}
	}
	return w.err
}

// Writer appends snapshots to a new nearby recording file. It refuses to
// overwrite an existing file and serializes concurrent writes.
type Writer struct {
	*streamWriter
}

// Create opens path for a new nearby recording and writes the header. The
// caller owns Close. Call CloseIncomplete when the run ended with an error, or
// Abort when the stream itself cannot be closed reliably.
func Create(path string, meta Metadata) (*Writer, error) {
	header := Header{
		Kind:       kindHeader,
		Schema:     Schema,
		CreatedAt:  time.Now().UTC(),
		Provider:   meta.Provider,
		Location:   meta.Location,
		RadiusNM:   meta.RadiusNM,
		Interval:   meta.Interval.String(),
		AppVersion: AppVersion(),
	}
	stream, err := createStream(path, header, kindFooter)
	if err != nil {
		return nil, err
	}
	return &Writer{streamWriter: stream}, nil
}

// Write appends one snapshot. Derived interference assessments are removed so
// nearby plain, JSON, and TUI replay recomputes them from the recorded
// observations only when --gnss-monitor is supplied, and nearby summary
// computes them internally.
func (w *Writer) Write(snapshot flight.NearbySnapshot) error {
	snapshot.Interference = nil
	return w.writeEntry(func(seq uint64) any {
		return Entry{Kind: kindSnapshot, Seq: seq, Snapshot: snapshot}
	}, snapshot.CheckedAt)
}

// Abort prevents any footer from being written. It does not remove the file;
// complete snapshots before the failure remain readable.
func (w *Writer) Abort() { w.abort() }

// Close writes a complete footer and closes the file. A user-requested stop is
// a normal end: every snapshot before it is complete.
func (w *Writer) Close() error { return w.close(true) }

// CloseIncomplete writes a footer marked incomplete and closes the file. Use it
// when the run ended with an error but the snapshot stream is still readable.
func (w *Writer) CloseIncomplete() error { return w.close(false) }

// Reader streams a nearby recording from disk. Snapshots are returned in file
// order with any stored interference assessment cleared.
type Reader struct {
	file        *os.File
	buffer      *bufio.Reader
	header      Header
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

// Open reads and validates the nearby recording header.
func Open(path string) (*Reader, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	r := &Reader{file: file, buffer: bufio.NewReaderSize(file, 64*1024)}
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
	var header Header
	if err := json.Unmarshal(line, &header); err != nil {
		file.Close()
		return nil, fmt.Errorf("line %d: invalid header: %w", r.line, err)
	}
	if header.Kind != kindHeader {
		file.Close()
		return nil, fmt.Errorf("line %d: expected a header, found %q", r.line, header.Kind)
	}
	if header.Schema != Schema {
		file.Close()
		return nil, fmt.Errorf("unsupported recording schema %q; expected %q", header.Schema, Schema)
	}
	if header.RadiusNM < 1 || header.RadiusNM > 250 {
		file.Close()
		return nil, fmt.Errorf("recording radius %d is outside 1–250 nm", header.RadiusNM)
	}
	interval, err := time.ParseDuration(header.Interval)
	if err != nil || interval < 5*time.Second {
		file.Close()
		return nil, fmt.Errorf("recording interval %q is invalid", header.Interval)
	}
	r.header, r.interval = header, interval
	return r, nil
}

// Header returns the validated recording header.
func (r *Reader) Header() Header { return r.header }

// Interval returns the parsed polling interval recorded in the header.
func (r *Reader) Interval() time.Duration { return r.interval }

// Next returns the next snapshot. io.EOF marks the end of a valid stream. A
// truncated final line or missing footer produces a warning but still returns
// the complete snapshots before it.
func (r *Reader) Next() (flight.NearbySnapshot, error) {
	if r.eof {
		return flight.NearbySnapshot{}, io.EOF
	}
	for {
		line, terminated, err := r.readLine()
		if err != nil && !errors.Is(err, io.EOF) {
			return flight.NearbySnapshot{}, err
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
			return flight.NearbySnapshot{}, fmt.Errorf("line %d: %w", r.line, parseErr)
		}
		switch envelope.Kind {
		case kindSnapshot:
			var entry Entry
			if parseErr := json.Unmarshal(line, &entry); parseErr != nil {
				if !terminated {
					r.warnings = append(r.warnings, fmt.Sprintf("line %d is truncated; ignoring the incomplete final record", r.line))
					return r.finish()
				}
				return flight.NearbySnapshot{}, fmt.Errorf("line %d: %w", r.line, parseErr)
			}
			if entry.Seq != r.seq+1 {
				return flight.NearbySnapshot{}, fmt.Errorf("line %d: snapshot sequence %d follows %d", r.line, entry.Seq, r.seq)
			}
			if !r.lastChecked.IsZero() && entry.Snapshot.CheckedAt.Before(r.lastChecked) {
				return flight.NearbySnapshot{}, fmt.Errorf("line %d: snapshot time %s is earlier than the previous snapshot", r.line, entry.Snapshot.CheckedAt.Format(time.RFC3339))
			}
			entry.Snapshot.Interference = nil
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
				return flight.NearbySnapshot{}, fmt.Errorf("line %d: %w", r.line, parseErr)
			}
			if err := validateFooter(footer, r.count, r.lastChecked, r.line); err != nil {
				if errors.Is(err, ErrNoSnapshots) {
					r.eof = true
				}
				return flight.NearbySnapshot{}, err
			}
			if !footer.Complete {
				r.warnings = append(r.warnings, "recording footer marks the recording incomplete")
			}
			if err := ensureNoTrailingData(r.buffer, r.line); err != nil {
				return flight.NearbySnapshot{}, err
			}
			r.footer, r.sawFooter, r.eof = footer, true, true
			return flight.NearbySnapshot{}, io.EOF
		case kindHeader:
			return flight.NearbySnapshot{}, fmt.Errorf("line %d: unexpected second header", r.line)
		default:
			return flight.NearbySnapshot{}, fmt.Errorf("line %d: unknown record kind %q", r.line, envelope.Kind)
		}
	}
}

func (r *Reader) finish() (flight.NearbySnapshot, error) {
	r.eof = true
	if r.count == 0 {
		return flight.NearbySnapshot{}, ErrNoSnapshots
	}
	if !r.sawFooter {
		r.warnings = append(r.warnings, "recording has no footer; it may be incomplete")
	}
	return flight.NearbySnapshot{}, io.EOF
}

// Complete reports whether a clean footer was read.
func (r *Reader) Complete() bool { return r.sawFooter && r.footer.Complete }

// Warnings returns non-fatal integrity warnings collected while reading.
func (r *Reader) Warnings() []string {
	return append([]string(nil), r.warnings...)
}

// Close closes the underlying file.
func (r *Reader) Close() error { return r.file.Close() }

func (r *Reader) readLine() ([]byte, bool, error) {
	return readLineFrom(r.buffer, &r.line)
}

// validateFooter checks that a footer agrees with the snapshots read so far.
func validateFooter(footer Footer, count uint64, lastChecked time.Time, line int) error {
	if footer.Snapshots != count {
		return fmt.Errorf("line %d: footer reports %d snapshots, read %d", line, footer.Snapshots, count)
	}
	if count == 0 {
		return ErrNoSnapshots
	}
	if footer.LastCheckedAt != nil && !footer.LastCheckedAt.Equal(lastChecked) {
		return fmt.Errorf("line %d: footer last_checked_at %s does not match last snapshot %s", line, footer.LastCheckedAt.UTC().Format(time.RFC3339Nano), lastChecked.UTC().Format(time.RFC3339Nano))
	}
	return nil
}

// ensureNoTrailingData rejects records appended after the footer. Blank lines
// after a footer are ignored.
func ensureNoTrailingData(buffer *bufio.Reader, line int) error {
	for {
		chunk, err := buffer.ReadSlice('\n')
		if len(bytes.TrimSpace(chunk)) > 0 {
			return fmt.Errorf("line %d: unexpected data after footer", line+1)
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			return fmt.Errorf("line %d exceeds %d bytes", line+1, maxLine)
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		line++
	}
}

// readLineFrom returns one line without its terminator and whether a newline
// was present. It bounds memory use for corrupt or hostile files while
// allowing complete snapshot lines larger than bufio's default 64 KiB buffer.
func readLineFrom(buffer *bufio.Reader, line *int) ([]byte, bool, error) {
	var out []byte
	for {
		chunk, err := buffer.ReadSlice('\n')
		if len(out)+len(chunk) > maxLine {
			return nil, false, fmt.Errorf("line %d exceeds %d bytes", *line+1, maxLine)
		}
		out = append(out, chunk...)
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		*line++
		if errors.Is(err, io.EOF) {
			return out, false, io.EOF
		}
		if err != nil {
			return nil, false, err
		}
		out = bytes.TrimSuffix(out, []byte("\n"))
		out = bytes.TrimSuffix(out, []byte("\r"))
		return out, true, nil
	}
}
