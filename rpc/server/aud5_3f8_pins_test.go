package serverrpc

import (
	"fmt"
	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestVALSReplyPinned(t *testing.T) {
	t.Cleanup(account.SnapshotStateForTest())
	account.ResetStateForTest()
	first, next := [common.AddressLength]byte{1}, [common.AddressLength]byte{2}
	account.SetStakingEntryForTest(7, account.StakingEntry{Staker: first, Stake: 200_000_000, Operational: true})
	account.SetStakingEntryForTest(7, account.StakingEntry{Staker: next, Stake: 100_000_000})
	account.SetDelegatedForTest(7, func(d *account.Delegated) { d.Operator = first; d.PendingOperator = next; d.PendingSince = 50 })
	var reply []byte
	handleVALS(nil, &reply)
	delegatedAddress := common.GetDelegatedAccountAddress(7)
	want := fmt.Sprintf(`{"totalStaked":3,"validators":[{"id":7,"delegatedAddress":%q,"operatorAddress":"%x","totalStaked":3,"stakerCount":2,"isOperational":true,"pendingOperatorAddress":"%x","pendingOperatorFrom":%d}]}`, delegatedAddress.GetHex(), first, next, 50+common.OperatorChangeDelayBlocks)
	require.JSONEq(t, want, string(reply))
}
