// Package trackweb renders self-contained HTML viewers for recorded tracked
// flights, including normalized playback data, SVG geometry and embedded assets.
package trackweb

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

//go:embed assets/playback_core.js
var playbackCoreJS string

//go:embed assets/playback_app.js
var playbackAppJS string

//go:embed assets/map_app.js
var mapAppJS string

const (
	mapLibreGLVersion        = "5.24.2"
	mapLibreGLLicenseName    = "BSD-3-Clause"
	mapLibreGLStyleURL       = "https://tiles.openfreemap.org/styles/liberty"
	mapLibreGLAttribution    = "OpenFreeMap © OpenMapTiles Data from OpenStreetMap"
	playbackDataSchema       = "aerolatch.track-playback/v1"
	trackHTMLOutputChunkSize = 32 * 1024
)

// Options controls optional browser replay features.
type Options struct {
	// Basemap is empty for the offline SVG viewer or "openfreemap" for the
	// bundled opt-in OpenFreeMap map.
	Basemap string
}

type trackHTMLPoint struct {
	Hex                    string
	Callsign               string
	Registration           string
	Type                   string
	FixTime                time.Time
	Latitude               float64
	Longitude              float64
	AltitudeFeet           *float64
	SpeedKnots             *float64
	CalculatedSpeed        bool
	HeadingDeg             *float64
	CalculatedHeading      bool
	VerticalRateFPM        *float64
	CalculatedVerticalRate bool
	OnGround               *bool
}

type projectedTrackPoint struct {
	point   trackHTMLPoint
	plotLon float64
	x       float64
	y       float64
}

type trackSegmentRange struct {
	StartFix int
	EndFix   int
}

type trackGap struct {
	AfterFix        int
	BeforeFix       int
	Reason          string
	RecordedDeltaMs int64
	StartTimeMs     int64
	EndTimeMs       int64
}

type trackData struct {
	Points   []trackHTMLPoint
	Segments []trackSegmentRange
	Gaps     []trackGap
}

type playbackFix struct {
	ID                int      `json:"id"`
	Index             int      `json:"index"`
	Segment           int      `json:"segment"`
	TimeMs            int64    `json:"time_ms"`
	TimeUTC           string   `json:"time_utc"`
	Lat               float64  `json:"lat"`
	Lon               float64  `json:"lon"`
	SvgX              float64  `json:"svg_x"`
	SvgY              float64  `json:"svg_y"`
	AltitudeFeet      *float64 `json:"altitude_ft"`
	SpeedKt           *float64 `json:"speed_kt"`
	CalculatedSpeed   bool     `json:"calculated_speed"`
	HeadingDeg        *float64 `json:"heading_deg"`
	CalculatedHeading bool     `json:"calculated_heading"`
	Callsign          string   `json:"callsign"`
	Registration      string   `json:"registration"`
	Hex               string   `json:"hex"`
	Aircraft          string   `json:"aircraft"`
	Position          string   `json:"position"`
	Altitude          string   `json:"altitude"`
	Speed             string   `json:"speed"`
	Heading           string   `json:"heading"`
	Title             string   `json:"title"`
}

type playbackSegment struct {
	Index       int            `json:"index"`
	StartFix    int            `json:"start_fix"`
	EndFix      int            `json:"end_fix"`
	StartTimeMs int64          `json:"start_time_ms"`
	EndTimeMs   int64          `json:"end_time_ms"`
	MapLines    [][][2]float64 `json:"map_lines"`
}

type playbackGap struct {
	AfterFix        int    `json:"after_fix"`
	BeforeFix       int    `json:"before_fix"`
	Reason          string `json:"reason"`
	RecordedDeltaMs int64  `json:"recorded_delta_ms"`
	StartTimeMs     int64  `json:"start_time_ms"`
	EndTimeMs       int64  `json:"end_time_ms"`
}

type playbackData struct {
	Schema     string            `json:"schema"`
	Query      string            `json:"query"`
	Callsign   string            `json:"callsign"`
	Provider   string            `json:"provider"`
	IntervalMs int64             `json:"interval_ms"`
	DurationMs int64             `json:"duration_ms"`
	Fixes      []playbackFix     `json:"fixes"`
	Segments   []playbackSegment `json:"segments"`
	Gaps       []playbackGap     `json:"gaps"`
}

type trackHTMLMapPoint struct {
	ID        int     `json:"id"`
	Time      string  `json:"time"`
	Aircraft  string  `json:"aircraft"`
	Position  string  `json:"position"`
	Altitude  string  `json:"altitude"`
	Speed     string  `json:"speed"`
	Heading   string  `json:"heading"`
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
	X1      string `json:"x1"`
	Y1      string `json:"y1"`
	X2      string `json:"x2"`
	Y2      string `json:"y2"`
	Label   string `json:"label"`
	LabelX  string `json:"label_x"`
	LabelY  string `json:"label_y"`
	Anchor  string `json:"anchor"`
	HasText bool   `json:"has_text"`
}

type trackHTMLSegmentView struct {
	Index      int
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
	Heading  string
	X        string
	Y        string
	Radius   string
	Marker   string
	Title    string
	IsStart  bool
	IsEnd    bool
}

type playbackInitialView struct {
	Callsign      string
	Registration  string
	Hex           string
	Altitude      string
	Speed         string
	Heading       string
	Position      string
	Time          string
	PositionState string
}

type trackHTMLDocument struct {
	Query       string
	Callsign    string
	Provider    string
	Interval    string
	CreatedAt   string
	Incomplete  bool
	FixCount    int
	DurationMs  int64
	StartTime   string
	StartPos    string
	EndTime     string
	EndPos      string
	GridLines   []trackHTMLGridLine
	Segments    []trackHTMLSegmentView
	Points      []trackHTMLPointView
	Attribution trackHTMLAttribution
	Initial     playbackInitialView

	PlaybackDataJSON template.JS
	PlaybackCoreJS   template.JS
	PlaybackAppJS    template.JS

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

const (
	trackHTMLPlotLeft   = 70
	trackHTMLPlotTop    = 30
	trackHTMLPlotWidth  = 860
	trackHTMLPlotHeight = 550
)

// Export writes an HTML viewer for a tracked-flight recording without
// overwriting an existing path and cleans up partial output on error or
// cancellation.
func Export(ctx context.Context, reader *recording.TrackReader, outputPath string, options Options) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(outputPath) == "" {
		return errors.New("--html requires a file path")
	}
	if options.Basemap != "" && options.Basemap != "openfreemap" {
		return errors.New("--basemap must be \"openfreemap\" (omit for offline HTML)")
	}
	if err := ensureHTMLOutputAvailable(outputPath); err != nil {
		return err
	}
	data, err := Render(ctx, reader, options)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return writeHTMLNoOverwrite(ctx, outputPath, data)
}

// Render builds the self-contained HTML viewer for a tracked-flight recording.
func Render(ctx context.Context, reader *recording.TrackReader, options Options) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if options.Basemap != "" && options.Basemap != "openfreemap" {
		return nil, errors.New("--basemap must be \"openfreemap\" (omit for offline HTML)")
	}
	data, err := collectTrack(ctx, reader)
	if err != nil {
		return nil, err
	}
	if len(data.Points) == 0 {
		return nil, errors.New("no plottable fixes found in tracked-flight recording")
	}
	document, err := buildTrackHTMLDocument(reader.Header(), reader.Interval(), !reader.Complete(), data, options.Basemap == "openfreemap")
	if err != nil {
		return nil, err
	}
	if document.MapEnabled {
		document.MapLibreVersion = mapLibreGLVersion
		document.MapLibreLicenseName = mapLibreGLLicenseName
		document.MapLibreAttribution = mapLibreGLAttribution
		document.MapLibreCSS = template.CSS(strings.ReplaceAll(mapLibreGLCSS, "</style", "<\\/style"))
		document.MapLibreJS = template.JS(strings.ReplaceAll(mapLibreGLJS, "</script", "<\\/script"))
		document.MapLibreLicense = mapLibreGLLicense
		document.MapAppJS = template.JS(strings.ReplaceAll(mapAppJS, "</script", "<\\/script"))
	}
	document.PlaybackCoreJS = template.JS(strings.ReplaceAll(playbackCoreJS, "</script", "<\\/script"))
	document.PlaybackAppJS = template.JS(strings.ReplaceAll(playbackAppJS, "</script", "<\\/script"))
	var output bytes.Buffer
	if err := trackHTMLTemplate.Execute(&output, document); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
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

func collectTrack(ctx context.Context, reader *recording.TrackReader) (trackData, error) {
	interval := reader.Interval()
	seen := make(map[string]struct{})
	var data trackData
	pendingGap := false
	for {
		if err := ctx.Err(); err != nil {
			return trackData{}, err
		}
		snapshot, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return data, nil
		}
		if err != nil {
			return trackData{}, err
		}
		snapshotHasValidFix := false
		for _, aircraft := range snapshot.Aircraft {
			point, ok := makeTrackHTMLPoint(aircraft)
			if !ok {
				continue
			}
			snapshotHasValidFix = true
			key := trackFixKey(point)
			if _, duplicate := seen[key]; duplicate {
				continue
			}
			seen[key] = struct{}{}
			index := len(data.Points)
			reason := ""
			if index > 0 {
				reason = classifyTrackGap(pendingGap, data.Points[index-1], point, interval)
			}
			startSegment := index == 0 || reason != ""
			if reason != "" {
				previous := data.Points[index-1]
				data.Gaps = append(data.Gaps, trackGap{
					AfterFix: index - 1, BeforeFix: index, Reason: reason,
					RecordedDeltaMs: point.FixTime.Sub(previous.FixTime).Milliseconds(),
					StartTimeMs:     previous.FixTime.UnixMilli(), EndTimeMs: point.FixTime.UnixMilli(),
				})
			}
			pendingGap = false
			data.Points = append(data.Points, point)
			if startSegment {
				data.Segments = append(data.Segments, trackSegmentRange{StartFix: index, EndFix: index})
			} else {
				data.Segments[len(data.Segments)-1].EndFix = index
			}
		}
		if !snapshotHasValidFix && len(data.Points) > 0 {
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
	point := trackHTMLPointFields(aircraft)
	point.FixTime = aircraft.PositionUpdated.UTC()
	point.Latitude = latitude
	point.Longitude = longitude
	return point, true
}

func trackHTMLPointFields(aircraft flight.Aircraft) trackHTMLPoint {
	point := trackHTMLPoint{
		Hex:          aircraft.Hex,
		Callsign:     aircraft.Callsign,
		Registration: aircraft.Registration,
		Type:         aircraft.Type,
	}
	if aircraft.OnGround != nil {
		onGround := *aircraft.OnGround
		point.OnGround = &onGround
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
	if heading, ok := finiteValue(aircraft.Track); ok {
		point.HeadingDeg = &heading
	} else if aircraft.Calculated != nil && aircraft.Calculated.GroundTrack != nil {
		if heading, ok := finiteValue(&aircraft.Calculated.GroundTrack.Value); ok {
			point.HeadingDeg = &heading
			point.CalculatedHeading = true
		}
	}
	if vertical, ok := finiteValue(aircraft.VerticalRate); ok {
		point.VerticalRateFPM = &vertical
	} else if aircraft.Calculated != nil && aircraft.Calculated.VerticalRate != nil {
		if vertical, ok := finiteValue(&aircraft.Calculated.VerticalRate.Value); ok {
			point.VerticalRateFPM = &vertical
			point.CalculatedVerticalRate = true
		}
	}
	return point
}

func trackFixKey(point trackHTMLPoint) string {
	return point.Hex + "|" + strconv.FormatInt(point.FixTime.UnixNano(), 10)
}

func classifyTrackGap(pendingGap bool, previous, point trackHTMLPoint, interval time.Duration) string {
	delta := point.FixTime.Sub(previous.FixTime)
	switch {
	case pendingGap:
		return "missing_fix"
	case point.Hex != previous.Hex:
		return "aircraft_change"
	case delta <= 0:
		return "non_positive_interval"
	case delta > 2*interval:
		return "long_gap"
	default:
		return ""
	}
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

func buildTrackHTMLDocument(header recording.TrackHeader, interval time.Duration, incomplete bool, data trackData, mapEnabled bool) (trackHTMLDocument, error) {
	projected := make([]projectedTrackPoint, len(data.Points))
	for _, segment := range data.Segments {
		previousPlotLon := 0.0
		for index := segment.StartFix; index <= segment.EndFix; index++ {
			point := data.Points[index]
			plotLon := point.Longitude
			if index > segment.StartFix {
				for plotLon-previousPlotLon > 180 {
					plotLon -= 360
				}
				for previousPlotLon-plotLon > 180 {
					plotLon += 360
				}
			}
			previousPlotLon = plotLon
			projected[index] = projectedTrackPoint{point: point, plotLon: plotLon}
		}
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
	for index := range projected {
		projected[index].x, projected[index].y = project(projected[index].point.Latitude, projected[index].plotLon)
	}
	projectedSegments := make([][]projectedTrackPoint, len(data.Segments))
	for segmentIndex, segment := range data.Segments {
		projectedSegments[segmentIndex] = make([]projectedTrackPoint, 0, segment.EndFix-segment.StartFix+1)
		for index := segment.StartFix; index <= segment.EndFix; index++ {
			projectedSegments[segmentIndex] = append(projectedSegments[segmentIndex], projected[index])
		}
	}

	start := projected[0].point
	end := projected[len(projected)-1].point
	durationMs := timelineDurationMs(projected)
	document := trackHTMLDocument{
		Query:       header.Query,
		Callsign:    header.Callsign,
		Provider:    header.Provider,
		Interval:    interval.String(),
		CreatedAt:   header.CreatedAt.UTC().Format(time.RFC3339Nano),
		Incomplete:  incomplete,
		FixCount:    len(projected),
		DurationMs:  durationMs,
		StartTime:   start.FixTime.Format(time.RFC3339Nano),
		StartPos:    formatTrackHTMLPosition(start),
		EndTime:     end.FixTime.Format(time.RFC3339Nano),
		EndPos:      formatTrackHTMLPosition(end),
		Attribution: trackHTMLAttributionFor(header.Provider),
		MapEnabled:  mapEnabled,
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

	for segmentIndex := range projectedSegments {
		segment := projectedSegments[segmentIndex]
		coordinates := make([]string, 0, len(segment))
		for _, item := range segment {
			coordinates = append(coordinates, formatSVGNumber(item.x)+","+formatSVGNumber(item.y))
		}
		document.Segments = append(document.Segments, trackHTMLSegmentView{
			Index:      segmentIndex,
			PointsAttr: strings.Join(coordinates, " "),
			ShowLine:   len(segment) > 1,
		})
	}

	segmentForPoint := make([]int, len(projected))
	globalIndex := 0
	for segmentIndex, segment := range data.Segments {
		for index := segment.StartFix; index <= segment.EndFix; index++ {
			segmentForPoint[globalIndex] = segmentIndex
			globalIndex++
		}
	}
	playbackFixes := make([]playbackFix, 0, len(projected))
	var mapPoints []trackHTMLMapPoint
	for index, item := range projected {
		number := index + 1
		point := item.point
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
		view := trackHTMLPointView{
			Number: number, Time: point.FixTime.Format(time.RFC3339Nano),
			Aircraft: trackHTMLAircraftLabel(point), Position: formatTrackHTMLPosition(point),
			Altitude: formatTrackHTMLAltitude(point.AltitudeFeet), Speed: formatTrackHTMLSpeed(point),
			Heading: formatTrackHTMLHeading(point), X: formatSVGNumber(item.x), Y: formatSVGNumber(item.y),
			Radius: radius, Marker: marker, Title: trackHTMLPointTitle(number, point, isStart, isEnd),
			IsStart: isStart, IsEnd: isEnd,
		}
		document.Points = append(document.Points, view)
		playbackFixes = append(playbackFixes, playbackFix{
			ID: number, Index: index, Segment: segmentForPoint[index],
			TimeMs: point.FixTime.UnixMilli(), TimeUTC: point.FixTime.Format(time.RFC3339Nano),
			Lat: point.Latitude, Lon: point.Longitude, SvgX: item.x, SvgY: item.y,
			AltitudeFeet: point.AltitudeFeet, SpeedKt: point.SpeedKnots, CalculatedSpeed: point.CalculatedSpeed,
			HeadingDeg: point.HeadingDeg, CalculatedHeading: point.CalculatedHeading,
			Callsign: point.Callsign, Registration: point.Registration, Hex: point.Hex,
			Aircraft: view.Aircraft, Position: view.Position, Altitude: view.Altitude,
			Speed: view.Speed, Heading: view.Heading, Title: view.Title,
		})
		if mapEnabled {
			mapPoints = append(mapPoints, trackHTMLMapPoint{
				ID: number, Time: view.Time, Aircraft: view.Aircraft, Position: view.Position,
				Altitude: view.Altitude, Speed: view.Speed, Heading: view.Heading,
				Latitude: point.Latitude, Longitude: point.Longitude,
				Title: view.Title, Start: isStart, End: isEnd,
			})
		}
	}
	if len(document.Points) > 0 {
		first := document.Points[0]
		firstPoint := projected[0].point
		document.Initial = playbackInitialView{
			Callsign: valueOrUnavailable(firstPoint.Callsign), Registration: valueOrUnavailable(firstPoint.Registration),
			Hex: valueOrUnavailable(firstPoint.Hex), Altitude: first.Altitude, Speed: first.Speed,
			Heading: first.Heading, Position: first.Position, Time: first.Time,
			PositionState: "On recorded fix 1",
		}
	}

	playbackSegments := make([]playbackSegment, 0, len(data.Segments))
	for segmentIndex, segment := range data.Segments {
		raw := make([]trackHTMLPoint, 0, segment.EndFix-segment.StartFix+1)
		for index := segment.StartFix; index <= segment.EndFix; index++ {
			raw = append(raw, data.Points[index])
		}
		mapLines := splitTrackHTMLMapSegment(raw)
		if mapLines == nil {
			mapLines = make([][][2]float64, 0)
		}
		playbackSegments = append(playbackSegments, playbackSegment{
			Index: segmentIndex, StartFix: segment.StartFix, EndFix: segment.EndFix,
			StartTimeMs: data.Points[segment.StartFix].FixTime.UnixMilli(),
			EndTimeMs:   data.Points[segment.EndFix].FixTime.UnixMilli(),
			MapLines:    mapLines,
		})
	}
	playbackGaps := make([]playbackGap, 0, len(data.Gaps))
	for _, gap := range data.Gaps {
		playbackGaps = append(playbackGaps, playbackGap(gap))
	}
	playback := playbackData{
		Schema: playbackDataSchema, Query: header.Query, Callsign: header.Callsign,
		Provider: header.Provider, IntervalMs: interval.Milliseconds(), DurationMs: durationMs,
		Fixes: playbackFixes, Segments: playbackSegments, Gaps: playbackGaps,
	}
	playbackJSON, err := json.Marshal(playback)
	if err != nil {
		return trackHTMLDocument{}, err
	}
	document.PlaybackDataJSON = template.JS(playbackJSON)

	if mapEnabled {
		mapSegments := make([][][2]float64, 0)
		for _, segment := range data.Segments {
			raw := make([]trackHTMLPoint, 0, segment.EndFix-segment.StartFix+1)
			for index := segment.StartFix; index <= segment.EndFix; index++ {
				raw = append(raw, data.Points[index])
			}
			mapSegments = append(mapSegments, splitTrackHTMLMapSegment(raw)...)
		}
		encoded, err := json.Marshal(trackHTMLMapData{Points: mapPoints, Segments: mapSegments})
		if err != nil {
			return trackHTMLDocument{}, err
		}
		document.MapDataJSON = template.JS(encoded)
	}
	return document, nil
}

func timelineDurationMs(projected []projectedTrackPoint) int64 {
	total := int64(0)
	for index := 1; index < len(projected); index++ {
		delta := projected[index].point.FixTime.Sub(projected[index-1].point.FixTime).Milliseconds()
		if delta > 0 {
			total += delta
		}
	}
	return total
}

func valueOrUnavailable(value string) string {
	if value == "" {
		return "unavailable"
	}
	return value
}

func splitTrackHTMLMapSegment(segment []trackHTMLPoint) [][][2]float64 {
	if len(segment) < 2 {
		return nil
	}
	coordinates := make([][2]float64, 0, len(segment))
	for _, point := range segment {
		coordinates = append(coordinates, [2]float64{point.Longitude, point.Latitude})
	}
	return splitTrackHTMLMapCoordinates(coordinates)
}

func splitTrackHTMLMapCoordinates(coordinates [][2]float64) [][][2]float64 {
	if len(coordinates) < 2 {
		return nil
	}
	lines := make([][][2]float64, 0, 1)
	current := [][2]float64{{coordinates[0][0], coordinates[0][1]}}
	for index := 1; index < len(coordinates); index++ {
		previous, next := coordinates[index-1], coordinates[index]
		delta := next[0] - previous[0]
		if delta > 180 || delta < -180 {
			edge, otherEdge := 180.0, -180.0
			adjustedNext := next[0] + 360
			if delta > 180 {
				edge, otherEdge = -180.0, 180.0
				adjustedNext = next[0] - 360
			}
			span := adjustedNext - previous[0]
			fraction := 0.0
			if span != 0 {
				fraction = (edge - previous[0]) / span
			}
			crossingLatitude := previous[1] + fraction*(next[1]-previous[1])
			current = append(current, [2]float64{edge, crossingLatitude})
			if len(current) >= 2 {
				lines = append(lines, current)
			}
			current = [][2]float64{{otherEdge, crossingLatitude}, {next[0], next[1]}}
			continue
		}
		current = append(current, [2]float64{next[0], next[1]})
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

func formatTrackHTMLHeading(point trackHTMLPoint) string {
	if point.HeadingDeg == nil {
		return "unavailable"
	}
	prefix := ""
	if point.CalculatedHeading {
		prefix = "~"
	}
	return fmt.Sprintf("%s%.0f°", prefix, *point.HeadingDeg)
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
		formatTrackHTMLHeading(point),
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
