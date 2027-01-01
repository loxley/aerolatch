package embedded

import (
	"testing"

	"aerolatch/internal/geodata"
)

func BenchmarkDecodeCountryAsset(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		dataset, err := geodata.DecodeCountries(embeddedCountries)
		if err != nil {
			b.Fatal(err)
		}
		if dataset.CountryCount() == 0 {
			b.Fatal("empty country dataset")
		}
	}
}

func BenchmarkLoadCountriesCached(b *testing.B) {
	if _, err := LoadCountries(); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		dataset, err := LoadCountries()
		if err != nil || dataset.CountryCount() == 0 {
			b.Fatal(err, dataset)
		}
	}
}
