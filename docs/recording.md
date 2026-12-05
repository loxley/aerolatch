# Nearby recording and replay

`nearby --record FILE` saves the nearby snapshots Aerolatch already displays.
`aerolatch replay FILE` reads them again without network access, using the same
plain, JSON, and TUI renderers and the experimental GNSS monitor.

Recordings are useful for:

- reproducing a monitor state sequence instead of waiting for the same traffic;
- comparing threshold changes against the same observations;
- deterministic fixtures for tests and layout checks;
- sharing a local observation sequence for review.

A recording is not a database, an archive service, or proof of interference. It
contains only what the feed returned and Aerolatch displayed.

## Record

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

Derived `interference` assessments are never stored. Replay recomputes them from
the recorded observations, so threshold changes can be tested against the same
inputs.

## Format

The file is newline-delimited JSON with one versioned header, one line per poll,
and a footer on a clean close.

```json
{"kind":"header","schema":"aerolatch.nearby/v1","created_at":"2026-12-05T19:20:00Z","provider":"ADSB.fi","location":{"name":"Stockholm","country":"Sweden","latitude":59.33,"longitude":18.07,"source":"city"},"radius_nm":40,"interval":"10s","app_version":"0.4.0"}
{"kind":"snapshot","seq":1,"snapshot":{"checked_at":"2026-12-05T19:20:10Z","location":{"name":"Stockholm","country":"Sweden","latitude":59.33,"longitude":18.07,"source":"city"},"radius_nm":40,"source":"ADSB.fi","status":"visible","aircraft":[{"hex":"4aca87","callsign":"SAS123","latitude":59.34,"longitude":18.07,"altitude_ft":8400,"on_ground":false,"position_updated":"2026-12-05T19:20:09Z","navigation_integrity":{"nic":8,"rc_m":186,"nac_p":11,"report_type":"adsb_icao"},"distance_nm":0.6,"bearing_deg":0,"direction":"N"}],"excluded":2}}
{"kind":"footer","snapshots":1,"last_checked_at":"2026-12-05T19:20:10Z","complete":true}
```

### Header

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

### Snapshots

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

### Footer

A footer reports the number of snapshots, the last poll time, and a completeness
flag:

- `complete: true`: the run closed normally (`--once`, `q`, Ctrl+C, or SIGTERM).
- `complete: false`: the run ended with an error after its last snapshot.
- No footer: the process crashed, was killed (for example with `SIGKILL` or a
  terminal close), or could not write the footer.

Replay warns for an incomplete or missing footer while keeping all complete
snapshots before it.

## Replay

```sh
aerolatch replay stockholm.ndjson
aerolatch replay stockholm.ndjson --json
aerolatch replay stockholm.ndjson --summary
aerolatch replay stockholm.ndjson --gnss-monitor
aerolatch replay stockholm.ndjson --tui --speed 10
```

| Mode | Behaviour |
|---|---|
| `--plain` (default) | Existing nearby plain renderer, one snapshot after another, original timestamps. |
| `--json` | Re-emit snapshots as newline-delimited JSON. With `--gnss-monitor`, include recomputed assessments. |
| `--tui` | Existing nearby dashboard, with timestamps shifted so replay starts now and gaps paced at `--speed`. |
| `--summary` | Aggregate statistics and monitor state transitions; no per-snapshot output. |

`--gnss-monitor` recomputes the monitor from recorded inputs. It is optional for
plain, JSON, and TUI modes. `--summary` always runs the monitor internally so it
can report state counts and transitions.

`--speed` is valid only with `--tui`. The default is `1` (real time); `10` plays
gaps ten times faster. Recorded gaps are not capped in this version, so a long
pause in the recording waits at the selected speed.

Replay never constructs a provider, calls the geocoder, reads
`SWEDAVIA_API_KEY`, or performs any network request.

## Time behaviour

Analysis modes (`--plain`, `--json`, `--summary`) preserve the recorded
timestamps exactly. This is the right choice for comparing monitor windows and
evidence.

The TUI needs current-looking ages. `--tui` shifts every recorded timestamp by a
constant so the first snapshot starts now, preserving relative gaps and fix
ages. The shift is not written back to the recording.

## Summary

`--summary` reports:

- schema, creation time, provider, location, radius, and interval;
- snapshot count and recorded duration;
- status counts and feed errors;
- distinct aircraft, peak aircraft per snapshot, and total observations;
- excluded fixes;
- monitor state counts, transitions, and peak comparable/degraded/cluster
  counts;
- first and last `possible_interference` time;
- whether the recording closed normally (`complete: true`).

Warnings from an incomplete, truncated, or footerless recording are printed to
standard error.

## Privacy and size

A recording contains the search centre and aircraft positions. A city centre is
unremarkable; user-supplied coordinates may reveal a location of interest.
Recordings are local-only, explicitly requested, and contain no API keys,
environment variables, HTTP headers, or command line.

A typical aircraft with navigation metadata is roughly 300–600 bytes of JSON.
At a 10-second cadence, 20–50 aircraft per poll is roughly 4–11 MB per hour, more
during feed errors because retained rows are repeated. Compression and rotation
are not part of this version.

## Limitations

- The recording contains post-filter snapshots, not raw provider responses.
  Aircraft rejected as stale, invalid, duplicate, or outside the radius cannot be
  reconstructed. A separate raw-capture mode would be needed for decoder
  debugging.
- Resolution is the polling cadence. At 10 seconds, a fast aircraft moves roughly
  0.5–0.8 nm between points.
- Use `position_updated` for fix time. `checked_at` is when Aerolatch polled, not
  when the aircraft was there.
- Consecutive polls can carry the same fix; deduplicate by `position_updated`
  when drawing tracks.
- Integrity fields may be carried forward across fixes. A fresh fix does not
  prove the quality fields were refreshed.
- The recording retains enough position, timing, identity, motion, and
  navigation data for a future map of what Aerolatch observed. It does not
  contain a basemap, airports, airspace, receiver locations, or signal strength.
- A monitor cluster is an experimental feed pattern. It does not establish an
  interference source, a footprint, jamming, or spoofing.

See [experimental nearby GNSS monitor](measurements.md#experimental-nearby-gnss-monitor)
for the monitor rules and thresholds.
