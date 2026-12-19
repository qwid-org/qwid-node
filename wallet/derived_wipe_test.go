package wallet

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// Review 2026-12-19: SetIdentityFromSeed freed the signers of the identity
// keys it derives but left their secret-key bytes in memory; every other path
// that discards key material zeroes it (CRYPTOIMPL-09/10).
func TestDiscardDerivedZeroesTheSecretKey(t *testing.T) {
	secret := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	acc := Account{secretKey: common.PrivKey{ByteValue: secret}}
	discardDerived(&acc)
	for i, b := range secret {
		if b != 0 {
			t.Fatalf("byte %d of the discarded secret key is %d, want 0", i, b)
		}
	}
	if len(acc.secretKey.ByteValue) != 0 {
		t.Fatal("the account still refers to its secret key")
	}
}
