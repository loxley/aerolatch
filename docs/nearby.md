# Nearby aircraft

`aerolatch nearby` searches around a fixed reference point. It does not detect or
follow your device's position. Radius and distances are **nautical miles**; one
nautical mile is 1.852 km. Bearings are from the reference point clockwise from
true north, independently of the aircraft's own ground track.

## Choose the reference point

Supply exactly one of:

```sh
# City or postal code, with an optional ISO two-letter country filter.
./aerolatch nearby --city Stockholm --country SE --tui

# A specific place ID from a previous ambiguous search.
./aerolatch nearby --place-id 2673730 --tui

# Precise coordinates. Both flags are required; zero is valid.
./aerolatch nearby --lat 59.33 --lon 18.07 --tui
```

City searches use Open-Meteo's `/v1/search`, and place IDs use `/v1/get`. Results
include region, country, and coordinates. Up to ten candidates are requested;
exact city-name matches are preferred over prefix suggestions. If more than one
matches, interactive non-JSON commands open a location picker.
Use arrows or `j`/`k`, then Enter; Esc, `q`, or Ctrl+C leaves the picker.
Piped output and JSON commands never prompt: an ambiguity error lists candidate
`--place-id` values and no aircraft requests are made. Try a more specific city
query or `--country` to narrow a search.

The geocoder is called once per invocation, not on every aircraft refresh or when
returning from the detail screen. No persistent location file is written.
Coordinates bypass geocoding. City coordinates are representative city points,
not the user's exact position or necessarily the geographical centre.

Location data: [Open-Meteo](https://open-meteo.com/en/docs/geocoding-api) /
[GeoNames](https://www.geonames.org). The free Open-Meteo hosted service is for
non-commercial use under its [terms](https://open-meteo.com/en/terms); its
location data is [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/) and
requires attribution, a licence link, and a link to https://open-meteo.com next
to displayed locations ([licence](https://open-meteo.com/en/licence)). Retain
GeoNames credit with a link to https://www.geonames.org
([terms](https://www.geonames.org/export/)).

## Search and output options

| Flag | Default | Meaning |
| --- | --- | --- |
| `--radius` | `25` | Integer radius, 1–250 nautical miles |
| `--interval` | `10s` | Delay after a response, 5 seconds to 24 hours |
| `--timeout` | `15s` | Per-request timeout, greater than zero and at most 5 minutes |
| `--provider` | `adsb.lol` | `adsb.lol` or `adsb.fi` |
| `--swedavia` | `auto` | Optional selected-aircraft airport enrichment; `auto` or `off` |
| `--tui` | off | Interactive nearby list and detailed tracking |
| `--photo` | off | Opt-in Airport-Data.com photo in selected-aircraft detail; requires `--tui`; the nearby list never shows or requests photos |
| `--once` | off | One area response and exit |
| `--json` | off | Newline-delimited JSON snapshots |
| `--gnss-monitor` | off | Experimental cross-aircraft navigation-degradation monitor |
| `--record` | off | Write nearby snapshots to a new NDJSON recording file |
| `--no-cache` | off | Bypass the persistent OurAirports cache for this invocation |
| `--refresh-airports` | off | Revalidate the persistent OurAirports cache instead of using a fresh entry |

`--tui` requires terminal input and output and cannot be combined with `--once`
or `--json`. `--no-cache` and `--refresh-airports` cannot be combined; see
[OurAirports cache](airport-cache.md) for cache location, validation, and stale
fallback behavior. For example:

```sh
./aerolatch nearby --city Stockholm --country SE --radius 50 --once
./aerolatch nearby --lat 59.33 --lon 18.07 --provider adsb.fi --once --json
./aerolatch nearby --city Stockholm --country SE --tui --gnss-monitor
```

`--gnss-monitor` uses the navigation metadata already returned by the area
request; it makes no extra requests. It needs repeated reports from several
aircraft and reports **possible** interference only when sustained drops overlap
across at least three aircraft. A `--once` result always has insufficient data.
Press `?` in the nearby list for the current evidence and thresholds. See
[experimental nearby GNSS monitor](measurements.md#experimental-nearby-gnss-monitor)
for the rules, states, and limitations.

`--record FILE` writes the displayed nearby snapshots to a new versioned NDJSON
file. It refuses to overwrite an existing file and makes no extra requests.
Ctrl+C closes the recording cleanly; a fatal run error is marked incomplete.
Nearby plain, JSON, and TUI replay recompute interference only when
`--gnss-monitor` is supplied; nearby `--summary` always computes the monitor
internally, and track replay has no monitor recomputation. See
[recording and replay](recording.md) for the format, replay modes, privacy, and
limitations.

The area APIs are:

- ADSB.lol: `/v2/point/{lat}/{lon}/{radius}`.
- ADSB.fi: `/v3/lat/{lat}/lon/{lon}/dist/{radius}`. Its deprecated v2 area endpoint
  is not used. ADSB.fi's personal/non-commercial terms and attribution apply;
  see [its API documentation](https://github.com/adsbfi/opendata).

Each poll is one area request, not one request per aircraft. Timeouts, transient
errors, and HTTP 408/429/5xx use exponential retry backoff, respecting Retry-After.
Other HTTP client errors stop polling. `--once` does not retry. ADSB.fi requests
are spaced by at least one second across list/detail transitions, with server
Retry-After cooldowns preserved. View changes cancel and join the previous poller.

## ADSB.lol API key

ADSB.lol accepts an optional API key through `ADSB_LOL_API_KEY`, using a
placeholder value such as `your-adsb-lol-api-key`. The trimmed key is sent only
in the `x-api-key` HTTP header on nearby area and selected-aircraft detail
requests to `api.adsb.lol`. It is optional: unset or blank means no header, and
ADSB.fi, geocoding, adsbdb, and other services never receive it. Keyed ADSB.lol
requests do not follow HTTP redirects, so redirect responses fail safely without
forwarding the key. The key is not written to URLs, output, logs, errors, or
recordings; replay, help, and version do not use it. Never commit or share the
key. Existing backoff and `Retry-After` handling still apply; shared or free
capacity may return HTTP 429, and `--once` does not retry.

## Dashboard layout and navigation

The nearby dashboard (`AEROLATCH / NEARBY`) adapts to the terminal size while
keeping the same controls and data semantics. Header and footer rows span the
viewport width with one-cell outer margins, right-aligning the fresh-aircraft
badge to the viewport edge; body content remains capped at 116 columns.
Wide terminals (at least 100 columns and 24 rows) use a borderless
master-detail layout: nearest-first,
two-line rows show callsign/identity and telemetry, while the selected-aircraft
preview updates immediately with identity, type, registration, hex, distance,
altitude/surface state, ground speed, bearing, and fix age in 2×2 metric cards;
the preview callsign uses the accent cyan tone. The selected row is marked by
**▸** and a distinct full-row surface, never colour alone. Medium terminals
show the same text list inline above a condensed selected-aircraft summary
(identity, ALT/GROUND, GS, distance, bearing, and fix age), prioritizing visible
aircraft rows. Compact terminals keep condensed rows and a compact preview
containing the selected identity plus altitude/GROUND, ground speed, distance,
bearing, and fix age. The header badge shows the fresh-aircraft count; the
provider information line keeps source, non-fresh status, and fetched age
without repeating that count, falling back to a compact non-fresh status plus
fetched age at the 38-column minimum. Stopped sessions apply **STOPPED**
consistently across the badge, provider line, list status, and retained-state
placeholders; misleading retry countdowns are suppressed after stop while the
error reason and **NOT CURRENT** non-selectable evidence remain visible. Lists
expose their visible `rows X–Y/N` range when scrolling or paging, updating with
selection and page changes. Terminals
smaller than 38×14 show a resize prompt. Missing measurements show
**unavailable**, and on-ground reports show **GROUND**. Help, expiry/retained
**NOT CURRENT** warnings, GNSS evidence, attribution links, and the footer
controls remain available, with narrow fallbacks when full URLs do not fit.
Attribution and keyboard footer rows are anchored at the bottom, with body rows
padded or truncated above them. Footer and help controls use bracketed Title
Case key hints with three-space separators and width-prioritized fallbacks.
Normal List footer is
`[↑↓] Select   [Enter] Track   [T] Theme   [m] Map   [?] Help   [q] Quit`; at
60 columns it is `[↑↓] Select   [T] Theme   [m] Map   [?] Help   [q] Quit`, and
at 38×14 `[↑↓] Select   [?] Help   [q] Quit`. Map footer is
`[m] List   [←↑↓→] Pan   [+/-] Zoom   [0] Reset   [Tab] Aircraft   [Enter] Track   [T] Theme   [?] Help   [q] Quit`
where width permits; at 60 columns it is
`[m] List   [←↑↓→] Pan   [+/-] Zoom   [?] Help   [q] Quit`, and at 38×14
`[m] List   [?] Help   [q] Quit`. Help footer is
`[? / Esc] Close Help   [q] Quit`. Where space permits, replay footer is
`[↑↓] Select   [Enter] Unavailable   [T] Theme   [m] Map   [?] Help   [q] Quit`,
with `[Enter] Unavailable` in the subtle unavailable tone; at 60 columns the
unavailable action falls back to subtle `Replay` metadata
(`[↑↓] Select   [T] Theme   [?] Help   [q] Quit   Replay`), and at 38×14 to
`[↑↓] Replay   [?] Help   [q] Quit`. Help retains arrow/j/k and Ctrl+C
aliases plus `Enter unavailable in replay` guidance.

- **↑↓ / j k:** select an aircraft; **Page Up/Down**, **Home/End:** navigate rows.
- **Enter:** open the existing detailed radar dashboard using the selected hex.
- **T:** open the shared theme picker to preview candidates live; Enter applies
  and saves, Esc restores the theme active when opened (not available in the
  place picker, which starts with the resolved startup theme).
- **Esc in detail:** returns to the nearby list; if help is open, close it
  first.
- **? / Esc:** open/close nearby help.
- **q / Ctrl+C:** quit from either screen and restore the terminal.

### Map view

List remains the default nearby view. Press **m** to toggle between List and
Map; the map footer starts with `[m] List` so the return action is always
visible. The toggle is ignored while help or the theme picker is open. The map
shows the same fixed search radius (`Map · <radius> nm search radius`) and
explicitly states `outside search radius not sampled`: panning and zooming only
change the viewport and never add observations or issue provider/detail
requests. Coverage wording such as `observations may be incomplete` is kept in
help where space permits. Map actions do not recompute dashboard freshness,
distance, or bearing; the map uses each row's existing nearby fields, reported
ground `track` only (never a calculated-heading fallback), and the shared
selection/row order.

The map reference marker **⊕** is the configured search-centre crosshair, not
your position. The map itself shows no reference-location name text at any
viewport size; the existing location name, coordinates, and city/coordinate
disclaimer remain in the Nearby header lines above the map. Country labels come
from the embedded Natural Earth public-domain dataset and avoid aircraft where
possible.
Braille marker precedence is selected **◉**, retained/non-current **○**,
on-ground **■**, current **●**; callsigns suppress on collision but markers
remain, and selected/retained/ground states are distinguishable without colour.
Retained, error, stopped, and unavailable rows are never selectable; only fresh
current rows can open detail with Enter under the same predicate as List. The
map renders Unicode Braille Patterns `U+2800`–`U+28FF`; **Nerd Fonts are not
required**, and no glyph-mode toggle or forced map mode is added — List remains
available for terminals or users that cannot display Braille.

A compact distance scale line (`Scale <nm> nm ├────┤`) appears in the map
column/body where usable space permits: at 120×32, 80×24, and 60×18, and hidden
on compact 38×14 to preserve map space. It reflects the current effective map
camera zoom (nautical miles per horizontal Braille dot; one Braille cell is two
dots) using a deterministic nice nautical-mile quantum and proportional bar
length, and recomputes on zoom, reset, and resize. The `Scale` label is
deliberately distinct from the fixed provider search radius (`Map · <radius> nm
search radius` / outside-radius wording): zooming the scale does not change the
provider query, coverage, or data.

Wide terminals split the map beside the existing selected-aircraft detail
preview and metric cards. Medium and compact terminals show a full-width map
with a one-line selected-aircraft strip; if the map pane is too small, an
explicit placeholder is shown while the footer stays anchored. Map mode and the
map camera survive List/Map toggles and List/Map/detail returns. A resize refits
an untouched camera and clamps a user-adjusted one; changing the reference
point or radius resets the camera to fit. Map controls:

- **←↑↓→ / h j k l:** pan the map.
- **+ / =**, **- / _:** zoom in / out; **0:** reset to fit the search area.
- **Tab / Shift+Tab:** cycle aircraft in shared List row order.
- **Enter:** open the existing detail dashboard when available (unavailable in
  replay, matching List).
- **T:** theme picker; **? / Esc:** open/close map help; **q / Ctrl+C:** quit.

There is no **g** toggle. Map help documents controls, aircraft priority,
callsign suppression, country/Natural Earth credit, Braille/Unicode font
requirements, search radius versus observation coverage, that the scale bar
reflects current zoom while the search radius stays fixed, and that `⊕` is the
configured search-centre crosshair, not the user's physical position.

Selection follows the hex, not the row number, as distance sorting changes. When
the selected aircraft disappears or expires, Enter cannot silently follow another
aircraft; use an arrow key to choose again. Returning from detail keeps the prior
selection if it is still present in the new area response.

Detail is physical-aircraft tracking by hex. The selected observation appears
immediately as **LAST OBSERVATION / NOT CURRENT**, with its original timestamps,
until the first detail response arrives. A blank broadcast callsign stays blank;
the header separately retains a clearly labelled **last-known callsign**.

When a callsign is known, an independent background lookup tries to resolve its
airline and origin/destination using adsbdb. Successes are cached for 30 minutes
and failures for five minutes within that inspection, with a bounded cache.
Changing callsign clears/refetches the reference and cancels any superseded
lookup; late replies cannot replace the new aircraft/callsign context. When the
current callsign is absent or observations are historical, an available route is
labelled **Last-known reference**. Unknown references remain unavailable without
stopping telemetry or keyboard input.

These are reference mappings, not confirmed dated services or airport reports.
A resolved destination is supplied to the **same tracker and estimators used by
normal flight tracking**, with `adsbdb` reference provenance. Once usable airport
coordinates and telemetry are available, distance, phase, rough touchdown, and
arrival evidence populate just as they do with `track`. A reference arriving
after the first live response re-evaluates that fix without another API request,
changing its timestamps, or manufacturing additional surface/approach evidence.
While the destination is unresolved, a bounded history of actual live reports
(up to 128 reports / ten minutes) preserves observations for the initial binding.
Those reports are replayed through the shared estimators at their original times,
so a delayed route response does not lose an observed approach or landing. This
pending history is cleared across nonblank callsign changes and is not carried
from one bound destination into another.

The hex lock and measurement history survive route updates. Destination changes
and callsign-reference invalidation reset destination-dependent ETA/arrival
evidence and ground dwell, preserving the physical aircraft identity and an
already-triggered next-leg guard. Blank callsigns retain the last matching
reference; a different nonblank broadcast immediately prevents the old reference
from being used, even while the replacement lookup is pending.

Touchdown can still be withheld for the same reasons as normal tracking, such as
stale telemetry, movement away from the destination, or missing measurements.
An airborne report is shown as **AIRBORNE**, with **Surface: not observed** until
there is surface evidence. To choose a destination explicitly instead, use:

```sh
./aerolatch track --hex 4aca87 --destination ARN --tui
```

The same terminal session stays open while changing views. Only the active view
polls, so returning to nearby starts a fresh area query. Detailed tracking history
is scoped to that inspection; closing it does not persist a flight session.

During requests the footer shows **Fetching aircraft** or a **Waiting for provider**
countdown. Reference resolution has its own status in the header/help. Esc/q/Ctrl+C
cancel work without waiting for HTTP timeouts or cooldowns. Rendering uses a
shared palette and never reads terminal input for colour detection: `COLORFGBG`
provides a light/dark hint when available, with dark as the fallback. Theme
precedence is CLI `--theme` > `AEROLATCH_THEME` > saved configuration > `auto`;
the saved preference is read only on TUI paths, and explicit CLI/environment
overrides continue to win on later launches even after saving another theme in
the picker. The picker shows applied and preview state separately (markers,
labels, status line), immediate live preview, candidate swatches, and a sample
metric preview with altitude and ground-speed sparklines where space permits;
failed saves keep the picker open with a sanitized reason and
`[Enter] Retry   [Esc] Cancel` actions. Locally defined custom themes under
`<app config root>/themes` follow the same TUI-only discovery, validation,
picker, and restart rules; invalid files produce stderr warnings and saved
missing or invalid custom themes fall back to `auto`. See
[TUI themes](themes.md) for the config path table, persistence safety, custom
schema and examples, and picker details.

## Aircraft photos

`--photo` is opt-in for selected-aircraft detail in the Nearby TUI and requires
`--tui`. The nearby list itself never displays photographs and makes no
Airport-Data.com requests. When an aircraft’s detail view has a stable
registration or mode-s hex, the layout is wide enough, and the terminal
supports a real image protocol (Kitty, Sixel, or iTerm2; never HalfBlocks), the
shared Track detail view looks up one Airport-Data.com thumbnail using
registration first and falling back to mode-s hex. Narrow/short layouts,
unsupported protocols, loading/failure/stale states, Help/picker/scrolled
views, and leaving detail omit the image.

The caption beneath a displayed image reads
`Photo: <photographer> · airport-data.com` (falling back to
`Unknown photographer`), and Help includes the sanitized attribution and
original photo page link. Results and failures are cached in memory for up to
eight identities within the same Nearby TUI session and are not shared across
CLI invocations; returning to the list or selecting another aircraft removes
the previous image and ignores pending/late results. Photo lookup does not
change adsbdb behavior, JSON, recordings, or polling.

```sh
./aerolatch nearby --city Stockholm --country SE --tui --photo
./aerolatch nearby --lat 59.33 --lon 18.07 --tui --photo
```

The list shows no photo; press Enter on an aircraft to open Track detail and
load its photo, and Esc to return to the list (the photo is removed). A live
aircraft whose Airport-Data.com record has a thumbnail and a supported terminal
with enough width are required; see the README aircraft photo section for local
usage and verification-status details.

## Swedavia airport information

When `SWEDAVIA_API_KEY` is exported and `--swedavia auto` is used, selecting an
aircraft enables the same Swedavia watcher/matching rules as normal tracking.
The resolved route discovers a covered destination's arrivals board, or a covered
origin's departures board. For example, **SFT → ARN** selects Arlanda arrivals;
**CPH → AMS** has no Swedavia coverage. No airport requests are made for the area
list or for uncovered routes.

```sh
./aerolatch nearby --city Stockholm --country SE --tui
./aerolatch nearby --city Stockholm --country SE --swedavia off --tui
```

The background worker matches and pins a dated leg using operating/codeshare
flight numbers, callsign, and available aircraft registration, while tracking
continues by hex. Current callsign/registration conflicts prevent an unrelated
record from being applied. Missing, ambiguous, failed, or stale airport data is
labelled accordingly. A covered route with no key shows **Swedavia: no key**;
other waiting/coverage/opt-out states are visible in the footer/help.

Airport I/O is independent of live-position polling and its retry waits. Checks
continue using the retained aircraft identity when ADS-B is no longer visible.
The existing five-/15-/30-/60-minute watcher refresh rules and API backoff apply;
nearby polling does not fetch a board every ten seconds. One credential-scoped
client/cache is shared across all selections in the browser session. Leaving
detail cancels and joins airport work; cancelled requests are not cached as
failures for later selections. A changed route/flight context discards the old
airport selection and ignores cancelled responses.

The primary view shows **Airport: LANDED (Swedavia)** and board-direction
scheduled/estimated/reported-actual times separately from **Inferred: POSSIBLE
LANDING/LIKELY LANDED/UNKNOWN**. A current matched Swedavia departure/arrival
header shows Actual in preference to Estimated (when both exist), uses no `~` on
airport times so they stay distinct from Rough Touchdown, and lists terminal and
gate when available. An airport arrival never fabricates a position, a surface
fix, or corroborating ADS-B evidence. The matched flight airline overrides the
reference route airline when present. When width forces it, the compact ARRIVAL
summary keeps inferred status, phase, and airport status visible (for example
`ARRIVAL Airborne · Approach | Swedavia: ACTIVE`); if needed, optional wording
is dropped and up to two width-safe lines preserve inferred status, airport
status, and `Last` stale markers without ellipsis.
A fresh matched airport route supplies dated destination provenance to the shared
tracker, and reported terminal/diversion states use its existing inference rules.

See [Swedavia setup, coverage, dates, matching, and quotas](swedavia.md).

## Freshness and distance

Only valid six-digit ICAO hex addresses with valid coordinates and position times
no more than **90 seconds old** or **5 seconds ahead** are included. When a contact
time exists, it must meet the same age limits. Unknown measurement values stay
unavailable, not zero. Surface reports show **GROUND**; they do not establish a
landing. Non-ICAO addresses are excluded because detail navigation uses ICAO hex.

The freshest usable fix per hex is selected, then the radius is checked locally.
Rows are sorted by great-circle distance, with hex as a deterministic tie-break.
Fixes expire from the TUI between polls as the clock advances; screen ticks,
scrolling, and help do not make network requests.

On errors, previous rows can be shown under **NOT CURRENT** with their original
fix times. These rows are not selectable. Successful empty results clear the
previous list. No results means no fresh valid positions in the feed and radius,
not proof that there are no aircraft nearby. Distance is not slant range or a
prediction of visibility; clouds, terrain, altitude, and receiver coverage matter.

## JSON fields

Each snapshot includes:

- `checked_at`, `source`, `status` (`visible`, `empty`, `retrying`, or `error`).
- `location`: name, optional place ID/region/country, latitude, longitude,
  `source` (`city` or `coordinates`), and optional `data_source`.
- `radius_nm`, `aircraft`, and `excluded` (unusable, out-of-radius, or duplicate
  records excluded from this response).
- Each aircraft's existing reported fields, plus `distance_nm`, `bearing_deg`,
  and the eight-point compass `direction`. `bearing_deg` is observer-relative;
  `ground_track_deg` is the aircraft's direction of movement.
- On failure, optional `error`, `retry_at`, `last_observed`, and `last_seen_at`.
  Retained records are separate from the empty current `aircraft` array.
- With `--gnss-monitor`, optional `interference`: state, reason, caveat, aircraft
  counts, observation window, and sustained evidence. See
  [experimental nearby GNSS monitor](measurements.md#experimental-nearby-gnss-monitor).

Detailed inspection snapshots additionally separate `inspection` metadata
(last-known callsign/observation time, reference status/callsign/error, and request
progress) from raw aircraft fields. Metadata updates do not refresh the live
`checked_at` or aircraft position timestamps.
`inspection.swedavia_status` identifies configuration/discovery state or the
current report match. The existing `airport_report` schema carries airport data.

No location prompts, progress messages, or attribution banners are written into
JSON output. Location provenance and live-provider attribution are carried in the
data, with human-readable provider/location notices and links in plain/TUI
output and sharing guidance in the documentation.
