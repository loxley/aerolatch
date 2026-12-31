package geo

import "math"

const antipodalEpsilonRadians = 1e-14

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
	if distance >= earthRadiusNM*(math.Pi-antipodalEpsilonRadians) {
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
