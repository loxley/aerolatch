package geo

import (
	"math"
	"testing"
)

func TestProjectAzimuthalEquidistantOriginAndCardinals(t *testing.T) {
	const originLat, originLon = 55.605, 13.0038

	t.Run("origin", func(t *testing.T) {
		east, north, ok := ProjectAzimuthalEquidistant(originLat, originLon, originLat, originLon)
		if !ok || east != 0 || north != 0 {
			t.Fatalf("origin projection = (%v, %v, %v), want (0, 0, true)", east, north, ok)
		}
	})

	for _, tc := range []struct {
		name           string
		lat, lon       float64
		wantEast       float64
		wantNorth      float64
		checkComponent bool
	}{
		{"north", originLat + 1, originLon, 0, 60.04046, true},
		{"south", originLat - 1, originLon, 0, -60.04046, true},
		{"east", originLat, originLon + 1, 34.0, 0.2442276, true},
		{"west", originLat, originLon - 1, -34.0, 0.2442276, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			east, north, ok := ProjectAzimuthalEquidistant(tc.lat, tc.lon, originLat, originLon)
			if !ok {
				t.Fatal("projection returned ok=false")
			}
			distance := DistanceNM(originLat, originLon, tc.lat, tc.lon)
			bearing := BearingDegrees(originLat, originLon, tc.lat, tc.lon) * math.Pi / 180
			if got := math.Hypot(east, north); math.Abs(got-distance) > 1e-9 {
				t.Fatalf("radial distance = %v, want %v", got, distance)
			}
			if math.Abs(east-distance*math.Sin(bearing)) > 1e-9 || math.Abs(north-distance*math.Cos(bearing)) > 1e-9 {
				t.Fatalf("bearing mismatch: (%v,%v) vs bearing %v", east, north, bearing*180/math.Pi)
			}
			switch tc.name {
			case "north":
				if math.Abs(north-tc.wantNorth) > 0.001 || math.Abs(east) > 1e-9 {
					t.Fatalf("north = (%v,%v), want approximately (0,%v)", east, north, tc.wantNorth)
				}
			case "south":
				if math.Abs(north-tc.wantNorth) > 0.001 || math.Abs(east) > 1e-9 {
					t.Fatalf("south = (%v,%v), want approximately (0,%v)", east, north, tc.wantNorth)
				}
			case "east":
				if east <= 0 || math.Abs(north-tc.wantNorth) > 0.001 {
					t.Fatalf("east = (%v,%v), want positive east and north approximately %v", east, north, tc.wantNorth)
				}
			case "west":
				if east >= 0 || math.Abs(north-tc.wantNorth) > 0.001 {
					t.Fatalf("west = (%v,%v), want negative east and north approximately %v", east, north, tc.wantNorth)
				}
			}
		})
	}
}

func TestProjectAzimuthalEquidistantHemispheresAndAntimeridian(t *testing.T) {
	cases := []struct {
		name                        string
		lat, lon, lat0, lon0        float64
		wantEastSign, wantNorthSign int
	}{
		{"northern hemisphere northward", 60, 15, 50, 15, 0, 1},
		{"southern hemisphere southward", -60, 15, -50, 15, 0, -1},
		{"eastern hemisphere eastward", 50, 20, 50, 15, 1, 1},
		{"western hemisphere westward", 50, 10, 50, 15, -1, 1},
		{"antimeridian eastward crossing", 0, -179.9, 0, 179.9, 1, 0},
		{"antimeridian westward crossing", 0, 179.9, 0, -179.9, -1, 0},
		{"high latitude eastward", 80, 25, 80, 15, 1, 1},
		{"north pole from high latitude", 90, 0, 80, 15, 0, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			east, north, ok := ProjectAzimuthalEquidistant(tc.lat, tc.lon, tc.lat0, tc.lon0)
			if !ok {
				t.Fatal("projection returned ok=false")
			}
			distance := DistanceNM(tc.lat0, tc.lon0, tc.lat, tc.lon)
			if math.Abs(math.Hypot(east, north)-distance) > 1e-9 {
				t.Fatalf("radial mismatch: %v vs %v", math.Hypot(east, north), distance)
			}
			checkSign := func(name string, value float64, want int) {
				t.Helper()
				switch want {
				case 0:
					if math.Abs(value) > 1e-9 {
						t.Fatalf("%s = %v, want zero", name, value)
					}
				case 1:
					if value <= 0 {
						t.Fatalf("%s = %v, want positive", name, value)
					}
				case -1:
					if value >= 0 {
						t.Fatalf("%s = %v, want negative", name, value)
					}
				}
			}
			checkSign("east", east, tc.wantEastSign)
			checkSign("north", north, tc.wantNorthSign)
		})
	}
}

func TestProjectAzimuthalEquidistantInvalidAndAntipodal(t *testing.T) {
	for _, tc := range []struct {
		name                           string
		lat, lon, originLat, originLon float64
	}{
		{"invalid latitude", 91, 0, 0, 0},
		{"invalid longitude", 0, 181, 0, 0},
		{"invalid origin latitude", 0, 0, -91, 0},
		{"invalid origin longitude", 0, 0, 0, -181},
		{"NaN latitude", math.NaN(), 0, 0, 0},
		{"Inf longitude", 0, math.Inf(1), 0, 0},
		{"NaN origin latitude", 0, 0, math.NaN(), 0},
		{"Inf origin longitude", 0, 0, 0, math.Inf(-1)},
		{"exact antipode equator", 0, 180, 0, 0},
		{"exact antipode off equator", -10, 20, 10, -160},
		{"exact antipode high latitude", -80, 180, 80, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			east, north, ok := ProjectAzimuthalEquidistant(tc.lat, tc.lon, tc.originLat, tc.originLon)
			if ok || east != 0 || north != 0 {
				t.Fatalf("projection = (%v, %v, %v), want (0, 0, false)", east, north, ok)
			}
		})
	}
}

func TestProjectAzimuthalEquidistantNearAntipodalStability(t *testing.T) {
	for _, tc := range []struct {
		name     string
		lat, lon float64
	}{
		{"east of antipode", 0, 179.999},
		{"west of antipode", 0, -179.999},
		{"north of antipode", 0.001, 180},
		{"south of antipode", -0.001, 180},
	} {
		t.Run(tc.name, func(t *testing.T) {
			east, north, ok := ProjectAzimuthalEquidistant(tc.lat, tc.lon, 0, 0)
			if !ok {
				t.Fatalf("near-antipodal point unexpectedly rejected")
			}
			distance := DistanceNM(0, 0, tc.lat, tc.lon)
			if math.Abs(math.Hypot(east, north)-distance) > 1e-9 {
				t.Fatalf("radial mismatch near antipode: %v vs %v", math.Hypot(east, north), distance)
			}
			if math.Abs(distance-earthRadiusNM*math.Pi) > 0.1 {
				t.Fatalf("test point not near enough to antipode: distance=%v, antipodal=%v", distance, earthRadiusNM*math.Pi)
			}
		})
	}
}

func BenchmarkProjectAzimuthalEquidistant(b *testing.B) {
	for b.Loop() {
		_, _, _ = ProjectAzimuthalEquidistant(59.6519, 17.9186, 55.605, 13.0038)
	}
}

func antipodeOf(lat, lon float64) (float64, float64) {
	antipodeLon := lon - 180
	if lon < 0 {
		antipodeLon = lon + 180
	}
	return -lat, antipodeLon
}

func offsetFromAntipode(originLat, originLon, deltaRadians float64) (float64, float64) {
	antipodeLat, antipodeLon := antipodeOf(originLat, originLon)
	return antipodeLat + deltaRadians*180/math.Pi, antipodeLon
}

func TestProjectAzimuthalEquidistantRobustAntipodes(t *testing.T) {
	origins := []struct {
		name     string
		lat, lon float64
	}{
		{"equator", 0, 0},
		{"non-equatorial east", 10, -160},
		{"malmo", 55.605, 13.0038},
		{"high latitude west", -88.9, -90},
		{"high latitude east", 88.9, 90},
		{"southern hemisphere", -33.8, 151.2},
		{"dateline", 45, 170},
	}
	for _, origin := range origins {
		t.Run(origin.name+" exact antipode", func(t *testing.T) {
			antipodeLat, antipodeLon := antipodeOf(origin.lat, origin.lon)
			east, north, ok := ProjectAzimuthalEquidistant(antipodeLat, antipodeLon, origin.lat, origin.lon)
			if ok || east != 0 || north != 0 {
				t.Fatalf("exact antipode projection = (%v, %v, %v), want rejected", east, north, ok)
			}
		})

		for _, fraction := range []float64{0.1, 0.5, 0.9, 0.999} {
			t.Run(origin.name+" near antipode inside tolerance", func(t *testing.T) {
				lat, lon := offsetFromAntipode(origin.lat, origin.lon, antipodalToleranceRadians*fraction)
				if _, _, ok := ProjectAzimuthalEquidistant(lat, lon, origin.lat, origin.lon); ok {
					t.Fatalf("near-antipode off=%g tolerance accepted", fraction)
				}
			})
		}

		for _, multiple := range []float64{1.5, 2, 10} {
			t.Run(origin.name+" just outside tolerance", func(t *testing.T) {
				lat, lon := offsetFromAntipode(origin.lat, origin.lon, antipodalToleranceRadians*multiple)
				east, north, ok := ProjectAzimuthalEquidistant(lat, lon, origin.lat, origin.lon)
				if !ok {
					t.Fatalf("valid point %gx tolerance beyond antipode rejected", multiple)
				}
				if math.IsNaN(east) || math.IsNaN(north) || math.IsInf(east, 0) || math.IsInf(north, 0) {
					t.Fatalf("projection = (%v, %v), want finite", east, north)
				}
				distance := DistanceNM(origin.lat, origin.lon, lat, lon)
				if math.Abs(math.Hypot(east, north)-distance) > 1e-9 {
					t.Fatalf("radial distance = %v, want %v", math.Hypot(east, north), distance)
				}
			})
		}
	}
}

func TestProjectAzimuthalEquidistantHighLatitudeNearAntipodeAccepted(t *testing.T) {
	for _, origin := range [][2]float64{{55.605, 13.0038}, {-88.9, -90}, {45, 170}} {
		for _, delta := range []float64{1e-4, 1e-3} {
			lat, lon := offsetFromAntipode(origin[0], origin[1], delta)
			east, north, ok := ProjectAzimuthalEquidistant(lat, lon, origin[0], origin[1])
			if !ok {
				t.Fatalf("origin %v near-antipode delta=%g rejected", origin, delta)
			}
			distance := DistanceNM(origin[0], origin[1], lat, lon)
			if math.Abs(math.Hypot(east, north)-distance) > 1e-9 {
				t.Fatalf("origin %v radial distance = %v, want %v", origin, math.Hypot(east, north), distance)
			}
		}
	}
}

func TestIsAntipodalDirect(t *testing.T) {
	if !isAntipodal(88.9, 90, -88.9, -90) {
		t.Fatal("reported high-latitude antipode not detected")
	}
	if !isAntipodal(0, 180, 0, 0) {
		t.Fatal("equatorial antipode not detected")
	}
	if isAntipodal(0, 0, 0, 0) {
		t.Fatal("origin classified as antipodal")
	}
	if isAntipodal(0, 179.999, 0, 0) {
		t.Fatal("ordinary near-antipode classified as antipodal")
	}
}
