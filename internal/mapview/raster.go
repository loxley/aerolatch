package mapview

import "math"

const rasterSampleStep = 0.32

type dashPattern struct {
	on  float64
	off float64
}

func (p dashPattern) active(distance float64) bool {
	if p.off <= 0 {
		return true
	}
	if p.on <= 0 {
		return false
	}
	period := p.on + p.off
	phase := math.Mod(distance, period)
	if phase < 0 {
		phase += period
	}
	return phase < p.on
}

type staticMask struct {
	width  int
	height int
	dots   []uint8
	roles  []Role
}

func newStaticMask(viewport Viewport) *staticMask {
	size := viewport.Width * viewport.Height
	return &staticMask{
		width:  viewport.Width,
		height: viewport.Height,
		dots:   make([]uint8, size),
		roles:  make([]Role, size),
	}
}

func (m *staticMask) markGrid(metrics rasterMetrics, x, y float64, role Role) {
	gx := int(math.Floor(x))
	gy := int(math.Floor(y))
	if gx < 0 {
		gx = 0
	} else if gx >= metrics.unitsX {
		gx = metrics.unitsX - 1
	}
	if gy < 0 {
		gy = 0
	} else if gy >= metrics.unitsY {
		gy = metrics.unitsY - 1
	}
	col := gx / brailleDotsX
	row := gy / brailleDotsY
	index := row*m.width + col
	if index < 0 || index >= len(m.roles) {
		return
	}
	if role.Priority() > m.roles[index].Priority() {
		m.roles[index] = role
	}
	m.dots[index] |= brailleBit(gx%brailleDotsX, gy%brailleDotsY)
}

func brailleBit(col, row int) uint8 {
	switch [2]int{col, row} {
	case [2]int{0, 0}:
		return 0x01
	case [2]int{0, 1}:
		return 0x02
	case [2]int{0, 2}:
		return 0x04
	case [2]int{0, 3}:
		return 0x40
	case [2]int{1, 0}:
		return 0x08
	case [2]int{1, 1}:
		return 0x10
	case [2]int{1, 2}:
		return 0x20
	case [2]int{1, 3}:
		return 0x80
	default:
		return 0
	}
}

func (m *staticMask) frame() Frame {
	cells := make([]Cell, len(m.roles))
	for index, role := range m.roles {
		if role == RoleReference {
			cells[index] = Cell{Rune: referenceGlyph, Role: role}
			continue
		}
		dots := m.dots[index]
		if dots == 0 {
			cells[index] = Cell{Rune: ' '}
			continue
		}
		cells[index] = Cell{Rune: rune(0x2800 + int(dots)), Role: role}
	}
	return Frame{Width: m.width, Height: m.height, Cells: cells}
}

func (m *staticMask) clone() staticMask {
	return staticMask{
		width:  m.width,
		height: m.height,
		dots:   append([]uint8(nil), m.dots...),
		roles:  append([]Role(nil), m.roles...),
	}
}

func clipSegment(x0, y0, x1, y1, maxX, maxY float64) (cx0, cy0, cx1, cy1, t0, t1 float64, ok bool) {
	dx := x1 - x0
	dy := y1 - y0
	t0, t1 = 0, 1
	if !clipTest(-dx, x0, &t0, &t1) {
		return 0, 0, 0, 0, 0, 0, false
	}
	if !clipTest(dx, maxX-x0, &t0, &t1) {
		return 0, 0, 0, 0, 0, 0, false
	}
	if !clipTest(-dy, y0, &t0, &t1) {
		return 0, 0, 0, 0, 0, 0, false
	}
	if !clipTest(dy, maxY-y0, &t0, &t1) {
		return 0, 0, 0, 0, 0, 0, false
	}
	cx0 = x0 + t0*dx
	cy0 = y0 + t0*dy
	cx1 = x0 + t1*dx
	cy1 = y0 + t1*dy
	return cx0, cy0, cx1, cy1, t0, t1, true
}

func clipTest(p, q float64, t0, t1 *float64) bool {
	if p == 0 {
		return q >= 0
	}
	r := q / p
	if p < 0 {
		if r > *t1 {
			return false
		}
		if r > *t0 {
			*t0 = r
		}
		return true
	}
	if r < *t0 {
		return false
	}
	if r < *t1 {
		*t1 = r
	}
	return true
}

func (m *staticMask) rasterizeClippedSegment(
	metrics rasterMetrics,
	x0, y0, x1, y1, arc float64,
	pattern dashPattern,
	roleAt func(x, y float64) Role,
) float64 {
	return rasterizeClippedSegmentWith(metrics, x0, y0, x1, y1, arc, pattern, roleAt,
		func(metrics rasterMetrics, x, y float64, role Role) {
			m.markGrid(metrics, x, y, role)
		})
}

func rasterizeClippedSegmentWith(
	metrics rasterMetrics,
	x0, y0, x1, y1, arc float64,
	pattern dashPattern,
	roleAt func(x, y float64) Role,
	mark func(metrics rasterMetrics, x, y float64, role Role),
) float64 {
	dx := x1 - x0
	dy := y1 - y0
	gridLen := math.Hypot(dx, dy)
	if gridLen == 0 || !finite(gridLen) {
		return 0
	}
	_, _, _, _, t0, t1, ok := clipSegment(x0, y0, x1, y1,
		float64(metrics.unitsX), float64(metrics.unitsY))
	if !ok {
		return gridLen
	}
	clippedLen := gridLen * (t1 - t0)
	if clippedLen <= 0 {
		return gridLen
	}
	steps := int(math.Ceil(clippedLen / rasterSampleStep))
	if steps < 1 {
		steps = 1
	}
	for i := 0; i <= steps; i++ {
		fraction := float64(i) / float64(steps)
		t := t0 + fraction*(t1-t0)
		if !pattern.active(arc + t*gridLen) {
			continue
		}
		x := x0 + t*dx
		y := y0 + t*dy
		mark(metrics, x, y, roleAt(x, y))
	}
	return gridLen
}
