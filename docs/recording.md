# Recording and replay

`nearby --record FILE` saves nearby area snapshots, and `track --record FILE`
saves displayed tracked-flight snapshots. `aerolatch replay FILE` reads either
versioned NDJSON format again without network access.

Recordings are useful for:

- reproducing a nearby monitor state sequence instead of waiting for the same
  traffic;
- comparing threshold changes against the same recorded observations;
- replaying a tracked flight's displayed telemetry and assessments offline;
- deterministic fixtures for tests and layout checks;
- sharing a local observation sequence for review.

A recording is not a database, an archive service, or proof of interference. It
contains only what the feed returned and Aerolatch displayed.

## Nearby recording

```sh
aerolatch nearby --city Stockholm --country SE --radius 40 --tui \
  --record stockholm.ndjson
aerolatch nearby --lat 59.33 --lon 18.07 --once --json \
  --record point.ndjson
```

- The file must not already exist. Aerolatch refuses to overwrite a recording.
- A bad output path fails before any aircraft request is made.
- Every nearby list poll is recorded, with or without `--gnss-monitor`.
- With `--tui`, only list polls are recorded. The selected-aircraft detail view
  is a separate tracking flow and is not part of this format.
- `--once`, `q` in the TUI, and Ctrl+C/SIGTERM close the recording with a
  footer. Ctrl+C is a normal way to stop a continuous recording.
- A fatal run error writes a footer marked `complete: false`. The snapshots
  before it remain readable.
- A crash, `SIGKILL`, terminal close, or write failure leaves no footer. Files
  are written incrementally, so every complete snapshot before the damage
  remains usable.

Derived `interference` assessments are never stored. Nearby plain, JSON, and TUI
replay recompute them from the recorded observations only when `--gnss-monitor`
is supplied; nearby `--summary` always computes the monitor internally. Track
replay has no monitor recomputation.

### Nearby format

The file is newline-delimited JSON with one versioned header, one line per poll,
and a footer on a clean close.

```json
{"kind":"header","schema":"aerolatch.nearby/v1","created_at":"2026-12-05T19:20:00Z","provider":"ADSB.fi","location":{"name":"Stockholm","country":"Sweden","latitude":59.33,"longitude":18.07,"source":"city"},"radius_nm":40,"interval":"10s","app_version":"0.4.0"}
{"kind":"snapshot","seq":1,"snapshot":{"checked_at":"2026-12-05T19:20:10Z","location":{"name":"Stockholm","country":"Sweden","latitude":59.33,"longitude":18.07,"source":"city"},"radius_nm":40,"source":"ADSB.fi","status":"visible","aircraft":[{"hex":"4aca87","callsign":"SAS123","latitude":59.34,"longitude":18.07,"altitude_ft":8400,"on_ground":false,"position_updated":"2026-12-05T19:20:09Z","navigation_integrity":{"nic":8,"rc_m":186,"nac_p":11,"report_type":"adsb_icao"},"distance_nm":0.6,"bearing_deg":0,"direction":"N"}],"excluded":2}}
{"kind":"footer","snapshots":1,"last_checked_at":"2026-12-05T19:20:10Z","complete":true}
```

Header fields:

| Field | Meaning |
|---|---|
| `kind` | Always `header`. |
| `schema` | `aerolatch.nearby/v1`; replay rejects other versions. |
| `created_at` | When recording started. |
| `provider` | `ADSB.lol` or `ADSB.fi`. |
| `location` | The fixed search centre, its source, and its label. |
| `radius_nm` | Horizontal search radius in nautical miles. |
| `interval` | Recorded polling cadence, such as `10s`. |
| `app_version` | Aerolatch version that wrote the file, when known. |

`seq` starts at 1 and increments across the whole recording, including after
returning from the nearby detail view. Each `snapshot` is the same object used by
`nearby --json`, with `interference` removed:

- poll time, location, radius, provider, status, and excluded-fix count;
- fresh, deduplicated aircraft with position, motion, timing, and navigation
  integrity;
- nearby geometry: distance, bearing, and compass direction;
- retained `last_observed` rows, `last_seen_at`, feed error, and retry time;
- optional calculated kinematics when present.

Zero integrity values remain zero because the fields are pointers. Missing
fields remain omitted.

## Track recording

```sh
aerolatch track D85373 --record flight.ndjson
aerolatch track --hex 4aca87 --provider adsb.fi --tui --record flight.ndjson
aerolatch track D85373 --web --no-open --record flight.ndjson
```

`track --record FILE` writes a new `aerolatch.track/v1` recording. It works with
plain, `--json`, `--once`, `--tui`, and `--web` tracking. The file must not
already exist, and a bad output path fails before any aircraft request is made.
With `track --web --record FILE`, each tracker snapshot is written to the
recording before it is published to the loopback live page. Recording covers the
full session independently of the live page's bounded history eviction and
browser disconnects: the live page may show only its retained window while the
recording keeps every emitted snapshot. `--web` adds no extra recording files
and interactive `r` recording remains TUI-only.

Each displayed `flight.Snapshot` emitted by the tracker is recorded unchanged:
the target/query and callsign, route and destination, current aircraft, retained
observations, tracking state, landing estimate, arrival assessment, airport
report, and route source. Background reference or airport-report snapshots
emitted by the tracker are recorded too. The initial placeholder frame shown
before the first tracker emission in `--tui` is not a snapshot and is not
recorded.

Ctrl+C/SIGTERM, `q` in the TUI, `--once`, and normal completion close a track
recording with a matching footer. A fatal run error writes `complete: false`.
Crashes, `SIGKILL`, terminal closes, and write failures leave no footer, just as
for nearby recordings. Recording writes are serialized, so concurrent emissions
cannot interleave partial lines.

### Interactive TUI recording

In a live `track --tui` session without `--record`, press **`r`** to start or
stop an interactive track recording. The default output is `<query>.ndjson` in
the current working directory. The query is converted to one safe filename
component in the current working directory: path separators, traversal names,
leading-dot names, control characters, and empty, overly long, or otherwise
invalid sanitized names are rejected with an error. Other characters outside
ASCII letters, digits, hyphen, underscore, and dot are replaced with '_'. The
result cannot escape the directory. Existing files are never overwritten.

The dashboard shows `REC <filename>` while active, adds recording events to the
event log, and lists the recording key in help and footer keys. Starting
mid-session seeds sequence 1 with the currently displayed tracker snapshot only
after a tracker snapshot has been received; the synthetic initial placeholder is
not recorded. Each subsequent displayed tracker snapshot is recorded unchanged.
The fixed header metadata (provider, interval, query, callsign and lookup)
matches `track --record FILE` for the same session.

Pressing `r` again closes the recording cleanly with a complete footer. Pressing
`r` a third time retries the same default path and fails cleanly if that file
exists while tracking continues. Start failures (existing file, unusable or
invalid default filename) show an error and leave tracking running. Active write
or close failures do not claim a complete recording: recording stops with an
error and attempts the existing incomplete/close-failure semantics. `q`, Ctrl+C,
normal completion, and Esc when leaving nearby detail close an active recording
cleanly; fatal tracking errors close it with `complete: false`. Recording and
toggling it write only local files and make no API requests. When `--record FILE`
already owns a TUI recording, `r` does not start a second interactive recording
or overwrite its path.

In nearby detail, `r` starts/stops a separate `aerolatch.track/v1` recording to
`<hex>.ndjson` in the current working directory. Its header represents that
hex-track detail session (provider, interval, query/lookup equal to the selected
hex, no callsign), analogous to `track --hex <hex> --record`. Each detail
session has its own controller; returning to the nearby list with Esc closes an
active detail recording cleanly, and nearby list `r` does nothing. Nearby list
`--record FILE` remains an independent `aerolatch.nearby/v1` recording; detail
snapshots do not enter it, and detail track files use their own controller and
path. Replay and non-TUI modes do not offer interactive recording.

Track replay preserves the displayed derived values; it does **not** recompute
landing estimates or arrival assessments.

### Track format

The track header identifies the requested tracking session:

```json
{"kind":"header","schema":"aerolatch.track/v1","created_at":"2026-12-19T12:00:00Z","provider":"ADSB.fi","interval":"30s","query":"D85373","callsign":"NSZ5373","lookup":{"kind":"callsign","value":"NSZ5373"},"app_version":"0.5.0"}
{"kind":"snapshot","seq":1,"snapshot":{"checked_at":"2026-12-19T12:00:05Z","query":"D85373","callsign":"NSZ5373","source":"ADSB.fi","status":"visible","aircraft":[],"tracking":{"lookup":{"kind":"callsign","value":"NSZ5373"},"flight_state":"tracking"}}}
{"kind":"footer","snapshots":1,"last_checked_at":"2026-12-19T12:00:05Z","complete":true}
```

Header fields:

| Field | Meaning |
|---|---|
| `kind` | Always `header`. |
| `schema` | `aerolatch.track/v1`; replay rejects other versions. |
| `created_at` | When recording started. |
| `provider` | `ADSB.lol` or `ADSB.fi`. |
| `interval` | Recorded polling cadence, such as `30s`. |
| `query` | The original flight number, callsign, hex, or registration query. |
| `callsign` | Resolved operational callsign, when known. |
| `lookup` | Resolved lookup target, when known. |
| `app_version` | Aerolatch version that wrote the file, when known. |

Each snapshot is the complete `flight.Snapshot` JSON object displayed by
`track --json`, including recorded `landing_estimate`, `arrival_assessment`,
`airport_report`, `tracking`, and retained observations. `seq` starts at 1 and
increments for every emitted snapshot.

### Footer validation

Both formats end with the same footer record fields: `kind: "footer"`,
`snapshots`, optional `last_checked_at`, and `complete`.

- `complete: true`: the run closed normally (`--once`, `q`, Ctrl+C, or SIGTERM).
- `complete: false`: the run ended with an error after its last snapshot.
- No footer: the process crashed, was killed (for example with `SIGKILL` or a
  terminal close), or could not write the footer.

Replay validates contiguous snapshot sequence numbers, non-decreasing snapshot
times, and footer consistency: the footer snapshot count and any
`last_checked_at` must match the last snapshot read. Unsupported schema versions
are rejected explicitly. Replay warns for an incomplete, truncated, or missing
footer while keeping all complete snapshots before it. Snapshot lines larger
than 64 KiB are supported, up to a 16 MiB corruption guard per line.

## Replay

```sh
aerolatch replay stockholm.ndjson
aerolatch replay flight.ndjson --json
aerolatch replay flight.ndjson --summary
aerolatch replay stockholm.ndjson --gnss-monitor
aerolatch replay stockholm.ndjson --tui --speed 10
aerolatch replay flight.ndjson --tui --speed 10
aerolatch replay flight.ndjson --html flight.html
aerolatch replay flight.ndjson --html flight-basemap.html --basemap openfreemap
```

Replay detects the schema from the header and rejects unsupported versions.

| Mode | Nearby recording | Track recording |
|---|---|---|
| `--plain` (default) | Existing nearby plain renderer, one snapshot after another, original timestamps. | Existing track plain renderer, one displayed snapshot after another, original timestamps. |
| `--json` | Re-emits nearby snapshots as NDJSON. With `--gnss-monitor`, includes recomputed assessments. | Re-emits recorded `flight.Snapshot` objects unchanged as NDJSON. |
| `--tui` | Existing nearby dashboard, with timestamps shifted so replay starts now and gaps paced at `--speed`. | Existing track dashboard, with all recorded timestamps shifted and gaps paced at `--speed`; exits cleanly after rendering the final snapshot. |
| `--summary` | Nearby aggregate statistics and monitor state transitions. | Track session and displayed assessment counts. |
| `--html OUTPUT` | Rejected; only tracked-flight recordings are supported. | Writes a self-contained offline HTML viewer for the recorded track. |

Only one of `--plain`, `--json`, `--tui`, `--summary`, or `--html` may be used;
any combination is rejected. `--plain` is the default when no mode is supplied.
`--tui` requires interactive terminal stdin and stdout.

`--html OUTPUT` writes a new file and refuses to overwrite an existing path. The
HTML contains an inline SVG coordinate grid with an automatically fitted track,
start and end markers, and inspectable fix time, altitude and speed values (when
recorded) in SVG tooltips and a fix table. It derives points only from current
`aircraft` observations with valid coordinates and a recorded
`position_updated`, excludes retained `last_observed` rows, collapses repeated
fixes, breaks the line at missing observations and fix-time jumps exceeding
twice the recorded polling interval, and unwraps antimeridian crossings so no
line spans the world. Recording-derived text is HTML-escaped, and playback
state is rendered through text/DOM APIs rather than HTML injection. The output
uses only inline local CSS, SVG, JSON playback data, and JavaScript, includes
source attribution, and makes no external requests; sharing the HTML shares the
recorded flight and location data. Export reads the existing track format
without changing its schema, preserves original observation times and reader
validation, prints incomplete-recording warnings to standard error, and leaves
no partial output on cancellation or read/write errors. It reports a clear
error when the recording has no plottable fix. `--html` cannot be combined with
`--plain`, `--json`, `--tui`, `--summary`, `--speed` or `--gnss-monitor`.

### HTML animated playback

The offline HTML viewer opens paused at the first recorded fix. Play, pause,
restart, timeline scrub (which pauses playback), a speed selector
(1×, 2×, 5×, 10×, 30×), a route mode selector (progressive trail up to the
playhead or complete recorded route), and an optional camera-follow checkbox
drive the same playback state for the SVG plot and any loaded basemap. Keyboard
shortcuts include `Space` to play/pause, `R` to restart and pause, `Home`/`End`
for the timeline bounds, and left/right arrows to step between recorded fixes.
Global shortcuts are suppressed while focus is in interactive or focusable
elements, including inputs, textareas, selects, buttons, summaries, links,
contenteditable regions, `role="button"` controls, and focusable SVG fix
markers. Native range, select, summary, link, editable and button behavior is
preserved; pressing `Space` or `Enter` on a fix marker selects that fix without
toggling playback. The status and aircraft panels update with the playhead,
showing callsign/registration/hex, altitude, ground speed, heading, recorded fix
time in UTC, and whether the position is a recorded fix, interpolated, in a gap,
or at a discontinuity. Interpolated timeline values in the playback status line
are labeled `playback/display time (UTC, interpolated)` rather than as a
recorded timestamp; the aircraft panel's `Recorded fix time (UTC)` remains the
recorded source fix timestamp. Interpolation occurs only between adjacent fixes in a
continuous recorded segment and uses the shortest longitude arc across the
antimeridian; no marker or trail is drawn across gaps or discontinuities.
Non-positive timestamp deltas keep playback monotonic and enter an explicit
discontinuity state. Positive recorded gaps consume elapsed playback time and
hide the moving marker with a no-current-fix status. Heading uses recorded
`Track` when present, otherwise calculated `GroundTrack` marked with `~`;
missing headings use a neutral, unrotated marker. The info panel labels
interpolated and unavailable values. With `prefers-reduced-motion: reduce` (or
the matching media query), playback never autoplays, CSS transitions and
animations are disabled, marker and trail updates step through recorded fixes
instead of interpolating, and camera follow jumps instantly when used on a
map. The viewer is keyboard-accessible and responsive on narrow screens.

Camera follow centers the optional basemap on the moving marker; the offline
SVG overview has no pan/zoom follow and says so in its status note. MapLibre
builds the full route geometry and per-fix edge features once as static sources.
Progressive completed-trail visibility/filter changes happen only when playback
crosses recorded fixes or segments, scrubs, or toggles route mode; each
animation frame updates only a lightweight current-tail source (a short line
from the latest recorded fix to the interpolated marker, split at the
antimeridian when needed) plus the marker. Backward scrubs, gaps,
discontinuities, segment changes, and complete/progressive toggles recompute
from the current playback snapshot without stale geometry, and loading the
basemap preserves the current playhead.

Default `--html` exports remain completely offline: they contain inline
scripts and styles only, with no external scripts, stylesheets, fonts, images
or network requests, and the offline Content-Security-Policy keeps
`default-src 'none'` while allowing only inline scripts/styles. Map assets and
OpenFreeMap URLs are not embedded in the default export. `--basemap openfreemap`
is accepted only with tracked-flight `--html` exports and adds an optional
opt-in basemap view. The pinned MapLibre GL JS 5.24.2 assets (BSD-3-Clause) are
embedded locally in the generated HTML; no external renderer assets are
fetched. The map is not initialized until the user clicks the explicit load
control. The notice and control disclose that loading the basemap makes
external requests to `https://tiles.openfreemap.org` for the OpenFreeMap style,
vector tiles, glyphs and sprites, revealing the user's IP address and viewed
map area to OpenFreeMap and its infrastructure, both before and after opt-in.
Map attribution shows OpenFreeMap, OpenMapTiles and OpenStreetMap. The offline
SVG plot remains visible and usable if basemap loading or tile requests fail.
Fix markers in both the offline plot and the map select the same local fix
details panel, and recording-derived details are rendered as plain text. The
map-enabled export's Content-Security-Policy restricts external resources to
`https://tiles.openfreemap.org`; the default offline export keeps its stricter
no-external-resources policy. `--basemap` requires `--html`, supports only
`openfreemap`, and is rejected for nearby recordings and other replay modes.

`--gnss-monitor` is only valid for nearby recordings. Nearby plain, JSON, and TUI
replay recompute the monitor from recorded inputs only when it is supplied;
nearby `--summary` always computes it internally so it can report state counts
and transitions, and passing the flag with nearby `--summary` is redundant.
Track replay has no monitor recomputation.

`--speed` is valid only with `--tui` and must be a finite number greater than
zero; zero, negative, NaN, and infinite values are rejected. The default is `1`
(real time); `10` plays gaps ten times faster. Recorded gaps are not capped in
this version, so a long pause in the recording waits at the selected speed.

Replay itself never constructs a provider, calls the geocoder, reads
`SWEDAVIA_API_KEY`, or performs any network request. Default HTML exports make
no browser network requests; map-enabled exports make external requests only
after the user explicitly opts in to the approved OpenFreeMap tile service.

## Time behaviour

Analysis modes (`--plain`, `--json`, `--summary`) preserve the recorded
timestamps exactly. This is the right choice for comparing monitor windows,
evidence, and recorded track assessments.

The TUI needs current-looking ages. For each snapshot, `--tui` shifts recorded
timestamps by the delta needed to anchor that snapshot to wall-clock now after
pacing the recorded gap by `--speed`; it is not one constant shift for the whole
replay. Within-snapshot fix ages are preserved, while inter-snapshot gaps are
paced/compressed by `--speed`. Zero-value and missing (nil) timestamps are left
untouched, and the shift is not written back to the recording.

## Summary

Nearby `--summary` reports:

- schema, creation time, provider, location, radius, and interval;
- snapshot count and recorded duration;
- status counts and feed errors;
- distinct aircraft, peak aircraft per snapshot, and total observations;
- excluded fixes;
- monitor state counts, transitions, and peak comparable/degraded/cluster
  counts;
- first and last `possible_interference` time;
- whether the recording closed normally (`complete: true`).

Track `--summary` reports:

- schema, creation time, provider, query, callsign, resolved lookup, and
  interval;
- snapshot count and recorded duration;
- status counts and feed errors;
- distinct aircraft, peak displayed aircraft/retained rows, and observations;
- tracking-state, landing-estimate, and arrival-assessment counts;
- whether the recording closed normally (`complete: true`).

Warnings from an incomplete, truncated, or footerless recording are printed to
standard error.

## Privacy and size

A track recording contains flight identity, route, destination, position, and
any displayed airport/schedule information; a nearby recording contains the
search centre and aircraft positions. A city centre is unremarkable;
user-supplied coordinates or a tracked flight may reveal a location or flight of
interest. Recordings are local-only, explicitly requested, and contain no API
keys, environment variables, HTTP headers, or command line. Recordings and
exported data contain provider-derived information and remain subject to the
applicable provider terms and attribution requirements. When sharing recordings,
exports, terminal logs, or screenshots containing provider data, retain the
provider/provenance fields and include the required notices and links for the
sources present. For ADSB.lol public output, include a Produced Work notice such
as "Contains information from ADSB.lol, which is made available here under the
Open Database License (ODbL)" with links to https://www.adsb.lol and
https://opendatacommons.org/licenses/odbl/1-0/, and retain attribution to
ADSB.lol and its contributors; sharing a derived database additionally requires
ODbL 1.0 share-alike and derivative-database notice/availability obligations.
Cite ADSB.fi with a link to https://adsb.fi. For city searches, retain
Open-Meteo (https://open-meteo.com), its CC BY 4.0 license
(https://creativecommons.org/licenses/by/4.0/), and GeoNames
(https://www.geonames.org) attribution; the free hosted service remains
non-commercial under its terms (https://open-meteo.com/en/terms). Follow
Swedavia API terms for airport data. Track recordings may include adsbdb
reference routes, which have copying and redistribution restrictions and should
not be shared as a separate database without permission. See
[../README.md](../README.md#data-sources-and-attribution) for the authoritative
provider list and terms.

A typical nearby aircraft with navigation metadata is roughly 300–600 bytes of
JSON; track snapshots add route, tracking, ETA, arrival, and airport context.
At a 10-second cadence, 20–50 nearby aircraft per poll is roughly 4–11 MB per
hour, more during feed errors because retained rows are repeated. Compression
and rotation are not part of this version.

`replay --html` exports are self-contained local files, but they contain
recorded flight identity and query, positions, timestamps, altitude, speed, and
other location data; sharing an exported HTML file shares that location data.
Retain the source attribution and applicable provider terms when sharing it.
Map-enabled `--basemap openfreemap` exports disclose that opting in to the
basemap reveals the user's IP address and viewed map area to OpenFreeMap and its
infrastructure; before opt-in the HTML makes no external requests. The optional
basemap depends on the external OpenFreeMap service and may fail offline; the
local offline plot remains usable.

The optional `track --web` live page is served only on loopback behind a random
capability URL printed to stderr. Sharing that URL or token grants live access
to the tracked flight while the command runs; stopping the command ends the
session. The track TUI and nearby detail `w` key launch the same loopback live
page for that session and show `Web view: <URL>` in the event log. That page is
bounded to current-session history from session start, ends when the track TUI
quits or nearby detail is left, receives a new token/port for each new nearby
detail session, and is not available from replay or the nearby list. The live
page itself keeps state only in memory, writes no recording unless
`--record FILE` is supplied, and makes no external requests before explicit
OpenFreeMap basemap opt-in. After opt-in, basemap requests are restricted to
`https://tiles.openfreemap.org` and reveal the user's IP address and viewed map
area to OpenFreeMap and its infrastructure; the offline SVG plot remains usable
if the map fails. Reconnects receive full current live state, and live history
eviction or browser disconnects never truncate a `--record` file.

## Limitations

- Recordings contain post-filter displayed snapshots, not raw provider
  responses. Nearby aircraft rejected as stale, invalid, duplicate, or outside
  the radius, and raw track lookups rejected before a display snapshot, cannot
  be reconstructed. A separate raw-capture mode would be needed for decoder
  debugging.
- Track replay is snapshot preservation (Option 1): landing estimates, arrival
  assessments, and other derived fields are replayed as recorded and are not
  recomputed. Algorithm or threshold changes do not retroactively alter a
  recorded flight; recomputing them would require a separate input-replay mode.
- Interactive `r` recording requires a live interactive tracking dashboard or
  nearby detail view. Default `<query>.ndjson` and `<hex>.ndjson` paths are fixed
  for the session and in the current working directory; there is no arbitrary
  interactive output path prompt, path rotation, or overwrite. Mid-session start
  records the currently displayed snapshot as sequence 1 only after a tracker
  snapshot was received, so earlier displayed history is not reconstructed.
  Nearby detail recording captures the selected hex-track session rather than
  nearby-list polls, and nearby list `r` is intentionally disabled.
- The `track --web` live page and the TUI `w` key retain a bounded in-memory
  history (default 2000 fixes) from session start, drop old fixes from their
  viewport, and resynchronize full retained state on reconnect. That viewport
  truncation, SSE coalescing, and browser disconnects never remove snapshots
  from `--record FILE`; the live page is not a recording and cannot reconstruct
  snapshots from before it was opened. Closing the TUI/detail session cancels
  the temporary TUI-created server and closes connected SSE clients; nearby
  detail sessions get a new token/port each time.
- Nearby resolution is the polling cadence. At 10 seconds, a fast aircraft moves
  roughly 0.5–0.8 nm between points.
- Use `position_updated` for fix time. `checked_at` is when Aerolatch polled, not
  when the aircraft was there.
- Consecutive polls can carry the same fix; deduplicate by `position_updated`
  when drawing tracks.
- Integrity fields may be carried forward across fixes. A fresh fix does not
  prove the quality fields were refreshed.
- A recording retains enough position, timing, identity, motion, navigation,
  route, and assessment data for offline analysis of what Aerolatch displayed.
  It does not contain a basemap, airspace, receiver locations, or signal
  strength.
- A monitor cluster is an experimental feed pattern. It does not establish an
  interference source, a footprint, jamming, or spoofing.

See [experimental nearby GNSS monitor](measurements.md#experimental-nearby-gnss-monitor)
for the monitor rules and thresholds.
