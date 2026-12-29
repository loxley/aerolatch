// Package photo fetches optional aircraft photographs from Airport-Data.com
// for the live Track TUI. It uses only the public ac_thumb JSON endpoint and
// validates every returned media URL before fetching or decoding bytes.
package photo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/x/ansi"
)

const (
	// AirportDataURL is the sole supported photo lookup endpoint.
	AirportDataURL = "https://airport-data.com/api/ac_thumb.json"

	maxResponseBytes     = 2 << 20
	maxImageDimension    = 4096
	maxImagePixels       = 4_000_000
	maxRedirects         = 5
	defaultRequestLimit  = 10 * time.Second
	userAgent            = "aerolatch-cli/0.1"
	fallbackPhotographer = "Unknown photographer"
)

// ErrNotFound reports an empty Airport-Data.com response.
var ErrNotFound = errors.New("airport-data: no matching photo")

// HTTPError reports a non-200 Airport-Data.com response.
type HTTPError struct {
	StatusCode int
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("airport-data: HTTP %d %s", e.StatusCode, http.StatusText(e.StatusCode))
}

// Photo is one validated Airport-Data.com aircraft photograph.
type Photo struct {
	Image        image.Image
	ImageURL     string
	Link         string
	Photographer string
}

// Client performs one bounded photo lookup per Load call. It supports an
// injected HTTP client for offline tests and bounded caller contexts.
type Client struct {
	HTTP    *http.Client
	Timeout time.Duration
}

// NewClient creates a photo client using httpClient (or http.DefaultClient).
func NewClient(httpClient *http.Client) *Client {
	return &Client{HTTP: httpClient}
}

type candidate struct {
	param string
	value string
}

type imageRecord struct {
	Image        string `json:"image"`
	Link         string `json:"link"`
	Photographer string `json:"photographer"`
}

// Load looks up a photograph by registration first and falls back to mode-s
// hex when registration is absent or its lookup fails. It makes no automatic
// retry of the same identifier.
func (c *Client) Load(ctx context.Context, registration, hex string) (Photo, error) {
	if c == nil {
		return Photo{}, errors.New("airport-data: photo client is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = defaultRequestLimit
	}
	loadCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := loadCtx.Err(); err != nil {
		return Photo{}, err
	}

	reg := strings.TrimSpace(registration)
	modeS := strings.TrimSpace(hex)
	var candidates []candidate
	if reg != "" {
		candidates = append(candidates, candidate{param: "r", value: reg})
	}
	if modeS != "" {
		candidates = append(candidates, candidate{param: "m", value: modeS})
	}
	if len(candidates) == 0 {
		return Photo{}, errors.New("airport-data: no registration or mode-s hex")
	}

	var lastErr error
	for _, candidate := range candidates {
		photo, err := c.lookup(loadCtx, candidate)
		if err == nil {
			return photo, nil
		}
		if loadCtx.Err() != nil {
			return Photo{}, loadCtx.Err()
		}
		var statusErr *HTTPError
		if errors.As(err, &statusErr) && statusErr.StatusCode == http.StatusTooManyRequests {
			return Photo{}, err
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = ErrNotFound
	}
	return Photo{}, lastErr
}

func (c *Client) lookup(ctx context.Context, candidate candidate) (Photo, error) {
	u, err := url.Parse(AirportDataURL)
	if err != nil {
		return Photo{}, fmt.Errorf("airport-data: invalid endpoint: %w", err)
	}
	query := u.Query()
	query.Set(candidate.param, candidate.value)
	query.Set("n", "1")
	u.RawQuery = query.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return Photo{}, fmt.Errorf("airport-data: request: %w", err)
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := c.client().Do(req)
	if err != nil {
		return Photo{}, fmt.Errorf("airport-data: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Photo{}, &HTTPError{StatusCode: resp.StatusCode}
	}
	if resp.ContentLength > maxResponseBytes {
		return Photo{}, fmt.Errorf("airport-data: response exceeds %d MiB", maxResponseBytes>>20)
	}
	body, err := readBounded(resp.Body, maxResponseBytes)
	if err != nil {
		return Photo{}, err
	}
	record, err := parseRecord(body)
	if err != nil {
		return Photo{}, err
	}
	imageURL, err := validateAirportDataURL(record.Image)
	if err != nil {
		return Photo{}, err
	}
	link := ""
	if rawLink := record.Link; rawLink != "" {
		if bad, unsafe := firstUnsafeURLRune(rawLink); unsafe {
			return Photo{}, fmt.Errorf("airport-data: invalid photo page link: URL contains unsafe control or format character %U", bad)
		}
		if strings.TrimSpace(rawLink) != "" {
			parsedLink, err := validateAirportDataURL(rawLink)
			if err != nil {
				return Photo{}, fmt.Errorf("airport-data: invalid photo page link: %w", err)
			}
			link = parsedLink.String()
		}
	}
	imageBytes, err := c.fetchImage(ctx, imageURL)
	if err != nil {
		return Photo{}, err
	}
	decoded, err := decodeImage(imageBytes)
	if err != nil {
		return Photo{}, err
	}
	photographer := sanitizeText(record.Photographer)
	if photographer == "" {
		photographer = fallbackPhotographer
	}
	return Photo{
		Image:        decoded,
		ImageURL:     imageURL.String(),
		Link:         link,
		Photographer: photographer,
	}, nil
}

func (c *Client) fetchImage(ctx context.Context, imageURL *url.URL) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, imageURL.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("airport-data: image request: %w", err)
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "image/jpeg, image/png")
	resp, err := c.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("airport-data: image: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, &HTTPError{StatusCode: resp.StatusCode}
	}
	mediaType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || (mediaType != "image/jpeg" && mediaType != "image/png") {
		return nil, fmt.Errorf("airport-data: unsupported image content type %q", resp.Header.Get("Content-Type"))
	}
	if resp.ContentLength > maxResponseBytes {
		return nil, fmt.Errorf("airport-data: response exceeds %d MiB", maxResponseBytes>>20)
	}
	return readBounded(resp.Body, maxResponseBytes)
}

func (c *Client) client() *http.Client {
	base := c.HTTP
	if base == nil {
		base = http.DefaultClient
	}
	clone := *base
	existing := base.CheckRedirect
	clone.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxRedirects {
			return errors.New("airport-data: too many redirects")
		}
		if _, err := validateAirportDataURL(req.URL.String()); err != nil {
			return err
		}
		if existing != nil {
			return existing(req, via)
		}
		return nil
	}
	return &clone
}

func parseRecord(body []byte) (imageRecord, error) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) > 0 && trimmed[0] == '[' {
		var records []imageRecord
		if err := json.Unmarshal(trimmed, &records); err != nil {
			return imageRecord{}, fmt.Errorf("airport-data: invalid JSON response: %w", err)
		}
		if len(records) > 0 {
			return records[0], nil
		}
		return imageRecord{}, ErrNotFound
	}
	var root struct {
		Data         json.RawMessage `json:"data"`
		Image        string          `json:"image"`
		Link         string          `json:"link"`
		Photographer string          `json:"photographer"`
	}
	if err := json.Unmarshal(body, &root); err != nil {
		return imageRecord{}, fmt.Errorf("airport-data: invalid JSON response: %w", err)
	}
	if len(root.Data) > 0 && string(root.Data) != "null" {
		var records []imageRecord
		if err := json.Unmarshal(root.Data, &records); err == nil {
			if len(records) > 0 {
				return records[0], nil
			}
		}
		var one imageRecord
		if err := json.Unmarshal(root.Data, &one); err == nil && one.Image != "" {
			return one, nil
		}
	}
	if strings.TrimSpace(root.Image) != "" {
		return imageRecord{Image: root.Image, Link: root.Link, Photographer: root.Photographer}, nil
	}
	var records []imageRecord
	if err := json.Unmarshal(body, &records); err == nil && len(records) > 0 {
		return records[0], nil
	}
	return imageRecord{}, ErrNotFound
}

func readBounded(reader io.Reader, limit int64) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, fmt.Errorf("airport-data: read response: %w", err)
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("airport-data: response exceeds %d MiB", limit>>20)
	}
	return body, nil
}

func validateAirportDataURL(raw string) (*url.URL, error) {
	if bad, unsafe := firstUnsafeURLRune(raw); unsafe {
		return nil, fmt.Errorf("airport-data: URL contains unsafe control or format character %U", bad)
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("airport-data: invalid media URL: %w", err)
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return nil, errors.New("airport-data: media URL must use HTTPS")
	}
	if u.User != nil {
		return nil, errors.New("airport-data: media URL must not contain user information")
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host != "airport-data.com" && !strings.HasSuffix(host, ".airport-data.com") {
		return nil, fmt.Errorf("airport-data: media URL host %q is not allowed", u.Hostname())
	}
	if u.Path == "" || u.Path == "/" {
		return nil, errors.New("airport-data: media URL has no path")
	}
	return u, nil
}

func decodeImage(data []byte) (image.Image, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("airport-data: invalid image: %w", err)
	}
	if format != "jpeg" && format != "png" {
		return nil, fmt.Errorf("airport-data: unsupported image format %q", format)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, errors.New("airport-data: image has invalid dimensions")
	}
	if cfg.Width > maxImageDimension || cfg.Height > maxImageDimension {
		return nil, fmt.Errorf("airport-data: image dimension %dx%d exceeds %d", cfg.Width, cfg.Height, maxImageDimension)
	}
	if int64(cfg.Width)*int64(cfg.Height) > maxImagePixels {
		return nil, fmt.Errorf("airport-data: image pixel count %d exceeds %d", int64(cfg.Width)*int64(cfg.Height), maxImagePixels)
	}
	decoded, decodedFormat, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("airport-data: decode image: %w", err)
	}
	if decodedFormat != "jpeg" && decodedFormat != "png" {
		return nil, fmt.Errorf("airport-data: unsupported decoded image format %q", decodedFormat)
	}
	return decoded, nil
}

func firstUnsafeURLRune(value string) (rune, bool) {
	for _, r := range value {
		if isUnsafeControlOrFormat(r) {
			return r, true
		}
	}
	return 0, false
}

func isUnsafeControlOrFormat(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
}

func sanitizeText(value string) string {
	value = ansi.Strip(value)
	value = strings.Map(func(r rune) rune {
		if isUnsafeControlOrFormat(r) {
			return ' '
		}
		return r
	}, value)
	return strings.TrimSpace(value)
}
