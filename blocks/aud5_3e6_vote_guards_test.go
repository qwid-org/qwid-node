package blocks

import (
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/pubkeys"
)

// Stage 3E section 8: the scheme-vote guards of checkEncryptionChangeShape,
// judged alike by the precheck (checkEncryptionSlotChanges, CheckBaseBlock),
// the binding check (VerifyEncryptionVotes) and the producer
// (EncryptionChangeRefusal).

// voteSites runs the three sites on one slot change of parent to want at
// parent's height + 1 and returns their errors: precheck, binding, producer.
func voteSites(t *testing.T, parent Block, want []byte, primary bool) (pre, bind, prod error) {
	t.Helper()
	h := parent.GetHeader().Height + 1
	e1, e2 := parent.GetHeader().Encryption1, parent.GetHeader().Encryption2
	if primary {
		e1 = want
	} else {
		e2 = want
	}
	blk := blockWithEnc(h, e1, e2)
	if err := GuardLocalFault(func() { _, pre = checkEncryptionSlotChanges(blk, parent) }); err != nil {
		pre = err
	}
	if err := GuardLocalFault(func() { bind = VerifyEncryptionVotes(blk, parent) }); err != nil {
		bind = err
	}
	prod = EncryptionChangeRefusal(nil, parent, want, primary, h, common.Address{})
	return pre, bind, prod
}

// requireRefusedEverywhere: the three sites refuse the change with target.
func requireRefusedEverywhere(t *testing.T, what string, parent Block, want []byte, primary bool, target error) {
	t.Helper()
	pre, bind, prod := voteSites(t, parent, want, primary)
	for site, err := range map[string]error{"precheck": pre, "binding": bind, "producer": prod} {
		if !errors.Is(err, target) {
			t.Errorf("%s: %s = %v, want %v", what, site, err, target)
		}
	}
}

// requireShapeAccepted: the shape rule takes the change (votes are the
// other checks' business).
func requireShapeAccepted(t *testing.T, what string, parent Block, want []byte, primary bool) {
	t.Helper()
	changed, err := checkEncryptionChangeShape(want, parent, primary, parent.GetHeader().Height+1)
	if err != nil || !changed {
		t.Errorf("%s: changed=%v err=%v, want an accepted change", what, changed, err)
	}
}

func TestPrimaryHandshakeBoundRule(t *testing.T) {
	for _, c := range []struct {
		pub, sig int
		ok       bool
	}{
		{common.MaxPrimaryPubKeyHandshakeBytes, common.MaxPrimarySchemeHandshakeBytes - common.MaxPrimaryPubKeyHandshakeBytes, true},
		{common.MaxPrimaryPubKeyHandshakeBytes + 1, 0, false},
		{15000, common.MaxPrimarySchemeHandshakeBytes - 15000, true},
		{15000, common.MaxPrimarySchemeHandshakeBytes - 15000 + 1, false},
		{897, 666, true},
	} {
		err := PrimaryHandshakeBoundRefusal("X", c.pub, c.sig)
		if c.ok != (err == nil) || (err != nil && !errors.Is(err, errPrimaryHandshakeBound)) {
			t.Errorf("pub %d sig %d: %v, want ok=%v", c.pub, c.sig, err, c.ok)
		}
	}
}

// TestPrimaryReplacementHandshakeBounds (section 8a): a primary replacement
// by a scheme whose public key, or key and signature, do not fit the P2P
// handshake frame is refused at every site; the spare is not bounded.
func TestPrimaryReplacementHandshakeBounds(t *testing.T) {
	logger.InitLogger()
	withTempRegistry(t)
	pausedPrimary := blockWithEnc(99, schemeCfg(t, "Falcon-padded-512", true), schemeCfg(t, "MAYO-2", false))
	for _, name := range []string{
		"cross-rsdp-128-fast", // pub 77 + sig 18,432 > 15,251
		"OV-Ip-pkc",           // pub 43,576 > 15,131
		"OV-Is-pkc",           // pub 66,576
	} {
		requireRefusedEverywhere(t, name+" as primary", pausedPrimary, schemeCfg(t, name, true), true, errPrimaryHandshakeBound)
	}
	// Within both bounds: cross-rsdp-128-small (77 + 12,432).
	requireShapeAccepted(t, "cross-rsdp-128-small as primary", pausedPrimary, schemeCfg(t, "cross-rsdp-128-small", true), true)
	// The spare is not bounded: only slot 1 travels in the handshake.
	livePrimary := blockWithEnc(99, schemeCfg(t, "Falcon-padded-512", false), schemeCfg(t, "MAYO-2", true))
	requireShapeAccepted(t, "cross-rsdp-128-fast as spare", livePrimary, schemeCfg(t, "cross-rsdp-128-fast", true), false)
	requireRefusedEverywhere(t, "OV-Ip-pkc as spare", livePrimary, schemeCfg(t, "OV-Ip-pkc", true), false, errExcludedScheme)
}

// TestRetiredSchemeNameNeverReturns (protocol 3G-1, replacing the key-length
// rule of stage 3E section 8b): a replacement is refused when its scheme is
// the other slot's or one the chain retired by the parent - in either slot,
// A -> B -> A included. A scheme of the same key length under ANOTHER name is
// a different scheme: its keys have other ids, so it may follow.
func TestRetiredSchemeNameNeverReturns(t *testing.T) {
	logger.InitLogger()
	withTempRegistry(t)
	// A -> B: ML-DSA-44 was the primary and was replaced at 50.
	if err := pubkeys.RecordRetiredScheme(50, "ML-DSA-44"); err != nil {
		t.Fatal(err)
	}
	pausedPrimary := blockWithEnc(99, schemeCfg(t, "Falcon-padded-1024", true), schemeCfg(t, "MAYO-2", false))
	livePrimary := blockWithEnc(99, schemeCfg(t, "Falcon-padded-1024", false), schemeCfg(t, "MAYO-2", true))
	// B -> A: the retired scheme itself never comes back, in either slot.
	requireRefusedEverywhere(t, "ML-DSA-44 back as primary", pausedPrimary, schemeCfg(t, "ML-DSA-44", true), true, errUsedSchemeName)
	requireRefusedEverywhere(t, "ML-DSA-44 back as spare", livePrimary, schemeCfg(t, "ML-DSA-44", true), false, errUsedSchemeName)
	// Dilithium2 has ML-DSA-44's key length (1,312) and another name.
	requireShapeAccepted(t, "Dilithium2 as primary after ML-DSA-44 retired", pausedPrimary, schemeCfg(t, "Dilithium2", true), true)
	requireShapeAccepted(t, "Dilithium2 as spare after ML-DSA-44 retired", livePrimary, schemeCfg(t, "Dilithium2", true), false)

	// As of the parent: a scheme retired by the block itself or later does
	// not count yet (here a PS entry at 100 for a block at 100).
	if err := pubkeys.RecordRetiredScheme(100, "ML-DSA-65"); err != nil {
		t.Fatal(err)
	}
	requireShapeAccepted(t, "ML-DSA-65 before its retirement is in the parent", pausedPrimary, schemeCfg(t, "ML-DSA-65", true), true)
	after := blockWithEnc(100, schemeCfg(t, "Falcon-padded-1024", true), schemeCfg(t, "MAYO-2", false))
	requireRefusedEverywhere(t, "ML-DSA-65 once it is retired", after, schemeCfg(t, "ML-DSA-65", true), true, errUsedSchemeName)

	// The other slot's scheme: one name never runs in both slots.
	otherSlot := blockWithEnc(99, schemeCfg(t, "Falcon-padded-1024", true), schemeCfg(t, "ML-DSA-87", false))
	requireRefusedEverywhere(t, "ML-DSA-87 as primary beside an ML-DSA-87 spare", otherSlot, schemeCfg(t, "ML-DSA-87", true), true, errUsedSchemeName)
	otherSlot2 := blockWithEnc(99, schemeCfg(t, "ML-DSA-87", false), schemeCfg(t, "MAYO-2", true))
	requireRefusedEverywhere(t, "ML-DSA-87 as spare beside an ML-DSA-87 primary", otherSlot2, schemeCfg(t, "ML-DSA-87", true), false, errUsedSchemeName)
	// Its twin of the same key length (2,592) beside it is fine.
	requireShapeAccepted(t, "Dilithium5 as primary beside an ML-DSA-87 spare", otherSlot, schemeCfg(t, "Dilithium5", true), true)

	// Another family passes, as before.
	requireShapeAccepted(t, "MAYO-3 as primary", pausedPrimary, schemeCfg(t, "MAYO-3", true), true)
	requireShapeAccepted(t, "MAYO-5 as spare", livePrimary, schemeCfg(t, "MAYO-5", true), false)
}

// TestPauseAndUnpauseNotNameChecked: a pause or un-pause of the scheme in
// force is no replacement, so the name rule does not judge it - also when the
// scheme's own name stands in the retired list (it cannot on a real chain; the
// rule must still not read it for a non-replacement).
func TestPauseAndUnpauseNotNameChecked(t *testing.T) {
	logger.InitLogger()
	withTempRegistry(t)
	if err := pubkeys.RecordRetiredScheme(50, "Falcon-padded-1024"); err != nil {
		t.Fatal(err)
	}
	live := blockWithEnc(99, schemeCfg(t, "Falcon-padded-1024", false), schemeCfg(t, "MAYO-2", true))
	if changed, err := checkEncryptionChangeShape(schemeCfg(t, "Falcon-padded-1024", true), live, true, 100); err != nil || !changed {
		t.Fatalf("a pause of the live primary was judged by the name rule: changed=%v %v", changed, err)
	}
	paused := blockWithEnc(99, schemeCfg(t, "Falcon-padded-1024", true), schemeCfg(t, "MAYO-2", false))
	if changed, err := checkEncryptionChangeShape(schemeCfg(t, "Falcon-padded-1024", false), paused, true, 100); err != nil || !changed {
		t.Fatalf("an un-pause was judged by the name rule: changed=%v %v", changed, err)
	}
}

// TestRetiredReadFaultIsLocal: a replacement whose retired-scheme record
// cannot be read is a local fault at every site, never a verdict.
func TestRetiredReadFaultIsLocal(t *testing.T) {
	logger.InitLogger()
	withTempRegistry(t)
	pausedPrimary := blockWithEnc(99, schemeCfg(t, "Falcon-padded-512", true), schemeCfg(t, "MAYO-2", false))
	stop := failReadsFor(t, common.RetiredSchemesDBPrefix)
	requireRefusedEverywhere(t, "replacement under a PS fault", pausedPrimary, schemeCfg(t, "MAYO-3", true), true, ErrLocalStorage)
	stop()
	requireShapeAccepted(t, "the same replacement readable", pausedPrimary, schemeCfg(t, "MAYO-3", true), true)
}

// Every pair of roster schemes sharing a public-key length (Dilithium and
// ML-DSA of one level, the CROSS variants of one family and level, the two
// SPHINCS+ 128s variants): since protocol 3G-1 a key names its scheme, so each
// may replace the other.
func TestCollidingFamiliesMayFollowEachOther(t *testing.T) {
	logger.InitLogger()
	withTempRegistry(t)
	byLen := map[int][]string{}
	for _, n := range oqs.ProtocolSchemes() {
		l, err := oqs.PubKeyLength(n)
		if err != nil {
			t.Skipf("liboqs has no %s: %v", n, err)
		}
		byLen[l] = append(byLen[l], n)
	}
	pairs, sphincs := 0, false
	for _, names := range byLen {
		for _, a := range names {
			for _, b := range names {
				if a == b {
					continue
				}
				parent := blockWithEnc(99, schemeCfg(t, "Falcon-padded-1024", false), schemeCfg(t, a, true))
				if changed, err := checkEncryptionChangeShape(schemeCfg(t, b, true), parent, false, 100); err != nil || !changed {
					t.Errorf("spare %s replaced by %s: changed=%v %v, want accepted", a, b, changed, err)
				}
				pairs++
				sphincs = sphincs || (a == "SPHINCS+-SHA2-128s-simple" && b == "SPHINCS+-SHAKE-128s-simple")
			}
		}
	}
	if pairs == 0 || !sphincs {
		t.Fatalf("%d colliding pairs, the SPHINCS+ 128s pair among them: %v", pairs, sphincs)
	}
}
