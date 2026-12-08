//go:build qwid_assert

package lockrank

import (
	"bytes"
	"fmt"
	"runtime"
	"strconv"
	"sync"
)

var tracker = struct {
	sync.Mutex
	held map[uint64][]Rank
}{held: make(map[uint64][]Rank)}

func goroutineID() uint64 {
	var buf [64]byte
	n := runtime.Stack(buf[:], false)
	idText, _, ok := bytes.Cut(bytes.TrimPrefix(buf[:n], []byte("goroutine ")), []byte(" "))
	id, err := strconv.ParseUint(string(idText), 10, 64)
	if !ok || err != nil {
		panic("cannot identify lock owner")
	}
	return id
}

func before(rank Rank) uint64 {
	id := goroutineID()
	tracker.Lock()
	defer tracker.Unlock()
	held := tracker.held[id]
	if rank == Block && len(held) > 0 && held[0] == Block {
		panic("recursive acquisition of BlockMutex")
	}
	if len(held) > 0 && held[len(held)-1] > rank {
		panic(fmt.Sprintf("lock rank inversion: acquiring %d under %d", rank, held[len(held)-1]))
	}
	return id
}

func acquired(id uint64, rank Rank) {
	tracker.Lock()
	defer tracker.Unlock()
	tracker.held[id] = append(tracker.held[id], rank)
}

func released(rank Rank) {
	id := goroutineID()
	tracker.Lock()
	defer tracker.Unlock()
	held := tracker.held[id]
	if len(held) == 0 || held[len(held)-1] != rank {
		panic(fmt.Sprintf("lock rank %d released out of order", rank))
	}
	if len(held) == 1 {
		delete(tracker.held, id)
	} else {
		tracker.held[id] = held[:len(held)-1]
	}
}

func BlockHeld() bool {
	id := goroutineID()
	tracker.Lock()
	defer tracker.Unlock()
	held := tracker.held[id]
	return len(held) > 0 && held[0] == Block
}

type BlockMutex struct{ mu sync.Mutex }

func (m *BlockMutex) Lock() { id := before(Block); m.mu.Lock(); acquired(id, Block) }
func (m *BlockMutex) TryLock() bool {
	if BlockHeld() {
		return false
	}
	id := before(Block)
	if !m.mu.TryLock() {
		return false
	}
	acquired(id, Block)
	return true
}
func (m *BlockMutex) Unlock() { released(Block); m.mu.Unlock() }

type RWMutex struct {
	mu   sync.RWMutex
	rank Rank
}

func NewRWMutex(rank Rank) RWMutex { return RWMutex{rank: rank} }
func (m *RWMutex) Lock()           { id := before(m.rank); m.mu.Lock(); acquired(id, m.rank) }
func (m *RWMutex) TryLock() bool {
	id := before(m.rank)
	if !m.mu.TryLock() {
		return false
	}
	acquired(id, m.rank)
	return true
}
func (m *RWMutex) Unlock()  { released(m.rank); m.mu.Unlock() }
func (m *RWMutex) RLock()   { id := before(m.rank); m.mu.RLock(); acquired(id, m.rank) }
func (m *RWMutex) RUnlock() { released(m.rank); m.mu.RUnlock() }
