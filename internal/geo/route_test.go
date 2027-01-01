package geo

import (
	"math"
	"testing"
)

func routeStepBoundsOK(points []RoutePoint, maxStepNM float64) bool {
	for i := 1; i < len(points); i++ {
		d := DistanceNM(points[i-1].Lat, points[i-1].Lon, points[i].Lat, points[i].Lon)
		if d > maxStepNM+1e-6 {
			return false
		}
	}
	return true
}

func TestSampleGreatCircleRouteRegionalAndLongHaul(t *testing.T) {
	cases := []struct {
		name                   string
		lat1, lon1, lat2, lon2 float64
		step                   float64
	}{
		{"regional", 55.618, 12.656, 59.652, 17.919, 25},
		{"transcontinental", 40.6413, -73.7781, 51.47, -0.4614, 50},
		{"long-haul", 35.5494, 139.7798, 34.0522, -118.2437, 100},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			points, ok := SampleGreatCircleRoute(tc.lat1, tc.lon1, tc.lat2, tc.lon2, tc.step)
			if !ok || len(points) < 2 {
				t.Fatalf("SampleGreatCircleRoute = %d, %v", len(points), ok)
			}
			if points[0] != (RoutePoint{Lat: tc.lat1, Lon: tc.lon1}) ||
				points[len(points)-1] != (RoutePoint{Lat: tc.lat2, Lon: tc.lon2}) {
				t.Fatalf("endpoints changed: first=%+v last=%+v", points[0], points[len(points)-1])
			}
			if !routeStepBoundsOK(points, tc.step) {
				t.Fatal("sample step exceeded maxStepNM")
			}
			distance := DistanceNM(tc.lat1, tc.lon1, tc.lat2, tc.lon2)
			for i, p := range points {
				via := DistanceNM(tc.lat1, tc.lon1, p.Lat, p.Lon) + DistanceNM(p.Lat, p.Lon, tc.lat2, tc.lon2)
				if math.Abs(via-distance) > 1e-3 {
					t.Fatalf("sample %d off great-circle arc: via=%v distance=%v", i, via, distance)
				}
			}
			if len(points)-1 > int(math.Ceil(distance/tc.step))+1 {
				t.Fatalf("too many samples %d for distance %v step %v", len(points), distance, tc.step)
			}
			again, ok := SampleGreatCircleRoute(tc.lat1, tc.lon1, tc.lat2, tc.lon2, tc.step)
			if !ok || len(again) != len(points) {
				t.Fatal("sampling not deterministic")
			}
			for i := range points {
				if points[i] != again[i] {
					t.Fatalf("sample %d changed between runs: %+v vs %+v", i, points[i], again[i])
				}
			}
			midLat, midLon, ok := GreatCircleMidpoint(tc.lat1, tc.lon1, tc.lat2, tc.lon2)
			if !ok {
				t.Fatal("GreatCircleMidpoint failed")
			}
			if got, want := DistanceNM(tc.lat1, tc.lon1, midLat, midLon), distance/2; math.Abs(got-want) > 1e-4 {
				t.Fatalf("midpoint distance = %v, want %v", got, want)
			}
			if got, want := DistanceNM(midLat, midLon, tc.lat2, tc.lon2), distance/2; math.Abs(got-want) > 1e-4 {
				t.Fatalf("midpoint to destination = %v, want %v", got, want)
			}
		})
	}
}

func TestSampleGreatCircleRouteAntimeridianAndHighLatitude(t *testing.T) {
	t.Run("antimeridian", func(t *testing.T) {
		points, ok := SampleGreatCircleRoute(0, 179.5, 0, -179.5, 5)
		if !ok || len(points) < 2 {
			t.Fatalf("antimeridian route = %d, %v", len(points), ok)
		}
		if !routeStepBoundsOK(points, 5) {
			t.Fatal("antimeridian route step exceeded bound")
		}
		for i := 1; i < len(points); i++ {
			if d := DistanceNM(points[i-1].Lat, points[i-1].Lon, points[i].Lat, points[i].Lon); d > 5.001 {
				t.Fatalf("antimeridian jump %v at sample %d: %+v -> %+v", d, i, points[i-1], points[i])
			}
		}
		if len(points) > 2 && math.Abs(points[len(points)/2].Lon) < 170 {
			t.Fatalf("antimeridian route midpoint longitude = %v", points[len(points)/2].Lon)
		}
		midLat, midLon, ok := GreatCircleMidpoint(0, 179.5, 0, -179.5)
		if !ok || math.Abs(midLat) > 1e-6 || math.Abs(math.Abs(midLon)-180) > 1e-6 {
			t.Fatalf("antimeridian midpoint = (%v, %v, %v)", midLat, midLon, ok)
		}
	})

	t.Run("high latitude across pole", func(t *testing.T) {
		points, ok := SampleGreatCircleRoute(80, 0, 80, 180, 20)
		if !ok || len(points) < 2 {
			t.Fatalf("high-latitude route = %d, %v", len(points), ok)
		}
		if !routeStepBoundsOK(points, 20) {
			t.Fatal("high-latitude route step exceeded bound")
		}
		midLat, midLon, ok := GreatCircleMidpoint(80, 0, 80, 180)
		if !ok || !finiteFloat(midLat) || !finiteFloat(midLon) || midLat < 79.9 {
			t.Fatalf("high-latitude midpoint = (%v, %v, %v)", midLat, midLon, ok)
		}
	})
}

func TestSampleGreatCircleRouteDegenerateInvalidAndAntipodal(t *testing.T) {
	if points, ok := SampleGreatCircleRoute(12.5, -45.25, 12.5, -45.25, 25); !ok || len(points) != 1 || points[0] != (RoutePoint{Lat: 12.5, Lon: -45.25}) {
		t.Fatalf("identical endpoints = %+v, %v", points, ok)
	}
	if lat, lon, ok := GreatCircleMidpoint(12.5, -45.25, 12.5, -45.25); !ok || lat != 12.5 || lon != -45.25 {
		t.Fatalf("identical midpoint = (%v, %v, %v)", lat, lon, ok)
	}
	short, ok := SampleGreatCircleRoute(12.5, -45.25, 12.50001, -45.25, 25)
	if !ok || len(short) != 2 || short[0].Lat != 12.5 || short[1].Lat != 12.50001 {
		t.Fatalf("very short route = %+v, %v", short, ok)
	}

	invalidCoords := []struct {
		name             string
		lat1, lon1, lat2 float64
		lon2             float64
	}{
		{"invalid lat1", 91, 0, 0, 0},
		{"invalid lon1", 0, 181, 0, 0},
		{"invalid lat2", 0, 0, -91, 0},
		{"nan lon", 0, math.NaN(), 0, 1},
		{"inf lat", 0, 0, math.Inf(1), 1},
	}
	for _, tc := range invalidCoords {
		t.Run(tc.name, func(t *testing.T) {
			if _, ok := SampleGreatCircleRoute(tc.lat1, tc.lon1, tc.lat2, tc.lon2, 25); ok {
				t.Fatal("invalid route accepted")
			}
			if _, _, ok := GreatCircleMidpoint(tc.lat1, tc.lon1, tc.lat2, tc.lon2); ok {
				t.Fatal("invalid midpoint accepted")
			}
		})
	}
	for _, tc := range []struct {
		name string
		step float64
	}{
		{"zero step", 0},
		{"negative step", -5},
		{"nan step", math.NaN()},
		{"inf step", math.Inf(1)},
		{"absurd tiny step", 1e-6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, ok := SampleGreatCircleRoute(0, 0, 0, 179, tc.step); ok {
				t.Fatal("invalid route step accepted")
			}
			if _, _, ok := GreatCircleMidpoint(0, 0, 0, 1); !ok {
				t.Fatal("midpoint rejected independently of step")
			}
		})
	}

	for _, tc := range []struct {
		name string
		step float64
	}{
		{"smallest nonzero step", math.SmallestNonzeroFloat64},
		{"underflowing tiny step", 1e-300},
		{"very small step", 1e-20},
		{"infinity step", math.Inf(1)},
		{"negative infinity step", math.Inf(-1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if points, ok := SampleGreatCircleRoute(0, 0, 0, 179, tc.step); ok {
				t.Fatalf("unsafe tiny step accepted as %d points", len(points))
			}
		})
	}

	t.Run("max sample boundary", func(t *testing.T) {
		distance := DistanceNM(0, 0, 0, 90)
		maxSteps := float64(MaxRouteSamples - 1)
		allowedStep := distance / maxSteps * (1 + 1e-9)
		points, ok := SampleGreatCircleRoute(0, 0, 0, 90, allowedStep)
		if !ok || len(points) != MaxRouteSamples {
			t.Fatalf("allowed boundary sample = %d, %v; want %d, true", len(points), ok, MaxRouteSamples)
		}
		if points[0] != (RoutePoint{Lat: 0, Lon: 0}) || points[len(points)-1] != (RoutePoint{Lat: 0, Lon: 90}) {
			t.Fatalf("boundary endpoints changed: first=%+v last=%+v", points[0], points[len(points)-1])
		}
		rejectedStep := distance / maxSteps * (1 - 1e-9)
		if points, ok := SampleGreatCircleRoute(0, 0, 0, 90, rejectedStep); ok {
			t.Fatalf("over-bound sample accepted as %d points", len(points))
		}
	})

	t.Run("huge step stays a single valid segment", func(t *testing.T) {
		points, ok := SampleGreatCircleRoute(0, 0, 0, 90, 1e300)
		if !ok || len(points) != 2 {
			t.Fatalf("huge step route = %d, %v; want 2, true", len(points), ok)
		}
		if points[0] != (RoutePoint{Lat: 0, Lon: 0}) || points[1] != (RoutePoint{Lat: 0, Lon: 90}) {
			t.Fatalf("huge step endpoints changed: %+v", points)
		}
	})

	if _, ok := SampleGreatCircleRoute(0, 0, 0, 180, 25); ok {
		t.Fatal("exact antipodal route accepted")
	}
	if _, _, ok := GreatCircleMidpoint(0, 0, 0, 180); ok {
		t.Fatal("exact antipodal midpoint accepted")
	}
	// Just inside the antipodal guard is rejected.
	if _, ok := SampleGreatCircleRoute(10, 20, -10+antipodalToleranceRadians*180/math.Pi*0.5, 20-180, 25); ok {
		t.Fatal("near-antipodal route inside guard accepted")
	}
	if _, _, ok := GreatCircleMidpoint(10, 20, -10+antipodalToleranceRadians*180/math.Pi*0.5, 20-180); ok {
		t.Fatal("near-antipodal midpoint inside guard accepted")
	}
	// Just outside the guard is finite and deterministic.
	outsideLat := -10 + antipodalToleranceRadians*180/math.Pi*2
	points, ok := SampleGreatCircleRoute(10, 20, outsideLat, -160, 100)
	if !ok || len(points) < 2 {
		t.Fatalf("near-antipodal route outside guard rejected: %v", ok)
	}
	for _, p := range points {
		if math.IsNaN(p.Lat) || math.IsNaN(p.Lon) || math.IsInf(p.Lat, 0) || math.IsInf(p.Lon, 0) {
			t.Fatalf("near-antipodal route produced non-finite sample %+v", p)
		}
	}
	if midLat, midLon, ok := GreatCircleMidpoint(10, 20, outsideLat, -160); !ok || !finiteFloat(midLat) || !finiteFloat(midLon) {
		t.Fatalf("near-antipodal midpoint = (%v, %v, %v)", midLat, midLon, ok)
	}
}

func BenchmarkSampleGreatCircleRoute(b *testing.B) {
	for b.Loop() {
		if _, ok := SampleGreatCircleRoute(40.6413, -73.7781, 51.47, -0.4614, DefaultRouteSampleStepNM); !ok {
			b.Fatal("sample failed")
		}
	}
}

func BenchmarkGreatCircleMidpoint(b *testing.B) {
	for b.Loop() {
		if _, _, ok := GreatCircleMidpoint(35.5494, 139.7798, 34.0522, -118.2437); !ok {
			b.Fatal("midpoint failed")
		}
	}
}
