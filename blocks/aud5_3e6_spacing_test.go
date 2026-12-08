package blocks

import (
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/stretchr/testify/require"
)

// Stage 3E section 7: a replacement of the spare is refused within
// SchemeChangeSpacingBlocks after the previous scheme change of any slot
// (the PC record, as of the parent); nothing else is spaced.

// spacingFixture: two delegated accounts whose operators hold primary keys
// vouched by the primary (a slot-2 break voids none), so a spare
// replacement passes every quorum; returns the producer.
func spacingFixture(t *testing.T) common.Address {
	t.Helper()
	primaryOnlyStageBKey(t) // fresh registry
	saved := account.StakingAccounts
	t.Cleanup(func() { account.StakingAccounts = saved })
	for i := range account.StakingAccounts {
		account.StakingAccounts[i] = account.StakingAccountsType{AllStakingAccounts: map[[20]byte]account.StakingAccount{}}
	}
	min := common.MinStakingForNode
	small, big := keyedValidator(t, 1, pubkeys.Slot1), keyedValidator(t, 2, pubkeys.Slot1)
	for id, s := range map[int]struct {
		op     common.Address
		amount int64
	}{1: {small, min}, 2: {big, 3 * min}} {
		var a [20]byte
		copy(a[:], s.op.GetBytes())
		account.StakingAccounts[id].AllStakingAccounts[a] = account.StakingAccount{
			StakedBalance: s.amount, Address: a, OperationalAccount: true, OperationalSince: int64(id)}
		account.RecordOperatorCandidate(id, 0)
	}
	return small
}

// spareReplacementAt is a voted spare replacement at height h on a parent
// with the primary live: the block, its parent and the producer's verdict.
func spareReplacementAt(t *testing.T, h int64, op common.Address) (pre, bind, prod error) {
	t.Helper()
	primary, spare := liveCfg(t)
	want := replacementSpare(t)
	parent := blockWithEnc(h-1, primary, spare)
	blk := blockWithEnc(h, primary, want)
	blk.BaseBlock.BaseHeader.OperatorAccount = op
	signer := freshPrimaryKey(t)
	for _, id := range []uint8{1, 2} {
		n := nonceTxWithVotes(id, h-1, nil, want)
		n.TxParam = transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: testAddress(0x40 + id), SendingTime: 1}
		signer.signNonce(t, n)
		blk.BaseBlock.OracleProofs = append(blk.BaseBlock.OracleProofs, n.GetBytes())
	}
	if err := GuardLocalFault(func() { _, pre = checkEncryptionSlotChanges(blk, parent) }); err != nil {
		pre = err
	}
	if err := GuardLocalFault(func() { bind = VerifyEncryptionVotes(blk, parent) }); err != nil {
		bind = err
	}
	prod = EncryptionChangeRefusal(blk.BaseBlock.OracleProofs, parent, want, false, h, op)
	return pre, bind, prod
}

func clearSchemeChanges(t *testing.T) {
	t.Helper()
	require.NoError(t, database.MainDB.Delete(common.SchemeChangesDBPrefix[:]))
}

// TestSpareReplacementSpacing (parity): for a previous change of each kind
// at c, a spare replacement at c+M-1 is refused by precheck, binding and
// producer alike and accepted by all three at c+M; a primary pause, a
// primary replacement and an un-pause right after any change are never
// spaced; without an earlier change nothing is spaced.
func TestSpareReplacementSpacing(t *testing.T) {
	logger.InitLogger()
	op := spacingFixture(t)
	M := common.SchemeChangeSpacingBlocks
	require.Equal(t, common.RecoveryCommitMaturityBlocks, M)

	// No earlier change: never spaced.
	pre, bind, prod := spareReplacementAt(t, 200, op)
	require.NoError(t, pre, "precheck without an earlier change")
	require.NoError(t, bind, "binding without an earlier change")
	require.NoError(t, prod, "producer without an earlier change")

	const c = int64(1000)
	for _, kind := range []byte{pubkeys.SchemeChangePausePrimary, pubkeys.SchemeChangeReplacePrimary,
		pubkeys.SchemeChangeUnpausePrimary, pubkeys.SchemeChangeReplaceSpare} {
		clearSchemeChanges(t)
		require.NoError(t, pubkeys.RecordSchemeChange(c, kind))

		pre, bind, prod := spareReplacementAt(t, c+M-1, op)
		for site, err := range map[string]error{"precheck": pre, "binding": bind, "producer": prod} {
			require.ErrorIs(t, err, ErrSpareReplacementSpaced, "kind %d at %d, replacement at c+M-1: %s", kind, c, site)
		}
		pre, bind, prod = spareReplacementAt(t, c+M, op)
		require.NoError(t, pre, "kind %d: precheck at c+M", kind)
		require.NoError(t, bind, "kind %d: binding at c+M", kind)
		require.NoError(t, prod, "kind %d: producer at c+M", kind)

		// The other changes, one block after c: never spaced.
		primary, spare := liveCfg(t)
		paused := encCfg(t, common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength(), true)
		for _, ch := range []struct {
			name           string
			parent, change []byte
		}{
			{"pause of the live primary", primary, paused},
			{"replacement of the paused primary", paused, schemeCfg(t, "MAYO-3", true)},
			{"un-pause of the primary", paused, primary},
		} {
			parent := blockWithEnc(c, ch.parent, spare)
			changed, err := checkEncryptionSlotChanges(blockWithEnc(c+1, ch.change, spare), parent)
			require.NoError(t, err, "kind %d: %s at c+1", kind, ch.name)
			require.True(t, changed[0], "kind %d: %s at c+1 is no change", kind, ch.name)
			require.False(t, errors.Is(EncryptionChangeRefusal(nil, parent, ch.change, true, c+1, op), ErrSpareReplacementSpaced),
				"kind %d: the producer spaces a %s", kind, ch.name)
		}
	}
	// A change ABOVE the parent (a record of the block itself or later) does
	// not count: as of the parent.
	clearSchemeChanges(t)
	require.NoError(t, pubkeys.RecordSchemeChange(c, pubkeys.SchemeChangeUnpausePrimary))
	pre, _, _ = spareReplacementAt(t, c, op)
	require.NoError(t, pre, "a change recorded at the block's own height spaced it")
	clearSchemeChanges(t)
}

// TestSchemeStatesKeepALegalChange (no deadlock): right after a change of
// any kind, the chain can always make a legal change at once (pause a live
// primary; un-pause or replace a paused one), and a spare replacement
// becomes legal by waiting M blocks.
func TestSchemeStatesKeepALegalChange(t *testing.T) {
	logger.InitLogger()
	withTempRegistry(t)
	primary, spare := liveCfg(t)
	paused := encCfg(t, common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength(), true)
	M := common.SchemeChangeSpacingBlocks
	const c = int64(500)
	for _, kind := range []byte{1, 2, 3, 4} {
		clearSchemeChanges(t)
		require.NoError(t, pubkeys.RecordSchemeChange(c, kind))
		live := blockWithEnc(c, primary, spare)
		pausedParent := blockWithEnc(c, paused, spare)
		for name, ok := range map[string]bool{
			"pause (primary live)":       shapeOK(t, paused, live, true, c+1),
			"un-pause (primary paused)":  shapeOK(t, primary, pausedParent, true, c+1),
			"replace (primary paused)":   shapeOK(t, schemeCfg(t, "MAYO-3", true), pausedParent, true, c+1),
			"spare replacement after M":  shapeOK(t, replacementSpare(t), blockWithEnc(c+M-1, primary, spare), false, c+M),
			"spare replacement before M": !shapeOK(t, replacementSpare(t), blockWithEnc(c+M-2, primary, spare), false, c+M-1),
		} {
			require.True(t, ok, "kind %d: %s", kind, name)
		}
	}
	clearSchemeChanges(t)
}

func shapeOK(t *testing.T, want []byte, parent Block, primary bool, h int64) bool {
	t.Helper()
	changed, err := checkEncryptionChangeShape(want, parent, primary, h)
	return err == nil && changed
}

// TestSchemeChangeRecordedByMaintenance (E7): applyRecoveryMaintenance
// writes one PC entry of the block's kind of change, and none for a block
// that changes nothing.
func TestSchemeChangeRecordedByMaintenance(t *testing.T) {
	logger.InitLogger()
	withTempRegistry(t)
	primary, spare := liveCfg(t)
	paused := encCfg(t, common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength(), true)
	for _, c := range []struct {
		h            int64
		parent, next [2][]byte
		kind         byte
	}{
		{10, [2][]byte{primary, spare}, [2][]byte{primary, spare}, 0},
		{11, [2][]byte{primary, spare}, [2][]byte{paused, spare}, pubkeys.SchemeChangePausePrimary},
		{12, [2][]byte{paused, spare}, [2][]byte{schemeCfg(t, "MAYO-3", true), spare}, pubkeys.SchemeChangeReplacePrimary},
		{13, [2][]byte{paused, spare}, [2][]byte{primary, spare}, pubkeys.SchemeChangeUnpausePrimary},
		{14, [2][]byte{primary, spare}, [2][]byte{primary, replacementSpare(t)}, pubkeys.SchemeChangeReplaceSpare},
	} {
		applyRecoveryMaintenance(blockWithEnc(c.h, c.next[0], c.next[1]), blockWithEnc(c.h-1, c.parent[0], c.parent[1]))
		last, err := pubkeys.LastSchemeChangeAsOf(pubkeys.NoHeightLimit)
		require.NoError(t, err)
		if c.kind == 0 {
			require.Zero(t, last, "a block without a change recorded one")
			continue
		}
		require.Equal(t, c.h, last, "kind %d", c.kind)
		rec, err := database.MainDB.Get(common.SchemeChangesDBPrefix[:])
		require.NoError(t, err)
		require.Equal(t, c.kind, rec[len(rec)-1], "the kind recorded at %d", c.h)
	}
}

// TestPCRecordTrimmedLikePB (Review Focus 5): a rewind
// (trimSchemeRecordsAbove, through UnregisterPubKeysAboveHeight) and the
// start-up sweep (UnregisterPubKeysAboveStart) cut the PC entries above the
// target as they cut PB and PS, and keep those at or below it.
func TestPCRecordTrimmedLikePB(t *testing.T) {
	logger.InitLogger()
	withTempRegistry(t)
	for _, h := range []int64{10, 20, 30} {
		require.NoError(t, pubkeys.RecordSchemeBreak(h, pubkeys.Slot1))
		require.NoError(t, pubkeys.RecordRetiredScheme(h, "S"))
		require.NoError(t, pubkeys.RecordSchemeChange(h, pubkeys.SchemeChangeReplaceSpare))
	}
	requireTop := func(what string, want int64) {
		t.Helper()
		c, err := pubkeys.LastSchemeChangeAsOf(pubkeys.NoHeightLimit)
		require.NoError(t, err)
		require.Equal(t, want, c, "%s: PC", what)
		pb, err := database.MainDB.Get(common.SchemeBreaksDBPrefix[:])
		require.NoError(t, err)
		require.Equal(t, int(want/10)*9, len(pb), "%s: PB", what)
		retired, err := pubkeys.RetiredSchemeNamesAsOf(pubkeys.NoHeightLimit)
		require.NoError(t, err)
		require.Len(t, retired, int(want/10), "%s: PS", what)
	}
	requireTop("before", 30)
	require.NoError(t, UnregisterPubKeysAboveHeight(20, 30))
	requireTop("after the rewind to 20", 20)
	require.NoError(t, UnregisterPubKeysAboveStart(10))
	requireTop("after the start-up sweep from 10", 10)

	// A PC read fault stops the trim before anything is written.
	require.NoError(t, pubkeys.RecordSchemeChange(40, pubkeys.SchemeChangeReplaceSpare))
	require.NoError(t, pubkeys.RecordSchemeBreak(40, pubkeys.Slot2))
	stop := failReadsFor(t, common.SchemeChangesDBPrefix)
	err := trimSchemeRecordsAbove(10)
	stop()
	require.ErrorIs(t, err, pubkeys.ErrRegistryRead)
	pb, err := database.MainDB.Get(common.SchemeBreaksDBPrefix[:])
	require.NoError(t, err)
	require.Len(t, pb, 18, "PB was cut although PC could not be read")
}

// TestPCReadFaultIsLocalAtTheVoteSites: a spare replacement whose PC record
// cannot be read is a local fault at the precheck, the binding check and
// the producer - never a verdict; a primary change does not read PC.
func TestPCReadFaultIsLocalAtTheVoteSites(t *testing.T) {
	logger.InitLogger()
	op := spacingFixture(t)
	stop := failReadsFor(t, common.SchemeChangesDBPrefix)
	pre, bind, prod := spareReplacementAt(t, 200, op)
	for site, err := range map[string]error{"precheck": pre, "binding": bind, "producer": prod} {
		require.ErrorIs(t, err, ErrLocalStorage, site)
	}
	primary, spare := liveCfg(t)
	paused := encCfg(t, common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength(), true)
	_, err := checkEncryptionSlotChanges(blockWithEnc(201, paused, spare), blockWithEnc(200, primary, spare))
	require.NoError(t, err, "a pause read the PC record")
	stop()
}

// TestPCReadFaultIsLocalInCheckBaseBlock: through CheckBaseBlock a real
// spare-replacement block under a PC read fault is ErrLocalStorage, and
// without the fault it passes.
func TestPCReadFaultIsLocalInCheckBaseBlock(t *testing.T) {
	c := newFaultChain(t)
	h := c.parent.GetHeader().Height
	want := replacementSpare(t)
	vote := *nonceTxFor(1, h+1, 0, 0)
	copy(vote.TxData.OptData[8:8+common.HashLength], c.parent.BlockHash.GetBytes())
	vote.TxParam = transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: c.op.addr, SendingTime: 1}
	vote.TxData.OptData = append(vote.TxData.OptData, common.BytesToLenAndBytes(nil)...)
	vote.TxData.OptData = append(vote.TxData.OptData, common.BytesToLenAndBytes(want)...)
	signSecond(t, c.op, *c.op.spare, &vote)
	bl := realBlock(t, c.op, h+1, c.parent, nil, seedOf(1))
	bl.BaseBlock.BaseHeader.Encryption2 = want
	bl.BaseBlock.OracleProofs = [][]byte{vote.GetBytes()}
	resealBy(t, c.op, &bl)

	stop := failReadsFor(t, common.SchemeChangesDBPrefix)
	_, err := CheckBaseBlock(bl, c.parent, true)
	stop()
	require.ErrorIs(t, err, ErrLocalStorage)

	tree, err := CheckBaseBlock(bl, c.parent, true)
	require.NoError(t, err, "the spare-replacement block without the fault")
	tree.Destroy()
}
