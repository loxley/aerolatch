# TUI themes

`aerolatch track --tui`, `aerolatch nearby --tui`, and `aerolatch replay --tui`
share one theme system. The default `auto` theme preserves the existing
adaptive dashboard appearance. Explicit themes use fixed palettes and
paint a full-viewport dashboard canvas.

## Theme names

Theme IDs are the canonical CLI values. Input is trimmed and case-insensitive;
display names are labels, not additional CLI aliases.

| Theme ID | Display name | Classification |
| --- | --- | --- |
| `auto` | Auto | Adaptive |
| `catppuccin-latte` | Catppuccin Latte | Light |
| `catppuccin-frappe` | Catppuccin Frappé | Dark |
| `catppuccin-macchiato` | Catppuccin Macchiato | Dark |
| `catppuccin-mocha` | Catppuccin Mocha | Dark |
| `tokyo-night` | Tokyo Night | Dark |
| `nord` | Nord | Dark |
| `gruvbox-dark` | Gruvbox Dark | Dark |
| `gruvbox-light` | Gruvbox Light | Light |
| `solarized-dark` | Solarized Dark | Dark |
| `solarized-light` | Solarized Light | Light |
| `dracula` | Dracula | Dark |

`auto` follows the existing `COLORFGBG` light/dark hint and falls back to the
deterministic dark presentation when no usable hint exists. Explicit themes
have fixed light or dark classifications.

## Selection

`--theme <name>` is available on `track`, `nearby`, and `replay` when `--tui` is
active. `AEROLATCH_THEME` supplies the same value when the flag is omitted.

Selection precedence is **CLI flag > `AEROLATCH_THEME` > saved configuration > `auto`**:

- Names are trimmed and matched case-insensitively (`  NoRd  ` selects `nord`).
- A blank or whitespace-only `AEROLATCH_THEME` is treated as unset and falls
  through to the saved theme; with no saved preference it resolves to `auto`.
- An explicitly supplied blank `--theme` is rejected.
- `--theme` without `--tui` is rejected on all three commands.
- `AEROLATCH_THEME` is ignored entirely on non-TUI paths, including validation
  errors for an invalid environment value.
- Unknown CLI/environment names fail with an error listing the available themes.
- Validation happens before network requests, geocoding, file open, or other
  external work.
- Configuration is read only on TUI paths; non-TUI commands do not read the
  configuration file.

```sh
./aerolatch track NSZ4366 --provider adsb.fi --tui --theme catppuccin-mocha
AEROLATCH_THEME=tokyo-night ./aerolatch nearby --city Stockholm --country SE --tui
./aerolatch replay stockholm.ndjson --tui --theme solarized-light
```

When omitted, the flag and environment fall back to the saved theme and then to
`auto`. Explicit CLI or environment overrides retain precedence on later launches
even after saving a different theme in the runtime picker. Remove the override
(or unset `AEROLATCH_THEME`) to fall back to the saved preference; explicitly
setting `--theme auto` or `AEROLATCH_THEME=auto` is still an override and forces
`auto`.

## Configuration and persistence

Aerolatch stores the preferred TUI theme in `config.json` under the per-user
application config root derived from `os.UserConfigDir()` plus `aerolatch`:

| Platform | App root | Config path |
| --- | --- | --- |
| Linux / other Unix | `$XDG_CONFIG_HOME/aerolatch` (or `$HOME/.config/aerolatch` when `XDG_CONFIG_HOME` is unset) | `<root>/config.json` |
| macOS | `$HOME/Library/Application Support/aerolatch` | `<root>/config.json` |
| Windows | `%AppData%\aerolatch` | `<root>\config.json` |

The top-level JSON object currently supports `"theme": "<canonical ID>"`.
Unknown top-level settings are preserved when saving a valid config object.

At startup, a missing, unreadable, malformed, non-object, non-string-theme, or
unknown-value theme configuration is treated as no saved preference and falls
back to `auto` without blocking startup. Saving is stricter: Aerolatch never
silently overwrites a malformed, unreadable, non-object, or non-string-theme
existing configuration file; it returns a clear error and leaves the original
file untouched. A missing file is created. A valid object is updated with the
new theme while preserving unknown settings.

Saving is best-effort atomic: the app directory uses mode `0700` and the
config/temporary file uses mode `0600` where supported by the platform; JSON is
encoded, `Sync`ed, closed, and `os.Rename`d over `config.json`; a best-effort
parent directory `Sync` is attempted where supported, and the temporary file is
removed on any failure. On Unix, `os.Rename` replacement is atomic. Go documents
non-Unix rename as non-atomic; Windows relies on replace semantics, and an
interrupted or crashed write may leave a hidden temporary file. Where
restrictive permissions are not supported, platform defaults or limitations may
apply.

Only a successful Enter in the runtime picker writes configuration; opening or
navigating the picker does not write. `auto`, all 11 built-in IDs, and valid
locally defined custom theme IDs are supported.

## Custom themes

Custom themes are optional top-level JSON files at
`<app config root>/themes/<id>.json`, using the same application config root as
`config.json`. Theme directories are read only on TUI paths; a missing themes
directory is normal. Non-`.json` entries and dotfiles are ignored, and
subdirectories are not traversed. The filename stem is the canonical theme ID:
1–32 ASCII characters matching `^[a-z0-9]+(-[a-z0-9]+)*$`. Built-in theme IDs
and `auto` are reserved. Aerolatch reads at most 64 candidate theme files and
at most 16 KiB per file. Symlinks, non-regular entries, oversized or unreadable
files, and invalid themes are skipped with sanitized warnings on stderr before
TUI startup. Files are read beneath the themes directory with `os.OpenRoot`.
There are no includes, URLs, templates, command execution, environment
interpolation, or writes to theme files.

The optional custom-theme schema is:

- `name` (required): string, trimmed, non-empty, at most 48 runes, and with no
  control characters.
- `extends` (optional): canonical ID of an explicit built-in palette (not
  `auto`, an unknown ID, or another custom theme). When present, `colors` must
  contain non-empty overrides applied over that built-in palette.
- `colors` (required): object of color tokens. Without `extends`, it must
  provide all 12 tokens with no defaults: `canvas`, `surface`,
  `surfaceSelected`, `rule`, `ink`, `muted`, `subtle`, `accent`, `brand`,
  `good`, `warn`, `bad`.
- Top-level field names and color token names are exact and case-sensitive.
  Color values must be strict `#RRGGBB` strings; hex case is accepted and
  normalized to uppercase.
- A strict token-level JSON decoder rejects duplicate keys at every object
  level, unknown or incorrectly capitalized fields/tokens, wrong value types,
  malformed JSON, non-object roots, and trailing data.

Inherited themes apply their overrides over the built-in palette; standalone
themes use all 12 declared tokens. Classification is derived from the resolved
`canvas` using WCAG relative luminance: luminance `>= 0.5` is **Light**,
otherwise **Dark**. An inherited theme is classified from its resolved canvas,
never from the base theme's classification. Resolved palettes for both forms
must pass the same contrast and distinctness thresholds listed below.
Diagnostics quote sanitized relative filenames and field paths and include
actionable reasons such as missing token lists or contrast ratios.

Valid custom entries are appended after built-ins in deterministic ID order and
appear automatically in the `T` picker with derived classification, swatches,
live preview, applied/preview state, scrolling, persistence, and Escape restore.
Saving stores the canonical custom ID in `config.json`; a restart resolves and
applies it. Removing or invalidating a saved custom theme file falls back safely
to `auto` (with a warning for invalid files), preserves the existing
`config.json`, and allows a later picker save to replace the theme without
recreating or modifying any theme file. Custom-to-custom inheritance and live
reload are not supported.

Examples: [Harbor Night](themes/examples/harbor-night.json) inherits from
`tokyo-night` with accent and brand overrides; [Rosé Pine Dawn](themes/examples/rose-pine-dawn.json)
is a standalone 12-token light theme. Rosé Pine Dawn is included only as a
custom-theme example, not as a built-in Aerolatch theme.

### Rosé Pine Dawn example provenance

`rose-pine-dawn.json` adapts upstream Rosé Pine Dawn palette values for
Aerolatch's contrast and readability thresholds. All contrast adjustments
preserve the upstream hue family through lightness adjustment:

- `canvas`: upstream base `#FAF4ED` unchanged.
- `surface`: upstream overlay `#F2E9E1` instead of upstream surface `#FFFAF3`
  (upstream surface is about 1.05:1 against base, below AeroLatch's 1.08:1
  canvas/surface spacing; overlay gives about 1.10:1).
- `surfaceSelected`: upstream `highlightMed` `#DFDAD9` contrast-adjusted to
  `#DDD7D6` for at least 1.18:1 against surface.
- `rule`: upstream `highlightHigh` `#CECACD` unchanged.
- `ink`: upstream `text` `#464261` from the published palette page and
  `palette.json` unchanged (not `source/index.ts`).
- `muted`: upstream `subtle` `#797593` contrast-adjusted to `#6A6783` for at
  least 4.5:1 against canvas and surface.
- `subtle`: upstream `muted` `#9893A5` contrast-adjusted to `#8A8498` for at
  least 3.0:1 against canvas and surface.
- `accent`: upstream `pine` `#286983` unchanged.
- `brand`: upstream `iris` `#907AA9` contrast-adjusted to `#785F94` for at
  least 4.5:1 against canvas and surface.
- `good`: upstream `foam` `#56949F` contrast-adjusted to `#42717A` for at
  least 4.5:1 against canvas and surface.
- `warn`: upstream `gold` `#EA9D34` contrast-adjusted to `#975D10` for at
  least 4.5:1 against canvas and surface.
- `bad`: upstream `love` `#B4637A` contrast-adjusted to `#A44F67` for at
  least 4.5:1 against canvas and surface.
- Upstream `rose` `#D7827E` is unused.

Upstream attribution: [Rosé Pine palette](https://rosepinetheme.com/palette/)
and [rose-pine/palette](https://github.com/rose-pine/palette), commit
`92af52b465ab6e47437aca223c9b8d3009a2023b`. `palette.json` supplies the
published palette values; `source/index.ts` at that revision supplies the
`highlightLow`, `highlightMed`, and `highlightHigh` roles and contains a
differing Dawn `text` value (`#575279`), while the example uses `#464261` from
the published palette page and `palette.json`. MIT License, Copyright (c)
mvllow. These are example custom-theme palette values only; Aerolatch is not
affiliated with or endorsed by Rosé Pine.

## Runtime theme picker

Uppercase `T` opens a shared compact picker in Track, the Nearby list, Nearby
aircraft detail, Track replay, and Nearby replay. If help is open, `T` closes
it first. The place picker starts with the resolved startup theme but has no `T`
picker. The picker replaces the dashboard body, keeps the live header and
attribution footer, and uses picker-specific key hints.

- **↑ / ↓ or k / j:** move the preview cursor and immediately preview that
  candidate palette across the whole TUI.
- **Enter:** apply and persist the canonical theme ID, then close on success.
  This also persists from replay.
- **Esc:** restore the theme active when the picker opened, write nothing, and
  close.
- **q / Ctrl+C:** retain existing quit and cleanup behavior.
- Other keys are ignored while open, including `r`, `w`, `?`, Enter aircraft
  selection, `T`, and Nearby detail `Esc` return.
- Picker key hints use
  `[↑↓] Preview   [Enter] Apply & Save   [Esc] Cancel   [q] Quit` on wide
  layouts and compact
  `[↑↓] Preview   [Enter] Save   [Esc] Cancel   [q] Quit` where space is
  constrained. At the minimum supported width the compact Save, Cancel, and
  Quit hints wrap across a reserved two-line footer without splitting any key
  chip.

Applied state and preview state are distinct and never communicated by color
alone: the applied theme has an applied marker and label (for example `◆` and
`applied`) while the preview cursor row has its own marker and label (for
example `▸` and `preview`). A status line shows `Applied: X · Preview: Y` (or
`(same)` when both are the same), adapting at narrow widths. Candidate rows show
a four-cell swatch of the candidate's accent, brand, good, and warn colors where
space permits (shorter at narrow widths), the display label, and
`Adaptive`/`Light`/`Dark` classification.

Where space permits the picker shows a clearly marked sample metric preview
using the previewed palette with representative surface styling, altitude and
ground-speed sparklines (`GOOD`-tone altitude and accent-tone ground speed),
neutral `32,000 ft` and `412 kt` values, and semantic `GOOD`/`WARN`/`BAD`
labels. It appears beside the list on wide layouts, in a compact stacked form
at medium sizes, and is omitted when too narrow or short. Short heights scroll
the list around the selection with a `Themes X–Y/N` range. Picker state survives
resizing, and the normal minimum-size resize prompt still takes precedence.
`NO_COLOR` and limited-color terminals degrade swatches to plain blocks while
labels and markers keep meaning.

A failed save keeps the picker open, retains the preview and applied state, and
shows a sanitized inline error with the actionable reason while omitting long
config or temporary paths, such as `Could not save config: <reason>` or compact
`Save failed: <reason>`, followed by the shared bracketed actions
`[Enter] Retry   [Esc] Cancel` (wrapped onto a separate line when needed); Enter
retries and Esc cancels/restores. Tracking, polling, recording, playback, live
web launch, and aircraft selection are unchanged while the picker is open.

## Rendering behavior

`auto` preserves the existing `COLORFGBG` light/dark adaptive tokens and leaves
the terminal default background untouched; only the existing card and panel
surfaces apply backgrounds. Existing `auto` output remains unchanged.

Explicit and custom themes:

- Ignore `COLORFGBG`.
- Paint a full-viewport dashboard canvas across every cell of Track, all Nearby
  layouts, aircraft detail, the place picker, help/evidence views, resize
  prompts, and replay.
- Preserve layout, content, labels, selected-row distinction, and surface
  emphasis; only the palette and full-canvas background change.
- Retain `auto` behavior for terminal-color capability conversion through
  Bubble Tea's color profile handling, including `NO_COLOR` and limited-color
  terminals. `NO_COLOR` removes color and background SGR while keeping text and
  decorations.
- Do not permanently modify terminal settings and do not issue terminal
  background-color (OSC 11) queries.
- Restore the terminal after normal exit, cancellation, and terminal resizing.

### Place picker

The interactive Choose Location place picker follows the same semantic styling as
the other TUIs: an `AEROLATCH / CHOOSE LOCATION` brand header (`brand` for
`AEROLATCH`, `muted` for the location suffix, with compact width fallback), a
muted matching-location subtitle that shortens on narrow widths (for example
`Several places match. Pick one.` at 38 columns), location rows on normal
surfaces, and a selected row on the selected surface with an accent bold `▸ `
marker and label. At 80+ columns each row keeps the approved one-line layout
(label, coordinates, ID). Below 80 columns, when body height permits four or
more lines and the complete coordinate/ID detail fits the content width, rows
render as two lines on one surface: marker plus label above a coordinate/ID
detail line aligned beneath the label. When the full detail cannot fit, or the
terminal is very short, rows fall back to compact one-line layouts that
prioritize the full ID before label and coordinates, preserving distinguishable
duplicate labels. Its footer is
bottom-anchored with a blank separator and the bracketed hints
`[↑↓] Select   [Enter] Choose   [Esc / q] Quit`; narrow widths wrap whole hint
chips onto additional rows. `auto` keeps the adaptive palette and terminal
default canvas, while explicit and custom themes paint the full viewport canvas.
The picker starts with the resolved startup theme and has no `T` theme picker.

## Contrast and readability

All 11 built-in explicit palettes and valid custom palettes must pass
deterministic contrast validation against their own canvas, surface, and
selected-row surface tokens. Custom palettes are validated at load time with
the same rules the built-in tests enforce. The required thresholds are:

| Token(s) | Background | Minimum contrast ratio |
| --- | --- | --- |
| `ink` | `canvas`, `surface`, `surfaceSelected` | 4.5:1 |
| `muted`, `accent`, `brand`, `good`, `warn`, `bad` | `canvas`, `surface` | 4.5:1 |
| `muted`, `accent` | `surfaceSelected` | 3.5:1 |
| `subtle` | `canvas`, `surface` | 3.0:1 |

Validation also requires `canvas`, `surface`, and `surfaceSelected` to be
distinct (with at least 1.08:1 canvas/surface and 1.18:1 surface/selected
spacing) and `good`, `warn`, and `bad` status colors to be distinct. Explicit
and custom palettes derive
`border=rule`, `title=accent` bold, and `dim=muted`; explicit themes ignore
`COLORFGBG`, including for these structural styles. The thresholds are
deterministic contrast checks, not a guarantee of legibility for every terminal
configuration.

## Palette provenance and attribution

Only palette color values are embedded in Aerolatch (in
`internal/dashboard/theme_palettes.go`); no upstream code or assets are bundled.
Some token values are contrast-adjusted from official roles, as listed below.
The projects are MIT-licensed (Gruvbox is MIT/X11 per its README) and are not
affiliated with or endorsing Aerolatch. Full third-party notices are in
[THIRD_PARTY_NOTICES.md](../THIRD_PARTY_NOTICES.md).

| Family / themes | Upstream source consulted | Commit | License and copyright |
| --- | --- | --- | --- |
| Catppuccin (`catppuccin-latte`, `catppuccin-frappe`, `catppuccin-macchiato`, `catppuccin-mocha`) | [catppuccin/palette](https://github.com/catppuccin/palette) `palette.json`; canonical project [catppuccin/catppuccin](https://github.com/catppuccin/catppuccin) | `07d02aa110ef9eb7e7427afca5c73ba9cf7f8ebd` | MIT, Copyright (c) 2021 Catppuccin |
| Tokyo Night (`tokyo-night`) | [tokyo-night/tokyo-night-vscode-theme](https://github.com/tokyo-night/tokyo-night-vscode-theme) `README.md` color palette table (moved from the `enkia` organization) | `7c0f11eaef322f293621ca7befe462214b7ea468` | MIT, Copyright (c) 2018-present Enkia |
| Nord (`nord`) | [nordtheme/nord](https://github.com/nordtheme/nord) `src/nord.css` | `1cef71605416a222e57225b544540ce0fcec18d4` | MIT, Copyright (c) 2016-present Sven Greb |
| Gruvbox (`gruvbox-dark`, `gruvbox-light`) | [morhetz/gruvbox](https://github.com/morhetz/gruvbox) `colors/gruvbox.vim` and README license note | `ef8864bb42bf244f0295d1c5a403b27e3d139695` | MIT/X11 per README, author morhetz; no standalone LICENSE file |
| Solarized (`solarized-dark`, `solarized-light`) | [altercation/solarized](https://github.com/altercation/solarized) `README.md` color table | `62f656a02f93c5190a8753159e34b385588d5ff3` | MIT, Copyright (c) 2011 Ethan Schoonover |
| Dracula (`dracula`) | [dracula/dracula-theme](https://github.com/dracula/dracula-theme) `README.md` OSS palette table | `f7dd2bb6a8a35637a398e8a8a3a0bab5174aa18d` | MIT, Copyright (c) 2023 Dracula Theme |

### Derived and contrast-adjusted tokens

All tokens not listed for a theme use official roles from its source palette.

- `catppuccin-latte`: derived/contrast-adjusted `surface`, `ink`, `muted`,
  `accent`, `brand`, `good`, `warn`, `bad`, `subtle`.
- `catppuccin-frappe`: no derived tokens; official roles unchanged.
- `catppuccin-macchiato`: no derived tokens; official roles unchanged.
- `catppuccin-mocha`: derived/contrast-adjusted `surface`.
- `tokyo-night`: derived/contrast-adjusted `subtle`.
- `nord`: derived/contrast-adjusted `surfaceSelected`, `brand`, `bad`.
- `gruvbox-dark`: derived/contrast-adjusted `brand`, `bad`.
- `gruvbox-light`: derived/contrast-adjusted `accent`, `good`, `warn`.
- `solarized-dark`: derived/contrast-adjusted `surfaceSelected`, `muted`,
  `accent`, `brand`, `good`, `warn`, `bad`, `subtle`.
- `solarized-light`: derived/contrast-adjusted `surfaceSelected`, `muted`,
  `accent`, `brand`, `good`, `warn`, `bad`.
- `dracula`: `surface` and `surfaceSelected` are derived from official
  current-line/selection `#44475a` (upstream selection equals current-line);
  `muted`, `subtle`, and `bad` are contrast-adjusted; other tokens are official.

Derived tokens retain the upstream hue where possible and adjust lightness to
meet the contrast and readability policy above.

## Gallery

The Track screenshots below are real PTY captures at 120×32 terminal cells.
The `auto` variants use the indicated `COLORFGBG` hint; explicit themes were
captured with a conflicting `COLORFGBG` hint to show that they ignore it.

### Auto dark

`auto` with dark terminal hint (`COLORFGBG=15;0`).

![Aerolatch Track dashboard with the auto dark theme](themes/auto-dark.png)

### Auto light

`auto` with light terminal hint (`COLORFGBG=0;15`).

![Aerolatch Track dashboard with the auto light theme](themes/auto-light.png)

### Catppuccin Latte

![Aerolatch Track dashboard with the Catppuccin Latte theme](themes/catppuccin-latte.png)

### Catppuccin Frappé

![Aerolatch Track dashboard with the Catppuccin Frappé theme](themes/catppuccin-frappe.png)

### Catppuccin Macchiato

![Aerolatch Track dashboard with the Catppuccin Macchiato theme](themes/catppuccin-macchiato.png)

### Catppuccin Mocha

![Aerolatch Track dashboard with the Catppuccin Mocha theme](themes/catppuccin-mocha.png)

### Tokyo Night

![Aerolatch Track dashboard with the Tokyo Night theme](themes/tokyo-night.png)

### Nord

![Aerolatch Track dashboard with the Nord theme](themes/nord.png)

### Gruvbox Dark

![Aerolatch Track dashboard with the Gruvbox Dark theme](themes/gruvbox-dark.png)

### Gruvbox Light

![Aerolatch Track dashboard with the Gruvbox Light theme](themes/gruvbox-light.png)

### Solarized Dark

![Aerolatch Track dashboard with the Solarized Dark theme](themes/solarized-dark.png)

### Solarized Light

![Aerolatch Track dashboard with the Solarized Light theme](themes/solarized-light.png)

### Dracula

![Aerolatch Track dashboard with the Dracula theme](themes/dracula.png)
