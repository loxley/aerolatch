package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"aerolatch/internal/geodata"
)

func TestRunRequiresCountriesFlag(t *testing.T) {
	var stdout, stderr bytes.Buffer
	called := false
	code := run(nil, &stdout, &stderr, func(string, string) (geodata.CountryStats, error) {
		called = true
		return geodata.CountryStats{}, nil
	})
	if code != 2 || called {
		t.Fatalf("run(nil) = %d, called=%v; want 2, false", code, called)
	}
	if !strings.Contains(stderr.String(), "usage:") {
		t.Fatalf("stderr = %q, want usage", stderr.String())
	}
}

func TestRunFlagErrorsAndHelp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"-bogus"}, &stdout, &stderr, func(string, string) (geodata.CountryStats, error) {
		t.Fatal("writer called on unknown flag")
		return geodata.CountryStats{}, nil
	})
	if code != 2 {
		t.Fatalf("unknown flag exit = %d, want 2", code)
	}
	stdout.Reset()
	stderr.Reset()
	code = run([]string{"-h"}, &stdout, &stderr, func(string, string) (geodata.CountryStats, error) {
		t.Fatal("writer called on help")
		return geodata.CountryStats{}, nil
	})
	if code != 0 || !strings.Contains(stderr.String(), "usage:") {
		t.Fatalf("help = (%d, %q), want 0 with usage", code, stderr.String())
	}
}

func TestRunSuccessAndDefaultOut(t *testing.T) {
	var gotCountries, gotOut string
	stats := geodata.CountryStats{
		Countries: 242, Polygons: 300, Rings: 1632, Points: 99000,
		RawBytes: 100000, EncodedBytes: 50000, EncodedSHA256: "def456",
	}
	var stdout, stderr bytes.Buffer
	code := run([]string{"-countries", "countries.geojson"}, &stdout, &stderr,
		func(countries, out string) (geodata.CountryStats, error) {
			gotCountries, gotOut = countries, out
			return stats, nil
		})
	if code != 0 || stderr.Len() != 0 {
		t.Fatalf("run() = %d, stderr=%q", code, stderr.String())
	}
	if gotCountries != "countries.geojson" || gotOut != defaultOutPath {
		t.Fatalf("writer args = (%q, %q)", gotCountries, gotOut)
	}
	if !strings.Contains(stdout.String(), "wrote "+defaultOutPath+": 50000 bytes, 242 countries, 300 polygons, 1632 rings, 99000 points, raw payload 100000 bytes") ||
		!strings.Contains(stdout.String(), "asset sha256: def456") {
		t.Fatalf("stdout = %q", stdout.String())
	}
	stdout.Reset()
	stderr.Reset()
	code = run([]string{"-countries", "c", "-out", "custom.bin"}, &stdout, &stderr,
		func(_, out string) (geodata.CountryStats, error) {
			gotOut = out
			return stats, nil
		})
	if code != 0 || gotOut != "custom.bin" {
		t.Fatalf("custom out run = %d, out=%q", code, gotOut)
	}
}

func TestRunWriterFailure(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"-countries", "c"}, &stdout, &stderr,
		func(string, string) (geodata.CountryStats, error) {
			return geodata.CountryStats{}, errors.New("boom")
		})
	if code != 1 {
		t.Fatalf("run() exit = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "country geodata generation failed: boom") || stdout.Len() != 0 {
		t.Fatalf("output stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
}
