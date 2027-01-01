package mapview

import (
	"errors"
	"fmt"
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
	if center.Role != RoleReference || center.Rune != referenceGlyph {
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
		if center.Role != RoleReference || center.Rune != referenceGlyph {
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

func TestSegmentApproachesAntipode(t *testing.T) {
	tests := []struct {
		name                   string
		originLat, originLon   float64
		lat0, lon0, lat1, lon1 float64
		want                   bool
	}{
		{"exact straddle", 0, 10, 0, -169.9, 0, -170.1, true},
		{"non-equatorial straddle", 40, 20, -39.9, -160, -40.1, -160, true},
		{"high-latitude straddle", -88.9, -90, 88.8, 90, 89.0, 90, true},
		{"near-antipode offset", 0, 10, 0.1, -169.9, 0.1, -170.1, true},
		{"near-antipode one degree offset", 0, 10, 1.0, -169.9, 1.0, -170.1, true},
		{"just outside discontinuity tolerance", 0, 0, 1.5, 179.99, 1.5, -179.99, false},
		{"through origin is legitimate", 0, 0, 0, -2, 0, 2, false},
		{"ordinary local segment", 55.605, 13.0038, 55.6, 13.1, 55.7, 13.2, false},
		{"degenerate point near antipode", 0, 0, 0.01, 180, 0.01, 180, true},
		{"degenerate point ordinary", 0, 0, 10, 10, 10, 10, false},
		{"antipodal endpoints", 0, 0, 0, 0, 0, 180, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			antipode := antipodeVector(tc.originLat, tc.originLon)
			if got := segmentApproachesAntipode(tc.lat0, tc.lon0, tc.lat1, tc.lon1, antipode); got != tc.want {
				t.Fatalf("segmentApproachesAntipode() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRenderStaticBreaksProjectionAntipodeStraddles(t *testing.T) {
	tests := []struct {
		name                   string
		referenceLat           float64
		referenceLon           float64
		lon0, lat0, lon1, lat1 float64
	}{
		{"reported equator straddle", 0, 10, -169.9, 0, -170.1, 0},
		{"non-antimeridian straddle", 40, 20, -160, -39.9, -160, -40.1},
		{"high-latitude straddle", -88.9, -90, 90, 88.8, 90, 89.0},
		{"near-antipode offset straddle", 0, 10, -169.9, 0.1, -170.1, 0.1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, ok := geo.ProjectAzimuthalEquidistant(tc.lat0, tc.lon0, tc.referenceLat, tc.referenceLon); !ok {
				t.Fatalf("first straddle endpoint should project validly")
			}
			if _, _, ok := geo.ProjectAzimuthalEquidistant(tc.lat1, tc.lon1, tc.referenceLat, tc.referenceLon); !ok {
				t.Fatalf("second straddle endpoint should project validly")
			}
			const land = `{"type":"FeatureCollection","features":[]}`
			boundary := fmt.Sprintf(
				`{"type":"FeatureCollection","features":[{"type":"Feature","geometry":{"type":"LineString","coordinates":[[%g,%g],[%g,%g]]}}]}`,
				tc.lon0, tc.lat0, tc.lon1, tc.lat1,
			)
			dataset := syntheticDataset(t, land, boundary)
			frame, err := NewStaticRenderer(dataset, 4).Render(StaticOptions{
				ReferenceLat: tc.referenceLat,
				ReferenceLon: tc.referenceLon,
				CoverageNM:   12000,
				Viewport:     Viewport{60, 18},
				Layers:       LayerBoundaries,
			})
			if err != nil {
				t.Fatalf("Render() error = %v", err)
			}
			counts := roleCounts(frame)
			if counts[RoleBoundaryInside] != 0 || counts[RoleBoundaryOutside] != 0 {
				t.Fatalf("straddling segment produced boundary chord: %v", counts)
			}
		})
	}
}

func TestRenderStaticPreservesLegitimateContinuousSegments(t *testing.T) {
	// A legitimate great-circle boundary through the origin must remain a
	// continuous line crossing both sides of the viewport center.
	dataset := syntheticDataset(t, `{"type":"FeatureCollection","features":[]}`, syntheticBoundaries)
	frame, err := NewStaticRenderer(dataset, 4).Render(StaticOptions{
		ReferenceLat: 0,
		ReferenceLon: 0,
		CoverageNM:   60,
		Viewport:     Viewport{120, 32},
		Layers:       LayerBoundaries,
	})
	if err != nil {
		t.Fatalf("Render() error = %v", err)
	}
	left, right := 0, 0
	for row := 0; row < frame.Height; row++ {
		for col := 0; col < frame.Width; col++ {
			cell := frame.CellAt(col, row)
			if cell.Role != RoleBoundaryInside && cell.Role != RoleBoundaryOutside {
				continue
			}
			if col < frame.Width/2 {
				left++
			} else {
				right++
			}
		}
	}
	if left == 0 || right == 0 {
		t.Fatalf("legitimate boundary was broken: left=%d right=%d", left, right)
	}

	// A legitimate boundary crossing the antimeridian is split by the generator
	// into true open fragments at +/-180 and must still render on both sides.
	const crossingBoundary = `{"type":"FeatureCollection","features":[{"type":"Feature","geometry":{"type":"LineString","coordinates":[[179,0],[-179,0]]}}]}`
	crossingDataset := syntheticDataset(t, `{"type":"FeatureCollection","features":[]}`, crossingBoundary)
	frame, err = NewStaticRenderer(crossingDataset, 4).Render(StaticOptions{
		ReferenceLat: 0,
		ReferenceLon: 179.5,
		CoverageNM:   150,
		Viewport:     Viewport{80, 24},
		Layers:       LayerBoundaries,
	})
	if err != nil {
		t.Fatalf("Render() antimeridian error = %v", err)
	}
	counts := roleCounts(frame)
	if counts[RoleBoundaryInside] == 0 {
		t.Fatalf("legitimate antimeridian boundary missing: %v", counts)
	}
}

func TestRenderStaticEmbeddedLegitimateFeaturesRemainIntact(t *testing.T) {
	tests := []struct {
		name                                      string
		lat, lon, coverage                        float64
		boundaryOutside, coastOutside             int
		boundaryInside, coastInside, ring, marker int
	}{
		{"malmo50", 55.6050, 13.0038, 50, 0, 317, 0, 171, 125, 1},
		{"europe150", 52.5, 10.0, 150, 166, 188, 21, 102, 125, 1},
		{"fiji120", -17.8, 179.5, 120, 0, 16, 0, 155, 125, 1},
		{"svalbard100", 78.22, 15.63, 100, 0, 73, 0, 292, 125, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			frame, err := RenderStatic(StaticOptions{
				ReferenceLat: tc.lat,
				ReferenceLon: tc.lon,
				CoverageNM:   tc.coverage,
				Viewport:     Viewport{120, 32},
			})
			if err != nil {
				t.Fatalf("RenderStatic() error = %v", err)
			}
			counts := roleCounts(frame)
			got := [7]int{
				counts[RoleNone], counts[RoleBoundaryOutside], counts[RoleCoastlineOutside],
				counts[RoleBoundaryInside], counts[RoleCoastlineInside], counts[RoleCoverageRing],
				counts[RoleReference],
			}
			want := [7]int{
				120*32 - tc.boundaryOutside - tc.coastOutside - tc.boundaryInside -
					tc.coastInside - tc.ring - tc.marker,
				tc.boundaryOutside, tc.coastOutside, tc.boundaryInside,
				tc.coastInside, tc.ring, tc.marker,
			}
			if got != want {
				t.Fatalf("role counts = %v, want %v", got, want)
			}
		})
	}
}

func TestSegmentMayTouchViewport(t *testing.T) {
	if segmentMayTouchViewport(math.NaN(), 0, 1, 1, 10, 10) {
		t.Fatal("NaN endpoint reported as touching viewport")
	}
	if segmentMayTouchViewport(0, 0, math.Inf(1), 1, 10, 10) {
		t.Fatal("infinite endpoint reported as touching viewport")
	}
	if segmentMayTouchViewport(-5, -5, -1, -1, 10, 10) {
		t.Fatal("offscreen segment reported as touching viewport")
	}
	if !segmentMayTouchViewport(-1, 2, 5, 4, 10, 10) {
		t.Fatal("viewport-crossing segment reported as offscreen")
	}
}
