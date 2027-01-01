package geodata

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"
)

// PinnedCountrySource is the pinned Natural Earth v5.1.2 country source.
var PinnedCountrySource = SourceSpec{
	Name:     "countries",
	Filename: "ne_50m_admin_0_countries.geojson",
	URL:      "https://raw.githubusercontent.com/nvkelso/natural-earth-vector/v5.1.2/geojson/ne_50m_admin_0_countries.geojson",
	Size:     3083490,
	SHA256:   "3e458fc036ad0a66411f2c1e6cac49c5d7bfb81cb1123bc513b22511a2b7fdeb",
}

// CountryStats reports deterministic country asset generation measurements.
type CountryStats struct {
	Countries     int
	Polygons      int
	Rings         int
	Points        int
	RawBytes      int
	EncodedBytes  int
	EncodedSHA256 string
	SourceBytes   int
}

type countryProperties struct {
	Name   string   `json:"NAME"`
	Admin  string   `json:"ADMIN"`
	ADM0A3 string   `json:"ADM0_A3"`
	ISOA3  string   `json:"ISO_A3"`
	LabelX *float64 `json:"LABEL_X"`
	LabelY *float64 `json:"LABEL_Y"`
}

// GenerateCountriesAsset converts the pinned country GeoJSON source into the
// compact country asset without reading any existing asset.
func GenerateCountriesAsset(countryData []byte) ([]byte, CountryStats, error) {
	countries, err := parseCountries(countryData)
	if err != nil {
		return nil, CountryStats{}, err
	}
	encoded, rawLen, err := encodeCountries(countries)
	if err != nil {
		return nil, CountryStats{}, err
	}
	stats := CountryStats{
		Countries:    len(countries),
		RawBytes:     rawLen,
		EncodedBytes: len(encoded),
		SourceBytes:  len(countryData),
	}
	for _, country := range countries {
		stats.Polygons += len(country.polygons)
		for _, polygon := range country.polygons {
			stats.Rings += len(polygon.rings)
			for _, ring := range polygon.rings {
				stats.Points += len(ring.coords) / 2
			}
		}
	}
	sum := sha256.Sum256(encoded)
	stats.EncodedSHA256 = hex.EncodeToString(sum[:])
	return encoded, stats, nil
}

// WritePinnedCountriesAsset verifies the pinned country source, generates the
// country asset from it, and writes it to outPath.
func WritePinnedCountriesAsset(countryPath, outPath string) (CountryStats, error) {
	return writePinnedCountriesAsset(countryPath, outPath, PinnedCountrySource)
}

func writePinnedCountriesAsset(countryPath, outPath string, source SourceSpec) (CountryStats, error) {
	data, err := os.ReadFile(countryPath)
	if err != nil {
		return CountryStats{}, fmt.Errorf("read country source: %w", err)
	}
	if err := verifySource(source, data); err != nil {
		return CountryStats{}, fmt.Errorf("verify country source: %w", err)
	}
	asset, stats, err := GenerateCountriesAsset(data)
	if err != nil {
		return CountryStats{}, err
	}
	if err := writeAsset(outPath, asset); err != nil {
		return CountryStats{}, err
	}
	return stats, nil
}

func parseCountries(data []byte) ([]encodedCountry, error) {
	doc, err := parseDocument(data)
	if err != nil {
		return nil, fmt.Errorf("parse country source: %w", err)
	}
	countries := make([]encodedCountry, 0, len(doc.Features))
	for _, feature := range doc.Features {
		if feature.Geometry == nil {
			return nil, fmt.Errorf("country feature has no geometry")
		}
		var props countryProperties
		if err := json.Unmarshal(feature.Properties, &props); err != nil {
			return nil, fmt.Errorf("decode country properties: %w", err)
		}
		name, err := countryDisplayName(props)
		if err != nil {
			return nil, err
		}
		id, err := countryStableID(props)
		if err != nil {
			return nil, err
		}
		if props.LabelX == nil || props.LabelY == nil {
			return nil, fmt.Errorf("country %q missing LABEL_X or LABEL_Y", id)
		}
		if math.IsNaN(*props.LabelX) || math.IsNaN(*props.LabelY) ||
			math.IsInf(*props.LabelX, 0) || math.IsInf(*props.LabelY, 0) ||
			*props.LabelX < -180 || *props.LabelX > 180 ||
			*props.LabelY < -90 || *props.LabelY > 90 {
			return nil, fmt.Errorf("country %q has invalid label anchor", id)
		}
		anchorLon := int32(math.Round(*props.LabelX * coordScale))
		anchorLat := int32(math.Round(*props.LabelY * coordScale))
		if !validQuantized(int64(anchorLon), int64(anchorLat)) {
			return nil, fmt.Errorf("country %q label anchor out of range", id)
		}
		polygons, err := parseCountryGeometry(feature.Geometry, id)
		if err != nil {
			return nil, err
		}
		if len(polygons) == 0 {
			return nil, fmt.Errorf("country %q has no valid polygons", id)
		}
		countries = append(countries, encodedCountry{
			id:        id,
			name:      name,
			anchorLon: anchorLon,
			anchorLat: anchorLat,
			polygons:  polygons,
		})
	}
	return countries, nil
}

func countryStableID(props countryProperties) (string, error) {
	for _, candidate := range []string{props.ADM0A3, props.ISOA3} {
		id := strings.TrimSpace(candidate)
		if id == "" {
			continue
		}
		if err := validateCountryID(id); err != nil {
			return "", err
		}
		return id, nil
	}
	return "", fmt.Errorf("country feature has no ADM0_A3 or ISO_A3 id")
}

func countryDisplayName(props countryProperties) (string, error) {
	name, err := sanitizeCountryDisplayName(props.Name)
	if err != nil {
		return "", err
	}
	if name != "" {
		return name, nil
	}
	name, err = sanitizeCountryDisplayName(props.Admin)
	if err != nil {
		return "", err
	}
	if name == "" {
		return "", fmt.Errorf("country feature has no usable NAME or ADMIN")
	}
	return name, nil
}

func sanitizeCountryDisplayName(value string) (string, error) {
	if !utf8.ValidString(value) {
		return "", fmt.Errorf("country display name is not valid UTF-8")
	}
	var b strings.Builder
	pendingSpace := false
	for _, r := range value {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			if b.Len() > 0 {
				pendingSpace = true
			}
			continue
		}
		if pendingSpace {
			b.WriteByte(' ')
			pendingSpace = false
		}
		b.WriteRune(r)
	}
	return b.String(), nil
}

func parseCountryGeometry(geometry *geoJSONGeometry, id string) ([]encodedCountryPolygon, error) {
	switch geometry.Type {
	case "Polygon":
		var rings [][][]float64
		if err := json.Unmarshal(geometry.Coordinates, &rings); err != nil {
			return nil, fmt.Errorf("decode country polygon %q: %w", id, err)
		}
		rawRings, err := decodeCountryRings(rings)
		if err != nil {
			return nil, fmt.Errorf("country %q: %w", id, err)
		}
		polygon, ok, err := processCountryPolygon(rawRings)
		if err != nil {
			return nil, fmt.Errorf("country %q: %w", id, err)
		}
		if !ok {
			return nil, nil
		}
		return []encodedCountryPolygon{polygon}, nil
	case "MultiPolygon":
		var polygons [][][][]float64
		if err := json.Unmarshal(geometry.Coordinates, &polygons); err != nil {
			return nil, fmt.Errorf("decode country multipolygon %q: %w", id, err)
		}
		result := make([]encodedCountryPolygon, 0, len(polygons))
		for _, rings := range polygons {
			rawRings, err := decodeCountryRings(rings)
			if err != nil {
				return nil, fmt.Errorf("country %q: %w", id, err)
			}
			polygon, ok, err := processCountryPolygon(rawRings)
			if err != nil {
				return nil, fmt.Errorf("country %q: %w", id, err)
			}
			if ok {
				result = append(result, polygon)
			}
		}
		return result, nil
	default:
		return nil, fmt.Errorf("unsupported country geometry type %q", geometry.Type)
	}
}

func decodeCountryRings(rings [][][]float64) ([][]rawPoint, error) {
	result := make([][]rawPoint, 0, len(rings))
	for _, ring := range rings {
		points, err := decodePositions(ring)
		if err != nil {
			return nil, err
		}
		result = append(result, points)
	}
	return result, nil
}

func processCountryPolygon(rings [][]rawPoint) (encodedCountryPolygon, bool, error) {
	if len(rings) == 0 {
		return encodedCountryPolygon{}, false, nil
	}
	var encodedRings []encodedCountryRing
	for i, ring := range rings {
		pieces, err := processCountryRawRing(ring)
		if err != nil {
			return encodedCountryPolygon{}, false, err
		}
		if i == 0 {
			if len(pieces) == 0 {
				return encodedCountryPolygon{}, false, nil
			}
			encodedRings = append(encodedRings, pieces...)
			continue
		}
		encodedRings = append(encodedRings, pieces...)
	}
	if len(encodedRings) == 0 {
		return encodedCountryPolygon{}, false, nil
	}
	return encodedCountryPolygon{rings: encodedRings}, true, nil
}

func processCountryRawRing(input []rawPoint) ([]encodedCountryRing, error) {
	if len(input) == 0 {
		return nil, nil
	}
	points := append([]rawPoint(nil), input...)
	if points[0] != points[len(points)-1] {
		points = append(points, points[0])
	}
	if len(points) < 4 {
		return nil, nil
	}
	crossed := false
	for i := 1; i < len(points); i++ {
		if math.Abs(points[i].lon-points[i-1].lon) > 180 {
			crossed = true
			break
		}
	}
	pieces := [][]rawPoint{points}
	if crossed {
		pieces = splitCountryRingAtDateline(points)
	}
	var rings []encodedCountryRing
	for _, piece := range pieces {
		ring, ok, err := quantizeCountryRing(piece)
		if err != nil {
			return nil, err
		}
		if ok {
			rings = append(rings, ring)
		}
	}
	return rings, nil
}

func quantizeCountryRing(points []rawPoint) (encodedCountryRing, bool, error) {
	if len(points) == 0 {
		return encodedCountryRing{}, false, nil
	}
	closed := append([]rawPoint(nil), points...)
	if closed[0] != closed[len(closed)-1] {
		closed = append(closed, closed[0])
	}
	coords := make([]int32, 0, len(closed)*2)
	var prevLon, prevLat int32
	hasPrev := false
	for _, point := range closed {
		lon := int32(math.Round(point.lon * coordScale))
		lat := int32(math.Round(point.lat * coordScale))
		if !validQuantized(int64(lon), int64(lat)) {
			return encodedCountryRing{}, false, fmt.Errorf("quantized country coordinate out of range (%v, %v)", point.lon, point.lat)
		}
		if hasPrev && lon == prevLon && lat == prevLat {
			continue
		}
		coords = append(coords, lon, lat)
		prevLon, prevLat = lon, lat
		hasPrev = true
	}
	if len(coords) < 8 || coords[0] != coords[len(coords)-2] || coords[1] != coords[len(coords)-1] {
		return encodedCountryRing{}, false, nil
	}
	if ringArea2(coords) == 0 {
		return encodedCountryRing{}, false, nil
	}
	return encodedCountryRing{coords: coords}, true, nil
}

func splitCountryRingAtDateline(points []rawPoint) [][]rawPoint {
	unwrapped := make([]rawPoint, len(points))
	unwrapped[0] = points[0]
	prevRawLon := points[0].lon
	prevUnwrapped := points[0].lon
	minLon, maxLon := prevUnwrapped, prevUnwrapped
	for i := 1; i < len(points); i++ {
		rawLon := points[i].lon
		delta := rawLon - prevRawLon
		if delta > 180 {
			delta -= 360
		} else if delta < -180 {
			delta += 360
		}
		lon := prevUnwrapped + delta
		unwrapped[i] = rawPoint{lon: lon, lat: points[i].lat}
		prevRawLon = rawLon
		prevUnwrapped = lon
		if lon < minLon {
			minLon = lon
		}
		if lon > maxLon {
			maxLon = lon
		}
	}
	if math.Abs(unwrapped[len(unwrapped)-1].lon-unwrapped[0].lon) > 1e-6 {
		return nil
	}
	kMin := int(math.Ceil((-180 - maxLon) / 360))
	kMax := int(math.Floor((180 - minLon) / 360))
	var pieces [][]rawPoint
	for k := kMin; k <= kMax; k++ {
		shift := float64(k) * 360
		shifted := make([]rawPoint, len(unwrapped))
		for i, point := range unwrapped {
			shifted[i] = rawPoint{lon: point.lon + shift, lat: point.lat}
		}
		clipped := clipCountryRingLongitude(shifted, -180, 180)
		if len(clipped) >= 4 {
			pieces = append(pieces, clipped)
		}
	}
	return pieces
}

func clipCountryRingLongitude(points []rawPoint, minLon, maxLon float64) []rawPoint {
	if len(points) == 0 {
		return nil
	}
	open := points
	if len(open) > 1 && open[0] == open[len(open)-1] {
		open = open[:len(open)-1]
	}
	clipped := clipCountryRingSide(open,
		func(p rawPoint) bool { return p.lon >= minLon },
		func(a, b rawPoint) rawPoint { return interpolateCountryEdge(a, b, minLon) })
	clipped = clipCountryRingSide(clipped,
		func(p rawPoint) bool { return p.lon <= maxLon },
		func(a, b rawPoint) rawPoint { return interpolateCountryEdge(a, b, maxLon) })
	if len(clipped) == 0 {
		return nil
	}
	clipped = append(clipped, clipped[0])
	return clipped
}

func clipCountryRingSide(points []rawPoint, inside func(rawPoint) bool, intersect func(rawPoint, rawPoint) rawPoint) []rawPoint {
	if len(points) == 0 {
		return nil
	}
	out := make([]rawPoint, 0, len(points)+2)
	previous := points[len(points)-1]
	previousInside := inside(previous)
	for _, current := range points {
		currentInside := inside(current)
		if currentInside {
			if !previousInside {
				out = append(out, intersect(previous, current))
			}
			out = append(out, current)
		} else if previousInside {
			out = append(out, intersect(previous, current))
		}
		previous = current
		previousInside = currentInside
	}
	return out
}

func interpolateCountryEdge(a, b rawPoint, boundaryLon float64) rawPoint {
	denom := b.lon - a.lon
	t := 0.0
	if denom != 0 {
		t = (boundaryLon - a.lon) / denom
	}
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	return rawPoint{lon: boundaryLon, lat: a.lat + t*(b.lat-a.lat)}
}
