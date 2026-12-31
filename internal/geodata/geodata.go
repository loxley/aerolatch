// Package geodata provides the compact geodata format, immutable dataset
// types and deterministic Natural Earth asset generation.
package geodata

// Layer identifies the semantic kind of a geographic polyline.
type Layer uint8

const (
	LayerCoastline Layer = 1
	LayerBoundary  Layer = 2
)

func (l Layer) valid() bool {
	return l == LayerCoastline || l == LayerBoundary
}

// Line is an immutable read-only polyline backed by quantized coordinates.
// Its storage is unexported; Point returns decoded values without exposing
// mutable backing storage.
type Line struct {
	layer  Layer
	coords []int32
}

// Layer reports the semantic layer of the line.
func (l Line) Layer() Layer {
	return l.layer
}

// Len reports the number of points in the line.
func (l Line) Len() int {
	return len(l.coords) / 2
}

// Point returns the decoded geographic coordinates of the point at index i.
// It reports false when i is out of range.
func (l Line) Point(i int) (lon, lat float64, ok bool) {
	if i < 0 || i >= l.Len() {
		return 0, 0, false
	}
	return float64(l.coords[2*i]) / coordScale, float64(l.coords[2*i+1]) / coordScale, true
}

// Dataset is an immutable collection of decoded geographic lines.
type Dataset struct {
	lines      []Line
	pointCount int
}

// Decode validates and decodes a compact geodata asset.
func Decode(data []byte) (*Dataset, error) {
	encoded, pointCount, err := decodeLines(data)
	if err != nil {
		return nil, err
	}
	lines := make([]Line, len(encoded))
	for i, line := range encoded {
		lines[i] = Line{layer: line.layer, coords: line.coords}
	}
	return &Dataset{lines: lines, pointCount: pointCount}, nil
}

// LineCount reports the number of lines in the dataset.
func (d *Dataset) LineCount() int {
	if d == nil {
		return 0
	}
	return len(d.lines)
}

// PointCount reports the total number of points in the dataset.
func (d *Dataset) PointCount() int {
	if d == nil {
		return 0
	}
	return d.pointCount
}

// Line returns the line at index i.
func (d *Dataset) Line(i int) (Line, bool) {
	if d == nil || i < 0 || i >= len(d.lines) {
		return Line{}, false
	}
	return d.lines[i], true
}

// Lines returns a shallow copy of the line descriptors. Line coordinates
// remain unexported and immutable.
func (d *Dataset) Lines() []Line {
	if d == nil {
		return nil
	}
	out := make([]Line, len(d.lines))
	copy(out, d.lines)
	return out
}
