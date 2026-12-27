// Package dextrade builds a DEX buy or sell and checks it before it is
// signed, for every wallet front end. It is apart from keyactions because it
// prices with package blocks, whose tests import keyactions.
package dextrade

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/keyactions"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// DEX trade operations: the recipient is delegated account 512 + operation.
const (
	Buy  = 3
	Sell = 4
)

// Data is the signed content of a buy or a sell. The tokens and the
// price limit are in optData (transactionsDefinition.DexOrderOptData), the
// only place the order is executed from. Amount is an amount of QWD the node
// holds against the sender's coin balance, so it is 0: the token amount used
// to be repeated there, and a sender with fewer QWD than tokens was refused
// for "insufficient funds" on a sale that costs only its fee.
func Data(operation int, optData []byte) transactionsDefinition.TxData {
	return transactionsDefinition.TxData{
		Recipient:                  common.GetDelegatedAccountAddress(int16(512 + operation)),
		OptData:                    optData,
		DelegatedAccountForLocking: common.GetDelegatedAccountAddress(1),
	}
}

// Trade is a buy or a sell a wallet is about to sign.
type Trade struct {
	Operation     int
	Token, Owner  common.Address
	OptData       []byte
	MaxFee        int64 // gas price x declared gas
	Symbol        string
	TokenDecimals uint8
}

// Preview asks the node (call: one RPC request, signed as the wallet signs
// its others) for the pool and the owner's balances and answers what the
// trade would do now, in words. An order that cannot execute is skipped by
// the block and still pays its fee, so it is an error here, before anything
// is signed. The pool can move before the block: only the order's own limit
// binds the price.
func (d Trade) Preview(call func([]byte) []byte) (string, error) {
	qty, limit, _, err := transactionsDefinition.DexShapeRefusal(d.OptData, d.Operation, 0)
	if err != nil {
		return "", err
	}
	if d.Operation != Buy && d.Operation != Sell {
		return "", fmt.Errorf("not a buy or a sell")
	}
	symbol := d.Symbol
	if symbol == "" {
		symbol = "TOKEN"
	}
	tokenText := func(v int64) string { return keyactions.DisplayUnits(v, d.TokenDecimals) + " " + symbol }
	coinText := func(v int64) string { return keyactions.DisplayUnits(v, common.Decimals) + " QWD" }

	view, err := account.DecodeDexView(call(append([]byte("ADEX"), d.Token.GetBytes()...)))
	if err != nil {
		return "", errors.New("the DEX pool could not be read - try again")
	}
	if view.CoinPool <= 0 || view.TokenPool <= 0 {
		return "", fmt.Errorf("the pool of %s is empty: add liquidity first", symbol)
	}
	if d.Operation == Buy && qty >= view.TokenPool {
		return "", fmt.Errorf("the pool holds only %s: buy less than that", tokenText(view.TokenPool))
	}
	coins, err := blocks.DexTradeCoins(d.Operation, qty, account.Pool{CoinPool: view.CoinPool, TokenPool: view.TokenPool})
	if err != nil {
		return "", err
	}

	reply := call(append([]byte("DETS"), d.Owner.GetBytes()...))
	if len(reply) < 2 || !bytes.Equal(reply[:2], []byte("AC")) {
		return "", errors.New("your QWD balance could not be read - try again")
	}
	var acc account.Account
	if err := acc.ReadReply(reply[2:]); err != nil {
		return "", errors.New("your QWD balance could not be read - try again")
	}
	if acc.Balance < d.MaxFee {
		return "", fmt.Errorf("not enough QWD for the fee: it is at most %s, your balance is %s", coinText(d.MaxFee), coinText(acc.Balance))
	}

	if d.Operation == Buy {
		if limit > 0 && coins > limit {
			return "", fmt.Errorf("buying %s costs about %s now, above your limit of %s", tokenText(qty), coinText(coins), coinText(limit))
		}
		if coins > acc.Balance-d.MaxFee {
			return "", fmt.Errorf("not enough QWD: buying %s costs about %s and a fee of at most %s, your balance is %s",
				tokenText(qty), coinText(coins), coinText(d.MaxFee), coinText(acc.Balance))
		}
		return fmt.Sprintf("Buy %s for about %s.", tokenText(qty), coinText(coins)), nil
	}

	reply = call(append(append([]byte("GTBL"), d.Owner.GetBytes()...), d.Token.GetBytes()...))
	if len(reply) != 32 {
		return "", errors.New("your token balance could not be read - try again")
	}
	held, ok := common.Int64FromSCWord(reply)
	if !ok {
		return "", errors.New("your token balance could not be read - try again")
	}
	if qty > held {
		return "", fmt.Errorf("not enough tokens: you have %s", tokenText(held))
	}
	if coins == 0 {
		return "", fmt.Errorf("selling %s would pay nothing at the pool's price", tokenText(qty))
	}
	if limit > 0 && coins < limit {
		return "", fmt.Errorf("selling %s pays about %s now, below your limit of %s", tokenText(qty), coinText(coins), coinText(limit))
	}
	return fmt.Sprintf("Sell %s for about %s.", tokenText(qty), coinText(coins)), nil
}
