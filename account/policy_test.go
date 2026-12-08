package account

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// Stage 2C, spec section 4 (Task 6): an account policy waits
// RecoveryCommitMaturityBlocks before it takes force.

const W = common.RecoveryCommitMaturityBlocks

func policyAddr(b byte) [common.AddressLength]byte {
	var a [common.AddressLength]byte
	a[common.AddressLength-1] = b
	return a
}

// freshPolicyAccounts installs a new account map holding plain accounts
// for the given markers.
func freshPolicyAccounts(markers ...byte) {
	ResetStateForTest()
	for _, m := range markers {
		a := policyAddr(m)
		SetAccountForTest(Account{Address: a, Balance: 1000})
	}
}

func accountOf(t *testing.T, a [common.AddressLength]byte) Account {
	t.Helper()
	acc, ok := getAccountByAddressBytes(a[:])
	if !ok {
		t.Fatalf("no account %x", a)
	}
	return acc
}

func TestPolicyRecordedPendingAndPromotedAtTheEndOfItsLastWaitingBlock(t *testing.T) {
	freshPolicyAccounts(1)
	a := policyAddr(1)
	if err := SetPendingPolicy(a, 17280, 0, nil, 100); err != nil {
		t.Fatal(err)
	}
	acc := accountOf(t, a)
	if acc.TransactionDelay != 0 || acc.PendingTransactionDelay != 17280 || acc.PolicyPendingHeight != 100 {
		t.Fatalf("delay %d pending %d at %d, want 0, 17280 at 100", acc.TransactionDelay, acc.PendingTransactionDelay, acc.PolicyPendingHeight)
	}
	if !acc.HasPendingPolicy() || acc.PolicyInForce() {
		t.Fatal("a recorded policy is not pending, or already in force")
	}
	if got := PolicyTakesForceAt(acc); got != 100+W {
		t.Fatalf("takes force at %d, want %d", got, 100+W)
	}
	if n := PromoteDuePolicies(100 + W - 2); n != 0 {
		t.Fatalf("%d promoted a block early", n)
	}
	if accountOf(t, a).TransactionDelay != 0 {
		t.Fatal("the policy took force a block early")
	}
	if n := PromoteDuePolicies(100 + W - 1); n != 1 {
		t.Fatalf("%d promoted at the end of block P+W-1, want 1", n)
	}
	acc = accountOf(t, a)
	if acc.TransactionDelay != 17280 || acc.HasPendingPolicy() || acc.PolicyPendingHeight != 0 {
		t.Fatalf("after promotion: delay %d, pending %v at %d", acc.TransactionDelay, acc.HasPendingPolicy(), acc.PolicyPendingHeight)
	}
}

func TestMultiSignPolicyPromotedWithItsOwnSigners(t *testing.T) {
	freshPolicyAccounts(1)
	a := policyAddr(1)
	signers := [][common.AddressLength]byte{policyAddr(8), policyAddr(9)}
	if err := SetPendingPolicy(a, 0, 2, signers, 10); err != nil {
		t.Fatal(err)
	}
	signers[0] = policyAddr(0x77) // the caller's slice is not kept
	PromoteDuePolicies(10 + W - 1)
	acc := accountOf(t, a)
	if acc.MultiSignNumber != 2 || len(acc.MultiSignAddresses) != 2 || acc.MultiSignAddresses[0] != policyAddr(8) {
		t.Fatalf("multisig in force %d of %x", acc.MultiSignNumber, acc.MultiSignAddresses)
	}
	if acc.PendingMultiSignNumber != 0 || len(acc.PendingMultiSignAddresses) != 0 {
		t.Fatal("pending multisig fields left after promotion")
	}
}

func TestNewerPolicyReplacesThePendingOneAndRestartsTheWeek(t *testing.T) {
	freshPolicyAccounts(1)
	a := policyAddr(1)
	if err := SetPendingPolicy(a, 0, 1, [][common.AddressLength]byte{policyAddr(8)}, 100); err != nil {
		t.Fatal(err)
	}
	if err := SetPendingPolicy(a, 500, 0, nil, 200); err != nil {
		t.Fatalf("a newer policy over a pending one was refused: %v", err)
	}
	acc := accountOf(t, a)
	if acc.PendingMultiSignNumber != 0 || len(acc.PendingMultiSignAddresses) != 0 || acc.PendingTransactionDelay != 500 || acc.PolicyPendingHeight != 200 {
		t.Fatalf("pending %+v", acc)
	}
	PromoteDuePolicies(100 + W - 1)
	if accountOf(t, a).PolicyInForce() {
		t.Fatal("the replaced policy's week still counted")
	}
	PromoteDuePolicies(200 + W - 1)
	if acc := accountOf(t, a); acc.TransactionDelay != 500 || acc.MultiSignNumber != 0 {
		t.Fatalf("in force: delay %d, multisig %d", acc.TransactionDelay, acc.MultiSignNumber)
	}
}

func TestPolicyRefusedOverOneInForce(t *testing.T) {
	freshPolicyAccounts(1)
	a := policyAddr(1)
	acc := accountOf(t, a)
	if err := acc.ModifyAccountToEscrow(10); err != nil {
		t.Fatal(err)
	}
	if err := SetPendingPolicy(a, 20, 0, nil, 100); err == nil {
		t.Fatal("a policy was recorded over one in force")
	}
	if accountOf(t, a).HasPendingPolicy() {
		t.Fatal("refused, yet pending")
	}
	if CanBeModifiedAccount(a[:]) {
		t.Fatal("CanBeModifiedAccount accepts an account with a policy in force")
	}
}

func TestPendingPolicyLeavesTheAccountModifiable(t *testing.T) {
	freshPolicyAccounts(1)
	a := policyAddr(1)
	if err := SetPendingPolicy(a, 20, 0, nil, 100); err != nil {
		t.Fatal(err)
	}
	if !CanBeModifiedAccount(a[:]) {
		t.Fatal("a pending policy made the account unmodifiable")
	}
}

func TestCancelClearsThePendingPolicy(t *testing.T) {
	freshPolicyAccounts(1, 2)
	a := policyAddr(1)
	if err := SetPendingPolicy(a, 20, 0, nil, 100); err != nil {
		t.Fatal(err)
	}
	if !CancelPendingPolicy(a, 100) {
		t.Fatal("cancel reported nothing cleared")
	}
	acc := accountOf(t, a)
	if acc.HasPendingPolicy() || acc.PolicyPendingHeight != 0 {
		t.Fatalf("pending left after cancel: %+v", acc)
	}
	PromoteDuePolicies(100 + W - 1)
	if accountOf(t, a).PolicyInForce() {
		t.Fatal("a cancelled policy took force")
	}
	if CancelPendingPolicy(policyAddr(2), 100) {
		t.Fatal("cancel without anything pending reported a change")
	}
	if CancelPendingPolicy(policyAddr(3), 100) {
		t.Fatal("cancel of an unknown account reported a change")
	}
}

// A break voids every pending policy - also one whose last waiting block is
// the break block (recorded at brk-W+1), like a recovery commitment recorded
// then - and touches no policy in force (stage 2C fix round 1, I1).
func TestVoidDropsEveryPendingPolicy(t *testing.T) {
	freshPolicyAccounts(1, 2, 3)
	const brk = int64(100_000)
	last, young, inForce := policyAddr(1), policyAddr(2), policyAddr(3)
	if err := SetPendingPolicy(last, 30, 0, nil, brk-W+1); err != nil {
		t.Fatal(err)
	}
	if err := SetPendingPolicy(young, 40, 0, nil, brk-W+2); err != nil {
		t.Fatal(err)
	}
	acc := accountOf(t, inForce)
	if err := acc.ModifyAccountToMultiSign(1, []common.Address{{ByteValue: policyAddr(9)}}); err != nil {
		t.Fatal(err)
	}
	if n := VoidPendingPolicies(brk); n != 2 {
		t.Fatalf("voided %d, want 2", n)
	}
	for name, a := range map[string][common.AddressLength]byte{"the policy whose last waiting block is the break": last, "the young policy": young} {
		if got := accountOf(t, a); got.PolicyInForce() || got.HasPendingPolicy() || got.PolicyPendingHeight != 0 {
			t.Fatalf("%s survived the break: %+v", name, got)
		}
	}
	if got := accountOf(t, inForce); got.MultiSignNumber != 1 || len(got.MultiSignAddresses) != 1 {
		t.Fatal("a break touched a policy in force")
	}
}

func TestPolicyFieldsRoundTripAndOldEncodingHasNothingPending(t *testing.T) {
	a := Account{Address: policyAddr(1), Balance: 5,
		PendingTransactionDelay: 0, PendingMultiSignNumber: 2,
		PendingMultiSignAddresses: [][common.AddressLength]byte{policyAddr(8), policyAddr(9)},
		PolicyPendingHeight:       77}
	a.SpareCommit = policyAddr(4)
	var b Account
	if err := b.Unmarshal(a.Marshal()); err != nil {
		t.Fatal(err)
	}
	if b.PendingMultiSignNumber != 2 || len(b.PendingMultiSignAddresses) != 2 || b.PendingMultiSignAddresses[1] != policyAddr(9) ||
		b.PolicyPendingHeight != 77 || b.SpareCommit != policyAddr(4) {
		t.Fatalf("round trip lost the pending policy: %+v", b)
	}
	e := Account{Address: policyAddr(1), PendingTransactionDelay: 99, PolicyPendingHeight: 3}
	var f Account
	if err := f.Unmarshal(e.Marshal()); err != nil || f.PendingTransactionDelay != 99 || f.PolicyPendingHeight != 3 {
		t.Fatalf("escrow pending round trip: %+v %v", f, err)
	}
	// An encoding from before the pending fields ends after the spare
	// commitments.
	old := a.Marshal()
	old = old[:len(old)-(8+1+1+2*common.AddressLength+8)]
	var o Account
	if err := o.Unmarshal(old); err != nil {
		t.Fatal(err)
	}
	if o.HasPendingPolicy() || o.PolicyPendingHeight != 0 || o.SpareCommit != policyAddr(4) {
		t.Fatalf("an old encoding decoded with something pending: %+v", o)
	}
	// A count beyond the bytes present is an error, not a panic.
	bad := a.Marshal()
	bad[len(bad)-8-2*common.AddressLength-1] = 200
	if err := (&Account{}).Unmarshal(bad); err == nil {
		t.Fatal("a pending signer count beyond the data decoded")
	}
}

// The index of accounts with a pending policy is derived: an account map
// installed wholesale (a snapshot load, a reset) is indexed afresh.
func TestPendingPolicyIndexFollowsTheLoadedState(t *testing.T) {
	logger.InitLogger()
	withHistoryTempDB(t)
	freshPolicyAccounts(1, 2)
	a := policyAddr(1)
	if err := SetPendingPolicy(a, 20, 0, nil, 100); err != nil {
		t.Fatal(err)
	}
	if err := StoreAccounts(100); err != nil {
		t.Fatal(err)
	}
	// After the snapshot the policy is cancelled and another account
	// records one; loading the snapshot must forget the latter and find
	// the former.
	CancelPendingPolicy(a, 100)
	if err := SetPendingPolicy(policyAddr(2), 30, 0, nil, 101); err != nil {
		t.Fatal(err)
	}
	if err := LoadAccounts(100); err != nil {
		t.Fatal(err)
	}
	if n := PromoteDuePolicies(101 + W); n != 1 {
		t.Fatalf("%d promoted after the load, want 1 (the snapshot's)", n)
	}
	if accountOf(t, a).TransactionDelay != 20 {
		t.Fatal("the loaded state's pending policy was not promoted")
	}
	if accountOf(t, policyAddr(2)).PolicyInForce() {
		t.Fatal("a policy from after the snapshot took force")
	}
	// A map assigned directly (tests, start-up) is indexed too. This section
	// stays on the map: it tests the index's detection of a replaced map.
	freshPolicyAccounts(5)
	acc := accountOf(t, policyAddr(5))
	acc.PendingTransactionDelay, acc.PolicyPendingHeight = 7, 9
	rows := familyRecords{}
	addr := policyAddr(5)
	rows.put(TypeAccount, string(addr[:]), EncodeAccount(acc))
	nativeAccounts.install(rows)
	if n := PromoteDuePolicies(9 + W - 1); n != 1 {
		t.Fatalf("%d promoted from a directly installed map, want 1", n)
	}
}
