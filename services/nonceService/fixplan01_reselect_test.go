package nonceServices

// Fix plan 01 C4 with review F2, F4 and F5: the producer's re-select loop,
// one candidate per height, and re-production after its own block failed.

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/message"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// injectAfterFilter makes readCandidate add txs after the filter - a
// transaction the filter keeps and the check refuses - in every attempt, as
// gossip would offer it again: each one is pooled again if it left the pool
// (a blocked hash cannot be) and added while pooled and not excluded (review
// F6). It returns the number of selections that carried one.
func injectAfterFilter(t *testing.T, txs ...transactionsDefinition.Transaction) *int {
	t.Helper()
	n := new(int)
	candidateSeamForTest = func(height int64, sel []transactionsDefinition.Transaction) []transactionsDefinition.Transaction {
		added := false
		for _, tx := range txs {
			if excluded(tx.Hash.GetBytes(), height) {
				continue
			}
			poolDirect([]transactionsDefinition.Transaction{tx})
			if transactionsPool.PoolsTx.TransactionExists(tx.Hash.GetBytes()) {
				sel = append(sel, tx)
				added = true
			}
		}
		if added {
			*n++
		}
		return sel
	}
	t.Cleanup(func() { candidateSeamForTest = nil })
	return n
}

// withHonestTransfer pools an honest transfer through admission.
func withHonestTransfer(t *testing.T) transactionsDefinition.Transaction {
	t.Helper()
	honest := r4NewSender(t, 1_000_000_000_000)
	pay := honest.transfer(t, 5_000, 1, 15)
	if err := transactionServices.AdmitLocalTransactions([]transactionsDefinition.Transaction{pay}); err != nil {
		t.Fatalf("honest transfer refused: %v", err)
	}
	return pay
}

func clearExclusions(t *testing.T) {
	exclusions.Lock()
	clear(exclusions.until)
	exclusions.Unlock()
	t.Cleanup(func() {
		exclusions.Lock()
		clear(exclusions.until)
		exclusions.Unlock()
	})
}

// A transaction the check refuses by name is left out of the next selection
// (review F5), so the slot's block carries the honest transfer, never an
// empty block; one invalid on its own is blocked, the others are not
// ban-counted beyond what the check itself does.
func TestReselectAfterCheckRefusal(t *testing.T) {
	t.Run("purged refusal offered again by gossip", func(t *testing.T) {
		p := newR4Producer(t)
		clearExclusions(t)
		pay := withHonestTransfer(t)
		attacker := r4NewSender(t, 0)
		account.SetStakingEntryForTest(3, account.StakingEntry{Staker: attacker.addr.ByteValue, Stake: common.MinStakingUser, LastStakeHeight: 1})
		dust := attacker.unstake(t, 3, -r4FeeAt(t, 16), 1, 16)
		carried := injectAfterFilter(t, dust)

		bl, _ := p.slot(t)
		t.Logf("block of %d tx(s); selections carrying the dust unstake: %d", len(bl.TransactionsHashes), *carried)
		if !r4Lists(bl, pay.Hash) {
			t.Errorf("the slot's block (%d tx(s)) does not carry the honest transfer", len(bl.TransactionsHashes))
		}
		if r4Lists(bl, dust.Hash) {
			t.Error("the slot's block carries the dust unstake")
		}
		// Purged once, then left out (F5): gossip's copy is not selected
		// and ban-counted again in the slot's next attempts. (Selections
		// before the producer holds a winning second reach no check.)
		if c := transactionsPool.PoolsTx.BanCount(dust.Hash.GetBytes()); c != 1 {
			t.Errorf("the dust unstake was ban-counted %d time(s), want once", c)
		}
	})

	t.Run("named in-block conflict", func(t *testing.T) {
		p := newR4Producer(t)
		clearExclusions(t)
		pay := withHonestTransfer(t)
		// An entry one foreign lock below its limit: of two third-party
		// locks into it the filter keeps one, the check names the second
		// ("active stake lock limit on position").
		recipient := r4NewSender(t, 0).addr.ByteValue
		other := r4NewSender(t, 0).addr.ByteValue
		locks := make([]account.Lock, common.MaxForeignLocks-1)
		for i := range locks {
			locks[i] = account.Lock{Amount: common.MinStakingUser, Release: 1, InitBlock: 1, Sender: other}
		}
		account.SetStakingEntryForTest(3, account.StakingEntry{Staker: recipient, Stake: int64(len(locks)) * common.MinStakingUser, LastStakeHeight: 1, Locks: locks})
		locker := r4NewSender(t, 1_000_000_000_000_000)
		to := common.Address{ByteValue: recipient}
		release := common.MinStakingUser / 1000
		first := locker.lock(t, to, 3, common.MinStakingUser, release, 1, 20)
		second := locker.lock(t, to, 3, common.MinStakingUser, release, 2, 19)
		if poolDirect([]transactionsDefinition.Transaction{first, second}) != 2 {
			t.Fatal("setup: the pool did not take both locks")
		}
		carried := injectAfterFilter(t, second)

		bl, _ := p.slot(t)
		t.Logf("block of %d tx(s); selections carrying the second lock: %d", len(bl.TransactionsHashes), *carried)
		if !r4Lists(bl, pay.Hash) || !r4Lists(bl, first.Hash) {
			t.Errorf("the slot's block (%d tx(s)) lacks the honest transfer (%v) or the first lock (%v)", len(bl.TransactionsHashes), r4Lists(bl, pay.Hash), r4Lists(bl, first.Hash))
		}
		if r4Lists(bl, second.Hash) {
			t.Error("the slot's block carries the lock past the limit")
		}
		if !transactionsPool.PoolsTx.TransactionExists(second.Hash.GetBytes()) {
			t.Error("the conflicting lock left the pool: it is valid in a later block")
		}
		if c := transactionsPool.PoolsTx.BanCount(second.Hash.GetBytes()); c != 0 {
			t.Errorf("the conflicting lock was ban-counted %d time(s)", c)
		}
	})

	t.Run("invalid on its own", func(t *testing.T) {
		p := newR4Producer(t)
		clearExclusions(t)
		pay := withHonestTransfer(t)
		locker := r4NewSender(t, 1_000_000_000_000_000)
		// A lock into account 256: Verify takes it, the check refuses it
		// alone ("DelegatedAccountForLocking must be ... less than 256").
		bad := locker.lock(t, locker.addr, 256, common.MinStakingUser, common.MinStakingUser/1000, 1, 20)
		carried := injectAfterFilter(t, bad)

		bl, _ := p.slot(t)
		t.Logf("block of %d tx(s); selections carrying the lock: %d", len(bl.TransactionsHashes), *carried)
		if !r4Lists(bl, pay.Hash) || r4Lists(bl, bad.Hash) {
			t.Errorf("the slot's block: honest transfer %v, lock into 256 %v", r4Lists(bl, pay.Hash), r4Lists(bl, bad.Hash))
		}
		if c := transactionsPool.PoolsTx.BanCount(bad.Hash.GetBytes()); c < common.NumberWhenWillBan {
			t.Errorf("the lock into account 256 is ban-counted %d time(s), want blocked (%d)", c, common.NumberWhenWillBan)
		}
	})

	t.Run("endless injector", func(t *testing.T) {
		p := newR4Producer(t)
		clearExclusions(t)
		withHonestTransfer(t)
		attacker := r4NewSender(t, 0)
		account.SetStakingEntryForTest(3, account.StakingEntry{Staker: attacker.addr.ByteValue, Stake: common.MinStakingUser, LastStakeHeight: 1})
		fee := r4FeeAt(t, 16)
		var mu sync.Mutex
		nonce, injected := int64(0), 0
		var signErr error
		// A fresh dust unstake in every selection: every transaction
		// attempt is refused, whatever is excluded.
		candidateSeamForTest = func(height int64, sel []transactionsDefinition.Transaction) []transactionsDefinition.Transaction {
			mu.Lock()
			defer mu.Unlock()
			nonce++
			tx, err := attacker.sign(attacker.unsignedUnstake(3, -fee, nonce, 16))
			if err != nil {
				signErr = err
				return sel
			}
			poolDirect([]transactionsDefinition.Transaction{tx})
			injected++
			return append(sel, tx)
		}
		t.Cleanup(func() { candidateSeamForTest = nil })

		lookback := time.Duration(services.ProducerLookbackSeconds+1) * time.Second
		until := time.Now().Add(2 * time.Minute)
		for time.Now().Before(until) {
			resetBroadcastForTest()
			mu.Lock()
			before := injected
			mu.Unlock()
			done := make(chan time.Duration, 1)
			go func() {
				start := time.Now()
				produceCandidate(p.nonce, p.tip, p.tip.GetHeader().Height+1)
				done <- time.Since(start)
			}()
			var took time.Duration
			select {
			case took = <-done:
			case <-time.After(lookback + 15*time.Second):
				t.Fatalf("produceCandidate did not end %v after it started (the lookback window is %v)", lookback+15*time.Second, lookback)
			}
			mu.Lock()
			attempts := injected - before
			err := signErr
			mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			if took > lookback+2*time.Second {
				t.Errorf("produceCandidate took %v, past the lookback window %v and an attempt", took, lookback)
			}
			got := p.self.waitBlocks(p.seen+1, 300*time.Millisecond)
			if len(got) == p.seen {
				time.Sleep(200 * time.Millisecond)
				continue
			}
			bl := decodeOwnBlock(t, got[len(got)-1])
			t.Logf("broadcast after %d refused transaction attempts in %v: %d tx(s)", attempts, took, len(bl.TransactionsHashes))
			if len(bl.TransactionsHashes) != 0 {
				t.Errorf("the broadcast block carries %d tx(s), want the empty attempt's block", len(bl.TransactionsHashes))
			}
			if attempts < 2 {
				t.Errorf("%d transaction attempt(s) before the empty one, want at least the re-selection", attempts)
			}
			return
		}
		t.Fatal("the producer broadcast no block for two minutes")
	})
}

// A refusal that names no transaction - a check site no TxRefusal covers,
// today or after a later change - still ends in the attempt without
// transactions, as at 731543a, never in no block while the transaction
// stays pooled.
func TestUnnamedRefusalStillProducesABlock(t *testing.T) {
	p := newR4Producer(t)
	clearExclusions(t)
	withHonestTransfer(t)
	attacker := r4NewSender(t, 0)
	account.SetStakingEntryForTest(3, account.StakingEntry{Staker: attacker.addr.ByteValue, Stake: common.MinStakingUser, LastStakeHeight: 1})
	dust := attacker.unstake(t, 3, -r4FeeAt(t, 16), 1, 16)
	injectAfterFilter(t, dust)
	unnamed := 0
	checkOwnCandidate = func(bl blocks.Block, parent blocks.Block, tree *transactionsPool.MerkleTree, s blocks.AttestationSettlement) error {
		err := services.CheckOwnCandidate(bl, parent, tree, s)
		var refusal *blocks.TxRefusal
		if errors.As(err, &refusal) {
			unnamed++
			return fmt.Errorf("%w: %s", services.ErrCandidateTransfers, err.Error())
		}
		return err
	}
	t.Cleanup(func() { checkOwnCandidate = services.CheckOwnCandidate })

	bl, _ := p.slot(t)
	t.Logf("block of %d tx(s) after %d unnamed refusal(s)", len(bl.TransactionsHashes), unnamed)
	if len(bl.TransactionsHashes) != 0 || unnamed == 0 {
		t.Errorf("the slot's block carries %d tx(s) after %d unnamed refusal(s), want the attempt without transactions", len(bl.TransactionsHashes), unnamed)
	}
}

// unsignedUnstake and sign are unstake and signed without a *testing.T, for
// a seam that runs inside produceCandidate.
func (k *r4Key) unsignedUnstake(n int, amount, nonce, price int64) transactionsDefinition.Transaction {
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: 1, Nonce: nonce},
		TxData:  transactionsDefinition.TxData{Recipient: common.GetDelegatedAccountAddress(int16(n)), Amount: amount},
		Height:  common.GetHeight(), GasPrice: price,
	}
	tx.GasUsage = tx.MinGasUsage()
	return tx
}

func (k *r4Key) sign(tx transactionsDefinition.Transaction) (transactionsDefinition.Transaction, error) {
	if err := tx.CalcHashAndSet(); err != nil {
		return tx, err
	}
	msg, err := common.SigningMessage(common.KindTx, tx.Hash.GetBytes())
	if err != nil {
		return tx, err
	}
	raw, err := k.s.Sign(msg)
	if err != nil {
		return tx, err
	}
	tx.Signature, err = common.GetSignatureFromBytes(append([]byte{0}, raw...), k.addr)
	return tx, err
}

func decodeOwnBlock(t *testing.T, raw []byte) blocks.Block {
	t.Helper()
	ok, m := message.CheckValidMessage(raw)
	if !ok {
		t.Fatal("the broadcast block message does not decode")
	}
	items := m.(message.TransactionsMessage).GetTransactionsBytes()[[2]byte{'N', 0}]
	if len(items) != 1 {
		t.Fatalf("block message carries %d blocks", len(items))
	}
	bl, err := (blocks.Block{}).GetFromBytes(items[0])
	if err != nil {
		t.Fatal(err)
	}
	return bl
}

// P01-6 and review F2: two triggers at once give one broadcast, a later
// trigger at the same height on the same parent none, and once the record
// lapses the producer builds again.
func TestOneCandidatePerHeight(t *testing.T) {
	p := newR4Producer(t)
	saved := broadcastLapse
	t.Cleanup(func() { broadcastLapse = saved })
	broadcastLapse = 3 * time.Second
	h := p.tip.GetHeader().Height + 1

	until := time.Now().Add(2 * time.Minute)
	for {
		if time.Now().After(until) {
			t.Fatal("the producer broadcast no block for two minutes")
		}
		resetBroadcastForTest()
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				produceCandidate(p.nonce, p.tip, h)
			}()
		}
		close(start)
		wg.Wait()
		got := p.self.waitBlocks(p.seen+2, time.Second)
		if n := len(got) - p.seen; n > 0 {
			if n != 1 {
				t.Fatalf("two concurrent triggers broadcast %d blocks at height %d, want 1", n, h)
			}
			p.seen = len(got)
			break
		}
	}
	at := time.Now()
	produceCandidate(p.nonce, p.tip, h)
	if got := p.self.waitBlocks(p.seen+1, 300*time.Millisecond); len(got) > p.seen {
		t.Fatalf("a later trigger at height %d on the same parent broadcast another block", h)
	}
	time.Sleep(time.Until(at.Add(broadcastLapse)))
	for time.Now().Before(until) {
		produceCandidate(p.nonce, p.tip, h)
		if got := p.self.waitBlocks(p.seen+1, 300*time.Millisecond); len(got) > p.seen {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("no block was built again after the record lapsed")
}

func resetBroadcastForTest() {
	lastBroadcastMu.Lock()
	lastBroadcast.height = 0
	lastBroadcastMu.Unlock()
}

// Review F2: only our own block failing clears the record; another node's
// block failing on the same parent does not.
func TestForgetBroadcastOnlyOwnBlock(t *testing.T) {
	t.Cleanup(resetBroadcastForTest)
	parent, own, other := common.Hash{1}, common.Hash{2}, common.Hash{3}
	recordBroadcast(7, parent, own)
	forgetBroadcast(other)
	if !alreadyBroadcast(7, parent) {
		t.Fatal("another block failing on our parent cleared the record")
	}
	forgetBroadcast(own)
	if alreadyBroadcast(7, parent) {
		t.Fatal("our own block failing did not clear the record")
	}
}

// Review F2: the own block fails application on a transaction (which
// application blocks, removeFailedTransaction); the next trigger at the same
// height builds again at once - a lone validator does not wait - and the new
// block leaves the transaction out.
func TestOwnBlockFailureReproduces(t *testing.T) {
	p := newR4Producer(t)
	pay := withHonestTransfer(t)
	bl, _ := p.slot(t)
	if !r4Lists(bl, pay.Hash) {
		t.Fatalf("setup: the first block (%d tx(s)) does not carry the transfer", len(bl.TransactionsHashes))
	}
	h := p.tip.GetHeader().Height + 1

	savedFunds, savedReset := liveBlockFunds, resetToParent
	t.Cleanup(func() { liveBlockFunds, resetToParent = savedFunds, savedReset })
	failed, resets := 0, 0
	liveBlockFunds = func(b *blocks.Block, parent blocks.Block, m *transactionsPool.MerkleTree, live bool) error {
		if b.BlockHash != bl.BlockHash {
			return savedFunds(b, parent, m, live)
		}
		// What application does when the transfer breaks our own block
		// in its mutating part (removeFailedTransaction).
		failed++
		transactionsPool.RemoveBlockBreakingTransactionByHash(pay.Hash.GetBytes(), h)
		return fmt.Errorf("%w: transaction %x breaks the block", blocks.ErrNothingApplied, pay.Hash.GetBytes()[:8])
	}
	resetToParent = func(int64, error) bool { resets++; return true }
	OnMessage(faultPeer, services.GenerateBlockMessage(bl).GetBytes())
	if failed != 1 || resets != 1 {
		t.Fatalf("setup: the own block was applied %d time(s) and reset %d time(s), want one failed application", failed, resets)
	}

	// Well inside broadcastLapse: without the failure clearing the record
	// the producer would wait it out.
	until := time.Now().Add(broadcastLapse - 3*time.Second)
	for time.Now().Before(until) {
		produceCandidate(p.nonce, p.tip, h)
		got := p.self.waitBlocks(p.seen+1, 300*time.Millisecond)
		if len(got) > p.seen {
			again := decodeOwnBlock(t, got[len(got)-1])
			if again.GetHeader().Height != h || r4Lists(again, pay.Hash) {
				t.Fatalf("the block built again is at height %d (want %d) and carries the blocked transfer: %v", again.GetHeader().Height, h, r4Lists(again, pay.Hash))
			}
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("no block was built again at height %d within %v of the failure", h, broadcastLapse-3*time.Second)
}
