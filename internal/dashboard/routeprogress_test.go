package dashboard

import (
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aerolatch/internal/flight"
	"aerolatch/internal/geo"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func progressAirport(iata string, lat, lon float64) flight.Airport {
	return flight.Airport{IATA: iata, Latitude: ptr(lat), Longitude: ptr(lon)}
}

func progressFixture(at time.Time) flight.Snapshot {
	fix := at.Add(-time.Second)
	eta := at.Add(15 * time.Minute)
	return flight.Snapshot{
		CheckedAt: at,
		Query:     "FIN123",
		Callsign:  "FIN123",
		Source:    "ADSB.fi",
		Status:    "visible",
		Route: &flight.Route{
			FlightNumber: "AY123",
			Callsign:     "FIN123",
			Airline:      "Finnair",
			Origin:       progressAirport("HEL", 60.3172, 24.9633),
			Destination:  progressAirport("ARN", 59.6519, 17.9186),
		},
		Destination: &flight.Destination{
			Airport: progressAirport("ARN", 59.6519, 17.9186),
			Source:  "adsbdb",
		},
		Aircraft: []flight.Aircraft{{
			Hex: "abc123", Callsign: "FIN123", Registration: "OH-LZF", Type: "A321",
			Latitude: ptr(60.0), Longitude: ptr(21.0),
			AltitudeFeet: ptr(18000.0), GroundSpeed: ptr(380.0), Track: ptr(250.0), VerticalRate: ptr(0.0),
			PositionUpdated: &fix, LastContact: &fix,
		}},
		LandingEstimate: &flight.LandingEstimate{
			Status: "estimated", Phase: "cruise", Quality: "rough",
			DistanceNM: ptr(110.1), TouchdownAt: &eta, MinutesRemaining: ptr(15.0),
		},
		Arrival: &flight.ArrivalAssessment{Status: "airborne", Reason: "airborne observation; no landing inferred"},
	}
}

func TestEstimatedRouteProgressMethodAndClamping(t *testing.T) {
	origin := progressAirport("ORG", 0, 0)
	destination := progressAirport("DST", 0, 100)
	cases := []struct {
		name      string
		lat, lon  float64
		wantFrac  float64
		wantPct   int
		tolerance float64
	}{
		{name: "origin", lat: 0, lon: 0, wantFrac: 0, wantPct: 0, tolerance: 1e-9},
		{name: "16 percent", lat: 0, lon: 16, wantFrac: 0.16, wantPct: 16, tolerance: 1e-9},
		{name: "50 percent", lat: 0, lon: 50, wantFrac: 0.50, wantPct: 50, tolerance: 1e-9},
		{name: "84 percent", lat: 0, lon: 84, wantFrac: 0.84, wantPct: 84, tolerance: 1e-9},
		{name: "near destination capped", lat: 0, lon: 99.9, wantFrac: 0.999, wantPct: 99, tolerance: 1e-3},
		{name: "exact destination capped", lat: 0, lon: 100, wantFrac: 1, wantPct: 99, tolerance: 1e-9},
		{name: "behind origin clamps zero", lat: 0, lon: -10, wantFrac: 0, wantPct: 0, tolerance: 1e-9},
		{name: "off route", lat: 10, lon: 50, wantFrac: 0.49273450207349534, wantPct: 49, tolerance: 1e-6},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			aircraft := &flight.Aircraft{Latitude: ptr(tc.lat), Longitude: ptr(tc.lon)}
			fraction, ok := estimatedRouteProgress(origin, destination, aircraft)
			if !ok {
				t.Fatal("valid progress rejected")
			}
			if math.Abs(fraction-tc.wantFrac) > tc.tolerance {
				t.Fatalf("fraction = %.12f, want %.12f", fraction, tc.wantFrac)
			}
			if got := routeProgressDisplayPercent(fraction); got != tc.wantPct {
				t.Fatalf("percent = %d, want %d", got, tc.wantPct)
			}
		})
	}
}

func TestRouteProgressDisplayPercentRoundingAndCap(t *testing.T) {
	cases := []struct {
		name     string
		fraction float64
		want     int
	}{
		{"NaN", math.NaN(), 0},
		{"negative", -0.2, 0},
		{"zero", 0, 0},
		{"rounds down", 0.154, 15},
		{"rounds up", 0.156, 16},
		{"half up", 0.505, 51},
		{"middle", 0.5, 50},
		{"84 percent", 0.84, 84},
		{"rounds to 100 capped", 0.996, 99},
		{"exact destination capped", 1, 99},
		{"over one capped", 1.5, 99},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := routeProgressDisplayPercent(tc.fraction); got != tc.want {
				t.Fatalf("display percent = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestEstimatedRouteProgressRejectsInvalidAndDegenerateCoordinates(t *testing.T) {
	validOrigin := progressAirport("HEL", 60.3172, 24.9633)
	validDestination := progressAirport("ARN", 59.6519, 17.9186)
	validAircraft := &flight.Aircraft{Latitude: ptr(60.0), Longitude: ptr(21.0)}
	cases := []struct {
		name        string
		origin      flight.Airport
		destination flight.Airport
		aircraft    *flight.Aircraft
	}{
		{name: "nil origin latitude", origin: flight.Airport{Longitude: ptr(24.9633)}, destination: validDestination, aircraft: validAircraft},
		{name: "nil destination longitude", origin: validOrigin, destination: flight.Airport{Latitude: ptr(59.6519)}, aircraft: validAircraft},
		{name: "nil aircraft latitude", origin: validOrigin, destination: validDestination, aircraft: &flight.Aircraft{Longitude: ptr(21.0)}},
		{name: "nil aircraft longitude", origin: validOrigin, destination: validDestination, aircraft: &flight.Aircraft{Latitude: ptr(60.0)}},
		{name: "missing aircraft", origin: validOrigin, destination: validDestination, aircraft: nil},
		{name: "NaN origin latitude", origin: flight.Airport{Latitude: ptr(math.NaN()), Longitude: ptr(24.9633)}, destination: validDestination, aircraft: validAircraft},
		{name: "NaN destination longitude", origin: validOrigin, destination: flight.Airport{Latitude: ptr(59.6519), Longitude: ptr(math.NaN())}, aircraft: validAircraft},
		{name: "positive infinity aircraft", origin: validOrigin, destination: validDestination, aircraft: &flight.Aircraft{Latitude: ptr(math.Inf(1)), Longitude: ptr(21.0)}},
		{name: "negative infinity destination", origin: validOrigin, destination: flight.Airport{Latitude: ptr(59.6519), Longitude: ptr(math.Inf(-1))}, aircraft: validAircraft},
		{name: "latitude out of range", origin: flight.Airport{Latitude: ptr(91.0), Longitude: ptr(0.0)}, destination: validDestination, aircraft: validAircraft},
		{name: "longitude out of range", origin: validOrigin, destination: flight.Airport{Latitude: ptr(59.6519), Longitude: ptr(-181.0)}, aircraft: validAircraft},
		{name: "degenerate equal endpoints", origin: validOrigin, destination: validOrigin, aircraft: validAircraft},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if fraction, ok := estimatedRouteProgress(tc.origin, tc.destination, tc.aircraft); ok || fraction != 0 {
				t.Fatalf("estimatedRouteProgress = (%v, %v), want disabled", fraction, ok)
			}
		})
	}
}

func TestEstimatedRouteProgressMinimumRouteDistanceBoundary(t *testing.T) {
	if minimumRouteProgressDistanceNM != 1.0 {
		t.Fatalf("minimum route progress distance = %v, want 1 NM", minimumRouteProgressDistanceNM)
	}
	const (
		belowOneNMLon = 0.0166554 // ~0.9999979 NM
		nearOneNMLon  = 0.0166555 // ~1.0000039 NM
		aboveOneNMLon = 0.01666   // ~1.0002741 NM
	)
	if got := geo.DistanceNM(0, 0, 0, belowOneNMLon); got >= 1 {
		t.Fatalf("test fixture below threshold = %.12f NM, want < 1", got)
	}
	if got := geo.DistanceNM(0, 0, 0, nearOneNMLon); got < 1 {
		t.Fatalf("test fixture near threshold = %.12f NM, want >= 1", got)
	}
	if got := geo.DistanceNM(0, 0, 0, aboveOneNMLon); got <= 1 {
		t.Fatalf("test fixture above threshold = %.12f NM, want > 1", got)
	}

	origin := progressAirport("ORIGIN", 0, 0)
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name        string
		destination flight.Airport
		aircraft    *flight.Aircraft
		wantOK      bool
		wantPct     int
	}{
		{
			name:        "immediately below 1 NM rejected",
			destination: progressAirport("BELOW", 0, belowOneNMLon),
			aircraft:    &flight.Aircraft{Latitude: ptr(0.0), Longitude: ptr(0.0)},
		},
		{
			name:        "near 1 NM inclusive threshold accepted",
			destination: progressAirport("NEAR", 0, nearOneNMLon),
			aircraft:    &flight.Aircraft{Latitude: ptr(0.0), Longitude: ptr(0.0)},
			wantOK:      true,
		},
		{
			name:        "midpoint near 1 NM accepted",
			destination: progressAirport("NEAR", 0, nearOneNMLon),
			aircraft:    &flight.Aircraft{Latitude: ptr(0.0), Longitude: ptr(nearOneNMLon / 2)},
			wantOK:      true,
			wantPct:     50,
		},
		{
			name:        "above 1 NM accepted",
			destination: progressAirport("ABOVE", 0, aboveOneNMLon),
			aircraft:    &flight.Aircraft{Latitude: ptr(0.0), Longitude: ptr(0.0)},
			wantOK:      true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fraction, ok := estimatedRouteProgress(origin, tc.destination, tc.aircraft)
			if ok != tc.wantOK {
				t.Fatalf("estimatedRouteProgress ok = %v, want %v", ok, tc.wantOK)
			}
			if ok {
				if got := routeProgressDisplayPercent(fraction); got != tc.wantPct {
					t.Fatalf("percent = %d, want %d", got, tc.wantPct)
				}
			} else if fraction != 0 {
				t.Fatalf("rejected progress fraction = %v, want 0", fraction)
			}
		})
	}

	// Antimeridian routes very close to 1 NM use shortest-arc distance without
	// longitude wrap-around mistakes.
	t.Run("antimeridian below 1 NM rejected", func(t *testing.T) {
		o := progressAirport("WEST", 0, 179.999)
		d := progressAirport("EAST", 0, -179.999)
		if total := geo.DistanceNM(0, 179.999, 0, -179.999); total >= 1 {
			t.Fatalf("antimeridian below-threshold fixture = %.12f NM", total)
		}
		if _, ok := estimatedRouteProgress(o, d, &flight.Aircraft{Latitude: ptr(0.0), Longitude: ptr(180.0)}); ok {
			t.Fatal("antimeridian route below 1 NM was accepted")
		}
	})
	t.Run("antimeridian above 1 NM accepted", func(t *testing.T) {
		o := progressAirport("WEST", 0, 179.99)
		d := progressAirport("EAST", 0, -179.99)
		if total := geo.DistanceNM(0, 179.99, 0, -179.99); total < 1 {
			t.Fatalf("antimeridian above-threshold fixture = %.12f NM", total)
		}
		fraction, ok := estimatedRouteProgress(o, d, &flight.Aircraft{Latitude: ptr(0.0), Longitude: ptr(180.0)})
		if !ok || math.Abs(fraction-0.5) > 1e-9 {
			t.Fatalf("antimeridian route progress = (%v, %v), want (0.5, true)", fraction, ok)
		}
	})

	// Rendering falls back to the static arrow strictly below 1 NM and shows
	// the arrow-free progress indicator at the inclusive threshold.
	below := progressFixture(at)
	below.Route.Origin = origin
	below.Route.Destination = progressAirport("BELOW", 0, belowOneNMLon)
	below.Destination = &flight.Destination{Airport: below.Route.Destination, Source: "adsbdb"}
	below.Aircraft[0].Latitude, below.Aircraft[0].Longitude = ptr(0.0), ptr(0.0)
	bm := newModel(below, 30*time.Second)
	bm = apply(bm, snapshotMsg(below))
	belowLine := ansi.Strip(bm.routeLine(78, bm.routeState()))
	if strings.Contains(belowLine, "%") || strings.Contains(belowLine, "●") || !strings.Contains(belowLine, "→") {
		t.Fatalf("below-1 NM route line did not use static fallback: %q", belowLine)
	}

	atThreshold := progressFixture(at)
	atThreshold.Route.Origin = origin
	atThreshold.Route.Destination = progressAirport("NEAR", 0, nearOneNMLon)
	atThreshold.Destination = &flight.Destination{Airport: atThreshold.Route.Destination, Source: "adsbdb"}
	atThreshold.Aircraft[0].Latitude, atThreshold.Aircraft[0].Longitude = ptr(0.0), ptr(0.0)
	am := newModel(atThreshold, 30*time.Second)
	am = apply(am, snapshotMsg(atThreshold))
	atLine := ansi.Strip(am.routeLine(78, am.routeState()))
	if !strings.Contains(atLine, "NEAR ~0%") || strings.Contains(atLine, "→") || !strings.Contains(atLine, "●") {
		t.Fatalf("at-1 NM route line did not show progress: %q", atLine)
	}
}

func TestEstimatedRouteProgressAcceptsZeroValuedCoordinates(t *testing.T) {
	origin := progressAirport("ORIGIN", 0, 0)
	destination := progressAirport("DEST", 0, 10)
	for _, tc := range []struct {
		name     string
		lat, lon float64
		wantPct  int
	}{
		{name: "origin zero", lat: 0, lon: 0, wantPct: 0},
		{name: "midpoint zero latitude", lat: 0, lon: 5, wantPct: 50},
		{name: "destination zero latitude", lat: 0, lon: 10, wantPct: 99},
	} {
		t.Run(tc.name, func(t *testing.T) {
			aircraft := &flight.Aircraft{Latitude: ptr(tc.lat), Longitude: ptr(tc.lon)}
			fraction, ok := estimatedRouteProgress(origin, destination, aircraft)
			if !ok {
				t.Fatal("pointer to 0.0 coordinate treated as missing")
			}
			if got := routeProgressDisplayPercent(fraction); got != tc.wantPct {
				t.Fatalf("percent = %d, want %d", got, tc.wantPct)
			}
		})
	}
}

func TestEstimatedRouteProgressAntimeridianCrossing(t *testing.T) {
	origin := progressAirport("WEST", 0, 179.8)
	destination := progressAirport("EAST", 0, -179.8)
	for _, tc := range []struct {
		name     string
		lat, lon float64
		wantFrac float64
		wantPct  int
	}{
		{name: "west side", lat: 0, lon: 179.9, wantFrac: 0.25, wantPct: 25},
		{name: "midpoint positive longitude", lat: 0, lon: 180, wantFrac: 0.5, wantPct: 50},
		{name: "midpoint negative longitude", lat: 0, lon: -180, wantFrac: 0.5, wantPct: 50},
		{name: "east side", lat: 0, lon: -179.9, wantFrac: 0.75, wantPct: 75},
	} {
		t.Run(tc.name, func(t *testing.T) {
			aircraft := &flight.Aircraft{Latitude: ptr(tc.lat), Longitude: ptr(tc.lon)}
			fraction, ok := estimatedRouteProgress(origin, destination, aircraft)
			if !ok {
				t.Fatal("antimeridian progress rejected")
			}
			if math.Abs(fraction-tc.wantFrac) > 1e-9 {
				t.Fatalf("fraction = %.12f, want %.12f (wrap-around error?)", fraction, tc.wantFrac)
			}
			if got := routeProgressDisplayPercent(fraction); got != tc.wantPct {
				t.Fatalf("percent = %d, want %d", got, tc.wantPct)
			}
		})
	}
}

func TestRouteProgressMarkerIndexBoundsAndOffByOne(t *testing.T) {
	cases := []struct {
		name       string
		fraction   float64
		trackCells int
		want       int
	}{
		{"zero cells", 0.5, 0, 0},
		{"negative cells", 0.5, -4, 0},
		{"negative fraction", -0.2, 12, 0},
		{"NaN fraction", math.NaN(), 12, 0},
		{"zero percent", 0, 12, 0},
		{"single cell", 1, 1, 0},
		{"three cells midpoint", 0.5, 3, 1},
		{"three cells end", 1, 3, 2},
		{"twelve cells 16 percent", 0.16, 12, 2},
		{"twelve cells midpoint", 0.5, 12, 6},
		{"twelve cells 84 percent", 0.84, 12, 9},
		{"twelve cells near destination", 0.9999, 12, 11},
		{"twelve cells destination", 1, 12, 11},
		{"clamped over one", 2, 12, 11},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := routeProgressMarkerIndex(tc.fraction, tc.trackCells); got != tc.want {
				t.Fatalf("marker index = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestRouteProgressTrackSpansFilledMarkerRemainingAndTones(t *testing.T) {
	cases := []struct {
		name          string
		fraction      float64
		trackCells    int
		wantPlain     string
		wantCompleted int
		wantRemaining int
		wantSpanCount int
	}{
		{name: "zero cells", fraction: 0.5, trackCells: 0, wantPlain: "", wantSpanCount: 0},
		{name: "zero percent", fraction: 0, trackCells: 12, wantPlain: "●───────────", wantCompleted: 0, wantRemaining: 11, wantSpanCount: 2},
		{name: "midpoint", fraction: 0.5, trackCells: 12, wantPlain: "━━━━━━●─────", wantCompleted: 6, wantRemaining: 5, wantSpanCount: 3},
		{name: "near destination", fraction: 0.9999, trackCells: 12, wantPlain: "━━━━━━━━━━━●", wantCompleted: 11, wantRemaining: 0, wantSpanCount: 2},
		{name: "single cell", fraction: 0.5, trackCells: 1, wantPlain: "●", wantCompleted: 0, wantRemaining: 0, wantSpanCount: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spans := routeProgressTrackSpans(tc.fraction, tc.trackCells)
			if len(spans) != tc.wantSpanCount {
				t.Fatalf("spans = %+v, want %d", spans, tc.wantSpanCount)
			}
			var plain strings.Builder
			completed, remaining := 0, 0
			for _, span := range spans {
				plain.WriteString(span.text)
				switch {
				case strings.HasPrefix(span.text, "━"):
					if span.tone != toneAccent {
						t.Fatalf("completed track tone = %v", span.tone)
					}
					completed += ansiWidth(span.text)
				case span.text == "●":
					if span.tone != toneAccent {
						t.Fatalf("marker tone = %v", span.tone)
					}
				case strings.HasPrefix(span.text, "─"):
					if span.tone != toneSubtle {
						t.Fatalf("remaining track tone = %v", span.tone)
					}
					remaining += ansiWidth(span.text)
				default:
					t.Fatalf("unexpected progress span %+v", span)
				}
			}
			if got := plain.String(); got != tc.wantPlain {
				t.Fatalf("plain progress = %q, want %q", got, tc.wantPlain)
			}
			if completed != tc.wantCompleted || remaining != tc.wantRemaining {
				t.Fatalf("completed=%d remaining=%d, want %d/%d", completed, remaining, tc.wantCompleted, tc.wantRemaining)
			}
			if tc.trackCells > 0 && ansiWidth(plain.String()) != tc.trackCells {
				t.Fatalf("progress width = %d, want cells %d", ansiWidth(plain.String()), tc.trackCells)
			}
		})
	}
}

func TestModelRouteProgressSelectionSingleRetainedAndAmbiguous(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	base := progressFixture(at)
	baseLine := func(s flight.Snapshot) string {
		m := newModel(s, 30*time.Second)
		m = apply(m, snapshotMsg(s))
		return strings.TrimSpace(ansi.Strip(m.routeLine(78, m.routeState())))
	}
	selected := baseLine(base)
	if !strings.Contains(selected, "~56%") {
		t.Fatalf("selected aircraft progress missing: %q", selected)
	}
	if got := baseLine(flight.Snapshot{}); strings.Contains(got, "%") || !strings.Contains(got, "Destination unavailable") {
		t.Fatalf("empty snapshot route line = %q", got)
	}

	missing := progressFixture(at)
	missing.Aircraft = nil
	if got := baseLine(missing); strings.Contains(got, "%") {
		t.Fatalf("missing aircraft showed progress: %q", got)
	}

	retained := progressFixture(at)
	retained.LastObserved, retained.Aircraft, retained.Status = retained.Aircraft, nil, "not_visible"
	retainedLine := baseLine(retained)
	if retainedLine != selected {
		t.Fatalf("retained single aircraft progress = %q, want %q", retainedLine, selected)
	}

	multiple := progressFixture(at)
	multiple.Aircraft = append(multiple.Aircraft, multiple.Aircraft[0])
	multiple.Aircraft[1].Hex = "abc124"
	if got := baseLine(multiple); strings.Contains(got, "%") {
		t.Fatalf("multiple aircraft showed progress: %q", got)
	}

	ambiguous := multiple
	ambiguous.Status = "multiple_matches"
	if got := baseLine(ambiguous); strings.Contains(got, "%") {
		t.Fatalf("ambiguous aircraft showed progress: %q", got)
	}
}

func TestRouteProgressAppliesToAllRoutePresentationLabels(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name      string
		wantLabel string
		origin    string
		dest      string
		wantPct   string
		snapshot  func() flight.Snapshot
	}{
		{
			name: "reference route", wantLabel: "REFERENCE ROUTE", origin: "HEL", dest: "ARN", wantPct: "~56%",
			snapshot: func() flight.Snapshot { return progressFixture(at) },
		},
		{
			name: "dated route", wantLabel: "DATED ROUTE", origin: "HEL", dest: "ARN", wantPct: "~56%",
			snapshot: func() flight.Snapshot {
				s := progressFixture(at)
				s.RouteSource = "Swedavia"
				return s
			},
		},
		{
			name: "last-known route", wantLabel: "LAST-KNOWN ROUTE", origin: "HEL", dest: "ARN", wantPct: "~56%",
			snapshot: func() flight.Snapshot {
				s := progressFixture(at)
				s.Callsign = ""
				s.Inspection = &flight.InspectionInfo{UpdatedAt: at, RouteStatus: "unavailable", RouteCallsign: "FIN123"}
				return s
			},
		},
		{
			name: "airport route Swedavia", wantLabel: "AIRPORT ROUTE · SWEDAVIA", origin: "ARN", dest: "CPH", wantPct: "~50%",
			snapshot: func() flight.Snapshot {
				s := matchedSwedaviaFixture(at)
				s.Route = nil
				s.AirportReport.Flight.Origin = progressAirport("ARN", 59.6519, 17.9186)
				s.AirportReport.Flight.Destination = progressAirport("CPH", 55.6181, 12.6561)
				s.Aircraft[0].Latitude = ptr(57.6)
				s.Aircraft[0].Longitude = ptr(15.3)
				return s
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := tc.snapshot()
			m := newModel(s, 30*time.Second)
			m = apply(m, tea.WindowSizeMsg{Width: 120, Height: 32})
			m = apply(m, snapshotMsg(s))
			view := ansi.Strip(m.View().Content)
			assertViewFits(t, view, 120, 32)
			if !strings.Contains(view, tc.wantLabel) {
				t.Fatalf("view missing route label %q:\n%s", tc.wantLabel, view)
			}
			if !strings.Contains(view, tc.wantPct) {
				t.Fatalf("view missing progress %q for %s:\n%s", tc.wantPct, tc.wantLabel, view)
			}
			if strings.Contains(view, "100%") {
				t.Fatalf("view displayed 100%% progress:\n%s", view)
			}
			line := strings.TrimSpace(ansi.Strip(m.routeLine(78, m.routeState())))
			originIndex, destIndex := strings.Index(line, tc.origin), strings.Index(line, tc.dest)
			if originIndex < 0 || destIndex < 0 || originIndex >= destIndex {
				t.Fatalf("route line lost airport order/direction: %q", line)
			}
			if !strings.Contains(line, tc.wantPct) || !strings.Contains(line, "●") {
				t.Fatalf("route line missing progress track/percentage: %q", line)
			}
			if !strings.Contains(line, tc.dest+" "+tc.wantPct) {
				t.Fatalf("route line lost single-space destination percentage: %q", line)
			}
			if strings.Contains(line, "→") {
				t.Fatalf("progress route line retained trailing arrowhead: %q", line)
			}
			if !strings.Contains(line, "adsbdb") && tc.name == "reference route" {
				t.Fatalf("reference route line lost source provenance: %q", line)
			}
		})
	}
}

func TestRouteProgressResponsiveWidthsAndStaticFallback(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	s := progressFixture(at)
	for _, size := range []struct{ width, height int }{{38, 12}, {60, 18}, {80, 24}, {120, 32}, {140, 40}} {
		t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
			m := newModel(s, 30*time.Second)
			m = apply(m, tea.WindowSizeMsg{Width: size.width, Height: size.height})
			m = apply(m, snapshotMsg(s))
			view := ansi.Strip(m.View().Content)
			assertViewFits(t, view, size.width, size.height)
			if !strings.Contains(view, "~56%") || !strings.Contains(view, "●") {
				t.Fatalf("%dx%d missing progress indicator:\n%s", size.width, size.height, view)
			}
			bodyWidth := trackContentWidth(size.width)
			routeLine := strings.TrimSpace(ansi.Strip(m.routeLine(bodyWidth, m.routeState())))
			if ansi.StringWidth(routeLine) > bodyWidth {
				t.Fatalf("%dx%d route line overflowed: width=%d limit=%d %q", size.width, size.height, ansi.StringWidth(routeLine), bodyWidth, routeLine)
			}
			if !strings.Contains(routeLine, "HEL") || !strings.Contains(routeLine, "ARN") || !strings.Contains(routeLine, "~56%") {
				t.Fatalf("%dx%d route line missing core content: %q", size.width, size.height, routeLine)
			}
			if !strings.Contains(routeLine, "ARN ~56%") || strings.Contains(routeLine, "→") {
				t.Fatalf("%dx%d route line has wrong percentage spacing or trailing arrow: %q", size.width, size.height, routeLine)
			}
			if size.width == 38 && strings.Contains(routeLine, "adsbdb reference") {
				t.Fatalf("narrow route line failed to drop source detail before progress: %q", routeLine)
			}
			if size.width >= 60 && !strings.Contains(routeLine, "adsbdb reference") {
				t.Fatalf("%dx%d route line lost source detail: %q", size.width, size.height, routeLine)
			}
		})
	}

	m := newModel(s, 30*time.Second)
	m = apply(m, snapshotMsg(s))
	for _, tc := range []struct {
		name      string
		width     int
		wantTrack bool
		wantPct   bool
	}{
		{name: "minimum progress fit", width: 16, wantTrack: true, wantPct: true},
		{name: "one column below minimum falls back static", width: 15, wantTrack: false, wantPct: false},
		{name: "compact static fallback", width: 9, wantTrack: false, wantPct: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			line := ansi.Strip(m.routeLine(tc.width, m.routeState()))
			if got := ansi.StringWidth(strings.TrimRight(line, " ")); got > tc.width {
				t.Fatalf("route line width = %d > %d: %q", got, tc.width, line)
			}
			if strings.Contains(line, "~56%") != tc.wantPct {
				t.Fatalf("percentage presence = %v, want %v: %q", strings.Contains(line, "~56%"), tc.wantPct, line)
			}
			if strings.Contains(line, "●") != tc.wantTrack {
				t.Fatalf("progress track presence = %v, want %v: %q", strings.Contains(line, "●"), tc.wantTrack, line)
			}
			if !strings.Contains(line, "HEL") || !strings.Contains(line, "ARN") {
				t.Fatalf("route line lost airports at width %d: %q", tc.width, line)
			}
			if strings.Contains(line, "…") {
				t.Fatalf("route line truncated airport codes at width %d: %q", tc.width, line)
			}
			if tc.wantTrack {
				if strings.Contains(line, "→") {
					t.Fatalf("progress route line retained arrow at width %d: %q", tc.width, line)
				}
				if strings.TrimRight(line, " ") != "HEL ━●─ ARN ~56%" {
					t.Fatalf("minimum progress line = %q", strings.TrimRight(line, " "))
				}
			} else if !strings.Contains(line, "→") {
				t.Fatalf("static fallback lost arrow at width %d: %q", tc.width, line)
			}
		})
	}
}

func TestRouteProgressMissingCoordinatesFallbackVersusZeroValues(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	m := newModel(progressFixture(at), 30*time.Second)
	m = apply(m, snapshotMsg(progressFixture(at)))
	static := ansi.Strip(m.routeLine(78, m.routeState()))
	if !strings.Contains(static, "~56%") {
		t.Fatalf("valid coordinates did not show progress: %q", static)
	}

	missing := progressFixture(at)
	missing.Route.Origin.Latitude = nil
	mm := newModel(missing, 30*time.Second)
	mm = apply(mm, snapshotMsg(missing))
	line := ansi.Strip(mm.routeLine(78, mm.routeState()))
	if strings.Contains(line, "%") || strings.Contains(line, "●") || strings.Contains(line, "━") {
		t.Fatalf("missing coordinate did not fall back to static arrow: %q", line)
	}
	if !strings.Contains(line, "────────────→") {
		t.Fatalf("missing coordinate lost static arrow fallback: %q", line)
	}

	zero := progressFixture(at)
	zero.Route.Origin = progressAirport("ORG", 0, 0)
	zero.Route.Destination = progressAirport("DST", 0, 10)
	zero.Aircraft[0].Latitude, zero.Aircraft[0].Longitude = ptr(0.0), ptr(5.0)
	zm := newModel(zero, 30*time.Second)
	zm = apply(zm, snapshotMsg(zero))
	zeroLine := ansi.Strip(zm.routeLine(78, zm.routeState()))
	if !strings.Contains(zeroLine, "~50%") || !strings.Contains(zeroLine, "●") {
		t.Fatalf("pointer-to-0.0 coordinate treated as missing: %q", zeroLine)
	}
}

func TestRouteProgressStableAcrossTicksAndRetainedFreshness(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	s := progressFixture(at)
	m := newModel(s, 30*time.Second)
	m = apply(m, tea.WindowSizeMsg{Width: 60, Height: 18})
	m = apply(m, snapshotMsg(s))
	routeLine := func(m model) string {
		return strings.TrimSpace(ansi.Strip(m.routeLine(viewportWidth(m.width), m.routeState())))
	}
	initial := routeLine(m)
	if !strings.Contains(initial, "~56%") {
		t.Fatalf("initial progress missing: %q", initial)
	}
	for _, delta := range []time.Duration{5 * time.Second, 30 * time.Second, 100 * time.Second} {
		m = apply(m, tickMsg(at.Add(delta)))
		if got := routeLine(m); got != initial {
			t.Fatalf("tick +%s changed progress line:\n got %q\nwant %q", delta, got, initial)
		}
		view := ansi.Strip(m.View().Content)
		if delta == 100*time.Second && !strings.Contains(view, "STALE") {
			t.Fatalf("stale freshness indicator missing while progress stayed stable:\n%s", view)
		}
		if !strings.Contains(view, "~56%") {
			t.Fatalf("tick +%s lost progress:\n%s", delta, view)
		}
	}

	retained := progressFixture(at)
	retained.Status = "not_visible"
	retained.LastObserved = retained.Aircraft
	retained.Aircraft = nil
	rm := newModel(retained, 30*time.Second)
	rm = apply(rm, tea.WindowSizeMsg{Width: 60, Height: 18})
	rm = apply(rm, snapshotMsg(retained))
	retainedView := ansi.Strip(rm.View().Content)
	if !strings.Contains(retainedView, "NOT CURRENT") || !strings.Contains(retainedView, "NOT VISIBLE") {
		t.Fatalf("retained freshness indicators missing:\n%s", retainedView)
	}
	if !strings.Contains(retainedView, "~56%") {
		t.Fatalf("retained single observation lost progress:\n%s", retainedView)
	}
	if got := routeLine(rm); got != initial {
		t.Fatalf("retained progress line = %q, want %q", got, initial)
	}
}

func TestRouteProgressReplayFinalStoppedNeverShows100Percent(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	s := progressFixture(at)
	s.Aircraft[0].Latitude = s.Route.Destination.Latitude
	s.Aircraft[0].Longitude = s.Route.Destination.Longitude
	m := newModel(s, 30*time.Second)
	m.replay = true
	m.quitOnDone = true
	m = apply(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	m = apply(m, snapshotMsg(s))
	for _, done := range []bool{false, true} {
		if done {
			m = apply(m, doneMsg{})
		}
		view := ansi.Strip(m.View().Content)
		if !strings.Contains(view, "REPLAY") || !strings.Contains(view, "~99%") {
			t.Fatalf("replay done=%v missing capped progress:\n%s", done, view)
		}
		if done && !strings.Contains(view, "STOPPED") {
			t.Fatalf("final replay frame missing STOPPED:\n%s", view)
		}
		if strings.Contains(view, "100%") {
			t.Fatalf("replay done=%v displayed 100%% progress:\n%s", done, view)
		}
	}
}

func TestRouteProgressUsesBuiltInAndCustomThemePaletteTones(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	result := LoadThemeCatalog(filepath.Join("..", "..", "docs", "themes", "examples"))
	if len(result.Diagnostics) != 0 {
		t.Fatalf("example diagnostics = %v", result.Diagnostics)
	}
	custom, ok := result.Catalog.Lookup("rose-pine-dawn")
	if !ok {
		t.Fatal("custom theme rose-pine-dawn missing")
	}
	cases := []struct {
		name    string
		palette palette
	}{
		{name: "Nord", palette: newPaletteFor(Theme{id: "nord"})},
		{name: "Gruvbox Light", palette: newPaletteFor(Theme{id: "gruvbox-light"})},
		{name: "custom Rosé Pine Dawn", palette: paletteForEntry(custom)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := newModelWithPalette(progressFixture(at), 30*time.Second, tc.palette)
			m = apply(m, snapshotMsg(progressFixture(at)))
			raw := m.routeLine(78, m.routeState())
			plain := ansi.Strip(raw)
			if !strings.Contains(plain, "~56%") || !strings.Contains(plain, "●") {
				t.Fatalf("themed route line missing progress: %q", plain)
			}
			if strings.Contains(plain, "→") {
				t.Fatalf("themed progress line retained trailing arrow: %q", plain)
			}
			if !strings.Contains(plain, "ARN ~56%") {
				t.Fatalf("themed progress line missing single-space percentage: %q", plain)
			}
			accent := tc.palette.defaultTone(toneAccent, false)
			subtle := tc.palette.defaultTone(toneSubtle, false)
			for _, want := range []string{
				accent.Render("━━━━━━"),
				accent.Render("●"),
				accent.Render(" ~56%"),
				subtle.Render("─────"),
			} {
				if !strings.Contains(raw, want) {
					t.Fatalf("theme %s missing expected semantic style %q in %q", tc.name, ansi.Strip(want), raw)
				}
			}
		})
	}
}

func TestRouteProgressHelpExplainsLimits(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	m := newModel(progressFixture(at), 30*time.Second)
	m = apply(m, snapshotMsg(progressFixture(at)))
	help := strings.Join(strings.Fields(strings.ReplaceAll(ansi.Strip(m.help(110)), "\n", " ")), " ")
	for _, want := range []string{
		"Route progress:",
		"approximate reduction in straight-line distance",
		"latest valid position",
		"routes at least 1 NM apart are eligible and shorter routes are omitted",
		"Not actual flight-path completion",
		"not time-based",
		"capped at ~99%",
		"not landing confirmation",
	} {
		if !strings.Contains(help, want) {
			t.Fatalf("help missing route progress disclosure %q:\n%s", want, help)
		}
	}
}
