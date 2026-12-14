package stateDB

// Shared helpers of the store tests: the backend table (every store test runs
// against the memory backend and against RocksDB in a temporary directory),
// a full key dump, and the naive model the store is compared with.

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto"
	"github.com/qwid-org/qwid-node/database"
)

// statePrefixes are the prefixes of the current state (what a function of
// the state must reproduce byte for byte); allStorePrefixes adds the journal
// and the meta key.
var (
	statePrefixes = [][2]byte{
		common.EVMSlotDBPrefix, common.EVMRecordDBPrefix, common.EVMCodeDBPrefix,
		common.EVMStorageNodeDBPrefix, common.EVMContractNodeDBPrefix, common.EVMTokenIndexDBPrefix,
	}
	allStorePrefixes = append(append([][2]byte{}, statePrefixes...), common.EVMUndoDBPrefix, common.EVMMetaDBPrefix)
)

// storeEnv is one backend under test.
type storeEnv struct {
	name string
	b    Backend
	// failNext makes the next persist or rewind write fail with f and
	// returns a function reporting whether the fault was actually injected.
	failNext func(t *testing.T, f database.BatchFault) (ran func() bool)
}

func newMemEnv(t *testing.T) *storeEnv {
	mb := NewMemBackend()
	return &storeEnv{
		name: "mem",
		b:    mb,
		failNext: func(t *testing.T, f database.BatchFault) func() bool {
			mb.FailNextWrite(f)
			return func() bool { return mb.pendingFault() == database.BatchFaultNone }
		},
	}
}

func newDBEnv(t *testing.T) *storeEnv {
	t.Helper()
	db, err := (&database.BlockchainDB{}).InitPermanent(filepath.Join(t.TempDir(), "evmstore"))
	if err != nil {
		t.Fatalf("opening RocksDB: %v", err)
	}
	t.Cleanup(db.Close)
	return &storeEnv{
		name: "rocksdb",
		b:    NewDBBackend(db),
		failNext: func(t *testing.T, f database.BatchFault) func() bool {
			var seen []string
			done := false
			restore := database.SetBatchFaultForTest(func(tag string) database.BatchFault {
				seen = append(seen, tag)
				if done || (tag != PersistBatchTag && tag != RewindBatchTag) {
					return database.BatchFaultNone
				}
				done = true
				return f
			})
			t.Cleanup(restore)
			return func() bool { return done }
		},
	}
}

// forEachBackend runs fn once per backend.
func forEachBackend(t *testing.T, fn func(t *testing.T, env *storeEnv)) {
	t.Helper()
	for _, mk := range []func(*testing.T) *storeEnv{newMemEnv, newDBEnv} {
		t.Run(mk(t).name, func(t *testing.T) { fn(t, mk(t)) })
	}
}

// freshEnv returns a new, empty backend of like's kind.
func freshEnv(t *testing.T, like *storeEnv) *storeEnv {
	if like.name == "rocksdb" {
		return newDBEnv(t)
	}
	return newMemEnv(t)
}

func mustOpen(t *testing.T, b Backend) *Store {
	t.Helper()
	s, err := OpenStore(b)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	return s
}

// dumpBackend reads every key under prefixes through the Backend interface.
func dumpBackend(t *testing.T, b Backend, prefixes ...[2]byte) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	for _, p := range prefixes {
		var after []byte
		for {
			keys, err := b.KeysAfter(p[:], after, 256)
			if err != nil {
				t.Fatalf("KeysAfter %q: %v", p[:], err)
			}
			for _, k := range keys {
				v, found, err := b.GetOptional(k)
				if err != nil || !found {
					t.Fatalf("reading %x: found %v, err %v", k, found, err)
				}
				out[string(k)] = append([]byte(nil), v...)
			}
			if len(keys) < 256 {
				break
			}
			after = keys[len(keys)-1]
		}
	}
	return out
}

// dumpDiff describes the first differences of two dumps ("" if equal).
func dumpDiff(a, b map[string][]byte) string {
	var keys []string
	for k := range a {
		keys = append(keys, k)
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var out []string
	for _, k := range keys {
		va, oka := a[k]
		vb, okb := b[k]
		switch {
		case !oka:
			out = append(out, fmt.Sprintf("only in second: %s", hex.EncodeToString([]byte(k))))
		case !okb:
			out = append(out, fmt.Sprintf("only in first: %s", hex.EncodeToString([]byte(k))))
		case !bytes.Equal(va, vb):
			out = append(out, fmt.Sprintf("differs: %s", hex.EncodeToString([]byte(k))))
		}
		if len(out) == 8 {
			out = append(out, "...")
			break
		}
	}
	if len(out) == 0 {
		return ""
	}
	return fmt.Sprint(out)
}

func requireSameDump(t *testing.T, want, got map[string][]byte, ctx string) {
	t.Helper()
	if d := dumpDiff(want, got); d != "" {
		t.Fatalf("%s: dumps differ: %s", ctx, d)
	}
}

func keysWithPrefix(d map[string][]byte, prefix []byte) int {
	n := 0
	for k := range d {
		if bytes.HasPrefix([]byte(k), prefix) {
			n++
		}
	}
	return n
}

func tAddr(i int) [common.AddressLength]byte {
	var a [common.AddressLength]byte
	a[0] = 0xA0
	a[19] = byte(i)
	return a
}

func tKey(i int) common.Hash {
	var h common.Hash
	h[0] = 0x5E
	h[31] = byte(i)
	return h
}

func tVal(i int) common.Hash {
	var h common.Hash
	if i == 0 {
		return h
	}
	h[0] = byte(i >> 8)
	h[31] = byte(i)
	h[15] = 0x77
	return h
}

func codeHashOf(code []byte) common.Hash {
	if len(code) == 0 {
		return common.Hash{}
	}
	return crypto.Keccak256Hash(code)
}

// ---- the naive model ----

type modelRec struct {
	nonce uint64
	code  []byte
	token *TokenRecord
}

// refModel is the EVM state as plain maps; its root is computed with
// ReferenceRoot and RecordHash only.
type refModel struct {
	slots map[[common.AddressLength]byte]map[common.Hash]common.Hash
	recs  map[[common.AddressLength]byte]modelRec
}

func newRefModel() *refModel {
	return &refModel{slots: map[[common.AddressLength]byte]map[common.Hash]common.Hash{}, recs: map[[common.AddressLength]byte]modelRec{}}
}

func (m *refModel) clone() *refModel {
	c := newRefModel()
	for a, s := range m.slots {
		cs := map[common.Hash]common.Hash{}
		for k, v := range s {
			cs[k] = v
		}
		c.slots[a] = cs
	}
	for a, r := range m.recs {
		if r.token != nil {
			t := cloneToken(*r.token)
			r.token = &t
		}
		r.code = append([]byte(nil), r.code...)
		c.recs[a] = r
	}
	return c
}

func cloneToken(t TokenRecord) TokenRecord {
	t.Name = append([]byte(nil), t.Name...)
	t.Symbol = append([]byte(nil), t.Symbol...)
	return t
}

func (m *refModel) setSlot(a [common.AddressLength]byte, k, v common.Hash) {
	s := m.slots[a]
	if s == nil {
		s = map[common.Hash]common.Hash{}
		m.slots[a] = s
	}
	if v == (common.Hash{}) {
		delete(s, k)
	} else {
		s[k] = v
	}
}

func (m *refModel) slot(a [common.AddressLength]byte, k common.Hash) common.Hash {
	return m.slots[a][k]
}

func (m *refModel) storageRoot(a [common.AddressLength]byte) common.Hash {
	pairs := map[common.Hash]common.Hash{}
	for k, v := range m.slots[a] {
		pairs[PathOf(k[:])] = v
	}
	return ReferenceRoot(StorageTreeTags, pairs)
}

func tokenHashOf(t *TokenRecord) common.Hash {
	if t == nil {
		return common.Hash{}
	}
	return TokenHash(t.RegHeight, t.Decimals, t.Name, t.Symbol)
}

func (m *refModel) nonDefault(a [common.AddressLength]byte) bool {
	r := m.recs[a]
	return r.nonce != 0 || len(r.code) != 0 || r.token != nil || len(m.slots[a]) != 0
}

func (m *refModel) addresses() map[[common.AddressLength]byte]bool {
	out := map[[common.AddressLength]byte]bool{}
	for a := range m.recs {
		out[a] = true
	}
	for a := range m.slots {
		out[a] = true
	}
	return out
}

func (m *refModel) root() common.Hash {
	pairs := map[common.Hash]common.Hash{}
	for a := range m.addresses() {
		if !m.nonDefault(a) {
			continue
		}
		r := m.recs[a]
		pairs[PathOf(a[:])] = RecordHash(r.nonce, codeHashOf(r.code), m.storageRoot(a), tokenHashOf(r.token))
	}
	return ReferenceRoot(ContractTreeTags, pairs)
}

func (m *refModel) tokens() map[[common.AddressLength]byte]TokenRecord {
	out := map[[common.AddressLength]byte]TokenRecord{}
	for a, r := range m.recs {
		if r.token != nil {
			out[a] = *r.token
		}
	}
	return out
}

// writeModel writes the whole model into s (one change per key).
func writeModel(t *testing.T, s *Store, m *refModel) {
	t.Helper()
	for a, sl := range m.slots {
		for k, v := range sl {
			if err := s.SetSlot(a, k, v); err != nil {
				t.Fatalf("SetSlot: %v", err)
			}
		}
	}
	for a, r := range m.recs {
		if err := s.SetNonce(a, r.nonce); err != nil {
			t.Fatalf("SetNonce: %v", err)
		}
		if err := s.SetCode(a, r.code); err != nil {
			t.Fatalf("SetCode: %v", err)
		}
		if err := s.SetToken(a, r.token); err != nil {
			t.Fatalf("SetToken: %v", err)
		}
	}
}

// checkStoreEqualsModel compares root, records, slots of the model's keys,
// HasState and Tokens.
func checkStoreEqualsModel(t *testing.T, s *Store, m *refModel, addrs [][common.AddressLength]byte, keys []common.Hash, ctx string) {
	t.Helper()
	got, err := s.EVMRoot()
	if err != nil {
		t.Fatalf("%s: EVMRoot: %v", ctx, err)
	}
	if want := m.root(); got != want {
		t.Fatalf("%s: EVMRoot %x, reference %x", ctx, got, want)
	}
	for _, a := range addrs {
		r, err := s.RecordOf(a)
		if err != nil {
			t.Fatalf("%s: RecordOf: %v", ctx, err)
		}
		mr := m.recs[a]
		if r.Nonce != mr.nonce || r.CodeHash != codeHashOf(mr.code) || tokenHashOf(r.Token) != tokenHashOf(mr.token) {
			t.Fatalf("%s: record of %x = %+v, model nonce %d code %x token %+v", ctx, a, r, mr.nonce, codeHashOf(mr.code), mr.token)
		}
		code, err := s.Code(a)
		if err != nil {
			t.Fatalf("%s: Code: %v", ctx, err)
		}
		if !bytes.Equal(code, mr.code) {
			t.Fatalf("%s: code of %x differs", ctx, a)
		}
		has, err := s.HasState(a)
		if err != nil {
			t.Fatalf("%s: HasState: %v", ctx, err)
		}
		if has != m.nonDefault(a) {
			t.Fatalf("%s: HasState(%x) = %v, model %v", ctx, a, has, m.nonDefault(a))
		}
		for _, k := range keys {
			v, err := s.Slot(a, k)
			if err != nil {
				t.Fatalf("%s: Slot: %v", ctx, err)
			}
			if v != m.slot(a, k) {
				t.Fatalf("%s: slot %x/%x = %x, model %x", ctx, a, k, v, m.slot(a, k))
			}
		}
	}
	toks, err := s.Tokens()
	if err != nil {
		t.Fatalf("%s: Tokens: %v", ctx, err)
	}
	want := m.tokens()
	if len(toks) != len(want) {
		t.Fatalf("%s: %d tokens, model %d", ctx, len(toks), len(want))
	}
	for a, tk := range want {
		g, ok := toks[a]
		if !ok || tokenHashOf(&g) != tokenHashOf(&tk) {
			t.Fatalf("%s: token of %x = %+v, model %+v", ctx, a, g, tk)
		}
	}
}

func mustRoot(t *testing.T, s *Store) common.Hash {
	t.Helper()
	r, err := s.EVMRoot()
	if err != nil {
		t.Fatalf("EVMRoot: %v", err)
	}
	return r
}

func mustPersist(t *testing.T, s *Store, h int64) {
	t.Helper()
	if err := s.Persist(h, nil, nil); err != nil {
		t.Fatalf("Persist(%d): %v", h, err)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// ---- T1 / T3 at the store level ----

// TestSlotSetZeroedReverted (Review Focus 1): a slot set and zeroed again,
// with or without a persist point between, leaves the root and the stored
// keys as if never touched; a slot written back to its base value costs no
// tree hash.
func TestSlotSetZeroedReverted(t *testing.T) {
	forEachBackend(t, func(t *testing.T, env *storeEnv) {
		a, other := tAddr(1), tAddr(2)
		s := mustOpen(t, env.b)
		must(t, s.SetSlot(other, tKey(1), tVal(1)))
		mustPersist(t, s, 0)
		r0 := mustRoot(t, s)
		base := dumpBackend(t, env.b, statePrefixes...)

		// No persist between: set then zero two slots.
		must(t, s.SetSlot(a, tKey(1), tVal(5)))
		must(t, s.SetSlot(a, tKey(2), tVal(6)))
		if mustRoot(t, s) == r0 {
			t.Fatal("setting slots did not change the root")
		}
		must(t, s.SetSlot(a, tKey(1), common.Hash{}))
		must(t, s.SetSlot(a, tKey(2), common.Hash{}))
		if got := mustRoot(t, s); got != r0 {
			t.Fatalf("set then zeroed: root %x, want %x", got, r0)
		}
		mustPersist(t, s, 1)
		requireSameDump(t, base, dumpBackend(t, env.b, statePrefixes...), "set then zeroed without persist")

		// A persist point between: the journal holds the old values.
		must(t, s.SetSlot(a, tKey(1), tVal(5)))
		must(t, s.SetSlot(a, tKey(2), tVal(6)))
		mustPersist(t, s, 2)
		d := dumpBackend(t, env.b, statePrefixes...)
		if keysWithPrefix(d, append(common.EVMSlotDBPrefix[:], a[:]...)) != 2 ||
			keysWithPrefix(d, append(common.EVMStorageNodeDBPrefix[:], a[:]...)) != 1 ||
			keysWithPrefix(d, append(common.EVMRecordDBPrefix[:], a[:]...)) != 1 {
			t.Fatal("persisted slots: want 2 ES keys, the root node and a record")
		}
		rec2, _, err := s.readJournal(2)
		must(t, err)
		if len(rec2.slots) != 2 || rec2.slots[0].old != (common.Hash{}) || rec2.slots[1].old != (common.Hash{}) {
			t.Fatalf("journal of 2: %+v, want two slots that were absent", rec2.slots)
		}
		must(t, s.SetSlot(a, tKey(1), common.Hash{}))
		must(t, s.SetSlot(a, tKey(2), common.Hash{}))
		mustPersist(t, s, 3)
		if got := mustRoot(t, s); got != r0 {
			t.Fatalf("zeroed across a persist point: root %x, want %x", got, r0)
		}
		requireSameDump(t, base, dumpBackend(t, env.b, statePrefixes...), "zeroed across a persist point")
		rec3, _, err := s.readJournal(3)
		must(t, err)
		olds := map[common.Hash]common.Hash{}
		for _, e := range rec3.slots {
			olds[e.key] = e.old
		}
		if olds[tKey(1)] != tVal(5) || olds[tKey(2)] != tVal(6) || len(olds) != 2 {
			t.Fatalf("journal of 3 holds %v, want the old values 5 and 6", olds)
		}

		// Written back to its base value: no tree hash at all.
		must(t, s.SetSlot(other, tKey(1), tVal(9)))
		must(t, s.SetSlot(other, tKey(1), tVal(1)))
		ResetTreeHashCount()
		if got := mustRoot(t, s); got != r0 {
			t.Fatalf("written back: root %x, want %x", got, r0)
		}
		if n := TreeHashCount(); n != 0 {
			t.Fatalf("a slot written back to its base value cost %d tree hashes", n)
		}
	})
}

// TestZeroAbsentOneRoot (T3): never written, written then zeroed, and
// deleted after a persist point are one state: one root, one set of bytes.
func TestZeroAbsentOneRoot(t *testing.T) {
	forEachBackend(t, func(t *testing.T, outer *storeEnv) {
		a, b := tAddr(1), tAddr(2)
		build := func(variant int) (common.Hash, map[string][]byte) {
			env := freshEnv(t, outer)
			s := mustOpen(t, env.b)
			must(t, s.SetSlot(b, tKey(3), tVal(3)))
			must(t, s.SetNonce(b, 4))
			must(t, s.SetSlot(a, tKey(1), tVal(1)))
			switch variant {
			case 1: // written then zeroed
				must(t, s.SetSlot(a, tKey(2), tVal(2)))
				must(t, s.SetSlot(a, tKey(2), common.Hash{}))
			case 2: // deleted after a persist point
				must(t, s.SetSlot(a, tKey(2), tVal(2)))
				mustPersist(t, s, 0)
				must(t, s.SetSlot(a, tKey(2), common.Hash{}))
			case 3: // zero written to a slot that never existed
				must(t, s.SetSlot(a, tKey(2), common.Hash{}))
			}
			mustPersist(t, s, 1)
			return mustRoot(t, s), dumpBackend(t, env.b, statePrefixes...)
		}
		r0, d0 := build(0)
		for v := 1; v <= 3; v++ {
			r, d := build(v)
			if r != r0 {
				t.Fatalf("variant %d: root %x, want %x", v, r, r0)
			}
			requireSameDump(t, d0, d, fmt.Sprintf("variant %d", v))
		}
	})
}

// TestDefaultRecordHasNoKey: a record back at the default leaves no ER key
// and no contract-tree node; HasState is false.
func TestDefaultRecordHasNoKey(t *testing.T) {
	forEachBackend(t, func(t *testing.T, env *storeEnv) {
		a, b := tAddr(1), tAddr(2)
		s := mustOpen(t, env.b)
		must(t, s.SetNonce(a, 1))
		must(t, s.SetNonce(b, 1))
		mustPersist(t, s, 0)
		d := dumpBackend(t, env.b, statePrefixes...)
		if keysWithPrefix(d, common.EVMRecordDBPrefix[:]) != 2 || keysWithPrefix(d, common.EVMContractNodeDBPrefix[:]) == 0 {
			t.Fatal("two records: want two ER keys and contract-tree nodes")
		}
		must(t, s.SetNonce(a, 0))
		mustPersist(t, s, 1)
		d = dumpBackend(t, env.b, statePrefixes...)
		if keysWithPrefix(d, append(common.EVMRecordDBPrefix[:], a[:]...)) != 0 {
			t.Fatal("a default record kept its ER key")
		}
		if keysWithPrefix(d, common.EVMContractNodeDBPrefix[:]) != 0 {
			t.Fatal("a one-leaf contract tree kept a node key")
		}
		has, err := s.HasState(a)
		must(t, err)
		if has {
			t.Fatal("HasState true for a default record")
		}
		must(t, s.SetNonce(b, 0))
		// Storage alone is state: a slot makes the record non-default, its
		// removal makes it default again.
		must(t, s.SetSlot(a, tKey(1), tVal(1)))
		if has, _ := s.HasState(a); !has {
			t.Fatal("HasState false for an address with a slot")
		}
		mustPersist(t, s, 2)
		if has, _ := mustOpen(t, env.b).HasState(a); !has {
			t.Fatal("HasState false for a persisted slot")
		}
		must(t, s.SetSlot(a, tKey(1), common.Hash{}))
		if has, _ := s.HasState(a); has {
			t.Fatal("HasState true after the only slot was zeroed")
		}
		mustPersist(t, s, 3)
		if d := dumpBackend(t, env.b, statePrefixes...); len(d) != 0 {
			t.Fatalf("an all-default state left %d keys", len(d))
		}
		if mustRoot(t, s) != EmptyRoot {
			t.Fatal("an all-default state has a non-empty root")
		}
	})
}

// TestCodeContentAddressed: one EC key per code; EC exists iff a record
// names its hash.
func TestCodeContentAddressed(t *testing.T) {
	forEachBackend(t, func(t *testing.T, env *storeEnv) {
		a, b, c := tAddr(1), tAddr(2), tAddr(3)
		code := []byte{0x60, 0x00, 0x60, 0x00, 0xf3}
		other := []byte{0x60, 0x01}
		s := mustOpen(t, env.b)
		must(t, s.SetNonce(a, 1))
		must(t, s.SetCode(a, code))
		must(t, s.SetNonce(b, 1))
		must(t, s.SetCode(b, code))
		// c: code set then reverted within the interval -> no EC key.
		must(t, s.SetCode(c, other))
		must(t, s.SetCode(c, nil))
		mustPersist(t, s, 0)
		d := dumpBackend(t, env.b, common.EVMCodeDBPrefix)
		if len(d) != 1 {
			t.Fatalf("%d EC keys, want 1", len(d))
		}
		if v := d[string(append(common.EVMCodeDBPrefix[:], codeHashOf(code).Bytes()...))]; !bytes.Equal(v, code) {
			t.Fatal("EC key is not codeHash -> code")
		}
		// A discarded code leaves nothing.
		must(t, s.SetCode(c, other))
		s.Discard()
		mustPersist(t, s, 1)
		if len(dumpBackend(t, env.b, common.EVMCodeDBPrefix)) != 1 {
			t.Fatal("a discarded code reached the database")
		}
		// Code reads back from a fresh store.
		got, err := mustOpen(t, env.b).Code(b)
		must(t, err)
		if !bytes.Equal(got, code) {
			t.Fatal("Code of b differs after reopening")
		}
		// Persisted code is never replaced.
		if err := s.SetCode(a, other); err == nil {
			t.Fatal("replacing persisted code was accepted")
		}
		if err := s.SetCode(a, nil); err == nil {
			t.Fatal("clearing persisted code was accepted")
		}
		must(t, s.SetCode(a, code)) // the same code is no change
		// Empty code is the zero code hash.
		r, err := s.RecordOf(c)
		must(t, err)
		if r.CodeHash != (common.Hash{}) {
			t.Fatal("never-set code has a non-zero hash")
		}
	})
}

// TestTokenRecord: the token record is stored, indexed in ET, read back
// byte-exact and committed with its registration height.
func TestTokenRecord(t *testing.T) {
	forEachBackend(t, func(t *testing.T, env *storeEnv) {
		a := tAddr(1)
		tok := &TokenRecord{RegHeight: 7, Decimals: 18, Name: []byte{0xff, 0xfe, 'x'}, Symbol: []byte{'T', 0x80}}
		s := mustOpen(t, env.b)
		must(t, s.SetNonce(a, 1))
		must(t, s.SetToken(a, tok))
		tok.Name[0] = 'z' // the store keeps its own copy
		want := TokenRecord{RegHeight: 7, Decimals: 18, Name: []byte{0xff, 0xfe, 'x'}, Symbol: []byte{'T', 0x80}}
		checkTokens := func(s *Store, ctx string) {
			toks, err := s.Tokens()
			must(t, err)
			g, ok := toks[a]
			if len(toks) != 1 || !ok || g.RegHeight != 7 || g.Decimals != 18 || !bytes.Equal(g.Name, want.Name) || !bytes.Equal(g.Symbol, want.Symbol) {
				t.Fatalf("%s: Tokens() = %+v", ctx, toks)
			}
		}
		checkTokens(s, "overlay")
		mustPersist(t, s, 0)
		checkTokens(mustOpen(t, env.b), "reopened")
		d := dumpBackend(t, env.b, common.EVMTokenIndexDBPrefix)
		if v, ok := d[string(append(common.EVMTokenIndexDBPrefix[:], a[:]...))]; !ok || len(v) != 1 || len(d) != 1 {
			t.Fatal("want exactly one ET key, one byte, for the token")
		}
		wantRoot := ReferenceRoot(ContractTreeTags, map[common.Hash]common.Hash{
			PathOf(a[:]): RecordHash(1, common.Hash{}, EmptyRoot, TokenHash(7, 18, want.Name, want.Symbol)),
		})
		if got := mustRoot(t, s); got != wantRoot {
			t.Fatalf("root %x, reference %x", got, wantRoot)
		}
		// C4: the registration height is committed.
		moved := cloneToken(want)
		moved.RegHeight = 8
		must(t, s.SetToken(a, &moved))
		if mustRoot(t, s) == wantRoot {
			t.Fatal("changing RegHeight left the root unchanged")
		}
		// Clearing the token removes it from Tokens and, persisted, ET.
		must(t, s.SetToken(a, nil))
		if toks, _ := s.Tokens(); len(toks) != 0 {
			t.Fatal("a cleared token is still listed")
		}
		mustPersist(t, s, 1)
		if len(dumpBackend(t, env.b, common.EVMTokenIndexDBPrefix)) != 0 {
			t.Fatal("a cleared token kept its ET key")
		}
	})
}

// TestStoredBytesAreAFunctionOfState: two histories with one final state
// store the same bytes under every state prefix.
func TestStoredBytesAreAFunctionOfState(t *testing.T) {
	forEachBackend(t, func(t *testing.T, env *storeEnv) {
		code := []byte{0x60, 0x2a}
		tok := &TokenRecord{RegHeight: 3, Decimals: 6, Name: []byte("Name"), Symbol: []byte("SYM")}

		// History 1: many small persist points, overwrites, discards.
		s := mustOpen(t, env.b)
		for i := 0; i < 30; i++ {
			must(t, s.SetSlot(tAddr(1), tKey(i), tVal(i+1)))
		}
		mustPersist(t, s, 0)
		must(t, s.SetSlot(tAddr(2), tKey(1), tVal(9)))
		s.Discard()
		for i := 0; i < 30; i += 2 {
			must(t, s.SetSlot(tAddr(1), tKey(i), common.Hash{}))
		}
		must(t, s.SetNonce(tAddr(3), 1))
		must(t, s.SetCode(tAddr(3), code))
		mustPersist(t, s, 1)
		must(t, s.SetSlot(tAddr(1), tKey(1), tVal(500)))
		must(t, s.SetToken(tAddr(3), tok))
		must(t, s.SetSlot(tAddr(4), tKey(4), tVal(4)))
		mustPersist(t, s, 2)
		must(t, s.SetSlot(tAddr(4), tKey(4), common.Hash{}))
		must(t, s.SetSlot(tAddr(1), tKey(1), tVal(2)))
		mustPersist(t, s, 3)
		d1 := dumpBackend(t, env.b, statePrefixes...)
		r1 := mustRoot(t, s)

		// History 2: the final state in one persist point, in another order.
		env2 := freshEnv(t, env)
		s2 := mustOpen(t, env2.b)
		must(t, s2.SetToken(tAddr(3), tok))
		must(t, s2.SetCode(tAddr(3), code))
		must(t, s2.SetNonce(tAddr(3), 1))
		for i := 29; i >= 0; i-- {
			if i%2 == 1 {
				must(t, s2.SetSlot(tAddr(1), tKey(i), tVal(i+1)))
			}
		}
		mustPersist(t, s2, 0)
		if r := mustRoot(t, s2); r != r1 {
			t.Fatalf("roots differ: %x vs %x", r, r1)
		}
		requireSameDump(t, d1, dumpBackend(t, env2.b, statePrefixes...), "two histories")
	})
}

// faultyBackend fails the n-th GetOptional of a key under prefix (counting
// from 1; 0: never) and every KeysAfter while failKeys is set.
type faultyBackend struct {
	Backend
	prefix   []byte
	n, seen  int
	failKeys bool
}

func (f *faultyBackend) GetOptional(key []byte) ([]byte, bool, error) {
	if f.n > 0 && bytes.HasPrefix(key, f.prefix) {
		f.seen++
		if f.seen == f.n {
			return nil, false, fmt.Errorf("injected read fault at %x", key)
		}
	}
	return f.Backend.GetOptional(key)
}

func (f *faultyBackend) KeysAfter(prefix, after []byte, limit int) ([][]byte, error) {
	if f.failKeys {
		return nil, fmt.Errorf("injected listing fault")
	}
	return f.Backend.KeysAfter(prefix, after, limit)
}

// TestEVMRootRecoversFromReadFault: a read fault at any node read inside a
// tree update is returned, and afterwards (the fault gone) the root and the
// persisted bytes are those of a store that never failed - the failed
// tree's whole node buffer was dropped, not only its root.
func TestEVMRootRecoversFromReadFault(t *testing.T) {
	forEachBackend(t, func(t *testing.T, env *storeEnv) {
		m := newRefModel()
		for i := 0; i < 64; i++ {
			m.setSlot(tAddr(1), tKey(i), tVal(i+1))
		}
		for i := 2; i < 40; i++ {
			m.recs[tAddr(i)] = modelRec{nonce: uint64(i)}
		}
		base := mustOpen(t, env.b)
		writeModel(t, base, m)
		mustPersist(t, base, 0)
		baseDump := dumpBackend(t, env.b, allStorePrefixes...)
		change := func(s *Store, m *refModel) {
			for i := 0; i < 64; i += 3 { // deletes collapse subtrees
				must(t, s.SetSlot(tAddr(1), tKey(i), common.Hash{}))
				m.setSlot(tAddr(1), tKey(i), common.Hash{})
			}
			for i := 1; i < 64; i += 7 {
				must(t, s.SetSlot(tAddr(1), tKey(i), tVal(900+i)))
				m.setSlot(tAddr(1), tKey(i), tVal(900+i))
			}
			for i := 2; i < 40; i += 3 {
				must(t, s.SetNonce(tAddr(i), 0))
				r := m.recs[tAddr(i)]
				r.nonce = 0
				m.recs[tAddr(i)] = r
			}
		}
		want := m.clone()
		change(mustOpen(t, NewMemBackend()), want) // the model only
		wantRoot := want.root()

		for _, prefix := range [][2]byte{common.EVMStorageNodeDBPrefix, common.EVMContractNodeDBPrefix} {
			for n := 1; ; n++ {
				fb := &faultyBackend{Backend: env.b, prefix: prefix[:]}
				s := mustOpen(t, fb)
				mm := m.clone()
				change(s, mm)
				fb.n = n
				_, err := s.EVMRoot()
				faulted := fb.seen >= n
				fb.n = 0
				if faulted && err == nil {
					t.Fatalf("%s read %d: the fault was swallowed", prefix[:], n)
				}
				if got := mustRoot(t, s); got != wantRoot {
					t.Fatalf("%s read %d: root after the fault %x, want %x", prefix[:], n, got, wantRoot)
				}
				if !faulted {
					break
				}
				s.Discard()
				requireSameDump(t, baseDump, dumpBackend(t, env.b, allStorePrefixes...), "a faulted root wrote")
			}
		}
		// Persist after a fault stores what a clean run stores.
		fb := &faultyBackend{Backend: env.b, prefix: common.EVMStorageNodeDBPrefix[:], n: 3}
		s := mustOpen(t, fb)
		change(s, m.clone())
		if _, err := s.EVMRoot(); err == nil {
			t.Fatal("no fault at the third node read")
		}
		fb.n = 0
		mustPersist(t, s, 1)
		clean := newMemEnv(t)
		cs := mustOpen(t, clean.b)
		writeModel(t, cs, want)
		mustPersist(t, cs, 0)
		requireSameDump(t, dumpBackend(t, clean.b, statePrefixes...), dumpBackend(t, env.b, statePrefixes...), "persist after a fault")

		// Listing faults are returned too.
		fb = &faultyBackend{Backend: env.b, failKeys: true}
		s = mustOpen(t, fb)
		must(t, s.SetSlot(tAddr(1), tKey(1), common.Hash{}))
		if _, err := s.HasState(tAddr(1)); err == nil {
			t.Fatal("HasState swallowed a listing fault")
		}
		if _, err := s.Tokens(); err == nil {
			t.Fatal("Tokens swallowed a listing fault")
		}
		if err := s.CanRewind(0); err == nil {
			t.Fatal("CanRewind swallowed a listing fault")
		}
	})
}

// TestCorruptionIsAnError: a key the structure says must exist, or a value
// that does not decode, is an error naming the key - never "empty".
func TestCorruptionIsAnError(t *testing.T) {
	forEachBackend(t, func(t *testing.T, env *storeEnv) {
		a := tAddr(1)
		code := []byte{0x60, 0x01}
		ch := codeHashOf(code)
		type tc struct {
			name  string
			puts  []KV
			dels  [][]byte
			check func(s *Store) error
		}
		cases := []tc{
			{"missing code", nil, [][]byte{codeKey(ch)}, func(s *Store) error { _, err := s.Code(a); return err }},
			{"zero slot value", []KV{{slotKey(a, tKey(1)), make([]byte, 32)}}, nil, func(s *Store) error { _, err := s.Slot(a, tKey(1)); return err }},
			{"short slot value", []KV{{slotKey(a, tKey(1)), []byte{1}}}, nil, func(s *Store) error { _, err := s.Slot(a, tKey(1)); return err }},
			{"bad record", []KV{{recordKey(a), []byte{1, 2, 3}}}, nil, func(s *Store) error { _, err := s.RecordOf(a); return err }},
			{"default record stored", []KV{{recordKey(a), encodeRecord(recFields{}, Ref{})}}, nil, func(s *Store) error { _, err := s.RecordOf(a); return err }},
			{"missing storage node", nil, [][]byte{storageNodeKey(a, string(NodeKeySuffix(0, common.Hash{})))}, func(s *Store) error {
				if err := s.SetSlot(a, tKey(1), tVal(99)); err != nil {
					return err
				}
				_, err := s.EVMRoot()
				return err
			}},
			{"bad storage node", []KV{{storageNodeKey(a, string(NodeKeySuffix(0, common.Hash{}))), []byte{9}}}, nil, func(s *Store) error {
				if err := s.SetSlot(a, tKey(1), tVal(99)); err != nil {
					return err
				}
				_, err := s.EVMRoot()
				return err
			}},
			{"token index without token", []KV{{tokenKey(tAddr(2)), []byte{1}}}, nil, func(s *Store) error { _, err := s.Tokens(); return err }},
		}
		for _, c := range cases {
			env2 := freshEnv(t, env)
			s := mustOpen(t, env2.b)
			for i := 0; i < 8; i++ {
				must(t, s.SetSlot(a, tKey(i), tVal(i+1)))
			}
			must(t, s.SetNonce(a, 1))
			must(t, s.SetCode(a, code))
			must(t, s.SetNonce(tAddr(2), 1))
			mustPersist(t, s, 0)
			if err := env2.b.Write("test-tamper", c.puts, c.dels); err != nil {
				t.Fatal(err)
			}
			if err := c.check(mustOpen(t, env2.b)); err == nil {
				t.Fatalf("%s: no error", c.name)
			}
		}
	})
}

// TestSetCodeRefusalDependsOnPersistCadence documents (review Important 2)
// that SetCode's refusal is keyed on PERSISTED code: clearing code set
// earlier is refused after a persist point between, and accepted when both
// happen within one persist interval (a sync batch). It is therefore a
// caller-bug guard, never a block verdict; the caller decides EIP-6780
// removal from the current state.
func TestSetCodeRefusalDependsOnPersistCadence(t *testing.T) {
	forEachBackend(t, func(t *testing.T, env *storeEnv) {
		perBlock := mustOpen(t, env.b)
		perBatch := mustOpen(t, freshEnv(t, env).b)
		for _, s := range []*Store{perBlock, perBatch} {
			must(t, s.SetCode(tAddr(1), []byte{1}))
			must(t, s.SetNonce(tAddr(1), 1))
		}
		mustPersist(t, perBlock, 0)
		if err := perBlock.SetCode(tAddr(1), nil); err == nil {
			t.Fatal("clearing persisted code was accepted")
		}
		if err := perBatch.SetCode(tAddr(1), nil); err != nil {
			t.Fatalf("clearing code set in the same persist interval: %v", err)
		}
	})
}

// TestDropCleanReads (review Important 3): reads grow the overlay;
// DropCleanReads returns it to what the pending changes need, without
// changing any read, the root or the next persist's batch. Tokens() does
// not grow it at all.
func TestDropCleanReads(t *testing.T) {
	forEachBackend(t, func(t *testing.T, outer *storeEnv) {
		code := []byte{0x60, 0x0c}
		baseState := func(s *Store) {
			for i := 0; i < 40; i++ {
				must(t, s.SetSlot(tAddr(1), tKey(i), tVal(i+1)))
			}
			for i := 2; i < 20; i++ {
				must(t, s.SetNonce(tAddr(i), 1))
				must(t, s.SetCode(tAddr(i), code))
			}
			must(t, s.SetToken(tAddr(3), &TokenRecord{RegHeight: 1, Decimals: 2, Name: []byte("N"), Symbol: []byte("S")}))
			mustPersist(t, s, 0)
		}
		pending := func(s *Store, rootBetween bool) {
			must(t, s.SetSlot(tAddr(1), tKey(1), tVal(500)))
			must(t, s.SetSlot(tAddr(1), tKey(2), common.Hash{}))
			must(t, s.SetSlot(tAddr(1), tKey(3), tVal(7)))
			if rootBetween { // the tree now holds 7: the entry is not clean
				mustRoot(t, s)
			}
			must(t, s.SetSlot(tAddr(1), tKey(3), tVal(4))) // written back
			must(t, s.SetNonce(tAddr(5), 9))
			must(t, s.SetNonce(tAddr(30), 1))
			must(t, s.SetCode(tAddr(30), []byte{0x60, 0x30}))
			must(t, s.SetToken(tAddr(4), &TokenRecord{RegHeight: 2, Decimals: 3, Name: []byte("M"), Symbol: []byte("T")}))
		}
		reads := func(s *Store) {
			for i := 0; i < 300; i++ {
				_, err := s.Slot(tAddr(1), tKey(i))
				must(t, err)
				_, err = s.RecordOf(tAddr(i))
				must(t, err)
				_, err = s.Code(tAddr(i % 20))
				must(t, err)
				_, err = s.HasState(tAddr(i))
				must(t, err)
			}
		}
		type run struct {
			env   *storeEnv
			s     *Store
			batch recordedWrite
			root  common.Hash
			stats StoreStats
		}
		do := func(withReads, drop, rootBetween bool) run {
			env := freshEnv(t, outer)
			s := mustOpen(t, env.b)
			baseState(s)
			rb := &recordingBackend{Backend: env.b}
			s = mustOpen(t, rb)
			pending(s, rootBetween)
			if withReads {
				reads(s)
			}
			if drop {
				must(t, s.DropCleanReads())
			}
			st := s.Stats()
			// Tokens() leaves the overlay as it is.
			toks, err := s.Tokens()
			must(t, err)
			if len(toks) != 2 || s.Stats() != st {
				t.Fatalf("Tokens: %d tokens, stats %+v -> %+v", len(toks), st, s.Stats())
			}
			for i := 0; i < 40; i++ { // reads unchanged
				v, err := s.Slot(tAddr(1), tKey(i))
				must(t, err)
				want := tVal(i + 1)
				switch i {
				case 1:
					want = tVal(500)
				case 2:
					want = common.Hash{}
				}
				if v != want {
					t.Fatalf("slot %d = %x after DropCleanReads", i, v)
				}
			}
			if drop {
				must(t, s.DropCleanReads())
				st = s.Stats()
			}
			r := mustRoot(t, s)
			mustPersist(t, s, 1)
			return run{env: env, s: s, batch: rb.writes[0], root: r, stats: st}
		}
		for _, rootBetween := range []bool{false, true} {
			ref := do(false, false, rootBetween)
			noDrop := do(true, false, rootBetween)
			dropped := do(true, true, rootBetween)
			onlyPending := do(false, true, rootBetween)
			for name, r := range map[string]run{"reads": noDrop, "reads+drop": dropped, "drop": onlyPending} {
				if r.root != ref.root {
					t.Fatalf("%s: root differs", name)
				}
				if !reflect.DeepEqual(r.batch, ref.batch) {
					t.Fatalf("%s (root between %v): the persist batch differs", name, rootBetween)
				}
			}
			if dropped.stats != onlyPending.stats {
				t.Fatalf("after reads and DropCleanReads %+v, pending changes alone need %+v", dropped.stats, onlyPending.stats)
			}
			if noDrop.stats.Slots <= dropped.stats.Slots || noDrop.stats.Addresses <= dropped.stats.Addresses || noDrop.stats.Codes <= dropped.stats.Codes {
				t.Fatalf("reads did not grow the overlay: %+v vs %+v", noDrop.stats, dropped.stats)
			}
		}
	})
}
