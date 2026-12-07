package syncServices

import (
	"bytes"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/message"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// AUD5-3A-7 (design section 6, CRYPTOIMPL-03), sync path: a peer that
// answers a body request first with a bad signature under a genuine hash
// used to get the genuine transaction moved to the bad-transaction DB and
// ban-counted, and the block stalled. The body is now provisional: when the
// block fails on its signature it is dropped without a ban and asked for
// again from another peer; the honest copy then applies the block.

var (
	provisionalSupplier = [4]byte{198, 51, 100, 71} // A: answers with a bad signature
	otherPeer           = [4]byte{198, 51, 100, 72} // B: another sync peer
)

// bodyRequest is one requestMissingTxs call.
type bodyRequest struct {
	peer   [4]byte
	hashes [][]byte
}

// recordBodyRequests replaces requestMissingTxs with a recorder.
func recordBodyRequests(t *testing.T) *[]bodyRequest {
	t.Helper()
	var calls []bodyRequest
	saved := requestMissingTxs
	requestMissingTxs = func(addr [4]byte, hashes [][]byte, height int64) int {
		calls = append(calls, bodyRequest{peer: addr, hashes: append([][]byte(nil), hashes...)})
		return len(hashes)
	}
	t.Cleanup(func() { requestMissingTxs = saved })
	return &calls
}

func claimHeight(addr [4]byte, h int64) {
	peerHeightClaimsMutex.Lock()
	peerHeightClaims[addr] = peerHeightClaim{height: h, timestamp: time.Now()}
	peerHeightClaimsMutex.Unlock()
}

// deliverBx hands txs to the transaction handler as a bx answer of from,
// their hashes expected as a bt request expects them.
func deliverBx(t *testing.T, from [4]byte, expect bool, txs ...transactionsDefinition.Transaction) {
	t.Helper()
	items := [][]byte{}
	hashes := [][]byte{}
	for _, tx := range txs {
		items = append(items, tx.GetBytes())
		hashes = append(hashes, tx.Hash.GetBytes())
	}
	if expect {
		transactionServices.ExpectTxBodies(hashes)
	}
	transactionServices.OnMessage(from, message.TransactionsMessage{
		BaseMessage:       message.BaseMessage{Head: []byte("bx"), ChainID: common.GetChainID()},
		TransactionsBytes: map[[2]byte][][]byte{{'T', 'T'}: items},
	}.GetBytes())
}

// forgetConfirmed deletes tx's confirmed body, as on a node that never
// applied its block: the body must come through bx.
func forgetConfirmed(t *testing.T, tx transactionsDefinition.Transaction) {
	t.Helper()
	for _, p := range [][2]byte{common.TransactionDBPrefix, common.TransactionPoolHashesDBPrefix} {
		if err := transactionsDefinition.RemoveTransactionFromDBbyHash(p[:], tx.Hash.GetBytes()); err != nil {
			t.Fatal(err)
		}
	}
	transactionsPool.PoolsTx.RemoveTransactionByHash(tx.Hash.GetBytes())
}

func confirmedTx(t *testing.T, h common.Hash) transactionsDefinition.Transaction {
	t.Helper()
	tx, err := transactionsDefinition.LoadFromDBPoolTx(common.TransactionDBPrefix[:], h.GetBytes())
	if err != nil {
		t.Fatalf("no confirmed body for %x: %v", h.GetBytes()[:4], err)
	}
	return tx
}

func badSignature(tx transactionsDefinition.Transaction) transactionsDefinition.Transaction {
	b := append([]byte(nil), tx.Signature.GetBytes()...)
	b[len(b)/2] ^= 0xFF
	tx.Signature, _ = common.GetSignatureFromBytes(b, tx.TxParam.Sender)
	return tx
}

func requestedFrom(calls []bodyRequest, peer [4]byte, h []byte) bool {
	for _, c := range calls {
		if c.peer != peer {
			continue
		}
		for _, x := range c.hashes {
			if bytes.Equal(x, h) {
				return true
			}
		}
	}
	return false
}

// TestProvisionalRoundTrip: A answers a genuine hash of block P+2 with a
// bad-signature body; the batch fails on it with a TxSignatureError; the
// body is gone, the hash carries no ban count and is not in the bad DB, it
// is asked for from B (not from the batch's server), nobody is charged; B's
// genuine body is stored and the batch applies on retry.
func TestProvisionalRoundTrip(t *testing.T) {
	r := syncWiredRun(t, 3)
	t.Cleanup(transactionServices.ClearExpectedTxBodies)
	calls := recordBodyRequests(t)
	charges := countSyncCharges(t)
	claimHeight(requestedPeer, r.Tip()+5)
	claimHeight(otherPeer, r.Tip()+5)
	if len(r.Above[1].TransactionsHashes) != 1 {
		t.Fatalf("block P+2 carries %d transactions, want 1", len(r.Above[1].TransactionsHashes))
	}
	genuine := confirmedTx(t, r.Above[1].TransactionsHashes[0])
	h := genuine.Hash.GetBytes()
	forgetConfirmed(t, genuine)

	deliverBx(t, provisionalSupplier, true, badSignature(genuine))
	if !transactionsPool.PoolsTx.IsProvisional(h) {
		t.Fatal("the bad-signature body is not provisional")
	}
	r.C.Repool(t, r.Above[0])
	syncBatch(t, r.Above[:2])

	if got := common.GetHeight(); got >= r.P+2 {
		t.Fatalf("the batch with the bad-signature body applied (height %d)", got)
	}
	if transactionsDefinition.CheckFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], h) {
		t.Fatal("the provisional body was not dropped")
	}
	if transactionsDefinition.CheckFromDBPoolTx(common.BadTransactionDBPrefix[:], h) {
		t.Fatal("the provisional body was moved to the bad-transaction DB")
	}
	for name, p := range map[string]*transactionsPool.TransactionPool{
		"main": transactionsPool.PoolsTx, "escrow": transactionsPool.PoolTxEscrow, "multisig": transactionsPool.PoolTxMultiSign} {
		if n := p.BanCount(h); n != 0 {
			t.Fatalf("the genuine hash was ban-counted %d time(s) in the %s pool", n, name)
		}
	}
	if !requestedFrom(*calls, otherPeer, h) {
		t.Fatalf("the hash was not asked for from B: %v", *calls)
	}
	if requestedFrom(*calls, requestedPeer, h) {
		t.Fatal("the hash was asked for from the batch's server, which may have supplied the bad body")
	}
	if !transactionServices.BodyExpected(h) {
		t.Fatal("the expectation was not put back")
	}
	if *charges != 0 {
		t.Fatalf("the batch's server was charged %d time(s) for a body it may not have supplied", *charges)
	}

	deliverBx(t, otherPeer, false, genuine)
	if transactionsPool.PoolsTx.IsProvisional(h) {
		t.Fatal("B's genuine body did not end the provisional state")
	}
	r.C.Repool(t, r.Above[0])
	syncBatch(t, r.Above[:2])
	if got := common.GetHeight(); got != r.P+2 {
		t.Fatalf("the retried batch reached %d, want %d", got, r.P+2)
	}
	if *charges != 0 {
		t.Fatalf("%d charge(s)", *charges)
	}
}

// A NON-provisional body failing its signature keeps today's handling: the
// move to the bad-transaction DB and the ban count; nothing is asked for.
func TestNonProvisionalSignatureFailureUnchanged(t *testing.T) {
	r := syncWiredRun(t, 3)
	calls := recordBodyRequests(t)
	claimHeight(otherPeer, r.Tip()+5)
	genuine := confirmedTx(t, r.Above[1].TransactionsHashes[0])
	h := genuine.Hash.GetBytes()
	forgetConfirmed(t, genuine)
	bad := badSignature(genuine)
	if err := bad.StoreToDBPoolTx(common.TransactionPoolHashesDBPrefix[:]); err != nil {
		t.Fatal(err)
	}
	r.C.Repool(t, r.Above[0])
	syncBatch(t, r.Above[:2])
	if got := common.GetHeight(); got >= r.P+2 {
		t.Fatalf("the batch with the bad-signature body applied (height %d)", got)
	}
	if !transactionsDefinition.CheckFromDBPoolTx(common.BadTransactionDBPrefix[:], h) {
		t.Fatal("a non-provisional bad body was not moved to the bad-transaction DB")
	}
	if transactionsPool.PoolsTx.BanCount(h) == 0 {
		t.Fatal("a non-provisional bad body was not ban-counted")
	}
	if requestedFrom(*calls, otherPeer, h) {
		t.Fatal("a non-provisional bad body was asked for again elsewhere")
	}
}

// keyPair is a fresh primary-scheme key, registered nowhere.
type keyPair struct {
	s    oqs.Signature
	pub  []byte
	addr common.Address
}

func newKeyPair(t *testing.T) *keyPair {
	t.Helper()
	k := &keyPair{}
	if err := k.s.Init(common.SigName(), nil); err != nil {
		t.Skipf("liboqs unavailable: %v", err)
	}
	var err error
	if k.pub, err = k.s.GenerateKeyPair(); err != nil {
		t.Fatal(err)
	}
	if k.addr, err = common.PubKeyToAddress(k.pub, true); err != nil {
		t.Fatal(err)
	}
	return k
}

func (k *keyPair) sign(t *testing.T, tx *transactionsDefinition.Transaction) {
	t.Helper()
	if est := tx.GasUsageEstimate(); est > tx.GasUsage {
		tx.GasUsage = est
	}
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	msg, err := common.SigningMessage(common.KindTx, tx.Hash.GetBytes())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := k.s.Sign(msg)
	if err != nil {
		t.Fatal(err)
	}
	if tx.Signature, err = common.GetSignatureFromBytes(append([]byte{0}, raw...), k.addr); err != nil {
		t.Fatal(err)
	}
}

// syncWiredChain is syncWiredRun for a chain the test builds itself: the
// node state of wiredchain.New on a temporary database, the sync handler's
// globals pinned.
func syncWiredChain(t *testing.T) *wiredchain.Chain {
	t.Helper()
	logger.InitLogger()
	t.Cleanup(logger.CloseLogger)
	withTempDB(t)
	savedH, savedMax, savedShift := common.GetHeight(), common.GetHeightMax(), common.ShiftToPastInReset
	t.Cleanup(func() {
		common.SetHeight(savedH)
		common.SetHeightMax(savedMax)
		common.ShiftToPastInReset = savedShift
	})
	c := wiredchain.New(t)
	withN01Node(t)
	withFreshMissingTx(t)
	withN01Clock(t)
	if statistics.GetStatsManager() == nil {
		statistics.InitStatsManager()
	}
	common.ShiftToPastInReset = 1
	clearHeaderRequests(requestedPeer)
	lastForkHeaderRequestMutex.Lock()
	delete(lastForkHeaderRequest, requestedPeer)
	lastForkHeaderRequestMutex.Unlock()
	return c
}

// TestBatchKeyRegistrationBodyStaysAndApplies: block P+2 opens identity I
// with key K, block P+3 carries I's transaction signed by K. On a node at P
// that body fails Verify only because K registers earlier in the batch: it
// is stored provisional, and the batch applies - no drop, no request
// elsewhere, no charge, no ban; inclusion ends the provisional state.
func TestBatchKeyRegistrationBodyStaysAndApplies(t *testing.T) {
	c := syncWiredChain(t)
	t.Cleanup(transactionServices.ClearExpectedTxBodies)
	p := c.Tip.GetHeader().Height
	k := newKeyPair(t)
	partner := common.GetDelegatedAccountAddress(300) // any id other than K's
	partner.ByteValue[0] ^= 0x5A
	id := common.IdentityAddress(k.addr, partner)

	fund := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: c.X.Addr, SendingTime: 1, Nonce: 7001},
		TxData:  transactionsDefinition.TxData{Recipient: id, Amount: 10_000_000_000},
		Height:  p, GasPrice: 1, GasUsage: 1_000_000,
	}
	if est := fund.GasUsageEstimate(); est > fund.GasUsage {
		fund.GasUsage = est
	}
	c.X.SignTx(t, &fund)
	c.Next(t, fund)

	var pk common.PubKey
	if err := pk.Init(k.pub, id); err != nil {
		t.Fatal(err)
	}
	pk.Primary, pk.Address, pk.MainAddress = true, k.addr, id
	opening := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: id, SendingTime: 1, Nonce: 1},
		TxData:  transactionsDefinition.TxData{Pubkey: pk},
		Height:  p + 1, GasPrice: 1, GasUsage: 1_000_000,
	}
	opening.TxData.Recipient, opening.TxData.OptData = transactionsDefinition.CommitmentRegistration(partner, nil)
	k.sign(t, &opening)
	c.Next(t, opening)

	spend := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: id, SendingTime: 1, Nonce: 2},
		TxData:  transactionsDefinition.TxData{Recipient: c.X.Addr, Amount: 1000},
		Height:  p + 2, GasPrice: 1, GasUsage: 1_000_000,
	}
	k.sign(t, &spend)
	c.Next(t, spend)
	above := make([]blocks.Block, 0, 3)
	for h := p + 1; h <= p+3; h++ {
		bl, err := blocks.LoadBlock(h)
		if err != nil {
			t.Fatal(err)
		}
		above = append(above, bl)
	}
	common.SetHeightMax(p + 10)

	services.ResetAccountsAndBlocksSync(p)
	if got := common.GetHeight(); got != p {
		t.Fatalf("the rewind landed on %d, want %d", got, p)
	}
	if _, err := pubkeys.LoadPubKeyWithPrimary(id, true); err == nil {
		t.Fatal("the rewind left K registered: the body would verify")
	}
	account.AccountsRWMutex.RLock()
	_, opened := account.Accounts.AllAccounts[id.ByteValue]
	account.AccountsRWMutex.RUnlock()
	if opened {
		t.Fatal("the rewind left I funded")
	}

	calls := recordBodyRequests(t)
	charges := countSyncCharges(t)
	forgetConfirmed(t, spend)
	deliverBx(t, provisionalSupplier, true, spend)
	h := spend.Hash.GetBytes()
	if !transactionsPool.PoolsTx.IsProvisional(h) {
		t.Fatal("a body whose key registers earlier in the batch is not provisional")
	}
	syncBatch(t, above)
	if got := common.GetHeight(); got != p+3 {
		t.Fatalf("the batch reached %d, want %d", got, p+3)
	}
	if transactionsPool.PoolsTx.IsProvisional(h) {
		t.Fatal("inclusion did not end the provisional state")
	}
	if requestedFrom(*calls, otherPeer, h) || requestedFrom(*calls, requestedPeer, h) {
		t.Fatal("an honest provisional body was asked for again")
	}
	if transactionsPool.PoolsTx.BanCount(h) != 0 || transactionsDefinition.CheckFromDBPoolTx(common.BadTransactionDBPrefix[:], h) {
		t.Fatal("an honest provisional body was banned or moved to the bad DB")
	}
	if *charges != 0 {
		t.Fatalf("%d charge(s)", *charges)
	}
}

// otherSyncPeer: a live claim of another source, the highest first; none
// when the only claims are the excluded peer's or expired.
func TestOtherSyncPeer(t *testing.T) {
	withN01Node(t)
	if _, ok := otherSyncPeer(requestedPeer); ok {
		t.Fatal("a peer was found with no claims")
	}
	claimHeight(requestedPeer, 100)
	if _, ok := otherSyncPeer(requestedPeer); ok {
		t.Fatal("the excluded peer was returned")
	}
	claimHeight(otherPeer, 90)
	claimHeight(provisionalSupplier, 95)
	if got, ok := otherSyncPeer(requestedPeer); !ok || got != provisionalSupplier {
		t.Fatalf("otherSyncPeer = %v %v, want the highest other claim", got, ok)
	}
	peerHeightClaimsMutex.Lock()
	peerHeightClaims[provisionalSupplier] = peerHeightClaim{height: 95, timestamp: time.Now().Add(-2 * ClaimExpiryDuration)}
	peerHeightClaimsMutex.Unlock()
	if got, ok := otherSyncPeer(requestedPeer); !ok || got != otherPeer {
		t.Fatalf("otherSyncPeer = %v %v, want the live claim", got, ok)
	}
}
