package cli

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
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

//go:embed assets/maplibre-gl.js
var mapLibreGLJS string

//go:embed assets/maplibre-gl.css
var mapLibreGLCSS string

//go:embed assets/LICENSE-maplibre-gl.txt
var mapLibreGLLicense string

const (
	mapLibreGLVersion     = "5.24.2"
	mapLibreGLLicenseName = "BSD-3-Clause"
	mapLibreGLStyleURL    = "https://tiles.openfreemap.org/styles/liberty"
	mapLibreGLAttribution = "OpenFreeMap © OpenMapTiles Data from OpenStreetMap"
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

	MapEnabled          bool
	MapLibreVersion     string
	MapLibreLicenseName string
	MapLibreAttribution string
	MapLibreCSS         template.CSS
	MapLibreJS          template.JS
	MapLibreLicense     string
	MapDataJSON         template.JS
	MapAppJS            template.JS
}

type trackHTMLMapPoint struct {
	ID        int     `json:"id"`
	Time      string  `json:"time"`
	Aircraft  string  `json:"aircraft"`
	Position  string  `json:"position"`
	Altitude  string  `json:"altitude"`
	Speed     string  `json:"speed"`
	Latitude  float64 `json:"lat"`
	Longitude float64 `json:"lon"`
	Title     string  `json:"title"`
	Start     bool    `json:"start,omitempty"`
	End       bool    `json:"end,omitempty"`
}

type trackHTMLMapData struct {
	Points   []trackHTMLMapPoint `json:"points"`
	Segments [][][2]float64      `json:"segments"`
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

func replayTrackHTML(ctx context.Context, reader *recording.TrackReader, outputPath, basemap string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(outputPath) == "" {
		return errors.New("--html requires a file path")
	}
	if basemap != "" && basemap != "openfreemap" {
		return errors.New("--basemap must be \"openfreemap\" (omit for offline HTML)")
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
	document, err := buildTrackHTMLDocument(reader.Header(), reader.Interval(), !reader.Complete(), segments, basemap == "openfreemap")
	if err != nil {
		return err
	}
	document.MapEnabled = basemap == "openfreemap"
	if document.MapEnabled {
		document.MapLibreVersion = mapLibreGLVersion
		document.MapLibreLicenseName = mapLibreGLLicenseName
		document.MapLibreAttribution = mapLibreGLAttribution
		document.MapLibreCSS = template.CSS(strings.ReplaceAll(mapLibreGLCSS, "</style", "<\\/style"))
		document.MapLibreJS = template.JS(strings.ReplaceAll(mapLibreGLJS, "</script", "<\\/script"))
		document.MapLibreLicense = mapLibreGLLicense
		document.MapAppJS = template.JS(trackHTMLMapAppJS)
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

func buildTrackHTMLDocument(header recording.TrackHeader, interval time.Duration, incomplete bool, segments [][]trackHTMLPoint, mapEnabled bool) (trackHTMLDocument, error) {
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

	var mapPoints []trackHTMLMapPoint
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
		view := trackHTMLPointView{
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
		}
		document.Points = append(document.Points, view)
		if mapEnabled {
			mapPoints = append(mapPoints, trackHTMLMapPoint{
				ID: number, Time: view.Time, Aircraft: view.Aircraft, Position: view.Position,
				Altitude: view.Altitude, Speed: view.Speed, Latitude: point.Latitude, Longitude: point.Longitude,
				Title: view.Title, Start: isStart, End: isEnd,
			})
		}
	}
	if mapEnabled {
		var mapSegments = make([][][2]float64, 0)
		for _, segment := range segments {
			mapSegments = append(mapSegments, splitTrackHTMLMapSegment(segment)...)
		}
		encoded, err := json.Marshal(trackHTMLMapData{Points: mapPoints, Segments: mapSegments})
		if err != nil {
			return trackHTMLDocument{}, err
		}
		document.MapDataJSON = template.JS(encoded)
	}
	return document, nil
}

func splitTrackHTMLMapSegment(segment []trackHTMLPoint) [][][2]float64 {
	if len(segment) < 2 {
		return nil
	}
	lines := make([][][2]float64, 0, 1)
	current := [][2]float64{{segment[0].Longitude, segment[0].Latitude}}
	for index := 1; index < len(segment); index++ {
		previous, next := segment[index-1], segment[index]
		delta := next.Longitude - previous.Longitude
		if delta > 180 || delta < -180 {
			edge, otherEdge := 180.0, -180.0
			adjustedNext := next.Longitude + 360
			if delta > 180 {
				edge, otherEdge = -180.0, 180.0
				adjustedNext = next.Longitude - 360
			}
			span := adjustedNext - previous.Longitude
			fraction := 0.0
			if span != 0 {
				fraction = (edge - previous.Longitude) / span
			}
			crossingLatitude := previous.Latitude + fraction*(next.Latitude-previous.Latitude)
			current = append(current, [2]float64{edge, crossingLatitude})
			if len(current) >= 2 {
				lines = append(lines, current)
			}
			current = [][2]float64{{otherEdge, crossingLatitude}, {next.Longitude, next.Latitude}}
			continue
		}
		current = append(current, [2]float64{next.Longitude, next.Latitude})
	}
	if len(current) >= 2 {
		lines = append(lines, current)
	}
	return lines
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

const trackHTMLMapAppJS = `(function () {
  "use strict";
  const dataNode = document.getElementById("track-map-data");
  const data = JSON.parse(dataNode.textContent);
  data.segments = Array.isArray(data.segments) ? data.segments : [];
  const offlineStatus = document.getElementById("basemap-status");
  const loadButton = document.getElementById("load-basemap");
  const detailsEmpty = document.getElementById("fix-details-empty");
  const detailsValues = document.getElementById("fix-details-values");
  const fields = {
    number: document.getElementById("fix-detail-number"),
    time: document.getElementById("fix-detail-time"),
    aircraft: document.getElementById("fix-detail-aircraft"),
    position: document.getElementById("fix-detail-position"),
    altitude: document.getElementById("fix-detail-altitude"),
    speed: document.getElementById("fix-detail-speed"),
  };
  const state = {
    data: data,
    map: null,
    mapInitialized: false,
    mapReady: false,
    mapIdle: false,
    routeLayersAdded: false,
    selectedFixID: null,
    lastMapError: null,
  };
  window.__trackHTMLMap = state;

  function selectFix(rawID) {
    const id = Number(rawID);
    const point = data.points.find(function (item) { return item.id === id; });
    if (!point) return false;
    state.selectedFixID = id;
    document.querySelectorAll("#offline-plot circle.point[data-fix-id]").forEach(function (node) {
      const selected = node.getAttribute("data-fix-id") === String(id);
      node.classList.toggle("selected", selected);
      node.setAttribute("aria-pressed", selected ? "true" : "false");
    });
    fields.number.textContent = String(point.id);
    fields.time.textContent = point.time;
    fields.aircraft.textContent = point.aircraft;
    fields.position.textContent = point.position;
    fields.altitude.textContent = point.altitude;
    fields.speed.textContent = point.speed;
    detailsEmpty.hidden = true;
    detailsValues.hidden = false;
    if (state.map && state.map.getLayer("track-route-points")) {
      state.map.setPaintProperty("track-route-points", "circle-stroke-width", ["case", ["==", ["get", "id"], id], 3, 1.5]);
      state.map.setPaintProperty("track-route-points", "circle-stroke-color", ["case", ["==", ["get", "id"], id], "#111111", "#ffffff"]);
    }
    return true;
  }
  window.__trackHTMLMap.selectFix = selectFix;

  document.querySelectorAll("#offline-plot circle.point[data-fix-id]").forEach(function (node) {
    node.addEventListener("click", function () { selectFix(node.getAttribute("data-fix-id")); });
    node.addEventListener("keydown", function (event) {
      if (event.key === "Enter" || event.key === " ") {
        event.preventDefault();
        selectFix(node.getAttribute("data-fix-id"));
      }
    });
  });

  function fitBasemap(map) {
    const points = data.points;
    if (!points.length) return;
    const first = points[0];
    let minLat = 90, maxLat = -90, minDLon = 0, maxDLon = 0;
    points.forEach(function (point) {
      minLat = Math.min(minLat, point.lat);
      maxLat = Math.max(maxLat, point.lat);
      const delta = ((point.lon - first.lon + 540) % 360) - 180;
      minDLon = Math.min(minDLon, delta);
      maxDLon = Math.max(maxDLon, delta);
    });
    const clampedMinLat = Math.min(85, Math.max(-85, minLat));
    const clampedMaxLat = Math.min(85, Math.max(-85, maxLat));
    const latSpan = Math.max(clampedMaxLat - clampedMinLat, 0.02);
    const lonSpan = Math.max(maxDLon - minDLon, 0.02);
    const centerLat = Math.min(85, Math.max(-85, (clampedMinLat + clampedMaxLat) / 2));
    let centerLon = first.lon + (minDLon + maxDLon) / 2;
    centerLon = ((centerLon + 540) % 360) - 180;
    const mercY = function (latitude) { return Math.log(Math.tan(Math.PI / 4 + (latitude * Math.PI / 180) / 2)); };
    const ySpan = Math.max(Math.abs(mercY(clampedMaxLat) - mercY(clampedMinLat)), 0.01);
    const width = map.getContainer().clientWidth || 960;
    const height = map.getContainer().clientHeight || 420;
    const padding = 48;
    const zoomX = Math.log2(Math.max(1, width - 2 * padding) / ((lonSpan / 360) * 512));
    const zoomY = Math.log2(Math.max(1, height - 2 * padding) / ((ySpan / (2 * Math.PI)) * 512));
    let zoom = Math.min(zoomX, zoomY, 12);
    if (!Number.isFinite(zoom)) zoom = 8;
    map.jumpTo({ center: [centerLon, centerLat], zoom: Math.max(0, zoom) });
  }

  function addRouteLayers(map) {
    if (map.getSource("track-route")) return;
    const features = [];
    data.segments.forEach(function (segment, index) {
      features.push({ type: "Feature", properties: { kind: "route-segment", segment: index + 1 }, geometry: { type: "LineString", coordinates: segment } });
    });
    data.points.forEach(function (point) {
      features.push({ type: "Feature", properties: { kind: "fix", id: point.id, title: point.title }, geometry: { type: "Point", coordinates: [point.lon, point.lat] } });
    });
    map.addSource("track-route", { type: "geojson", data: { type: "FeatureCollection", features: features } });
    map.addLayer({
      id: "track-route-line",
      type: "line",
      source: "track-route",
      filter: ["==", ["geometry-type"], "LineString"],
      layout: { "line-cap": "round", "line-join": "round" },
      paint: { "line-color": "#d9480f", "line-width": 5, "line-opacity": 0.95 },
    });
    map.addLayer({
      id: "track-route-points",
      type: "circle",
      source: "track-route",
      filter: ["==", ["geometry-type"], "Point"],
      paint: { "circle-radius": 5, "circle-color": "#176da3", "circle-stroke-color": "#ffffff", "circle-stroke-width": 1.5 },
    });
    map.on("click", "track-route-points", function (event) {
      if (event.features && event.features.length > 0) {
        selectFix(event.features[0].properties.id);
      }
    });
    map.on("mouseenter", "track-route-points", function () { map.getCanvas().style.cursor = "pointer"; });
    map.on("mouseleave", "track-route-points", function () { map.getCanvas().style.cursor = ""; });
    state.routeLayersAdded = true;
    fitBasemap(map);
  }

  function reportBasemapUnavailable(error) {
    const message = error && error.message ? error.message : String(error);
    state.lastMapError = message;
    state.mapReady = false;
    state.mapIdle = false;
    state.routeLayersAdded = false;
    state.mapInitialized = false;
    if (state.map && typeof state.map.remove === "function") {
      try { state.map.remove(); } catch (ignored) {}
    }
    state.map = null;
    window.__trackHTMLMap.map = null;
    loadButton.disabled = false;
    loadButton.textContent = "Retry OpenFreeMap basemap (external tile requests)";
    offlineStatus.textContent = "Basemap unavailable; offline plot and fix details remain usable: " + message;
  }

  loadButton.addEventListener("click", function () {
    if (state.mapInitialized) return;
    state.mapInitialized = true;
    loadButton.disabled = true;
    loadButton.textContent = "OpenFreeMap basemap loading...";
    offlineStatus.textContent = "Loading OpenFreeMap basemap from https://tiles.openfreemap.org; the offline plot above remains usable if requests fail.";
    if (typeof maplibregl === "undefined") {
      reportBasemapUnavailable("MapLibre GL JS did not load");
      return;
    }
    try {
      const map = new maplibregl.Map({
        container: "basemap-map",
        style: "https://tiles.openfreemap.org/styles/liberty",
        center: [data.points[0].lon, data.points[0].lat],
        zoom: 8,
        attributionControl: false,
        fadeDuration: 0,
      });
      state.map = map;
      window.__trackHTMLMap.map = map;
      map.addControl(new maplibregl.AttributionControl({ compact: false }), "bottom-right");
      map.addControl(new maplibregl.NavigationControl(), "top-right");
      map.on("style.load", function () {
        if (state.map !== map) return;
        try {
          addRouteLayers(map);
          state.mapReady = true;
          if (state.selectedFixID !== null) selectFix(state.selectedFixID);
          offlineStatus.textContent = "OpenFreeMap basemap loaded. Segmented route and attribution are visible; offline plot remains available.";
        } catch (error) {
          reportBasemapUnavailable(error);
        }
      });
      map.on("idle", function () {
        if (state.map !== map) return;
        state.mapIdle = true;
      });
      map.on("error", function (event) {
        if (state.map !== map) return;
        const message = event && event.error && event.error.message ? event.error.message : String(event && event.error || event);
        state.lastMapError = message;
        if (state.mapReady) {
          offlineStatus.textContent = "Basemap tile request failed; loaded map remains usable and offline plot remains available: " + message;
          return;
        }
        reportBasemapUnavailable(message);
      });
    } catch (error) {
      reportBasemapUnavailable(error);
    }
  });
})();`

var trackHTMLTemplate = template.Must(template.New("track-html").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="{{if .MapEnabled}}default-src 'none'; script-src 'unsafe-inline' blob:; style-src 'unsafe-inline'; img-src data: blob: https://tiles.openfreemap.org; font-src https://tiles.openfreemap.org; connect-src https://tiles.openfreemap.org; worker-src blob:{{else}}default-src 'none'; style-src 'unsafe-inline'{{end}}">
<title>Offline track viewer — {{.Query}}</title>
{{if .MapEnabled}}<style>{{.MapLibreCSS}}</style>{{end}}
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
{{if .MapEnabled}}<style>
[hidden] { display: none !important; }
.point.selected { stroke: #111111; stroke-width: 3; }
.notice { border-left: 4px solid #c57a00; background: #fff8e6; padding: .65rem .8rem; border-radius: 4px; margin: .5rem 0 .75rem; color: #17212b; }
#load-basemap { border: 1px solid #145a86; background: #176da3; color: #ffffff; border-radius: 6px; padding: .55rem .8rem; font: inherit; font-weight: 600; cursor: pointer; }
#load-basemap:disabled { opacity: .65; cursor: default; }
#basemap-map { height: 420px; margin-top: .85rem; border: 1px solid #d7e1ec; border-radius: 6px; background: #eef3f8; overflow: hidden; }
#basemap-map:empty::before { content: "Basemap not loaded"; display: grid; place-items: center; height: 100%; color: #647789; font-size: .95rem; }
.status { margin: .6rem 0 0; color: #31495c; font-size: .92rem; }
details pre { white-space: pre-wrap; overflow-wrap: anywhere; font-size: .78rem; background: #f6f8fb; color: #17212b; padding: .75rem; border-radius: 4px; }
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
<p class="meta">Fixes: {{.FixCount}} (repeated fixes collapsed)</p>
{{if .Incomplete}}<p class="warning">Recording incomplete: the file had no clean completion footer or was marked incomplete. Any reader warnings were printed by Aerolatch during export.</p>{{end}}
</header>
<section class="viewer" aria-labelledby="map-heading">
<h2 id="map-heading">Track map</h2>
<svg{{if .MapEnabled}} id="offline-plot"{{end}} viewBox="0 0 960 640" role="img" aria-labelledby="map-title map-desc">
<title id="map-title">Track map for {{.Query}}</title>
<desc id="map-desc">Coordinate grid with automatically fitted track, start and end markers, and {{.FixCount}} recorded fixes.</desc>
<rect class="plot-frame" x="70" y="30" width="860" height="550" />
{{range .GridLines}}<line class="grid-line" x1="{{.X1}}" y1="{{.Y1}}" x2="{{.X2}}" y2="{{.Y2}}" />{{if .HasText}}<text class="grid-label" x="{{.LabelX}}" y="{{.LabelY}}" text-anchor="{{.Anchor}}">{{.Label}}</text>{{end}}
{{end}}{{range .Segments}}{{if .ShowLine}}<polyline class="track-line" points="{{.PointsAttr}}" />{{end}}
{{end}}{{range .Points}}<circle class="{{.Marker}}" cx="{{.X}}" cy="{{.Y}}" r="{{.Radius}}"{{if $.MapEnabled}} data-fix-id="{{.Number}}" tabindex="0" role="button" aria-label="{{.Title}}"{{end}}><title>{{.Title}}</title></circle>
{{end}}<g class="legend" transform="translate(80 14)">
<circle class="legend-dot start" cx="0" cy="0" r="4" /><text x="10" y="4">Start</text>
<circle class="legend-dot end" cx="70" cy="0" r="4" /><text x="80" y="4">End</text>
</g>
</svg>
</section>
{{if .MapEnabled}}
<section class="viewer" aria-labelledby="basemap-heading">
<h2 id="basemap-heading">Optional OpenFreeMap basemap <span class="badge">opt-in · external tile requests</span></h2>
<p id="basemap-notice" class="notice">MapLibre GL JS is bundled locally, but the interactive map is not initialized until you click <strong>Load OpenFreeMap basemap</strong>. Loading it makes external requests to <code>https://tiles.openfreemap.org</code> for the OpenFreeMap style, vector tiles, glyphs, and sprites. Those requests reveal your IP address and the map area you view to OpenFreeMap and its infrastructure. The local recording file itself stays on this device unless you share it.</p>
<button id="load-basemap" type="button">Load OpenFreeMap basemap (external tile requests)</button>
<div id="basemap-map" aria-label="Optional OpenFreeMap map"></div>
<p id="basemap-status" class="status" aria-live="polite">Basemap not loaded; the offline plot remains available.</p>
</section>
<section class="card" aria-labelledby="fix-details-heading">
<h2 id="fix-details-heading">Fix details</h2>
<p id="fix-details-empty" class="status">Select a fix marker in either plot to inspect its recorded details.</p>
<dl id="fix-details-values" hidden>
<dt>Fix</dt><dd id="fix-detail-number"></dd>
<dt>Fix time (UTC)</dt><dd id="fix-detail-time"></dd>
<dt>Aircraft</dt><dd id="fix-detail-aircraft"></dd>
<dt>Position (lat, lon)</dt><dd id="fix-detail-position"></dd>
<dt>Altitude</dt><dd id="fix-detail-altitude"></dd>
<dt>Speed</dt><dd id="fix-detail-speed"></dd>
</dl>
</section>
{{end}}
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
{{if .MapEnabled}}
<section>
<h2>Basemap notices</h2>
<p>Optional basemap: MapLibre GL JS {{.MapLibreVersion}} ({{.MapLibreLicenseName}}), bundled locally. Basemap attribution: {{.MapLibreAttribution}}.</p>
<p>Before opt-in this viewer makes no external requests. After opt-in, permitted external resources are restricted to <code>https://tiles.openfreemap.org</code>; tile and style requests reveal your IP address and viewed map area to that service. The offline plot remains usable if the basemap fails.</p>
<details><summary>MapLibre GL JS third-party license notices</summary><pre>{{.MapLibreLicense}}</pre></details>
</section>
{{end}}
<p class="privacy-warning">Sharing this HTML file shares recorded flight identity and query, positions, timestamps, altitude, speed, and other location data.</p>
{{if .MapEnabled}}<p>Before basemap opt-in this viewer makes no external requests; after opt-in, external resources are restricted to https://tiles.openfreemap.org.</p>{{else}}<p>This viewer is self-contained: it makes no external requests and loads no external scripts, styles, fonts, or images.</p>{{end}}
</footer>
</main>
{{if .MapEnabled}}
<script type="application/json" id="track-map-data">{{.MapDataJSON}}</script>
<script>{{.MapLibreJS}}</script>
<script>{{.MapAppJS}}</script>
{{end}}
</body>
</html>
`))
