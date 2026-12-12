package services

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsPool"
	"github.com/qwid-org/qwid-node/wallet"
)

// checkBlockConsistencyWith validates block `height` against what is on disk
// without replaying it. A full re-verification is impossible here: block
// application (blocks.CheckBlockAndTransferFunds) requires the in-memory
// account state of the parent (height-1), which at startup is loaded at the
// tip.
// Divergence from the network is not something a node can detect on its own
// anyway - the sync service resolves that against live peers. The EVM share
// is decided through targets, one journal walk shared by every height
// start-up tries (stage 2D, M4). An EVM error that is not a refusal (a read
// failure, retried once by the walk; a broken store) wraps
// errEVMStoreUnusable; a damaged journal wraps stateDB.ErrJournalStructure.
func checkBlockConsistencyWith(height int64, targets *blocks.StateRewindTargets) error {
	if height <= 0 {
		return nil
	}
	// Stage 2D (design sec. 7): the EVM store must reach the height (SC+h,
	// its undo chain); its evmRoot comes from EM or the journal record above
	// it - O(1) reads, no EVM state is loaded.
	if err := targets.Check(height); err != nil {
		if errors.Is(err, blocks.ErrLocalStorage) { // the block index (HOSTSUPPLY-08)
			return fmt.Errorf("%w: %w", errBlockStoreUnreadable, err)
		}
		if !errors.Is(err, stateDB.ErrRewindRefused) {
			return fmt.Errorf("%w: height %d: %w", errEVMStoreUnusable, height, err)
		}
		return fmt.Errorf("no EVM persist point at height %d: %w", height, err)
	}
	bl, err := loadStoredBlock(height)
	if err != nil {
		return err
	}
	if bl.GetHeader().Height != height {
		return fmt.Errorf("block stored at %d declares height %d", height, bl.GetHeader().Height)
	}
	parent, err := loadStoredBlock(height - 1)
	if err != nil {
		return err
	}
	if !bytes.Equal(bl.GetHeader().PreviousHash.GetBytes(), parent.BlockHash.GetBytes()) {
		return fmt.Errorf("block %d does not link to block %d", height, height-1)
	}
	hash, err := bl.CalcBlockHash()
	if err != nil {
		return fmt.Errorf("cannot compute hash of block %d: %w", height, err)
	}
	if !bytes.Equal(hash.GetBytes(), bl.BlockHash.GetBytes()) {
		return fmt.Errorf("stored hash of block %d does not match its content", height)
	}
	// The snapshot can exist and still be unusable: if it was written while the
	// state had been rewound under an in-flight block application, balances no
	// longer add up to the supply the block declares, and every following block
	// is rejected on that invariant with no way out. Detect it here so startup
	// rewinds to the last height that does add up.
	delta, err := SupplyInvariantDelta(height)
	if errors.Is(err, blocks.ErrLocalStorage) {
		return fmt.Errorf("%w: reading view inputs at %d: %w", errEVMStoreUnusable, height, err)
	}
	if err != nil {
		return fmt.Errorf("cannot check supply invariant at height %d: %w", height, err)
	}
	if delta != 0 {
		return fmt.Errorf("stored state at height %d breaks the block-supply invariant by %d", height, delta)
	}
	return nil
}

// loadStoredBlock loads a block for the start-up check: a read failure wraps
// errBlockStoreUnreadable (start-up stops), a block missing or undecodable is
// an inconsistency (start-up tries a lower height).
func loadStoredBlock(height int64) (blocks.Block, error) {
	bl, found, err := blocks.LoadBlockOptional(height)
	switch {
	case errors.Is(err, blocks.ErrLocalStorage):
		return bl, fmt.Errorf("%w: %w", errBlockStoreUnreadable, err)
	case err != nil:
		return bl, fmt.Errorf("cannot load block %d: %w", height, err)
	case !found:
		return bl, fmt.Errorf("no block stored at height %d", height)
	}
	return bl, nil
}

// activateWalletFromBlock selects the wallet matching the signature schemes the
// chain is using at `height`.
func activateWalletFromBlock(height int64) {
	bl, err := blocks.LoadBlock(height)
	if err != nil {
		logger.GetLogger().Println("cannot load block", height, "to select wallet:", err)
		return
	}
	sn1, sn2, _, _, err := bl.GetSigNames()
	if err != nil {
		logger.GetLogger().Println("cannot read signature schemes from block", height, ":", err)
		return
	}
	cw, err := wallet.GetCurrentWallet(sn1, sn2)
	if err != nil {
		logger.GetLogger().Println("cannot load wallet for signature schemes of block", height, ":", err)
		return
	}
	old := wallet.GetActiveWallet()
	wallet.SetActiveWallet(cw)
	// CRYPTOIMPL-09: the wallet it replaces is not used again (start-up,
	// before any service signs; cw holds its own copy of the password).
	if old != nil && old != cw {
		old.Wipe()
	}
}

// errTipSchemesUnreadable: start-up could not install the signature schemes
// of the block it starts from (stage 2C final, M-3). Going on would verify
// under stale schemes and penalise honest relays; SetBlockHeightAfterCheck
// stops the node instead.
var errTipSchemesUnreadable = errors.New("cannot install the signature schemes of the tip block")

// errLiboqsKnownAnswer: this liboqs does not verify the known answer of a
// scheme the tip runs (stage 3E section 6). The database is sound; the
// library is not the pinned release.
var errLiboqsKnownAnswer = errors.New("the known answers of the tip block's signature schemes failed at height")

// errRegistryRollback: start-up could not undo the key-registry records of
// blocks above the height it continues from (final review I-1).
var errRegistryRollback = errors.New("cannot undo the key registry above the start height")

// errChainHeightUnreadable: start-up could not read the height of the stored
// chain (fix round 2, B). It says nothing about the chain, so it is never
// answered with the offer to delete the database.
var errChainHeightUnreadable = errors.New("cannot read the chain height")

// errEVMStoreUnusable: start-up could not use the EVM state store - not open,
// broken by a failed write, or a read failing twice (stage 2D, Task 7 fix
// round 1) - or start-up's own rewind was refused or failed (final review
// m-2), which leaves no height the state belongs to. Like errChainHeightUnreadable it says nothing about the chain:
// no rewind is proposed and the database is never offered for deletion.
var errEVMStoreUnusable = errors.New("cannot use the state store")

// errGenesisBlockMissing: block 0 is missing from a database that still holds
// a chain (HOSTSUPPLY-09). Never genesis over it, never the wipe prompt.
var errGenesisBlockMissing = errors.New("no block is stored at height 0, but the database holds a chain")

// errBlockStoreUnreadable: start-up could not read a stored block it checks
// (HOSTSUPPLY-10). Like errEVMStoreUnusable it says nothing about the chain:
// no rewind, no offer to delete the database.
var errBlockStoreUnreadable = errors.New("cannot read the stored blocks")

// errEVMJournalDamaged: the start-up walk met a damaged EVM undo journal
// record between E and F. No height below it can be reached, so no deeper
// rewind is tried; the operator runs the offline checker.
var errEVMJournalDamaged = errors.New("the state undo journal is damaged")

// startupStopMessage is the operator message for an error that stops
// start-up without the delete-the-database prompt; ok is false for every
// other error.
func startupStopMessage(err error) (msg string, ok bool) {
	switch {
	case errors.Is(err, errEVMJournalDamaged), errors.Is(err, blocks.ErrStateCommitMismatch):
		return fmt.Sprint(err, " - the node stops. Run `go run ./cmd/checkState` with the node stopped. ",
			"If it reports it could not read the database, the storage is failing: fix the disk or restore the database, then start the node again. ",
			"If it reports corruption, the EVM state cannot be trusted: delete the blockchain database (not the wallets) and resync, or restore a backup."), true
	case errors.Is(err, errEVMStoreUnusable):
		return fmt.Sprint(err, " - the node stops; the database may be sound, only unreadable right now. Check the disk and start the node again; ",
			"if it keeps failing, run `go run ./cmd/checkState` with the node stopped."), true
	case errors.Is(err, errGenesisBlockMissing):
		return fmt.Sprint(err, " - the node stops and creates no genesis over it. Restore the database from a backup, ",
			"or delete the blockchain database (not the wallets) and resync."), true
	case errors.Is(err, errBlockStoreUnreadable):
		return fmt.Sprint(err, " - the node stops; the database may be sound, only unreadable right now. Check the disk and start the node again."), true
	case errors.Is(err, errChainHeightUnreadable):
		// Neither the wipe prompt nor genesis initialisation: the database
		// may be sound, only unreadable right now.
		return fmt.Sprint(err, " - the node stops; check the database and start it again."), true
	case errors.Is(err, errRegistryRollback):
		// The registry would hold keys or scheme breaks of blocks this
		// node does not have: never run on it.
		return fmt.Sprint(err, " - the node stops; the key registry could not be read or cleaned. Check the disk and start the node again; ",
			"if it keeps failing, delete the blockchain database (not the wallets) and resync."), true
	case errors.Is(err, errLiboqsKnownAnswer):
		// Never the wipe prompt: the chain is fine, the library is not.
		return fmt.Sprint(err, " - the node stops."), true
	case errors.Is(err, errTipSchemesUnreadable):
		// Not the wipe prompt below: the database may be sound and the
		// block only unreadable to this build.
		return fmt.Sprint(err, " - the tip block is unreadable; the node will not run under stale signature schemes. Restore the database or resync."), true
	}
	return "", false
}

// survivingChain names what of a chain the database still holds without its
// block 0: a persist point of the state store, a state commit marker, or a
// stored block. An interrupted first genesis writes none of them before it
// stores block 0 (only transaction bodies and key-registry records), so it
// still reruns.
func survivingChain() (string, error) {
	blocks.StateMutex.Lock()
	e := blocks.State.Height()
	blocks.StateMutex.Unlock()
	if e >= 0 {
		return fmt.Sprintf("the state is persisted at height %d", e), nil
	}
	for _, p := range []struct {
		prefix [2]byte
		what   string
	}{
		{common.StateCommitDBPrefix, "state commit markers"},
		{common.BlockByHeightDBPrefix, "blocks indexed by height"},
		{common.BlocksDBPrefix, "stored blocks"},
	} {
		keys, err := database.MainDB.KeysAfter(p.prefix[:], nil, 1)
		if err != nil {
			return "", err
		}
		if len(keys) > 0 {
			return "it holds " + p.what, nil
		}
	}
	return "", nil
}

// lastStoredHeight reads the stored chain's height; a variable only so a test
// can fail the read.
var lastStoredHeight = blocks.LastHeightStoredInBlocks

// readGenesisIndex reads the height index entry of block 0; a variable only
// so a test can fail the read.
var readGenesisIndex = func() ([]byte, bool, error) {
	return database.MainDB.GetOptional(append(append([]byte{}, common.BlockByHeightDBPrefix[:]...), common.GetByteInt64(0)...))
}

// checkMainChain returns the height the node should start from. When the local
// tip is inconsistent it rewinds up to common.MaxStartupRewind blocks to the
// deepest consistent height; anything beyond that is left to the sync service.
// An error is returned only for genuinely unusable storage (no genesis block),
// which is the single case that still warrants wiping the database. It is paired
// with height -1 so a brand-new database falls through to genesis initialisation
// in cmd/mining rather than prompting the operator.
func checkMainChain() (int64, error) {
	// Only a database WITHOUT block 0 is a fresh node (-1: cmd/mining runs
	// genesis). A failed read, or a block 0 that is indexed but does not
	// load, is a chain we cannot read right now: re-running genesis over it
	// would overwrite its snapshots at 0 (final review m-3).
	_, found, err := readGenesisIndex()
	if err != nil {
		return -1, fmt.Errorf("%w: reading the genesis block: %v", errChainHeightUnreadable, err)
	}
	if !found {
		// HOSTSUPPLY-09: no block 0 over a store that holds a chain is not a
		// fresh node - genesis would only stop later on a FATAL that blames
		// the genesis supply. Stop here and say what was found.
		what, err := survivingChain()
		if err != nil {
			return -1, fmt.Errorf("%w: looking for a stored chain: %v", errChainHeightUnreadable, err)
		}
		if what != "" {
			return -1, fmt.Errorf("%w (%s)", errGenesisBlockMissing, what)
		}
		return -1, errors.New("cannot load genesis block: no block stored at height 0")
	}
	if _, err := blocks.LoadBlock(0); err != nil {
		return -1, fmt.Errorf("%w: loading the genesis block: %v", errChainHeightUnreadable, err)
	}

	height, err := lastStoredHeight()
	if err != nil {
		// Before the genesis check below: a failed read is not a chain of
		// height 0 whose genesis state is missing.
		return -1, fmt.Errorf("%w: %v", errChainHeightUnreadable, err)
	}
	logger.GetLogger().Println("blocks.LastHeightStoredInBlocks() height: ", height)
	if height <= 0 {
		// Only the genesis block is stored - a fresh node. Its state must
		// have been committed (stage 2D, fix round 1 M1): a crash between
		// storing block 0 and the genesis persist leaves no SC+0, and
		// genesis cannot be redone over the half-written state - the
		// operator is asked to delete the database and start again.
		if height == 0 {
			blocks.StateMutex.Lock()
			e := blocks.State.Height()
			blocks.StateMutex.Unlock()

			if err := blocks.CanRewindState(0); err != nil {
				if errors.Is(err, blocks.ErrStateCommitMismatch) {
					return -1, err
				}
				if e >= 0 || !errors.Is(err, stateDB.ErrRewindRefused) {
					return -1, fmt.Errorf("%w: %w", errEVMStoreUnusable, err)
				}
				return 0, fmt.Errorf("the genesis block is stored but its state was never committed (a stop during genesis) - delete the blockchain database and start the node again: %w", err)
			}
			if e > 0 {
				if landed, ok := rewindAtStartup(0); !ok || landed != 0 {
					return -1, fmt.Errorf("%w: could not rewind from %d to genesis", errEVMStoreUnusable, e)
				}
			}
			if err := undoRegistryAbove(0); err != nil {
				return 0, err
			}
		}
		return height, nil
	}

	// Stage 2D (design sec. 7): nothing above the EVM store's E can be
	// consistent - the walk starts at min(block tip, E).
	blocks.StateMutex.Lock()
	e := blocks.State.Height()
	blocks.StateMutex.Unlock()
	start := min(height, e)
	if start < height {
		logger.GetLogger().Println("the EVM state is persisted up to", e, "- the startup check starts there, below the block tip", height)
	}
	lowest := height - common.MaxStartupRewind
	if lowest < 1 {
		lowest = 1
	}
	targets, err := blocks.NewStateRewindTargets()
	if err != nil {
		return -1, fmt.Errorf("%w: %v", errEVMStoreUnusable, err)
	}
	for h := start; h >= lowest; h-- {
		if err := checkBlockConsistencyWith(h, targets); err != nil {
			// A store that cannot be read, or a damaged journal, is not a
			// reason to try lower heights: nothing below is reachable or
			// judged any better, and a deeper rewind would drop blocks for
			// a local fault.
			if errors.Is(err, errEVMStoreUnusable) || errors.Is(err, errBlockStoreUnreadable) {
				return -1, err
			}
			if errors.Is(err, stateDB.ErrJournalStructure) {
				return -1, fmt.Errorf("%w: %v", errEVMJournalDamaged, err)
			}
			logger.GetLogger().Println("startup consistency check failed:", err)
			continue
		}
		good := h
		if good != height || good != e {
			logger.GetLogger().Println("local chain tip inconsistent - rewinding from", height, "to", good)
			landed, ok := rewindAtStartup(good)
			if !ok {
				return -1, fmt.Errorf("%w: the start-up rewind from %d to %d was refused or failed", errEVMStoreUnusable, height, good)
			}
			good = landed
		} else {
			// A block cut short by a crash may have changed the escrow and
			// multisig pools without being stored (F3-07); a rewind does
			// this itself. A failed undo stops the start: its entries stay
			// journalled for the next one (R2-SALE-02).
			if err := transactionsPool.UndoPendingPoolsAbove(good); err != nil {
				return good, fmt.Errorf("%w: %v", errEVMStoreUnusable, err)
			}
		}
		if err := undoRegistryAbove(good); err != nil {
			return good, err
		}
		if err := installTipSchemes(good); err != nil {
			return good, err
		}
		activateWalletFromBlock(good)
		return good, nil
	}

	target := lowest - 1
	if target < 0 {
		target = 0
	}
	logger.GetLogger().Println("no consistent chain tip within", common.MaxStartupRewind,
		"blocks below", height, "- rewinding to", target, "and leaving the rest to sync")
	h, ok := rewindAtStartup(target)
	if !ok {
		return -1, fmt.Errorf("%w: the start-up rewind from %d to %d was refused or failed", errEVMStoreUnusable, height, target)
	}
	if err := undoRegistryAbove(h); err != nil {
		return h, err
	}
	if err := installTipSchemes(h); err != nil {
		return h, err
	}
	activateWalletFromBlock(h)
	return h, nil
}

// undoRegistryAbove undoes every key-registry record above the height
// start-up continues from: registrations (PM, key list, PR, PJ), scheme
// breaks (PB) and retired schemes (PS) of blocks that are not stored (final
// review I-1). Block application writes the registry before the block and
// its persist point are stored, so a fatal stop in between - a failed
// persist, StateResetFatal, a rewind's fatal stop (R12) - leaves records of a
// block this node never kept; with the tip consistent no rewind runs, and a
// start-up rewind trims only up to the pre-rewind tip. The journal is read
// only at the heights above it up to PJ+TOP, the highest journalled height
// (blocks.UnregisterPubKeysAboveStart, AUD5-3B-8): nothing when TOP is at or
// below it, the whole journal once on a database written before stage 3B.
// It runs before anything reads the registry (the tip's schemes, the
// wallet, the pools, the services). A failure stops start-up: the node
// never runs on a registry it could not clean.
func undoRegistryAbove(height int64) error {
	if err := reconcileLegacyKeys(height); err != nil {
		return fmt.Errorf("%w: reconciling legacy registrations: %w", errRegistryRollback, err)
	}
	// Older nodes wrote IX before storing the block. New writers commit them together.
	marker := []byte("PJ/I1")
	if v, found, err := database.MainDB.GetOptional(marker); err != nil {
		return fmt.Errorf("%w: reading IX migration: %w", errRegistryRollback, err)
	} else if found {
		if len(v) != 1 || v[0] != 1 {
			return fmt.Errorf("%w: invalid IX migration marker", errRegistryRollback)
		}
		return nil
	}
	prefix := common.IncludedTxDBPrefix[:]
	var after []byte
	for {
		keys, err := database.MainDB.KeysAfter(prefix, after, 512)
		if err != nil {
			return fmt.Errorf("%w: scanning IX: %w", errRegistryRollback, err)
		}
		if len(keys) == 0 {
			if err := database.MainDB.Put(marker, []byte{1}); err != nil {
				return fmt.Errorf("%w: completing IX migration: %w", errRegistryRollback, err)
			}
			return nil
		}
		var stale [][]byte
		for _, k := range keys {
			value, found, err := database.MainDB.GetOptional(k)
			if err != nil {
				return fmt.Errorf("%w: reading IX: %w", errRegistryRollback, err)
			}
			if !found || len(k) != len(prefix)+common.HashLength || len(value) != 8 || common.GetInt64FromByte(value) < 0 {
				return fmt.Errorf("%w: malformed IX %x", errRegistryRollback, k)
			}
			if common.GetInt64FromByte(value) > height {
				stale = append(stale, k)
			}
		}
		batch := database.NewBatch()
		for _, k := range stale {
			batch.Delete(k)
		}
		if err := database.MainDB.CommitBatch(batch); err != nil {
			return fmt.Errorf("%w: pruning IX: %w", errRegistryRollback, err)
		}
		after = keys[len(keys)-1]
	}
}

// installTipSchemes installs the signature schemes of the stored block at
// height, the one start-up continues from.
//
// Then it checks this liboqs against the known answers of both (stage 3E
// section 6, CRYPTOIMPL-05) and of the schemes retired by height (ruling
// R16): cmd/mining checked the compiled defaults before the wallet loaded,
// and a chain may run other schemes.
func installTipSchemes(height int64) error {
	if err := blocks.SetEncryptionFromBlock(height); err != nil {
		return fmt.Errorf("%w %d: %v", errTipSchemesUnreadable, height, err)
	}
	// Ruling R16: and of every scheme the chain retired by the tip (an
	// address reveal and the fork gate verify under them). The registry is
	// clean above height here (undoRegistryAbove ran first); a failed read
	// stops start-up as the registry rollback's does.
	names, err := blocks.KnownAnswerSchemesAsOf(height, common.SigName(), common.SigName2())
	if err != nil {
		return fmt.Errorf("%w %d: %v", errRegistryRollback, height, err)
	}
	if err := tipKnownAnswers(names...); err != nil {
		return fmt.Errorf("%w %d: %v", errLiboqsKnownAnswer, height, err)
	}
	return nil
}

// tipKnownAnswers is oqs.EnsureSchemesInForce (memoised) with one line
// naming the schemes checked, as at genesis (oqs.CheckSchemes); a variable
// only so a test can watch and fail it.
var tipKnownAnswers = func(schemes ...string) error { return oqs.CheckSchemes(os.Stderr, schemes...) }

func SetBlockHeightAfterCheck() {
	height, err := checkMainChain()
	if msg, stop := startupStopMessage(err); stop {
		logger.GetLogger().Fatal(msg)
	}
	// height < 0 means there is no chain in the database at all - a brand-new
	// node, which cmd/mining initialises from genesis. Only a database that has
	// content but cannot be used reaches the destructive prompt below.
	if err != nil && height >= 0 {
		logger.GetLogger().Println(err)
		// Get home directory
		homePath, err := os.UserHomeDir()
		if err != nil {
			logger.GetLogger().Fatal("failed to get home directory:", err)
		}
		fmt.Print("Should db with blockchain state should be removed and sync from beginning? Yes/[No]: ")
		reader := bufio.NewReader(os.Stdin)
		answer, _ := reader.ReadString('\n')
		logger.GetLogger().Println(answer)
		if len(answer) > 0 && (answer[0] == 'Y' || answer[0] == 'y') {
			// remove database related to blockckchain, NOT wallets
			os.RemoveAll(homePath + common.DefaultBlockchainHomePath)
			logger.GetLogger().Fatal("DB files related to chain was removed. run mining once more and sync with other nodes. wrong data stored in db")
		} else {
			logger.GetLogger().Fatal("DB files related to chain was NOT removed. Please run mining once more and sync with other nodes.")
		}
		return
	}
	common.SetHeight(height)
}
