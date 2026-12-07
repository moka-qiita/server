package decaymap

import (
	"sync"
	"time"
)

const defaultMaxEntries = 10000

// DecayMap is a coarse-grained paired map that bulk-frees outdated entries.
type DecayMap[K comparable, V any] struct {
	mu         sync.Mutex
	maps       [2]map[K]V
	epoch      time.Time
	lastInsert time.Time
	generation uint64
	period     time.Duration
	maxEntries int
}

// NewDecayMap creates a DecayMap holding at most 10000 entries across both
// generations. When an insert exceeds the cap, entries are evicted from the
// older generation first (arbitrary order within a generation), then from
// the current generation, always keeping the just-inserted key. Evicted
// entries are indistinguishable from expired ones for callers.
func NewDecayMap[K comparable, V any](epoch time.Time, period time.Duration) *DecayMap[K, V] {
	return &DecayMap[K, V]{
		maps:       [2]map[K]V{make(map[K]V), make(map[K]V)},
		epoch:      epoch,
		generation: 0,
		period:     period,
		maxEntries: defaultMaxEntries,
	}
}

// Attempts to retrieve and remove a value from the store, does not guarantee the value is unexpired.
func (m *DecayMap[K, V]) Pop(key K) (V, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	res, ok := m.maps[0][key]
	if ok {
		delete(m.maps[0], key)
		return res, ok
	}
	res, ok = m.maps[1][key]
	if ok {
		delete(m.maps[1], key)
		return res, ok
	}
	return res, ok
}

// Sets a value in the store, overwriting the existing value if exists.
//
// Timestamps earlier than the map's epoch are clamped to the epoch, and
// out-of-order timestamps earlier than the last insert are clamped to the
// last insert time so they are inserted into the current generation.
func (m *DecayMap[K, V]) Set(now time.Time, key K, value V) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if now.Before(m.epoch) {
		now = m.epoch
	}
	if !m.lastInsert.IsZero() && now.Before(m.lastInsert) {
		now = m.lastInsert
	}
	m.lastInsert = now
	curGen := uint64(now.Sub(m.epoch) / m.period)
	genDelta := curGen - m.generation
	if genDelta >= 2 {
		// both are outdated, clear both
		m.maps[0] = make(map[K]V)
		m.maps[1] = make(map[K]V)
		m.generation = curGen
	} else if genDelta == 1 {
		// one is outdated, clear the outdated one
		m.maps[curGen&1] = make(map[K]V)
		m.generation = curGen
	}
	curIdx := curGen & 1
	oldIdx := curIdx ^ 1
	delete(m.maps[oldIdx], key)
	m.maps[curIdx][key] = value
	if m.maxEntries > 0 {
		// Evict only the overflow, older generation first, so that
		// exceeding the cap by one does not drop every live entry of
		// the older generation.
		excess := len(m.maps[0]) + len(m.maps[1]) - m.maxEntries
		if excess > 0 {
			for k := range m.maps[oldIdx] {
				if excess <= 0 {
					break
				}
				delete(m.maps[oldIdx], k)
				excess--
			}
			if len(m.maps[oldIdx]) == 0 {
				m.maps[oldIdx] = make(map[K]V)
			}
			for k := range m.maps[curIdx] {
				if excess <= 0 {
					break
				}
				if k == key {
					continue
				}
				delete(m.maps[curIdx], k)
				excess--
			}
		}
	}
}
