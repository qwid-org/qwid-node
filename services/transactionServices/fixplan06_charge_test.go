package transactionServices

import (
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// R4-NETWORK-02 (fix plan 06).

func withFreshDeferredCharges(t *testing.T) {
	t.Helper()
	deferredCharges.Lock()
	saved := deferredCharges.m
	deferredCharges.m = map[[4]byte]deferredCharge{}
	deferredCharges.Unlock()
	t.Cleanup(func() { deferredCharges.Lock(); deferredCharges.m = saved; deferredCharges.Unlock() })
}

// Port of run 4's TestResearchR4ForgedSignatureAtNextHeightNotCharged: a
// forgery stamped h+1 is charged once, on the source's next frame after h+1
// applies; a peer's height claim no longer exempts a forgery stamped h.
func TestForgedSignatureAtNextHeightChargedAfterIt(t *testing.T) {
	settledHeight(t)
	withFreshDeferredCharges(t)
	victim, forger := m1NewKey(t), m1NewKey(t)
	m1Fund(t, []common.Address{victim.addr})
	victim.register(t)
	calls := countPenalties(t)
	h := common.GetHeight()
	src := [4]byte{10, 77, 1, 2}

	next := m1Transfer(victim.addr, 5_000_000, 12)
	next.Height = h + 1
	forger.sign(t, &next)
	next.Signature, _ = common.GetSignatureFromBytes(next.Signature.GetBytes(), victim.addr)
	for i := 0; i < 20; i++ {
		OnMessage(src, m1Gossip(t, tcpip.TransactionTopic, next))
	}
	assertNotAdmitted(t, "forged at h+1", next)
	if *calls != 0 {
		t.Fatalf("a forgery stamped h+1 was charged %d time(s) before h+1 applied", *calls)
	}
	common.SetHeight(h + 1) // block h+1 applied
	honest := victim.signed(t, m1Transfer(victim.addr, 5_000_000, 14))
	OnMessage(src, m1Gossip(t, tcpip.TransactionTopic, honest))
	if *calls != 1 {
		t.Fatalf("the source's next frame after h+1 applied charged %d time(s), want 1 for the parked forgery", *calls)
	}
	OnMessage(src, m1Gossip(t, tcpip.TransactionTopic, honest))
	if *calls != 1 {
		t.Fatalf("the parked forgery was charged again: %d charges", *calls)
	}

	saved := common.GetSyncTarget()
	common.SetSyncTarget(common.GetHeight() + 5) // what two lying 'hi' claims set
	t.Cleanup(func() { common.SetSyncTarget(saved) })
	lying := m1Transfer(victim.addr, 5_000_000, 13)
	lying.Height = common.GetHeight()
	forger.sign(t, &lying)
	lying.Signature, _ = common.GetSignatureFromBytes(lying.Signature.GetBytes(), victim.addr)
	before := *calls
	OnMessage([4]byte{10, 77, 1, 3}, m1Gossip(t, tcpip.TransactionTopic, lying))
	if got := *calls - before; got != 1 {
		t.Fatalf("a forgery under a peer-claimed sync target above our height charged %d time(s), want 1", got)
	}
}

// A relay of a transaction stamped h+1 and signed with a key the identity
// registers in block h+1 is not charged, before or after h+1 applies.
func TestRelayOfKeyRegisteredAtNextHeightNotCharged(t *testing.T) {
	settledHeight(t)
	withFreshDeferredCharges(t)
	victim, later := m1NewKey(t), m1NewKey(t)
	m1Fund(t, []common.Address{victim.addr})
	victim.register(t)
	calls := countPenalties(t)
	h := common.GetHeight()
	src := [4]byte{10, 77, 2, 1}

	tx := m1Transfer(victim.addr, 5_000_000, 21)
	tx.Height = h + 1
	later.sign(t, &tx)
	tx.Signature, _ = common.GetSignatureFromBytes(tx.Signature.GetBytes(), victim.addr)
	OnMessage(src, m1Gossip(t, tcpip.TransactionTopic, tx))
	if *calls != 0 {
		t.Fatalf("the relay was charged %d time(s) at our height %d", *calls, h)
	}

	common.SetHeight(h + 1) // block h+1 applied: it registers the key
	pk := later.enclosed(t, victim.addr)
	if err := blocks.StorePubKey(pk); err != nil {
		t.Fatal(err)
	}
	if err := blocks.StorePubKeyInPatriciaTrie(pk, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
	if err := pubkeys.StoreRegistrationHeight(later.addr, h+1); err != nil { // its PR record, as application writes it
		t.Fatal(err)
	}
	other := victim.signed(t, m1Transfer(victim.addr, 5_000_000, 22))
	OnMessage(src, m1Gossip(t, tcpip.TransactionTopic, other))
	if *calls != 0 {
		t.Fatalf("the relay of a transaction signed with a key registered at h+1 was charged %d time(s) after h+1 applied", *calls)
	}
}

func TestDeferredChargesBounded(t *testing.T) {
	withFreshDeferredCharges(t)
	k := m1NewKey(t)
	tx := k.signed(t, m1Transfer(k.addr, 1, 1))
	for i := 0; i < 2*maxDeferredChargeSources; i++ {
		deferCharge([4]byte{10, 0, byte(i >> 8), byte(i)}, tx)
	}
	deferredCharges.Lock()
	n := len(deferredCharges.m)
	_, newest := deferredCharges.m[[4]byte{10, 0, 0, 255}]
	deferredCharges.Unlock()
	if n != maxDeferredChargeSources || !newest {
		t.Fatalf("%d sources parked (bound %d), newest kept %v", n, maxDeferredChargeSources, newest)
	}
}

// NET-1 (final review): a scheme change recorded after a parked
// transaction's stamp may have voided the key that signed it - valid on every
// node when it was relayed - so the parked transaction is dropped uncharged.
// A change at the stamp itself, which the signer's node had applied, leaves
// the charge; an unreadable change record charges nobody.
func TestDeferredChargeDroppedAfterSchemeChange(t *testing.T) {
	settledHeight(t)
	withFreshDeferredCharges(t)
	victim, forger := m1NewKey(t), m1NewKey(t)
	m1Fund(t, []common.Address{victim.addr})
	victim.register(t)
	calls := countPenalties(t)
	h := common.GetHeight()
	forged := func(nonce, height int64) transactionsDefinition.Transaction {
		tx := m1Transfer(victim.addr, 5_000_000, nonce)
		tx.Height = height
		forger.sign(t, &tx)
		tx.Signature, _ = common.GetSignatureFromBytes(tx.Signature.GetBytes(), victim.addr)
		return tx
	}
	gossip := func(src [4]byte, tx transactionsDefinition.Transaction) {
		OnMessage(src, m1Gossip(t, tcpip.TransactionTopic, tx))
	}
	after, faulted, atStamp := [4]byte{10, 77, 3, 1}, [4]byte{10, 77, 3, 2}, [4]byte{10, 77, 3, 3}

	// A change at the stamp itself: the charge stands.
	gossip(atStamp, forged(41, h+1))
	if err := pubkeys.RecordSchemeChange(h+1, pubkeys.SchemeChangePausePrimary); err != nil {
		t.Fatal(err)
	}
	common.SetHeight(h + 1) // block h+1 applied: it paused the primary
	gossip(atStamp, victim.signed(t, m1Transfer(victim.addr, 5_000_000, 44)))
	if *calls != 1 {
		t.Fatalf("a forgery stamped at the scheme change's own height charged %d time(s), want 1", *calls)
	}

	// A change above the stamp, or an unreadable change record: no charge.
	gossip(after, forged(42, h+2))
	gossip(faulted, forged(43, h+2))
	if *calls != 1 {
		t.Fatalf("setup: forgeries stamped above our height were charged: %d charge(s)", *calls)
	}
	if err := pubkeys.RecordSchemeChange(h+3, pubkeys.SchemeChangeReplaceSpare); err != nil {
		t.Fatal(err)
	}
	common.SetHeight(h + 3) // block h+3 applied: it replaced the spare
	honest := victim.signed(t, m1Transfer(victim.addr, 5_000_000, 45))
	gossip(after, honest)
	if *calls != 1 {
		t.Fatalf("NET-1: a transaction stamped h+2 was charged after a scheme change at h+3: %d charge(s), want 1", *calls)
	}
	restore := database.FailReadsForTest(common.SchemeChangesDBPrefix)
	gossip(faulted, honest)
	restore()
	if *calls != 1 {
		t.Fatalf("NET-1: a parked transaction was charged while the scheme-change record was unreadable: %d charge(s), want 1", *calls)
	}
}
