package decaymap

import (
	"fmt"
	"reflect"
	"sync"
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

func TestDecayMapOutOfOrderTimestampsClampedToCurrentGeneration(t *testing.T) {
	epoch := time.Now()
	dm := NewDecayMap[string, string](epoch, 10*time.Second)

	t1 := epoch.Add(1 * time.Second)
	t2 := epoch.Add(5 * time.Second)
	dm.Set(t2, "k2", "v2")
	dm.Set(t1, "k1", "v1")

	v2, ok := dm.Pop("k2")
	assert.True(t, ok, "k2 must be retrievable")
	assert.Equal(t, "v2", v2)

	v1, ok := dm.Pop("k1")
	assert.True(t, ok, "out-of-order k1 must be clamped and retrievable")
	assert.Equal(t, "v1", v1)
}

func TestDecayMapBeforeEpochClampedToEpoch(t *testing.T) {
	epoch := time.Now()
	dm := NewDecayMap[string, string](epoch, 10*time.Second)

	dm.Set(epoch.Add(-15*time.Second), "early", "v-early")
	assert.Equal(t, uint64(0), dm.generation, "timestamp before epoch must not underflow generation")

	dm.Set(epoch.Add(1*time.Second), "gen0", "v0")
	assert.Equal(t, uint64(0), dm.generation)

	vEarly, ok := dm.Pop("early")
	assert.True(t, ok, "entry inserted before epoch must be retrievable")
	assert.Equal(t, "v-early", vEarly)

	v0, ok := dm.Pop("gen0")
	assert.True(t, ok, "subsequent generation 0 entry must be retrievable")
	assert.Equal(t, "v0", v0)
}

func TestDecayMapConcurrentSetNoDrops(t *testing.T) {
	epoch := time.Now()
	dm := NewDecayMap[string, int](epoch, 10*time.Minute)

	const goroutines = 16
	const perGoroutine = 200
	var wg sync.WaitGroup
	wg.Add(goroutines)
	for g := range goroutines {
		go func(gid int) {
			defer wg.Done()
			for i := range perGoroutine {
				key := fmt.Sprintf("g%d-k%d", gid, i)
				dm.Set(time.Now(), key, gid*perGoroutine+i)
			}
		}(g)
	}
	wg.Wait()

	missing := 0
	for g := range goroutines {
		for i := range perGoroutine {
			key := fmt.Sprintf("g%d-k%d", g, i)
			val, ok := dm.Pop(key)
			if !ok || val != g*perGoroutine+i {
				missing++
			}
		}
	}
	assert.Zero(t, missing, "concurrent Set(time.Now(), ...) must not drop entries")
}

func TestDecayMapEvictionReleasesEmptyOldGenerationMap(t *testing.T) {
	epoch := time.Now()
	dm := NewDecayMap[string, string](epoch, 10*time.Second)
	dm.maxEntries = 3

	dm.Set(epoch.Add(1*time.Second), "g0-a", "v0a")
	dm.Set(epoch.Add(2*time.Second), "g0-b", "v0b")
	oldMapBefore := dm.maps[0]
	oldPtrBefore := reflect.ValueOf(oldMapBefore).Pointer()

	// Insert within capacity: excess <= 0 must not recreate old generation map.
	dm.Set(epoch.Add(11*time.Second), "g1-a", "v1a")
	assert.Equal(t, oldPtrBefore, reflect.ValueOf(dm.maps[0]).Pointer(), "old map must not be recreated when within capacity")

	// Exceed capacity enough to drain the entire older generation.
	dm.Set(epoch.Add(12*time.Second), "g1-b", "v1b")
	dm.Set(epoch.Add(13*time.Second), "g1-c", "v1c")

	assert.Empty(t, dm.maps[0], "older generation must be empty after eviction")
	assert.NotEqual(t, oldPtrBefore, reflect.ValueOf(dm.maps[0]).Pointer(), "empty older generation map must be recreated to release buckets")
}

func TestDecayMapEvictionAcrossTwoGenerations(t *testing.T) {
	epoch := time.Now()
	dm := NewDecayMap[string, string](epoch, 10*time.Second)
	dm.maxEntries = 5

	// Populate 2 entries in generation 0 and 3 entries in generation 1.
	dm.Set(epoch.Add(1*time.Second), "g0-0", "v0")
	dm.Set(epoch.Add(2*time.Second), "g0-1", "v0")
	dm.Set(epoch.Add(11*time.Second), "g1-0", "v1")
	dm.Set(epoch.Add(12*time.Second), "g1-1", "v1")
	dm.Set(epoch.Add(13*time.Second), "g1-2", "v1")

	// Tighten cap to force a single Set to drain all of generation 0 and
	// partially evict generation 1 while retaining the just-inserted key.
	dm.maxEntries = 2
	dm.Set(epoch.Add(14*time.Second), "g1-new", "v-new")

	assert.Empty(t, dm.maps[0], "all older generation entries must be evicted")
	assert.Equal(t, 2, len(dm.maps[1]), "current generation must be partially evicted down to maxEntries")
	val, ok := dm.Pop("g1-new")
	assert.True(t, ok, "just-inserted key must be retained after cross-generation eviction")
	assert.Equal(t, "v-new", val)
}

func TestDecayMapEvictionKeepsJustInsertedKeyRepeated(t *testing.T) {
	epoch := time.Now()
	for iter := range 50 {
		dm := NewDecayMap[string, int](epoch, 10*time.Second)
		dm.maxEntries = 3
		for i := range 3 {
			dm.Set(epoch.Add(time.Duration(i+1)*time.Second), fmt.Sprintf("init-%d", i), i)
		}
		lastKey := fmt.Sprintf("last-%d", iter)
		dm.Set(epoch.Add(4*time.Second), lastKey, iter)

		assert.Equal(t, 3, len(dm.maps[0])+len(dm.maps[1]))
		val, ok := dm.Pop(lastKey)
		assert.True(t, ok, "iteration %d: just-inserted key must be retained", iter)
		assert.Equal(t, iter, val)
	}
}
