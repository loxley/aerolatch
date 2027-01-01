package embedded

import (
	_ "embed"
	"fmt"
	"sync"

	"aerolatch/internal/geodata"
)

//go:embed assets/ne_50m_admin_0_countries_v5_1_2.bin
var embeddedCountries []byte

type countryLoader struct {
	data    []byte
	once    sync.Once
	dataset *geodata.CountryDataset
	err     error
}

func (l *countryLoader) load() (*geodata.CountryDataset, error) {
	l.once.Do(func() {
		l.dataset, l.err = geodata.DecodeCountries(l.data)
	})
	if l.err != nil {
		return nil, fmt.Errorf("embedded country geodata: load asset: %w", l.err)
	}
	return l.dataset, nil
}

var defaultCountryLoader = countryLoader{data: embeddedCountries}

// LoadCountries decodes the embedded Natural Earth country asset lazily. The
// returned dataset is immutable and safe for concurrent readers.
func LoadCountries() (*geodata.CountryDataset, error) {
	return defaultCountryLoader.load()
}
