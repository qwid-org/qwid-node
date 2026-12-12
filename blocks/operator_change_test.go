package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Stage 2C, GOV-02: block application records the operator candidates of the
// accounts its transactions staked into and promotes the changes due, at the
// end of the block (applyOperatorChanges).

func operatorStakeTx(t *testing.T, k stageBKey, amount, nonce int64) transactionsDefinition.Transaction {
	t.Helper()
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: 1, Nonce: nonce},
		TxData:  transactionsDefinition.TxData{Recipient: common.GetDelegatedAccountAddress(1), Amount: amount, OptData: []byte{1}},
		Height:  common.GetHeight(), GasPrice: 1, GasUsage: 100000,
	}
	signIn(t, &tx, k, true)
	return tx
}

// applyBlock runs the transfer and end-of-block steps of block application
// on blk (parent unknown).
func applyBlock(t *testing.T, blk Block) {
	defer account.TakeWriterForTest()()

	t.Helper()
	if err := processBlockTransfers(blk, Block{}, AttestationSettlement{}, nil); err != nil {
		t.Fatal(err)
	}
	endOfBlockMaintenance(blk, Block{})
}

func storedOperators(n int) (op, pending [common.AddressLength]byte, since int64) {
	s := account.GetDelegated(n)
	return s.Operator, s.PendingOperator, s.PendingSince
}

func operatorBlock(height int64, operator common.Address, hashes ...common.Hash) Block {
	return Block{
		BaseBlock: BaseBlock{
			BaseHeader: BaseHeader{Height: height, DelegatedAccount: common.GetDelegatedAccountAddress(1), OperatorAccount: operator},
		},
		TransactionsHashes: hashes,
	}
}

// A stake applied in a block records the new candidate at the block's end;
// the empty block at P+D-1 promotes it, so the parent state of block P+D
// names it.
func TestBlockApplicationRecordsAndPromotesTheOperator(t *testing.T) {
	defer account.TakeWriterForTest()()

	logger.InitLogger()
	k := registeredStageBKey(t)
	min := common.MinStakingForNode
	fundWith(k.addr, 3*min)
	initTestStaking()
	a := testAddress(0xC1)
	if err := account.Stake(a.ByteValue, 1, min, 40, 1, true); err != nil {
		t.Fatal(err)
	}
	applyOperatorChanges(40)
	freshMainPool(t)

	const p = int64(100)
	stake := operatorStakeTx(t, k, 2*min, 1)
	applyBlock(t, operatorBlock(p, a, pooled(t, stake)...))
	if op, pending, since := storedOperators(1); op != a.ByteValue || pending != k.addr.ByteValue || since != p {
		t.Fatalf("after the stake: operator %02x pending %02x since %d", op[19], pending[19], since)
	}
	if !account.IsTop128StakingNode(1, a, p+1) || account.IsTop128StakingNode(1, k.addr, p+1) {
		t.Fatal("the out-staking delegator operates the next block")
	}
	d := common.OperatorChangeDelayBlocks
	applyBlock(t, operatorBlock(p+d-2, a))
	if op, _, _ := storedOperators(1); op != a.ByteValue {
		t.Fatal("promoted a block early")
	}
	applyBlock(t, operatorBlock(p+d-1, a))
	if op, _, since := storedOperators(1); op != k.addr.ByteValue || since != 0 {
		t.Fatalf("after block P+D-1: operator %x, pending since %d", op[19], since)
	}
	if !account.IsTop128StakingNode(1, k.addr, p+d) || account.IsTop128StakingNode(1, a, p+d) {
		t.Fatal("the recorded operator does not operate block P+D")
	}
}

// Recording precedes promotion: a change due at the end of a block in which
// the current operator regains the lead is cleared, not promoted.
func TestOperatorRecordingPrecedesPromotion(t *testing.T) {
	defer account.TakeWriterForTest()()

	logger.InitLogger()
	initTestStaking()
	min := common.MinStakingForNode
	a, b := testAddress(0xC1), testAddress(0xC2)
	if err := account.Stake(a.ByteValue, 1, min, 40, 1, true); err != nil {
		t.Fatal(err)
	}
	applyOperatorChanges(40)
	account.ResetOperatorTriggers()
	if err := account.Stake(b.ByteValue, 1, 2*min, 100, 2, true); err != nil {
		t.Fatal(err)
	}
	applyOperatorChanges(100)
	due := 100 + common.OperatorChangeDelayBlocks - 1
	account.ResetOperatorTriggers()
	if err := account.Stake(a.ByteValue, 1, 2*min, due, 3, true); err != nil {
		t.Fatal(err)
	}
	if promoted := applyOperatorChanges(due); len(promoted) != 0 {
		t.Fatalf("promoted %v although the operator regained the lead in the block", promoted)
	}
	if op, _, since := storedOperators(1); op != a.ByteValue || since != 0 {
		t.Fatalf("operator %x pending since %d, want the operator kept and nothing pending", op[19], since)
	}
}

// (g) An operator that withdrew all its stake keeps operating while its
// change is pending: it takes its reward share, and the key quorums count
// the account's stake under its keys.
func TestZeroStakeOperatorIsRewardedAndCounted(t *testing.T) {
	defer account.TakeWriterForTest()()

	logger.InitLogger()
	initTestStaking()
	min := common.MinStakingForNode
	a, d := testAddress(0xC1), testAddress(0xC3)
	if err := account.Stake(a.ByteValue, 1, min, 40, 1, true); err != nil {
		t.Fatal(err)
	}
	applyOperatorChanges(40)
	account.ResetOperatorTriggers()
	if err := account.Stake(d.ByteValue, 1, 2*min, 50, 1, false); err != nil {
		t.Fatal(err)
	}
	applyOperatorChanges(50)
	account.ResetOperatorTriggers()
	if err := account.Unstake(a.ByteValue, 1, -min, 100, 2); err != nil {
		t.Fatal(err)
	}
	applyOperatorChanges(100)
	const h = 101
	err := payProducerReward(1, a.ByteValue, 1000, 200, h)
	if err != nil {
		t.Fatal(err)
	}
	if got := stakedBalanceRewards(1, a); got != 200 {
		t.Fatalf("the zero-stake operator got %d, want its share 200", got)
	}
	if got := stakedBalanceRewards(1, d); got != firstAccrued(800, 2*min, 2*min) {
		t.Fatalf("the delegator got %d, want 800", got)
	}
	staked, op := stakeAndOperatorOfDelegated(account.LiveView(h))(1)
	if staked != 2*min || op.ByteValue != a.ByteValue {
		t.Fatalf("key quorum reads stake %d operator %x, want %d under the departed operator", staked, op.ByteValue[19], 2*min)
	}
	if !ProducerStakeMatured(1, h) {
		t.Fatal("the account's matured stake no longer counts without the operator's own")
	}
	if got := account.GetStakedInEligibleDelegatedAccounts(h); got != 2*min {
		t.Fatalf("eligible stake %d, want %d", got, 2*min)
	}
}

// (e) The fork gate reads a staking snapshot below a promotion through
// OperatorAt: it admits the producer the block's own height has.
func TestForkGateSnapshotBelowAPromotion(t *testing.T) {
	defer account.TakeWriterForTest()()

	logger.InitLogger()
	withBalanceTestDB(t)
	initTestStaking()
	min := common.MinStakingForNode
	a, b := testAddress(0xC1), testAddress(0xC2)
	if err := account.Stake(a.ByteValue, 1, min, 40, 1, true); err != nil {
		t.Fatal(err)
	}
	applyOperatorChanges(40)
	account.ResetOperatorTriggers()
	if err := account.Stake(b.ByteValue, 1, 2*min, 100, 2, true); err != nil {
		t.Fatal(err)
	}
	applyOperatorChanges(100)
	d := common.OperatorChangeDelayBlocks
	snapAt := 100 + d - 20
	if err := account.StoreViewInputsForTest(snapAt); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		height int64
		op     common.Address
		ok     bool
	}{
		{100 + d - 1, a, true}, {100 + d - 1, b, false},
		{100 + d, b, true}, {100 + d, a, false},
		{100 + d + 1, b, true},
	} {
		snap, _, err := account.HistoricalView(c.height, common.MinNumberOfBlocksInStake)
		if err != nil {
			t.Fatal(err)
		}
		blk := operatorBlock(c.height, c.op)
		if got := ProducerEligibleIn(snap, blk) == nil; got != c.ok {
			t.Errorf("snapshot %d, block %d by %x: eligible %v, want %v", snapAt, c.height, c.op.ByteValue[19], got, c.ok)
		}
	}
}

// The state root commits to each non-empty delegated account's stored
// operator, pending operator and the height it was recorded.
func TestStateRootCoversTheStoredOperator(t *testing.T) {
	defer account.TakeWriterForTest()()

	logger.InitLogger()
	withBalanceTestDB(t)
	InitStateDB()
	initTestAccounts()
	initTestStaking()
	a := testAddress(0xC1)
	if err := account.Stake(a.ByteValue, 1, common.MinStakingForNode, 40, 1, true); err != nil {
		t.Fatal(err)
	}
	root := func() common.Hash {
		t.Helper()
		h, err := ComputeStateRoot()
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	base := root()
	for name, set := range map[string]func(s *account.Delegated){
		"operator":         func(s *account.Delegated) { s.Operator = a.ByteValue },
		"pending operator": func(s *account.Delegated) { s.PendingOperator = a.ByteValue },
		"pending since":    func(s *account.Delegated) { s.PendingSince = 45 },
	} {
		saved := account.GetDelegated(1)
		account.SetDelegatedForTest(1, set)
		if root() == base {
			t.Errorf("the state root does not cover the %s", name)
		}
		account.SetDelegatedForTest(1, func(d *account.Delegated) { *d = saved })
	}
	if root() != base {
		t.Fatal("the state root is not a function of the staking state")
	}
}

// Fix round 1, ordering: the operator step runs after the recovery
// maintenance (scheme breaks; lock voids and clock restarts live there), so
// an account that step touches is recorded in the same block.
func TestOperatorStepRunsAfterRecoveryMaintenance(t *testing.T) {
	defer account.TakeWriterForTest()()

	logger.InitLogger()
	initTestStaking()
	min := common.MinStakingForNode
	a, b := testAddress(0xC1), testAddress(0xC2)
	if err := account.Stake(a.ByteValue, 1, min, 40, 1, true); err != nil {
		t.Fatal(err)
	}
	applyOperatorChanges(40)
	saved := recoveryMaintenance
	t.Cleanup(func() { recoveryMaintenance = saved })
	const h = int64(100)
	idle := testAddress(0xC3).ByteValue
	account.SetStakingEntryForTest(2, account.StakingEntry{Staker: idle, LastStakeHeight: h - common.MinNumberOfBlocksInStake})
	recoveryMaintenance = func(newBlock, lastBlock Block) {
		defer account.TakeWriterForTest()()

		if account.GetStakingEntry(2, idle).LastStakeHeight == 0 {
			t.Fatal("pacing expired before recovery")
		}
		// Stand-in for a maintenance step that changes stake in account 1.
		if err := account.Stake(b.ByteValue, 1, 2*min, newBlock.GetHeader().Height, 2, true); err != nil {
			t.Fatal(err)
		}
	}
	blk := operatorBlock(h, a)
	if err := processBlockTransfers(blk, Block{}, AttestationSettlement{}, nil); err != nil {
		t.Fatal(err)
	}
	endOfBlockMaintenance(blk, Block{})
	if account.GetStakingEntry(2, idle).LastStakeHeight != 0 {
		t.Fatal("pacing survived end of block")
	}
	if op, pending, since := storedOperators(1); op != a.ByteValue || pending != b.ByteValue || since != h {
		t.Fatalf("operator %02x pending %02x since %d: the maintenance's stake was not recorded in its block", op[19], pending[19], since)
	}
}

// wantStoredOperators fails t unless delegated account 1 stores operator
// op, pending operator pending and pending since since.
func wantStoredOperators(t *testing.T, when string, op, pending common.Address, since int64) {
	t.Helper()
	gotOp, gotPending, gotSince := storedOperators(1)
	if gotOp != op.ByteValue || gotPending != pending.ByteValue || gotSince != since {
		t.Fatalf("%s: operator %02x pending %02x since %d, want %02x pending %02x since %d",
			when, gotOp[19], gotPending[19], gotSince, op.ByteValue[19], pending.ByteValue[19], since)
	}
}

// Item 4: the producer checks of block application (VerifyStakeDependent
// and the operator check that follows it) across a promotion: block r+D-1
// is the old operator's, block r+D the new one's. Blocks r+D-2 and r+D-1
// are applied, with the stored operator fields asserted after each, so a
// promotion a block early or late fails. Stage 2C (GOV-03): the RANDAO
// commitment is the account's; the promotion at the end of r+D-1 clears the
// one the old operator made there, so the new operator's first block
// reveals nothing - and may not.
func TestBlockProducerAcrossAPromotion(t *testing.T) {
	defer account.TakeWriterForTest()()

	logger.InitLogger()
	initTestStaking()
	min := common.MinStakingForNode
	a, b := testAddress(0xC1), testAddress(0xC2)
	if err := account.Stake(a.ByteValue, 1, min, 40, 1, true); err != nil {
		t.Fatal(err)
	}
	applyOperatorChanges(40)
	const r = int64(100)
	account.ResetOperatorTriggers()
	if err := account.Stake(b.ByteValue, 1, 2*min, r, 2, true); err != nil {
		t.Fatal(err)
	}
	applyOperatorChanges(r)
	d := common.OperatorChangeDelayBlocks
	wantStoredOperators(t, "after block r", a, b, r)

	// Block r+D-2, the old operator's, commits to seed 1.
	if err := checkBlockProducerLive(randaoBlock(randaoParent(r+d-3), r+d-2, a, nil, seedOf(1)), Block{}); err != nil {
		t.Fatalf("block r+D-2 by the old operator refused: %v", err)
	}
	applyBlock(t, randaoBlock(randaoParent(r+d-3), r+d-2, a, nil, seedOf(1)))
	wantStoredOperators(t, "after block r+D-2", a, b, r)
	if _, h := account.GetRandCommit(1); h != r+d-2 {
		t.Fatalf("the account's commitment is from %d, want %d", h, r+d-2)
	}

	oldLast := randaoBlock(randaoParent(r+d-2), r+d-1, a, seedOf(1), seedOf(2))
	if err := checkBlockProducerLive(oldLast, Block{}); err != nil {
		t.Fatalf("block r+D-1 by the old operator refused: %v", err)
	}
	if err := checkBlockProducerLive(randaoBlock(randaoParent(r+d-2), r+d-1, b, seedOf(1), seedOf(3)), Block{}); err == nil {
		t.Fatal("block r+D-1 by the new operator accepted")
	}
	// Apply block r+D-1 (the old operator's) to the end of the block.
	applyBlock(t, oldLast)
	wantStoredOperators(t, "after block r+D-1", b, common.Address{}, 0)
	if c, h := account.GetRandCommit(1); h != 0 || c != ([common.HashLength]byte{}) {
		t.Fatalf("the promotion left the old operator's commitment from %d", h)
	}

	if err := checkBlockProducerLive(randaoBlock(randaoParent(r+d-1), r+d, a, seedOf(2), seedOf(4)), Block{}); err == nil {
		t.Fatal("block r+D by the old operator accepted")
	}
	if err := checkBlockProducerLive(randaoBlock(randaoParent(r+d-1), r+d, b, nil, seedOf(5)), Block{}); err != nil {
		t.Fatalf("block r+D by the new operator refused: %v", err)
	}
	if checkBlockProducerLive(randaoBlock(randaoParent(r+d-1), r+d, b, seedOf(2), seedOf(5)), Block{}) == nil {
		t.Fatal("the new operator's first block revealed the old operator's seed")
	}
	newFirst := randaoBlock(randaoParent(r+d-1), r+d, b, nil, seedOf(5))
	applyBlock(t, newFirst)
	wantStoredOperators(t, "after block r+D", b, common.Address{}, 0)
	// From then on the new operator reveals its own commitments.
	if err := checkBlockProducerLive(randaoBlock(randaoParent(r+d), r+d+1, b, seedOf(5), seedOf(6)), Block{}); err != nil {
		t.Fatalf("block r+D+1 opening the new operator's commitment refused: %v", err)
	}
}

// Stage 2C, spec section 1 "Scheme break": a block that marks a scheme as
// broken restarts the clock of every pending operator change in its
// recovery maintenance, before its own operator step - a change due at the
// end of that block is not promoted. A rewind below it restores the old
// clock; the same block without the break promotes.
func TestSchemeBreakRestartsPendingOperatorClocks(t *testing.T) {
	defer account.TakeWriterForTest()()

	logger.InitLogger()
	withBalanceTestDB(t)
	InitStateDB()
	initTestStaking()
	min := common.MinStakingForNode
	a, b := testAddress(0xC1), testAddress(0xC2)
	if err := account.Stake(a.ByteValue, 1, min, 40, 1, true); err != nil {
		t.Fatal(err)
	}
	applyOperatorChanges(40)
	const r = int64(100)
	account.ResetOperatorTriggers()
	if err := account.Stake(b.ByteValue, 1, 2*min, r, 2, true); err != nil {
		t.Fatal(err)
	}
	applyOperatorChanges(r)
	brk := r + common.OperatorChangeDelayBlocks - 1
	indexTestBlock(t, brk-1)
	if err := PersistState(brk - 1); err != nil {
		t.Fatal(err)
	}
	primary, spare := liveCfg(t)
	parent := blockWithEnc(brk-1, primary, spare)
	pause := blockWithEnc(brk, encCfg(t, common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength(), true), spare)
	if !schemeBroken(pause, parent) {
		t.Fatal("setup: the block does not mark a scheme as broken")
	}
	if got := endOfBlockMaintenance(pause, parent); len(got) != 0 {
		t.Fatalf("the breaking block promoted %v", got)
	}
	wantStoredOperators(t, "after the break", a, b, brk)
	if !account.IsTop128StakingNode(1, a, brk+1) {
		t.Fatal("the old operator does not operate the block after the break")
	}

	if err := RewindState(brk - 1); err != nil {
		t.Fatal(err)
	}
	wantStoredOperators(t, "after the rewind", a, b, r)
	if got := endOfBlockMaintenance(blockWithEnc(brk, primary, spare), parent); len(got) != 1 {
		t.Fatalf("without the break block r+D-1 promoted %v", got)
	}
	wantStoredOperators(t, "without the break", b, common.Address{}, 0)
}

// The state root commits to the delegated account's RANDAO commitment.
func TestStateRootCoversTheAccountsRandaoCommitment(t *testing.T) {
	defer account.TakeWriterForTest()()

	logger.InitLogger()
	withBalanceTestDB(t)
	InitStateDB()
	initTestAccounts()
	initTestStaking()
	staker := testAddress(0xC1)
	if err := account.Stake(staker.ByteValue, 1, common.MinStakingForNode, 40, 1, true); err != nil {
		t.Fatal(err)
	}
	root := func() common.Hash {
		t.Helper()
		h, err := ComputeStateRoot()
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	base := root()
	var c [common.HashLength]byte
	c[3] = 7
	if err := account.SetRandCommit(1, c, 0); err != nil {
		t.Fatal(err)
	}
	if root() == base {
		t.Error("the state root does not cover the commitment")
	}
	if err := account.SetRandCommit(1, [common.HashLength]byte{}, 45); err != nil {
		t.Fatal(err)
	}
	if root() == base {
		t.Error("the state root does not cover the commitment's height")
	}
	account.ClearRandCommit(1)
	if root() != base {
		t.Fatal("the state root is not a function of the staking state")
	}
}

// checkBlockProducerLive is checkBlockProducer on a fresh view of the live
// staking state for b's height, as block application builds it.
func checkBlockProducerLive(b, p Block) error {
	return checkBlockProducer(b, p, account.LiveView(b.GetHeader().Height))
}
