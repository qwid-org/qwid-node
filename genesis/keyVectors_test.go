package genesis

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// checkKeyVectors checks the stage 2B vectors of docs/chain-tag-vectors.md
// (section "Identities and key registration") against the production
// functions. It runs inside TestChainTagVectorsDocumentMatchesCode, after the
// pinned ChainTag is set and with a temporary registry open.
func checkKeyVectors(t *testing.T, tag [32]byte, get func(string, int) []byte, same func(string, []byte)) {
	t.Helper()
	addr := func(label string) common.Address {
		t.Helper()
		var a common.Address
		if err := a.Init(get(label, common.AddressLength)); err != nil {
			t.Fatal(err)
		}
		return a
	}

	// Identity address.
	first, second := addr("identity_first_key_id"), addr("identity_second_key_id")
	fs := common.IdentityAddress(first, second)
	sf := common.IdentityAddress(second, first)
	same("identity_address_first_second", fs.GetBytes())
	same("identity_address_second_first", sf.GetBytes())
	same("identity_preimage", bytes.Join([][]byte{lb("QWID-identity-v1"), first.GetBytes(), second.GetBytes()}, nil))
	if fs.ByteValue == sf.ByteValue {
		t.Fatal("the order of the two key ids must matter")
	}
	if !common.ProvesIdentity(fs, first, second) || !common.ProvesIdentity(fs, second, first) {
		t.Fatal("either key with its partner must prove the identity")
	}
	if common.ProvesIdentity(fs, first, first) || common.ProvesIdentity(fs, first, common.Address{}) {
		t.Fatal("a key is no partner of itself and a zero partner proves nothing")
	}

	// Opening: the commitment registration of an unopened identity.
	partner, commit := addr("opening_partner_key_id"), addr("opening_recovery_commitment")
	rcp, optP := transactionsDefinition.CommitmentRegistration(partner, nil)
	same("opening_recipient", rcp.GetBytes())
	same("opening_optdata_partner_only", optP)
	_, optPC := transactionsDefinition.CommitmentRegistration(partner, commit.GetBytes())
	same("opening_optdata_with_commitment", optPC)

	// Address reveal: next || spare || partner || LB(scheme) || LB(oldPub) || LB(oldSig).
	rev := transactionsDefinition.AddressReveal{
		Next: addr("reveal_next"), Spare: addr("reveal_spare"), Partner: addr("reveal_partner"),
		OldScheme: string(get("reveal_old_scheme", -1)), OldPub: get("reveal_old_pub", -1), OldSig: get("reveal_old_sig", -1),
	}
	optR := transactionsDefinition.BuildAddressRevealOptData(rev)
	same("address_reveal_optdata", optR)
	back, err := transactionsDefinition.ParseAddressReveal(optR)
	if err != nil || back.Next != rev.Next || back.Spare != rev.Spare || back.Partner != rev.Partner ||
		back.OldScheme != rev.OldScheme || !bytes.Equal(back.OldPub, rev.OldPub) || !bytes.Equal(back.OldSig, rev.OldSig) {
		t.Fatalf("the address reveal does not round-trip: %+v, %v", back, err)
	}

	// Key possession and the vouched registration's recipient.
	ident, key := addr("possession_identity"), addr("possession_key_id")
	same("possession_preimage", bytes.Join([][]byte{lb("QWID-key-pop-v1"), tag[:], ident.GetBytes(), key.GetBytes()}, nil))
	msg, err := common.KeyPossessionMessage(ident, key)
	if err != nil {
		t.Fatal(err)
	}
	same("possession_message", msg)
	same("key_register_recipient", common.KeyRegisterAddress.GetBytes())

	// Registration record (height 8 bytes LE, then the slot mask for a
	// voidable key) and a scheme-break entry (height, mask) as stored.
	var k common.Address
	k.ByteValue[0] = 0x77
	if err := pubkeys.StoreRegistration(k, 1000, pubkeys.Slot2); err != nil {
		t.Fatal(err)
	}
	same("registration_record_slot2", mustRead(pubkeys.RegistrationRecord(k)))
	if err := pubkeys.StoreRegistration(k, 1000, pubkeys.NotVoidable); err != nil {
		t.Fatal(err)
	}
	same("registration_record_not_voidable", mustRead(pubkeys.RegistrationRecord(k)))
	if err := pubkeys.DropSchemeBreaksAbove(-1); err != nil {
		t.Fatal(err)
	}
	if err := pubkeys.RecordSchemeBreak(1000, pubkeys.BothSlots); err != nil {
		t.Fatal(err)
	}
	stored, err := database.MainDB.Get(common.SchemeBreaksDBPrefix[:])
	if err != nil {
		t.Fatal(err)
	}
	same("scheme_break_entry", stored)
}
