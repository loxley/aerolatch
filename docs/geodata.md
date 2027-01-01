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
  `assets/ne_50m_v5_1_2.bin` and exposes lazy immutable `Load`.
- `internal/geodata/cmd/gen_asset` is a normal, untagged generator command. It
  imports only the pure `internal/geodata` package, not the embedded package,
  so it can regenerate the asset even when the existing asset file is absent.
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

Pinned source URLs:

- `https://raw.githubusercontent.com/nvkelso/natural-earth-vector/v5.1.2/geojson/ne_50m_land.geojson`
- `https://raw.githubusercontent.com/nvkelso/natural-earth-vector/v5.1.2/geojson/ne_50m_admin_0_boundary_lines_land.geojson`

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
```

The command imports only the pure `internal/geodata` codec and generator code,
so it does not compile `go:embed` and can regenerate the asset even if
`assets/ne_50m_v5_1_2.bin` is absent or deleted. The command performs source
size and SHA-256 verification by default and exits with an error on mismatch;
it makes no network requests. Output is deterministic for the pinned inputs and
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

## Offline guarantees

- The asset is compiled into the binary with `go:embed` in the normal
  `internal/geodata/embedded` package; runtime rendering performs no network
  access and no filesystem reads for geodata.
- No raw Natural Earth GeoJSON is committed; tests use the embedded asset and
  small synthetic GeoJSON fixtures under `internal/geodata/testdata/`.
- Source verification, decoding and rendering use only the Go standard library.
- The dataset is effectively immutable after lazy decoding and is safe for
  concurrent readers.

## Terminal rendering requirements

- Static map rendering uses Unicode Braille Patterns (`U+2800`–`U+28FF`) with a
  2x4 dot grid per terminal cell.
- The terminal and font must support Unicode Braille glyphs. **Nerd Fonts are
  not required**; any terminal/font with Braille Patterns coverage works.
- Phase 1 renders Braille only and has no glyph-mode toggle or forced map mode.
  The existing aircraft list remains available for terminals or users that
  cannot display Braille.
