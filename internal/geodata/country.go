package geodata

import (
	"hash/fnv"
	"math"
)

// CountryDataset is an immutable collection of countries and their polygon
// geometry. It is safe for concurrent readers.
type CountryDataset struct {
	countries    []Country
	identity     uint64
	polygonCount int
	ringCount    int
	pointCount   int
}

// Country is an immutable country record with a stable ID, display name,
// default label anchor and polygon geometry.
type Country struct {
	id        string
	name      string
	anchorLon int32
	anchorLat int32
	polygons  []CountryPolygon
}

// CountryPolygon is an immutable polygon described by its rings. Rings are
// interpreted with the even-odd rule, so holes and disjoint pieces are handled
// without ring-order assumptions.
type CountryPolygon struct {
	rings []CountryRing
}

// CountryRing is an immutable closed ring of quantized longitude/latitude
// coordinates.
type CountryRing struct {
	coords []int32
	minLon int32
	minLat int32
	maxLon int32
	maxLat int32
}

func datasetIdentity(data []byte) uint64 {
	h := fnv.New64a()
	_, _ = h.Write(data)
	return h.Sum64()
}

// Identity returns a stable content identity for the decoded dataset.
func (d *CountryDataset) Identity() uint64 {
	if d == nil {
		return 0
	}
	return d.identity
}

// CountryCount reports the number of countries in the dataset.
func (d *CountryDataset) CountryCount() int {
	if d == nil {
		return 0
	}
	return len(d.countries)
}

// PolygonCount reports the total number of polygons in the dataset.
func (d *CountryDataset) PolygonCount() int {
	if d == nil {
		return 0
	}
	return d.polygonCount
}

// RingCount reports the total number of rings in the dataset.
func (d *CountryDataset) RingCount() int {
	if d == nil {
		return 0
	}
	return d.ringCount
}

// PointCount reports the total number of ring vertices in the dataset.
func (d *CountryDataset) PointCount() int {
	if d == nil {
		return 0
	}
	return d.pointCount
}

// Country returns the country at index i.
func (d *CountryDataset) Country(i int) (Country, bool) {
	if d == nil || i < 0 || i >= len(d.countries) {
		return Country{}, false
	}
	return d.countries[i], true
}

// Countries returns a copy of the country descriptors. Nested geometry
// storage remains unexported and immutable.
func (d *CountryDataset) Countries() []Country {
	if d == nil {
		return nil
	}
	out := make([]Country, len(d.countries))
	copy(out, d.countries)
	return out
}

// ID returns the stable country identifier.
func (c Country) ID() string {
	return c.id
}

// Name returns the sanitized display name.
func (c Country) Name() string {
	return c.name
}

// Anchor returns the default Natural Earth label anchor in degrees.
func (c Country) Anchor() (lon, lat float64) {
	return float64(c.anchorLon) / coordScale, float64(c.anchorLat) / coordScale
}

// PolygonCount reports the number of polygons attached to the country.
func (c Country) PolygonCount() int {
	return len(c.polygons)
}

// Polygon returns the polygon at index i.
func (c Country) Polygon(i int) (CountryPolygon, bool) {
	if i < 0 || i >= len(c.polygons) {
		return CountryPolygon{}, false
	}
	return c.polygons[i], true
}

// Polygons returns a copy of the polygon descriptors.
func (c Country) Polygons() []CountryPolygon {
	out := make([]CountryPolygon, len(c.polygons))
	copy(out, c.polygons)
	return out
}

// Contains reports whether the coordinate lies inside the country using the
// even-odd rule across all rings, which handles polygon holes and disjoint
// pieces consistently.
func (c Country) Contains(lat, lon float64) bool {
	if math.IsNaN(lat) || math.IsNaN(lon) || math.IsInf(lat, 0) || math.IsInf(lon, 0) ||
		lat < -90 || lat > 90 || lon < -180 || lon > 180 {
		return false
	}
	inside := false
	for _, polygon := range c.polygons {
		for _, ring := range polygon.rings {
			if ring.contains(lon, lat) {
				inside = !inside
			}
		}
	}
	return inside
}

// RingCount reports the number of rings in the polygon.
func (p CountryPolygon) RingCount() int {
	return len(p.rings)
}

// Ring returns the ring at index i.
func (p CountryPolygon) Ring(i int) (CountryRing, bool) {
	if i < 0 || i >= len(p.rings) {
		return CountryRing{}, false
	}
	return p.rings[i], true
}

// Rings returns a copy of the ring descriptors.
func (p CountryPolygon) Rings() []CountryRing {
	out := make([]CountryRing, len(p.rings))
	copy(out, p.rings)
	return out
}

// Len reports the number of vertices in the closed ring.
func (r CountryRing) Len() int {
	return len(r.coords) / 2
}

// Point returns the decoded longitude and latitude at index i.
func (r CountryRing) Point(i int) (lon, lat float64, ok bool) {
	if i < 0 || i >= r.Len() {
		return 0, 0, false
	}
	return float64(r.coords[2*i]) / coordScale, float64(r.coords[2*i+1]) / coordScale, true
}

// Bounds returns the ring's quantized longitude/latitude bounding box.
func (r CountryRing) Bounds() (minLon, minLat, maxLon, maxLat float64) {
	return float64(r.minLon) / coordScale, float64(r.minLat) / coordScale,
		float64(r.maxLon) / coordScale, float64(r.maxLat) / coordScale
}

func (r CountryRing) contains(lon, lat float64) bool {
	if lon < float64(r.minLon)/coordScale || lon > float64(r.maxLon)/coordScale ||
		lat < float64(r.minLat)/coordScale || lat > float64(r.maxLat)/coordScale {
		return false
	}
	inside := false
	pointCount := len(r.coords) / 2
	for i := 0; i < pointCount; i++ {
		j := i + 1
		if j == pointCount {
			j = 0
		}
		x1, y1 := float64(r.coords[2*i])/coordScale, float64(r.coords[2*i+1])/coordScale
		x2, y2 := float64(r.coords[2*j])/coordScale, float64(r.coords[2*j+1])/coordScale
		if (y1 > lat) != (y2 > lat) {
			x := x1 + (lat-y1)*(x2-x1)/(y2-y1)
			if lon < x {
				inside = !inside
			}
		}
	}
	return inside
}
