package mapview

import (
	"math"

	"aerolatch/internal/geodata"
)

func viewportCapRadiusNM(metrics rasterMetrics, camera Camera) float64 {
	if !camera.valid() {
		return 0
	}
	maxRadius := 0.0
	for _, corner := range [][2]float64{
		{0, 0},
		{float64(metrics.unitsX), 0},
		{0, float64(metrics.unitsY)},
		{float64(metrics.unitsX), float64(metrics.unitsY)},
	} {
		point := metrics.projectedFromGrid(corner[0], corner[1], camera)
		if radius := math.Hypot(point.EastNM, point.NorthNM); radius > maxRadius {
			maxRadius = radius
		}
	}
	return maxRadius
}

func normalizeLonDelta(degrees float64) float64 {
	delta := math.Mod(degrees+180, 360)
	if delta < 0 {
		delta += 360
	}
	return delta - 180
}

func nearestLonDeltaRadians(lon, minLon, maxLon float64) float64 {
	if minLon > maxLon {
		minLon, maxLon = maxLon, minLon
	}
	if maxLon-minLon >= 360 || (lon >= minLon && lon <= maxLon) {
		return 0
	}
	toMin := math.Abs(normalizeLonDelta(lon - minLon))
	toMax := math.Abs(normalizeLonDelta(lon - maxLon))
	delta := toMin
	if toMax < delta {
		delta = toMax
	}
	return delta * math.Pi / 180
}

// minimumDistanceToRectNM returns the exact minimum great-circle distance
// from (lat, lon) to a longitude/latitude rectangle. Bounds are spherical, so
// this is a conservative lower bound for any ring contained in that box.
func minimumDistanceToRectNM(lat, lon, minLon, minLat, maxLon, maxLat float64) float64 {
	if minLat > maxLat {
		minLat, maxLat = maxLat, minLat
	}
	const radians = math.Pi / 180
	latRad := lat * radians
	sinLat, cosLat := math.Sincos(latRad)
	deltaLon := nearestLonDeltaRadians(lon, minLon, maxLon)
	a := sinLat
	b := cosLat * math.Cos(deltaLon)
	minLatRad, maxLatRad := minLat*radians, maxLat*radians
	f := func(latitude float64) float64 {
		return a*math.Sin(latitude) + b*math.Cos(latitude)
	}
	maxDot := math.Max(f(minLatRad), f(maxLatRad))
	critical := math.Atan2(a, b)
	magnitude := math.Hypot(a, b)
	for k := -1; k <= 1; k++ {
		candidate := critical + float64(k)*2*math.Pi
		if candidate >= minLatRad && candidate <= maxLatRad && magnitude > maxDot {
			maxDot = magnitude
		}
	}
	if maxDot > 1 {
		maxDot = 1
	} else if maxDot < -1 {
		maxDot = -1
	}
	return math.Acos(maxDot) * countryLabelEarthRadiusNM
}

func ringOutsideViewportCap(ring geodata.CountryRing, opts StaticOptions, viewportRadiusNM float64) bool {
	minLon, minLat, maxLon, maxLat := ring.Bounds()
	minimum := minimumDistanceToRectNM(opts.ReferenceLat, opts.ReferenceLon, minLon, minLat, maxLon, maxLat)
	return minimum > viewportRadiusNM+countryLabelCullMarginNM
}
