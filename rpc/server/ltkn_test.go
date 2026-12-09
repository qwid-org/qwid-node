package serverrpc

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"sync"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Stage 2D, Task 6: LTKN lists the token records (persisted and in the open
// overlay) with their registration height, from a cached snapshot rebuilt at
// most once per state change (block persisted, rewind, discard, token
// registered) - never one database read per token per call under the
// exclusive StateMutex.

func ltknToken(b byte) common.Address {
	a := common.Address{}
	a.ByteValue[0], a.ByteValue[19] = 0xC0, b
	return a
}

// ltknState binds a fresh in-memory EVM state with token 1 persisted at 1
// and token 2 registered in the overlay at 2.
func ltknState(t *testing.T) {
	t.Helper()
	blocks.InitStateDB() // no database open: the memory backend of TestMain
	blocks.StateMutex.Lock()
	defer blocks.StateMutex.Unlock()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(blocks.State.Persist(0, nil, nil))
	must(blocks.State.RegisterNewToken(ltknToken(1), "One", "ONE", 2, 1))
	must(blocks.State.Persist(1, nil, nil))
	must(blocks.State.RegisterNewToken(ltknToken(2), "Tw\xffo", "TWO", 6, 2))
}

func ltknHex(b byte) string {
	a := ltknToken(b)
	return hex.EncodeToString(a.GetBytes())
}

func callLTKN(t *testing.T) []byte {
	t.Helper()
	var reply []byte
	handleLTKN(nil, &reply)
	return reply
}

func TestLTKNShape(t *testing.T) {
	ltknState(t)
	reply := callLTKN(t)
	var got map[string]map[string]any
	if err := json.Unmarshal(reply, &got); err != nil {
		t.Fatalf("reply %q: %v", reply, err)
	}
	if len(got) != 2 {
		t.Fatalf("%d tokens listed, want 2 (one persisted, one in the overlay): %s", len(got), reply)
	}
	for _, k := range []string{"name", "symbols", "name_b64", "symbols_b64", "decimals", "reg_height"} {
		for addr, fields := range got {
			if _, ok := fields[k]; !ok {
				t.Fatalf("token %s lacks %q: %s", addr, k, reply)
			}
		}
	}
	two := got[ltknHex(2)]
	if two == nil || two["reg_height"] != float64(2) || two["decimals"] != float64(6) {
		t.Fatalf("the overlay token: %v", two)
	}
	if one := got[ltknHex(1)]; one == nil || one["reg_height"] != float64(1) {
		t.Fatalf("the persisted token: %v", one)
	}
	if d, err := transactionsDefinition.TokenDecimalsFromLTKN(reply, ltknToken(2)); err != nil || d != 6 {
		t.Fatalf("TokenDecimalsFromLTKN: %d, %v", d, err)
	}
	if again := callLTKN(t); !bytes.Equal(again, reply) {
		t.Fatal("two calls on one state differ")
	}
}

// TestLTKNCache: N calls on one state rebuild once; a persisted block, a
// rewind and a discard each cause exactly one more; the bytes are stable.
func TestLTKNCache(t *testing.T) {
	ltknState(t)
	rebuilds := func() int64 { return ltknRebuilds.Load() }
	step := func(name string, change func(), wantTokens int) []byte {
		t.Helper()
		if change != nil {
			blocks.StateMutex.Lock()
			change()
			blocks.StateMutex.Unlock()
		}
		before := rebuilds()
		var first []byte
		for i := 0; i < 5; i++ {
			r := callLTKN(t)
			if i == 0 {
				first = r
			} else if !bytes.Equal(r, first) {
				t.Fatalf("%s: call %d differs", name, i)
			}
		}
		wantRebuilds := int64(1)
		if name == "block persisted" {
			wantRebuilds = 0
		}
		if n := rebuilds() - before; n != wantRebuilds {
			t.Fatalf("%s: %d rebuilds for 5 calls, want %d", name, n, wantRebuilds)
		}
		var m map[string]json.RawMessage
		if len(first) > 0 {
			if err := json.Unmarshal(first, &m); err != nil {
				t.Fatal(err)
			}
		}
		if len(m) != wantTokens {
			t.Fatalf("%s: %d tokens, want %d", name, len(m), wantTokens)
		}
		return first
	}
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	base := step("first", func() { _ = blocks.State.Discard() }, 1) // drops the overlay token
	step("token registered", func() { must(blocks.State.RegisterNewToken(ltknToken(2), "Two", "TWO", 6, 2)) }, 2)
	step("block persisted", func() { must(blocks.State.Persist(2, nil, nil)) }, 2)
	step("rewind", func() {
		if _, _, _, err := blocks.State.PrepareRewind(1); err != nil {
			t.Fatal(err)
		}
		must(blocks.State.CommitRewind(1, nil))
	}, 1)
	if again := step("discard", func() { must(blocks.State.Discard()) }, 1); !bytes.Equal(again, base) {
		t.Fatalf("equal state, different bytes:\n%s\n%s", again, base)
	}
}

// TestLTKNConcurrent: concurrent calls and state changes do not race.
func TestLTKNConcurrent(t *testing.T) {
	ltknState(t)
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				var reply []byte
				handleLTKN(nil, &reply)
				if len(reply) == 0 {
					t.Error("empty reply")
					return
				}
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			blocks.StateMutex.Lock()
			err := blocks.State.RegisterNewToken(ltknToken(byte(10+i)), "T", "T", 0, 2)
			blocks.StateMutex.Unlock()
			if err != nil {
				t.Error(err)
				return
			}
		}
	}()
	wg.Wait()
	if got := callLTKN(t); bytes.Count(got, []byte("reg_height")) != 52 {
		t.Fatalf("after the writer: %d tokens", bytes.Count(got, []byte("reg_height")))
	}
}

func TestTokenPageDuringBlockAndAfterCursor(t *testing.T) {
	ltknState(t)
	common.BlockMutex.Lock()
	var reply []byte
	handleLTKN([]byte{'P'}, &reply)
	common.BlockMutex.Unlock()
	if string(reply) != common.RPCViewBusyReply {
		t.Fatalf("expected busy, got %q", reply)
	}
	first := ltknToken(1)
	handleLTKN(append([]byte{'P'}, first.GetBytes()...), &reply)
	var page struct {
		Tokens map[string]json.RawMessage
		Next   string
	}
	if err := json.Unmarshal(reply, &page); err != nil || len(page.Tokens) != 1 || page.Tokens[ltknHex(2)] == nil || page.Next != "" {
		t.Fatalf("unexpected page: %s (%v)", reply, err)
	}
}
