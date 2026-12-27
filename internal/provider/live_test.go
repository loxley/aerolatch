package provider

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

type liveRoundTripFunc func(*http.Request) (*http.Response, error)

func (f liveRoundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

type liveRedirectTransport struct {
	calls    int
	headers  []string
	urls     []string
	status   int
	location string
}

func (t *liveRedirectTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	t.calls++
	t.headers = append(t.headers, request.Header.Get("x-api-key"))
	t.urls = append(t.urls, request.URL.String())
	if t.calls == 1 {
		header := make(http.Header)
		if t.location != "" {
			header.Set("Location", t.location)
		}
		return &http.Response{
			StatusCode: t.status,
			Body:       io.NopCloser(strings.NewReader("redirect")),
			Header:     header,
			Request:    request,
		}, nil
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(`{"ac":[],"now":1700000000000,"msg":"No error"}`)),
		Header:     make(http.Header),
		Request:    request,
	}, nil
}

func TestSelectedProvidersParseAirborneAndSurfaceReports(t *testing.T) {
	for _, tc := range []struct {
		id, name, baseURL, prefix string
	}{
		{"adsb.lol", "ADSB.lol", "https://api.adsb.lol", ""},
		{"adsb.fi", "ADSB.fi", "https://opendata.adsb.fi/api", "/api"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tc.prefix+"/v2/callsign/RYR9UJ" {
					t.Errorf("wrong API path: %s", r.URL.Path)
				}
				fmt.Fprint(w, `{"ac":[
					{"hex":"abc001","flight":"RYR9UJ ","t":"B738","alt_baro":3000,"lat":38.5,"lon":-0.8,"gs":170,"seen":0,"seen_pos":2,
					 "type":"adsb_icao","nic":8,"rc":186,"nac_p":9,"sil":3,"sil_type":"perhour","version":2,"mlat":["gs"],"tisb":["track"]},
					{"hex":"abc002","flight":"RYR9UJ","alt_baro":"ground","lat":38.28,"lon":-0.55,"seen":1,"seen_pos":1}
				],"now":1700000000000,"msg":"No error"}`)
			}))
			defer server.Close()
			live, err := NewLive(tc.id, server.Client())
			if err != nil {
				t.Fatal(err)
			}
			if live.Name() != tc.name || live.BaseURL != tc.baseURL {
				t.Fatalf("incorrect selected provider: %+v", live)
			}
			live.BaseURL = server.URL + tc.prefix
			aircraft, err := live.Lookup(context.Background(), callsign("RYR9UJ"))
			if err != nil || len(aircraft) != 2 {
				t.Fatalf("aircraft=%+v, error=%v", aircraft, err)
			}
			if aircraft[0].OnGround == nil || *aircraft[0].OnGround || aircraft[0].PositionUpdated == nil {
				t.Fatalf("airborne report lost evidence required for arrival detection: %+v", aircraft[0])
			}
			if aircraft[1].OnGround == nil || !*aircraft[1].OnGround || aircraft[1].GroundSpeed != nil || aircraft[1].PositionUpdated == nil {
				t.Fatalf("surface report lost evidence or unknown values: %+v", aircraft[1])
			}
			n := aircraft[0].Navigation
			if aircraft[0].Type != "B738" || n == nil || n.ReportType != "adsb_icao" ||
				n.NIC == nil || *n.NIC != 8 || n.RadiusM == nil || *n.RadiusM != 186 || n.NACp == nil || *n.NACp != 9 ||
				n.SIL == nil || *n.SIL != 3 || n.SILType != "perhour" || n.ADSBVersion == nil || *n.ADSBVersion != 2 ||
				!slices.Equal(n.MLATFields, []string{"gs"}) || !slices.Equal(n.TISBFields, []string{"track"}) {
				t.Fatalf("lost or conflated navigation fields: model=%s, metadata=%+v", aircraft[0].Type, n)
			}
			if aircraft[1].Navigation != nil {
				t.Fatalf("invented metadata for aircraft without any navigation fields: %+v", aircraft[1].Navigation)
			}
		})
	}
}

func TestNavigationFieldsAreOptionalAndIndependent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"ac":[
			{"hex":"abc001","flight":"RYR9UJ","gs":170,"nic":0,"rc":0,"nac_p":0,"sil":0,"version":0,"sil_type":null,"type":"mlat","mlat":["lat","lon"]},
			{"hex":"abc002","flight":"RYR9UJ","gs":170,"nic":null,"rc":-1,"nac_p":12,"sil":"3","version":1.5,"sil_type":false,"type":[],"mlat":[1],"tisb":["lat"]},
			{"hex":"abc003","flight":"RYR9UJ","gs":170,"nic":-1,"rc":65536,"nac_p":null,"sil":4,"version":8,"mlat":[],"tisb":null}
		],"now":1700000000000}`)
	}))
	defer server.Close()
	live, _ := NewLive("adsb.lol", server.Client())
	live.BaseURL = server.URL
	aircraft, err := live.Lookup(context.Background(), callsign("RYR9UJ"))
	if err != nil || len(aircraft) != 3 {
		t.Fatalf("optional metadata rejected valid telemetry: %v, %v", aircraft, err)
	}
	zero := aircraft[0].Navigation
	if zero == nil || zero.ReportType != "mlat" || !slices.Equal(zero.MLATFields, []string{"lat", "lon"}) || zero.SILType != "" {
		t.Fatalf("zero report lost provenance: %+v", zero)
	}
	for _, field := range []*int{zero.NIC, zero.RadiusM, zero.NACp, zero.SIL, zero.ADSBVersion} {
		if field == nil || *field != 0 {
			t.Fatalf("zero field is missing or changed: %+v", zero)
		}
	}
	partial := aircraft[1].Navigation
	if partial == nil || !slices.Equal(partial.TISBFields, []string{"lat"}) || len(partial.MLATFields) != 0 ||
		partial.NIC != nil || partial.RadiusM != nil || partial.NACp != nil || partial.SIL != nil || partial.ADSBVersion != nil ||
		partial.SILType != "" || partial.ReportType != "" {
		t.Fatalf("invalid field retained or valid sibling dropped: %+v", partial)
	}
	if aircraft[2].Navigation != nil || aircraft[2].GroundSpeed == nil || *aircraft[2].GroundSpeed != 170 {
		t.Fatalf("all-invalid optional metadata affected telemetry: %+v", aircraft[2])
	}
}

func TestSelectedProviderLabelsInvalidResponses(t *testing.T) {
	for _, body := range []string{
		`invalid JSON`,
		`{"now":1700000000000}`,
		`{"ac":[],"now":1700000000000,"msg":"Invalid query"}`,
		`{"ac":[{"flight":"RYR9UJ","alt_baro":"invalid"}],"now":1700000000000}`,
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) }))
		live, err := NewLive("adsb.fi", server.Client())
		if err != nil {
			t.Fatal(err)
		}
		live.BaseURL = server.URL
		_, err = live.Lookup(context.Background(), callsign("RYR9UJ"))
		server.Close()
		if err == nil || !strings.HasPrefix(err.Error(), "ADSB.fi:") {
			t.Errorf("incorrect response error attribution for %s: %v", body, err)
		}
	}
}

func TestLiveADSBLOLLAPIKeyHeader(t *testing.T) {
	const dummyKey = "unit-test-key"
	operations := []struct {
		name     string
		wantPath string
		call     func(context.Context, Live) error
	}{
		{
			name: "lookup", wantPath: "/v2/callsign/RYR9UJ",
			call: func(ctx context.Context, live Live) error {
				_, err := live.Lookup(ctx, callsign("RYR9UJ"))
				return err
			},
		},
		{
			name: "lookup nearby", wantPath: "/v2/point/59.33/18.07/25",
			call: func(ctx context.Context, live Live) error {
				_, err := live.LookupNearby(ctx, 59.33, 18.07, 25)
				return err
			},
		},
	}
	keyCases := []struct {
		name, key string
		setKey    bool
		baseURL   string
		wantKey   string
	}{
		{"trimmed", " \t" + dummyKey + " \n", true, "", dummyKey},
		{"empty", "", true, "", ""},
		{"whitespace only", " \t\n ", true, "", ""},
		{"unset", "", false, "", ""},
		{"non-adsb host ignored", dummyKey, true, "https://example.invalid", ""},
	}
	for _, operation := range operations {
		for _, keyCase := range keyCases {
			t.Run(operation.name+"/"+keyCase.name, func(t *testing.T) {
				var gotHeader, gotURL string
				client := &http.Client{Transport: liveRoundTripFunc(func(r *http.Request) (*http.Response, error) {
					gotHeader, gotURL = r.Header.Get("x-api-key"), r.URL.String()
					if r.URL.Path != operation.wantPath {
						t.Errorf("path = %q, want %q", r.URL.Path, operation.wantPath)
					}
					return &http.Response{
						StatusCode: http.StatusOK,
						Body:       io.NopCloser(strings.NewReader(`{"ac":[],"now":1700000000000,"msg":"No error"}`)),
						Header:     make(http.Header),
						Request:    r,
					}, nil
				})}
				options := []LiveOption{}
				if keyCase.setKey {
					options = append(options, WithLiveAPIKey(keyCase.key))
				}
				live, err := NewLive("adsb.lol", client, options...)
				if err != nil {
					t.Fatal(err)
				}
				if keyCase.baseURL != "" {
					live.BaseURL = keyCase.baseURL
				}
				if err := operation.call(context.Background(), live); err != nil {
					t.Fatal(err)
				}
				if gotHeader != keyCase.wantKey {
					t.Errorf("x-api-key header = %q, want %q", gotHeader, keyCase.wantKey)
				}
				if strings.Contains(gotURL, dummyKey) {
					t.Errorf("API key leaked into request URL: %s", gotURL)
				}
			})
		}
	}
}

func TestLiveADSBIFIConfiguredKeyIgnored(t *testing.T) {
	const dummyKey = "unit-test-key"
	operations := []struct {
		name     string
		wantPath string
		call     func(context.Context, Live) error
	}{
		{
			name: "lookup", wantPath: "/api/v2/callsign/RYR9UJ",
			call: func(ctx context.Context, live Live) error {
				_, err := live.Lookup(ctx, callsign("RYR9UJ"))
				return err
			},
		},
		{
			name: "lookup nearby", wantPath: "/api/v3/lat/59.33/lon/18.07/dist/25",
			call: func(ctx context.Context, live Live) error {
				_, err := live.LookupNearby(ctx, 59.33, 18.07, 25)
				return err
			},
		},
	}
	for _, operation := range operations {
		t.Run(operation.name, func(t *testing.T) {
			var gotHeader string
			client := &http.Client{Transport: liveRoundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host != "opendata.adsb.fi" || r.URL.Path != operation.wantPath {
					t.Errorf("unexpected adsb.fi request: %s", r.URL)
				}
				gotHeader = r.Header.Get("x-api-key")
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(`{"ac":[],"now":1700000000000,"msg":"No error"}`)),
					Header:     make(http.Header),
					Request:    r,
				}, nil
			})}
			live, err := NewLive("adsb.fi", client, WithLiveAPIKey(dummyKey))
			if err != nil {
				t.Fatal(err)
			}
			if err := operation.call(context.Background(), live); err != nil {
				t.Fatal(err)
			}
			if gotHeader != "" {
				t.Errorf("adsb.fi received x-api-key: %q", gotHeader)
			}
		})
	}
}

func TestLiveADSBLOLLAPIKeyErrorsRedactedAndRateLimited(t *testing.T) {
	const dummyKey = "unit-test-key"
	t.Run("429 preserves Retry-After", func(t *testing.T) {
		client := &http.Client{Transport: liveRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			if got := r.Header.Get("x-api-key"); got != dummyKey {
				t.Errorf("x-api-key header = %q, want %q", got, dummyKey)
			}
			header := make(http.Header)
			header.Set("Retry-After", "7")
			return &http.Response{StatusCode: http.StatusTooManyRequests, Body: io.NopCloser(strings.NewReader(dummyKey)), Header: header, Request: r}, nil
		})}
		live, err := NewLive("adsb.lol", client, WithLiveAPIKey(dummyKey))
		if err != nil {
			t.Fatal(err)
		}
		_, err = live.Lookup(context.Background(), callsign("RYR9UJ"))
		if err == nil || !Retryable(err) || RetryAfter(err) != 7*time.Second {
			t.Fatalf("rate limit not preserved: %v, retry=%s", err, RetryAfter(err))
		}
		if strings.Contains(err.Error(), dummyKey) {
			t.Fatalf("rate-limit error leaked key: %v", err)
		}
	})
	t.Run("provider message redacted", func(t *testing.T) {
		client := &http.Client{Transport: liveRoundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(`{"ac":[],"now":1700000000000,"msg":"Invalid API key ` + dummyKey + `"}`)),
				Header:     make(http.Header),
			}, nil
		})}
		live, err := NewLive("adsb.lol", client, WithLiveAPIKey(dummyKey))
		if err != nil {
			t.Fatal(err)
		}
		_, err = live.Lookup(context.Background(), callsign("RYR9UJ"))
		if err == nil || strings.Contains(err.Error(), dummyKey) || !strings.Contains(err.Error(), "[redacted]") {
			t.Fatalf("provider message not redacted: %v", err)
		}
	})
	t.Run("transport error redacted", func(t *testing.T) {
		client := &http.Client{Transport: liveRoundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("request failed using " + dummyKey)
		})}
		live, err := NewLive("adsb.lol", client, WithLiveAPIKey(dummyKey))
		if err != nil {
			t.Fatal(err)
		}
		_, err = live.Lookup(context.Background(), callsign("RYR9UJ"))
		if err == nil || strings.Contains(err.Error(), dummyKey) || !strings.Contains(err.Error(), "[redacted]") {
			t.Fatalf("transport error not redacted: %v", err)
		}
	})
}

func TestLiveADSBLOLLAPIKeyRedirectsBlocked(t *testing.T) {
	const dummyKey = "unit-test-key"
	operations := []struct {
		name, path string
		call       func(context.Context, Live) error
	}{
		{
			name: "lookup", path: "/v2/callsign/RYR9UJ",
			call: func(ctx context.Context, live Live) error {
				_, err := live.Lookup(ctx, callsign("RYR9UJ"))
				return err
			},
		},
		{
			name: "nearby", path: "/v2/point/59.33/18.07/25",
			call: func(ctx context.Context, live Live) error {
				_, err := live.LookupNearby(ctx, 59.33, 18.07, 25)
				return err
			},
		},
	}
	statuses := []int{http.StatusMovedPermanently, http.StatusFound, http.StatusTemporaryRedirect, http.StatusPermanentRedirect}
	targets := []struct {
		name, location string
	}{
		{"different host", "https://redirected.example/v2/callsign/RYR9UJ"},
		{"same host", "https://api.adsb.lol/v2/callsign/RYR9UJ"},
	}
	for _, operation := range operations {
		for _, status := range statuses {
			for _, target := range targets {
				t.Run(fmt.Sprintf("%s/%d/%s", operation.name, status, target.name), func(t *testing.T) {
					transport := &liveRedirectTransport{status: status, location: target.location}
					client := &http.Client{Transport: transport}
					live, err := NewLive("adsb.lol", client, WithLiveAPIKey(dummyKey))
					if err != nil {
						t.Fatal(err)
					}
					err = operation.call(context.Background(), live)
					if err == nil {
						t.Fatal("redirected keyed request succeeded")
					}
					if transport.calls != 1 || len(transport.headers) != 1 || transport.headers[0] != dummyKey {
						t.Fatalf("redirect target received request: calls=%d headers=%v urls=%v", transport.calls, transport.headers, transport.urls)
					}
					if !strings.HasPrefix(transport.urls[0], "https://api.adsb.lol"+operation.path) {
						t.Fatalf("unexpected initial URL: %s", transport.urls[0])
					}
					var httpErr *HTTPError
					if !errors.As(err, &httpErr) || httpErr.StatusCode != status || Retryable(err) {
						t.Fatalf("redirect did not fail safely: %v", err)
					}
					if strings.Contains(err.Error(), dummyKey) || strings.Contains(err.Error(), "invalid JSON") {
						t.Fatalf("unsafe redirect error: %v", err)
					}
				})
			}
		}
	}
}

func TestLiveUnkeyedRedirectBehaviorPreserved(t *testing.T) {
	transport := &liveRedirectTransport{
		status:   http.StatusFound,
		location: "https://redirected.example/v2/callsign/RYR9UJ",
	}
	client := &http.Client{Transport: transport}
	live, err := NewLive("adsb.lol", client)
	if err != nil {
		t.Fatal(err)
	}
	aircraft, err := live.Lookup(context.Background(), callsign("RYR9UJ"))
	if err != nil || len(aircraft) != 0 {
		t.Fatalf("unkeyed redirect failed: aircraft=%v err=%v", aircraft, err)
	}
	if transport.calls != 2 || transport.urls[1] != transport.location {
		t.Fatalf("unkeyed redirect did not follow as before: calls=%d urls=%v", transport.calls, transport.urls)
	}
	for i, header := range transport.headers {
		if header != "" {
			t.Fatalf("unkeyed redirect request %d sent x-api-key", i)
		}
	}
}

func TestLiveKeyedRedirectClientIsolation(t *testing.T) {
	const dummyKey = "unit-test-key"
	transport := &liveRedirectTransport{
		status:   http.StatusFound,
		location: "https://redirected.example/v2/callsign/RYR9UJ",
	}
	originalRedirectCalls := 0
	originalRedirect := func(*http.Request, []*http.Request) error {
		originalRedirectCalls++
		return nil
	}
	client := &http.Client{Transport: transport, CheckRedirect: originalRedirect, Timeout: 11 * time.Second}
	live, err := NewLive("adsb.lol", client, WithLiveAPIKey(dummyKey))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := live.Lookup(context.Background(), callsign("RYR9UJ")); err == nil {
		t.Fatal("keyed redirect succeeded")
	}
	if transport.calls != 1 {
		t.Fatalf("redirect followed: calls=%d", transport.calls)
	}
	if client.Transport != transport || client.Timeout != 11*time.Second {
		t.Fatal("original client transport or timeout mutated")
	}
	if err := client.CheckRedirect(nil, nil); err != nil || originalRedirectCalls != 1 {
		t.Fatalf("original client CheckRedirect mutated: err=%v calls=%d", err, originalRedirectCalls)
	}
}

func TestLiveHTTPClientHandlesNilAndCustomClients(t *testing.T) {
	if got := liveHTTPClient(nil, false); got != http.DefaultClient {
		t.Fatal("nil unkeyed client did not fall back to the default client")
	}
	keyedDefault := liveHTTPClient(nil, true)
	if keyedDefault == nil || keyedDefault == http.DefaultClient {
		t.Fatal("nil keyed client was not cloned safely")
	}
	if keyedDefault.Transport != http.DefaultClient.Transport || keyedDefault.Jar != http.DefaultClient.Jar || keyedDefault.Timeout != http.DefaultClient.Timeout {
		t.Fatal("nil keyed client did not preserve default client settings")
	}
	if err := keyedDefault.CheckRedirect(nil, nil); !errors.Is(err, http.ErrUseLastResponse) {
		t.Fatalf("nil keyed client redirect guard = %v", err)
	}

	transport := &liveRedirectTransport{status: http.StatusFound, location: "https://redirected.example/"}
	custom := &http.Client{Transport: transport, Timeout: 9 * time.Second}
	keyedCustom := liveHTTPClient(custom, true)
	if keyedCustom == custom {
		t.Fatal("custom client was mutated instead of cloned")
	}
	if keyedCustom.Transport != transport || keyedCustom.Timeout != 9*time.Second {
		t.Fatal("custom client transport or timeout was not preserved")
	}
	if err := keyedCustom.CheckRedirect(nil, nil); !errors.Is(err, http.ErrUseLastResponse) {
		t.Fatalf("custom keyed client redirect guard = %v", err)
	}
	if custom.CheckRedirect != nil {
		t.Fatal("original custom client CheckRedirect was mutated")
	}
}
