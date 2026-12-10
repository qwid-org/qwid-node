package tcpip

import (
	"bytes"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// NETWORK-05 (fix plan 06): per topic, the partial frames of accepted
// connections buffer at most the topic's send budget; above it the oldest
// slowest partial frame's connection is closed, uncharged.

// isolatePartials gives the test an empty partial-frame budget.
func isolatePartials(t *testing.T) {
	t.Helper()
	partialFrames.Lock()
	savedH, savedS := partialFrames.holders, partialFrames.sum
	partialFrames.holders, partialFrames.sum = map[[2]byte]map[*partialHolder]struct{}{}, map[[2]byte]int64{}
	partialFrames.Unlock()
	t.Cleanup(func() {
		partialFrames.Lock()
		partialFrames.holders, partialFrames.sum = savedH, savedS
		partialFrames.Unlock()
	})
}

func partialSum(topic [2]byte) int64 {
	partialFrames.Lock()
	defer partialFrames.Unlock()
	return partialFrames.sum[topic]
}

func TestReceiveBoundEqualsSendBudget(t *testing.T) {
	isolatePartials(t)
	now := time.Unix(1_000_000, 0)
	old := now.Add(-time.Minute)
	for _, topic := range [][2]byte{TransactionTopic, NonceTopic, SelfNonceTopic, SyncTopic} {
		var closed []string
		add := func(name string, buffered int64, recent int64) {
			h := &partialHolder{buffered: buffered, started: old, winStart: now.Add(-5 * time.Second), winPrev: recent,
				close: func() { closed = append(closed, name) }}
			partialFrames.Lock()
			if partialFrames.holders[topic] == nil {
				partialFrames.holders[topic] = map[*partialHolder]struct{}{}
			}
			partialFrames.holders[topic][h] = struct{}{}
			partialFrames.sum[topic] += buffered
			partialFrames.Unlock()
		}
		budget := topicByteBudget(topic)
		add("fast", budget-(smallFrameBytes+1), 1<<20)
		add("slow", smallFrameBytes+1, 10)
		if enforcePartialBudget(topic, nil, now); len(closed) != 0 {
			t.Fatalf("topic %s: partial frames of exactly the send budget %d closed %v", topic, budget, closed)
		}
		add("young", 1, 0)
		partialFrames.Lock()
		for h := range partialFrames.holders[topic] {
			if h.buffered == 1 {
				h.started = now.Add(-time.Second)
			}
		}
		partialFrames.Unlock()
		if enforcePartialBudget(topic, nil, now); len(closed) != 1 || closed[0] != "slow" {
			t.Fatalf("topic %s: one byte above the send budget %d closed %v, want the slowest old frame", topic, budget, closed)
		}
		if s := partialSum(topic); s > budget {
			t.Fatalf("topic %s: %d partial bytes left, above %d", topic, s, budget)
		}
	}
}

// Port of run 1's TestResearchHalfFramesStayInMemory: 16 accepted sync
// connections each send 15 MiB of a frame at the cap and stall; an honest
// frame then streams at 100 KiB/s.
func TestPartialInboundFramesBounded(t *testing.T) {
	isolatePartials(t)
	start := time.Unix(1_000_000, 0)
	now := fakeFrameClock(t, start, 100*time.Millisecond)
	resetHandlesForEviction(t)
	topic := SyncTopic
	var honestGot atomic.Int64
	topicHandlerMutex.Lock()
	savedHandler := topicHandlers[topic]
	topicHandlers[topic] = func(_ [4]byte, m []byte) {
		if len(m) > 1<<20 {
			honestGot.Store(int64(len(m)))
		}
	}
	topicHandlerMutex.Unlock()
	t.Cleanup(func() { topicHandlerMutex.Lock(); topicHandlers[topic] = savedHandler; topicHandlerMutex.Unlock() })

	type loop struct {
		far  net.Conn
		done chan struct{}
	}
	run := func(i int) loop {
		ip, id := [4]byte{203, 0, 113, byte(i/maxInboundPerSource + 1)}, nodeIDn(uint32(2000+i))
		near, far := net.Pipe()
		l := loop{far, make(chan struct{})}
		go func() { acceptedReceiveLoop(topic, HandleForPeer(id, ip), ip, id, near); close(l.done) }()
		t.Cleanup(func() { far.Close(); near.Close(); <-l.done })
		return l
	}
	const stalledN = 16
	capBytes := int(MaxMessageSizeForTopic(topic))
	chunk := make([]byte, 64<<10)
	var stalled []loop
	var wg sync.WaitGroup
	for i := 0; i < stalledN; i++ {
		l := run(i)
		stalled = append(stalled, l)
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := l.far.Write(frameHeader(uint32(capBytes))); err != nil {
				return
			}
			for left := 15 << 20; left > 0; left -= len(chunk) {
				if _, err := l.far.Write(chunk); err != nil {
					return
				}
			}
		}()
	}
	wg.Wait()
	time.Sleep(300 * time.Millisecond)
	before := partialSum(topic)
	t.Logf("%d stalled frames of 15 MiB, all younger than %v: %d MiB partial", stalledN, partialWindow, before>>20)

	// 25 s later the stalled frames are old and received nothing in the
	// last full window; the honest frame streams at 100 KiB/s.
	now.Store(start.Add(25 * time.Second).UnixNano())
	honest := run(100)
	const honestSize = 2 << 20
	body := bytes.Repeat([]byte{'h'}, honestSize)
	frame := append(frameHeader(honestSize), body...)
	bound := topicByteBudget(topic) + connByteBound(topic)
	var peak int64
	for off, sec := 0, 1; off < len(frame); sec++ {
		end := min(off+100<<10, len(frame))
		if _, err := honest.far.Write(frame[off:end]); err != nil {
			t.Fatalf("the honest frame was cut at %d of %d bytes: %v", off, len(frame), err)
		}
		off = end
		time.Sleep(20 * time.Millisecond)
		peak = max(peak, partialSum(topic))
		now.Store(start.Add(25*time.Second + time.Duration(sec)*time.Second).UnixNano())
	}
	if !waitFor(5*time.Second, func() bool { return honestGot.Load() == honestSize }) {
		t.Fatalf("the honest %d-byte frame did not complete", honestSize)
	}
	closedStalled := 0
	for _, l := range stalled {
		if !stillRunning(l.done, 10*time.Millisecond) {
			closedStalled++
		}
	}
	t.Logf("honest frame at 100 KiB/s: complete; partial bytes peaked at %d MiB (bound %d MiB + one cap); %d of %d stalled connections closed, now %d MiB",
		peak>>20, topicByteBudget(topic)>>20, closedStalled, stalledN, partialSum(topic)>>20)
	if peak > bound {
		t.Fatalf("partial frames held %d bytes while the honest frame streamed, above the budget plus one cap %d", peak, bound)
	}
	if !stillRunning(honest.done, 10*time.Millisecond) {
		t.Fatal("the honest connection was closed")
	}
	if closedStalled == 0 || partialSum(topic) > topicByteBudget(topic) {
		t.Fatalf("%d stalled connections closed, %d partial bytes left", closedStalled, partialSum(topic))
	}
}
