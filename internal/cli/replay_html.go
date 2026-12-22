package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html/template"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"aerolatch/internal/flight"
	"aerolatch/internal/recording"
)

type trackHTMLPoint struct {
	Hex             string
	Callsign        string
	Registration    string
	FixTime         time.Time
	Latitude        float64
	Longitude       float64
	AltitudeFeet    *float64
	SpeedKnots      *float64
	CalculatedSpeed bool
}

type projectedTrackPoint struct {
	point   trackHTMLPoint
	plotLon float64
}

type trackHTMLDocument struct {
	Query       string
	Callsign    string
	Provider    string
	Interval    string
	CreatedAt   string
	Incomplete  bool
	FixCount    int
	StartTime   string
	StartPos    string
	EndTime     string
	EndPos      string
	GridLines   []trackHTMLGridLine
	Segments    []trackHTMLSegmentView
	Points      []trackHTMLPointView
	Attribution trackHTMLAttribution
}

type trackHTMLAttribution struct {
	Provider string
	Notice   string
	URLs     []string
}

type trackHTMLGridLine struct {
	X1      string
	Y1      string
	X2      string
	Y2      string
	Label   string
	LabelX  string
	LabelY  string
	Anchor  string
	HasText bool
}

type trackHTMLSegmentView struct {
	PointsAttr string
	ShowLine   bool
}

type trackHTMLPointView struct {
	Number   int
	Time     string
	Aircraft string
	Position string
	Altitude string
	Speed    string
	X        string
	Y        string
	Radius   string
	Marker   string
	Title    string
	IsStart  bool
	IsEnd    bool
}

const (
	trackHTMLPlotLeft   = 70
	trackHTMLPlotTop    = 30
	trackHTMLPlotWidth  = 860
	trackHTMLPlotHeight = 550
)

func replayTrackHTML(ctx context.Context, reader *recording.TrackReader, outputPath string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(outputPath) == "" {
		return errors.New("--html requires a file path")
	}
	if err := ensureHTMLOutputAvailable(outputPath); err != nil {
		return err
	}
	points, segments, err := collectTrackHTML(ctx, reader)
	if err != nil {
		return err
	}
	if len(points) == 0 {
		return errors.New("no plottable fixes found in tracked-flight recording")
	}
	document, err := buildTrackHTMLDocument(reader.Header(), reader.Interval(), !reader.Complete(), segments)
	if err != nil {
		return err
	}
	var output bytes.Buffer
	if err := trackHTMLTemplate.Execute(&output, document); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return writeHTMLNoOverwrite(ctx, outputPath, output.Bytes())
}

func ensureHTMLOutputAvailable(path string) error {
	_, err := os.Lstat(path)
	if err == nil {
		return fmt.Errorf("output %q already exists; refusing to overwrite", path)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

const trackHTMLOutputChunkSize = 32 * 1024

func writeHTMLNoOverwrite(ctx context.Context, path string, data []byte) error {
	return writeHTMLNoOverwriteWith(ctx, path, data, func(path string) (io.WriteCloser, error) {
		return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	})
}

func writeHTMLNoOverwriteWith(ctx context.Context, path string, data []byte, open func(string) (io.WriteCloser, error)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	file, err := open(path)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("output %q already exists; refusing to overwrite", path)
		}
		return err
	}
	created := true
	defer func() {
		if created {
			file.Close()
			os.Remove(path)
		}
	}()
	if err := ctx.Err(); err != nil {
		return err
	}
	for remaining := data; len(remaining) > 0; {
		if err := ctx.Err(); err != nil {
			return err
		}
		chunk := remaining
		if len(chunk) > trackHTMLOutputChunkSize {
			chunk = chunk[:trackHTMLOutputChunkSize]
		}
		written, err := file.Write(chunk)
		if err != nil {
			return err
		}
		if written != len(chunk) {
			return io.ErrShortWrite
		}
		remaining = remaining[len(chunk):]
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	created = false
	return nil
}

func collectTrackHTML(ctx context.Context, reader *recording.TrackReader) ([]trackHTMLPoint, [][]trackHTMLPoint, error) {
	interval := reader.Interval()
	seen := make(map[string]struct{})
	var points []trackHTMLPoint
	var segments [][]trackHTMLPoint
	pendingGap := false
	for {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		snapshot, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return points, segments, nil
		}
		if err != nil {
			return nil, nil, err
		}
		snapshotHasValidFix := false
		for _, aircraft := range snapshot.Aircraft {
			point, ok := makeTrackHTMLPoint(aircraft)
			if !ok {
				continue
			}
			snapshotHasValidFix = true
			key := point.Hex + "|" + strconv.FormatInt(point.FixTime.UnixNano(), 10)
			if _, duplicate := seen[key]; duplicate {
				continue
			}
			seen[key] = struct{}{}
			breakSegment := false
			if len(points) > 0 {
				previous := points[len(points)-1]
				if pendingGap || point.Hex != previous.Hex {
					breakSegment = true
				} else {
					delta := point.FixTime.Sub(previous.FixTime)
					if delta <= 0 || delta > 2*interval {
						breakSegment = true
					}
				}
			}
			pendingGap = false
			points = append(points, point)
			if len(segments) == 0 || breakSegment {
				segments = append(segments, []trackHTMLPoint{point})
			} else {
				segments[len(segments)-1] = append(segments[len(segments)-1], point)
			}
		}
		if !snapshotHasValidFix && len(points) > 0 {
			pendingGap = true
		}
	}
}

func makeTrackHTMLPoint(aircraft flight.Aircraft) (trackHTMLPoint, bool) {
	latitude, ok := finiteCoordinate(aircraft.Latitude, -90, 90)
	if !ok {
		return trackHTMLPoint{}, false
	}
	longitude, ok := finiteCoordinate(aircraft.Longitude, -180, 180)
	if !ok {
		return trackHTMLPoint{}, false
	}
	if aircraft.PositionUpdated == nil || aircraft.PositionUpdated.IsZero() {
		return trackHTMLPoint{}, false
	}
	point := trackHTMLPoint{
		Hex:          aircraft.Hex,
		Callsign:     aircraft.Callsign,
		Registration: aircraft.Registration,
		FixTime:      aircraft.PositionUpdated.UTC(),
		Latitude:     latitude,
		Longitude:    longitude,
	}
	if altitude, ok := finiteValue(aircraft.AltitudeFeet); ok {
		point.AltitudeFeet = &altitude
	}
	if speed, ok := finiteValue(aircraft.GroundSpeed); ok {
		point.SpeedKnots = &speed
	} else if aircraft.Calculated != nil && aircraft.Calculated.GroundSpeed != nil {
		if speed, ok := finiteValue(&aircraft.Calculated.GroundSpeed.Value); ok {
			point.SpeedKnots = &speed
			point.CalculatedSpeed = true
		}
	}
	return point, true
}

func finiteCoordinate(value *float64, minimum, maximum float64) (float64, bool) {
	if value == nil {
		return 0, false
	}
	v := *value
	if math.IsNaN(v) || math.IsInf(v, 0) || v < minimum || v > maximum {
		return 0, false
	}
	return v, true
}

func finiteValue(value *float64) (float64, bool) {
	if value == nil {
		return 0, false
	}
	v := *value
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

func buildTrackHTMLDocument(header recording.TrackHeader, interval time.Duration, incomplete bool, segments [][]trackHTMLPoint) (trackHTMLDocument, error) {
	var projected []projectedTrackPoint
	var projectedSegments [][]projectedTrackPoint
	for _, segment := range segments {
		projectedSegment := make([]projectedTrackPoint, 0, len(segment))
		previousPlotLon := 0.0
		for index, point := range segment {
			plotLon := point.Longitude
			if index > 0 {
				for plotLon-previousPlotLon > 180 {
					plotLon -= 360
				}
				for previousPlotLon-plotLon > 180 {
					plotLon += 360
				}
			}
			previousPlotLon = plotLon
			item := projectedTrackPoint{point: point, plotLon: plotLon}
			projectedSegment = append(projectedSegment, item)
			projected = append(projected, item)
		}
		projectedSegments = append(projectedSegments, projectedSegment)
	}
	if len(projected) == 0 {
		return trackHTMLDocument{}, errors.New("no plottable fixes found in tracked-flight recording")
	}

	minLat, maxLat := projected[0].point.Latitude, projected[0].point.Latitude
	minLon, maxLon := projected[0].plotLon, projected[0].plotLon
	for _, item := range projected[1:] {
		minLat = min(minLat, item.point.Latitude)
		maxLat = max(maxLat, item.point.Latitude)
		minLon = min(minLon, item.plotLon)
		maxLon = max(maxLon, item.plotLon)
	}
	latPad := max((maxLat-minLat)*0.08, 0.005)
	lonPad := max((maxLon-minLon)*0.08, 0.005)
	minLat, maxLat = minLat-latPad, maxLat+latPad
	minLon, maxLon = minLon-lonPad, maxLon+lonPad
	midLat := (minLat + maxLat) / 2
	midLon := (minLon + maxLon) / 2
	cosLat := math.Cos(midLat * math.Pi / 180)
	if math.Abs(cosLat) < 0.01 {
		cosLat = 0.01
	}
	worldWidth := (maxLon - minLon) * math.Abs(cosLat)
	worldHeight := maxLat - minLat
	scale := math.Min(trackHTMLPlotWidth/worldWidth, trackHTMLPlotHeight/worldHeight)
	centerX := float64(trackHTMLPlotLeft) + float64(trackHTMLPlotWidth)/2
	centerY := float64(trackHTMLPlotTop) + float64(trackHTMLPlotHeight)/2
	project := func(latitude, plotLon float64) (float64, float64) {
		x := centerX + (plotLon-midLon)*cosLat*scale
		y := centerY - (latitude-midLat)*scale
		return x, y
	}

	start := projected[0].point
	end := projected[len(projected)-1].point
	document := trackHTMLDocument{
		Query:       header.Query,
		Callsign:    header.Callsign,
		Provider:    header.Provider,
		Interval:    interval.String(),
		CreatedAt:   header.CreatedAt.UTC().Format(time.RFC3339Nano),
		Incomplete:  incomplete,
		FixCount:    len(projected),
		StartTime:   start.FixTime.Format(time.RFC3339Nano),
		StartPos:    formatTrackHTMLPosition(start),
		EndTime:     end.FixTime.Format(time.RFC3339Nano),
		EndPos:      formatTrackHTMLPosition(end),
		Attribution: trackHTMLAttributionFor(header.Provider),
	}

	latStep := niceGridStep(maxLat - minLat)
	gridMinLat := max(minLat, -90)
	gridMaxLat := min(maxLat, 90)
	for value := math.Ceil(gridMinLat/latStep) * latStep; value <= gridMaxLat+latStep*1e-9; value += latStep {
		tick := min(max(value, -90), 90)
		y := centerY - (tick-midLat)*scale
		yText := formatSVGNumber(y)
		document.GridLines = append(document.GridLines, trackHTMLGridLine{
			X1: formatSVGNumber(trackHTMLPlotLeft), Y1: yText,
			X2: formatSVGNumber(trackHTMLPlotLeft + trackHTMLPlotWidth), Y2: yText,
			Label: formatGridLatitude(tick, latStep), LabelX: formatSVGNumber(trackHTMLPlotLeft - 8), LabelY: formatSVGNumber(y + 4),
			Anchor: "end", HasText: true,
		})
	}
	lonStep := niceGridStep(maxLon - minLon)
	for value := math.Ceil(minLon/lonStep) * lonStep; value <= maxLon+lonStep*1e-9; value += lonStep {
		x := centerX + (value-midLon)*cosLat*scale
		xText := formatSVGNumber(x)
		document.GridLines = append(document.GridLines, trackHTMLGridLine{
			X1: xText, Y1: formatSVGNumber(trackHTMLPlotTop),
			X2: xText, Y2: formatSVGNumber(trackHTMLPlotTop + trackHTMLPlotHeight),
			Label: formatGridLongitude(value, lonStep), LabelX: formatSVGNumber(x), LabelY: formatSVGNumber(trackHTMLPlotTop + trackHTMLPlotHeight + 22),
			Anchor: "middle", HasText: true,
		})
	}

	for _, segment := range projectedSegments {
		coordinates := make([]string, 0, len(segment))
		for _, item := range segment {
			x, y := project(item.point.Latitude, item.plotLon)
			coordinates = append(coordinates, formatSVGNumber(x)+","+formatSVGNumber(y))
		}
		document.Segments = append(document.Segments, trackHTMLSegmentView{
			PointsAttr: strings.Join(coordinates, " "),
			ShowLine:   len(segment) > 1,
		})
	}

	for index, item := range projected {
		number := index + 1
		x, y := project(item.point.Latitude, item.plotLon)
		isStart := index == 0
		isEnd := index == len(projected)-1
		marker := "point"
		radius := "3.5"
		if isStart && isEnd {
			marker = "point start end"
			radius = "6"
		} else if isStart {
			marker = "point start"
			radius = "5"
		} else if isEnd {
			marker = "point end"
			radius = "5"
		}
		point := item.point
		document.Points = append(document.Points, trackHTMLPointView{
			Number:   number,
			Time:     point.FixTime.Format(time.RFC3339Nano),
			Aircraft: trackHTMLAircraftLabel(point),
			Position: formatTrackHTMLPosition(point),
			Altitude: formatTrackHTMLAltitude(point.AltitudeFeet),
			Speed:    formatTrackHTMLSpeed(point),
			X:        formatSVGNumber(x),
			Y:        formatSVGNumber(y),
			Radius:   radius,
			Marker:   marker,
			Title:    trackHTMLPointTitle(number, point, isStart, isEnd),
			IsStart:  isStart,
			IsEnd:    isEnd,
		})
	}
	return document, nil
}

func trackHTMLAttributionFor(provider string) trackHTMLAttribution {
	switch provider {
	case "ADSB.lol":
		return trackHTMLAttribution{
			Provider: provider,
			Notice:   "Contains information from ADSB.lol, which is made available here under the Open Database License (ODbL).",
			URLs:     []string{"https://www.adsb.lol", "https://opendatacommons.org/licenses/odbl/1-0/"},
		}
	case "ADSB.fi":
		return trackHTMLAttribution{
			Provider: provider,
			Notice:   "Live aircraft observations from ADSB.fi. Cite ADSB.fi and include its website when sharing data.",
			URLs:     []string{"https://adsb.fi"},
		}
	default:
		return trackHTMLAttribution{Provider: provider}
	}
}

func formatSVGNumber(value float64) string {
	return strconv.FormatFloat(value, 'f', 2, 64)
}

func formatTrackHTMLPosition(point trackHTMLPoint) string {
	return fmt.Sprintf("%.5f, %.5f", point.Latitude, point.Longitude)
}

func formatTrackHTMLAltitude(value *float64) string {
	if value == nil {
		return "unavailable"
	}
	return fmt.Sprintf("%.0f ft", *value)
}

func formatTrackHTMLSpeed(point trackHTMLPoint) string {
	if point.SpeedKnots == nil {
		return "unavailable"
	}
	prefix := ""
	if point.CalculatedSpeed {
		prefix = "~"
	}
	return fmt.Sprintf("%s%.0f kt", prefix, *point.SpeedKnots)
}

func trackHTMLAircraftLabel(point trackHTMLPoint) string {
	var parts []string
	if point.Hex != "" {
		parts = append(parts, point.Hex)
	}
	if point.Callsign != "" {
		parts = append(parts, point.Callsign)
	}
	if point.Registration != "" {
		parts = append(parts, point.Registration)
	}
	if len(parts) == 0 {
		return "unavailable"
	}
	return strings.Join(parts, " · ")
}

func trackHTMLPointTitle(number int, point trackHTMLPoint, isStart, isEnd bool) string {
	parts := []string{
		fmt.Sprintf("Fix %d", number),
		point.FixTime.Format(time.RFC3339Nano),
		formatTrackHTMLPosition(point),
		formatTrackHTMLAltitude(point.AltitudeFeet),
		formatTrackHTMLSpeed(point),
		trackHTMLAircraftLabel(point),
	}
	if isStart && isEnd {
		parts = append(parts, "Start / End")
	} else if isStart {
		parts = append(parts, "Start")
	} else if isEnd {
		parts = append(parts, "End")
	}
	return strings.Join(parts, " · ")
}

func niceGridStep(span float64) float64 {
	if span <= 0 {
		return 0.01
	}
	raw := span / 6
	if raw <= 0 {
		return 0.01
	}
	magnitude := math.Pow(10, math.Floor(math.Log10(raw)))
	normalized := raw / magnitude
	step := 1.0
	switch {
	case normalized > 5:
		step = 10
	case normalized > 2:
		step = 5
	case normalized > 1:
		step = 2
	}
	return step * magnitude
}

func gridPrecision(step float64) int {
	if step >= 1 {
		return 0
	}
	return int(math.Ceil(-math.Log10(step)))
}

func formatGridNumber(value float64, precision int) string {
	return strconv.FormatFloat(value, 'f', precision, 64)
}

func formatGridLatitude(value, step float64) string {
	precision := gridPrecision(step)
	if math.Abs(value) < step*1e-6 {
		return formatGridNumber(0, precision) + "°"
	}
	direction := "N"
	if value < 0 {
		direction = "S"
		value = -value
	}
	return formatGridNumber(value, precision) + "°" + direction
}

func formatGridLongitude(value, step float64) string {
	for value > 180 {
		value -= 360
	}
	for value < -180 {
		value += 360
	}
	precision := gridPrecision(step)
	if math.Abs(value) < step*1e-6 {
		return formatGridNumber(0, precision) + "°"
	}
	if math.Abs(math.Abs(value)-180) < step*1e-6 {
		return formatGridNumber(180, precision) + "°"
	}
	direction := "E"
	if value < 0 {
		direction = "W"
		value = -value
	}
	return formatGridNumber(value, precision) + "°" + direction
}

var trackHTMLTemplate = template.Must(template.New("track-html").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'">
<title>Offline track viewer — {{.Query}}</title>
<style>
:root { color-scheme: light dark; }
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
.point { fill: #0b7285; stroke: #ffffff; stroke-width: 1; }
.point.start { fill: #2b8a3e; stroke: #ffffff; stroke-width: 1.5; }
.point.end { fill: #c92a2a; stroke: #ffffff; stroke-width: 1.5; }
.point.start.end { fill: #5f3dc4; }
.legend { font-size: 12px; font-family: system-ui, sans-serif; fill: #17212b; }
.legend-dot.start { fill: #2b8a3e; }
.legend-dot.end { fill: #c92a2a; }
dl { display: grid; grid-template-columns: max-content 1fr; gap: .25rem .8rem; margin: 0; }
dt { font-weight: 600; }
dd { margin: 0; }
.table-wrap { overflow-x: auto; }
table { width: 100%; border-collapse: collapse; font-size: .92rem; }
th, td { text-align: left; padding: .4rem .55rem; border-bottom: 1px solid #e2e8f0; vertical-align: top; }
th { background: #f1f5f9; }
tr.start td:first-child { border-left: 4px solid #2b8a3e; }
tr.end td:first-child { border-left: 4px solid #c92a2a; }
.url { display: inline-block; margin-right: .8rem; word-break: break-all; font-family: ui-monospace, monospace; }
.privacy-warning { font-weight: 600; }
@media (prefers-color-scheme: dark) {
  body { background: #101418; color: #e6edf3; }
  header, section, footer { background: #161b22; border-color: #30363d; }
  .meta, .grid-label { color: #9fb0c0; }
  .grid-label { fill: #9fb0c0; }
  .legend text { fill: #e6edf3; }
  svg { background: #0d1117; }
  .grid-line { stroke: #263241; }
  th { background: #21262d; }
  th, td { border-color: #30363d; }
  .warning { background: #2b2110; border-left-color: #d29922; }
}
</style>
</head>
<body>
<main>
<header>
<h1>Offline track viewer</h1>
<p class="meta">Query: <strong>{{.Query}}</strong>{{if .Callsign}} · Callsign: <strong>{{.Callsign}}</strong>{{end}}</p>
<p class="meta">Provider: {{.Provider}} · Polling interval: {{.Interval}}{{if .CreatedAt}} · Recorded: {{.CreatedAt}}{{end}}</p>
<p class="meta">Fixes: {{.FixCount}} (repeated fixes collapsed)</p>
{{if .Incomplete}}<p class="warning">Recording incomplete: the file had no clean completion footer or was marked incomplete. Any reader warnings were printed by Aerolatch during export.</p>{{end}}
</header>
<section class="viewer" aria-labelledby="map-heading">
<h2 id="map-heading">Track map</h2>
<svg viewBox="0 0 960 640" role="img" aria-labelledby="map-title map-desc">
<title id="map-title">Track map for {{.Query}}</title>
<desc id="map-desc">Coordinate grid with automatically fitted track, start and end markers, and {{.FixCount}} recorded fixes.</desc>
<rect class="plot-frame" x="70" y="30" width="860" height="550" />
{{range .GridLines}}<line class="grid-line" x1="{{.X1}}" y1="{{.Y1}}" x2="{{.X2}}" y2="{{.Y2}}" />{{if .HasText}}<text class="grid-label" x="{{.LabelX}}" y="{{.LabelY}}" text-anchor="{{.Anchor}}">{{.Label}}</text>{{end}}
{{end}}{{range .Segments}}{{if .ShowLine}}<polyline class="track-line" points="{{.PointsAttr}}" />{{end}}
{{end}}{{range .Points}}<circle class="{{.Marker}}" cx="{{.X}}" cy="{{.Y}}" r="{{.Radius}}"><title>{{.Title}}</title></circle>
{{end}}<g class="legend" transform="translate(80 14)">
<circle class="legend-dot start" cx="0" cy="0" r="4" /><text x="10" y="4">Start</text>
<circle class="legend-dot end" cx="70" cy="0" r="4" /><text x="80" y="4">End</text>
</g>
</svg>
</section>
<section>
<h2>Start and end</h2>
<dl>
<dt>Start</dt><dd>{{.StartTime}} · {{.StartPos}}</dd>
<dt>End</dt><dd>{{.EndTime}} · {{.EndPos}}</dd>
</dl>
</section>
<section>
<h2>Fixes</h2>
<div class="table-wrap">
<table>
<thead><tr><th>#</th><th>Fix time (UTC)</th><th>Aircraft</th><th>Position (lat, lon)</th><th>Altitude</th><th>Speed</th></tr></thead>
<tbody>
{{range .Points}}<tr class="{{if .IsStart}}start{{end}} {{if .IsEnd}}end{{end}}"><td>{{.Number}}</td><td>{{.Time}}</td><td>{{.Aircraft}}</td><td>{{.Position}}</td><td>{{.Altitude}}</td><td>{{.Speed}}</td></tr>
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
<p class="privacy-warning">Sharing this HTML file shares recorded flight identity, route, positions, timestamps, altitude, speed, and other location data.</p>
<p>This viewer is self-contained: it makes no external requests and loads no external scripts, styles, fonts, or images.</p>
</footer>
</main>
</body>
</html>
`))
