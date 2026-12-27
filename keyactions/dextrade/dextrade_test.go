package dextrade

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// dexNode answers a preview's requests from fixed balances.
func dexNode(view account.DexView, coins, tokens int64) func([]byte) []byte {
	return func(b []byte) []byte {
		switch string(b[:4]) {
		case "ADEX":
			return account.EncodeDexView(view)
		case "DETS":
			a := account.Account{Balance: coins}
			copy(a.Address[:], b[4:])
			return append([]byte("AC"), account.EncodeAccountReply(a.Address, a, 0, 0)...)
		case "GTBL":
			return common.LeftPadBytes(common.GetInt64ToBytesSC(tokens), 32)
		}
		return []byte("Timeout")
	}
}

// A trade commits no QWD as its amount: the node holds Amount against the
// coin balance, so a seller of more tokens than it has QWD was refused.
func TestTradeDataCommitsNoCoins(t *testing.T) {
	for _, op := range []int{Buy, Sell} {
		opt := transactionsDefinition.DexOrderOptData(500_000, 7)
		d := Data(op, opt)
		if d.Amount != 0 {
			t.Fatalf("operation %d commits %d coins", op, d.Amount)
		}
		n, err := account.IntDelegatedAccountFromAddress(d.Recipient)
		if err != nil || n != 512+op {
			t.Fatalf("operation %d goes to %d (%v)", op, n, err)
		}
		q, limit, _, err := transactionsDefinition.DexShapeRefusal(d.OptData, op, d.Amount)
		if err != nil || q != 500_000 || limit != 7 {
			t.Fatalf("operation %d: quantity %d limit %d: %v", op, q, limit, err)
		}
	}
}

func TestTradePreview(t *testing.T) {
	const qwd = int64(100_000_000)
	// 1,000 QWD and 10,000.00 TST (2 decimals): 0.1 QWD a token.
	pool := account.DexView{CoinPool: 1_000 * qwd, TokenPool: 1_000_000, TotalShares: 1}
	const fee = qwd / 100
	for name, c := range map[string]struct {
		op            int
		qty, limit    int64
		view          account.DexView
		coins, tokens int64
		want          string
		refused       bool
	}{
		"sell more tokens than QWD":  {Sell, 100_000, 0, pool, qwd, 100_000, "Sell 1000.00 TST for about 90.90909090 QWD.", false},
		"sell more than held":        {Sell, 100_001, 0, pool, 1_000 * qwd, 100_000, "not enough tokens: you have 1000.00 TST", true},
		"sell without the fee":       {Sell, 100, 0, pool, fee - 1, 100_000, "not enough QWD for the fee", true},
		"sell below the limit":       {Sell, 100_000, 91 * qwd, pool, qwd, 100_000, "below your limit", true},
		"buy":                        {Buy, 100, 0, pool, qwd, 0, "Buy 1.00 TST for about 0.10001001 QWD.", false},
		"buy beyond the QWD balance": {Buy, 100_000, 0, pool, 111 * qwd, 0, "not enough QWD: buying 1000.00 TST costs about 111.11111112 QWD", true},
		"buy above the limit":        {Buy, 100_000, 111 * qwd, pool, 1_000 * qwd, 0, "above your limit", true},
		"buy the whole pool":         {Buy, 1_000_000, 0, pool, 1_000 * qwd, 0, "the pool holds only 10000.00 TST", true},
		"empty pool":                 {Sell, 100, 0, account.DexView{}, qwd, 100_000, "add liquidity first", true},
	} {
		d := Trade{Operation: c.op, OptData: transactionsDefinition.DexOrderOptData(c.qty, c.limit), MaxFee: fee, Symbol: "TST", TokenDecimals: 2}
		got, err := d.Preview(dexNode(c.view, c.coins, c.tokens))
		if (err != nil) != c.refused {
			t.Errorf("%s: %q, %v", name, got, err)
			continue
		}
		if err != nil {
			got = err.Error()
		}
		if !strings.Contains(got, c.want) {
			t.Errorf("%s: %q does not say %q", name, got, c.want)
		}
	}
	// A balance the node does not answer is never read as 0 or as enough.
	node := dexNode(pool, qwd, 100_000)
	for _, silent := range []string{"ADEX", "DETS", "GTBL"} {
		d := Trade{Operation: Sell, OptData: transactionsDefinition.DexOrderOptData(100, 0), MaxFee: fee, TokenDecimals: 2}
		_, err := d.Preview(func(b []byte) []byte {
			if string(b[:4]) == silent {
				return []byte("Timeout")
			}
			return node(b)
		})
		if err == nil || !strings.Contains(err.Error(), "could not be read") {
			t.Errorf("%s unanswered: %v", silent, err)
		}
	}
}
