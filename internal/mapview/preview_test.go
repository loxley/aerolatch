package mapview

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type previewCase struct {
	name         string
	referenceLat float64
	referenceLon float64
	coverageNM   float64
	viewport     Viewport
}

func previewCases() []previewCase {
	malmoLat, malmoLon := 55.6050, 13.0038
	return []previewCase{
		{"malmo-25nm-braille-120x32", malmoLat, malmoLon, 25, Viewport{120, 32}},
		{"malmo-50nm-braille-120x32", malmoLat, malmoLon, 50, Viewport{120, 32}},
		{"malmo-100nm-braille-120x32", malmoLat, malmoLon, 100, Viewport{120, 32}},
		{"malmo-50nm-braille-80x24", malmoLat, malmoLon, 50, Viewport{80, 24}},
		{"malmo-50nm-braille-60x18", malmoLat, malmoLon, 50, Viewport{60, 18}},
		{"malmo-50nm-braille-38x14", malmoLat, malmoLon, 50, Viewport{38, 14}},
		{"europe-borders-150nm-braille-120x32", 52.5, 10.0, 150, Viewport{120, 32}},
		{"fiji-antimeridian-120nm-braille-120x32", -17.8, 179.5, 120, Viewport{120, 32}},
		{"svalbard-100nm-braille-120x32", 78.22, 15.63, 100, Viewport{120, 32}},
	}
}

func TestPreviewSnapshots(t *testing.T) {
	dir := os.Getenv("MAPVIEW_PREVIEW_DIR")
	if dir == "" {
		t.Skip("set MAPVIEW_PREVIEW_DIR to write preview snapshots")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create preview directory: %v", err)
	}
	for _, tc := range previewCases() {
		frame, err := RenderStatic(StaticOptions{
			ReferenceLat: tc.referenceLat,
			ReferenceLon: tc.referenceLon,
			CoverageNM:   tc.coverageNM,
			Viewport:     tc.viewport,
			Layers:       LayerAll,
		})
		if err != nil {
			t.Fatalf("%s: RenderStatic() error = %v", tc.name, err)
		}
		plain := frame.String() + "\n"
		if err := os.WriteFile(filepath.Join(dir, tc.name+".txt"), []byte(plain), 0o644); err != nil {
			t.Fatalf("%s: write txt: %v", tc.name, err)
		}
		ansi := monochromeANSI(frame)
		if err := os.WriteFile(filepath.Join(dir, tc.name+".ansi"), []byte(ansi), 0o644); err != nil {
			t.Fatalf("%s: write ansi: %v", tc.name, err)
		}
	}
}

func monochromeANSI(frame Frame) string {
	var b strings.Builder
	for row := 0; row < frame.Height; row++ {
		if row > 0 {
			b.WriteByte('\n')
		}
		for col := 0; col < frame.Width; col++ {
			cell := frame.CellAt(col, row)
			r := cell.Rune
			if r == 0 {
				r = ' '
			}
			style := ""
			switch cell.Role {
			case RoleReference, RoleAircraftSelected, RoleRouteEndpoint:
				style = "\x1b[1;7m"
			case RoleCoverageRing, RoleAircraftCurrent, RoleObservedFlightPath:
				style = "\x1b[1m"
			case RoleCoastlineOutside, RoleBoundaryOutside, RoleCountryLabel, RoleAircraftRetained, RoleReferenceRoute, RoleRouteLabel:
				style = "\x1b[2m"
			}
			if style == "" {
				b.WriteRune(r)
				continue
			}
			b.WriteString(style)
			b.WriteRune(r)
			b.WriteString("\x1b[0m")
		}
	}
	b.WriteByte('\n')
	return b.String()
}

type scenePreviewCase struct {
	name    string
	options SceneOptions
}

func malmoSceneAircraft() []Aircraft {
	return []Aircraft{
		{Hex: "45AC1", Label: "SAS123", Lat: 55.78, Lon: 13.30, Track: float64Ptr(95), Current: true, Selected: true},
		{Hex: "4CA2", Label: "BAW456", Lat: 55.45, Lon: 12.75, Track: float64Ptr(250), Current: true},
		{Hex: "4CA3", Label: "RYR789", Lat: 55.83, Lon: 12.80, Track: float64Ptr(180)},
		{Hex: "4CA4", Label: "OXY12", Lat: 55.42, Lon: 13.25, OnGround: true, Current: true},
	}
}

func denseSceneAircraft() []Aircraft {
	aircraft := make([]Aircraft, 0, 30)
	for i := 0; i < 30; i++ {
		lat := 55.605 + float64(i%6-3)*0.055
		lon := 13.004 + float64(i/6-2)*0.07
		item := Aircraft{
			Hex:      fmt.Sprintf("D%04d", i),
			Label:    fmt.Sprintf("DENSE%02d", i),
			Lat:      lat,
			Lon:      lon,
			Current:  i%3 != 0,
			OnGround: i%7 == 0,
			Selected: i == 5,
		}
		if i%2 == 0 && !item.OnGround {
			item.Track = float64Ptr(float64((i * 37) % 360))
		}
		aircraft = append(aircraft, item)
	}
	return aircraft
}

func scenePreviewCases() []scenePreviewCase {
	malmoLat, malmoLon := 55.6050, 13.0038
	malmo := func(coverage float64, viewport Viewport) SceneOptions {
		return SceneOptions{
			StaticOptions: StaticOptions{
				ReferenceLat: malmoLat, ReferenceLon: malmoLon,
				CoverageNM: coverage, Viewport: viewport, Layers: LayerAll,
			},
			Aircraft: malmoSceneAircraft(),
		}
	}
	return []scenePreviewCase{
		{"malmo-25nm-scene-braille-120x32", malmo(25, Viewport{120, 32})},
		{"malmo-50nm-scene-braille-120x32", malmo(50, Viewport{120, 32})},
		{"malmo-100nm-scene-braille-120x32", malmo(100, Viewport{120, 32})},
		{"malmo-50nm-scene-braille-80x24", malmo(50, Viewport{80, 24})},
		{"malmo-50nm-scene-braille-60x18", malmo(50, Viewport{60, 18})},
		{"malmo-50nm-scene-braille-38x14", malmo(50, Viewport{38, 14})},
		{"europe-150nm-scene-braille-120x32", SceneOptions{
			StaticOptions: StaticOptions{
				ReferenceLat: 52.5, ReferenceLon: 10.0, CoverageNM: 150,
				Viewport: Viewport{120, 32}, Layers: LayerAll,
			},
			Aircraft: []Aircraft{
				{Hex: "3C1", Label: "DLH123", Lat: 53.1, Lon: 10.9, Track: float64Ptr(70), Current: true, Selected: true},
				{Hex: "3C2", Label: "KLM45", Lat: 51.9, Lon: 9.2, Track: float64Ptr(210), Current: true},
				{Hex: "3C3", Label: "BAW9", Lat: 52.9, Lon: 8.9, Track: float64Ptr(300)},
			},
		}},
		{"fiji-antimeridian-120nm-scene-braille-120x32", SceneOptions{
			StaticOptions: StaticOptions{
				ReferenceLat: -17.8, ReferenceLon: 179.5, CoverageNM: 120,
				Viewport: Viewport{120, 32}, Layers: LayerAll,
			},
			Aircraft: []Aircraft{
				{Hex: "FJ1", Label: "FJI1", Lat: -17.3, Lon: 179.9, Track: float64Ptr(120), Current: true, Selected: true},
				{Hex: "FJ2", Label: "FJI2", Lat: -18.3, Lon: 179.1, Track: float64Ptr(300), Current: true},
			},
		}},
		{"svalbard-100nm-scene-braille-120x32", SceneOptions{
			StaticOptions: StaticOptions{
				ReferenceLat: 78.22, ReferenceLon: 15.63, CoverageNM: 100,
				Viewport: Viewport{120, 32}, Layers: LayerAll,
			},
			Aircraft: []Aircraft{
				{Hex: "SV1", Label: "SAS1", Lat: 78.8, Lon: 17.0, Track: float64Ptr(45), Current: true, Selected: true},
				{Hex: "SV2", Label: "NOR2", Lat: 77.6, Lon: 14.0, Track: float64Ptr(200), Current: true},
			},
		}},
		{"malmo-50nm-dense-aircraft-scene-braille-120x32", SceneOptions{
			StaticOptions: StaticOptions{
				ReferenceLat: malmoLat, ReferenceLon: malmoLon, CoverageNM: 50,
				Viewport: Viewport{120, 32}, Layers: LayerAll,
			},
			Aircraft: denseSceneAircraft(),
		}},
	}
}

func TestScenePreviewSnapshots(t *testing.T) {
	dir := os.Getenv("MAPVIEW_SCENE_PREVIEW_DIR")
	if dir == "" {
		t.Skip("set MAPVIEW_SCENE_PREVIEW_DIR to write scene preview snapshots")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create scene preview directory: %v", err)
	}
	for _, tc := range scenePreviewCases() {
		frame, err := RenderScene(tc.options)
		if err != nil {
			t.Fatalf("%s: RenderScene() error = %v", tc.name, err)
		}
		plain := frame.String() + "\n"
		if err := os.WriteFile(filepath.Join(dir, tc.name+".txt"), []byte(plain), 0o644); err != nil {
			t.Fatalf("%s: write txt: %v", tc.name, err)
		}
		ansi := monochromeANSI(frame)
		if err := os.WriteFile(filepath.Join(dir, tc.name+".ansi"), []byte(ansi), 0o644); err != nil {
			t.Fatalf("%s: write ansi: %v", tc.name, err)
		}
	}
}
