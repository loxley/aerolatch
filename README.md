# Aerolatch

[![CI](https://github.com/loxley/aerolatch/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/loxley/aerolatch/actions/workflows/ci.yml)
[![CodeQL](https://github.com/loxley/aerolatch/actions/workflows/codeql.yml/badge.svg?branch=main)](https://github.com/loxley/aerolatch/actions/workflows/codeql.yml)
[![Coverage baseline](https://img.shields.io/badge/dynamic/json?url=https%3A%2F%2Fraw.githubusercontent.com%2Floxley%2Faerolatch%2Fmain%2F.github%2Fcoverage-baseline.json&query=$.measured_percent&label=coverage%20baseline&suffix=%25&color=brightgreen)](https://github.com/loxley/aerolatch/blob/main/.github/coverage-baseline.json)
[![Release](https://img.shields.io/github/v/release/loxley/aerolatch)](https://github.com/loxley/aerolatch/releases)
[![Go version](https://img.shields.io/github/go-mod/go-version/loxley/aerolatch)](https://github.com/loxley/aerolatch/blob/main/go.mod)
[![License: Apache-2.0](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)

A small Go CLI for tracking a live flight by passenger flight number, callsign,
aircraft hex address, or registration. Uses free public APIs; live tracking
works without an API key. An optional ADSB.lol key is sent only to ADSB.lol, and
optional Swedavia airport schedules and reported status use a free subscription
key.

![Aerolatch terminal dashboard showing live flight tracking](aerolatch-tui.png)

![Aerolatch nearby-aircraft dashboard showing aircraft sorted by distance](aerolatch-nearby-tui.png)

| Track Map view (`m`) — regional | Track Map view (`m`) — transatlantic |
| --- | --- |
| ![Aerolatch Track Map showing a regional reference route, coastline, and aircraft position](aerolatch-track-map.png) | ![Aerolatch Track Map showing a transatlantic JFK to LHR reference route and aircraft position](aerolatch-track-map-long-haul.png) |

| Nearby Map view (`m`) — Malmö, 50 nm | Nearby Map view (`m`) — Europe, 150 nm |
| --- | --- |
| ![Aerolatch nearby-aircraft map for Malmö at 50 nm with selected-aircraft detail](aerolatch-nearby-map.png) | ![Aerolatch nearby-aircraft map for Europe at 150 nm with selected-aircraft detail](aerolatch-nearby-map-europe.png) |

*Screenshots use demonstration and replay data.*

## Download

Download a prebuilt archive from [GitHub Releases](https://github.com/loxley/aerolatch/releases).
Releases provide Linux, macOS (`darwin`), and Windows binaries for `amd64` (Intel/AMD)
and `arm64` (including Apple Silicon). Extract the archive and put `aerolatch`
(`aerolatch.exe` on Windows) in a directory on your `PATH`.

Each release includes `checksums.txt` with SHA-256 hashes. To verify a downloaded
archive on Linux, place it next to `checksums.txt` and run:

```sh
sha256sum --check --ignore-missing checksums.txt
```

On macOS, use `shasum -a 256 ARCHIVE`; on Windows, use
`Get-FileHash ARCHIVE -Algorithm SHA256` in PowerShell, and compare the hash with
the matching entry in `checksums.txt`. Each release archive also includes
`LICENSE`, `NOTICE`, and `THIRD_PARTY_NOTICES.md`.

## Build

Requires Go 1.26.12 or newer. The approved minimum is an exact stable patch
version in the target branch's `go.mod`; toolchain directives are not permitted.
Use a supported, patched Go toolchain; see
[release and toolchain policy](docs/releases.md). The dashboard uses Bubble Tea
v2 and Lip Gloss v2; Go downloads the pinned dependencies on the first build.

```sh
go build -o aerolatch .
./aerolatch --help
```

Alternatively, run directly with `go run . track D85373` or install with
`go install .` (installs `aerolatch`; ensure your Go binary directory is on `PATH`).

## Usage

```sh
# Print the resolved CLI version as "aerolatch <version>".
./aerolatch version
./aerolatch --version

# Resolve the flight number and poll every 30 seconds; Ctrl+C stops tracking.
./aerolatch track D85373

# Print one snapshot and exit.
./aerolatch track D85373 --once

# Poll every minute.
./aerolatch track D85373 --interval 60s

# Machine-readable output: one JSON object per poll, including errors/gaps.
./aerolatch track D85373 --once --json
./aerolatch track D85373 --json

# Skip the flight-number lookup when the operational callsign is known.
./aerolatch track --callsign NSZ5373

# Follow a specific aircraft directly by ICAO hex address or registration.
./aerolatch track --hex 4aca87 --provider adsb.fi
./aerolatch track --registration SE-RTG --provider adsb.lol --once

# Direct aircraft tracking with destination-dependent estimates and dashboard.
./aerolatch track --hex 4aca87 --destination ARN --provider adsb.fi --tui

# Set the timeout for each API request.
./aerolatch track D85373 --timeout 20s

# Correct an outdated reference destination using an IATA or ICAO airport code.
./aerolatch track RYR9UJ --destination ALC
./aerolatch track --callsign RYR9UJ --destination LEAL

# Select the live-position provider (ADSB.lol is the default).
./aerolatch track RYR9UJ --destination ALC --provider adsb.lol
./aerolatch track RYR9UJ --destination ALC --provider adsb.fi
./aerolatch track --callsign RYR9UJ --provider adsb.fi --once --json

# Full-screen radar-style terminal dashboard.
./aerolatch track NSZ4366 --provider adsb.fi --tui
./aerolatch track --callsign RYR9UJ --destination ALC --provider adsb.fi --tui

# Optional TUI themes; --theme > AEROLATCH_THEME > saved config > auto; requires --tui.
./aerolatch track NSZ4366 --provider adsb.fi --tui --theme catppuccin-mocha
# Optional opt-in aircraft photo in live Track or Nearby detail (Airport-Data.com).
./aerolatch track NSZ4366 --provider adsb.fi --tui --photo
./aerolatch nearby --city Stockholm --country SE --tui --photo
AEROLATCH_THEME=tokyo-night ./aerolatch nearby --city Stockholm --country SE --tui
./aerolatch replay stockholm.ndjson --tui --theme solarized-light

# Loopback-only live browser view; capability URL is printed to stderr only.
./aerolatch track D85373 --web
./aerolatch track D85373 --web --no-open --record flight.ndjson

# Optional ADSB.lol API key (sent only to api.adsb.lol as x-api-key).
export ADSB_LOL_API_KEY='your-adsb-lol-api-key'
./aerolatch track D85373 --provider adsb.lol
./aerolatch nearby --lat 59.33 --lon 18.07 --provider adsb.lol --once

# Optional Swedavia airport boards and dated tracking (SWEDAVIA_API_KEY).
./aerolatch departures ARN --date 2026-10-21
./aerolatch arrivals ARN --date 2026-10-21 --json
./aerolatch track D84487 --origin ARN --date 2026-10-21 --tui

# Find nearby aircraft around a city or a precise coordinate reference point.
./aerolatch nearby --city Stockholm --country SE --radius 25 --tui
./aerolatch nearby --lat 59.33 --lon 18.07 --provider adsb.fi --once --json

# Opt in to the experimental cross-aircraft navigation-degradation monitor.
./aerolatch nearby --city Stockholm --country SE --tui --gnss-monitor

# Record nearby snapshots or a tracked flight locally, then replay offline.
./aerolatch nearby --city Stockholm --country SE --record stockholm.ndjson
./aerolatch replay stockholm.ndjson --summary
./aerolatch replay stockholm.ndjson --tui --speed 10
./aerolatch track D85373 --record flight.ndjson
./aerolatch replay flight.ndjson --summary
./aerolatch replay flight.ndjson --tui --speed 10
./aerolatch replay flight.ndjson --html flight.html
./aerolatch replay flight.ndjson --html flight-basemap.html --basemap openfreemap
```

Flight numbers are case-insensitive; whitespace is ignored (quote input such as
`"d8 5373"`). Flags may precede the flight number or follow it. Refresh intervals
range from 5 seconds to 24 hours; request timeouts must be positive and at most
5 minutes. Polls are sequential, with the interval measured after each response.

For example, adsbdb currently resolves `D85373` to `NSZ5373` with the reference
route Copenhagen Kastrup (`CPH`) → Alicante (`ALC`). That mapping does not imply
the flight is currently airborne.

### Swedavia schedules and reported airport status

When `SWEDAVIA_API_KEY` is configured, tracking automatically enriches flights
touching a Swedavia airport using dated flight records, operational callsigns,
aircraft assignments, reported statuses and times. Use `--origin`/`--destination`
to supply airport hints, or let the reference route discover coverage. Without a
key, live tracking continues normally. `--swedavia off` opts out.

`departures` and `arrivals` list a Swedish airport's local-calendar-day board;
`--date` on `track` selects a specific dated service and waits before acquiring its
aircraft. Airport-reported **LANDED/CANCELLED** is displayed separately from ADS-B
positions and inferred arrival. Deleted records are not treated as cancellations.

See [Swedavia setup, matching, dates, quotas and JSON fields](docs/swedavia.md).

### Nearby aircraft

Use `nearby` to list aircraft around a city or supplied coordinates, nearest first:

```sh
./aerolatch nearby --city Stockholm --country SE --tui
./aerolatch nearby --city Stockholm --country SE --tui --photo
./aerolatch nearby --city "Cambridge" --country GB --once
./aerolatch nearby --place-id 2673730 --radius 50 --once
./aerolatch nearby --lat 59.33 --lon 18.07 --radius 25 --provider adsb.fi --tui
```

City/postal-code searches use [Open-Meteo's GeoNames-based geocoding API](https://open-meteo.com/en/docs/geocoding-api).
The lookup happens once at startup. Ambiguous searches show an interactive location
picker; JSON and nonterminal commands instead list IDs to select with `--place-id`.
No geocoding API key is needed for non-commercial use.

The dashboard shows distance, compass bearing, altitude, ground speed, and
position age. Wide terminals use a master-detail layout with nearest-first,
two-line aircraft rows and a live selected-aircraft preview with 2×2 metric
cards; the selected row is marked with **▸** and a distinct full-row surface,
never colour alone, and the preview callsign uses the accent cyan tone. Medium
terminals show the list inline above a condensed selected-aircraft summary
(identity, ALT/GROUND, GS, distance, bearing, and fix age) so more aircraft rows
stay visible, while compact terminals use condensed rows and a compact preview
that still keep the same key facts readable. The header badge shows the fresh
aircraft count; the provider line keeps source and fetched age without repeating
that count, using a compact status/fetched fallback at the 38-column minimum.
Stopped sessions show **STOPPED** consistently in the badge, provider line, list
status, and retained-state placeholders, suppress misleading retry countdowns,
and keep the error reason plus **NOT CURRENT** non-selectable evidence. The list
shows its visible `rows X–Y/N` range when scrolling or paging. **GROUND** and
**unavailable** are shown honestly, and terminals smaller than 38×14 show a
resize prompt. Nearby, including the place picker, detail view, and help, shares
[`--theme` / `AEROLATCH_THEME` TUI themes](docs/themes.md) with Track; **T** opens
the live-preview theme picker in the nearby list and detail (not the place
picker), with Enter saving and Esc restoring. Layouts and content are unchanged,
and color capability, `NO_COLOR`, and terminal restoration behavior follow the
same rules.
Use **↑↓ / j k** to select an aircraft, **Enter** to track it by hex, and **Esc** to
return to a freshly polled nearby list. In the selected-aircraft detail view,
**`r`** starts/stops an independent `<hex>.ndjson` track recording in the current
working directory (shown as `REC <hex>.ndjson`); Esc closes it cleanly. The
nearby list itself does not use `r` for recording. `q` or Ctrl+C quits from
either screen and closes an active detail recording cleanly. In the detail
view, **`w`** launches a loopback live browser view for that selected tracking
session; the capability URL appears in the event log and the temporary server
closes when leaving detail, selecting a new aircraft, a fatal worker error, or
quitting. The nearby list itself never starts a live web session. Replay and
non-TUI modes have no `w` key.
The selected hex stays selected as rows reorder; if it disappears, explicitly
select another aircraft. Detail immediately retains the selected observation with
its original timestamp and resolves a callsign-based reference route in the
background. Last-known identity and reference data are labelled separately from
current broadcasts; a reference route is not a confirmed dated flight. Once its
destination is available, the shared tracker calculates distance, phase, rough
touchdown estimates, and arrival evidence exactly as in normal flight tracking.
With `SWEDAVIA_API_KEY` exported, selected flights involving a covered airport
also use the existing Swedavia dated-flight matching and reported status/times.
Airport checks run in the background and continue after ADS-B disappears. Use
`--swedavia off` to opt out; the nearby list itself never queries flight boards.

`--photo` is an explicit opt-in for Nearby detail (`--photo requires --tui`);
it is unavailable in replay and does nothing in plain, JSON, or live-web modes.
The nearby list itself never displays photographs, makes no Airport-Data.com
requests, and shows no image or caption even when `--photo` is enabled on a
supported wide terminal. After Enter opens the selected aircraft’s detail
view, the same rules as live Track apply: a real terminal protocol (Kitty,
Sixel, or iTerm2; never HalfBlocks), sufficient layout space, and a stable
registration or mode-s hex are required before one Airport-Data.com thumbnail
lookup is made; the caption beneath the image reads
`Photo: <photographer> · airport-data.com` (or `Unknown photographer`) and Help
includes the sanitized attribution and original photo page link. Image and
failure entries are cached in memory for up to eight identities across Nearby
and detail transitions within the same Nearby TUI session, so re-entering the
same aircraft reuses its cached result or failure while different aircraft
cache independently; separate CLI invocations do not share cache state.
Returning to the list removes the active image and caption, cancels and ignores
pending detail photo lookups, and restores the normal Nearby layout. Selecting
another aircraft never displays the previous aircraft’s photo, caption, or Help
link; late results from the previous detail session are ignored. See
[Aircraft photo](#aircraft-photo) for local usage commands and verification
status.

Defaults are a **25 nm radius** and **10-second polling**, configurable with
`--radius` (integer 1–250 nm) and `--interval` (5s–24h). Plain output, `--once`,
`--json`, `--timeout`, and both live providers are supported.

Add `--gnss-monitor` to opt in to an [experimental navigation-degradation
monitor](docs/measurements.md#experimental-nearby-gnss-monitor):

```sh
./aerolatch nearby --city Stockholm --country SE --tui --gnss-monitor
```

Press `?` in the nearby list for evidence. The monitor needs repeated reports
from several aircraft and does not establish jamming or spoofing.

Add `--record FILE` to save the displayed nearby snapshots to a new versioned
NDJSON file, then replay it locally:

```sh
./aerolatch nearby --city Stockholm --country SE --radius 40 --tui \
  --record stockholm.ndjson
./aerolatch replay stockholm.ndjson
./aerolatch replay stockholm.ndjson --json --gnss-monitor
./aerolatch replay stockholm.ndjson --tui --speed 10
```

`track ... --record FILE` saves the displayed tracked-flight snapshots in a
separate `aerolatch.track/v1` format, including route, tracking state, landing
estimates, arrival assessments, and airport reports. Replay preserves those
recorded values without recomputing ETA or arrival results. In a live `track
--tui` session without `--record`, press **`r`** to start/stop recording to
`<query>.ndjson` in the current working directory; the dashboard shows
`REC <filename>` while active, and an existing file fails cleanly without
overwrite. Interactive and `--record` recordings never run as two writers for
the same TUI session. Nearby detail `r` records its hex-track session separately
without changing an independent nearby-list `--record` file. See
[recording and replay](docs/recording.md) for interactive TUI recording rules,
mid-session seeding, close/error semantics, and limitations.

`replay` supports `--plain` (default), `--json`, `--tui`, and `--summary`
output for both formats, plus tracked-flight `--html OUTPUT` export to a
self-contained offline HTML viewer. The HTML viewer includes animated playback:
play/pause/restart controls, a timeline that pauses playback when scrubbed,
1×/2×/5×/10×/30× speeds, a progressive trail or complete-route toggle, optional
basemap camera follow, keyboard shortcuts (`Space`, `R`, `Home`, `End`,
arrow keys), an aircraft info panel with recorded UTC fix time and
interpolated/recorded state, and reduced-motion behavior. The timeline status
labels interpolated timeline values as playback/display time (UTC,
interpolated) and keeps the aircraft panel's recorded fix timestamp separate
and UTC. Global shortcuts are suppressed while focus is in form controls,
buttons, summaries, links, editable text, or focusable fix markers; Space/Enter
on a fix marker selects that fix. Playback starts paused at the first fix,
interpolates only within continuous recorded segments, hides the marker during
gaps, remains monotonic across non-positive timestamp deltas, and uses
antimeridian shortest-arc interpolation. Headings use recorded track, then
calculated ground track marked with `~`; missing headings use a neutral
marker. Only one of `--plain`, `--json`, `--tui`, `--summary`, or `--html` may
be used; any combination is rejected. `--html` is rejected for nearby recordings
and refuses to overwrite existing output. `--basemap` requires `--html` and
accepts only `openfreemap`; using `--html OUTPUT --basemap openfreemap` embeds
locally bundled MapLibre GL JS 5.24.2 assets for an opt-in OpenFreeMap basemap
that requests approved external tiles only after an explicit click and
discloses the IP address and viewed-area impact, while the default HTML export
stays offline and makes no external requests. `--tui` requires interactive
terminal stdin and stdout; `--speed` is valid only with `--tui`, defaults to
`1`, and must be a finite number greater than zero.
`--gnss-monitor` is nearby-only: nearby plain, JSON, and TUI replay recompute
the monitor from recorded observations only when it is supplied, nearby
`--summary` always computes it internally, and track replay has no monitor
recomputation. Replay itself performs no network access and never reads
`SWEDAVIA_API_KEY` or `ADSB_LOL_API_KEY`. Recordings refuse to overwrite
existing files. Ctrl+C closes
a recording cleanly; a fatal run error is marked incomplete. See
[recording and replay](docs/recording.md) for both formats, closure semantics,
time behaviour, privacy, and limitations.

Distances are horizontal distances from the selected **city reference point or
supplied coordinates**, not a detected device position. A city point may be far
from your actual location; proximity does not establish visibility or an overhead
pass. Only fresh valid positions are listed. Retained results during feed errors
are explicitly **NOT CURRENT** and cannot be selected for tracking.

See [nearby search, navigation, freshness, and JSON fields](docs/nearby.md).

### Aircraft identity and lookup modes

Supply one passenger flight number, or exactly one of these direct selectors:

| Selector | Lookup key | Example |
| --- | --- | --- |
| `--callsign` | Operational callsign, 2–8 letters/digits | `NSZ4366` |
| `--hex` | Six-digit ICAO transponder address, case-insensitive | `4aca87` |
| `--registration` | Aircraft registration, 2–12 letters/digits/internal hyphens | `SE-RTG` |

Direct selectors skip adsbdb flight/route resolution. Add `--destination` to supply
the airport for ETA and arrival inference. Hex addresses normalize to lowercase;
registrations normalize to uppercase while retaining hyphens.

For flight-number, callsign, and registration searches, the tracker **locks onto
the hex address** after receiving a unique match with a valid six-digit address
and a recent contact timestamp (or position timestamp when contact is missing).
Recent means at most 90 seconds old and no more than five seconds ahead of the
local clock. Ambiguous, stale, and non-ICAO-address observations do not acquire
a lock. Searches continue with the original key until acquisition.

Subsequent polls use the hex endpoint, even if the broadcast callsign disappears
or changes. This may preserve surface observations that a callsign query would
miss. During gaps and request failures the lock is retained; the tracker does not
switch back to the original callsign and accidentally acquire a different aircraft
using that callsign. A `--hex` invocation binds directly to the specified address.
Each poll still makes a single live-data request; `--once` does not issue an extra
hex request after initial acquisition.

Plain output distinguishes the **lookup key**, **locked hex**, and **broadcast
callsign**. A missing broadcast callsign stays unavailable rather than being
replaced with the original flight identifier. The dashboard shows the locked hex
and callsign-change events; ETA and trend histories follow the same aircraft
across callsign changes. The original reference route remains reference data.

#### Subsequent departures

A physical aircraft can operate multiple flights. With a selected destination,
the tracker watches for at least **ten minutes of corroborated surface activity**
within 3 nm of that airport, followed by a fresh airborne observation. Surface
fixes must be distinct, fresh, no more than 90 seconds apart, and at or below
80 kt when speed is available. Cached reports and long coverage gaps do not
establish the ground interval. A short ground interval or a go-around does not
trigger this next-leg guard, and a callsign change alone does not imply a new leg.

When triggered, the flight context becomes `subsequent_departure`. Aircraft
positions continue updating by the locked hex, while **previous-flight ETA and
arrival inference are disabled**. The dashboard and plain output explain that a
new session is needed for the next leg; the old reference destination is not
silently applied to the new departure. This is a heuristic, not a dated-flight
schedule lookup: incomplete ground coverage can prevent detection of a later leg.

### Live-data providers

Choose a live feed with `--provider adsb.lol` (default) or `--provider adsb.fi`.
Provider names are case-insensitive. The selection applies for the duration of
the command; restart with the other value to switch feeds. Failed requests retry
against the selected feed in continuous mode. Unknown provider names are rejected
before any network request.

| Provider | API base URL |
| --- | --- |
| `adsb.lol` | `https://api.adsb.lol` |
| `adsb.fi` | `https://opendata.adsb.fi/api` |

Both providers' public callsign, hex, and registration endpoints work without an
API key and provide compatible data for position tracking, touchdown estimates,
and likely-landed detection. ADSB.lol also accepts an optional API key. Set
`ADSB_LOL_API_KEY` (for example,
`export ADSB_LOL_API_KEY='your-adsb-lol-api-key'`) to send the trimmed key in
the `x-api-key` HTTP header on `track` and `nearby` requests to `api.adsb.lol`
only. The key is optional: unset or blank leaves requests unkeyed, and it is
never sent to ADSB.fi, adsbdb, Swedavia, geocoding, or other services, or
placed in URLs, JSON, logs, errors, or recordings. Keyed ADSB.lol requests do
not follow HTTP redirects, so redirect responses fail safely without forwarding
the key. `replay`, `--help`, and `--version` do not use it. Never commit or
share the key. Existing rate-limit handling is unchanged: shared or free
capacity can return HTTP 429, continuous mode backs off and honors `Retry-After`,
and `--once` does not retry.
Coverage and availability can differ. Flight-number resolution uses a matched
Swedavia record when available, otherwise adsbdb; airport geometry uses
OurAirports. Terminal attribution, JSON `source`, and live-feed errors identify
the selected provider.

ADSB.fi permits personal, non-commercial use, requires attribution with a link to
its home page, and limits public endpoints to one request per second. The CLI's
minimum five-second interval fits this per-process limit; multiple concurrent
instances share your connection's request budget. See the
[ADSB.fi API documentation and terms](https://github.com/adsbfi/opendata).

### Terminal output

Each poll appends a readable snapshot, suitable for both a terminal and log
redirection. Available details include the reference route, registration,
aircraft type, position, map link, barometric altitude (feet), ground speed
(knots), ground track (degrees clockwise from north), vertical rate (feet per
minute), and contact/position timestamps with their ages. Ground track is the
direction of travel, not necessarily the aircraft's nose heading.

Missing speed/track/vertical-rate fields can be recovered from recent observations
and are marked with `~`. Reported values, including zero, retain priority; raw JSON
fields remain unchanged. Unrecoverable values are `unavailable`, not zero. A surface report is
shown as `on ground`; this alone does not establish arrival at the destination.

### Calculated measurements

Speed and direction fallbacks use distinct fresh positions spanning 10–90 seconds;
vertical trend uses at least three barometric altitude samples over 30–90 seconds.
The ETA and approach estimator can use them, while surface-based landing
corroboration keeps using reported evidence. The processor resets continuity on
tracking gaps, identity changes and air/ground transitions, and rejects implausible
jumps. No extra API calls are made.

Dashboard values carry `~`; `SPD~` in the Ground Speed label marks calculated
speed points in the rendered sparkline, and `?` shows per-value calculation
windows and methods. JSON retains raw fields and adds a separate `calculated`
object. See [measurement rules and provenance](docs/measurements.md).

Tracking also displays [feed navigation integrity and provenance](docs/measurements.md#feed-navigation-integrity),
when available. Use `?` in the tracking dashboard or in a nearby aircraft’s
detail view to inspect all reported fields.

### Radar dashboard

Add **`--tui`** for an interactive, full-screen single-flight dashboard with a
compact left-aligned slate column on the dark terminal canvas, borderless
metric cards, cyan/green accents, and a deduplicated event timeline:

```text
 AEROLATCH / TRACK                                            ● LIVE

 NSZ4366  B38M · SE-RTG
 Norwegian Air Sweden AOC

 REFERENCE ROUTE
 VCE ────────────→ ARN   ·   adsbdb reference

   ALTITUDE                              GROUND SPEED
   300 ft                                125 kt
   ▁▂▃▄▅▆▇█                              ▁▂▃▄▅▆▇█

   VERTICAL RATE                         ROUGH TOUCHDOWN
   -640 ft/min                           ~21:11 UTC
   ↓ Descending                          ~2 min · 2.7 nm · straight line

 FIX 1s   CONTACT 1s   TRACK 10°
 POSITION 59.60828, 17.90298 · fix 21:09:30Z · hex 4aca87

 ARRIVAL Airborne · Phase: approach · Airport active

 RECENT EVENTS  ─────────────────────────────────────────────────────
 21:09:31  • Flight phase: approach
 21:09:31  • Feed: live

 ADSB.fi · https://adsb.fi · 21:09:31 UTC · fetched 0s ago · poll 30s
 [r] Record   [w] Web   [T] Theme   [?] Help   [q] Quit
```

When valid origin/destination airport coordinates and a valid selected-aircraft
position are available, the route line adds an estimated progress track and a
rounded `~NN%` indicator (for example
`HEL ━━━━━━●───── ARN ~56%  ·  adsbdb reference`). The progress track has no
trailing arrowhead; completed cells and the marker precede remaining cells. The
percentage is an approximate reduction in straight-line distance from the route
origin to the destination using the latest valid position, capped at `~99%`; it
is not actual flight-path completion, not a time-based estimate, and not landing
confirmation. Routes whose endpoint great-circle distance is at least 1 NM are
eligible (1 NM is inclusive; shorter, equal, or degenerate routes are omitted).
It never extrapolates between fixes, so the same snapshot gives the same value
across ticks. Missing/invalid coordinates, routes under 1 NM, or insufficient
width fall back to the static arrow (`origin ─...→ destination`); source-detail
text drops before airport codes or the progress indicator are truncated.
Retained or stale positions keep the existing freshness labels. This indicator
is TUI-only and is not added to JSON, snapshots, or recordings.

`--photo` is an explicit opt-in for the live Track TUI and for Nearby
selected-aircraft detail (`--photo requires --tui` on both commands); it is
unavailable in replay and does nothing in plain, JSON, or web modes. The Nearby
list itself never displays or requests photographs; the feature applies only
after Enter opens an aircraft’s detail view, using the same capability,
layout, identity, caching, cancellation, and attribution rules described in
[Nearby aircraft](#nearby-aircraft). When the selected aircraft has a stable
registration or mode-s hex, the terminal supports a real image protocol
(Kitty, Sixel, or iTerm2; never HalfBlocks), and the layout has room, Track (and
Nearby detail) looks up one thumbnail from Airport-Data.com using the selected
registration first and falling back to mode-s hex. Results and failures are
cached in memory for up to eight stable identities per session and are never
written to recordings or exports. The photo appears to the right of the metric
grid within the 78-column body cap plus a 2-cell gutter, with 24–38 cell image
width and at least 8 image rows when height permits; the caption immediately
beneath the image always reads `Photo: <photographer> · airport-data.com`
(falling back to `Unknown photographer`) and Help retains the sanitized
photographer credit and original Airport-Data.com photo page link. Loading,
failures, unsupported terminals, narrow/short or scrolled layouts,
Help/picker/replay transitions, identity changes, and exit omit the image.
Photo lookup never changes adsbdb route/aircraft behavior,
JSON/snapshot/recording schemas, or polling. See
[Aircraft photo](#aircraft-photo) for local usage commands and verification
status.

When the current airport report is a matched Swedavia flight, the header uses
the matched identity (`SAS409 · SK409  A20N · SE-ROO`),
`AIRPORT ROUTE · SWEDAVIA`, and up to three consecutive board-direction lines
directly below the route:

```text
 AIRPORT ROUTE · SWEDAVIA
 ARN ────────────→ CPH
 Scheduled 15:00 UTC
 Departed 14:59:53 UTC
 Departure terminal T5 · Gate E5
```

Arrival boards substitute `Arrived` and `Arrival terminal`. When Actual is
absent, the time line shows `Estimated HH:MM UTC`; Actual takes precedence when
both exist. Missing fields and terminal/gate components are omitted without
placeholders. Airport times use no `~` and stay separate from the rough
touchdown estimate. Full board evidence (including scheduled, estimated,
reported-actual times, and airline) remains under `?`. A matched flight's
airline overrides the reference route airline when present, falling back to the
route airline. Where the full ARRIVAL summary would overflow a narrow terminal,
a compact form keeps inferred status, phase, and airport-scoped status visible
(for example `ARRIVAL Airborne · Approach | Swedavia: ACTIVE`) with no ellipsis.
If that compact form still does not fit, optional `ARRIVAL` prefix and phase
wording are dropped before the inferred status, airport status, or stale `Last`
markers, using up to two width-safe compact lines at the minimum supported
width rather than truncating critical statuses.

The example is illustrative. The actual view adapts to terminal dimensions:

- **Hierarchy and column:** header and footer rows span the viewport width with
  one-cell outer margins, right-aligning the status badge to the viewport edge;
  the track body content column remains capped at a compact left-aligned width
  (about 78 columns) on wide terminals. Branding uses
  `AEROLATCH / TRACK`; the callsign/query is strongest with type and registration
  muted on the same line, airline below, and an uppercase route label above a
  bold airport-to-airport route. Provider, hex, and exact position/fix metadata
  move to low-contrast secondary metadata, footer attribution, and help.
- **Metrics:** borderless slate surfaces carry uniform backgrounds and padding
  across every row of the 2×2 Altitude, Ground Speed, Vertical Rate, and Rough
  Touchdown cards at 60 columns and taller terminals; compact borderless rows are
  used at 60×18 and narrow widths. Altitude and ground speed show gap-safe
  sparklines with a shared width; compact rows use aligned fixed label/value
  columns so both sparklines start and end together. Vertical rate shows trend
  direction; touchdown shows `~HH:MM UTC` or an honest fallback with distance
  and straight-line caption, adding live
  remaining minutes (for example `~2 min · 2.7 nm · straight line`) and dropping
  extended caption text to stay width-safe in condensed rows. Calculated
  values retain `~` markers and help notes; when the rendered speed sparkline
  includes calculated points, the Ground Speed label shows `SPD~ · ~ calc` in
  cards or `GROUND SPD~` in compact rows without shrinking the sparkline.
  Trends use up to 60 retained points and the latest points that fit the shared
  card or row content width, with a dot marking a missing value or coverage
  gap. Points are timestamp-distinct observations, not uniform time
  buckets; cached and out-of-order fixes do not extend a trend. Known zero and
  negative barometric altitude remain valid values.
- **Freshness and arrival:** an uppercase `FIX`/`CONTACT`/`TRACK` strip updates
  every second, with position/fix and navigation details as low-contrast
  secondary metadata. A compact `ARRIVAL` summary stays in the primary view and
  includes the current phase beside status when available (for example
  `ARRIVAL Airborne · Phase: approach · Airport active`), adapting airport,
  stale, and unknown states while omitting unavailable phase. A current matched
  Swedavia header shows board-direction scheduled/actual times and terminal/gate
  details; stale, unmatched, or incomplete reports do not. Stale, retained,
  possible/likely-landed, airport-reported, and outgoing/error details remain
  visible without competing with primary hierarchy. Retained
  observations are labeled **NOT CURRENT**, stale fixes **STALE**, multiple
  matches **AMBIGUOUS**, and a leading-ahead fix **CLOCK SKEW**. Provider errors
  remain prominent; full reasons, timestamps, and evidence stay under `?`.
- **Events:** acquisition, phase changes, tracking loss/recovery, feed errors,
  and arrival transitions. The latest 100 events are kept within the current
  session.
- **Replay:** recorded `--tui` playback uses a persistent **REPLAY** indicator
  instead of **LIVE**, keeps the final **STOPPED** frame, and never offers `w`.
- **Whitespace and safety:** blank lines separate major sections where height
  permits and collapse gracefully on short terminals; matched Swedavia airport
  details use three consecutive lines at tall heights and condense to one
  width-safe line on smaller terminals while prioritizing telemetry, freshness,
  arrival, and errors; page scrolling reaches any remaining content. Attribution
  and keyboard footer rows are anchored at the bottom, with body rows padded or
  truncated above them. Footer and help hints use bracketed Title Case chips
  such as `[r] Record`, `[r] Stop Recording`, `[w] Web`, `[T] Theme`,
  `[?] Help`, and `[q] Quit`, separated by three spaces with width-prioritized
  fallbacks; the help footer uses `[?] Close Help   [q] Quit`. Below 38×12, a
  resize prompt appears while tracking continues. With `auto`, the
  terminal default background is preserved and slate card surfaces and colors
  adapt to `COLORFGBG` light/dark hints and terminal color capabilities. Explicit
  themes ignore `COLORFGBG` and paint a full-viewport dashboard canvas; see
  [TUI themes](docs/themes.md).
  Provider URLs, narrow readable-name fallbacks, and attribution remain visible.

| Key | Action |
| --- | --- |
| `q`, Ctrl+C | Quit and cancel the tracker/request; close active recording cleanly |
| `r` | Start/stop interactive recording to `<query>.ndjson` (omitted when `--record` or replay owns/limits recording) |
| `w` | Open the loopback live browser view for this session (omitted in replay and without a web launcher) |
| `T` | Open the shared runtime theme picker to preview, apply, and save the TUI theme (not available in the place picker) |
| `m` | Toggle Track / Map view (Map state is session-only; Track remains the default) |
| `a` | Toggle airport names in Track and Map views |
| ↑/↓/←/→ or `h`/`j`/`k`/`l` | Pan the Map camera (Map view; Track view keeps event scrolling for ↑/↓/k/j) |
| `+` / `=` | Zoom in (Map view) |
| `-` / `_` | Zoom out (Map view) |
| `f` | Toggle Follow Aircraft in Map view (keep zoom; pauses when current position is unavailable or STALE; `0` or panning exits follow) |
| `0` | Reset the Map camera to auto-fit and disable follow (Map view) |
| ↑ / `k`, ↓ / `j` | Scroll older/newer events (Track view) |
| Page Up / Page Down | Scroll dashboard/help panels |
| Home / `g` | Return to the top and newest events |
| `?`, Esc | Toggle help / close help |

`--tui` requires terminal input and output and continuous tracking; combining it
with `--once` or `--json` is rejected before making network requests. The dashboard
opens after initial flight-number and destination lookups. A loading state is shown
while waiting for the first live snapshot. Screen ticks, resizing, help, and key
presses do not trigger API calls: the existing tracker controls polling and retries.

After a fatal tracking error the dashboard displays **STOPPED** for inspection;
press `q` to exit and return the error status. Exiting, cancellation, and signals
restore the terminal's normal screen, cursor, and input settings.

### Track Map

Press **`m`** in the Track dashboard (including recorded replay) to toggle an
interactive Track Map while Track remains the default. Map mode is session-only
and is not persisted to configuration; pressing **`m`** again restores the full
Track metrics/trends/events body. The Track header (identity, airline, route
line/progress, airport names and matched Swedavia block) stays continuous in
both modes. **`a`** toggles airport names in either mode; **`r`**, **`w`**,
**`T`**, **`?`**, **`q`**/Ctrl+C and **`Esc`** keep their Track/return meanings.
Help and theme-picker precedence are preserved: while Help or the picker is
open, Map navigation keys and **`m`**/`f` do not change the camera or mode, and
**`Esc`** closes Help first. Help in both modes documents **`m`** and the Track
Map overview (including **`f`** follow behavior); the Track footer shows
**`[m] Map`** where space permits, and the Map footer shows **`[m] Track`** plus
**`[f] Follow`**/**`[f] Following`**/**`[f] Paused`** where space permits.

```text
 AEROLATCH / TRACK                                                     ● LIVE

 SAS123  A320 · SE-ABC
 Scandinavian Airlines

 REFERENCE ROUTE
 CPH ━━━━━●────── ARN ~43%  ·  adsbdb reference

 ⣴     ⢀⡊                     ⡠▲ ARN                MAP STATUS ─────────────────
 ...Braille map with dashed │  ALTITUDE 8,000 ft
 reference route, endpoints │  GROUND SPEED 200 kt
 and current aircraft...    │  REPORTED TRACK 035°
                            │  Scale 50 nm ├──────┤

 ADSB.fi · https://adsb.fi · fetched 0s ago · poll 30s
 [m] Track   [←↑↓→] Pan   [+/-] Zoom   [0] Reset   [T] Theme   [?] Help   [q] Quit
```

- **Map contents:** only the dashed **reference route**, resolved origin and
  destination endpoints/labels, the current aircraft marker and its **reported**
  ground-track vector are drawn. Historical/observed flight paths are never
  drawn and Map mode never populates the observed-flight path layer. Static
  layers are coastlines and boundaries only; there is no Nearby search-radius
  ring, coverage ring or reference `⊕` crosshair. Missing route/aircraft data
  never fabricates geometry: missing/partial endpoints, missing destination
  coordinates, missing aircraft position, multiple/no unique aircraft, retained
  observations, stale matched Swedavia fallback, near-antipode exclusions and
  the neutral 50 nm aircraft-local fallback (not provider coverage) are surfaced
  in Map status and Help.
- **Layout:** wide terminals (`>=100×24`) use a roughly 66% Braille map column
  plus a compact Map status sidebar with complementary fields only (altitude,
  ground speed, vertical rate, reported-track status, fix/contact, position
  state, warnings/messages, scale, and a concise `Dashed = reference, not flown
  path` note); route/identity/airline/airport content stays in the shared header
  instead of being duplicated. The persistent technical legend (Braille/font
  requirements, no search ring/crosshair, reported-track details, projection
  and theme notes) lives in Help rather than the sidebar/strip. Narrower/short
  layouts use a full-width map with a minimal metrics/status strip where space
  permits; essential warnings take priority over metrics/scale on tight strips,
  and unavailable warnings are not duplicated between the map pane and
  sidebar/strip (with zero-height strips the map placeholder carries the
  warnings). Below the minimum pane size the Map shows
  `Map pane too small · resize terminal`. Map mode uses the wider Nearby-style
  content cap rather than the 78-column Track body cap. Scale wording comes
  from the Phase 3A scale helper: exact (`Scale 20 nm`) or approximate
  (`Scale ~50 nm`) with `ScaleHelpText` in Help; short/compact layouts hide it.
- **Camera:** entering Map mode auto-fits the route/projection; `0` resets the
  user adjustment (and disables follow). Pan/zoom use the same 10-dot pan step
  and 1.25 zoom factor as Nearby Map, with safe clamping. Camera state survives
  Track/Map toggles, ordinary polling, callsign changes and freshness ticks
  while the effective route/projection signature is unchanged. Route/override
  or stale-route fallback changes (for example a stale matched Swedavia route
  falling back to the snapshot route), unavailable→available transitions, and
  `0` refit; resize refits an untouched camera and preserves/clamps a
  user-adjusted one.
- **Follow Aircraft (`f`):** follow is off by default and route overview is
  unchanged until enabled. In Map mode `f` toggles session-only follow state
  (preserved across Track/Map `m` toggles): enabling centers immediately on the
  current aircraft while keeping the current zoom; disabling preserves the
  current center/zoom and does not auto-restore the route overview. Snapshot
  updates recenter on the aircraft even when the route/projection signature is
  unchanged, preserving zoom. Zoom stays available while following (scale is
  clamped within fit bounds but the aircraft center is not route-extent clamped).
  Manual panning or `0` disables follow (`0` restores the route overview).
  Follow pauses automatically without changing the camera when the current
  aircraft position is missing/invalid/retained/ambiguous/near-antipode or the
  map is unavailable, and when overall Track state is `STALE`; stale airport
  route data alone does not pause follow if a valid current position remains and
  the overall state is not `STALE`. While paused `FOLLOWING PAUSED` is shown and
  zoom may still be adjusted; a valid position resumes follow automatically,
  recentering with the preserved zoom. Route/override changes, resize and
  airport-name header changes preserve follow/zoom and recenter/clamp safely
  relative to the new projection origin. Map status uses subtle `FOLLOWING` /
  `FOLLOWING PAUSED` wording without displacing essential warnings.
- **Theme and NO_COLOR:** Map uses the existing palette semantic tones with no
  new theme tokens. The reference route uses the semantic accent when color is
  enabled and remains distinct by its dashed Braille pattern in
  monochrome/`NO_COLOR`; airport labels keep the semantic accent in regular
  weight while route markers and current/selected aircraft markers and callsigns
  remain bold; endpoints and labels sit above geography,
  coastlines/boundaries/country labels stay subdued, retained aircraft is muted,
  and the reported track vector is distinct from the reference route.
  Theme-picker preview/apply and `NO_COLOR` work in Map mode.
- **Compatibility:** `--photo` is Track-only for display; Map mode hides the
  photo panel and does not start new photo requests (in-flight results may
  cache and appear when returning to Track). `r`, `w`, `Esc` return/recording
  cleanup, replay and resize behavior remain available in Map mode. No
  recording format, replay schema, CLI flag or web behavior changes.
- **Local testing:** run `go test ./internal/dashboard -run TrackMap`,
  `go test -race ./internal/trackmap ./internal/dashboard`, and the foreground
  PTY smoke suite (`go test -c -o /tmp/aerolatch-cli.test ./internal/cli` then
  `python3 scripts/tui_smoke.py --binary /tmp/aerolatch-cli.test`). For manual
  offline use, replay a recorded Track flight with
  `./aerolatch replay RECORDING.ndjson --tui --speed 10`, then press `m` and
  exercise pan, zoom, reset, `f` follow/pause, Help, themes and resizing without
  network access. Deterministic offline Track fixtures can include reference
  route/override, stale matched Swedavia, retained and missing-aircraft
  snapshots.

### Aircraft photo

`--photo` is opt-in and requires `--tui`. It needs a terminal with a real image
protocol (Kitty, Sixel, or iTerm2; HalfBlocks remains unsupported and disabled
by design) and enough layout room: typically at least 106 columns at the
current terminal height for the right-side photo panel, with space for the
metric grid and at least 8 image rows. Narrower or shorter layouts hide the
photo and keep the normal layout. A live lookup also requires a live aircraft
whose Airport-Data.com record has a thumbnail.

Direct Track examples:

```sh
go run . track --hex <ICAO24> --tui --photo
go run . track --registration <REGISTRATION> --tui --photo
go run . track --callsign <CALLSIGN> --tui --photo

# Concrete examples (replace with a currently live aircraft):
go run . track --hex 407464 --tui --photo
go run . track --registration G-TTNA --tui --photo
```

Replace the placeholder values with a live aircraft identity. The concrete
examples require live network access and an aircraft whose Airport-Data.com
record has a thumbnail; otherwise the photo panel remains empty.

Nearby-to-Track photo flow:

```sh
go run . nearby --city Stockholm --country SE --tui --photo
# Or use a coordinate reference point:
go run . nearby --lat 59.33 --lon 18.07 --tui --photo
```

The Nearby list itself never shows a photo or requests Airport-Data.com. Press
Enter on an aircraft to open Track detail and load its photo; press Esc to
return to Nearby (the photo is removed), and change the aircraft selection to
verify that no stale image appears for the new selection.

Verification status in this environment:

- Native Kitty graphics rendering was verified in an isolated Kitty 0.51.1
  window using a synthetic image fixture (no live Airport-Data.com photo or
  network) at `TERM=xterm-kitty`. Verified scenarios: Track-detail image
  rendering through the Nearby→Track flow (shared Track photo view; the
  standalone direct Track CLI path was not separately exercised); resize from
  wide-supported to narrow-hidden and back to wide-restored; Help hiding the
  image while showing the credit and photo page link; theme picker hiding the
  image and restoring it on close; returning to Nearby removing the image;
  selecting another aircraft showing its own distinct image and credit with no
  stale photo; and clean exit.
- Maintainer local user testing passed for AERO-TRACK-PHOTO-01 and R1,
  covering the opt-in direct Track and Nearby→Track photo flows.
- Native Sixel and iTerm2 rendering protocols have **not** been verified in
  this environment.
- Live Airport-Data.com provider/network retrieval and real photo rendering
  have **not** been verified in this environment; automated tests and previews
  remain offline/synthetic and do not substitute for live-provider
  verification.
- HalfBlocks remains unsupported and disabled by design.
- Public release authorization remains separate from local
  implementation/testing; see the Airport-Data.com licensing note under
  [Data sources and attribution](#data-sources-and-attribution).

### TUI themes

`track`, `nearby`, and `replay` accept `--theme <name>` with `--tui`.
`AEROLATCH_THEME` supplies the next default and the saved TUI configuration
supplies the fallback, with precedence **CLI flag > environment > saved config
> `auto`**. Names are trimmed and case-insensitive; a blank environment value is
treated as unset and falls through to the saved theme (or `auto` without one),
an explicit blank `--theme` is rejected, and `--theme` without `--tui` is
rejected. Non-TUI commands ignore `AEROLATCH_THEME` and do not read the config
file, and validation occurs before network, geocoding, or file work. Explicit
CLI/environment overrides retain precedence on later launches even after saving
a different theme in the picker.

Uppercase **`T`** opens the shared runtime theme picker in Track, Nearby list,
Nearby detail, Track replay, and Nearby replay (the place picker starts with the
resolved startup theme but has no `T` picker). The picker replaces the dashboard
body while keeping the live header and attribution footer. **↑ / ↓** or **k /
j** moves and immediately previews the candidate palette across the whole TUI;
**Enter** applies and persists the canonical theme ID and closes on success;
**Esc** restores the theme active when opened, writes nothing, and closes; a
save failure stays open with a sanitized inline error and
`[Enter] Retry   [Esc] Cancel` actions. Picker hints use
`[↑↓] Preview   [Enter] Apply & Save   [Esc] Cancel   [q] Quit`, switching to
compact `[Enter] Save` wording where space is constrained and a reserved
two-line hint footer at the minimum width. **q / Ctrl+C** still quit or clean
up, and other keys are ignored while open. Applied and preview themes are
distinguished by symbols, labels, and an `Applied: X · Preview: Y` status line,
with candidate swatches and a sample
metric preview with altitude and ground-speed sparklines where space permits.
The picker adapts across widths/heights, scrolls with a theme range, survives
resize, and degrades under `NO_COLOR` and limited-color terminals. Tracking,
polling, recording, playback, web launch, and aircraft selection are unchanged.

The saved theme lives at `<app config root>/config.json` (top-level
`"theme": "<canonical ID>"`, preserving unknown top-level settings): on
Linux/other Unix `$XDG_CONFIG_HOME/aerolatch/config.json` or
`$HOME/.config/aerolatch/config.json`; on macOS
`$HOME/Library/Application Support/aerolatch/config.json`; on Windows
`%AppData%\aerolatch\config.json`. Missing, unreadable, malformed, non-object,
non-string-theme, or unknown-value config falls back to `auto` without blocking
startup. Save never overwrites malformed/unreadable existing config, is
best-effort atomic (directory `0700` and config/temp files `0600` where
supported, Sync, rename, best-effort dir Sync, temp cleanup), and follows
platform rename limitations (Unix atomic replace; non-Unix non-atomic per Go;
Windows replace semantics may leave a hidden temp file after interruption).
Where restrictive permissions are not supported, platform defaults or
limitations may apply.

`auto` preserves the existing `COLORFGBG` light/dark adaptive palette and leaves
the terminal default background untouched. Built-in explicit themes are
`catppuccin-latte`, `catppuccin-frappe`, `catppuccin-macchiato`,
`catppuccin-mocha`, `tokyo-night`, `nord`, `gruvbox-dark`, `gruvbox-light`,
`solarized-dark`, `solarized-light`, and `dracula`. Locally defined custom
themes may be added as top-level JSON files under
`<app config root>/themes/<id>.json` with a required `name` and either an
explicit built-in `extends` plus non-empty `colors` overrides or all 12
standalone color tokens. Valid custom themes are appended after built-ins in
the picker; invalid files are skipped with stderr warnings, and missing or
invalid saved custom themes fall back to `auto`. Custom-to-custom inheritance
and live reload are not supported. Explicit and custom themes ignore
`COLORFGBG`, paint a full-viewport dashboard canvas across Track, Nearby,
detail, place picker, help, resize prompts, and replay, and keep layouts and
content unchanged. Bubble Tea color capability conversion, `NO_COLOR`, and
limited-color behavior are preserved; themes do not permanently modify terminal
settings or issue OSC 11 queries, and the terminal is restored on normal exit,
cancellation, and resizing. See [TUI themes, configuration, picker, contrast
policy, custom schema and examples, provenance, and gallery](docs/themes.md).

### Live browser view

Add **`--web`** to serve a live browser view on a loopback-only (`127.0.0.1`)
ephemeral port with a random capability URL. `--web` works without a terminal,
leaves **stdout empty**, and prints `Live browser view: <URL>` once to
**stderr** after route and Swedavia resolution and the same initial connecting
frame used by `--tui`. It is incompatible with `--tui`, `--json`, and `--once`,
and composes with the existing tracking, lookup, provider, destination,
origin, date, Swedavia, interval, timeout, and `--record` options.

By default the capability URL is opened with an argument-only OS launcher
(`xdg-open`, `open`, or Windows `rundll32 url.dll,FileProtocolHandler`), never
a shell. `--no-open` suppresses opening. An opener failure prints a non-fatal
warning to stderr and never echoes the capability token; tracking continues.

The URL path contains a bearer capability token: anyone with the URL can view
the tracked flight while the command runs, and stopping the command ends the
session. The page is loopback-only and rejects foreign Host headers. It updates
over Server-Sent Events: the UI becomes **Live** only after a valid state/update
event, shows telemetry, UTC fix/poll times, freshness and stale warnings, keeps
the last recorded fix when no current fix exists, preserves missing-fix gaps and
segments, bounds retained history, and resynchronizes full state on reconnect.
Fix details are selectable by click or keyboard; reduced-motion preferences are
honored; narrow/mobile layouts avoid horizontal overflow.

No external requests are made before the user explicitly clicks **Load
OpenFreeMap basemap**. The optional basemap is bundled locally and risks
external style/tile/glyph/sprite requests only after opt-in to
`https://tiles.openfreemap.org`, disclosing the user's IP address and viewed map
area to OpenFreeMap and its infrastructure; the offline SVG plot remains usable
if the map fails. `--web --record FILE` records every displayed tracker snapshot
for the full session before publishing to the live page, independently of live
history eviction and browser disconnects. Interactive `r` recording remains
TUI-only.

The same loopback live viewer is available from the track TUI and nearby
detail view with **`w`**. It lazily starts a bounded-history server from the
session start, shows `Web view: <URL>` in the event log (deduplicated for the
same URL), and retries opening the browser on repeated `w` presses without
failing tracking or recording. Browser opener errors appear as non-fatal,
token-redacted event warnings when the terminal owns the screen. The temporary
server closes on leaving nearby detail, selecting a new detail session, fatal
tracking errors, or quitting; replay, non-TUI modes, and the nearby list have
no `w` key. The live URL remains a bearer capability: sharing it grants live
access to the current session until it closes, and no external map requests
occur until explicit basemap opt-in.

### Estimated touchdown

Flight-number tracking automatically includes a rough touchdown estimate when
the destination and live telemetry support one. No extra option or API is needed:

```text
Distance to destination: 180 nm (straight line)
Estimated touchdown: ~15:40 UTC, 17 Oct (about 35 min remaining)
Estimate: rough | Phase: descent — heuristic using selected destination; approach and routing may change
```

This is a local heuristic, **not an airline/airport ETA or a gate-arrival time**.
It uses the selected destination: your override, or otherwise the reference route,
which may differ from today's actual route.
It has not been calibrated against actual landings; `rough` is a qualitative
label, not a statistical confidence interval.

The model:

- Computes great-circle distance to the destination and keeps up to two minutes
  of position history, separately for each aircraft identity.
- Smooths ground speed using a median of timestamp-distinct observations. An
  initial estimate can be made from one fresh fix with a ground track; without
  track, at least 30 seconds of position history is needed.
- Classifies cruise, climb, descent, or approach using distance, altitude relative
  to airport elevation, and reported vertical rate. Barometric altitude minus
  airport elevation is only an approximate height: pressure differences are not
  corrected.
- Models the last 20 nm at no more than 160 kt and the preceding 80 nm at no more
  than 280 kt; remaining cruise distance uses smoothed speed. Near approach, the
  current speed is used for the final segment. These are fixed-wing heuristics,
  not a prediction of the assigned runway or flight path.
- Adds an altitude time budget using a nominal 1,500 ft/min descent rather than
  extrapolating the instantaneous vertical rate. A routing allowance of up to
  two minutes tapers toward zero near the airport.
- Anchors the prediction to the provider's position timestamp. Repeated cached
  fixes do not continuously push the same predicted touchdown into the future.

The CLI explains why an estimate is unavailable: stale positions (over 90 seconds),
missing destination/telemetry, surface reports, multiple matches, movement away
from the airport, little progress suggesting holding/vectoring, or climbing close
to the destination. Speeds outside 80–800 kt are outside this model. A short turn
can temporarily suppress an estimate; holding detection needs position history.
Unknown future ATC delays cannot be predicted.

`--once` supports an initial estimate. Direct callsign/hex/registration modes skip
route lookup; use `--destination` to enable estimates in those modes. During visibility gaps
or request failures, previous aircraft observations may remain visible, but a
previous ETA is never presented as current.

### Destination overrides

`--destination ALC` or `--destination LEAL` selects Alicante for both the ETA and
arrival detector. The original adsbdb route is retained and displayed separately,
so an override cannot silently rewrite the reference data. The terminal shows
`Destination used` with its source. Without an override, the adsbdb reference
destination is used; a wrong reference mapping can still produce a wrong assessment.

Overrides resolve airport metadata from the public-domain **OurAirports** CSV on
GitHub. There is no API key. The dataset is parsed once per invocation into an
in-memory index shared by destination lookup and Swedavia airport geometry (and
by selected-aircraft detail inspections in `nearby --tui`). A per-user cache
under `os.UserCacheDir()/aerolatch/ourairports/airports.cache` keeps validated
reference data and HTTP validators for 24 hours, then revalidates conditionally
with `If-None-Match`/`If-Modified-Since`; stale data can be used for at most
7 days if a refresh fails, with a one-line diagnostic on stderr. `--no-cache`
bypasses persistent cache reads and writes for one invocation, and
`--refresh-airports` forces revalidation; the two flags cannot be combined.
The user/platform cache root may be a symlink, but the app-owned `aerolatch`
and `ourairports` directories must be real directories; app-owned directory
symlinks are rejected without removal. Cache use is strictly best effort:
read-only directories still serve a fresh readable cache, write/refresh failures
continue with in-memory data and preserve the prior cache, and
unsafe/unavailable/unreadable caches degrade to network-only operation with a
sanitized one-line stderr diagnostic (at most once per invocation, shared with
stale warnings) without changing stdout or JSON schemas. No permission
escalation or alternate storage locations are attempted. Invalid or incompatible
cache files are ignored/removed best effort. The cache stores only OurAirports
CSV reference data, timestamps, and validators, never telemetry, routes, user
locations, or keys. The normal `--timeout` applies to network downloads too.
Unknown/ambiguous codes, invalid metadata, and unrecoverable lookup failures
stop the command rather than falling back to a different destination. Closed
facilities are excluded. Three-letter IATA codes and four-letter ICAO/GPS codes
are supported. Cache use is lazy: ordinary tracking whose adsbdb reference route
already supplies destination coordinates/elevation, and nearby place searches,
do not read or write the cache or download the CSV. The cache benefits
`--destination` overrides, Swedavia airport geometry, and repeated invocations
within its TTL and revalidation window; see [OurAirports cache location,
validation, stale fallback, atomic updates, permissions, flags, and manual
deletion](docs/airport-cache.md).

### Arrival assessments

Arrival inference has two evidence levels: **possible landing** after a recent
airborne-to-surface transition, or a low descending approach and sustained loss
of tracking; and **likely landed** after corroborating surface observations.
Both work automatically with either live-data
provider and require a destination and observations from the current run.

#### Likely landed: surface evidence

Continuous tracking automatically assesses arrival using fresh observations of
the same aircraft (identified by its ICAO hex address). Initial heuristics require:

1. An explicit airborne observation within 25 nm of the selected airport and
   approximately -1,500 to 8,000 ft relative to its elevation. The airborne
   observation must be within the preceding ten minutes.
2. An explicit surface report within **3 nm** of the airport, with ground speed
   no higher than **80 kt** if supplied. Missing speed is allowed; an explicit
   surface report is still required. Following the recent airborne observation,
   this first fresh surface report immediately establishes **possible landing**.
3. A second distinct surface position after a short **3-second debounce**
   establishes **likely landed**. The debounce rejects timestamp jitter without
   requiring prolonged ground reception: five seconds of distinct surface
   coverage is sufficient. Consecutive
   surface observations must be no more than 90 seconds apart. Position and
   available telemetry timestamps must be fresh (no more than 90 seconds old).

```text
Arrival assessment: likely landed at Alicante (ALC)
Evidence: airborne observation followed by repeated fresh surface reports near destination; inferred, not an airline status
First surface observation: 2026-10-16T22:59:10Z (not an exact touchdown time)
Corroborating surface observation: 2026-10-16T22:59:40Z
```

Starting on the ground, including with `--once`, reports **on ground near
destination; arrival unconfirmed**. Low speed, low altitude, a single surface
report without preceding airborne evidence, or disappearing from the feed do not
independently establish a landing.
Repeated cached positions and out-of-order fixes do not advance detection.

A previously inferred landing is retained during a coverage gap or request error
with a **Last inferred arrival assessment** label and its original evidence times.
Fresh airborne observations supersede it, including during a go-around or a new
departure. Aircraft identity changes or ambiguous matches reset the association.
Tracking continues until Ctrl+C; evidence is kept only within the current run.

The preceding approach and actual surface reports are kept together. Tracking
loss, stale replies, and API errors retain the existing evidence level and exact
observation timestamps; elapsed wall-clock time cannot promote a single surface
report to corroborated landing. Ground-only observations are also retained as
last observed facts, without inferring an arrival. The dashboard shows the number
and span of surface fixes and the last surface timestamp, rather than indefinitely
displaying “Gathering observations.”

The NSZ3235 Copenhagen regression reproduces the screenshots: surface fixes at
**21:26:01** and **21:26:06 UTC**, at 56 kt near CPH, following a recent approach.
The first is a possible landing and the second corroborates likely landing. Cached
polls add no reports. After tracking disappears, the dashboard retains:

```text
Last inferred: LIKELY LANDED
Retained surface: 2 fixes / 5s
Last surface: 21:26:06Z
```

#### Possible landing: approach followed by coverage loss

Some flights disappear from receiver coverage just before touchdown, so no
surface report arrives. The detector keeps a bounded two-minute history of
distinct, fresh airborne positions for the same aircraft. A qualifying approach
requires:

- At least two distinct positions spanning **30 seconds**, showing at least
  **100 ft of descent** and **0.5 nm of progress** toward the selected destination.
- Observations within 10 nm of the airport, with ground speed **80–200 kt** and
  approximate height between -1,500 and 5,000 ft relative to airport elevation.
  The final observation must be within **3 nm** and no more than **1,500 ft**
  above airport elevation. Negative barometric heights are tolerated as pressure
  discrepancies; they do not independently imply touchdown.
- No gap between approach fixes longer than 90 seconds. Climbing, movement away,
  and implausible position jumps invalidate the approach sequence.
- At least **two successful empty API responses**, and at least **two minutes
  since the last actual position timestamp**. A new inference must be made within
  ten minutes of that last fix; older approach evidence expires.

```text
Arrival assessment: possible landing at Stockholm-Arlanda Airport (ARN)
Evidence: low descending approach followed by sustained successful empty responses; surface confirmation unavailable
Last approach position: 2026-10-17T21:10:09Z (historical evidence, not a current position)
Approach evidence: 3 fixes over 40s; descended 475 ft; last distance 1.3 nm, speed 132 kt
Surface confirmation: unavailable
```

The NSZ4366 regression scenario uses fixes at 21:09:29, 21:09:59, and 21:10:09 UTC.
Cached polls do not add fixes. Successful empty responses at 21:11:31 and
21:12:01 are still too early; a further empty response at **21:12:31** first
produces `possible_landing`.

API failures and malformed responses do not count as empty observations and
break pending empty-response corroboration. A returned aircraft, even with only
a cached position, also breaks that sequence. Existing inferences can be retained
with a historical label while new corroboration is unavailable. Fresh observations
supersede the possibility: a go-around clears it, and subsequent corroborating
surface reports can establish `likely_landed`.

An approach-based possibility is less reliable than surface evidence. A coverage
gap during a go-around, vectoring, or a provider-side data interruption can look
similar. The historical approach coordinates and altitude are never promoted to
current telemetry, and neither an expired ETA nor disappearance alone is used as
proof of landing. `--once` cannot build either observation sequence.

The radius and thresholds are uncalibrated heuristics. Nearby airports, inaccurate
positions or surface flags, and incorrect destination mappings can affect the
result. The detector does not establish an exact touchdown time, gate arrival,
or cancellation, and it does not query an operational flight-status provider.

### JSON output

`--json` writes newline-delimited JSON to stdout. Each object contains:

- `checked_at`, `query`, `callsign`, `source`, and an optional `reference_route`.
  `source` is `ADSB.lol` or `ADSB.fi`, including during request failures.
- `tracking`: the actual `lookup` (`kind`: `callsign`, `hex`, or `registration`,
  plus its `value`), optional `locked_hex` and `locked_at`, `flight_state`
  (`tracking` or `subsequent_departure`), `live_lookup_performed`, and an explanatory
  `reason`. When a scheduled flight is waiting, its lookup is planned, not polled. The first
  acquiring snapshot still identifies its original lookup; subsequent polls
  use hex. For `--hex`, `locked_hex` is the configured address, while `locked_at`
  is only set after a unique recent observation. These are acquisition times,
  not flight departure times. Flight-number/callsign sessions retain their
  original top-level `callsign`; each `aircraft[].callsign` is the actual current
  broadcast value, which may be empty. Direct hex/registration sessions populate
  the top-level callsign from a current unique observation when available.
- `status`: `visible`, `not_visible`, `multiple_matches`, `retrying`, or `error`.
  Schedule-backed selection can also be `scheduled`, `waiting_for_schedule`,
  `cancelled`, `reported_landed`, or `deleted`.
- `aircraft`: current matching aircraft, or `[]` when no current result exists.
  Each aircraft can include a `calculated` object for missing-measurement fallbacks;
  its raw measurement fields remain reported values or `null`.
- `last_observed` and `last_seen_at`, when retaining a previous observation
  during a visibility gap or failed request. These are **not current positions**.
- `error` and `retry_at` when relevant.
- `landing_estimate`: `status` (`estimated` or `unavailable`), an explanatory
  `reason`, straight-line `distance_nm`, and `based_on_position_at`. When estimated,
  also includes `touchdown_at` (UTC), `minutes_remaining`, `phase`, `quality`
  (`rough`), and `smoothed_ground_speed_kt`. Unavailable predictions have null
  touchdown/remaining-time values rather than a retained ETA.
  `calculated_inputs` identifies fallback measurements supplied to the model.
- `destination`: the selected `airport`, `source` (`user_override`, `adsbdb`, or `swedavia`),
  and metadata `data_source`. `reference_route` remains unchanged by overrides.
- `arrival_assessment`: `status` (`unknown`, `airborne`, `possible_landing`,
  `on_ground_near_destination`, or `likely_landed`), `reason`, `aircraft_hex`,
  `distance_nm`, and `historical`. Evidence timestamps, when available, are
  `last_airborne_at`, `first_surface_at`, `last_surface_at`, `corroborated_at`, and
  `last_observed_at`. `surface_reports` counts distinct accepted surface fixes;
  cached/stale/out-of-order replies do not increment it. Surface-based inferences
  include `assessed_at`, the detection time of the initial surface possibility,
  while `corroborated_at` is the actual qualifying surface-fix time. Neither is
  presented as an exact touchdown time.
  A historical assessment describes previous evidence, not the current aircraft
  position. Feed visibility remains a separate top-level `status`.
- Approach-based assessments additionally expose `approach_evidence` with
  `started_at`, `last_position_at`, `observation_count`, `last_distance_nm`,
  `last_height_ft`, `last_ground_speed_kt`, `altitude_drop_ft`, and `progress_nm`.
  `missing_since` is the first successful empty-response time in the current
  corroboration sequence, `empty_responses` counts distinct successful empty
  polls, and `assessed_at` records when the possible landing was first inferred
  (not touchdown). Approach evidence is always historical, even when a new
  successful empty lookup supports a current assessment (`historical: false`).
- `airport_report` and `route_source` identify optional Swedavia records and dated
  route provenance; see [the airport-report schema](docs/swedavia.md#json-fields).

Unknown aircraft measurements are JSON `null`; known zeros remain numeric zero.
Times use RFC 3339 in UTC. Contact and position times are calculated from the
provider's feed timestamp and reported ages, rather than the request time.
Check those timestamps: a visible feed entry can still have an old position.
`last_seen_at` records when this process last fetched a matching aircraft.

Multiple aircraft with the same callsign are all returned with
`multiple_matches`; the CLI does not pick an aircraft arbitrarily.

### Errors and retries

- Continuous tracking backs off on network failures, invalid responses,
  HTTP 408/429, and server errors. Exponential backoff starts at the requested
  interval and grows to five minutes (or the interval if longer). A provider's
  longer `Retry-After` takes precedence. Success resets the backoff.
- Other HTTP client errors stop tracking. Initial flight-number resolution
  errors also stop the command; an unknown mapping can be bypassed with
  `--callsign`, `--hex`, or `--registration` when the aircraft identifier is known.
- `--once` never retries. A successful lookup with no aircraft exits 0 and reports
  `not_visible`. Invalid arguments, failed API requests, and output failures
  exit nonzero. Ctrl+C/SIGTERM stops cleanly.
- In JSON mode, live lookup failures are emitted as JSON snapshots; fatal
  diagnostics (including resolution failures) go to stderr.

## Coverage and scope

Aerolatch is an informational flight-tracking tool. Do not rely on it for
aviation navigation, flight planning, dispatch, air traffic control, emergency
response, or operational aviation safety decisions. ADS-B and third-party data
may be delayed, incomplete, inaccurate, or unavailable.

The CLI tracks live observations and assesses possible/likely landings from a
tracking session. Optional Swedavia data adds schedules and reported times/statuses
for covered dated legs within its available window; it is not a global history
database. Last ADS-B observations and inferred arrivals are retained only in memory
during the current run.

Free ADS-B reception is incomplete, especially at low altitudes and over oceans.
No live match means **not currently visible**, not confirmed landed or cancelled.
Flight-number mappings are best-effort reference data, not dated schedules:
codeshares, reused flight numbers, and alphanumeric operational callsigns can
prevent a match. A resolved route may be outdated or differ from today's flight.

The provider clients, observation model, polling logic, and output are separate
packages so a historical/arrival-status provider can be added later.

## Data sources and attribution

Aerolatch queries external services at runtime and does not bundle their
databases. The Apache-2.0 software license does not replace provider terms;
attribution and redistribution obligations below are separate.

- [adsbdb](https://www.adsbdb.com/): passenger flight-number/callsign mapping and
  airline/route reference data. Flight-route data is the work of David Taylor,
  Edinburgh, and Jim Mason, Glasgow. See the
  [project and data notices](https://github.com/mrjackwills/adsbdb). The CLI
  queries the public API on demand and does not bundle a route database.
  Mandatory restriction: the upstream notices state that flight-route data may
  not be copied, published, or incorporated into other databases without
  explicit permission; review those notices before sharing exported route data.
  Crediting the adsbdb project and its data contributors is appropriate when
  referencing the service.
- [Airport-Data.com](https://airport-data.com/): optional aircraft thumbnail
  lookup for live Track `--photo` and Nearby detail `--photo` only, made via the
  public `ac_thumb.json` endpoint and held only in memory for the current TUI
  session (the Nearby list never requests photos). Photographer credit and the
  original sanitized photo page link are displayed; image bytes, URLs, and
  metadata are never persisted to recordings or exports. Photo lookup is
  opt-in; explicit licensing confirmation for Airport-Data.com photo usage
  remains pending/uncertain (the maintainer waived licensing verification as a
  blocker for local implementation/testing only; public release authorization
  is a separate maintainer decision).
- [ADSB.lol](https://www.adsb.lol/docs/open-data/api/): community-run live
  aircraft observations made available under
  [ODbL 1.0](https://opendatacommons.org/licenses/odbl/1-0/). When publicly
  displaying or sharing ADSB.lol-derived output or exports, include a Produced
  Work notice such as "Contains information from ADSB.lol, which is made
  available here under the Open Database License (ODbL)", with links to
  https://www.adsb.lol and the ODbL 1.0 license, and retain attribution to
  ADSB.lol and its contributors. Sharing a derived database additionally
  requires ODbL 1.0 share-alike and derivative-database notice/availability
  obligations.
- [ADSB.fi](https://adsb.fi): alternative live aircraft observations. Mandatory
  terms: personal, non-commercial use only; you may not license, sell, rent, or
  lease any part of the data or service; cite adsb.fi and include a link to
  https://adsb.fi when sharing data. See its
  [API documentation and terms](https://github.com/adsbfi/opendata) for request
  limits and as-is/no-warranty terms.
- [OurAirports](https://github.com/davidmegginson/ourairports-data): airport
  metadata for destination overrides. All data is released to the public domain
  with no accuracy/fitness guarantee; credit to OurAirports is appreciated but
  voluntary. Downloads use the project's GitHub mirror and do not contain
  current flight status.
- [Open-Meteo Geocoding](https://open-meteo.com/en/docs/geocoding-api), using
  [GeoNames](https://www.geonames.org) location data: city/postal-code reference
  points for nearby searches. Service terms: the free hosted API is
  non-commercial and subject to rate limits
  ([Open-Meteo terms](https://open-meteo.com/en/terms)). Data licensing:
  Open-Meteo Geocoding data is
  [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/); provide
  attribution, a link to the license, indicate changes when applicable, and
  include a link to https://open-meteo.com next to displayed locations
  ([licence details](https://open-meteo.com/en/licence)). Retain GeoNames
  attribution with a link to https://www.geonames.org
  ([GeoNames terms](https://www.geonames.org/export/)).
- Map links open [OpenStreetMap](https://www.openstreetmap.org/copyright). No
  OpenStreetMap tiles or database are bundled; if you reuse OpenStreetMap data
  or derivative maps, credit OpenStreetMap contributors and follow ODbL 1.0.
- [Swedavia](https://www.swedavia.se): optional dated flight boards, operational
  assignments and reported airport statuses, subject to Swedavia API terms. A
  [developer subscription](https://apideveloper.swedavia.se/) is required. Keep
  Swedavia attribution and API terms when sharing exported airport data.
- The interactive dashboard is built with [Bubble Tea v2](https://pkg.go.dev/charm.land/bubbletea/v2)
  and [Lip Gloss v2](https://pkg.go.dev/charm.land/lipgloss/v2), both MIT-licensed;
  see [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) for third-party dependency
  notices.

These public community services can change availability and limits. The CLI uses
targeted callsign/registration queries for acquisition and targeted hex queries
for continued tracking, rather than downloading all aircraft.

## License

Aerolatch is licensed under the [Apache License, Version 2.0](LICENSE) (SPDX:
`Apache-2.0`). Copyright 2026 Johan Sandström. See [NOTICE](NOTICE) and
[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) for attribution and third-party
dependency licenses.

This software license applies only to Aerolatch. It does not grant rights to
external APIs or data; those services remain subject to their own terms and
attribution requirements described in
[Data sources and attribution](#data-sources-and-attribution). The screenshots
and documentation in this repository are included under the same license subject
to applicable third-party rights.

## Quality and security

The [quality gates](docs/quality.md) cover formatting, module consistency,
tests, race detection, cross-package coverage ratchets, static analysis,
dependency and secret scanning, and CodeQL analysis in the
[CI workflow](https://github.com/loxley/aerolatch/actions/workflows/ci.yml)
and [CodeQL workflow](https://github.com/loxley/aerolatch/actions/workflows/codeql.yml).
[CodeQL alerts](https://github.com/loxley/aerolatch/security) are tracked
separately in GitHub Security. Report vulnerabilities privately through
[GitHub private vulnerability
reporting](https://github.com/loxley/aerolatch/security/advisories/new).

The **coverage baseline** badge reports the committed measured coverage baseline
in [`.github/coverage-baseline.json`](.github/coverage-baseline.json), not live
per-commit coverage. The **CodeQL** badge reports workflow status, not the
absence of vulnerabilities.

## Development

```sh
go test -race ./...
go vet ./...
go build -o aerolatch .
```

Tests use local HTTP fixtures and a mocked CLI transport; they require no external
API access. Dashboard tests cover model updates, responsive layouts, timestamps,
trend gaps, events, cancellation, and CLI validation. `TestDashboardTerminalHelper`
is an opt-in process fixture for pseudo-terminal checks, enabled with
`AEROLATCH_TUI_TEST=q|ctrlc|cancel|fatal|calculated|modern` when the test binary is run in a PTY.
`TestNearbyTerminalHelper` uses `AEROLATCH_TUI_TEST=nearby|nearby-cancel` for
nearby/detail/back navigation and cancellation checks in a PTY.
`scripts/tui_smoke.py --binary PATH` runs the mocked `internal/cli` test binary in
a controlling foreground terminal. CI uses it to check repeated navigation,
reference enrichment, delayed HTTP requests, provider cooldowns, and prompt
Esc/q/Ctrl+C handling without terminal-query/input-reader conflicts.
The same terminal checks cover SFT → ARN airport-reported arrival after ADS-B
loss, shared board caching across selections, opt-out, and cancellation during
an authenticated airport request. All airport tests use mocked data and dummy keys.
Live smoke tests can be run separately using the usage commands above.

Node.js 22+ (built-in `WebSocket` and `fetch`) and Chromium or Google Chrome are
needed for the HTML playback and live browser tests; no npm packages,
`package.json`, or bundler are used:

```sh
node --test scripts/trackweb_playback_core.test.cjs
node --test scripts/trackweb_live_core.test.cjs
go build -o /tmp/aerolatch-browser .
go test -c -o /tmp/aerolatch-cli.test ./internal/cli
AEROLATCH_BIN=/tmp/aerolatch-browser \
AEROLATCH_CLI_TEST_BIN=/tmp/aerolatch-cli.test \
  node --test scripts/trackweb_browser.test.mjs
```

The browser suite launches headless Chromium/Chrome with isolated temporary
profiles, uses deterministic local CLI exports, blocks or intercepts external
HTTP(S) traffic, allows only loopback capability requests for the live page, and
mocks the optional OpenFreeMap style with a blank local style; it makes no live
provider or OpenFreeMap requests. Set `AEROLATCH_SCREENSHOT_DIR` to save optional
PNG screenshots without committing them. The live browser fixture is the
env-gated `TestTrackLiveCLIHelper` in the compiled `internal/cli` test binary:
`AEROLATCH_TRACK_WEB_TEST=1` enables it, `AEROLATCH_TRACK_WEB_TEST_SCENARIO`
selects `live`, `no-current`, or `stream`, `AEROLATCH_TRACK_WEB_TEST_STEP_MS`
sets snapshot cadence, `AEROLATCH_TRACK_WEB_TEST_MAX_FIXES` and
`AEROLATCH_TRACK_WEB_TEST_STALE_AFTER_MS` override live retention/freshness, and
`AEROLATCH_TRACK_WEB_TEST_RECORD` writes an optional full-session NDJSON
recording. See [quality gates and local validation](docs/quality.md#html-playback-and-browser-tests).

### CI and releases

GitHub Actions runs formatting, `go mod verify`/`go mod tidy` checks, workflow
linting with actionlint and ShellCheck, `go vet`, staticcheck, zizmor, Gitleaks,
Node built-in playback-core and live-core tests, headless Chromium browser tests
for exported HTML playback and the live browser view, cross-package unit and
race tests with coverage, and the PTY smoke suite.
`govulncheck v1.11.0` scans source-mode for all six release targets (Linux,
macOS, and Windows on amd64 and arm64) with release-compatible `CGO_ENABLED=0`
and structured JSON validation; reachable symbol findings fail the mandatory
security job and CI aggregation, while non-reachable package/module findings are
preserved and reported as informational in per-target reports and artifacts.
The CI workflow also validates the release target matrix against
`.goreleaser.yaml`; this source scanning is not release-binary validation.
The protected manual `Release validation` workflow is dispatched from `main`
with a required canonical SemVer `version` input and requires maintainer
approval of the `release-publish` environment. It performs read-only preflight
gating, build-once GoReleaser packaging, strict archive/executable and
six-target binary `govulncheck v1.11.0` validation, retains preflight/validation
evidence with sanitized job summaries, prepares the read-only canonical
publication binding, and conditionally runs a privileged `publish` job that
creates the tag/release from the exact verified artifacts. Any binary finding
blocks validation even if the scanner exits 0. Only `publish` may declare
`contents: write`, and all prerequisite jobs must succeed before it runs.
Publication is manual-dispatch only; it never runs automatically on push, tag
creation, schedule or pull requests, and single-maintainer environment approval
is not independent dual control. Fail-closed publication stops on partial or
ambiguous remote state and performs no automatic retry, overwrite, force-update,
deletion or destructive recovery. The `release-tag-immutability` ruleset is
active (creation remains intentionally unrestricted), native immutable releases
are enabled with `v0.6.1` immutable and verified with release and asset
attestations while historical releases remain mutable, and the legacy
tag-triggered `release.yml` workflow is disabled in
repository settings while its file remains in the repository. Existing `v0.6.0`
artifacts, including Windows binaries, are not remediated and require
replacement through a new validated release. Coverage gates enforce an overall
threshold/ratchet,
80% changed-line coverage, and 80% for new coverable packages; CodeQL performs
Go code scanning with merge protection for high/critical findings. Tests and CLI
smoke checks run on Linux, macOS, and Windows using the latest stable Go; a
separate Linux job enforces the approved minimum from the target branch's
`go.mod` (currently Go 1.26.12), installs that exact version with
`GOTOOLCHAIN=local`, asserts the actual toolchain, and checks compatibility.
Go-version changes and protected enforcement-path changes require explicit
maintainer authorization through the `go-policy-change` environment; routine
dependency updates that preserve the minimum do not.
Every CI run also builds all six release archives without publishing and verifies
their checksums. Coverage reports (HTML, text, profile), summaries, the
`vulnerability-scan` reports, and snapshot packages are downloadable as workflow
artifacts for seven days.

CI runs on pull requests, pushes to `main`, a weekly schedule, and manually from
the [Actions tab](https://github.com/loxley/aerolatch/actions/workflows/ci.yml).
Eligible documentation-only pull requests that modify existing flat Markdown
files use a lightweight CI path that retains policy, whitespace, and secret
checks while skipping heavy test and packaging jobs; main pushes and all other
changes receive full validation. The stable **CI passed** check aggregates the
required CI jobs, and the `protect-main` ruleset requires it (plus CodeQL
analysis) for `main`.
Dependabot proposes weekly updates for Go dependencies and SHA-pinned Actions;
Pullfrog reviews human pull requests.

See [quality gates and local validation](docs/quality.md) and
[release instructions and local packaging checks](docs/releases.md).
The release publication workflow is manual-dispatch only from `main` with
maintainer environment approval; it does not publish automatically on push, tag
creation, schedule or pull requests, and it does not resolve legacy historical
release eligibility. Existing published artifacts, including `v0.6.0` Windows
binaries, require replacement through a new validated release.
