package transactionServices

import (
	"github.com/qwid-org/qwid-node/internal/testkeys"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// A locally submitted transaction used to be admitted to the pool only after
// RPC TRAN had answered "transaction sent": a wallet whose sender could not
// pay was told the transfer was on its way while the pool dropped it a moment
// later (found in the recovery-commitment harness). AdmitLocalTransactions
// runs the same admission rules synchronously, so TRAN can answer with them.

func admitTx(sender, recipient common.Address, amount, height, nonce int64) transactionsDefinition.Transaction {
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: sender, SendingTime: 1, Nonce: nonce},
		TxData:  transactionsDefinition.TxData{Recipient: recipient, Amount: amount},
		Height:  height, GasPrice: 1, GasUsage: 100000,
	}
	_ = tx.CalcHashAndSet()
	return tx
}

func admitAddr(marker byte) common.Address {
	a := common.Address{}
	a.ByteValue[common.AddressLength-1] = marker
	return a
}

func withAdmissionState(t *testing.T, balances map[common.Address]int64) {
	t.Helper()
	logger.InitLogger()
	withBxTestDB(t)
	account.ResetStateForTest()
	for addr, balance := range balances {
		account.SetAccountForTest(account.Account{Address: addr.ByteValue, Balance: balance})
	}
	saved := transactionsPool.PoolsTx
	transactionsPool.PoolsTx = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 0)
	t.Cleanup(func() { transactionsPool.PoolsTx = saved })
}

// admitSender is a sender admission accepts the signature of (M1): a
// registered key with a spare commitment, holding balance.
func admitSender(t *testing.T, balance int64) m1Key {
	t.Helper()
	k := m1NewKey(t)
	withAdmissionState(t, map[common.Address]int64{k.addr: balance})

	acc := account.GetAccount(k.addr.ByteValue, 0)
	acc.SpareCommit = admitAddr(0xEE).ByteValue
	account.SetAccountForTest(acc)

	k.register(t)
	return k
}

func (k m1Key) signed(t *testing.T, tx transactionsDefinition.Transaction) transactionsDefinition.Transaction {
	t.Helper()
	k.sign(t, &tx)
	return tx
}

func TestAdmitLocalReportsInsufficientFunds(t *testing.T) {
	poor := admitSender(t, 0)
	err := AdmitLocalTransactions([]transactionsDefinition.Transaction{poor.signed(t, admitTx(poor.addr, admitAddr(2), 5, common.GetHeight(), 1))})
	if err == nil || !strings.Contains(err.Error(), "insufficient funds") {
		t.Fatalf("an unpayable submission was answered %v", err)
	}
}

func TestAdmitLocalReportsHeightOutsideWindow(t *testing.T) {
	rich := admitAddr(3)
	withAdmissionState(t, map[common.Address]int64{rich: 1_000_000_000})
	err := AdmitLocalTransactions([]transactionsDefinition.Transaction{admitTx(rich, admitAddr(2), 5, common.GetHeight()+50, 1)})
	if err == nil || !strings.Contains(err.Error(), "height") {
		t.Fatalf("a transaction from the future was answered %v", err)
	}
}

func TestAdmitLocalReportsTransferBelowMinimumStake(t *testing.T) {
	rich := admitSender(t, 1_000_000_000_000)
	tx := rich.signed(t, admitTx(rich.addr, common.GetDelegatedAccountAddress(1), common.MinStakingUser-1, common.GetHeight(), 1))
	if err := AdmitLocalTransactions([]transactionsDefinition.Transaction{tx}); err == nil || !strings.Contains(err.Error(), "minimum") {
		t.Fatalf("a stake below the minimum was answered %v", err)
	}
}

func TestAdmitLocalAcceptsAndIsIdempotent(t *testing.T) {
	rich := admitSender(t, 1_000_000_000)
	tx := rich.signed(t, admitTx(rich.addr, admitAddr(2), 5, common.GetHeight(), 1))
	if err := AdmitLocalTransactions([]transactionsDefinition.Transaction{tx}); err != nil {
		t.Fatalf("a payable transaction was refused: %v", err)
	}
	if !transactionsPool.PoolsTx.TransactionExists(tx.Hash.GetBytes()) {
		t.Fatal("an admitted transaction is not in the pool")
	}
	if err := AdmitLocalTransactions([]transactionsDefinition.Transaction{tx}); err != nil {
		t.Fatalf("resubmitting a pooled transaction was refused: %v", err)
	}
}

func TestAdmitLocalReportsFullPool(t *testing.T) {
	rich := admitAddr(6)
	withAdmissionState(t, map[common.Address]int64{rich: 1_000_000_000})
	pooled := admitTx(rich, admitAddr(7), 1, common.GetHeight(), 100)
	// The guard reads the pool's own capacity (NP-H9): a pool of one, full.
	transactionsPool.PoolsTx = transactionsPool.NewTransactionPool(1, 0)
	transactionsPool.PoolsTx.AddTransaction(pooled, pooled.Hash)
	if err := AdmitLocalTransactions([]transactionsDefinition.Transaction{admitTx(rich, admitAddr(2), 5, common.GetHeight(), 1)}); err == nil || !strings.Contains(err.Error(), "full") {
		t.Fatalf("a submission to a full pool was answered %v", err)
	}
}

// With attestations on, a stake flagged "Intend to be an Operator" needs only
// MinStakingForAttester to enter the pool - the block rule (blocks.MinOwnStake).
func TestAdmitLocalAcceptsAnOperatorStakeAtTheAttesterMinimum(t *testing.T) {
	rich := admitSender(t, 1_000_000_000_000)
	registerSecondary(t, rich.addr) // Verify: an operator stake needs both keys
	oldHeight := common.GetHeight()
	common.SetHeight(common.MinNumberOfBlocksInStake)
	t.Cleanup(func() { common.SetHeight(oldHeight) })
	saved := common.AttestationSlots
	common.AttestationSlots = 127
	t.Cleanup(func() { common.AttestationSlots = saved })
	tx := admitTx(rich.addr, common.GetDelegatedAccountAddress(200), common.MinStakingForAttester, common.GetHeight(), 1)
	tx.TxData.OptData = []byte{1}
	tx = rich.signed(t, tx)
	if err := AdmitLocalTransactions([]transactionsDefinition.Transaction{tx}); err != nil {
		t.Fatalf("an operator stake at the attester minimum was refused: %v", err)
	}
	plain := rich.signed(t, admitTx(rich.addr, common.GetDelegatedAccountAddress(201), common.MinStakingForAttester, common.GetHeight(), 2))
	if err := AdmitLocalTransactions([]transactionsDefinition.Transaction{plain}); err == nil || !strings.Contains(err.Error(), "minimum") {
		t.Fatalf("a plain stake below MinStakingUser was answered %v", err)
	}
}

// registerSecondary registers a fresh secondary-scheme key for identity.
func registerSecondary(t *testing.T, identity common.Address) {
	t.Helper()
	var s oqs.Signature
	if err := s.Init(common.SigName2(), nil); err != nil {
		t.Skipf("liboqs unavailable: %v", err)
	}
	pub, err := s.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	addr, err := testkeys.ID(pub, false)
	if err != nil {
		t.Fatal(err)
	}
	var pk common.PubKey
	if err := testkeys.Init(&pk, pub, identity); err != nil {
		t.Fatal(err)
	}
	pk.Primary, pk.Address, pk.MainAddress = false, addr, identity
	if err := blocks.StorePubKey(pk); err != nil {
		t.Fatal(err)
	}
	if err := blocks.StorePubKeyInPatriciaTrie(pk, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
}

func TestAdmitLocalChecksRewardCoverBeforeReservingSpace(t *testing.T) {
	sender := admitSender(t, 1_000_000_000)
	tx := sender.signed(t, admitTx(sender.addr, common.GetDelegatedAccountAddress(257), -1, common.GetHeight(), 10))
	if got := admitVerified(tx); got != refusedState {
		t.Fatalf("withdrawal without rewards: %v", got)
	}
	if transactionsPool.PoolsTx.HasTransaction(tx.Hash.GetBytes()) {
		t.Fatal("withdrawal reserved a pool entry")
	}
}

// Delta review M1: the wallets stamp a bind that counts now at the block
// after the tip. Local admission (RPC TRAN) takes that stamp; one block
// further is refused as outside the window.
func TestAdmitLocalTakesABindStampedAtTheNextBlock(t *testing.T) {
	rich := admitSender(t, 1_000_000_000)
	bind := func(height int64) transactionsDefinition.Transaction {
		tx := admitTx(rich.addr, common.RecoveryBindAddress, 0, height, 1)
		tx.TxData.OptData = transactionsDefinition.BuildRecoveryBindOptData(admitAddr(9), [32]byte{1}, [32]byte{2})
		tx.GasUsage = tx.GasUsageEstimate()
		_ = tx.CalcHashAndSet()
		return rich.signed(t, tx)
	}
	if err := AdmitLocalTransactions([]transactionsDefinition.Transaction{bind(common.GetHeight() + 2)}); err == nil || !strings.Contains(err.Error(), "height") {
		t.Fatalf("a bind stamped two blocks ahead was answered %v", err)
	}
	if err := AdmitLocalTransactions([]transactionsDefinition.Transaction{bind(common.GetHeight() + 1)}); err != nil {
		t.Fatalf("a bind stamped at the next block was refused: %v", err)
	}
}
