package mapview

import (
	"errors"
	"math"
	"testing"

	"aerolatch/internal/geo"
	"aerolatch/internal/geodata"
)

const syntheticLand = `{
  "type": "FeatureCollection",
  "features": [
    {"type": "Feature", "geometry": {"type": "Polygon", "coordinates": [[[-0.5, -0.5], [0.5, -0.5], [0.5, 0.5], [-0.5, 0.5], [-0.5, -0.5]]]}},
    {"type": "Feature", "geometry": {"type": "Polygon", "coordinates": [[[1.5, -0.5], [2.5, -0.5], [2.5, 0.5], [1.5, 0.5], [1.5, -0.5]]]}}
  ]
}`

const syntheticBoundaries = `{
  "type": "FeatureCollection",
  "features": [
    {"type": "Feature", "geometry": {"type": "LineString", "coordinates": [[-2, 0], [2, 0]]}}
  ]
}`

func syntheticDataset(t *testing.T, land, boundaries string) *geodata.Dataset {
	t.Helper()
	asset, _, err := geodata.GenerateAsset([]byte(land), []byte(boundaries))
	if err != nil {
		t.Fatalf("GenerateAsset() error = %v", err)
	}
	dataset, err := geodata.Decode(asset)
	if err != nil {
		t.Fatalf("Decode() error = %v", err)
	}
	return dataset
}

func roleCounts(frame Frame) map[Role]int {
	counts := make(map[Role]int)
	for _, cell := range frame.Cells {
		counts[cell.Role]++
	}
	return counts
}

func TestRenderStaticEmbeddedMalmoRoles(t *testing.T) {
	frame, err := RenderStatic(StaticOptions{
		ReferenceLat: 55.6050,
		ReferenceLon: 13.0038,
		CoverageNM:   50,
		Viewport:     Viewport{120, 32},
	})
	if err != nil {
		t.Fatalf("RenderStatic() error = %v", err)
	}
	if frame.Width != 120 || frame.Height != 32 || len(frame.Cells) != 120*32 {
		t.Fatalf("frame size = (%d, %d, %d)", frame.Width, frame.Height, len(frame.Cells))
	}
	counts := roleCounts(frame)
	for _, role := range []Role{RoleCoastlineInside, RoleCoastlineOutside, RoleCoverageRing, RoleReference} {
		if counts[role] == 0 {
			t.Fatalf("missing role %d: %v", role, counts)
		}
	}
	if counts[RoleReference] != 1 {
		t.Fatalf("reference count = %d", counts[RoleReference])
	}
	center := frame.CellAt(60, 16)
	if center.Role != RoleReference || center.Rune != '@' {
		t.Fatalf("center cell = %+v, want reference marker", center)
	}
	for _, cell := range frame.Cells {
		if cell.Role == RoleReference {
			continue
		}
		if cell.Rune != ' ' && (cell.Rune < 0x2800 || cell.Rune > 0x28FF) {
			t.Fatalf("non-braille glyph in braille frame: %q", cell.Rune)
		}
	}
}

func TestRenderStaticSyntheticRolesAndLayers(t *testing.T) {
	dataset := syntheticDataset(t, syntheticLand, syntheticBoundaries)
	renderer := NewStaticRenderer(dataset, 8)
	base := StaticOptions{
		ReferenceLat: 0, ReferenceLon: 0, CoverageNM: 60,
		Viewport: Viewport{120, 32},
	}
	frame, err := renderer.Render(base)
	if err != nil {
		t.Fatalf("Render() error = %v", err)
	}
	counts := roleCounts(frame)
	for _, role := range []Role{
		RoleBoundaryOutside, RoleBoundaryInside,
		RoleCoastlineOutside, RoleCoastlineInside,
		RoleCoverageRing, RoleReference,
	} {
		if counts[role] == 0 {
			t.Fatalf("missing synthetic role %d: %v", role, counts)
		}
	}

	tests := []struct {
		name       string
		layers     LayerMask
		wantRoles  []Role
		rejectRole []Role
	}{
		{"coastlines only", LayerCoastlines, []Role{RoleCoastlineInside, RoleCoastlineOutside}, []Role{RoleBoundaryInside, RoleCoverageRing, RoleReference}},
		{"boundaries only", LayerBoundaries, []Role{RoleBoundaryInside, RoleBoundaryOutside}, []Role{RoleCoastlineInside, RoleCoverageRing, RoleReference}},
		{"ring only", LayerCoverageRing, []Role{RoleCoverageRing}, []Role{RoleCoastlineInside, RoleBoundaryInside, RoleReference}},
		{"reference only", LayerReference, []Role{RoleReference}, []Role{RoleCoastlineInside, RoleBoundaryInside, RoleCoverageRing}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			opts := base
			opts.Layers = tc.layers
			opts.CoverageNM = 50 + float64(len(tc.name))
			frame, err := renderer.Render(opts)
			if err != nil {
				t.Fatalf("Render() error = %v", err)
			}
			layers := roleCounts(frame)
			for _, role := range tc.wantRoles {
				if layers[role] == 0 {
					t.Fatalf("missing role %d: %v", role, layers)
				}
			}
			for _, role := range tc.rejectRole {
				if layers[role] != 0 {
					t.Fatalf("unexpected role %d: %v", role, layers)
				}
			}
		})
	}

	normalized, metrics, err := normalizeStaticOptions(base)
	if err != nil {
		t.Fatalf("normalizeStaticOptions() error = %v", err)
	}
	nilMask := renderStaticMask(nil, normalized, metrics)
	nilCounts := roleCounts(nilMask.frame())
	if nilCounts[RoleCoastlineInside] != 0 || nilCounts[RoleBoundaryInside] != 0 ||
		nilCounts[RoleCoverageRing] == 0 || nilCounts[RoleReference] != 1 {
		t.Fatalf("nil dataset mask roles = %v", nilCounts)
	}
}

func TestRenderStaticViewports(t *testing.T) {
	dataset := syntheticDataset(t, syntheticLand, syntheticBoundaries)
	renderer := NewStaticRenderer(dataset, 16)
	viewports := []Viewport{{120, 32}, {80, 24}, {60, 18}, {38, 14}, {15, 7}}
	for _, viewport := range viewports {
		frame, err := renderer.Render(StaticOptions{
			ReferenceLat: 0, ReferenceLon: 0, CoverageNM: 60,
			Viewport: viewport,
		})
		if err != nil {
			t.Fatalf("%v Render() error = %v", viewport, err)
		}
		if frame.Width != viewport.Width || frame.Height != viewport.Height {
			t.Fatalf("%v frame dims = %dx%d", viewport, frame.Width, frame.Height)
		}
		center := frame.CellAt(viewport.Width/2, viewport.Height/2)
		if center.Role != RoleReference || center.Rune != '@' {
			t.Fatalf("%v center = %+v", viewport, center)
		}
		counts := roleCounts(frame)
		if counts[RoleCoastlineInside] == 0 || counts[RoleCoverageRing] == 0 {
			t.Fatalf("%v missing base roles: %v", viewport, counts)
		}
	}
}

func TestNormalizeStaticOptionsErrorsAndDefaults(t *testing.T) {
	valid := StaticOptions{
		ReferenceLat: 55.6, ReferenceLon: 13.0, CoverageNM: 50,
		Viewport: Viewport{80, 24}, Layers: 0,
	}
	normalized, metrics, err := normalizeStaticOptions(valid)
	if err != nil {
		t.Fatalf("valid options error = %v", err)
	}
	if normalized.Layers != LayerAll || normalized.CellAspect != DefaultCellAspect ||
		normalized.Camera != FitCamera(valid.Viewport, valid.CoverageNM) {
		t.Fatalf("normalized options = %+v", normalized)
	}
	if metrics.unitsX != 160 || metrics.unitsY != 96 {
		t.Fatalf("metrics = %+v", metrics)
	}
	custom := valid
	custom.CellAspect = 2.4
	normalized, metrics, err = normalizeStaticOptions(custom)
	if err != nil {
		t.Fatalf("custom aspect options error = %v", err)
	}
	if normalized.Camera != fitCamera(valid.Viewport, valid.CoverageNM, 2.4) ||
		metrics.verticalRatio != 1.2 {
		t.Fatalf("custom aspect = %+v / %+v", normalized, metrics)
	}

	tests := []struct {
		name   string
		mutate func(*StaticOptions)
	}{
		{"invalid viewport", func(o *StaticOptions) { o.Viewport = Viewport{} }},
		{"invalid latitude", func(o *StaticOptions) { o.ReferenceLat = 91 }},
		{"invalid longitude", func(o *StaticOptions) { o.ReferenceLon = -181 }},
		{"nan reference", func(o *StaticOptions) { o.ReferenceLat = math.NaN() }},
		{"inf reference", func(o *StaticOptions) { o.ReferenceLon = math.Inf(1) }},
		{"zero coverage", func(o *StaticOptions) { o.CoverageNM = 0 }},
		{"negative coverage", func(o *StaticOptions) { o.CoverageNM = -5 }},
		{"nan coverage", func(o *StaticOptions) { o.CoverageNM = math.NaN() }},
		{"negative aspect", func(o *StaticOptions) { o.CellAspect = -1 }},
		{"nan aspect", func(o *StaticOptions) { o.CellAspect = math.NaN() }},
		{"unknown layer bits", func(o *StaticOptions) { o.Layers = LayerMask(1 << 7) }},
		{"invalid camera", func(o *StaticOptions) { o.Camera = Camera{Scale: -1} }},
		{"zero scale camera", func(o *StaticOptions) { o.Camera = Camera{CenterEastNM: 1} }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			opts := valid
			tc.mutate(&opts)
			if _, _, err := normalizeStaticOptions(opts); !errors.Is(err, ErrInvalidOptions) {
				t.Fatalf("normalizeStaticOptions() error = %v, want ErrInvalidOptions", err)
			}
			renderer := NewStaticRenderer(syntheticDataset(t, syntheticLand, syntheticBoundaries), 2)
			if _, err := renderer.Render(opts); !errors.Is(err, ErrInvalidOptions) {
				t.Fatalf("Render() error = %v, want ErrInvalidOptions", err)
			}
		})
	}
}

func TestRenderStaticHighLatitudeAndAntimeridian(t *testing.T) {
	cases := []struct {
		name                       string
		referenceLat, referenceLon float64
		coverageNM                 float64
	}{
		{"svalbard high latitude", 78.22, 15.63, 100},
		{"fiji antimeridian", -17.8, 179.5, 120},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			frame, err := RenderStatic(StaticOptions{
				ReferenceLat: tc.referenceLat,
				ReferenceLon: tc.referenceLon,
				CoverageNM:   tc.coverageNM,
				Viewport:     Viewport{120, 32},
			})
			if err != nil {
				t.Fatalf("RenderStatic() error = %v", err)
			}
			counts := roleCounts(frame)
			if counts[RoleCoastlineInside] == 0 || counts[RoleCoverageRing] == 0 || counts[RoleReference] != 1 {
				t.Fatalf("role counts = %v", counts)
			}
		})
	}
}

func TestRenderStaticAntipodalProjectionDoesNotConnect(t *testing.T) {
	const land = `{"type":"FeatureCollection","features":[]}`
	const boundary = `{"type":"FeatureCollection","features":[{"type":"Feature","geometry":{"type":"LineString","coordinates":[[0,0],[180,0],[0,0]]}}]}`
	dataset := syntheticDataset(t, land, boundary)
	frame, err := NewStaticRenderer(dataset, 4).Render(StaticOptions{
		ReferenceLat: 0, ReferenceLon: 0, CoverageNM: 12000,
		Viewport: Viewport{60, 18}, Layers: LayerBoundaries,
	})
	if err != nil {
		t.Fatalf("Render() error = %v", err)
	}
	counts := roleCounts(frame)
	if counts[RoleBoundaryInside] != 0 || counts[RoleBoundaryOutside] != 0 {
		t.Fatalf("antipodal invalid point produced boundary artifacts: %v", counts)
	}

	const crossing = `{"type":"FeatureCollection","features":[{"type":"Feature","geometry":{"type":"LineString","coordinates":[[179,0],[-179,0]]}}]}`
	crossingDataset := syntheticDataset(t, land, crossing)
	frame, err = NewStaticRenderer(crossingDataset, 4).Render(StaticOptions{
		ReferenceLat: 0, ReferenceLon: 0, CoverageNM: 12000,
		Viewport: Viewport{60, 18}, Layers: LayerBoundaries,
	})
	if err != nil {
		t.Fatalf("Render() crossing error = %v", err)
	}
	counts = roleCounts(frame)
	if counts[RoleBoundaryInside] != 0 || counts[RoleBoundaryOutside] != 0 {
		t.Fatalf("antimeridian crossing produced boundary artifacts: %v", counts)
	}
}

func TestRenderStaticNoSyntheticDatelineCoast(t *testing.T) {
	const crossingLand = `{
	  "type": "FeatureCollection",
	  "features": [{"type": "Feature", "geometry": {"type": "Polygon", "coordinates": [[[179, 0], [-179, 0], [-179, 1], [179, 1], [179, 0]]]}}]
	}`
	const noBoundary = `{"type":"FeatureCollection","features":[]}`
	dataset := syntheticDataset(t, crossingLand, noBoundary)
	opts := StaticOptions{
		ReferenceLat: 0, ReferenceLon: 179.5, CoverageNM: 120,
		Viewport: Viewport{120, 32}, Layers: LayerCoastlines,
	}
	frame, err := NewStaticRenderer(dataset, 4).Render(opts)
	if err != nil {
		t.Fatalf("Render() error = %v", err)
	}
	normalized, metrics, err := normalizeStaticOptions(opts)
	if err != nil {
		t.Fatalf("normalizeStaticOptions() error = %v", err)
	}
	east, north, ok := geo.ProjectAzimuthalEquidistant(0.5, 180, 0, 179.5)
	if !ok {
		t.Fatal("interior point projection failed")
	}
	x, y := metrics.gridFromProjected(Point{EastNM: east, NorthNM: north}, normalized.Camera)
	col, row, ok := metrics.cellFromGrid(x, y)
	if !ok {
		t.Fatal("interior point outside viewport")
	}
	cell := frame.CellAt(col, row)
	if cell.Role == RoleCoastlineInside || cell.Role == RoleCoastlineOutside {
		t.Fatalf("synthetic dateline coastline artifact at (%d,%d): %+v", col, row, cell)
	}
}

func TestRenderStaticZoomPanReferenceOffscreen(t *testing.T) {
	dataset := syntheticDataset(t, syntheticLand, syntheticBoundaries)
	camera := FitCamera(Viewport{80, 24}, 60).Pan(1000, 0)
	frame, err := NewStaticRenderer(dataset, 4).Render(StaticOptions{
		ReferenceLat: 0, ReferenceLon: 0, CoverageNM: 60,
		Viewport: Viewport{80, 24}, Camera: camera, Layers: LayerReference,
	})
	if err != nil {
		t.Fatalf("Render() error = %v", err)
	}
	if counts := roleCounts(frame); counts[RoleReference] != 0 {
		t.Fatalf("offscreen reference marker rendered: %v", counts)
	}
}
