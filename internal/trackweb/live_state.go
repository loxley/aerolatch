package trackweb

import (
	"fmt"
	"math"
	"strings"
	"time"

	"aerolatch/internal/flight"
)

const (
	liveStateSchema           = "aerolatch.track-live/v1"
	defaultLiveMaxFixes       = 2000
	defaultLiveMaxSubscribers = 32
	defaultLiveHeartbeat      = 15 * time.Second
	liveRetryHintMilliseconds = 1000
	liveMinimumStaleAfter     = time.Second
	liveDefaultStalePadding   = 15 * time.Second
)

// LiveOptions configures live state normalization and the loopback live
// browser server. MaxFixes bounds retained fixes; StaleAfter bounds the
// freshness window shown by the live page.
type LiveOptions struct {
	Query          string
	Callsign       string
	Provider       string
	Interval       time.Duration
	Timeout        time.Duration
	Initial        flight.Snapshot
	MaxFixes       int
	StaleAfter     time.Duration
	Heartbeat      time.Duration
	MaxSubscribers int
}

type liveFix struct {
	ID                     int      `json:"id"`
	Index                  int      `json:"index"`
	Segment                int      `json:"segment"`
	TimeMs                 int64    `json:"time_ms"`
	TimeUTC                string   `json:"time_utc"`
	Lat                    float64  `json:"lat"`
	Lon                    float64  `json:"lon"`
	SvgX                   float64  `json:"svg_x"`
	SvgY                   float64  `json:"svg_y"`
	AltitudeFeet           *float64 `json:"altitude_ft"`
	SpeedKt                *float64 `json:"speed_kt"`
	CalculatedSpeed        bool     `json:"calculated_speed"`
	HeadingDeg             *float64 `json:"heading_deg"`
	CalculatedHeading      bool     `json:"calculated_heading"`
	VerticalRateFPM        *float64 `json:"vertical_rate_fpm"`
	CalculatedVerticalRate bool     `json:"calculated_vertical_rate"`
	OnGround               *bool    `json:"on_ground"`
	Callsign               string   `json:"callsign"`
	Registration           string   `json:"registration"`
	Hex                    string   `json:"hex"`
	Type                   string   `json:"type"`
	Aircraft               string   `json:"aircraft"`
	Position               string   `json:"position"`
	Altitude               string   `json:"altitude"`
	Speed                  string   `json:"speed"`
	Heading                string   `json:"heading"`
	VerticalRate           string   `json:"vertical_rate"`
	Title                  string   `json:"title"`
	key                    string
	fixTime                time.Time
}

type liveSegment struct {
	Index       int            `json:"index"`
	StartFix    int            `json:"start_fix"`
	EndFix      int            `json:"end_fix"`
	StartTimeMs int64          `json:"start_time_ms"`
	EndTimeMs   int64          `json:"end_time_ms"`
	MapLines    [][][2]float64 `json:"map_lines"`
}

type liveGap struct {
	AfterFix        int    `json:"after_fix"`
	BeforeFix       int    `json:"before_fix"`
	AfterFixID      int    `json:"after_fix_id"`
	BeforeFixID     int    `json:"before_fix_id"`
	Reason          string `json:"reason"`
	RecordedDeltaMs int64  `json:"recorded_delta_ms"`
	StartTimeMs     int64  `json:"start_time_ms"`
	EndTimeMs       int64  `json:"end_time_ms"`
}

type liveProjection struct {
	Fitted     bool                `json:"fitted"`
	PlotLeft   float64             `json:"plot_left"`
	PlotTop    float64             `json:"plot_top"`
	PlotWidth  float64             `json:"plot_width"`
	PlotHeight float64             `json:"plot_height"`
	MinLat     float64             `json:"min_lat"`
	MaxLat     float64             `json:"max_lat"`
	MinLon     float64             `json:"min_lon"`
	MaxLon     float64             `json:"max_lon"`
	MidLat     float64             `json:"mid_lat"`
	MidLon     float64             `json:"mid_lon"`
	CosLat     float64             `json:"cos_lat"`
	Scale      float64             `json:"scale"`
	CenterX    float64             `json:"center_x"`
	CenterY    float64             `json:"center_y"`
	GridLines  []trackHTMLGridLine `json:"grid_lines"`
}

type liveTelemetry struct {
	Callsign               string   `json:"callsign"`
	Registration           string   `json:"registration"`
	Hex                    string   `json:"hex"`
	Type                   string   `json:"type"`
	OnGround               *bool    `json:"on_ground"`
	AltitudeFeet           *float64 `json:"altitude_ft"`
	AltitudeText           string   `json:"altitude_text"`
	SpeedKt                *float64 `json:"speed_kt"`
	CalculatedSpeed        bool     `json:"calculated_speed"`
	SpeedText              string   `json:"speed_text"`
	HeadingDeg             *float64 `json:"heading_deg"`
	CalculatedHeading      bool     `json:"calculated_heading"`
	HeadingText            string   `json:"heading_text"`
	VerticalRateFPM        *float64 `json:"vertical_rate_fpm"`
	CalculatedVerticalRate bool     `json:"calculated_vertical_rate"`
	VerticalRateText       string   `json:"vertical_rate_text"`
	Position               string   `json:"position"`
	Latitude               *float64 `json:"latitude"`
	Longitude              *float64 `json:"longitude"`
	FixTimeUTC             string   `json:"fix_time_utc"`
	FixTimeMs              *int64   `json:"fix_time_ms"`
	FixAgeMs               *int64   `json:"fix_age_ms"`
	DataAgeMs              *int64   `json:"data_age_ms"`
	HasCurrentFix          bool     `json:"has_current_fix"`
	MarkerVisible          bool     `json:"marker_visible"`
	CurrentFixID           int      `json:"current_fix_id"`
	SvgX                   *float64 `json:"svg_x"`
	SvgY                   *float64 `json:"svg_y"`
	LastRecordedFixTimeUTC string   `json:"last_recorded_fix_time_utc"`
	LastRecordedFixTimeMs  *int64   `json:"last_recorded_fix_time_ms"`
	LastRecordedFixAgeMs   *int64   `json:"last_recorded_fix_age_ms"`
}

type liveState struct {
	Schema                string         `json:"schema"`
	Revision              uint64         `json:"revision"`
	Query                 string         `json:"query"`
	Callsign              string         `json:"callsign"`
	Provider              string         `json:"provider"`
	IntervalMs            int64          `json:"interval_ms"`
	TimeoutMs             int64          `json:"timeout_ms"`
	MaxFixes              int            `json:"max_fixes"`
	StaleAfterMs          int64          `json:"stale_after_ms"`
	HistoryTruncated      bool           `json:"history_truncated"`
	EvictedBeforeFixID    int            `json:"evicted_before_fix_id"`
	LatestFixID           int            `json:"latest_fix_id"`
	UpdatedAtUTC          string         `json:"updated_at_utc"`
	UpdatedAtMs           int64          `json:"updated_at_ms"`
	CheckedAtUTC          string         `json:"checked_at_utc"`
	CheckedAtMs           *int64         `json:"checked_at_ms"`
	Status                string         `json:"status"`
	Error                 string         `json:"error"`
	RetryAtUTC            string         `json:"retry_at_utc"`
	RetryAtMs             *int64         `json:"retry_at_ms"`
	TrackingState         string         `json:"tracking_state"`
	TrackingReason        string         `json:"tracking_reason"`
	AwaitingFirstSnapshot bool           `json:"awaiting_first_snapshot"`
	RetryHintMs           int            `json:"retry_hint_ms"`
	Fixes                 []liveFix      `json:"fixes"`
	Segments              []liveSegment  `json:"segments"`
	Gaps                  []liveGap      `json:"gaps"`
	Projection            liveProjection `json:"projection"`
	Telemetry             liveTelemetry  `json:"telemetry"`

	gapBefore  []string
	nextFixID  int
	pendingGap bool
	latest     *flight.Snapshot
}

type liveUpdate struct {
	Schema                string          `json:"schema"`
	Revision              uint64          `json:"revision"`
	Query                 string          `json:"query"`
	Callsign              string          `json:"callsign"`
	Provider              string          `json:"provider"`
	IntervalMs            int64           `json:"interval_ms"`
	TimeoutMs             int64           `json:"timeout_ms"`
	MaxFixes              int             `json:"max_fixes"`
	StaleAfterMs          int64           `json:"stale_after_ms"`
	HistoryTruncated      bool            `json:"history_truncated"`
	EvictedBeforeFixID    int             `json:"evicted_before_fix_id"`
	LatestFixID           int             `json:"latest_fix_id"`
	UpdatedAtUTC          string          `json:"updated_at_utc"`
	UpdatedAtMs           int64           `json:"updated_at_ms"`
	CheckedAtUTC          string          `json:"checked_at_utc"`
	CheckedAtMs           *int64          `json:"checked_at_ms"`
	Status                string          `json:"status"`
	Error                 string          `json:"error"`
	RetryAtUTC            string          `json:"retry_at_utc"`
	RetryAtMs             *int64          `json:"retry_at_ms"`
	TrackingState         string          `json:"tracking_state"`
	TrackingReason        string          `json:"tracking_reason"`
	AwaitingFirstSnapshot bool            `json:"awaiting_first_snapshot"`
	RetryHintMs           int             `json:"retry_hint_ms"`
	Fixes                 []liveFix       `json:"fixes"`
	Segments              *[]liveSegment  `json:"segments,omitempty"`
	Gaps                  *[]liveGap      `json:"gaps,omitempty"`
	Projection            *liveProjection `json:"projection,omitempty"`
	Telemetry             liveTelemetry   `json:"telemetry"`
}

type liveClosedEvent struct {
	Schema string `json:"schema"`
	Reason string `json:"reason"`
}

func normalizeLiveOptions(options LiveOptions) LiveOptions {
	if options.MaxFixes <= 0 {
		options.MaxFixes = defaultLiveMaxFixes
	}
	if options.MaxSubscribers <= 0 {
		options.MaxSubscribers = defaultLiveMaxSubscribers
	}
	if options.Heartbeat <= 0 {
		options.Heartbeat = defaultLiveHeartbeat
	}
	if options.Interval < 0 {
		options.Interval = 0
	}
	if options.Timeout < 0 {
		options.Timeout = 0
	}
	if options.StaleAfter <= 0 {
		stale := 2 * options.Interval
		other := options.Interval + options.Timeout + liveDefaultStalePadding
		if other > stale {
			stale = other
		}
		if stale < liveMinimumStaleAfter {
			stale = liveMinimumStaleAfter
		}
		options.StaleAfter = stale
	}
	return options
}

func resolveLiveMetadata(options LiveOptions, initial flight.Snapshot) (string, string, string) {
	query := options.Query
	if query == "" {
		query = initial.Query
	}
	callsign := options.Callsign
	if callsign == "" {
		callsign = initial.Callsign
	}
	provider := options.Provider
	if provider == "" {
		provider = initial.Source
	}
	return query, callsign, provider
}

func newLiveState(options LiveOptions, initial flight.Snapshot, now time.Time) *liveState {
	options = normalizeLiveOptions(options)
	query, callsign, provider := resolveLiveMetadata(options, initial)
	latest := initial
	state := &liveState{
		Schema:                liveStateSchema,
		Revision:              0,
		Query:                 query,
		Callsign:              callsign,
		Provider:              provider,
		IntervalMs:            options.Interval.Milliseconds(),
		TimeoutMs:             options.Timeout.Milliseconds(),
		MaxFixes:              options.MaxFixes,
		StaleAfterMs:          options.StaleAfter.Milliseconds(),
		RetryHintMs:           liveRetryHintMilliseconds,
		AwaitingFirstSnapshot: true,
		UpdatedAtUTC:          now.UTC().Format(time.RFC3339Nano),
		UpdatedAtMs:           now.UTC().UnixMilli(),
		Fixes:                 make([]liveFix, 0),
		Segments:              make([]liveSegment, 0),
		Gaps:                  make([]liveGap, 0),
		Projection:            liveProjection{PlotLeft: trackHTMLPlotLeft, PlotTop: trackHTMLPlotTop, PlotWidth: trackHTMLPlotWidth, PlotHeight: trackHTMLPlotHeight, GridLines: make([]trackHTMLGridLine, 0)},
		gapBefore:             make([]string, 0),
		nextFixID:             1,
		latest:                &latest,
	}
	applyLiveSnapshotStatus(state, initial)
	state.Telemetry = buildLiveTelemetry(initial, options, now, false, nil)
	return state
}

func nextLiveState(previous *liveState, options LiveOptions, snapshot flight.Snapshot, now time.Time) *liveState {
	options = normalizeLiveOptions(options)
	fixes := make([]liveFix, len(previous.Fixes))
	copy(fixes, previous.Fixes)
	gapBefore := make([]string, len(previous.gapBefore))
	copy(gapBefore, previous.gapBefore)
	nextFixID := previous.nextFixID
	if nextFixID <= 0 {
		nextFixID = len(fixes) + 1
	}
	pendingGap := previous.pendingGap
	evictedBefore := previous.EvictedBeforeFixID
	historyTruncated := previous.HistoryTruncated
	currentFixID := 0
	hasCurrent := false

	_, currentPoint, ok := currentLiveFix(snapshot)
	if ok {
		hasCurrent = true
		key := trackFixKey(currentPoint)
		duplicateIndex := -1
		for index := range fixes {
			if fixes[index].key == key {
				duplicateIndex = index
				break
			}
		}
		if duplicateIndex >= 0 {
			currentFixID = fixes[duplicateIndex].ID
		} else {
			reason := ""
			if len(fixes) > 0 {
				previousPoint := trackHTMLPoint{Hex: fixes[len(fixes)-1].Hex, FixTime: fixes[len(fixes)-1].fixTime}
				reason = classifyTrackGap(pendingGap, previousPoint, currentPoint, options.Interval)
			}
			fix := liveFixFromPoint(currentPoint, nextFixID)
			fixes = append(fixes, fix)
			gapBefore = append(gapBefore, reason)
			currentFixID = nextFixID
			nextFixID++
			pendingGap = false
		}
	} else if len(fixes) > 0 {
		pendingGap = true
	}

	if len(fixes) > options.MaxFixes {
		drop := len(fixes) - options.MaxFixes
		evictedBefore = fixes[drop].ID
		historyTruncated = true
		retainedFixes := make([]liveFix, len(fixes)-drop)
		copy(retainedFixes, fixes[drop:])
		fixes = retainedFixes
		retainedGaps := make([]string, len(gapBefore)-drop)
		copy(retainedGaps, gapBefore[drop:])
		gapBefore = retainedGaps
	}

	projection, segments, gaps, currentFix := deriveLiveRoute(fixes, gapBefore, currentFixID)
	state := &liveState{
		Schema:             liveStateSchema,
		Revision:           previous.Revision + 1,
		Query:              previous.Query,
		Callsign:           previous.Callsign,
		Provider:           previous.Provider,
		IntervalMs:         options.Interval.Milliseconds(),
		TimeoutMs:          options.Timeout.Milliseconds(),
		MaxFixes:           options.MaxFixes,
		StaleAfterMs:       options.StaleAfter.Milliseconds(),
		HistoryTruncated:   historyTruncated,
		EvictedBeforeFixID: evictedBefore,
		LatestFixID:        latestFixID(fixes),
		UpdatedAtUTC:       now.UTC().Format(time.RFC3339Nano),
		UpdatedAtMs:        now.UTC().UnixMilli(),
		RetryHintMs:        liveRetryHintMilliseconds,
		Fixes:              fixes,
		Segments:           segments,
		Gaps:               gaps,
		Projection:         projection,
		gapBefore:          gapBefore,
		nextFixID:          nextFixID,
		pendingGap:         pendingGap,
	}
	latest := snapshot
	state.latest = &latest
	applyLiveSnapshotStatus(state, snapshot)
	if !hasCurrent {
		currentFixID = 0
	}
	if currentFixID > 0 && currentFix == nil {
		hasCurrent = false
	}
	state.Telemetry = buildLiveTelemetry(snapshot, options, now, hasCurrent && currentFix != nil, currentFix)
	if len(fixes) > 0 {
		last := fixes[len(fixes)-1]
		age := ageMilliseconds(now, last.fixTime)
		lastMs := last.TimeMs
		lastAge := age
		state.Telemetry.LastRecordedFixTimeUTC = last.TimeUTC
		state.Telemetry.LastRecordedFixTimeMs = &lastMs
		state.Telemetry.LastRecordedFixAgeMs = &lastAge
		if !state.Telemetry.HasCurrentFix {
			fixMs := last.TimeMs
			fixAge := age
			state.Telemetry.FixTimeUTC = last.TimeUTC
			state.Telemetry.FixTimeMs = &fixMs
			state.Telemetry.FixAgeMs = &fixAge
		}
	}
	return state
}

func applyLiveSnapshotStatus(state *liveState, snapshot flight.Snapshot) {
	state.AwaitingFirstSnapshot = state.Revision == 0
	state.Status = snapshot.Status
	if state.Status == "" {
		if state.Revision == 0 {
			state.Status = "connecting"
		} else {
			state.Status = "unknown"
		}
	}
	state.Error = snapshot.Error
	state.CheckedAtUTC, state.CheckedAtMs = timeValueView(snapshot.CheckedAt)
	state.RetryAtUTC, state.RetryAtMs = timePointerView(snapshot.RetryAt)
	if snapshot.Tracking != nil {
		state.TrackingState = snapshot.Tracking.FlightState
		state.TrackingReason = snapshot.Tracking.Reason
	}
}

func currentLiveFix(snapshot flight.Snapshot) (flight.Aircraft, trackHTMLPoint, bool) {
	status := strings.ToLower(strings.TrimSpace(snapshot.Status))
	if status != "" && status != "visible" {
		return flight.Aircraft{}, trackHTMLPoint{}, false
	}
	if len(snapshot.Aircraft) != 1 {
		return flight.Aircraft{}, trackHTMLPoint{}, false
	}
	aircraft := snapshot.Aircraft[0]
	point, ok := makeTrackHTMLPoint(aircraft)
	if !ok {
		return flight.Aircraft{}, trackHTMLPoint{}, false
	}
	return aircraft, point, true
}

func liveFixFromPoint(point trackHTMLPoint, id int) liveFix {
	fix := liveFix{
		ID:                     id,
		TimeMs:                 point.FixTime.UnixMilli(),
		TimeUTC:                point.FixTime.Format(time.RFC3339Nano),
		Lat:                    point.Latitude,
		Lon:                    point.Longitude,
		AltitudeFeet:           point.AltitudeFeet,
		SpeedKt:                point.SpeedKnots,
		CalculatedSpeed:        point.CalculatedSpeed,
		HeadingDeg:             point.HeadingDeg,
		CalculatedHeading:      point.CalculatedHeading,
		VerticalRateFPM:        point.VerticalRateFPM,
		CalculatedVerticalRate: point.CalculatedVerticalRate,
		OnGround:               point.OnGround,
		Callsign:               point.Callsign,
		Registration:           point.Registration,
		Hex:                    point.Hex,
		Type:                   point.Type,
		Aircraft:               trackHTMLAircraftLabel(point),
		Position:               formatTrackHTMLPosition(point),
		Altitude:               formatTrackHTMLAltitude(point.AltitudeFeet),
		Speed:                  formatTrackHTMLSpeed(point),
		Heading:                formatTrackHTMLHeading(point),
		VerticalRate:           formatLiveVerticalRate(point),
		key:                    trackFixKey(point),
		fixTime:                point.FixTime,
	}
	fix.Title = liveFixTitle(id, fix)
	return fix
}

func liveFixTitle(id int, fix liveFix) string {
	parts := []string{
		fmt.Sprintf("Live fix %d", id),
		fix.TimeUTC,
		fix.Position,
		fix.Altitude,
		fix.Speed,
		fix.Heading,
		fix.VerticalRate,
		fix.Aircraft,
	}
	return strings.Join(parts, " · ")
}

func latestFixID(fixes []liveFix) int {
	if len(fixes) == 0 {
		return 0
	}
	return fixes[len(fixes)-1].ID
}

func deriveLiveRoute(fixes []liveFix, gapBefore []string, currentFixID int) (liveProjection, []liveSegment, []liveGap, *liveFix) {
	projection := liveProjection{
		PlotLeft:   trackHTMLPlotLeft,
		PlotTop:    trackHTMLPlotTop,
		PlotWidth:  trackHTMLPlotWidth,
		PlotHeight: trackHTMLPlotHeight,
		GridLines:  make([]trackHTMLGridLine, 0),
	}
	segments := make([]liveSegment, 0)
	gaps := make([]liveGap, 0)
	if len(fixes) == 0 {
		return projection, segments, gaps, nil
	}
	segmentRanges := make([][2]int, 0)
	segmentForFix := make([]int, len(fixes))
	for index := range fixes {
		if index == 0 || gapBefore[index] != "" {
			segmentRanges = append(segmentRanges, [2]int{index, index})
		} else {
			segmentRanges[len(segmentRanges)-1][1] = index
		}
		segmentForFix[index] = len(segmentRanges) - 1
	}
	plotLons := make([]float64, len(fixes))
	for _, segment := range segmentRanges {
		previousPlotLon := 0.0
		for index := segment[0]; index <= segment[1]; index++ {
			plotLon := fixes[index].Lon
			if index > segment[0] {
				for plotLon-previousPlotLon > 180 {
					plotLon -= 360
				}
				for previousPlotLon-plotLon > 180 {
					plotLon += 360
				}
			}
			previousPlotLon = plotLon
			plotLons[index] = plotLon
		}
	}
	minLat, maxLat := fixes[0].Lat, fixes[0].Lat
	minLon, maxLon := plotLons[0], plotLons[0]
	for index := 1; index < len(fixes); index++ {
		minLat = math.Min(minLat, fixes[index].Lat)
		maxLat = math.Max(maxLat, fixes[index].Lat)
		minLon = math.Min(minLon, plotLons[index])
		maxLon = math.Max(maxLon, plotLons[index])
	}
	latPad := math.Max((maxLat-minLat)*0.08, 0.005)
	lonPad := math.Max((maxLon-minLon)*0.08, 0.005)
	minLat -= latPad
	maxLat += latPad
	minLon -= lonPad
	maxLon += lonPad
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
		return centerX + (plotLon-midLon)*cosLat*scale, centerY - (latitude-midLat)*scale
	}
	for index := range fixes {
		fixes[index].Index = index
		fixes[index].Segment = segmentForFix[index]
		fixes[index].SvgX, fixes[index].SvgY = project(fixes[index].Lat, plotLons[index])
	}
	projection = liveProjection{
		Fitted:     true,
		PlotLeft:   trackHTMLPlotLeft,
		PlotTop:    trackHTMLPlotTop,
		PlotWidth:  trackHTMLPlotWidth,
		PlotHeight: trackHTMLPlotHeight,
		MinLat:     minLat,
		MaxLat:     maxLat,
		MinLon:     minLon,
		MaxLon:     maxLon,
		MidLat:     midLat,
		MidLon:     midLon,
		CosLat:     cosLat,
		Scale:      scale,
		CenterX:    centerX,
		CenterY:    centerY,
		GridLines:  make([]trackHTMLGridLine, 0),
	}
	latStep := niceGridStep(maxLat - minLat)
	gridMinLat := math.Max(minLat, -90)
	gridMaxLat := math.Min(maxLat, 90)
	for value := math.Ceil(gridMinLat/latStep) * latStep; value <= gridMaxLat+latStep*1e-9; value += latStep {
		tick := math.Min(math.Max(value, -90), 90)
		y := centerY - (tick-midLat)*scale
		yText := formatSVGNumber(y)
		projection.GridLines = append(projection.GridLines, trackHTMLGridLine{
			X1: formatSVGNumber(trackHTMLPlotLeft), Y1: yText,
			X2: formatSVGNumber(trackHTMLPlotLeft + trackHTMLPlotWidth), Y2: yText,
			Label:   formatGridLatitude(tick, latStep),
			LabelX:  formatSVGNumber(trackHTMLPlotLeft - 8),
			LabelY:  formatSVGNumber(y + 4),
			Anchor:  "end",
			HasText: true,
		})
	}
	lonStep := niceGridStep(maxLon - minLon)
	for value := math.Ceil(minLon/lonStep) * lonStep; value <= maxLon+lonStep*1e-9; value += lonStep {
		x := centerX + (value-midLon)*cosLat*scale
		xText := formatSVGNumber(x)
		projection.GridLines = append(projection.GridLines, trackHTMLGridLine{
			X1: xText, Y1: formatSVGNumber(trackHTMLPlotTop),
			X2: xText, Y2: formatSVGNumber(trackHTMLPlotTop + trackHTMLPlotHeight),
			Label:   formatGridLongitude(value, lonStep),
			LabelX:  formatSVGNumber(x),
			LabelY:  formatSVGNumber(trackHTMLPlotTop + trackHTMLPlotHeight + 22),
			Anchor:  "middle",
			HasText: true,
		})
	}
	for segmentIndex, segment := range segmentRanges {
		coordinates := make([][2]float64, 0, segment[1]-segment[0]+1)
		for index := segment[0]; index <= segment[1]; index++ {
			coordinates = append(coordinates, [2]float64{fixes[index].Lon, fixes[index].Lat})
		}
		lines := splitTrackHTMLMapCoordinates(coordinates)
		if lines == nil {
			lines = make([][][2]float64, 0)
		}
		segments = append(segments, liveSegment{
			Index:       segmentIndex,
			StartFix:    segment[0],
			EndFix:      segment[1],
			StartTimeMs: fixes[segment[0]].TimeMs,
			EndTimeMs:   fixes[segment[1]].TimeMs,
			MapLines:    lines,
		})
	}
	for index := 1; index < len(fixes); index++ {
		if gapBefore[index] == "" {
			continue
		}
		gaps = append(gaps, liveGap{
			AfterFix:        index - 1,
			BeforeFix:       index,
			AfterFixID:      fixes[index-1].ID,
			BeforeFixID:     fixes[index].ID,
			Reason:          gapBefore[index],
			RecordedDeltaMs: fixes[index].TimeMs - fixes[index-1].TimeMs,
			StartTimeMs:     fixes[index-1].TimeMs,
			EndTimeMs:       fixes[index].TimeMs,
		})
	}
	var currentFix *liveFix
	if currentFixID > 0 {
		for index := range fixes {
			if fixes[index].ID == currentFixID {
				currentFix = &fixes[index]
				break
			}
		}
	}
	return projection, segments, gaps, currentFix
}

func buildLiveTelemetry(snapshot flight.Snapshot, options LiveOptions, updatedAt time.Time, hasCurrent bool, currentFix *liveFix) liveTelemetry {
	var aircraft *flight.Aircraft
	if len(snapshot.Aircraft) == 1 {
		copyAircraft := snapshot.Aircraft[0]
		aircraft = &copyAircraft
	}
	var point trackHTMLPoint
	hasPosition := false
	if aircraft != nil {
		point = trackHTMLPointFields(*aircraft)
		latitude, latOK := finiteCoordinate(aircraft.Latitude, -90, 90)
		longitude, lonOK := finiteCoordinate(aircraft.Longitude, -180, 180)
		if latOK && lonOK {
			point.Latitude = latitude
			point.Longitude = longitude
			hasPosition = true
		}
		if aircraft.PositionUpdated != nil && !aircraft.PositionUpdated.IsZero() {
			point.FixTime = aircraft.PositionUpdated.UTC()
		}
	} else {
		callsign := snapshot.Callsign
		if callsign == "" {
			callsign = options.Callsign
		}
		point = trackHTMLPoint{Callsign: callsign}
	}
	telemetry := liveTelemetry{
		Callsign:               valueOrUnavailable(point.Callsign),
		Registration:           valueOrUnavailable(point.Registration),
		Hex:                    valueOrUnavailable(point.Hex),
		Type:                   valueOrUnavailable(point.Type),
		OnGround:               point.OnGround,
		AltitudeFeet:           point.AltitudeFeet,
		AltitudeText:           formatTrackHTMLAltitude(point.AltitudeFeet),
		SpeedKt:                point.SpeedKnots,
		CalculatedSpeed:        point.CalculatedSpeed,
		SpeedText:              formatTrackHTMLSpeed(point),
		HeadingDeg:             point.HeadingDeg,
		CalculatedHeading:      point.CalculatedHeading,
		HeadingText:            formatTrackHTMLHeading(point),
		VerticalRateFPM:        point.VerticalRateFPM,
		CalculatedVerticalRate: point.CalculatedVerticalRate,
		VerticalRateText:       formatLiveVerticalRate(point),
		Position:               "unavailable",
		FixTimeUTC:             "unavailable",
		LastRecordedFixTimeUTC: "unavailable",
	}
	if telemetry.Callsign == "unavailable" && snapshot.Callsign != "" {
		telemetry.Callsign = snapshot.Callsign
	}
	if hasPosition {
		telemetry.Position = formatTrackHTMLPosition(point)
		latitude := point.Latitude
		longitude := point.Longitude
		telemetry.Latitude = &latitude
		telemetry.Longitude = &longitude
	}
	if !point.FixTime.IsZero() {
		telemetry.FixTimeUTC = point.FixTime.Format(time.RFC3339Nano)
		fixMs := point.FixTime.UnixMilli()
		telemetry.FixTimeMs = &fixMs
		fixAge := ageMilliseconds(updatedAt, point.FixTime)
		telemetry.FixAgeMs = &fixAge
	}
	if !snapshot.CheckedAt.IsZero() {
		dataAge := ageMilliseconds(updatedAt, snapshot.CheckedAt)
		telemetry.DataAgeMs = &dataAge
	}
	telemetry.HasCurrentFix = hasCurrent
	telemetry.MarkerVisible = hasCurrent
	if hasCurrent && currentFix != nil {
		telemetry.CurrentFixID = currentFix.ID
		svgX := currentFix.SvgX
		svgY := currentFix.SvgY
		telemetry.SvgX = &svgX
		telemetry.SvgY = &svgY
	}
	return telemetry
}

func ageMilliseconds(now, at time.Time) int64 {
	age := now.Sub(at).Milliseconds()
	if age < 0 {
		return 0
	}
	return age
}

func formatLiveVerticalRate(point trackHTMLPoint) string {
	if point.VerticalRateFPM == nil {
		return "unavailable"
	}
	prefix := ""
	if point.CalculatedVerticalRate {
		prefix = "~"
	}
	return fmt.Sprintf("%s%.0f ft/min", prefix, *point.VerticalRateFPM)
}

func timeValueView(value time.Time) (string, *int64) {
	if value.IsZero() {
		return "unavailable", nil
	}
	utc := value.UTC()
	ms := utc.UnixMilli()
	return utc.Format(time.RFC3339Nano), &ms
}

func timePointerView(value *time.Time) (string, *int64) {
	if value == nil || value.IsZero() {
		return "unavailable", nil
	}
	utc := value.UTC()
	ms := utc.UnixMilli()
	return utc.Format(time.RFC3339Nano), &ms
}

func buildLiveUpdate(previousFixID int, current *liveState) liveUpdate {
	newFixes := make([]liveFix, 0)
	for _, fix := range current.Fixes {
		if fix.ID > previousFixID {
			newFixes = append(newFixes, fix)
		}
	}
	update := liveUpdate{
		Schema:                current.Schema,
		Revision:              current.Revision,
		Query:                 current.Query,
		Callsign:              current.Callsign,
		Provider:              current.Provider,
		IntervalMs:            current.IntervalMs,
		TimeoutMs:             current.TimeoutMs,
		MaxFixes:              current.MaxFixes,
		StaleAfterMs:          current.StaleAfterMs,
		HistoryTruncated:      current.HistoryTruncated,
		EvictedBeforeFixID:    current.EvictedBeforeFixID,
		LatestFixID:           current.LatestFixID,
		UpdatedAtUTC:          current.UpdatedAtUTC,
		UpdatedAtMs:           current.UpdatedAtMs,
		CheckedAtUTC:          current.CheckedAtUTC,
		CheckedAtMs:           current.CheckedAtMs,
		Status:                current.Status,
		Error:                 current.Error,
		RetryAtUTC:            current.RetryAtUTC,
		RetryAtMs:             current.RetryAtMs,
		TrackingState:         current.TrackingState,
		TrackingReason:        current.TrackingReason,
		AwaitingFirstSnapshot: current.AwaitingFirstSnapshot,
		RetryHintMs:           current.RetryHintMs,
		Fixes:                 newFixes,
		Telemetry:             current.Telemetry,
	}
	if len(newFixes) > 0 {
		segments := current.Segments
		gaps := current.Gaps
		projection := current.Projection
		update.Segments = &segments
		update.Gaps = &gaps
		update.Projection = &projection
	}
	return update
}
