package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"aerolatch/internal/dashboard"
	"aerolatch/internal/flight"
	"aerolatch/internal/photo"
	"aerolatch/internal/provider"
	"aerolatch/internal/recording"
	"aerolatch/internal/schedule"
	"aerolatch/internal/tracker"

	"github.com/charmbracelet/x/term"
)

const usage = `Usage:
  aerolatch version
  aerolatch --version
  aerolatch track FLIGHT [--web|--no-open] [--no-cache|--refresh-airports] [options]
  aerolatch track --callsign CALLSIGN [--web|--no-open] [--no-cache|--refresh-airports] [options]
  aerolatch track --hex ICAO24 [--no-cache|--refresh-airports] [options]
  aerolatch track --registration REGISTRATION [--no-cache|--refresh-airports] [options]
  aerolatch departures AIRPORT [--date YYYY-MM-DD] [--json]
  aerolatch arrivals AIRPORT [--date YYYY-MM-DD] [--json]
  aerolatch nearby --city CITY [--country CODE] [--radius NM] [--tui] [--photo] [--gnss-monitor] [--record FILE] [--no-cache|--refresh-airports]
  aerolatch nearby --lat LAT --lon LON [--radius NM] [--once] [--json] [--photo] [--gnss-monitor] [--record FILE] [--no-cache|--refresh-airports]
  aerolatch replay FILE [--plain|--json|--tui|--summary|--html OUTPUT] [--basemap openfreemap] [--gnss-monitor] [--speed N]

Examples:
  aerolatch track D85373
  aerolatch track D85373 --once
  aerolatch track D85373 --interval 60s
  aerolatch track D85373 --once --json
  aerolatch track D85373 --record flight.ndjson
  aerolatch track D85373 --web
  aerolatch track D85373 --web --no-open --record flight.ndjson
  aerolatch track --callsign NSZ5373
  aerolatch track RYR9UJ --destination ALC
  aerolatch track RYR9UJ --destination ALC --provider adsb.fi
  aerolatch track NSZ4366 --provider adsb.fi --tui
  aerolatch track --hex 4aca87 --destination ARN --provider adsb.fi --tui
  aerolatch track --registration SE-RTG --provider adsb.fi --once
  aerolatch departures ARN --date 2026-10-21
  aerolatch track D84487 --origin ARN --date 2026-10-21 --tui
  aerolatch nearby --city Stockholm --country SE --radius 25 --tui
  aerolatch nearby --city Stockholm --country SE --tui --photo
  aerolatch nearby --city Stockholm --country SE --record stockholm.ndjson
  aerolatch replay stockholm.ndjson --summary
  aerolatch replay flight.ndjson --tui --speed 10
  aerolatch replay flight.ndjson --html flight.html
  aerolatch replay flight.ndjson --html flight.html --basemap openfreemap

Live browser view: --web serves a loopback-only capability page, leaves stdout
empty, prints "Live browser view: URL" once on stderr, and opens the default
browser unless --no-open is supplied. It works without a TTY and is incompatible
with --tui, --json and --once. --record works with --web and records every
displayed snapshot independently of live history truncation. Sharing the URL or
token grants live access while the command runs; optional OpenFreeMap basemap
tile requests are opt-in and external.

Aircraft photo: --photo is opt-in for live Track --tui and for Nearby
selected-aircraft detail (--tui), looking up an in-memory Airport-Data.com
thumbnail using the selected registration or mode-s hex. The nearby list itself
never requests or displays photos. It is not used by plain, JSON, replay, or web
modes.

Free live data: adsbdb, ADSB.lol or ADSB.fi. Optional provider key: ADSB_LOL_API_KEY.
Optional airport data: SWEDAVIA_API_KEY.
Airport metadata: OurAirports lookups use a 24-hour per-user cache; --no-cache
bypasses it for one invocation and --refresh-airports revalidates it (cannot be
combined).
Route mappings are reference data; codeshares and operational callsigns may differ.
No live match does not confirm landing or cancellation.
`

var identifier = regexp.MustCompile(`^[A-Z0-9]{2,8}$`)
var airportCode = regexp.MustCompile(`^[A-Z]{3,4}$`)

func Run(ctx context.Context, args []string, out, errOut io.Writer) (err error) {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		_, err := fmt.Fprint(out, usage)
		return err
	}
	if args[0] == "version" || args[0] == "--version" {
		if len(args) > 1 {
			return errors.New("version accepts no arguments")
		}
		_, err := fmt.Fprintf(out, "aerolatch %s\n", recording.AppVersion())
		return err
	}
	if args[0] != "track" {
		if args[0] == "nearby" {
			return nearbyCommand(ctx, args[1:], out, errOut)
		}
		if args[0] == "replay" {
			return replayCommand(ctx, args[1:], out, errOut)
		}
		if args[0] == "departures" || args[0] == "arrivals" {
			return boardCommand(ctx, args, out, errOut)
		}
		return fmt.Errorf("unknown command %q; use 'aerolatch --help'", args[0])
	}
	fs := flag.NewFlagSet("track", flag.ContinueOnError)
	fs.SetOutput(errOut)
	interval := fs.Duration("interval", 30*time.Second, "delay between updates (minimum 5s)")
	timeout := fs.Duration("timeout", 15*time.Second, "timeout for each HTTP request")
	once := fs.Bool("once", false, "print one result and exit")
	jsonOutput := fs.Bool("json", false, "emit newline-delimited JSON snapshots")
	tui := fs.Bool("tui", false, "show the interactive radar-style terminal dashboard")
	web := fs.Bool("web", false, "serve a loopback-only live browser view and print its capability URL to stderr")
	photoFlag := fs.Bool("photo", false, "show aircraft photo in live Track TUI (requires --tui; Airport-Data.com)")
	noOpen := fs.Bool("no-open", false, "do not open the live browser view automatically (requires --web)")
	callsignFlag := fs.String("callsign", "", "track an operational callsign directly, skipping flight lookup")
	hexFlag := fs.String("hex", "", "track a six-digit ICAO hex address directly, skipping flight lookup")
	registrationFlag := fs.String("registration", "", "track an aircraft registration directly, skipping flight lookup")
	destinationFlag := fs.String("destination", "", "override destination with an IATA/ICAO airport code (OurAirports lookup)")
	noCache := fs.Bool("no-cache", false, "bypass the persistent OurAirports cache for this invocation")
	refreshAirports := fs.Bool("refresh-airports", false, "ignore fresh cached OurAirports data and revalidate the cache")
	providerFlag := fs.String("provider", "adsb.lol", "live-data provider: adsb.lol or adsb.fi")
	originFlag := fs.String("origin", "", "explicit origin IATA/ICAO code; discovers a Swedavia departure board")
	dateFlag := fs.String("date", "", "dated Swedavia flight selection, YYYY-MM-DD in Swedish airport local time")
	swedaviaFlag := fs.String("swedavia", "auto", "airport enrichment: auto or off (requires SWEDAVIA_API_KEY)")
	recordPath := fs.String("record", "", "write tracked snapshots to a new NDJSON recording file")
	themeFlag := fs.String("theme", "", "TUI theme name or auto (also AEROLATCH_THEME)")
	fs.Usage = func() {
		fmt.Fprint(errOut, usage+"\nOptions:\n")
		fs.PrintDefaults()
	}
	flags := append([]string(nil), args[1:]...)
	// Standard flag parsing stops at a positional argument; support the natural
	// 'track D85373 --once' form as well as flags before the flight number.
	if len(flags) > 0 && !strings.HasPrefix(flags[0], "-") {
		flags = append(flags[1:], flags[0])
	}
	if err := fs.Parse(flags); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if *web && (*tui || *jsonOutput || *once) {
		return errors.New("--web requires continuous tracking; it cannot be combined with --tui, --json, or --once")
	}
	if *noOpen && !*web {
		return errors.New("--no-open requires --web")
	}
	if *photoFlag && !*tui {
		return errors.New("--photo requires --tui")
	}
	if *tui && (*jsonOutput || *once) {
		return errors.New("--tui requires continuous interactive tracking; it cannot be combined with --json or --once")
	}
	if *interval < 5*time.Second || *interval > 24*time.Hour {
		return errors.New("--interval must be between 5s and 24h")
	}
	if *timeout <= 0 || *timeout > 5*time.Minute {
		return errors.New("--timeout must be greater than zero and at most 5m")
	}
	if *noCache && *refreshAirports {
		return errors.New("--no-cache and --refresh-airports cannot be combined")
	}
	modes := 0
	var kind flight.TargetKind
	var value string
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) {
		set[f.Name] = true
		switch f.Name {
		case "callsign":
			modes++
			kind, value = flight.ByCallsign, *callsignFlag
		case "hex":
			modes++
			kind, value = flight.ByHex, *hexFlag
		case "registration":
			modes++
			kind, value = flight.ByRegistration, *registrationFlag
		}
	})
	if modes > 1 {
		return errors.New("supply only one of --callsign, --hex, or --registration")
	}
	resolveFlight := modes == 0
	var query, callsign string
	var target flight.Target
	if !resolveFlight {
		if fs.NArg() != 0 {
			return errors.New("supply either a flight number or one direct lookup flag (--callsign, --hex, --registration), not both")
		}
		var err error
		target, err = flight.NewTarget(kind, value)
		if err != nil {
			return fmt.Errorf("--%s: %w", kind, err)
		}
		query = target.Value
		if kind == flight.ByCallsign {
			callsign = target.Value
		}
	} else {
		if fs.NArg() != 1 {
			return errors.New("supply one flight number, e.g. 'aerolatch track D85373'; use --help for options")
		}
		query = normalize(fs.Arg(0))
	}
	if resolveFlight && !identifier.MatchString(query) {
		return errors.New("flight number or callsign must contain 2–8 letters and digits (spaces are ignored)")
	}
	var theme dashboard.Theme
	var themeCatalog *dashboard.ThemeCatalog
	var themePersister dashboard.ThemePersister
	if set["theme"] && !*tui {
		return errors.New("--theme requires --tui")
	}
	if *tui {
		var err error
		theme, themeCatalog, themePersister, err = resolveCLIThemeWithDiagnostics(*themeFlag, set["theme"], errOut)
		if err != nil {
			return err
		}
	}
	if *swedaviaFlag != "auto" && *swedaviaFlag != "off" {
		return errors.New("--swedavia must be auto or off")
	}
	if set["record"] && strings.TrimSpace(*recordPath) == "" {
		return errors.New("--record requires a file path")
	}
	if *dateFlag != "" {
		if _, err := provider.SwedaviaDate(*dateFlag, time.Now()); err != nil {
			return err
		}
		if *swedaviaFlag == "off" || strings.TrimSpace(os.Getenv("SWEDAVIA_API_KEY")) == "" {
			return errors.New("dated tracking requires SWEDAVIA_API_KEY and --swedavia auto")
		}
		if kind == flight.ByHex {
			return errors.New("for --date, select a flight number, callsign or registration; --hex follows a physical aircraft without dated flight selection")
		}
	}
	originCode := normalize(*originFlag)
	if *originFlag != "" && !airportCode.MatchString(originCode) {
		return errors.New("--origin must be an IATA or ICAO airport code")
	}
	destinationCode := normalize(*destinationFlag)
	if *destinationFlag != "" && !airportCode.MatchString(destinationCode) {
		return errors.New("--destination must be a 3-letter IATA or 4-letter ICAO airport code")
	}
	client := &http.Client{Timeout: *timeout}
	live, err := newLiveProvider(*providerFlag, client)
	if err != nil {
		return err
	}
	if *tui {
		terminal, ok := out.(interface{ Fd() uintptr })
		if !ok || !term.IsTerminal(terminal.Fd()) || !term.IsTerminal(os.Stdin.Fd()) {
			return errors.New("--tui requires interactive terminal input and output; use plain output or --json for pipes")
		}
	}
	airports := newAirportLookup(client, *noCache, *refreshAirports, errOut)
	var destination *flight.Airport
	if destinationCode != "" {
		var err error
		destination, err = airports.Lookup(ctx, destinationCode)
		if err != nil {
			return fmt.Errorf("resolve destination %s: %w", destinationCode, err)
		}
	}
	var route *flight.Route
	routeSource := "adsbdb"
	var watcher *schedule.Watcher
	if key := strings.TrimSpace(os.Getenv("SWEDAVIA_API_KEY")); key != "" && *swedaviaFlag == "auto" {
		watcher = &schedule.Watcher{Client: provider.NewSwedavia(client, key), Query: query, Target: target, Date: *dateFlag, ExplicitDate: *dateFlag != "", OriginHint: originCode, DestinationHint: destinationCode, DestinationOverride: destination,
			ResolveAirport: func(ctx context.Context, code string) (*flight.Airport, error) {
				return airports.Lookup(ctx, code)
			}}
	}
	var initialSchedule flight.ScheduleUpdate
	if watcher != nil && watcher.HasContext(time.Now()) {
		initialSchedule = watcher.Update(ctx, time.Now(), nil)
	}
	if initialSchedule.Report != nil && initialSchedule.Report.Match == "matched" && initialSchedule.Route != nil {
		route, routeSource = initialSchedule.Route, "Swedavia"
		if resolveFlight && initialSchedule.Target != nil {
			target = *initialSchedule.Target
			callsign = target.Value
		}
	}
	if resolveFlight && route == nil {
		var err error
		route, err = (provider.Resolver{Client: client, BaseURL: "https://api.adsbdb.com"}).Resolve(ctx, query)
		if err != nil {
			if watcher == nil || !watcher.HasContext(time.Now()) || *dateFlag == "" {
				return fmt.Errorf("resolve %s: %w", query, err)
			}
		} else {
			callsign = route.Callsign
			target, err = flight.NewTarget(flight.ByCallsign, callsign)
			if err != nil {
				return fmt.Errorf("resolve %s: invalid operational callsign: %w", query, err)
			}
		}
	}
	if watcher != nil {
		watcher.Reference = route
		if !watcher.HasContext(time.Now()) {
			if *dateFlag != "" {
				return errors.New("dated tracking needs a Swedavia origin/destination; supply --origin ARN or --destination ARN")
			}
			watcher = nil
		}
	}
	options := tracker.Options{Query: query, Callsign: callsign, Target: target, Route: route, RouteSource: routeSource, Destination: destination, Interval: *interval, Once: *once, Dated: *dateFlag != ""}
	if watcher != nil {
		options.Schedule = watcher
	}
	// Bind the live server before recording or browser side effects so a
	// listener failure leaves no recording file, opener call or tracker poll.
	var webServer liveBrowserServer
	if *web {
		initial := trackInitialSnapshot(initialSchedule.Report, query, callsign, target, route, routeSource, destination, live.Name())
		webServer, err = newTrackLiveServer(trackLiveWebOptions(query, callsign, live.Name(), *interval, *timeout, initial))
		if err != nil {
			return fmt.Errorf("start live browser view: %w", err)
		}
		defer func() {
			if closeErr := webServer.Close(); err == nil && closeErr != nil {
				err = closeErr
			}
		}()
	}
	var recorder *recording.TrackWriter
	if set["record"] {
		recorder, err = recording.CreateTrack(*recordPath, trackRecordingMetadata(live.Name(), *interval, query, callsign, target))
		if err != nil {
			return err
		}
		defer func() {
			err = finishRecordingExit(err, recorder.Close, recorder.CloseIncomplete)
		}()
	}
	interactiveRecorder := newTrackTUIInteractiveRecorder(*tui, set["record"], trackRecordingMetadata(live.Name(), *interval, query, callsign, target))
	recordEmit := func(emit func(flight.Snapshot) error) func(flight.Snapshot) error {
		if recorder == nil {
			return emit
		}
		return func(snapshot flight.Snapshot) error {
			if err := recorder.Write(snapshot); err != nil {
				return err
			}
			return emit(snapshot)
		}
	}
	if *web {
		var liveRecorder liveSnapshotRecorder
		if recorder != nil {
			liveRecorder = recorder
		}
		var opener liveBrowserOpener
		if !*noOpen {
			opener = openTrackLiveBrowser
		}
		return runTrackWeb(ctx, errOut, webServer, liveRecorder, opener, func(ctx context.Context, emit func(flight.Snapshot) error) error {
			return tracker.Run(ctx, live, options, emit)
		})
	}
	if *tui {
		initial := trackInitialSnapshot(initialSchedule.Report, query, callsign, target, route, routeSource, destination, live.Name())
		webController := newLiveWebController(ctx, trackLiveWebOptions(query, callsign, live.Name(), *interval, *timeout, initial))
		defer webController.Close()
		var record func(flight.Snapshot) error
		if recorder != nil {
			record = recorder.Write
		}
		track := func(ctx context.Context, emit func(flight.Snapshot) error) error {
			return tracker.Run(ctx, live, options, trackTUIWebEmit(record, webController.Publish, emit))
		}
		var photoLoader dashboard.PhotoLoader
		if *photoFlag {
			photoLoader = photo.NewClient(client)
		}
		return runTrackTUIWithWebThemePhoto(ctx, os.Stdin, out, initial, *interval, interactiveRecorder, webController, track, theme, themeCatalog, themePersister, photoLoader)
	}
	var emit func(flight.Snapshot) error
	if *jsonOutput {
		encoder := json.NewEncoder(out)
		emit = func(s flight.Snapshot) error { return encoder.Encode(s) }
	} else {
		emit = func(s flight.Snapshot) error { return render(out, s) }
	}
	return tracker.Run(ctx, live, options, recordEmit(emit))
}

func normalize(value string) string {
	return strings.ToUpper(strings.Join(strings.Fields(value), ""))
}

func newLiveProvider(name string, client *http.Client) (provider.Live, error) {
	var options []provider.LiveOption
	if strings.EqualFold(strings.TrimSpace(name), "adsb.lol") {
		if key := strings.TrimSpace(os.Getenv("ADSB_LOL_API_KEY")); key != "" {
			options = append(options, provider.WithLiveAPIKey(key))
		}
	}
	return provider.NewLive(name, client, options...)
}

// trackTUIWebEmit orders explicit --record writes before live web publication
// and dashboard rendering; recording errors stop tracking before publishing.
func trackTUIWebEmit(record func(flight.Snapshot) error, publish func(flight.Snapshot), emit func(flight.Snapshot) error) func(flight.Snapshot) error {
	return func(snapshot flight.Snapshot) error {
		if record != nil {
			if err := record(snapshot); err != nil {
				return err
			}
		}
		if publish != nil {
			publish(snapshot)
		}
		return emit(snapshot)
	}
}

// trackInitialSnapshot builds the same initial connecting frame for TUI and
// live-browser sessions.
func trackInitialSnapshot(report *flight.AirportReport, query, callsign string, target flight.Target, route *flight.Route, routeSource string, destination *flight.Airport, source string) flight.Snapshot {
	initial := flight.Snapshot{Query: query, Callsign: callsign, Route: route, Source: source}
	initial.RouteSource, initial.AirportReport = routeSource, report
	initial.Tracking = &flight.TrackingInfo{Lookup: target, FlightState: "tracking"}
	if target.Kind == flight.ByHex {
		initial.Tracking.LockedHex = target.Value
	}
	if destination != nil {
		initial.Destination = &flight.Destination{Airport: *destination, Source: "user_override", DataSource: "OurAirports"}
	} else if route != nil {
		initial.Destination = &flight.Destination{Airport: route.Destination, Source: "adsbdb", DataSource: "adsbdb"}
	}
	return initial
}
