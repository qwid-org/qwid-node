package nonceServices

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/oracles"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/voting"
)

// KEYS-04 (audit 2026-12-05): with the primary live, a validator holding an
// eligible spare counts (vote, price) only with the second signature on its
// nonce. A forger of the primary could send a one-signature nonce of the
// validator first: it verifies, takes the validator's slot for the height,
// and the real, dual-signed nonce was dropped as a replay. A nonce that
// counts (blocks.ProofCounts against our tip) now replaces one that does not
// - in the replay slot, the oracle proof and price, the votes and the
// attestation store - once: a counting nonce is final.

func counting() bool    { return true }
func notCounting() bool { return false }

// mayCount gives a stub nonce the shape of one that can count (signed in the
// spare slot), so the slot logic, not the N5 shape gate, decides.
func mayCount(tx *transactionsDefinition.Transaction) *transactionsDefinition.Transaction {
	tx.Signature = common.Signature{ByteValue: []byte{1, 0}}
	return tx
}

func TestKEYS04CountingNonceTakesTheSlotOfANonCountingOne(t *testing.T) {
	resetSeenNonces()
	defer resetSeenNonces()
	var self, v common.Address
	self.ByteValue[0], v.ByteValue[0] = 1, 2
	now := int64(1_000_000)
	if got := acceptNonceFrom(v, self, now, now, 60, 59, notCounting); got != slotActs {
		t.Fatalf("the first nonce, not counting: %v", got)
	}
	if got := acceptNonceFrom(v, self, now, now, 60, 59, notCounting); got != slotRefused {
		t.Fatalf("a second non-counting nonce: %v, want refused", got)
	}
	if got := acceptNonceFrom(v, self, now, now, 60, 59, counting); got != slotReplaces {
		t.Fatalf("the counting nonce after a non-counting one: %v, want replaces", got)
	}
	evaluated := false
	probe := func() bool { evaluated = true; return true }
	if got := acceptNonceFrom(v, self, now, now, 60, 59, probe); got != slotRefused {
		t.Fatalf("a second counting nonce: %v, want refused", got)
	}
	if evaluated {
		t.Fatal("a nonce for a slot a counting nonce holds was judged: the replacement path must cost nothing then")
	}
	if got := acceptNonceFrom(v, self, now, now, 60, 59, notCounting); got != slotRefused {
		t.Fatalf("a non-counting nonce after the counting one: %v, want refused", got)
	}
}

func TestKEYS04CountingFirstIsFinal(t *testing.T) {
	resetSeenNonces()
	defer resetSeenNonces()
	var self, v common.Address
	self.ByteValue[0], v.ByteValue[0] = 1, 2
	now := int64(1_000_000)
	if got := acceptNonceFrom(v, self, now, now, 60, 59, counting); got != slotActs {
		t.Fatalf("the first, counting nonce: %v", got)
	}
	for _, c := range []func() bool{counting, notCounting} {
		if got := acceptNonceFrom(v, self, now, now, 60, 59, c); got != slotRefused {
			t.Fatalf("a nonce after a counting one: %v, want refused", got)
		}
	}
}

// The checks in front of the replacement stay: a counting nonce sent from a
// clock outside the tolerance, or on another parent, replaces nothing.
func TestKEYS04ReplacementKeepsTheExistingGates(t *testing.T) {
	resetSeenNonces()
	defer resetSeenNonces()
	var self, v common.Address
	self.ByteValue[0], v.ByteValue[0] = 1, 2
	now := int64(1_000_000)
	tip := make([]byte, common.HashLength)
	tip[0] = 0x11
	if got := admitNonce(roleValidator, m10Nonce(0x11), tip, [32]byte{1}, v, self, now, now, 60, 59, notCounting); got != slotActs {
		t.Fatalf("control: %v", got)
	}
	if got := admitNonce(roleValidator, mayCount(m10Nonce(0x11)), tip, [32]byte{2}, v, self, now+common.MaxBlockForwardInTime+1, now, 60, 59, counting); got != slotRefused {
		t.Fatalf("a counting nonce from a far clock: %v", got)
	}
	if got := admitNonce(roleValidator, mayCount(m10Nonce(0x22)), tip, [32]byte{3}, v, self, now, now, 60, 59, counting); got != slotRefused {
		t.Fatalf("a counting nonce on another parent: %v", got)
	}
	if got := admitNonce(roleValidator, m10Nonce(0x11), tip, [32]byte{1}, v, self, now, now, 60, 59, counting); got != slotRefused {
		t.Fatalf("the same nonce hash again: %v", got)
	}
	if got := admitNonce(roleValidator, mayCount(m10Nonce(0x11)), tip, [32]byte{4}, v, self, now, now, 60, 59, counting); got != slotReplaces {
		t.Fatalf("the counting nonce on our tip: %v", got)
	}
}

// pricedVotedNonce is a validator nonce on parent 0x11 for height 60 with a
// price and a primary vote.
func pricedVotedNonce(del common.Address, price int64, vote []byte) *transactionsDefinition.Transaction {
	tx := m10Nonce(0x11)
	copy(tx.TxData.OptData[8+common.HashLength:], common.GetByteInt64(price))
	tx.TxData.OptData = append(tx.TxData.OptData, common.BytesToLenAndBytes(vote)...)
	tx.TxData.OptData = append(tx.TxData.OptData, common.BytesToLenAndBytes(nil)...)
	tx.TxData.Recipient = del
	return tx
}

func keys04Stores(t *testing.T) {
	t.Helper()
	resetSeenNonces()
	oracles.DropSubmissionsAbove(0)
	oracles.DropAttestationsAbove(0)
	voting.DropVotesAbove(0)
	t.Cleanup(func() {
		resetSeenNonces()
		oracles.DropSubmissionsAbove(0)
		oracles.DropAttestationsAbove(0)
		voting.DropVotesAbove(0)
	})
}

// After a replacement the node holds exactly what it would had only the
// counting nonce arrived: proof, price and vote.
func TestKEYS04CountingNonceReplacesTheStoredProofPriceAndVote(t *testing.T) {
	logger.InitLogger()
	validator, _ := attesterSetup(t)
	keys04Stores(t)
	var self common.Address
	self.ByteValue[0] = 1
	now := int64(1_000_000)
	tip := make([]byte, common.HashLength)
	tip[0] = 0x11
	n := 1
	del := common.GetDelegatedAccountAddress(int16(n))
	act := func(tx *transactionsDefinition.Transaction, hash byte, counts func() bool) slotClaim {
		v := admitNonce(roleValidator, tx, tip, [32]byte{hash}, validator, self, now, now, 60, 59, counts)
		if v != slotRefused {
			saveValidatorNonce(*tx, del, n, 60, v == slotReplaces)
		}
		return v
	}
	forged := pricedVotedNonce(del, 1, []byte("forged-vote"))
	real := mayCount(pricedVotedNonce(del, 2, []byte("real-vote")))
	if act(forged, 1, notCounting) != slotActs {
		t.Fatal("control: the non-counting copy was not acted on")
	}
	if act(real, 2, counting) != slotReplaces {
		t.Fatal("the counting nonce did not replace the non-counting one")
	}
	proofs := oracles.GenerateOracleProofs(60)
	if len(proofs) != 1 || !bytes.Equal(proofs[0], real.GetBytes()) {
		t.Fatalf("the stored proof is not the counting nonce (%d proofs)", len(proofs))
	}
	if _, prices, _ := oracles.GeneratePriceData(60); len(prices) != 1 || prices[0] != 2 {
		t.Fatalf("the stored price is not the counting nonce's: %v", prices)
	}
	voting.VotesEncryptionMutex.Lock()
	got := voting.VotesEncryption1[uint8(n)]
	voting.VotesEncryptionMutex.Unlock()
	if string(got.Values) != "real-vote" {
		t.Fatalf("the stored vote is %q, not the counting nonce's", got.Values)
	}
	// A non-counting nonce never replaces the counting one.
	if act(pricedVotedNonce(del, 3, []byte("late")), 3, notCounting) != slotRefused {
		t.Fatal("a non-counting nonce after the counting one was acted on")
	}
	if proofs := oracles.GenerateOracleProofs(60); len(proofs) != 1 || !bytes.Equal(proofs[0], real.GetBytes()) {
		t.Fatal("the counting proof was overwritten")
	}
}

// A replacement that carries no vote clears the forged one: the node must
// not keep a vote the counting nonce does not cast.
func TestKEYS04ReplacementWithoutAVoteClearsTheForgedVote(t *testing.T) {
	logger.InitLogger()
	keys04Stores(t)
	del := common.GetDelegatedAccountAddress(1)
	saveValidatorNonce(*pricedVotedNonce(del, 1, []byte("forged-vote")), del, 1, 60, false)
	saveValidatorNonce(*pricedVotedNonce(del, 2, nil), del, 1, 60, true)
	voting.VotesEncryptionMutex.Lock()
	_, kept := voting.VotesEncryption1[1]
	voting.VotesEncryptionMutex.Unlock()
	if kept {
		t.Fatal("the forged vote survived its replacement by a nonce without a vote")
	}
}

func TestKEYS04CountingAttestationReplacesANonCountingOne(t *testing.T) {
	logger.InitLogger()
	_, attester := attesterSetup(t)
	keys04Stores(t)
	var self common.Address
	self.ByteValue[0] = 1
	now := int64(1_000_000)
	tip := make([]byte, common.HashLength)
	tip[0] = 0x11
	del := common.GetDelegatedAccountAddress(200)
	act := func(tx *transactionsDefinition.Transaction, hash byte, counts func() bool) slotClaim {
		tx.TxData.Recipient = del
		v := admitNonce(roleAttester, tx, tip, [32]byte{hash}, attester, self, now, now, 60, 59, counts)
		if v != slotRefused {
			saveAttestation(*tx, del, 60, v == slotReplaces)
		}
		return v
	}
	forged := pricedVotedNonce(del, 1, nil)
	real := mayCount(pricedVotedNonce(del, 2, nil))
	if act(forged, 1, notCounting) != slotActs || act(real, 2, counting) != slotReplaces {
		t.Fatal("the counting attestation did not replace the non-counting one")
	}
	if atts := oracles.GenerateAttestations(60); len(atts) != 1 || !bytes.Equal(atts[0], real.GetBytes()) {
		t.Fatal("the stored attestation is not the counting nonce")
	}
	if act(pricedVotedNonce(del, 3, nil), 3, counting) != slotRefused {
		t.Fatal("a second counting attestation was acted on")
	}
}

// Our own nonces are exempt from the replay rule (they trigger production
// every second), but the stores still follow it: a non-counting copy of our
// nonce - only a forger of our primary makes one - is replaced by our counting
// nonce, and never stored over it.
func TestKEYS04OwnNonceNeverLosesItsCountingProof(t *testing.T) {
	keys04Stores(t)
	var self common.Address
	self.ByteValue[0] = 1
	now := int64(1_000_000)
	if got := acceptNonceFrom(self, self, now, now, 60, 59, notCounting); got != slotActs {
		t.Fatalf("a non-counting copy of our nonce, first: %v", got)
	}
	if got := acceptNonceFrom(self, self, now, now, 60, 59, counting); got != slotReplaces {
		t.Fatalf("our counting nonce after it: %v, want replaces", got)
	}
	for i := 0; i < 3; i++ {
		for _, c := range []func() bool{counting, notCounting} {
			if got := acceptNonceFrom(self, self, now, now, 60, 59, c); got != slotActs {
				t.Fatalf("our repeated nonce: %v, want acted on without replacing", got)
			}
		}
	}
}

// The rewind hook clears the counting records with the slots: the new
// branch's nonce of the same validator and height is acted on afresh.
func TestKEYS04RewindForgetsCountingRecords(t *testing.T) {
	resetSeenNonces()
	defer resetSeenNonces()
	var self, v common.Address
	self.ByteValue[0], v.ByteValue[0] = 1, 2
	now := int64(1_000_000)
	if acceptNonceFrom(v, self, now, now, 60, 59, counting) != slotActs {
		t.Fatal("control")
	}
	services.NotifyRewind(58)
	if got := acceptNonceFrom(v, self, now, now, 60, 59, notCounting); got != slotActs {
		t.Fatalf("after a rewind the new branch's nonce: %v, want acted on", got)
	}
}
