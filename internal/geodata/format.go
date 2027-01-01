package geodata

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
)

const (
	formatMagic      = "AEROGD01"
	formatVersion    = uint16(1)
	formatHeaderSize = 32
	coordScale       = 10000

	maxEncodedBytes = 500 * 1024
	maxRawBytes     = 16 * 1024 * 1024
	maxLines        = 100000
	maxPoints       = 10000000
)

var (
	ErrInvalidFormat = errors.New("geodata: invalid format")
	ErrCorruptData   = errors.New("geodata: corrupt data")
)

type encodedLine struct {
	layer  Layer
	coords []int32
}

func encodeLines(lines []encodedLine) ([]byte, error) {
	if len(lines) > maxLines {
		return nil, fmt.Errorf("%w: too many lines", ErrInvalidFormat)
	}
	var raw bytes.Buffer
	totalPoints := 0
	for _, line := range lines {
		if len(line.coords)%2 != 0 {
			return nil, fmt.Errorf("%w: odd coordinate count", ErrInvalidFormat)
		}
		pointCount := len(line.coords) / 2
		if pointCount < 2 {
			return nil, fmt.Errorf("%w: degenerate line", ErrInvalidFormat)
		}
		totalPoints += pointCount
		if totalPoints > maxPoints {
			return nil, fmt.Errorf("%w: too many points", ErrInvalidFormat)
		}
		if !line.layer.valid() {
			return nil, fmt.Errorf("%w: invalid layer %d", ErrInvalidFormat, line.layer)
		}
		raw.WriteByte(byte(line.layer))
		appendUvarint(&raw, uint64(pointCount))
		prevLon, prevLat := int64(0), int64(0)
		for i := 0; i < len(line.coords); i += 2 {
			lon := int64(line.coords[i])
			lat := int64(line.coords[i+1])
			if !validQuantized(lon, lat) {
				return nil, fmt.Errorf("%w: coordinate out of range", ErrInvalidFormat)
			}
			appendUvarint(&raw, zigzag(lon-prevLon))
			appendUvarint(&raw, zigzag(lat-prevLat))
			prevLon, prevLat = lon, lat
		}
	}
	if raw.Len() > maxRawBytes {
		return nil, fmt.Errorf("%w: payload exceeds limit", ErrInvalidFormat)
	}

	var compressed bytes.Buffer
	zw, err := zlib.NewWriterLevel(&compressed, zlib.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := zw.Write(raw.Bytes()); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	if compressed.Len()+formatHeaderSize > maxEncodedBytes {
		return nil, fmt.Errorf("%w: encoded asset exceeds %d bytes", ErrInvalidFormat, maxEncodedBytes)
	}

	out := make([]byte, formatHeaderSize, formatHeaderSize+compressed.Len())
	copy(out[:8], formatMagic)
	binary.LittleEndian.PutUint16(out[8:10], formatVersion)
	binary.LittleEndian.PutUint16(out[10:12], 0)
	binary.LittleEndian.PutUint32(out[12:16], coordScale)
	binary.LittleEndian.PutUint32(out[16:20], uint32(len(lines)))
	binary.LittleEndian.PutUint32(out[20:24], uint32(totalPoints))
	binary.LittleEndian.PutUint32(out[24:28], uint32(raw.Len()))
	binary.LittleEndian.PutUint32(out[28:32], uint32(compressed.Len()))
	out = append(out, compressed.Bytes()...)
	return out, nil
}

func decodeLines(data []byte) ([]encodedLine, int, error) {
	if len(data) < formatHeaderSize {
		return nil, 0, fmt.Errorf("%w: short header", ErrInvalidFormat)
	}
	if len(data) > maxEncodedBytes {
		return nil, 0, fmt.Errorf("%w: encoded asset exceeds limit", ErrInvalidFormat)
	}
	if string(data[:8]) != formatMagic {
		return nil, 0, fmt.Errorf("%w: bad magic", ErrInvalidFormat)
	}
	version := binary.LittleEndian.Uint16(data[8:10])
	if version != formatVersion {
		return nil, 0, fmt.Errorf("%w: unsupported version %d", ErrInvalidFormat, version)
	}
	flags := binary.LittleEndian.Uint16(data[10:12])
	if flags != 0 {
		return nil, 0, fmt.Errorf("%w: unsupported flags %d", ErrInvalidFormat, flags)
	}
	scale := binary.LittleEndian.Uint32(data[12:16])
	if scale != coordScale {
		return nil, 0, fmt.Errorf("%w: unsupported scale %d", ErrInvalidFormat, scale)
	}
	lineCount := binary.LittleEndian.Uint32(data[16:20])
	pointCount := binary.LittleEndian.Uint32(data[20:24])
	rawLen := binary.LittleEndian.Uint32(data[24:28])
	compressedLen := binary.LittleEndian.Uint32(data[28:32])
	if lineCount > maxLines || pointCount > maxPoints {
		return nil, 0, fmt.Errorf("%w: count exceeds limit", ErrInvalidFormat)
	}
	if lineCount > 0 && pointCount < uint32(lineCount)*2 {
		return nil, 0, fmt.Errorf("%w: point count too small", ErrInvalidFormat)
	}
	if rawLen > maxRawBytes {
		return nil, 0, fmt.Errorf("%w: payload length exceeds limit", ErrInvalidFormat)
	}
	if uint64(compressedLen) != uint64(len(data)-formatHeaderSize) {
		return nil, 0, fmt.Errorf("%w: compressed length mismatch", ErrInvalidFormat)
	}

	compressedReader := bytes.NewReader(data[formatHeaderSize:])
	zr, err := zlib.NewReader(compressedReader)
	if err != nil {
		return nil, 0, fmt.Errorf("%w: %v", ErrCorruptData, err)
	}
	raw, readErr := io.ReadAll(io.LimitReader(zr, int64(rawLen)+1))
	closeErr := zr.Close()
	if readErr != nil {
		return nil, 0, fmt.Errorf("%w: %v", ErrCorruptData, readErr)
	}
	if closeErr != nil {
		return nil, 0, fmt.Errorf("%w: %v", ErrCorruptData, closeErr)
	}
	if compressedReader.Len() != 0 {
		return nil, 0, fmt.Errorf("%w: trailing compressed bytes", ErrCorruptData)
	}
	if len(raw) != int(rawLen) {
		return nil, 0, fmt.Errorf("%w: decoded length mismatch", ErrCorruptData)
	}

	lines, decodedPoints, err := decodePayload(raw, int(lineCount), int(pointCount))
	if err != nil {
		return nil, 0, err
	}
	if decodedPoints != int(pointCount) {
		return nil, 0, fmt.Errorf("%w: point count mismatch", ErrCorruptData)
	}
	return lines, decodedPoints, nil
}

func decodePayload(raw []byte, wantLines, wantPoints int) ([]encodedLine, int, error) {
	lines := make([]encodedLine, 0, wantLines)
	pos := 0
	totalPoints := 0
	for i := 0; i < wantLines; i++ {
		if pos >= len(raw) {
			return nil, 0, fmt.Errorf("%w: missing line header", ErrCorruptData)
		}
		layer := Layer(raw[pos])
		pos++
		if !layer.valid() {
			return nil, 0, fmt.Errorf("%w: invalid layer %d", ErrCorruptData, layer)
		}
		countU, n := binary.Uvarint(raw[pos:])
		if n <= 0 {
			return nil, 0, fmt.Errorf("%w: invalid point count varint", ErrCorruptData)
		}
		pos += n
		if countU < 2 || countU > maxPoints {
			return nil, 0, fmt.Errorf("%w: invalid point count %d", ErrCorruptData, countU)
		}
		pointCount := int(countU)
		if totalPoints+pointCount > wantPoints {
			return nil, 0, fmt.Errorf("%w: point count exceeds header", ErrCorruptData)
		}
		totalPoints += pointCount
		coords := make([]int32, 0, pointCount*2)
		var prevLon, prevLat int64
		for j := 0; j < pointCount; j++ {
			dlon, next, err := readDelta(raw, pos)
			if err != nil {
				return nil, 0, err
			}
			pos = next
			dlat, next, err := readDelta(raw, pos)
			if err != nil {
				return nil, 0, err
			}
			pos = next
			prevLon += dlon
			prevLat += dlat
			if !validQuantized(prevLon, prevLat) {
				return nil, 0, fmt.Errorf("%w: coordinate out of range", ErrCorruptData)
			}
			coords = append(coords, int32(prevLon), int32(prevLat))
		}
		if totalPoints > maxPoints {
			return nil, 0, fmt.Errorf("%w: too many decoded points", ErrCorruptData)
		}
		lines = append(lines, encodedLine{layer: layer, coords: coords})
	}
	if pos != len(raw) {
		return nil, 0, fmt.Errorf("%w: trailing payload bytes", ErrCorruptData)
	}
	return lines, totalPoints, nil
}

func readDelta(raw []byte, pos int) (int64, int, error) {
	if pos >= len(raw) {
		return 0, pos, fmt.Errorf("%w: missing coordinate varint", ErrCorruptData)
	}
	u, n := binary.Uvarint(raw[pos:])
	if n == 0 {
		return 0, pos, fmt.Errorf("%w: truncated varint", ErrCorruptData)
	}
	if n < 0 || u > math.MaxUint32 {
		return 0, pos, fmt.Errorf("%w: varint overflow", ErrCorruptData)
	}
	return unzigzag(u), pos + n, nil
}

func appendUvarint(dst *bytes.Buffer, v uint64) {
	var buf [binary.MaxVarintLen64]byte
	n := binary.PutUvarint(buf[:], v)
	dst.Write(buf[:n])
}

func zigzag(v int64) uint64 {
	return uint64(v<<1) ^ uint64(v>>63)
}

func unzigzag(u uint64) int64 {
	return int64(u>>1) ^ -int64(u&1)
}

func validQuantized(lon, lat int64) bool {
	return lon >= -180*coordScale && lon <= 180*coordScale &&
		lat >= -90*coordScale && lat <= 90*coordScale
}
