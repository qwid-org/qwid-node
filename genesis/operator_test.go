package genesis

import (
	"encoding/hex"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Stage 2C: the genesis allocation's candidate operates each delegated
// account from height 0, nothing pending; an account with stake but no
// operational staker has none. The operator's self-locked genesis stake
// counts in full.
func TestGenesisOperatorIsTheAllocationsCandidate(t *testing.T) {
	t.Cleanup(account.SnapshotStateForTest())
	account.ResetStateForTest()
	min := common.MinStakingForNode
	op, delegator, lone := [common.AddressLength]byte{1}, [common.AddressLength]byte{2}, [common.AddressLength]byte{3}
	put := func(n int, addr [common.AddressLength]byte, s GenesisStaking) {
		record := genesisStakingAccount(s, addr, addr, 1000, nil)
		account.SetStakingEntryForTest(n, account.StakingEntry{
			Staker: addr, Stake: record.StakedBalance, Operational: record.OperationalAccount, OperationalSince: record.OperationalSince,
			Locks: []account.Lock{{Amount: record.LockedAmount[0], Release: record.ReleasePerBlock[0], Sender: record.LockSender[0].ByteValue}},
		})
	}
	put(1, op, GenesisStaking{Amount: min, OperationalAccount: true, LockedAmount: min, ReleasedPerBlock: account.MinLockRelease(min)})
	put(1, delegator, GenesisStaking{Amount: 5 * min})
	put(2, lone, GenesisStaking{Amount: 5 * min})
	initGenesisOperators()
	if got := account.GetDelegated(1); got.Operator != op || got.PendingSince != 0 {
		t.Fatalf("account 1: operator %x pending since %d, want %x from height 0", got.Operator, got.PendingSince, op)
	}
	if !account.IsTop128StakingNode(1, common.Address{ByteValue: op}, 1) {
		t.Fatal("the genesis operator does not operate block 1")
	}
	var none [common.AddressLength]byte
	if got := account.GetDelegated(2); got.Operator != none || got.PendingSince != 0 {
		t.Fatalf("account 2 without an operational staker: operator %x pending since %d", got.Operator, got.PendingSince)
	}
}

// M-4: through CreateBlockFromGenesis, on a signed config: the operator's
// allocation operates account 1 from height 0 (a delegator's larger stake
// beside it does not delay it at genesis), account 2 with stake but no
// operational staker has none.
func TestCreateBlockFromGenesisSetsOperators(t *testing.T) {
	logger.InitLogger()
	withTempRegistry(t)
	transactionsPool.InitPermanentTrie()
	t.Cleanup(account.SnapshotStateForTest())
	account.ResetStateForTest()

	w := genesisTestWallet(t)
	first, second := hex.EncodeToString(w.Account1.PublicKey.GetBytes()), hex.EncodeToString(w.Account2.PublicKey.GetBytes())
	op := keyPair{first: first, second: second, id: identityOfHex(t, first, second)}
	g := identityConfig(op)
	g.MessageInitialization = common.GetByteInt32(g.MaxMessageSizeBytes)
	delegator, lone := [common.AddressLength]byte{0xD1}, [common.AddressLength]byte{0xD2}
	g.StakedBalances = append(g.StakedBalances,
		GenesisStaking{Account: hex.EncodeToString(delegator[:]), Amount: 50, DelegatedAccount: 1},
		GenesisStaking{Account: hex.EncodeToString(lone[:]), Amount: 50, DelegatedAccount: 2})
	common.ClearChainTagForTest(t)
	if _, err := SignConfig(&g, w); err != nil {
		t.Fatal(err)
	}
	CreateBlockFromGenesis(g)

	var none [common.AddressLength]byte
	if got := account.GetDelegated(1); got.Operator != op.id.ByteValue || got.PendingSince != 0 {
		t.Fatalf("account 1: operator %x pending since %d, want %x from height 0", got.Operator, got.PendingSince, op.id.ByteValue)
	}
	if got := account.GetDelegated(2); got.Operator != none || got.PendingSince != 0 {
		t.Fatalf("account 2: operator %x pending since %d, want none", got.Operator, got.PendingSince)
	}
}
