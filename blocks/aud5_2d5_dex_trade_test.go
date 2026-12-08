package blocks

import (
	"reflect"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// dexTradeOutcome is what a real DEX trade sequence leaves: the state root
// and EVM root after its last block, the token's pool and the trader's
// balances.
type dexTradeOutcome struct {
	stateRoot, evmRoot   common.Hash
	pool                 account.Pool
	traderCoins          int64
	traderTokens, dexTok int64
}

// dexTradeRun is a DEX trade sequence applied by applyDexTrade: its blocks,
// their parents and transactions (to re-apply), and the token.
type dexTradeRun struct {
	sealed  []Block
	parents []Block
	txs     [][]transactionsDefinition.Transaction
	token   common.Address
}

func dexTradeSelector(sig string) []byte { return crypto.Keccak256([]byte(sig))[:4] }

func (r *dexTradeRun) outcome(t *testing.T, trader common.Address) dexTradeOutcome {
	t.Helper()
	top := r.sealed[len(r.sealed)-1]
	bal := func(who common.Address) int64 {
		b, err := GetBalance(r.token, who, top)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	acc := account.GetAccount(trader.ByteValue, 0)
	return dexTradeOutcome{
		stateRoot:    stateRootNow(t, top.GetHeader().Height),
		evmRoot:      lockedEVMRoot(t),
		pool:         account.GetPool(r.token.ByteValue),
		traderCoins:  acc.Balance,
		traderTokens: bal(trader),
		dexTok:       bal(common.GetDexAccountAddress()),
	}
}

// applyDexTrade applies, in real signed blocks by producer k from parent (at
// h0-1), a template token deploy, a mint call, an add-liquidity order, a buy
// and a sell (fix round 1, I2: two balance views, the token transfer call and
// the pool arithmetic per order). k's previous block committed to
// seedOf(firstSeed-1) when reveal is non-nil. It fails unless every
// order executed.
func applyDexTrade(t *testing.T, k, trader stageBKey, parent Block, reveal []byte, firstSeed byte) *dexTradeRun {
	t.Helper()
	r, apply, tx := deployDexTradeToken(t, k, trader, parent, reveal, firstSeed)
	h0 := parent.GetHeader().Height + 1
	// Add liquidity: 1_000 QWD and 500_000 tokens.
	const coins, poolTokens = int64(100_000_000_000), int64(500_000)
	apply(tx(h0+2, common.GetDelegatedAccountAddress(512+2), coins, common.GetByteInt64(poolTokens), 800_000, 103, r.token))
	if p := account.GetPool(r.token.ByteValue); p.CoinPool != coins || p.TokenPool != poolTokens {
		t.Fatalf("after adding liquidity the pool holds %d coins %d tokens", p.CoinPool, p.TokenPool)
	}

	// A buy of 10_000 tokens, then a sell of 20_000.
	apply(tx(h0+3, common.GetDelegatedAccountAddress(512+3), 0, common.GetByteInt64(10_000), 800_000, 104, r.token))
	buyCost, _ := dexMulDiv(coins, 10_000, poolTokens-10_000, true)
	p := account.GetPool(r.token.ByteValue)
	if p.CoinPool != coins+buyCost || p.TokenPool != poolTokens-10_000 {
		t.Fatalf("after the buy the pool holds %d coins %d tokens, want %d and %d", p.CoinPool, p.TokenPool, coins+buyCost, poolTokens-10_000)
	}
	apply(tx(h0+4, common.GetDelegatedAccountAddress(512+4), 0, common.GetByteInt64(20_000), 800_000, 105, r.token))
	sellGain, _ := dexMulDiv(p.CoinPool, 20_000, p.TokenPool+20_000, false)
	q := account.GetPool(r.token.ByteValue)
	if q.CoinPool != p.CoinPool-sellGain || q.TokenPool != p.TokenPool+20_000 {
		t.Fatalf("after the sell the pool holds %d coins %d tokens, want %d and %d", q.CoinPool, q.TokenPool, p.CoinPool-sellGain, p.TokenPool+20_000)
	}
	top := r.sealed[len(r.sealed)-1]
	if b, _ := GetBalance(r.token, trader.addr, top); b != 1_000_000-poolTokens+10_000-20_000 {
		t.Fatalf("after the trades the trader holds %d tokens", b)
	}
	if b, _ := GetBalance(r.token, common.GetDexAccountAddress(), top); b != q.TokenPool {
		t.Fatalf("the DEX holds %d tokens, its pool says %d", b, q.TokenPool)
	}
	return r
}

type dexTestTxBuilder func(int64, common.Address, int64, []byte, int64, int64, common.Address) transactionsDefinition.Transaction

func deployDexTradeToken(t *testing.T, k, trader stageBKey, parent Block, reveal []byte, firstSeed byte) (*dexTradeRun, func(...transactionsDefinition.Transaction) Block, dexTestTxBuilder) {
	t.Helper()
	h0 := parent.GetHeader().Height + 1
	tx := func(h int64, recipient common.Address, amount int64, optData []byte, gas, nonce int64, contract common.Address) transactionsDefinition.Transaction {
		x := transactionsDefinition.Transaction{
			TxParam:         transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: trader.addr, SendingTime: 1, Nonce: nonce},
			TxData:          transactionsDefinition.TxData{Recipient: recipient, Amount: amount, OptData: optData},
			ContractAddress: contract,
			Height:          h - 1, GasPrice: 1, GasUsage: gas,
		}
		trader.sign(t, &x)
		return x
	}
	r := &dexTradeRun{}
	seed := firstSeed
	apply := func(txs ...transactionsDefinition.Transaction) Block {
		t.Helper()
		h := parent.GetHeader().Height + 1
		bl := realBlock(t, k, h, parent, reveal, seedOf(seed), txs...)
		applied, err := applyRealBlock(t, bl, parent)
		if err != nil {
			t.Fatalf("DEX sequence block %d refused: %v", h, err)
		}
		r.sealed, r.parents, r.txs = append(r.sealed, bl), append(r.parents, parent), append(r.txs, txs)
		parent, reveal = applied, seedOf(seed)
		seed++
		return applied
	}

	// The template token (2 decimals, minter = the trader).
	deploy := tx(h0, common.EmptyAddress(), 0, loadContractBin(t), 5_000_000, 101, common.Address{})
	apply(deploy)
	StateMutex.Lock()
	tokens, err := State.GetAllRegisteredTokens()
	StateMutex.Unlock()
	if err != nil || len(tokens) != 1 {
		t.Fatalf("after the deploy %d tokens are registered (%v), want 1", len(tokens), err)
	}
	for a := range tokens {
		r.token = common.Address{ByteValue: a}
	}

	// mint(trader, 1_000_000): a contract call.
	mint := append(dexTradeSelector("mint(address,int64)"), common.LeftPadBytes(trader.addr.GetBytes(), 32)...)
	mint = append(mint, common.LeftPadBytes(common.GetInt64ToBytesSC(1_000_000), 32)...)
	apply(tx(h0+1, r.token, 0, mint, 300_000, 102, common.Address{}))
	top := r.sealed[len(r.sealed)-1]
	if b, err := GetBalance(r.token, trader.addr, top); err != nil || b != 1_000_000 {
		t.Fatalf("after the mint the trader holds %d tokens (%v)", b, err)
	}

	return r, apply, tx
}

// reapply rewinds to the run's first parent and applies its blocks again.
func (r *dexTradeRun) reapply(t *testing.T) {
	t.Helper()
	base := r.parents[0].GetHeader().Height
	rewindTo(t, base, r.sealed[len(r.sealed)-1].GetHeader().Height)
	for i, bl := range r.sealed {
		pooled(t, r.txs[i]...)
		if _, err := applyRealBlock(t, bl, r.parents[i]); err != nil {
			t.Fatalf("DEX sequence block %d re-applied: %v", bl.GetHeader().Height, err)
		}
	}
}

// Fix round 1, I2: a real DEX trade on the new store, through block
// application, survives a rewind and re-application with the same state
// root, EVM root, pool and balances.
func TestRealDexTradeAcrossRewindAndReapply(t *testing.T) {
	c := newSwitchChain(t)
	c.sealParent(t)
	r := applyDexTrade(t, c.opA, c.x, c.parent, nil, 1)
	want := r.outcome(t, c.x.addr)
	r.reapply(t)
	if got := r.outcome(t, c.x.addr); !reflect.DeepEqual(got, want) {
		t.Fatalf("the re-applied DEX trade differs:\n got %+v\nwant %+v", got, want)
	}
}
