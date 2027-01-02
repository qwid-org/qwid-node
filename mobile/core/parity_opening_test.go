//go:build !windows

package core_test

import (
	"path/filepath"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/keyactions"
	"github.com/qwid-org/qwid-node/mobile/core"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

// The app sends an activation when the server says the account is not open.
// The chain takes one of an open account as a change of its commitments, so a
// wallet that may not know the commitment in force must leave its own out:
// the account then keeps the one it has.
func TestActivationOfAnOpenAccountKeepsItsCommitment(t *testing.T) {
	db, err := (&database.BlockchainDB{}).InitPermanent(filepath.Join(t.TempDir(), "blockchain"))
	if err != nil {
		t.Skipf("RocksDB unavailable: %v", err)
	}
	saved, restore := database.MainDB, account.SnapshotStateForTest()
	t.Cleanup(func() {
		db.Close()
		database.MainDB = saved
		restore()
	})
	database.MainDB = db
	c := wiredchain.New(t)
	tag, err := common.ChainTag()
	if err != nil {
		t.Fatal(err)
	}
	net, err := core.NewNetwork(tag[:], int64(common.GetChainID()), common.SigName(), common.SigName2(), false, 100000)
	if err != nil {
		t.Fatal(err)
	}
	w, err := core.OpenWallet(net, []byte(phrases[0]))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	first, err := w.RecoveryCommitment()
	if err != nil {
		t.Fatal(err)
	}

	// An account opened long ago whose commitment is a later one.
	pub, pub2 := w.PublicKeys()
	var id common.Address
	addr := w.Address()
	if err := id.Init(addr[:]); err != nil {
		t.Fatal(err)
	}
	var pk common.PubKey
	if err := pk.Init(common.SigName(), true, pub, id); err != nil {
		t.Fatal(err)
	}
	if err := blocks.RegisterGenesisKey(pk, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
	spare, err := common.KeyID(common.SigName2(), pub2)
	if err != nil {
		t.Fatal(err)
	}
	later := [20]byte{0xC1}
	// Its coins come from the chain's sender: the supply stays the block's.
	x := account.GetAccount(c.X.Addr.ByteValue, c.Tip.GetHeader().Height)
	x.Balance -= 1_000_000_000
	account.SetAccountForTest(x)
	account.SetAccountForTest(account.Account{Address: addr, Balance: 1_000_000_000,
		SpareCommit: spare.ByteValue, RecoveryCommit: later})

	next := func(tx *core.Tx, err error) account.Account {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		n, rest, err := (&transactionsDefinition.Transaction{}).GetFromBytes(tx.Bytes)
		if err != nil || len(rest) != 0 {
			t.Fatal(err, len(rest))
		}
		c.Next(t, n)
		return account.GetAccount(addr, c.Tip.GetHeader().Height)
	}
	h, now := c.Tip.GetHeader().Height, common.GetCurrentTimeStampInSecond()

	got := next(w.OpeningWithoutRecovery(10, h, now, 1))
	if got.EffectiveRecoveryCommit(c.Tip.GetHeader().Height+common.RecoveryCommitMaturityBlocks) != later {
		t.Fatalf("the account's commitment changed: %+v", got)
	}
	got = next(w.Opening(10, h, now, 2))
	if got.EffectiveRecoveryCommit(c.Tip.GetHeader().Height+common.RecoveryCommitMaturityBlocks) != first {
		t.Fatalf("the chain no longer takes the wallet's own commitment - is OpeningWithoutRecovery still needed? %+v", got)
	}

	// It keeps only the commitment in force: one still waiting is dropped,
	// so the app signs no activation once it has seen the account open.
	got = next(w.OpeningWithoutRecovery(10, h, now, 3))
	if got.EffectiveRecoveryCommit(c.Tip.GetHeader().Height+common.RecoveryCommitMaturityBlocks) != later {
		t.Fatalf("a waiting commitment: %+v", got)
	}
}

func TestOpeningWithoutRecoveryParity(t *testing.T) {
	common.SetChainTagForTest(t, testTag)
	nw := nodeWallet(t, phrases[1])
	for _, primaryPaused := range []bool{false, true} {
		w, err := core.OpenWallet(testNet(t, primaryPaused), []byte(phrases[1]))
		if err != nil {
			t.Fatal(err)
		}
		defer w.Close()
		// The node leaves the commitment out for an account with a policy.
		a, err := keyactions.AccountOpening(nw, wallet.RegisteredKeys{}, true, primaryPaused, !primaryPaused)
		if err != nil {
			t.Fatal(err)
		}
		a.GasPrice = 25
		want, err := keyactions.Build(nw, a, wallet.RegisteredKeys{}, 4600, account.Account{Address: nw.MainAddress.ByteValue}.ReplyBytes())
		if err != nil {
			t.Fatal(err)
		}
		got, err := w.OpeningWithoutRecovery(25, 4600, want.TxParam.SendingTime, want.TxParam.Nonce)
		if err != nil {
			t.Fatal(err)
		}
		p1, p2 := w.PublicKeys()
		pub := p1
		if primaryPaused {
			pub = p2
		}
		sameButSignature(t, got, want, pub, primaryPaused)
		full, err := w.Opening(25, 4600, 1, 1)
		if err != nil || full.Fee-got.Fee != 20*100*25 || len(want.TxData.OptData) != 20 {
			t.Fatal("the fee differs by the commitment's 20 bytes", err, full.Fee, got.Fee)
		}
	}
}
