//go:build !windows

package core_test

import (
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/mobile/core"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

// nodeStakeTx is the staking transaction as the node's front ends build it
// (cmd/website/handlers/staking_handlers.go): to the delegated account (the
// reward account for a withdrawal), the amount signed, no lock, and delegated
// account 1 in the unused locking field.
func nodeStakeTx(t *testing.T, nw *wallet.Wallet, recipient int, amount, price, height, at, nonce int64, primary bool) transactionsDefinition.Transaction {
	t.Helper()
	tx := transactionsDefinition.Transaction{
		TxData: transactionsDefinition.TxData{Recipient: common.GetDelegatedAccountAddress(int16(recipient)), Amount: amount,
			DelegatedAccountForLocking: common.GetDelegatedAccountAddress(1)},
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: nw.MainAddress, SendingTime: at, Nonce: nonce},
		Height:  height, GasPrice: price,
	}
	tx.GasUsage = tx.GasUsageEstimate()
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	if err := tx.SignTx(nw, primary); err != nil {
		t.Fatal(err)
	}
	return tx
}

type stakeOp struct {
	name      string
	build     func(w *core.Wallet, n int, amount, price, height, at, nonce int64) (*core.Tx, error)
	sign      int64 // the sign the node sees
	recipient func(n int) int
}

var stakeOps = []stakeOp{
	{"stake", (*core.Wallet).Stake, 1, func(n int) int { return n }},
	{"unstake", (*core.Wallet).Unstake, -1, func(n int) int { return n }},
	{"withdraw", (*core.Wallet).WithdrawRewards, -1, func(n int) int { return n + 256 }},
}

func TestStakingOpsMatchNode(t *testing.T) {
	common.SetChainTagForTest(t, testTag)
	for _, paused := range []bool{false, true} {
		nw := nodeWallet(t, phrases[0])
		w, err := core.OpenWallet(testNet(t, paused), []byte(phrases[0]))
		if err != nil {
			t.Fatal(err)
		}
		pub, pub2 := w.PublicKeys()
		if paused {
			pub = pub2
		}
		for _, op := range stakeOps {
			for _, n := range []int{1, 7, 255} {
				for _, amount := range []int64{1, 100000000000, 1<<62 - 1} {
					height, at, nonce, price := int64(5000+n), int64(1797100000), int64(31+n), int64(10)
					want := nodeStakeTx(t, nw, op.recipient(n), op.sign*amount, price, height, at, nonce, !paused)
					got, err := op.build(w, n, amount, price, height, at, nonce)
					if err != nil {
						t.Fatalf("%s into %d: %v", op.name, n, err)
					}
					sameButSignature(t, got, want, pub, paused)
					if got.Gas != 30000 || want.MinGasUsage() != 30000 {
						t.Fatalf("%s declares %d, the node's floor is %d", op.name, got.Gas, want.MinGasUsage())
					}
					// The node takes it for the staking operation it is.
					dec, _, err := (&transactionsDefinition.Transaction{}).GetFromBytes(got.Bytes)
					if err != nil {
						t.Fatal(err)
					}
					if !blocks.IsStakingTx(dec) {
						t.Fatalf("%s: the node does not see a staking transaction", op.name)
					}
					if err := blocks.ApprovalShapeRefusal(dec); err != nil {
						t.Fatalf("%s: %v", op.name, err)
					}
					if err := blocks.LockRefusal(dec); err != nil {
						t.Fatalf("%s: %v", op.name, err)
					}
					if pos, ok := dec.StakePosition(); !ok || pos != op.recipient(n) {
						t.Fatalf("%s into %d: the node's staking position is %d (%v)", op.name, n, pos, ok)
					}
					if dec.TxData.Amount != op.sign*amount || len(dec.TxData.OptData) != 0 || dec.GetLockedAmount() != 0 {
						t.Fatalf("%s: amount %d, optdata %d bytes, lock %d", op.name, dec.TxData.Amount, len(dec.TxData.OptData), dec.GetLockedAmount())
					}
				}
			}
		}
		w.Close()
	}
}

func TestStakingOpRefusals(t *testing.T) {
	w, err := core.OpenWallet(testNet(t, false), []byte(phrases[0]))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	for _, op := range stakeOps {
		for name, c := range map[string]struct {
			n      int
			amount int64
			code   core.Code
		}{
			"account 0":       {0, 5, core.CodeStakeAccountRange},
			"account 256":     {256, 5, core.CodeStakeAccountRange},
			"negative id":     {-1, 5, core.CodeStakeAccountRange},
			"zero amount":     {1, 0, core.CodeAmountRange},
			"negative amount": {1, -5, core.CodeAmountRange},
			"2^62":            {1, 1 << 62, core.CodeAmountRange},
		} {
			if _, err := op.build(w, c.n, c.amount, 10, 5, 1, 1); codeOf(err) != c.code {
				t.Errorf("%s, %s: %v, want %s", op.name, name, err, c.code)
			}
		}
		if _, err := op.build(w, 1, 5, 0, 5, 1, 1); codeOf(err) != core.CodeGasPriceRange {
			t.Errorf("%s at price 0: %v", op.name, err)
		}
	}
}

func TestDelegatedAddress(t *testing.T) {
	for _, n := range []int{1, 255, 257, 511} {
		if core.DelegatedAddress(n) != addr20(common.GetDelegatedAccountAddress(int16(n))) {
			t.Fatalf("delegated address of %d", n)
		}
	}
}
