package blocks

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

const lockAndOrderHeight = int64(100_000)

// lockAndOrder: a chain, and one sender's own lock (carrying data) and DEX
// purchase, each valid, together more than its coins.
func lockAndOrder(t *testing.T, data []byte, f func(op stageBKey, parent Block, lock, buy transactionsDefinition.Transaction)) {
	t.Helper()
	defer account.TakeWriterForTest()()

	logger.InitLogger()
	op := registeredStageBKey(t) // opens the test database
	x := anotherRegisteredKey(t)
	savedTree := transactionsPool.GlobalMerkleTree
	transactionsPool.InitPermanentTrie()
	t.Cleanup(func() { transactionsPool.GlobalMerkleTree = savedTree })
	InitStateDB()
	freshMainPool(t)
	withFreshHeldPools(t)

	const p = int64(100_000)
	initTestAccounts()
	initTestStaking()

	deployer := testAddress(0x5D)
	tok := ivDeploy(t, deployer, ivRuntime(append(ivTokenCases(ivReturns(common.SelectorBalanceOf, ivWord(100000))), ivReturns(common.SelectorTransfer, ivWord(1)))), 1)
	StateMutex.Lock()
	State.RegisterNewToken(tok, "R", "R", 8, 0)
	State.ResetTransient()
	StateMutex.Unlock()
	account.SetPool(tok.ByteValue, account.Pool{CoinPool: 1_000_000_000, TokenPool: 1000, TotalShares: 3000})
	dex := common.GetDexAccountAddress()
	setBalance(dex, 2_000_000_000)
	setBalance(x.addr, common.MinStakingUser+50_000_000)
	if err := account.Stake(op.addr.ByteValue, 1, common.MinStakingForNode, 40, 1, true); err != nil {
		t.Fatal(err)
	}
	applyOperatorChanges(40)
	account.ResetOperatorTriggers()

	totals := account.Totals()
	parent := parentAt(t, p-1)
	parent.BaseBlock.Supply = totals.Balances + totals.Staked + totals.Rewards
	parent.BaseBlock.BaseHeader.Difficulty = common.MinDifficulty
	parent.BaseBlock.BlockTimeStamp = common.GetCurrentTimeStampInSecond() - 600
	parent.BaseBlock.PriceOracleData, parent.BaseBlock.RandOracleData = []byte{}, []byte{}
	var err error
	if parent.BlockHash, err = parent.CalcBlockHash(); err != nil {
		t.Fatal(err)
	}
	storeWithAnchors(t, &parent)
	if err := PersistState(p - 1); err != nil {
		t.Fatal(err)
	}

	mk := func(nonce, price int64, f func(*transactionsDefinition.Transaction)) transactionsDefinition.Transaction {
		tx := transactionsDefinition.Transaction{TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: x.addr, SendingTime: 1, Nonce: nonce}, Height: p - 1, GasPrice: price}
		f(&tx)
		tx.GasUsage = tx.MinGasUsage()
		x.sign(t, &tx)
		return tx
	}
	lock := mk(1, 10, func(tx *transactionsDefinition.Transaction) {
		m := common.MinStakingUser
		tx.TxData = transactionsDefinition.TxData{Recipient: x.addr, Amount: m, LockedAmount: m, OptData: data, ReleasePerBlock: account.MinLockRelease(m), DelegatedAccountForLocking: common.GetDelegatedAccountAddress(1)}
	})
	buy := mk(2, 5, func(tx *transactionsDefinition.Transaction) {
		tx.TxData = transactionsDefinition.TxData{Recipient: common.GetDelegatedAccountAddress(515), OptData: transactionsDefinition.DexOrderOptData(100, 0)}
		tx.ContractAddress = tok
	})
	f(op, parent, lock, buy)
}

// GHSA-2vfv-wf95-x46x: a block holding both fails on every node, its sender
// paying nothing; the producer puts them in two blocks.
func TestDataLockAndDexOrderNeverShareABlock(t *testing.T) {
	filter := func(txs ...transactionsDefinition.Transaction) []transactionsDefinition.Transaction {
		freshMainPool(t, txs...)
		return FilterUnbuildableTransactions(append([]transactionsDefinition.Transaction{}, txs...), lockAndOrderHeight)
	}
	apply := func(op stageBKey, parent Block, txs ...transactionsDefinition.Transaction) error {
		_, err := applyRealBlock(t, realBlock(t, op, lockAndOrderHeight, parent, nil, seedOf(1), txs...), parent)
		return err
	}
	t.Run("the block fails", func(t *testing.T) {
		lockAndOrder(t, []byte{2}, func(op stageBKey, parent Block, lock, buy transactionsDefinition.Transaction) {
			if err := apply(op, parent, lock, buy); err == nil || !strings.Contains(err.Error(), "insufficient funds") {
				t.Fatalf("setup: the attack does not work: %v", err)
			}
		})
	})
	for name, order := range map[string]int{"lock first": 0, "order first": 1} {
		t.Run(name, func(t *testing.T) {
			lockAndOrder(t, []byte{2}, func(op stageBKey, parent Block, lock, buy transactionsDefinition.Transaction) {
				txs := []transactionsDefinition.Transaction{lock, buy}
				first, second := txs[order], txs[1-order]
				kept := filter(first, second)
				if len(kept) != 1 || kept[0].Hash != first.Hash {
					t.Fatalf("the producer keeps %d", len(kept))
				}
				if !transactionsPool.PoolsTx.TransactionExists(second.Hash.GetBytes()) {
					t.Fatal("the later one left the pool instead of waiting")
				}
				if n := len(filter(second)); n != 1 {
					t.Fatal("alone, the later one is not kept")
				}
				if err := apply(op, parent, kept...); err != nil {
					t.Fatalf("the block of what was kept: %v", err)
				}
			})
		})
	}
	t.Run("a lock without data", func(t *testing.T) {
		lockAndOrder(t, nil, func(op stageBKey, parent Block, lock, buy transactionsDefinition.Transaction) {
			kept := filter(lock, buy)
			if len(kept) != 2 {
				t.Fatalf("the producer keeps %d of an ordinary pair", len(kept))
			}
			if err := apply(op, parent, kept...); err != nil {
				t.Fatal(err)
			}
		})
	})
}
