package blocks

import (
	"bytes"
	"github.com/qwid-org/qwid-node/internal/testkeys"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

type stageBKey struct {
	s    oqs.Signature
	pub  []byte
	addr common.Address
	// scheme: set for a key of a scheme the process does not run; "" means
	// the process's scheme of the slot the key is used in.
	scheme string
	spare  *stageBKey // the identity's registered secondary key, if any
}

// registeredStageBKey is an identity with BOTH keys registered, as every
// identity must hold before it can send anything but a key registration.
func registeredStageBKey(t *testing.T) stageBKey {
	t.Helper()
	k := primaryOnlyStageBKey(t)
	spare := secondaryKey(t)
	registerKey(t, enclosed(t, spare, k.addr, false))
	k.spare = &spare
	return k
}

// primaryOnlyStageBKey is an identity that has registered only the key its
// address derives from.
func primaryOnlyStageBKey(t *testing.T) stageBKey {
	t.Helper()
	withBalanceTestDB(t)
	InitStateDB()
	saved := pubkeys.GlobalMerkleTree
	pubkeys.InitPermanentTrie()
	t.Cleanup(func() { pubkeys.GlobalMerkleTree = saved })
	var k stageBKey
	if err := k.s.Init(common.SigName(), nil); err != nil {
		t.Skipf("liboqs unavailable: %v", err)
	}
	var err error
	if k.pub, err = k.s.GenerateKeyPair(); err != nil {
		t.Fatal(err)
	}
	if k.addr, err = testkeys.ID(k.pub, true); err != nil {
		t.Fatal(err)
	}
	var pk common.PubKey
	if err := testkeys.Init(&pk, k.pub, k.addr); err != nil {
		t.Fatal(err)
	}
	pk.MainAddress = k.addr
	if err := StorePubKey(pk); err != nil {
		t.Fatal(err)
	}
	if err := StorePubKeyInPatriciaTrie(pk, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
	return k
}

// sign signs tx as a transaction (KindTx), signNonce as a validator nonce
// (KindNonce): the role comes from the signer, as in production.
func (k stageBKey) sign(t *testing.T, tx *transactionsDefinition.Transaction) {
	t.Helper()
	k.signOver(t, tx, common.KindTx)
}

func (k stageBKey) signNonce(t *testing.T, tx *transactionsDefinition.Transaction) {
	t.Helper()
	k.signOver(t, tx, common.KindNonce)
}

func verifyNow(tx transactionsDefinition.Transaction) bool {
	return tx.Verify(common.SigName(), common.SigName2(), common.IsPaused(), common.IsPaused2())
}

// S3-02: the token a DEX order trades is part of what the sender signs.
func TestDexTokenAddressIsSigned(t *testing.T) {
	k := registeredStageBKey(t)
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: 1, Nonce: 1},
		TxData:  transactionsDefinition.TxData{Recipient: common.GetDelegatedAccountAddress(512 + 3), OptData: common.GetByteInt64(1000)},
		Height:  common.GetHeight(), GasPrice: 1,
	}
	tx.GasUsage = tx.MinGasUsage() // DexTokenCallGas (S6-03) and the view reserve (stage 2D)
	tx.ContractAddress.ByteValue[19] = 0xA1
	k.sign(t, &tx)
	if !verifyNow(tx) {
		t.Fatal("the honest DEX order does not verify")
	}
	variant := tx
	variant.ContractAddress.ByteValue[19] = 0xB2
	if verifyNow(variant) {
		t.Fatal("swapping the token of a signed DEX order kept the signature valid")
	}
}

// A contract's address written into the transaction after execution must not
// change its hash: for calls and deployments ContractAddress is an output.
func TestContractAddressOutputDoesNotChangeHashOfCalls(t *testing.T) {
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: testAddress(0x01), Nonce: 1},
		TxData:  transactionsDefinition.TxData{Recipient: common.EmptyAddress(), OptData: []byte{0x60, 0x00}},
		Height:  5, GasPrice: 1, GasUsage: 100000,
	}
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	before := append([]byte{}, tx.Hash.GetBytes()...)
	tx.ContractAddress.ByteValue[19] = 0xC3 // what EvaluateSCForBlock records
	if !tx.HashMatchesBody() || !bytes.Equal(before, tx.Hash.GetBytes()) {
		t.Fatal("recording the deployed address changed the transaction's hash")
	}
}

func plainTransfer(k stageBKey, height, gasPrice, gasUsage int64) transactionsDefinition.Transaction {
	return transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: 1, Nonce: 2},
		TxData:  transactionsDefinition.TxData{Recipient: testAddress(0x61), Amount: 5},
		Height:  height, GasPrice: gasPrice, GasUsage: gasUsage,
	}
}

// S4-01: Height=0 does not make an ordinary transaction a genesis one.
func TestHeightZeroGetsNoGenesisExemption(t *testing.T) {
	k := registeredStageBKey(t)
	tx := plainTransfer(k, 0, 0, 0)
	k.sign(t, &tx)
	if verifyNow(tx) {
		t.Fatal("a zero-fee transaction verified because it claims Height 0")
	}
	foreign := plainTransfer(k, 0, 1, 100000)
	foreign.TxParam.ChainID = 99
	k.sign(t, &foreign)
	if verifyNow(foreign) {
		t.Fatal("a foreign-chain transaction verified because it claims Height 0")
	}
}

// Genesis transactions keep verifying - through their own, explicit check.
func TestGenesisTransactionsVerifyExplicitly(t *testing.T) {
	k := registeredStageBKey(t)
	tx := plainTransfer(k, 0, 0, 0)
	k.signOver(t, &tx, "") // genesis transactions sign the bare hash (stage 2A)
	if !tx.VerifyGenesis(common.SigName(), common.SigName2(), false, false) {
		t.Fatal("a genesis transaction no longer verifies")
	}
	later := plainTransfer(k, 7, 0, 0)
	k.signOver(t, &later, "")
	if later.VerifyGenesis(common.SigName(), common.SigName2(), false, false) {
		t.Fatal("VerifyGenesis accepted a transaction from height 7")
	}
}

// S4-04: a nonce-shaped transfer is not free in the pool - only nonce
// messages, verified as such, are exempt from gas.
func TestNonceShapedTransferIsNotFree(t *testing.T) {
	k := registeredStageBKey(t)
	tx := transactionsDefinition.Transaction{
		// The one shape a nonce may have (audit 2026-11-13): header, zero rand
		// slot, two empty votes, nonce number and gas zero.
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: 1},
		TxData: transactionsDefinition.TxData{Recipient: common.GetDelegatedAccountAddress(5),
			OptData: append(make([]byte, 8+common.HashLength+16), 0, 0, 0, 0, 0, 0, 0, 0)},
		Height: common.GetHeight(),
	}
	k.sign(t, &tx)
	if verifyNow(tx) {
		t.Fatal("a zero-fee nonce-shaped transaction verified as an ordinary transaction")
	}
	k.signNonce(t, &tx)
	if !tx.VerifyNonce(common.SigName(), common.SigName2(), common.IsPaused(), common.IsPaused2()) {
		t.Fatal("a nonce no longer verifies as a nonce")
	}
	notNonce := plainTransfer(k, common.GetHeight(), 0, 0)
	k.signNonce(t, &notNonce)
	if notNonce.VerifyNonce(common.SigName(), common.SigName2(), common.IsPaused(), common.IsPaused2()) {
		t.Fatal("VerifyNonce accepted a transfer that is not nonce-shaped")
	}
}

// S4-03: while the primary scheme is paused, only an opening (stage 2B; it
// was a pure key registration) may still be signed with it.
func TestPauseExemptionCoversOnlyPureRegistration(t *testing.T) {
	k := registeredStageBKey(t)
	var pk common.PubKey
	if err := testkeys.Init(&pk, k.pub, k.addr); err != nil {
		t.Fatal(err)
	}
	pk.MainAddress = k.addr
	mk := func(recipient common.Address, opt []byte) transactionsDefinition.Transaction {
		tx := transactionsDefinition.Transaction{
			TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: 1, Nonce: 4},
			TxData:  transactionsDefinition.TxData{Recipient: recipient, OptData: opt, Pubkey: pk},
			Height:  common.GetHeight(), GasPrice: 1, GasUsage: 1_000_000,
		}
		k.sign(t, &tx)
		return tx
	}
	const paused = true
	// What a paused scheme still signs: an opening (stage 2B), whose
	// authority is the address committing to the key and its partner - the
	// key was unpublished until now, so no forgery of the scheme makes it.
	o := pairIdentity(t)
	registration := o.opening(t, o.k1, true, o.k2.addr, nil, 1)
	dex := mk(common.GetDelegatedAccountAddress(512+3), common.GetByteInt64(1_000_000))
	call := mk(testAddress(0x99), []byte{0xa9, 0x05, 0x9c, 0xbb})
	if registration.Verify(common.SigName(), common.SigName2(), paused, !paused) {
		t.Fatal("a paused primary opened the identity")
	}
	if dex.Verify(common.SigName(), common.SigName2(), paused, !paused) {
		t.Fatal("a DEX order was authorised by a paused scheme")
	}
	if call.Verify(common.SigName(), common.SigName2(), paused, !paused) {
		t.Fatal("a contract call was authorised by a paused scheme")
	}
}

// S4-02: the escrow delay runs from the block that includes the transfer, not
// from the Height its signer chose.
func TestEscrowDelayCountsFromInclusion(t *testing.T) {
	defer account.TakeWriterForTest()()

	withBalanceTestDB(t)
	escrow, thief := testAddress(0x71), testAddress(0x72)
	account.ResetStateForTest()
	account.SetAccountForTest(account.Account{Address: escrow.ByteValue, Balance: 1_000_000, TransactionDelay: 60480})
	account.SetAccountForTest(account.Account{Address: thief.ByteValue})
	t.Cleanup(func() { transactionsPool.PoolTxEscrow.Clear() })
	backdated := transferTx(t, escrow, thief, 900_000, common.Hash{}, 2)
	backdated.Height = 0
	if err := ProcessTransaction(backdated, 200_000, 0); err != nil {
		t.Fatal(err)
	}
	if got := balanceOf(t, thief); got != 0 {
		t.Fatalf("a back-dated escrow transfer paid out %d immediately", got)
	}
}

// S4-01: a block may only include transactions whose Height lies in the
// recent window; anything else is a replay or a forged exemption.
func TestBlockRejectsTransactionOutsideHeightWindow(t *testing.T) {
	k := registeredStageBKey(t)
	fund(k.addr)
	const blockHeight = 100_000
	last := parentAt(t, blockHeight-1)
	check := func(txHeight int64) error {
		tx := signedTx(t, k, testAddress(0x74), 5, txHeight, txHeight)
		_, _, err := CheckBlockTransfers(childOf(last, pooled(t, tx)...), last, nil, true, NoAttestationSettlement(last))
		return err
	}
	if err := check(blockHeight - 1); err != nil {
		t.Fatalf("a fresh transaction was rejected: %v", err)
	}
	if check(0) == nil {
		t.Fatal("a transaction claiming Height 0 was accepted at height 100000")
	}
	if check(blockHeight+5) == nil {
		t.Fatal("a transaction from the future was accepted")
	}
}
