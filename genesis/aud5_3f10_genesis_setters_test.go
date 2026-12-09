package genesis

import (
	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/wallet"
	"testing"
)

func TestGenesisThroughSetters(t *testing.T) {
	w := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	w.SetPassword("genesis-vector")
	w.Iv = wallet.GenerateNewIv()
	if err := w.SetMnemonic([]byte("abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon art")); err != nil {
		t.Fatal(err)
	}
	var err error
	w.Account1, err = wallet.GenerateNewAccountFromSeed(w, w.SigName, true)
	if err != nil {
		t.Fatal(err)
	}
	w.Account2, err = wallet.GenerateNewAccountFromSeed(w, w.SigName2, false)
	if err != nil {
		t.Fatal(err)
	}
	w.SetIdentityFromAccounts()
	_, addr := initPinnedGenesis(t, &w)
	if err := blocks.VerifyStateCommit(0); err != nil {
		t.Fatal(err)
	}
	if e := account.GetStakingEntry(1, addr.ByteValue); len(e.Locks) != 0 {
		t.Fatalf("unlocked allocation has %d lock records", len(e.Locks))
	}
}
