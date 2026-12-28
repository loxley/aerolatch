package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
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
	htmlOutput := fs.String("html", "", "export a tracked-flight recording to a self-contained offline HTML viewer")
	basemap := fs.String("basemap", "", "optional basemap for tracked-flight HTML export: openfreemap (requires --html; default offline)")
	gnssMonitor := fs.Bool("gnss-monitor", false, "recompute the experimental navigation-degradation monitor")
	speed := fs.Float64("speed", 1, "TUI playback speed multiplier; 1 is real time")
	themeFlag := fs.String("theme", "", "TUI theme name or auto (also AEROLATCH_THEME)")
	fs.Usage = func() {
		fmt.Fprint(errOut, "Usage: aerolatch replay FILE [--plain|--json|--tui|--summary|--html OUTPUT] [--basemap openfreemap] [--gnss-monitor] [--speed N]\nReplays a nearby or tracked-flight recording without network access.\n")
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
	htmlSet := false
	basemapSet := false
	speedSet := false
	themeSet := false
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "html":
			htmlSet = true
		case "basemap":
			basemapSet = true
		case "speed":
			speedSet = true
		case "theme":
			themeSet = true
		}
	})
	modes := 0
	for _, enabled := range []bool{*plain, *jsonOutput, *tui, *summary, htmlSet} {
		if enabled {
			modes++
		}
	}
	if modes > 1 {
		return errors.New("choose only one of --plain, --json, --tui, --summary, or --html")
	}
	if htmlSet && strings.TrimSpace(*htmlOutput) == "" {
		return errors.New("--html requires a file path")
	}
	if basemapSet {
		if !htmlSet {
			return errors.New("--basemap requires --html")
		}
		if *basemap != "openfreemap" {
			return errors.New("--basemap must be \"openfreemap\" (omit for offline HTML)")
		}
	}
	if !validSpeed(*speed) {
		return errors.New("--speed must be a finite number greater than zero")
	}
	if speedSet && !*tui {
		return errors.New("--speed is only valid with --tui")
	}
	if themeSet && !*tui {
		return errors.New("--theme requires --tui")
	}
	var theme dashboard.Theme
	var themeCatalog *dashboard.ThemeCatalog
	var themePersister dashboard.ThemePersister
	if *tui {
		var err error
		theme, themeCatalog, themePersister, err = resolveCLIThemeWithDiagnostics(*themeFlag, themeSet, errOut)
		if err != nil {
			return err
		}
		terminal, ok := out.(*os.File)
		if !ok || !term.IsTerminal(terminal.Fd()) || !term.IsTerminal(os.Stdin.Fd()) {
			return errors.New("--tui requires interactive terminal input and output")
		}
	}

	path := fs.Arg(0)
	schema, err := recording.DetectSchema(path)
	if err != nil {
		return err
	}
	switch schema {
	case recording.Schema:
		if htmlSet {
			return errors.New("--html requires a tracked-flight recording (aerolatch.track/v1); nearby recordings are not supported")
		}
		reader, err := recording.Open(path)
		if err != nil {
			return err
		}
		defer reader.Close()
		switch {
		case *summary:
			err = replaySummary(reader, out)
		case *tui:
			err = replayTUI(ctx, reader, out, *speed, *gnssMonitor, theme, themeCatalog, themePersister)
		case *jsonOutput:
			err = replayJSON(reader, out, *gnssMonitor)
		default:
			err = replayPlain(reader, out, *gnssMonitor)
		}
		for _, warning := range reader.Warnings() {
			fmt.Fprintf(errOut, "replay: warning: %s\n", warning)
		}
		return err
	case recording.TrackSchema:
		if *gnssMonitor {
			return errors.New("--gnss-monitor is only valid for nearby recordings")
		}
		reader, err := recording.OpenTrack(path)
		if err != nil {
			return err
		}
		defer reader.Close()
		switch {
		case htmlSet:
			err = replayTrackHTML(ctx, reader, *htmlOutput, *basemap)
		case *summary:
			err = replayTrackSummary(reader, out)
		case *tui:
			err = replayTrackTUI(ctx, reader, out, *speed, theme, themeCatalog, themePersister)
		case *jsonOutput:
			err = replayTrackJSON(reader, out)
		default:
			err = replayTrackPlain(reader, out)
		}
		for _, warning := range reader.Warnings() {
			fmt.Fprintf(errOut, "replay: warning: %s\n", warning)
		}
		return err
	default:
		return fmt.Errorf("unsupported recording schema %q; expected %q or %q", schema, recording.Schema, recording.TrackSchema)
	}
}

func validSpeed(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value > 0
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

func replayTrackPlain(reader *recording.TrackReader, out io.Writer) error {
	for {
		snapshot, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := render(out, snapshot); err != nil {
			return err
		}
	}
}

func replayTrackJSON(reader *recording.TrackReader, out io.Writer) error {
	encoder := json.NewEncoder(out)
	for {
		snapshot, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := encoder.Encode(snapshot); err != nil {
			return err
		}
	}
}

func replayTrackSummary(reader *recording.TrackReader, out io.Writer) error {
	header := reader.Header()
	statuses := make(map[string]int)
	tracking := make(map[string]int)
	landings := make(map[string]int)
	arrivals := make(map[string]int)
	distinct := make(map[string]struct{})
	snapshots, peak, observations, feedErrors := 0, 0, 0, 0
	var first, last time.Time
	for {
		snapshot, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if snapshots == 0 {
			first = snapshot.CheckedAt
		}
		snapshots++
		last = snapshot.CheckedAt
		statuses[snapshot.Status]++
		if snapshot.Error != "" {
			feedErrors++
		}
		current := len(snapshot.Aircraft) + len(snapshot.LastObserved)
		observations += current
		peak = max(peak, current)
		for _, aircraft := range snapshot.Aircraft {
			distinct[aircraft.Hex] = struct{}{}
		}
		for _, aircraft := range snapshot.LastObserved {
			distinct[aircraft.Hex] = struct{}{}
		}
		if snapshot.Tracking != nil {
			tracking[snapshot.Tracking.FlightState]++
		}
		if snapshot.LandingEstimate != nil {
			landings[snapshot.LandingEstimate.Status]++
		}
		if snapshot.Arrival != nil {
			arrivals[snapshot.Arrival.Status]++
		}
	}
	fmt.Fprintln(out, "Replay summary")
	fmt.Fprintf(out, "Schema: %s\n", header.Schema)
	fmt.Fprintf(out, "Created: %s\n", header.CreatedAt.Format(time.RFC3339))
	if header.AppVersion != "" {
		fmt.Fprintf(out, "Recorded by: aerolatch %s\n", header.AppVersion)
	}
	fmt.Fprintf(out, "Provider: %s\n", header.Provider)
	fmt.Fprintf(out, "Query: %s\n", header.Query)
	if header.Callsign != "" {
		fmt.Fprintf(out, "Callsign: %s\n", header.Callsign)
	}
	if header.Lookup != nil {
		fmt.Fprintf(out, "Lookup: %s %s\n", header.Lookup.Kind, header.Lookup.Value)
	}
	fmt.Fprintf(out, "Interval: %s\n", header.Interval)
	fmt.Fprintf(out, "Snapshots: %d\n", snapshots)
	duration := time.Duration(0)
	if snapshots > 1 {
		duration = last.Sub(first)
	}
	fmt.Fprintf(out, "Recorded duration: %s\n", duration.Round(time.Second))
	fmt.Fprintf(out, "Status: %s\n", formatCounts(statuses))
	fmt.Fprintf(out, "Feed errors: %d\n", feedErrors)
	fmt.Fprintf(out, "Aircraft: %d distinct · peak %d · %d observations\n", len(distinct), peak, observations)
	fmt.Fprintf(out, "Tracking states: %s\n", formatCounts(tracking))
	fmt.Fprintf(out, "Landing estimates: %s\n", formatCounts(landings))
	fmt.Fprintf(out, "Arrival assessments: %s\n", formatCounts(arrivals))
	complete := "no"
	if reader.Complete() {
		complete = "yes"
	}
	fmt.Fprintf(out, "Recording complete: %s\n", complete)
	return nil
}

func replayTrackTUI(ctx context.Context, reader *recording.TrackReader, out io.Writer, speed float64, theme dashboard.Theme, catalog *dashboard.ThemeCatalog, persister dashboard.ThemePersister) error {
	if !validSpeed(speed) {
		return errors.New("--speed must be a finite number greater than zero")
	}
	first, err := reader.Next()
	if err != nil {
		return err
	}
	initial := flight.Snapshot{Query: reader.Header().Query, Callsign: reader.Header().Callsign, Source: reader.Header().Provider, Status: "connecting"}
	scan := func(ctx context.Context, emit func(flight.Snapshot) error) error {
		emitAtWallTime := func(snapshot flight.Snapshot) error {
			shiftTrackToNow(&snapshot, time.Now().UTC())
			return emit(snapshot)
		}
		if err := emitAtWallTime(first); err != nil {
			return err
		}
		previous := first.CheckedAt
		for {
			snapshot, err := reader.Next()
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return err
			}
			if !previous.IsZero() && !snapshot.CheckedAt.IsZero() {
				if gap := snapshot.CheckedAt.Sub(previous); gap > 0 {
					if err := waitReplay(ctx, time.Duration(float64(gap)/speed)); err != nil {
						return err
					}
				}
			}
			previous = snapshot.CheckedAt
			if err := emitAtWallTime(snapshot); err != nil {
				return err
			}
		}
	}
	return dashboard.RunReplayWithOptions(ctx, os.Stdin, out, initial, reader.Interval(), scan, dashboard.ReplayOptions{Theme: theme, Catalog: catalog, ThemePersister: persister})
}

func replayTUI(ctx context.Context, reader *recording.Reader, out io.Writer, speed float64, monitorEnabled bool, theme dashboard.Theme, catalog *dashboard.ThemeCatalog, persister dashboard.ThemePersister) error {
	first, err := reader.Next()
	if err != nil {
		return err
	}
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
		emitAtWallTime := func(snapshot flight.NearbySnapshot) error {
			// Compute monitor state on recorded times, then shift the result
			// with the display snapshot so TUI ages align with wall time.
			if monitorEnabled {
				snapshot = observeSnapshot(&monitor, snapshot)
			}
			shiftNearbyToNow(&snapshot, time.Now().UTC())
			return emit(snapshot)
		}
		if err := emitAtWallTime(first); err != nil {
			return err
		}
		previous := first.CheckedAt
		for {
			snapshot, err := reader.Next()
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return err
			}
			if !previous.IsZero() && !snapshot.CheckedAt.IsZero() {
				if gap := snapshot.CheckedAt.Sub(previous); gap > 0 {
					if err := waitReplay(ctx, time.Duration(float64(gap)/speed)); err != nil {
						return err
					}
				}
			}
			previous = snapshot.CheckedAt
			if err := emitAtWallTime(snapshot); err != nil {
				return err
			}
		}
	}
	return dashboard.BrowseWithOptions(ctx, os.Stdin, out, initial, interval, scan, nil, dashboard.BrowseOptions{Theme: theme, Catalog: catalog, ThemePersister: persister})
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

// shiftNearbyToNow anchors a nearby snapshot's recorded timeline to wall time
// so TUI ages stay aligned with tick updates at any playback speed.
func shiftNearbyToNow(s *flight.NearbySnapshot, now time.Time) {
	if s.CheckedAt.IsZero() {
		return
	}
	shiftNearby(s, now.UTC().Sub(s.CheckedAt))
}

// shiftTrackToNow anchors a track snapshot's recorded timeline to wall time so
// TUI ages stay aligned with tick updates at any playback speed.
func shiftTrackToNow(s *flight.Snapshot, now time.Time) {
	if s.CheckedAt.IsZero() {
		return
	}
	shiftTrackSnapshot(s, now.UTC().Sub(s.CheckedAt))
}

func shiftNearby(s *flight.NearbySnapshot, delta time.Duration) {
	shiftTime(&s.CheckedAt, delta)
	shiftTime(s.LastSeenAt, delta)
	shiftTime(s.RetryAt, delta)
	for i := range s.Aircraft {
		shiftAircraft(&s.Aircraft[i].Aircraft, delta)
	}
	for i := range s.LastObserved {
		shiftAircraft(&s.LastObserved[i].Aircraft, delta)
	}
	if a := s.Interference; a != nil {
		shiftTime(&a.WindowFrom, delta)
		shiftTime(&a.WindowTo, delta)
		shiftTime(a.ValidUntil, delta)
		for i := range a.Evidence {
			shiftTime(&a.Evidence[i].FirstFix, delta)
			shiftTime(&a.Evidence[i].LastFix, delta)
		}
	}
}

func shiftTrackSnapshot(s *flight.Snapshot, delta time.Duration) {
	shiftTime(&s.CheckedAt, delta)
	shiftTime(s.LastSeenAt, delta)
	shiftTime(s.RetryAt, delta)
	for i := range s.Aircraft {
		shiftAircraft(&s.Aircraft[i], delta)
	}
	for i := range s.LastObserved {
		shiftAircraft(&s.LastObserved[i], delta)
	}
	if estimate := s.LandingEstimate; estimate != nil {
		shiftTime(estimate.TouchdownAt, delta)
		shiftTime(estimate.BasedOnPositionAt, delta)
	}
	if arrival := s.Arrival; arrival != nil {
		shiftTime(arrival.LastAirborneAt, delta)
		shiftTime(arrival.FirstSurfaceAt, delta)
		shiftTime(arrival.LastSurfaceAt, delta)
		shiftTime(arrival.CorroboratedAt, delta)
		shiftTime(arrival.LastObservedAt, delta)
		shiftTime(arrival.MissingSince, delta)
		shiftTime(arrival.AssessedAt, delta)
		if approach := arrival.Approach; approach != nil {
			shiftTime(&approach.StartedAt, delta)
			shiftTime(&approach.LastPositionAt, delta)
		}
	}
	if tracking := s.Tracking; tracking != nil {
		shiftTime(tracking.LockedAt, delta)
	}
	if report := s.AirportReport; report != nil {
		shiftTime(&report.NextCheckAt, delta)
		if scheduled := report.Flight; scheduled != nil {
			shiftTime(scheduled.DepartureDate, delta)
			shiftFlightTimes(&scheduled.Departure, delta)
			shiftFlightTimes(&scheduled.Arrival, delta)
			shiftTime(&scheduled.FetchedAt, delta)
			shiftTime(scheduled.DataUpdatedAt, delta)
		}
	}
	if inspection := s.Inspection; inspection != nil {
		shiftTime(&inspection.UpdatedAt, delta)
		shiftTime(inspection.CallsignObservedAt, delta)
		shiftTime(inspection.RequestStartedAt, delta)
		shiftTime(inspection.WaitUntil, delta)
	}
}

func shiftFlightTimes(times *flight.FlightTimes, delta time.Duration) {
	shiftTime(times.Scheduled, delta)
	shiftTime(times.Estimated, delta)
	shiftTime(times.Actual, delta)
}

func shiftAircraft(a *flight.Aircraft, delta time.Duration) {
	shiftTime(a.LastContact, delta)
	shiftTime(a.PositionUpdated, delta)
	if calculated := a.Calculated; calculated != nil {
		for _, measurement := range []*flight.CalculatedMeasurement{calculated.GroundSpeed, calculated.GroundTrack, calculated.VerticalRate} {
			if measurement == nil {
				continue
			}
			shiftTime(&measurement.WindowStart, delta)
			shiftTime(&measurement.WindowEnd, delta)
		}
	}
}

func shiftTime(at *time.Time, delta time.Duration) {
	if at != nil && !at.IsZero() {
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
