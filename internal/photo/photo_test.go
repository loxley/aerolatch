package photo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func pngBytes(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	img.Set(0, 0, color.RGBA{R: 200, G: 32, B: 16, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func jpegBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 6))
	img.Set(1, 1, color.RGBA{R: 20, G: 180, B: 60, A: 255})
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func response(req *http.Request, status int, contentType string, body []byte) *http.Response {
	header := make(http.Header)
	if contentType != "" {
		header.Set("Content-Type", contentType)
	}
	return &http.Response{StatusCode: status, Status: http.StatusText(status), Header: header, Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body)), Request: req}
}

func apiJSON(t *testing.T, record map[string]any) []byte {
	t.Helper()
	body, err := json.Marshal(map[string]any{"status": 200, "count": 1, "data": []any{record}})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestLoadRegistrationPrefersRegistrationAndParsesPhoto(t *testing.T) {
	pngData := pngBytes(t, 3, 2)
	var mu sync.Mutex
	var requests []string
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		requests = append(requests, r.URL.Host+r.URL.RequestURI())
		mu.Unlock()
		if r.Header.Get("User-Agent") != userAgent {
			t.Errorf("User-Agent = %q", r.Header.Get("User-Agent"))
		}
		switch r.URL.Host {
		case "airport-data.com":
			if r.URL.Path != "/api/ac_thumb.json" {
				t.Errorf("API path = %q", r.URL.Path)
			}
			q := r.URL.Query()
			if q.Get("r") != "EI-SCA" || q.Get("n") != "1" || q.Has("m") {
				t.Errorf("query = %v, want r=EI-SCA n=1 without m", q)
			}
			return response(r, 200, "application/json", apiJSON(t, map[string]any{
				"image":        "https://images.airport-data.com/photos/EI-SCA.png",
				"link":         "https://airport-data.com/aircraft/photo/123.html",
				"photographer": "Jane Doe",
			})), nil
		case "images.airport-data.com":
			if r.URL.Path != "/photos/EI-SCA.png" || r.Header.Get("Accept") != "image/jpeg, image/png" {
				t.Errorf("image request path=%q accept=%q", r.URL.Path, r.Header.Get("Accept"))
			}
			return response(r, 200, "image/png", pngData), nil
		default:
			t.Fatalf("unexpected host %s", r.URL.Host)
			return nil, nil
		}
	})
	result, err := NewClient(&http.Client{Transport: transport}).Load(context.Background(), " EI-SCA ", "abc123")
	if err != nil {
		t.Fatal(err)
	}
	if result.Image == nil || result.Image.Bounds().Dx() != 3 || result.Image.Bounds().Dy() != 2 {
		t.Fatalf("decoded image = %v", result.Image)
	}
	if result.ImageURL != "https://images.airport-data.com/photos/EI-SCA.png" || result.Link != "https://airport-data.com/aircraft/photo/123.html" || result.Photographer != "Jane Doe" {
		t.Fatalf("photo = %+v", result)
	}
	if len(requests) != 2 || !strings.Contains(requests[0], "r=EI-SCA") || strings.Contains(requests[0], "m=") {
		t.Fatalf("requests = %v", requests)
	}
}

func TestLoadHexOnlyAndRegistrationFallback(t *testing.T) {
	pngData := pngBytes(t, 2, 2)
	t.Run("hex only", func(t *testing.T) {
		var queries []url.Values
		transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "airport-data.com" && r.URL.Path == "/api/ac_thumb.json" {
				queries = append(queries, r.URL.Query())
				return response(r, 200, "application/json", apiJSON(t, map[string]any{
					"image": "https://airport-data.com/photos/abc123.png", "link": "https://airport-data.com/photo/abc123",
				})), nil
			}
			return response(r, 200, "image/png", pngData), nil
		})
		result, err := NewClient(&http.Client{Transport: transport}).Load(context.Background(), "", "abc123")
		if err != nil {
			t.Fatal(err)
		}
		if result.Photographer != "Unknown photographer" {
			t.Fatalf("missing photographer fallback = %q", result.Photographer)
		}
		if len(queries) != 1 || queries[0].Get("m") != "abc123" || queries[0].Get("n") != "1" || queries[0].Has("r") {
			t.Fatalf("queries = %v", queries)
		}
	})

	t.Run("registration failure falls back to hex", func(t *testing.T) {
		var queries []url.Values
		transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "airport-data.com" && r.URL.Path == "/api/ac_thumb.json" {
				queries = append(queries, r.URL.Query())
				if r.URL.Query().Get("r") != "" {
					return response(r, http.StatusNotFound, "application/json", []byte(`{"status":404,"data":[]}`)), nil
				}
				return response(r, 200, "application/json", apiJSON(t, map[string]any{
					"image": "https://airport-data.com/photos/abc123.png", "link": "https://airport-data.com/photo/abc123", "photographer": "Hex Photographer",
				})), nil
			}
			return response(r, 200, "image/png", pngData), nil
		})
		result, err := NewClient(&http.Client{Transport: transport}).Load(context.Background(), "EI-SCA", "abc123")
		if err != nil {
			t.Fatal(err)
		}
		if result.Photographer != "Hex Photographer" || len(queries) != 2 || queries[0].Get("r") != "EI-SCA" || queries[1].Get("m") != "abc123" {
			t.Fatalf("result=%+v queries=%v", result, queries)
		}
	})

	t.Run("missing identity", func(t *testing.T) {
		requests := 0
		c := NewClient(&http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			requests++
			return nil, errors.New("unexpected request")
		})})
		if _, err := c.Load(context.Background(), "  ", " "); err == nil {
			t.Fatal("missing identity accepted")
		}
		if requests != 0 {
			t.Fatalf("missing identity made %d requests", requests)
		}
		if _, err := (*Client)(nil).Load(context.Background(), "EI-SCA", ""); err == nil {
			t.Fatal("nil client accepted")
		}
	})
}

func containsControlOrFormat(value string) bool {
	for _, r := range value {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return true
		}
	}
	return false
}

func TestLoadAcceptsJPEGAndSanitizesCreditFields(t *testing.T) {
	jpgData := jpegBytes(t)
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "airport-data.com" && r.URL.Path == "/api/ac_thumb.json" {
			return response(r, 200, "application/json", apiJSON(t, map[string]any{
				"image":        "https://airport-data.com/photo.jpg",
				"link":         "https://airport-data.com/photo/123",
				"photographer": "\x1b[31mJane\x1b[0m\nDoe\t\u202e\u2066\u200b\u2069\u200e\ufeff",
			})), nil
		}
		return response(r, 200, "image/jpeg", jpgData), nil
	})
	result, err := NewClient(&http.Client{Transport: transport}).Load(context.Background(), "EI-SCA", "")
	if err != nil {
		t.Fatal(err)
	}
	if result.Photographer != "Jane Doe" {
		t.Fatalf("sanitized photographer = %q", result.Photographer)
	}
	if result.Link != "https://airport-data.com/photo/123" {
		t.Fatalf("sanitized link = %q", result.Link)
	}
	if containsControlOrFormat(result.Photographer) || containsControlOrFormat(result.Link) || containsControlOrFormat(result.ImageURL) {
		t.Fatalf("result retained control/format rune: %+v", result)
	}
	if result.Image == nil || result.Image.Bounds().Dx() != 8 || result.Image.Bounds().Dy() != 6 {
		t.Fatalf("jpeg image = %v", result.Image)
	}
}

func TestLoadRejectsUnsafePhotoURLs(t *testing.T) {
	badURLs := []string{
		"http://airport-data.com/photo.jpg",
		"https://evil.example/photo.jpg",
		"https://airport-data.com.evil.example/photo.jpg",
		"https://evilairport-data.com/photo.jpg",
		"https://user@airport-data.com/photo.jpg",
		"https://user:pass@airport-data.com/photo.jpg",
		"not a url",
		"https://airport-data.com/",
		"https://airport-data.com/photo\u202e.jpg",
		"https://airport-data.com/photo\u2066.jpg",
		"https://airport-data.com/photo\u200b.jpg",
		"https://airport-data.com/photo\u200e.jpg",
		"https://airport-data.com/photo\u2069.jpg",
		"https://airport-data.com/photo\n.jpg",
		"https://airport-data.com/photo\t.jpg",
		"https://airport-data.com/photo\x1b[31m.jpg",
	}
	for _, raw := range badURLs {
		t.Run(fmt.Sprintf("%q", raw), func(t *testing.T) {
			requests := 0
			transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
				requests++
				if requests > 1 {
					t.Fatalf("unsafe URL caused follow-up request: %s", r.URL)
				}
				return response(r, 200, "application/json", apiJSON(t, map[string]any{"image": raw, "photographer": "Bad"})), nil
			})
			if _, err := NewClient(&http.Client{Transport: transport}).Load(context.Background(), "EI-SCA", ""); err == nil {
				t.Fatal("unsafe photo URL accepted")
			}
			if requests != 1 {
				t.Fatalf("unsafe photo URL made %d requests, want only the API request", requests)
			}
		})
	}
	badLinks := []string{
		"https://evil.example/page",
		"https://airport-data.com/page\u202e",
		"https://airport-data.com/page\u2066",
		"https://airport-data.com/page\u200b",
		"https://airport-data.com/page\u2069",
		"https://airport-data.com/page\n",
		"https://airport-data.com/page\x1b[31m",
	}
	for _, rawLink := range badLinks {
		t.Run("unsafe page link "+fmt.Sprintf("%q", rawLink), func(t *testing.T) {
			requests := 0
			transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
				requests++
				if requests > 1 {
					t.Fatalf("unsafe page link caused image fetch: %s", r.URL)
				}
				return response(r, 200, "application/json", apiJSON(t, map[string]any{
					"image": "https://airport-data.com/photo.jpg", "link": rawLink,
				})), nil
			})
			if _, err := NewClient(&http.Client{Transport: transport}).Load(context.Background(), "EI-SCA", ""); err == nil {
				t.Fatal("unsafe photo page link accepted")
			}
			if requests != 1 {
				t.Fatalf("unsafe page link made %d requests, want only the API request", requests)
			}
		})
	}
	for _, raw := range []string{
		"https://airport-data.com/photo.jpg",
		"https://images.airport-data.com/photo.jpg",
		"https://cdn.sub.airport-data.com/photo.jpg",
	} {
		if _, err := validateAirportDataURL(raw); err != nil {
			t.Fatalf("valid URL %q rejected: %v", raw, err)
		}
	}
}

func TestLoadRejectsUnsafeRedirects(t *testing.T) {
	pngData := pngBytes(t, 2, 2)
	cases := []struct {
		name     string
		location string
	}{
		{"other host", "https://evil.example/photo.png"},
		{"http scheme", "http://airport-data.com/photo.png"},
		{"userinfo", "https://user@airport-data.com/photo.png"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			requests := 0
			transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
				requests++
				if requests == 1 {
					return response(r, 200, "application/json", apiJSON(t, map[string]any{"image": "https://airport-data.com/photo.png"})), nil
				}
				if requests == 2 {
					header := make(http.Header)
					header.Set("Location", tc.location)
					return &http.Response{StatusCode: http.StatusFound, Status: "302 Found", Header: header, Body: io.NopCloser(strings.NewReader("")), ContentLength: 0, Request: r}, nil
				}
				return response(r, 200, "image/png", pngData), nil
			})
			if _, err := NewClient(&http.Client{Transport: transport}).Load(context.Background(), "EI-SCA", ""); err == nil {
				t.Fatal("unsafe redirect accepted")
			}
		})
	}

	t.Run("allowed same-host redirect", func(t *testing.T) {
		requests := 0
		transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			requests++
			if r.Host == "airport-data.com" && r.URL.Path == "/api/ac_thumb.json" {
				return response(r, 200, "application/json", apiJSON(t, map[string]any{"image": "https://airport-data.com/old.png"})), nil
			}
			if r.URL.Path == "/old.png" {
				header := make(http.Header)
				header.Set("Location", "https://images.airport-data.com/new.png")
				return &http.Response{StatusCode: http.StatusFound, Status: "302 Found", Header: header, Body: io.NopCloser(strings.NewReader("")), ContentLength: 0, Request: r}, nil
			}
			return response(r, 200, "image/png", pngData), nil
		})
		if _, err := NewClient(&http.Client{Transport: transport}).Load(context.Background(), "EI-SCA", ""); err != nil {
			t.Fatalf("allowed redirect failed: %v", err)
		}
	})
}

func TestLoadValidatesImageContentSizeAndDimensions(t *testing.T) {
	transportFor := func(contentType string, body []byte) *http.Client {
		return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "airport-data.com" && r.URL.Path == "/api/ac_thumb.json" {
				return response(r, 200, "application/json", apiJSON(t, map[string]any{"image": "https://airport-data.com/photo.img", "photographer": "P"})), nil
			}
			return response(r, 200, contentType, body), nil
		})}
	}
	t.Run("content type allowlist", func(t *testing.T) {
		pngData := pngBytes(t, 2, 2)
		for _, contentType := range []string{"text/html", "application/octet-stream", "image/gif", ""} {
			if _, err := NewClient(transportFor(contentType, pngData)).Load(context.Background(), "EI", ""); err == nil {
				t.Fatalf("content type %q accepted", contentType)
			}
		}
		if _, err := NewClient(transportFor("image/png; charset=binary", pngData)).Load(context.Background(), "EI", ""); err != nil {
			t.Fatalf("png content type rejected: %v", err)
		}
	})
	t.Run("oversized body", func(t *testing.T) {
		oversized := bytes.Repeat([]byte{0x89}, maxResponseBytes+1)
		if _, err := NewClient(transportFor("image/png", oversized)).Load(context.Background(), "EI", ""); err == nil || !strings.Contains(err.Error(), "exceeds") {
			t.Fatalf("oversized image error = %v", err)
		}
		header := http.Header{}
		header.Set("Content-Type", "image/png")
		_ = header
	})
	t.Run("malformed image", func(t *testing.T) {
		if _, err := NewClient(transportFor("image/png", []byte("not a png"))).Load(context.Background(), "EI", ""); err == nil {
			t.Fatal("malformed image accepted")
		}
	})
	t.Run("max dimension before decode", func(t *testing.T) {
		data := pngBytes(t, maxImageDimension+1, 1)
		if _, err := NewClient(transportFor("image/png", data)).Load(context.Background(), "EI", ""); err == nil || !strings.Contains(err.Error(), "dimension") {
			t.Fatalf("oversized dimension error = %v", err)
		}
	})
	t.Run("pixel count before decode", func(t *testing.T) {
		data := pngBytes(t, 2049, 2049)
		if _, err := NewClient(transportFor("image/png", data)).Load(context.Background(), "EI", ""); err == nil || !strings.Contains(err.Error(), "pixel") {
			t.Fatalf("oversized pixel error = %v", err)
		}
	})
}

func TestLoadCancellationTimeoutAndRateLimitNoRetries(t *testing.T) {
	t.Run("pre-cancelled context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		requests := 0
		c := NewClient(&http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			requests++
			return response(r, 200, "application/json", []byte(`{}`)), nil
		})})
		if _, err := c.Load(ctx, "EI-SCA", ""); !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled error = %v", err)
		}
		if requests != 0 {
			t.Fatalf("cancelled lookups made %d requests", requests)
		}
	})
	t.Run("bounded timeout", func(t *testing.T) {
		requests := 0
		c := NewClient(&http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			requests++
			<-r.Context().Done()
			return nil, r.Context().Err()
		})})
		c.Timeout = 20 * time.Millisecond
		if _, err := c.Load(context.Background(), "EI-SCA", "abc123"); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("timeout error = %v", err)
		}
		if requests != 1 {
			t.Fatalf("timeout made %d requests, want 1 (no fallback/retry after deadline)", requests)
		}
	})
	t.Run("rate limit does not fallback or retry", func(t *testing.T) {
		var queries []url.Values
		c := NewClient(&http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			queries = append(queries, r.URL.Query())
			return response(r, http.StatusTooManyRequests, "application/json", []byte(`{}`)), nil
		})})
		_, err := c.Load(context.Background(), "EI-SCA", "abc123")
		var statusErr *HTTPError
		if !errors.As(err, &statusErr) || statusErr.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("rate limit error = %v", err)
		}
		if len(queries) != 1 || queries[0].Get("r") != "EI-SCA" {
			t.Fatalf("rate limit queries = %v, want only registration", queries)
		}
	})
	t.Run("empty data response", func(t *testing.T) {
		c := NewClient(&http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return response(r, 200, "application/json", []byte(`{"status":200,"count":0,"data":[]}`)), nil
		})})
		if _, err := c.Load(context.Background(), "EI-SCA", ""); !errors.Is(err, ErrNotFound) {
			t.Fatalf("empty response error = %v", err)
		}
	})
}

func TestParseRecordShapes(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{"data array", `{"data":[{"image":"https://airport-data.com/a.jpg","photographer":"A"}]}`, "A"},
		{"data object", `{"data":{"image":"https://airport-data.com/b.jpg","photographer":"B"}}`, "B"},
		{"top level record", `{"image":"https://airport-data.com/c.jpg","photographer":"C"}`, "C"},
		{"top level array", `[{"image":"https://airport-data.com/d.jpg","photographer":"D"}]`, "D"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			record, err := parseRecord([]byte(tc.body))
			if err != nil {
				t.Fatal(err)
			}
			if record.Photographer != tc.want {
				t.Fatalf("photographer = %q, want %q", record.Photographer, tc.want)
			}
		})
	}
	if _, err := parseRecord([]byte(`{`)); err == nil {
		t.Fatal("malformed JSON accepted")
	}
	if _, err := parseRecord([]byte(`{"data":[],"image":""}`)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("empty record error = %v", err)
	}
}
