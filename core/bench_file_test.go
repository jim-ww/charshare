//go:build !js

package core_test

import (
	"os"
	"syscall"
	"testing"
	"time"

	"charshare/core/store"
)

func openStore(b *testing.B) store.Store {
	b.Helper()
	// BENCH_DIR can be on a real disk, as the temporary folder is often in memory.
	dir := must(os.MkdirTemp(os.Getenv("BENCH_DIR"), "bench"))
	b.Cleanup(func() { os.RemoveAll(dir) })
	s := must(store.OpenFile(dir))
	b.Cleanup(func() { s.Close() })
	return s
}

// cpuTime says less about other programs than the time on the clock.
func cpuTime() time.Duration {
	var usage syscall.Rusage
	syscall.Getrusage(syscall.RUSAGE_SELF, &usage)
	return time.Duration(usage.Utime.Nano() + usage.Stime.Nano())
}
