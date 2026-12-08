package transactionServices

import (
	"bytes"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/message"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// AUD5-3A-3 (design section 1c): a failed read of the key registry at pool
// admission is refusedLocalFault, a requested body is stored, nothing is
// intrinsic, and nobody is charged.

// admissionFaultPrefixes: the registration records (PR) and the key lists (BK).
var admissionFaultPrefixes = [][2]byte{
	common.PubKeyRegistrationHeightDBPrefix, common.PubKeyBytesMerkleTrieDBPrefix,
}

var admissionPeer = [4]byte{198, 51, 100, 31}

// wiredPool is wiredchain.New on a temporary database: X is a funded,
// registered sender with a spare commitment; the gossip penalty is counted.
func wiredPool(t *testing.T) (*wiredchain.Chain, *int) {
	t.Helper()
	logger.InitLogger()
	db := &database.BlockchainDB{}
	pdb, err := db.InitPermanent(filepath.Join(t.TempDir(), "blockchain"))
	if err != nil {
		t.Skipf("RocksDB unavailable: %v", err)
	}
	savedDB, savedHeight := database.MainDB, common.GetHeight()
	database.MainDB = pdb
	t.Cleanup(func() {
		pdb.Close()
		database.MainDB = savedDB
		common.SetHeight(savedHeight)
	})
	c := wiredchain.New(t)
	charges := 0
	saved := penalizeSource
	penalizeSource = func([4]byte) { charges++ }
	t.Cleanup(func() { penalizeSource = saved })
	return c, &charges
}

// transfer is X's plain transfer with nonce n.
func transfer(t *testing.T, c *wiredchain.Chain, n int64) transactionsDefinition.Transaction {
	t.Helper()
	recipient, err := common.BytesToAddress(bytes.Repeat([]byte{0xD1}, common.AddressLength))
	if err != nil {
		t.Fatal(err)
	}
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: c.X.Addr, SendingTime: 1, Nonce: n},
		TxData:  transactionsDefinition.TxData{Recipient: recipient, Amount: 1000},
		Height:  c.Tip.GetHeader().Height, GasPrice: 1, GasUsage: 1_000_000,
	}
	if est := tx.GasUsageEstimate(); est > tx.GasUsage {
		tx.GasUsage = est
	}
	c.X.SignTx(t, &tx)
	return tx
}

// commitmentChange is X's commitment change enclosing its registered key:
// pool admission's held-transaction rule asks the registry whether it opens
// X's account (blocks.HeldTxRefusal -> OpensAccount).
func commitmentChange(t *testing.T, c *wiredchain.Chain) transactionsDefinition.Transaction {
	t.Helper()
	spare, err := common.BytesToAddress(bytes.Repeat([]byte{0x5B}, common.AddressLength))
	if err != nil {
		t.Fatal(err)
	}
	recipient, opt := transactionsDefinition.CommitmentRegistration(spare, nil)
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: c.X.Addr, SendingTime: 1, Nonce: 900},
		TxData:  transactionsDefinition.TxData{Recipient: recipient, OptData: opt, Pubkey: c.X.Pub},
		Height:  c.Tip.GetHeader().Height, GasPrice: 1, GasUsage: 1_000_000,
	}
	if est := tx.GasUsageEstimate(); est > tx.GasUsage {
		tx.GasUsage = est
	}
	c.X.SignTx(t, &tx)
	return tx
}

func txFrame(txs ...transactionsDefinition.Transaction) []byte {
	items := [][]byte{}
	for _, tx := range txs {
		items = append(items, tx.GetBytes())
	}
	return message.TransactionsMessage{
		BaseMessage:       message.BaseMessage{Head: []byte("tx"), ChainID: common.GetChainID()},
		TransactionsBytes: map[[2]byte][][]byte{{'T', 'T'}: items},
	}.GetBytes()
}

func onStack(fn string) bool {
	pcs := make([]uintptr, 64)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
	for {
		fr, more := frames.Next()
		if strings.HasSuffix(fr.Function, "/"+fn) {
			return true
		}
		if !more {
			return false
		}
	}
}

func registryKey(key []byte) bool {
	for _, p := range admissionFaultPrefixes {
		if bytes.HasPrefix(key, p[:]) {
			return true
		}
	}
	return false
}

// failRegistryUnder fails the registry reads made under fn until the
// returned function runs; *hits counts them.
func failRegistryUnder(fn string, hits *int) func() {
	return database.FailReadsWhereForTest(func(key []byte) bool {
		if !registryKey(key) || !onStack(fn) {
			return false
		}
		*hits++
		return true
	})
}

func storedInD0(tx transactionsDefinition.Transaction) bool {
	return transactionsDefinition.CheckFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], tx.Hash.GetBytes())
}

func TestAdmissionLocalFault(t *testing.T) {
	c, charges := wiredPool(t)
	valid := transfer(t, c, 1)
	forged := transfer(t, c, 2)
	c.Op.SignTx(t, &forged) // X's transaction signed by another key
	commit := commitmentChange(t, c)

	noPanic := func(what string, f func()) {
		t.Helper()
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("%s: a panic escaped: %v", what, r)
			}
		}()
		f()
	}

	for _, p := range admissionFaultPrefixes {
		what := "fault on " + string(p[:])
		pubkeys.InvalidatePubKeyCache(c.X.Addr.GetBytes())
		restore := database.FailReadsForTest(p)
		noPanic(what, func() {
			if got := admitToPool(valid, nil); got != refusedLocalFault {
				t.Errorf("%s: admitToPool = %v, want refusedLocalFault", what, got)
			}
			OnMessage(admissionPeer, txFrame(valid, forged))
			expectLiveBodies([][]byte{valid.Hash.GetBytes()})
			if got := admitSolicited(valid); got != refusedLocalFault {
				t.Errorf("%s: admitSolicited = %v, want refusedLocalFault", what, got)
			}
			if !liveExpected(valid.Hash.GetBytes()) {
				t.Errorf("%s: the live expectation was consumed by a body that could not be judged", what)
			}
			clearLiveExpected()
		})
		restore()
		if transactionsPool.PoolsTx.TransactionExists(valid.Hash.GetBytes()) || storedInD0(valid) {
			t.Errorf("%s: the transaction was pooled or stored", what)
		}
		if *charges != 0 {
			t.Errorf("%s: the source was charged %d time(s)", what, *charges)
		}
	}

	// intrinsicVerifyFailure with the sender's keys settled: the forged
	// signature is intrinsic when the registry reads, not under a fault.
	common.SetHeight(c.Tip.GetHeader().Height + penaltyKeySettleBlocks + 1)
	if !intrinsicVerifyFailure(forged) {
		t.Fatal("setup: a signature by another key is not intrinsic with the registry readable")
	}
	for _, p := range admissionFaultPrefixes {
		pubkeys.InvalidatePubKeyCache(c.X.Addr.GetBytes())
		restore := database.FailReadsForTest(p)
		noPanic("intrinsic, fault on "+string(p[:]), func() {
			if intrinsicVerifyFailure(forged) {
				t.Errorf("fault on %s: a signature failure judged intrinsic on a registry this node cannot read", p)
			}
		})
		restore()
	}
	common.SetHeight(c.Tip.GetHeader().Height)

	// The fault inside Verify only (the bx probe reads fine): the requested
	// body is stored, as a body not verifiable here is, never lost.
	ExpectTxBodies([][]byte{valid.Hash.GetBytes()})
	t.Cleanup(ClearExpectedTxBodies)
	hits := 0
	pubkeys.InvalidatePubKeyCache(c.X.Addr.GetBytes())
	restore := failRegistryUnder("transactionsDefinition.(*Transaction).Verify", &hits)
	noPanic("bx", func() { OnMessage(admissionPeer, bxMessage(valid)) })
	restore()
	if hits == 0 {
		t.Fatal("bx: the fault never reached Verify")
	}
	if !storedInD0(valid) {
		t.Fatal("bx: a requested body was lost on a registry fault")
	}
	if *charges != 0 {
		t.Fatalf("bx: the source was charged %d time(s)", *charges)
	}
	if err := transactionsDefinition.RemoveTransactionFromDBbyHash(common.TransactionPoolHashesDBPrefix[:], valid.Hash.GetBytes()); err != nil {
		t.Fatal(err)
	}

	// The held-transaction rule after Verify (blocks.HeldTxRefusal ->
	// OpensAccount) meets the fault: refusedLocalFault, nothing pooled.
	hits = 0
	restore = failRegistryUnder("blocks.HeldTxRefusal", &hits)
	var got admission
	noPanic("held rule", func() { got = admitToPool(commit, nil) })
	restore()
	if hits == 0 {
		t.Fatal("held rule: the fault never reached HeldTxRefusal")
	}
	if got != refusedLocalFault || transactionsPool.PoolsTx.TransactionExists(commit.Hash.GetBytes()) {
		t.Fatalf("held rule: admitToPool = %v (pooled %v), want refusedLocalFault and nothing pooled",
			got, transactionsPool.PoolsTx.TransactionExists(commit.Hash.GetBytes()))
	}

	// The registry reads again: both are admitted.
	if got := admitToPool(valid, nil); got != admitted {
		t.Fatalf("without the fault: admitToPool(transfer, nil) = %v", got)
	}
	if got := admitToPool(commit, nil); got != admitted {
		t.Fatalf("without the fault: admitToPool(commitment change) = %v", got)
	}
}

// TestBtLocalFaultServesNothing (fix round 1): a bt request for a body this
// node holds in BadTransactionDB is answered only when the body verifies; on
// a registry fault it is not served (the node cannot judge it) and nobody is
// charged. Without the fault the same request is answered.
func TestBtLocalFaultServesNothing(t *testing.T) {
	c, charges := wiredPool(t)
	ch := withSendChan(t)
	tx := transfer(t, c, 3)
	if err := tx.StoreToDBPoolTx(common.BadTransactionDBPrefix[:]); err != nil {
		t.Fatal(err)
	}
	req, err := GenerateTransactionMsgGT([][]byte{tx.Hash.GetBytes()}, []byte("bt"), tcpip.TransactionTopic)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range admissionFaultPrefixes {
		pubkeys.InvalidatePubKeyCache(c.X.Addr.GetBytes())
		restore := database.FailReadsForTest(p)
		func() {
			defer restore()
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("fault on %s: a panic escaped: %v", p, r)
				}
			}()
			OnMessage(admissionPeer, req.GetBytes())
		}()
		if n := countItems(sentAnswers(t, ch)); n != 0 {
			t.Errorf("fault on %s: %d body(ies) served that this node could not judge", p, n)
		}
		if *charges != 0 {
			t.Errorf("fault on %s: %d charge(s)", p, *charges)
		}
	}
	pubkeys.InvalidatePubKeyCache(c.X.Addr.GetBytes())
	OnMessage(admissionPeer, req.GetBytes())
	if n := countItems(sentAnswers(t, ch)); n != 1 {
		t.Fatalf("without the fault the verifying body was not served (%d)", n)
	}
}

func TestNativeFaultAtPoolAdmission(t *testing.T) {
	c, charges := wiredPool(t)
	tx := transfer(t, c, 1)
	blocks.State.Native().SetCacheSizeForTest(0)
	stop := database.FailReadsForTest(common.NativeValueDBPrefix)
	defer stop()
	if got := admitToPool(tx, nil); got != refusedLocalFault {
		t.Fatalf("admitToPool = %v", got)
	}
	expectLiveBodies([][]byte{tx.Hash.GetBytes()})
	defer clearLiveExpected()
	if got := admitSolicited(tx); got != refusedLocalFault {
		t.Fatalf("admitSolicited = %v", got)
	}
	if !liveExpected(tx.Hash.GetBytes()) || *charges != 0 || storedInD0(tx) || transactionsPool.PoolsTx.TransactionExists(tx.Hash.GetBytes()) {
		t.Fatal("local read failure consumed the expected body, charged the peer or pooled the transaction")
	}
}
