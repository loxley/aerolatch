# Embedded Map Geodata

AeroLatch's offline map foundation uses a compact, deterministic subset of
Natural Earth 1:50m vector data embedded in the Go binary. The static renderer
in `internal/mapview` draws coastlines, country boundaries, the coverage ring
and the reference marker from this dataset without network access.

## Package layout

- `internal/geodata` contains pure dataset types, the compact format codec and
  deterministic generation logic. It has no `go:embed` dependency and can be
  imported by tools without compiling the embedded asset.
- `internal/geodata/embedded` is a normal, untagged package that embeds
  `assets/ne_50m_v5_1_2.bin` for coastlines/boundaries and
  `assets/ne_50m_admin_0_countries_v5_1_2.bin` for country labels, exposing
  lazy immutable `Load` and `LoadCountries`.
- `internal/geodata/cmd/gen_asset` and `internal/geodata/cmd/gen_countries`
  are normal, untagged generator commands. They import only the pure
  `internal/geodata` package, not the embedded package, so they can regenerate
  their assets even when the existing asset files are absent.
- `internal/geodata/testdata` contains small synthetic GeoJSON fixtures used by
  tests; raw Natural Earth GeoJSON is not committed.

## Source provenance and licensing

Source release: **Natural Earth v5.1.2** (`nvkelso/natural-earth-vector` tag
`v5.1.2`). The generator verifies both pinned files by exact byte size and
SHA-256 before parsing and fails closed on any mismatch.

| Dataset | Source file | Raw bytes | SHA-256 |
| --- | --- | ---: | --- |
| Land polygons | `ne_50m_land.geojson` | 1,636,166 | `e874b27a51d146452be360cafb3cc50c86001074a67d534113e6534682f9826b` |
| Land country boundaries | `ne_50m_admin_0_boundary_lines_land.geojson` | 760,189 | `2faac4f6b34386f3d21b6e018cf151f241f00e5c936d44dd17d7d9bfb147fa48` |
| Country polygons and labels | `ne_50m_admin_0_countries.geojson` | 3,083,490 | `3e458fc036ad0a66411f2c1e6cac49c5d7bfb81cb1123bc513b22511a2b7fdeb` |

Pinned source URLs:

- `https://raw.githubusercontent.com/nvkelso/natural-earth-vector/v5.1.2/geojson/ne_50m_land.geojson`
- `https://raw.githubusercontent.com/nvkelso/natural-earth-vector/v5.1.2/geojson/ne_50m_admin_0_boundary_lines_land.geojson`
- `https://raw.githubusercontent.com/nvkelso/natural-earth-vector/v5.1.2/geojson/ne_50m_admin_0_countries.geojson`

Natural Earth data is in the **public domain**. Credit is not required, but the
canonical courtesy credit is: **"Made with Natural Earth. Free vector and
raster map data @ naturalearthdata.com."** The raw GeoJSON source files are not
committed to this repository; only the generated compact asset is embedded.

## Regeneration

The generator accepts only the two local source GeoJSON files and never reads an
existing copy of the compact asset. Run it from the repository root:

```sh
go run ./internal/geodata/cmd/gen_asset \
  -land /path/to/ne_50m_land.geojson \
  -boundaries /path/to/ne_50m_admin_0_boundary_lines_land.geojson \
  -out internal/geodata/embedded/assets/ne_50m_v5_1_2.bin

go run ./internal/geodata/cmd/gen_countries \
  -countries /path/to/ne_50m_admin_0_countries.geojson \
  -out internal/geodata/embedded/assets/ne_50m_admin_0_countries_v5_1_2.bin
```

Both commands import only the pure `internal/geodata` codec and generator code,
so they do not compile `go:embed` and can regenerate their assets even if the
existing asset files are absent or deleted. They perform source size and
SHA-256 verification by default and exit with an error on mismatch; they make
no network requests. Output is deterministic for the pinned inputs and
toolchain.

## Compact asset format

`internal/geodata/embedded/assets/ne_50m_v5_1_2.bin` is a little-endian binary
file with a 32-byte header followed by a zlib-compressed payload
(`zlib.BestCompression`).

Header fields:

| Offset | Size | Field |
| ---: | ---: | --- |
| 0 | 8 | Magic `AEROGD01` |
| 8 | 2 | Format version (`1`) |
| 10 | 2 | Flags (`0`) |
| 12 | 4 | Quantization scale (`10000`, i.e. 1e-4 degrees) |
| 16 | 4 | Line count |
| 20 | 4 | Total point count |
| 24 | 4 | Uncompressed payload byte length |
| 28 | 4 | Compressed payload byte length |

The decompressed payload contains a sequence of lines:

1. One `uint8` layer identifier (`1` coastline, `2` country boundary).
2. An unsigned varint point count.
3. For each point, a longitude delta and a latitude delta as zigzag-encoded
   unsigned varints. Deltas are relative to the previous point in the same line,
   starting from `(0, 0)`. Quantized longitude is in `[-1,800,000, 1,800,000]`
   and quantized latitude in `[-900,000, 900,000]` (1e-4 degree resolution).

The decoder validates magic, version, flags, scale, count and length bounds,
zlib integrity, decoded length, varint truncation/overflow, line point counts,
coordinate range and trailing bytes. It rejects corrupt, truncated, overflowed
or malformed payloads. Decoding uses only the Go standard library and occurs
lazily through `sync.Once` in `embedded.Load`. The resulting `geodata.Dataset`
and `geodata.Line` values expose no mutable backing storage; coordinate access
returns decoded values rather than the internal quantized slices.

## Compact country asset format

`internal/geodata/embedded/assets/ne_50m_admin_0_countries_v5_1_2.bin` uses a
separate 40-byte little-endian header followed by a zlib-compressed payload
(`zlib.BestCompression`):

| Offset | Size | Field |
| ---: | ---: | --- |
| 0 | 8 | Magic `AEROCY01` |
| 8 | 2 | Format version (`1`) |
| 10 | 2 | Flags (`0`) |
| 12 | 4 | Quantization scale (`10000`, i.e. 1e-4 degrees) |
| 16 | 4 | Country count |
| 20 | 4 | Polygon count |
| 24 | 4 | Ring count |
| 28 | 4 | Total point count |
| 32 | 4 | Uncompressed payload byte length |
| 36 | 4 | Compressed payload byte length |

Each country record stores its stable ID (`ADM0_A3`, falling back to
`ISO_A3`), sanitized display name (`NAME`, falling back to `ADMIN`, with control
characters/whitespace collapsed while preserving diacritics), quantized default
label anchor (`LABEL_X`/`LABEL_Y`), polygon count, ring count per polygon, and
closed ring vertex lists as delta zigzag varints. Ring coordinates are
quantized to 1e-4 degrees. Holes are retained as rings and interpreted with the
even-odd rule. Ring longitude sequences crossing the antimeridian are unwrapped
and clipped into closed canonical rings within `[-180, 180]` so visible-region
tests remain accurate without distorting the dateline. The decoder validates
magic/version/flags/scale, count and length bounds, zlib integrity and trailing
bytes, string UTF-8/length/control constraints, duplicate IDs, ring closure,
nonzero area, coordinate ranges, totals and trailing payload bytes. Decoding is
lazy via `sync.Once` in `embedded.LoadCountries`; the returned `CountryDataset`
is immutable and safe for concurrent readers.

### Generation rules

- Supports GeoJSON `Polygon`/`MultiPolygon` rings for coastlines and
  `LineString`/`MultiLineString` lines for country boundaries.
- Validates every coordinate as finite and in range, closes land rings,
  removes consecutive duplicate points, and drops degenerate lines/rings.
- Splits segments that cross the antimeridian into open fragments at +/-180
  degrees. It never adds synthetic closure segments along the dateline; true
  source segments lying on +/-180 degrees are preserved.
- Quantizes to 1e-4 degrees before delta/zigzag varint encoding and zlib
  compression.

## Measured output

Generated from the pinned Natural Earth v5.1.2 inputs above:

| Measurement | Value |
| --- | ---: |
| Raw GeoJSON source bytes | 2,396,355 |
| Compact asset size | 283,573 bytes (276.9 KiB, below the 500 KiB ceiling) |
| Uncompressed payload size | 319,962 bytes |
| Coastline lines | 1,422 |
| Country boundary lines | 393 |
| Total lines | 1,815 |
| Total points | 80,433 |
| Asset SHA-256 | `0409b8b8ef545ee174f6bfb2c7ad411846d15728a31b14b883b8cd56bcfd583e` |
| Approximate retained decoded coordinates | 80,433 points x 8 bytes (~0.64 MB) plus ~0.06 MB line descriptors (~0.7 MB total) |
| Measured decode allocation | ~1.59 MB/op, ~2.8 ms/op (`BenchmarkDecodeEmbeddedAsset` in `internal/geodata/embedded`) |
| Measured cached frame materialization | ~5.8 µs/op (`BenchmarkStaticRenderCacheHitFrame` in `internal/mapview`) |

The compact asset is about 11.8% of the raw GeoJSON source size and 88.6% of
the uncompressed payload size.

### Country asset

| Measurement | Value |
| --- | ---: |
| Raw GeoJSON source bytes | 3,083,490 |
| Compact country asset size | 353,152 bytes |
| Uncompressed country payload size | 397,895 bytes |
| Countries | 242 |
| Polygons | 1,620 |
| Rings (including holes and split pieces) | 1,632 |
| Points | 99,613 |
| Country asset SHA-256 | `5b9b9dd7678d46617de665a788ad16d048f8e50472b5b228f5bfb2a8608912db` |
| Decode benchmark | ~4.1 ms/op, ~2.06 MB/op, 4,323 allocs/op (`BenchmarkDecodeCountryAsset`) |

## Offline guarantees

- Both coastline/boundary and country assets are compiled into the binary with
  `go:embed` in the normal `internal/geodata/embedded` package; runtime
  rendering performs no network access and no filesystem reads for geodata.
- No raw Natural Earth GeoJSON is committed; tests use the embedded asset and
  small synthetic GeoJSON fixtures under `internal/geodata/testdata/`.
- Source verification, decoding and rendering use only the Go standard library.
- The dataset is effectively immutable after lazy decoding and is safe for
  concurrent readers.

## Map labels and dynamic scenes

Country labels use the embedded country dataset for visible-region polygon
intersection, default-anchor preference and deterministic fallback candidate
ranking/clearance. Cold label planning conservatively culls country rings whose
geographic bounds cannot reach the viewport cap before projecting vertices;
visible-region intersection, candidates and collision handling remain
unchanged. Country polygons that contain the projection antipode are suppressed
instead of being rasterized as a false label across unrelated visible cells. No country names, coordinates or regional exceptions are
hardcoded in production rendering code; aircraft markers/callsigns, reported
track vectors, and the `⊕` reference crosshair are rendered by the pure Braille
scene renderer in `internal/mapview`; reported track-vector dots yield to the
reference crosshair cell. The nearby dashboard keeps the location
name and coordinates in its header lines; the map itself shows only the `⊕`
reference-centre crosshair with no on-map reference-location text. The
dashboard's separate `Scale` line reflects current camera zoom and is distinct
from the fixed provider search radius.

## Track map route primitives (Phase 3A)

Phase 3A adds reusable route/overlay primitives without wiring Track UI:

- `geo.SampleGreatCircleRoute` samples shortest great-circle arcs with bounded
  distance steps and exact endpoints, including antimeridian and high-latitude
  routes; antipodal/ambiguous, invalid and absurdly fine requests are rejected,
  including underflowing/very small step values that would exceed the sample
  bound before integer conversion. `geo.GreatCircleMidpoint` provides the
  spherical route focus for long-haul framing and prefers the same antipodal
  guards.
- `mapview.FitBounds` and `mapview.FitPoints` fit projected bounds/points with
  the existing Braille cell-aspect margin, normalising reversed bounds and
  handling degenerate/invalid inputs deterministically without changing
  `FitCamera`/coverage behavior. Aspect-aware exported variants
  (`FitBoundsWithCellAspect`, `FitPointsWithCellAspect`,
  `FitCameraWithCellAspect`) let callers match `SceneOptions.StaticOptions.CellAspect`
  while the default functions retain `DefaultCellAspect` output.
- `SceneOptions.Paths` accepts `PathOverlay` values: `PathReferenceRoute` is a
  dashed reference route (`RoleReferenceRoute`) while `PathObservedFlight` is a
  continuous observed flight path (`RoleObservedFlightPath`). `SceneOptions.Markers`
  accepts `MarkerOverlay` endpoint/origin/destination glyphs and labels
  (`RoleRouteEndpoint`/`RoleRouteLabel`). Paths break on projection antipodes,
  invalid points, oversized unsampled gaps, and segments whose projected
  separation is disproportionate to their geographic length (for example a
  ~486 NM chord straddling the projection antipode), preventing misleading
  cross-map chords; overlays remain below aircraft
  markers/callsigns and above collision-suppressed country labels, and never
  overwrite the `⊕` reference crosshair. These roles are additive; Nearby scenes
  without paths/markers render identically.
- `mapview.FitScaleBar`/`ScaleBar` provide pure exact/approximate scale wording
  (`Scale 20 nm` vs `Scale ~20 nm`) and help metadata noting AEQD scale is exact
  radially at the projection origin and approximate elsewhere, including when
  panned or on long-haul tangential distortion. `FitScaleBarWithCellAspect` and
  `FitScaleBarForLayoutWithCellAspect` accept the scene cell aspect for
  classification while default wrappers preserve existing output. Extreme
  finite camera scales are formatted safely (scientific notation for very
  large/small quanta) without int64 overflow, negative wording or `0 nm`.
  Existing Nearby scale styling is unchanged.
- Environment-gated preview tests can write deterministic Track Map scenes under
  an external directory for text/ANSI/PNG inspection; no Track UI behavior or
  recording/replay format changes are included in this phase.

## Track map scene adapter (Phase 3B)

Phase 3B adds the pure `internal/trackmap` adapter that maps an unchanged
`flight.Snapshot` plus viewport/camera/options into `mapview.SceneOptions` and
metadata for the future Track Map view. It has no terminal, theme, network, or
dashboard dependencies and does not change replay formats.

- Route resolution is shared with Track presentation through
  `flight.ResolveEffectiveRoute`: active matched Swedavia scheduled flights
  supply the airport route when fresh, otherwise the snapshot route supplies
  origin/destination, destination-only snapshots use the destination, and
  explicit user destination overrides always win for the effective destination
  while retaining reference destination metadata. Missing coordinates stay
  explicitly unavailable instead of fabricating geometry, and route source
  metadata stays empty when no effective route exists. Callers supply overall
  freshness through `BuildOptions.Stale`; stale matched Swedavia data is
  ignored with an explicit metadata message.
- Focus uses AEQD route-midpoint framing (`geo.GreatCircleMidpoint` and
  `mapview.FitPoints`), fits both endpoints and aircraft where safe, and
  excludes near-antipode points from framing and overlays with metadata
  messages. With no route endpoints and a valid aircraft position it centers on
  the aircraft with a neutral 50 nm local extent; with neither it returns
  explicit unavailable metadata.
- Aircraft mapping reuses the authoritative unique-aircraft and retained
  `LastObserved` semantics. Reported `Track` values alone may draw the track
  vector; calculated headings are never substituted.
- Static layers are always `LayerCoastlines | LayerBoundaries` (no coverage
  ring or reference crosshair); paths contain only `PathReferenceRoute` (no
  observed or historical trail). Scale metadata uses the Phase 3A
  `FitScaleBarForLayout`/`ScaleHelpText` exact/approximate wording, including
  width and body-height visibility; callers can pass an explicit map layout
  body height through `BuildOptions.ScaleBodyHeight` (zero/invalid falls back
  to the viewport height).

## Track map view (Phase 3C)

Phase 3C wires the Phase 3B adapter into the Track TUI without changing the
Nearby Map or replay formats:

- Track remains the default; `m` toggles a session-only Map view in live and
  replay modes. The shared Track header (identity, airline, route/progress,
  airport names and matched Swedavia block) remains visible; `a` toggles airport
  names in both modes. Help and theme-picker precedence are preserved (`Esc`
  closes help first; `m`/pan/zoom do not act while Help or the picker is open).
- Track Map calls `trackmap.BuildScene` with
  `BuildOptions{Stale: state == "STALE", ScaleBodyHeight: bodyHeight}`. Layers
  remain `LayerCoastlines | LayerBoundaries` only; paths remain
  `PathReferenceRoute` only (no observed/historical trail); the aircraft marker
  and reported `Track` vector are never substituted with calculated headings.
  There is no search-radius/coverage ring or reference crosshair.
- Map controls match Nearby Map: arrow keys and `h/j/k/l` pan (10-dot step),
  `+`/`=` and `-`/`_` zoom (1.25 factor), `0` resets the fit, and `m` toggles
  Track/Map. `f` toggles session-only Follow Aircraft in Map mode (ignored while
  Help/theme picker is open and inert in Track mode): enabling keeps current
  zoom and centers on a valid current aircraft; position updates recenter even
  when the route/projection signature is unchanged; zoom while following
  preserves follow/aircraft center and clamps scale without route-extent center
  clamping; panning or `0` disables follow (with `0` restoring route overview)
  and `f` off preserves current camera/zoom. Follow pauses without resetting the
  camera when the current position is missing/invalid/retained/ambiguous/near-
  antipode/map-unavailable or overall Track state is `STALE`; stale airport
  route data alone does not pause if a valid current position remains and state
  is not `STALE`. Pause preserves zoom (including zoom changes made while
  paused) and resumes automatically on a valid position. Route/projection/
  override changes, resize and airport-name header changes preserve follow/zoom
  and recenter/clamp relative to the new projection origin. A subtle `FOLLOWING`
  / `FOLLOWING PAUSED` indicator is shown in Map status/sidebar/strip without
  displacing essential warnings, with `[f]` Help/footer discoverability.
  Camera state is preserved across polling/callsign/freshness updates using a
  stable route/projection signature that excludes volatile fields; effective
  route/override changes, stale matched-Swedavia fallback, unavailable→available
  transitions and `0` refit when follow is off. Resize refits an untouched
  camera and clamps a user-adjusted one. Unavailable scenes and undersized
  panes show explicit placeholders/messages without fabricated geometry or stale
  camera metadata.
- Wide layouts (`>=100×24`) use a ~66% Braille map column plus a compact Map
  status sidebar with complementary fields only (altitude, ground speed,
  vertical rate, reported-track status, fix/contact, position/retained state,
  warnings/messages, scale and a concise `Dashed = reference, not flown path`
  note); route/identity/airline/route-progress/airport header content is not
  duplicated. The persistent technical legend (Braille/font requirements, no
  search ring/crosshair, reported-track details, projection and theme notes)
  lives in Help. Narrower/short layouts use a full-width map with a minimal
  metrics/status strip where space permits; essential warnings precede metrics/
  scale on tight strips. Unavailable warnings appear once (concise map
  placeholder plus sidebar, or placeholder plus strip, or in the placeholder
  when the strip height is zero/tiny) and are never repeated across map pane and
  sidebar/strip. Scale metadata is displayed from `Scene.Scale.Wording`/`Bar`
  when available (exact vs approximate) and hidden on short/compact layouts;
  Help includes `ScaleHelpText`. Neutral 50 nm aircraft-local fallback, missing
  endpoints/coordinates, retained/ambiguous/missing aircraft and near-antipode
  exclusions are surfaced in Map status and Help.
- Map role styling is centralized in the dashboard palette:
  `RoleReferenceRoute` uses the semantic accent color when color is enabled and
  remains distinguished by dashed Braille in monochrome/`NO_COLOR`;
  `RoleRouteLabel` uses the semantic accent in regular weight while
  `RoleRouteEndpoint` keeps accent emphasis and aircraft markers/callsigns remain
  bold; endpoints and labels sit above geography; `RoleCoastline*`/
  `RoleBoundary*`/`RoleCountryLabel` stay subdued; aircraft current/selected
  have the highest emphasis, retained is muted, and `RoleTrackVector` is
  distinct from the reference route. Help documents color vs NO_COLOR wording
  and the technical map/legend explanations. Nearby Map role styling/output is
  unchanged. No new theme tokens were added.
- `--photo` remains an opt-in Track-mode feature: Map mode hides the photo
  panel and does not start new photo lookups; in-flight results may cache and
  appear after returning to Track. `r` recording, `w` live web view, `Esc`
  return/cleanup, replay and resize behavior remain compatible in Map mode.

## Terminal rendering requirements

- Static map rendering uses Unicode Braille Patterns (`U+2800`–`U+28FF`) with a
  2x4 dot grid per terminal cell.
- The terminal and font must support Unicode Braille glyphs. **Nerd Fonts are
  not required**; any terminal/font with Braille Patterns coverage works.
- The map renders Braille only and has no glyph-mode toggle or forced map mode.
  In the nearby TUI the List view remains the default; **m** toggles an opt-in
  Map view. In the Track TUI the Track view remains the default; **m** toggles
  the opt-in Track Map view. List/Track remain available for terminals or users
  that cannot display Braille. Nearby Map coverage text keeps the distinction
  between the configured search radius and sampled observations explicit;
  Track Map never draws a search-radius/coverage ring or reference crosshair.
