package blocks

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/pubkeys"
)

// Stage 2B, KEYS-13 (design section 5): a break voids only the keys vouched
// for by a signature of the slot it broke. Before, a spare replacement voided
// every recently vouched key in both slots - the live primary keys a re-keyed
// validator set signs with included.

func liveCfg(t *testing.T) (primary, spare []byte) {
	t.Helper()
	primary = encCfg(t, common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength(), false)
	spare = encCfg(t, common.SigName2(), common.PubKeyLength2(), common.PrivateKeyLength2(), common.SignatureLength2(), false)
	return primary, spare
}

// replacementSpare is a spare config other than the current schemes,
// arriving paused as a replacement must.
func replacementSpare(t *testing.T) []byte {
	t.Helper()
	if common.SigName() == "Falcon-padded-1024" || common.SigName2() == "Falcon-padded-1024" {
		t.Skip("the test network already runs Falcon-padded-1024")
	}
	return falconPadded1024(t, true)
}

// replaceSpareAt applies the maintenance of a block at height that replaces
// the spare while the primary stays live.
func replaceSpareAt(t *testing.T, height int64) {
	defer account.TakeWriterForTest()()

	t.Helper()
	primary, spare := liveCfg(t)
	applyRecoveryMaintenance(blockWithEnc(height, primary, replacementSpare(t)), blockWithEnc(height-1, primary, spare))
}

func primaryAsOf(t *testing.T, id common.Address, asOf int64) []byte {
	t.Helper()
	pk, err := pubkeys.LoadPubKeyWithPrimaryOfLengthAsOf(id, true, common.PubKeyLength(), asOf)
	if err != nil {
		return nil
	}
	return pk.GetBytes()
}

// rekeyed is a validator's new primary key, registered at height 100 by a
// vouched registration signed in voucherPrimary's slot (the transaction's
// signature, as ProcessBlockPubKey records it).
func rekeyed(t *testing.T, v stageBKey, voucherPrimary bool) stageBKey {
	t.Helper()
	key := freshPrimaryKey(t)
	signer := v
	if !voucherPrimary {
		signer = *v.spare
	}
	applyRegistration(t, vouchedBy(t, v.addr, key, true, signer, voucherPrimary), 100)
	if !bytes.Equal(primaryAsOf(t, v.addr, 100), key.pub) {
		t.Fatal("setup: the vouched primary key is not the identity's newest")
	}
	return key
}

func TestPrimaryVouchedKeySurvivesASpareReplacement(t *testing.T) {
	logger.InitLogger()
	v := registeredStageBKey(t)
	fund(v.addr)
	key := rekeyed(t, v, true)
	if got := mustRead(pubkeys.VoucherSlots(key.addr.GetBytes())); got != pubkeys.Slot1 {
		t.Fatalf("voucher slot %d recorded for a primary-signed registration, want 1", got)
	}
	replaceSpareAt(t, 101)
	if !bytes.Equal(primaryAsOf(t, v.addr, 101), key.pub) {
		t.Fatal("a spare replacement voided a key the primary vouched for")
	}
}

func TestSpareVouchedKeyIsVoidedByASpareReplacement(t *testing.T) {
	logger.InitLogger()
	v := registeredStageBKey(t)
	fund(v.addr)
	key := rekeyed(t, v, false)
	if got := mustRead(pubkeys.VoucherSlots(key.addr.GetBytes())); got != pubkeys.Slot2 {
		t.Fatalf("voucher slot %d recorded for a spare-signed registration, want 2", got)
	}
	replaceSpareAt(t, 101)
	if bytes.Equal(primaryAsOf(t, v.addr, 101), key.pub) {
		t.Fatal("a key vouched for by the replaced spare survived its replacement")
	}
	if !bytes.Equal(primaryAsOf(t, v.addr, 100), key.pub) {
		t.Fatal("the registry as of the block before the break changed")
	}
}

func TestPauseVoidsOnlyPrimaryVouchedKeys(t *testing.T) {
	logger.InitLogger()
	v := registeredStageBKey(t)
	fund(v.addr)
	bySpare := rekeyed(t, v, false)
	// A new spare vouched for by the primary, in the same block.
	byPrimary := secondaryKey(t)
	applyRegistration(t, vouchedBy(t, v.addr, byPrimary, false, v, true), 100)

	pausePrimaryAt(t, 101)

	if bytes.Equal(secondaryAsOf(t, v.addr, 101), byPrimary.pub) {
		t.Fatal("a spare vouched for by the paused primary survived the pause")
	}
	if !bytes.Equal(secondaryAsOf(t, v.addr, 101), v.spare.pub) {
		t.Fatal("the validator's settled spare is not in force after the pause")
	}
	if !bytes.Equal(primaryAsOf(t, v.addr, 101), bySpare.pub) {
		t.Fatal("a pause of the primary voided a key the live spare vouched for")
	}
}

func TestUnreadableConfigBreaksBothSlots(t *testing.T) {
	defer account.TakeWriterForTest()()

	logger.InitLogger()
	v := registeredStageBKey(t)
	fund(v.addr)
	bySpare := rekeyed(t, v, false)
	byPrimary := secondaryKey(t)
	applyRegistration(t, vouchedBy(t, v.addr, byPrimary, false, v, true), 100)

	primary, spare := liveCfg(t)
	garbled := blockWithEnc(101, []byte{0xff}, spare)
	parent := blockWithEnc(100, primary, spare)
	if got := brokenSlots(garbled, parent); got != pubkeys.BothSlots {
		t.Fatalf("an unreadable config broke slots %d, want both", got)
	}
	applyRecoveryMaintenance(garbled, parent)
	if bytes.Equal(primaryAsOf(t, v.addr, 101), bySpare.pub) || bytes.Equal(secondaryAsOf(t, v.addr, 101), byPrimary.pub) {
		t.Fatal("an unreadable config did not void the keys vouched for in both slots")
	}
}

func TestBrokenSlotsOfEachChange(t *testing.T) {
	logger.InitLogger()
	cases := []struct {
		name        string
		parent, blk Block
		want        byte
	}{
		{"pause of the live primary", blockWithEnc(1, falcon512(t, false), mayo5(t)), blockWithEnc(2, falcon512(t, true), mayo5(t)), pubkeys.Slot1},
		{"replacement of the spare", blockWithEnc(1, falcon512(t, false), mayo5(t)), blockWithEnc(2, falcon512(t, false), falconPadded1024(t, true)), pubkeys.Slot2},
		{"replacement of a paused primary", blockWithEnc(1, falcon512(t, true), mayo5(t)), blockWithEnc(2, falconPadded1024(t, true), mayo5(t)), 0},
		{"un-pause", blockWithEnc(1, falconPadded1024(t, true), mayo5(t)), blockWithEnc(2, falconPadded1024(t, false), mayo5(t)), 0},
		{"no change", blockWithEnc(1, falcon512(t, false), mayo5(t)), blockWithEnc(2, falcon512(t, false), mayo5(t)), 0},
	}
	for _, c := range cases {
		if got := brokenSlots(c.blk, c.parent); got != c.want {
			t.Errorf("%s: broke slots %d, want %d", c.name, got, c.want)
		}
	}
}

// The committed spare's own pure registration is never voidable; the same
// key vouched for by another key's signature is (the shape decides).
func TestVouchedCommittedSpareIsVoidable(t *testing.T) {
	logger.InitLogger()
	owner := primaryOnlyStageBKey(t)
	fund(owner.addr)
	spare := secondaryKey(t)
	acc := account.GetAccount(owner.addr.ByteValue, 0)
	acc.SpareCommit = spare.addr.ByteValue
	account.SetAccountForTest(acc)

	primary, spareCfg := liveCfg(t)
	parent := blockWithEnc(99, primary, spareCfg)
	vouched := vouchedBy(t, owner.addr, spare, false, owner, true)
	if got := keyRegistrationSlots(vouched, enclosed(t, spare, owner.addr, false), 100, parent); got != pubkeys.Slot1 {
		t.Fatalf("a vouched registration of the committed spare recorded voucher slot %d, want 1", got)
	}
	pure := pureRegistration(t, owner.addr, enclosed(t, spare, owner.addr, false), spare, false)
	if got := keyRegistrationSlots(pure, enclosed(t, spare, owner.addr, false), 100, parent); got != pubkeys.NotVoidable {
		t.Fatalf("the committed spare's own registration recorded voucher slot %d, want 0", got)
	}
}

func TestRewindTrimsNineByteBreakEntries(t *testing.T) {
	logger.InitLogger()
	v := registeredStageBKey(t)
	fund(v.addr)
	key := rekeyed(t, v, false)
	pausePrimaryAt(t, 101) // slot 1: the spare-vouched key stays
	replaceSpareAt(t, 102) // slot 2: it goes
	rec, err := database.MainDB.Get(common.SchemeBreaksDBPrefix[:])
	if err != nil || len(rec) != 18 || rec[8] != pubkeys.Slot1 || rec[17] != pubkeys.Slot2 {
		t.Fatalf("break record %x (%v), want two 9-byte entries with masks 1 and 2", rec, err)
	}
	if bytes.Equal(primaryAsOf(t, v.addr, 102), key.pub) {
		t.Fatal("setup: the spare replacement did not void the key")
	}
	UnregisterPubKeysAboveHeight(101, 102)
	rec, err = database.MainDB.Get(common.SchemeBreaksDBPrefix[:])
	if err != nil || len(rec) != 9 || common.GetInt64FromByte(rec[:8]) != 101 || rec[8] != pubkeys.Slot1 {
		t.Fatalf("after the rewind the break record is %x (%v), want the pause at 101 alone", rec, err)
	}
	if !bytes.Equal(primaryAsOf(t, v.addr, pubkeys.NoHeightLimit), key.pub) {
		t.Fatal("rewinding the spare replacement did not restore the key it voided")
	}
}

// A rewind below a key's registration AND its later revival (a voided key
// registered again) leaves exactly the state before both: no key record, no
// list entry, no registration record. Undone bottom up, the revival's undo
// put back a registration record of a key the first undo had removed.
func TestRewindBelowARegistrationAndItsRevivalLeavesNothing(t *testing.T) {
	for name, top := range map[string]int64{
		"per-height scan": 200,
		"journal sweep":   50 + journalPerHeightScanLimit + 1,
	} {
		t.Run(name, func(t *testing.T) {
			logger.InitLogger()
			v := registeredStageBKey(t)
			fund(v.addr)
			key := plantedSpare(t, v) // registered at 100, vouched by the primary
			pausePrimaryAt(t, 101)    // voided
			if err := registerPubKey(enclosed(t, key, v.addr, false), 200, pubkeys.NotVoidable, common.SigName(), common.SigName2()); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(secondaryAsOf(t, v.addr, 200), key.pub) {
				t.Fatal("setup: the revived key is not in force")
			}
			UnregisterPubKeysAboveHeight(50, top)
			if _, err := pubkeys.LoadPubKey(key.addr.GetBytes()); err == nil {
				t.Fatal("the key record outlived the rewind of its registration")
			}
			if mustRead(pubkeys.IsRegisteredUnder(v.addr, key.addr)) {
				t.Fatal("the list entry outlived the rewind of its registration")
			}
			if rec := mustRead(pubkeys.RegistrationRecord(key.addr)); rec != nil {
				t.Fatalf("an orphan registration record %x outlived the rewind", rec)
			}
			if !bytes.Equal(secondaryAsOf(t, v.addr, pubkeys.NoHeightLimit), v.spare.pub) {
				t.Fatal("the identity's own spare is not in force after the rewind")
			}
		})
	}
}

// TestPrimaryPauseAfterSpareReplacementVoidsPrimaryVouchedSpareKey pins
// R3-KEYS-03 (CLAUDE.md "Known limits of stage 3E (4)"; the residual of
// KEYS-10 and KEYS-13): in the week after a spare replacement an identity's
// new spare key can only be vouched for by its primary, and a pause of that
// primary voids it, while a key the live spare vouched for survives. Only a
// matured recovery commitment gets such an identity out.
func TestPrimaryPauseAfterSpareReplacementVoidsPrimaryVouchedSpareKey(t *testing.T) {
	logger.InitLogger()
	v := registeredStageBKey(t)
	fund(v.addr)
	replaceSpareAt(t, 99)
	bySpare := rekeyed(t, v, false) // at 100
	byPrimary := secondaryKey(t)
	applyRegistration(t, vouchedBy(t, v.addr, byPrimary, false, v, true), 100)
	if !bytes.Equal(secondaryAsOf(t, v.addr, 100), byPrimary.pub) {
		t.Fatal("setup: the primary-vouched spare key is not the identity's newest")
	}

	pausePrimaryAt(t, 101)

	if bytes.Equal(secondaryAsOf(t, v.addr, 101), byPrimary.pub) {
		t.Fatal("the limit changed: a spare key the paused primary vouched for survived the pause")
	}
	if !bytes.Equal(primaryAsOf(t, v.addr, 101), bySpare.pub) {
		t.Fatal("a pause of the primary voided a key the live spare vouched for")
	}
}
