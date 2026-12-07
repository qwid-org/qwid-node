package blocks

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Stage 2B, KEYS-09 (design section 3): a public key travels only in a
// registration, and a key joins an identity on another key's word only with
// its own proof of possession.

// possession is key's proof of possession for identity: key's signature, in
// the key's slot, over common.KeyPossessionMessage(identity, key id).
func possession(t *testing.T, identity common.Address, key stageBKey, primary bool) []byte {
	t.Helper()
	msg, err := common.KeyPossessionMessage(identity, key.addr)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := key.s.Sign(msg)
	if err != nil {
		t.Fatal(err)
	}
	flag := byte(1)
	if primary {
		flag = 0
	}
	return append([]byte{flag}, raw...)
}

// vouchedRegistration registers pk (whose holder made proof) into identity,
// signed by signer in the given slot.
func vouchedRegistration(t *testing.T, identity common.Address, pk common.PubKey, proof []byte, signer stageBKey, signPrimary bool) transactionsDefinition.Transaction {
	t.Helper()
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: identity, SendingTime: 1, Nonce: 8},
		TxData:  transactionsDefinition.TxData{Pubkey: pk},
		Height:  common.GetHeight(), GasPrice: 1,
	}
	tx.TxData.Recipient, tx.TxData.OptData = transactionsDefinition.VouchedRegistration(pk, proof)
	tx.GasUsage = tx.GasUsageEstimate()
	signIn(t, &tx, signer, signPrimary)
	return tx
}

// vouchedBy is the vouched registration of key (slot keyPrimary) into
// identity, with key's proof of possession, signed by signer.
func vouchedBy(t *testing.T, identity common.Address, key stageBKey, keyPrimary bool, signer stageBKey, signPrimary bool) transactionsDefinition.Transaction {
	t.Helper()
	return vouchedRegistration(t, identity, enclosed(t, key, identity, keyPrimary), possession(t, identity, key, keyPrimary), signer, signPrimary)
}

// anotherRegisteredKey is registeredStageBKey on the registry already set up
// (registeredStageBKey starts a fresh one).
func anotherRegisteredKey(t *testing.T) stageBKey {
	t.Helper()
	k := freshPrimaryKey(t)
	spare := secondaryKey(t)
	registerKey(t, enclosed(t, k, k.addr, true))
	registerKey(t, enclosed(t, spare, k.addr, false))
	k.spare = &spare
	return k
}

// vouch is the honest vouched registration of key (slot keyPrimary) into
// owner's identity, signed by owner's primary.
func vouch(t *testing.T, owner stageBKey, key stageBKey, keyPrimary bool) transactionsDefinition.Transaction {
	t.Helper()
	return vouchedBy(t, owner.addr, key, keyPrimary, owner, true)
}

func TestKeyOutsideARegistrationIsRefused(t *testing.T) {
	owner := registeredStageBKey(t)
	fund(owner.addr)
	fresh := secondaryKey(t)
	carrying := func(recipient common.Address, amount int64, opt []byte, pk common.PubKey) transactionsDefinition.Transaction {
		tx := transactionsDefinition.Transaction{
			TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: owner.addr, SendingTime: 1, Nonce: 3},
			TxData:  transactionsDefinition.TxData{Recipient: recipient, Amount: amount, OptData: opt, Pubkey: pk},
			Height:  common.GetHeight(), GasPrice: 1, GasUsage: 1_000_000,
		}
		owner.sign(t, &tx)
		return tx
	}
	newKey := enclosed(t, fresh, owner.addr, false)
	ownKey := enclosed(t, owner, owner.addr, true) // already registered to the sender
	for name, pk := range map[string]common.PubKey{"a new key": newKey, "the sender's own key": ownKey} {
		cases := map[string]transactionsDefinition.Transaction{
			"transfer":      carrying(testAddress(0x55), 1, nil, pk),
			"stake":         carrying(common.GetDelegatedAccountAddress(1), 1_000, nil, pk),
			"DEX order":     carrying(common.GetDelegatedAccountAddress(512+3), 0, common.GetByteInt64(1_000), pk),
			"contract call": carrying(testAddress(0x99), 0, []byte{0xa9, 0x05, 0x9c, 0xbb}, pk),
			"pure registration": func() transactionsDefinition.Transaction {
				return pureRegistration(t, owner.addr, pk, owner, true)
			}(),
		}
		for shape, tx := range cases {
			if verifyNow(tx) {
				t.Errorf("a %s carrying %s verified", shape, name)
			}
		}
	}
	// The same transfer without the key is fine: the refusal is the key.
	if !verifyNow(carrying(testAddress(0x55), 1, nil, common.PubKey{})) {
		t.Fatal("the plain transfer does not verify")
	}
}

func TestVouchedRegistrationNeedsProofOfPossession(t *testing.T) {
	owner := registeredStageBKey(t)
	fund(owner.addr)
	x := secondaryKey(t)
	pk := enclosed(t, x, owner.addr, false)

	cases := map[string][]byte{
		"no proof":          nil,
		"another key":       possession(t, owner.addr, secondaryKey(t), false),
		"another identity":  possession(t, testAddress(0x42), x, false),
		"the key's slot":    possession(t, owner.addr, x, true), // right signature, wrong slot flag
		"garbage signature": append([]byte{1}, make([]byte, 600)...),
	}
	for name, proof := range cases {
		if verifyNow(vouchedRegistration(t, owner.addr, pk, proof, owner, true)) {
			t.Errorf("a vouched registration with %s as its proof verified", name)
		}
	}
	right := vouchedRegistration(t, owner.addr, pk, possession(t, owner.addr, x, false), owner, true)
	if !verifyNow(right) {
		t.Fatal("a vouched registration with the key's proof of possession was refused")
	}
	if !right.IsVouchedRegistration() || !right.IsKeyRegistration() {
		t.Fatal("a vouched registration is not recognised as one")
	}

	// A key bound to another identity - voided or not - is not vouched in.
	other := anotherRegisteredKey(t)
	fund(owner.addr, other.addr)
	registerKey(t, enclosed(t, x, other.addr, false))
	if verifyNow(right) {
		t.Fatal("a key bound to another identity was vouched in")
	}
}

// The proof proves possession, not authority: it verifies whatever the pause
// flags say. The voucher's signature is the authority and needs a live scheme.
func TestProofOfPossessionIgnoresPause(t *testing.T) {
	owner := registeredStageBKey(t)
	fund(owner.addr)
	x := secondaryKey(t)
	pk := enclosed(t, x, owner.addr, false)
	proof := possession(t, owner.addr, x, false)

	byPrimary := vouchedRegistration(t, owner.addr, pk, proof, owner, true)
	if !byPrimary.Verify(common.SigName(), common.SigName2(), false, true) {
		t.Fatal("a key of the paused secondary scheme was refused although a live primary vouched for it")
	}
	if byPrimary.Verify(common.SigName(), common.SigName2(), true, false) {
		t.Fatal("a paused primary vouched a key in")
	}

	// A new primary key vouched by the live spare while the primary is paused:
	// the way a replacement primary key arrives.
	y := freshPrimaryKey(t)
	bySpare := vouchedRegistration(t, owner.addr, enclosed(t, y, owner.addr, true), possession(t, owner.addr, y, true), *owner.spare, false)
	if !bySpare.Verify(common.SigName(), common.SigName2(), true, false) {
		t.Fatal("the live spare could not vouch a primary key in while the primary is paused")
	}
}

func TestVouchedRegistrationIsFeeOnly(t *testing.T) {
	owner := primaryOnlyStageBKey(t) // no spare cover: only key registrations
	fund(owner.addr)
	x := secondaryKey(t)
	tx := vouch(t, owner, x, false)
	if !verifyNow(tx) {
		t.Fatal("a vouched registration did not pass the spare rule")
	}
	if tx.GasUsageEstimate() != tx.MinGasUsage() {
		t.Fatalf("a vouched registration declares EVM headroom: %d > %d", tx.GasUsageEstimate(), tx.MinGasUsage())
	}

	// From an escrow or multisig account it is not held and owes no hold fee.
	for _, acc := range []account.Account{
		{Address: owner.addr.ByteValue, Balance: 1_000_000_000, TransactionDelay: 60480},
		{Address: owner.addr.ByteValue, Balance: 1_000_000_000, MultiSignNumber: 1, MultiSignAddresses: [][common.AddressLength]byte{testAddress(0x01).ByteValue}},
	} {
		if got := transactionsDefinition.HeldPoolOf(tx, acc, true); got != transactionsDefinition.HeldNone {
			t.Fatalf("a vouched registration would be held (pool %d)", got)
		}
		if hold := transactionsDefinition.RequiredHoldFee(tx, acc, true); hold != 0 {
			t.Fatalf("a vouched registration owes a hold fee of %d", hold)
		}
	}

	// Applied, it costs the fee and moves nothing.
	acc := account.Accounts.AllAccounts[owner.addr.ByteValue]
	acc.TransactionDelay = 60480
	account.Accounts.AllAccounts[owner.addr.ByteValue] = acc
	t.Cleanup(func() { transactionsPool.PoolTxEscrow.Clear() })
	heldBefore := transactionsPool.PoolTxEscrow.NumberOfTransactions()
	before := balanceOf(t, owner.addr)
	fee, _ := tx.CalcFee()
	if err := ProcessTransaction(tx, 10, 0); err != nil {
		t.Fatal(err)
	}
	if got := balanceOf(t, owner.addr); got != before-fee {
		t.Fatalf("balance %d after a vouched registration, want %d (fee only)", got, before-fee)
	}
	if _, ok := account.GetAccountByAddressBytes(common.KeyRegisterAddress.GetBytes()); ok {
		t.Fatal("a vouched registration created an account at the key-register address")
	}
	if transactionsPool.PoolTxEscrow.NumberOfTransactions() != heldBefore {
		t.Fatal("a vouched registration from an escrow account was held")
	}
}

func TestBlockRegisteringOneKeyTwiceIsRefused(t *testing.T) {
	a := registeredStageBKey(t)
	b := anotherRegisteredKey(t)
	fund(a.addr, b.addr)
	x := secondaryKey(t)
	first := vouch(t, a, x, false)
	second := vouch(t, b, x, false)
	if !verifyNow(first) || !verifyNow(second) {
		t.Fatal("each registration alone must verify against the parent")
	}
	last := parentAt(t, common.GetHeight())
	if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, first, second)...), last, nil, true, NoAttestationSettlement(last)); err == nil ||
		!strings.Contains(err.Error(), "an earlier transaction") {
		t.Fatalf("a block registering one key in two transactions was not refused for it: %v", err)
	}
	kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{first, second}, common.GetHeight()+1)
	if len(kept) != 1 || kept[0].Hash != first.Hash {
		t.Fatalf("the producer filter kept %d registrations of one key, want the first only", len(kept))
	}
	if _, _, err := CheckBlockTransfers(childOf(last, first.Hash), last, nil, true, NoAttestationSettlement(last)); err != nil {
		t.Fatalf("a block registering the key once was refused: %v", err)
	}
}

// Task 1's open case: two openings of two different addresses built from one
// key - the owner's and a forger's - in one block. Each verifies against the
// parent; together they would register the key twice.
func TestTwoOpeningsOfOneKeyInABlockAreRefused(t *testing.T) {
	o := newOpeningIdentity(t)
	forger := openingIdentity{k1: o.k1, k2: secondaryKey(t)}
	forger.id = common.IdentityAddress(forger.k1.addr, forger.k2.addr)
	fund(o.id, forger.id)
	owners := o.opening(t, o.k1, true, o.k2.addr, nil, 1)
	forged := forger.opening(t, o.k1, true, forger.k2.addr, nil, 2)
	if !verifyNow(owners) || !verifyNow(forged) {
		t.Fatal("each opening alone must verify against the parent")
	}
	last := parentAt(t, common.GetHeight())
	if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, owners, forged)...), last, nil, true, NoAttestationSettlement(last)); err == nil ||
		!strings.Contains(err.Error(), "an earlier transaction") {
		t.Fatalf("a block with two openings of one key was not refused for it: %v", err)
	}
	kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{owners, forged}, common.GetHeight()+1)
	if len(kept) != 1 || kept[0].Hash != owners.Hash {
		t.Fatalf("the producer filter kept %d openings of one key, want the first only", len(kept))
	}
}

// A commitment change encloses a key already registered to its sender: it
// registers nothing and is not counted against another registration of that
// key... which cannot exist, the key being bound. Two commitment changes of
// one identity in a block are not refused on this ground.
func TestCommitmentChangeIsNoRegistration(t *testing.T) {
	owner := registeredStageBKey(t)
	fund(owner.addr)
	change := func(nonce int64) transactionsDefinition.Transaction {
		tx := transactionsDefinition.Transaction{
			TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: owner.addr, SendingTime: 1, Nonce: nonce},
			TxData:  transactionsDefinition.TxData{Pubkey: enclosed(t, owner, owner.addr, true)},
			Height:  common.GetHeight(), GasPrice: 1, GasUsage: 1_000_000,
		}
		tx.TxData.Recipient, tx.TxData.OptData = transactionsDefinition.CommitmentRegistration(testAddress(0x77), nil)
		owner.sign(t, &tx)
		return tx
	}
	if c := change(1); func() bool { _, ok := c.RegisteredKeyID(common.GetHeight()); return ok }() {
		t.Fatal("a commitment change counts as a registration of its key")
	}
	last := parentAt(t, common.GetHeight())
	if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, change(1), change(2))...), last, nil, true, NoAttestationSettlement(last)); err != nil {
		t.Fatalf("two commitment changes were refused as registrations of one key: %v", err)
	}
}

// Final fix wave N4: the committed spare's own registration and a vouched
// registration of the same key in one block register one key id twice - a
// block error - and the producer keeps the first. With the pure registration
// first, the vouched one is dropped (it can never verify once the key is in
// force), so the key registers never voidable.
func TestCommittedSpareAndVouchedOfOneKeyInABlock(t *testing.T) {
	owner := primaryOnlyStageBKey(t)
	fund(owner.addr)
	spare := secondaryKey(t)
	acc := account.Accounts.AllAccounts[owner.addr.ByteValue]
	acc.SpareCommit = spare.addr.ByteValue
	account.Accounts.AllAccounts[owner.addr.ByteValue] = acc
	pure := pureRegistration(t, owner.addr, enclosed(t, spare, owner.addr, false), spare, false)
	vouched := vouch(t, owner, spare, false)
	if !verifyNow(pure) || !verifyNow(vouched) {
		t.Fatal("setup: each registration alone must verify against the parent")
	}
	last := parentAt(t, common.GetHeight())
	if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, pure, vouched)...), last, nil, true, NoAttestationSettlement(last)); err == nil ||
		!strings.Contains(err.Error(), "an earlier transaction") {
		t.Fatalf("a block registering the committed spare twice was not refused for it: %v", err)
	}
	poolIt(t, pure, vouched)
	kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{pure, vouched}, common.GetHeight()+1)
	if len(kept) != 1 || kept[0].Hash != pure.Hash {
		t.Fatalf("the producer filter kept %d registrations of the committed spare, want the pure one only", len(kept))
	}
	// Held back, pooled, until the pure one lands (stage 2C task 1, M-2);
	// then it is dead and leaves the pool.
	if !pooledNow(vouched) {
		t.Fatal("the vouched duplicate was dropped before the pure registration was known to land")
	}
	h := common.GetHeight() + 1
	applyAt(t, pure, h)
	transactionsPool.PoolsTx.RemoveTransactionByHash(pure.Hash.GetBytes())
	afterBlockPoolCleanup(h)
	if pooledNow(vouched) {
		t.Fatal("the vouched duplicate stayed pooled after the pure registration applied")
	}
	if got := mustRead(pubkeys.VoucherSlots(spare.addr.GetBytes())); got != pubkeys.NotVoidable {
		t.Fatalf("the committed spare registered with slots %d, want never voidable", got)
	}
}
