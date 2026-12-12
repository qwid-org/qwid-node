package transactionServices

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// RF-1b: the pool and the producer refuse a staking or reward transaction
// that names a multisig transaction - admission refuses it uncharged, the
// producer filter evicts a pooled one. The same unstake and withdrawal
// without it, and an ordinary approval, still pass both. The block check is
// unchanged.
func TestPoolAndProducerRefuseStakingTransactionNamingMultiSig(t *testing.T) {
	for _, c := range []struct {
		name  string
		to    int16
		named bool
	}{
		{"unstake", 7, false},
		{"unstake naming a multisig transaction", 7, true},
		{"reward withdrawal", 256 + 7, false},
		{"reward withdrawal naming a multisig transaction", 256 + 7, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			ch := rf1bChain(t)
			account.SetStakingEntryForTest(7, account.StakingEntry{Staker: ch.X.Addr.ByteValue, Stake: common.MinStakingUser, Rewards: common.MinStakingUser})
			tx := ch.Tx(t, common.GetDelegatedAccountAddress(c.to), nil)
			tx.TxData.Amount = -common.MinStakingUser
			if c.named {
				tx.TxParam.MultiSignTx = common.Hash{0x5A, 0x17}
			}
			ch.X.SignTx(t, &tx)

			if c.named {
				// Gossip: refused, its source not charged.
				saved, charged := penalizeSource, 0
				penalizeSource = func([4]byte) { charged++ }
				m, _ := GenerateTransactionMsg([]transactionsDefinition.Transaction{tx}, []byte("tx"), tcpip.TransactionTopic)
				OnMessage([4]byte{203, 0, 113, 91}, m.GetBytes())
				penalizeSource = saved
				if charged != 0 || transactionsPool.PoolsTx.HasTransaction(tx.Hash.GetBytes()) {
					t.Fatalf("gossip: source charged %d times, pooled %v; want refused uncharged", charged, transactionsPool.PoolsTx.HasTransaction(tx.Hash.GetBytes()))
				}
			}
			got := admitToPool(tx, func() bool { return true })
			if c.named && got != refusedState {
				t.Fatalf("admission answered %v, want the refusal %v", got, refusedState)
			}
			if !c.named && got != admitted {
				t.Fatalf("admission answered %v, want admitted", got)
			}
			transactionsPool.PoolsTx.AddTransaction(tx, tx.Hash)
			if !transactionsPool.PoolsTx.HasTransaction(tx.Hash.GetBytes()) {
				t.Fatal("setup: the transaction is not pooled")
			}
			kept := blocks.FilterUnbuildableTransactions([]transactionsDefinition.Transaction{tx}, ch.Tip.GetHeader().Height+1)
			if c.named && (len(kept) != 0 || transactionsPool.PoolsTx.HasTransaction(tx.Hash.GetBytes())) {
				t.Fatalf("the producer filter kept %d and left it pooled: %v; want it evicted", len(kept), transactionsPool.PoolsTx.HasTransaction(tx.Hash.GetBytes()))
			}
			if !c.named && len(kept) != 1 {
				t.Fatalf("the producer filter kept %d, want 1", len(kept))
			}
			bl := ch.Seal(t, ch.Tip, tx)
			if _, _, err := blocks.CheckBlockTransfers(bl, ch.Tip, nil, true, blocks.NoAttestationSettlement(ch.Tip)); err != nil {
				t.Fatalf("the block check changed: %v", err)
			}
		})
	}

	t.Run("ordinary approval", func(t *testing.T) {
		ch := rf1bChain(t)
		owner, recipient := admitAddr(0x60), admitAddr(0x74)
		account.SetAccountForTest(account.Account{Address: owner.ByteValue, Balance: 1_000_000_000_000, MultiSignNumber: 1, MultiSignAddresses: [][common.AddressLength]byte{ch.X.Addr.ByteValue}})
		main := m1Transfer(owner, 5, 77)
		main.TxData.Recipient = recipient
		if err := main.CalcHashAndSet(); err != nil {
			t.Fatal(err)
		}
		withFreshMultiSigPool(t)
		if !transactionsPool.AddMultiSignTransaction(main) {
			t.Fatal("could not pool the multisig transaction")
		}
		approval := ch.Tx(t, recipient, nil)
		approval.TxParam.MultiSignTx = main.Hash
		ch.X.SignTx(t, &approval)

		if got := admitToPool(approval, func() bool { return true }); got != admitted {
			t.Fatalf("admission answered %v, want admitted", got)
		}
		if kept := blocks.FilterUnbuildableTransactions([]transactionsDefinition.Transaction{approval}, ch.Tip.GetHeader().Height+1); len(kept) != 1 {
			t.Fatalf("the producer filter kept %d, want 1", len(kept))
		}
	})
}

func rf1bChain(t *testing.T) *wiredchain.Chain {
	t.Helper()
	oldHeight := common.GetHeight()
	t.Cleanup(func() { common.SetHeight(oldHeight) })
	t.Cleanup(account.SnapshotStateForTest())
	withAdmissionState(t, nil)
	ch := wiredchain.NewSeeded(t)
	acc := account.GetAccount(ch.X.Addr.ByteValue, 0)
	acc.Balance = 1_000_000_000
	account.SetAccountForTest(acc)
	return ch
}

func withFreshMultiSigPool(t *testing.T) {
	t.Helper()
	saved := transactionsPool.PoolTxMultiSign
	transactionsPool.PoolTxMultiSign = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 2)
	t.Cleanup(func() { transactionsPool.PoolTxMultiSign = saved })
}
