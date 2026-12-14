package account

import (
	"bytes"
	"github.com/qwid-org/qwid-node/common"
	"testing"
)

func TestBindExpiryIndexMatchesBinds(t *testing.T) {
	defer TakeWriterForTest()()

	t.Cleanup(SnapshotStateForTest())
	ResetStateForTest()
	baseline := common.RecoveryBindExpiryBlocks
	for i := 0; i < 80; i++ {
		key := [32]byte{byte(i)}
		if !AddRecoveryBind(key, RecoveryBind{Height: int64(i + 1)}) {
			t.Fatal("failed to insert bind")
		}
		if AddRecoveryBind(key, RecoveryBind{Height: 1000}) {
			t.Fatal("duplicate replaced bind")
		}
	}
	DeleteRecoveryBind([32]byte{2})
	restore := SnapshotStateForTest()
	for pass := 0; pass < 2; pass++ {
		if pass == 1 {
			restore()
		}
		for i := 0; i < 80; i++ {
			if got := PruneRecoveryBinds(baseline + int64(i) + 1); got != 0 && i == 0 {
				t.Fatal("expired at last valid height")
			}
			_, ok := GetRecoveryBind([32]byte{byte(i)})
			if ok != (i != 2) {
				t.Fatalf("bind %d at its last height", i)
			}
			if got := PruneRecoveryBinds(baseline + int64(i) + 2); (got == 1) != (i != 2) {
				t.Fatalf("expiry count %d at %d", got, i)
			}
		}
	}
}

func TestPolicyDueIndexMatchesAccounts(t *testing.T) {
	defer TakeWriterForTest()()

	t.Cleanup(SnapshotStateForTest())
	ResetStateForTest()
	for i := 0; i < 60; i++ {
		addr := [common.AddressLength]byte{byte(i)}
		if err := SetPendingPolicy(addr, 10, 0, nil, 10+int64(i%7)); err != nil {
			t.Fatal(err)
		}
		if i%2 == 0 {
			if err := SetPendingPolicy(addr, 20, 0, nil, 12); err != nil {
				t.Fatal(err)
			}
		}
		if i%3 == 0 {
			CancelPendingPolicy(addr, 12)
		}
	}
	verify := func() {
		t.Helper()
		accountsRWMutex.Lock()
		defer accountsRWMutex.Unlock()
		idx := &nativeAccounts.policyDue
		n := 0
		for key := range nativeAccounts.records(TypeAccount, nil) {
			addr := [common.AddressLength]byte([]byte(key))
			a, _ := nativeAccounts.account(addr)
			if !a.HasPendingPolicy() {
				continue
			}
			n++
			k := string(KeyPolicyDue(a.PolicyPendingHeight, addr))
			if raw := idx.read(TypePolicyDueIndex, k); !bytes.Equal(raw, IndexValue()) {
				t.Fatalf("missing policy key %x", k)
			}
		}
		keys, _ := idx.page(TypePolicyDueIndex, nil, nil, 100)
		if n != len(keys) {
			t.Fatalf("%d pending policies, %d index keys", n, len(keys))
		}
	}
	restore := SnapshotStateForTest()
	for pass := 0; pass < 2; pass++ {
		if pass == 1 {
			restore()
		}
		for h := int64(9); h < 18; h++ {
			verify()
			PromoteDuePolicies(common.RecoveryCommitMaturityBlocks - 1 + h)
			for _, a := range AllAccountsForTest() {
				if a.HasPendingPolicy() && a.PolicyPendingHeight <= h {
					t.Fatalf("policy at %d still pending at cutoff %d", a.PolicyPendingHeight, h)
				}
			}
		}
		verify()
	}
}
