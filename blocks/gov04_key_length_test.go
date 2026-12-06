package blocks

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// GOV-04 (stage 2C, design section 3): a key's length is valid when it is the
// length of the scheme in its slot as of the parent block - the parent's
// header - never the process-wide configuration, which SetEncryption fills
// from whatever this process applied or loaded last: a node that synced
// through a scheme replacement, one started after it and one in the middle of
// a sync batch hold different ones. No grace window for a replaced scheme.

// schemeCfg is the encryption config bytes of scheme name in a header.
func schemeCfg(t *testing.T, name string, paused bool) []byte {
	t.Helper()
	c, err := oqs.GenerateEncConfig(name)
	if err != nil {
		t.Skipf("liboqs has no %s: %v", name, err)
	}
	return encCfg(t, name, c.PubKeyLength, c.PrivateKeyLength, c.SignatureLength, paused)
}

// schemeKey is a fresh key of scheme name, its id derived for the slot.
func schemeKey(t *testing.T, name string, primary bool) stageBKey {
	t.Helper()
	var k stageBKey
	if err := k.s.Init(name, nil); err != nil {
		t.Skipf("liboqs has no %s: %v", name, err)
	}
	var err error
	if k.pub, err = k.s.GenerateKeyPair(); err != nil {
		t.Fatal(err)
	}
	if k.addr, err = common.PubKeyToAddress(k.pub, primary); err != nil {
		t.Fatal(err)
	}
	return k
}

// encryptionHistory replays steps (slot, scheme) through SetEncryption - what
// block application and start-up do - and restores the configuration after
// the test.
func encryptionHistory(t *testing.T, steps ...encStep) {
	t.Helper()
	p, pl, ppriv, psig, pp := common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength(), common.IsPaused()
	s, sl, spriv, ssig := common.SigName2(), common.PubKeyLength2(), common.PrivateKeyLength2(), common.SignatureLength2()
	t.Cleanup(func() {
		for i := 0; i < 2; i++ {
			common.SetEncryption(p, pl, ppriv, psig, pp, true)
			common.SetEncryption(s, sl, spriv, ssig, false, false)
		}
	})
	for _, st := range steps {
		c, err := oqs.GenerateEncConfig(st.scheme)
		if err != nil {
			t.Skipf("liboqs has no %s: %v", st.scheme, err)
		}
		common.SetEncryption(st.scheme, c.PubKeyLength, c.PrivateKeyLength, c.SignatureLength, false, st.primary)
	}
}

type encStep struct {
	primary bool
	scheme  string
}

// applyKeyBlock stores tx and applies the key registrations of a block at
// height on parent, as block application does.
func applyKeyBlock(t *testing.T, tx transactionsDefinition.Transaction, height int64, parent Block) error {
	t.Helper()
	if err := tx.StoreToDBPoolTx(common.TransactionPoolHashesDBPrefix[:]); err != nil {
		t.Fatal(err)
	}
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: height}}, TransactionsHashes: []common.Hash{tx.Hash}}
	return ProcessBlockPubKey(bl, parent)
}

func spareRegistered(id common.Address, key stageBKey) bool {
	pk, err := pubkeys.LoadPubKeyAsOf(key.addr.GetBytes(), pubkeys.NoHeightLimit)
	return err == nil && bytes.Equal(pk.MainAddress.GetBytes(), id.GetBytes()) && bytes.Equal(pk.GetBytes(), key.pub)
}

// Two nodes with different SetEncryption histories judge one registration
// alike: the key of the parent's spare scheme is accepted, the key of the
// scheme the process remembers as the spare's "previous" one refused - in
// Verify and at block application.
func TestGOV04NodesWithDifferentHistoriesJudgeAlike(t *testing.T) {
	logger.InitLogger()
	const old = "MAYO-1"
	parent := blockWithEnc(99, schemeCfg(t, common.SigName(), false), schemeCfg(t, common.SigName2(), false))
	sigName, sigName2, _, _, err := parent.GetSigNames()
	if err != nil {
		t.Fatal(err)
	}
	histories := map[string][]encStep{
		"started on the parent's schemes": nil,
		// Replayed a spare replacement MAYO-1 -> current: the process keeps
		// MAYO-1 as the spare's previous scheme.
		"synced through a spare replacement": {{false, old}, {false, sigName2}},
	}
	for name, h := range histories {
		t.Run(name, func(t *testing.T) {
			owner := registeredStageBKey(t)
			fund(owner.addr)
			encryptionHistory(t, h...)

			current := secondaryKey(t)
			ok := vouchedBy(t, owner.addr, current, false, owner, true)
			if !ok.Verify(sigName, sigName2, false, true) {
				t.Fatal("a key of the parent's spare scheme was refused by Verify")
			}
			if err := applyKeyBlock(t, ok, 100, parent); err != nil || !spareRegistered(owner.addr, current) {
				t.Fatalf("a key of the parent's spare scheme was not registered: %v", err)
			}

			stale := schemeKey(t, old, false)
			bad := vouchedBy(t, owner.addr, stale, false, owner, true)
			if bad.Verify(sigName, sigName2, false, true) {
				t.Fatalf("Verify accepted a %s key in a slot the parent runs %s in", old, sigName2)
			}
			if err := applyKeyBlock(t, bad, 101, parent); err == nil || spareRegistered(owner.addr, stale) {
				t.Fatalf("block application registered a %s key in a slot the parent runs %s in", old, sigName2)
			}
		})
	}
}

// A sync batch: block k replaces the spare (MAYO-5 for the current one) while
// the process still runs the pre-batch configuration. Block k+1 is judged
// against block k: the replaced scheme's key is refused from it on - no
// grace window - and the new scheme's key accepted; block k itself, judged
// against ITS parent, still takes the replaced scheme's key.
func TestGOV04ReplacedSchemesKeyRefusedFromTheNextBlock(t *testing.T) {
	logger.InitLogger()
	const next = "MAYO-5"
	if common.SigName2() == next {
		t.Skipf("the test network already runs %s", next)
	}
	primary, spare := liveCfg(t)
	beforeK := blockWithEnc(199, primary, spare)
	blockK := blockWithEnc(200, primary, schemeCfg(t, next, false))
	newNames := func() (string, string) {
		a, b, _, _, err := blockK.GetSigNames()
		if err != nil {
			t.Fatal(err)
		}
		return a, b
	}
	sigName, sigName2 := newNames()

	t.Run("replaced scheme's key in block k+1", func(t *testing.T) {
		owner := registeredStageBKey(t)
		fund(owner.addr)
		key := secondaryKey(t)
		tx := vouchedBy(t, owner.addr, key, false, owner, true)
		if tx.Verify(sigName, sigName2, false, true) {
			t.Fatal("Verify accepted the replaced scheme's key against the replacing block")
		}
		if err := applyKeyBlock(t, tx, 201, blockK); err == nil || spareRegistered(owner.addr, key) {
			t.Fatal("block k+1 registered a key of the scheme block k replaced")
		}
	})
	t.Run("replaced scheme's key in block k itself", func(t *testing.T) {
		owner := registeredStageBKey(t)
		fund(owner.addr)
		key := secondaryKey(t)
		if err := applyKeyBlock(t, vouchedBy(t, owner.addr, key, false, owner, true), 200, beforeK); err != nil || !spareRegistered(owner.addr, key) {
			t.Fatalf("block k, judged against its parent, refused the spare scheme's key: %v", err)
		}
	})
	t.Run("new scheme's key in block k+1", func(t *testing.T) {
		owner := registeredStageBKey(t)
		fund(owner.addr)
		key := schemeKey(t, next, false)
		tx := vouchedBy(t, owner.addr, key, false, owner, true)
		if !tx.Verify(sigName, sigName2, false, true) {
			t.Fatal("Verify refused the new scheme's key against the replacing block")
		}
		if err := applyKeyBlock(t, tx, 201, blockK); err != nil || !spareRegistered(owner.addr, key) {
			t.Fatalf("block k+1 refused a key of the scheme block k brought in: %v", err)
		}
	})
}

// A pause is not a replacement: the slot keeps its scheme, so its key length
// stays valid (a pure self-registration of the paused primary's key is the
// committed-spare/unpublished-key business of Verify, not of the length).
func TestGOV04PauseChangesNoLength(t *testing.T) {
	logger.InitLogger()
	owner := registeredStageBKey(t)
	fund(owner.addr)
	_, spare := liveCfg(t)
	pausedParent := blockWithEnc(299, encCfg(t, common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength(), true), spare)
	sigName, sigName2, _, _, err := pausedParent.GetSigNames()
	if err != nil {
		t.Fatal(err)
	}
	if !common.IsValidPubKeyLength(common.PubKeyLength(), true, sigName, sigName2) ||
		!common.IsValidPubKeyLength(common.PubKeyLength2(), false, sigName, sigName2) {
		t.Fatal("a pause changed the key length of a slot")
	}
	key := freshPrimaryKey(t)
	if err := applyKeyBlock(t, vouchedBy(t, owner.addr, key, true, *owner.spare, false), 300, pausedParent); err != nil {
		t.Fatalf("a key of the paused primary's scheme was refused its length: %v", err)
	}
}

// The address reveal's OLD key belongs to a scheme the chain retired and is
// named in OptData: it is judged against that scheme (liboqs, by name), not
// against the slot's scheme as of the parent - here one of another length.
// The new key it registers is judged against the parent like any other.
func TestGOV04AddressRevealOldKeyOfARetiredSchemeOfAnotherLength(t *testing.T) {
	logger.InitLogger()
	const retired = "Falcon-1024"
	if common.SigName() == retired || common.SigName2() == retired {
		t.Skipf("the test network runs %s", retired)
	}
	o := newAddressOpening(t)
	if err := pubkeys.RecordRetiredScheme(0, retired); err != nil {
		t.Fatal(err)
	}
	o.scheme = retired
	o.old = schemeKey(t, retired, true)
	if common.IsValidPubKeyLength(len(o.old.pub), true, common.SigName(), common.SigName2()) ||
		common.IsValidPubKeyLength(len(o.old.pub), false, common.SigName(), common.SigName2()) {
		t.Fatalf("setup: %s keys have a length of a scheme in force", retired)
	}
	o.id = common.IdentityAddress(o.old.addr, o.partner.addr)
	fund(o.id)
	o.bind(t, o.old.pub, o.newKey.addr, common.RecoveryBindDelayBlocks)
	if !verifyNow(o.reveal(t, o.old, o.oldSignature(t, o.old), o.newKey)) {
		t.Fatalf("an address reveal of a retired %s key was refused", retired)
	}
	// The old key must be a key of the scheme it names.
	o2 := newAddressOpening(t)
	if err := pubkeys.RecordRetiredScheme(0, retired); err != nil {
		t.Fatal(err)
	}
	o2.scheme = retired // o2.old is a Falcon-512 key
	o2.bind(t, o2.old.pub, o2.newKey.addr, common.RecoveryBindDelayBlocks)
	if verifyNow(o2.reveal(t, o2.old, o2.oldSignature(t, o2.old), o2.newKey)) {
		t.Fatalf("an address reveal naming %s for a key of another scheme was accepted", retired)
	}
	// The NEW key of a reveal is judged against the parent's slot.
	o3 := newAddressOpening(t)
	stale := schemeKey(t, "MAYO-1", false)
	o3.newKey = stale
	o3.bind(t, o3.old.pub, o3.newKey.addr, common.RecoveryBindDelayBlocks)
	if verifyNow(o3.reveal(t, o3.old, o3.oldSignature(t, o3.old), o3.newKey)) {
		t.Fatal("an address reveal registered a new key of no scheme in force")
	}
}
