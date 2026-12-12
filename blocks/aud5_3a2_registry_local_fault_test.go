package blocks

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
	"github.com/stretchr/testify/require"
)

// AUD5-3A-2 (design section 1b): a failed read of the key registry during
// verification or block application is a local fault - the StorageError
// panic, recovered by GuardLocalFault or by block application - never a
// verdict on the block, a transaction or a peer.

// registryFaultPrefixes are the records the registry readers read: PR, PB,
// PS, PM, BK.
var registryFaultPrefixes = [][2]byte{
	common.PubKeyRegistrationHeightDBPrefix, common.SchemeBreaksDBPrefix, common.RetiredSchemesDBPrefix,
	common.PubKeyMarshalDBPrefix, common.PubKeyBytesMerkleTrieDBPrefix,
}

func TestGuardLocalFault(t *testing.T) {
	require.NoError(t, GuardLocalFault(func() {}))

	cause := errors.New("disk gone")
	err := GuardLocalFault(func() { panic(stateDB.StorageError{Err: cause}) })
	require.ErrorIs(t, err, ErrLocalStorage)
	require.ErrorContains(t, err, "disk gone")
	err = GuardLocalFault(func() { panic(&stateDB.StorageError{Err: cause}) })
	require.ErrorIs(t, err, ErrLocalStorage)

	require.PanicsWithValue(t, "x", func() { _ = GuardLocalFault(func() { panic("x") }) })
}

// TestNoTask2Markers: every site Task 1 marked for this task has its final
// handling.
func TestNoTask2Markers(t *testing.T) {
	marker := "AUD5-3A: read error handled in " + "task 2"
	for _, dir := range []string{".", filepath.Join("..", "transactionsDefinition")} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		require.NoError(t, err)
		require.NotEmpty(t, files)
		for _, f := range files {
			b, err := os.ReadFile(f)
			require.NoError(t, err)
			if bytes.Contains(b, []byte(marker)) {
				t.Errorf("%s still carries the marker %q", f, marker)
			}
		}
	}
}

// failReadsFor installs the read fault for prefix until the test ends or
// the returned function runs.
func failReadsFor(t *testing.T, prefixes ...[2]byte) func() {
	t.Helper()
	restore := database.FailReadsForTest(prefixes...)
	done := false
	stop := func() {
		if !done {
			done = true
			restore()
		}
	}
	t.Cleanup(stop)
	return stop
}

// TestRegistryFaultAtEveryBlocksEntryPoint (Review Focus 1): with the
// registry unreadable, every blocks entry point whose contract is "item held
// back, not evicted" returns without a panic, holds the items back and
// evicts nothing.
func TestRegistryFaultAtEveryBlocksEntryPoint(t *testing.T) {
	t.Run("pool filters", func(t *testing.T) {
		logger.InitLogger()
		f := newRecoveryFixture(t)
		if !f.bindFor(t, f.secret, f.newKey.addr, common.RecoveryBindDelayBlocks) {
			t.Fatal("setup: bind not stored")
		}
		reveal := f.reveal(t, f.secret, f.newKey, f.newKey)
		reg := vouch(t, f.owner, secondaryKey(t), false)
		txs := func() []transactionsDefinition.Transaction {
			return []transactionsDefinition.Transaction{reg, reveal}
		}
		freshMainPool(t, reveal, reg)
		h := common.GetHeight()
		requirePooled := func(what string) {
			t.Helper()
			for _, tx := range txs() {
				require.True(t, transactionsPool.PoolsTx.TransactionExists(tx.Hash.GetBytes()),
					"%s evicted %x", what, tx.Hash.GetBytes()[:8])
			}
		}

		for _, p := range registryFaultPrefixes {
			if p == common.RetiredSchemesDBPrefix {
				continue // no reader of these two transactions reads PS
			}
			stop := failReadsFor(t, p)
			require.NotPanics(t, func() {
				require.Empty(t, FilterUnbuildableTransactions(txs(), h+1), "the producer filter kept a transaction it could not judge (%s)", p)
				requirePooled("the producer filter")
				require.Empty(t, AssembleCandidate(txs(), h+1), "the candidate carries a transaction it could not judge (%s)", p)
				requirePooled("AssembleCandidate")
				afterBlockPoolCleanup(h)
				requirePooled("the post-block cleanup")
			}, "a registry fault on %s escaped a blocks entry point", p)
			stop()
		}

		// Control: with the registry readable the filter keeps both, and
		// the cleanup evicts neither - the fault alone held them back.
		require.Len(t, FilterUnbuildableTransactions(txs(), h+1), 2)
		afterBlockPoolCleanup(h)
		requirePooled("the post-block cleanup without a fault")
	})

	t.Run("proofs and attestations", func(t *testing.T) {
		withAttestationsEnabled(t)
		v, parent := ancestryApplyFixture(t)
		proof := ancestryNonce(t, v, 102, parent.BlockHash)
		att := attestationFor(t, v, 5, 102, parent.BlockHash)
		for _, p := range registryFaultPrefixes {
			if p == common.RetiredSchemesDBPrefix {
				continue
			}
			pubkeys.InvalidatePubKeyCache(v.addr.GetBytes())
			stop := failReadsFor(t, p)
			require.NotPanics(t, func() {
				require.Empty(t, AuthorizedOracleProofs([][]byte{proof.GetBytes()}, parent), "fault on %s", p)
				require.Empty(t, AuthorizedAttestations(account.LiveView(102), [][]byte{att}, parent, 102, 1, parent.GetHeader().Encryption1, parent.GetHeader().Encryption2), "fault on %s", p)
			}, "a registry fault on %s escaped the producer's proof filters", p)
			stop()
		}
		require.Len(t, AuthorizedOracleProofs([][]byte{proof.GetBytes()}, parent), 1, "control")
		require.Len(t, AuthorizedAttestations(account.LiveView(102), [][]byte{att}, parent, 102, 1, parent.GetHeader().Encryption1, parent.GetHeader().Encryption2), 1, "control")
	})
}

// ---------------------------------------------------------------- real blocks

// faultChain is a stored chain at base: op (both keys registered at
// genesis) operates delegated account 1, x is a funded sender.
type faultChain struct {
	op, x  stageBKey
	parent Block
}

func newFaultChain(t *testing.T, setup ...func(op, x stageBKey)) *faultChain {
	defer account.TakeWriterForTest()()

	t.Helper()
	logger.InitLogger()
	op := registeredStageBKey(t) // opens the test database
	x := anotherRegisteredKey(t)
	savedTree := transactionsPool.GlobalMerkleTree
	transactionsPool.InitPermanentTrie()
	t.Cleanup(func() { transactionsPool.GlobalMerkleTree = savedTree })
	InitStateDB()
	freshMainPool(t)
	withFreshHeldPools(t)
	initTestAccounts()
	initTestStaking()
	setBalance(x.addr, 1_000_000_000_000)
	if err := account.Stake(op.addr.ByteValue, 1, common.MinStakingForNode, 40, 1, true); err != nil {
		t.Fatal(err)
	}
	applyOperatorChanges(40)
	account.ResetOperatorTriggers()
	for _, f := range setup {
		f(op, x)
	}

	const base = int64(1000)
	totals := account.Totals()
	parent := parentAt(t, base)
	parent.BaseBlock.Supply = totals.Balances + totals.Staked + totals.Rewards
	parent.BaseBlock.BaseHeader.Difficulty = common.MinDifficulty
	parent.BaseBlock.BlockTimeStamp = common.GetCurrentTimeStampInSecond() - 600
	parent.BaseBlock.RandMix = common.GetHashFromBytes([]byte(strings.Repeat("m", 32)))
	parent.BaseBlock.PriceOracleData, parent.BaseBlock.RandOracleData = []byte{}, []byte{}
	var err error
	if parent.BlockHash, err = parent.CalcBlockHash(); err != nil {
		t.Fatal(err)
	}
	storeWithAnchors(t, &parent)
	if err := PersistState(base); err != nil {
		t.Fatal(err)
	}
	return &faultChain{op: op, x: x, parent: parent}
}

// resealBy recomputes bl's body hash, header signature (by k), header hash
// and block hash after its fields changed.
func resealBy(t *testing.T, k stageBKey, bl *Block) {
	t.Helper()
	body, err := bl.BaseBlock.CalcBodyHash()
	if err != nil {
		t.Fatal(err)
	}
	bl.BaseBlock.BaseHeader.BodyHash = body
	digest, err := bl.BaseBlock.BaseHeader.HeaderSigningMessage()
	if err != nil {
		t.Fatal(err)
	}
	sig, err := k.s.Sign(digest)
	if err != nil {
		t.Fatal(err)
	}
	bl.BaseBlock.BaseHeader.Signature, _ = common.GetSignatureFromBytes(append([]byte{0}, sig...), k.addr)
	if bl.BaseBlock.BlockHeaderHash, err = bl.BaseBlock.BaseHeader.CalcHash(); err != nil {
		t.Fatal(err)
	}
	if bl.BlockHash, err = bl.CalcBlockHash(); err != nil {
		t.Fatal(err)
	}
}

// requireLocalFaultAtParent applies bl on the chain's parent with the
// registry fault on: block application answers ErrLocalStorage; after the
// caller's reset (the node's rewind to the parent) the state root is the
// parent's; no transaction of bl is marked bad or ban-counted.
func (c *faultChain) requireLocalFaultAtParent(t *testing.T, bl Block, what string, prefixes ...[2]byte) {
	t.Helper()
	h := c.parent.GetHeader().Height
	before := stateRootNow(t, h)
	tree, err := CheckBaseBlock(bl, c.parent, true)
	require.NoError(t, err, "%s: the base check without the fault", what)
	defer tree.Destroy()
	forgetKeys(c.op, c.x)
	stop := failReadsFor(t, prefixes...)
	applied := bl
	err = CheckBlockAndTransferFunds(&applied, c.parent, tree, true)
	stop()
	require.ErrorIs(t, err, ErrLocalStorage, "%s: block application", what)
	rewindTo(t, h, h)
	require.Equal(t, before, stateRootNow(t, h), "%s: the state after the reset is not the parent's", what)
	for _, hash := range bl.TransactionsHashes {
		require.False(t, transactionsDefinition.CheckFromDBPoolTx(common.BadTransactionDBPrefix[:], hash.GetBytes()),
			"%s: transaction %x marked bad", what, hash.GetBytes()[:8])
		require.Zero(t, transactionsPool.PoolsTx.BanCount(hash.GetBytes()), "%s: transaction %x ban-counted", what, hash.GetBytes()[:8])
	}
}

// forgetKeys drops the identities' keys from the registry's read cache.
func forgetKeys(ks ...stageBKey) {
	for _, k := range ks {
		pubkeys.InvalidatePubKeyCache(k.addr.GetBytes())
		if k.spare != nil {
			pubkeys.InvalidatePubKeyCache(k.spare.addr.GetBytes())
		}
	}
}

// TestBlockOfVoidedKeyIsLocalFaultUnderReadFault: a block whose header is
// signed by a key a break voided, and one signed by a valid key, both end
// as a local fault while the registry cannot be read - nothing judged,
// nothing charged, the state back at the parent. With the registry readable
// the verdicts are today's: the first refused, the second applied.
func TestBlockOfVoidedKeyIsLocalFaultUnderReadFault(t *testing.T) {
	c := newFaultChain(t)
	h := c.parent.GetHeader().Height
	// The operator's second primary key, vouched for by its primary at
	// h-20 and voided by a break of slot 1 at h-10.
	k1 := otherPrimaryKey(t)
	if err := registerPubKey(enclosed(t, k1, c.op.addr, true), h-20, pubkeys.Slot1, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
	if err := pubkeys.RecordSchemeBreak(h-10, pubkeys.Slot1); err != nil {
		t.Fatal(err)
	}
	voided := asIdentity(k1, c.op.addr)
	transfer := signedTx(t, c.x, testAddress(0xD7), 5_000, h, 1)
	voidedBlock := realBlock(t, voided, h+1, c.parent, nil, seedOf(1), transfer)
	validBlock := realBlock(t, c.op, h+1, c.parent, nil, seedOf(1), transfer)

	for _, p := range registryFaultPrefixes {
		if p == common.RetiredSchemesDBPrefix {
			continue // the header check and a transfer read no PS record
		}
		c.requireLocalFaultAtParent(t, voidedBlock, "voided-key block, fault on "+string(p[:]), p)
		c.requireLocalFaultAtParent(t, validBlock, "valid block, fault on "+string(p[:]), p)
	}

	// The verdicts with the registry readable are unchanged.
	_, err := applyRealBlock(t, voidedBlock, c.parent)
	require.Error(t, err, "the block signed by a voided key was applied")
	require.False(t, errors.Is(err, ErrLocalStorage), "the voided-key block is a local fault without one: %v", err)
	rewindTo(t, h, h)
	_, err = applyRealBlock(t, validBlock, c.parent)
	require.NoError(t, err, "the block signed by the valid key was refused")
}

// TestSchemeBreakBlockUnderBreakRecordFaultIsLocalFault: a block that pauses
// the live primary - a scheme break - passes every check and reaches
// applyRecoveryMaintenance, whose RecordSchemeBreak cannot read the PB
// record. Block application ends as a local fault, recovered by
// CheckBlockAndTransferFunds; after the reset the state is the parent's and
// no break was recorded.
func TestSchemeBreakBlockUnderBreakRecordFaultIsLocalFault(t *testing.T) {
	defer account.TakeWriterForTest()()

	c := newFaultChain(t)
	h := c.parent.GetHeader().Height
	paused := encCfg(t, common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength(), true)

	// The operator's nonce for h+1 votes for the pause; its spare signs too
	// (it holds an eligible spare key, so its nonce counts only with both).
	vote := *nonceTxFor(1, h+1, 0, 0)
	copy(vote.TxData.OptData[8:8+common.HashLength], c.parent.BlockHash.GetBytes())
	vote.TxParam = transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: c.op.addr, SendingTime: 1}
	vote.TxData.OptData = append(vote.TxData.OptData, common.BytesToLenAndBytes(paused)...)
	vote.TxData.OptData = append(vote.TxData.OptData, common.BytesToLenAndBytes(nil)...)
	signSecond(t, c.op, *c.op.spare, &vote)

	transfer := signedTx(t, c.x, testAddress(0xD7), 5_000, h, 1)
	pause := realBlock(t, c.op, h+1, c.parent, nil, seedOf(1), transfer)
	pause.BaseBlock.BaseHeader.Encryption1 = paused
	pause.BaseBlock.OracleProofs = [][]byte{vote.GetBytes()}
	resealBy(t, c.op, &pause)
	require.NotZero(t, brokenSlots(pause, c.parent), "setup: the block does not break a slot")

	breaksBefore, err := database.MainDB.Get(common.SchemeBreaksDBPrefix[:])
	if err != nil {
		breaksBefore = nil
	}
	tree, err := CheckBaseBlock(pause, c.parent, true)
	require.NoError(t, err, "setup: the pause block fails its base check")
	defer tree.Destroy()
	before := stateRootNow(t, h)

	t.Run("library refusal leaves the parent and transaction intact", func(t *testing.T) {
		savedCheck, savedFatal := schemeKnownAnswers, knownAnswerFatal
		defer func() { schemeKnownAnswers, knownAnswerFatal = savedCheck, savedFatal }()
		failure := errors.New("test library refusal")
		stopped := false
		schemeKnownAnswers = func(...string) error { return failure }
		knownAnswerFatal = func(error) { stopped = true }
		registry := registrySnapshot(t)
		candidate := pause
		err := CheckBlockAndTransferFunds(&candidate, c.parent, tree, true)
		require.True(t, stopped)
		require.ErrorIs(t, err, ErrNothingApplied)
		require.ErrorIs(t, err, ErrLocalStorage)
		require.Equal(t, before, stateRootNow(t, h))
		require.Equal(t, registry, registrySnapshot(t))
		for _, p := range [][2]byte{common.TransactionDBPrefix, common.IncludedTxDBPrefix, common.TransactionPoolHashesDBPrefix} {
			_, found, err := database.MainDB.GetOptional(append(p[:], transfer.Hash.GetBytes()...))
			require.NoError(t, err)
			require.Equal(t, p == common.TransactionPoolHashesDBPrefix, found)
		}
	})

	// Only the PB read of RecordSchemeBreak fails: every earlier check of
	// the block reads the registry successfully.
	var hits atomic.Int64 // the predicate may run on verification goroutines
	restore := database.FailReadsWhereForTest(func(key []byte) bool {
		if !bytes.HasPrefix(key, common.SchemeBreaksDBPrefix[:]) || !calledFrom("pubkeys.RecordSchemeBreak") {
			return false
		}
		hits.Add(1)
		return true
	})
	applied := pause
	err = CheckBlockAndTransferFunds(&applied, c.parent, tree, true)
	restore()
	require.Equal(t, int64(1), hits.Load(), "the break's record was not read by RecordSchemeBreak (err %v)", err)
	require.ErrorIs(t, err, ErrLocalStorage)

	rewindTo(t, h, h)
	require.Equal(t, before, stateRootNow(t, h), "the state after the reset is not the parent's")
	breaksAfter, gerr := database.MainDB.Get(common.SchemeBreaksDBPrefix[:])
	if gerr != nil {
		breaksAfter = nil
	}
	require.Equal(t, breaksBefore, breaksAfter, "a scheme break was recorded")
	require.False(t, transactionsDefinition.CheckFromDBPoolTx(common.BadTransactionDBPrefix[:], transfer.Hash.GetBytes()))
	require.Zero(t, transactionsPool.PoolsTx.BanCount(transfer.Hash.GetBytes()))
}

// calledFrom reports whether fn (package.Func) is on the calling stack.
func calledFrom(fn string) bool {
	pcs := make([]uintptr, 64)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
	for {
		fr, more := frames.Next()
		if strings.HasSuffix(fr.Function, "/"+fn) {
			return true
		}
		if !more {
			return false
		}
	}
}

// TestProducerFilterFaultLogIsBounded: the filters' local-fault line is
// logged at most once per producerFilterFaultLogInterval (one minute).
func TestProducerFilterFaultLogIsBounded(t *testing.T) {
	logger.InitLogger()
	require.Equal(t, time.Minute, producerFilterFaultLogInterval)
	saved := lastProducerFilterFaultLog.Load()
	t.Cleanup(func() { lastProducerFilterFaultLog.Store(saved) })
	lastProducerFilterFaultLog.Store(0)
	cause := errors.New("disk gone")
	noteProducerFilterFault(0, "transaction(s)", cause)
	require.Zero(t, lastProducerFilterFaultLog.Load(), "nothing held back logs nothing")
	noteProducerFilterFault(2, "transaction(s)", cause)
	first := lastProducerFilterFaultLog.Load()
	require.NotZero(t, first, "the first fault is logged")
	noteProducerFilterFault(3, "transaction(s)", cause)
	require.Equal(t, first, lastProducerFilterFaultLog.Load(), "a second line within the minute was logged")
	lastProducerFilterFaultLog.Store(first - int64(producerFilterFaultLogInterval))
	noteProducerFilterFault(1, "transaction(s)", cause)
	require.NotEqual(t, first-int64(producerFilterFaultLogInterval), lastProducerFilterFaultLog.Load(), "a minute later it is logged again")
}

// TestBlockTransactionWorkersRaiseTheFaultOnTheCaller: the parallel
// signature check runs Verify in worker goroutines, where a registry fault
// would kill the process (no recover there). It comes back as the
// StorageError panic on the caller's goroutine, after every worker returned.
func TestBlockTransactionWorkersRaiseTheFaultOnTheCaller(t *testing.T) {
	logger.InitLogger()
	k := registeredStageBKey(t)
	fund(k.addr)
	parent := parentAt(t, 99)
	txs := []transactionsDefinition.Transaction{}
	for i := int64(1); i <= 8; i++ {
		txs = append(txs, signedTx(t, k, testAddress(0xD7), 5_000, 99, i))
	}
	ok := verifyBlockTransactions(txs, parent)
	for i, v := range ok {
		require.True(t, v, "setup: transaction %d does not verify", i)
	}
	forgetKeys(k)
	stop := failReadsFor(t, common.PubKeyRegistrationHeightDBPrefix)
	defer stop()
	err := GuardLocalFault(func() { verifyBlockTransactions(txs, parent) })
	require.ErrorIs(t, err, ErrLocalStorage)
	require.ErrorIs(t, err, database.ErrInjectedReadFault)
}

// TestRegistryFaultInsideTheTransactionPassMarksNothing (AUD5-3A-3, carried
// from the Task 2 review): the read fault lands INSIDE the transaction pass
// of the block check, not at the header. (1) In the parallel signature check
// (VerifyAsOf, phase 2): no transaction is marked bad or ban-counted. (2) In
// the per-transaction checks (phase 3) AFTER an earlier transaction of the
// same block was found bad on successful reads: the block is a local fault,
// and that earlier verdict is not applied either - nothing is marked. With
// the registry readable the earlier transaction is marked as before.
func TestRegistryFaultInsideTheTransactionPassMarksNothing(t *testing.T) {
	c := newFaultChain(t)
	h := c.parent.GetHeader().Height
	unpayable := signedTx(t, c.x, testAddress(0xD8), 2_000_000_000_000, h, 1)
	registration := vouch(t, c.x, secondaryKey(t), false)
	bl := realBlock(t, c.op, h+1, c.parent, nil, seedOf(1), unpayable, registration)
	tree, err := CheckBaseBlock(bl, c.parent, true)
	require.NoError(t, err, "setup: the base check")
	defer tree.Destroy()

	requireNothingMarked := func(what string) {
		t.Helper()
		for _, tx := range []transactionsDefinition.Transaction{unpayable, registration} {
			hash := tx.Hash.GetBytes()
			require.False(t, transactionsDefinition.CheckFromDBPoolTx(common.BadTransactionDBPrefix[:], hash),
				"%s: transaction %x marked bad", what, hash[:8])
			require.Zero(t, transactionsPool.PoolsTx.BanCount(hash), "%s: transaction %x ban-counted", what, hash[:8])
			require.True(t, transactionsPool.PoolsTx.TransactionExists(hash), "%s: transaction %x left the pool", what, hash[:8])
		}
	}

	for _, at := range []struct {
		what, fn string
	}{
		{"the signature pass", "transactionsDefinition.(*Transaction).VerifyAsOf"},
		{"the per-transaction checks", "blocks.CheckBlockTransfers"},
	} {
		forgetKeys(c.op, c.x)
		// The predicate runs on the parallel verification goroutines.
		var hits atomic.Int64
		restore := database.FailReadsWhereForTest(func(key []byte) bool {
			if !isRegistryKey(key) || !calledFrom(at.fn) {
				return false
			}
			hits.Add(1)
			return true
		})
		_, _, err := CheckBlockTransfers(bl, c.parent, tree, true, NoAttestationSettlement(c.parent))
		restore()
		require.NotZero(t, hits.Load(), "%s: the fault never fired (err %v)", at.what, err)
		require.ErrorIs(t, err, ErrLocalStorage, at.what)
		requireNothingMarked(at.what)
	}

	_, _, err = CheckBlockTransfers(bl, c.parent, tree, true, NoAttestationSettlement(c.parent))
	require.Error(t, err, "control: the block with an unpayable transfer passed")
	require.False(t, errors.Is(err, ErrLocalStorage), "control: a local fault without one: %v", err)
	require.True(t, transactionsDefinition.CheckFromDBPoolTx(common.BadTransactionDBPrefix[:], unpayable.Hash.GetBytes()),
		"control: the unpayable transfer is not marked bad")
}

// isRegistryKey reports whether key is a record of the key registry.
func isRegistryKey(key []byte) bool {
	for _, p := range registryFaultPrefixes {
		if bytes.HasPrefix(key, p[:]) {
			return true
		}
	}
	return false
}
