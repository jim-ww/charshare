//go:build !js

package core_test

import (
	"testing"

	"charshare/core/store"
)

func openStore(b *testing.B) store.Store {
	b.Helper()
	s := must(store.OpenFile(b.TempDir()))
	b.Cleanup(func() { s.Close() })
	return s
}
