# Third-Party Notices

Aerolatch release binaries include the following third-party components. This
file is distributed with Aerolatch source and release archives and must be kept
in sync when runtime dependencies change.

## MIT License

The following components are distributed under the MIT License:

- `charm.land/bubbletea/v2` v2.4.1 — Copyright (c) 2020-2026 Charmbracelet, Inc.
- `charm.land/lipgloss/v2` v2.1.1 — Copyright (c) 2021-2026 Charmbracelet, Inc.
- `github.com/charmbracelet/colorprofile` v0.4.3 — Copyright (c) 2020-2024 Charmbracelet, Inc
- `github.com/charmbracelet/ultraviolet` v0.0.0-20261204153200-39a299002c94 — Copyright (c) 2025 Charmbracelet, Inc
- `github.com/charmbracelet/x/ansi` v0.12.2 — Copyright (c) 2023 Charmbracelet, Inc.
- `github.com/charmbracelet/x/term` v0.2.2 — Copyright (c) 2023 Charmbracelet, Inc.
- `github.com/charmbracelet/x/termios` v0.1.1 — Copyright (c) 2023 Charmbracelet, Inc.
- `github.com/charmbracelet/x/windows` v0.2.2 — Copyright (c) 2023 Charmbracelet, Inc.
- `github.com/clipperhouse/displaywidth` v0.11.0 — Copyright (c) 2025 Matt Sherman
- `github.com/clipperhouse/uax29/v2` v2.7.0 — Copyright (c) 2020 Matt Sherman
- `github.com/lucasb-eyer/go-colorful` v1.5.0 — Copyright (c) 2013 Lucas Beyer
- `github.com/lucasb-eyer/go-colorful` v1.5.0 Okhsl/Okhsv port (`okhsl.go`) — Copyright (c) 2021 Björn Ottosson
- `github.com/mattn/go-runewidth` v0.0.34 — Copyright (c) 2016 Yasuhiro Matsumoto
- `github.com/muesli/cancelreader` v0.2.2 — Copyright (c) 2022 Erik Geiser and Christian Muehlhaeuser
- `github.com/rivo/uniseg` v0.4.7 — Copyright (c) 2019 Oliver Kuederle
- `github.com/xo/terminfo` v1.0.0 — Copyright (c) 2016 Anmol Sethi

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.

## TUI Theme Palette Attribution

Aerolatch's optional explicit TUI themes embed only palette color values derived
from the following community palettes; no upstream code or assets are bundled.
The MIT License text above applies to these palette values. Some tokens are
contrast-adjusted from official roles; the per-theme sources and derived tokens
are documented in [docs/themes.md](docs/themes.md). Aerolatch is not affiliated
with or endorsed by these projects.

- Catppuccin (Latte, Frappé, Macchiato, Mocha) — Copyright (c) 2021 Catppuccin.
  Palette data: https://github.com/catppuccin/palette (commit
  `07d02aa110ef9eb7e7427afca5c73ba9cf7f8ebd`); canonical project:
  https://github.com/catppuccin/catppuccin.
- Tokyo Night — Copyright (c) 2018-present Enkia. Source:
  https://github.com/tokyo-night/tokyo-night-vscode-theme (moved from the
  `enkia` organization; commit `7c0f11eaef322f293621ca7befe462214b7ea468`).
- Nord — Copyright (c) 2016-present Sven Greb. Source:
  https://github.com/nordtheme/nord (commit
  `1cef71605416a222e57225b544540ce0fcec18d4`).
- Gruvbox — MIT/X11 per its README; author morhetz; no standalone LICENSE file
  in the consulted repository. Source: https://github.com/morhetz/gruvbox
  (commit `ef8864bb42bf244f0295d1c5a403b27e3d139695`).
- Solarized — Copyright (c) 2011 Ethan Schoonover. Source:
  https://github.com/altercation/solarized (commit
  `62f656a02f93c5190a8753159e34b385588d5ff3`).
- Dracula — Copyright (c) 2023 Dracula Theme. Source:
  https://github.com/dracula/dracula-theme (commit
  `f7dd2bb6a8a35637a398e8a8a3a0bab5174aa18d`).
- Rosé Pine — MIT License, Copyright (c) mvllow. Canonical palette:
  https://rosepinetheme.com/palette/; palette data repository:
  https://github.com/rose-pine/palette (commit
  `92af52b465ab6e47437aca223c9b8d3009a2023b`, `palette.json` and
  `source/index.ts` including `highlightLow`, `highlightMed`, and
  `highlightHigh`). Included only as the standalone custom-theme example
  (`docs/themes/examples/rose-pine-dawn.json`), not as a built-in Aerolatch
  theme.

## BSD 3-Clause License

The following components are distributed under the BSD 3-Clause License:

- `github.com/bits-and-blooms/bitset` v1.30.1 — Copyright (c) 2014 the bitset authors. All rights reserved.
- `golang.org/x/sync` v0.25.0 — Copyright 2009 The Go Authors.
- `golang.org/x/sys` v0.51.0 — Copyright 2009 The Go Authors.
- Go standard library and runtime — Copyright 2009 The Go Authors.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are
met:

   * Redistributions of source code must retain the above copyright
notice, this list of conditions and the following disclaimer.
   * Redistributions in binary form must reproduce the above
copyright notice, this list of conditions and the following disclaimer
in the documentation and/or other materials provided with the
distribution.
   * Neither the name of Google LLC nor the names of its
contributors may be used to endorse or promote products derived from
this software without specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS
"AS IS" AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT
LIMITED TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR
A PARTICULAR PURPOSE ARE DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT
OWNER OR CONTRIBUTORS BE LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL,
SPECIAL, EXEMPLARY, OR CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT
LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES; LOSS OF USE,
DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON ANY
THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT
(INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.

### Go Patents Grant

Additional IP Rights Grant (Patents)

"This implementation" means the copyrightable works distributed by
Google as part of the Go project.

Google hereby grants to You a perpetual, worldwide, non-exclusive,
no-charge, royalty-free, irrevocable (except as stated in this section)
patent license to make, have made, use, offer to sell, sell, import,
transfer and otherwise run, modify and propagate the contents of this
implementation of Go, where such license applies only to those patent
claims, both currently owned or controlled by Google and acquired in
the future, licensable by Google that are necessarily infringed by this
implementation of Go.  This grant does not include claims that would be
infringed only as a consequence of further modification of this
implementation.  If you or your agent or exclusive licensee institute or
order or agree to the institution of patent litigation against any
entity (including a cross-claim or counterclaim in a lawsuit) alleging
that this implementation of Go or any code incorporated within this
implementation of Go constitutes direct or contributory patent
infringement, or inducement of patent infringement, then any patent
rights granted to you under this License for this implementation of Go
shall terminate as of the date such litigation is filed.

## MapLibre GL JS (embedded in opt-in basemap HTML exports)

Aerolatch embeds pinned MapLibre GL JS v5.24.2 assets in its binary and includes
them in tracked-flight HTML exports created with
`replay --html OUTPUT --basemap openfreemap`:

- `internal/trackweb/assets/maplibre-gl.js` — MapLibre GL JS v5.24.2
- `internal/trackweb/assets/maplibre-gl.css` — MapLibre GL JS v5.24.2
- `internal/trackweb/assets/LICENSE-maplibre-gl.txt` — upstream redistribution notices
- Source package: https://registry.npmjs.org/maplibre-gl/-/maplibre-gl-5.24.2.tgz
- Source package SHA-256: `9acd4870b0f816917054f45f2a8bf9525712a04bd3c1f75ed1c48a8ec0d1c00b`
- License: BSD-3-Clause (includes notices for MapLibre GL JS, Mapbox GL JS
  v1.13 and earlier, glfx.js, and d3-color as reproduced below)

```text
Copyright (c) 2023, MapLibre contributors

All rights reserved.

Redistribution and use in source and binary forms, with or without modification,
are permitted provided that the following conditions are met:

    * Redistributions of source code must retain the above copyright notice,
      this list of conditions and the following disclaimer.
    * Redistributions in binary form must reproduce the above copyright notice,
      this list of conditions and the following disclaimer in the documentation
      and/or other materials provided with the distribution.
    * Neither the name of MapLibre GL JS nor the names of its contributors
      may be used to endorse or promote products derived from this software
      without specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS
"AS IS" AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT
LIMITED TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR
A PARTICULAR PURPOSE ARE DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT OWNER OR
CONTRIBUTORS BE LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL,
EXEMPLARY, OR CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT LIMITED TO,
PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES; LOSS OF USE, DATA, OR
PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON ANY THEORY OF
LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT (INCLUDING
NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE OF THIS
SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.


-------------------------------------------------------------------------------

Contains code from mapbox-gl-js v1.13 and earlier

Version v1.13 of mapbox-gl-js and earlier are licensed under a BSD-3-Clause license

Copyright (c) 2020, Mapbox
Redistribution and use in source and binary forms, with or without modification,
are permitted provided that the following conditions are met:

* Redistributions of source code must retain the above copyright notice,
  this list of conditions and the following disclaimer.
* Redistributions in binary form must reproduce the above copyright notice,
  this list of conditions and the following disclaimer in the documentation
  and/or other materials provided with the distribution.
* Neither the name of Mapbox GL JS nor the names of its contributors
  may be used to endorse or promote products derived from this software
  without specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS
"AS IS" AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT
LIMITED TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR
A PARTICULAR PURPOSE ARE DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT OWNER OR
CONTRIBUTORS BE LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL,
EXEMPLARY, OR CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT LIMITED TO,
PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES; LOSS OF USE, DATA, OR
PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON ANY THEORY OF
LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT (INCLUDING
NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE OF THIS SOFTWARE,
EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.


-------------------------------------------------------------------------------

Contains code from glfx.js

Copyright (C) 2011 by Evan Wallace

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in
all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN
THE SOFTWARE.

--------------------------------------------------------------------------------

Contains a portion of d3-color https://github.com/d3/d3-color

Copyright 2010-2016 Mike Bostock
All rights reserved.

Redistribution and use in source and binary forms, with or without modification,
are permitted provided that the following conditions are met:

* Redistributions of source code must retain the above copyright notice, this
  list of conditions and the following disclaimer.

* Redistributions in binary form must reproduce the above copyright notice,
  this list of conditions and the following disclaimer in the documentation
  and/or other materials provided with the distribution.

* Neither the name of the author nor the names of contributors may be used to
  endorse or promote products derived from this software without specific prior
  written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS "AS IS" AND
ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE IMPLIED
WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE ARE
DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT OWNER OR CONTRIBUTORS BE LIABLE FOR
ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL DAMAGES
(INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES;
LOSS OF USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON
ANY THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT
(INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE OF THIS
SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
```
