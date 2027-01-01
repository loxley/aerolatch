package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"aerolatch/internal/geodata"
)

func TestRunRequiresSourceFlags(t *testing.T) {
	for _, args := range [][]string{nil, {"-land", "land.geojson"}, {"-boundaries", "boundaries.geojson"}} {
		var stdout, stderr bytes.Buffer
		called := false
		code := run(args, &stdout, &stderr, func(string, string, string) (geodata.Stats, error) {
			called = true
			return geodata.Stats{}, nil
		})
		if code != 2 || called {
			t.Fatalf("run(%v) = %d, called=%v; want 2, false", args, code, called)
		}
		if !strings.Contains(stderr.String(), "usage:") {
			t.Fatalf("run(%v) stderr = %q, want usage", args, stderr.String())
		}
	}
}

func TestRunFlagErrorsAndHelp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"-bogus"}, &stdout, &stderr, func(string, string, string) (geodata.Stats, error) {
		t.Fatal("writer called on unknown flag")
		return geodata.Stats{}, nil
	})
	if code != 2 {
		t.Fatalf("unknown flag exit = %d, want 2", code)
	}

	stdout.Reset()
	stderr.Reset()
	code = run([]string{"-h"}, &stdout, &stderr, func(string, string, string) (geodata.Stats, error) {
		t.Fatal("writer called on help")
		return geodata.Stats{}, nil
	})
	if code != 0 || !strings.Contains(stderr.String(), "usage:") {
		t.Fatalf("help = (%d, %q), want 0 with usage", code, stderr.String())
	}
}

func TestRunSuccessAndDefaults(t *testing.T) {
	var gotLand, gotBoundaries, gotOut string
	stats := geodata.Stats{
		CoastlineLines: 1422,
		BoundaryLines:  393,
		Lines:          1815,
		Points:         80433,
		RawBytes:       319962,
		EncodedBytes:   283573,
		EncodedSHA256:  "abc123",
	}
	var stdout, stderr bytes.Buffer
	code := run([]string{"-land", "land.geojson", "-boundaries", "boundaries.geojson"},
		&stdout, &stderr, func(land, boundaries, out string) (geodata.Stats, error) {
			gotLand, gotBoundaries, gotOut = land, boundaries, out
			return stats, nil
		})
	if code != 0 || stderr.Len() != 0 {
		t.Fatalf("run() = %d, stderr=%q", code, stderr.String())
	}
	if gotLand != "land.geojson" || gotBoundaries != "boundaries.geojson" || gotOut != defaultOutPath {
		t.Fatalf("writer args = (%q, %q, %q)", gotLand, gotBoundaries, gotOut)
	}
	if !strings.Contains(stdout.String(), "wrote "+defaultOutPath+": 283573 bytes, 1815 lines (1422 coastlines, 393 boundaries), 80433 points, raw payload 319962 bytes") ||
		!strings.Contains(stdout.String(), "asset sha256: abc123") {
		t.Fatalf("stdout = %q", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = run([]string{"-land", "l", "-boundaries", "b", "-out", "custom.bin"},
		&stdout, &stderr, func(_, _, out string) (geodata.Stats, error) {
			gotOut = out
			return stats, nil
		})
	if code != 0 || gotOut != "custom.bin" {
		t.Fatalf("custom out run = %d, out=%q", code, gotOut)
	}
}

func TestRunWriterFailure(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"-land", "l", "-boundaries", "b"}, &stdout, &stderr,
		func(string, string, string) (geodata.Stats, error) {
			return geodata.Stats{}, errors.New("boom")
		})
	if code != 1 {
		t.Fatalf("run() exit = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "geodata generation failed: boom") {
		t.Fatalf("stderr = %q", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout on failure = %q", stdout.String())
	}
}
