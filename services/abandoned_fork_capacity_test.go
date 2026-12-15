package services

import (
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
)

func TestAbandonedForkCapacity(t *testing.T) {
	abandonedForksMutex.Lock()
	saved := abandonedForks
	abandonedForks = make(map[[common.HashLength]byte]time.Time)
	now := time.Now()
	for i := 0; i < maxAbandonedForks; i++ {
		abandonedForks[[common.HashLength]byte{byte(i)}] = now.Add(time.Duration(i-maxAbandonedForks) * time.Second)
	}
	abandonedForksMutex.Unlock()
	t.Cleanup(func() {
		abandonedForksMutex.Lock()
		abandonedForks = saved
		abandonedForksMutex.Unlock()
	})

	markAbandonedFork([]byte{0}) // refresh the oldest
	markAbandonedFork([]byte{maxAbandonedForks})
	for i := 0; i <= maxAbandonedForks; i++ {
		if IsAbandonedFork([]byte{byte(i)}) != (i != 1) {
			t.Fatalf("unexpected retention of fork %d", i)
		}
	}
}
