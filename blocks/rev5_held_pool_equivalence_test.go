package blocks

import (
	"bytes"
	"fmt"
	"math/rand"
	"sort"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
	"github.com/stretchr/testify/require"
)

// REV5-10, REV5-11: escrow settlement and the expiry of multisig transfers
// read only what is due, and over many blocks - transfers held, cancelled,
// the pools reloaded from the database, rewinds - change exactly what the
// whole-pool scans changed, in the same order.

type rev5Step struct {
	Height   int64
	State    []byte
	Escrow   []string
	MultiSig []string
}

func rev5DB(t *testing.T) map[string]string {
	t.Helper()
	db := map[string]string{}
	for b := 0; b < 256; b++ {
		keys, err := database.MainDB.LoadAllKeys([]byte{byte(b)})
		require.NoError(t, err)
		for _, k := range keys {
			v, err := database.MainDB.Get(k)
			require.NoError(t, err)
			db[string(k)] = string(v)
		}
	}
	return db
}

func rev5Pooled(p *transactionsPool.TransactionPool) []transactionsDefinition.Transaction {
	var txs []transactionsDefinition.Transaction
	for _, e := range p.PeekEntries(common.MaxTransactionInPool) {
		txs = append(txs, e.Transaction)
	}
	sort.Slice(txs, func(i, j int) bool { return bytes.Compare(txs[i].Hash[:], txs[j].Hash[:]) < 0 })
	return txs
}

// rev5Reload replaces both held pools with what the database holds, as a
// restart does.
func rev5Reload(t *testing.T) {
	t.Helper()
	transactionsPool.PoolTxEscrow = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 1)
	transactionsPool.PoolTxMultiSign = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 2)
	require.NoError(t, transactionsPool.LoadEscrowPoolFromDB())
	require.NoError(t, transactionsPool.LoadMultiSignPoolFromDB())
}

// rev5EscrowRun runs the case of seed block by block from 160 blocks below
// rf12Height to 110 above it: each block holds new transfers, may cancel
// one, then settles with settle; between blocks the pools may be reloaded
// and the chain rewound (state and pools to the target block's).
func rev5EscrowRun(t *testing.T, seed int64, settle func(int64, int64, *transactionsPool.MerkleTree) error) ([]rev5Step, map[string]string, int) {
	t.Helper()
	withBalanceTestDB(t)
	account.ResetStateForTest()
	withFreshHeldPools(t)
	for _, h := range rf12Scenario(t, seed) {
		transactionsPool.MarkTxIncluded(h[:], rf12Height)
	}
	parties := []common.Address{rf12Address(0x3000)}
	for i := 0; i < 8; i++ {
		parties = append(parties, rf12Address(0x1000+i))
	}
	rng := rand.New(rand.NewSource(seed))
	nonce := seed * 1_000_000
	start := rf12Height - 160
	restore := map[int64]func(){}
	var steps []rev5Step
	rewinds := 0
	for h := start; h <= rf12Height+110; h++ {
		require.NoError(t, transactionsPool.BeginPendingPoolJournal(h))
		for k := rng.Intn(3); k > 0; k-- {
			nonce++
			tx := rf12Tx(parties[rng.Intn(len(parties))], rf12Address(0x4000+rng.Intn(16)), (1+rng.Int63n(3))*50_000_000, h, nonce)
			require.NoError(t, tx.CalcHashAndSet())
			transactionsPool.MarkTxIncluded(tx.Hash[:], h)
			require.True(t, transactionsPool.AddEscrowTransaction(tx))
		}
		if pooled := rev5Pooled(transactionsPool.PoolTxEscrow); len(pooled) > 0 && rng.Intn(5) == 0 {
			hash := pooled[rng.Intn(len(pooled))].Hash
			transactionsPool.RemoveEscrowTransaction(hash[:])
			markVoided(hash[:], h, common.VoidedCancelled)
		}
		require.NoError(t, settle(h, h*10, nil))
		transactionsPool.EndPendingPoolJournal()
		restore[h] = account.SnapshotStateForTest()
		steps = append(steps, rev5Step{h, canonicalState(), rf12PoolHashes(transactionsPool.PoolTxEscrow), rf12PoolHashes(transactionsPool.PoolTxMultiSign)})

		switch rng.Intn(20) {
		case 0:
			rev5Reload(t)
		case 1:
			if rewinds < 8 && h > start+1 {
				rewinds++
				target := h - 1 - rng.Int63n(min(40, h-start-1))
				require.NoError(t, transactionsPool.UndoPendingPoolsAbove(target))
				restore[target]()
				h = target
				steps = append(steps, rev5Step{h, canonicalState(), rf12PoolHashes(transactionsPool.PoolTxEscrow), rf12PoolHashes(transactionsPool.PoolTxMultiSign)})
			}
		}
	}
	return steps, rev5DB(t), rewinds
}

func TestEscrowSettlementOverBlocksMatchesWholePool(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	defer account.TakeWriterForTest()()
	var settledLater, rewinds int
	for seed := int64(1); seed <= 20; seed++ {
		t.Run(fmt.Sprintf("seed %d", seed), func(t *testing.T) {
			before, beforeDB, n := rev5EscrowRun(t, seed, processTransactionsEscrowBefore)
			after, afterDB, _ := rev5EscrowRun(t, seed, ProcessTransactionsEscrow)
			require.Equal(t, len(before), len(after))
			for i := range before {
				b, a := before[i], after[i]
				require.Equal(t, b.Height, a.Height, "step %d", i)
				require.Equal(t, b.Escrow, a.Escrow, "escrow pool after height %d", b.Height)
				require.Equal(t, b.MultiSig, a.MultiSig, "multisig pool after height %d", b.Height)
				require.True(t, bytes.Equal(b.State, a.State), "native records after height %d", b.Height)
				if i > 0 && len(b.Escrow) < len(before[i-1].Escrow) && b.Height > rf12Height {
					settledLater++
				}
			}
			require.Equal(t, beforeDB, afterDB, "database records differ (void markers, persisted pools, bad transactions, pending-pool journal)")
			rewinds += n
		})
	}
	require.NotZero(t, settledLater, "nothing settled after a wait")
	require.NotZero(t, rewinds, "the cases never rewound")
}

// expireAbsentMultisigSendersScan is expireAbsentMultisigSenders as it was
// before REV5-11, the reference: it read the whole multisig pool at every
// block.
func expireAbsentMultisigSendersScan(height int64) {
	pool := transactionsPool.PoolTxMultiSign
	if pool == nil || height <= common.MaxTransactionInMultiSigPool {
		return
	}
	entries := pool.PeekEntries(common.MaxTransactionInPool)
	var expired map[common.Hash]bool
	for _, entry := range entries {
		tx := entry.Transaction
		if tx.IsApproval() || height-tx.Height <= common.MaxTransactionInMultiSigPool || account.AccountStored(tx.TxParam.Sender.ByteValue) {
			continue
		}
		if expired == nil {
			expired = make(map[common.Hash]bool)
		}
		expired[tx.Hash] = true
	}
	if len(expired) == 0 {
		return
	}
	var hashes []common.Hash
	for _, entry := range entries {
		if expired[transactionsPool.MultiSignPoolKeyFor(entry.Transaction)] {
			hashes = append(hashes, entry.Transaction.Hash)
		}
	}
	sort.Slice(hashes, func(i, j int) bool { return bytes.Compare(hashes[i][:], hashes[j][:]) < 0 })
	transactionsPool.ResumePendingPoolJournal(height)
	defer transactionsPool.EndPendingPoolJournal()
	for _, hash := range hashes {
		transactionsPool.RemoveMultiSignTransaction(hash[:])
		markVoided(hash[:], height, common.VoidedExpired)
	}
}

// rev5MultisigRun holds multisig transfers of stored owners (a multisig
// policy) and of absent ones, with approvals, and runs the expiry block by
// block across the end of their window; blocks hold and remove entries,
// and between blocks the pool may be reloaded and the chain rewound.
func rev5MultisigRun(t *testing.T, seed int64, expire func(int64)) ([]rev5Step, map[string]string, int) {
	t.Helper()
	withBalanceTestDB(t)
	account.ResetStateForTest()
	withFreshHeldPools(t)
	w := common.MaxTransactionInMultiSigPool
	signer := rf12Address(0x8000)
	var owners []common.Address
	for i := 0; i < 6; i++ {
		owners = append(owners, rf12Address(0x8100+i))
		if i < 3 {
			account.SetAccountForTest(account.Account{Address: owners[i].ByteValue, Balance: 1_000_000_000,
				MultiSignNumber: 1, MultiSignAddresses: [][common.AddressLength]byte{signer.ByteValue}})
		}
	}
	rng := rand.New(rand.NewSource(seed))
	nonce := seed * 1_000_000
	var mains []common.Hash
	hold := func(height int64) {
		nonce++
		var tx transactionsDefinition.Transaction
		if len(mains) > 0 && rng.Intn(3) == 0 {
			tx = rf12Tx(signer, rf12Address(0x8200), 0, height, nonce)
			tx.TxParam.MultiSignTx = mains[rng.Intn(len(mains))]
		} else {
			tx = rf12Tx(owners[rng.Intn(len(owners))], rf12Address(0x8200), 1, height, nonce)
		}
		require.NoError(t, tx.CalcHashAndSet())
		if !tx.IsApproval() {
			mains = append(mains, tx.Hash)
		}
		transactionsPool.MarkTxIncluded(tx.Hash[:], height)
		require.True(t, transactionsPool.AddMultiSignTransaction(tx))
	}
	start := w - 10
	for k := 0; k < 60; k++ {
		hold(rng.Int63n(300))
	}
	var steps []rev5Step
	rewinds := 0
	for h := start; h <= w+320; h++ {
		require.NoError(t, transactionsPool.BeginPendingPoolJournal(h))
		for k := rng.Intn(3); k > 0; k-- {
			hold(max(0, h-rng.Int63n(w+40)))
		}
		if pooled := rev5Pooled(transactionsPool.PoolTxMultiSign); len(pooled) > 0 && rng.Intn(4) == 0 {
			transactionsPool.RemoveMultiSignTransaction(pooled[rng.Intn(len(pooled))].Hash[:])
		}
		transactionsPool.EndPendingPoolJournal()
		expire(h)
		steps = append(steps, rev5Step{Height: h, MultiSig: rf12PoolHashes(transactionsPool.PoolTxMultiSign)})

		switch rng.Intn(20) {
		case 0:
			rev5Reload(t)
		case 1:
			if rewinds < 8 && h > start+1 {
				rewinds++
				target := h - 1 - rng.Int63n(min(40, h-start-1))
				require.NoError(t, transactionsPool.UndoPendingPoolsAbove(target))
				h = target
				steps = append(steps, rev5Step{Height: h, MultiSig: rf12PoolHashes(transactionsPool.PoolTxMultiSign)})
			}
		}
	}
	return steps, rev5DB(t), rewinds
}

func TestMultisigExpiryOverBlocksMatchesWholePool(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	defer account.TakeWriterForTest()()
	var expired, rewinds int
	for seed := int64(1); seed <= 20; seed++ {
		t.Run(fmt.Sprintf("seed %d", seed), func(t *testing.T) {
			before, beforeDB, n := rev5MultisigRun(t, seed, expireAbsentMultisigSendersScan)
			after, afterDB, _ := rev5MultisigRun(t, seed, expireAbsentMultisigSenders)
			require.Equal(t, before, after)
			require.Equal(t, beforeDB, afterDB, "database records differ (void markers, persisted pool, pending-pool journal)")
			for k, v := range beforeDB {
				if key := []byte(k); len(key) > 2 && [2]byte(key[:2]) == common.VoidedTxDBPrefix && v[len(v)-1] == common.VoidedExpired {
					expired++
				}
			}
			rewinds += n
		})
	}
	require.NotZero(t, expired, "nothing expired")
	require.NotZero(t, rewinds, "the cases never rewound")
}
