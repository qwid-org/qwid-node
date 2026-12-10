package transactionsPool

// Fix plan 02, R4-KEYS-01 (R2-KEYSEVM-02 folded in) with review F2, F5 and
// F6: which reveal an identity keeps is decided apart from whether it is
// protected. Within one identity the older bind wins, then the lane-eligible
// reveal, the higher gas price, the later transaction height and the
// smaller hash (transactionsDefinition.RevealPreferred); a better reveal
// always supersedes; a protected reveal displaced from its place is demoted
// to a priced entry, and promoted back when a place frees.
//
// Bind heights are faked (fakeBinds, keyed by the hash's first two bytes).

import (
	"encoding/binary"
	"errors"
	"math/rand/v2"
	"sort"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

const (
	supOwner      = 0x0001 // the owner's reveal, bind 5000
	supCopierInel = 0x0002 // a copier's reveal, bind 5400 (made after S leaked)
	supOwnerInel  = 0x0003 // the owner's, same bind, declaring 1 gas more
	supCopierElig = 0x0004 // a copier's reveal, bind 5400
	supAttack     = 0x1000 // other identities' reveals with older binds
)

func supBinds(t *testing.T, attackers int) {
	t.Helper()
	b := map[uint16]int64{supOwner: 5000, supCopierInel: 5400, supOwnerInel: 5000, supCopierElig: 5400}
	for i := 0; i < attackers; i++ {
		b[uint16(supAttack+i)] = int64(100 + i)
	}
	fakeBinds(t, b)
}

// supFlood pools n lane-eligible reveals of other identities whose binds are
// older than the owner's.
func supFlood(p *TransactionPool, from, n int) {
	for i := from; i < from+n; i++ {
		p.AddTransactionEvicting(revealFrom(uint16(0x2000+i), uint16(supAttack+i), 1), common.Hash{})
	}
}

func isProtected(p *TransactionPool, n uint16) bool {
	for _, tx := range p.ProtectedReveals() {
		if binary.BigEndian.Uint16(tx.Hash.GetBytes()) == n {
			return true
		}
	}
	return false
}

// TestOwnerRevealSupersedesCopierWhileProtectionFull is lane r4-keys'
// TestResearchR4KeysOlderBindsDisplaceOwnerAndCopierIneligibleStays with the
// fixed expectations: 1,000 older binds take the protected places, the
// owner's reveal stays pooled (demoted), the copier's reveal of the same
// identity is refused as superseded; and with the copier's pooled first, the
// owner's resend replaces it.
func TestOwnerRevealSupersedesCopierWhileProtectionFull(t *testing.T) {
	supBinds(t, common.MaxProtectedReveals)
	p := NewTransactionPool(3000, 0)
	owner := revealFrom(1, supOwner, common.RecoveryRevealGasPrice)
	p.AddTransactionEvicting(owner, common.Hash{})
	supFlood(p, 0, common.MaxProtectedReveals)
	if !p.TransactionExists(owner.Hash.GetBytes()) {
		t.Fatal("1000 reveals with older binds displaced the owner's reveal from the pool")
	}
	if isProtected(p, supOwner) {
		t.Fatal("setup: the owner's reveal kept a protected place against 1000 older binds")
	}
	copier := overEstimate(revealFrom(1, supCopierInel, 1000))
	if err := p.RevealAdmission(copier); !errors.Is(err, ErrRevealSuperseded) {
		t.Errorf("the copier's reveal (younger bind) of the owner's identity: admission %v, want superseded", err)
	}
	p.AddTransactionEvicting(copier, common.Hash{})
	if p.TransactionExists(copier.Hash.GetBytes()) || !p.TransactionExists(owner.Hash.GetBytes()) {
		t.Error("the copier's reveal displaced the owner's")
	}

	// The owner's reveal never reached this node before the copier's.
	q := NewTransactionPool(3000, 0)
	supFlood(q, 0, common.MaxProtectedReveals)
	q.AddTransactionEvicting(copier, common.Hash{})
	if !q.TransactionExists(copier.Hash.GetBytes()) {
		t.Fatal("setup: the copier's ineligible reveal was not pooled")
	}
	if err := q.RevealAdmission(owner); err != nil {
		t.Errorf("the owner's resend (older bind) with the copier's reveal pooled: admission %v, want nil", err)
	}
	q.AddTransactionEvicting(owner, common.Hash{})
	if !q.TransactionExists(owner.Hash.GetBytes()) || q.TransactionExists(copier.Hash.GetBytes()) {
		t.Error("the owner's resend did not replace the copier's reveal")
	}
}

// TestOwnerRevealByPriceAtAnyQueueState is lane r4-keys'
// TestResearchR4KeysOwnerRevealByPrice with the fixed expectations: while
// 1,000 older binds hold the protected places, (a) an eligible reveal at
// MaxGasPrice is admitted, (b) so is one at the reveal price with no place
// freed - both as priced entries - and (c) an ineligible one, unchanged.
func TestOwnerRevealByPriceAtAnyQueueState(t *testing.T) {
	supBinds(t, common.MaxProtectedReveals)
	p := NewTransactionPool(3000, 0)
	supFlood(p, 0, common.MaxProtectedReveals)
	for _, c := range []struct {
		name string
		id   uint16
		n    uint16
		inel bool
		pr   int64
	}{
		{"(a) eligible at MaxGasPrice", 1, supOwner, false, common.MaxGasPrice},
		{"(b) eligible at the reveal price", 2, supCopierElig, false, common.RecoveryRevealGasPrice},
		{"(c) ineligible at the reveal price", 3, supOwnerInel, true, common.RecoveryRevealGasPrice},
	} {
		tx := revealFrom(c.id, c.n, c.pr)
		if c.inel {
			tx = overEstimate(tx)
		}
		if err := p.RevealAdmission(tx); err != nil {
			t.Errorf("%s: admission %v, want nil", c.name, err)
		}
		p.AddTransactionEvicting(tx, common.Hash{})
		if !p.TransactionExists(tx.Hash.GetBytes()) {
			t.Errorf("%s: not pooled", c.name)
		}
	}
}

// TestEqualBindHigherPriceReplacesOwnCopy: the wallet's re-signed copy at a
// higher price (same bind, a larger hash) replaces the owner's own copy.
func TestEqualBindHigherPriceReplacesOwnCopy(t *testing.T) {
	fakeBinds(t, map[uint16]int64{1: 5000, 2: 5000})
	cheap := revealFrom(7, 1, common.RecoveryRevealGasPrice)
	dear := revealFrom(7, 2, 2*common.RecoveryRevealGasPrice)
	for _, order := range [][2]bool{{false, true}, {true, false}} {
		p := NewTransactionPool(100, 0)
		for _, first := range order {
			tx := cheap
			if first {
				tx = dear
			}
			p.AddTransactionEvicting(tx, common.Hash{})
		}
		if p.NumberOfTransactions() != 1 || !p.TransactionExists(dear.Hash.GetBytes()) {
			t.Errorf("order dear-first=%v: the identity holds the cheaper copy of its own reveal", order[0])
		}
		if !p.RevealSuperseded(cheap) || p.RevealSuperseded(dear) {
			t.Errorf("order dear-first=%v: the cheaper copy is not the superseded one", order[0])
		}
	}
}

// TestEqualBindLaterHeightReplacesOwnCopy (review F2): a copy re-signed at a
// later height for its age, at the same price, replaces the older copy
// whatever the hashes - only the owner's own copies share a bind.
func TestEqualBindLaterHeightReplacesOwnCopy(t *testing.T) {
	fakeBinds(t, map[uint16]int64{1: 5000, 2: 5000})
	old := revealFrom(7, 1, common.RecoveryRevealGasPrice) // the smaller hash
	old.Height = 100
	fresh := revealFrom(7, 2, common.RecoveryRevealGasPrice)
	fresh.Height = 101
	p := NewTransactionPool(100, 0)
	p.AddTransactionEvicting(old, common.Hash{})
	if err := p.RevealAdmission(fresh); err != nil {
		t.Errorf("a re-signed copy at a later height: admission %v, want nil", err)
	}
	p.AddTransactionEvicting(fresh, common.Hash{})
	if p.NumberOfTransactions() != 1 || !p.TransactionExists(fresh.Hash.GetBytes()) {
		t.Error("the copy re-signed at a later height did not replace the older one")
	}
}

// TestOlderBindIneligibleNotReplacedByYoungerEligible: bind age outranks lane
// eligibility - an older tool's reveal of the owner is not replaced by a
// copier's eligible reveal on a younger bind.
func TestOlderBindIneligibleNotReplacedByYoungerEligible(t *testing.T) {
	fakeBinds(t, map[uint16]int64{1: 5000, 2: 5400})
	owner := overEstimate(revealFrom(7, 1, common.RecoveryRevealGasPrice))
	copier := revealFrom(7, 2, common.MaxGasPrice)
	p := NewTransactionPool(100, 0)
	p.AddTransactionEvicting(owner, common.Hash{})
	if err := p.RevealAdmission(copier); !errors.Is(err, ErrRevealSuperseded) {
		t.Errorf("a younger-bind eligible reveal against the owner's ineligible one: admission %v, want superseded", err)
	}
	p.AddTransactionEvicting(copier, common.Hash{})
	if !p.TransactionExists(owner.Hash.GetBytes()) || p.TransactionExists(copier.Hash.GetBytes()) {
		t.Error("the copier's eligible reveal on a younger bind replaced the owner's")
	}
	q := NewTransactionPool(100, 0)
	q.AddTransactionEvicting(copier, common.Hash{})
	q.AddTransactionEvicting(owner, common.Hash{})
	if !q.TransactionExists(owner.Hash.GetBytes()) || q.TransactionExists(copier.Hash.GetBytes()) {
		t.Error("the owner's ineligible reveal on the older bind did not replace the copier's")
	}
}

// demotionPool: capacity 8 (protectCap 4), the reveals of identities 2..5
// (binds 20..50) protected, then identity 1 (bind 10).
func demotionPool(t *testing.T) *TransactionPool {
	t.Helper()
	binds := map[uint16]int64{}
	for i := uint16(1); i <= 6; i++ {
		binds[i] = 10 * int64(i)
	}
	fakeBinds(t, binds)
	p := NewTransactionPool(8, 0)
	for i := uint16(2); i <= 5; i++ {
		p.AddTransactionEvicting(revealFrom(i, i, 1), common.Hash{})
	}
	if len(p.ProtectedReveals()) != 4 {
		t.Fatalf("setup: %d protected", len(p.ProtectedReveals()))
	}
	p.AddTransactionEvicting(revealFrom(1, 1, 1), common.Hash{})
	return p
}

// TestDisplacedProtectedRevealIsDemoted: a better-ranked reveal takes the
// worst protected place; the reveal it displaces stays pooled as a priced
// entry.
func TestDisplacedProtectedRevealIsDemoted(t *testing.T) {
	p := demotionPool(t)
	if !p.TransactionExists(revealFrom(5, 5, 1).Hash.GetBytes()) {
		t.Fatal("the displaced protected reveal (bind 50) was dropped, not demoted")
	}
	if isProtected(p, 5) || !isProtected(p, 1) || len(p.ProtectedReveals()) != 4 || p.NumberOfTransactions() != 5 {
		t.Errorf("after the demotion: 5 protected %v, 1 protected %v, %d protected, %d pooled",
			isProtected(p, 5), isProtected(p, 1), len(p.ProtectedReveals()), p.NumberOfTransactions())
	}
}

// TestDemotedRevealPromotedWhenAPlaceFrees (review F5): when a protected
// reveal leaves, the best-ranked unprotected eligible reveal takes its
// place - the demoted older bind, not a younger newcomer.
func TestDemotedRevealPromotedWhenAPlaceFrees(t *testing.T) {
	p := demotionPool(t)
	young := revealFrom(6, 6, 1) // bind 60
	p.AddTransactionEvicting(young, common.Hash{})
	if !p.TransactionExists(young.Hash.GetBytes()) || isProtected(p, 6) {
		t.Fatal("setup: the younger reveal is not pooled unprotected")
	}
	p.RemoveTransactionByHash(revealFrom(1, 1, 1).Hash.GetBytes()) // a block included it
	if !isProtected(p, 5) || isProtected(p, 6) || len(p.ProtectedReveals()) != 4 {
		t.Errorf("the freed place: demoted bind 50 protected %v, bind 60 protected %v, %d protected",
			isProtected(p, 5), isProtected(p, 6), len(p.ProtectedReveals()))
	}
}

// TestRevealLastAtEqualPriceEviction: at an equal price the pool evicts a
// transfer before a reveal, whatever the heap order. The reveal goes in
// first, so heap order alone would evict it.
func TestRevealLastAtEqualPriceEviction(t *testing.T) {
	fakeBinds(t, map[uint16]int64{1: 10})
	p := NewTransactionPool(4, 0)
	reveal := overEstimate(revealFrom(1, 1, 5)) // a priced entry
	p.AddTransactionEvicting(reveal, common.Hash{})
	for i := uint16(0); i < 3; i++ {
		p.AddTransactionEvicting(transferN(0x100+i, 5), common.Hash{})
	}
	_, evicted := p.AddTransactionEvicting(transferN(0x200, 6), common.Hash{})
	if evicted == nil || binary.BigEndian.Uint16(evicted) == 1 || !p.TransactionExists(reveal.Hash.GetBytes()) {
		t.Errorf("a better-paying transfer evicted the reveal tying the cheapest transfers (evicted %x)", evicted)
	}
}

// checkRevealInvariants: heap positions agree with the heaps; one reveal per
// identity; the protected reveals are the best min(protectCap, eligible) by
// bind then hash, every other eligible one promotable; the pending spend per
// sender is the sum over its pooled transactions.
func checkRevealInvariants(t *testing.T, p *TransactionPool) {
	t.Helper()
	p.rwmutex.RLock()
	defer p.rwmutex.RUnlock()
	for i, it := range p.protectedQ {
		if it.rIndex != i || !it.protected || !it.eligible {
			t.Fatalf("protected heap entry %d: rIndex %d protected %v eligible %v", i, it.rIndex, it.protected, it.eligible)
		}
	}
	for i, it := range p.promotable.revealWorstFirst {
		if it.rIndex != i || it.protected || !it.eligible {
			t.Fatalf("promotable heap entry %d: rIndex %d protected %v eligible %v", i, it.rIndex, it.protected, it.eligible)
		}
	}
	for i, it := range p.minQueue {
		if it.minIndex != i {
			t.Fatalf("minQueue entry %d has minIndex %d", i, it.minIndex)
		}
	}
	var eligible []*Item
	for s, it := range p.revealOf {
		if it.GetSenderAddress().ByteValue != s || p.items[it.value] != it {
			t.Fatal("revealOf names an entry that is not the identity's pooled reveal")
		}
		if it.eligible {
			eligible = append(eligible, it)
		}
	}
	if len(eligible) != len(p.protectedQ)+p.promotable.Len() {
		t.Fatalf("%d eligible reveals, %d protected + %d promotable", len(eligible), len(p.protectedQ), p.promotable.Len())
	}
	sort.Slice(eligible, func(i, j int) bool { return revealBetter(eligible[i], eligible[j]) })
	for i, it := range eligible {
		if want := i < p.protectCap(); it.protected != want {
			t.Fatalf("eligible reveal ranked %d (bind %d): protected %v, want %v", i, it.bindHeight, it.protected, want)
		}
	}
	sum := map[[common.AddressLength]byte]int64{}
	for _, tx := range p.transactions {
		sum[tx.GetSenderAddress().ByteValue] += txSpend(tx)
	}
	for s, v := range p.pendingBySender {
		if sum[s] != v {
			t.Fatalf("pending spend of %x is %d, its pooled transactions spend %d", s, v, sum[s])
		}
	}
	for s, v := range sum {
		if p.pendingBySender[s] != v {
			t.Fatalf("pending spend of %x is %d, its pooled transactions spend %d", s, p.pendingBySender[s], v)
		}
	}
}

// TestRevealPoolInvariantsUnderRandomOperations runs random admissions,
// inclusions and drops of reveals and transfers through a small pool.
func TestRevealPoolInvariantsUnderRandomOperations(t *testing.T) {
	binds := map[uint16]int64{}
	for n := uint16(1); n < 0x800; n++ {
		binds[n] = int64(n%37) + 1 // many equal binds
	}
	fakeBinds(t, binds)
	rng := rand.New(rand.NewPCG(1, 2))
	p := NewTransactionPool(24, 0) // protects 12
	var pooled []transactionsDefinition.Transaction
	for step := 0; step < 4000; step++ {
		switch op := rng.IntN(10); {
		case op < 5:
			tx := revealFrom(uint16(1+rng.IntN(30)), uint16(1+rng.IntN(0x7FE)), int64(1+rng.IntN(5)))
			tx.Height = int64(rng.IntN(3))
			if rng.IntN(4) == 0 {
				tx = overEstimate(tx)
			}
			tx.GasUsage += int64(rng.IntN(2)) // a fee for the pending sums
			p.AddTransactionEvicting(tx, common.Hash{})
			pooled = append(pooled, tx)
		case op < 7:
			tx := transferN(uint16(0x800+rng.IntN(0x700)), int64(1+rng.IntN(5)))
			tx.GasUsage = int64(rng.IntN(3))
			p.AddTransactionEvicting(tx, common.Hash{})
			pooled = append(pooled, tx)
		case op < 9 && len(pooled) > 0:
			tx := pooled[rng.IntN(len(pooled))]
			if rng.IntN(2) == 0 {
				p.RemoveTransactionByHash(tx.Hash.GetBytes())
			} else {
				p.DropTransactionByHash(tx.Hash.GetBytes())
			}
		default:
			p.Clear()
		}
		checkRevealInvariants(t, p)
	}
}

// TestPruneReachesUnprotectedWhileProtectionFull (review F1, R4-KEYS-03): with
// every protected place held, the prune still judges the unprotected reveals,
// and one whose fee its sender no longer holds leaves the pool.
func TestPruneReachesUnprotectedWhileProtectionFull(t *testing.T) {
	supBinds(t, common.MaxProtectedReveals)
	saved := revealBalanceOf
	t.Cleanup(func() { revealBalanceOf = saved })
	broke := revealFrom(1, supOwner, common.MaxGasPrice) // bind 5000, younger than the flood
	broke.GasUsage = broke.GasUsageEstimate()
	revealBalanceOf = func(sender [common.AddressLength]byte, _ int64) int64 {
		if sender == broke.GetSenderAddress().ByteValue {
			return 0
		}
		return 1 << 40
	}
	p := NewTransactionPool(3000, 0)
	supFlood(p, 0, common.MaxProtectedReveals) // fee 0: affordable
	p.AddTransactionEvicting(broke, common.Hash{})
	if !p.TransactionExists(broke.Hash.GetBytes()) || isProtected(p, supOwner) {
		t.Fatal("setup: the unaffordable reveal is not pooled unprotected")
	}
	if n := p.PruneDeadReveals(10, common.MaxProtectedReveals); n != 1 || p.TransactionExists(broke.Hash.GetBytes()) {
		t.Fatalf("the prune dropped %d reveal(s); the unaffordable unprotected one pooled %v", n, p.TransactionExists(broke.Hash.GetBytes()))
	}
	if len(p.ProtectedReveals()) != common.MaxProtectedReveals {
		t.Fatal("the prune dropped an affordable protected reveal")
	}
	checkRevealInvariants(t, p)
}

// supIdentityReveals are the hash ids of identity 1's pooled reveals, as the
// producer reads them.
func supIdentityReveals(p *TransactionPool) []uint16 {
	var out []uint16
	id := revealFrom(1, 0, 1)
	for _, tx := range p.PeekRecoveryReveals() {
		if tx.GetSenderAddress() == id.GetSenderAddress() {
			out = append(out, binary.BigEndian.Uint16(tx.Hash.GetBytes()))
		}
	}
	return out
}

// TestOwnerRevealOutlastsRefill is lane r4-refute-keys01's
// TestResearchR4RefuteKeys01RefillAfterEveryBlock with the fixed expectations
// (review F6 a): the owner's reveal is admitted while older binds hold every
// protected place, takes a place a block frees, and no refill displaces it -
// it is demoted, never dropped.
func TestOwnerRevealOutlastsRefill(t *testing.T) {
	supBinds(t, 3*common.MaxProtectedReveals)
	p := NewTransactionPool(5000, 0) // protects 1000, as the real pool
	owner := revealFrom(1, supOwner, common.RecoveryRevealGasPrice)
	supFlood(p, 0, common.MaxProtectedReveals)
	if err := p.RevealAdmission(owner); err != nil {
		t.Fatalf("the owner's reveal with every protected place held: admission %v, want nil", err)
	}
	p.AddTransactionEvicting(owner, common.Hash{})
	next := common.MaxProtectedReveals
	for _, consumed := range []int{100, common.MaxProtectedReveals} {
		for _, tx := range p.ProtectedReveals()[:consumed] { // a block includes them
			p.RemoveTransactionByHash(tx.Hash.GetBytes())
		}
		if !isProtected(p, supOwner) {
			t.Fatalf("a block consumed %d protected reveals; the owner's was not promoted", consumed)
		}
		supFlood(p, next, 2*consumed) // older binds than the owner's
		next += 2 * consumed
		if ids := supIdentityReveals(p); len(ids) != 1 || ids[0] != supOwner {
			t.Fatalf("after a refill of %d the identity holds %04x, want the owner's reveal", 2*consumed, ids)
		}
	}
	checkRevealInvariants(t, p)
}

// TestOwnerRevealNeedsNoRaceThroughJam is lane r4-refute-keys01's
// TestResearchR4RefuteKeys01JamRaceAndSupersede with the fixed expectations
// (review F6 a): with the protected places held - drained and refilled or
// not - the owner's reveal is admitted and the copier's ineligible reveal of
// the identity is superseded; there is no race.
func TestOwnerRevealNeedsNoRaceThroughJam(t *testing.T) {
	supBinds(t, 1200)
	owner := revealFrom(1, supOwner, common.RecoveryRevealGasPrice)
	copier := overEstimate(revealFrom(1, supCopierInel, 1000))
	for _, refill := range []bool{false, true} {
		p := NewTransactionPool(3000, 0)
		supFlood(p, 0, common.MaxProtectedReveals)
		for _, tx := range p.ProtectedReveals()[:100] {
			p.RemoveTransactionByHash(tx.Hash.GetBytes())
		}
		if refill {
			supFlood(p, common.MaxProtectedReveals, 100)
		}
		if err := p.RevealAdmission(owner); err != nil {
			t.Fatalf("refill %v: the owner's reveal: admission %v, want nil", refill, err)
		}
		p.AddTransactionEvicting(owner, common.Hash{})
		if err := p.RevealAdmission(copier); !errors.Is(err, ErrRevealSuperseded) {
			t.Fatalf("refill %v: the copier's reveal: admission %v, want superseded", refill, err)
		}
		p.AddTransactionEvicting(copier, common.Hash{})
		if ids := supIdentityReveals(p); len(ids) != 1 || ids[0] != supOwner {
			t.Fatalf("refill %v: the producer reads %04x, want the owner's reveal", refill, ids)
		}
	}
}

// TestRevealRaceAtFullCapPricePool pins the residual (review F2 change 4):
// "no race" holds only while the pool is not full at the owner's price. A
// pool full of entries at MaxGasPrice, protected places held, takes neither
// the owner's reveal nor the copier's while the identity holds none; once a
// slot frees whoever comes first enters, and the owner's next resend
// supersedes the copier's.
func TestRevealRaceAtFullCapPricePool(t *testing.T) {
	supBinds(t, common.MaxProtectedReveals)
	const capacity = 3000
	p := NewTransactionPool(capacity, 0)
	supFlood(p, 0, common.MaxProtectedReveals)
	for n := uint16(0x8000); p.NumberOfTransactions() < capacity; n++ {
		p.AddTransactionEvicting(transferN(n, common.MaxGasPrice), common.Hash{})
	}
	owner := revealFrom(1, supOwner, common.MaxGasPrice)
	copier := revealFrom(1, supCopierElig, common.MaxGasPrice)
	if p.RevealAdmission(owner) == nil || p.RevealAdmission(copier) == nil {
		t.Fatal("a pool full at MaxGasPrice admitted a reveal that cannot be protected")
	}
	p.DropTransactionByHash(transferN(0x8000, common.MaxGasPrice).Hash.GetBytes()) // a slot frees
	p.AddTransactionEvicting(copier, common.Hash{})                                // the copier is first
	if !p.TransactionExists(copier.Hash.GetBytes()) {
		t.Fatal("setup: the copier's reveal did not take the freed slot")
	}
	if err := p.RevealAdmission(owner); err != nil {
		t.Fatalf("the owner's resend against the copier's pooled reveal: admission %v, want nil", err)
	}
	p.AddTransactionEvicting(owner, common.Hash{})
	if ids := supIdentityReveals(p); len(ids) != 1 || ids[0] != supOwner {
		t.Fatalf("the identity holds %04x, want the owner's reveal", ids)
	}
}

// TestUnprotectedRevealEvictionResidual is lane r4-keys'
// TestResearchR3KeysR2KEYSEVM02OwnerRevealDemotedThenEvicted rewritten as the
// residual pin the plan names: behind 1,000 older binds the owner's reveal at
// the reveal price is a priced entry, and a flood at one more evicts it; the
// same reveal at MaxGasPrice stays, since nothing outbids it.
func TestUnprotectedRevealEvictionResidual(t *testing.T) {
	supBinds(t, common.MaxProtectedReveals)
	for _, c := range []struct {
		price int64
		stays bool
	}{{common.RecoveryRevealGasPrice, false}, {common.MaxGasPrice, true}} {
		const capacity = 3000
		p := NewTransactionPool(capacity, 0)
		supFlood(p, 0, common.MaxProtectedReveals)
		owner := revealFrom(1, supOwner, c.price)
		p.AddTransactionEvicting(owner, common.Hash{})
		flood := min(c.price+1, common.MaxGasPrice)
		for n := uint16(0x8000); n < 0x8000+capacity; n++ {
			p.AddTransactionEvicting(transferN(n, flood), common.Hash{})
		}
		if got := p.TransactionExists(owner.Hash.GetBytes()); got != c.stays {
			t.Errorf("owner's reveal at %d after a flood at %d: pooled %v, want %v", c.price, flood, got, c.stays)
		}
	}
}
