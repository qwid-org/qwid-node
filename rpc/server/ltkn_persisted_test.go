package serverrpc

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/statistics"
)

// R4-STATE-02, HOSTSUPPLY-13: LTKN and ADEX read the persisted token records
// with neither BlockMutex nor StateMutex, so no poller can hold up block
// application; STAT releases its lock on every exit.

// ltknWalk reads every token page by page, as a wallet does, and counts
// the distinct tokens; it stops when a page does not move past the cursor.
func ltknWalk(t *testing.T) int {
	t.Helper()
	seen := map[string]bool{}
	var after []byte
	for {
		var reply []byte
		handleLTKN(append([]byte{'P', 1, 0}, after...), &reply)
		if len(reply) == 0 {
			return len(seen)
		}
		var m map[string]json.RawMessage
		if err := json.Unmarshal(reply, &m); err != nil {
			t.Errorf("page %.60q: %v", reply, err)
			return len(seen)
		}
		last := ""
		for k := range m {
			seen[k] = true
			if k > last {
				last = k
			}
		}
		next, _ := hex.DecodeString(last)
		if len(m) < 256 || bytes.Compare(next, after) <= 0 {
			return len(seen)
		}
		after = next
	}
}

// TestLTKNPersistedOnly: a token registered in the open overlay is listed
// from its persist point on, and a rewind across that point removes it.
func TestLTKNPersistedOnly(t *testing.T) {
	ltknState(t) // token 1 persisted at 1, token 2 in the overlay
	two := ltknToken(2)
	listed := func() bool {
		var single, page []byte
		handleLTKN(two.GetBytes(), &single)
		handleLTKN([]byte{'P', 1, 0}, &page)
		inPage := bytes.Contains(page, []byte(ltknHex(2)))
		if (single != nil) != inPage {
			t.Fatalf("single lookup %q and page %q disagree", single, page)
		}
		return inPage
	}
	if listed() {
		t.Fatal("a token of the open overlay is listed before its persist point")
	}
	blocks.StateMutex.Lock()
	err := blocks.State.Persist(2, nil, nil)
	blocks.StateMutex.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if !listed() {
		t.Fatal("a persisted token is not listed")
	}
	blocks.StateMutex.Lock()
	_, _, _, err = blocks.State.PrepareRewind(1)
	if err == nil {
		err = blocks.State.CommitRewind(1, nil)
	}
	blocks.StateMutex.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if listed() {
		t.Fatal("a token is listed after a rewind below its registration")
	}
}

// returnsWithin runs call in a goroutine and reports whether it returned
// within d; the caller releases what it holds and the goroutine then ends.
func returnsWithin(d time.Duration, call func()) (bool, chan struct{}) {
	done := make(chan struct{})
	go func() { call(); close(done) }()
	select {
	case <-done:
		return true, done
	case <-time.After(d):
		return false, done
	}
}

// TestLTKNTakesNoBlockOrStateLock: LTKN answers while a block application
// holds both BlockMutex and StateMutex.
func TestLTKNTakesNoBlockOrStateLock(t *testing.T) {
	ltknState(t)
	blocks.StateMutex.Lock()
	err := blocks.State.Persist(2, nil, nil)
	blocks.StateMutex.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	one := ltknToken(1)
	for name, req := range map[string][]byte{"single": one.GetBytes(), "page": {'P', 1, 0}} {
		common.BlockMutex.Lock()
		blocks.StateMutex.Lock()
		var reply []byte
		ok, done := returnsWithin(2*time.Second, func() { handleLTKN(req, &reply) })
		blocks.StateMutex.Unlock()
		common.BlockMutex.Unlock()
		<-done
		if !ok {
			t.Fatalf("LTKN %s waited for the block and state locks", name)
		}
		if !bytes.Contains(reply, []byte(ltknHex(1))) {
			t.Fatalf("LTKN %s: %q", name, reply)
		}
	}
}

// TestADEXTakesNoStateLock: ADEX answers while StateMutex is held.
func TestADEXTakesNoStateLock(t *testing.T) {
	ltknState(t)
	token := ltknToken(1)
	blocks.StateMutex.Lock()
	var reply []byte
	ok, done := returnsWithin(2*time.Second, func() { handleADEX(token.GetBytes(), &reply) })
	blocks.StateMutex.Unlock()
	<-done
	if !ok {
		t.Fatal("ADEX waited for StateMutex")
	}
	if len(reply) != 56 {
		t.Fatalf("ADEX reply %q", reply)
	}
}

// TestSTATReleasesLockOnPanic: a panic while STAT copies the statistics
// (here: no Stats) leaves their lock free.
func TestSTATReleasesLockOnPanic(t *testing.T) {
	if statistics.GetStatsManager() == nil {
		statistics.InitStatsManager()
	}
	sm := statistics.GetStatsManager()
	saved := sm.Stats
	sm.Stats = nil
	defer func() { sm.Stats = saved }()
	func() {
		defer func() { _ = recover() }()
		var reply []byte
		handleSTAT(nil, &reply)
	}()
	if !sm.Mu.TryLock() {
		t.Fatal("STAT left the statistics lock held after a panic")
	}
	sm.Mu.Unlock()
}

// TestLTKNDoesNotDelayApplication (adopted from the r4-state research test):
// a block of 1,000 StateMutex holds of 1 ms takes as long with a client
// walking the 20,000 persisted tokens and looking single ones up as alone.
func TestLTKNDoesNotDelayApplication(t *testing.T) {
	const T = 20000
	viewTestTip(t, 5)
	addr := func(i int) common.Address {
		var a common.Address
		a.ByteValue[0], a.ByteValue[1], a.ByteValue[2], a.ByteValue[3], a.ByteValue[19] = 0x7e, byte(i>>16), byte(i>>8), byte(i), 0x01
		return a
	}
	blocks.StateMutex.Lock()
	for i := 0; i < T; i++ {
		if err := blocks.State.RegisterNewToken(addr(i), fmt.Sprintf("Research token %06d", i), fmt.Sprintf("R%05d", i), 8, 1); err != nil {
			blocks.StateMutex.Unlock()
			t.Fatal(err)
		}
	}
	blocks.StateMutex.Unlock()
	if err := blocks.PersistState(5); err != nil {
		t.Fatal(err)
	}
	if n := ltknWalk(t); n != T {
		t.Fatalf("the walk lists %d tokens, want %d", n, T)
	}
	next := T
	// work returns the block's time and how long it waited for StateMutex:
	// the wait is what a reader holding the lock costs it, without the CPU
	// contention of a concurrent test package.
	work := func() (total, wait time.Duration) {
		start := time.Now()
		for i := 0; i < 1000; i++ {
			w := time.Now()
			blocks.StateMutex.Lock()
			wait += time.Since(w)
			for s := time.Now(); time.Since(s) < time.Millisecond; {
			}
			if i%100 == 0 {
				_ = blocks.State.RegisterNewToken(addr(next), "new", "NEW", 8, 6)
				next++
			}
			blocks.StateMutex.Unlock()
		}
		return time.Since(start), wait
	}
	alone, aloneWait := work()
	var stop atomic.Bool
	var walks atomic.Int64
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; !stop.Load(); i++ {
			ltknWalk(t)
			a := addr(i % T)
			var r []byte
			handleLTKN(a.GetBytes(), &r)
			walks.Add(1)
		}
	}()
	time.Sleep(20 * time.Millisecond)
	polled, polledWait := work()
	stop.Store(true)
	wg.Wait()
	t.Logf("%d tokens: a block of 1,000 StateMutex holds of 1 ms alone %v (waited %v), with an LTKN poller %v (waited %v, %d walks)",
		T, alone, aloneWait, polled, polledWait, walks.Load())
	if limit := aloneWait + 50*time.Millisecond; polledWait > limit {
		t.Fatalf("an LTKN poller made the block wait %v for StateMutex (alone %v, limit %v)", polledWait, aloneWait, limit)
	}
}
