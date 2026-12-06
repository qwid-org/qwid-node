package keyactions

import (
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

func TestBlocksTextGivesTheApproximateTime(t *testing.T) {
	cases := map[int64]string{
		common.OperatorChangeDelayBlocks:    "8640 blocks (~1 day)",
		common.RecoveryCommitMaturityBlocks: "60480 blocks (~1 week)",
		common.MaxLockBlocks:                "15768000 blocks (~5 years)",
		6:                                   "6 blocks (~1 minute)",
		360:                                 "360 blocks (~1 hour)",
	}
	for n, want := range cases {
		if got := BlocksText(n); got != want {
			t.Errorf("BlocksText(%d) = %q, want %q", n, got, want)
		}
	}
}

// A policy shape is refused locally with the node's words.
func TestPolicyRefusalUsesTheConsensusRule(t *testing.T) {
	var a [common.AddressLength]byte
	a[0] = 7
	if err := PolicyRefusal(0, 1, [][common.AddressLength]byte{a, a}); err == nil ||
		err.Error() != account.PolicyShapeRefusal(0, 1, [][common.AddressLength]byte{a, a}).Error() {
		t.Fatalf("duplicate signer: %v", err)
	}
	if err := PolicyRefusal(0, 300, nil); err == nil || !strings.Contains(err.Error(), "between 0 and 255") {
		t.Fatalf("approvals out of range: %v", err)
	}
	if err := PolicyRefusal(0, 0, nil); err == nil {
		t.Fatal("no policy accepted")
	}
	if err := PolicyRefusal(100, 0, nil); err != nil {
		t.Fatalf("escrow refused: %v", err)
	}
}

func TestPendingPolicyOf(t *testing.T) {
	if PendingPolicyOf(account.Account{TransactionDelay: 5}) != nil {
		t.Fatal("a policy in force reported as pending")
	}
	var s1, s2 [common.AddressLength]byte
	s1[0], s2[0] = 1, 2
	p := PendingPolicyOf(account.Account{PendingMultiSignNumber: 2,
		PendingMultiSignAddresses: [][common.AddressLength]byte{s1, s2}, PolicyPendingHeight: 1000})
	if p == nil || p.TakesForceAt != 1000+common.RecoveryCommitMaturityBlocks || p.RecordedAt != 1000 ||
		p.MultiSignNumber != 2 || len(p.MultiSignAddresses) != 2 {
		t.Fatalf("pending multisig: %+v", p)
	}
	for _, want := range []string{"2 of 2", "block 61480", PolicyPooledTransferWarning, PolicyHoldFeeNote} {
		if !strings.Contains(p.Note, want) {
			t.Errorf("note %q lacks %q", p.Note, want)
		}
	}
	e := PendingPolicyOf(account.Account{PendingTransactionDelay: 8640, PolicyPendingHeight: 5})
	if e == nil || e.EscrowDelay != 8640 || !strings.Contains(e.Note, "escrow delay 8640 blocks (~1 day)") {
		t.Fatalf("pending escrow: %+v", e)
	}
}

// The cancel is exactly the transaction consensus reads as one.
func TestPolicyCancelIsAPolicyCancel(t *testing.T) {
	var me common.Address
	me.ByteValue[3] = 9
	tx, err := PolicyCancel(me, 77)
	if err != nil {
		t.Fatal(err)
	}
	if !transactionsDefinition.IsPolicyCancel(tx) || tx.Height != 77 || tx.GasUsage != tx.GasUsageEstimate() ||
		tx.Hash == (common.Hash{}) {
		t.Fatalf("not a policy cancel: %+v", tx.TxData)
	}
}

func TestParseVALS(t *testing.T) {
	op := strings.Repeat("ab", common.AddressLength)
	pend := strings.Repeat("cd", common.AddressLength)
	reply, _ := json.Marshal(map[string]interface{}{"totalStaked": 1, "validators": []map[string]interface{}{
		{"id": 3, "operatorAddress": op, "isOperational": true, "pendingOperatorAddress": pend, "pendingOperatorFrom": 9000},
		{"id": 4, "operatorAddress": strings.Repeat("00", common.AddressLength)},
	}})
	ops, err := ParseVALS(reply)
	if err != nil {
		t.Fatal(err)
	}
	if o := ops[3]; o.Operator != op || o.PendingOperator != pend || o.PendingFrom != 9000 {
		t.Fatalf("account 3: %+v", o)
	}
	if o := ops[4]; o.Operator != "" || o.PendingFrom != 0 {
		t.Fatalf("account 4 has no operator: %+v", o)
	}
	if _, err := ParseVALS([]byte("Timeout")); err == nil {
		t.Fatal("a timeout parsed")
	}
}

// accsReply builds the node's ACCS answer for the given entries.
func accsReply(entries []account.StakingAccount, locked []int64) []byte {
	out := common.GetByteInt32(int32(len(entries)))
	for i, e := range entries {
		blob := append(e.Marshal(), common.GetByteInt64(locked[i])...)
		out = append(out, common.BytesToLenAndBytes(blob)...)
	}
	return out
}

// A staking position names whose each lock is, says what a break returns
// to a third-party sender, and carries the account's operator change.
func TestStakePositionsShowLocksAndPendingOperator(t *testing.T) {
	var me, grantor [common.AddressLength]byte
	me[0], grantor[0] = 0x11, 0x22
	da := common.GetDelegatedAccountAddress(5)
	sa := account.StakingAccount{
		StakedBalance:    5000,
		StakingRewards:   7,
		LockedAmount:     []int64{1000, 400, 300},
		ReleasePerBlock:  []int64{10, 400, 1},
		LockedInitBlock:  []int64{100, 100, 150},
		LockSender:       []common.Address{{ByteValue: grantor}, {ByteValue: me}, {ByteValue: me}},
		LockSlots:        []byte{1, 1, 0},
		Address:          me,
		DelegatedAccount: da.ByteValue,
	}
	pend := strings.Repeat("cd", common.AddressLength)
	ops := map[int]OperatorInfo{5: {Operator: hex.EncodeToString(grantor[:]), PendingOperator: pend, PendingFrom: 9000}}
	pos := StakePositions(accsReply([]account.StakingAccount{sa}, []int64{1234}), 120, ops)
	if len(pos) != 1 {
		t.Fatalf("%d positions", len(pos))
	}
	p := pos[0]
	if p.DelegatedAccount != 5 || p.Staked != 5000 || p.Rewards != 7 || p.Locked != 1234 ||
		p.PendingOperator != pend || p.PendingOperatorFrom != 9000 || p.Operator != hex.EncodeToString(grantor[:]) {
		t.Fatalf("position %+v", p)
	}
	// The own lock released at once (400 at 400 per block) is gone at 120.
	if len(p.Locks) != 2 {
		t.Fatalf("locks %+v: want the grant and the slow own lock", p.Locks)
	}
	g := p.Locks[0]
	if g.Own || g.Sender != hex.EncodeToString(grantor[:]) || g.Remaining != 1000-20*10 ||
		g.ReleasedAt != 200 || g.ReturnableUntil != 100+common.RecoveryCommitMaturityBlocks {
		t.Fatalf("grant %+v", g)
	}
	if !strings.Contains(g.Note, "does not count toward") || !strings.Contains(g.Note, "returns to") {
		t.Errorf("grant note %q", g.Note)
	}
	o := p.Locks[1]
	if !o.Own || o.ReturnableUntil != 0 || o.Remaining != 300 {
		t.Fatalf("own lock %+v", o)
	}
	if !strings.Contains(p.OperatorNote, pend) || !strings.Contains(p.OperatorNote, "block 9000") {
		t.Errorf("operator note %q", p.OperatorNote)
	}
	if got := StakePositions([]byte("Timeout"), 120, nil); len(got) != 0 {
		t.Fatalf("a timeout gave positions %+v", got)
	}
}
