package blocks_test

import (
	"errors"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// AUD5-3E-3 (stage 3E section 1.4-1.6): ONE settlement of a block's
// attestations, computed from the parent's state - the bonus the lottery is
// judged with, the pay of each counting attestation and what the block
// mints - for the producer's candidate, the binding check and the payment.
// These tests apply real blocks on the wired chain (the live path's parts).

// withAttestations3EWired switches attestations on with the testnet values
// (254 slots, 900 per mille, an attester minimum of 10 QWD for these tests).
// Call it BEFORE the chain is stored: the block encoding depends on it.
func withAttestations3EWired(t *testing.T) {
	t.Helper()
	slots, perMille, minAtt := common.AttestationSlots, common.AttestationProducerPerMille, common.MinStakingForAttester
	common.AttestationSlots, common.AttestationProducerPerMille, common.MinStakingForAttester = 254, 900, 1_000_000_000
	t.Cleanup(func() {
		common.AttestationSlots, common.AttestationProducerPerMille, common.MinStakingForAttester = slots, perMille, minAtt
	})
}

// settlementChain opens a database, switches attestations on and builds the
// wired chain on it.
func settlementChain(t *testing.T) *wiredchain.Chain {
	t.Helper()
	logger.InitLogger()
	db := &database.BlockchainDB{}
	pdb, err := db.InitPermanent(filepath.Join(t.TempDir(), "blockchain"))
	if err != nil {
		t.Skipf("RocksDB unavailable: %v", err)
	}
	saved, savedHeight := database.MainDB, common.GetHeight()
	database.MainDB = pdb
	t.Cleanup(func() {
		pdb.Close()
		database.MainDB = saved
		common.SetHeight(savedHeight)
		blocks.InitStateDB()
	})
	withAttestations3EWired(t)
	return wiredchain.New(t)
}

// stakeFromOperator stakes amount of k's into delegated account id at
// height 40, k its operator, the coins moved out of the chain operator's
// balance so the supply stays the chain's.
func stakeFromOperator(t *testing.T, c *wiredchain.Chain, k *wiredchain.Key, id int, amount int64) {
	t.Helper()
	account.AccountsRWMutex.Lock()
	op := account.Accounts.AllAccounts[c.Op.Addr.ByteValue]
	op.Balance -= amount
	account.Accounts.AllAccounts[c.Op.Addr.ByteValue] = op
	account.AccountsRWMutex.Unlock()
	if err := account.Stake(k.Addr.GetBytes(), amount, 40, 1, id, true); err != nil {
		t.Fatal(err)
	}
	account.RecordTouchedOperatorCandidates(40)
	account.ResetOperatorTriggers()
}

// transacting gives k a balance (from the chain operator's) and a spare
// commitment, so it may send any transaction (the spare rule).
func transacting(c *wiredchain.Chain, k *wiredchain.Key, balance int64) {
	account.AccountsRWMutex.Lock()
	defer account.AccountsRWMutex.Unlock()
	op := account.Accounts.AllAccounts[c.Op.Addr.ByteValue]
	op.Balance -= balance
	account.Accounts.AllAccounts[c.Op.Addr.ByteValue] = op
	acc := account.Accounts.AllAccounts[k.Addr.ByteValue]
	acc.Address, acc.Balance = k.Addr.ByteValue, acc.Balance+balance
	acc.SpareCommit = [common.AddressLength]byte{0x5A, 0x5A}
	account.Accounts.AllAccounts[k.Addr.ByteValue] = acc
}

// withEligibleSpare registers a spare (slot 2) key for k's identity at
// height 0: k's single-signed attestations then do not count
// (blocks.ProofCounts, the second factor).
func withEligibleSpare(t *testing.T, k *wiredchain.Key) {
	t.Helper()
	var s oqs.Signature
	if err := s.Init(common.SigName2(), nil); err != nil {
		t.Skipf("liboqs unavailable: %v", err)
	}
	pub, err := s.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	addr, err := common.PubKeyToAddress(pub, false)
	if err != nil {
		t.Fatal(err)
	}
	var pk common.PubKey
	if err := pk.Init(pub, addr); err != nil {
		t.Fatal(err)
	}
	pk.MainAddress = k.Addr
	if err := blocks.StorePubKey(pk); err != nil {
		t.Fatal(err)
	}
	if err := blocks.StorePubKeyInPatriciaTrie(pk, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
}

// attestation is k's attestation for delegated account id in the block above
// parent.
func attestation(t *testing.T, k *wiredchain.Key, id int, parent blocks.Block) []byte {
	t.Helper()
	tx := viewTestNonce(t, k, id, parent, 0)
	return tx.GetBytes()
}

func attestationID(t *testing.T, raw []byte) int {
	t.Helper()
	var tx transactionsDefinition.Transaction
	d, _, err := tx.GetFromBytes(raw)
	if err != nil {
		t.Fatal(err)
	}
	id, err := common.GetIDFromDelegatedAccountAddress(d.TxData.Recipient)
	if err != nil {
		t.Fatal(err)
	}
	return int(id)
}

func rewardsOf(k common.Address, id int) int64 {
	return account.GetStakingAccountByAddressBytes(k.GetBytes(), id).StakingRewards
}

// supplyInvariant is cmd/checkSupply's per-height rule on the state after
// bl: accounts + staked + rewarded + bl's BlockFee = bl's supply.
func supplyInvariant(t *testing.T, bl blocks.Block) {
	t.Helper()
	staked, rewarded := blocks.GetSupplyInStakedAccounts()
	if got := blocks.GetSupplyInAccounts() + staked + rewarded + bl.BlockFee; got != bl.GetBlockSupply() {
		t.Fatalf("after block %d the state holds %d, the block's supply is %d", bl.GetHeader().Height, got, bl.GetBlockSupply())
	}
}

// candidate is the chain operator's block on parent embedding atts, its
// supply parent + s.Minted.
func candidate(t *testing.T, c *wiredchain.Chain, parent blocks.Block, atts [][]byte, s blocks.AttestationSettlement, txs ...transactionsDefinition.Transaction) blocks.Block {
	t.Helper()
	bl := c.Seal(t, parent, txs...)
	bl.BaseBlock.Attestations = atts
	bl.BaseBlock.Supply = parent.GetBlockSupply() + s.Minted
	c.Reseal(t, &bl)
	return bl
}

// The producer's settlement of its selection equals block application's of
// the block it builds; the selection is the heaviest counting attestations
// within the slots and the budget; the block applies, pays each payee its
// share and keeps the supply invariant.
func TestProducerSettlementEqualsValidator(t *testing.T) {
	c := settlementChain(t)
	parent := c.Tip
	h := parent.GetHeader().Height + 1
	att := wiredchain.NewKey(t)
	dual := wiredchain.NewKey(t)
	withEligibleSpare(t, dual)
	stakes := map[int]int64{}
	for id := 2; id <= 209; id++ {
		stakes[id] = common.MinStakingForAttester * int64(1+(id*37)%50)
		stakeFromOperator(t, c, att, id, stakes[id])
	}
	for id := 210; id <= 255; id++ {
		stakeFromOperator(t, c, dual, id, common.MinStakingForAttester*int64(1+id%5))
	}
	// 300 stored: 208 counting, 46 that do not count (an eligible spare,
	// one signature), 46 second copies of counting ones.
	stored := [][]byte{}
	for id := 2; id <= 209; id++ {
		stored = append(stored, attestation(t, att, id, parent))
	}
	for id := 210; id <= 255; id++ {
		stored = append(stored, attestation(t, dual, id, parent))
	}
	for id := 2; id <= 47; id++ {
		stored = append(stored, attestation(t, att, id, parent))
	}
	if len(stored) != 300 {
		t.Fatalf("setup: %d stored attestations", len(stored))
	}
	for _, a := range stored {
		if len(a) != len(stored[0]) {
			t.Fatal("setup: attestations of different lengths")
		}
	}
	savedBudget := common.MaxAttestationBudgetBytes
	common.MaxAttestationBudgetBytes = int32(4 + 200*(len(stored[0])+4))
	t.Cleanup(func() { common.MaxAttestationBudgetBytes = savedBudget })

	view := account.LiveView(h)
	sel := blocks.AuthorizedAttestations(view, stored, parent, h, 1)
	want := make([]int, 0, 208)
	for id := 2; id <= 209; id++ {
		want = append(want, id)
	}
	sort.SliceStable(want, func(i, j int) bool {
		if stakes[want[i]] != stakes[want[j]] {
			return stakes[want[i]] > stakes[want[j]]
		}
		return want[i] < want[j]
	})
	want = want[:200]
	got := make([]int, 0, len(sel))
	for _, a := range sel {
		got = append(got, attestationID(t, a))
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("the producer selected %v,\nwant the 200 heaviest counting accounts by matured stake then id: %v", got, want)
	}

	s, err := blocks.CandidateSettlement(view, parent, h, common.GetDelegatedAccountAddress(1), sel)
	if err != nil {
		t.Fatal(err)
	}
	bl := candidate(t, c, parent, sel, s)
	bound, err := blocks.BindAttestations(account.LiveView(h), bl, parent)
	if err != nil {
		t.Fatalf("block application refuses the producer's attestations: %v", err)
	}
	if !reflect.DeepEqual(s, bound) {
		t.Fatalf("the producer settled %+v,\nblock application %+v", s, bound)
	}
	R := account.GetReward(parent.GetBlockSupply())
	if s.Q <= 0 || len(s.Payees) != 200 || s.Minted >= R {
		t.Fatalf("settlement q %d, %d payees, %d minted of %d: want a bonus, 200 payees and less than R (not all attester stake attested)", s.Q, len(s.Payees), s.Minted, R)
	}

	applied, err := wiredchain.ApplyLive(t, bl, parent)
	if err != nil {
		t.Fatalf("the producer's block was refused: %v", err)
	}
	pay := int64(0)
	for _, p := range s.Payees {
		if got := rewardsOf(att.Addr, p.ID); got != p.Pay {
			t.Fatalf("account %d was paid %d, its settlement says %d", p.ID, got, p.Pay)
		}
		pay += p.Pay
	}
	if got := rewardsOf(c.Op.Addr, 1); got != s.Minted-pay {
		t.Fatalf("the producer was paid %d, want %d", got, s.Minted-pay)
	}
	supplyInvariant(t, applied)
}

// The weights are the parent's (Review Focus 2): a block that unstakes an
// attester's whole stake still pays that attestation by the parent-state
// weight; the account holds no staker any more, so its pay goes to the
// producer (ruling R5) and the block still pays out exactly what it minted.
func TestWeightsReadBeforeTransactions(t *testing.T) {
	c := settlementChain(t)
	parent := c.Tip
	h := parent.GetHeader().Height + 1
	att := wiredchain.NewKey(t)
	stake5, stake6 := 30*common.MinStakingForAttester, 10*common.MinStakingForAttester
	stakeFromOperator(t, c, att, 5, stake5)
	stakeFromOperator(t, c, att, 6, stake6)
	transacting(c, att, 1_000_000_000)
	unstake := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: att.Addr, SendingTime: 1, Nonce: 1},
		TxData:  transactionsDefinition.TxData{Recipient: common.GetDelegatedAccountAddress(5), Amount: -stake5},
		Height:  parent.GetHeader().Height, GasPrice: 1, GasUsage: 100_000,
	}
	if est := unstake.GasUsageEstimate(); est > unstake.GasUsage {
		unstake.GasUsage = est
	}
	att.SignTx(t, &unstake)

	atts := [][]byte{attestation(t, att, 5, parent), attestation(t, att, 6, parent)}
	s, err := blocks.CandidateSettlement(account.LiveView(h), parent, h, common.GetDelegatedAccountAddress(1), atts)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Payees) != 2 || s.Payees[0].ID != 5 || s.Payees[0].Pay <= s.Payees[1].Pay {
		t.Fatalf("settlement %+v: want account 5 paid by its parent-state weight (3x account 6's)", s)
	}
	bl := candidate(t, c, parent, atts, s, unstake)
	applied, err := wiredchain.ApplyLive(t, bl, parent)
	if err != nil {
		t.Fatalf("the block unstaking an attester was refused: %v", err)
	}
	if got := account.GetStakingAccountByAddressBytes(att.Addr.GetBytes(), 5).StakedBalance; got != 0 {
		t.Fatalf("setup: account 5 still holds %d of the attester's stake", got)
	}
	if got := rewardsOf(att.Addr, 6); got != s.Payees[1].Pay {
		t.Fatalf("account 6 was paid %d, want %d", got, s.Payees[1].Pay)
	}
	if got := rewardsOf(att.Addr, 5); got != 0 {
		t.Fatalf("account 5, empty after the block, was paid %d", got)
	}
	if got := rewardsOf(c.Op.Addr, 1); got != s.Minted-s.Payees[1].Pay {
		t.Fatalf("the producer was paid %d, want its share plus account 5's pay: %d", got, s.Minted-s.Payees[1].Pay)
	}
	supplyInvariant(t, applied)
}

// DELTA-04, Review Focus 3: an attestation that does not count (its signer
// holds an eligible spare, the nonce one signature) keeps the block valid; it
// is neither counted nor paid, and the block mints the producer's share only.
func TestNonCountingAttestationBlockApplies(t *testing.T) {
	c := settlementChain(t)
	parent := c.Tip
	h := parent.GetHeader().Height + 1
	dual := wiredchain.NewKey(t)
	withEligibleSpare(t, dual)
	stakeFromOperator(t, c, dual, 5, 10*common.MinStakingForAttester)
	atts := [][]byte{attestation(t, dual, 5, parent)}
	if got := blocks.AuthorizedAttestations(account.LiveView(h), atts, parent, h, 1); len(got) != 0 {
		t.Fatal("the producer selected an attestation that does not count")
	}
	bl := candidate(t, c, parent, atts, blocks.NoAttestationSettlement(parent))
	s, err := blocks.BindAttestations(account.LiveView(h), bl, parent)
	if err != nil {
		t.Fatalf("a non-counting attestation made the block invalid: %v", err)
	}
	if s.Q != 0 || len(s.Payees) != 0 || s.Minted != blocks.NoAttestationSettlement(parent).Minted {
		t.Fatalf("settlement %+v: a non-counting attestation was counted or paid", s)
	}
	applied, err := wiredchain.ApplyLive(t, bl, parent)
	if err != nil {
		t.Fatalf("the block was refused: %v", err)
	}
	if got := rewardsOf(dual.Addr, 5); got != 0 {
		t.Fatalf("the non-counting attestation was paid %d", got)
	}
	supplyInvariant(t, applied)
}

// hardParent makes the tip a block of difficulty d stamped long ago, so the
// seconds above it are real draws.
func hardParent(t *testing.T, c *wiredchain.Chain, d int32) blocks.Block {
	t.Helper()
	p := c.Tip
	p.BaseBlock.BaseHeader.Difficulty = d
	p.BaseBlock.BlockTimeStamp = common.GetCurrentTimeStampInSecond() - 50_000
	var err error
	if p.BlockHash, err = p.CalcBlockHash(); err != nil {
		t.Fatal(err)
	}
	if err := p.StoreBlock(); err != nil {
		t.Fatal(err)
	}
	c.Tip = p
	return p
}

// drawn restamps bl on parent at the first second whose ticket wins with
// bonus with and loses with bonus less.
func drawn(t *testing.T, c *wiredchain.Chain, bl blocks.Block, parent blocks.Block, with, less int64) blocks.Block {
	t.Helper()
	pts := parent.GetBlockTimeStamp()
	h := bl.GetHeader().Height
	d, err := blocks.NextDifficulty(parent, blocks.StoredTimes(parent))
	if err != nil {
		t.Fatal(err)
	}
	for s := pts + 1; s < common.GetCurrentTimeStampInSecond(); s++ {
		bl.BaseBlock.BlockTimeStamp = s
		bl.BaseBlock.BaseHeader.Difficulty = d
		bl.BaseBlock.BaseHeader.SignatureMessage = blocks.NonceMessage(s, bl.GetHeader().DelegatedAccount, parent, h)
		if blocks.CheckLotteryWeighted(bl, parent, with) == nil && blocks.CheckLotteryWeighted(bl, parent, less) != nil {
			c.Reseal(t, &bl)
			return bl
		}
	}
	t.Fatalf("no second wins with bonus %d and loses with %d", with, less)
	return bl
}

// A block that wins only with the full bonus the precheck allows, while its
// attestation does not count (real q = 0), passes CheckBaseBlock and is
// refused by block application before anything changes.
func TestExactLotteryFailureAppliesNothing(t *testing.T) {
	c := settlementChain(t)
	dual := wiredchain.NewKey(t)
	withEligibleSpare(t, dual)
	stakeFromOperator(t, c, dual, 5, 10*common.MinStakingForAttester)
	parent := hardParent(t, c, 800)
	before, err := blocks.ComputeStateRoot(parent.GetHeader().Height)
	if err != nil {
		t.Fatal(err)
	}
	bl := candidate(t, c, parent, [][]byte{attestation(t, dual, 5, parent)}, blocks.NoAttestationSettlement(parent))
	bl = drawn(t, c, bl, parent, common.AttestationBonusResolution, 0)
	if err := blocks.CheckLottery(bl, parent); err != nil {
		t.Fatalf("setup: the precheck refuses: %v", err)
	}
	tree, err := blocks.CheckBaseBlock(bl, parent, true)
	if err != nil {
		t.Fatalf("setup: CheckBaseBlock refuses: %v", err)
	}
	defer tree.Destroy()
	err = blocks.CheckBlockAndTransferFunds(&bl, parent, tree, true)
	if err == nil {
		t.Fatal("a block winning only with a bonus its attestations do not give was applied")
	}
	if !errors.Is(err, blocks.ErrNothingApplied) || blocks.StateChanged(err) {
		t.Fatalf("the exact-lottery refusal %v is not ErrNothingApplied", err)
	}
	if !strings.Contains(err.Error(), "proof of synergy") {
		t.Fatalf("refused for another reason: %v", err)
	}
	if after, _ := blocks.ComputeStateRoot(parent.GetHeader().Height); after != before {
		t.Fatal("the refused block changed the state")
	}
}

// The live bl handler's producer refusal runs the exact lottery after the
// producer facts: a block whose real bonus does not reach the one it needs
// is refused; one whose counting attestation gives it is not, and applies.
func TestLiveProducerRefusalRunsExactLottery(t *testing.T) {
	c := settlementChain(t)
	att, dual := wiredchain.NewKey(t), wiredchain.NewKey(t)
	withEligibleSpare(t, dual)
	stakeFromOperator(t, c, att, 5, common.MinStakingForNode-1)
	stakeFromOperator(t, c, dual, 6, common.MinStakingForNode-1)
	parent := hardParent(t, c, 800)
	h := parent.GetHeader().Height + 1

	counting := [][]byte{attestation(t, att, 5, parent)}
	s, err := blocks.CandidateSettlement(account.LiveView(h), parent, h, common.GetDelegatedAccountAddress(1), counting)
	if err != nil {
		t.Fatal(err)
	}
	if s.Q <= 0 {
		t.Fatalf("setup: the counting attestation gives no bonus (%+v)", s)
	}
	// The second that wins only with the counting attestation's bonus.
	good := drawn(t, c, candidate(t, c, parent, counting, s), parent, s.Q, 0)
	// The same second with an attestation that does not count.
	bad := good
	bad.BaseBlock.Attestations = [][]byte{attestation(t, dual, 6, parent)}
	bad.BaseBlock.Supply = parent.GetBlockSupply() + blocks.NoAttestationSettlement(parent).Minted
	c.Reseal(t, &bad)

	err = blocks.LiveProducerRefusal(&bad, parent)
	if err == nil || !strings.Contains(err.Error(), "proof of synergy") {
		t.Fatalf("a live block winning only with a bonus it does not have: %v, want the lottery refused", err)
	}
	if err := blocks.LiveProducerRefusal(&good, parent); err != nil {
		t.Fatalf("a live block winning with its counting attestation's bonus was refused: %v", err)
	}
	applied, err := wiredchain.ApplyLive(t, good, parent)
	if err != nil {
		t.Fatalf("the block was not applied: %v", err)
	}
	supplyInvariant(t, applied)
}

// The settlement path everywhere a block is made: the wired chain's blocks
// (no attestations) mint NoAttestationSettlement - the producer's share with
// attestations on - and keep the supply invariant. (Genesis applies with
// GenesisSettlement: genesis.InitGenesis and
// genesis.TestGenesisPolicyMakesTheRecipientEscrowFromHeightZero.)
func TestSettlementPathGenesisAndWiredChain(t *testing.T) {
	c := settlementChain(t)
	parent := c.Tip
	R := account.GetReward(parent.GetBlockSupply())
	bl := c.Next(t)
	if got := bl.GetBlockSupply() - parent.GetBlockSupply(); got != blocks.NoAttestationSettlement(parent).Minted || got != R*900/1000 {
		t.Fatalf("a block without attestations minted %d, want the producer's share %d", got, R*900/1000)
	}
	supplyInvariant(t, bl)
	if got := blocks.GenesisSettlement(R); got.Minted != R || len(got.Payees) != 0 || got.Q != 0 {
		t.Fatalf("genesis settlement %+v, want the whole reward to the producer", got)
	}
}
