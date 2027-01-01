package geo

import "math"

// DestinationPoint projects a great-circle destination from an origin
// coordinate along a bearing (degrees clockwise from north) for a distance in
// nautical miles. It returns ok=false for invalid inputs.
func DestinationPoint(lat, lon, bearingDeg, distanceNM float64) (destLat, destLon float64, ok bool) {
	if !validProjectionCoordinate(lat, lon) || math.IsNaN(bearingDeg) || math.IsInf(bearingDeg, 0) ||
		math.IsNaN(distanceNM) || math.IsInf(distanceNM, 0) || distanceNM < 0 {
		return 0, 0, false
	}
	if distanceNM == 0 {
		return lat, lon, true
	}
	const radians = math.Pi / 180
	latRad, lonRad := lat*radians, lon*radians
	bearing := bearingDeg * radians
	angularDistance := distanceNM / earthRadiusNM
	sinLat, cosLat := math.Sincos(latRad)
	sinAngular, cosAngular := math.Sincos(angularDistance)
	sinBearing, cosBearing := math.Sincos(bearing)
	sinDestLat := sinLat*cosAngular + cosLat*sinAngular*cosBearing
	if sinDestLat < -1 {
		sinDestLat = -1
	} else if sinDestLat > 1 {
		sinDestLat = 1
	}
	destLatRad := math.Asin(sinDestLat)
	deltaLon := math.Atan2(
		sinBearing*sinAngular*cosLat,
		cosAngular-sinLat*sinDestLat,
	)
	destLonRad := math.Mod(lonRad+deltaLon+math.Pi, 2*math.Pi)
	if destLonRad < 0 {
		destLonRad += 2 * math.Pi
	}
	destLonRad -= math.Pi
	destLat = destLatRad / radians
	destLon = destLonRad / radians
	if math.IsNaN(destLat) || math.IsNaN(destLon) || math.IsInf(destLat, 0) || math.IsInf(destLon, 0) {
		return 0, 0, false
	}
	return destLat, destLon, true
}
