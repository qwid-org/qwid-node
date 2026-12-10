package stateDB

import (
	"bytes"
	"fmt"
	"math/rand"
	"testing"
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
				var a [20]byte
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
			got := map[[20]byte]TokenRecord{}
			var after *[20]byte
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
