package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"aerolatch/internal/flight"
	"aerolatch/internal/trackweb"
)

func TestTrackPhotoFlagValidationAndHelp(t *testing.T) {
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Fatalf("invalid photo invocation made a network request: %s", r.URL)
		return nil, fmt.Errorf("unexpected request")
	})
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"photo without tui", []string{"track", "--hex", "abc001", "--photo"}, "--photo requires --tui"},
		{"photo with once", []string{"track", "--hex", "abc001", "--photo", "--once"}, "--photo requires --tui"},
		{"photo with json", []string{"track", "--hex", "abc001", "--photo", "--json"}, "--photo requires --tui"},
		{"photo tui once conflict", []string{"track", "--hex", "abc001", "--photo", "--tui", "--once"}, "cannot be combined"},
		{"photo tui no terminal", []string{"track", "--hex", "abc001", "--photo", "--tui"}, "interactive terminal"},
		{"replay has no photo option", []string{"replay", "flight.ndjson", "--tui", "--photo"}, "photo"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, stderr bytes.Buffer
			err := Run(context.Background(), tc.args, &out, &stderr)
			if err == nil || !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.want)) {
				t.Fatalf("Run(%v) error = %v, want %q", tc.args, err, tc.want)
			}
		})
	}

	var out, stderr bytes.Buffer
	if err := Run(context.Background(), []string{"--help"}, &out, &stderr); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Aircraft photo: --photo", "opt-in", "Airport-Data.com", "replay"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("main help missing %q:\n%s", want, out.String())
		}
	}
	out.Reset()
	stderr.Reset()
	if err := Run(context.Background(), []string{"track", "--help"}, &out, &stderr); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 {
		t.Fatalf("track help wrote stdout: %s", &out)
	}
	for _, want := range []string{"-photo", "live Track TUI", "Airport-Data.com"} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("track help missing %q:\n%s", want, stderr.String())
		}
	}
}

func TestTrackPhotoDefaultOffNoRequestsInPlainJSONReplayWeb(t *testing.T) {
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	var photoRequests atomic.Int32
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Host, "airport-data.com") {
			photoRequests.Add(1)
			return nil, fmt.Errorf("unexpected airport-data request: %s", r.URL)
		}
		if r.URL.Host != "api.adsb.lol" || r.URL.Path != "/v2/hex/abc001" {
			return nil, fmt.Errorf("unexpected request: %s", r.URL)
		}
		return mockResponse(r, http.StatusOK, liveTrackBody()), nil
	})

	for _, mode := range []string{"plain", "json"} {
		t.Run(mode, func(t *testing.T) {
			args := []string{"track", "--hex", "abc001", "--once"}
			if mode == "json" {
				args = append(args, "--json")
			}
			var out, stderr bytes.Buffer
			if err := Run(context.Background(), args, &out, &stderr); err != nil {
				t.Fatal(err)
			}
			if out.Len() == 0 || stderr.Len() != 0 {
				t.Fatalf("%s output=%q stderr=%q", mode, &out, &stderr)
			}
		})
	}

	t.Run("replay", func(t *testing.T) {
		path := writeTrackRecording(t, []flight.Snapshot{trackReplaySnapshot(time.Now().UTC().Add(-30*time.Second), "TEST123")})
		var out, stderr bytes.Buffer
		if err := Run(context.Background(), []string{"replay", path, "--plain"}, &out, &stderr); err != nil {
			t.Fatal(err)
		}
		if out.Len() == 0 || strings.Contains(out.String(), "Photo:") {
			t.Fatalf("replay output=%q", out.String())
		}
	})

	t.Run("web", func(t *testing.T) {
		originalServer := newTrackLiveServer
		t.Cleanup(func() { newTrackLiveServer = originalServer })
		published := make(chan struct{}, 1)
		setFakeTrackLiveServer(t, &fakeLiveBrowserServer{
			url: "http://127.0.0.1:4321/s/photo-disabled/",
			publish: func(flight.Snapshot) {
				select {
				case published <- struct{}{}:
				default:
				}
			},
		})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var out, stderr syncBuffer
		done := make(chan error, 1)
		go func() {
			done <- Run(ctx, []string{"track", "--hex", "abc001", "--web", "--no-open"}, &out, &stderr)
		}()
		select {
		case <-published:
		case err := <-done:
			t.Fatalf("web run returned before snapshot: %v", err)
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for web snapshot")
		}
		cancel()
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Fatalf("web run after cancel: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("web run did not stop after cancel")
		}
		if strings.Contains(out.String(), "Photo:") {
			t.Fatalf("web stderr advertised photo: %q", out.String())
		}
	})
	if got := photoRequests.Load(); got != 0 {
		t.Fatalf("default-off modes made %d airport-data requests", got)
	}
}

// setFakeTrackLiveServer overrides the package-level live server constructor.
func setFakeTrackLiveServer(t *testing.T, server liveBrowserServer) {
	t.Helper()
	original := newTrackLiveServer
	t.Cleanup(func() { newTrackLiveServer = original })
	newTrackLiveServer = func(trackweb.LiveOptions) (liveBrowserServer, error) { return server, nil }
}

func TestNearbyPhotoFlagValidationAndHelp(t *testing.T) {
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Fatalf("invalid nearby photo invocation made a network request: %s", r.URL)
		return nil, fmt.Errorf("unexpected request")
	})
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"photo without tui once", []string{"nearby", "--lat", "0", "--lon", "0", "--once", "--photo"}, "--photo requires --tui"},
		{"photo without tui json", []string{"nearby", "--lat", "0", "--lon", "0", "--json", "--photo"}, "--photo requires --tui"},
		{"photo tui once conflict", []string{"nearby", "--lat", "0", "--lon", "0", "--tui", "--once", "--photo"}, "cannot be combined"},
		{"photo tui no terminal", []string{"nearby", "--lat", "0", "--lon", "0", "--tui", "--photo"}, "interactive terminal"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, stderr bytes.Buffer
			err := Run(context.Background(), tc.args, &out, &stderr)
			if err == nil || !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.want)) {
				t.Fatalf("Run(%v) error = %v, want %q", tc.args, err, tc.want)
			}
		})
	}

	var out, stderr bytes.Buffer
	if err := Run(context.Background(), []string{"--help"}, &out, &stderr); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"aerolatch nearby", "--photo", "Nearby", "Airport-Data.com", "never requests or displays photos"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("main help missing %q:\n%s", want, out.String())
		}
	}
	out.Reset()
	stderr.Reset()
	if err := Run(context.Background(), []string{"nearby", "--help"}, &out, &stderr); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 {
		t.Fatalf("nearby help wrote stdout: %s", &out)
	}
	for _, want := range []string{"-photo", "Nearby detail", "requires --tui", "Airport-Data.com", "never requests or shows photos"} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("nearby help missing %q:\n%s", want, stderr.String())
		}
	}
}

func TestNearbyPhotoDefaultOffNoRequestsInPlainAndJSON(t *testing.T) {
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	var photoRequests atomic.Int32
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Host, "airport-data.com") {
			photoRequests.Add(1)
			return nil, fmt.Errorf("unexpected airport-data request: %s", r.URL)
		}
		if r.URL.Host != "api.adsb.lol" || r.URL.Path != "/v2/point/0/0/25" {
			return nil, fmt.Errorf("unexpected request: %s", r.URL)
		}
		body := fmt.Sprintf(`{"ac":[{"hex":"abc001","flight":"TEST123 ","r":"SE-ABC","t":"A320","lat":0.01,"lon":0.01,"alt_baro":8000,"gs":100,"track":90,"seen":0,"seen_pos":0}],"now":%d,"msg":"No error"}`, time.Now().UnixMilli())
		return mockResponse(r, http.StatusOK, body), nil
	})
	for _, mode := range []string{"plain", "json"} {
		t.Run(mode, func(t *testing.T) {
			args := []string{"nearby", "--lat", "0", "--lon", "0", "--once"}
			if mode == "json" {
				args = append(args, "--json")
			}
			var out, stderr bytes.Buffer
			if err := Run(context.Background(), args, &out, &stderr); err != nil {
				t.Fatal(err)
			}
			if out.Len() == 0 || stderr.Len() != 0 {
				t.Fatalf("%s output=%q stderr=%q", mode, &out, &stderr)
			}
			if strings.Contains(out.String(), "Photo:") || strings.Contains(strings.ToLower(out.String()), "airport-data.com") {
				t.Fatalf("%s output advertised photo data: %q", mode, out.String())
			}
		})
	}
	if got := photoRequests.Load(); got != 0 {
		t.Fatalf("default-off nearby modes made %d airport-data requests", got)
	}
}
