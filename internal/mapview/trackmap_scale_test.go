package mapview

import (
	"math"
	"strconv"
	"strings"
	"testing"
)

func TestScaleVisibleAndMaxCellsThresholds(t *testing.T) {
	for _, tc := range []struct {
		width, bodyHeight int
		want              bool
	}{
		{38, 14, false},
		{49, 20, false},
		{50, 9, false},
		{50, 10, true},
		{58, 12, true},
		{78, 16, true},
		{120, 32, true},
	} {
		if got := ScaleVisible(tc.width, tc.bodyHeight); got != tc.want {
			t.Fatalf("ScaleVisible(%d,%d) = %v, want %v", tc.width, tc.bodyHeight, got, tc.want)
		}
	}
	for _, tc := range []struct{ width, want int }{
		{0, 0}, {23, 0}, {24, 4}, {29, 4}, {30, 5}, {55, 9}, {78, 10}, {120, 10},
	} {
		if got := ScaleMaxCellsForWidth(tc.width); got != tc.want {
			t.Fatalf("ScaleMaxCellsForWidth(%d) = %d, want %d", tc.width, got, tc.want)
		}
	}
}

func TestScaleBarFormattingNiceSelectionAndWording(t *testing.T) {
	for _, tc := range []struct {
		nm   float64
		want string
	}{
		{10, "10"}, {20, "20"}, {50, "50"}, {0.5, "0.5"}, {0.05, "0.05"}, {0.005, "0.005"},
	} {
		if got := formatMapScaleNM(tc.nm); got != tc.want {
			t.Fatalf("formatMapScaleNM(%v) = %q, want %q", tc.nm, got, tc.want)
		}
	}
	for _, tc := range []struct {
		cells int
		want  string
	}{
		{4, "├──┤"}, {6, "├────┤"}, {8, "├──────┤"},
	} {
		if got := formatMapScaleBar(tc.cells); got != tc.want {
			t.Fatalf("formatMapScaleBar(%d) = %q, want %q", tc.cells, got, tc.want)
		}
	}
	exact := ScaleBar{QuantumNM: 20, Cells: 6}
	if exact.Label() != "20 nm" || exact.Bar() != "├────┤" || exact.Wording() != "Scale 20 nm" {
		t.Fatalf("exact scale formatting = %q / %q / %q", exact.Label(), exact.Bar(), exact.Wording())
	}
	approx := ScaleBar{QuantumNM: 0.05, Cells: 5, Approximate: true}
	if approx.Label() != "0.05 nm" || approx.Wording() != "Scale ~0.05 nm" {
		t.Fatalf("approx scale formatting = %q / %q", approx.Label(), approx.Wording())
	}
	if !strings.Contains(ScaleHelpText, "exact radially at the projection origin") ||
		!strings.Contains(ScaleHelpText, "approximate elsewhere") ||
		!strings.Contains(ScaleHelpText, "panning") {
		t.Fatalf("ScaleHelpText missing required metadata: %q", ScaleHelpText)
	}
	for _, tc := range []struct {
		scale     float64
		width     int
		wantNM    float64
		wantCells int
	}{
		{1.0, 55, 10, 5},
		{1.3333333333333333, 55, 20, 8},
		{0.5, 55, 5, 5},
		{2.5, 55, 20, 4},
	} {
		bar, ok := chooseMapScale(tc.scale, tc.width)
		if !ok || bar.QuantumNM != tc.wantNM || bar.Cells != tc.wantCells {
			t.Fatalf("chooseMapScale(%v,%d) = %+v ok=%v, want %v/%d", tc.scale, tc.width, bar, ok, tc.wantNM, tc.wantCells)
		}
		mantissa := bar.QuantumNM / math.Pow(10, math.Floor(math.Log10(bar.QuantumNM)))
		if math.Abs(mantissa-1) > 1e-9 && math.Abs(mantissa-2) > 1e-9 && math.Abs(mantissa-5) > 1e-9 {
			t.Fatalf("non-nice quantum %v", bar.QuantumNM)
		}
	}
	if _, ok := chooseMapScale(0, 55); ok {
		t.Fatal("zero scale accepted")
	}
	if _, ok := chooseMapScale(math.NaN(), 55); ok {
		t.Fatal("NaN scale accepted")
	}
	if _, ok := FitScaleBar(Camera{Scale: 1}, Viewport{49, 10}); ok {
		t.Fatal("compact width accepted")
	}
	if _, ok := FitScaleBarForLayout(Camera{Scale: 1}, Viewport{49, 10}, 12); ok {
		t.Fatal("compact layout width accepted")
	}
}

func TestFitScaleBarCellAspectClassificationAndDefaults(t *testing.T) {
	viewport := Viewport{120, 32}
	camera := Camera{Scale: 4.6}
	if got, ok := FitScaleBarWithCellAspect(camera, viewport, DefaultCellAspect); !ok || got != func() ScaleBar {
		bar, _ := FitScaleBar(camera, viewport)
		return bar
	}() {
		t.Fatalf("default aspect FitScaleBarWithCellAspect mismatch: %+v ok=%v", got, ok)
	}
	if got, ok := FitScaleBarForLayoutWithCellAspect(camera, viewport, 20, DefaultCellAspect); !ok || got != func() ScaleBar {
		bar, _ := FitScaleBarForLayout(camera, viewport, 20)
		return bar
	}() {
		t.Fatalf("default aspect FitScaleBarForLayoutWithCellAspect mismatch: %+v ok=%v", got, ok)
	}
	exact, ok := FitScaleBarWithCellAspect(camera, viewport, 1.5)
	if !ok || exact.Approximate {
		t.Fatalf("aspect 1.5 scale = %+v ok=%v, want exact", exact, ok)
	}
	approx, ok := FitScaleBarWithCellAspect(camera, viewport, 2.4)
	if !ok || !approx.Approximate {
		t.Fatalf("aspect 2.4 scale = %+v ok=%v, want approximate", approx, ok)
	}
	if exact.QuantumNM != approx.QuantumNM || exact.Cells != approx.Cells {
		t.Fatalf("aspect changed quantum/cells: exact=%+v approx=%+v", exact, approx)
	}
	if _, ok := FitScaleBarWithCellAspect(camera, Viewport{49, 20}, 2.4); ok {
		t.Fatal("compact width accepted for custom aspect")
	}
	if _, ok := FitScaleBarForLayoutWithCellAspect(camera, viewport, 9, 2.4); ok {
		t.Fatal("compact body height accepted for custom aspect")
	}
}

func TestScaleExtremeFormattingAndBoundaries(t *testing.T) {
	for _, tc := range []struct {
		nm   float64
		want string
	}{
		{1e18, "1e+18"},
		{float64(math.MaxInt64), "9.223372036854776e+18"},
		{1e-8, "1e-08"},
		{1e-7, "1e-07"},
		{1e-6, "0.000001"},
		{1e-5, "0.00001"},
		{20, "20"},
		{0.05, "0.05"},
	} {
		if got := formatMapScaleNM(tc.nm); got != tc.want {
			t.Fatalf("formatMapScaleNM(%g) = %q, want %q", tc.nm, got, tc.want)
		}
	}
	for _, scale := range []float64{1e18, 1e-8, 1e300, 1e-300} {
		bar, ok := FitScaleBar(Camera{Scale: scale}, Viewport{120, 32})
		if !ok {
			t.Fatalf("extreme scale %g rejected", scale)
		}
		if !finite(bar.QuantumNM) || bar.QuantumNM <= 0 {
			t.Fatalf("extreme scale %g quantum = %+v", scale, bar)
		}
		wording := bar.Wording()
		if !strings.HasPrefix(wording, "Scale ") && !strings.HasPrefix(wording, "Scale ~") {
			t.Fatalf("extreme scale %g wording = %q", scale, wording)
		}
		if !strings.HasSuffix(wording, " nm") || wording == "Scale 0 nm" || wording == "Scale ~0 nm" ||
			strings.Contains(wording, "-0 nm") || strings.Contains(wording, "-"+" nm") {
			t.Fatalf("extreme scale %g wording invalid = %q", scale, wording)
		}
		label := strings.TrimSuffix(strings.TrimSpace(strings.TrimPrefix(wording, "Scale")), " nm")
		label = strings.TrimPrefix(strings.TrimSpace(label), "~")
		parsed, err := strconv.ParseFloat(label, 64)
		if err != nil || !finite(parsed) || parsed <= 0 {
			t.Fatalf("extreme scale %g label %q parsed=%v err=%v", scale, label, parsed, err)
		}
	}
	if got := formatMapScaleNM(math.NaN()); got != "0" {
		t.Fatalf("NaN format = %q", got)
	}
	if got := formatMapScaleNM(math.Inf(1)); got != "0" {
		t.Fatalf("Inf format = %q", got)
	}
}

func TestFitScaleBarLocalLongHaulPannedAndCompact(t *testing.T) {
	viewport := Viewport{120, 32}
	localCamera := FitCamera(viewport, 50)
	local, ok := FitScaleBar(localCamera, viewport)
	if !ok {
		t.Fatal("local FitScaleBar failed")
	}
	if local.Approximate || local.Wording() != "Scale "+local.Label() || strings.Contains(local.Wording(), "~") {
		t.Fatalf("local scale should be exact: %+v wording=%q", local, local.Wording())
	}
	longHaulCamera := FitBounds(viewport, -2000, -100, 2000, 100)
	longHaul, ok := FitScaleBar(longHaulCamera, viewport)
	if !ok {
		t.Fatal("long-haul FitScaleBar failed")
	}
	if !longHaul.Approximate || !strings.Contains(longHaul.Wording(), "~") {
		t.Fatalf("long-haul scale should be approximate: %+v wording=%q", longHaul, longHaul.Wording())
	}
	pannedCamera := localCamera.Pan(1, 0)
	panned, ok := FitScaleBar(pannedCamera, viewport)
	if !ok || !panned.Approximate || !strings.Contains(panned.Wording(), "~") {
		t.Fatalf("panned scale should be approximate: %+v ok=%v wording=%q", panned, ok, panned.Wording())
	}
	// A camera centered at the origin but viewing a long-haul span has tangential distortion.
	farSymmetric := FitPoints(viewport, []Point{{EastNM: -2500, NorthNM: -400}, {EastNM: 2500, NorthNM: 400}})
	if farSymmetric.CenterEastNM != 0 {
		t.Fatalf("expected centered long-haul camera, got %+v", farSymmetric)
	}
	farBar, ok := FitScaleBar(farSymmetric, viewport)
	if !ok || !farBar.Approximate {
		t.Fatalf("far symmetric scale should be approximate: %+v ok=%v", farBar, ok)
	}
	if _, ok := FitScaleBar(localCamera, Viewport{38, 14}); ok {
		t.Fatal("compact width FitScaleBar accepted")
	}
	if _, ok := FitScaleBarForLayout(localCamera, viewport, 9); ok {
		t.Fatal("compact body height FitScaleBarForLayout accepted")
	}
	if bar, ok := FitScaleBarForLayout(localCamera, viewport, 10); !ok || bar.Approximate {
		t.Fatalf("usable layout FitScaleBarForLayout = %+v ok=%v", bar, ok)
	}
}

func BenchmarkFitScaleBar(b *testing.B) {
	viewport := Viewport{120, 32}
	camera := FitBounds(viewport, -2000, -200, 2000, 200)
	for b.Loop() {
		if bar, ok := FitScaleBar(camera, viewport); !ok || !bar.Approximate {
			b.Fatal("unexpected scale")
		}
	}
}
