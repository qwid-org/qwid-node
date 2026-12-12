package transactionServices

import (
	"bytes"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// AUD5-3A-10: LEDGER-08 (a per-source budget of signature verifications of
// gossiped transactions, counted after de-duplication) and the NETWORK-02
// residual (an st/bt request names at most one block's worth of hashes).

// budgetFixture is a node with an empty pool, a verification counter in
// place of Verify (every transaction "verifies"; admission then refuses it
// as unpayable - its sender holds nothing - so the pool stays as it is),
// a charge counter, a fresh budget table and a clock the test moves.
type budgetFixture struct {
	verified *int
	charges  *int
	now      *time.Time
}

func withBudgetFixture(t *testing.T) budgetFixture {
	t.Helper()
	withAdmissionState(t, map[common.Address]int64{})
	verified, charges := 0, 0
	now := time.Unix(1_800_000_000, 0)
	savedVerify, savedCharge, savedNow := verifyForPool, penalizeSource, verifyBudgetNow
	verifyForPool = func(transactionsDefinition.Transaction) bool { verified++; return true }
	penalizeSource = func([4]byte) { charges++ }
	verifyBudgetNow = func() time.Time { return now }
	savedConfigured := configuredSource
	configuredSource = func([4]byte) bool { return false }
	verifyBudgetMutex.Lock()
	savedTable, savedNode := verifyBudgets, nodeVerifyWindow
	verifyBudgets, nodeVerifyWindow = map[[4]byte]*verifyWindow{}, verifyWindow{}
	verifyBudgetMutex.Unlock()
	t.Cleanup(func() {
		verifyForPool, penalizeSource, verifyBudgetNow = savedVerify, savedCharge, savedNow
		configuredSource = savedConfigured
		verifyBudgetMutex.Lock()
		verifyBudgets, nodeVerifyWindow = savedTable, savedNode
		verifyBudgetMutex.Unlock()
		clearLiveExpected()
	})
	return budgetFixture{verified: &verified, charges: &charges, now: &now}
}

// budgetTxs is n distinct transfers (hash set, unsigned), numbered from base.
func budgetTxs(t *testing.T, base, n int) []transactionsDefinition.Transaction {
	t.Helper()
	sender := admitAddr(0x77)
	out := make([]transactionsDefinition.Transaction, n)
	for i := range out {
		tx := m1Transfer(sender, 5_000_000, int64(base+i))
		if err := tx.CalcHashAndSet(); err != nil {
			t.Fatal(err)
		}
		sig, err := common.GetSignatureFromBytes(make([]byte, common.SignatureLength()), sender)
		if err != nil {
			t.Fatal(err)
		}
		tx.Signature = sig
		out[i] = tx
	}
	return out
}

func TestGossipVerifyBudget(t *testing.T) {
	f := withBudgetFixture(t)
	srcA, srcB := [4]byte{198, 51, 100, 21}, [4]byte{198, 51, 100, 22}

	// Known transactions - pooled ones - cost nothing, before and after.
	known := budgetTxs(t, 1_000_000, 50)
	for _, tx := range known {
		if !transactionsPool.PoolsTx.AddTransaction(tx, tx.Hash) {
			t.Fatal("known transaction not pooled")
		}
	}
	OnMessage(srcA, txFrame(known...))
	if *f.verified != 0 {
		t.Fatalf("re-gossiped known transactions were verified %d time(s)", *f.verified)
	}

	// Two frames (a frame decodes with at most MaxTransactionsPerBlock
	// items), then one that crosses the budget: its first two verify, the
	// 10,001st and the rest of its frame do not.
	OnMessage(srcA, txFrame(budgetTxs(t, 0, 5000)...))
	OnMessage(srcA, txFrame(budgetTxs(t, 5000, 4998)...))
	OnMessage(srcA, txFrame(budgetTxs(t, 9998, 5)...))
	if *f.verified != common.GossipVerifyBudget {
		t.Fatalf("one source in one window had %d verifications, want the budget %d", *f.verified, common.GossipVerifyBudget)
	}
	if *f.charges != 0 {
		t.Fatalf("a source past its budget was charged %d time(s)", *f.charges)
	}
	OnMessage(srcA, txFrame(known...))
	if *f.verified != common.GossipVerifyBudget || *f.charges != 0 {
		t.Fatalf("known transactions past the budget: %d verifications, %d charges", *f.verified, *f.charges)
	}

	// Another source is unaffected.
	OnMessage(srcB, txFrame(budgetTxs(t, 20_000, 3)...))
	if *f.verified != common.GossipVerifyBudget+3 {
		t.Fatalf("a second source got %d verifications, want 3", *f.verified-common.GossipVerifyBudget)
	}

	// After the window the first source verifies again.
	*f.now = f.now.Add(common.GossipVerifyWindow)
	OnMessage(srcA, txFrame(budgetTxs(t, 30_000, 3)...))
	if *f.verified != common.GossipVerifyBudget+6 {
		t.Fatalf("after the window the source got %d verifications, want 3", *f.verified-common.GossipVerifyBudget-3)
	}
	if *f.charges != 0 {
		t.Fatalf("charged %d time(s)", *f.charges)
	}
}

// Every node id behind one transport address shares its budget.
func TestGossipVerifyBudgetIsPerSourceAddress(t *testing.T) {
	f := withBudgetFixture(t)
	src := [4]byte{198, 51, 100, 23}
	for i := 0; i < common.GossipVerifyBudget; i++ {
		if !takeVerifySlot(src, false, *f.now) {
			t.Fatalf("slot %d refused inside the budget", i)
		}
	}
	if takeVerifySlot(src, false, *f.now) {
		t.Fatal("a slot past the budget was granted")
	}
	if got := verifyBudgetSource([4]byte{198, 51, 100, 23}); got != src {
		t.Fatalf("a transport address is its own source, got %v", got)
	}
}

// Solicited bodies - the answers to our st - stay outside the budget.
func TestSolicitedBodiesOutsideVerifyBudget(t *testing.T) {
	f := withBudgetFixture(t)
	src := [4]byte{198, 51, 100, 24}
	for i := 0; i < common.GossipVerifyBudget; i++ {
		takeVerifySlot(src, false, *f.now)
	}
	asked := budgetTxs(t, 40_000, 1)[0]
	if got := expectLiveBodies([][]byte{asked.Hash.GetBytes()}); len(got) != 1 {
		t.Fatal("the expectation was not registered")
	}
	// The unsolicited one first: the frame's gossip stops, the answer does not.
	OnMessage(src, txFrame(append(budgetTxs(t, 41_000, 1), asked)...))
	if *f.verified != 1 {
		t.Fatalf("a frame past the budget had %d verification(s), want 1 (the solicited body)", *f.verified)
	}
	if liveExpected(asked.Hash.GetBytes()) {
		t.Fatal("the solicited body was not taken")
	}
}

func TestVerifyBudgetSourcesBound(t *testing.T) {
	f := withBudgetFixture(t)
	for i := 0; i <= maxVerifyBudgetSources; i++ {
		takeVerifySlot([4]byte{100, 64, byte(i >> 8), byte(i)}, false, f.now.Add(time.Duration(i)*time.Millisecond))
	}
	if n := verifyBudgetSourceCount(); n != maxVerifyBudgetSources {
		t.Fatalf("%d sources hold a window, want the bound %d", n, maxVerifyBudgetSources)
	}
	verifyBudgetMutex.Lock()
	_, oldest := verifyBudgets[[4]byte{100, 64, 0, 0}]
	verifyBudgetMutex.Unlock()
	if oldest {
		t.Fatal("the oldest window was not the one evicted")
	}
	// Expired windows go first: one window past its period, then a new source.
	verifyBudgetMutex.Lock()
	verifyBudgets[[4]byte{100, 64, 0, 5}].start = f.now.Add(-2 * common.GossipVerifyWindow)
	verifyBudgetMutex.Unlock()
	takeVerifySlot([4]byte{100, 65, 0, 0}, false, f.now.Add(5*time.Second))
	verifyBudgetMutex.Lock()
	_, expired := verifyBudgets[[4]byte{100, 64, 0, 5}]
	_, live := verifyBudgets[[4]byte{100, 64, 0, 1}]
	n := len(verifyBudgets)
	verifyBudgetMutex.Unlock()
	if expired || !live || n != maxVerifyBudgetSources {
		t.Fatalf("expired kept %v, oldest live kept %v, %d windows", expired, live, n)
	}
}

// RPC TRAN is local: no budget.
func TestRPCTranNotBudgeted(t *testing.T) {
	f := withBudgetFixture(t)
	n := common.GossipVerifyBudget + 1
	_ = AdmitLocalTransactions(budgetTxs(t, 0, n))
	if *f.verified != n {
		t.Fatalf("a local submission of %d transactions had %d verified", n, *f.verified)
	}
}

// bodyRequestFixture counts st/bt loads and charges; nothing is found, so
// nothing is sent.
func bodyRequestFixture(t *testing.T) (stLoaded *[][]byte, btLoads *int, charges *int) {
	t.Helper()
	withBxTestDB(t)
	withSendChan(t)
	var loaded [][]byte
	bt, n := 0, 0
	savedSt, savedBt, savedCharge := loadStBody, loadBtBody, penalizeSource
	loadStBody = func(hs []byte) (transactionsDefinition.Transaction, bool) {
		loaded = append(loaded, hs)
		return transactionsDefinition.Transaction{}, false
	}
	loadBtBody = func([]byte) (transactionsDefinition.Transaction, bool) {
		bt++
		return transactionsDefinition.Transaction{}, false
	}
	penalizeSource = func([4]byte) { n++ }
	t.Cleanup(func() { loadStBody, loadBtBody, penalizeSource = savedSt, savedBt, savedCharge })
	return &loaded, &bt, &n
}

func distinctHashes(n int) [][]byte {
	out := make([][]byte, n)
	for i := range out {
		h := make([]byte, common.HashLength)
		h[0], h[1], h[2] = 0xB7, byte(i>>8), byte(i)
		out[i] = h
	}
	return out
}

// A request naming more than MaxHashesPerBodyRequest hashes never reaches
// the st/bt handler: the message decoder takes at most
// MaxTransactionsPerBlock items per message (message/baseTransactionMessage.go,
// maxMessageItems), so it is refused whole and its sender charged once,
// nothing loaded. The handler's own cap (capBodyRequest) holds the bound
// should the decoder's ever rise above it.
func TestOversizedBodyRequestCappedAndCharged(t *testing.T) {
	loaded, btLoads, charges := bodyRequestFixture(t)
	hashes := distinctHashes(common.MaxHashesPerBodyRequest + 1)
	for i, head := range []string{"st", "bt"} {
		req, _ := GenerateTransactionMsgGT(hashes, []byte(head), tcpip.TransactionTopic)
		OnMessage([4]byte{198, 51, 100, 31}, req.GetBytes())
		if len(*loaded) != 0 || *btLoads != 0 || *charges != i+1 {
			t.Fatalf("an %s of %d hashes: %d st and %d bt loads, %d charge(s); want none, none, %d",
				head, len(hashes), len(*loaded), *btLoads, *charges, i+1)
		}
	}

	// The handler's cap: the first MaxHashesPerBodyRequest, counted over
	// all the request's fields in field order, and the request flagged.
	capped, over := capBodyRequest(map[[2]byte][][]byte{
		tcpip.TransactionTopic: hashes[:3000],
		tcpip.NonceTopic:       hashes[3000:],
	})
	n := 0
	for _, v := range capped {
		n += len(v)
	}
	if !over || n != common.MaxHashesPerBodyRequest {
		t.Fatalf("capBodyRequest kept %d hashes (over %v), want %d and over", n, over, common.MaxHashesPerBodyRequest)
	}
	// Fields in key order: NN (2,001 hashes) whole, then the first of TT.
	if len(capped[tcpip.NonceTopic]) != 2001 || len(capped[tcpip.TransactionTopic]) != common.MaxHashesPerBodyRequest-2001 {
		t.Fatalf("capBodyRequest kept %d (NN) and %d (TT), want 2001 and %d",
			len(capped[tcpip.NonceTopic]), len(capped[tcpip.TransactionTopic]), common.MaxHashesPerBodyRequest-2001)
	}
	if !bytes.Equal(capped[tcpip.NonceTopic][0], hashes[3000]) {
		t.Fatal("the cap does not keep each field's first hashes")
	}
	full, over := capBodyRequest(map[[2]byte][][]byte{tcpip.TransactionTopic: hashes[:common.MaxHashesPerBodyRequest]})
	if over || len(full[tcpip.TransactionTopic]) != common.MaxHashesPerBodyRequest {
		t.Fatal("a request of exactly the cap was cut or flagged")
	}
}

// Review Focus 5: what an honest node sends - a full block's st, a bt chunk
// of MaxNumberTransactionInChunk - is never charged.
func TestFullBlockStAndBtChunkNotCharged(t *testing.T) {
	loaded, btLoads, charges := bodyRequestFixture(t)
	st, _ := GenerateTransactionMsgGT(distinctHashes(int(common.MaxTransactionsPerBlock)), []byte("st"), tcpip.TransactionTopic)
	OnMessage([4]byte{198, 51, 100, 33}, st.GetBytes())
	bt, _ := GenerateTransactionMsgGT(distinctHashes(common.MaxNumberTransactionInChunk), []byte("bt"), tcpip.TransactionTopic)
	OnMessage([4]byte{198, 51, 100, 33}, bt.GetBytes())
	if *charges != 0 {
		t.Fatalf("an honest st/bt was charged %d time(s)", *charges)
	}
	if len(*loaded) != int(common.MaxTransactionsPerBlock) || *btLoads != common.MaxNumberTransactionInChunk {
		t.Fatalf("honest requests answered for %d and %d hashes", len(*loaded), *btLoads)
	}
}

// Fix round 1, order full-pool guard -> de-dup -> budget -> verify: a full
// pool refusing gossip spends no budget.
func TestFullPoolRefusalSpendsNoBudget(t *testing.T) {
	f := withBudgetFixture(t)
	src := [4]byte{198, 51, 100, 25}
	fillPool(t, 2, 2, 5)
	tx := budgetTxs(t, 50_000, 1)[0] // gas price 1, does not outbid 5
	OnMessage(src, txFrame(tx))
	if *f.verified != 0 {
		t.Fatalf("a full pool's refusal cost %d verification(s)", *f.verified)
	}
	verifyBudgetMutex.Lock()
	_, spent := verifyBudgets[src]
	verifyBudgetMutex.Unlock()
	if spent {
		t.Fatal("a full pool's refusal spent the source's budget")
	}
}

// A confirmed transaction (on our chain: IX, R2-COORD-01) is known too: no
// verification, no budget.
func TestConfirmedTransactionSpendsNoBudget(t *testing.T) {
	f := withBudgetFixture(t)
	src := [4]byte{198, 51, 100, 26}
	tx := budgetTxs(t, 60_000, 1)[0]
	if err := tx.StoreToDBPoolTx(common.TransactionDBPrefix[:]); err != nil {
		t.Fatal(err)
	}
	transactionsPool.MarkTxIncluded(tx.Hash.GetBytes(), 1)
	OnMessage(src, txFrame(tx))
	verifyBudgetMutex.Lock()
	_, spent := verifyBudgets[src]
	verifyBudgetMutex.Unlock()
	if *f.verified != 0 || spent {
		t.Fatalf("a confirmed transaction: %d verification(s), budget spent %v", *f.verified, spent)
	}
}

// A transaction dropped past source A's budget leaves no mark: source B's
// copy is verified and admitted.
func TestBudgetDropLeavesNoMark(t *testing.T) {
	f := withBudgetFixture(t)
	srcA, srcB := [4]byte{198, 51, 100, 27}, [4]byte{198, 51, 100, 28}
	tx := budgetTxs(t, 70_000, 1)[0]

	sender := tx.TxParam.Sender
	account.SetAccountForTest(account.Account{Address: sender.ByteValue, Balance: 1_000_000_000_000})

	for i := 0; i < common.GossipVerifyBudget; i++ {
		takeVerifySlot(srcA, false, *f.now)
	}
	OnMessage(srcA, txFrame(tx))
	if *f.verified != 0 || transactionsPool.PoolsTx.TransactionExists(tx.Hash.GetBytes()) {
		t.Fatalf("past A's budget: %d verification(s), pooled %v", *f.verified, transactionsPool.PoolsTx.TransactionExists(tx.Hash.GetBytes()))
	}
	OnMessage(srcB, txFrame(tx))
	if *f.verified != 1 || !transactionsPool.PoolsTx.TransactionExists(tx.Hash.GetBytes()) {
		t.Fatalf("from B: %d verification(s), pooled %v; want 1 and pooled", *f.verified, transactionsPool.PoolsTx.TransactionExists(tx.Hash.GetBytes()))
	}
}
