package blocks

import (
	"bytes"
	"github.com/qwid-org/qwid-node/internal/testkeys"
	"math/big"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	vm "github.com/qwid-org/qwid-node/core/evm"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/params"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Regression tests, audit 2026-11-12 sections 11-12.

// F-EVM-01: block execution keeps no KECCAK256 preimages.
func TestExecutionKeepsNoKeccakPreimages(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	initNativeAccountsBlocks()
	InitStateDB()
	var caller, contract common.Address
	caller.ByteValue[0], contract.ByteValue[0] = 0x70, 0x71
	State.CreateAccount(contract)
	// loop: keccak256(mem[0:0x8000]); mem[0] = gas; jump 0
	State.SetCode(contract, common.Hex2Bytes("5b618000600020505a60005260005600"))
	blockCtx := vm.BlockContext{CanTransfer: evmCanTransfer, Transfer: evmTransfer,
		GetHash: func(uint64) common.Hash { return common.Hash{} }, GasLimit: uint64(common.MaxGasUsage),
		BlockNumber: big.NewInt(1), Time: big.NewInt(1), Difficulty: big.NewInt(1), BaseFee: big.NewInt(0)}
	lg := vm.CreateGVMLogger()
	machine := vm.NewEVM(blockCtx, vm.TxContext{Origin: caller, GasPrice: big.NewInt(0)}, &State,
		params.AllEthashProtocolChanges, evmExecutionConfig(&lg))
	if evmExecutionConfig(&lg).EnablePreimageRecording {
		t.Fatal("block execution records KECCAK256 preimages")
	}
	before, err := ComputeStateRoot()
	if err != nil {
		t.Fatal(err)
	}
	State.ResetTransient()
	_, _, _ = machine.Call(vm.AccountRef(caller), contract, nil, 2_000_000, big.NewInt(0))
	after, err := ComputeStateRoot()
	if err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Fatalf("a run that only hashes changed the state: %x -> %x", before, after)
	}
}

// registrationAt is a vouched registration of a fresh secondary key into
// identity at height 99, signed by signer's primary.
func registrationAt(t *testing.T, identity common.Address, signer stageBKey, nonce int64) transactionsDefinition.Transaction {
	t.Helper()
	key := secondaryKey(t)
	tx := vouchedBy(t, identity, key, false, signer, true)
	tx.TxParam.Nonce, tx.Height = nonce, 99
	signIn(t, &tx, signer, true)
	return tx
}

// F-TX-04 (keys): the per-identity key limit is a rule of verification and of
// the block check, not something found out when the block is applied.
func TestKeyLimitIsEnforcedBeforeApply(t *testing.T) {
	k := registeredStageBKey(t) // primary + spare
	fund(k.addr)
	for i := 2; i < common.MaxKeysPerIdentity-1; i++ {
		registerKey(t, enclosed(t, secondaryKey(t), k.addr, false))
	}
	// one slot left: two registrations in one block do not fit
	a := registrationAt(t, k.addr, k, 1)
	b := registrationAt(t, k.addr, k, 2)
	if !verifyNow(a) {
		t.Fatal("the registration filling the last slot does not verify")
	}
	last := parentAt(t, 99)
	if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, a)...), last, nil, true, NoAttestationSettlement(last)); err != nil {
		t.Fatalf("the registration filling the last slot was refused: %v", err)
	}
	if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, a, b)...), last, nil, true, NoAttestationSettlement(last)); err == nil {
		t.Fatal("two registrations for one free key slot passed the block check")
	}
	registerKey(t, a.TxData.Pubkey)
	if verifyNow(b) {
		t.Fatal("a registration beyond the key limit verifies; it fails only when applied")
	}
}

// F-KEY-01, stage 2B (fix round 1): an opening never takes a key bound to
// another identity - its pause flags are off, so a forger of a paused scheme
// could otherwise take keys of that scheme with it. The squatted key stays
// where it is; the owner opens with its other identity key, which nobody can
// have bound (it was unpublished), and transacts with that.
func TestSquattedKeyStillRegistersForItsOwner(t *testing.T) {
	defer account.TakeWriterForTest()()

	attacker := registeredStageBKey(t)
	fund(attacker.addr)
	victim := pairIdentity(t)
	viaSquatted := victim.opening(t, victim.k1, true, victim.k2.addr, nil, 1)

	squat := enclosed(t, victim.k1, attacker.addr, true)
	if err := registerPubKey(squat, 50, 1, common.SigName(), common.SigName2()); err != nil { // as applied from the attacker's registration
		t.Fatal(err)
	}
	if verifyNow(viaSquatted) {
		t.Fatal("an opening took the key bound to another identity")
	}
	own := victim.partnerOpening(t, false, 2)
	if !verifyWith(own, false, true) || verifyWith(victim.opening(t, victim.k2, false, victim.k1.addr, nil, 2), false, true) {
		t.Fatal("paused opening with a previously registered partner requires its countersignature")
	}
	if !verifyNow(own) {
		t.Fatal("the owner's opening with its other key does not verify")
	}
	if err := registerPubKey(own.TxData.Pubkey, 60, 0, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
	stored, err := pubkeys.LoadPubKey(victim.k1.addr.GetBytes())
	if err != nil || !bytes.Equal(stored.MainAddress.GetBytes(), attacker.addr.GetBytes()) {
		t.Fatalf("the squatted key moved: %v", err)
	}
	if !mustRead(pubkeys.IsRegisteredUnder(victim.id, victim.k2.addr)) {
		t.Fatal("the owner's opening key is missing from its key list")
	}
	// the owner's opening key now signs for the owner (the opening's spare in force)
	fund(attacker.addr, victim.id)
	if err := account.OpenAccountCommitments(victim.id.ByteValue, victim.k1.addr.ByteValue, [common.AddressLength]byte{}, 60); err != nil {
		t.Fatal(err)
	}
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: victim.id, SendingTime: 1, Nonce: 1},
		TxData:  transactionsDefinition.TxData{Recipient: testAddress(0x55), Amount: 5},
		Height:  99, GasPrice: 1, GasUsage: 100000,
	}
	signIn(t, &tx, victim.k2, false)
	// k2 is a key of the spare scheme, which signs while the primary is paused.
	if !verifyWith(tx, true, false) {
		t.Fatal("the owner cannot transact with its opening key")
	}
	// rewinding the owner's opening leaves the squat as it was
	UnregisterPubKeysAtHeight(60)
	if mustRead(pubkeys.IsRegisteredUnder(victim.id, victim.k2.addr)) {
		t.Fatal("after the rewind the key is still in the owner's list")
	}
	stored, err = pubkeys.LoadPubKey(victim.k1.addr.GetBytes())
	if err != nil || !bytes.Equal(stored.MainAddress.GetBytes(), attacker.addr.GetBytes()) {
		t.Fatalf("after the rewind the earlier binding is not there: %v", err)
	}
	requireKeyListsNameTheirOwner(t)
}

// A vouched registration cannot take a key that is already bound to another
// identity - not even with the key's proof of possession, and not even inside
// the block that bound it, where the block check refuses the second
// registration of the key (KEYS-09) and block application, should it ever be
// reached, fails instead of dropping the registration. Nor does any other
// registration, voidable or not: takeover is gone (KEYS-01).
func TestKeyBoundToItsOwnerCannotBeRebound(t *testing.T) {
	attacker := registeredStageBKey(t)
	fund(attacker.addr)
	victim := unregisteredPrimary(t)
	if err := registerPubKey(enclosed(t, victim, victim.addr, true), 60, 0, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
	squat := vouchedBy(t, attacker.addr, victim, true, attacker, true)
	if verifyNow(squat) {
		t.Fatal("rebinding a registered key to another identity verifies")
	}
	// same block: verified against the parent, applied after the owner's
	if err := registerPubKey(squat.TxData.Pubkey, 60, 1, common.SigName(), common.SigName2()); err == nil {
		t.Fatal("applying a vouched registration of a key bound elsewhere did not fail")
	}
	if err := registerPubKey(squat.TxData.Pubkey, 61, 0, common.SigName(), common.SigName2()); err == nil {
		t.Fatal("applying a non-voidable registration of a key bound elsewhere took the key over")
	}
	stored, _ := pubkeys.LoadPubKey(victim.addr.GetBytes())
	if !bytes.Equal(stored.MainAddress.GetBytes(), victim.addr.GetBytes()) {
		t.Fatal("the key was rebound to the attacker")
	}
	if mustRead(pubkeys.VoidedAsOf(victim.addr.GetBytes(), 60)) || len(mustRead(pubkeys.RegistrationRecord(victim.addr))) == 9 {
		t.Fatal("the owner's key was marked voidable by the attacker's registration")
	}
	if mustRead(pubkeys.IsRegisteredUnder(attacker.addr, victim.addr)) {
		t.Fatal("the key entered the attacker's key list")
	}
	requireKeyListsNameTheirOwner(t)
}

func unregisteredPrimary(t *testing.T) stageBKey {
	t.Helper()
	var k stageBKey
	if err := k.s.Init(common.SigName(), nil); err != nil {
		t.Skip(err)
	}
	var err error
	if k.pub, err = k.s.GenerateKeyPair(); err != nil {
		t.Fatal(err)
	}
	if k.addr, err = testkeys.ID(k.pub, true); err != nil {
		t.Fatal(err)
	}
	return k
}

// F-POOL-01: a transfer that a block would hold in a full escrow pool is
// refused by the block check; it used to be charged and then silently lost.
func TestHeldTransferIntoAFullPoolIsRefusedByTheCheck(t *testing.T) {
	defer account.TakeWriterForTest()()

	k := registeredStageBKey(t)
	fund(k.addr)
	acc := account.GetAccount(k.addr.ByteValue, 0)
	acc.TransactionDelay = 20
	account.SetAccountForTest(acc)
	saved := transactionsPool.PoolTxEscrow
	t.Cleanup(func() { transactionsPool.PoolTxEscrow = saved })
	transactionsPool.PoolTxEscrow = transactionsPool.NewTransactionPool(1, 1)
	last := parentAt(t, 99)

	a := signedTx(t, k, testAddress(0x61), 5, 99, 1)
	b := signedTx(t, k, testAddress(0x62), 5, 99, 2)
	if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, a)...), last, nil, true, NoAttestationSettlement(last)); err != nil {
		t.Fatalf("a held transfer that fits was refused: %v", err)
	}
	if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, a, b)...), last, nil, true, NoAttestationSettlement(last)); err == nil {
		t.Fatal("two held transfers for one free escrow slot passed the block check")
	}
	if err := ProcessTransaction(a, 100, 1); err != nil {
		t.Fatal(err)
	}
	if err := ProcessTransaction(b, 100, 1); err == nil {
		t.Fatal("applying a held transfer into the full pool succeeded silently")
	}
}

// F-CONS-06: once a block pauses the primary scheme - the chain's verdict that
// it may be broken - a primary-signed nonce no longer counts as an oracle
// proof (vote or price) in the blocks built on it.
func signedNonce(t *testing.T, k stageBKey, height int64) []byte {
	t.Helper()
	tx := nonceTxFor(1, height, 0, 0)
	tx.TxParam = transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: 1}
	k.signNonce(t, tx)
	return tx.GetBytes()
}

func parentWithPrimaryPaused(t *testing.T, height int64, paused bool) Block {
	t.Helper()
	b := parentAt(t, height)
	enc1, err := oqs.GenerateBytesFromParams(common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength(), paused)
	if err != nil {
		t.Fatal(err)
	}
	b.BaseBlock.BaseHeader.Encryption1 = enc1
	return b
}

func TestPrimarySignedProofDoesNotCountAfterAPause(t *testing.T) {
	k := registeredStageBKey(t)
	fund(k.addr)
	// Dual-signed (audit 2026-11-14): k holds an eligible spare, so with the
	// primary live a nonce signed with the primary alone would not count anyway.
	tx := pricedNonce(t, k, 100, 0)
	signSecond(t, k, *k.spare, &tx)
	proof := tx.GetBytes()
	for _, tc := range []struct {
		paused bool
		ok     bool
	}{{false, true}, {true, false}} {
		last := parentWithPrimaryPaused(t, 99, tc.paused)
		blk := childOf(last)
		blk.BaseBlock.BaseHeader.Encryption1 = last.BaseBlock.BaseHeader.Encryption1
		blk.BaseBlock.BaseHeader.Encryption2 = last.BaseBlock.BaseHeader.Encryption2
		blk.BaseBlock.OracleProofs = [][]byte{proof}
		err := AuthenticateOracleProofs(blk, last, last.GetHeader().Height)
		if tc.ok && err != nil {
			t.Fatalf("a primary-signed proof under a live primary was refused: %v", err)
		}
		if !tc.ok && err == nil {
			t.Fatal("a primary-signed proof counted in a block built on a pause of the primary")
		}
		kept := filterPausedProofs([][]byte{proof}, last)
		if (len(kept) == 1) != tc.ok {
			t.Fatalf("producer filter kept %d proof(s) with the primary paused=%v", len(kept), tc.paused)
		}
	}
}

// The secondary's liveness is derived (live exactly while the primary is
// paused). Proofs signed with it in the era when both schemes were live must
// keep verifying, so the gate applies to a paused PRIMARY only.
func TestProofPauseGateConcernsThePrimaryOnly(t *testing.T) {
	p, s := proofPauseFlags(parentWithPrimaryPaused(t, 10, false))
	if p || s {
		t.Fatalf("flags with a live primary = %v %v, want false false", p, s)
	}
	p, s = proofPauseFlags(parentWithPrimaryPaused(t, 10, true))
	if !p || s {
		t.Fatalf("flags with a paused primary = %v %v, want true false", p, s)
	}
}
