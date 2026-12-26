package trackweb

import "html/template"

var trackHTMLTemplate = template.Must(template.New("track-html").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="{{if .MapEnabled}}default-src 'none'; script-src 'unsafe-inline' blob:; style-src 'unsafe-inline'; img-src data: blob: https://tiles.openfreemap.org; font-src https://tiles.openfreemap.org; connect-src https://tiles.openfreemap.org; worker-src blob:{{else}}default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'{{end}}">
<title>Offline track viewer — {{.Query}}</title>
{{if .MapEnabled}}<style>{{.MapLibreCSS}}</style>{{end}}
<style>
:root { color-scheme: light dark; }
* { box-sizing: border-box; }
body { margin: 0; padding: 1.5rem; font-family: system-ui, -apple-system, "Segoe UI", sans-serif; line-height: 1.45; background: #f7f8fa; color: #17212b; }
main { max-width: 1000px; margin: 0 auto; }
header, section, footer { background: #ffffff; border: 1px solid #d8dee6; border-radius: 8px; padding: 1rem 1.25rem; margin-bottom: 1rem; }
h1 { margin: 0 0 .4rem; font-size: 1.45rem; }
h2 { margin: 0 0 .6rem; font-size: 1.1rem; }
.meta { margin: .25rem 0; color: #4d5c6b; }
.warning { padding: .65rem .8rem; border-left: 4px solid #b7791f; background: #fff8e6; }
.viewer { padding: .75rem; }
svg { display: block; width: 100%; height: auto; background: #ffffff; }
.grid-line { stroke: #dce4ec; stroke-width: 1; }
.plot-frame { fill: none; stroke: #8a9aab; stroke-width: 1.5; }
.grid-label { fill: #4d5c6b; font-size: 12px; font-family: system-ui, sans-serif; }
.track-line { fill: none; stroke: #0b7285; stroke-width: 2.5; stroke-linejoin: round; stroke-linecap: round; }
.point { fill: #0b7285; stroke: #ffffff; stroke-width: 1; cursor: pointer; }
.point.start { fill: #2b8a3e; stroke: #ffffff; stroke-width: 1.5; }
.point.end { fill: #c92a2a; stroke: #ffffff; stroke-width: 1.5; }
.point.start.end { fill: #5f3dc4; }
.point.selected { stroke: #111111; stroke-width: 3; }
.playback-marker { pointer-events: none; }
.playback-marker-arrow { fill: #d9480f; stroke: #ffffff; stroke-width: 1.5; stroke-linejoin: round; }
.playback-marker-core { fill: #d9480f; stroke: #ffffff; stroke-width: 1.5; }
.playback-marker.neutral .playback-marker-arrow { display: none; }
.playback-marker.neutral .playback-marker-core { fill: #5f3dc4; }
.legend { font-size: 12px; font-family: system-ui, sans-serif; fill: #17212b; }
.legend-dot.start { fill: #2b8a3e; }
.legend-dot.end { fill: #c92a2a; }
.controls { display: flex; flex-wrap: wrap; gap: .5rem .85rem; align-items: center; margin: .5rem 0 .75rem; }
.controls label { display: inline-flex; gap: .35rem; align-items: center; max-width: 100%; }
button, select { font: inherit; border: 1px solid #145a86; background: #176da3; color: #ffffff; border-radius: 6px; padding: .45rem .7rem; }
select { background: #ffffff; color: #17212b; }
button:disabled { opacity: .55; cursor: default; }
button:focus-visible, select:focus-visible, input:focus-visible { outline: 3px solid #f59f00; outline-offset: 2px; }
.timeline-row { display: grid; grid-template-columns: max-content 1fr; gap: .6rem; align-items: center; margin: .5rem 0; }
input[type="range"] { width: 100%; min-width: 0; }
.status { margin: .45rem 0 0; color: #31495c; font-size: .92rem; overflow-wrap: anywhere; }
.hint { margin: .45rem 0 0; color: #4d5c6b; font-size: .88rem; }
.shortcuts ul { margin: .35rem 0 0; padding-left: 1.25rem; }
kbd { border: 1px solid #8795a5; border-radius: 4px; padding: 0 .25rem; background: #f1f5f9; font-family: ui-monospace, monospace; }
dl { display: grid; grid-template-columns: max-content 1fr; gap: .25rem .8rem; margin: 0; }
dt { font-weight: 600; }
dd { margin: 0; overflow-wrap: anywhere; }
.table-wrap { overflow-x: auto; max-width: 100%; }
table { width: 100%; border-collapse: collapse; font-size: .92rem; }
th, td { text-align: left; padding: .4rem .55rem; border-bottom: 1px solid #e2e8f0; vertical-align: top; }
th { background: #f1f5f9; }
tr.start td:first-child { border-left: 4px solid #2b8a3e; }
tr.end td:first-child { border-left: 4px solid #c92a2a; }
.url { display: inline-block; margin-right: .8rem; word-break: break-all; font-family: ui-monospace, monospace; }
.privacy-warning { font-weight: 600; }
@media (max-width: 520px) {
  body { padding: .65rem; }
  header, section, footer { padding: .8rem; }
  .timeline-row { grid-template-columns: 1fr; }
  dl { grid-template-columns: 1fr; gap: 0; }
  dt { margin-top: .45rem; }
}
@media (prefers-color-scheme: dark) {
  body { background: #101418; color: #e6edf3; }
  header, section, footer { background: #161b22; border-color: #30363d; }
  .meta, .hint { color: #9fb0c0; }
  .grid-label { color: #9fb0c0; fill: #9fb0c0; }
  .legend text { fill: #e6edf3; }
  svg { background: #0d1117; }
  .grid-line { stroke: #263241; }
  th { background: #21262d; }
  th, td { border-color: #30363d; }
  .warning { background: #2b2110; border-left-color: #d29922; }
  select { background: #161b22; color: #e6edf3; }
  .status { color: #b9c7d4; }
  kbd { background: #21262d; border-color: #58677a; color: #e6edf3; }
}
@media (prefers-reduced-motion: reduce) {
  *, *::before, *::after { transition: none !important; animation: none !important; scroll-behavior: auto !important; }
}
html.reduced-motion *, html.reduced-motion *::before, html.reduced-motion *::after { transition: none !important; animation: none !important; }
</style>
{{if .MapEnabled}}<style>
[hidden] { display: none !important; }
.notice { border-left: 4px solid #c57a00; background: #fff8e6; padding: .65rem .8rem; border-radius: 4px; margin: .5rem 0 .75rem; color: #17212b; }
#load-basemap { border: 1px solid #145a86; background: #176da3; color: #ffffff; border-radius: 6px; padding: .55rem .8rem; font: inherit; font-weight: 600; cursor: pointer; }
#load-basemap:disabled { opacity: .65; cursor: default; }
#basemap-map { height: 420px; margin-top: .85rem; border: 1px solid #d7e1ec; border-radius: 6px; background: #eef3f8; overflow: hidden; }
#basemap-map:empty::before { content: "Basemap not loaded"; display: grid; place-items: center; height: 100%; color: #647789; font-size: .95rem; }
.status { margin: .6rem 0 0; color: #31495c; font-size: .92rem; }
details pre { white-space: pre-wrap; overflow-wrap: anywhere; font-size: .78rem; background: #f6f8fb; color: #17212b; padding: .75rem; border-radius: 4px; }
.playback-map-marker { position: relative; width: 28px; height: 28px; pointer-events: none; }
.playback-map-marker-arrow { position: absolute; inset: 0; display: block; width: 0; height: 0; margin: 1px auto; border-left: 8px solid transparent; border-right: 8px solid transparent; border-bottom: 22px solid #d9480f; transform-origin: 50% 50%; filter: drop-shadow(0 0 1px #ffffff); }
.playback-map-marker-dot { position: absolute; left: 50%; top: 50%; width: 7px; height: 7px; margin: -3.5px 0 0 -3.5px; border-radius: 50%; background: #d9480f; border: 1px solid #ffffff; }
.playback-map-marker.neutral .playback-map-marker-arrow { display: none; }
.playback-map-marker.neutral .playback-map-marker-dot { background: #5f3dc4; }
@media (prefers-color-scheme: dark) {
  .notice { background: #2b2110; border-left-color: #d29922; color: #f4e3ba; }
  .status { color: #b9c7d4; }
  details pre { background: #0d1117; color: #e6edf3; border: 1px solid #30363d; }
}
</style>{{end}}
</head>
<body>
<main>
<header>
<h1>Offline track viewer</h1>
<p class="meta">Query: <strong>{{.Query}}</strong>{{if .Callsign}} · Callsign: <strong>{{.Callsign}}</strong>{{end}}</p>
<p class="meta">Provider: {{.Provider}} · Polling interval: {{.Interval}}{{if .CreatedAt}} · Recorded: {{.CreatedAt}}{{end}}</p>
<p class="meta">Fixes: {{.FixCount}} (repeated fixes collapsed) · Timeline duration: {{.DurationMs}} ms (recorded UTC timestamps)</p>
{{if .Incomplete}}<p class="warning">Recording incomplete: the file had no clean completion footer or was marked incomplete. Any reader warnings were printed by Aerolatch during export.</p>{{end}}
</header>
<section class="viewer" aria-labelledby="map-heading">
<h2 id="map-heading">Track map</h2>
<svg viewBox="0 0 960 640" id="offline-plot" role="img" aria-labelledby="map-title map-desc">
<title id="map-title">Track map for {{.Query}}</title>
<desc id="map-desc">Coordinate grid with automatically fitted track, start and end markers, animated moving aircraft marker, and {{.FixCount}} recorded fixes.</desc>
<rect class="plot-frame" x="70" y="30" width="860" height="550" />
{{range .GridLines}}<line class="grid-line" x1="{{.X1}}" y1="{{.Y1}}" x2="{{.X2}}" y2="{{.Y2}}" />{{if .HasText}}<text class="grid-label" x="{{.LabelX}}" y="{{.LabelY}}" text-anchor="{{.Anchor}}">{{.Label}}</text>{{end}}
{{end}}{{range .Segments}}{{if .ShowLine}}<polyline class="track-line" points="{{.PointsAttr}}" data-segment="{{.Index}}" />{{end}}
{{end}}{{range .Points}}<circle class="{{.Marker}}" cx="{{.X}}" cy="{{.Y}}" r="{{.Radius}}" data-fix-id="{{.Number}}" tabindex="0" role="button" aria-label="{{.Title}}"><title>{{.Title}}</title></circle>
{{end}}{{range .Points}}{{if .IsStart}}<g id="playback-marker" class="playback-marker" transform="translate({{.X}} {{.Y}})" data-heading="none" role="img" aria-label="Moving aircraft marker"><path class="playback-marker-arrow" d="M 0 -14 L 8 10 L 0 5 L -8 10 Z"></path><circle class="playback-marker-core" cx="0" cy="0" r="4"></circle></g>{{end}}{{end}}<g class="legend" transform="translate(80 14)">
<circle class="legend-dot start" cx="0" cy="0" r="4" /><text x="10" y="4">Start</text>
<circle class="legend-dot end" cx="70" cy="0" r="4" /><text x="80" y="4">End</text>
</g>
</svg>
</section>
<section class="playback" aria-labelledby="playback-heading">
<h2 id="playback-heading">Animated playback</h2>
<div class="controls" role="group" aria-label="Playback controls">
<button id="playback-play" type="button" aria-label="Play playback">Play</button>
<button id="playback-pause" type="button" aria-label="Pause playback" disabled>Pause</button>
<button id="playback-restart" type="button" aria-label="Restart playback from first fix">Restart</button>
<label for="playback-speed">Speed
<select id="playback-speed" aria-label="Playback speed">
<option value="1" selected>1×</option>
<option value="2">2×</option>
<option value="5">5×</option>
<option value="10">10×</option>
<option value="30">30×</option>
</select>
</label>
<label for="playback-route-mode">Route
<select id="playback-route-mode" aria-label="Route trail mode">
<option value="progressive" selected>Progressive trail (up to playhead)</option>
<option value="complete">Complete recorded route</option>
</select>
</label>
<label for="playback-follow"><input id="playback-follow" type="checkbox" aria-label="Follow moving aircraft marker on the optional basemap"> Follow aircraft marker</label>
</div>
<div class="timeline-row">
<label for="playback-timeline">Timeline</label>
<input id="playback-timeline" type="range" min="0" max="{{.DurationMs}}" step="1" value="0" aria-label="Playback timeline (recorded elapsed milliseconds)">
</div>
<p id="playback-status" class="status" role="status" aria-live="polite">Paused at first recorded fix (times shown in UTC when recorded).</p>
<p id="playback-time" class="status">Playback position: 0 ms / {{.DurationMs}} ms · recorded fix time (UTC) {{.Initial.Time}}</p>
<p id="playback-position-state" class="status">On recorded fix 1</p>
<p id="playback-route-status" class="hint">Progressive trail: route reveals up to the playhead.</p>
<p id="playback-follow-note" class="hint">Camera follow is unavailable in the offline SVG overview; it applies after you load the optional MapLibre basemap.</p>
<p id="playback-reduced-motion-note" class="hint" hidden>Reduced motion is active: playback uses discrete recorded-fix marker updates, CSS transitions are disabled, and camera follow jumps instantly.</p>
<details class="shortcuts" id="playback-shortcuts">
<summary>Keyboard shortcuts and playback notes</summary>
<ul>
<li><kbd>Space</kbd> play or pause; <kbd>R</kbd> restart from the first fix and pause.</li>
<li><kbd>Home</kbd> start; <kbd>End</kbd> end; <kbd>←</kbd>/<kbd>→</kbd> previous/next recorded fix. Scrubbing pauses playback.</li>
<li>Range, select, input, button, summary, link, editable and focusable SVG marker controls keep their native keyboard behavior; pressing Space or Enter on a fix marker selects that fix without toggling playback.</li>
<li>Interpolation occurs only between adjacent fixes in a continuous segment. Gaps hide the moving marker and show no-current-fix status; non-positive timestamp discontinuities stay monotonic. All displayed timestamps are UTC.</li>
<li>Playback speeds are 1×, 2×, 5×, 10× and 30×. Recorded gaps with positive duration consume elapsed time at the selected speed.</li>
<li><code>prefers-reduced-motion: reduce</code> disables CSS transitions, uses discrete recorded-fix marker updates and instant camera jumps, and never autoplays.</li>
</ul>
</details>
</section>
<section aria-labelledby="playback-info-heading">
<h2 id="playback-info-heading">Aircraft at playhead</h2>
<dl>
<dt>Callsign</dt><dd id="playback-aircraft-callsign">{{.Initial.Callsign}}</dd>
<dt>Registration</dt><dd id="playback-aircraft-registration">{{.Initial.Registration}}</dd>
<dt>Hex</dt><dd id="playback-aircraft-hex">{{.Initial.Hex}}</dd>
<dt>Altitude</dt><dd id="playback-aircraft-altitude">{{.Initial.Altitude}}</dd>
<dt>Ground speed</dt><dd id="playback-aircraft-speed">{{.Initial.Speed}}</dd>
<dt>Heading (clockwise from north)</dt><dd id="playback-aircraft-heading">{{.Initial.Heading}}</dd>
<dt>Position (lat, lon)</dt><dd id="playback-aircraft-position">{{.Initial.Position}}</dd>
<dt>Recorded fix time (UTC)</dt><dd id="playback-aircraft-time">{{.Initial.Time}}</dd>
<dt>Position state</dt><dd id="playback-aircraft-state">{{.Initial.PositionState}}</dd>
</dl>
</section>
{{if .MapEnabled}}
<section class="viewer" aria-labelledby="basemap-heading">
<h2 id="basemap-heading">Optional OpenFreeMap basemap <span class="badge">opt-in · external tile requests</span></h2>
<p id="basemap-notice" class="notice">MapLibre GL JS is bundled locally, but the interactive map is not initialized until you click <strong>Load OpenFreeMap basemap</strong>. Loading it makes external requests to <code>https://tiles.openfreemap.org</code> for the OpenFreeMap style, vector tiles, glyphs, and sprites. Those requests reveal your IP address and the map area you view to OpenFreeMap and its infrastructure. The local recording file itself stays on this device unless you share it.</p>
<button id="load-basemap" type="button">Load OpenFreeMap basemap (external tile requests)</button>
<div id="basemap-map" aria-label="Optional OpenFreeMap map"></div>
<p id="basemap-status" class="status" aria-live="polite">Basemap not loaded; the offline plot remains available.</p>
</section>
{{end}}
<section class="card" aria-labelledby="fix-details-heading">
<h2 id="fix-details-heading">Fix details</h2>
<p id="fix-details-empty" class="status">Select a fix marker in the plot to inspect its recorded details.</p>
<dl id="fix-details-values" hidden>
<dt>Fix</dt><dd id="fix-detail-number"></dd>
<dt>Fix time (UTC)</dt><dd id="fix-detail-time"></dd>
<dt>Aircraft</dt><dd id="fix-detail-aircraft"></dd>
<dt>Position (lat, lon)</dt><dd id="fix-detail-position"></dd>
<dt>Altitude</dt><dd id="fix-detail-altitude"></dd>
<dt>Speed</dt><dd id="fix-detail-speed"></dd>
</dl>
</section>
<section>
<h2>Start and end</h2>
<dl>
<dt>Start (UTC)</dt><dd>{{.StartTime}} · {{.StartPos}}</dd>
<dt>End (UTC)</dt><dd>{{.EndTime}} · {{.EndPos}}</dd>
</dl>
</section>
<section>
<h2>Fixes</h2>
<div class="table-wrap">
<table>
<thead><tr><th>#</th><th>Fix time (UTC)</th><th>Aircraft</th><th>Position (lat, lon)</th><th>Altitude</th><th>Speed</th><th>Heading</th></tr></thead>
<tbody>
{{range .Points}}<tr class="{{if .IsStart}}start{{end}} {{if .IsEnd}}end{{end}}"><td>{{.Number}}</td><td>{{.Time}}</td><td>{{.Aircraft}}</td><td>{{.Position}}</td><td>{{.Altitude}}</td><td>{{.Speed}}</td><td>{{.Heading}}</td></tr>
{{end}}</tbody>
</table>
</div>
</section>
<footer>
<section>
<h2>Source attribution</h2>
<p>Recorded live-data provider: <strong>{{.Attribution.Provider}}</strong></p>
{{if .Attribution.Notice}}<p>{{.Attribution.Notice}}</p>{{end}}
{{if .Attribution.URLs}}<p>{{range .Attribution.URLs}}<span class="url">{{.}}</span>{{end}}</p>{{end}}
</section>
{{if .MapEnabled}}
<section>
<h2>Basemap notices</h2>
<p>Optional basemap: MapLibre GL JS {{.MapLibreVersion}} ({{.MapLibreLicenseName}}), bundled locally. Basemap attribution: {{.MapLibreAttribution}}.</p>
<p>Before opt-in this viewer makes no external requests. After opt-in, permitted external resources are restricted to <code>https://tiles.openfreemap.org</code>; style, tile, glyph and sprite requests reveal your IP address and viewed map area to that service. The offline plot remains usable if the basemap fails.</p>
<details><summary>MapLibre GL JS third-party license notices</summary><pre>{{.MapLibreLicense}}</pre></details>
</section>
{{end}}
<p class="privacy-warning">Sharing this HTML file shares recorded flight identity and query, positions, timestamps, altitude, speed, and other location data.</p>
{{if .MapEnabled}}<p>Before basemap opt-in this viewer makes no external requests; after opt-in, external resources are restricted to https://tiles.openfreemap.org.</p>{{else}}<p>This viewer is self-contained: it makes no external requests and loads no external scripts, styles, fonts, or images.</p>{{end}}
</footer>
</main>
<script type="application/json" id="track-playback-data">{{.PlaybackDataJSON}}</script>
{{if .MapEnabled}}<script type="application/json" id="track-map-data">{{.MapDataJSON}}</script>{{end}}
<script>{{.PlaybackCoreJS}}</script>
<script>{{.PlaybackAppJS}}</script>
{{if .MapEnabled}}
<script>{{.MapLibreJS}}</script>
<script>{{.MapAppJS}}</script>
{{end}}
</body>
</html>
`))
