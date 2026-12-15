package transactionServices

import (
	"fmt"
	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/internal/testkeys"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"testing"
)

func TestSenderRuleAgreesAcrossCheckAdmissionFilter(t *testing.T) {
	for _, stored := range []bool{false, true} {
		for _, entry := range []bool{false, true} {
			for _, kind := range []string{"transfer", "unstake", "withdraw", "other"} {
				if stored && kind != "transfer" && (!entry || kind == "other") {
					continue
				}
				t.Run(fmt.Sprintf("%t/%t/%s", stored, entry, kind), func(t *testing.T) {
					oldHeight := common.GetHeight()
					t.Cleanup(func() { common.SetHeight(oldHeight) })
					t.Cleanup(account.SnapshotStateForTest())
					withAdmissionState(t, nil)
					c := wiredchain.NewSeeded(t)
					var sig oqs.Signature
					if err := sig.Init(common.SigName2(), nil); err != nil {
						t.Fatal(err)
					}
					defer sig.Clean()
					pub, err := sig.GenerateKeyPair()
					if err != nil {
						t.Fatal(err)
					}
					var pk common.PubKey
					if err := testkeys.Init(&pk, pub, c.X.Addr); err != nil {
						t.Fatal(err)
					}
					pk.Primary = false
					pk.MainAddress = c.X.Addr
					pk.Address, err = testkeys.ID(pub, false)
					if err != nil {
						t.Fatal(err)
					}
					if err := blocks.StorePubKey(pk); err != nil {
						t.Fatal(err)
					}
					if err := blocks.StorePubKeyInPatriciaTrie(pk, common.SigName(), common.SigName2()); err != nil {
						t.Fatal(err)
					}

					a := account.Account{Address: c.X.Addr.ByteValue}
					if stored {
						a.Balance = 1_000_000_000
					}
					account.SetAccountForTest(a)
					if entry {
						account.SetStakingEntryForTest(7, account.StakingEntry{Staker: a.Address, Stake: common.MinStakingUser, Rewards: common.MinStakingUser})
					}
					to := admitAddr(41)
					amount := int64(0)
					switch kind {
					case "unstake":
						to = common.GetDelegatedAccountAddress(7)
						amount = -common.MinStakingUser
					case "withdraw":
						to = common.GetDelegatedAccountAddress(263)
						amount = -common.MinStakingUser
					case "other":
						to = common.GetDelegatedAccountAddress(264)
						amount = -common.MinStakingUser
					}
					tx := c.Tx(t, to, nil)
					tx.TxData.Amount = amount
					c.X.SignTx(t, &tx)
					want := stored || entry && (kind == "unstake" || kind == "withdraw")
					got := admitToPool(tx, func() bool { return true })
					kept := blocks.FilterUnbuildableTransactions([]transactionsDefinition.Transaction{tx}, c.Tip.GetHeader().Height+1)
					bl := c.Seal(t, c.Tip, tx)
					_, _, err = blocks.CheckBlockTransfers(bl, c.Tip, nil, true, blocks.NoAttestationSettlement(c.Tip))
					if (got == admitted) != want || (len(kept) == 1) != want || (err == nil) != want {
						t.Fatalf("expected %v, admission %v, candidate %d, check %v", want, got, len(kept), err)
					}
				})
			}
		}
	}
}
