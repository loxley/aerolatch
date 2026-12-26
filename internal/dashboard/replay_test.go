package dashboard

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"aerolatch/internal/flight"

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
	if strings.Contains(view, "w web") {
		t.Fatalf("replay frame advertised live web key:\n%s", view)
	}
}
