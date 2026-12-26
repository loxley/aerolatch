package trackweb

import "html/template"

type livePageDocument struct {
	Query               string
	Callsign            string
	Provider            string
	Interval            string
	Attribution         trackHTMLAttribution
	MapLibreVersion     string
	MapLibreLicenseName string
	MapLibreAttribution string
}

var livePageTemplate = template.Must(template.New("track-live").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<link rel="icon" href="data:,">
<title>Live track viewer — {{.Query}}</title>
<style>
:root { color-scheme: light dark; }
* { box-sizing: border-box; }
[hidden] { display: none !important; }
body { margin: 0; padding: 1.5rem; font-family: system-ui, -apple-system, "Segoe UI", sans-serif; line-height: 1.45; background: #f7f8fa; color: #17212b; }
main { max-width: 1000px; margin: 0 auto; }
header, section, footer { background: #ffffff; border: 1px solid #d8dee6; border-radius: 8px; padding: 1rem 1.25rem; margin-bottom: 1rem; }
h1 { margin: 0 0 .4rem; font-size: 1.45rem; }
h2 { margin: 0 0 .6rem; font-size: 1.1rem; }
.meta { margin: .25rem 0; color: #4d5c6b; overflow-wrap: anywhere; }
.connection { display: inline-block; padding: .1rem .5rem; border-radius: 999px; font-weight: 600; background: #e7f5ff; color: #145a86; }
.connection[data-state="connecting"], .connection[data-state="reconnecting"] { background: #fff3bf; color: #7a5200; }
.connection[data-state="closed"] { background: #f1f3f5; color: #495057; }
.warning { padding: .65rem .8rem; border-left: 4px solid #b7791f; background: #fff8e6; }
.stale { border-left: 4px solid #c92a2a; background: #fff5f5; color: #8b1e1e; }
.viewer { padding: .75rem; }
svg { display: block; width: 100%; height: auto; background: #ffffff; }
.grid-line { stroke: #dce4ec; stroke-width: 1; }
.plot-frame { fill: none; stroke: #8a9aab; stroke-width: 1.5; }
.grid-label { fill: #4d5c6b; font-size: 12px; font-family: system-ui, sans-serif; }
.track-line { fill: none; stroke: #0b7285; stroke-width: 2.5; stroke-linejoin: round; stroke-linecap: round; }
.point { fill: #0b7285; stroke: #ffffff; stroke-width: 1; cursor: pointer; }
.point.selected { stroke: #111111; stroke-width: 3; }
.live-marker { pointer-events: none; }
.live-marker-arrow { fill: #d9480f; stroke: #ffffff; stroke-width: 1.5; stroke-linejoin: round; }
.live-marker-core { fill: #d9480f; stroke: #ffffff; stroke-width: 1.5; }
.live-marker.neutral .live-marker-arrow { display: none; }
.live-marker.neutral .live-marker-core { fill: #5f3dc4; }
.status { margin: .45rem 0 0; color: #31495c; font-size: .92rem; overflow-wrap: anywhere; }
.hint { margin: .45rem 0 0; color: #4d5c6b; font-size: .88rem; }
dl { display: grid; grid-template-columns: max-content 1fr; gap: .25rem .8rem; margin: 0; }
dt { font-weight: 600; }
dd { margin: 0; overflow-wrap: anywhere; }
.freshness { margin-top: .75rem; }
.controls { display: flex; flex-wrap: wrap; gap: .5rem .85rem; align-items: center; margin: .5rem 0 .75rem; }
.controls label { display: inline-flex; gap: .35rem; align-items: center; max-width: 100%; }
button { font: inherit; border: 1px solid #145a86; background: #176da3; color: #ffffff; border-radius: 6px; padding: .45rem .7rem; cursor: pointer; }
button:disabled { opacity: .55; cursor: default; }
button:focus-visible, input:focus-visible, circle:focus-visible { outline: 3px solid #f59f00; outline-offset: 2px; }
.notice { border-left: 4px solid #c57a00; background: #fff8e6; padding: .65rem .8rem; border-radius: 4px; margin: .5rem 0 .75rem; color: #17212b; }
#load-basemap { border: 1px solid #145a86; background: #176da3; color: #ffffff; border-radius: 6px; padding: .55rem .8rem; font: inherit; font-weight: 600; cursor: pointer; }
#load-basemap:disabled { opacity: .65; cursor: default; }
#basemap-map { height: 420px; margin-top: .85rem; border: 1px solid #d7e1ec; border-radius: 6px; background: #eef3f8; overflow: hidden; }
#basemap-map:empty::before { content: "Basemap not loaded"; display: grid; place-items: center; height: 100%; color: #647789; font-size: .95rem; }
.live-map-marker { position: relative; width: 28px; height: 28px; pointer-events: none; }
.live-map-marker-arrow { position: absolute; inset: 0; display: block; width: 0; height: 0; margin: 1px auto; border-left: 8px solid transparent; border-right: 8px solid transparent; border-bottom: 22px solid #d9480f; transform-origin: 50% 50%; filter: drop-shadow(0 0 1px #ffffff); }
.live-map-marker-dot { position: absolute; left: 50%; top: 50%; width: 7px; height: 7px; margin: -3.5px 0 0 -3.5px; border-radius: 50%; background: #d9480f; border: 1px solid #ffffff; }
.live-map-marker.neutral .live-map-marker-arrow { display: none; }
.live-map-marker.neutral .live-map-marker-dot { background: #5f3dc4; }
.privacy-warning { font-weight: 600; }
.url { display: inline-block; margin-right: .8rem; word-break: break-all; font-family: ui-monospace, monospace; }
a { color: #145a86; }
@media (max-width: 520px) {
  body { padding: .65rem; }
  header, section, footer { padding: .8rem; }
  dl { grid-template-columns: 1fr; gap: 0; }
  dt { margin-top: .45rem; }
}
@media (prefers-color-scheme: dark) {
  body { background: #101418; color: #e6edf3; }
  header, section, footer { background: #161b22; border-color: #30363d; }
  .meta, .hint { color: #9fb0c0; }
  .grid-label { color: #9fb0c0; fill: #9fb0c0; }
  svg { background: #0d1117; }
  .grid-line { stroke: #263241; }
  .warning, .notice { background: #2b2110; border-left-color: #d29922; color: #f4e3ba; }
  .stale { background: #2b1414; border-left-color: #e03131; color: #ffc9c9; }
  .status { color: #b9c7d4; }
  .connection { background: #102a3a; color: #9bd4ff; }
  .connection[data-state="connecting"], .connection[data-state="reconnecting"] { background: #3a2c12; color: #ffd43b; }
  .connection[data-state="closed"] { background: #21262d; color: #adb5bd; }
  a { color: #74c0fc; }
}
@media (prefers-reduced-motion: reduce) {
  *, *::before, *::after { transition: none !important; animation: none !important; scroll-behavior: auto !important; }
}
html.reduced-motion *, html.reduced-motion *::before, html.reduced-motion *::after { transition: none !important; animation: none !important; }
</style>
</head>
<body>
<main>
<header>
<h1>Live track viewer</h1>
<p class="meta">Query: <strong>{{.Query}}</strong>{{if .Callsign}} · Callsign: <strong>{{.Callsign}}</strong>{{end}}</p>
<p class="meta">Provider: {{.Provider}}</p>
<p class="meta">Polling interval: {{.Interval}} · Loopback-only live page</p>
<p class="meta">Connection: <span id="live-connection" class="connection" data-state="connecting" role="status" aria-live="polite">Connecting</span></p>
</header>
<section class="viewer" aria-labelledby="map-heading">
<h2 id="map-heading">Live track</h2>
<svg viewBox="0 0 960 640" id="live-plot" role="img" aria-labelledby="live-map-title live-map-desc">
<title id="live-map-title">Live track map for {{.Query}}</title>
<desc id="live-map-desc">Coordinate grid with automatically fitted retained route, selectable fix markers, and current aircraft marker.</desc>
<rect class="plot-frame" x="70" y="30" width="860" height="550" />
<g id="live-grid"></g>
<g id="live-route-lines"></g>
<g id="live-route-points"></g>
<g id="live-marker" class="live-marker neutral" data-heading="none" role="img" aria-label="Current aircraft marker" hidden>
<path class="live-marker-arrow" d="M 0 -14 L 8 10 L 0 5 L -8 10 Z"></path>
<circle class="live-marker-core" cx="0" cy="0" r="4"></circle>
</g>
</svg>
<p id="live-no-current-fix" class="status warning">No current fix — waiting for the first live snapshot.</p>
</section>
<section aria-labelledby="live-status-heading">
<h2 id="live-status-heading">Live status and freshness</h2>
<dl class="freshness">
<dt>Flight status</dt><dd id="live-flight-status">connecting</dd>
<dt>Feed error</dt><dd id="live-flight-error">unavailable</dd>
<dt>Retry at (UTC)</dt><dd id="live-retry-at">unavailable</dd>
<dt>Last update (UTC)</dt><dd id="live-last-update">unavailable</dd>
<dt>Last poll (UTC)</dt><dd id="live-last-poll">unavailable</dd>
<dt>Recorded fix time (UTC)</dt><dd id="live-last-fix">unavailable</dd>
<dt>Fix age</dt><dd id="live-fix-age">unavailable</dd>
<dt>Data age</dt><dd id="live-data-age">unavailable</dd>
<dt>Tracking state</dt><dd id="live-tracking-state">unavailable</dd>
<dt>Tracking reason</dt><dd id="live-tracking-reason">unavailable</dd>
</dl>
<p id="live-stale-note" class="status stale" role="status" hidden>Data is stale: no update within the configured freshness window.</p>
<p id="live-history-note" class="status warning" hidden>History truncated: showing the most recent retained fixes.</p>
</section>
<section aria-labelledby="live-telemetry-heading">
<h2 id="live-telemetry-heading">Aircraft telemetry</h2>
<dl>
<dt>Callsign</dt><dd id="live-telemetry-callsign">unavailable</dd>
<dt>Registration</dt><dd id="live-telemetry-registration">unavailable</dd>
<dt>Hex</dt><dd id="live-telemetry-hex">unavailable</dd>
<dt>Type</dt><dd id="live-telemetry-type">unavailable</dd>
<dt>On ground</dt><dd id="live-telemetry-on-ground">unavailable</dd>
<dt>Altitude</dt><dd id="live-telemetry-altitude">unavailable</dd>
<dt>Ground speed</dt><dd id="live-telemetry-speed">unavailable</dd>
<dt>Heading (clockwise from north)</dt><dd id="live-telemetry-heading">unavailable</dd>
<dt>Vertical rate</dt><dd id="live-telemetry-vertical-rate">unavailable</dd>
<dt>Position (lat, lon)</dt><dd id="live-telemetry-position">unavailable</dd>
<dt>Recorded fix time (UTC)</dt><dd id="live-telemetry-fix-time">unavailable</dd>
</dl>
</section>
<section class="card" aria-labelledby="live-fix-details-heading">
<h2 id="live-fix-details-heading">Fix details</h2>
<p id="live-fix-details-empty" class="status">Select a fix marker in the plot to inspect its recorded details.</p>
<dl id="live-fix-details-values" hidden>
<dt>Fix</dt><dd id="live-fix-detail-number"></dd>
<dt>Fix time (UTC)</dt><dd id="live-fix-detail-time"></dd>
<dt>Aircraft</dt><dd id="live-fix-detail-aircraft"></dd>
<dt>Position (lat, lon)</dt><dd id="live-fix-detail-position"></dd>
<dt>Altitude</dt><dd id="live-fix-detail-altitude"></dd>
<dt>Speed</dt><dd id="live-fix-detail-speed"></dd>
<dt>Heading</dt><dd id="live-fix-detail-heading"></dd>
<dt>Vertical rate</dt><dd id="live-fix-detail-vertical-rate"></dd>
</dl>
</section>
<section aria-labelledby="basemap-heading">
<h2 id="basemap-heading">Optional OpenFreeMap basemap <span class="badge">opt-in · external tile requests</span></h2>
<p id="basemap-notice" class="notice">MapLibre GL JS assets are served locally from this live page, but the interactive map is not initialized until you click <strong>Load OpenFreeMap basemap</strong>. Loading it makes external requests to <code>https://tiles.openfreemap.org</code> for the OpenFreeMap style, vector tiles, glyphs, and sprites. Those requests reveal your IP address and the map area you view to OpenFreeMap and its infrastructure. The local live page itself stays on this device and is loopback-only.</p>
<button id="load-basemap" type="button">Load OpenFreeMap basemap (external tile requests)</button>
<div id="basemap-map" aria-label="Optional OpenFreeMap map"></div>
<p id="basemap-status" class="status" aria-live="polite">Basemap not loaded; the offline plot remains available.</p>
<p class="hint">Optional basemap: MapLibre GL JS {{.MapLibreVersion}} ({{.MapLibreLicenseName}}), served locally on demand. Basemap attribution: {{.MapLibreAttribution}}.</p>
<p><a href="assets/LICENSE-maplibre-gl.txt">MapLibre GL JS third-party license notices</a></p>
<p class="hint"><label><input id="live-follow" type="checkbox"> Follow aircraft marker on the optional basemap</label></p>
<p id="live-follow-note" class="hint">Camera follow is unavailable in the offline SVG overview; it applies after you load the optional MapLibre basemap.</p>
<p id="live-reduced-motion-note" class="hint" hidden>Reduced motion is active: CSS transitions and animations are disabled, and camera follow jumps instantly.</p>
</section>
<footer>
<section>
<h2>Source attribution</h2>
<p>Live-data provider: <strong>{{.Attribution.Provider}}</strong></p>
{{if .Attribution.Notice}}<p>{{.Attribution.Notice}}</p>{{end}}
{{if .Attribution.URLs}}<p>{{range .Attribution.URLs}}<span class="url">{{.}}</span>{{end}}</p>{{end}}
</section>
<p class="privacy-warning">This is a local live page served only on loopback (127.0.0.1). Sharing its URL or token grants live access to this tracked flight while the command is running; stop the command to end the session.</p>
<p>Before basemap opt-in this viewer makes no external requests. After opt-in, external resources are restricted to https://tiles.openfreemap.org.</p>
</footer>
</main>
<script src="assets/live_core.js" defer></script>
<script src="assets/live_app.js" defer></script>
<script src="assets/live_map_app.js" defer></script>
</body>
</html>
`))
