package transactionsDefinition

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/database"
)

// Protocol 3G-1 (plan task 3, final review I3): Verify refuses a malformed or
// misplaced named key BEFORE any registry read. With every read failing, a
// registry read would raise the registry fault (a panic); a plain "false"
// proves the key was judged first, from the transaction's bytes and the
// parent's scheme names alone.
func TestVerifyRefusesNamedKeyBeforeAnyRegistryRead(t *testing.T) {
	w := signingWallet(t)
	withRegistryDB(t)
	registerWalletKeys(t, w)
	const a, b = "SPHINCS+-SHA2-128s-simple", "SPHINCS+-SHAKE-128s-simple"
	n, err := oqs.PubKeyLength(a)
	if err != nil {
		t.Skipf("liboqs has no %s: %v", a, err)
	}
	spareLen, err := oqs.PubKeyLength(common.SigName2())
	if err != nil {
		t.Fatal(err)
	}
	spareKey := bytes.Repeat([]byte{5}, spareLen)
	for _, c := range []struct {
		name             string
		scheme           string
		key              []byte
		parent1, parent2 string
	}{
		{"a scheme outside the roster", "NO-SUCH-SCHEME", spareKey, common.SigName(), common.SigName2()},
		{"a key one byte short of its scheme", common.SigName2(), spareKey[1:], common.SigName(), common.SigName2()},
		{"a scheme in neither slot of the parent", "MAYO-1", bytes.Repeat([]byte{5}, mustLen(t, "MAYO-1")), common.SigName(), common.SigName2()},
		// Focus 1: one key length in both slots; a key named for a scheme the
		// parent does not run is refused whatever its bytes.
		{"a same-length scheme the parent retired", a, bytes.Repeat([]byte{5}, n), b, common.SigName2()},
	} {
		t.Run(c.name, func(t *testing.T) {
			tx := plainTx(w)
			tx.TxData.Pubkey = common.PubKey{ByteValue: c.key, Scheme: c.scheme}
			if err := tx.CalcHashAndSet(); err != nil {
				t.Fatal(err)
			}
			restore := database.FailReadsWhereForTest(func([]byte) bool { return true })
			defer restore()
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("Verify read the registry before judging the enclosed key: %v", r)
				}
			}()
			if tx.Verify(c.parent1, c.parent2, false, true) {
				t.Fatal("Verify accepted it")
			}
		})
	}
}

func mustLen(t *testing.T, scheme string) int {
	t.Helper()
	n, err := oqs.PubKeyLength(scheme)
	if err != nil {
		t.Skipf("liboqs has no %s: %v", scheme, err)
	}
	return n
}
