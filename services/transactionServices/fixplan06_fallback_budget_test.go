package transactionServices

import (
	"bytes"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// R4-NETWORK-01 (fix plan 06): fallback bodies are charged to the delegated
// account that produced the header listing them - one maximal block's
// bodies each (transactionsPool.FallbackPayerBytes) - not to the source IP
// serving it; every slot listing a body may pay for it, and a verified copy
// is never refused. Ports of run 4's TestResearchR4FallbackBudgetPerSource
// and TestResearchR4FallbackGlobalBudgetStarvesOthers.

const (
	payerM, payerP = 1, 2
	// bigOptBytes keeps MinGasUsage = 100 x len(OptData) + 30,000 under
	// MaxGasUsage, as run 4's lane did.
	bigOptBytes = 133_000
)

var budgetServer = [4]byte{198, 51, 100, 60}

func withFreshBodyPool(t *testing.T) {
	t.Helper()
	saved := transactionsPool.PoolsTx
	transactionsPool.PoolsTx = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 0)
	t.Cleanup(func() { transactionsPool.PoolsTx = saved })
}

// keylessBodies are n keyless transfers numbered from first (stored
// provisional), with opt bytes of OptData each.
func keylessBodies(t *testing.T, first, n, opt int) ([]transactionsDefinition.Transaction, []common.Hash) {
	t.Helper()
	bodies := make([]transactionsDefinition.Transaction, 0, n)
	hashes := make([]common.Hash, 0, n)
	for i := first; i < first+n; i++ {
		tx := keylessTxN(t, i)
		if opt > 0 {
			tx.TxData.OptData = bytes.Repeat([]byte{0xB1}, opt)
			tx.GasUsage = tx.MinGasUsage()
			if err := tx.CalcHashAndSet(); err != nil {
				t.Fatal(err)
			}
		}
		bodies, hashes = append(bodies, tx), append(hashes, tx.Hash)
	}
	return bodies, hashes
}

// deliverBodies sends bodies as bx answers, up to 100 a frame.
func deliverBodies(bodies []transactionsDefinition.Transaction) {
	for i := 0; i < len(bodies); i += 100 {
		OnMessage(budgetServer, bxMessage(bodies[i:min(i+100, len(bodies))]...))
	}
}

func storedBytes(bodies []transactionsDefinition.Transaction) (n, size int) {
	for _, b := range bodies {
		if inD0(b.Hash.GetBytes()) {
			n++
			size += len(b.GetBytes())
		}
	}
	return n, size
}

// fillPayer makes the slot of ip, paid by payer, list big bodies and then
// small ones past payer's budget, and delivers them all: payer is left
// with less room than one small body. It returns the bodies.
func fillPayer(t *testing.T, ip [4]byte, payer, first int, extra ...common.Hash) []transactionsDefinition.Transaction {
	t.Helper()
	big, bigHashes := keylessBodies(t, first, transactionsPool.FallbackPayerBytes()/bigOptBytes+5, bigOptBytes)
	small, smallHashes := keylessBodies(t, first+len(big), 300, 0)
	hashes := append(append(bigHashes, smallHashes...), extra...)
	if !ExpectFallbackBodies(ip, slotHeader(hashes), tipAt(60), payer, hashes) {
		t.Fatal("fixture: the slot was refused")
	}
	deliverBodies(big)
	deliverBodies(small)
	all := append(big, small...)
	if n, _ := storedBytes(all); n == len(all) {
		t.Fatal("fixture: every body of the filling slot was stored - the payer has room left")
	}
	return all
}

func TestFallbackBudgetIsPerProducer(t *testing.T) {
	withBxTestDB(t)
	withFreshBodyPool(t)
	withBodyClocks(t)
	connected := map[[4]byte]bool{}
	withConnectedPeers(t, connected)
	budget := transactionsPool.FallbackPayerBytes()

	// Producer M's equivocating h+1 headers from 8 source IPs, 40 big bodies
	// each: more than one block's bodies in all.
	var all []transactionsDefinition.Transaction
	for s := 0; s < 8; s++ {
		ip := [4]byte{203, 0, 113, byte(150 + s)}
		connected[ip] = true
		bodies, hashes := keylessBodies(t, s*100, 40, bigOptBytes)
		if !ExpectFallbackBodies(ip, slotHeader(hashes), tipAt(60), payerM, hashes) {
			t.Fatalf("source %d: slot refused", s)
		}
		deliverBodies(bodies)
		all = append(all, bodies...)
	}
	n, size := storedBytes(all)
	t.Logf("producer M from 8 source IPs: %d of %d bodies stored, %d bytes (budget %d)", n, len(all), size, budget)
	if size > budget {
		t.Fatalf("one producer's fallback headers stored %d bytes, above its budget %d", size, budget)
	}

	// A ninth source's h+1 header by producer P.
	other := [4]byte{198, 51, 100, 77}
	connected[other] = true
	small, hashes := keylessBodies(t, 5000, 1, 0)
	if !ExpectFallbackBodies(other, slotHeader(hashes), tipAt(60), payerP, hashes) {
		t.Fatal("ninth source: slot refused")
	}
	deliverBodies(small)
	if !inD0(small[0].Hash.GetBytes()) {
		t.Fatal("producer M's headers starved another producer's fallback body")
	}
}

func TestFallbackProducerBudgetSpansSources(t *testing.T) {
	withBxTestDB(t)
	withFreshBodyPool(t)
	now := withBodyClocks(t)
	a, b := [4]byte{203, 0, 113, 140}, [4]byte{203, 0, 113, 141}
	connected := map[[4]byte]bool{a: true, b: true}
	withConnectedPeers(t, connected)
	budget := transactionsPool.FallbackPayerBytes()

	// One maximal block's bodies come through one slot.
	bodiesA, hashesA := keylessBodies(t, 0, budget/bigOptBytes+20, bigOptBytes)
	if !ExpectFallbackBodies(a, slotHeader(hashesA), tipAt(60), payerM, hashesA) {
		t.Fatal("slot a refused")
	}
	deliverBodies(bodiesA)
	_, sizeA := storedBytes(bodiesA)
	if sizeA <= 16<<20 || sizeA < budget-len(bodiesA[0].GetBytes()) {
		t.Fatalf("one slot stored %d bytes: a maximal block (%d bytes) does not come through it", sizeA, budget)
	}
	// M from a second source IP: nothing more.
	bodiesB, hashesB := keylessBodies(t, 1000, 20, bigOptBytes)
	if !ExpectFallbackBodies(b, slotHeader(hashesB), tipAt(60), payerM, hashesB) {
		t.Fatal("slot b refused")
	}
	deliverBodies(bodiesB)
	_, sizeB := storedBytes(bodiesB)
	t.Logf("producer M: %d bytes through a, %d through b (budget %d)", sizeA, sizeB, budget)
	if sizeA+sizeB > budget {
		t.Fatalf("producer M stored %d bytes over two source IPs, above its budget %d", sizeA+sizeB, budget)
	}

	// The slots drop; the sweep after their window frees the bodies and
	// the budget.
	connected[a], connected[b] = false, false
	*now = now.Add(common.SolicitedBodyWindow + time.Second)
	BodyExpected(hashesA[0].GetBytes())
	transactionsPool.PoolsTx.SweepReleasedBodies()
	if n, _ := storedBytes(append(bodiesA, bodiesB...)); n != 0 {
		t.Fatalf("%d bodies outlived their dropped slots and the sweep", n)
	}
	connected[a] = true
	again, hashes := keylessBodies(t, 2000, 1, bigOptBytes)
	if !ExpectFallbackBodies(a, slotHeader(hashes), tipAt(61), payerM, hashes) {
		t.Fatal("slot a refused after the sweep")
	}
	deliverBodies(again)
	if !inD0(again[0].Hash.GetBytes()) {
		t.Fatal("the sweep did not free producer M's budget")
	}
}

// Producer M's budget is spent; P's slot lists the same hashes as M's: the
// bodies are stored and charged to P.
func TestSharedHashChargedToSlotWithRoom(t *testing.T) {
	withBxTestDB(t)
	withFreshBodyPool(t)
	withBodyClocks(t)
	a, b := [4]byte{203, 0, 113, 142}, [4]byte{203, 0, 113, 143}
	withConnectedPeers(t, map[[4]byte]bool{a: true, b: true})
	shared, sharedHashes := keylessBodies(t, 9000, 10, 0)
	fillPayer(t, a, payerM, 0, sharedHashes...)
	if !ExpectFallbackBodies(b, slotHeader(sharedHashes), tipAt(60), payerP, sharedHashes) {
		t.Fatal("slot b refused")
	}
	deliverBodies(shared)
	if n, _ := storedBytes(shared); n != len(shared) {
		t.Fatalf("%d of %d bodies listed by a full producer's slot and one with room were stored", n, len(shared))
	}
}

// A provisional copy charged to a producer whose budget is then spent: the
// verified copy of the same hash is stored all the same.
func TestVerifiedCopyNeverRefusedForBudget(t *testing.T) {
	signer := admitSender(t, 1_000_000_000_000)
	withBodyClocks(t)
	a := [4]byte{203, 0, 113, 144}
	withConnectedPeers(t, map[[4]byte]bool{a: true})
	x := signer.signed(t, pricedTransfer(signer, 1, 1))
	short := x
	sig, err := common.GetSignatureFromBytes([]byte{0, 1}, x.TxParam.Sender)
	if err != nil {
		t.Fatal(err)
	}
	short.Signature = sig

	// The short copy first, then the bodies that spend the budget.
	big, bigHashes := keylessBodies(t, 0, transactionsPool.FallbackPayerBytes()/bigOptBytes+5, bigOptBytes)
	small, smallHashes := keylessBodies(t, len(big), 300, 0)
	hashes := append(append([]common.Hash{x.Hash}, bigHashes...), smallHashes...)
	if !ExpectFallbackBodies(a, slotHeader(hashes), tipAt(60), payerM, hashes) {
		t.Fatal("slot refused")
	}
	deliverBodies([]transactionsDefinition.Transaction{short})
	if !transactionsPool.PoolsTx.IsProvisional(x.Hash.GetBytes()) {
		t.Fatal("fixture: the short copy was not stored provisional")
	}
	deliverBodies(big)
	deliverBodies(small)
	if n, _ := storedBytes(append(big, small...)); n == len(big)+len(small) {
		t.Fatal("fixture: the payer has room left")
	}

	deliverBodies([]transactionsDefinition.Transaction{x})
	stored, provisional, err := transactionsPool.PoolsTx.LoadBody(x.Hash.GetBytes())
	if err != nil || provisional || !bytes.Equal(stored.Signature.GetBytes(), x.Signature.GetBytes()) {
		t.Fatalf("the verified copy was not stored over the provisional one (provisional %v, err %v)", provisional, err)
	}
}
