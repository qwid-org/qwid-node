package blocks

// Fix plan 03, R4-CONSENSUS-01 (a), node-local: the producer selects
// attestations under the scheme names validators verify them under - the
// names of the candidate's own header slots (AttestationSchemeNames) - not
// the parent's. At a block that replaces the spare the two differ in
// sigName2: an attestation carrying a second signature of the old spare was
// kept by every producer and refused by every validator, so the replacement
// could never land. Ported from the r4-consensus lane
// (research_r4_consensus_attnames_test.go), passing the candidate's slots.

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// r4DualSignedAttestation is k's attestation for delegated account id at
// height on parentHash with a second signature by k's registered spare - what
// generateNonceMsg sends for a node whose spare key is registered.
func r4DualSignedAttestation(t *testing.T, k stageBKey, id uint8, height int64, parentHash common.Hash) []byte {
	t.Helper()
	tx := *nonceTxFor(id, height, 0, 0)
	copy(tx.TxData.OptData[8:8+common.HashLength], parentHash.GetBytes())
	tx.TxParam = transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: 1}
	tx.TxData.OptData = append(tx.TxData.OptData, common.BytesToLenAndBytes(nil)...)
	tx.TxData.OptData = append(tx.TxData.OptData, common.BytesToLenAndBytes(nil)...)
	signSecond(t, k, *k.spare, &tx)
	return tx.GetBytes()
}

// junkSecondAttestation is k's attestation with arbitrary bytes, flag 1, of
// the parent spare's signature length in the second-signature field.
func junkSecondAttestation(t *testing.T, k stageBKey, id uint8, height int64, parentHash common.Hash) []byte {
	t.Helper()
	tx := *nonceTxFor(id, height, 0, 0)
	copy(tx.TxData.OptData[8:8+common.HashLength], parentHash.GetBytes())
	tx.TxParam = transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: 1}
	tx.TxData.OptData = append(tx.TxData.OptData, common.BytesToLenAndBytes(nil)...)
	tx.TxData.OptData = append(tx.TxData.OptData, common.BytesToLenAndBytes(nil)...)
	n2, err := oqs.SignatureLengthOf(common.SigName2())
	if err != nil {
		t.Fatal(err)
	}
	junk := make([]byte, n2+1)
	junk[0] = 1
	if err := transactionsDefinition.SetNonceSecondSignature(&tx, junk); err != nil {
		t.Fatal(err)
	}
	k.signNonce(t, &tx)
	return tx.GetBytes()
}

// spareSignedAttestation is k's attestation signed by its registered spare
// (slot flag 1) - what a validator sends while the primary is paused.
func spareSignedAttestation(t *testing.T, k stageBKey, id uint8, height int64, parentHash common.Hash) []byte {
	t.Helper()
	tx := *nonceTxFor(id, height, 0, 0)
	copy(tx.TxData.OptData[8:8+common.HashLength], parentHash.GetBytes())
	tx.TxParam = transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: 1}
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	msg, err := common.SigningMessage(common.KindNonce, tx.Hash.GetBytes())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := k.spare.s.Sign(msg)
	if err != nil {
		t.Fatal(err)
	}
	if tx.Signature, err = common.GetSignatureFromBytes(append([]byte{1}, raw...), k.addr); err != nil {
		t.Fatal(err)
	}
	return tx.GetBytes()
}

// slotBytes is the header slot config of scheme name, paused or not.
func slotBytes(t *testing.T, name string, paused bool) []byte {
	t.Helper()
	cfg, err := oqs.GenerateEncConfig(name)
	if err != nil {
		t.Skipf("liboqs: %v", err)
	}
	b, err := oqs.GenerateBytesFromParams(name, cfg.PubKeyLength, cfg.PrivateKeyLength, cfg.SignatureLength, paused)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestResearchR4SpareReplacementAttestationNames(t *testing.T) {
	logger.InitLogger()
	withAttestations3E(t)
	k := registeredStageBKey(t) // attester: primary and spare registered (spare eligible)
	initTestStaking()
	producer := testAddress(0x51)
	operate(t, producer, 1, common.MinStakingForNode, 40)
	operate(t, k.addr, 2, 5_000_000_000, 40) // an attester account (50 QWD)
	parent := stakeParent(t)                 // height 99, primary live, spare = common.SigName2()
	const h = int64(100)

	att := r4DualSignedAttestation(t, k, 2, h, parent.BlockHash)
	view := account.LiveView(h)
	// The spare replacement the candidate's header carries: a scheme of
	// another key length, paused (the spare is paused while the primary is
	// live).
	next := "MAYO-1"
	enc1, enc2 := parent.GetHeader().Encryption1, slotBytes(t, next, true)
	shapeChanged, shapeErr := checkEncryptionChangeShape(enc2, parent, false, h)
	if !shapeChanged || shapeErr != nil {
		t.Fatalf("setup: the spare replacement is not a valid change shape: %v %v", shapeChanged, shapeErr)
	}
	mk := func(e2 []byte, atts [][]byte) Block {
		return Block{BaseBlock: BaseBlock{
			BaseHeader: BaseHeader{Height: h, PreviousHash: parent.BlockHash,
				DelegatedAccount: common.GetDelegatedAccountAddress(1),
				Encryption1:      enc1, Encryption2: e2},
			Attestations: atts,
		}}
	}

	// Control: without a replacement the attestation is kept and valid.
	same := AuthorizedAttestations(view, [][]byte{att}, parent, h, 1, enc1, parent.GetHeader().Encryption2)
	if len(same) != 1 {
		t.Fatalf("setup: without a replacement the producer keeps %d of 1", len(same))
	}
	if err := AuthenticateAttestations(mk(parent.GetHeader().Encryption2, same), parent, parent.GetHeader().Height); err != nil {
		t.Fatalf("setup: the attestation is refused without a replacement: %v", err)
	}

	kept := AuthorizedAttestations(view, [][]byte{att}, parent, h, 1, enc1, enc2)
	replacing := AuthenticateAttestations(mk(enc2, kept), parent, parent.GetHeader().Height)
	t.Logf("spare replacement %s->%s: producer keeps %d of 1; block replacing the spare: %v", common.SigName2(), next, len(kept), replacing)
	if len(kept) != 0 {
		t.Errorf("the producer keeps %d attestation(s) signed for the old spare in the candidate that replaces it", len(kept))
	}
	if replacing != nil {
		t.Errorf("every validator refuses the spare-replacing candidate: %v", replacing)
	}
}

// The attacker's variant: an attester that holds NO spare key (its
// attestation counts with one signature) puts arbitrary bytes, flag 1, of
// the old spare's signature length in the second-signature field. Before the
// fix every producer kept it and every validator refused the spare-replacing
// block carrying it; now the producer selects under the candidate's names
// and leaves it out.
func TestResearchR4SpareReplacementJunkSecondSignature(t *testing.T) {
	logger.InitLogger()
	withAttestations3E(t)
	primaryOnlyStageBKey(t)
	k := countingAttester(t)
	initTestStaking()
	operate(t, testAddress(0x51), 1, common.MinStakingForNode, 40)
	operate(t, k.addr, 2, 1_000_000_000, 40)
	parent := stakeParent(t)
	const h = int64(100)

	att := junkSecondAttestation(t, k, 2, h, parent.BlockHash)
	enc1, enc2 := parent.GetHeader().Encryption1, slotBytes(t, "MAYO-1", true)
	if got := AuthorizedAttestations(account.LiveView(h), [][]byte{att}, parent, h, 1, enc1, parent.GetHeader().Encryption2); len(got) != 1 {
		t.Fatalf("setup: without a replacement the producer keeps %d of 1", len(got))
	}
	kept := AuthorizedAttestations(account.LiveView(h), [][]byte{att}, parent, h, 1, enc1, enc2)
	bl := Block{BaseBlock: BaseBlock{
		BaseHeader: BaseHeader{Height: h, PreviousHash: parent.BlockHash,
			DelegatedAccount: common.GetDelegatedAccountAddress(1),
			Encryption1:      enc1, Encryption2: enc2},
		Attestations: kept,
	}}
	err := AuthenticateAttestations(bl, parent, parent.GetHeader().Height)
	t.Logf("junk second signature: kept=%d; block replacing the spare: %v", len(kept), err)
	if len(kept) != 0 {
		t.Errorf("the producer keeps the junk-second-signature attestation in the spare-replacing candidate")
	}
	if err != nil {
		t.Errorf("an attester without a spare makes every spare-replacing candidate invalid: %v", err)
	}
}

// TestAttestationNamesParity: AttestationSchemeNames is GetSigNames of the
// child's slots, malformed slots included (same names, same error); the
// producer's selection under a row's slots keeps only attestations the
// validator accepts in a block carrying those slots; and the lottery
// evidence never grants a bonus the binding settlement would not.
func TestAttestationNamesParity(t *testing.T) {
	logger.InitLogger()
	withAttestations3E(t)
	k := registeredStageBKey(t) // primary and spare registered
	c := countingAttester(t)    // primary only
	initTestStaking()
	operate(t, testAddress(0x51), 1, common.MinStakingForNode, 40)
	operate(t, k.addr, 2, 5_000_000_000, 40)
	operate(t, k.addr, 4, 5_000_000_000, 40)
	operate(t, c.addr, 3, 5_000_000_000, 40)
	operate(t, c.addr, 5, 5_000_000_000, 40)
	live := stakeParent(t)
	paused := live
	paused.BaseBlock.BaseHeader.Encryption1 = slotBytes(t, common.SigName(), true)
	live1, paused1 := live.GetHeader().Encryption1, paused.GetHeader().Encryption1
	spare := live.GetHeader().Encryption2
	const h = int64(100)

	// Part 1: the predicate is GetSigNames of the child's slots.
	slots := [][2][]byte{
		{live1, spare}, {paused1, spare}, {live1, slotBytes(t, "MAYO-1", true)},
		{slotBytes(t, "Falcon-padded-1024", true), spare},
		{nil, nil}, {live1, nil}, {nil, spare}, {[]byte{1, 2, 3}, spare}, {live1[:len(live1)/2], spare},
		{live1, append([]byte{0xff}, spare[1:]...)}, {live1, make([]byte, 64)},
	}
	for i, s := range slots {
		n1, n2, err := AttestationSchemeNames(s[0], s[1], live)
		child := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Encryption1: s[0], Encryption2: s[1]}}}
		g1, g2, _, _, gerr := child.GetSigNames()
		if n1 != g1 || n2 != g2 || (err == nil) != (gerr == nil) || (err != nil && err.Error() != gerr.Error()) {
			t.Errorf("slots %d: AttestationSchemeNames = (%q, %q, %v), GetSigNames = (%q, %q, %v)", i, n1, n2, err, g1, g2, gerr)
		}
	}

	// Part 2: what the producer keeps under a row's slots, the validator
	// accepts in a block carrying them.
	rows := []struct {
		name       string
		parent     Block
		enc1, enc2 []byte
	}{
		{"no change", live, live1, spare},
		{"primary pause", live, paused1, spare},
		{"spare replacement", live, live1, slotBytes(t, "MAYO-1", true)},
		{"un-pause", paused, live1, spare},
		{"primary replacement on a paused primary", paused, slotBytes(t, "Falcon-padded-1024", true), spare},
	}
	for _, r := range rows {
		ph := r.parent.BlockHash
		kinds := map[string][]byte{
			"dual-signed":       r4DualSignedAttestation(t, k, 2, h, ph),
			"single-signed":     attestationFor(t, c, 3, h, ph),
			"spare-signed":      spareSignedAttestation(t, k, 4, h, ph),
			"junk second field": junkSecondAttestation(t, c, 5, h, ph),
		}
		for kind, att := range kinds {
			kept := AuthorizedAttestations(account.LiveView(h), [][]byte{att}, r.parent, h, 1, r.enc1, r.enc2)
			bl := Block{BaseBlock: BaseBlock{
				BaseHeader: BaseHeader{Height: h, PreviousHash: ph,
					DelegatedAccount: common.GetDelegatedAccountAddress(1),
					Encryption1:      r.enc1, Encryption2: r.enc2},
				Attestations: kept,
			}}
			if err := AuthenticateAttestations(bl, r.parent, r.parent.GetHeader().Height); err != nil {
				t.Errorf("%s, %s: the producer keeps %d and the validator refuses: %v", r.name, kind, len(kept), err)
			}
			t.Logf("%s, %s: kept %d", r.name, kind, len(kept))
		}
	}
}

// TestAttestationNamesEvidenceParity is TestAttestationNamesParity's lottery
// part: on the parent's snapshot, with a ticket that wins with exactly one
// counting attestation and not without, the evidence accepts a block under a
// row's slots only when the binding rule - authentication under the same
// names and the settlement's bonus - accepts it too.
func TestAttestationNamesEvidenceParity(t *testing.T) {
	k, parent, snap := evidenceSetup(t)
	view := account.LiveView(evidenceParentHeight + 1)
	live1, spare := parent.GetHeader().Encryption1, parent.GetHeader().Encryption2
	rows := []struct {
		name       string
		enc1, enc2 []byte
	}{
		{"no change", live1, spare},
		{"primary pause", slotBytes(t, common.SigName(), true), spare},
		{"spare replacement", live1, slotBytes(t, "MAYO-1", true)},
	}
	kinds := map[string][]byte{
		"single-signed":     genuineNonce(t, k, 200, parent),
		"junk second field": junkSecondAttestation(t, k, 201, evidenceParentHeight+1, parent.BlockHash),
	}
	accepted := 0
	for _, r := range rows {
		for kind, att := range kinds {
			bl := evidenceBlock(t, k, parent, snap, 1)
			bl.BaseBlock.BaseHeader.Encryption1, bl.BaseBlock.BaseHeader.Encryption2 = r.enc1, r.enc2
			bl.BaseBlock.Attestations = [][]byte{att}
			bl = resealTestBlock(t, k, bl)
			evidence := CheckLotteryEvidence(bl, parent, snap, evidenceParentHeight)
			binding := AuthenticateAttestations(bl, parent, evidenceParentHeight)
			if binding == nil {
				s, err := settle(view, bl.BaseBlock.Attestations, parent, account.GetReward(parent.GetBlockSupply()))
				if err != nil {
					t.Fatal(err)
				}
				binding = CheckLotteryWeighted(bl, parent, s.Q)
			}
			t.Logf("%s, %s: evidence %v, binding %v", r.name, kind, evidence, binding)
			if evidence == nil {
				accepted++
				if binding != nil {
					t.Errorf("%s, %s: the evidence grants a bonus the binding rule refuses: %v", r.name, kind, binding)
				}
			}
		}
	}
	if accepted == 0 {
		t.Fatal("degenerate: the evidence accepted no row")
	}
}

func TestAttestationNamesV2UseParentDuringReplacement(t *testing.T) {
	old := common.ConsensusRules
	common.ConsensusRules = common.ConsensusRulesV2
	t.Cleanup(func() { common.ConsensusRules = old })
	parent := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{
		Encryption1: slotBytes(t, "Falcon-padded-512", false),
		Encryption2: slotBytes(t, "MAYO-2", false),
	}}}
	want1, want2, _, _, err := parent.GetSigNames()
	if err != nil {
		t.Fatal(err)
	}
	got1, got2, err := AttestationSchemeNames(slotBytes(t, "Falcon-padded-1024", false), parent.GetHeader().Encryption2, parent)
	if err != nil || got1 != want1 || got2 != want2 {
		t.Fatalf("v2 names = (%s, %s, %v), want parent (%s, %s)", got1, got2, err, want1, want2)
	}
}
