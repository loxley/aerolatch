# OurAirports cache

`aerolatch track` and `aerolatch nearby` can resolve airport metadata from the
public-domain **OurAirports** CSV. To avoid downloading the dataset for every
invocation, airport lookups use a small per-user persistent cache. OurAirports
provider attribution and data provenance are unchanged; see the
[OurAirports data notice](../README.md#data-sources-and-attribution).

## Scope and exclusions

The cache contains only the OurAirports CSV reference payload and its HTTP
validators/timestamps. It never stores aircraft telemetry, live positions,
flight routes, nearby search locations, API keys, credentials, recordings, or
other user inputs. It is separate from the TUI theme configuration under the
config root.

Each Track or Nearby invocation also keeps one parsed in-memory airport index.
All `--destination` and Swedavia airport geometry lookups in a Track invocation
share it, as do all selected-aircraft detail inspections in a Nearby browser
session. Subsequent lookups in the same invocation do not re-read the cache,
re-download the CSV, or re-parse it.

## When the cache is used

Cache construction is lazy: creating the cache or its CLI wiring performs no
directory read/write, cache-file creation, or OurAirports CSV download. No disk
or network cache work happens until an actual OurAirports airport metadata
lookup is required.

Ordinary flight-number tracking whose adsbdb reference route already supplies
destination coordinates and elevation does not use the OurAirports cache or
download the CSV; it uses the adsbdb destination for ETA and arrival
calculations. Nearby `--city`/`--country` place searches likewise do not use the
OurAirports cache and their place results are never cached.

The cache benefits:

- `track --destination` overrides, especially direct
  `--callsign`/`--hex`/`--registration` tracking or missing/wrong adsbdb
  destination metadata, where OurAirports supplies destination metadata.
- Swedavia airport geometry resolution in Track and selected-aircraft detail
  inspections in Nearby TUI.
- Repeated invocations within the 24-hour TTL, including conditional
  revalidation and stale fallback across the 7-day window.

## Location and format

The cache directory is `<user cache root>/aerolatch/ourairports`, containing a
single `airports.cache` file:

- Linux and other Unix-like systems (Go `os.UserCacheDir`):
  `$XDG_CACHE_HOME/aerolatch/ourairports/airports.cache`, or
  `$HOME/.cache/aerolatch/ourairports/airports.cache` when `XDG_CACHE_HOME` is
  unset.
- macOS: `$HOME/Library/Caches/aerolatch/ourairports/airports.cache`.
- Windows: `%LocalAppData%\aerolatch\ourairports\airports.cache`.

The cache directory is created with mode `0700`; the cache file and temporary
files use mode `0600` where the platform supports POSIX permissions. Creation
and writes are best effort and respect platform permission/rename limitations.

The user/platform cache root (`os.UserCacheDir`) may itself be a symlink or have
symlinked ancestors. The application-owned `aerolatch` and `ourairports`
directories beneath it must be real directories, not symlinks or non-directory
files. For an explicit cache-directory override, the final directory is
application-owned and is rejected if it is a symlink or existing non-directory,
while symlinked ancestors are allowed. App-owned directory symlinks are never
followed, read, written, replaced, or removed; lookup falls back to network-only
operation and emits the degradation diagnostic described below.

Cache use is strictly best effort:

- A readable fresh cache is used according to the freshness rules even when the
  cache directory is read-only, with no HTTP request and no warning.
- A write or replacement failure (including rename failure, a 304 rewrite
  failure, a read-only/unavailable directory, or metadata-size limits) still
  returns the downloaded/validated data in memory, preserves the previous valid
  cache file, and never makes the lookup fail solely because of the cache.
- An inaccessible, unsafe, or unreadable cache falls back to network-only
  operation. The cache never attempts `chmod`/`chown` permission escalation on
  existing directories or files and never falls back to alternative disk
  storage locations. Missing cache directories may still be created best effort
  with `MkdirAll` when needed.
- A concise, sanitized, single-line degradation warning is emitted through the
  CLI stderr diagnostic callback at most once per invocation, sharing the
  once-per-invocation guard with the stale-cache warning. It contains a generic
  reason, never paths, keys, or other user data, and does not change stdout,
  plain output, or JSON schemas. It is emitted for an unsafe/unavailable
  app-owned cache directory, cache read I/O failures other than a normal
  not-exist miss, and write/replace failures. It is not emitted merely because
  the cache directory/file does not exist yet or because `--no-cache` was
  supplied.

Example degradation diagnostic:

```text
OurAirports: warning: persistent airport cache degraded: cache write failed
```

The file is one JSON metadata line terminated by a newline, followed by the raw
UTF-8 OurAirports CSV bytes. The JSON metadata records `schema` (currently `1`),
`source_url`, UTC RFC3339 `fetched_at` and `validated_at`, optional `etag` and
`last_modified`, and the payload's `payload_bytes` and `payload_sha256`. ETag
and Last-Modified values are each capped at 4 KiB and the metadata header at
16 KiB; the CSV payload is capped at 64 MiB, matching the direct download
limit.

Readers reject cache-file symlinks and non-regular files, oversized files or
headers, and metadata with an unsupported schema, a different source URL,
invalid or future timestamps, oversized validators, a payload size/hash
mismatch, missing required CSV columns, or malformed CSV. Invalid regular cache
files and cache-file symlinks are ignored/removed best effort, followed by a
network attempt; corrupt data is never used. Removal never follows a symlink.
Malformed or invalid cache-file contents keep this silent recovery behavior;
degradation warnings are reserved for unsafe/unavailable app-owned directories,
read I/O failures, and write/replace failures.

## Validation, conditional requests, and stale fallback

Cache freshness is based on the last successful validation (`validated_at`):

- A fresh cache (less than 24 hours old) is used with no HTTP request.
- An expired cache (24 hours or older), or any cache with `--refresh-airports`,
  triggers one conditional refresh attempt. If the cached metadata has an ETag,
  the request sends `If-None-Match`; if it has Last-Modified, it sends
  `If-Modified-Since`. With neither validator it performs a full GET.
- A `304 Not Modified` response updates `validated_at` and any returned
  validators, atomically rewrites the cache, and reuses the cached CSV payload.
- A `200 OK` response is fully read, parsed, and validated before replacing the
  cache or in-memory index. A successful replacement updates the timestamps,
  validators, payload size, and SHA-256.

There are no automatic retries for HTTP 429 rate limits or any other refresh
failure; each refresh is one attempt per invocation (a later lookup in the same
invocation reuses the loaded index or recorded failure). HTTP error attribution
and `Retry-After` behavior are preserved when an error is surfaced.

If a refresh fails (network/timeout, 429, another non-200/304 status, invalid or
oversize CSV), valid cached data may be used as a stale fallback only when its
last successful validation is at most 7 days old. If it is older than 7 days,
stale data is not used and the refresh error is returned. A failed refresh or
replacement never overwrites or removes the last valid cache.

When stale or cached data is used after a failed refresh, the invocation emits
one concise, sanitized, single-line diagnostic on stderr, for example:

```text
OurAirports: warning: using stale cached airport data (last validated 2026-12-23T12:00:00Z; refresh failed: OurAirports: HTTP 503 Service Unavailable)
```

Fresh hits, no-cache runs, and runs that do not use stale data do not emit this
stale-data warning. Stdout JSON and plain output schemas are unchanged.

## Atomic updates and concurrency

Rewrites create a uniquely named temporary file in the cache directory, write
metadata and payload, `Sync`, close, and atomically rename it over
`airports.cache`. Temporary files are removed on failure, and directory sync is
attempted best effort on Unix. If writing or renaming fails, the previous valid
cache remains intact, a successfully fetched dataset is still usable for the
current invocation, and the one-per-invocation degradation warning is emitted.
Temporary names are unique across processes, so no cross-process lock is
required; readers validate schema, URL, size, hash, and CSV before use. Stale
temporary files older than 24 hours are removed best effort only when they are
regular files; symlinks are never followed.

## Flags and manual deletion

Both flags are available on `track` and `nearby` and cannot be combined:

| Flag | Behavior |
| --- | --- |
| `--no-cache` | Bypass persistent cache reads and writes for this invocation. The CSV is fetched over the network and reused from the in-memory index within the invocation, but no cache file is written. |
| `--refresh-airports` | Ignore the fresh-cache shortcut and conditionally revalidate or replace the persistent cache. Normal stale-fallback rules apply if the refresh fails. |

Delete `airports.cache` (or the `ourairports` cache directory) at the path above
to clear the cache manually. It is recreated on the next successful lookup.
`aerolatch` does not automatically delete a valid cache.

## Tests

Automated tests use temporary directories, injected clocks/limits/warning
callbacks, and local HTTP test servers; they never read or write the real user
cache directory. The existing direct provider path (`provider.Airports` without
a cache) remains disk-free.
