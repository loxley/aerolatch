package dashboard

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
	"time"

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
