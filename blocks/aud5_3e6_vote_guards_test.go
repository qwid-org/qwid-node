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

// TestReplacementWithRetiredKeyLengthRefused (section 8b, E3): a
// replacement whose public-key length equals the replaced scheme's, the
// other slot's or that of any scheme the chain retired by the parent is
// refused in either slot - A -> B -> A' included.
func TestReplacementWithRetiredKeyLengthRefused(t *testing.T) {
	logger.InitLogger()
	withTempRegistry(t)
	// A -> B: ML-DSA-44 was the primary and was replaced at 50.
	if err := pubkeys.RecordRetiredScheme(50, "ML-DSA-44"); err != nil {
		t.Fatal(err)
	}
	pausedPrimary := blockWithEnc(99, schemeCfg(t, "Falcon-padded-1024", true), schemeCfg(t, "MAYO-2", false))
	livePrimary := blockWithEnc(99, schemeCfg(t, "Falcon-padded-1024", false), schemeCfg(t, "MAYO-2", true))
	// B -> A': Dilithium2 has ML-DSA-44's key length (1,312).
	requireRefusedEverywhere(t, "Dilithium2 as primary after ML-DSA-44 retired", pausedPrimary, schemeCfg(t, "Dilithium2", true), true, errUsedKeyLength)
	requireRefusedEverywhere(t, "Dilithium2 as spare after ML-DSA-44 retired", livePrimary, schemeCfg(t, "Dilithium2", true), false, errUsedKeyLength)
	// The retired scheme itself comes back no more than its twin.
	requireRefusedEverywhere(t, "ML-DSA-44 back as primary", pausedPrimary, schemeCfg(t, "ML-DSA-44", true), true, errUsedKeyLength)

	// As of the parent: a scheme retired by the block itself or later does
	// not count yet (here a PS entry at 100 for a block at 100).
	if err := pubkeys.RecordRetiredScheme(100, "ML-DSA-65"); err != nil {
		t.Fatal(err)
	}
	requireShapeAccepted(t, "Dilithium3 before ML-DSA-65's retirement is in the parent", pausedPrimary, schemeCfg(t, "Dilithium3", true), true)
	after := blockWithEnc(100, schemeCfg(t, "Falcon-padded-1024", true), schemeCfg(t, "MAYO-2", false))
	requireRefusedEverywhere(t, "Dilithium3 once ML-DSA-65 is retired", after, schemeCfg(t, "Dilithium3", true), true, errUsedKeyLength)

	// The REPLACED scheme's own length: ML-DSA-87 paused, replaced by
	// Dilithium5 (2,592 both).
	replaced := blockWithEnc(99, schemeCfg(t, "ML-DSA-87", true), schemeCfg(t, "MAYO-2", false))
	requireRefusedEverywhere(t, "Dilithium5 replacing ML-DSA-87", replaced, schemeCfg(t, "Dilithium5", true), true, errUsedKeyLength)
	replacedSpare := blockWithEnc(99, schemeCfg(t, "Falcon-padded-1024", false), schemeCfg(t, "OV-Ip-pkc", true))
	requireRefusedEverywhere(t, "OV-Ip-pkc-skc replacing the spare OV-Ip-pkc", replacedSpare, schemeCfg(t, "OV-Ip-pkc-skc", true), false, errUsedKeyLength)

	// The other slot's length (today's rule, now this error).
	otherSlot := blockWithEnc(99, schemeCfg(t, "Falcon-padded-1024", true), schemeCfg(t, "Dilithium5", false))
	requireRefusedEverywhere(t, "ML-DSA-87 as primary beside a Dilithium5 spare", otherSlot, schemeCfg(t, "ML-DSA-87", true), true, errUsedKeyLength)

	// Another family passes.
	requireShapeAccepted(t, "MAYO-3 as primary", pausedPrimary, schemeCfg(t, "MAYO-3", true), true)
	requireShapeAccepted(t, "MAYO-5 as spare", livePrimary, schemeCfg(t, "MAYO-5", true), false)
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

// Every pair of fixed-length schemes sharing a public-key length (the
// table of the design's section 8b): each is refused as the other's
// replacement.
func TestCollidingFamiliesRefuseEachOther(t *testing.T) {
	logger.InitLogger()
	withTempRegistry(t)
	byLen := map[int][]string{}
	for _, n := range oqs.FixedLengthSignatureSchemes {
		if _, err := oqs.GenerateBytesFromParams(n, 1, 1, 1, true); err != nil {
			continue // a name no header config can carry (over 20 bytes)
		}
		l, err := oqs.PubKeyLength(n)
		if err != nil {
			t.Skipf("liboqs has no %s: %v", n, err)
		}
		byLen[l] = append(byLen[l], n)
	}
	pairs := 0
	for _, names := range byLen {
		for _, a := range names {
			for _, b := range names {
				if a == b {
					continue
				}
				parent := blockWithEnc(99, schemeCfg(t, "Falcon-padded-1024", false), schemeCfg(t, a, true))
				if _, err := checkEncryptionChangeShape(schemeCfg(t, b, true), parent, false, 100); !errors.Is(err, errUsedKeyLength) {
					t.Errorf("spare %s replaced by %s: %v, want errUsedKeyLength", a, b, err)
				}
				pairs++
			}
		}
	}
	if pairs == 0 {
		t.Fatal("no colliding pair found")
	}
}
