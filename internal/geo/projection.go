package geo

import "math"

const (
	// antipodalToleranceRadians is comfortably above double-precision haversine
	// uncertainty near pi (~2*sqrt(epsilon) ≈ 3e-8 rad) so exact antipodes are
	// rejected consistently across latitudes while ordinary points are unaffected.
	antipodalToleranceRadians = 1e-7
	// antipodalCheckWindowRadians gates the extra vector check. Haversine
	// distance near pi can under-report angular separation by roughly 3e-8 rad,
	// so only points within this conservative window need vector confirmation.
	antipodalCheckWindowRadians = 1e-6
)

func validProjectionCoordinate(lat, lon float64) bool {
	if math.IsNaN(lat) || math.IsNaN(lon) || math.IsInf(lat, 0) || math.IsInf(lon, 0) {
		return false
	}
	return lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180
}

// ProjectAzimuthalEquidistant projects a point onto the north-up
// azimuthal-equidistant plane centered on the origin. East and north are in
// nautical miles. Invalid coordinates and antipodal/geometrically ambiguous
// points return ok=false.
func ProjectAzimuthalEquidistant(lat, lon, originLat, originLon float64) (eastNM, northNM float64, ok bool) {
	if !validProjectionCoordinate(lat, lon) || !validProjectionCoordinate(originLat, originLon) {
		return 0, 0, false
	}
	distance := DistanceNM(originLat, originLon, lat, lon)
	if math.IsNaN(distance) || math.IsInf(distance, 0) {
		return 0, 0, false
	}
	if distance == 0 {
		return 0, 0, true
	}
	if distance >= earthRadiusNM*(math.Pi-antipodalCheckWindowRadians) &&
		isAntipodal(lat, lon, originLat, originLon) {
		return 0, 0, false
	}
	bearing := BearingDegrees(originLat, originLon, lat, lon)
	if math.IsNaN(bearing) || math.IsInf(bearing, 0) {
		return 0, 0, false
	}
	angle := bearing * (math.Pi / 180)
	east := distance * math.Sin(angle)
	north := distance * math.Cos(angle)
	if math.IsNaN(east) || math.IsNaN(north) || math.IsInf(east, 0) || math.IsInf(north, 0) {
		return 0, 0, false
	}
	return east, north, true
}

func isAntipodal(lat, lon, originLat, originLon float64) bool {
	const radians = math.Pi / 180
	originLatRad, originLonRad := originLat*radians, originLon*radians
	latRad, lonRad := lat*radians, lon*radians
	sinOriginLat, cosOriginLat := math.Sincos(originLatRad)
	sinOriginLon, cosOriginLon := math.Sincos(originLonRad)
	sinLat, cosLat := math.Sincos(latRad)
	sinLon, cosLon := math.Sincos(lonRad)
	x1, y1, z1 := cosOriginLat*cosOriginLon, cosOriginLat*sinOriginLon, sinOriginLat
	x2, y2, z2 := cosLat*cosLon, cosLat*sinLon, sinLat
	crossX := y1*z2 - z1*y2
	crossY := z1*x2 - x1*z2
	crossZ := x1*y2 - y1*x2
	cross := math.Hypot(math.Hypot(crossX, crossY), crossZ)
	dot := x1*x2 + y1*y2 + z1*z2
	return math.Atan2(cross, dot) >= math.Pi-antipodalToleranceRadians
}
