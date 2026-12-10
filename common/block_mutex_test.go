package common

import (
	"runtime"
	"testing"
	"time"
)

func TestViewAdmissionWithQueuedBlock(t *testing.T) {
	var m blockMutex
	// Model the handoff: the previous owner released the mutex but the
	// waiting block goroutine has not been scheduled to acquire it yet.
	m.waiting.Add(1)
	if m.TryLockForView() {
		m.Unlock()
		t.Fatal("RPC view overtook a queued block")
	}
	m.waiting.Add(-1)
	if !m.TryLockForView() {
		t.Fatal("idle mutex refused a view")
	}
	m.Unlock()
}

func TestBlockLockAnnouncesWaitUntilAcquired(t *testing.T) {
	var m blockMutex
	if !m.TryLockForView() {
		t.Fatal("could not start view")
	}
	done := make(chan struct{})
	go func() {
		m.Lock()
		m.Unlock()
		close(done)
	}()
	deadline := time.Now().Add(10 * time.Second)
	for m.waiting.Load() == 0 {
		if time.Now().After(deadline) {
			m.Unlock()
			<-done
			t.Fatal("block did not announce its wait behind the view")
		}
		runtime.Gosched()
	}
	m.Unlock()
	<-done
	if !m.TryLockForView() {
		t.Fatal("completed block still blocks RPC views")
	}
	m.Unlock()
}
