package dashboard

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"aerolatch/internal/flight"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func richNearbySnapshot(now time.Time) flight.NearbySnapshot {
	fixA := now.Add(-2 * time.Second)
	fixB := now.Add(-4 * time.Second)
	fixC := now.Add(-1 * time.Second)
	fixD := now.Add(-8 * time.Second)
	return flight.NearbySnapshot{
		CheckedAt: now, Location: flight.Location{Name: "Stockholm", Region: "Stockholm County", Country: "Sweden", Latitude: 59.33, Longitude: 18.07, Source: "city"},
		RadiusNM: 25, Source: "ADSB.fi", Status: "visible", Excluded: 3,
		Aircraft: []flight.NearbyAircraft{
			{Aircraft: flight.Aircraft{Hex: "abc001", Callsign: "SAS123", Registration: "SE-ABC", Type: "A320", Latitude: ptr(59.34), Longitude: ptr(18.07), AltitudeFeet: ptr(8400.0), GroundSpeed: ptr(125.0), Track: ptr(0.0), PositionUpdated: &fixA, LastContact: &fixA}, DistanceNM: 0.6, BearingDegrees: 0, Direction: "N"},
			{Aircraft: flight.Aircraft{Hex: "abc002", Callsign: "NSZ4366", Registration: "SE-DEF", Type: "B38M", Latitude: ptr(59.35), Longitude: ptr(18.09), AltitudeFeet: ptr(12100.0), GroundSpeed: ptr(210.0), Track: ptr(45.0), PositionUpdated: &fixB, LastContact: &fixB}, DistanceNM: 1.8, BearingDegrees: 45, Direction: "NE"},
			{Aircraft: flight.Aircraft{Hex: "abc003", Callsign: "RYR9UJ", Registration: "EI-EFG", Type: "B738", Latitude: ptr(59.33), Longitude: ptr(18.12), OnGround: ptr(true), AltitudeFeet: ptr(0.0), GroundSpeed: ptr(18.0), Track: ptr(90.0), PositionUpdated: &fixC, LastContact: &fixC}, DistanceNM: 3.4, BearingDegrees: 90, Direction: "E"},
			{Aircraft: flight.Aircraft{Hex: "abc004", Callsign: "TEST123", Registration: "SE-GHI", Type: "A20N", Latitude: ptr(59.29), Longitude: ptr(18.07), PositionUpdated: &fixD, LastContact: &fixD}, DistanceNM: 5.2, BearingDegrees: 180, Direction: "S"},
		},
	}
}

func nearbyViewModel(s flight.NearbySnapshot, width, height int) nearbyModel {
	m := newNearbyModel(s, 10*time.Second)
	m = updateNearby(m, nearbyMsg(s))
	m = updateNearby(m, tea.WindowSizeMsg{Width: width, Height: height})
	return m
}

func assertNearbyFits(t *testing.T, view string, width, height int) []string {
	t.Helper()
	lines := strings.Split(view, "\n")
	if len(lines) > height {
		t.Fatalf("view height %d exceeds %d:\n%s", len(lines), height, view)
	}
	for _, line := range lines {
		if ansi.StringWidth(line) > width {
			t.Fatalf("view overflow (%d > %d): %q", ansi.StringWidth(line), width, line)
		}
	}
	return lines
}

func nearbyLineIndex(lines []string, parts ...string) int {
	for i, line := range lines {
		matched := true
		for _, part := range parts {
			if !strings.Contains(line, part) {
				matched = false
				break
			}
		}
		if matched {
			return i
		}
	}
	return -1
}

func nearbySurfaceBackgrounds(t *testing.T, p palette) (string, string) {
	t.Helper()
	_, normal := lineBackgrounds(t, p.surfaceTone(toneMuted, false).Render("X"))
	_, selected := lineBackgrounds(t, p.selectedSurfaceTone(toneMuted, false).Render("X"))
	if len(normal) != 1 || len(selected) != 1 || normal[0] == "" || selected[0] == "" {
		t.Fatal("missing surface background")
	}
	if normal[0] == selected[0] {
		t.Fatal("selected surface background is not distinct from normal surface")
	}
	return normal[0], selected[0]
}

func assertLineBackground(t *testing.T, rawLine, want string, width int) {
	t.Helper()
	_, bgs := lineBackgrounds(t, rawLine)
	if len(bgs) < 2 {
		t.Fatalf("line has too few cells: %q", rawLine)
	}
	end := min(len(bgs), 1+width)
	for i := 1; i < end; i++ {
		if bgs[i] != want {
			t.Fatalf("cell %d background = %q, want %q in %q", i, bgs[i], want, ansi.Strip(rawLine))
		}
	}
}

func TestNearbyWideMasterDetailLayout(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	for _, size := range []struct{ width, height int }{{110, 32}, {120, 32}} {
		t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
			s := richNearbySnapshot(now)
			m := nearbyViewModel(s, size.width, size.height)
			raw := m.View().Content
			lines := assertNearbyFits(t, ansi.Strip(raw), size.width, size.height)
			rawLines := strings.Split(raw, "\n")
			if want := m.styles.surfaceTone(toneAccent, true).Render("SAS123"); !strings.Contains(raw, want) {
				t.Fatalf("%dx%d wide preview selected callsign is not cyan accent", size.width, size.height)
			}

			selected := nearbyLineIndex(lines, "▸ SAS123")
			if selected < 0 {
				t.Fatalf("selected row glyph/identity missing:\n%s", ansi.Strip(raw))
			}
			if !strings.Contains(lines[selected], "A320 · SE-ABC · hex abc001") {
				t.Fatalf("selected primary row missing context: %q", lines[selected])
			}
			if selected+1 >= len(lines) || !strings.Contains(lines[selected+1], "0.6 nm · N 000° · 8,400 ft · 125 kt · fix 2s") {
				t.Fatalf("selected telemetry row missing:\n%s", ansi.Strip(raw))
			}
			normalBG, selectedBG := nearbySurfaceBackgrounds(t, m.styles)
			masterWidth := splitColumns(nearbyContentWidth(size.width), 2, 4)[0]
			assertLineBackground(t, rawLines[selected], selectedBG, masterWidth)
			assertLineBackground(t, rawLines[selected+1], selectedBG, masterWidth)
			unselected := nearbyLineIndex(lines, "NSZ4366", "B38M")
			if unselected < 0 || unselected+1 >= len(lines) || !strings.Contains(lines[unselected+1], "1.8 nm · NE 045° · 12,100 ft · 210 kt · fix 4s") {
				t.Fatalf("unselected two-line row missing:\n%s", ansi.Strip(raw))
			}
			assertLineBackground(t, rawLines[unselected], normalBG, masterWidth)
			assertLineBackground(t, rawLines[unselected+1], normalBG, masterWidth)
			for _, want := range []string{
				"SELECTED AIRCRAFT", "SAS123", "A320 · SE-ABC · hex abc001", "0.6 nm from centre",
				"ALTITUDE", "GROUND SPEED", "BEARING", "FIX AGE", "8,400 ft", "125 kt", "N 000°", "2s",
			} {
				if !strings.Contains(ansi.Strip(raw), want) {
					t.Errorf("wide preview missing %q:\n%s", want, ansi.Strip(raw))
				}
			}

			next := updateNearby(m, tea.KeyPressMsg{Code: tea.KeyDown})
			nextRaw := next.View().Content
			nextLines := assertNearbyFits(t, ansi.Strip(nextRaw), size.width, size.height)
			if nearbyLineIndex(nextLines, "▸ NSZ4366") < 0 || nearbyLineIndex(nextLines, "▸ SAS123") >= 0 {
				t.Fatalf("selection highlight did not move:\n%s", ansi.Strip(nextRaw))
			}
			width := nearbyContentWidth(size.width)
			widths := splitColumns(width, 2, 4)
			preview := ansi.Strip(strings.Join(next.detailedPreviewLines(widths[1], next.rows(), next.index(next.rows()), true), "\n"))
			for _, want := range []string{"NSZ4366", "12,100 ft", "210 kt", "NE 045°", "4s"} {
				if !strings.Contains(preview, want) {
					t.Errorf("preview did not update with %q:\n%s", want, preview)
				}
			}
			for _, old := range []string{"SAS123", "8,400 ft", "125 kt"} {
				if strings.Contains(preview, old) {
					t.Errorf("preview retained stale value %q:\n%s", old, preview)
				}
			}
		})
	}
}

func TestNearbyWidePreviewStatesAndLongValues(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	s := richNearbySnapshot(now)
	m := nearbyViewModel(s, 120, 32)
	m = updateNearby(m, tea.KeyPressMsg{Code: tea.KeyDown})
	m = updateNearby(m, tea.KeyPressMsg{Code: tea.KeyDown})
	view := ansi.Strip(m.View().Content)
	assertNearbyFits(t, view, 120, 32)
	for _, want := range []string{"▸ RYR9UJ", "GROUND", "18 kt", "E 090°", "surface report"} {
		if !strings.Contains(view, want) {
			t.Errorf("on-ground preview missing %q:\n%s", want, view)
		}
	}
	m = updateNearby(m, tea.KeyPressMsg{Code: tea.KeyDown})
	view = ansi.Strip(m.View().Content)
	assertNearbyFits(t, view, 120, 32)
	for _, want := range []string{"▸ TEST123", "ALTITUDE", "GROUND SPEED", "unavailable", "S 180°", "8s"} {
		if !strings.Contains(view, want) {
			t.Errorf("unavailable preview missing %q:\n%s", want, view)
		}
	}
	long := richNearbySnapshot(now)
	long.Aircraft[0].Callsign = "LONGIDENT123"
	long.Aircraft[0].AltitudeFeet = ptr(123456789.0)
	long.Aircraft[0].GroundSpeed = ptr(1234.56)
	long.Aircraft[0].Registration = "SE-LONG-REGISTRATION"
	m = nearbyViewModel(long, 110, 32)
	view = ansi.Strip(m.View().Content)
	assertNearbyFits(t, view, 110, 32)
	for _, want := range []string{"▸ LONGIDENT123", "123,456,789 ft", "1,235 kt", "SE-LONG-REGISTRATION"} {
		if !strings.Contains(view, want) {
			t.Errorf("long-value preview missing %q:\n%s", want, view)
		}
	}
}

func TestNearbySelectedSurfaceAdaptsTheme(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	for _, tc := range []struct{ name, hint string }{{"light", "0;15"}, {"dark", "15;0"}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("COLORFGBG", tc.hint)
			p := newPalette()
			normalBG, selectedBG := nearbySurfaceBackgrounds(t, p)
			m := newNearbyModel(richNearbySnapshot(now), 10*time.Second)
			m.styles = p
			m = updateNearby(m, nearbyMsg(richNearbySnapshot(now)))
			m = updateNearby(m, tea.WindowSizeMsg{Width: 120, Height: 32})
			raw := m.View().Content
			lines := strings.Split(ansi.Strip(raw), "\n")
			rawLines := strings.Split(raw, "\n")
			selected := nearbyLineIndex(lines, "▸ SAS123")
			unselected := nearbyLineIndex(lines, "NSZ4366", "B38M")
			if selected < 0 || unselected < 0 {
				t.Fatalf("rows missing:\n%s", ansi.Strip(raw))
			}
			masterWidth := splitColumns(nearbyContentWidth(120), 2, 4)[0]
			assertLineBackground(t, rawLines[selected], selectedBG, masterWidth)
			assertLineBackground(t, rawLines[unselected], normalBG, masterWidth)
			if selectedBG == normalBG {
				t.Fatal("theme did not provide a distinct selected surface")
			}
			if want := m.styles.surfaceTone(toneAccent, true).Render("SAS123"); !strings.Contains(raw, want) {
				t.Fatal("theme did not render wide preview callsign in accent cyan")
			}
		})
	}
}

func TestNearbyInlineFallback(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	for _, size := range []struct{ width, height int }{{80, 24}, {60, 24}} {
		t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
			s := richNearbySnapshot(now)
			m := nearbyViewModel(s, size.width, size.height)
			if got := m.layoutKind(); got != nearbyInline {
				t.Fatalf("layout = %v, want inline", got)
			}
			if page := m.pageSize(); page < len(s.Aircraft) {
				t.Fatalf("inline page size = %d, want all %d populated rows visible", page, len(s.Aircraft))
			}
			view := ansi.Strip(m.View().Content)
			lines := assertNearbyFits(t, view, size.width, size.height)
			preview := nearbyLineIndex(lines, "SELECTED AIRCRAFT")
			if preview < 0 {
				t.Fatalf("inline condensed preview rule missing:\n%s", view)
			}
			for _, row := range []struct{ callsign, context string }{
				{"SAS123", "A320 · SE-ABC · hex abc001"},
				{"NSZ4366", "B38M · SE-DEF · hex abc002"},
				{"RYR9UJ", "B738 · EI-EFG · hex abc003"},
				{"TEST123", "A20N · SE-GHI · hex abc004"},
			} {
				rowIndex := nearbyLineIndex(lines, "▸ "+row.callsign)
				if rowIndex < 0 {
					rowIndex = nearbyLineIndex(lines, "  "+row.callsign)
				}
				if rowIndex < 0 || rowIndex >= preview || !strings.Contains(lines[rowIndex], row.context) {
					t.Fatalf("inline visible row %s/%s missing or not before preview:\n%s", row.callsign, row.context, view)
				}
			}
			if !strings.Contains(view, "rows 1–4/4") {
				t.Errorf("inline list row range missing:\n%s", view)
			}
			for _, want := range []string{
				"SAS123 · A320 · SE-ABC · abc001",
				"ALT 8,400 ft · GS 125 kt",
				"0.6nm · N 000° · fix 2s",
			} {
				if !strings.Contains(view, want) {
					t.Errorf("inline condensed summary missing %q:\n%s", want, view)
				}
			}
			for _, forbidden := range []string{"ALTITUDE", "GROUND SPEED", "BEARING", "FIX AGE"} {
				if strings.Contains(view, forbidden) {
					t.Errorf("inline layout rendered large 2x2 preview card label %q:\n%s", forbidden, view)
				}
			}
		})
	}
}

func TestNearbyInlinePagingRowsRangeAt80x24(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	s := richNearbySnapshot(now)
	base := richNearbySnapshot(now)
	for i := 0; i < 4; i++ {
		row := base.Aircraft[0]
		row.Hex = fmt.Sprintf("%06x", 0xdef100+i)
		row.Callsign = fmt.Sprintf("PAGE%02d", i)
		row.DistanceNM = 10 + float64(i)
		row.Latitude = ptr(59.33 + float64(i)*0.01)
		s.Aircraft = append(s.Aircraft, row)
	}
	m := nearbyViewModel(s, 80, 24)
	page := m.pageSize()
	total := len(m.rows())
	if page < 4 || page >= total {
		t.Fatalf("80x24 inline page size = %d for %d rows, want 4..%d", page, total, total-1)
	}
	rowRange := func(first, last int) string {
		return fmt.Sprintf("rows %d–%d/%d", first, last, total)
	}
	assertRange := func(t *testing.T, m nearbyModel, first, last int) string {
		t.Helper()
		view := ansi.Strip(m.View().Content)
		assertNearbyFits(t, view, 80, 24)
		if want := rowRange(first, last); !strings.Contains(view, want) {
			t.Fatalf("80x24 inline row range missing %q:\n%s", want, view)
		}
		return view
	}

	view := assertRange(t, m, 1, page)
	if !strings.Contains(view, "▸ SAS123") {
		t.Fatalf("initial selection missing:\n%s", view)
	}
	m = updateNearby(m, tea.KeyPressMsg{Code: tea.KeyDown})
	view = assertRange(t, m, 1, page)
	if !strings.Contains(view, "▸ NSZ4366") {
		t.Fatalf("selection change did not update list:\n%s", view)
	}
	m = updateNearby(m, tea.KeyPressMsg{Code: tea.KeyPgDown})
	selectedIndex := m.index(m.rows())
	wantFirst := max(1, selectedIndex-page+2)
	wantLast := min(total, wantFirst+page-1)
	view = assertRange(t, m, wantFirst, wantLast)
	if !strings.Contains(view, "▸ "+m.rows()[selectedIndex].Callsign) {
		t.Fatalf("PgDown selected row not visible:\n%s", view)
	}
	m = updateNearby(m, tea.KeyPressMsg{Code: tea.KeyEnd})
	last := m.rows()[total-1]
	if m.selected != last.Hex {
		t.Fatalf("End selected %q, want %q", m.selected, last.Hex)
	}
	view = assertRange(t, m, total-page+1, total)
	if !strings.Contains(view, "▸ "+last.Callsign) {
		t.Fatalf("End selected row not visible:\n%s", view)
	}
	m = updateNearby(m, tea.KeyPressMsg{Code: tea.KeyHome})
	view = assertRange(t, m, 1, page)
	if !strings.Contains(view, "▸ SAS123") {
		t.Fatalf("Home did not restore first row:\n%s", view)
	}
}

func TestNearbyCompactFallbackStatesAndLongValues(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	for _, size := range []struct{ width, height int }{{60, 18}, {38, 14}} {
		t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
			s := richNearbySnapshot(now)
			m := nearbyViewModel(s, size.width, size.height)
			if got := m.layoutKind(); got != nearbyCompact {
				t.Fatalf("layout = %v, want compact", got)
			}
			lines := assertNearbyFits(t, ansi.Strip(m.View().Content), size.width, size.height)
			selected := nearbyLineIndex(lines, "▸ SAS123")
			if selected < 0 || strings.Contains(lines[selected], "…") {
				t.Fatalf("compact selected row missing or truncated: %q", lines[selected])
			}
			for _, want := range []string{"0.6nm", "8,400ft", "125kt", "2s"} {
				if !strings.Contains(lines[selected], want) {
					t.Errorf("compact row missing %q: %q", want, lines[selected])
				}
			}
			view := strings.Join(lines, "\n")
			for _, want := range []string{"SAS123 · A320 · SE-ABC · abc001", "ALT 8,400 ft · GS 125 kt", "0.6nm · N 000° · fix 2s"} {
				if !strings.Contains(view, want) {
					t.Errorf("compact preview missing %q:\n%s", want, view)
				}
			}

			m = updateNearby(m, tea.KeyPressMsg{Code: tea.KeyDown})
			m = updateNearby(m, tea.KeyPressMsg{Code: tea.KeyDown})
			view = ansi.Strip(m.View().Content)
			assertNearbyFits(t, view, size.width, size.height)
			for _, want := range []string{"▸ RYR9UJ", "GROUND", "18kt", "ALT GROUND · GS 18 kt", "E 090°"} {
				if !strings.Contains(view, want) {
					t.Errorf("compact on-ground state missing %q:\n%s", want, view)
				}
			}

			m = updateNearby(m, tea.KeyPressMsg{Code: tea.KeyDown})
			view = ansi.Strip(m.View().Content)
			assertNearbyFits(t, view, size.width, size.height)
			for _, want := range []string{"▸ TEST123", "ALT unavailable · GS unavailable", "fix 8s"} {
				if !strings.Contains(view, want) {
					t.Errorf("compact unavailable state missing %q:\n%s", want, view)
				}
			}

			long := richNearbySnapshot(now)
			long.Aircraft[0].Callsign = "LONGIDENT123"
			long.Aircraft[0].AltitudeFeet = ptr(123456789.0)
			long.Aircraft[0].GroundSpeed = ptr(1234.56)
			m = nearbyViewModel(long, size.width, size.height)
			view = ansi.Strip(m.View().Content)
			assertNearbyFits(t, view, size.width, size.height)
			if !strings.Contains(view, "LONGIDENT123") || !strings.Contains(view, "123,456,789 ft") || !strings.Contains(view, "1,235 kt") {
				t.Errorf("compact long values missing or overflowed:\n%s", view)
			}
		})
	}
}

func TestNearbyResizePromptAndSupportedMinimum(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	s := richNearbySnapshot(now)
	for _, size := range []struct{ width, height int }{{37, 14}, {38, 13}} {
		m := nearbyViewModel(s, size.width, size.height)
		view := ansi.Strip(m.View().Content)
		assertNearbyFits(t, view, size.width, size.height)
		if !strings.Contains(view, "Resize terminal to at least 38×14.") || !strings.Contains(view, "AEROLATCH / NEARBY") {
			t.Errorf("resize prompt missing at %dx%d:\n%s", size.width, size.height, view)
		}
	}
	narrow := nearbyViewModel(s, 30, 10)
	view := ansi.Strip(narrow.View().Content)
	assertNearbyFits(t, view, 30, 10)
	if !strings.Contains(view, "AEROLATCH / NEARBY") || !strings.Contains(view, "Resize terminal") || strings.Contains(view, "SAS123") {
		t.Errorf("narrow 30x10 prompt incorrect:\n%s", view)
	}
	m := nearbyViewModel(s, 38, 14)
	view = ansi.Strip(m.View().Content)
	assertNearbyFits(t, view, 38, 14)
	if strings.Contains(view, "Resize terminal") || !strings.Contains(view, "▸ SAS123") || !strings.Contains(view, "ALT 8,400 ft · GS 125 kt") {
		t.Errorf("supported 38x14 compact fallback incorrect:\n%s", view)
	}
}

func TestNearbyHelpAttributionAndGNSSAcrossLayouts(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	makeSnapshot := func() flight.NearbySnapshot {
		s := richNearbySnapshot(now)
		s.Interference = &flight.InterferenceAssessment{
			State: flight.InterferencePossible, Reason: "Sustained drops overlapped across at least three aircraft.",
			Observed: 6, Eligible: 5, Comparable: 4, Degraded: 4, Cluster: 3,
			WindowFrom: now.Add(-2 * time.Minute), WindowTo: now,
			Evidence: []flight.InterferenceEvidence{
				{Hex: "abc001", InCluster: true, Changes: []flight.InterferenceChange{{Field: "nac_p", Baseline: 11, Current: 8}}},
				{Hex: "abc002", InCluster: true, Changes: []flight.InterferenceChange{{Field: "nic", Baseline: 8, Current: 5}}},
				{Hex: "abc003", InCluster: true, Changes: []flight.InterferenceChange{{Field: "rc_m", Baseline: 186, Current: 500}}},
			},
		}
		return s
	}
	for _, size := range []struct{ width, height int }{{120, 32}, {80, 24}, {60, 24}, {60, 18}, {38, 14}} {
		t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
			m := nearbyViewModel(makeSnapshot(), size.width, size.height)
			view := ansi.Strip(m.View().Content)
			assertNearbyFits(t, view, size.width, size.height)
			for _, want := range []string{"AEROLATCH / NEARBY", "Stockholm", "Radius: 25 nm", "4 FRESH", "ADSB.fi · fetched", "GNSS", "open-meteo.com", "Quit"} {
				if !strings.Contains(view, want) {
					t.Errorf("primary view missing %q:\n%s", want, view)
				}
			}
			if strings.Contains(view, "FRESH AIRCRAFT") {
				t.Errorf("provider line retained redundant fresh count:\n%s", view)
			}
			if !strings.Contains(view, "geonames.org") && !strings.Contains(view, "GeoNames") {
				t.Errorf("primary view missing GeoNames attribution:\n%s", view)
			}
			help := ansi.Strip(updateNearby(m, tea.KeyPressMsg{Code: '?', Text: "?"}).View().Content)
			assertNearbyFits(t, help, size.width, size.height)
			for _, want := range []string{"NEARBY HELP", "abc001", "open-meteo.com", "adsb.lol", "Quit"} {
				if !strings.Contains(help, want) {
					t.Errorf("help missing %q:\n%s", want, help)
				}
			}
		})
	}
}

func TestNearbySelectionLostAndRetainedVisualState(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	s := richNearbySnapshot(now)
	m := nearbyViewModel(s, 110, 32)
	retained := s
	retained.Status, retained.Error = "retrying", "rate limited"
	retained.LastObserved, retained.Aircraft = s.Aircraft, nil
	m = updateNearby(m, nearbyMsg(retained))
	view := ansi.Strip(m.View().Content)
	assertNearbyFits(t, view, 110, 32)
	for _, want := range []string{"NOT CURRENT", "Retained observations are not selectable", "SAS123", "NSZ4366"} {
		if !strings.Contains(view, want) {
			t.Errorf("retained view missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "▸") {
		t.Errorf("retained observations showed active selection glyph:\n%s", view)
	}
	m = updateNearby(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.picked != "" {
		t.Fatal("retained observation selected for detail")
	}

	fresh := richNearbySnapshot(now)
	fresh.Aircraft = fresh.Aircraft[1:]
	m = updateNearby(m, nearbyMsg(fresh))
	view = ansi.Strip(m.View().Content)
	assertNearbyFits(t, view, 110, 32)
	if !strings.Contains(view, "Selected aircraft left the fresh list") || strings.Contains(view, "▸") {
		t.Errorf("selection-lost view incorrect:\n%s", view)
	}
	m = updateNearby(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.picked != "" {
		t.Fatal("selection lost allowed Enter to pick another aircraft")
	}
}

func TestNearbyPagingBoundsAndScrolling(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	s := richNearbySnapshot(now)
	base := richNearbySnapshot(now)
	for i := 0; i < 10; i++ {
		row := base.Aircraft[0]
		row.Hex = fmt.Sprintf("%06x", 0xdef000+i)
		row.Callsign = fmt.Sprintf("PAGE%02d", i)
		row.DistanceNM = 10 + float64(i)
		row.Latitude = ptr(59.33 + float64(i)*0.01)
		s.Aircraft = append(s.Aircraft, row)
	}
	m := nearbyViewModel(s, 110, 32)
	page := m.pageSize()
	if page < 2 || page >= len(m.rows()) {
		t.Fatalf("page size = %d for %d rows", page, len(m.rows()))
	}
	m = updateNearby(m, tea.KeyPressMsg{Code: tea.KeyEnd})
	last := m.rows()[len(m.rows())-1]
	if m.selected != last.Hex {
		t.Fatalf("End selected %q, want %q", m.selected, last.Hex)
	}
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "▸ "+last.Callsign) {
		t.Fatalf("End did not scroll selected row into view:\n%s", view)
	}
	m = updateNearby(m, tea.KeyPressMsg{Code: tea.KeyPgDown})
	if m.selected != last.Hex {
		t.Fatal("PgDown moved past the final row")
	}
	m = updateNearby(m, tea.KeyPressMsg{Code: tea.KeyHome})
	if m.selected != m.rows()[0].Hex {
		t.Fatal("Home did not select the first row")
	}
	m = updateNearby(m, tea.KeyPressMsg{Code: tea.KeyUp})
	if m.selected != m.rows()[0].Hex {
		t.Fatal("Up moved before the first row")
	}
	m = updateNearby(m, tea.KeyPressMsg{Code: tea.KeyPgDown})
	if want := m.rows()[min(len(m.rows())-1, page)].Hex; m.selected != want {
		t.Fatalf("PgDown selected %q, want %q", m.selected, want)
	}
}

// Opt-in fixture for deterministic populated nearby PTY screenshots.
func TestNearbyRichTerminalHelper(t *testing.T) {
	if os.Getenv("AEROLATCH_TUI_TEST") != "nearby-rich" {
		t.Skip("PTY screenshot helper")
	}
	theme, err := ResolveTheme(os.Getenv("AEROLATCH_THEME"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	scan := func(ctx context.Context, emit func(flight.NearbySnapshot) error) error {
		if err := emit(richNearbySnapshot(time.Now().UTC())); err != nil {
			return err
		}
		<-ctx.Done()
		return ctx.Err()
	}
	track := func(ctx context.Context, selection flight.Selection, emit func(flight.Snapshot) error) error {
		s := fixture(time.Now().UTC())
		s.Query = selection.Aircraft.Hex
		if err := emit(s); err != nil {
			return err
		}
		<-ctx.Done()
		return ctx.Err()
	}
	if err := BrowseWithOptions(ctx, os.Stdin, os.Stdout, richNearbySnapshot(time.Now().UTC()), 10*time.Second, scan, track, BrowseOptions{Theme: theme}); err != nil {
		t.Fatal(err)
	}
	fmt.Fprintln(os.Stdout, "NEARBY_RICH_OK")
}

func TestNearbyProviderLineOmitsFreshCountAndKeepsStates(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	t.Run("active", func(t *testing.T) {
		m := nearbyViewModel(richNearbySnapshot(now), 120, 32)
		view := ansi.Strip(m.View().Content)
		if !strings.Contains(view, "ADSB.fi · fetched 0s ago") ||
			!strings.Contains(view, "● 4 FRESH") ||
			strings.Contains(view, "FRESH AIRCRAFT") {
			t.Fatalf("active provider/status line incorrect:\n%s", view)
		}
	})
	t.Run("loading", func(t *testing.T) {
		m := newNearbyModel(richNearbySnapshot(now), 10*time.Second)
		m = updateNearby(m, tea.WindowSizeMsg{Width: 80, Height: 24})
		view := ansi.Strip(m.View().Content)
		assertNearbyFits(t, view, 80, 24)
		if !strings.Contains(view, "ADSB.fi · CONNECTING · fetched waiting") ||
			!strings.Contains(view, "● CONNECTING") ||
			strings.Contains(view, "FRESH AIRCRAFT") {
			t.Fatalf("loading provider/status line incorrect:\n%s", view)
		}
	})
	t.Run("error and retry", func(t *testing.T) {
		s := richNearbySnapshot(now)
		s.Status, s.Error = "retrying", "rate limited"
		s.RetryAt = ptr(now.Add(5 * time.Second))
		s.LastObserved, s.Aircraft = s.Aircraft, nil
		m := nearbyViewModel(s, 80, 24)
		view := ansi.Strip(m.View().Content)
		assertNearbyFits(t, view, 80, 24)
		for _, want := range []string{"ADSB.fi · RETRYING / NOT CURRENT · fetched 0s ago", "▲ NOT CURRENT", "rate limited", "retry "} {
			if !strings.Contains(view, want) {
				t.Errorf("error/retry view missing %q:\n%s", want, view)
			}
		}
		if strings.Contains(view, "FRESH AIRCRAFT") {
			t.Errorf("error provider line retained fresh count:\n%s", view)
		}
	})
	t.Run("stopped", func(t *testing.T) {
		m := nearbyViewModel(richNearbySnapshot(now), 80, 24)
		m = updateNearby(m, doneMsg{})
		view := ansi.Strip(m.View().Content)
		assertNearbyFits(t, view, 80, 24)
		if !strings.Contains(view, "ADSB.fi · STOPPED · fetched 0s ago") || !strings.Contains(view, "■ STOPPED") || strings.Contains(view, "FRESH AIRCRAFT") {
			t.Fatalf("stopped provider/status line incorrect:\n%s", view)
		}
	})
}

func TestNearbyStoppedWithErrorConsistencyAcrossLayouts(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	for _, size := range []struct{ width, height int }{{120, 32}, {80, 24}, {38, 14}} {
		t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
			s := richNearbySnapshot(now)
			s.Status, s.Error = "retrying", "rate limited"
			s.RetryAt = ptr(now.Add(5 * time.Second))
			s.LastObserved, s.Aircraft = s.Aircraft, nil
			m := nearbyViewModel(s, size.width, size.height)
			m = updateNearby(m, doneMsg{err: errors.New("poll stopped")})
			if !m.finished || m.nearbyState() != "STOPPED" {
				t.Fatalf("finished/state = %v/%q, want stopped", m.finished, m.nearbyState())
			}
			view := ansi.Strip(m.View().Content)
			assertNearbyFits(t, view, size.width, size.height)
			for _, want := range []string{
				"■ STOPPED",
				"ADSB.fi · STOPPED · fetched 0s ago",
				"STOPPED · NOT CURRENT",
				"rate limited",
				"Retained",
				"SAS123",
			} {
				if !strings.Contains(view, want) {
					t.Errorf("stopped error view missing %q:\n%s", want, view)
				}
			}
			if !strings.Contains(strings.ToLower(view), "not selectable") {
				t.Errorf("stopped error view lost non-selectable retained wording:\n%s", view)
			}
			for _, forbidden := range []string{"RETRYING", "retry ", "▸"} {
				if strings.Contains(view, forbidden) {
					t.Errorf("stopped error view retained misleading %q:\n%s", forbidden, view)
				}
			}
			entered := updateNearby(m, tea.KeyPressMsg{Code: tea.KeyEnter})
			if entered.picked != "" {
				t.Fatal("stopped error session entered detail from retained observation")
			}
		})
	}
	t.Run("fresh snapshot then done error", func(t *testing.T) {
		s := richNearbySnapshot(now)
		m := nearbyViewModel(s, 80, 24)
		m = updateNearby(m, doneMsg{err: errors.New("poll stopped")})
		view := ansi.Strip(m.View().Content)
		assertNearbyFits(t, view, 80, 24)
		for _, want := range []string{"■ STOPPED", "ADSB.fi · STOPPED · fetched 0s ago", "STOPPED · NOT CURRENT", "poll stopped", "No current observations retained"} {
			if !strings.Contains(view, want) {
				t.Errorf("fresh-error stopped view missing %q:\n%s", want, view)
			}
		}
		if strings.Contains(view, "RETRYING") || strings.Contains(view, "▸") {
			t.Errorf("fresh-error stopped view was inconsistent:\n%s", view)
		}
	})
}

func TestNearbyStoppedWithoutErrorConsistencyAcrossLayouts(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	for _, size := range []struct{ width, height int }{{120, 32}, {80, 24}, {38, 14}} {
		t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
			s := richNearbySnapshot(now)
			m := nearbyViewModel(s, size.width, size.height)
			m = updateNearby(m, doneMsg{})
			view := ansi.Strip(m.View().Content)
			assertNearbyFits(t, view, size.width, size.height)
			for _, want := range []string{"■ STOPPED", "ADSB.fi · STOPPED · fetched 0s ago", "STOPPED ·", "rows 1–", "/4", "▸ SAS123"} {
				if !strings.Contains(view, want) {
					t.Errorf("stopped view missing %q:\n%s", want, view)
				}
			}
			for _, forbidden := range []string{"RETRYING", "NOT CURRENT"} {
				if strings.Contains(view, forbidden) {
					t.Errorf("clean stopped view contained %q:\n%s", forbidden, view)
				}
			}
			if entered := updateNearby(m, tea.KeyPressMsg{Code: tea.KeyEnter}); entered.picked != "" {
				t.Fatal("stopped session entered detail")
			}

			empty := richNearbySnapshot(now)
			empty.Aircraft = nil
			m = nearbyViewModel(empty, size.width, size.height)
			m = updateNearby(m, doneMsg{})
			view = ansi.Strip(m.View().Content)
			assertNearbyFits(t, view, size.width, size.height)
			for _, want := range []string{"■ STOPPED", "ADSB.fi · STOPPED · fetched 0s ago", "STOPPED ·", "No fresh positions in radius"} {
				if !strings.Contains(view, want) {
					t.Errorf("empty stopped view missing %q:\n%s", want, view)
				}
			}
			if strings.Contains(view, "RETRYING") || strings.Contains(view, "Waiting for aircraft") {
				t.Errorf("empty stopped view presented ongoing state:\n%s", view)
			}
		})
	}
}

func TestNearbyNarrowProviderFallbackStatuses(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	assertProvider := func(t *testing.T, name string, m nearbyModel, wants ...string) string {
		t.Helper()
		source := m.nearbySourceLine(36)
		if ansi.StringWidth(source) > 36 || strings.Contains(source, "…") {
			t.Fatalf("%s provider line is unsafe at 36 columns: %q", name, source)
		}
		for _, want := range wants {
			if !strings.Contains(source, want) {
				t.Fatalf("%s provider line %q missing %q", name, source, want)
			}
		}
		view := ansi.Strip(m.View().Content)
		assertNearbyFits(t, view, 38, 14)
		for _, line := range strings.Split(view, "\n") {
			if strings.TrimSpace(line) == source {
				if strings.Contains(line, "…") {
					t.Fatalf("%s rendered provider line was ellipsized: %q", name, line)
				}
				return source
			}
		}
		t.Fatalf("%s provider line %q not found in view:\n%s", name, source, view)
		return ""
	}

	retained := richNearbySnapshot(now)
	retained.Status, retained.Error = "retrying", "rate limited"
	retained.RetryAt = ptr(now.Add(5 * time.Second))
	retained.LastObserved, retained.Aircraft = retained.Aircraft, nil
	m := nearbyViewModel(retained, 38, 14)
	assertProvider(t, "retrying/error", m, "ADSB.fi", "NOT CURRENT", "fetched", "0s")
	if !strings.Contains(ansi.Strip(m.View().Content), "▲ NOT CURRENT: rate limited") {
		t.Fatalf("narrow error line lost NOT CURRENT/reason:\n%s", ansi.Strip(m.View().Content))
	}
	stoppedWithError := updateNearby(m, doneMsg{err: errors.New("poll stopped")})
	assertProvider(t, "stopped error", stoppedWithError, "ADSB.fi", "STOPPED", "fetched", "0s", "ago")
	if strings.Contains(ansi.Strip(stoppedWithError.View().Content), "RETRYING") {
		t.Fatalf("narrow stopped error view kept RETRYING wording:\n%s", ansi.Strip(stoppedWithError.View().Content))
	}

	connecting := newNearbyModel(richNearbySnapshot(now), 10*time.Second)
	connecting = updateNearby(connecting, tea.WindowSizeMsg{Width: 38, Height: 14})
	assertProvider(t, "connecting", connecting, "ADSB.fi", "CONNECTING", "waiting")

	stopped := nearbyViewModel(richNearbySnapshot(now), 38, 14)
	stopped = updateNearby(stopped, doneMsg{})
	assertProvider(t, "stopped", stopped, "ADSB.fi", "STOPPED", "fetched", "0s", "ago")
}

func TestNearbyLoadingEmptyAndRetainedStatesAcrossLayouts(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	base := richNearbySnapshot(now)
	for _, size := range []struct{ width, height int }{{120, 32}, {80, 24}, {38, 14}} {
		t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
			m := newNearbyModel(base, 10*time.Second)
			m = updateNearby(m, tea.WindowSizeMsg{Width: size.width, Height: size.height})
			view := ansi.Strip(m.View().Content)
			assertNearbyFits(t, view, size.width, size.height)
			for _, want := range []string{"AEROLATCH / NEARBY", "CONNECTING", "Waiting for aircraft", "open-meteo.com", "Quit"} {
				if !strings.Contains(view, want) {
					t.Errorf("loading view missing %q:\n%s", want, view)
				}
			}

			empty := base
			empty.Aircraft = nil
			empty.Excluded = 0
			m = nearbyViewModel(empty, size.width, size.height)
			view = ansi.Strip(m.View().Content)
			assertNearbyFits(t, view, size.width, size.height)
			for _, want := range []string{"0 FRESH", "No fresh positions in radius", "open-meteo.com", "Quit"} {
				if !strings.Contains(view, want) {
					t.Errorf("empty view missing %q:\n%s", want, view)
				}
			}

			retained := base
			retained.Aircraft = nil
			retained.LastObserved = base.Aircraft
			retained.Status, retained.Error = "retrying", "rate limited"
			m = nearbyViewModel(retained, size.width, size.height)
			view = ansi.Strip(m.View().Content)
			assertNearbyFits(t, view, size.width, size.height)
			for _, want := range []string{"NOT CURRENT", "rate limited", "SAS123", "open-meteo.com", "Quit"} {
				if !strings.Contains(view, want) {
					t.Errorf("retained view missing %q:\n%s", want, view)
				}
			}
			if strings.Contains(view, "▸") {
				t.Errorf("retained view presented a selectable row:\n%s", view)
			}
			m = updateNearby(m, tea.KeyPressMsg{Code: tea.KeyEnter})
			if m.picked != "" {
				t.Fatal("retained observation was selected for detail")
			}
		})
	}
}

func TestNearbyReplayControlsAcrossLayouts(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	for _, size := range []struct{ width, height int }{{120, 32}, {80, 24}, {38, 14}} {
		t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
			m := nearbyViewModel(richNearbySnapshot(now), size.width, size.height)
			m.detailDisabled = true
			view := ansi.Strip(m.View().Content)
			assertNearbyFits(t, view, size.width, size.height)
			if !strings.Contains(strings.ToLower(view), "replay") && !strings.Contains(view, "unavailable") {
				t.Errorf("replay footer lacks disabled detail explanation:\n%s", view)
			}
			m = updateNearby(m, tea.KeyPressMsg{Code: tea.KeyEnter})
			if m.picked != "" {
				t.Fatal("replay entered detail")
			}
			help := ansi.Strip(updateNearby(m, tea.KeyPressMsg{Code: '?', Text: "?"}).View().Content)
			assertNearbyFits(t, help, size.width, size.height)
			if !strings.Contains(help, "Enter unavailable in replay") {
				t.Errorf("replay help lacks explanation:\n%s", help)
			}
		})
	}
}

func TestNearbyHeaderBadgesRightAlignAcrossStatesAndSizes(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	states := []struct {
		name  string
		badge string
		build func() nearbyModel
	}{
		{
			name: "fresh", badge: "● 4 FRESH",
			build: func() nearbyModel {
				m := newNearbyModel(richNearbySnapshot(now), 10*time.Second)
				return updateNearby(m, nearbyMsg(richNearbySnapshot(now)))
			},
		},
		{
			name: "connecting", badge: "● CONNECTING",
			build: func() nearbyModel {
				return newNearbyModel(richNearbySnapshot(now), 10*time.Second)
			},
		},
		{
			name: "error", badge: "▲ NOT CURRENT",
			build: func() nearbyModel {
				s := richNearbySnapshot(now)
				s.Status, s.Error = "retrying", "rate limited"
				s.LastObserved, s.Aircraft = s.Aircraft, nil
				m := newNearbyModel(s, 10*time.Second)
				return updateNearby(m, nearbyMsg(s))
			},
		},
		{
			name: "stopped", badge: "■ STOPPED",
			build: func() nearbyModel {
				m := newNearbyModel(richNearbySnapshot(now), 10*time.Second)
				m = updateNearby(m, nearbyMsg(richNearbySnapshot(now)))
				return updateNearby(m, doneMsg{})
			},
		},
		{
			name: "zero fresh", badge: "▲ 0 FRESH",
			build: func() nearbyModel {
				s := richNearbySnapshot(now)
				s.Aircraft = nil
				m := newNearbyModel(s, 10*time.Second)
				return updateNearby(m, nearbyMsg(s))
			},
		},
	}
	for _, size := range []struct{ width, height int }{{38, 14}, {60, 18}, {80, 24}, {120, 32}} {
		for _, state := range states {
			t.Run(fmt.Sprintf("%s/%dx%d", state.name, size.width, size.height), func(t *testing.T) {
				m := updateNearby(state.build(), tea.WindowSizeMsg{Width: size.width, Height: size.height})
				rawLines := strings.Split(m.View().Content, "\n")
				if len(rawLines) != size.height {
					t.Fatalf("view height = %d, want %d", len(rawLines), size.height)
				}
				header := ansi.Strip(rawLines[0])
				if got := ansi.StringWidth(header); got != size.width-1 {
					t.Fatalf("header width = %d, want %d: %q", got, size.width-1, header)
				}
				if !strings.HasSuffix(header, state.badge) {
					t.Fatalf("header %q does not end with %q", header, state.badge)
				}
				if strings.HasPrefix(header, "AEROLATCH") {
					t.Fatalf("header lacks outer margin: %q", header)
				}
			})
		}
	}
}

func nearbyHeaderBlankIndexes(lines []string) []int {
	var indexes []int
	for i, line := range lines {
		if strings.TrimSpace(ansi.Strip(line)) == "" {
			indexes = append(indexes, i)
		}
	}
	return indexes
}

func assertNearbyHeaderBlankIndexes(t *testing.T, label string, lines []string, want []int) {
	t.Helper()
	got := nearbyHeaderBlankIndexes(lines)
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("%s blank row indexes = %v, want %v:\n%s", label, got, want, ansi.Strip(strings.Join(lines, "\n")))
	}
}

func TestNearbyHeaderSpacingHeightBoundaries(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	s := richNearbySnapshot(now)

	fullCases := []struct {
		height    int
		headerLen int
		blanks    []int
	}{
		{21, 4, nil},
		{22, 5, []int{1}},
		{27, 5, []int{1}},
		{28, 7, []int{1, 4, 6}},
	}
	for _, tc := range fullCases {
		t.Run(fmt.Sprintf("full/%d", tc.height), func(t *testing.T) {
			m := nearbyViewModel(s, 120, tc.height)
			header := m.nearbyHeaderLines(viewportWidth(120))
			if len(header) != tc.headerLen {
				t.Fatalf("header lines = %d, want %d: %q", len(header), tc.headerLen, ansi.Strip(strings.Join(header, "\n")))
			}
			assertNearbyHeaderBlankIndexes(t, "full header", header, tc.blanks)
			plain := make([]string, len(header))
			for i, line := range header {
				plain[i] = ansi.Strip(line)
			}
			if nearbyLineIndex(plain, "AEROLATCH / NEARBY") != 0 || nearbyLineIndex(plain, "Stockholm") < 0 ||
				nearbyLineIndex(plain, "ADSB.fi · fetched") < 0 {
				t.Fatalf("full header content altered:\n%s", strings.Join(plain, "\n"))
			}
			raw := m.View().Content
			lines := assertNearbyFits(t, ansi.Strip(raw), 120, tc.height)
			if len(lines) != tc.height {
				t.Fatalf("view height = %d, want %d", len(lines), tc.height)
			}
			assertNearbyHeaderBlankIndexes(t, "full view header", lines[:len(header)], tc.blanks)
			if !strings.Contains(lines[len(header)], "AIRCRAFT / NEAREST FIRST") {
				t.Fatalf("body heading did not follow header at %d:\n%s", len(header), strings.Join(lines, "\n"))
			}
		})
	}

	compactHelpCases := []struct {
		height    int
		headerLen int
		blanks    []int
	}{
		{21, 2, nil},
		{22, 3, []int{1}},
		{27, 3, []int{1}},
		{28, 4, []int{1, 3}},
	}
	for _, tc := range compactHelpCases {
		t.Run(fmt.Sprintf("compact-help/%d", tc.height), func(t *testing.T) {
			m := nearbyViewModel(s, 38, tc.height)
			if m.layoutKind() != nearbyCompact {
				t.Fatalf("layout = %v, want compact", m.layoutKind())
			}
			m = updateNearby(m, tea.KeyPressMsg{Code: '?', Text: "?"})
			header := m.helpHeaderLines(viewportWidth(38))
			if len(header) != tc.headerLen {
				t.Fatalf("compact help header lines = %d, want %d: %q", len(header), tc.headerLen, ansi.Strip(strings.Join(header, "\n")))
			}
			assertNearbyHeaderBlankIndexes(t, "compact help header", header, tc.blanks)
			plainHeader := ansi.Strip(strings.Join(header, "\n"))
			if !strings.Contains(plainHeader, "AEROLATCH / NEARBY") || !strings.Contains(plainHeader, "ADSB.fi · fetched") ||
				strings.Contains(plainHeader, "Stockholm") || strings.Contains(plainHeader, "Radius:") {
				t.Fatalf("compact help header content altered:\n%s", plainHeader)
			}
			raw := m.View().Content
			lines := assertNearbyFits(t, ansi.Strip(raw), 38, tc.height)
			if len(lines) != tc.height {
				t.Fatalf("compact help height = %d, want %d", len(lines), tc.height)
			}
			assertNearbyHeaderBlankIndexes(t, "compact help view header", lines[:len(header)], tc.blanks)
			if !strings.Contains(lines[len(header)], "NEARBY HELP") {
				t.Fatalf("compact help body did not follow header:\n%s", strings.Join(lines, "\n"))
			}
		})
	}

	for _, tc := range []struct {
		height int
		blanks []int
	}{
		{22, []int{1}},
		{27, []int{1}},
		{28, []int{1, 4, 6}},
	} {
		t.Run(fmt.Sprintf("non-compact-help/%d", tc.height), func(t *testing.T) {
			m := nearbyViewModel(s, 120, tc.height)
			if m.layoutKind() == nearbyCompact {
				t.Fatal("wide help unexpectedly used compact layout")
			}
			full := m.nearbyHeaderLines(viewportWidth(120))
			help := m.helpHeaderLines(viewportWidth(120))
			if strings.Join(help, "\n") != strings.Join(full, "\n") {
				t.Fatalf("non-compact help header differs from nearby header:\nhelp=%q\nfull=%q", help, full)
			}
			m = updateNearby(m, tea.KeyPressMsg{Code: '?', Text: "?"})
			lines := assertNearbyFits(t, ansi.Strip(m.View().Content), 120, tc.height)
			if len(lines) != tc.height {
				t.Fatalf("help height = %d, want %d", len(lines), tc.height)
			}
			assertNearbyHeaderBlankIndexes(t, "non-compact help view header", lines[:len(full)], tc.blanks)
			if !strings.Contains(lines[len(full)], "NEARBY HELP") {
				t.Fatalf("help body did not follow header:\n%s", strings.Join(lines, "\n"))
			}
		})
	}
}

func TestNearbyHeaderSpacingAcrossSizesModesAndExactLayout(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	s := richNearbySnapshot(now)
	sizeCases := []struct {
		width, height int
		headerLen     int
		blanks        []int
	}{
		{120, 32, 7, []int{1, 4, 6}},
		{80, 24, 5, []int{1}},
		{60, 18, 4, nil},
		{38, 14, 4, nil},
	}
	modes := []string{"live", "replay", "picker", "help"}
	for _, size := range sizeCases {
		for _, mode := range modes {
			t.Run(fmt.Sprintf("%s/%dx%d", mode, size.width, size.height), func(t *testing.T) {
				m := nearbyViewModel(s, size.width, size.height)
				wantLen, wantBlanks := size.headerLen, size.blanks
				switch mode {
				case "replay":
					m.detailDisabled = true
				case "picker":
					m = updateNearby(m, tea.KeyPressMsg{Code: 'T', Text: "T"})
					if !m.themeState.picker.open {
						t.Fatal("picker did not open")
					}
				case "help":
					m = updateNearby(m, tea.KeyPressMsg{Code: '?', Text: "?"})
					if !m.help {
						t.Fatal("help did not open")
					}
					if m.layoutKind() == nearbyCompact {
						wantLen, wantBlanks = 2, nil
					}
				}
				var header []string
				if mode == "help" {
					header = m.helpHeaderLines(viewportWidth(size.width))
				} else {
					header = m.nearbyHeaderLines(viewportWidth(size.width))
				}
				if len(header) != wantLen {
					t.Fatalf("%s header lines = %d, want %d: %q", mode, len(header), wantLen, ansi.Strip(strings.Join(header, "\n")))
				}
				assertNearbyHeaderBlankIndexes(t, mode+" header", header, wantBlanks)
				raw := m.View().Content
				rawLines := strings.Split(raw, "\n")
				lines := assertNearbyFits(t, ansi.Strip(raw), size.width, size.height)
				if len(lines) != size.height {
					t.Fatalf("view height = %d, want %d", len(lines), size.height)
				}
				for i, rawLine := range rawLines {
					if got := ansi.StringWidth(ansi.Strip(rawLine)); got > size.width-1 {
						t.Fatalf("row %d width = %d, want <= %d: %q", i, got, size.width-1, ansi.Strip(rawLine))
					}
				}
				assertNearbyHeaderBlankIndexes(t, mode+" view header", lines[:len(header)], wantBlanks)
				bodyHeading := "AIRCRAFT / NEAREST FIRST"
				if mode == "help" {
					bodyHeading = "NEARBY HELP"
				}
				if mode != "picker" && !strings.Contains(lines[len(header)], bodyHeading) {
					t.Fatalf("%s body did not follow header at row %d:\n%s", mode, len(header), strings.Join(lines, "\n"))
				}
				last := strings.TrimSpace(lines[len(lines)-1])
				if last == "" || !strings.Contains(last, "Quit") {
					t.Fatalf("%s footer not anchored:\n%s", mode, strings.Join(lines, "\n"))
				}
				if footerTail := strings.Join(lines[max(0, len(lines)-3):], " "); !strings.Contains(footerTail, "https://") {
					t.Fatalf("%s attribution footer not anchored near bottom:\n%s", mode, strings.Join(lines, "\n"))
				}
				if mode == "live" && !strings.Contains(ansi.Strip(strings.Join(header, "\n")), "Stockholm") {
					t.Fatalf("live header missing location:\n%s", ansi.Strip(strings.Join(header, "\n")))
				}
			})
		}
	}

	t.Run("38x12 keeps resize prompt", func(t *testing.T) {
		m := nearbyViewModel(s, 38, 12)
		got := m.View().Content
		want := "AEROLATCH / NEARBY\nResize terminal to at least 38×14.\nq / Ctrl+C quit"
		if got != want {
			t.Fatalf("38x12 resize prompt changed:\n%q\nwant:\n%q", got, want)
		}
	})
}

func TestNearbyHeaderSpacingGNSSAndErrorGrouping(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	retry := now.Add(30 * time.Second)
	s := richNearbySnapshot(now)
	s.Status, s.Error = "retrying", "rate limited"
	s.LastObserved, s.Aircraft = s.Aircraft, nil
	s.RetryAt = &retry
	s.Interference = &flight.InterferenceAssessment{
		State: flight.InterferencePossible, Reason: "Sustained drops overlapped across at least three aircraft.",
		Observed: 6, Eligible: 5, Comparable: 4, Degraded: 4, Cluster: 3,
		WindowFrom: now.Add(-2 * time.Minute), WindowTo: now,
		Evidence: []flight.InterferenceEvidence{
			{Hex: "abc001", InCluster: true, Changes: []flight.InterferenceChange{{Field: "nac_p", Baseline: 11, Current: 8}}},
		},
	}

	m := nearbyViewModel(s, 120, 32)
	header := m.nearbyHeaderLines(viewportWidth(120))
	if len(header) != 9 {
		t.Fatalf("grouped header lines = %d, want 9: %q", len(header), ansi.Strip(strings.Join(header, "\n")))
	}
	assertNearbyHeaderBlankIndexes(t, "120x32 grouped header", header, []int{1, 4, 8})
	plain := make([]string, len(header))
	for i, line := range header {
		plain[i] = ansi.Strip(line)
	}
	if !strings.Contains(plain[5], "ADSB.fi") || !strings.Contains(plain[5], "fetched") || !strings.Contains(plain[6], "GNSS") || !strings.Contains(plain[7], "NOT CURRENT: rate limited") || !strings.Contains(plain[7], "retry ") {
		t.Fatalf("GNSS/error rows not grouped after provider status:\n%s", strings.Join(plain, "\n"))
	}
	lines := assertNearbyFits(t, ansi.Strip(m.View().Content), 120, 32)
	if len(lines) != 32 {
		t.Fatalf("view height = %d, want 32", len(lines))
	}
	assertNearbyHeaderBlankIndexes(t, "120x32 grouped view header", lines[:len(header)], []int{1, 4, 8})
	if !strings.Contains(lines[len(header)], "AIRCRAFT / NEAREST FIRST") {
		t.Fatalf("trailing gap did not precede body heading:\n%s", strings.Join(lines, "\n"))
	}

	m = nearbyViewModel(s, 80, 24)
	header = m.nearbyHeaderLines(viewportWidth(80))
	if len(header) != 7 {
		t.Fatalf("80x24 grouped header lines = %d, want 7: %q", len(header), ansi.Strip(strings.Join(header, "\n")))
	}
	assertNearbyHeaderBlankIndexes(t, "80x24 grouped header", header, []int{1})
	plain = plain[:0]
	for _, line := range header {
		plain = append(plain, ansi.Strip(line))
	}
	if !strings.Contains(plain[4], "ADSB.fi") || !strings.Contains(plain[4], "fetched") || !strings.Contains(plain[5], "GNSS") || !strings.Contains(plain[6], "NOT CURRENT: rate limited") {
		t.Fatalf("80x24 GNSS/error grouping altered:\n%s", strings.Join(plain, "\n"))
	}

	compact := richNearbySnapshot(now)
	compact.Interference = s.Interference
	m = nearbyViewModel(compact, 38, 28)
	m = updateNearby(m, tea.KeyPressMsg{Code: '?', Text: "?"})
	header = m.helpHeaderLines(viewportWidth(38))
	if len(header) != 5 {
		t.Fatalf("compact help grouped header lines = %d, want 5: %q", len(header), ansi.Strip(strings.Join(header, "\n")))
	}
	assertNearbyHeaderBlankIndexes(t, "compact help grouped header", header, []int{1, 4})
	plain = plain[:0]
	for _, line := range header {
		plain = append(plain, ansi.Strip(line))
	}
	if !strings.Contains(plain[2], "ADSB.fi") || !strings.Contains(plain[2], "fetched") || !strings.Contains(plain[3], "GNSS") {
		t.Fatalf("compact help status/GNSS order altered:\n%s", strings.Join(plain, "\n"))
	}
	lines = assertNearbyFits(t, ansi.Strip(m.View().Content), 38, 28)
	assertNearbyHeaderBlankIndexes(t, "compact help grouped view header", lines[:len(header)], []int{1, 4})
	if !strings.Contains(lines[len(header)], "NEARBY HELP") {
		t.Fatalf("compact help trailing gap did not precede Nearby Help:\n%s", strings.Join(lines, "\n"))
	}

	compact = richNearbySnapshot(now)
	compact.Interference = s.Interference
	m = nearbyViewModel(compact, 38, 22)
	m = updateNearby(m, tea.KeyPressMsg{Code: '?', Text: "?"})
	header = m.helpHeaderLines(viewportWidth(38))
	if len(header) != 4 {
		t.Fatalf("compact 38x22 grouped header lines = %d, want 4: %q", len(header), ansi.Strip(strings.Join(header, "\n")))
	}
	assertNearbyHeaderBlankIndexes(t, "compact 38x22 grouped header", header, []int{1})
}

func TestNearbyHeaderSpacingPreservesRichRowsAndNavigation(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	s := richNearbySnapshot(now)
	for _, size := range []struct{ width, height int }{{120, 32}, {80, 24}} {
		t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
			m := nearbyViewModel(s, size.width, size.height)
			if m.pageSize() < 4 {
				t.Fatalf("page size = %d, want at least 4 rows", m.pageSize())
			}
			lines := assertNearbyFits(t, ansi.Strip(m.View().Content), size.width, size.height)
			if len(lines) != size.height {
				t.Fatalf("view height = %d, want %d", len(lines), size.height)
			}
			header := m.nearbyHeaderLines(viewportWidth(size.width))
			assertNearbyHeaderBlankIndexes(t, "rich header", lines[:len(header)], nearbyHeaderBlankIndexes(header))
			for _, callsign := range []string{"SAS123", "NSZ4366", "RYR9UJ", "TEST123"} {
				if nearbyLineIndex(lines, callsign) < 0 {
					t.Fatalf("rich fixture row %s missing from view:\n%s", callsign, strings.Join(lines, "\n"))
				}
			}
			if nearbyLineIndex(lines, "▸ SAS123") < 0 {
				t.Fatalf("initial selection missing:\n%s", strings.Join(lines, "\n"))
			}
			next := updateNearby(m, tea.KeyPressMsg{Code: tea.KeyDown})
			nextLines := assertNearbyFits(t, ansi.Strip(next.View().Content), size.width, size.height)
			if nearbyLineIndex(nextLines, "▸ NSZ4366") < 0 || nearbyLineIndex(nextLines, "▸ SAS123") >= 0 {
				t.Fatalf("selection did not move down:\n%s", strings.Join(nextLines, "\n"))
			}
			paged := updateNearby(m, tea.KeyPressMsg{Code: tea.KeyPgDown})
			pagedLines := assertNearbyFits(t, ansi.Strip(paged.View().Content), size.width, size.height)
			if nearbyLineIndex(pagedLines, "▸ TEST123") < 0 {
				t.Fatalf("PgDown did not reach the last visible rich row:\n%s", strings.Join(pagedLines, "\n"))
			}
			home := updateNearby(paged, tea.KeyPressMsg{Code: tea.KeyHome})
			homeLines := assertNearbyFits(t, ansi.Strip(home.View().Content), size.width, size.height)
			if nearbyLineIndex(homeLines, "▸ SAS123") < 0 {
				t.Fatalf("Home did not restore first rich row:\n%s", strings.Join(homeLines, "\n"))
			}
		})
	}
}

func TestNearbyFooterAnchorsAcrossModesAndMinimumWidths(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	modes := []string{"normal", "replay", "help", "picker"}
	for _, size := range []struct{ width, height int }{{38, 14}, {60, 18}, {80, 24}, {120, 32}} {
		for _, mode := range modes {
			t.Run(fmt.Sprintf("%s/%dx%d", mode, size.width, size.height), func(t *testing.T) {
				m := nearbyViewModel(richNearbySnapshot(now), size.width, size.height)
				switch mode {
				case "replay":
					m.detailDisabled = true
				case "help":
					m = updateNearby(m, tea.KeyPressMsg{Code: '?', Text: "?"})
				case "picker":
					m = updateNearby(m, tea.KeyPressMsg{Code: 'T', Text: "T"})
				}
				raw := m.View().Content
				rawLines := strings.Split(raw, "\n")
				if len(rawLines) != size.height {
					t.Fatalf("view height = %d, want %d", len(rawLines), size.height)
				}
				for _, line := range rawLines {
					if ansi.StringWidth(ansi.Strip(line)) > size.width-1 {
						t.Fatalf("row overflowed margins: %q", ansi.Strip(line))
					}
				}
				if strings.TrimSpace(ansi.Strip(rawLines[len(rawLines)-1])) == "" {
					t.Fatalf("footer not anchored:\n%s", ansi.Strip(raw))
				}
				if mode == "picker" {
					keyLines := pickerKeyLines(viewportWidth(size.width), m.styles)
					if len(keyLines) == 0 || len(rawLines) < 1+len(keyLines) {
						t.Fatalf("picker key rows = %d, height = %d", len(keyLines), len(rawLines))
					}
					view := ansi.Strip(raw)
					enterHint := "[Enter] Save"
					if size.width >= 80 {
						enterHint = "[Enter] Apply & Save"
					}
					for _, want := range []string{enterHint, "[Esc] Cancel", "[q] Quit"} {
						if !strings.Contains(view, want) {
							t.Fatalf("picker missing %q:\n%s", want, view)
						}
					}
					if size.width == 38 && len(keyLines) != 2 {
						t.Fatalf("minimum picker key rows = %d, want 2", len(keyLines))
					}
					return
				}
				if len(rawLines) < 2 {
					t.Fatal("missing footer rows")
				}
				attribution := strings.TrimSpace(ansi.Strip(rawLines[len(rawLines)-2]))
				keys := strings.TrimSpace(ansi.Strip(rawLines[len(rawLines)-1]))
				if attribution == "" || !strings.Contains(attribution, "http") {
					t.Fatalf("attribution footer not anchored above keys: %q", attribution)
				}
				switch mode {
				case "help":
					if keys != "[? / Esc] Close Help   [q] Quit" {
						t.Fatalf("help footer = %q", keys)
					}
				case "replay":
					if size.width >= 80 && keys != "[↑↓] Select   [Enter] Unavailable   [T] Theme   [m] Map   [?] Help   [q] Quit" {
						t.Fatalf("wide replay footer = %q", keys)
					}
					if size.width == 60 {
						if keys != "[↑↓] Select   [T] Theme   [?] Help   [q] Quit   Replay" {
							t.Fatalf("60-column replay footer = %q", keys)
						}
					}
					if size.width == 38 {
						if keys != "[↑↓] Replay   [?] Help   [q] Quit" {
							t.Fatalf("minimum replay footer = %q", keys)
						}
					}
				default:
					if size.width >= 80 && keys != "[↑↓] Select   [Enter] Track   [T] Theme   [m] Map   [?] Help   [q] Quit" {
						t.Fatalf("wide normal footer = %q", keys)
					}
					if size.width == 38 && keys != "[↑↓] Select   [?] Help   [q] Quit" {
						t.Fatalf("minimum normal footer = %q", keys)
					}
					if size.width == 60 && keys != "[↑↓] Select   [T] Theme   [m] Map   [?] Help   [q] Quit" {
						t.Fatalf("60-column normal footer = %q", keys)
					}
				}
			})
		}
	}
}

func TestNearbyHelpControlsAliasesAndReplayGuidance(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	for _, size := range []struct{ width, height int }{{38, 14}, {80, 24}, {120, 32}} {
		for _, replay := range []bool{false, true} {
			t.Run(fmt.Sprintf("replay=%v/%dx%d", replay, size.width, size.height), func(t *testing.T) {
				m := nearbyViewModel(richNearbySnapshot(now), size.width, size.height)
				m.detailDisabled = replay
				m = updateNearby(m, tea.KeyPressMsg{Code: '?', Text: "?"})
				view := ansi.Strip(m.View().Content)
				assertNearbyFits(t, view, size.width, size.height)
				for _, want := range []string{"[↑↓ / j k] Select", "[PgUp/PgDn] Page", "[q / Ctrl+C] Quit", "[? / Esc] Close Help", "[q] Quit"} {
					if !strings.Contains(view, want) {
						t.Fatalf("help missing alias/control %q:\n%s", want, view)
					}
				}
				if replay {
					for _, want := range []string{"[Enter] Unavailable", "Enter unavailable in replay"} {
						if !strings.Contains(view, want) {
							t.Fatalf("replay help missing %q:\n%s", want, view)
						}
					}
				}
			})
		}
	}
}

func TestNearbyFooterPreservesSemanticHintTones(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	cases := []struct {
		name       string
		width      int
		height     int
		replay     bool
		active     string
		subtleText string
	}{
		{name: "normal", width: 120, height: 32, active: "[↑↓] Select"},
		{name: "replay unavailable", width: 120, height: 32, replay: true, active: "[↑↓] Select", subtleText: "[Enter] Unavailable"},
		{name: "replay compact meta", width: 60, height: 18, replay: true, active: "[↑↓] Select", subtleText: "Replay"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := nearbyViewModel(richNearbySnapshot(now), tc.width, tc.height)
			m.detailDisabled = tc.replay
			rawLines := strings.Split(m.View().Content, "\n")
			rawFooter := rawLines[len(rawLines)-1]
			active := m.styles.defaultTone(toneMuted, false).Render(tc.active)
			if !strings.Contains(rawFooter, active) {
				t.Fatalf("footer active hint %q not rendered toneMuted: %q", tc.active, rawFooter)
			}
			if tc.subtleText != "" {
				subtle := m.styles.defaultTone(toneSubtle, false).Render(tc.subtleText)
				if !strings.Contains(rawFooter, subtle) {
					t.Fatalf("footer subtle hint %q not rendered toneSubtle: %q", tc.subtleText, rawFooter)
				}
				if tc.subtleText == "[Enter] Unavailable" && strings.Contains(rawFooter, m.styles.defaultTone(toneMuted, false).Render(tc.subtleText)) {
					t.Fatalf("unavailable hint used active muted tone: %q", rawFooter)
				}
			}
		})
	}
}

func TestNearbyPickerFooterPreservesAttributionAndKeyTones(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	m := nearbyViewModel(richNearbySnapshot(now), 120, 32)
	m = updateNearby(m, tea.KeyPressMsg{Code: 'T', Text: "T"})
	viewport := viewportWidth(120)
	rawLines := strings.Split(m.View().Content, "\n")
	keyLines := pickerKeyLines(viewport, m.styles)
	if len(keyLines) == 0 || len(rawLines) < 1+len(keyLines) {
		t.Fatalf("picker key rows = %d, view rows = %d", len(keyLines), len(rawLines))
	}
	attributionIndex := len(rawLines) - 1 - len(keyLines)
	rawAttribution := rawLines[attributionIndex]
	wantAttribution := m.styles.defaultTone(toneSubtle, false).Render(m.nearbyAttribution(viewport))
	if !strings.Contains(rawAttribution, wantAttribution) {
		t.Fatalf("picker attribution not rendered toneSubtle: %q", rawAttribution)
	}
	if strings.Contains(rawAttribution, m.styles.defaultTone(toneNeutral, false).Render(m.nearbyAttribution(viewport))) {
		t.Fatalf("picker attribution rendered in default ink tone: %q", rawAttribution)
	}
	rawKeys := strings.Join(rawLines[attributionIndex+1:], "\n")
	wantKey := m.styles.defaultTone(toneMuted, false).Render("[Enter] Apply & Save")
	if !strings.Contains(rawKeys, wantKey) {
		t.Fatalf("picker key hints lost toneMuted: %q", rawKeys)
	}
}

func TestNearbyCompactPageSizeAndHelpTruncation(t *testing.T) {
	now := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	m := nearbyViewModel(richNearbySnapshot(now), 38, 14)
	if m.layoutKind() != nearbyCompact {
		t.Fatalf("layout kind = %v, want compact", m.layoutKind())
	}
	if got := m.pageSize(); got < 1 {
		t.Fatalf("compact page size = %d, want >= 1", got)
	}
	truncated := m.nearbyHelpLines(viewportWidth(38), 1)
	if len(truncated) != 1 {
		t.Fatalf("zero-capacity help lines = %d, want section rule only: %q", len(truncated), truncated)
	}
	if plain := ansi.Strip(truncated[0]); !strings.Contains(plain, "NEARBY HELP") {
		t.Fatalf("section rule missing from truncated help: %q", plain)
	}
}

func TestNearbyHelpDetailReturnWording(t *testing.T) {
	descriptions := nearbyHelpDescriptions()
	if len(descriptions) == 0 || descriptions[0] != "Esc in detail returns here; close help first." {
		t.Fatalf("detail return help wording = %q", descriptions)
	}
}
