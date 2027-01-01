// Package mapview renders the offline static geographic basemap. It is a pure
// renderer with no terminal UI, theme, network or dashboard dependencies.
package mapview

import "strings"

// Point is a planar position in nautical miles east and north of the
// projection origin.
type Point struct {
	EastNM  float64
	NorthNM float64
}

// Viewport is a terminal cell grid.
type Viewport struct {
	Width  int
	Height int
}

// Valid reports whether the viewport has positive dimensions.
func (v Viewport) Valid() bool {
	return v.Width > 0 && v.Height > 0
}

// Role is the semantic static layer of a rendered cell. The constant order is
// also the deterministic layer priority from lowest to highest.
type Role uint8

const (
	RoleNone Role = iota
	RoleBoundaryOutside
	RoleCoastlineOutside
	RoleBoundaryInside
	RoleCoastlineInside
	RoleCoverageRing
	RoleReference
	RoleTrackVector
	RoleCountryLabel
	RoleObservedFlightPath
	RoleReferenceRoute
	RoleRouteEndpoint
	RoleRouteLabel
	RoleAircraftRetained
	RoleAircraftCurrent
	RoleAircraftSelected
)

const referenceGlyph = '⊕'

// Priority reports the deterministic overlay priority of the role.
func (r Role) Priority() int {
	return int(r)
}

// Cell is one rendered terminal cell.
type Cell struct {
	Rune rune
	Role Role
}

// Frame is a rendered rectangle of terminal cells.
type Frame struct {
	Width  int
	Height int
	Cells  []Cell
}

// CellAt returns the cell at column and row. Out-of-range positions return the
// zero Cell.
func (f Frame) CellAt(col, row int) Cell {
	if col < 0 || col >= f.Width || row < 0 || row >= f.Height {
		return Cell{}
	}
	index := row*f.Width + col
	if index < 0 || index >= len(f.Cells) {
		return Cell{}
	}
	return f.Cells[index]
}

// String returns a plain monochrome text rendering of the frame.
func (f Frame) String() string {
	if f.Width <= 0 || f.Height <= 0 {
		return ""
	}
	var b strings.Builder
	b.Grow((f.Width + 1) * f.Height)
	for row := 0; row < f.Height; row++ {
		if row > 0 {
			b.WriteByte('\n')
		}
		for col := 0; col < f.Width; col++ {
			cell := f.CellAt(col, row)
			if cell.Rune == 0 {
				b.WriteByte(' ')
			} else {
				b.WriteRune(cell.Rune)
			}
		}
	}
	return b.String()
}

// LayerMask selects the static layers rendered into a frame.
type LayerMask uint8

const (
	LayerCoastlines LayerMask = 1 << iota
	LayerBoundaries
	LayerCoverageRing
	LayerReference
	LayerAll = LayerCoastlines | LayerBoundaries | LayerCoverageRing | LayerReference
)
