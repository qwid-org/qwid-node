package blocks

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/pubkeys"
)

// KEYS-13, fix round 1: a key vouched for by a key that is itself voidable
// and young inherits that key's slots. Otherwise a forger of the spare
// vouches a primary key Kx in (slot 2), uses Kx to vouch Ky in (slot 1), and
// a spare replacement voids Kx while Ky keeps signing for the victim.

// chainedPrimary registers Ky into identity at height, vouched for by a
// primary signature of voucher (the identity's newest primary key).
func chainedPrimary(t *testing.T, identity common.Address, voucher stageBKey, height int64) stageBKey {
	t.Helper()
	ky := freshPrimaryKey(t)
	applyRegistration(t, vouchedBy(t, identity, ky, true, voucher, true), height)
	if !bytes.Equal(primaryAsOf(t, identity, height), ky.pub) {
		t.Fatal("setup: the chained key is not the identity's newest primary key")
	}
	return ky
}

func TestVouchingThroughAVoidableKeyInheritsItsSlots(t *testing.T) {
	logger.InitLogger()
	t.Run("young voucher", func(t *testing.T) {
		v := registeredStageBKey(t)
		fund(v.addr)
		kx := rekeyed(t, v, false) // 100, vouched for by the spare: mask 2
		ky := chainedPrimary(t, v.addr, kx, 150)
		if got := mustRead(pubkeys.VoucherSlots(ky.addr.GetBytes())); got != pubkeys.BothSlots {
			t.Fatalf("a key vouched for by a young spare-vouched key carries slots %d, want 3", got)
		}
		replaceSpareAt(t, 151)
		got := primaryAsOf(t, v.addr, 151)
		if bytes.Equal(got, kx.pub) || bytes.Equal(got, ky.pub) {
			t.Fatal("a spare replacement left a key standing on a spare signature through its voucher")
		}
		if !bytes.Equal(got, v.pub) {
			t.Fatal("the identity's own primary key is not in force after the break")
		}
	})
	t.Run("matured voucher", func(t *testing.T) {
		v := registeredStageBKey(t)
		fund(v.addr)
		kx := rekeyed(t, v, false)
		at := 100 + common.RecoveryCommitMaturityBlocks
		ky := chainedPrimary(t, v.addr, kx, at)
		if got := mustRead(pubkeys.VoucherSlots(ky.addr.GetBytes())); got != pubkeys.Slot1 {
			t.Fatalf("a key vouched for by a matured key carries slots %d, want 1", got)
		}
		replaceSpareAt(t, at+1)
		if !bytes.Equal(primaryAsOf(t, v.addr, at+1), ky.pub) {
			t.Fatal("a key vouched for by a matured voucher was voided by a spare replacement")
		}
	})
	// Final fix wave N4: the boundary. One block short of the voucher's
	// maturity the mask is still inherited, and the spare replacement in the
	// next block voids the chained key (the voucher itself has matured by
	// then and stands).
	t.Run("voucher one block short of maturity", func(t *testing.T) {
		v := registeredStageBKey(t)
		fund(v.addr)
		kx := rekeyed(t, v, false)
		at := 100 + common.RecoveryCommitMaturityBlocks - 1
		ky := chainedPrimary(t, v.addr, kx, at)
		if got := mustRead(pubkeys.VoucherSlots(ky.addr.GetBytes())); got != pubkeys.BothSlots {
			t.Fatalf("a key vouched for by a voucher at maturity-1 carries slots %d, want 3", got)
		}
		replaceSpareAt(t, at+1)
		if got := primaryAsOf(t, v.addr, at+1); bytes.Equal(got, ky.pub) {
			t.Fatal("a spare replacement left standing a key vouched for by a voucher one block short of maturity")
		}
		if !mustRead(pubkeys.VoidedAsOf(ky.addr.GetBytes(), at+1)) || mustRead(pubkeys.VoidedAsOf(kx.addr.GetBytes(), at+1)) {
			t.Fatal("want the chained key void and its matured voucher standing")
		}
	})
	t.Run("non-voidable voucher", func(t *testing.T) {
		v := registeredStageBKey(t)
		fund(v.addr)
		ky := chainedPrimary(t, v.addr, v, 150) // v's own key: no record, never voidable
		if got := mustRead(pubkeys.VoucherSlots(ky.addr.GetBytes())); got != pubkeys.Slot1 {
			t.Fatalf("a key vouched for by a non-voidable key carries slots %d, want 1", got)
		}
	})
}

// An operator whose only current primary key was vouched for by a young
// spare-vouched key does not count for the spare-replacement guard.
func TestInheritedSlotBlocksSpareReplacementGuard(t *testing.T) {
	logger.InitLogger()
	for _, c := range []struct {
		name     string
		kxSlots  byte
		survives bool
	}{
		{"voucher vouched for by the spare", pubkeys.Slot2, false},
		{"voucher vouched for by the primary", pubkeys.Slot1, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			primaryOnlyStageBKey(t) // fresh registry
			id := testAddress(7)
			kx := freshPrimaryKey(t)
			if err := registerPubKey(enclosed(t, kx, id, true), 100, c.kxSlots, common.SigName(), common.SigName2()); err != nil {
				t.Fatal(err)
			}
			chainedPrimary(t, id, kx, 150)
			primary, spare := liveCfg(t)
			want := replacementSpare(t)
			b := blockWithEnc(152, primary, want)
			b.BaseBlock.BaseHeader.OperatorAccount = id
			err := checkPauseLeavesRegisteredKey(b, blockWithEnc(151, primary, spare), want, false)
			if (err == nil) != c.survives {
				t.Fatalf("producer check: %v, want surviving=%v", err, c.survives)
			}
			hasKey := operatorHasKeySurvivingSpareBreak(151, 152)
			if hasKey(id, true, common.PubKeyLength()) != c.survives {
				t.Fatalf("quorum predicate disagrees, want surviving=%v", c.survives)
			}
		})
	}
}

// A rewind of a revival puts back the revived key's record, slots included.
func TestRewindRestoresTheRevivedKeysSlotsExactly(t *testing.T) {
	logger.InitLogger()
	v := registeredStageBKey(t)
	fund(v.addr)
	kx := rekeyed(t, v, false)
	ky := chainedPrimary(t, v.addr, kx, 150)
	before := mustRead(pubkeys.RegistrationRecord(ky.addr))
	if len(before) != 9 || before[8] != pubkeys.BothSlots {
		t.Fatalf("setup: record %x, want height 150 with slots 3", before)
	}
	replaceSpareAt(t, 151)
	if err := registerPubKey(enclosed(t, ky, v.addr, true), 200, pubkeys.NotVoidable, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
	UnregisterPubKeysAboveHeight(151, 200)
	if after := mustRead(pubkeys.RegistrationRecord(ky.addr)); !bytes.Equal(after, before) {
		t.Fatalf("after the rewind the record is %x, want %x", after, before)
	}
}
