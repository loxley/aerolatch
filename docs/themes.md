# TUI themes

`aerolatch track --tui`, `aerolatch nearby --tui`, and `aerolatch replay --tui`
share one theme system. The default `auto` theme preserves the existing
terminal-adaptive dashboard appearance. Explicit themes use fixed palettes and
paint a full-viewport dashboard canvas.

## Theme names

Theme IDs are the canonical CLI values. Input is trimmed and case-insensitive;
display names are labels, not additional CLI aliases.

| Theme ID | Display name | Classification |
| --- | --- | --- |
| `auto` | Auto | Terminal-adaptive |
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

Selection precedence is **CLI flag > `AEROLATCH_THEME` > `auto`**:

- Names are trimmed and matched case-insensitively (`  NoRd  ` selects `nord`).
- A blank or whitespace-only `AEROLATCH_THEME` means `auto`.
- An explicitly supplied blank `--theme` is rejected.
- `--theme` without `--tui` is rejected on all three commands.
- `AEROLATCH_THEME` is ignored entirely on non-TUI paths, including validation
  errors for an invalid environment value.
- Unknown names fail with an error listing the available themes.
- Validation happens before network requests, geocoding, file open, or other
  external work.

```sh
./aerolatch track NSZ4366 --provider adsb.fi --tui --theme catppuccin-mocha
AEROLATCH_THEME=tokyo-night ./aerolatch nearby --city Stockholm --country SE --tui
./aerolatch replay stockholm.ndjson --tui --theme solarized-light
```

Theme selection is startup-only. There is no runtime theme switch and no theme
setting in a configuration file.

## Rendering behavior

`auto` preserves the existing `COLORFGBG` light/dark adaptive tokens and leaves
the terminal default background untouched; only the existing card and panel
surfaces apply backgrounds. Existing `auto` output remains unchanged.

Explicit themes:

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

## Contrast and readability

All 11 explicit palettes must pass deterministic contrast tests against their
own canvas, surface, and selected-row surface tokens. The required thresholds
are:

| Token(s) | Background | Minimum contrast ratio |
| --- | --- | --- |
| `ink` | `canvas`, `surface`, `surfaceSelected` | 4.5:1 |
| `muted`, `accent`, `brand`, `good`, `warn`, `bad` | `canvas`, `surface` | 4.5:1 |
| `muted`, `accent` | `surfaceSelected` | 3.5:1 |
| `subtle` | `canvas`, `surface` | 3.0:1 |

Tests also require `canvas`, `surface`, and `surfaceSelected` to be distinct
(with at least 1.08:1 canvas/surface and 1.18:1 surface/selected spacing) and
`good`, `warn`, and `bad` status colors to be distinct. Explicit palettes derive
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
