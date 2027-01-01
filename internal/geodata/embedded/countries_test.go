package embedded

import (
	"crypto/sha256"
	"encoding/hex"
	"sync"
	"testing"
	"unicode"

	"aerolatch/internal/geodata"
)

const expectedCountryAssetSHA256 = "5b9b9dd7678d46617de665a788ad16d048f8e50472b5b228f5bfb2a8608912db"

func TestLoadEmbeddedCountries(t *testing.T) {
	if size := len(embeddedCountries); size != 353152 || size > 512*1024 {
		t.Fatalf("embedded country asset size = %d bytes, want 353152", size)
	}
	sum := sha256.Sum256(embeddedCountries)
	if got := hex.EncodeToString(sum[:]); got != expectedCountryAssetSHA256 {
		t.Fatalf("country asset sha256 = %s, want %s", got, expectedCountryAssetSHA256)
	}
	dataset, err := LoadCountries()
	if err != nil {
		t.Fatalf("LoadCountries() error = %v", err)
	}
	if dataset.CountryCount() != 242 || dataset.PolygonCount() != 1620 ||
		dataset.RingCount() != 1632 || dataset.PointCount() != 99613 {
		t.Fatalf("country counts = (%d countries, %d polygons, %d rings, %d points)",
			dataset.CountryCount(), dataset.PolygonCount(), dataset.RingCount(), dataset.PointCount())
	}
	for i := 0; i < dataset.CountryCount(); i++ {
		country, ok := dataset.Country(i)
		if !ok || country.ID() == "" || country.Name() == "" || country.PolygonCount() == 0 {
			t.Fatalf("country %d = %+v, ok=%v", i, country, ok)
		}
		for _, r := range country.Name() {
			if unicode.IsControl(r) {
				t.Fatalf("country %q contains control character", country.Name())
			}
		}
		lon, lat := country.Anchor()
		if lon < -180 || lon > 180 || lat < -90 || lat > 90 {
			t.Fatalf("country %q anchor = (%v, %v)", country.Name(), lon, lat)
		}
		for p := 0; p < country.PolygonCount(); p++ {
			polygon, ok := country.Polygon(p)
			if !ok || polygon.RingCount() == 0 {
				t.Fatalf("country %q polygon %d = %+v, ok=%v", country.Name(), p, polygon, ok)
			}
			for r := 0; r < polygon.RingCount(); r++ {
				ring, ok := polygon.Ring(r)
				if !ok || ring.Len() < 4 {
					t.Fatalf("country %q ring = %+v, ok=%v", country.Name(), ring, ok)
				}
				lon, lat, ok := ring.Point(0)
				if !ok || lon < -180 || lon > 180 || lat < -90 || lat > 90 {
					t.Fatalf("country %q point = (%v, %v, %v)", country.Name(), lon, lat, ok)
				}
				if _, _, ok := ring.Point(-1); ok {
					t.Fatalf("country %q Point(-1) returned ok", country.Name())
				}
				if _, _, ok := ring.Point(ring.Len()); ok {
					t.Fatalf("country %q Point(Len) returned ok", country.Name())
				}
			}
		}
	}
	// Sweden and Denmark must be discoverable for Øresund label testing.
	sweden, okSweden := findCountry(dataset, "Sweden")
	denmark, okDenmark := findCountry(dataset, "Denmark")
	if !okSweden || !okDenmark {
		t.Fatalf("missing Sweden/Denmark: %v %v", okSweden, okDenmark)
	}
	if !sweden.Contains(60.0, 15.0) {
		t.Fatal("Sweden does not contain Stockholm")
	}
	if sweden.Contains(56.0, 9.5) {
		t.Fatal("Sweden contains Jutland point")
	}
	if !denmark.Contains(56.0, 9.5) {
		t.Fatal("Denmark does not contain Jutland point")
	}
	if denmark.Contains(60.0, 15.0) {
		t.Fatal("Denmark contains Stockholm")
	}
}

func findCountry(dataset *geodata.CountryDataset, name string) (geodata.Country, bool) {
	for i := 0; i < dataset.CountryCount(); i++ {
		country, ok := dataset.Country(i)
		if ok && country.Name() == name {
			return country, true
		}
	}
	return geodata.Country{}, false
}

func TestLoadCountriesDeterministic(t *testing.T) {
	first, err := LoadCountries()
	if err != nil {
		t.Fatalf("LoadCountries() error = %v", err)
	}
	second, err := LoadCountries()
	if err != nil || second != first {
		t.Fatalf("second LoadCountries() = (%p, %v), want same pointer", second, err)
	}
	fresh, err := (&countryLoader{data: embeddedCountries}).load()
	if err != nil {
		t.Fatalf("fresh loader error = %v", err)
	}
	if fresh.Identity() != first.Identity() || fresh.CountryCount() != first.CountryCount() ||
		fresh.PointCount() != first.PointCount() {
		t.Fatal("fresh country decode differs")
	}
}

func TestLoadCountriesConcurrentReaders(t *testing.T) {
	first, err := LoadCountries()
	if err != nil {
		t.Fatalf("LoadCountries() error = %v", err)
	}
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan string, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			dataset, err := LoadCountries()
			if err != nil {
				errs <- err.Error()
				return
			}
			if dataset != first {
				errs <- "LoadCountries returned different dataset instances"
				return
			}
			countries := dataset.Countries()
			if len(countries) != dataset.CountryCount() {
				errs <- "Countries length mismatch"
				return
			}
			country := countries[id%len(countries)]
			_ = country.Name()
			if country.PolygonCount() > 0 {
				if _, ok := country.Polygon(0); !ok {
					errs <- "Polygon(0) failed"
				}
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

func TestCountryLoaderErrorIsCached(t *testing.T) {
	broken := countryLoader{data: []byte("not a country asset")}
	first, err := broken.load()
	if err == nil || first != nil {
		t.Fatalf("load(corrupt) = (%v, %v), want error", first, err)
	}
	second, err := broken.load()
	if err == nil || second != nil {
		t.Fatalf("second load(corrupt) = (%v, %v), want cached error", second, err)
	}
}
