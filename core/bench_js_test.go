package core_test

import (
	"maps"
	"slices"
	"testing"
	"time"

	"charshare/core/store"
)

// memory stands in for the browser's IndexedDB.
type memory map[string][]byte

func openStore(*testing.B) store.Store { return memory{} }

func (m memory) Get(key string) ([]byte, error) { return m[key], nil }

func (m memory) Keys() ([]string, error) { return slices.Collect(maps.Keys(m)), nil }

func (m memory) Write(batch store.Batch) error {
	maps.Copy(m, batch.Put)
	for _, key := range batch.Delete {
		delete(m, key)
	}
	return nil
}

var started = time.Now()

func cpuTime() time.Duration { return time.Since(started) }
