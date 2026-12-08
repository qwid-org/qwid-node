package stateDB

// Stage 3F Task 1: the native key space against a naive map, and its root
// against ReferenceRoot.

import (
	"bytes"
	"fmt"
	"testing"
)

// fuzzNativeTypes are the types the fuzz writes: committed ones (both ends
// of the range) and local ones.
var fuzzNativeTypes = []byte{0x01, 0x02, 0x07, 0x08, NativeLocalTypeMin - 1, NativeLocalTypeMin, 0x80, 0xFF}

// fuzzNativeKey is key i of a small key space with shared prefixes and the
// empty key (the supply totals' key).
func fuzzNativeKey(i byte) []byte {
	switch i % 12 {
	case 0:
		return []byte{}
	case 1, 2, 3:
		return []byte{'a', i % 12}
	case 4, 5:
		return []byte{'a', 1, i % 12}
	case 6, 7:
		return []byte{'b', i % 12}
	default:
		return []byte{i % 12}
	}
}

// checkNativeAgainstModel compares every key the fuzz can name, a full Scan
// of every type, and one prefix/after/limit Scan with the model.
func checkNativeAgainstModel(t *testing.T, n *NativeSpace, model map[nativeRec][]byte, step int, sel byte) {
	t.Helper()
	for _, typ := range fuzzNativeTypes {
		for i := byte(0); i < 12; i++ {
			k := fuzzNativeKey(i)
			v, found, err := n.Get(typ, k)
			if err != nil {
				t.Fatalf("step %d: Get: %v", step, err)
			}
			want, ok := model[nativeRec{typ, string(k)}]
			if found != ok || !bytes.Equal(v, want) {
				t.Fatalf("step %d: Get(%#x, %x) = (%x, %v), model (%x, %v)", step, typ, k, v, found, want, ok)
			}
		}
		keys, values, err := n.Scan(typ, nil, nil, 1000)
		if err != nil {
			t.Fatalf("step %d: Scan: %v", step, err)
		}
		wantKeys := sortedModelKeys(model, typ)
		if len(keys) != len(wantKeys) {
			t.Fatalf("step %d: Scan(%#x) gave %d keys, model %d", step, typ, len(keys), len(wantKeys))
		}
		for i := range keys {
			if string(keys[i]) != wantKeys[i] || !bytes.Equal(values[i], model[nativeRec{typ, wantKeys[i]}]) {
				t.Fatalf("step %d: Scan(%#x) item %d: %x=%x", step, typ, i, keys[i], values[i])
			}
		}
		// A partial scan: prefix, after and limit chosen by sel.
		prefix := fuzzNativeKey(sel)
		if len(prefix) > 1 {
			prefix = prefix[:1]
		}
		after := fuzzNativeKey(sel / 3)
		limit := int(sel%5) + 1
		var want []string
		for _, k := range wantKeys {
			if bytes.HasPrefix([]byte(k), prefix) && (len(after) == 0 || k > string(after)) && len(want) < limit {
				want = append(want, k)
			}
		}
		keys, _, err = n.Scan(typ, prefix, after, limit)
		if err != nil {
			t.Fatalf("step %d: Scan: %v", step, err)
		}
		if fmt.Sprintf("%x", keys) != fmt.Sprintf("%x", toBytes(want)) {
			t.Fatalf("step %d: Scan(%#x, %x, %x, %d) = %x, model %x", step, typ, prefix, after, limit, keys, want)
		}
	}
}

func toBytes(s []string) [][]byte {
	out := make([][]byte, len(s))
	for i := range s {
		out[i] = []byte(s[i])
	}
	return out
}

func FuzzNativeSpaceAgainstReference(f *testing.F) {
	f.Add([]byte{0}, []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9})
	f.Add([]byte{3, 1, 5, 1, 7, 2}, []byte{0, 1, 1, 0, 2, 1, 5, 9, 9, 3, 4, 1, 0, 0, 7, 7, 7})
	f.Add([]byte{12, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24},
		bytes.Repeat([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13}, 20))
	f.Fuzz(func(t *testing.T, seed, ops []byte) {
		if len(ops) > 3000 {
			ops = ops[:3000]
		}
		// The backend: up to 40 records from seed, (type, key, value) per
		// byte pair.
		base := map[nativeRec][]byte{}
		for i := 0; i+1 < len(seed) && i < 80; i += 2 {
			typ := fuzzNativeTypes[seed[i]%byte(len(fuzzNativeTypes))]
			k := fuzzNativeKey(seed[i] / 8)
			base[nativeRec{typ, string(k)}] = []byte{seed[i+1], byte(i)}
		}
		b := NewMemBackend()
		s := openNativeOver(t, b, seedNativeBackend(t, b, base))
		n := s.Native()
		if len(seed) > 0 {
			n.SetCacheSizeForTest(1 + int(seed[0]%8))
		}
		model := map[nativeRec][]byte{}
		for r, v := range base {
			model[r] = v
		}
		step := 0
		for i := 0; i+2 < len(ops); i += 3 {
			op, sel, val := ops[i], ops[i+1], ops[i+2]
			typ := fuzzNativeTypes[sel%byte(len(fuzzNativeTypes))]
			k := fuzzNativeKey(sel / 8)
			r := nativeRec{typ, string(k)}
			switch op % 8 {
			case 0, 1, 2, 3:
				v := []byte{val}
				if op%8 == 3 { // a value written back to the backend's
					if bv, ok := base[r]; ok {
						v = bv
					}
				}
				mustPut(t, n, typ, k, v)
				model[r] = v
			case 4, 5:
				mustDelete(t, n, typ, k)
				delete(model, r)
			case 6:
				v, found := mustGet(t, n, typ, k)
				if want, ok := model[r]; found != ok || !bytes.Equal(v, want) {
					t.Fatalf("step %d: Get(%v) = %x, model %x", step, r, v, want)
				}
			case 7:
				if val%4 == 0 {
					if err := s.Discard(); err != nil {
						t.Fatal(err)
					}
					model = map[nativeRec][]byte{}
					for r, v := range base {
						model[r] = v
					}
				} else {
					mustNativeRoot(t, s)
				}
			}
			step++
			if step%16 == 0 {
				if got, want := mustNativeRoot(t, s), referenceNativeRoot(model); got != want {
					t.Fatalf("step %d: root %x, reference %x", step, got, want)
				}
				checkNativeAgainstModel(t, n, model, step, val)
			}
		}
		if got, want := mustNativeRoot(t, s), referenceNativeRoot(model); got != want {
			t.Fatalf("end: root %x, reference %x", got, want)
		}
		checkNativeAgainstModel(t, n, model, step, 0)
		// The dirty entries are exactly the records that differ from the
		// backend.
		dirty := 0
		for r, v := range model {
			if bv, ok := base[r]; !ok || !bytes.Equal(bv, v) {
				dirty++
			}
		}
		for r := range base {
			if _, ok := model[r]; !ok {
				dirty++
			}
		}
		if d := n.nativeDirtyCountForTest(); d != dirty {
			t.Fatalf("end: %d dirty entries, %d records differ from the backend", d, dirty)
		}
	})
}
