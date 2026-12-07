package decaymap

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestDecayMap(t *testing.T) {
	epoch := time.Now()
	dm := NewDecayMap[string, string](epoch, 10*time.Second)

	dm.Set(epoch.Add(1*time.Second), "11", "value11")
	dm.Set(epoch.Add(2*time.Second), "12", "value12")
	dm.Set(epoch.Add(3*time.Second), "13", "value13")

	value, ok := dm.Pop("11")
	assert.True(t, ok)
	assert.Equal(t, "value11", value)

	_, ok = dm.Pop("11")
	assert.False(t, ok)

	dm.Set(epoch.Add(11*time.Second), "21", "value21")
	dm.Set(epoch.Add(12*time.Second), "22", "value22")
	dm.Set(epoch.Add(13*time.Second), "23", "value23")

	value, ok = dm.Pop("21")
	assert.True(t, ok)
	assert.Equal(t, "value21", value)

	value, ok = dm.Pop("12")
	assert.True(t, ok)
	assert.Equal(t, "value12", value)

	dm.Set(epoch.Add(21*time.Second), "31", "value31")

	_, ok = dm.Pop("13")
	assert.False(t, ok)
}

func TestDecayMapEnforcesMaxEntriesEvictingOldGenerationFirst(t *testing.T) {
	epoch := time.Now()
	dm := NewDecayMap[string, string](epoch, 10*time.Second)
	assert.Equal(t, 10000, dm.maxEntries, "default cap")
	dm.maxEntries = 10

	// 6 entries in generation 0, then 6 in generation 1: the last two
	// inserts exceed the cap by one each, so exactly two generation-0
	// entries must be evicted and all generation-1 entries retained.
	for i := range 6 {
		dm.Set(epoch.Add(1*time.Second), fmt.Sprintf("gen0-%d", i), "v0")
	}
	for i := range 6 {
		dm.Set(epoch.Add(11*time.Second), fmt.Sprintf("gen1-%d", i), "v1")
	}

	assert.Equal(t, 10, len(dm.maps[0])+len(dm.maps[1]), "exactly the overflow is evicted, not the whole older generation")
	assert.Equal(t, 4, len(dm.maps[0]), "two of six older-generation entries evicted")
	assert.Equal(t, 6, len(dm.maps[1]), "all current-generation entries retained")
	for i := range 6 {
		val, ok := dm.Pop(fmt.Sprintf("gen1-%d", i))
		assert.True(t, ok, "gen1-%d must be retained", i)
		assert.Equal(t, "v1", val)
	}
}

func TestDecayMapEvictionKeepsJustInsertedKey(t *testing.T) {
	epoch := time.Now()
	dm := NewDecayMap[string, string](epoch, 10*time.Second)
	dm.maxEntries = 1

	dm.Set(epoch.Add(1*time.Second), "a", "va")
	dm.Set(epoch.Add(2*time.Second), "b", "vb")

	// With cap 1 the second insert must evict "a", never the
	// just-inserted "b", regardless of map iteration order.
	_, ok := dm.Pop("a")
	assert.False(t, ok, "older entry evicted at cap 1")
	val, ok := dm.Pop("b")
	assert.True(t, ok, "just-inserted key retained at cap 1")
	assert.Equal(t, "vb", val)
}

func TestDecayMapOverwriteAtCapacityEvictsNothing(t *testing.T) {
	epoch := time.Now()
	dm := NewDecayMap[string, string](epoch, 10*time.Second)
	dm.maxEntries = 3

	dm.Set(epoch.Add(1*time.Second), "a", "va")
	dm.Set(epoch.Add(2*time.Second), "b", "vb")
	dm.Set(epoch.Add(3*time.Second), "c", "vc")

	// Overwriting an existing key in the same generation does not grow
	// the map, so nothing may be evicted.
	dm.Set(epoch.Add(4*time.Second), "a", "va2")
	assert.Equal(t, 3, len(dm.maps[0])+len(dm.maps[1]))
	val, ok := dm.Pop("a")
	assert.True(t, ok)
	assert.Equal(t, "va2", val)
	_, ok = dm.Pop("b")
	assert.True(t, ok, "b must survive an overwrite at capacity")
	_, ok = dm.Pop("c")
	assert.True(t, ok, "c must survive an overwrite at capacity")

	// Promoting a key from the older generation into the current one
	// also keeps the total unchanged and must not evict others.
	dm2 := NewDecayMap[string, string](epoch, 10*time.Second)
	dm2.maxEntries = 3
	dm2.Set(epoch.Add(1*time.Second), "x", "vx")
	dm2.Set(epoch.Add(2*time.Second), "y", "vy")
	dm2.Set(epoch.Add(11*time.Second), "z", "vz")
	dm2.Set(epoch.Add(12*time.Second), "x", "vx2")
	assert.Equal(t, 3, len(dm2.maps[0])+len(dm2.maps[1]))
	val, ok = dm2.Pop("x")
	assert.True(t, ok)
	assert.Equal(t, "vx2", val)
	_, ok = dm2.Pop("y")
	assert.True(t, ok, "y must survive a promotion at capacity")
	_, ok = dm2.Pop("z")
	assert.True(t, ok, "z must survive a promotion at capacity")
}
