package services

import (
	"bytes"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/stretchr/testify/require"
)

// R3-WEB-02: the node-local escrow record (account.EscrowCredit, NV 0x41)
// follows the node's state through the start-up rewind, the fork rewind and
// the kept suffix's re-application.

// escrowCreditRun is a wired chain whose sender X is an escrow account
// (delay 1, from P), X's transfer included at P+1 and credited at P+2, both
// live; it returns the chain as it stood at P (its tip and RANDAO seed, to
// seal another branch on P), P, the transfer's hash and its record after
// P+2.
func escrowCreditRun(t *testing.T) (*wiredchain.Chain, int64, [32]byte, account.EscrowCredit) {
	t.Helper()
	logger.InitLogger()
	t.Cleanup(logger.CloseLogger)
	withTempDB(t)
	savedHeight, savedSyncing := common.GetHeight(), common.IsSyncing.Load()
	t.Cleanup(func() {
		common.SetHeight(savedHeight)
		common.IsSyncing.Store(savedSyncing)
	})
	c := wiredchain.New(t)
	func() {
		defer account.TakeWriterForTest()()
		acc := account.GetAccount(c.X.Addr.ByteValue, 0)
		acc.TransactionDelay = 1
		account.SetAccountForTest(acc)
	}()
	p := c.Next(t).GetHeader().Height
	atP := *c
	hash, want := escrowTransferThrough(t, c, 1_000)
	return &atP, p, hash, want
}

// escrowTransferThrough: a transfer of X (nonce n) included in the next
// block and credited in the one after, both applied live; its hash and
// record.
func escrowTransferThrough(t *testing.T, c *wiredchain.Chain, n int64) ([32]byte, account.EscrowCredit) {
	t.Helper()
	p := c.Tip.GetHeader().Height
	held := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: c.X.Addr, SendingTime: 1, Nonce: n},
		TxData:  transactionsDefinition.TxData{Recipient: common.Address{ByteValue: [common.AddressLength]byte{19: 0xD9}}, Amount: 7_000},
		Height:  p, GasPrice: 1, GasUsage: 100000,
	}
	require.NoError(t, transactionsDefinition.ApplyHoldFee(&held, common.HoldFee(1)))
	c.X.SignTx(t, &held)
	bI := c.Next(t, held)
	bS := c.Next(t)
	want := account.EscrowCredit{Included: p + 1, IncludedTime: bI.GetBlockTimeStamp(), Settled: p + 2, SettledTime: bS.GetBlockTimeStamp()}
	requireEscrowCredit(t, [32]byte(held.Hash), want, true, "after its credit")
	return [32]byte(held.Hash), want
}

// requireEscrowCredit: the record, live and as of the last persist point.
func requireEscrowCredit(t *testing.T, hash [32]byte, want account.EscrowCredit, found bool, ctx string) {
	t.Helper()
	got, ok, err := blocks.PersistedEscrowCredit(hash)
	require.NoError(t, err, ctx)
	require.Equal(t, found, ok, ctx)
	require.Equal(t, want, got, ctx)
	live, ok := account.GetEscrowCredit(hash)
	require.Equal(t, found, ok, ctx)
	require.Equal(t, want, live, ctx)
}

// A state persisted above the stored tip (block P+2 gone): start-up rewinds
// to P+1 and the credit goes with it.
func TestEscrowCreditStartUpRewind(t *testing.T) {
	_, p, hash, want := escrowCreditRun(t)
	require.NoError(t, blocks.RemoveBlockFromDB(p+2))
	require.Equal(t, p+1, restart(t))
	requireEscrowCredit(t, hash, account.EscrowCredit{Included: p + 1, IncludedTime: want.IncludedTime}, true, "after the start-up rewind")
}

// The fork rewind to P removes the record. The branch then applied credits
// another transfer; when the branch stalls, the kept suffix's re-application
// rewinds the branch - its credit goes - and writes the kept blocks' record
// again with the same block times.
func TestEscrowCreditForkRewindAndKeptSuffix(t *testing.T) {
	branch, p, hash, want := escrowCreditRun(t)
	RewindForFork(p, ForkAdoption{Required: p + 3, ForkBlock: bytes.Repeat([]byte{0xF0}, 32), ForkHeight: p + 1})
	t.Cleanup(clearKeptSuffix)
	require.True(t, HasKeptSuffix())
	requireEscrowCredit(t, hash, account.EscrowCredit{}, false, "after the fork rewind")
	branchHash, _ := escrowTransferThrough(t, branch, 2_000)
	require.Equal(t, p+2, common.GetHeight())
	require.True(t, RestoreKeptSuffixIfDue(time.Now().Add(ForkAdoptionWindow+time.Minute)), "the kept blocks were not re-applied")
	requireEscrowCredit(t, branchHash, account.EscrowCredit{}, false, "the branch's credit after the kept suffix")
	requireEscrowCredit(t, hash, want, true, "after the kept suffix")
}
