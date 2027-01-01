// Package embedded exposes the compiled-in Natural Earth geodata asset.
package embedded

import (
	_ "embed"
	"fmt"
	"sync"

	"aerolatch/internal/geodata"
)

//go:embed assets/ne_50m_v5_1_2.bin
var embeddedAsset []byte

type loader struct {
	data    []byte
	once    sync.Once
	dataset *geodata.Dataset
	err     error
}

func (l *loader) load() (*geodata.Dataset, error) {
	l.once.Do(func() {
		l.dataset, l.err = geodata.Decode(l.data)
	})
	if l.err != nil {
		return nil, fmt.Errorf("embedded geodata: load asset: %w", l.err)
	}
	return l.dataset, nil
}

var defaultLoader = loader{data: embeddedAsset}

// Load decodes the embedded Natural Earth asset lazily. The returned dataset
// is immutable and safe for concurrent readers.
func Load() (*geodata.Dataset, error) {
	return defaultLoader.load()
}
