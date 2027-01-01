package geodata

import (
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestGenerateCountriesAssetFromFixtures(t *testing.T) {
	source := loadFixture(t, "countries.geojson")
	first, stats, err := GenerateCountriesAsset(source)
	if err != nil {
		t.Fatalf("GenerateCountriesAsset() error = %v", err)
	}
	second, secondStats, err := GenerateCountriesAsset(source)
	if err != nil {
		t.Fatalf("GenerateCountriesAsset() second error = %v", err)
	}
	if !bytes.Equal(first, second) || stats != secondStats {
		t.Fatal("country generation is not deterministic")
	}
	if stats.Countries != 3 || stats.Polygons != 4 || stats.Rings != 6 || stats.Points != 30 {
		t.Fatalf("country stats = %+v", stats)
	}
	if stats.EncodedBytes != len(first) || stats.RawBytes <= 0 || stats.SourceBytes != len(source) {
		t.Fatalf("inconsistent country stats: %+v", stats)
	}
	sum := sha256.Sum256(first)
	if stats.EncodedSHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("EncodedSHA256 = %s, want %x", stats.EncodedSHA256, sum)
	}

	dataset, err := DecodeCountries(first)
	if err != nil {
		t.Fatalf("DecodeCountries() error = %v", err)
	}
	if dataset.CountryCount() != 3 || dataset.PolygonCount() != 4 ||
		dataset.RingCount() != 6 || dataset.PointCount() != 30 {
		t.Fatalf("dataset counts = (%d, %d, %d, %d)", dataset.CountryCount(),
			dataset.PolygonCount(), dataset.RingCount(), dataset.PointCount())
	}
	if dataset.Identity() == 0 {
		t.Fatal("dataset identity is zero")
	}

	testland, ok := dataset.Country(0)
	if !ok || testland.ID() != "TST" || testland.Name() != "Testland" {
		t.Fatalf("country 0 = %+v", testland)
	}
	if lon, lat := testland.Anchor(); math.Abs(lon-2.5) > 1e-9 || math.Abs(lat-2.5) > 1e-9 {
		t.Fatalf("Testland anchor = (%v, %v)", lon, lat)
	}
	if !testland.Contains(2, 2) || testland.Contains(5, 5) || testland.Contains(11, 2) {
		t.Fatal("even-odd hole containment failed for Testland")
	}

	crossing, ok := dataset.Country(1)
	if !ok || crossing.ID() != "CTE" || crossing.Name() != "Côte d'Test" {
		t.Fatalf("country 1 = %+v", crossing)
	}
	if crossing.PolygonCount() != 2 {
		t.Fatalf("crossing country polygons = %d, want 2", crossing.PolygonCount())
	}
	if !crossing.Contains(0, 179.5) || !crossing.Contains(0, -179.5) || crossing.Contains(0, 0) {
		t.Fatal("antimeridian country containment failed")
	}
	if !crossing.Contains(20.5, 20.5) || crossing.Contains(25, 20.5) {
		t.Fatal("multipolygon containment failed")
	}
	crossingPoly, _ := crossing.Polygon(0)
	if crossingPoly.RingCount() != 2 {
		t.Fatalf("antimeridian polygon was not split into two closed rings: %d", crossingPoly.RingCount())
	}
	for ri := 0; ri < crossingPoly.RingCount(); ri++ {
		ring, _ := crossingPoly.Ring(ri)
		minLon, minLat, maxLon, maxLat := ring.Bounds()
		if minLon < -180 || maxLon > 180 || minLat < -90 || maxLat > 90 {
			t.Fatalf("split ring bounds out of range: %v %v %v %v", minLon, minLat, maxLon, maxLat)
		}
		firstLon, firstLat, _ := ring.Point(0)
		lastLon, lastLat, _ := ring.Point(ring.Len() - 1)
		if firstLon != lastLon || firstLat != lastLat {
			t.Fatalf("split ring not closed: (%v,%v)-(%v,%v)", firstLon, firstLat, lastLon, lastLat)
		}
	}

	admin, ok := dataset.Country(2)
	if !ok || admin.ID() != "ADM" || admin.Name() != "Admin Only Name" {
		t.Fatalf("country 2 = %+v", admin)
	}
	if admin.PolygonCount() != 1 {
		t.Fatalf("admin polygons = %d", admin.PolygonCount())
	}
	adminPoly, _ := admin.Polygon(0)
	if adminPoly.RingCount() != 1 {
		t.Fatalf("degenerate hole was not dropped: rings=%d", adminPoly.RingCount())
	}
	adminRing, _ := adminPoly.Ring(0)
	if adminRing.Len() != 5 {
		t.Fatalf("open duplicate ring points = %d, want 5", adminRing.Len())
	}
	if !admin.Contains(30.5, 30.5) {
		t.Fatal("admin country containment failed")
	}
}

func TestGenerateCountriesAssetEmptyAndAntimeridianEdgeCases(t *testing.T) {
	asset, stats, err := GenerateCountriesAsset([]byte(`{"type":"FeatureCollection","features":[]}`))
	if err != nil {
		t.Fatalf("empty generation error = %v", err)
	}
	if stats.Countries != 0 || len(asset) == 0 {
		t.Fatalf("empty stats = %+v", stats)
	}
	dataset, err := DecodeCountries(asset)
	if err != nil || dataset.CountryCount() != 0 {
		t.Fatalf("DecodeCountries(empty) = (%v, %v)", dataset, err)
	}
	ring := []rawPoint{{lon: 179, lat: -10}, {lon: -179, lat: -10}, {lon: -179, lat: 10},
		{lon: 179, lat: 10}, {lon: 179, lat: -10}}
	pieces := splitCountryRingAtDateline(ring)
	if len(pieces) != 2 {
		t.Fatalf("antimeridian pieces = %d, want 2", len(pieces))
	}
	if pieces := splitCountryRingAtDateline([]rawPoint{{lon: 0, lat: 0}, {lon: 1, lat: 1}}); pieces != nil {
		t.Fatalf("winding/open ring split = %v, want nil", pieces)
	}
	point := interpolateCountryEdge(rawPoint{lon: 0, lat: 0}, rawPoint{lon: 10, lat: 10}, 5)
	if point.lon != 5 || point.lat != 5 {
		t.Fatalf("interpolate = %+v", point)
	}
	if point := interpolateCountryEdge(rawPoint{lon: 2, lat: 1}, rawPoint{lon: 2, lat: 1}, 5); point.lon != 5 || point.lat != 1 {
		t.Fatalf("zero-width interpolate = %+v", point)
	}
}

func TestCountryNameAndIDHelpers(t *testing.T) {
	for _, tc := range []struct {
		input string
		want  string
	}{
		{"  Côte\n d'Test \t", "Côte d'Test"},
		{"Åland", "Åland"},
		{"\x00\x01", ""},
		{"Simple Name", "Simple Name"},
	} {
		got, err := sanitizeCountryDisplayName(tc.input)
		if err != nil || got != tc.want {
			t.Fatalf("sanitize(%q) = (%q, %v), want %q", tc.input, got, err, tc.want)
		}
	}
	if _, err := sanitizeCountryDisplayName(string([]byte{0xff, 0xfe})); err == nil {
		t.Fatal("invalid UTF-8 name accepted")
	}
	name, err := countryDisplayName(countryProperties{Name: "", Admin: "Fallback\tAdmin"})
	if err != nil || name != "Fallback Admin" {
		t.Fatalf("fallback name = (%q, %v)", name, err)
	}
	if _, err := countryDisplayName(countryProperties{}); err == nil {
		t.Fatal("empty country names accepted")
	}
	if id, err := countryStableID(countryProperties{ADM0A3: "", ISOA3: "ISO"}); err != nil || id != "ISO" {
		t.Fatalf("fallback id = (%q, %v)", id, err)
	}
	if _, err := countryStableID(countryProperties{ADM0A3: "BAD ID"}); !errors.Is(err, ErrInvalidFormat) {
		t.Fatalf("invalid ID error = %v", err)
	}
	if _, err := countryStableID(countryProperties{}); err == nil {
		t.Fatal("missing ID accepted")
	}
}

func TestGenerateCountriesAssetRejectsInvalidSources(t *testing.T) {
	validProps := `"properties":{"NAME":"Valid","ADMIN":"Valid","ADM0_A3":"VAL","ISO_A3":"VAL","LABEL_X":0,"LABEL_Y":0}`
	validPoly := `"geometry":{"type":"Polygon","coordinates":[[[0,0],[1,0],[1,1],[0,1],[0,0]]]}`
	feature := func(props, geometry string) []byte {
		return []byte(`{"type":"FeatureCollection","features":[{"type":"Feature",` + props + `,` + geometry + `}]}`)
	}
	tests := []struct {
		name string
		data []byte
	}{
		{"malformed json", []byte(`{`)},
		{"wrong type", []byte(`{"type":"Feature","features":[]}`)},
		{"missing geometry", []byte(`{"type":"FeatureCollection","features":[{"properties":{"NAME":"X","ADM0_A3":"X","LABEL_X":0,"LABEL_Y":0}}]}`)},
		{"missing properties", []byte(`{"type":"FeatureCollection","features":[{"geometry":{"type":"Polygon","coordinates":[[[0,0],[1,0],[1,1],[0,0]]]}}]}`)},
		{"malformed properties", []byte(`{"type":"FeatureCollection","features":[{"properties":"bad","geometry":{"type":"Polygon","coordinates":[[[0,0],[1,0],[1,1],[0,0]]]}}]}`)},
		{"unsupported geometry", feature(validProps, `"geometry":{"type":"Point","coordinates":[0,0]}`)},
		{"malformed polygon", feature(validProps, `"geometry":{"type":"Polygon","coordinates":"bad"}`)},
		{"malformed multipolygon", feature(validProps, `"geometry":{"type":"MultiPolygon","coordinates":"bad"}`)},
		{"short position", feature(validProps, `"geometry":{"type":"Polygon","coordinates":[[[0],[1,0],[1,1],[0,0]]]}`)},
		{"out of range coordinate", feature(validProps, `"geometry":{"type":"Polygon","coordinates":[[[181,0],[1,0],[1,1],[181,0]]]}`)},
		{"missing label x", feature(`"properties":{"NAME":"X","ADM0_A3":"X","LABEL_Y":0}`, validPoly)},
		{"missing label y", feature(`"properties":{"NAME":"X","ADM0_A3":"X","LABEL_X":0}`, validPoly)},
		{"label x out of range", feature(`"properties":{"NAME":"X","ADM0_A3":"X","LABEL_X":181,"LABEL_Y":0}`, validPoly)},
		{"label y out of range", feature(`"properties":{"NAME":"X","ADM0_A3":"X","LABEL_X":0,"LABEL_Y":91}`, validPoly)},
		{"no name", feature(`"properties":{"NAME":"","ADMIN":"","ADM0_A3":"X","LABEL_X":0,"LABEL_Y":0}`, validPoly)},
		{"no id", feature(`"properties":{"NAME":"X","ADM0_A3":"","ISO_A3":"","LABEL_X":0,"LABEL_Y":0}`, validPoly)},
		{"no valid polygons", feature(validProps, `"geometry":{"type":"Polygon","coordinates":[[[0,0],[1,0],[2,0],[0,0]]]}`)},
		{"no rings polygon", feature(validProps, `"geometry":{"type":"Polygon","coordinates":[]}`)},
		{"no polygons multipolygon", feature(validProps, `"geometry":{"type":"MultiPolygon","coordinates":[]}`)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := GenerateCountriesAsset(tc.data); err == nil {
				t.Fatal("GenerateCountriesAsset() accepted invalid country source")
			}
		})
	}
	duplicate := []byte(`{"type":"FeatureCollection","features":[` +
		`{"type":"Feature",` + validProps + `,` + validPoly + `,` +
		`{"type":"Feature",` + validProps + `,` + validPoly + `}]}`)
	if _, _, err := GenerateCountriesAsset(duplicate); err == nil {
		t.Fatal("duplicate country ids accepted")
	}
}

func TestSanitizeInvalidUTF8AndDisplayFallback(t *testing.T) {
	if _, err := sanitizeCountryDisplayName(string([]byte{'A', 0xff})); err == nil {
		t.Fatal("invalid UTF8 sanitize accepted")
	}
	if _, err := countryDisplayName(countryProperties{Name: "\x00", Admin: "Admin"}); err != nil {
		t.Fatalf("admin fallback after control name error = %v", err)
	}
}

func TestPinnedCountrySourceAndGenerationErrors(t *testing.T) {
	if PinnedCountrySource.Name != "countries" || PinnedCountrySource.Size != 3083490 ||
		PinnedCountrySource.SHA256 != "3e458fc036ad0a66411f2c1e6cac49c5d7bfb81cb1123bc513b22511a2b7fdeb" {
		t.Fatalf("unexpected pinned country source: %+v", PinnedCountrySource)
	}
	source := loadFixture(t, "countries.geojson")
	dir := t.TempDir()
	sourcePath := filepath.Join(dir, "countries.geojson")
	outPath := filepath.Join(dir, "nested", "countries.bin")
	if err := os.WriteFile(sourcePath, source, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(source)
	spec := SourceSpec{
		Filename: "countries.geojson",
		Size:     int64(len(source)),
		SHA256:   hex.EncodeToString(sum[:]),
	}
	stats, err := writePinnedCountriesAsset(sourcePath, outPath, spec)
	if err != nil {
		t.Fatalf("writePinnedCountriesAsset() error = %v", err)
	}
	if stats.Countries != 3 {
		t.Fatalf("write stats = %+v", stats)
	}
	written, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeCountries(written); err != nil {
		t.Fatalf("written country asset invalid: %v", err)
	}
	if _, err := writePinnedCountriesAsset(filepath.Join(dir, "missing"), outPath, spec); err == nil {
		t.Fatal("missing country source accepted")
	}
	if _, err := writePinnedCountriesAsset(sourcePath, outPath, PinnedCountrySource); err == nil {
		t.Fatal("unpinned country source accepted")
	}
	if _, err := WritePinnedCountriesAsset(sourcePath, outPath); err == nil {
		t.Fatal("public WritePinnedCountriesAsset accepted unpinned source")
	}
}

func sampleEncodedCountry() encodedCountry {
	coords := []int32{0, 0, 10000, 0, 10000, 10000, 0, 10000, 0, 0}
	return encodedCountry{
		id: "AAA", name: "Sample", anchorLon: 5000, anchorLat: 5000,
		polygons: []encodedCountryPolygon{{rings: []encodedCountryRing{{coords: coords}}}},
	}
}

func TestEncodeCountriesErrors(t *testing.T) {
	tests := []struct {
		name      string
		countries []encodedCountry
	}{
		{"too many countries", make([]encodedCountry, maxCountries+1)},
		{"invalid id", []encodedCountry{func() encodedCountry { c := sampleEncodedCountry(); c.id = "BAD ID"; return c }()}},
		{"invalid name", []encodedCountry{func() encodedCountry { c := sampleEncodedCountry(); c.name = "bad\nname"; return c }()}},
		{"duplicate id", []encodedCountry{sampleEncodedCountry(), sampleEncodedCountry()}},
		{"anchor out of range", []encodedCountry{func() encodedCountry { c := sampleEncodedCountry(); c.anchorLon = 1800001; return c }()}},
		{"no polygons", []encodedCountry{func() encodedCountry { c := sampleEncodedCountry(); c.polygons = nil; return c }()}},
		{"polygon no rings", []encodedCountry{func() encodedCountry {
			c := sampleEncodedCountry()
			c.polygons[0].rings = nil
			return c
		}()}},
		{"odd ring coords", []encodedCountry{func() encodedCountry {
			c := sampleEncodedCountry()
			c.polygons[0].rings[0].coords = []int32{1}
			return c
		}()}},
		{"degenerate ring", []encodedCountry{func() encodedCountry {
			c := sampleEncodedCountry()
			c.polygons[0].rings[0].coords = []int32{0, 0, 1, 1}
			return c
		}()}},
		{"open ring", []encodedCountry{func() encodedCountry {
			c := sampleEncodedCountry()
			c.polygons[0].rings[0].coords = []int32{0, 0, 10000, 0, 10000, 10000, 0, 10000, 1, 1}
			return c
		}()}},
		{"zero area ring", []encodedCountry{func() encodedCountry {
			c := sampleEncodedCountry()
			c.polygons[0].rings[0].coords = []int32{0, 0, 10000, 0, 20000, 0, 0, 0}
			return c
		}()}},
		{"out of range coordinate", []encodedCountry{func() encodedCountry {
			c := sampleEncodedCountry()
			c.polygons[0].rings[0].coords = []int32{1800001, 0, 10000, 0, 10000, 10000, 1800001, 0}
			return c
		}()}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := encodeCountries(tc.countries); !errors.Is(err, ErrInvalidFormat) {
				t.Fatalf("encodeCountries() error = %v, want ErrInvalidFormat", err)
			}
		})
	}
}

func makeCountryTestAsset(t *testing.T, raw []byte, countries, polygons, rings, points uint32) []byte {
	t.Helper()
	var compressed bytes.Buffer
	zw := zlib.NewWriter(&compressed)
	if _, err := zw.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	out := make([]byte, countryFormatHeaderSize, countryFormatHeaderSize+compressed.Len())
	copy(out[:8], countryFormatMagic)
	binary.LittleEndian.PutUint16(out[8:10], countryFormatVersion)
	binary.LittleEndian.PutUint32(out[12:16], coordScale)
	binary.LittleEndian.PutUint32(out[16:20], countries)
	binary.LittleEndian.PutUint32(out[20:24], polygons)
	binary.LittleEndian.PutUint32(out[24:28], rings)
	binary.LittleEndian.PutUint32(out[28:32], points)
	binary.LittleEndian.PutUint32(out[32:36], uint32(len(raw)))
	binary.LittleEndian.PutUint32(out[36:40], uint32(compressed.Len()))
	return append(out, compressed.Bytes()...)
}

func validTinyCountryRaw(t *testing.T) []byte {
	t.Helper()
	var raw bytes.Buffer
	writeCountryString(&raw, "AA")
	writeCountryString(&raw, "A")
	appendUvarint(&raw, zigzag(0))
	appendUvarint(&raw, zigzag(0))
	appendUvarint(&raw, 1) // polygons
	appendUvarint(&raw, 1) // rings
	appendUvarint(&raw, 5) // points
	points := [][2]int64{{0, 0}, {10000, 0}, {10000, 10000}, {0, 10000}, {0, 0}}
	prevLon, prevLat := int64(0), int64(0)
	for _, point := range points {
		appendUvarint(&raw, zigzag(point[0]-prevLon))
		appendUvarint(&raw, zigzag(point[1]-prevLat))
		prevLon, prevLat = point[0], point[1]
	}
	return raw.Bytes()
}

func TestDecodeCountriesRejectsMalformedHeaders(t *testing.T) {
	raw := validTinyCountryRaw(t)
	valid := makeCountryTestAsset(t, raw, 1, 1, 1, 5)
	clone := func() []byte { return append([]byte(nil), valid...) }
	tests := []struct {
		name   string
		mutate func([]byte) []byte
	}{
		{"short header", func([]byte) []byte { return []byte("short") }},
		{"oversized asset", func([]byte) []byte { return make([]byte, maxCountryEncodedBytes+1) }},
		{"bad magic", func(b []byte) []byte { b[0] = 'X'; return b }},
		{"bad version", func(b []byte) []byte { binary.LittleEndian.PutUint16(b[8:10], 2); return b }},
		{"bad flags", func(b []byte) []byte { binary.LittleEndian.PutUint16(b[10:12], 1); return b }},
		{"bad scale", func(b []byte) []byte { binary.LittleEndian.PutUint32(b[12:16], 100); return b }},
		{"too many countries", func(b []byte) []byte { binary.LittleEndian.PutUint32(b[16:20], maxCountries+1); return b }},
		{"too many polygons", func(b []byte) []byte { binary.LittleEndian.PutUint32(b[20:24], maxCountryPolygons+1); return b }},
		{"too many rings", func(b []byte) []byte { binary.LittleEndian.PutUint32(b[24:28], maxCountryRings+1); return b }},
		{"too many points", func(b []byte) []byte { binary.LittleEndian.PutUint32(b[28:32], maxCountryPoints+1); return b }},
		{"inconsistent counts", func(b []byte) []byte { binary.LittleEndian.PutUint32(b[20:24], 0); return b }},
		{"raw length too large", func(b []byte) []byte { binary.LittleEndian.PutUint32(b[32:36], maxCountryRawBytes+1); return b }},
		{"compressed length mismatch", func(b []byte) []byte { return append(b, 0) }},
		{"truncated payload", func(b []byte) []byte { return b[:len(b)-1] }},
		{"corrupt zlib", func(b []byte) []byte { b[countryFormatHeaderSize] ^= 0xff; return b }},
		{"raw length mismatch", func(b []byte) []byte { binary.LittleEndian.PutUint32(b[32:36], uint32(len(raw)+1)); return b }},
		{"trailing compressed garbage", func(b []byte) []byte {
			b = append(b, 0x42)
			binary.LittleEndian.PutUint32(b[36:40], uint32(len(b)-countryFormatHeaderSize))
			return b
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := DecodeCountries(tc.mutate(clone())); err == nil {
				t.Fatal("DecodeCountries() accepted malformed header")
			}
		})
	}
}

func TestDecodeCountriesRejectsMalformedPayloads(t *testing.T) {
	validRaw := validTinyCountryRaw(t)
	truncatedString := func(prefix []byte) []byte {
		var b bytes.Buffer
		b.Write(prefix)
		return b.Bytes()
	}
	overflowVarint := func() []byte {
		var buf bytes.Buffer
		buf.Write([]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0x01})
		return buf.Bytes()
	}
	tests := []struct {
		name string
		raw  func() []byte
	}{
		{"missing string length", func() []byte { return nil }},
		{"zero string length", func() []byte { return truncatedString([]byte{0}) }},
		{"huge string length", func() []byte { return truncatedString(append(rawVarint(maxCountryStringBytes+1), 'A')) }},
		{"truncated string", func() []byte { return truncatedString([]byte{5, 'A'}) }},
		{"invalid utf8 id", func() []byte {
			var b bytes.Buffer
			writeCountryString(&b, string([]byte{0xff, 'A'}))
			return b.Bytes()
		}},
		{"control id", func() []byte {
			var b bytes.Buffer
			writeCountryString(&b, "A\nB")
			return b.Bytes()
		}},
		{"invalid name", func() []byte {
			var b bytes.Buffer
			writeCountryString(&b, "AA")
			writeCountryString(&b, " A")
			return b.Bytes()
		}},
		{"duplicate id", func() []byte {
			var b bytes.Buffer
			b.Write(validRaw[:bytes.Index(validRaw, []byte{0x01})])
			// Build two countries by decoding the valid country section separately.
			var one bytes.Buffer
			writeCountryString(&one, "AA")
			writeCountryString(&one, "A")
			appendUvarint(&one, zigzag(0))
			appendUvarint(&one, zigzag(0))
			appendUvarint(&one, 1)
			appendUvarint(&one, 1)
			appendUvarint(&one, 5)
			points := [][2]int64{{0, 0}, {10000, 0}, {10000, 10000}, {0, 10000}, {0, 0}}
			var prevLon, prevLat int64
			for _, point := range points {
				appendUvarint(&one, zigzag(point[0]-prevLon))
				appendUvarint(&one, zigzag(point[1]-prevLat))
				prevLon, prevLat = point[0], point[1]
			}
			b.Write(one.Bytes())
			b.Write(one.Bytes())
			return b.Bytes()
		}},
		{"missing anchor", func() []byte {
			var b bytes.Buffer
			writeCountryString(&b, "AA")
			writeCountryString(&b, "A")
			return b.Bytes()
		}},
		{"truncated anchor varint", func() []byte {
			var b bytes.Buffer
			writeCountryString(&b, "AA")
			writeCountryString(&b, "A")
			b.WriteByte(0x80)
			return b.Bytes()
		}},
		{"overflow anchor varint", func() []byte {
			var b bytes.Buffer
			writeCountryString(&b, "AA")
			writeCountryString(&b, "A")
			b.Write(overflowVarint())
			return b.Bytes()
		}},
		{"anchor out of range", func() []byte {
			var b bytes.Buffer
			writeCountryString(&b, "AA")
			writeCountryString(&b, "A")
			appendUvarint(&b, zigzag(1800001))
			appendUvarint(&b, zigzag(0))
			return b.Bytes()
		}},
		{"missing polygon count", func() []byte {
			var b bytes.Buffer
			writeCountryString(&b, "AA")
			writeCountryString(&b, "A")
			appendUvarint(&b, 0)
			appendUvarint(&b, 0)
			return b.Bytes()
		}},
		{"zero polygon count", func() []byte {
			var b bytes.Buffer
			writeCountryString(&b, "AA")
			writeCountryString(&b, "A")
			appendUvarint(&b, 0)
			appendUvarint(&b, 0)
			appendUvarint(&b, 0)
			return b.Bytes()
		}},
		{"polygon count exceeds header", func() []byte {
			var b bytes.Buffer
			writeCountryString(&b, "AA")
			writeCountryString(&b, "A")
			appendUvarint(&b, 0)
			appendUvarint(&b, 0)
			appendUvarint(&b, 2)
			return b.Bytes()
		}},
		{"missing ring count", func() []byte {
			var b bytes.Buffer
			writeCountryString(&b, "AA")
			writeCountryString(&b, "A")
			appendUvarint(&b, 0)
			appendUvarint(&b, 0)
			appendUvarint(&b, 1)
			return b.Bytes()
		}},
		{"ring count exceeds header", func() []byte {
			var b bytes.Buffer
			writeCountryString(&b, "AA")
			writeCountryString(&b, "A")
			appendUvarint(&b, 0)
			appendUvarint(&b, 0)
			appendUvarint(&b, 1)
			appendUvarint(&b, 2)
			return b.Bytes()
		}},
		{"point count too small", func() []byte {
			var b bytes.Buffer
			writeCountryString(&b, "AA")
			writeCountryString(&b, "A")
			appendUvarint(&b, 0)
			appendUvarint(&b, 0)
			appendUvarint(&b, 1)
			appendUvarint(&b, 1)
			appendUvarint(&b, 3)
			return b.Bytes()
		}},
		{"point count exceeds header", func() []byte {
			var b bytes.Buffer
			writeCountryString(&b, "AA")
			writeCountryString(&b, "A")
			appendUvarint(&b, 0)
			appendUvarint(&b, 0)
			appendUvarint(&b, 1)
			appendUvarint(&b, 1)
			appendUvarint(&b, 6)
			return b.Bytes()
		}},
		{"missing coordinate", func() []byte {
			var b bytes.Buffer
			writeCountryString(&b, "AA")
			writeCountryString(&b, "A")
			appendUvarint(&b, 0)
			appendUvarint(&b, 0)
			appendUvarint(&b, 1)
			appendUvarint(&b, 1)
			appendUvarint(&b, 5)
			return b.Bytes()
		}},
		{"truncated coordinate", func() []byte {
			var b bytes.Buffer
			b.Write(validRaw[:len(validRaw)-1])
			return b.Bytes()
		}},
		{"overflow coordinate", func() []byte {
			var b bytes.Buffer
			b.Write(validRaw[:len(validRaw)-10])
			b.Write(overflowVarint())
			return b.Bytes()
		}},
		{"coordinate out of range", func() []byte {
			var b bytes.Buffer
			writeCountryString(&b, "AA")
			writeCountryString(&b, "A")
			appendUvarint(&b, 0)
			appendUvarint(&b, 0)
			appendUvarint(&b, 1)
			appendUvarint(&b, 1)
			appendUvarint(&b, 5)
			points := [][2]int64{{0, 0}, {1800001, 0}, {0, 0}, {0, 0}, {0, 0}}
			var prevLon, prevLat int64
			for _, point := range points {
				appendUvarint(&b, zigzag(point[0]-prevLon))
				appendUvarint(&b, zigzag(point[1]-prevLat))
				prevLon, prevLat = point[0], point[1]
			}
			return b.Bytes()
		}},
		{"open ring", func() []byte {
			c := sampleEncodedCountry()
			// Use a valid payload from encodeCountries then break its closure inside raw.
			c.polygons[0].rings[0].coords = []int32{0, 0, 10000, 0, 10000, 10000, 0, 10000, 1, 1}
			var b bytes.Buffer
			writeCountryString(&b, c.id)
			writeCountryString(&b, c.name)
			appendUvarint(&b, zigzag(int64(c.anchorLon)))
			appendUvarint(&b, zigzag(int64(c.anchorLat)))
			appendUvarint(&b, 1)
			appendUvarint(&b, 1)
			appendUvarint(&b, 5)
			var prevLon, prevLat int64
			for i := 0; i < len(c.polygons[0].rings[0].coords); i += 2 {
				lon, lat := int64(c.polygons[0].rings[0].coords[i]), int64(c.polygons[0].rings[0].coords[i+1])
				appendUvarint(&b, zigzag(lon-prevLon))
				appendUvarint(&b, zigzag(lat-prevLat))
				prevLon, prevLat = lon, lat
			}
			return b.Bytes()
		}},
		{"zero area ring", func() []byte {
			var b bytes.Buffer
			writeCountryString(&b, "AA")
			writeCountryString(&b, "A")
			appendUvarint(&b, 0)
			appendUvarint(&b, 0)
			appendUvarint(&b, 1)
			appendUvarint(&b, 1)
			appendUvarint(&b, 5)
			points := [][2]int64{{0, 0}, {10000, 0}, {20000, 0}, {30000, 0}, {0, 0}}
			var prevLon, prevLat int64
			for _, point := range points {
				appendUvarint(&b, zigzag(point[0]-prevLon))
				appendUvarint(&b, zigzag(point[1]-prevLat))
				prevLon, prevLat = point[0], point[1]
			}
			return b.Bytes()
		}},
		{"trailing raw bytes", func() []byte { return append(append([]byte(nil), validRaw...), 0) }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			raw := tc.raw()
			points, countries, polygons, rings := uint32(5), uint32(1), uint32(1), uint32(1)
			if tc.name == "duplicate id" {
				points, countries, polygons, rings = 10, 2, 2, 2
			}
			asset := makeCountryTestAsset(t, raw, countries, polygons, rings, points)
			if _, err := DecodeCountries(asset); err == nil {
				t.Fatal("DecodeCountries() accepted malformed country payload")
			}
		})
	}
}

func TestCountryDatasetAccessorsAndIdentity(t *testing.T) {
	source := loadFixture(t, "countries.geojson")
	asset, _, err := GenerateCountriesAsset(source)
	if err != nil {
		t.Fatal(err)
	}
	dataset, err := DecodeCountries(asset)
	if err != nil {
		t.Fatal(err)
	}
	if datasetIdentity(asset) != dataset.Identity() || datasetIdentity([]byte("a")) == datasetIdentity([]byte("b")) {
		t.Fatal("dataset identity behavior unexpected")
	}
	countries := dataset.Countries()
	countries[0] = Country{id: "CHANGED"}
	again, ok := dataset.Country(0)
	if !ok || again.ID() != "TST" {
		t.Fatal("Countries copy mutation affected dataset")
	}
	polygons := again.Polygons()
	if len(polygons) != 1 {
		t.Fatalf("Polygons = %d", len(polygons))
	}
	polygons[0] = CountryPolygon{}
	againPoly, ok := again.Polygon(0)
	if !ok || againPoly.RingCount() != 2 {
		t.Fatal("Polygons copy mutation affected country")
	}
	rings := againPoly.Rings()
	rings[0] = CountryRing{}
	againRing, ok := againPoly.Ring(0)
	if !ok || againRing.Len() != 5 {
		t.Fatal("Rings copy mutation affected polygon")
	}
	if _, ok := again.Polygon(-1); ok {
		t.Fatal("Polygon(-1) returned ok")
	}
	if _, ok := again.Polygon(again.PolygonCount()); ok {
		t.Fatal("Polygon(count) returned ok")
	}
	if _, ok := againPoly.Ring(-1); ok {
		t.Fatal("Ring(-1) returned ok")
	}
	if _, ok := againPoly.Ring(againPoly.RingCount()); ok {
		t.Fatal("Ring(count) returned ok")
	}
	if _, _, ok := againRing.Point(-1); ok {
		t.Fatal("Point(-1) returned ok")
	}
	if _, _, ok := againRing.Point(againRing.Len()); ok {
		t.Fatal("Point(Len) returned ok")
	}
	if again.Contains(math.NaN(), 0) || again.Contains(0, 181) {
		t.Fatal("Contains accepted invalid coordinates")
	}
	var nilDataset *CountryDataset
	if nilDataset.CountryCount() != 0 || nilDataset.PolygonCount() != 0 ||
		nilDataset.RingCount() != 0 || nilDataset.PointCount() != 0 ||
		nilDataset.Identity() != 0 || nilDataset.Countries() != nil {
		t.Fatal("nil CountryDataset accessors failed")
	}
	if _, ok := nilDataset.Country(0); ok {
		t.Fatal("nil CountryDataset Country(0) returned ok")
	}
	if _, ok := dataset.Country(-1); ok {
		t.Fatal("Country(-1) returned ok")
	}
	if _, ok := dataset.Country(dataset.CountryCount()); ok {
		t.Fatal("Country(count) returned ok")
	}
}
