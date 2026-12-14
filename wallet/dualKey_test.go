package wallet

import (
	"encoding/hex"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
)

func TestParsePUBACountsKeysOfAnyScheme(t *testing.T) {
	// After a scheme replacement the superseded primary is still registered:
	// not the current scheme's, but a key the dual-key rule counts.
	k, err := ParsePUBA([]byte(`{"hasPrimary":false,"hasSecondary":true,
		"addresses":[{"address":"aa","primary":true},{"address":"bb","primary":false}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if k.HasPrimary || !k.AnyPrimary || !k.AnySecondary {
		t.Fatalf("unexpected %+v", k)
	}
}

func TestSendRefusal(t *testing.T) {
	none := RegisteredKeys{}
	primaryOnly := RegisteredKeys{HasPrimary: true, AnyPrimary: true}
	both := RegisteredKeys{HasPrimary: true, HasSecondary: true, AnyPrimary: true, AnySecondary: true}
	var spareAddr common.Address
	spareAddr.ByteValue[0] = 9
	primaryAndSpare := RegisteredKeys{HasPrimary: true, AnyPrimary: true, SpareCommit: spareAddr}

	cases := []struct {
		name                     string
		keys                     RegisteredKeys
		carriesKey, pure, paused bool
		refused                  bool
	}{
		{"first key opens the account", none, true, true, false, false},
		// Stage 2B: an account opens with the live slot's key; the
		// self-registration exemption of a paused scheme is gone (KEYS-02).
		{"first key signed by a PAUSED scheme", none, true, true, true, true},
		{"transfer before any key", none, false, false, false, true},
		{"spare registered by live primary", primaryOnly, true, true, false, false},
		{"spare registered by PAUSED primary", primaryOnly, true, true, true, true},
		{"transfer with only the primary", primaryOnly, false, false, false, true},
		{"spare riding along a transfer", primaryOnly, true, false, false, true},
		{"transfer with both keys", both, false, false, false, false},
		{"transfer with a key and a spare commitment", primaryAndSpare, false, false, false, false},
		{"new key via paused scheme with both keys", both, true, true, true, true},
	}
	for _, c := range cases {
		got := SendRefusal(c.keys, c.carriesKey, c.pure, c.paused, nil, false, TxShape{}) != ""
		if got != c.refused {
			t.Errorf("%s: refused=%v, want %v", c.name, got, c.refused)
		}
	}

	// Fix round 1, M3: consensus accepts an opening signed by a paused
	// scheme's key, carrying P only; so does the wallet. With C it is refused
	// (a paused scheme sets no recovery commitment), and a commitment CHANGE
	// signed by a paused scheme stays refused.
	p := make([]byte, common.AddressLength)
	pc := make([]byte, 2*common.AddressLength)
	openings := []struct {
		name    string
		keys    RegisteredKeys
		opt     []byte
		paused  bool
		refused bool
	}{
		{"opening by a paused key, P only", none, p, true, true},
		{"opening by a paused key with C", none, pc, true, true},
		{"opening by a live key with C", none, pc, false, false},
		{"commitment change by a paused key", primaryOnly, p, true, true},
		{"commitment change after commitments, paused", RegisteredKeys{SparePending: spareAddr}, p, true, true},
	}
	for _, c := range openings {
		got := SendRefusal(c.keys, true, true, c.paused, c.opt, false, TxShape{}) != ""
		if got != c.refused {
			t.Errorf("%s: refused=%v, want %v", c.name, got, c.refused)
		}
	}
}

func TestParsePUBAReadsCommitments(t *testing.T) {
	k, err := ParsePUBA([]byte(`{"hasPrimary":true,"hasSecondary":true,
		"recoveryCommit":"` + strings.Repeat("01", common.AddressLength) + `",
		"recoveryPending":"` + strings.Repeat("02", common.AddressLength) + `",
		"spareCommit":"` + strings.Repeat("03", common.AddressLength) + `"}`))
	if err != nil {
		t.Fatal(err)
	}
	if k.RecoveryCommit.ByteValue[0] != 1 || k.RecoveryPending.ByteValue[19] != 2 || k.SpareCommit.ByteValue[0] != 3 {
		t.Fatalf("commitments not parsed: %+v", k)
	}
}

func TestParsePUBAKeepsKeyAddresses(t *testing.T) {
	var wa, wb [common.AddressLength]byte
	for i := range wa {
		wa[i] = byte(i + 1)
		wb[i] = byte(i + 0x11)
	}
	a, b := hex.EncodeToString(wa[:]), hex.EncodeToString(wb[:])
	k, err := ParsePUBA([]byte(`{"hasPrimary":true,"addresses":[{"address":"` + a + `","primary":true},{"address":"` + b + `","primary":false},{"address":"zz","primary":true}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(k.Keys) != 2 {
		t.Fatalf("keys %+v, want the two well-formed addresses", k.Keys)
	}
	if !k.HasKey(wa, true) || !k.HasKey(wb, false) {
		t.Fatal("registered key not found")
	}
	if k.HasKey(wa, false) || k.HasKey(wb, true) {
		t.Fatal("a key matched in the wrong slot")
	}
}

// PUBA lists keys in registration order (the identity's address list, which
// every registration appends to); the node verifies a key-less transaction with
// the newest key of the slot, so NewestKey is the last entry of that slot.
func TestNewestKeyIsLastOfSlot(t *testing.T) {
	k := RegisteredKeys{Keys: []RegisteredKey{
		{Address: [common.AddressLength]byte{1}, Primary: true},
		{Address: [common.AddressLength]byte{2}, Primary: false},
		{Address: [common.AddressLength]byte{3}, Primary: true},
		{Address: [common.AddressLength]byte{4}, Primary: false},
	}}
	if a, ok := k.NewestKey(true); !ok || a != ([common.AddressLength]byte{3}) {
		t.Fatalf("newest primary = %x, %v; want 03..", a, ok)
	}
	if a, ok := k.NewestKey(false); !ok || a != ([common.AddressLength]byte{4}) {
		t.Fatalf("newest secondary = %x, %v; want 04..", a, ok)
	}
	if _, ok := (RegisteredKeys{}).NewestKey(true); ok {
		t.Fatal("newest key of an empty list")
	}
}

// Stage 2B, KEYS-01: PUBA names which of the queried key ids are bound to
// another identity, so a wallet can refuse to reveal into one.
func TestParsePUBAReadsKeysBoundElsewhere(t *testing.T) {
	k, err := ParsePUBA([]byte(`{"hasPrimary":false,"hasSecondary":false,
		"boundElsewhere":["` + strings.Repeat("01", common.AddressLength) + `"]}`))
	if err != nil {
		t.Fatal(err)
	}
	var bound, free [common.AddressLength]byte
	for i := range bound {
		bound[i] = 1
	}
	free[0] = 2
	if !k.KeyBoundElsewhere(bound) || k.KeyBoundElsewhere(free) {
		t.Fatalf("boundElsewhere read wrong: %+v", k.BoundElsewhere)
	}
	if _, err := ParsePUBA([]byte(`{"boundElsewhere":["zz"]}`)); err == nil {
		t.Fatal("a malformed boundElsewhere entry was accepted")
	}
}

func TestPUBAPayloadNamesIdentityThenKeys(t *testing.T) {
	var id, k1, k2 common.Address
	id.ByteValue[0], k1.ByteValue[0], k2.ByteValue[0] = 1, 2, 3
	p := PUBAPayload(id, k1, k2)
	if len(p) != 3*common.AddressLength || p[0] != 1 || p[common.AddressLength] != 2 || p[2*common.AddressLength] != 3 {
		t.Fatalf("PUBA payload %x", p)
	}
}

// Final fix wave C5: the committed spare's own pure registration is accepted
// in a paused slot, as the node accepts it; any other key there is not.
func TestSendRefusalCommittedSpareInAPausedSlot(t *testing.T) {
	pub := make([]byte, 64)
	pub[0] = 7
	var pk common.PubKey
	pk.ByteValue, pk.Primary = pub, false
	spare, err := common.PubKeyToAddress(pub, false)
	if err != nil {
		t.Fatal(err)
	}
	keys := RegisteredKeys{HasPrimary: true, AnyPrimary: true, SpareCommit: spare}
	if !CommittedSpareRegistration(keys, pk, true) || CommittedSpareRegistration(keys, pk, false) {
		t.Fatal("the committed spare's pure registration is not recognised (or a non-pure one is)")
	}
	if r := SendRefusal(keys, true, true, true, nil, CommittedSpareRegistration(keys, pk, true), TxShape{}); r != "" {
		t.Fatalf("the committed spare registering itself in a paused slot was refused: %s", r)
	}
	other := keys
	other.SpareCommit.ByteValue[0] ^= 0xFF
	if r := SendRefusal(other, true, true, true, nil, CommittedSpareRegistration(other, pk, true), TxShape{}); r == "" {
		t.Fatal("a key that is not the committed spare was accepted in a paused slot")
	}
}

// Stage 2C: SendRefusal mirrors the lock schedule and the policy shape
// rules with the node's own words, whatever the keys.
func TestSendRefusalMirrorsLockScheduleAndPolicyShape(t *testing.T) {
	both := RegisteredKeys{HasPrimary: true, HasSecondary: true, AnyPrimary: true, AnySecondary: true}
	var a, b [common.AddressLength]byte
	a[0], b[0] = 1, 2
	cases := []struct {
		name  string
		shape TxShape
		want  string // "" = accepted
	}{
		{"no lock, no policy", TxShape{}, ""},
		{"lock without release", TxShape{LockedAmount: 100}, "Lock: " + account.LockScheduleRefusal(100, 0).Error()},
		{"lock too slow", TxShape{LockedAmount: 2 * common.MaxLockBlocks, ReleasePerBlock: 1},
			"Lock: " + account.LockScheduleRefusal(2*common.MaxLockBlocks, 1).Error()},
		{"release without lock", TxShape{ReleasePerBlock: 1}, "Lock: " + account.LockScheduleRefusal(0, 1).Error()},
		{"lock within five years", TxShape{LockedAmount: 2 * common.MaxLockBlocks, ReleasePerBlock: 2}, ""},
		{"duplicate signer", TxShape{MultiSignNumber: 1, MultiSignAddresses: [][common.AddressLength]byte{a, a}},
			"Policy: " + account.PolicyShapeRefusal(0, 1, [][common.AddressLength]byte{a, a}).Error()},
		{"signers without approvals", TxShape{MultiSignAddresses: [][common.AddressLength]byte{a, b}},
			"Policy: " + account.PolicyShapeRefusal(0, 0, [][common.AddressLength]byte{a, b}).Error()},
		{"escrow and multisig", TxShape{EscrowDelay: 10, MultiSignNumber: 1, MultiSignAddresses: [][common.AddressLength]byte{a}},
			"Policy: " + account.PolicyShapeRefusal(10, 1, [][common.AddressLength]byte{a}).Error()},
		{"policy with a lock", TxShape{EscrowDelay: 10, LockedAmount: 10, ReleasePerBlock: 10}, "Policy: a policy rides on no lock"},
		{"valid multisig", TxShape{MultiSignNumber: 2, MultiSignAddresses: [][common.AddressLength]byte{a, b}}, ""},
		{"valid escrow", TxShape{EscrowDelay: 10}, ""},
	}
	for _, c := range cases {
		if got := SendRefusal(both, false, false, false, nil, false, c.shape); got != c.want {
			t.Errorf("%s: SendRefusal = %q, want %q", c.name, got, c.want)
		}
	}
}
