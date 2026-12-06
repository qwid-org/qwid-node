package stateDB

// T10, the offline checker: CheckStore finds each single corruption of a
// store's keys - exactly one error, naming the corrupted key - and nothing in
// a clean store, an empty one, one never written and one after rewinds.

import (
	"encoding/binary"
	"fmt"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

var (
	checkCodeA = []byte{0x60, 0x01, 0x60, 0x00, 0x55, 0x00}
	checkCodeB = []byte{0x60, 0x02, 0x60, 0x00, 0x55, 0x00}
)

// checkFixture persists a small chain: genesis (0) empty; at 1 a token
// contract A with 40 slots, a contract B with 3 slots, an address C with a
// nonce only; at 2 slot changes (one zeroed), a new address D with one slot;
// at 3 nothing; at 5 more changes.
func checkFixture(t *testing.T, env *storeEnv) *Store {
	t.Helper()
	s := mustOpen(t, env.b)
	mustPersist(t, s, 0)
	a, b, c, d := tAddr(1), tAddr(2), tAddr(3), tAddr(4)
	must(t, s.SetNonce(a, 1))
	must(t, s.SetCode(a, checkCodeA))
	for i := 1; i <= 40; i++ {
		must(t, s.SetSlot(a, tKey(i), tVal(i)))
	}
	must(t, s.SetToken(a, &TokenRecord{RegHeight: 1, Decimals: 2, Name: []byte("Tok"), Symbol: []byte("TK")}))
	must(t, s.SetNonce(b, 1))
	must(t, s.SetCode(b, checkCodeB))
	for i := 1; i <= 3; i++ {
		must(t, s.SetSlot(b, tKey(i), tVal(100+i)))
	}
	must(t, s.SetNonce(c, 7))
	mustPersist(t, s, 1)
	must(t, s.SetSlot(a, tKey(3), tVal(0)))
	must(t, s.SetSlot(a, tKey(4), tVal(400)))
	must(t, s.SetSlot(d, tKey(9), tVal(9)))
	mustPersist(t, s, 2)
	mustPersist(t, s, 3)
	must(t, s.SetSlot(b, tKey(1), tVal(0)))
	must(t, s.SetSlot(a, tKey(41), tVal(41)))
	must(t, s.SetNonce(c, 8))
	mustPersist(t, s, 5)
	return s
}

// firstKey is the first stored key under prefix p followed by rest.
func firstKey(t *testing.T, b Backend, p [2]byte, rest ...byte) []byte {
	t.Helper()
	prefix := append(append([]byte{}, p[:]...), rest...)
	keys, err := b.KeysAfter(prefix, nil, 1)
	must(t, err)
	if len(keys) == 0 {
		t.Fatalf("no key under %x", prefix)
	}
	return keys[0]
}

func getKey(t *testing.T, b Backend, key []byte) []byte {
	t.Helper()
	v, found, err := b.GetOptional(key)
	if err != nil || !found {
		t.Fatalf("reading %x: found %v, err %v", key, found, err)
	}
	return v
}

func flipped(v []byte, i int) []byte {
	out := append([]byte{}, v...)
	out[i] ^= 0x01
	return out
}

// requireOneError fails unless errs is exactly one error whose text names
// every one of want (hex).
func requireOneError(t *testing.T, errs []error, ctx string, want ...[]byte) {
	t.Helper()
	if len(errs) != 1 {
		t.Fatalf("%s: %d errors, want exactly 1: %v", ctx, len(errs), errs)
	}
	for _, w := range want {
		if !strings.Contains(errs[0].Error(), fmt.Sprintf("%x", w)) {
			t.Fatalf("%s: the error does not name %x: %v", ctx, w, errs[0])
		}
	}
}

// storageNodeKeys lists the EN keys of address a.
func storageNodeKeys(t *testing.T, b Backend, a [20]byte) [][]byte {
	t.Helper()
	prefix := append(append([]byte{}, common.EVMStorageNodeDBPrefix[:]...), a[:]...)
	keys, err := b.KeysAfter(prefix, nil, 1000)
	must(t, err)
	return keys
}

// nodeWith returns a stored node key (under prefix p) whose value satisfies
// pred on its two references.
func nodeWith(t *testing.T, b Backend, keys [][]byte, pred func(l, r Ref) bool) ([]byte, []byte) {
	t.Helper()
	for _, k := range keys {
		v := getKey(t, b, k)
		l, r, err := decodeNode(v)
		must(t, err)
		if pred(l, r) {
			return k, v
		}
	}
	t.Fatal("no node of the wanted shape")
	return nil, nil
}

func contractNodeKeys(t *testing.T, b Backend) [][]byte {
	t.Helper()
	keys, err := b.KeysAfter(common.EVMContractNodeDBPrefix[:], nil, 1000)
	must(t, err)
	return keys
}

func TestCheckStoreClean(t *testing.T) {
	forEachBackend(t, func(t *testing.T, env *storeEnv) {
		if errs := CheckStore(env.b); len(errs) != 0 {
			t.Fatalf("a store never written: %v", errs)
		}
		s := mustOpen(t, env.b)
		mustPersist(t, s, 0)
		if errs := CheckStore(env.b); len(errs) != 0 {
			t.Fatalf("an empty EVM state at genesis: %v", errs)
		}
		env2 := freshEnv(t, env)
		s = checkFixture(t, env2)
		if errs := CheckStore(env2.b); len(errs) != 0 {
			t.Fatalf("the clean fixture: %v", errs)
		}
		rewindTo(t, s, 2)
		if errs := CheckStore(env2.b); len(errs) != 0 {
			t.Fatalf("after a rewind to 2: %v", errs)
		}
		must(t, s.SetSlot(tAddr(2), tKey(2), tVal(0)))
		must(t, s.SetSlot(tAddr(5), tKey(1), tVal(1)))
		mustPersist(t, s, 3)
		rewindTo(t, s, 0)
		if errs := CheckStore(env2.b); len(errs) != 0 {
			t.Fatalf("after a rewind to genesis: %v", errs)
		}
	})
}

// TestCheckStoreDetects (T10): each case corrupts exactly one thing.
func TestCheckStoreDetects(t *testing.T) {
	a, b := tAddr(1), tAddr(2)
	cases := []struct {
		name    string
		corrupt func(t *testing.T, s Backend) [][]byte // returns what the error must name
	}{
		{"flipped ES value", func(t *testing.T, bk Backend) [][]byte {
			k := slotKey(a, tKey(10))
			tamper(t, bk, []KV{{Key: k, Value: flipped(getKey(t, bk, k), 31)}}, nil)
			return [][]byte{k}
		}},
		{"missing ES key the tree still has", func(t *testing.T, bk Backend) [][]byte {
			p := PathOf(tKey(10).Bytes())
			tamper(t, bk, nil, [][]byte{slotKey(a, tKey(10))})
			return [][]byte{p[:]}
		}},
		{"extra ES key the tree lacks", func(t *testing.T, bk Backend) [][]byte {
			k := slotKey(a, tKey(200))
			tamper(t, bk, []KV{{Key: k, Value: tVal(200).Bytes()}}, nil)
			return [][]byte{k}
		}},
		{"flipped EN node (inner reference hash)", func(t *testing.T, bk Backend) [][]byte {
			k, v := nodeWith(t, bk, storageNodeKeys(t, bk, a), func(l, r Ref) bool { return r.Kind == RefInner })
			tamper(t, bk, []KV{{Key: k, Value: flipped(v, len(v)-1)}}, nil)
			return [][]byte{k}
		}},
		{"flipped EN node (leaf hash)", func(t *testing.T, bk Backend) [][]byte {
			k, v := nodeWith(t, bk, storageNodeKeys(t, bk, a), func(l, r Ref) bool { return r.Kind == RefLeaf })
			tamper(t, bk, []KV{{Key: k, Value: flipped(v, len(v)-1)}}, nil)
			return [][]byte{k}
		}},
		{"flipped EN node (leaf path)", func(t *testing.T, bk Backend) [][]byte {
			k, v := nodeWith(t, bk, storageNodeKeys(t, bk, a), func(l, r Ref) bool { return l.Kind == RefLeaf })
			tamper(t, bk, []KV{{Key: k, Value: flipped(v, 32)}}, nil) // the last byte of the left leaf's path
			return [][]byte{k}
		}},
		{"flipped EA node", func(t *testing.T, bk Backend) [][]byte {
			k, v := nodeWith(t, bk, contractNodeKeys(t, bk), func(l, r Ref) bool { return true })
			tamper(t, bk, []KV{{Key: k, Value: flipped(v, len(v)-1)}}, nil)
			return [][]byte{k}
		}},
		{"orphan EN node", func(t *testing.T, bk Backend) [][]byte {
			var p common.Hash
			p[0] = 0xFF
			k := storageNodeKey(a, string(NodeKeySuffix(200, p)))
			tamper(t, bk, []KV{{Key: k, Value: encodeNode(Ref{}, Ref{})}}, nil)
			return [][]byte{k}
		}},
		{"orphan EA node", func(t *testing.T, bk Backend) [][]byte {
			var p common.Hash
			p[0] = 0xFF
			k := contractNodeKey(string(NodeKeySuffix(100, p)))
			tamper(t, bk, []KV{{Key: k, Value: encodeNode(Ref{}, Ref{})}}, nil)
			return [][]byte{k}
		}},
		{"record storage root differs from the slots", func(t *testing.T, bk Backend) [][]byte {
			k := recordKey(b)
			f, st, err := decodeRecord(getKey(t, bk, k))
			must(t, err)
			st.Hash[0] ^= 0x01
			tamper(t, bk, []KV{{Key: k, Value: encodeRecord(f, st)}}, nil)
			return [][]byte{k}
		}},
		{"record nonce flipped", func(t *testing.T, bk Backend) [][]byte {
			k := recordKey(b)
			tamper(t, bk, []KV{{Key: k, Value: flipped(getKey(t, bk, k), 0)}}, nil)
			return [][]byte{k}
		}},
		{"default record stored", func(t *testing.T, bk Backend) [][]byte {
			k := recordKey(tAddr(9))
			tamper(t, bk, []KV{{Key: k, Value: encodeRecord(recFields{}, Ref{})}}, nil)
			return [][]byte{k}
		}},
		{"record missing for stored slots", func(t *testing.T, bk Backend) [][]byte {
			k := recordKey(b)
			tamper(t, bk, nil, [][]byte{k})
			return [][]byte{k}
		}},
		{"contract root differs from EM", func(t *testing.T, bk Backend) [][]byte {
			m, err := decodeMeta(getKey(t, bk, metaKey()))
			must(t, err)
			m.root[5] ^= 0x01
			m.contract.Hash = m.root
			tamper(t, bk, []KV{{Key: metaKey(), Value: encodeMeta(m)}}, nil)
			return [][]byte{metaKey()}
		}},
		{"EM missing", func(t *testing.T, bk Backend) [][]byte {
			tamper(t, bk, nil, [][]byte{metaKey()})
			return [][]byte{metaKey()}
		}},
		{"missing EC code", func(t *testing.T, bk Backend) [][]byte {
			k := codeKey(codeHashOf(checkCodeB))
			tamper(t, bk, nil, [][]byte{k})
			return [][]byte{k}
		}},
		{"EC code no record names", func(t *testing.T, bk Backend) [][]byte {
			code := []byte{0x60, 0x09, 0x00}
			k := codeKey(codeHashOf(code))
			tamper(t, bk, []KV{{Key: k, Value: code}}, nil)
			return [][]byte{k}
		}},
		{"EC bytes not their Keccak", func(t *testing.T, bk Backend) [][]byte {
			k := codeKey(codeHashOf(checkCodeA))
			tamper(t, bk, []KV{{Key: k, Value: flipped(checkCodeA, 1)}}, nil)
			return [][]byte{k}
		}},
		{"missing ET entry", func(t *testing.T, bk Backend) [][]byte {
			k := tokenKey(a)
			tamper(t, bk, nil, [][]byte{k})
			return [][]byte{k}
		}},
		{"ET entry without a token", func(t *testing.T, bk Backend) [][]byte {
			k := tokenKey(b)
			tamper(t, bk, []KV{{Key: k, Value: []byte{1}}}, nil)
			return [][]byte{k}
		}},
		{"removed EU record inside the chain", func(t *testing.T, bk Backend) [][]byte {
			k := journalKey(2, 0)
			tamper(t, bk, nil, [][]byte{k})
			return [][]byte{k}
		}},
		{"non-canonical journal split", func(t *testing.T, bk Backend) [][]byte {
			k := journalKey(5, 0)
			v := getKey(t, bk, k)
			tamper(t, bk, []KV{{Key: k, Value: v[:10]}, {Key: journalKey(5, 1), Value: v[10:]}}, nil)
			return [][]byte{k}
		}},
		{"journal link skips a persist point", func(t *testing.T, bk Backend) [][]byte {
			s := mustOpen(t, bk)
			j, _, err := s.readJournal(5)
			must(t, err)
			j.prevHeight = 2 // skips 3; its root stays 3's (= 2's: nothing changed at 3)
			tamper(t, bk, []KV{{Key: journalKey(5, 0), Value: encodeJournal(j)}}, nil)
			return [][]byte{journalKey(3, 0)}
		}},
		{"journal header root does not match", func(t *testing.T, bk Backend) [][]byte {
			s := mustOpen(t, bk)
			j, _, err := s.readJournal(2)
			must(t, err)
			j.prevRoot[0] ^= 0x01
			tamper(t, bk, []KV{{Key: journalKey(2, 0), Value: encodeJournal(j)}}, nil)
			return [][]byte{journalKey(2, 0)}
		}},
		{"journal old value tampered", func(t *testing.T, bk Backend) [][]byte {
			s := mustOpen(t, bk)
			j, _, err := s.readJournal(5)
			must(t, err)
			j.slots[0].old[0] ^= 0x01
			tamper(t, bk, []KV{{Key: journalKey(5, 0), Value: encodeJournal(j)}}, nil)
			return [][]byte{journalKey(5, 0)}
		}},
		{"stray EU record", func(t *testing.T, bk Backend) [][]byte {
			k := journalKey(4, 0)
			tamper(t, bk, []KV{{Key: k, Value: getKey(t, bk, journalKey(3, 0))}}, nil)
			return [][]byte{k}
		}},
	}
	forEachBackend(t, func(t *testing.T, outer *storeEnv) {
		for _, tc := range cases {
			env := freshEnv(t, outer)
			checkFixture(t, env)
			if errs := CheckStore(env.b); len(errs) != 0 {
				t.Fatalf("%s: the fixture is not clean: %v", tc.name, errs)
			}
			want := tc.corrupt(t, env.b)
			requireOneError(t, CheckStore(env.b), tc.name, want...)
		}
	})
}

// TestCheckStoreMissingChunk: a record of two chunks loses its second.
func TestCheckStoreMissingChunk(t *testing.T) {
	env := newMemEnv(t)
	s := checkFixture(t, env)
	n := journalChunkBytes/84 + 100 // more than one chunk of slot entries
	for i := 0; i < n; i++ {
		var k common.Hash
		binary.BigEndian.PutUint64(k[:8], uint64(i)+1)
		must(t, s.SetSlot(tAddr(6), k, tVal(i%500+1)))
	}
	mustPersist(t, s, 6)
	if _, found, _ := env.b.GetOptional(journalKey(6, 1)); !found {
		t.Fatal("the record of 6 has one chunk; the test needs two")
	}
	if errs := CheckStore(env.b); len(errs) != 0 {
		t.Fatalf("clean: %v", errs)
	}
	tamper(t, env.b, nil, [][]byte{journalKey(6, 1)})
	requireOneError(t, CheckStore(env.b), "missing second chunk", journalKey(6, 0)[:10])
}

// TestCheckStoreReadsNoWrite: the checker never writes.
func TestCheckStoreReadsNoWrite(t *testing.T) {
	env := newMemEnv(t)
	checkFixture(t, env)
	before := dumpBackend(t, env.b, allStorePrefixes...)
	nw := &noWriteBackend{Backend: env.b}
	if errs := CheckStore(nw); len(errs) != 0 {
		t.Fatal(errs)
	}
	if nw.writes != 0 {
		t.Fatalf("CheckStore wrote %d times", nw.writes)
	}
	requireSameDump(t, before, dumpBackend(t, env.b, allStorePrefixes...), "after CheckStore")
}

type noWriteBackend struct {
	Backend
	writes int
}

func (n *noWriteBackend) Write(tag string, puts []KV, deletes [][]byte) error {
	n.writes++
	return fmt.Errorf("read-only")
}
