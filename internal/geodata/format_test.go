package geodata

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"math"
	"testing"
)

func makeTestAsset(t *testing.T, raw []byte, lineCount, pointCount uint32) []byte {
	t.Helper()
	var compressed bytes.Buffer
	zw := zlib.NewWriter(&compressed)
	if _, err := zw.Write(raw); err != nil {
		t.Fatalf("write zlib: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zlib: %v", err)
	}
	out := make([]byte, formatHeaderSize, formatHeaderSize+compressed.Len())
	copy(out[:8], formatMagic)
	binary.LittleEndian.PutUint16(out[8:10], formatVersion)
	binary.LittleEndian.PutUint32(out[12:16], coordScale)
	binary.LittleEndian.PutUint32(out[16:20], lineCount)
	binary.LittleEndian.PutUint32(out[20:24], pointCount)
	binary.LittleEndian.PutUint32(out[24:28], uint32(len(raw)))
	binary.LittleEndian.PutUint32(out[28:32], uint32(compressed.Len()))
	out = append(out, compressed.Bytes()...)
	return out
}

func rawVarint(v uint64) []byte {
	var buf bytes.Buffer
	appendUvarint(&buf, v)
	return buf.Bytes()
}

func TestEncodeDecodeRoundTrip(t *testing.T) {
	lines := []encodedLine{
		{layer: LayerCoastline, coords: []int32{-1800000, -900000, 1800000, 900000}},
		{layer: LayerBoundary, coords: []int32{10000, 20000, 10001, 20001, 10002, 20002}},
	}
	asset, err := encodeLines(lines)
	if err != nil {
		t.Fatalf("encodeLines() error = %v", err)
	}
	decoded, pointCount, err := decodeLines(asset)
	if err != nil {
		t.Fatalf("decodeLines() error = %v", err)
	}
	if pointCount != 5 || len(decoded) != 2 {
		t.Fatalf("decoded counts = %d lines, %d points", len(decoded), pointCount)
	}
	if decoded[0].layer != LayerCoastline || len(decoded[0].coords) != 4 {
		t.Fatalf("first line = %+v", decoded[0])
	}
	if decoded[1].layer != LayerBoundary || len(decoded[1].coords) != 6 {
		t.Fatalf("second line = %+v", decoded[1])
	}
	dataset, err := Decode(asset)
	if err != nil {
		t.Fatalf("Decode() error = %v", err)
	}
	line, ok := dataset.Line(1)
	if !ok || line.Layer() != LayerBoundary || line.Len() != 3 {
		t.Fatalf("dataset line = (%+v, %v)", line, ok)
	}
	lon, lat, ok := line.Point(2)
	if !ok || lon != 1.0002 || lat != 2.0002 {
		t.Fatalf("Point(2) = (%v, %v, %v)", lon, lat, ok)
	}
}

func TestEncodeLinesErrors(t *testing.T) {
	tests := []struct {
		name  string
		lines []encodedLine
	}{
		{"too many lines", make([]encodedLine, maxLines+1)},
		{"odd coordinates", []encodedLine{{layer: LayerCoastline, coords: []int32{1}}}},
		{"degenerate line", []encodedLine{{layer: LayerCoastline, coords: []int32{1, 2}}}},
		{"invalid layer", []encodedLine{{layer: Layer(99), coords: []int32{1, 2, 3, 4}}}},
		{"coordinate out of range", []encodedLine{{layer: LayerCoastline, coords: []int32{1800001, 0, 0, 0}}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := encodeLines(tc.lines); !errors.Is(err, ErrInvalidFormat) {
				t.Fatalf("encodeLines() error = %v, want ErrInvalidFormat", err)
			}
		})
	}
}

func TestDecodeRejectsMalformedHeaders(t *testing.T) {
	validRaw := []byte{byte(LayerCoastline), 2, 0, 0, 0, 0}
	valid := makeTestAsset(t, validRaw, 1, 2)
	clone := func() []byte { return append([]byte(nil), valid...) }
	tests := []struct {
		name   string
		mutate func([]byte) []byte
	}{
		{"short header", func([]byte) []byte { return []byte("short") }},
		{"oversized encoded", func([]byte) []byte { return make([]byte, maxEncodedBytes+1) }},
		{"bad magic", func(b []byte) []byte { b[0] = 'X'; return b }},
		{"bad version", func(b []byte) []byte { binary.LittleEndian.PutUint16(b[8:10], 2); return b }},
		{"bad flags", func(b []byte) []byte { binary.LittleEndian.PutUint16(b[10:12], 1); return b }},
		{"bad scale", func(b []byte) []byte { binary.LittleEndian.PutUint32(b[12:16], 100); return b }},
		{"too many lines", func(b []byte) []byte { binary.LittleEndian.PutUint32(b[16:20], maxLines+1); return b }},
		{"too many points", func(b []byte) []byte { binary.LittleEndian.PutUint32(b[20:24], maxPoints+1); return b }},
		{"point count too small", func(b []byte) []byte { binary.LittleEndian.PutUint32(b[20:24], 1); return b }},
		{"raw payload too large", func(b []byte) []byte { binary.LittleEndian.PutUint32(b[24:28], maxRawBytes+1); return b }},
		{"compressed length mismatch", func(b []byte) []byte { return append(b, 0) }},
		{"compressed payload truncated", func(b []byte) []byte { return b[:len(b)-1] }},
		{"trailing compressed garbage", func(b []byte) []byte {
			b = append(b, 0x42)
			binary.LittleEndian.PutUint32(b[28:32], uint32(len(b)-formatHeaderSize))
			return b
		}},
		{"corrupt zlib", func(b []byte) []byte { b[formatHeaderSize] ^= 0xff; return b }},
		{"raw length mismatch", func(b []byte) []byte { binary.LittleEndian.PutUint32(b[24:28], uint32(len(validRaw)+1)); return b }},
		{"wrong point count", func(b []byte) []byte { binary.LittleEndian.PutUint32(b[20:24], 3); return b }},
		{"header line count too high", func(b []byte) []byte { binary.LittleEndian.PutUint32(b[16:20], 2); return b }},
		{"header line count too low", func(b []byte) []byte {
			binary.LittleEndian.PutUint32(b[16:20], 0)
			binary.LittleEndian.PutUint32(b[20:24], 0)
			return b
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			asset := tc.mutate(clone())
			if _, _, err := decodeLines(asset); err == nil {
				t.Fatal("decodeLines() accepted malformed asset")
			}
		})
	}
}

func TestDecodeRejectsMalformedPayloads(t *testing.T) {
	overflow := rawVarint(uint64(math.MaxUint32) + 1)
	outOfRangeLon := rawVarint(zigzag(180*coordScale + 1))
	tests := []struct {
		name       string
		raw        []byte
		lineCount  uint32
		pointCount uint32
	}{
		{"invalid layer", []byte{99}, 1, 2},
		{"truncated count varint", []byte{byte(LayerCoastline), 0x80}, 1, 2},
		{"invalid count", []byte{byte(LayerCoastline), 1, 0, 0}, 1, 2},
		{"count exceeds header", []byte{byte(LayerCoastline), 3}, 1, 2},
		{"missing coordinate", []byte{byte(LayerCoastline), 2}, 1, 2},
		{"truncated coordinate varint", append([]byte{byte(LayerCoastline), 2}, 0x80), 1, 2},
		{"overflow coordinate varint", append([]byte{byte(LayerCoastline), 2}, overflow...), 1, 2},
		{"out of range coordinate", append(append([]byte{byte(LayerCoastline), 2}, outOfRangeLon...), 0, 0), 1, 2},
		{"trailing payload", append([]byte{byte(LayerCoastline), 2, 0, 0, 0, 0}, 1), 1, 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			asset := makeTestAsset(t, tc.raw, tc.lineCount, tc.pointCount)
			if _, _, err := decodeLines(asset); err == nil {
				t.Fatal("decodeLines() accepted malformed payload")
			}
		})
	}
}

func TestDecodeEmptyDataset(t *testing.T) {
	asset, err := encodeLines(nil)
	if err != nil {
		t.Fatalf("encodeLines(nil) error = %v", err)
	}
	dataset, err := Decode(asset)
	if err != nil {
		t.Fatalf("Decode() error = %v", err)
	}
	if dataset.LineCount() != 0 || dataset.PointCount() != 0 {
		t.Fatalf("empty dataset counts = (%d, %d)", dataset.LineCount(), dataset.PointCount())
	}
}
