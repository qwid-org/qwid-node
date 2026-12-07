package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// KEYS-04 (audit 2026-12-05): a validator holding an eligible spare counts
// only with the second signature on its nonce. Whether a relay can STRIP that
// signature and still hold a valid nonce decides what the nonce service must
// guard against.

func withSecondSignatureField(t *testing.T, tx transactionsDefinition.Transaction, sig2 []byte) transactionsDefinition.Transaction {
	t.Helper()
	c := tx
	c.TxData.OptData = append([]byte{}, tx.TxData.OptData...)
	if err := transactionsDefinition.SetNonceSecondSignature(&c, sig2); err != nil {
		t.Fatal(err)
	}
	return c
}

// The primary signature covers the whole nonce, the second signature
// included: neither emptying nor removing that field leaves a valid nonce,
// whether the hash is kept or recomputed. Only a forger of the primary scheme
// can make a one-signature nonce of a validator that holds a spare.
func TestKEYS04StrippedSecondSignatureIsNoValidNonce(t *testing.T) {
	k := registeredStageBKey(t)
	fund(k.addr)
	tx := pricedNonce(t, k, 100, 60_000)
	signSecond(t, k, *k.spare, &tx)
	if !tx.VerifyNonce(common.SigName(), common.SigName2(), common.IsPaused(), common.IsPaused2()) {
		t.Fatal("control: the dual-signed nonce does not verify")
	}

	emptied := withSecondSignatureField(t, tx, nil)
	removed := tx
	removed.TxData.OptData = append([]byte{}, emptied.TxData.OptData[:len(emptied.TxData.OptData)-len(common.BytesToLenAndBytes(nil))]...)
	for name, c := range map[string]transactionsDefinition.Transaction{"emptied": emptied, "removed": removed} {
		kept := c
		if kept.VerifyNonce(common.SigName(), common.SigName2(), common.IsPaused(), common.IsPaused2()) {
			t.Fatalf("%s second signature, hash kept: still a valid nonce", name)
		}
		recomputed := c
		if err := recomputed.CalcHashAndSet(); err != nil {
			t.Fatal(err)
		}
		if recomputed.VerifyNonce(common.SigName(), common.SigName2(), common.IsPaused(), common.IsPaused2()) {
			t.Fatalf("%s second signature, hash recomputed: still a valid nonce", name)
		}
	}
}

// ProofCounts is the predicate block validation applies,
// exported for the nonce service.
func TestKEYS04ProofCountsIsTheBlockPredicate(t *testing.T) {
	k := registeredStageBKey(t)
	fund(k.addr)
	parent := parentAt(t, 99)
	single := pricedNonce(t, k, 100, 60_000)
	dual := pricedNonce(t, k, 100, 60_000)
	signSecond(t, k, *k.spare, &dual)
	if ProofCounts(&single, parent) {
		t.Fatal("a one-signature nonce of a validator holding a spare counts")
	}
	if !ProofCounts(&dual, parent) {
		t.Fatal("the dual-signed nonce does not count")
	}
}
