package stateDB

import (
	"bytes"
	"fmt"
	"math/rand"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// TestPersistedTokenReadsMatchStore (R4-STATE-02 parity): with an empty
// overlay, a walk of PersistedTokensAfter pages lists exactly Store.Tokens(),
// and each PersistedToken equals its entry - after persist points and after
// a rewind that removes some registrations.
func TestPersistedTokenReadsMatchStore(t *testing.T) {
	forEachBackend(t, func(t *testing.T, env *storeEnv) {
		s := mustOpen(t, env.b)
		rng := rand.New(rand.NewSource(7))
		mustPersist(t, s, 0)
		for h := int64(1); h <= 6; h++ {
			for i := 0; i < 150; i++ {
				var a [common.AddressLength]byte
				a[0] = 0xB0
				rng.Read(a[1:4])
				name := []byte(fmt.Sprintf("Tok\xff%d", rng.Intn(1000)))
				must(t, s.SetToken(a, &TokenRecord{RegHeight: h, Decimals: uint8(rng.Intn(19)), Name: name, Symbol: name[:3]}))
			}
			mustPersist(t, s, h)
		}
		check := func(name string) {
			t.Helper()
			want, err := s.Tokens()
			if err != nil {
				t.Fatal(err)
			}
			got := map[[common.AddressLength]byte]TokenRecord{}
			var after *[common.AddressLength]byte
			var prev []byte
			for {
				page, err := PersistedTokensAfter(env.b, after, 1+rng.Intn(256))
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				if len(page) == 0 {
					break
				}
				for _, e := range page {
					if bytes.Compare(e.Address[:], prev) <= 0 {
						t.Fatalf("%s: page not ascending at %x", name, e.Address)
					}
					prev = append(prev[:0], e.Address[:]...)
					got[e.Address] = e.Token
				}
				a := page[len(page)-1].Address
				after = &a
			}
			if len(got) != len(want) {
				t.Fatalf("%s: the walk lists %d tokens, Tokens() %d", name, len(got), len(want))
			}
			same := func(x, y TokenRecord) bool {
				return x.RegHeight == y.RegHeight && x.Decimals == y.Decimals && bytes.Equal(x.Name, y.Name) && bytes.Equal(x.Symbol, y.Symbol)
			}
			for a, w := range want {
				if g, ok := got[a]; !ok || !same(g, w) {
					t.Fatalf("%s: %x walked %+v, want %+v", name, a, g, w)
				}
				if g, found, err := PersistedToken(env.b, a); err != nil || !found || !same(g, w) {
					t.Fatalf("%s: PersistedToken(%x) = %+v %v %v, want %+v", name, a, g, found, err, w)
				}
			}
			if _, found, err := PersistedToken(env.b, tAddr(1)); err != nil || found {
				t.Fatalf("%s: an address without a token: %v %v", name, found, err)
			}
		}
		check("after persist")
		before, err := s.Tokens()
		if err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := s.PrepareRewind(3); err != nil {
			t.Fatal(err)
		}
		must(t, s.CommitRewind(3, nil))
		check("after rewind")
		if after, _ := s.Tokens(); len(after) >= len(before) {
			t.Fatalf("the rewind removed no token (%d -> %d)", len(before), len(after))
		}
		for _, l := range []int{-1, 0, 257} {
			if _, err := PersistedTokensAfter(env.b, nil, l); err == nil {
				t.Fatalf("page of %d accepted", l)
			}
		}
	})
}

// Token pagination: an index key whose record no longer holds a token - a
// rewind landing between the ET listing and the ER read - is skipped, and
// the page is still filled from the keys after it. A short page used to come
// back, and the LTKN walkers (WalkLTKN, the website) took it as the end of
// the list and missed every later token.
func TestPersistedTokenPageSkipsVanishedRecordsAndStaysFull(t *testing.T) {
	b := NewMemBackend()
	s := mustOpen(t, b)
	mustPersist(t, s, 0)
	for i := 1; i <= 6; i++ {
		must(t, s.SetToken(tAddr(i), &TokenRecord{RegHeight: 1, Name: []byte("Tok"), Symbol: []byte("T")}))
	}
	mustPersist(t, s, 1)
	must(t, b.Write("", nil, [][]byte{recordKey(tAddr(1)), recordKey(tAddr(2))}))

	page, err := PersistedTokensAfter(b, nil, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 3 || page[0].Address != tAddr(3) || page[2].Address != tAddr(5) {
		t.Fatalf("a page of 3 after two vanished records lists %d tokens, want tokens 3..5", len(page))
	}
	var walked [][common.AddressLength]byte
	var after *[common.AddressLength]byte
	for {
		page, err := PersistedTokensAfter(b, after, 3)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range page {
			walked = append(walked, e.Address)
		}
		if len(page) < 3 {
			break
		}
		a := page[len(page)-1].Address
		after = &a
	}
	if len(walked) != 4 || walked[3] != tAddr(6) {
		t.Fatalf("a walk stopping on a short page lists %d tokens, want 4 (3..6)", len(walked))
	}
}
