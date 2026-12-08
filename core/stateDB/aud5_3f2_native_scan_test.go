package stateDB

// Stage 3F Task 2, ruling R13 (a): Scan reads the overlay through a sorted
// index. The index must hold exactly the overlay's keys under every
// operation - Put, Delete, write-back to the base, Discard, the persist
// fold, a prepared and a committed rewind - and Scan must answer what the
// Task 1 merge (kept here as the oracle) answers.

import (
	"bytes"
	"fmt"
	"sort"
	"testing"
)

// naiveScanForTest is Task 1's Scan: the whole overlay map walked and
// sorted per call, merged page by page with the backend. The oracle.
func (n *NativeSpace) naiveScanForTest(typ byte, prefix, after []byte, limit int) (keys, values [][]byte, err error) {
	if limit <= 0 {
		return nil, nil, nil
	}
	type ovRec struct{ key, cur []byte }
	var ov []ovRec
	n.mu.RLock()
	for k, e := range n.entries {
		if k[0] != typ {
			continue
		}
		rel := []byte(k[1:])
		if bytes.HasPrefix(rel, prefix) && (len(after) == 0 || bytes.Compare(rel, after) > 0) {
			ov = append(ov, ovRec{rel, copyValue(e.cur)})
		}
	}
	n.mu.RUnlock()
	sort.Slice(ov, func(i, j int) bool { return bytes.Compare(ov[i].key, ov[j].key) < 0 })
	full := prefixed([2]byte{'N', 'V'}, []byte{typ}, prefix)
	strip := 3
	page := limit
	if page > nativeScanPage {
		page = nativeScanPage
	}
	cursor, hasCursor := after, len(after) > 0
	oi := 0
	for len(keys) < limit {
		var bAfter []byte
		if hasCursor && bytes.Compare(cursor, prefix) >= 0 {
			bAfter = prefixed([2]byte{'N', 'V'}, []byte{typ}, cursor)
		}
		listed, err := n.b.KeysAfter(full, bAfter, page)
		if err != nil {
			return nil, nil, err
		}
		exhausted := len(listed) < page
		bk := make([][]byte, len(listed))
		for i, k := range listed {
			bk[i] = k[strip:]
		}
		var upper []byte
		if !exhausted {
			upper = bk[len(bk)-1]
		}
		bi := 0
		for len(keys) < limit {
			ovOK := oi < len(ov) && (exhausted || bytes.Compare(ov[oi].key, upper) <= 0)
			bOK := bi < len(bk)
			switch {
			case !ovOK && !bOK:
			case ovOK && (!bOK || bytes.Compare(ov[oi].key, bk[bi]) <= 0):
				if bOK && bytes.Equal(ov[oi].key, bk[bi]) {
					bi++
				}
				if ov[oi].cur != nil {
					keys, values = append(keys, ov[oi].key), append(values, ov[oi].cur)
				}
				oi++
				continue
			default:
				v, err := n.get(mapKey(typ, bk[bi]))
				if err != nil {
					return nil, nil, err
				}
				if v != nil {
					keys, values = append(keys, bk[bi]), append(values, v)
				}
				bi++
				continue
			}
			break
		}
		if exhausted {
			break
		}
		cursor, hasCursor = upper, true
	}
	return keys, values, nil
}

// requireIndexMatchesEntries: the index lists exactly the overlay's keys,
// ascending.
func requireIndexMatchesEntries(t *testing.T, n *NativeSpace, ctx string) {
	t.Helper()
	n.mu.RLock()
	defer n.mu.RUnlock()
	var got []string
	n.index.ascend("", true, func(k string) bool { got = append(got, k); return true })
	want := make([]string, 0, len(n.entries))
	for k := range n.entries {
		want = append(want, k)
	}
	sort.Strings(want)
	if n.index.len() != len(want) || fmt.Sprintf("%q", got) != fmt.Sprintf("%q", want) {
		t.Fatalf("%s: index %q (len %d), overlay %q", ctx, got, n.index.len(), want)
	}
}

// requireScanMatchesNaive compares Scan with the oracle for every type and
// a set of prefix/after/limit choices (paging included).
func requireScanMatchesNaive(t *testing.T, n *NativeSpace, sel byte, ctx string) {
	t.Helper()
	for _, typ := range fuzzNativeTypes {
		for _, q := range []struct {
			prefix, after []byte
			limit         int
		}{
			{nil, nil, 1 << 20},
			{fuzzNativeKey(sel)[:min(1, len(fuzzNativeKey(sel)))], fuzzNativeKey(sel / 3), int(sel%5) + 1},
			{nil, fuzzNativeKey(sel / 5), int(sel%3) + 1},
			{[]byte{'a'}, nil, 2},
			{[]byte{'a', 1}, []byte{'a'}, 1},
		} {
			k1, v1, err1 := n.Scan(typ, q.prefix, q.after, q.limit)
			k2, v2, err2 := n.naiveScanForTest(typ, q.prefix, q.after, q.limit)
			if err1 != nil || err2 != nil {
				t.Fatalf("%s: Scan %v, oracle %v", ctx, err1, err2)
			}
			if fmt.Sprintf("%x|%x", k1, v1) != fmt.Sprintf("%x|%x", k2, v2) {
				t.Fatalf("%s: Scan(%#x, %x, %x, %d) = %x/%x, oracle %x/%x", ctx, typ, q.prefix, q.after, q.limit, k1, v1, k2, v2)
			}
		}
	}
}

// TestNativeIndexOrder: the treap gives every key once, in order, from
// any bound.
func TestNativeIndexOrder(t *testing.T) {
	var x nativeIndex
	var all []string
	for i := 0; i < 2000; i++ {
		k := fmt.Sprintf("%c%05d", 'a'+i%3, (i*7919)%10007)
		x.insert(k)
		all = append(all, k)
	}
	sort.Strings(all)
	for _, from := range []string{"", "a", "b00500", "b05000", "c", "z"} {
		for _, incl := range []bool{true, false} {
			var got []string
			x.ascend(from, incl, func(k string) bool { got = append(got, k); return true })
			var want []string
			for _, k := range all {
				if k > from || (incl && k == from) {
					want = append(want, k)
				}
			}
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Fatalf("ascend(%q, %v): %d keys, want %d", from, incl, len(got), len(want))
			}
		}
	}
	if x.len() != 2000 {
		t.Fatalf("len %d", x.len())
	}
}

// TestScanCostIndependentOfOverlaySize: a bounded Scan of one type walks
// the index, not the overlay - a few records out of 100,000 overlay
// entries of other types and prefixes.
func TestScanCostIndependentOfOverlaySize(t *testing.T) {
	s, _ := newNativeStore(t)
	n := s.Native()
	for i := 0; i < 100000; i++ {
		mustPut(t, n, 0x01, []byte(fmt.Sprintf("bulk%06d", i)), []byte{1})
	}
	for i := 0; i < 3; i++ {
		mustPut(t, n, 0x82, []byte(fmt.Sprintf("x%d", i)), []byte{1})
	}
	visited := 0
	n.mu.RLock()
	n.index.ascend(mapKey(0x82, nil), true, func(k string) bool {
		visited++
		return k[0] == 0x82
	})
	n.mu.RUnlock()
	if visited != 3 { // three keys of 0x82, then the end of the index
		t.Fatalf("walked %d index keys for 3 records", visited)
	}
	keys, _, err := n.Scan(0x82, nil, nil, 10)
	if err != nil || len(keys) != 3 {
		t.Fatalf("Scan: %d keys, %v", len(keys), err)
	}
	keys, _, err = n.Scan(0x01, []byte("bulk09999"), nil, 5)
	if err != nil || len(keys) != 5 || string(keys[0]) != "bulk099990" {
		t.Fatalf("Scan of a prefix: %q, %v", keys, err)
	}
}

// FuzzNativeScanIndexAgainstNaive: random Put/Delete/write-back/Discard/
// Persist/rewind (prepared, then committed or discarded) on a store; after
// every operation the index holds exactly the overlay's keys, and every few
// steps Scan equals the oracle and the values and root equal the model of
// the state (also across persist points and rewinds).
func FuzzNativeScanIndexAgainstNaive(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15})
	f.Add(bytes.Repeat([]byte{1, 9, 3, 0, 17, 8, 2, 200, 5, 6, 77, 12, 9, 1, 3, 0, 4, 250}, 30))
	f.Add(bytes.Repeat([]byte{0, 3, 5, 1, 11, 9, 10, 2, 7, 13, 4, 9}, 40))
	f.Fuzz(func(t *testing.T, ops []byte) {
		if len(ops) > 2400 {
			ops = ops[:2400]
		}
		b := NewMemBackend()
		s := mustOpen(t, b)
		n := s.Native()
		n.SetCacheSizeForTest(4)
		model := map[nativeRec][]byte{}
		committed := map[int64]map[nativeRec][]byte{}
		clone := func(m map[nativeRec][]byte) map[nativeRec][]byte {
			c := map[nativeRec][]byte{}
			for r, v := range m {
				c[r] = append([]byte{}, v...)
			}
			return c
		}
		base := map[nativeRec][]byte{} // the state at E
		prepared := false
		step := 0
		for i := 0; i+2 < len(ops); i += 3 {
			op, sel, val := ops[i], ops[i+1], ops[i+2]
			typ := fuzzNativeTypes[sel%byte(len(fuzzNativeTypes))]
			k := fuzzNativeKey(sel / 8)
			r := nativeRec{typ, string(k)}
			ctx := fmt.Sprintf("step %d op %d", step, op%12)
			switch op % 12 {
			case 0, 1, 2, 3:
				if prepared {
					continue
				}
				v := []byte{val}
				if op%12 == 3 {
					if bv, ok := base[r]; ok {
						v = bv
					}
				}
				mustPut(t, n, typ, k, v)
				model[r] = v
			case 4, 5:
				if prepared {
					continue
				}
				mustDelete(t, n, typ, k)
				delete(model, r)
			case 6:
				must(t, s.Discard())
				model, prepared = clone(base), false
			case 7, 8:
				if prepared {
					continue
				}
				h := s.Height() + 1
				if err := s.Persist(h, nil, nil); err != nil {
					t.Fatalf("%s: Persist: %v", ctx, err)
				}
				committed[h] = clone(model)
				base = clone(model)
			case 9, 10:
				if prepared || s.Height() < 1 {
					continue
				}
				target := s.Height() - 1 - int64(val)%s.Height()
				if _, _, _, err := s.PrepareRewind(target); err != nil {
					t.Fatalf("%s: PrepareRewind(%d): %v", ctx, target, err)
				}
				model, prepared = clone(committed[target]), true
				if val%2 == 0 {
					if err := s.CommitRewind(target, nil); err != nil {
						t.Fatalf("%s: CommitRewind: %v", ctx, err)
					}
					for h := range committed {
						if h > target {
							delete(committed, h)
						}
					}
					base, prepared = clone(model), false
				}
			case 11:
				if got, want := mustNativeRoot(t, s), referenceNativeRoot(model); got != want {
					t.Fatalf("%s: root %x, reference %x", ctx, got, want)
				}
			}
			step++
			requireIndexMatchesEntries(t, n, ctx)
			if step%8 == 0 {
				requireScanMatchesNaive(t, n, val, ctx)
				checkNativeAgainstModel(t, n, model, step, val)
			}
		}
		requireScanMatchesNaive(t, n, 0, "end")
		checkNativeAgainstModel(t, n, model, step, 0)
		if got, want := mustNativeRoot(t, s), referenceNativeRoot(model); got != want {
			t.Fatalf("end: root %x, reference %x", got, want)
		}
	})
}
