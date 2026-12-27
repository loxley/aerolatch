package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"aerolatch/internal/flight"
	"aerolatch/internal/geo"
)

const adsbLOLAPIKeyHeader = "x-api-key"

type Live struct {
	Client  *http.Client
	BaseURL string
	Service string
	apiKey  string
}

// LiveOption configures optional live-provider behavior.
type LiveOption func(*Live)

// WithLiveAPIKey configures the optional ADSB.lol API key. The key is trimmed
// and ignored for other providers.
func WithLiveAPIKey(key string) LiveOption {
	return func(live *Live) {
		live.apiKey = strings.TrimSpace(key)
	}
}

// NewLive selects a public aircraft API. Both feeds use the same v2 schema.
func NewLive(name string, client *http.Client, options ...LiveOption) (Live, error) {
	live := Live{Client: client}
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "adsb.lol":
		live.BaseURL, live.Service = "https://api.adsb.lol", "ADSB.lol"
	case "adsb.fi":
		live.BaseURL, live.Service = "https://opendata.adsb.fi/api", "ADSB.fi"
	default:
		return Live{}, fmt.Errorf("unknown live-data provider %q; choose adsb.lol or adsb.fi", name)
	}
	for _, option := range options {
		if option != nil {
			option(&live)
		}
	}
	if live.Service != "ADSB.lol" {
		live.apiKey = ""
	}
	return live, nil
}

func (l Live) Name() string {
	if l.Service == "" {
		return "ADSB.lol"
	}
	return l.Service
}

func (l Live) Lookup(ctx context.Context, target flight.Target) ([]flight.Aircraft, error) {
	target, err := flight.NewTarget(target.Kind, target.Value)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", l.Name(), err)
	}
	endpoint := strings.TrimRight(l.BaseURL, "/") + "/v2/" + string(target.Kind) + "/" + url.PathEscape(target.Value)
	return l.fetch(ctx, endpoint, target.Matches, 2<<20)
}

// LookupNearby uses each provider's supported area endpoint. ADSB.fi's v2
// area endpoint is deprecated; v3 uses the same aircraft schema as v2 lookups.
func (l Live) LookupNearby(ctx context.Context, lat, lon float64, radius int) ([]flight.Aircraft, error) {
	if !geo.ValidCoordinates(&lat, &lon) || radius < 1 || radius > 250 {
		return nil, fmt.Errorf("%s: valid coordinates and radius between 1 and 250 nm required", l.Name())
	}
	a, b := strconv.FormatFloat(lat, 'f', -1, 64), strconv.FormatFloat(lon, 'f', -1, 64)
	path := "/v2/point/" + a + "/" + b + "/" + strconv.Itoa(radius)
	if l.Name() == "ADSB.fi" {
		path = "/v3/lat/" + a + "/lon/" + b + "/dist/" + strconv.Itoa(radius)
	}
	return l.fetch(ctx, strings.TrimRight(l.BaseURL, "/")+path, nil, 16<<20)
}

func (l Live) requestAPIKey(endpoint string) string {
	key := strings.TrimSpace(l.apiKey)
	if key == "" || l.Service != "ADSB.lol" {
		return ""
	}
	parsed, err := url.Parse(endpoint)
	if err != nil || !strings.EqualFold(parsed.Hostname(), "api.adsb.lol") {
		return ""
	}
	return key
}

func redactAPIKey(value, key string) string {
	if key == "" {
		return value
	}
	return strings.ReplaceAll(value, key, "[redacted]")
}

func redactAPIKeyError(err error, key string) error {
	if err == nil || key == "" || !strings.Contains(err.Error(), key) {
		return err
	}
	return errors.New(redactAPIKey(err.Error(), key))
}

func liveHTTPClient(client *http.Client, blockRedirects bool) *http.Client {
	if client == nil {
		client = http.DefaultClient
	}
	if !blockRedirects {
		return client
	}
	clone := *client
	clone.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &clone
}

func (l Live) fetch(ctx context.Context, endpoint string, matches func(flight.Aircraft) bool, limit int64) ([]flight.Aircraft, error) {
	apiKey := l.requestAPIKey(endpoint)
	headers := make(http.Header)
	if apiKey != "" {
		headers.Set(adsbLOLAPIKeyHeader, apiKey)
	}
	var data struct {
		Aircraft *[]struct {
			feedNavigation
			Hex          string          `json:"hex"`
			Callsign     string          `json:"flight"`
			Registration string          `json:"r"`
			Type         string          `json:"t"`
			Altitude     json.RawMessage `json:"alt_baro"`
			Latitude     *float64        `json:"lat"`
			Longitude    *float64        `json:"lon"`
			Speed        *float64        `json:"gs"`
			Track        *float64        `json:"track"`
			VerticalRate *float64        `json:"baro_rate"`
			Seen         *float64        `json:"seen"`
			SeenPosition *float64        `json:"seen_pos"`
		} `json:"ac"`
		Now     float64 `json:"now"`
		Message string  `json:"msg"`
	}
	client := liveHTTPClient(l.Client, apiKey != "")
	if err := getJSONLimit(ctx, client, endpoint, l.Name(), &data, limit, headers); err != nil {
		return nil, redactAPIKeyError(err, apiKey)
	}
	if data.Message != "" && data.Message != "No error" {
		return nil, fmt.Errorf("%s: %s", l.Name(), redactAPIKey(data.Message, apiKey))
	}
	if data.Aircraft == nil || data.Now <= 0 {
		return nil, fmt.Errorf("%s: response is missing aircraft data or feed timestamp", l.Name())
	}
	feedTime := time.UnixMilli(int64(data.Now)).UTC()
	result := make([]flight.Aircraft, 0, len(*data.Aircraft))
	for _, raw := range *data.Aircraft {
		// Hex queries deliberately accept missing or changed callsigns, but never
		// an aircraft with a different address. Each lookup has an exact key.
		if matches != nil && !matches(flight.Aircraft{Hex: raw.Hex, Callsign: raw.Callsign, Registration: raw.Registration}) {
			continue
		}
		aircraft := flight.Aircraft{
			Hex: strings.ToLower(strings.TrimSpace(raw.Hex)), Callsign: strings.ToUpper(strings.TrimSpace(raw.Callsign)),
			Registration: strings.ToUpper(strings.TrimSpace(raw.Registration)), Type: raw.Type,
			Latitude: raw.Latitude, Longitude: raw.Longitude,
			GroundSpeed: raw.Speed, Track: raw.Track, VerticalRate: raw.VerticalRate,
			LastContact: observedAt(feedTime, raw.Seen),
			Navigation:  raw.feedNavigation.normalize(),
		}
		if raw.Latitude != nil && raw.Longitude != nil {
			aircraft.PositionUpdated = observedAt(feedTime, raw.SeenPosition)
		}
		if len(raw.Altitude) > 0 && string(raw.Altitude) != "null" {
			if string(raw.Altitude) == `"ground"` {
				ground := true
				aircraft.OnGround = &ground
			} else {
				var altitude float64
				if err := json.Unmarshal(raw.Altitude, &altitude); err != nil {
					return nil, fmt.Errorf("%s: unexpected barometric altitude for %s", l.Name(), raw.Hex)
				}
				ground := false
				aircraft.OnGround = &ground
				aircraft.AltitudeFeet = &altitude
			}
		}
		result = append(result, aircraft)
	}
	return result, nil
}

func observedAt(feedTime time.Time, seconds *float64) *time.Time {
	if seconds == nil || *seconds < 0 || math.IsNaN(*seconds) || math.IsInf(*seconds, 0) || *seconds > float64(365*24*60*60) {
		return nil
	}
	at := feedTime.Add(-time.Duration(*seconds * float64(time.Second)))
	return &at
}
