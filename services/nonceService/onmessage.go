package nonceServices

import (
	"bytes"
	"errors"
	"runtime/debug"
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/logger"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/message"
	"github.com/qwid-org/qwid-node/oracles"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
	"github.com/qwid-org/qwid-node/voting"
	"github.com/qwid-org/qwid-node/wallet"
)

func OnMessage(addr [4]byte, m []byte) {
	if common.IsSyncing.Load() {
		return
	}

	h := common.GetHeight()

	defer func() {
		if r := recover(); r != nil {
			debug.PrintStack()
			logger.GetLogger().Println("recover (nonce Msg)", r)
		}

	}()

	isValid, amsg := message.CheckValidMessage(m)
	if isValid == false {
		logger.GetLogger().Println("nonce msg validation fails")
		tcpip.ReduceAndCheckIfBanIP(addr)
		return
	}
	tcpip.ValidRegisterPeer(addr)
	switch string(amsg.GetHead()) {
	case "nn": // nonce

		//common.NonceMutex.Lock()
		//defer common.NonceMutex.Unlock()
		//fmt.Printf("%v", nonceTransaction)
		//var topic [2]byte
		txn, err := amsg.(message.TransactionsMessage).GetNonceTransactionsFromBytes(common.SigName(), common.SigName2(), common.IsPaused(), common.IsPaused2())
		if err != nil {
			return
		}
		nonceTransaction := map[[2]byte]transactionsDefinition.Transaction{}

		for k, v := range txn {
			// Skip a topic with no items: v[0] panics on an empty list, which a
			// malformed peer message can produce (QWID-2026-17).
			if len(v) == 0 {
				continue
			}
			nonceTransaction[k] = v[0]
		}
		transaction := firstNonce(nonceTransaction)

		nonceHeight := transaction.GetHeight()
		// checking if proper height
		if nonceHeight < 1 || nonceHeight != h+1 {
			//logger.GetLogger().Print("nonce height invalid")
			return
		}
		var nonceHash [32]byte
		copy(nonceHash[:], transaction.GetHash().GetBytes())
		if nonceAlreadyProcessed(nonceHash) { // S2-08: replay
			return
		}
		//KU TEMP TODO
		isValid = transaction.VerifyNonce(common.SigName(), common.SigName2(), common.IsPaused(), common.IsPaused2())
		if isValid == false {
			// Distinguish an unregistered/unknown sender (we may simply be behind,
			// or the sender has not registered its pubkey on-chain yet) from a
			// genuinely bad signature. Only the latter is malicious and warrants a
			// ban; banning on a missing pubkey would ban our own sync source.
			sender := transaction.GetSenderAddress()
			sigb := transaction.GetSignature().GetBytes()
			primary := len(sigb) > 0 && sigb[0] == 0
			if _, perr := pubkeys.LoadPubKeyWithPrimary(sender, primary); perr != nil {
				logger.GetLogger().Println("nonce from sender with unregistered pubkey, ignoring (not banning)")
				return
			}
			logger.GetLogger().Println("nonce signature is invalid")
			tcpip.ReduceAndCheckIfBanIP(addr)
			return
		}
		//register checked Node IP
		tcpip.NodeRegisterPeer(addr)
		txDelAcc := transaction.TxData.Recipient
		n, err := account.IntDelegatedAccountFromAddress(txDelAcc)
		if err != nil {
			return
		}
		// Authorize the sender before mutating any oracle or voting state.  The
		// recipient is supplied by the sender, so a valid signature alone does not
		// prove that the sender controls the delegated account named there.
		mainAddress := transaction.GetSenderAddress()
		role := nonceSenderRole(n, mainAddress, nonceHeight)
		if role == roleNone {
			logger.GetLogger().Println("sender is neither an eligible top-128 staking node nor an attester", n, mainAddress.GetBytes()[:5])
			tcpip.ReduceAndCheckIfBanIP(addr)
			return
		}
		var self common.Address
		if w := wallet.GetActiveWallet(); w != nil {
			self = w.MainAddress
		}
		// AUD-M10: a nonce of another node on a parent other than our tip is
		// dropped (not penalised) before it claims the replay slots; then
		// S2-08 and one nonce per validator and height. Our own nonces are
		// exempt. A narrow race remains: h and the tip hash are read here
		// without common.BlockMutex, so a rewind running concurrently can
		// change the tip after this check, and the nonce then records a
		// replay slot and a stale proof/attestation after the rewind hooks
		// ran. The next rewind or tip advance clears them (entries below the
		// tip are pruned); holding BlockMutex on this path would close it.
		tipHash, terr := blocks.LoadHashOfBlock(h)
		if terr != nil {
			tipHash = nil
			if shouldLogMissingTipHash(common.GetCurrentTimeStampInSecond()) {
				logger.GetLogger().Println("WARNING: cannot load the hash of our tip", h, "- dropping the nonces of other nodes:", terr)
			}
		}
		claim := admitNonce(role, &transaction, tipHash, nonceHash, mainAddress, self, transaction.TxParam.SendingTime, common.GetCurrentTimeStampInSecond(), nonceHeight, h, countsOnTip(&transaction, h, tipHash))
		if claim == slotRefused {
			return
		}
		//delMy := common.GetDelegatedAccount()
		//if addr != tcpip.MyIP && bytes.Equal(txDelAcc.GetBytes(), delMy.GetBytes()) && addr != [4]byte{0, 0, 0, 0} {
		//	MyIP2 = addr
		//}
		// get oracles from nonce transaction
		// NP-C7: validate length before slicing so a crafted short OptData
		// cannot panic the node. Need the 8-byte + hash header, plus 8 bytes for
		// price, 8 for rand.
		if len(transaction.TxData.OptData) < 8+common.HashLength+16 {
			logger.GetLogger().Println("nonce tx OptData too short for oracle/voting data")
			return
		}
		if role == roleAttester {
			// An attestation (docs/SPEC_attestation_difficulty.md): kept for
			// the block of this height, never counted in the price or the
			// votes. It may still give this node a winning second - below.
			saveAttestation(transaction, txDelAcc, nonceHeight, claim == slotReplaces)
		} else {
			saveValidatorNonce(transaction, txDelAcc, n, nonceHeight, claim == slotReplaces)
		}

		lastBlock, err := blocks.LoadBlock(h)
		if err != nil {
			logger.GetLogger().Println(err)
			return
		}

		// Not our second (or our stake has not matured): nothing to build. A
		// few hashes, checked before the pool is peeked and a merkle tree built.
		if !services.ProducerMayTry(lastBlock, nonceHeight) {
			return
		}
		rawTxs := poolCandidates(transactionsPool.PoolsTx)
		// Filter out transactions that are already confirmed in the blockchain.
		// Under concurrent load, the memory pool can still hold transactions that
		// were confirmed moments ago by a parallel block handler, causing
		// CheckBlockTransfers to fail with "previously added in chain".
		txs := rawTxs[:0]
		for _, tx := range rawTxs {
			if transactionsDefinition.CheckFromDBPoolTx(common.TransactionDBPrefix[:], tx.Hash.GetBytes()) {
				// Already confirmed — clean it out of the memory pool proactively.
				transactionsPool.PoolsTx.RemoveTransactionByHash(tx.Hash.GetBytes())
				continue
			}
			txs = append(txs, tx)
		}
		// Drop what this block's height would reject (FilterUnbuildableTransactions:
		// without it, one matured escrow cancellation left in the pool fails
		// CheckBlockTransfers below on every attempt and the node stops
		// producing blocks entirely), place usable recovery reveals first
		// (KEYS-12) and fit the count and gas budgets (QWID-2026-38(a)).
		//
		// nonceHeight, not h+1: it is the nonce transaction's height that
		// becomes the block header height in CreateBlockFromNonceMessage, and
		// therefore the height CheckBlockTransfers validates against. The two
		// are equal here thanks to the guard above, but this must not silently
		// diverge from validation if that guard ever changes.
		txs = blocks.AssembleCandidate(txs, nonceHeight)
		// Clean capacity so the producer's merkle root matches the validator's
		// (both build cleanly now) — see QWID-2026-23 in processBlock.go.
		txsBytes := make([][]byte, 0, len(txs))
		transactionsHashes := []common.Hash{}
		for _, tx := range txs {
			hash := tx.GetHash().GetBytes()
			transactionsHashes = append(transactionsHashes, tx.GetHash())
			txsBytes = append(txsBytes, hash)
		}
		merkleTrie, err := transactionsPool.BuildMerkleTree(h+1, txsBytes, transactionsPool.GlobalMerkleTree.DB)
		defer merkleTrie.Destroy()

		if err != nil {
			logger.GetLogger().Println("cannot build merkleTrie")
			return
		}

		newBlock, err := services.CreateBlockFromNonceMessage([]transactionsDefinition.Transaction{transaction},
			lastBlock,
			merkleTrie,
			transactionsHashes)

		if err != nil {
			// Not our second, or our stake has not matured: the normal case,
			// once a second - nothing to report. A RANDAO seed that cannot be
			// derived is logged, once a minute, where it is found.
			if !errors.Is(err, blocks.ErrNoWinningSecond) && !errors.Is(err, blocks.ErrStakeNotMatured) &&
				!errors.Is(err, services.ErrRandaoSeedUnavailable) {
				logger.GetLogger().Println(err)
			}
			return

		}

		if newBlock.CheckProofOfSynergy(lastBlock) {
			_, _, err := blocks.CheckBlockTransfers(newBlock, lastBlock, merkleTrie, false)
			if err == nil {
				services.BroadcastBlock(newBlock)
			} else {
				logger.GetLogger().Println("new block is not valid. Bad transactions included:", err)
			}
		} else {
			//logger.GetLogger().Println("new block is not valid")
		}
		return
	case "rb": //reject block

	case "bl": //block

		common.BlockMutex.Lock()
		defer common.BlockMutex.Unlock()

		// Re-read height under the lock: another goroutine may have advanced it
		// between the top-of-OnMessage read and acquiring BlockMutex.
		h = common.GetHeight()

		lastBlock, err := blocks.LoadBlock(h)
		if err != nil {
			logger.GetLogger().Println(err)
			return
		}
		logger.GetLogger().Printf("+++++ Processing block in nonce service ++++++")
		txnbytes := amsg.GetTransactionsBytes()
		bls := map[[2]byte]blocks.Block{}
		for k, v := range txnbytes {
			if k[0] == byte('N') {
				// v[0] panics on an empty item list from a malformed peer
				// message (QWID-2026-17).
				if len(v) == 0 {
					continue
				}
				bls[k], err = bls[k].GetFromBytes(v[0])
				newBlock := bls[k]
				if err != nil {
					logger.GetLogger().Println(err)
					logger.GetLogger().Println("cannot load blocks from bytes")
					tcpip.ReduceAndCheckIfBanIP(addr)
					return
				}

				if newBlock.GetHeader().Height != h+1 {
					logger.GetLogger().Println("block of too short chain")
					return
				}
				// A block on a different parent is a competing branch, which
				// honest producers create whenever two of them build the same
				// height - not misbehaviour. Penalising it banned honest
				// peers within seconds of a fork race (S1-07 bans are real),
				// and a banned peer can no longer be synced from, so the node
				// stayed on its branch for good (audit F3-02). Leave it to
				// the sync service, which resolves forks from verified headers.
				if !bytes.Equal(newBlock.GetHeader().PreviousHash.GetBytes(), lastBlock.BlockHash.GetBytes()) {
					logger.GetLogger().Println("block does not build on our tip - leaving it to sync")
					return
				}
				// Adoption timing (F-CONS-01): a block from the near future
				// waits for its second, so stamping ahead buys no head start;
				// a block stamped long before it arrived was held back, and is
				// left to sync.
				if wait, adopt := liveAdoption(newBlock.GetBlockTimeStamp(), common.GetCurrentTimeStampInSecond()); !adopt {
					logger.GetLogger().Printf("block %d is stamped %ds ago - leaving it to sync", newBlock.GetHeader().Height,
						common.GetCurrentTimeStampInSecond()-newBlock.GetBlockTimeStamp())
					return
				} else if wait > 0 {
					holdLiveBlock(newBlock, wait, func() { OnMessage(addr, m) })
					return
				}
				merkleTrie, err := blocks.CheckBaseBlock(newBlock, lastBlock, true)
				defer merkleTrie.Destroy()
				if err != nil {
					logger.GetLogger().Println(err)
					tcpip.ReduceAndCheckIfBanIP(addr)
					return
				}
				hashesMissing := blocks.IsAllTransactions(newBlock)
				if len(hashesMissing) > 0 {
					transactionServices.SendGT(addr, hashesMissing, "st")
					return
				}

				if !applyLiveBlock(&newBlock, lastBlock, merkleTrie, h) {
					return
				}
				// Attest the new tip at once (docs/SPEC_attestation_difficulty.md):
				// a nonce counts only in the block of its height, and the
				// producers of that block look for their winning second within
				// the next few seconds - the 10-second loop would often be late.
				if common.AttestationsEnabled() {
					go sendNonceMsg([4]byte{0, 0, 0, 0}, [2]byte{'N', 'N'})
				}
				sm := statistics.GetStatsManager()
				sm.UpdateStatistics(newBlock, lastBlock)
				logger.GetLogger().Println("TPS: ", sm.Stats.Tps)
				// NP-M11: release this iteration's merkle tree promptly instead of
				// letting deferred Destroy calls accumulate until the function
				// returns. Destroy is idempotent, so the defer above is harmless.
				merkleTrie.Destroy()
			}
		}
	default:
	}
}

// holdLiveBlock processes a live block stamped wait seconds ahead of our
// clock again at its second (retry). Until shortly after it, the sweep keeps
// the bodies the block lists even if the pool releases them meanwhile
// (stage 2C final, item 9): evicted and swept during the hold, a body was
// gone when the block came to apply. Only a block whose hash list passes
// blocks.ValidateBlockTxHashes - the first check of CheckBaseBlock, which
// needs nothing but the list - is given a hold (carry-over item 1); any
// other is still retried at its second, where CheckBaseBlock refuses it.
func holdLiveBlock(block blocks.Block, wait int64, retry func()) {
	now := time.Now()
	d := time.Duration(wait) * time.Second
	if err := blocks.ValidateBlockTxHashes(block.TransactionsHashes); err == nil {
		if !transactionsPool.PoolsTx.HoldBodies(block.TransactionsHashes, now, now.Add(d+heldBodyGrace)) {
			logger.GetLogger().Printf("held block %d: not all its bodies are kept until its second (held-body bound full or a hold's lifetime reached); those are left to the sweep", block.GetHeader().Height)
		}
	}
	time.AfterFunc(d, retry)
}

// heldBodyGrace is how long past its second a held block's bodies stay
// kept: the retry waits for common.BlockMutex behind whatever runs then.
const heldBodyGrace = 30 * time.Second

// liveAdoption decides when a block received live for the next height is
// processed: now (wait 0), after wait seconds (stamped ahead of our clock but
// within the tolerance), or not on the live path at all (stamped more than the
// tolerance ago - it was held back; sync still takes it if its chain is
// longer). A block beyond the tolerance is processed at once so that
// validation refuses it.
func liveAdoption(ts, now int64) (wait int64, adopt bool) {
	f := common.MaxBlockForwardInTime
	switch {
	case ts > now+f:
		return 0, true
	case ts > now:
		return ts - now, true
	case ts < now-f:
		return 0, false
	}
	return 0, true
}

// saveValidatorNonce records a validator's nonce: its price submission, the
// nonce itself as the oracle proof backing it, and its scheme votes. With
// replace (KEYS-04, slotReplaces) the nonce takes the place of the one stored
// for its height in all three.
func saveValidatorNonce(transaction transactionsDefinition.Transaction, txDelAcc common.Address, n int, nonceHeight int64, replace bool) {
	optData := transaction.TxData.OptData[8+common.HashLength:]
	stakedInDelAccInt := account.StakedInDelegatedAccount(n)
	price := common.GetInt64FromByte(optData[:8])

	savePrice, saveProof := oracles.SavePriceOracle, oracles.SaveOracleProof
	if replace {
		savePrice, saveProof = oracles.ReplacePriceOracle, oracles.ReplaceOracleProof
	}
	err := savePrice(price, nonceHeight, txDelAcc, stakedInDelAccInt)
	if err != nil {
		logger.GetLogger().Println("could not save price oracle", err)
	}
	// Retain the signed nonce transaction so it can be embedded in the block
	// as a provenance proof for the oracle values above.
	err = saveProof(txDelAcc, nonceHeight, transaction.GetBytes())
	if err != nil {
		logger.GetLogger().Println("could not save oracle proof", err)
	}

	vote1, b2, err := common.BytesWithLenToBytes(optData[16:])
	if err != nil {
		logger.GetLogger().Println("could not save voting, parse bytes fails, 1", err)
	}
	vote2, _, err := common.BytesWithLenToBytes(b2[:])
	if err != nil {
		logger.GetLogger().Println("could not save voting, parse bytes fails, 2", err)
	}
	if replace {
		if err := voting.ReplaceVotes(vote1, vote2, nonceHeight, txDelAcc, stakedInDelAccInt); err != nil {
			logger.GetLogger().Println("could not replace voting", err)
		}
		return
	}
	err = voting.SaveVotesEncryption1(vote1[:], nonceHeight, txDelAcc, stakedInDelAccInt)
	if err != nil {
		logger.GetLogger().Println("could not save voting, 1", err)
	}
	err = voting.SaveVotesEncryption2(vote2[:], nonceHeight, txDelAcc, stakedInDelAccInt)
	if err != nil {
		logger.GetLogger().Println("could not save voting, 2", err)
	}
}

// saveAttestation records an attester's nonce; with replace (KEYS-04,
// slotReplaces) in place of the one stored for its height.
func saveAttestation(transaction transactionsDefinition.Transaction, txDelAcc common.Address, nonceHeight int64, replace bool) {
	save := oracles.SaveAttestation
	if replace {
		save = oracles.ReplaceAttestation
	}
	if err := save(txDelAcc, nonceHeight, transaction.GetBytes()); err != nil {
		logger.GetLogger().Println("could not save attestation", err)
	}
}

// countsOnTip is blocks.ProofCounts for a nonce on our tip at height h (whose
// hash is tipHash) - the verdict a block built on that tip gives the nonce as
// an oracle proof. A tip that cannot be loaded counts nothing: such a nonce
// can still be replaced. The tip is loaded once per height and hash
// (tipBlock, final fix wave N5), not once per judged nonce.
func countsOnTip(tx *transactionsDefinition.Transaction, h int64, tipHash []byte) func() bool {
	return func() bool {
		lastBlock, err := tipBlock(h, tipHash)
		if err != nil {
			return false
		}
		return blocks.ProofCounts(tx, lastBlock)
	}
}

var (
	tipBlockMu    sync.Mutex
	tipBlockHash  []byte
	tipBlockValue blocks.Block
)

// tipBlock is the block at height h whose hash is hash, from a one-entry
// cache: every nonce judged for a height reads the same tip. Only a block
// whose hash matches is cached or served, so a rewind (another block at h)
// is never answered from the cache; without a hash nothing is cached.
func tipBlock(h int64, hash []byte) (blocks.Block, error) {
	tipBlockMu.Lock()
	defer tipBlockMu.Unlock()
	if len(hash) > 0 && bytes.Equal(hash, tipBlockHash) && tipBlockValue.GetHeader().Height == h {
		return tipBlockValue, nil
	}
	b, err := blocks.LoadBlock(h)
	if err != nil {
		return blocks.Block{}, err
	}
	if len(hash) > 0 && bytes.Equal(b.GetBlockHash().GetBytes(), hash) {
		tipBlockHash = append([]byte{}, hash...)
		tipBlockValue = b
	}
	return b, nil
}

// firstNonce picks the nonce a message carries, with its unsigned fields
// cleared (audit 2026-12-05 NETWORK-02): the nonce's bytes are kept as the
// oracle proof or attestation a block embeds, so padding outside its hash
// would ride along into every candidate.
func firstNonce(nonces map[[2]byte]transactionsDefinition.Transaction) transactionsDefinition.Transaction {
	var transaction transactionsDefinition.Transaction
	for _, v := range nonces {
		transaction = v
		break
	}
	transaction.ClearUnsignedFields()
	return transaction
}

// poolCandidates is what the producer reads from pool p: the best-paying
// MaxTransactionsPerBlock entries, then every pooled recovery reveal not
// among them (audit 2026-12-05 KEYS-12) - blocks.AssembleCandidate places
// usable reveals first, so a full block of better-paying transactions must
// not hide them.
func poolCandidates(p *transactionsPool.TransactionPool) []transactionsDefinition.Transaction {
	txs := p.PeekTransactions(int(common.MaxTransactionsPerBlock), 0)
	seen := make(map[common.Hash]bool, len(txs))
	for _, tx := range txs {
		seen[tx.Hash] = true
	}
	for _, tx := range p.PeekRecoveryReveals() {
		if !seen[tx.Hash] {
			txs = append(txs, tx)
		}
	}
	return txs
}

// liveBlockFunds applies a live block's transactions; a variable only so a
// test can inject a failure of this node's own storage.
var liveBlockFunds = blocks.CheckBlockAndTransferFunds

// applyLiveBlock applies a live block that passed CheckBaseBlock on
// lastBlock (the tip at h) and makes it a persist point. On a failure it
// resets to the parent and reports false; nothing here judges the block or
// penalises its peer, so a local storage fault (blocks.ErrLocalStorage)
// leaves the block free to apply later. The caller holds common.BlockMutex.
func applyLiveBlock(newBlock *blocks.Block, lastBlock blocks.Block, merkleTrie *transactionsPool.MerkleTree, h int64) bool {
	err := liveBlockFunds(newBlock, lastBlock, merkleTrie, true)
	if err != nil {
		// Locked variant: common.BlockMutex is held for this whole case.
		// A local storage fault (blocks.ErrLocalStorage) is not the
		// block's: nothing here marks it or penalises the peer.
		services.ResetAccountsAndBlocksSyncLocked(lastBlock.GetHeader().Height)
		logger.GetLogger().Println("check transfer transactions in block fails", err)
		return false
	}
	err = newBlock.StoreBlock()
	if err != nil {
		logger.GetLogger().Println(err)
		logger.GetLogger().Println("cannot store block")
		services.ResetAccountsAndBlocksSyncLocked(lastBlock.GetHeader().Height)
		return false
	}

	logger.GetLogger().Println("New Block success -------------------------------------", h+1)
	err = account.StoreAccounts(newBlock.GetHeader().Height)
	if err != nil {
		logger.GetLogger().Println(err)
	}
	err = account.StoreStakingAccounts(newBlock.GetHeader().Height)
	if err != nil {
		logger.GetLogger().Println(err)
	}
	// DEX pools and per-provider balances are consensus state read
	// by later swaps, yet they were the ONE component never stored
	// with an accepted block — every restart silently reverted them
	// to genesis while other nodes kept the live values, splitting
	// execution results with no error anywhere (QWID-2026-12).
	if err := account.StoreDexAccounts(newBlock.GetHeader().Height); err != nil {
		logger.GetLogger().Println(err)
	}
	// Stage 2D: the EVM persist batch, carrying the state commit
	// marker SC (S9-03), is written LAST; its failure stops the node
	// (R1/R5), so no later height is written ahead of it.
	blocks.PersistEVMStateOrDie(newBlock.GetHeader().Height)
	// Each of the two stores above writes a full copy of its state
	// under this height, every block, and nothing used to remove the
	// old ones — database size was state-size x block-count with no
	// ceiling (a node running since early August reached 1.2 TB where
	// a freshly synced one held 4 GB). Retention keeps a dense recent
	// window plus sparse checkpoints; see account/snapshotRetention.go.
	//
	// Throttled: pruning scans the snapshot keyspace, which is not
	// worth doing every 10 seconds to delete a handful of keys.
	if bh := newBlock.GetHeader().Height; bh%common.SnapshotPruneInterval == 0 {
		// The EVM undo journal keeps its own retention, at every
		// persist point (stage 2D).
		account.PruneStateSnapshots(bh)
	}
	common.SetHeight(h + 1)
	return true
}
