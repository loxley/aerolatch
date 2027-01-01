package mapview

import (
	"math"
	"testing"
)

func TestBrailleBitLayoutAndGlyph(t *testing.T) {
	bits := map[[2]int]uint8{
		{0, 0}: 0x01, {0, 1}: 0x02, {0, 2}: 0x04, {0, 3}: 0x40,
		{1, 0}: 0x08, {1, 1}: 0x10, {1, 2}: 0x20, {1, 3}: 0x80,
	}
	for position, want := range bits {
		if got := brailleBit(position[0], position[1]); got != want {
			t.Fatalf("brailleBit(%d,%d) = 0x%02x, want 0x%02x", position[0], position[1], got, want)
		}
	}
	if got := brailleBit(2, 0); got != 0 {
		t.Fatalf("brailleBit out of range = 0x%02x", got)
	}
	if got := brailleBit(-1, 0); got != 0 {
		t.Fatalf("brailleBit negative = 0x%02x", got)
	}

	metrics := metricsFor(Viewport{1, 1}, DefaultCellAspect)
	mask := newStaticMask(Viewport{1, 1})
	for y := 0; y < 4; y++ {
		for x := 0; x < 2; x++ {
			mask.markGrid(metrics, float64(x), float64(y), RoleCoastlineOutside)
		}
	}
	mask.markGrid(metrics, 0, 0, RoleBoundaryInside)
	if mask.roles[0] != RoleBoundaryInside {
		t.Fatalf("role = %v, want BoundaryInside", mask.roles[0])
	}
	frame := mask.frame()
	if frame.Cells[0].Rune != rune(0x28FF) || frame.Cells[0].Role != RoleBoundaryInside {
		t.Fatalf("full braille cell = %+v", frame.Cells[0])
	}
	mask.markGrid(metrics, 0, 0, RoleBoundaryOutside)
	if mask.roles[0] != RoleBoundaryInside {
		t.Fatalf("lower priority overwrote role: %v", mask.roles[0])
	}
}

func TestStaticMaskMarkClampsAndFrame(t *testing.T) {
	metrics := metricsFor(Viewport{2, 1}, DefaultCellAspect)
	mask := newStaticMask(Viewport{2, 1})
	mask.markGrid(metrics, -10, -10, RoleCoastlineInside)
	mask.markGrid(metrics, 100, 100, RoleCoastlineOutside)
	if mask.roles[0] != RoleCoastlineInside || mask.roles[1] != RoleCoastlineOutside {
		t.Fatalf("clamped roles = %v", mask.roles)
	}
	frame := mask.frame()
	if frame.Cells[0].Rune != rune(0x2801) || frame.Cells[1].Rune != rune(0x2880) {
		t.Fatalf("clamped braille cells = %+v", frame.Cells)
	}
	empty := newStaticMask(Viewport{1, 1}).frame()
	if empty.Cells[0].Rune != ' ' || empty.Cells[0].Role != RoleNone {
		t.Fatalf("empty braille cell = %+v", empty.Cells[0])
	}
	reference := newStaticMask(Viewport{1, 1})
	reference.roles[0] = RoleReference
	if got := reference.frame().Cells[0]; got.Rune != referenceGlyph || got.Role != RoleReference {
		t.Fatalf("reference cell = %+v", got)
	}
}

func TestStaticMaskCloneAndFrameIsolation(t *testing.T) {
	mask := newStaticMask(Viewport{2, 1})
	metrics := metricsFor(Viewport{2, 1}, DefaultCellAspect)
	mask.markGrid(metrics, 0, 0, RoleCoastlineInside)
	clone := mask.clone()
	clone.dots[0] = 0
	clone.roles[0] = RoleNone
	if mask.dots[0] == 0 || mask.roles[0] == RoleNone {
		t.Fatal("clone shares backing storage")
	}
	first := mask.frame()
	second := mask.frame()
	first.Cells[0].Rune = 'X'
	if second.Cells[0].Rune == 'X' || mask.frame().Cells[0].Rune == 'X' {
		t.Fatal("frame cells share mutable storage")
	}
}

func TestDashPattern(t *testing.T) {
	solid := dashPattern{off: 0}
	if !solid.active(0) || !solid.active(123.4) {
		t.Fatal("solid pattern has gaps")
	}
	never := dashPattern{on: 0, off: 1}
	if never.active(0.5) {
		t.Fatal("zero-on pattern active")
	}
	dotted := dashPattern{on: 1, off: 1}
	for _, tc := range []struct {
		distance float64
		want     bool
	}{
		{0, true}, {0.5, true}, {0.999, true}, {1, false}, {1.5, false},
		{2, true}, {2.5, true}, {-0.5, false}, {-1.5, true},
	} {
		if got := dotted.active(tc.distance); got != tc.want {
			t.Fatalf("active(%v) = %v, want %v", tc.distance, got, tc.want)
		}
	}
}

func TestClipSegment(t *testing.T) {
	const w, h = 10.0, 5.0
	tests := []struct {
		name                           string
		x0, y0, x1, y1                 float64
		ok                             bool
		wantX0, wantY0, wantX1, wantY1 float64
	}{
		{"inside", 1, 1, 9, 4, true, 1, 1, 9, 4},
		{"cross left", -5, 2, 5, 2, true, 0, 2, 5, 2},
		{"cross right", 5, 2, 15, 2, true, 5, 2, 10, 2},
		{"cross top", 5, -5, 5, 2, true, 5, 0, 5, 2},
		{"cross bottom", 5, 2, 5, 10, true, 5, 2, 5, 5},
		{"outside left parallel", -1, 1, -1, 4, false, 0, 0, 0, 0},
		{"outside right parallel", 11, 1, 11, 4, false, 0, 0, 0, 0},
		{"outside top parallel", 1, -1, 4, -1, false, 0, 0, 0, 0},
		{"outside bottom parallel", 1, 6, 4, 6, false, 0, 0, 0, 0},
		{"outside left", -2, 0, -1, 5, false, 0, 0, 0, 0},
		{"outside right", 12, 0, 11, 5, false, 0, 0, 0, 0},
		{"outside top", 0, -1, 10, -1, false, 0, 0, 0, 0},
		{"outside bottom", 0, 6, 10, 6, false, 0, 0, 0, 0},
		{"diagonal corners", -5, -5, 15, 10, true, 5.0 / 3.0, 0, 25.0 / 3.0, 5},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			x0, y0, x1, y1, _, _, ok := clipSegment(tc.x0, tc.y0, tc.x1, tc.y1, w, h)
			if ok != tc.ok {
				t.Fatalf("ok = %v, want %v", ok, tc.ok)
			}
			if !ok {
				return
			}
			if math.Abs(x0-tc.wantX0) > 1e-9 || math.Abs(y0-tc.wantY0) > 1e-9 ||
				math.Abs(x1-tc.wantX1) > 1e-9 || math.Abs(y1-tc.wantY1) > 1e-9 {
				t.Fatalf("clipped = (%v,%v)-(%v,%v), want (%v,%v)-(%v,%v)",
					x0, y0, x1, y1, tc.wantX0, tc.wantY0, tc.wantX1, tc.wantY1)
			}
		})
	}
}

func TestRasterizeClippedSegmentDensityPatternsAndClipping(t *testing.T) {
	metrics := metricsFor(Viewport{20, 5}, DefaultCellAspect)
	role := func(float64, float64) Role { return RoleCoastlineInside }

	empty := newStaticMask(Viewport{20, 5})
	if got := empty.rasterizeClippedSegment(metrics, 1, 1, 1, 1, 0, dashPattern{}, role); got != 0 {
		t.Fatalf("zero-length segment length = %v", got)
	}
	if got := empty.rasterizeClippedSegment(metrics, 0, 0, math.Inf(1), 0, 0, dashPattern{}, role); got != 0 {
		t.Fatalf("infinite segment length = %v", got)
	}
	if got := empty.rasterizeClippedSegment(metrics, -50, -50, -40, -40, 0, dashPattern{}, role); got == 0 {
		t.Fatal("outside segment length = 0")
	}
	if marked(empty) {
		t.Fatal("outside segment marked cells")
	}

	solid := newStaticMask(Viewport{20, 5})
	solid.rasterizeClippedSegment(metrics, 0, 10, 40, 10, 0, dashPattern{}, role)
	if countMarked(solid) != 20 {
		t.Fatalf("solid horizontal line marked %d cells, want all 20", countMarked(solid))
	}
	for col := 0; col < 20; col++ {
		if solid.dots[2*20+col] == 0 {
			t.Fatalf("solid coastline has gap at column %d", col)
		}
	}

	dotted := newStaticMask(Viewport{20, 5})
	pattern := dashPattern{on: 1.8, off: 1.8}
	dotted.rasterizeClippedSegment(metrics, 0, 10, 40, 10, 0, pattern, role)
	markCount := countMarked(dotted)
	if markCount == 0 || markCount >= countMarked(solid) {
		t.Fatalf("dotted pattern marked %d cells, solid %d", markCount, countMarked(solid))
	}
	hasGap := false
	for col := 0; col < 20; col++ {
		if dotted.dots[2*20+col] == 0 {
			hasGap = true
		}
	}
	if !hasGap {
		t.Fatal("dotted pattern has no gap cells")
	}

	clipped := newStaticMask(Viewport{20, 5})
	clipped.rasterizeClippedSegment(metrics, -40, 10, 80, 10, 0, dashPattern{}, role)
	if countMarked(clipped) != 20 {
		t.Fatalf("clipped solid line marked %d cells, want 20", countMarked(clipped))
	}
}

func marked(mask *staticMask) bool {
	return countMarked(mask) > 0
}

func countMarked(mask *staticMask) int {
	count := 0
	for _, dots := range mask.dots {
		if dots != 0 {
			count++
		}
	}
	return count
}
