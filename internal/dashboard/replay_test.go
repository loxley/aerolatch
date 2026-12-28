package dashboard

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"aerolatch/internal/flight"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestRunReplayRendersFinalSnapshotBeforeCleanExit(t *testing.T) {
	at := time.Now().UTC()
	input, inputWriter := io.Pipe()
	t.Cleanup(func() {
		input.Close()
		inputWriter.Close()
	})
	var output bytes.Buffer
	first := fixture(at)
	first.Query, first.Callsign = "FIRST123", "FIRST123"
	first.Aircraft[0].Callsign = "FIRST123"
	last := fixture(at.Add(10 * time.Second))
	last.Query, last.Callsign = "FINAL456", "FINAL456"
	last.Aircraft[0].Callsign = "FINAL456"
	last.Aircraft[0].Registration = "SE-FINAL"
	done := make(chan error, 1)
	go func() {
		done <- RunReplay(context.Background(), input, &output, flight.Snapshot{Query: "START", Source: "ADSB.fi"}, time.Second,
			func(ctx context.Context, emit func(flight.Snapshot) error) error {
				if err := emit(first); err != nil {
					return err
				}
				if err := emit(last); err != nil {
					return err
				}
				return nil
			})
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("RunReplay did not terminate after the final snapshot")
	}
	view := ansi.Strip(output.String())
	if !strings.Contains(view, "FINAL456") || !strings.Contains(view, "SE-FINAL") {
		t.Fatalf("final replay snapshot was not rendered before clean termination:\n%s", view)
	}
	if !strings.Contains(view, "STOPPED") {
		t.Fatalf("final replay frame did not show STOPPED:\n%s", view)
	}
	if !strings.Contains(view, "REPLAY") {
		t.Fatalf("replay frames did not show persistent REPLAY indicator:\n%s", view)
	}
	if strings.Contains(view, "LIVE") {
		t.Fatalf("replay frames advertised LIVE:\n%s", view)
	}
	if strings.Contains(view, "[w] Web") {
		t.Fatalf("replay frame advertised live web key:\n%s", view)
	}
}

func TestReplayPresentationStatePersistsAndSuppressesLiveWebKey(t *testing.T) {
	at := time.Date(2026, 10, 17, 21, 9, 31, 0, time.UTC)
	m := newModel(fixture(at), 30*time.Second)
	m.replay = true
	m.quitOnDone = true
	m.web = &fakeWebLauncher{url: "http://127.0.0.1:4321/s/replay-must-not-open/"}
	m = apply(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	m = apply(m, snapshotMsg(fixture(at)))
	checkReplayView := func(t *testing.T, view string, wantStopped bool) {
		t.Helper()
		stripped := ansi.Strip(view)
		if !strings.Contains(stripped, "REPLAY") {
			t.Fatalf("replay view lost REPLAY indicator:\n%s", stripped)
		}
		if strings.Contains(stripped, "LIVE") {
			t.Fatalf("replay view advertised LIVE:\n%s", stripped)
		}
		if strings.Contains(stripped, "[w] Web") {
			t.Fatalf("replay view advertised w web:\n%s", stripped)
		}
		if wantStopped && !strings.Contains(stripped, "STOPPED") {
			t.Fatalf("final replay view lost STOPPED:\n%s", stripped)
		}
	}
	checkReplayView(t, m.View().Content, false)
	if strings.Contains(ansi.Strip(m.help(78)), "Open live browser view") {
		t.Fatal("replay help advertised the live browser view")
	}
	updated, cmd := m.Update(webKey())
	m = updated.(model)
	if cmd != nil {
		t.Fatal("replay model handled w")
	}
	m = apply(m, tickMsg(at.Add(100*time.Second)))
	if !strings.Contains(ansi.Strip(m.View().Content), "STALE") {
		t.Fatal("replay view did not preserve stale presentation state")
	}
	checkReplayView(t, m.View().Content, false)
	updated, cmd = m.Update(doneMsg{})
	m = updated.(model)
	if cmd == nil || !m.finished {
		t.Fatal("final replay frame did not finish and request exit")
	}
	checkReplayView(t, m.View().Content, true)
}

func ansiLineHasNonDefaultBackground(line string) bool {
	style := canvasStyle{}
	for i := 0; i < len(line); {
		if line[i] == 0x1b {
			if i+1 < len(line) && line[i+1] == '[' {
				end := i + 2
				for end < len(line) && !(line[end] >= '@' && line[end] <= '~') {
					end++
				}
				if end >= len(line) {
					break
				}
				switch line[end] {
				case 'm':
					parseCanvasSGR(line[i+2:end], &style)
				case 'K', 'X':
					if style.bg != "" {
						return true
					}
				}
				i = end + 1
				continue
			}
			i += 2
			continue
		}
		if line[i] == '\r' || (line[i] < 0x20 && line[i] != ' ') {
			i++
			continue
		}
		if style.bg != "" {
			return true
		}
		_, size := utf8.DecodeRuneInString(line[i:])
		if size == 0 {
			size = 1
		}
		i += size
	}
	return false
}

func TestANSILineBackgroundDetection(t *testing.T) {
	for _, tc := range []struct {
		name string
		line string
		want bool
	}{
		{name: "foreground only", line: "\x1b[31m \x1b[0m", want: false},
		{name: "eight color background", line: "\x1b[44m \x1b[0m", want: true},
		{name: "bright background", line: "\x1b[104m \x1b[0m", want: true},
		{name: "256 color background", line: "\x1b[48;5;17m \x1b[0m", want: true},
		{name: "256 color foreground only", line: "\x1b[38;5;231m \x1b[0m", want: false},
		{name: "truecolor background", line: "\x1b[48;2;17;18;19m \x1b[0m", want: true},
		{name: "reset before cell", line: "\x1b[44m\x1b[0m ", want: false},
		{name: "default background reset before cell", line: "\x1b[44m\x1b[49m ", want: false},
		{name: "background cell before reset", line: "\x1b[44m \x1b[0m", want: true},
		{name: "erase with background", line: "\x1b[48;5;17m\x1b[K\x1b[0m", want: true},
		{name: "erase after reset", line: "\x1b[48;5;17m\x1b[49m\x1b[K\x1b[0m", want: false},
		{name: "erase cells with truecolor", line: "\x1b[48;2;17;18;19m\x1b[X\x1b[0m", want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ansiLineHasNonDefaultBackground(tc.line); got != tc.want {
				t.Fatalf("ansiLineHasNonDefaultBackground(%q) = %v, want %v", tc.line, got, tc.want)
			}
		})
	}
}

func TestRunReplayWithOptionsPaintsExplicitThemeCanvas(t *testing.T) {
	t.Setenv("CLICOLOR_FORCE", "1")
	at := time.Date(2026, 12, 27, 21, 9, 31, 0, time.UTC)
	run := func(theme Theme) string {
		input, inputWriter := io.Pipe()
		t.Cleanup(func() {
			input.Close()
			inputWriter.Close()
		})
		var output bytes.Buffer
		done := make(chan error, 1)
		go func() {
			done <- RunReplayWithOptions(context.Background(), input, &output, flight.Snapshot{Query: "START", Source: "ADSB.fi"}, time.Second,
				func(ctx context.Context, emit func(flight.Snapshot) error) error {
					return emit(fixture(at))
				}, ReplayOptions{Theme: theme})
		}()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("RunReplayWithOptions did not terminate")
		}
		return output.String()
	}
	theme, err := ResolveTheme("dracula")
	if err != nil {
		t.Fatal(err)
	}
	explicit := run(theme)
	auto := run(Theme{})
	blankBackgrounds := func(output string) int {
		count := 0
		for _, line := range strings.Split(output, "\n") {
			if ansi.Strip(line) == "" && ansiLineHasNonDefaultBackground(line) {
				count++
			}
		}
		return count
	}
	if blankBackgrounds(explicit) == 0 {
		t.Fatalf("explicit replay output missing canvas background on blank viewport rows: %q", explicit[:min(len(explicit), 300)])
	}
	if blankBackgrounds(auto) != 0 {
		t.Fatalf("default replay painted explicit canvas background on blank viewport rows: %q", auto[:min(len(auto), 300)])
	}
	if view := ansi.Strip(explicit); !strings.Contains(view, "NSZ4366") || !strings.Contains(view, "REPLAY") {
		t.Fatalf("explicit replay lost content:\n%s", view)
	}
	if view := ansi.Strip(auto); !strings.Contains(view, "NSZ4366") || !strings.Contains(view, "REPLAY") {
		t.Fatalf("auto replay lost content:\n%s", view)
	}
}
