package geo

import "math"

const (
	// DefaultRouteSampleStepNM is a compact default maximum step for regional
	// and long-haul route sampling.
	DefaultRouteSampleStepNM = 25.0
	// MaxRouteSamples bounds allocation for invalid or absurdly fine steps.
	MaxRouteSamples = 16385
	routeTinyAngle  = 1e-15
)

// RoutePoint is a geographic position on a route.
type RoutePoint struct {
	Lat float64
	Lon float64
}

type routeVector struct {
	x float64
	y float64
	z float64
}

func routeVectorFromLatLon(lat, lon float64) routeVector {
	const radians = math.Pi / 180
	sinLat, cosLat := math.Sincos(lat * radians)
	sinLon, cosLon := math.Sincos(lon * radians)
	return routeVector{x: cosLat * cosLon, y: cosLat * sinLon, z: sinLat}
}

func (v routeVector) latLon() (lat, lon float64, ok bool) {
	norm := math.Hypot(math.Hypot(v.x, v.y), v.z)
	if !finiteFloat(norm) || norm <= 0 {
		return 0, 0, false
	}
	v.x /= norm
	v.y /= norm
	v.z /= norm
	lat = math.Atan2(v.z, math.Hypot(v.x, v.y)) * 180 / math.Pi
	lon = math.Atan2(v.y, v.x) * 180 / math.Pi
	if !finiteFloat(lat) || !finiteFloat(lon) {
		return 0, 0, false
	}
	return lat, lon, true
}

func routeDot(a, b routeVector) float64 {
	return a.x*b.x + a.y*b.y + a.z*b.z
}

func routeCross(a, b routeVector) routeVector {
	return routeVector{
		x: a.y*b.z - a.z*b.y,
		y: a.z*b.x - a.x*b.z,
		z: a.x*b.y - a.y*b.x,
	}
}

func routeNorm(v routeVector) float64 {
	return math.Hypot(math.Hypot(v.x, v.y), v.z)
}

func finiteFloat(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func routeEndpoints(lat1, lon1, lat2, lon2 float64) (p0, p1 routeVector, theta float64, ok bool) {
	if !validProjectionCoordinate(lat1, lon1) || !validProjectionCoordinate(lat2, lon2) {
		return routeVector{}, routeVector{}, 0, false
	}
	p0 = routeVectorFromLatLon(lat1, lon1)
	p1 = routeVectorFromLatLon(lat2, lon2)
	cross := routeCross(p0, p1)
	dot := routeDot(p0, p1)
	if !finiteFloat(dot) || !finiteFloat(cross.x) || !finiteFloat(cross.y) || !finiteFloat(cross.z) {
		return routeVector{}, routeVector{}, 0, false
	}
	theta = math.Atan2(routeNorm(cross), dot)
	if !finiteFloat(theta) || theta < 0 || theta >= math.Pi-antipodalToleranceRadians {
		return routeVector{}, routeVector{}, 0, false
	}
	return p0, p1, theta, true
}

// SampleGreatCircleRoute samples the shortest great-circle arc between two
// valid endpoints with at most maxStepNM between consecutive points. Endpoints
// are preserved exactly. Identical endpoints return a single point. Antipodal
// and near-antipodal routes within the projection antipodal guard return
// ok=false; invalid inputs and absurdly fine steps are rejected safely.
func SampleGreatCircleRoute(lat1, lon1, lat2, lon2, maxStepNM float64) ([]RoutePoint, bool) {
	if !finiteFloat(maxStepNM) || maxStepNM <= 0 {
		return nil, false
	}
	p0, p1, theta, ok := routeEndpoints(lat1, lon1, lat2, lon2)
	if !ok {
		return nil, false
	}
	if theta <= routeTinyAngle {
		return []RoutePoint{{Lat: lat1, Lon: lon1}}, true
	}
	distanceNM := theta * earthRadiusNM
	if !finiteFloat(distanceNM) {
		return nil, false
	}
	ratio := distanceNM / maxStepNM
	if !finiteFloat(ratio) {
		return nil, false
	}
	maxSteps := float64(MaxRouteSamples - 1)
	if ratio > maxSteps {
		return nil, false
	}
	stepsFloat := math.Ceil(ratio)
	if !finiteFloat(stepsFloat) || stepsFloat > maxSteps {
		return nil, false
	}
	if stepsFloat < 1 {
		stepsFloat = 1
	}
	steps := int(stepsFloat)
	if steps+1 > MaxRouteSamples {
		return nil, false
	}
	points := make([]RoutePoint, steps+1)
	points[0] = RoutePoint{Lat: lat1, Lon: lon1}
	points[steps] = RoutePoint{Lat: lat2, Lon: lon2}
	if steps == 1 {
		return points, true
	}
	sinTheta := math.Sin(theta)
	if !finiteFloat(sinTheta) || math.Abs(sinTheta) <= 0 {
		return nil, false
	}
	for i := 1; i < steps; i++ {
		t := float64(i) / float64(steps)
		a := math.Sin((1-t)*theta) / sinTheta
		b := math.Sin(t*theta) / sinTheta
		point := routeVector{
			x: a*p0.x + b*p1.x,
			y: a*p0.y + b*p1.y,
			z: a*p0.z + b*p1.z,
		}
		lat, lon, valid := point.latLon()
		if !valid {
			return nil, false
		}
		points[i] = RoutePoint{Lat: lat, Lon: lon}
	}
	return points, true
}

// GreatCircleMidpoint returns the spherical midpoint (and suitable future AEQD
// route focus) of the shortest great-circle route between valid endpoints.
func GreatCircleMidpoint(lat1, lon1, lat2, lon2 float64) (lat, lon float64, ok bool) {
	p0, p1, theta, ok := routeEndpoints(lat1, lon1, lat2, lon2)
	if !ok {
		return 0, 0, false
	}
	if theta <= routeTinyAngle {
		return lat1, lon1, true
	}
	sinTheta := math.Sin(theta)
	if !finiteFloat(sinTheta) || math.Abs(sinTheta) <= 0 {
		return 0, 0, false
	}
	half := math.Sin(theta*0.5) / sinTheta
	mid := routeVector{
		x: half * (p0.x + p1.x),
		y: half * (p0.y + p1.y),
		z: half * (p0.z + p1.z),
	}
	lat, lon, valid := mid.latLon()
	if !valid {
		return 0, 0, false
	}
	return lat, lon, true
}
