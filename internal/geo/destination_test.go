package geo

import (
	"math"
	"testing"
)

func TestDestinationPointZeroAndCardinals(t *testing.T) {
	if lat, lon, ok := DestinationPoint(12.5, -45.25, 123, 0); !ok || lat != 12.5 || lon != -45.25 {
		t.Fatalf("zero distance = (%v, %v, %v)", lat, lon, ok)
	}
	oneDegreeNM := earthRadiusNM * math.Pi / 180
	tests := []struct {
		name                        string
		lat, lon, bearing, distance float64
		wantLat, wantLon            float64
	}{
		{"north", 0, 0, 0, oneDegreeNM, 1, 0},
		{"south", 0, 0, 180, oneDegreeNM, -1, 0},
		{"east equator", 0, 0, 90, oneDegreeNM, 0, 1},
		{"west equator", 0, 0, 270, oneDegreeNM, 0, -1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			lat, lon, ok := DestinationPoint(tc.lat, tc.lon, tc.bearing, tc.distance)
			if !ok {
				t.Fatal("DestinationPoint() returned ok=false")
			}
			if math.Abs(lat-tc.wantLat) > 1e-9 || math.Abs(lon-tc.wantLon) > 1e-9 {
				t.Fatalf("destination = (%v, %v), want (%v, %v)", lat, lon, tc.wantLat, tc.wantLon)
			}
		})
	}
}

func TestDestinationPointAntimeridianHighLatitudeAndPole(t *testing.T) {
	oneDegreeNM := earthRadiusNM * math.Pi / 180
	lat, lon, ok := DestinationPoint(0, 179.9, 90, oneDegreeNM*0.2)
	if !ok {
		t.Fatal("antimeridian destination failed")
	}
	if lat > -1e-9 && lat < 1e-9 {
		// Fine; longitude must wrap just past the dateline.
	} else if math.Abs(lat) > 1e-9 {
		t.Fatalf("antimeridian latitude = %v", lat)
	}
	if lon > -179 || lon < -180 {
		t.Fatalf("antimeridian longitude = %v, want near -179.9", lon)
	}
	if distance := DistanceNM(0, 179.9, lat, lon); math.Abs(distance-oneDegreeNM*0.2) > 1e-9 {
		t.Fatalf("antimeridian distance = %v", distance)
	}

	lat, lon, ok = DestinationPoint(80, 15, 90, 60)
	if !ok {
		t.Fatal("high-latitude destination failed")
	}
	if distance := DistanceNM(80, 15, lat, lon); math.Abs(distance-60) > 1e-9 {
		t.Fatalf("high-latitude distance = %v", distance)
	}

	lat, lon, ok = DestinationPoint(90, 0, 180, oneDegreeNM)
	if !ok || math.Abs(lat-89) > 1e-9 {
		t.Fatalf("north pole destination = (%v, %v, %v), want latitude 89", lat, lon, ok)
	}
}

func TestDestinationPointRejectsInvalidInputs(t *testing.T) {
	tests := []struct {
		name                        string
		lat, lon, bearing, distance float64
	}{
		{"invalid latitude", 91, 0, 0, 10},
		{"invalid longitude", 0, 181, 0, 10},
		{"nan bearing", 0, 0, math.NaN(), 10},
		{"inf bearing", 0, 0, math.Inf(1), 10},
		{"nan distance", 0, 0, 0, math.NaN()},
		{"inf distance", 0, 0, 0, math.Inf(1)},
		{"negative distance", 0, 0, 0, -1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if lat, lon, ok := DestinationPoint(tc.lat, tc.lon, tc.bearing, tc.distance); ok || lat != 0 || lon != 0 {
				t.Fatalf("DestinationPoint() = (%v, %v, %v), want rejected", lat, lon, ok)
			}
		})
	}
}

func BenchmarkDestinationPoint(b *testing.B) {
	for b.Loop() {
		_, _, _ = DestinationPoint(55.605, 13.0038, 123, 20)
	}
}
