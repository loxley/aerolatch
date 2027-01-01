package dashboard

import (
	"strings"

	"aerolatch/internal/mapview"

	"charm.land/lipgloss/v2"
)

// mapRoleStyle is the shared semantic style mapping for Braille map cells.
// Nearby Map retains its existing role mapping; Track Map adds route, endpoint
// and label roles on top of the same hierarchy and palette tokens.
func mapRoleStyle(p palette, role mapview.Role) lipgloss.Style {
	switch role {
	case mapview.RoleCoastlineInside:
		return p.defaultTone(toneNeutral, false)
	case mapview.RoleCoastlineOutside, mapview.RoleBoundaryOutside:
		return p.defaultTone(toneSubtle, false)
	case mapview.RoleBoundaryInside:
		return p.defaultTone(toneMuted, false)
	case mapview.RoleCoverageRing:
		return p.defaultTone(toneAccent, false)
	case mapview.RoleReference:
		return p.defaultTone(toneAccent, true)
	case mapview.RoleTrackVector:
		return p.defaultTone(toneGood, true)
	case mapview.RoleCountryLabel:
		return p.defaultTone(toneSubtle, false)
	case mapview.RoleObservedFlightPath:
		return p.defaultTone(toneGood, false)
	case mapview.RoleReferenceRoute:
		return p.defaultTone(toneAccent, false)
	case mapview.RoleRouteEndpoint:
		return p.defaultTone(toneAccent, true)
	case mapview.RoleRouteLabel:
		// Airport labels keep the semantic accent but regular weight so
		// aircraft markers and callsigns remain the boldest map elements.
		return p.defaultTone(toneAccent, false)
	case mapview.RoleAircraftRetained:
		return p.defaultTone(toneMuted, false)
	case mapview.RoleAircraftCurrent:
		return p.defaultTone(toneGood, true)
	case mapview.RoleAircraftSelected:
		return p.defaultTone(toneAccent, true)
	default:
		return p.defaultTone(toneNeutral, false)
	}
}

// renderMapFrame styles a rendered Braille frame into terminal rows using the
// shared role styles. Runs of the same role share one styled span, matching
// Nearby Map's existing output.
func renderMapFrame(p palette, frame mapview.Frame, width, height int) []string {
	if width <= 0 || height <= 0 || frame.Width <= 0 || frame.Height <= 0 {
		return nil
	}
	lines := make([]string, 0, height)
	for row := 0; row < height && row < frame.Height; row++ {
		var builder strings.Builder
		lastRole := mapview.Role(255)
		var run strings.Builder
		flush := func() {
			if run.Len() == 0 {
				return
			}
			builder.WriteString(mapRoleStyle(p, lastRole).Render(run.String()))
			run.Reset()
		}
		for col := 0; col < width && col < frame.Width; col++ {
			cell := frame.CellAt(col, row)
			glyph := cell.Rune
			if glyph == 0 {
				glyph = ' '
			}
			if cell.Role != lastRole {
				flush()
				lastRole = cell.Role
			}
			run.WriteRune(glyph)
		}
		flush()
		lines = append(lines, builder.String())
	}
	return lines
}
