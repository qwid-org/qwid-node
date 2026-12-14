package stateDB

import (
	"encoding/binary"
	"fmt"
	"math/rand"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// opDriver applies a stream of random operations to a store and to the
// naive model, checking after every step (T1 at the store level). The ops
// are: set / overwrite / zero a slot, set a nonce, set code, set or clear a
// token, Discard, Persist, and a transaction-journal stand-in: a mark, and a
// revert that writes back the previous values in reverse order.
type opDriver struct {
	t         *testing.T
	s         *Store
	m         *refModel // current state
	committed *refModel // state at the last persist point
	height    int64
	undo      []func() // writes back the previous value of each op since the oldest mark
	marks     []int
	addrs     [][common.AddressLength]byte
	keys      []common.Hash
	codes     [][]byte
	ctx       string
}

func newOpDriver(t *testing.T, b Backend, ctx string) *opDriver {
	d := &opDriver{t: t, s: mustOpen(t, b), m: newRefModel(), committed: newRefModel(), height: -1, ctx: ctx}
	for i := 0; i < 5; i++ {
		d.addrs = append(d.addrs, tAddr(i+1))
	}
	for i := 0; i < 8; i++ {
		d.keys = append(d.keys, tKey(i))
	}
	d.codes = [][]byte{nil, {0x60, 0x01}, {0x60, 0x02, 0x60}, {0xfe}}
	return d
}

func (d *opDriver) fail(format string, args ...any) {
	d.t.Helper()
	d.t.Fatalf("%s: %s", d.ctx, fmt.Sprintf(format, args...))
}

// step applies op number op with parameters from r.
func (d *opDriver) step(op, p1, p2, p3 int) {
	d.t.Helper()
	a := d.addrs[p1%len(d.addrs)]
	switch op % 10 {
	case 0, 1, 2: // set / overwrite / zero a slot
		k := d.keys[p2%len(d.keys)]
		v := tVal(p3 % 6) // 0 one time in six
		prev := d.m.slot(a, k)
		if err := d.s.SetSlot(a, k, v); err != nil {
			d.fail("SetSlot: %v", err)
		}
		d.m.setSlot(a, k, v)
		d.undo = append(d.undo, func() {
			if err := d.s.SetSlot(a, k, prev); err != nil {
				d.fail("revert SetSlot: %v", err)
			}
			d.m.setSlot(a, k, prev)
		})
	case 3: // nonce
		n := uint64(p2 % 3)
		r := d.m.recs[a]
		prev := r.nonce
		if err := d.s.SetNonce(a, n); err != nil {
			d.fail("SetNonce: %v", err)
		}
		r.nonce = n
		d.m.recs[a] = r
		d.undo = append(d.undo, func() {
			if err := d.s.SetNonce(a, prev); err != nil {
				d.fail("revert SetNonce: %v", err)
			}
			r := d.m.recs[a]
			r.nonce = prev
			d.m.recs[a] = r
		})
	case 4: // code
		code := d.codes[p2%len(d.codes)]
		r := d.m.recs[a]
		prev := r.code
		err := d.s.SetCode(a, code)
		base := d.committed.recs[a].code
		if len(base) != 0 && codeHashOf(base) != codeHashOf(code) {
			if err == nil {
				d.fail("SetCode replaced persisted code")
			}
			return
		}
		if err != nil {
			d.fail("SetCode: %v", err)
		}
		r.code = code
		d.m.recs[a] = r
		d.undo = append(d.undo, func() {
			if err := d.s.SetCode(a, prev); err != nil {
				d.fail("revert SetCode: %v", err)
			}
			r := d.m.recs[a]
			r.code = prev
			d.m.recs[a] = r
		})
	case 5: // token
		var tok *TokenRecord
		if p2%3 != 0 {
			tok = &TokenRecord{RegHeight: int64(p3 % 4), Decimals: uint8(p2 % 19), Name: []byte{byte(p3), 0xff}, Symbol: []byte{byte(p2)}}
		}
		r := d.m.recs[a]
		prev := r.token
		if err := d.s.SetToken(a, tok); err != nil {
			d.fail("SetToken: %v", err)
		}
		r.token = tok
		d.m.recs[a] = r
		d.undo = append(d.undo, func() {
			if err := d.s.SetToken(a, prev); err != nil {
				d.fail("revert SetToken: %v", err)
			}
			r := d.m.recs[a]
			r.token = prev
			d.m.recs[a] = r
		})
	case 6: // mark
		d.marks = append(d.marks, len(d.undo))
	case 7: // revert to the last mark
		if len(d.marks) == 0 {
			return
		}
		mark := d.marks[len(d.marks)-1]
		d.marks = d.marks[:len(d.marks)-1]
		for i := len(d.undo) - 1; i >= mark; i-- {
			d.undo[i]()
		}
		d.undo = d.undo[:mark]
	case 8: // discard
		if p2%4 != 0 {
			return
		}
		d.s.Discard()
		d.m = d.committed.clone()
		d.undo, d.marks = nil, nil
	case 9: // persist
		d.height += 1 + int64(p2%3)
		if err := d.s.Persist(d.height, nil, nil); err != nil {
			d.fail("Persist(%d): %v", d.height, err)
		}
		d.committed = d.m.clone()
		d.undo, d.marks = nil, nil
	}
}

func (d *opDriver) check(i int) {
	d.t.Helper()
	checkStoreEqualsModel(d.t, d.s, d.m, d.addrs, d.keys, fmt.Sprintf("%s step %d", d.ctx, i))
}

// TestEVMRootMatchesReference (T1): random operation sequences, root and
// reads equal to the naive model after every step; at the end the stored
// bytes equal those of a store built from the final state in one persist.
func TestEVMRootMatchesReference(t *testing.T) {
	forEachBackend(t, func(t *testing.T, env *storeEnv) {
		seeds := []int64{1, 2, 3, 42, 20261206}
		for si, seed := range seeds {
			e := env
			if si > 0 { // a fresh backend per seed
				e = freshEnv(t, env)
			}
			r := rand.New(rand.NewSource(seed))
			d := newOpDriver(t, e.b, fmt.Sprintf("seed %d (%s)", seed, env.name))
			steps := 400
			if env.name == "rocksdb" {
				steps = 150
			}
			for i := 0; i < steps; i++ {
				d.step(r.Intn(10), r.Intn(1000), r.Intn(1000), r.Intn(1000))
				d.check(i)
			}
			d.step(9, 0, 0, 0)
			got := dumpBackend(t, e.b, statePrefixes...)
			fresh := newMemEnv(t)
			fs := mustOpen(t, fresh.b)
			writeModel(t, fs, d.m)
			mustPersist(t, fs, 0)
			requireSameDump(t, dumpBackend(t, fresh.b, statePrefixes...), got, d.ctx+": final bytes against a one-persist build")
		}
	})
}

// FuzzStoreAgainstReference is TestEVMRootMatchesReference driven by the
// fuzzer (memory backend): every 4 bytes are one operation.
func FuzzStoreAgainstReference(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3, 9, 0, 0, 0, 2, 1, 2, 0})
	f.Add([]byte{4, 1, 1, 0, 3, 1, 1, 0, 9, 0, 0, 0, 7, 0, 0, 0, 6, 0, 0, 0, 0, 2, 3, 4, 7, 0, 0, 0})
	f.Add([]byte{5, 2, 1, 1, 0, 2, 2, 2, 8, 0, 0, 0, 9, 1, 0, 0, 5, 2, 0, 0, 9, 0, 0, 0})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 4*300 {
			data = data[:4*300]
		}
		d := newOpDriver(t, NewMemBackend(), fmt.Sprintf("fuzz input %x", data))
		for i := 0; i+4 <= len(data); i += 4 {
			d.step(int(data[i]), int(data[i+1]), int(data[i+2]), int(binary.BigEndian.Uint16([]byte{0, data[i+3]})))
			d.check(i / 4)
		}
	})
}

// FuzzStoreDecoders: no stored value, however malformed, makes a decoder
// panic; what decodes re-encodes to the same bytes (one encoding per value).
func FuzzStoreDecoders(f *testing.F) {
	f.Add(encodeRecord(recFields{nonce: 1, token: &TokenRecord{Name: []byte("n"), Symbol: []byte("s")}}, Ref{}))
	f.Add(encodeMeta(storeMeta{height: 3, floor: -1}))
	f.Add(encodeJournal(journalRecord{prevHeight: -1, slots: []journalSlot{{}}, records: []journalRec{{old: recFields{nonce: 2}}}, created: []common.Hash{{1}}}))
	f.Add(encodeNode(Ref{Kind: RefInner}, Ref{}))
	f.Fuzz(func(t *testing.T, b []byte) {
		if fl, st, err := decodeRecord(b); err == nil {
			if got := encodeRecord(fl, st); string(got) != string(b) {
				t.Fatalf("record %x re-encodes to %x", b, got)
			}
		}
		if m, err := decodeMeta(b); err == nil {
			if got := encodeMeta(m); string(got) != string(b) {
				t.Fatalf("meta %x re-encodes to %x", b, got)
			}
		}
		if j, err := decodeJournal(b); err == nil {
			if got := encodeJournal(j); string(got) != string(b) {
				t.Fatalf("journal %x re-encodes to %x", b, got)
			}
		}
		if l, r, err := decodeNode(b); err == nil {
			if got := encodeNode(l, r); string(got) != string(b) {
				t.Fatalf("node %x re-encodes to %x", b, got)
			}
		}
	})
}
