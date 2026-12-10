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

// LTKN answers one token or a page of tokens from the records of the last
// persist point (R4-STATE-02); the token-registration height and the
// byte-exact name and symbol travel with it (stage 2D, Task 6).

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

// callLTKN asks for the first page of 256 tokens.
func callLTKN(t *testing.T) []byte {
	t.Helper()
	var reply []byte
	handleLTKN([]byte{'P', 1, 0}, &reply)
	return reply
}

func ltknCount(t *testing.T, reply []byte) int {
	t.Helper()
	if len(reply) == 0 {
		return 0
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(reply, &m); err != nil {
		t.Fatalf("reply %q: %v", reply, err)
	}
	return len(m)
}

func TestLTKNShape(t *testing.T) {
	ltknState(t)
	if n := ltknCount(t, callLTKN(t)); n != 1 {
		t.Fatalf("%d tokens listed before the overlay token's persist point, want 1", n)
	}
	blocks.StateMutex.Lock()
	err := blocks.State.Persist(2, nil, nil)
	blocks.StateMutex.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	reply := callLTKN(t)
	var got map[string]map[string]any
	if err := json.Unmarshal(reply, &got); err != nil {
		t.Fatalf("reply %q: %v", reply, err)
	}
	if len(got) != 2 {
		t.Fatalf("%d tokens listed, want 2: %s", len(got), reply)
	}
	for _, k := range []string{"name", "symbols", "name_b64", "symbols_b64", "decimals", "reg_height"} {
		for addr, fields := range got {
			if _, ok := fields[k]; !ok {
				t.Fatalf("token %s lacks %q: %s", addr, k, reply)
			}
		}
	}
	two := got[ltknHex(2)]
	if two == nil || two["reg_height"] != float64(2) || two["decimals"] != float64(6) || two["name_b64"] != "VHf/bw==" {
		t.Fatalf("token 2: %v", two)
	}
	if one := got[ltknHex(1)]; one == nil || one["reg_height"] != float64(1) {
		t.Fatalf("token 1: %v", one)
	}
	if again := callLTKN(t); !bytes.Equal(again, reply) {
		t.Fatal("two calls on one state differ")
	}
	// One token: the same entry alone; an unknown one: nil.
	var single []byte
	tok := ltknToken(2)
	handleLTKN(tok.GetBytes(), &single)
	if d, err := transactionsDefinition.TokenDecimalsFromLTKN(single, tok); err != nil || d != 6 || ltknCount(t, single) != 1 {
		t.Fatalf("single lookup %q: %d, %v", single, d, err)
	}
	single = nil
	unknown := ltknToken(99)
	handleLTKN(unknown.GetBytes(), &single)
	if single != nil {
		t.Fatalf("unknown token answered %q", single)
	}
	// Pages: one token a page, the cursor moves past the last address.
	var page []byte
	handleLTKN([]byte{'P', 0, 1}, &page)
	if ltknCount(t, page) != 1 || !bytes.Contains(page, []byte(ltknHex(1))) {
		t.Fatalf("first page of 1: %s", page)
	}
	one := ltknToken(1)
	page = nil
	handleLTKN(append([]byte{'P', 0, 1}, one.GetBytes()...), &page)
	if ltknCount(t, page) != 1 || !bytes.Contains(page, []byte(ltknHex(2))) {
		t.Fatalf("page after token 1: %s", page)
	}
	page = nil
	handleLTKN(append([]byte{'P', 0, 1}, tok.GetBytes()...), &page)
	if page != nil {
		t.Fatalf("page after the last token: %s", page)
	}
	// The wallets' walk reads both.
	walked, err := transactionsDefinition.WalkLTKN(func(p []byte) []byte {
		var r []byte
		handleLTKN(p, &r)
		return r
	})
	if err != nil || !bytes.Equal(walked, reply) {
		t.Fatalf("walk %s, %v; want %s", walked, err, reply)
	}
}

// TestLTKNRefusesOtherShapes: an empty request (the old full list) and a
// page outside 1..256 are answered with the usage text.
func TestLTKNRefusesOtherShapes(t *testing.T) {
	ltknState(t)
	for _, req := range [][]byte{nil, {}, make([]byte, 19), make([]byte, 21), {'P', 0, 0}, {'P', 1, 1}, {'P', 0}, append([]byte{'P', 0, 1}, make([]byte, 19)...), {'Q', 0, 1}} {
		var reply []byte
		handleLTKN(req, &reply)
		if string(reply) != ltknUsage {
			t.Fatalf("request %x answered %q", req, reply)
		}
	}
}

// TestLTKNConcurrent: pages read while tokens are registered and persisted
// do not race, and list every persisted token at the end.
func TestLTKNConcurrent(t *testing.T) {
	ltknState(t)
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				if len(callLTKN(t)) == 0 {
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
			err := blocks.State.RegisterNewToken(ltknToken(byte(10+i)), "T", "T", 0, int64(2+i))
			if err == nil {
				err = blocks.State.Persist(int64(2+i), nil, nil)
			}
			blocks.StateMutex.Unlock()
			if err != nil {
				t.Error(err)
				return
			}
		}
	}()
	wg.Wait()
	if n := ltknCount(t, callLTKN(t)); n != 52 {
		t.Fatalf("after the writer: %d tokens, want 52", n)
	}
}
