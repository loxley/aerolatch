package geodata

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
)

// SourceSpec describes a pinned Natural Earth source file.
type SourceSpec struct {
	Name     string
	Filename string
	URL      string
	Size     int64
	SHA256   string
}

// Natural Earth v5.1.2 source metadata. The generator verifies these values
// before reading the source geometries.
var PinnedSources = [...]SourceSpec{
	{
		Name:     "land",
		Filename: "ne_50m_land.geojson",
		URL:      "https://raw.githubusercontent.com/nvkelso/natural-earth-vector/v5.1.2/geojson/ne_50m_land.geojson",
		Size:     1636166,
		SHA256:   "e874b27a51d146452be360cafb3cc50c86001074a67d534113e6534682f9826b",
	},
	{
		Name:     "boundaries",
		Filename: "ne_50m_admin_0_boundary_lines_land.geojson",
		URL:      "https://raw.githubusercontent.com/nvkelso/natural-earth-vector/v5.1.2/geojson/ne_50m_admin_0_boundary_lines_land.geojson",
		Size:     760189,
		SHA256:   "2faac4f6b34386f3d21b6e018cf151f241f00e5c936d44dd17d7d9bfb147fa48",
	},
}

// Stats reports deterministic generation measurements.
type Stats struct {
	CoastlineLines int
	BoundaryLines  int
	Lines          int
	Points         int
	RawBytes       int
	EncodedBytes   int
	EncodedSHA256  string
	SourceBytes    int
}

type rawPoint struct {
	lon float64
	lat float64
}

type fragment struct {
	points []rawPoint
	closed bool
}

type geoJSONDocument struct {
	Type     string           `json:"type"`
	Features []geoJSONFeature `json:"features"`
}

type geoJSONFeature struct {
	Geometry   *geoJSONGeometry `json:"geometry"`
	Properties json.RawMessage  `json:"properties"`
}

type geoJSONGeometry struct {
	Type        string          `json:"type"`
	Coordinates json.RawMessage `json:"coordinates"`
}

// GenerateAsset converts the two source GeoJSON datasets into the compact
// embedded asset format without reading any existing asset.
func GenerateAsset(landData, boundaryData []byte) ([]byte, Stats, error) {
	coastlines, err := parseLand(landData)
	if err != nil {
		return nil, Stats{}, fmt.Errorf("parse land source: %w", err)
	}
	boundaries, err := parseBoundaries(boundaryData)
	if err != nil {
		return nil, Stats{}, fmt.Errorf("parse boundary source: %w", err)
	}
	lines := make([]encodedLine, 0, len(coastlines)+len(boundaries))
	lines = append(lines, coastlines...)
	lines = append(lines, boundaries...)

	encoded, err := encodeLines(lines)
	if err != nil {
		return nil, Stats{}, err
	}
	stats := Stats{
		CoastlineLines: len(coastlines),
		BoundaryLines:  len(boundaries),
		Lines:          len(lines),
		RawBytes:       rawPayloadLength(lines),
		EncodedBytes:   len(encoded),
		SourceBytes:    len(landData) + len(boundaryData),
	}
	sum := sha256.Sum256(encoded)
	stats.EncodedSHA256 = hex.EncodeToString(sum[:])
	for _, line := range lines {
		stats.Points += len(line.coords) / 2
	}
	return encoded, stats, nil
}

// WritePinnedAsset verifies the pinned source files, generates the asset from
// them, and writes the result to outPath. It never reads an existing asset.
func WritePinnedAsset(landPath, boundaryPath, outPath string) (Stats, error) {
	landData, err := os.ReadFile(landPath)
	if err != nil {
		return Stats{}, fmt.Errorf("read land source: %w", err)
	}
	if err := verifySource(PinnedSources[0], landData); err != nil {
		return Stats{}, fmt.Errorf("verify land source: %w", err)
	}
	boundaryData, err := os.ReadFile(boundaryPath)
	if err != nil {
		return Stats{}, fmt.Errorf("read boundary source: %w", err)
	}
	if err := verifySource(PinnedSources[1], boundaryData); err != nil {
		return Stats{}, fmt.Errorf("verify boundary source: %w", err)
	}
	asset, stats, err := GenerateAsset(landData, boundaryData)
	if err != nil {
		return Stats{}, err
	}
	if err := writeAsset(outPath, asset); err != nil {
		return Stats{}, err
	}
	return stats, nil
}

func writeAsset(outPath string, asset []byte) error {
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return fmt.Errorf("create output directory: %w", err)
	}
	if err := os.WriteFile(outPath, asset, 0o644); err != nil {
		return fmt.Errorf("write asset: %w", err)
	}
	return nil
}

func verifySource(spec SourceSpec, data []byte) error {
	if int64(len(data)) != spec.Size {
		return fmt.Errorf("%s: size %d, want %d", spec.Filename, len(data), spec.Size)
	}
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); got != spec.SHA256 {
		return fmt.Errorf("%s: sha256 %s, want %s", spec.Filename, got, spec.SHA256)
	}
	return nil
}

func rawPayloadLength(lines []encodedLine) int {
	size := 0
	for _, line := range lines {
		size++ // layer
		size += uvarintLen(uint64(len(line.coords) / 2))
		prevLon, prevLat := int64(0), int64(0)
		for i := 0; i < len(line.coords); i += 2 {
			lon, lat := int64(line.coords[i]), int64(line.coords[i+1])
			size += uvarintLen(zigzag(lon - prevLon))
			size += uvarintLen(zigzag(lat - prevLat))
			prevLon, prevLat = lon, lat
		}
	}
	return size
}

func uvarintLen(v uint64) int {
	n := 1
	for v >= 0x80 {
		v >>= 7
		n++
	}
	return n
}

func parseLand(data []byte) ([]encodedLine, error) {
	doc, err := parseDocument(data)
	if err != nil {
		return nil, err
	}
	var lines []encodedLine
	for _, feature := range doc.Features {
		if feature.Geometry == nil {
			return nil, fmt.Errorf("feature has no geometry")
		}
		geometry := feature.Geometry
		switch geometry.Type {
		case "Polygon":
			var rings [][][]float64
			if err := json.Unmarshal(geometry.Coordinates, &rings); err != nil {
				return nil, fmt.Errorf("decode polygon: %w", err)
			}
			for _, ring := range rings {
				points, err := decodePositions(ring)
				if err != nil {
					return nil, err
				}
				produced, err := processShape(points, LayerCoastline, true)
				if err != nil {
					return nil, err
				}
				lines = append(lines, produced...)
			}
		case "MultiPolygon":
			var polygons [][][][]float64
			if err := json.Unmarshal(geometry.Coordinates, &polygons); err != nil {
				return nil, fmt.Errorf("decode multipolygon: %w", err)
			}
			for _, polygon := range polygons {
				for _, ring := range polygon {
					points, err := decodePositions(ring)
					if err != nil {
						return nil, err
					}
					produced, err := processShape(points, LayerCoastline, true)
					if err != nil {
						return nil, err
					}
					lines = append(lines, produced...)
				}
			}
		default:
			return nil, fmt.Errorf("unsupported land geometry type %q", geometry.Type)
		}
	}
	return lines, nil
}

func parseBoundaries(data []byte) ([]encodedLine, error) {
	doc, err := parseDocument(data)
	if err != nil {
		return nil, err
	}
	var lines []encodedLine
	for _, feature := range doc.Features {
		if feature.Geometry == nil {
			return nil, fmt.Errorf("feature has no geometry")
		}
		geometry := feature.Geometry
		switch geometry.Type {
		case "LineString":
			var positions [][]float64
			if err := json.Unmarshal(geometry.Coordinates, &positions); err != nil {
				return nil, fmt.Errorf("decode linestring: %w", err)
			}
			points, err := decodePositions(positions)
			if err != nil {
				return nil, err
			}
			produced, err := processShape(points, LayerBoundary, false)
			if err != nil {
				return nil, err
			}
			lines = append(lines, produced...)
		case "MultiLineString":
			var multlines [][][]float64
			if err := json.Unmarshal(geometry.Coordinates, &multlines); err != nil {
				return nil, fmt.Errorf("decode multilinestring: %w", err)
			}
			for _, positions := range multlines {
				points, err := decodePositions(positions)
				if err != nil {
					return nil, err
				}
				produced, err := processShape(points, LayerBoundary, false)
				if err != nil {
					return nil, err
				}
				lines = append(lines, produced...)
			}
		default:
			return nil, fmt.Errorf("unsupported boundary geometry type %q", geometry.Type)
		}
	}
	return lines, nil
}

func parseDocument(data []byte) (geoJSONDocument, error) {
	var doc geoJSONDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		return geoJSONDocument{}, err
	}
	if doc.Type != "FeatureCollection" {
		return geoJSONDocument{}, fmt.Errorf("expected FeatureCollection, got %q", doc.Type)
	}
	return doc, nil
}

func decodePositions(positions [][]float64) ([]rawPoint, error) {
	points := make([]rawPoint, 0, len(positions))
	for _, position := range positions {
		if len(position) < 2 {
			return nil, fmt.Errorf("position has %d ordinates, want at least 2", len(position))
		}
		lon, lat := position[0], position[1]
		if math.IsNaN(lon) || math.IsNaN(lat) || math.IsInf(lon, 0) || math.IsInf(lat, 0) {
			return nil, fmt.Errorf("non-finite coordinate (%v, %v)", lon, lat)
		}
		if lon < -180 || lon > 180 || lat < -90 || lat > 90 {
			return nil, fmt.Errorf("coordinate out of range (%v, %v)", lon, lat)
		}
		points = append(points, rawPoint{lon: lon, lat: lat})
	}
	return points, nil
}

func processShape(points []rawPoint, layer Layer, closeRing bool) ([]encodedLine, error) {
	if len(points) == 0 {
		return nil, nil
	}
	fragments := splitAntimeridian(points, closeRing)
	lines := make([]encodedLine, 0, len(fragments))
	for _, frag := range fragments {
		coords := make([]int32, 0, len(frag.points)*2)
		prevLon, prevLat := int32(0), int32(0)
		hasPrev := false
		for _, point := range frag.points {
			lon := int32(math.Round(point.lon * coordScale))
			lat := int32(math.Round(point.lat * coordScale))
			if !validQuantized(int64(lon), int64(lat)) {
				return nil, fmt.Errorf("quantized coordinate out of range (%v, %v)", point.lon, point.lat)
			}
			if hasPrev && lon == prevLon && lat == prevLat {
				continue
			}
			coords = append(coords, lon, lat)
			prevLon, prevLat = lon, lat
			hasPrev = true
		}
		if frag.closed {
			if len(coords) < 8 {
				continue
			}
			if coords[0] != coords[len(coords)-2] || coords[1] != coords[len(coords)-1] {
				continue
			}
			if ringArea2(coords) == 0 {
				continue
			}
		} else if len(coords) < 4 {
			continue
		}
		lines = append(lines, encodedLine{layer: layer, coords: coords})
	}
	return lines, nil
}

func ringArea2(coords []int32) int64 {
	var area int64
	for i := 0; i+3 < len(coords); i += 2 {
		x1, y1 := int64(coords[i]), int64(coords[i+1])
		x2, y2 := int64(coords[i+2]), int64(coords[i+3])
		area += x1*y2 - x2*y1
	}
	return area
}

func splitAntimeridian(input []rawPoint, closeRing bool) []fragment {
	points := input
	if closeRing {
		if len(points) == 0 {
			return nil
		}
		if points[0] != points[len(points)-1] {
			points = append(append([]rawPoint(nil), points...), points[0])
		}
	}
	if len(points) < 2 {
		return nil
	}

	var fragments []fragment
	current := []rawPoint{points[0]}
	crossed := false
	for i := 0; i+1 < len(points); i++ {
		p0, p1 := points[i], points[i+1]
		dLon := p1.lon - p0.lon
		if math.Abs(dLon) <= 180 {
			current = append(current, p1)
			continue
		}
		crossed = true
		unwrapped := p1.lon
		boundary := 180.0
		opposite := -180.0
		if dLon > 180 {
			unwrapped -= 360
			boundary = -180
			opposite = 180
		} else {
			unwrapped += 360
		}
		t := 0.0
		if denom := unwrapped - p0.lon; denom != 0 {
			t = (boundary - p0.lon) / denom
		}
		if t < 0 {
			t = 0
		} else if t > 1 {
			t = 1
		}
		crossingLat := p0.lat + t*(p1.lat-p0.lat)
		current = append(current, rawPoint{lon: boundary, lat: crossingLat})
		if len(current) >= 2 {
			fragments = append(fragments, fragment{points: current, closed: false})
		}
		current = []rawPoint{{lon: opposite, lat: crossingLat}, p1}
	}
	if len(current) >= 2 {
		fragments = append(fragments, fragment{points: current, closed: closeRing && !crossed})
	}
	return fragments
}
