package mapview

import (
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
			case RoleReference:
				style = "\x1b[1;7m"
			case RoleCoverageRing:
				style = "\x1b[1m"
			case RoleCoastlineOutside, RoleBoundaryOutside:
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
