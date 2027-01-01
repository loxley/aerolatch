package mapview

import "sync"

// DefaultCacheEntries is the default bounded static cache capacity.
const DefaultCacheEntries = 32

type staticKey struct {
	referenceLat  float64
	referenceLon  float64
	coverageNM    float64
	width         int
	height        int
	cellAspect    float64
	centerEastNM  float64
	centerNorthNM float64
	scale         float64
	layers        LayerMask
}

func makeStaticKey(opts StaticOptions) staticKey {
	return staticKey{
		referenceLat:  opts.ReferenceLat,
		referenceLon:  opts.ReferenceLon,
		coverageNM:    opts.CoverageNM,
		width:         opts.Viewport.Width,
		height:        opts.Viewport.Height,
		cellAspect:    opts.CellAspect,
		centerEastNM:  opts.Camera.CenterEastNM,
		centerNorthNM: opts.Camera.CenterNorthNM,
		scale:         opts.Camera.Scale,
		layers:        opts.Layers,
	}
}

// StaticCache is a bounded cache of rendered static masks. Entries store only
// dot and role masks, never theme colors or UI state.
type StaticCache struct {
	mu         sync.Mutex
	maxEntries int
	entries    map[staticKey]staticMask
	order      []staticKey
	hits       int
	misses     int
	evictions  int
}

// NewStaticCache creates a bounded cache. Non-positive sizes use
// DefaultCacheEntries.
func NewStaticCache(maxEntries int) *StaticCache {
	if maxEntries <= 0 {
		maxEntries = DefaultCacheEntries
	}
	return &StaticCache{
		maxEntries: maxEntries,
		entries:    make(map[staticKey]staticMask, maxEntries),
	}
}

func (c *StaticCache) get(key staticKey) (staticMask, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	mask, ok := c.entries[key]
	if !ok {
		c.misses++
		return staticMask{}, false
	}
	c.hits++
	c.touchLocked(key)
	return mask, true
}

func (c *StaticCache) put(key staticKey, mask *staticMask) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.entries[key]; exists {
		c.entries[key] = mask.clone()
		c.touchLocked(key)
		return
	}
	if len(c.entries) >= c.maxEntries {
		oldest := c.order[0]
		c.order = c.order[1:]
		delete(c.entries, oldest)
		c.evictions++
	}
	c.entries[key] = mask.clone()
	c.order = append(c.order, key)
}

func (c *StaticCache) touchLocked(key staticKey) {
	for i, existing := range c.order {
		if existing == key {
			copy(c.order[i:], c.order[i+1:])
			c.order[len(c.order)-1] = key
			return
		}
	}
}

// Stats returns a snapshot of cache counters.
func (c *StaticCache) Stats() StaticCacheStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return StaticCacheStats{
		Entries:    len(c.entries),
		MaxEntries: c.maxEntries,
		Hits:       c.hits,
		Misses:     c.misses,
		Evictions:  c.evictions,
	}
}
