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

// RF-1 (protocol 3F-4): a staking, lock or reward transaction naming a
// multisig transaction is invalid - the block check refuses it
// (ApprovalShapeRefusal), admission refuses it uncharged, the producer
// filter evicts a pooled one - whatever it names: a settled transaction (only
// in the archive), a pending one, or a hash sharing only the pool's 8-byte
// key with another account's pending one. The same unstake, lock and
// withdrawal naming nothing, and an ordinary approval, still pass all three.
// Before, the block check accepted the unstake and the withdrawal (RF-1b had
// only kept them out of the pool), and settlement read the named group: a
// settled transaction settled again, a prefix removed another group.
func TestStakingTransactionNamingMultiSigIsInvalid(t *testing.T) {
	for _, shape := range []struct {
		name string
		to   int16
		lock bool
	}{{"unstake", 7, false}, {"reward withdrawal", 256 + 7, false}, {"lock", 7, true}} {
		for _, target := range []string{"nothing", "a settled transaction", "a pending transaction", "a hash sharing its pool key"} {
			t.Run(shape.name+" naming "+target, func(t *testing.T) {
				ch := rf1bChain(t)
				account.SetStakingEntryForTest(7, account.StakingEntry{Staker: ch.X.Addr.ByteValue, Stake: common.MinStakingUser, Rewards: common.MinStakingUser})
				named := common.Hash{}
				if target != "nothing" {
					named = rf1NamedTarget(t, ch, target)
				}
				var tx transactionsDefinition.Transaction
				if shape.lock {
					acc := account.GetAccount(ch.X.Addr.ByteValue, 0)
					acc.Balance = 2 * common.MinStakingUser
					account.SetAccountForTest(acc)
					tx = ch.Tx(t, ch.X.Addr, nil)
					tx.TxData.Amount = common.MinStakingUser
					tx.TxData.DelegatedAccountForLocking = common.GetDelegatedAccountAddress(shape.to)
					tx.TxData.LockedAmount = common.MinStakingUser
					tx.TxData.ReleasePerBlock = (common.MinStakingUser + common.MaxLockBlocks - 1) / common.MaxLockBlocks
				} else {
					tx = ch.Tx(t, common.GetDelegatedAccountAddress(shape.to), nil)
					tx.TxData.Amount = -common.MinStakingUser
				}
				tx.TxParam.MultiSignTx = named
				ch.X.SignTx(t, &tx)
				invalid := target != "nothing"

				if invalid {
					// Gossip: refused, its source not charged.
					saved, charged := penalizeSource, 0
					penalizeSource = func([4]byte) { charged++ }
					m, _ := GenerateTransactionMsg([]transactionsDefinition.Transaction{tx}, []byte("tx"), tcpip.TransactionTopic)
					OnMessage([4]byte{203, 0, 113, 91}, m.GetBytes())
					penalizeSource = saved
					if charged != 0 || transactionsPool.PoolsTx.HasTransaction(tx.Hash.GetBytes()) {
						t.Errorf("gossip: source charged %d times, pooled %v; want refused uncharged", charged, transactionsPool.PoolsTx.HasTransaction(tx.Hash.GetBytes()))
					}
				}
				got := admitToPool(tx, func() bool { return true })
				if invalid && got != refusedHeld {
					t.Errorf("admission answered %v, want the refusal %v", got, refusedHeld)
				}
				if !invalid && got != admitted {
					t.Errorf("admission answered %v, want admitted", got)
				}
				transactionsPool.PoolsTx.AddTransaction(tx, tx.Hash)
				if !transactionsPool.PoolsTx.HasTransaction(tx.Hash.GetBytes()) {
					t.Fatal("setup: the transaction is not pooled")
				}
				kept := blocks.FilterUnbuildableTransactions([]transactionsDefinition.Transaction{tx}, ch.Tip.GetHeader().Height+1)
				if invalid && (len(kept) != 0 || transactionsPool.PoolsTx.HasTransaction(tx.Hash.GetBytes())) {
					t.Errorf("the producer filter kept %d and left it pooled: %v; want it evicted", len(kept), transactionsPool.PoolsTx.HasTransaction(tx.Hash.GetBytes()))
				}
				if !invalid && len(kept) != 1 {
					t.Errorf("the producer filter kept %d, want 1", len(kept))
				}
				bl := ch.Seal(t, ch.Tip, tx)
				_, _, err := blocks.CheckBlockTransfers(bl, ch.Tip, nil, true, blocks.NoAttestationSettlement(ch.Tip))
				if invalid && err == nil {
					t.Error("the block check accepted it")
				}
				if !invalid && err != nil {
					t.Errorf("the block check refused it: %v", err)
				}
			})
		}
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

// rf1NamedTarget is the hash a test transaction names: the transfer of a
// multisig account (1 of 1, signed by X) that settled - only the archive
// holds it -, one that is pending in the multisig pool, or a hash sharing
// only the pool's 8-byte key with a pending one.
func rf1NamedTarget(t *testing.T, ch *wiredchain.Chain, target string) common.Hash {
	t.Helper()
	owner := admitAddr(0x60)
	account.SetAccountForTest(account.Account{Address: owner.ByteValue, Balance: 1_000_000_000_000, MultiSignNumber: 1, MultiSignAddresses: [][common.AddressLength]byte{ch.X.Addr.ByteValue}})
	main := m1Transfer(owner, 5, 77)
	if err := main.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	withFreshMultiSigPool(t)
	switch target {
	case "a settled transaction":
		if err := main.StoreToDBPoolTx(common.TransactionDBPrefix[:]); err != nil {
			t.Fatal(err)
		}
		return main.Hash
	case "a pending transaction":
		if !transactionsPool.AddMultiSignTransaction(main) {
			t.Fatal("could not pool the multisig transaction")
		}
		return main.Hash
	}
	if !transactionsPool.AddMultiSignTransaction(main) {
		t.Fatal("could not pool the multisig transaction")
	}
	named := main.Hash
	for i := 8; i < common.HashLength; i++ {
		named[i] ^= 0xFF
	}
	return named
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
