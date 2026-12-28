# Calculated fallback measurements

Tracking automatically calculates missing ground speed, ground track, and a
barometric vertical trend from recent live observations. This is local math:
no additional API requests, subscription keys, or dependencies are needed.

Reported measurements always win, including valid zero values. Absolute altitude,
position, contact times, and air/ground flags remain feed measurements. A missing
altitude is not reconstructed from latitude/longitude.

## Observation requirements

The processor follows one unique ICAO hex address, independent of callsign. It
retains up to 64 distinct observations within two minutes, but calculations use
only fresh observations no more than 90 seconds old. Fixes/available contact times
more than five seconds ahead of the local clock are rejected.

- **Ground speed:** at least two fixes spanning 10–90 seconds. Sum great-circle
  distances between observations and divide by elapsed hours for knots.
- **Ground track:** final great-circle bearing of recent displacement, clockwise
  from true north. This is direction of recent movement, not nose or magnetic
  heading. Suppress direction below 0.03 nm displacement or 5 kt, including when
  reported speed says the aircraft is slower than 5 kt.
- **Vertical rate:** at least three finite barometric altitude samples spanning
  30–90 seconds, including altitude at the latest accepted fix. Fit altitude against
  elapsed time with centered least squares and convert the slope to feet/minute.
  This is an approximate altitude-derived trend, not instantaneous vertical speed.
  The feeds do not timestamp altitude independently, so positions act as sampling
  times. Cached fixes do not become new altitude samples when fields change.

At the default 30-second polling interval, speed/track normally become available
after the second suitable fix and vertical trend after the third (about a minute).
`--once` has no prior observation history and normally cannot calculate fallbacks.

## Quality and continuity

Repeated cached positions add no samples and never refresh calculation age.
An existing valid window can be reused while its samples remain fresh; its original
end timestamp is preserved. Stale/out-of-order or invalid observations withhold
calculations. Empty results, request failures, scheduled waiting, and ambiguous
matches break numeric continuity; recovery requires new distinct fixes. A cached
pre-gap fix cannot become a new baseline just because it reappears.

Aircraft changes and air/ground-state transitions reset the history. The first
surface fix cannot inherit averaged approach speed. Ground movement may subsequently
be calculated from ground observations, but no vertical trend is calculated on the
surface. Calculated low speed never creates an on-ground flag.

Consecutive position jumps above 1,200 kt are rejected and restart collection.
Altitude jumps/trends above 12,000 ft/min discard altitude continuity without
discarding otherwise valid horizontal movement. These are plausibility limits,
not calibrated error bounds; GPS noise, turns, barometric pressure, and sampling
gaps still affect accuracy. Raw feed values are preserved even when unusable by
an estimator.

## Consumers and display

The dashboard and plain output use effective values: reported first, calculated
only when the reported field is missing. Calculated numbers carry `~`:

```text
Ground speed: ~144 kt (calculated, 30s)
Ground track: ~90 ° (calculated, 30s)
Vertical rate: ~-1000 ft/min (calculated, 1m0s)
```

The dashboard uses `~144 kt`. When the rendered speed sparkline includes
calculated points, the Ground Speed label shows `SPD~ · ~ calc` in card mode or
`GROUND SPD~` in compact rows; the detail-row sparkline remains full-width.
Missing values and coverage gaps remain dots, not interpolated or zero-filled
measurements. `?` lists sources, observation windows, counts, methods, ages, and
reasons for unavailable fallbacks.

ETA and approach-only arrival assessment can use calculated speed/track/vertical
trend and expose `calculated_inputs` in their results. An approach records whether
its last speed was reported or calculated. These remain rough/inferred results.

**Surface-based landing corroboration and the subsequent-departure guard continue
to use reported fields.** Explicit surface reports remain necessary. A calculated
average speed cannot override reported speed, disqualify an otherwise accepted
missing-speed surface report, fabricate touchdown, or change airport-reported status.

## JSON provenance

Existing raw fields retain their values or `null`:

```json
{
  "ground_speed_kt": null,
  "ground_track_deg": null,
  "vertical_rate_ft_min": null,
  "calculated": {
    "ground_speed": {
      "value": 144.1,
      "unit": "kt",
      "window_start": "2026-10-20T12:00:30Z",
      "window_end": "2026-10-20T12:01:00Z",
      "samples": 2,
      "method": "position_path_distance / elapsed_time"
    }
  }
}
```

`calculated` may contain `ground_speed`, `ground_track`, `vertical_rate`, and an
`unavailable` map explaining missing fallbacks. Each measurement has its own window
and sample count: horizontal and altitude windows can differ. `window_end`, not
fetch time, determines age. No numeric fallback is emitted with insufficient data.
If all fields are reported, the calculated object is normally omitted.

Historical `last_observed` aircraft retain their original calculation provenance;
their values are not promoted to current telemetry. History exists only during
the current tracking session.

## Feed navigation integrity

ADSB.lol and ADSB.fi can include position integrity, accuracy, and source
metadata in the aircraft response. Aerolatch preserves it without making extra
requests. Plain tracking output and the dashboard show a summary; press `?` in
the dashboard or nearby aircraft detail for the field definitions and sources.
The nearby list remains compact.

Tracking and nearby JSON include an optional `navigation_integrity` object on
each aircraft, including any retained observations under `last_observed`.

| Feed field | JSON key | Meaning |
|---|---|---|
| `nic` | `nic` | Navigation Integrity Category: position containment category. Zero gives no usable bound. |
| `rc` | `rc_m` | Feed-reported containment radius in metres. Zero means unknown. This is not a measured position error. |
| `nac_p` | `nac_p` | Navigation Accuracy Category for position. |
| `sil`, `sil_type` | `sil`, `sil_type` | Source Integrity Level and its basis (`perhour`, `persample`, or `unknown` when supplied). |
| `version` | `adsb_version` | ADS-B version; zero is a valid version. |
| `type` | `report_type` | Feed report/source classification, e.g. `adsb_icao`, `mlat`, or `adsr_icao`. The existing aircraft `type` field still holds the model code. |
| `mlat`, `tisb` | `mlat_fields`, `tisb_fields` | Lists of fields the feed attributes to multilateration or TIS-B, when non-empty. |

Unavailable or malformed fields are omitted independently; a reported zero
stays zero. A source attribution for speed does not establish the source of the
coordinates. Empty or missing source lists are not proof that all fields came from
ADS-B, and ADS-B integrity values do not establish the quality of an MLAT position.

The position timestamp applies to the fix, not to all accompanying metadata:
the feeds do not provide independent timestamps for each integrity field. These
fields are informational. They do not change tracking, ETA, or landing
assessment, and they cannot establish GNSS jamming or spoofing.

## Experimental nearby GNSS monitor

`nearby --gnss-monitor` compares navigation reports already collected by nearby
polling. It works in plain, TUI, and JSON modes and makes no additional requests.
The history is in memory for the current nearby run. Entering aircraft detail
pauses area polling; returning to the list starts a new baseline. A `--once`
result always has insufficient data. Use the default 10-second polling interval
or a similar cadence: polls more than two minutes apart cannot confirm a drop.

- Use fresh, timed `adsb_icao` fixes with NIC or NACp. Fixes ahead of the local
  clock and positions explicitly attributed to MLAT/TIS-B do not contribute.
  An attribution for an unrelated field (such as speed) does not exclude the
  position. If an integrity field itself is attributed to MLAT/TIS-B, ignore it.
- Compare each field to the same aircraft's best previous report in the past
  ten minutes: highest NIC and NACp, smallest positive containment radius.
  With no comparable baseline, an aircraft does not count towards the minimum.
  Missing values and a radius of zero do not count as a drop. An explicit NIC
  or NACp of zero can count as a drop from a positive baseline.
- Initial thresholds are a NIC drop of at least two categories, a NACp drop of
  at least three, or a containment radius at least twice the baseline and at
  least 500 m. A drop in the same field must persist on distinct fixes from
  separate polls spanning at least 20 seconds. Duplicate fixes do not extend
  evidence. Recovery, an unusable or absent report, or a feed gap breaks the
  affected evidence interval. Retained rows from failed polls do not contribute.
- The monitor checks for a common overlap among sustained drops across at
  least three aircraft inside the last 120 seconds. History is capped at 256
  aircraft; new aircraft are admitted in nearby list order as capacity allows.
  Aircraft without usable reports for over five minutes are dropped from history.

The optional JSON `interference` object contains these states:

| State | Meaning |
|---|---|
| `insufficient_data` | Fewer than three aircraft have comparable baselines and current reports. |
| `no_degradation` | Enough comparable aircraft, with no sustained drops observed. This does not establish that the area is free of interference. |
| `degradation_observed` | Sustained drops without a common overlap across three aircraft. |
| `possible_interference` | Sustained drops overlap across at least three aircraft. The cause is unknown. |

JSON includes the observation window, aircraft counts, and sustained evidence:
each aircraft's hex, degraded fix times, field values versus baseline, and
whether it was part of the largest overlapping group. `valid_until`, when
present, is the earliest time a comparable fix or contact ages out; the TUI
also clears the current assessment when polling stops. Press `?` on the nearby
list for a compact evidence summary.

The thresholds are experimental and have not been calibrated against real
multi-aircraft events. Feed metadata has no independent field timestamps, so
distinct fixes can still carry forward the same quality fields. Shared feed
effects or individual aircraft issues can produce similar patterns, and loss of
positions can leave the monitor without usable data. A cluster does not establish
an interference source, a footprint, jamming, or spoofing.

To reproduce a monitor sequence without waiting for the same traffic, record the
nearby run with `--record` and replay it with `--gnss-monitor`. See
[recording and replay](recording.md).
