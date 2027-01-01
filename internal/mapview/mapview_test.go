package mapview

import "testing"

func TestRolePriorityAndLayerMask(t *testing.T) {
	roles := []Role{
		RoleNone, RoleBoundaryOutside, RoleCoastlineOutside,
		RoleBoundaryInside, RoleCoastlineInside, RoleCoverageRing, RoleReference,
	}
	for i, role := range roles {
		if got := role.Priority(); got != i {
			t.Fatalf("Role(%d).Priority() = %d", role, got)
		}
	}
	if LayerAll != LayerCoastlines|LayerBoundaries|LayerCoverageRing|LayerReference {
		t.Fatalf("LayerAll = %d", LayerAll)
	}
}

func TestFrameAccessAndString(t *testing.T) {
	if got := (Frame{}).String(); got != "" {
		t.Fatalf("empty Frame.String() = %q", got)
	}
	if got := (Frame{Width: -1, Height: 2}).String(); got != "" {
		t.Fatalf("negative Frame.String() = %q", got)
	}
	frame := Frame{
		Width: 3, Height: 2,
		Cells: []Cell{
			{Rune: rune(0x2801), Role: RoleCoastlineInside},
			{},
			{Rune: rune(0x28FF), Role: RoleBoundaryInside},
			{Rune: referenceGlyph, Role: RoleReference},
			{Rune: rune(0x2824), Role: RoleCoverageRing},
			{Rune: rune(0x2808), Role: RoleCoastlineOutside},
		},
	}
	want := string([]rune{0x2801, ' ', 0x28FF}) + "\n" + string([]rune{referenceGlyph, 0x2824, 0x2808})
	if got := frame.String(); got != want {
		t.Fatalf("Frame.String() = %q, want %q", got, want)
	}
	if got := frame.CellAt(2, 0); got.Rune != rune(0x28FF) {
		t.Fatalf("CellAt(2,0) = %+v", got)
	}
	if got := frame.CellAt(-1, 0); got != (Cell{}) {
		t.Fatalf("CellAt(-1,0) = %+v", got)
	}
	if got := frame.CellAt(3, 0); got != (Cell{}) {
		t.Fatalf("CellAt(3,0) = %+v", got)
	}
	if got := frame.CellAt(0, -1); got != (Cell{}) {
		t.Fatalf("CellAt(0,-1) = %+v", got)
	}
	if got := frame.CellAt(0, 2); got != (Cell{}) {
		t.Fatalf("CellAt(0,2) = %+v", got)
	}
	short := Frame{Width: 2, Height: 2, Cells: []Cell{{Rune: 'x'}}}
	if got := short.CellAt(1, 1); got != (Cell{}) {
		t.Fatalf("short Frame.CellAt = %+v", got)
	}
}
