package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"aerolatch/internal/dashboard"
	"aerolatch/internal/flight"
	"aerolatch/internal/interference"
	"aerolatch/internal/recording"

	"github.com/charmbracelet/x/term"
)

func replayCommand(ctx context.Context, args []string, out, errOut io.Writer) error {
	fs := flag.NewFlagSet("replay", flag.ContinueOnError)
	fs.SetOutput(errOut)
	plain := fs.Bool("plain", false, "render each snapshot with the nearby plain renderer")
	jsonOutput := fs.Bool("json", false, "emit replayed snapshots as newline-delimited JSON")
	tui := fs.Bool("tui", false, "replay through the interactive nearby dashboard")
	summary := fs.Bool("summary", false, "print aggregate statistics and monitor transitions")
	gnssMonitor := fs.Bool("gnss-monitor", false, "recompute the experimental navigation-degradation monitor")
	speed := fs.Float64("speed", 1, "TUI playback speed multiplier; 1 is real time")
	fs.Usage = func() {
		fmt.Fprint(errOut, "Usage: aerolatch replay FILE [--plain|--json|--tui|--summary] [--gnss-monitor] [--speed N]\nReplays a nearby recording without network access.\n")
		fs.PrintDefaults()
	}
	flags := append([]string(nil), args...)
	// Standard flag parsing stops at a positional argument; support the natural
	// 'replay FILE --summary' form as well as flags before the file.
	if len(flags) > 0 && !strings.HasPrefix(flags[0], "-") {
		flags = append(flags[1:], flags[0])
	}
	if err := fs.Parse(flags); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("supply exactly one recording file")
	}
	modes := 0
	for _, enabled := range []bool{*plain, *jsonOutput, *tui, *summary} {
		if enabled {
			modes++
		}
	}
	if modes > 1 {
		return errors.New("choose only one of --plain, --json, --tui, or --summary")
	}
	speedSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "speed" {
			speedSet = true
		}
	})
	if *speed <= 0 {
		return errors.New("--speed must be greater than zero")
	}
	if speedSet && !*tui {
		return errors.New("--speed is only valid with --tui")
	}
	if *tui {
		terminal, ok := out.(*os.File)
		if !ok || !term.IsTerminal(terminal.Fd()) || !term.IsTerminal(os.Stdin.Fd()) {
			return errors.New("--tui requires interactive terminal input and output")
		}
	}

	reader, err := recording.Open(fs.Arg(0))
	if err != nil {
		return err
	}
	defer reader.Close()

	switch {
	case *summary:
		err = replaySummary(reader, out)
	case *tui:
		err = replayTUI(ctx, reader, out, *speed, *gnssMonitor)
	case *jsonOutput:
		err = replayJSON(reader, out, *gnssMonitor)
	default:
		err = replayPlain(reader, out, *gnssMonitor)
	}
	for _, warning := range reader.Warnings() {
		fmt.Fprintf(errOut, "replay: warning: %s\n", warning)
	}
	return err
}

func replayPlain(reader *recording.Reader, out io.Writer, monitorEnabled bool) error {
	var monitor interference.Monitor
	return eachSnapshot(reader, func(s flight.NearbySnapshot) error {
		if monitorEnabled {
			s = observeSnapshot(&monitor, s)
		}
		return renderNearby(out, s)
	})
}

func replayJSON(reader *recording.Reader, out io.Writer, monitorEnabled bool) error {
	encoder := json.NewEncoder(out)
	var monitor interference.Monitor
	return eachSnapshot(reader, func(s flight.NearbySnapshot) error {
		if monitorEnabled {
			s = observeSnapshot(&monitor, s)
		}
		return encoder.Encode(s)
	})
}

func eachSnapshot(reader *recording.Reader, emit func(flight.NearbySnapshot) error) error {
	for {
		snapshot, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := emit(snapshot); err != nil {
			return err
		}
	}
}

func observeSnapshot(monitor *interference.Monitor, s flight.NearbySnapshot) flight.NearbySnapshot {
	s.Interference = monitor.Observe(s.CheckedAt, s.Aircraft)
	if s.Error != "" {
		s.Interference.Reason = "Nearby feed unavailable; retained fixes are excluded."
	}
	return s
}

func replayTUI(ctx context.Context, reader *recording.Reader, out io.Writer, speed float64, monitorEnabled bool) error {
	first, err := reader.Next()
	if err != nil {
		return err
	}
	delta := time.Now().UTC().Sub(first.CheckedAt)
	shiftNearby(&first, delta)
	var monitor interference.Monitor
	initial := flight.NearbySnapshot{
		Location: reader.Header().Location,
		RadiusNM: reader.Header().RadiusNM,
		Source:   reader.Header().Provider,
	}
	if monitorEnabled {
		initial.Interference = &flight.InterferenceAssessment{State: flight.InterferenceInsufficient, Reason: "Awaiting the first nearby poll."}
	}
	interval := reader.Interval()
	scan := func(ctx context.Context, emit func(flight.NearbySnapshot) error) error {
		previous := first.CheckedAt
		snapshot := first
		if monitorEnabled {
			snapshot = observeSnapshot(&monitor, snapshot)
		}
		if err := emit(snapshot); err != nil {
			return err
		}
		for {
			snapshot, err := reader.Next()
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return err
			}
			shiftNearby(&snapshot, delta)
			if gap := snapshot.CheckedAt.Sub(previous); gap > 0 {
				if err := waitReplay(ctx, time.Duration(float64(gap)/speed)); err != nil {
					return err
				}
			}
			previous = snapshot.CheckedAt
			if monitorEnabled {
				snapshot = observeSnapshot(&monitor, snapshot)
			}
			if err := emit(snapshot); err != nil {
				return err
			}
		}
	}
	return dashboard.Browse(ctx, os.Stdin, out, initial, interval, scan, nil)
}

func waitReplay(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func shiftNearby(s *flight.NearbySnapshot, delta time.Duration) {
	s.CheckedAt = s.CheckedAt.Add(delta)
	shiftTime(s.LastSeenAt, delta)
	shiftTime(s.RetryAt, delta)
	for i := range s.Aircraft {
		shiftAircraft(&s.Aircraft[i].Aircraft, delta)
	}
	for i := range s.LastObserved {
		shiftAircraft(&s.LastObserved[i].Aircraft, delta)
	}
	if a := s.Interference; a != nil {
		a.WindowFrom = a.WindowFrom.Add(delta)
		a.WindowTo = a.WindowTo.Add(delta)
		shiftTime(a.ValidUntil, delta)
		for i := range a.Evidence {
			a.Evidence[i].FirstFix = a.Evidence[i].FirstFix.Add(delta)
			a.Evidence[i].LastFix = a.Evidence[i].LastFix.Add(delta)
		}
	}
}

func shiftAircraft(a *flight.Aircraft, delta time.Duration) {
	shiftTime(a.LastContact, delta)
	shiftTime(a.PositionUpdated, delta)
	if calculated := a.Calculated; calculated != nil {
		for _, measurement := range []*flight.CalculatedMeasurement{calculated.GroundSpeed, calculated.GroundTrack, calculated.VerticalRate} {
			if measurement == nil {
				continue
			}
			measurement.WindowStart = measurement.WindowStart.Add(delta)
			measurement.WindowEnd = measurement.WindowEnd.Add(delta)
		}
	}
}

func shiftTime(at *time.Time, delta time.Duration) {
	if at != nil {
		*at = at.Add(delta)
	}
}

type replayStats struct {
	header         recording.Header
	snapshots      int
	first, last    time.Time
	statuses       map[string]int
	feedErrors     int
	observations   int
	peakAircraft   int
	distinctHexes  map[string]struct{}
	excluded       int
	states         map[flight.InterferenceState]int
	transitions    int
	previousState  flight.InterferenceState
	peakComparable int
	peakDegraded   int
	peakCluster    int
	firstPossible  *time.Time
	lastPossible   *time.Time
}

func replaySummary(reader *recording.Reader, out io.Writer) error {
	stats := replayStats{
		header:        reader.Header(),
		statuses:      make(map[string]int),
		distinctHexes: make(map[string]struct{}),
		states:        make(map[flight.InterferenceState]int),
	}
	var monitor interference.Monitor
	if err := eachSnapshot(reader, func(s flight.NearbySnapshot) error {
		s = observeSnapshot(&monitor, s)
		if stats.snapshots == 0 {
			stats.first = s.CheckedAt
		}
		stats.snapshots++
		stats.last = s.CheckedAt
		stats.statuses[s.Status]++
		if s.Error != "" {
			stats.feedErrors++
		}
		stats.observations += len(s.Aircraft)
		stats.peakAircraft = max(stats.peakAircraft, len(s.Aircraft))
		stats.excluded += s.Excluded
		for _, row := range s.Aircraft {
			stats.distinctHexes[row.Hex] = struct{}{}
		}
		assessment := s.Interference
		stats.states[assessment.State]++
		if stats.previousState != "" && assessment.State != stats.previousState {
			stats.transitions++
		}
		stats.previousState = assessment.State
		stats.peakComparable = max(stats.peakComparable, assessment.Comparable)
		stats.peakDegraded = max(stats.peakDegraded, assessment.Degraded)
		stats.peakCluster = max(stats.peakCluster, assessment.Cluster)
		if assessment.State == flight.InterferencePossible {
			at := s.CheckedAt
			if stats.firstPossible == nil {
				stats.firstPossible = &at
			}
			stats.lastPossible = &at
		}
		return nil
	}); err != nil {
		return err
	}
	writeReplaySummary(out, stats, reader)
	return nil
}

func writeReplaySummary(out io.Writer, stats replayStats, reader *recording.Reader) {
	header := stats.header
	fmt.Fprintln(out, "Replay summary")
	fmt.Fprintf(out, "Schema: %s\n", header.Schema)
	fmt.Fprintf(out, "Created: %s\n", header.CreatedAt.Format(time.RFC3339))
	if header.AppVersion != "" {
		fmt.Fprintf(out, "Recorded by: aerolatch %s\n", header.AppVersion)
	}
	fmt.Fprintf(out, "Provider: %s\n", header.Provider)
	fmt.Fprintf(out, "Location: %s (%.5f, %.5f; %s)\n", header.Location.Label(), header.Location.Latitude, header.Location.Longitude, header.Location.Source)
	fmt.Fprintf(out, "Radius: %d nm\n", header.RadiusNM)
	fmt.Fprintf(out, "Interval: %s\n", header.Interval)
	fmt.Fprintf(out, "Snapshots: %d\n", stats.snapshots)
	duration := time.Duration(0)
	if stats.snapshots > 1 {
		duration = stats.last.Sub(stats.first)
	}
	fmt.Fprintf(out, "Recorded duration: %s\n", duration.Round(time.Second))
	fmt.Fprintf(out, "Status: %s\n", formatCounts(stats.statuses))
	fmt.Fprintf(out, "Feed errors: %d\n", stats.feedErrors)
	fmt.Fprintf(out, "Aircraft: %d distinct · peak %d · %d observations\n", len(stats.distinctHexes), stats.peakAircraft, stats.observations)
	fmt.Fprintf(out, "Excluded fixes: %d\n", stats.excluded)
	fmt.Fprintf(out, "Monitor states: %s\n", formatStates(stats.states))
	fmt.Fprintf(out, "Monitor transitions: %d\n", stats.transitions)
	fmt.Fprintf(out, "Peak comparable/degraded/cluster: %d/%d/%d\n", stats.peakComparable, stats.peakDegraded, stats.peakCluster)
	if stats.firstPossible == nil {
		fmt.Fprintln(out, "Possible interference: none observed")
	} else {
		fmt.Fprintf(out, "Possible interference: first %s · last %s\n", stats.firstPossible.Format(time.RFC3339), stats.lastPossible.Format(time.RFC3339))
	}
	complete := "no"
	if reader.Complete() {
		complete = "yes"
	}
	fmt.Fprintf(out, "Recording complete: %s\n", complete)
}

func formatCounts(counts map[string]int) string {
	keys := make([]string, 0, len(counts))
	for key := range counts {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, fmt.Sprintf("%s=%d", key, counts[key]))
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, " ")
}

func formatStates(counts map[flight.InterferenceState]int) string {
	order := []flight.InterferenceState{
		flight.InterferenceInsufficient, flight.InterferenceNone,
		flight.InterferenceDegradation, flight.InterferencePossible,
	}
	parts := make([]string, 0, len(order))
	for _, state := range order {
		parts = append(parts, fmt.Sprintf("%s=%d", state, counts[state]))
	}
	return strings.Join(parts, " ")
}
