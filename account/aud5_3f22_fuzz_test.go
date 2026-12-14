package account_test

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
)

func FuzzNativeTreeAgainstReference(f *testing.F) {
	f.Add([]byte{1, 2, 7, 9, 1, 0, 9, 6})
	f.Fuzz(func(t *testing.T, seq []byte) {
		defer account.TakeWriterForTest()()

		if len(seq) > 512 {
			seq = seq[:512]
		}
		s, err := stateDB.OpenStore(stateDB.NewMemBackend())
		if err != nil {
			t.Fatal(err)
		}
		defer account.BindStoreForTest(s.Native())()
		want := map[common.Hash]common.Hash{}
		var token [common.AddressLength]byte
		for i := 1; i < len(seq); i += 2 {
			addr := [common.AddressLength]byte{seq[i-1]}
			v := int64(seq[i])
			account.SetShares(token, addr, v)
			path := stateDB.NativePath(account.TypeDexShare, account.KeyDexShare(token, addr))
			if v == 0 {
				delete(want, path)
			} else {
				want[path] = stateDB.NativeLeafValue(account.TypeDexShare, account.EncodeShares(v))
			}
		}
		root, err := s.NativeRoot()
		if err != nil || root != stateDB.ReferenceRoot(stateDB.NativeTreeTags, want) {
			t.Fatalf("root %x, err %v", root, err)
		}
	})
}
