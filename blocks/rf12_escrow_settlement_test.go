package blocks

import (
	"encoding/binary"
	"fmt"
	"github.com/qwid-org/qwid-node/internal/testkeys"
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

// RF-12: escrow settlement sorts and settles only the due entries. On random
// pools and accounts - due and not due (both sides of each boundary),
// transfers to delegated accounts, locks naming a delegated account or none,
// unfunded and absent senders, senders paid by earlier entries, approvals and
// commitment changes held in escrow, accounts with a multisig policy - it must
// change exactly what the settlement before it changed, in the same order:
// native records (balances, escrow credits), every database record (void
// markers, persisted pools, the bad-transaction store, the pending-pool
// journal, whose sequence is the settlement order) and both pools.

const rf12Height = int64(200)

type rf12Outcome struct {
	State    []byte
	Credited int // escrow credits settled
	DB       map[string]string
	Escrow   []string
	MultiSig []string
}

func rf12Address(i int) common.Address {
	a := common.Address{}
	binary.BigEndian.PutUint32(a.ByteValue[common.AddressLength-4:], uint32(i))
	return a
}

func rf12Tx(sender, recipient common.Address, amount, height, nonce int64) transactionsDefinition.Transaction {
	sig, _ := common.GetSignatureFromBytes(make([]byte, common.SignatureLength()+1), common.EmptyAddress())
	return transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{
			ChainID: common.GetChainID(), Sender: sender, SendingTime: nonce, Nonce: nonce,
		},
		TxData:    transactionsDefinition.TxData{Recipient: recipient, Amount: amount},
		Height:    height,
		GasPrice:  1,
		GasUsage:  1,
		Signature: sig,
	}
}

// rf12Scenario writes the accounts and the escrow pool of one random case and
// returns the pooled hashes.
func rf12Scenario(t *testing.T, seed int64) []common.Hash {
	t.Helper()
	rng := rand.New(rand.NewSource(seed))
	delays := []int64{1, 20, 100}

	senders := make([]common.Address, 8)
	for i := range senders {
		senders[i] = rf12Address(0x1000 + i)
		acc := account.Account{Address: senders[i].ByteValue, Balance: rng.Int63n(4) * 100_000_000}
		switch rng.Intn(6) {
		case 1, 2:
			acc.TransactionDelay = delays[rng.Intn(len(delays))]
		case 3:
			acc.MultiSignNumber = 1
			acc.MultiSignAddresses = [][common.AddressLength]byte{rf12Address(0x2000).ByteValue}
		case 4:
			// Both policies, which no transaction sets today.
			acc.TransactionDelay = delays[rng.Intn(len(delays))]
			acc.MultiSignNumber = 1
			acc.MultiSignAddresses = [][common.AddressLength]byte{rf12Address(0x2000).ByteValue}
		}
		account.SetAccountForTest(acc)
	}
	// An absent sender is judged on the default account.
	parties := append(senders, rf12Address(0x3000))

	n := 20 + rng.Intn(40)
	entries := make([]transactionsDefinition.Transaction, 0, n)
	for k := 0; k < n; k++ {
		sender := parties[rng.Intn(len(parties))]
		height := rf12Height - 150 + rng.Int63n(152)
		if rng.Intn(2) == 0 {
			// On either side of a maturity boundary.
			height = rf12Height - delays[rng.Intn(len(delays))] + rng.Int63n(3) - 1
		}
		amount := (1 + rng.Int63n(3)) * 50_000_000
		var recipient common.Address
		commitment := false
		switch rng.Intn(8) {
		case 0:
			recipient = common.GetDelegatedAccountAddress(int16(1 + rng.Intn(255)))
		case 1, 2:
			// Credits a sender whose later entry may need it.
			recipient = parties[rng.Intn(len(parties))]
		case 3:
			recipient, commitment = common.RecoveryCommitAddress, true
		default:
			recipient = rf12Address(0x4000 + rng.Intn(16))
		}
		tx := rf12Tx(sender, recipient, amount, height, seed*1000+int64(k))
		if commitment {
			tx.TxData.Amount = 0
			spare, recovery := rf12Address(0x5000+k), rf12Address(0x6000+k)
			tx.TxData.OptData = append([]byte{}, spare.ByteValue[:]...)
			if rng.Intn(2) == 0 {
				tx.TxData.OptData = append(tx.TxData.OptData, recovery.ByteValue[:]...)
			}
			var pk common.PubKey
			require.NoError(t, testkeys.Init(&pk, make([]byte, 64), sender))
			tx.TxData.Pubkey = pk
		}
		if !commitment && rng.Intn(6) == 0 {
			tx.TxData.LockedAmount, tx.TxData.ReleasePerBlock = amount, amount
			switch rng.Intn(3) {
			case 0:
				tx.TxData.DelegatedAccountForLocking = common.GetDelegatedAccountAddress(int16(1 + rng.Intn(255)))
			case 1:
				tx.TxData.DelegatedAccountForLocking = common.GetDelegatedAccountAddress(int16(256 + rng.Intn(255)))
			default:
				tx.TxData.DelegatedAccountForLocking = rf12Address(0x7000)
			}
		}
		if rng.Intn(8) == 0 {
			// An approval held in escrow, as a pool persisted by an older
			// version may hold one: always due.
			var h common.Hash
			rng.Read(h[:])
			tx.TxParam.MultiSignTx = h
		}
		if rng.Intn(12) == 0 {
			// Pooled under a later key: not handed out at all.
			tx.TxData.EscrowTransactionsDelay = 1 + rng.Int63n(5)
		}
		require.NoError(t, tx.CalcHashAndSet())
		if rng.Intn(4) != 0 {
			account.SetEscrowCredit([32]byte(tx.Hash), account.EscrowCredit{Included: tx.Height, IncludedTime: tx.Height * 10})
		}
		if rng.Intn(2) == 0 {
			require.NoError(t, tx.StoreToDBPoolTx(common.TransactionPoolHashesDBPrefix[:]))
		}
		entries = append(entries, tx)
	}
	rng.Shuffle(len(entries), func(i, j int) { entries[i], entries[j] = entries[j], entries[i] })
	hashes := make([]common.Hash, 0, len(entries))
	for _, tx := range entries {
		require.True(t, transactionsPool.AddEscrowTransaction(tx), "could not pool %x", tx.Hash.GetBytes()[:8])
		hashes = append(hashes, tx.Hash)
	}
	return hashes
}

func rf12PoolHashes(p *transactionsPool.TransactionPool) []string {
	var hs []string
	for _, e := range p.PeekEntries(common.MaxTransactionInPool) {
		hs = append(hs, e.Transaction.Hash.GetHex())
	}
	sort.Strings(hs)
	return hs
}

// rf12Settle builds the case of seed on a fresh database and state, settles
// it at rf12Height with settle under the block's pending-pool journal, and
// returns everything settlement can have changed.
func rf12Settle(t *testing.T, seed int64, settle func(int64, int64, *transactionsPool.MerkleTree) error) rf12Outcome {
	t.Helper()
	withBalanceTestDB(t)
	account.ResetStateForTest()
	withFreshHeldPools(t)
	hashes := rf12Scenario(t, seed)

	require.NoError(t, transactionsPool.BeginPendingPoolJournal(rf12Height))
	require.NoError(t, settle(rf12Height, rf12Height*10, nil))
	transactionsPool.EndPendingPoolJournal()

	out := rf12Outcome{
		State:    canonicalState(),
		DB:       map[string]string{},
		Escrow:   rf12PoolHashes(transactionsPool.PoolTxEscrow),
		MultiSig: rf12PoolHashes(transactionsPool.PoolTxMultiSign),
	}
	for _, h := range hashes {
		if c, ok := account.GetEscrowCredit([32]byte(h)); ok && c.IsSettled() {
			out.Credited++
		}
	}
	for b := 0; b < 256; b++ {
		keys, err := database.MainDB.LoadAllKeys([]byte{byte(b)})
		require.NoError(t, err)
		for _, k := range keys {
			v, err := database.MainDB.Get(k)
			require.NoError(t, err)
			out.DB[string(k)] = string(v)
		}
	}
	return out
}

func TestEscrowSettlementOfDueEntriesMatchesWholePool(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	defer account.TakeWriterForTest()()

	// What the cases exercised, from the reference runs.
	var voided, credited, moved, waiting, journalled int
	for seed := int64(1); seed <= 60; seed++ {
		t.Run(fmt.Sprintf("seed %d", seed), func(t *testing.T) {
			before := rf12Settle(t, seed, processTransactionsEscrowBefore)
			after := rf12Settle(t, seed, ProcessTransactionsEscrow)
			require.Equal(t, before.State, after.State, "native records differ (balances, escrow credits)")
			require.Equal(t, before.Escrow, after.Escrow, "escrow pool differs")
			require.Equal(t, before.MultiSig, after.MultiSig, "multisig pool differs")
			require.Equal(t, before.DB, after.DB, "database records differ (void markers, persisted pools, bad transactions, pending-pool journal)")

			for k, v := range before.DB {
				key := []byte(k)
				switch {
				case len(key) > 2 && [2]byte(key[:2]) == common.VoidedTxDBPrefix:
					voided++
				case len(key) > 2 && [2]byte(key[:2]) == common.PendingPoolJournalDBPrefix:
					journalled++
					if v[0] == 'M' && v[1] == 'A' {
						moved++
					}
				}
			}
			waiting += len(before.Escrow)
			credited += before.Credited
		})
	}
	for _, c := range []struct {
		what string
		n    int
	}{{"void markers", voided}, {"credits", credited}, {"moves to the multisig pool", moved}, {"entries left waiting", waiting}, {"journalled pool changes", journalled}} {
		if c.n == 0 {
			t.Errorf("the random cases produced no %s: the comparison does not cover them", c.what)
		}
	}
	t.Logf("compared: %d void markers, %d credits, %d moves to the multisig pool, %d entries left waiting, %d journalled pool changes",
		voided, credited, moved, waiting, journalled)
}

// BenchmarkEscrowSettlementNoneDue: a full escrow pool, nothing due, settled
// by the settlement before RF-12 and by the current one, with one sender and
// with one sender per entry (where reading each sender's delay once saves
// nothing and only the sort and the per-entry reads of the due loop go).
func BenchmarkEscrowSettlementNoneDue(b *testing.B) {
	logger.InitLogger()
	defer logger.CloseLogger()
	defer account.TakeWriterForTest()()
	saved := transactionsPool.PoolTxEscrow
	defer func() { transactionsPool.PoolTxEscrow = saved }()

	const entries = int(common.MaxTransactionInPool)
	for _, senders := range []int{1, entries} {
		account.ResetStateForTest()
		transactionsPool.PoolTxEscrow = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 1)
		for i := 0; i < senders; i++ {
			account.SetAccountForTest(account.Account{Address: rf12Address(i).ByteValue, Balance: 1_000_000_000, TransactionDelay: 1000})
		}
		for i := 0; i < entries; i++ {
			tx := rf12Tx(rf12Address(i%senders), rf12Address(entries+i), 1, rf12Height, int64(i))
			if err := tx.CalcHashAndSet(); err != nil {
				b.Fatal(err)
			}
			if !transactionsPool.PoolTxEscrow.AddTransaction(tx, tx.GetHash()) {
				b.Fatal("could not pool an escrow entry")
			}
		}
		for _, s := range []struct {
			name   string
			settle func(int64, int64, *transactionsPool.MerkleTree) error
		}{{"before", processTransactionsEscrowBefore}, {"after", ProcessTransactionsEscrow}} {
			b.Run(fmt.Sprintf("%s/senders=%d", s.name, senders), func(b *testing.B) {
				for i := 0; i < b.N; i++ {
					if err := s.settle(rf12Height, 0, nil); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
