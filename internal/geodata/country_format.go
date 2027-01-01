package geodata

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	countryFormatMagic      = "AEROCY01"
	countryFormatVersion    = uint16(1)
	countryFormatHeaderSize = 40
	maxCountryEncodedBytes  = 8 * 1024 * 1024
	maxCountryRawBytes      = 32 * 1024 * 1024
	maxCountries            = 10000
	maxCountryPolygons      = 100000
	maxCountryRings         = 200000
	maxCountryPoints        = 2000000
	maxCountryStringBytes   = 1024
)

type encodedCountryRing struct {
	coords []int32
}

type encodedCountryPolygon struct {
	rings []encodedCountryRing
}

type encodedCountry struct {
	id        string
	name      string
	anchorLon int32
	anchorLat int32
	polygons  []encodedCountryPolygon
}

func encodeCountries(countries []encodedCountry) ([]byte, int, error) {
	if len(countries) > maxCountries {
		return nil, 0, fmt.Errorf("%w: too many countries", ErrInvalidFormat)
	}
	var raw bytes.Buffer
	seenIDs := make(map[string]struct{}, len(countries))
	totalPolygons, totalRings, totalPoints := 0, 0, 0
	for _, country := range countries {
		if err := validateCountryID(country.id); err != nil {
			return nil, 0, err
		}
		if err := validateCountryName(country.name); err != nil {
			return nil, 0, err
		}
		if _, exists := seenIDs[country.id]; exists {
			return nil, 0, fmt.Errorf("%w: duplicate country id %q", ErrInvalidFormat, country.id)
		}
		seenIDs[country.id] = struct{}{}
		if !validQuantized(int64(country.anchorLon), int64(country.anchorLat)) {
			return nil, 0, fmt.Errorf("%w: country anchor out of range", ErrInvalidFormat)
		}
		if len(country.polygons) == 0 {
			return nil, 0, fmt.Errorf("%w: country %q has no polygons", ErrInvalidFormat, country.id)
		}
		totalPolygons += len(country.polygons)
		if totalPolygons > maxCountryPolygons {
			return nil, 0, fmt.Errorf("%w: too many country polygons", ErrInvalidFormat)
		}
		writeCountryString(&raw, country.id)
		writeCountryString(&raw, country.name)
		appendUvarint(&raw, zigzag(int64(country.anchorLon)))
		appendUvarint(&raw, zigzag(int64(country.anchorLat)))
		appendUvarint(&raw, uint64(len(country.polygons)))
		for _, polygon := range country.polygons {
			if len(polygon.rings) == 0 {
				return nil, 0, fmt.Errorf("%w: country polygon has no rings", ErrInvalidFormat)
			}
			totalRings += len(polygon.rings)
			if totalRings > maxCountryRings {
				return nil, 0, fmt.Errorf("%w: too many country rings", ErrInvalidFormat)
			}
			appendUvarint(&raw, uint64(len(polygon.rings)))
			for _, ring := range polygon.rings {
				if err := appendCountryRing(&raw, ring.coords, &totalPoints); err != nil {
					return nil, 0, err
				}
			}
		}
	}
	if raw.Len() > maxCountryRawBytes {
		return nil, 0, fmt.Errorf("%w: country payload exceeds limit", ErrInvalidFormat)
	}

	var compressed bytes.Buffer
	zw, err := zlib.NewWriterLevel(&compressed, zlib.BestCompression)
	if err != nil {
		return nil, 0, err
	}
	if _, err := zw.Write(raw.Bytes()); err != nil {
		return nil, 0, err
	}
	if err := zw.Close(); err != nil {
		return nil, 0, err
	}
	if compressed.Len()+countryFormatHeaderSize > maxCountryEncodedBytes {
		return nil, 0, fmt.Errorf("%w: encoded country asset exceeds limit", ErrInvalidFormat)
	}
	out := make([]byte, countryFormatHeaderSize, countryFormatHeaderSize+compressed.Len())
	copy(out[:8], countryFormatMagic)
	binary.LittleEndian.PutUint16(out[8:10], countryFormatVersion)
	binary.LittleEndian.PutUint16(out[10:12], 0)
	binary.LittleEndian.PutUint32(out[12:16], coordScale)
	binary.LittleEndian.PutUint32(out[16:20], uint32(len(countries)))
	binary.LittleEndian.PutUint32(out[20:24], uint32(totalPolygons))
	binary.LittleEndian.PutUint32(out[24:28], uint32(totalRings))
	binary.LittleEndian.PutUint32(out[28:32], uint32(totalPoints))
	binary.LittleEndian.PutUint32(out[32:36], uint32(raw.Len()))
	binary.LittleEndian.PutUint32(out[36:40], uint32(compressed.Len()))
	out = append(out, compressed.Bytes()...)
	return out, raw.Len(), nil
}

func appendCountryRing(raw *bytes.Buffer, coords []int32, totalPoints *int) error {
	if len(coords)%2 != 0 {
		return fmt.Errorf("%w: odd country ring coordinate count", ErrInvalidFormat)
	}
	pointCount := len(coords) / 2
	if pointCount < 4 {
		return fmt.Errorf("%w: degenerate country ring", ErrInvalidFormat)
	}
	*totalPoints += pointCount
	if *totalPoints > maxCountryPoints {
		return fmt.Errorf("%w: too many country points", ErrInvalidFormat)
	}
	if coords[0] != coords[len(coords)-2] || coords[1] != coords[len(coords)-1] {
		return fmt.Errorf("%w: country ring is not closed", ErrInvalidFormat)
	}
	if ringArea2(coords) == 0 {
		return fmt.Errorf("%w: degenerate country ring", ErrInvalidFormat)
	}
	appendUvarint(raw, uint64(pointCount))
	prevLon, prevLat := int64(0), int64(0)
	for i := 0; i < len(coords); i += 2 {
		lon, lat := int64(coords[i]), int64(coords[i+1])
		if !validQuantized(lon, lat) {
			return fmt.Errorf("%w: country coordinate out of range", ErrInvalidFormat)
		}
		appendUvarint(raw, zigzag(lon-prevLon))
		appendUvarint(raw, zigzag(lat-prevLat))
		prevLon, prevLat = lon, lat
	}
	return nil
}

func writeCountryString(raw *bytes.Buffer, value string) {
	appendUvarint(raw, uint64(len(value)))
	raw.WriteString(value)
}

func validateCountryID(value string) error {
	if value == "" || len(value) > maxCountryStringBytes || !utf8.ValidString(value) {
		return fmt.Errorf("%w: invalid country id", ErrInvalidFormat)
	}
	for _, r := range value {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return fmt.Errorf("%w: invalid country id", ErrInvalidFormat)
		}
	}
	return nil
}

func validateCountryName(value string) error {
	if value == "" || len(value) > maxCountryStringBytes || !utf8.ValidString(value) ||
		strings.TrimSpace(value) != value {
		return fmt.Errorf("%w: invalid country name", ErrInvalidFormat)
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return fmt.Errorf("%w: invalid country name", ErrInvalidFormat)
		}
	}
	return nil
}

// DecodeCountries validates and decodes a compact country asset.
func DecodeCountries(data []byte) (*CountryDataset, error) {
	if len(data) < countryFormatHeaderSize {
		return nil, fmt.Errorf("%w: short country header", ErrInvalidFormat)
	}
	if len(data) > maxCountryEncodedBytes {
		return nil, fmt.Errorf("%w: encoded country asset exceeds limit", ErrInvalidFormat)
	}
	if string(data[:8]) != countryFormatMagic {
		return nil, fmt.Errorf("%w: bad country magic", ErrInvalidFormat)
	}
	version := binary.LittleEndian.Uint16(data[8:10])
	if version != countryFormatVersion {
		return nil, fmt.Errorf("%w: unsupported country version %d", ErrInvalidFormat, version)
	}
	flags := binary.LittleEndian.Uint16(data[10:12])
	if flags != 0 {
		return nil, fmt.Errorf("%w: unsupported country flags %d", ErrInvalidFormat, flags)
	}
	scale := binary.LittleEndian.Uint32(data[12:16])
	if scale != coordScale {
		return nil, fmt.Errorf("%w: unsupported country scale %d", ErrInvalidFormat, scale)
	}
	countryCount := binary.LittleEndian.Uint32(data[16:20])
	polygonCount := binary.LittleEndian.Uint32(data[20:24])
	ringCount := binary.LittleEndian.Uint32(data[24:28])
	pointCount := binary.LittleEndian.Uint32(data[28:32])
	rawLen := binary.LittleEndian.Uint32(data[32:36])
	compressedLen := binary.LittleEndian.Uint32(data[36:40])
	if countryCount > maxCountries || polygonCount > maxCountryPolygons ||
		ringCount > maxCountryRings || pointCount > maxCountryPoints {
		return nil, fmt.Errorf("%w: country count exceeds limit", ErrInvalidFormat)
	}
	if uint64(polygonCount) < uint64(countryCount) ||
		uint64(ringCount) < uint64(polygonCount) ||
		uint64(pointCount) < uint64(ringCount)*4 {
		return nil, fmt.Errorf("%w: inconsistent country counts", ErrInvalidFormat)
	}
	if rawLen > maxCountryRawBytes {
		return nil, fmt.Errorf("%w: country payload length exceeds limit", ErrInvalidFormat)
	}
	if uint64(compressedLen) != uint64(len(data)-countryFormatHeaderSize) {
		return nil, fmt.Errorf("%w: country compressed length mismatch", ErrInvalidFormat)
	}
	compressedReader := bytes.NewReader(data[countryFormatHeaderSize:])
	zr, err := zlib.NewReader(compressedReader)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCorruptData, err)
	}
	raw, readErr := io.ReadAll(io.LimitReader(zr, int64(rawLen)+1))
	closeErr := zr.Close()
	if readErr != nil {
		return nil, fmt.Errorf("%w: %v", ErrCorruptData, readErr)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("%w: %v", ErrCorruptData, closeErr)
	}
	if compressedReader.Len() != 0 {
		return nil, fmt.Errorf("%w: trailing country compressed bytes", ErrCorruptData)
	}
	if len(raw) != int(rawLen) {
		return nil, fmt.Errorf("%w: country decoded length mismatch", ErrCorruptData)
	}
	countries, err := decodeCountryPayload(raw, int(countryCount), int(polygonCount),
		int(ringCount), int(pointCount))
	if err != nil {
		return nil, err
	}
	return &CountryDataset{
		countries:    countries,
		identity:     datasetIdentity(data),
		polygonCount: int(polygonCount),
		ringCount:    int(ringCount),
		pointCount:   int(pointCount),
	}, nil
}

func decodeCountryPayload(raw []byte, wantCountries, wantPolygons, wantRings, wantPoints int) ([]Country, error) {
	countries := make([]Country, 0, wantCountries)
	seenIDs := make(map[string]struct{}, wantCountries)
	pos := 0
	totalPolygons, totalRings, totalPoints := 0, 0, 0
	for i := 0; i < wantCountries; i++ {
		id, next, err := readCountryString(raw, pos, true)
		if err != nil {
			return nil, err
		}
		pos = next
		if _, exists := seenIDs[id]; exists {
			return nil, fmt.Errorf("%w: duplicate country id %q", ErrCorruptData, id)
		}
		seenIDs[id] = struct{}{}
		name, next, err := readCountryString(raw, pos, false)
		if err != nil {
			return nil, err
		}
		pos = next
		anchorLon, next, err := readCountrySigned(raw, pos)
		if err != nil {
			return nil, err
		}
		pos = next
		anchorLat, next, err := readCountrySigned(raw, pos)
		if err != nil {
			return nil, err
		}
		pos = next
		if !validQuantized(anchorLon, anchorLat) {
			return nil, fmt.Errorf("%w: country anchor out of range", ErrCorruptData)
		}
		polygonCount, next, err := readCountryCount(raw, pos, 1, maxCountryPolygons)
		if err != nil {
			return nil, err
		}
		pos = next
		totalPolygons += polygonCount
		if totalPolygons > wantPolygons {
			return nil, fmt.Errorf("%w: country polygon count exceeds header", ErrCorruptData)
		}
		polygons := make([]CountryPolygon, 0, polygonCount)
		for j := 0; j < polygonCount; j++ {
			ringCount, next, err := readCountryCount(raw, pos, 1, maxCountryRings)
			if err != nil {
				return nil, err
			}
			pos = next
			totalRings += ringCount
			if totalRings > wantRings {
				return nil, fmt.Errorf("%w: country ring count exceeds header", ErrCorruptData)
			}
			rings := make([]CountryRing, 0, ringCount)
			for k := 0; k < ringCount; k++ {
				pointCount, next, err := readCountryCount(raw, pos, 4, maxCountryPoints)
				if err != nil {
					return nil, err
				}
				pos = next
				totalPoints += pointCount
				if totalPoints > wantPoints {
					return nil, fmt.Errorf("%w: country point count exceeds header", ErrCorruptData)
				}
				coords := make([]int32, 0, pointCount*2)
				var prevLon, prevLat int64
				for p := 0; p < pointCount; p++ {
					dlon, next, err := readDelta(raw, pos)
					if err != nil {
						return nil, err
					}
					pos = next
					dlat, next, err := readDelta(raw, pos)
					if err != nil {
						return nil, err
					}
					pos = next
					prevLon += dlon
					prevLat += dlat
					if !validQuantized(prevLon, prevLat) {
						return nil, fmt.Errorf("%w: country coordinate out of range", ErrCorruptData)
					}
					coords = append(coords, int32(prevLon), int32(prevLat))
				}
				if coords[0] != coords[len(coords)-2] || coords[1] != coords[len(coords)-1] {
					return nil, fmt.Errorf("%w: country ring is not closed", ErrCorruptData)
				}
				if ringArea2(coords) == 0 {
					return nil, fmt.Errorf("%w: degenerate country ring", ErrCorruptData)
				}
				minLon, minLat, maxLon, maxLat := countryRingBounds(coords)
				rings = append(rings, CountryRing{
					coords: coords,
					minLon: minLon,
					minLat: minLat,
					maxLon: maxLon,
					maxLat: maxLat,
				})
			}
			polygons = append(polygons, CountryPolygon{rings: rings})
		}
		countries = append(countries, Country{
			id:        id,
			name:      name,
			anchorLon: int32(anchorLon),
			anchorLat: int32(anchorLat),
			polygons:  polygons,
		})
	}
	if totalPolygons != wantPolygons || totalRings != wantRings || totalPoints != wantPoints {
		return nil, fmt.Errorf("%w: country totals mismatch", ErrCorruptData)
	}
	if pos != len(raw) {
		return nil, fmt.Errorf("%w: trailing country payload bytes", ErrCorruptData)
	}
	return countries, nil
}

func readCountryString(raw []byte, pos int, id bool) (string, int, error) {
	if pos >= len(raw) {
		return "", pos, fmt.Errorf("%w: missing country string length", ErrCorruptData)
	}
	lengthU, n := binary.Uvarint(raw[pos:])
	if n <= 0 || lengthU == 0 || lengthU > maxCountryStringBytes {
		return "", pos, fmt.Errorf("%w: invalid country string length", ErrCorruptData)
	}
	pos += n
	if lengthU > uint64(len(raw)-pos) {
		return "", pos, fmt.Errorf("%w: truncated country string", ErrCorruptData)
	}
	value := string(raw[pos : pos+int(lengthU)])
	if id {
		if err := validateCountryID(value); err != nil {
			return "", pos, fmt.Errorf("%w: %v", ErrCorruptData, err)
		}
	} else if err := validateCountryName(value); err != nil {
		return "", pos, fmt.Errorf("%w: %v", ErrCorruptData, err)
	}
	return value, pos + int(lengthU), nil
}

func readCountrySigned(raw []byte, pos int) (int64, int, error) {
	value, next, err := readDelta(raw, pos)
	if err != nil {
		return 0, pos, err
	}
	return value, next, nil
}

func readCountryCount(raw []byte, pos, minValue, maxValue int) (int, int, error) {
	if pos >= len(raw) {
		return 0, pos, fmt.Errorf("%w: missing country count", ErrCorruptData)
	}
	value, n := binary.Uvarint(raw[pos:])
	if n <= 0 || value > math.MaxUint32 {
		return 0, pos, fmt.Errorf("%w: invalid country count varint", ErrCorruptData)
	}
	if value < uint64(minValue) || value > uint64(maxValue) {
		return 0, pos, fmt.Errorf("%w: country count out of range", ErrCorruptData)
	}
	return int(value), pos + n, nil
}

func countryRingBounds(coords []int32) (minLon, minLat, maxLon, maxLat int32) {
	if len(coords) < 2 {
		return 0, 0, 0, 0
	}
	minLon, maxLon = coords[0], coords[0]
	minLat, maxLat = coords[1], coords[1]
	for i := 2; i+1 < len(coords); i += 2 {
		lon, lat := coords[i], coords[i+1]
		if lon < minLon {
			minLon = lon
		}
		if lon > maxLon {
			maxLon = lon
		}
		if lat < minLat {
			minLat = lat
		}
		if lat > maxLat {
			maxLat = lat
		}
	}
	return minLon, minLat, maxLon, maxLat
}
