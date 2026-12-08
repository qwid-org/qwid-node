package blocks

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/blake2b"
	"github.com/qwid-org/qwid-node/database"
)

// ComputeStateRoot hashes the consensus state - accounts, staking, DEX and
// EVM - in a canonical order (S3-05). It is what a block's StateRoot commits
// to: the producer stamps the root of its state after the parent block, and
// every validator compares it with its own before applying the block.
//
// Only consensus-relevant fields are hashed. Histories (transaction index
// counters, EVM preimages) and wall-clock stamps are left out: they are
// bookkeeping, and staking details carry time.Now() values (LastUpdated) that
// differ between nodes by design.
//
// Producer eligibility is consensus, so its inputs are in (audit 2026-12-04
// M9): each non-empty delegated account's StakeChangedAt, which breaks ties
// between equal totals in IsTop128StakingNode, and, per staker, the positive
// deposits per height inside the maturity window (parentHeight -
// MinNumberOfBlocksInStake, parentHeight] - exactly what ProducerStakeMatured
// subtracts for the block after parentHeight (account.MaturityWindowDeposits).
// Stage 2C: every account's pending policy (PendingTransactionDelay,
// PendingMultiSignNumber, PendingMultiSignAddresses, PolicyPendingHeight);
// each non-empty delegated account's stored Operator,
// PendingOperator and PendingSince (account.OperatorAt reads them), and its
// RANDAO commitment (RandCommit, RandCommitHeight - the account's, GOV-03).
// The rest of the staking detail log (rewards, withdrawals, older deposits,
// the folded aggregate at key 0) stays out. parentHeight is the height of the
// block whose resulting state is hashed: the producer passes its lastBlock's
// height, VerifyStateRoot the block's height - 1, the state commit marker the
// height it commits.
func ComputeStateRoot(parentHeight int64) (common.Hash, error) {
	StateMutex.Lock()
	defer StateMutex.Unlock()
	return computeStateRootLocked(parentHeight)
}

// computeStateRootLocked is ComputeStateRoot for a caller holding StateMutex
// (exclusively: every store call, reads included, needs it - store contract 2).
// A failed read of the EVM root is a local fault (ErrLocalStorage).
func computeStateRootLocked(parentHeight int64) (common.Hash, error) {
	evmRoot, err := State.EVMRoot()
	if err != nil {
		return common.Hash{}, fmt.Errorf("%w: EVM root: %v", ErrLocalStorage, err)
	}
	return computeStateRootWithEVMRoot(parentHeight, evmRoot, nil)
}

// computeStateRootWithEVMRoot is the one root body (stage 2D): the native
// sections, then the EVM section, which is the contract-tree root of the EVM
// store (bytes("evm") || u64(32) || evmRoot). It takes no StateMutex. With
// dump set it also writes every hashed field, one per line - the same walk,
// so a dump always shows exactly what the root covers.
func computeStateRootWithEVMRoot(parentHeight int64, evmRoot common.Hash, dump io.Writer) (common.Hash, error) {
	h, err := blake2b.New256(nil)
	if err != nil {
		return common.Hash{}, err
	}
	w := rootWriter{h: h, dump: dump}
	writeNativeSections(w, parentHeight)
	w.section("evm")
	w.bytes(evmRoot[:])
	return common.GetHashFromBytes(h.Sum(nil)), nil
}

// writeNativeSections writes the accounts, staking and DEX sections.
func writeNativeSections(w rootWriter, parentHeight int64) {
	w.section("accounts")
	account.AccountsRWMutex.RLock()
	accs := account.Accounts.AllAccounts
	w.i64(int64(len(accs)))
	for _, k := range sortedAddrKeys(accs) {
		a := accs[k]
		w.bytes(k[:])
		w.i64(a.Balance)
		w.i64(a.TransactionDelay)
		w.i64(int64(a.MultiSignNumber))
		w.i64(int64(len(a.MultiSignAddresses)))
		for _, m := range a.MultiSignAddresses {
			w.bytes(m[:])
		}
		w.bytes(a.RecoveryCommit[:])
		w.bytes(a.RecoveryPendingCommit[:])
		w.i64(a.RecoveryPendingHeight)
		w.bytes(a.SpareCommit[:])
		w.bytes(a.SparePendingCommit[:])
		// Stage 2C: the pending policy, every field, the signers
		// length-prefixed (all zero when nothing is pending).
		w.i64(a.PendingTransactionDelay)
		w.i64(int64(a.PendingMultiSignNumber))
		w.i64(int64(len(a.PendingMultiSignAddresses)))
		for _, m := range a.PendingMultiSignAddresses {
			w.bytes(m[:])
		}
		w.i64(a.PolicyPendingHeight)
	}
	w.section("recovery-binds")
	binds := account.Accounts.RecoveryBinds
	w.i64(int64(len(binds)))
	for _, k := range account.SortRecoveryBindKeys(binds) {
		b := binds[k]
		w.bytes(k[:])
		w.bytes(b.Identity[:])
		w.bytes(b.Payload[:])
		w.i64(b.Height)
	}
	account.AccountsRWMutex.RUnlock()

	w.section("staking")
	account.StakingRWMutex.RLock()
	nonEmpty := 0
	for id := range account.StakingAccounts {
		if len(account.StakingAccounts[id].AllStakingAccounts) > 0 {
			nonEmpty++
		}
	}
	w.i64(int64(nonEmpty))
	for id := range account.StakingAccounts {
		all := account.StakingAccounts[id].AllStakingAccounts
		// An account without entries is skipped with its account-level
		// fields: entries are never deleted (an unstake to zero keeps its
		// entry), so it is an account nobody ever staked in, whose
		// operator, pending change and RANDAO commitment are zero by
		// construction.
		if len(all) == 0 {
			continue
		}
		w.i64(int64(id))
		// M9: the tie-break of equal delegated totals (IsTop128StakingNode).
		w.i64(account.StakingAccounts[id].StakeChangedAt)
		// Stage 2C (GOV-02): the stored operator and its recorded change,
		// fixed-size fields.
		w.bytes(account.StakingAccounts[id].Operator[:])
		w.bytes(account.StakingAccounts[id].PendingOperator[:])
		w.i64(account.StakingAccounts[id].PendingSince)
		// Stage 2C (GOV-03): the account's RANDAO commitment.
		w.bytes(account.StakingAccounts[id].RandCommit[:])
		w.i64(account.StakingAccounts[id].RandCommitHeight)
		w.i64(int64(len(all)))
		for _, k := range sortedAddrKeys(all) {
			sa := all[k]
			w.bytes(k[:])
			w.i64(sa.StakedBalance)
			w.i64(sa.StakingRewards)
			w.i64s(sa.LockedAmount)
			w.i64s(sa.ReleasePerBlock)
			w.i64s(sa.LockedInitBlock)
			// Stage 2C: each lock's sender and slot mask, in lock order.
			w.i64(int64(len(sa.LockedAmount)))
			for i := range sa.LockedAmount {
				sender := sa.LockSenderOf(i)
				w.bytes(sender[:])
				w.i64(int64(sa.LockSlotsOf(i)))
			}
			w.bytes(sa.DelegatedAccount[:])
			w.bool(sa.OperationalAccount)
			w.i64(sa.OperationalSince)
			w.i64(sa.LastStakeHeight)
			// M9: the deposits ProducerStakeMatured (and attester
			// eligibility) subtract for the block after parentHeight.
			deposits := account.MaturityWindowDeposits(sa, parentHeight, common.MinNumberOfBlocksInStake)
			w.i64(int64(len(deposits)))
			for _, d := range deposits {
				w.i64(d.Height)
				w.i64(d.Amount)
			}
		}
	}
	account.StakingRWMutex.RUnlock()

	w.section("dex")
	account.DexRWMutex.RLock()
	dex := account.DexAccounts.AllDexAccounts
	w.i64(int64(len(dex)))
	for _, k := range sortedAddrKeys(dex) {
		d := dex[k]
		w.bytes(k[:])
		w.i64(d.CoinPool)
		w.i64(d.TokenPool)
		w.i64(d.TokenPrice)
		w.i64(int64(len(d.Balances)))
		for _, owner := range sortedAddrKeys(d.Balances) {
			w.bytes(owner[:])
			w.i64(d.Balances[owner].CoinBalance)
			w.i64(d.Balances[owner].TokenBalance)
		}
	}
	account.DexRWMutex.RUnlock()

}

// ErrStateRootMismatch is VerifyStateRoot's answer for a block whose declared
// state root is not the root of the state we hold; any other error of
// VerifyStateRoot is a failure to compute ours.
var ErrStateRootMismatch = errors.New("state root mismatch")

// VerifyStateRoot checks a block's StateRoot against this node's current
// state, which must be the state after the block's parent. Height 0 has no
// parent state and carries none.
func VerifyStateRoot(block Block) error {
	if block.GetHeader().Height == 0 {
		return nil
	}
	ours, err := ComputeStateRoot(block.GetHeader().Height - 1)
	if err != nil {
		return err
	}
	dumpStateIfAsked(block.GetHeader().Height, false)
	if !bytes.Equal(ours.GetBytes(), block.GetHeader().StateRoot.GetBytes()) {
		dumpStateIfAsked(block.GetHeader().Height, true)
		return fmt.Errorf("%w: block %d state root %x does not match our state %x", ErrStateRootMismatch, block.GetHeader().Height,
			block.GetHeader().StateRoot.GetBytes()[:8], ours.GetBytes()[:8])
	}
	return nil
}

// State dumps for diagnosing a state root mismatch. On a mismatch the state
// the block was checked against is written to the log directory as
// state-<height>-mismatch.txt (once per height); with QWID_STATE_DUMP_DIR set,
// the state before every verified block is written there as state-<height>.txt,
// so a diverged node can be diffed against a healthy one at the same height.
// The EVM part is the evmRoot and the slots and records changed since the
// store's last persist point E (printed), in a fixed order (stage 2D): the
// whole EVM state no longer lives in memory. Compare the evmRoot lines first:
// two nodes at one height may stand on different persist points (a live
// node persists every block, a syncing one per batch), so their change
// lists differ even when their states agree; the lists are comparable only
// between dumps with the same E.
var (
	dumpedMismatch   = map[int64]bool{}
	dumpedMismatchMu sync.Mutex
)

func dumpStateIfAsked(height int64, mismatch bool) {
	dir := os.Getenv("QWID_STATE_DUMP_DIR")
	name := fmt.Sprintf("state-%d.txt", height)
	if mismatch {
		dumpedMismatchMu.Lock()
		done := dumpedMismatch[height]
		dumpedMismatch[height] = true
		dumpedMismatchMu.Unlock()
		if done {
			return
		}
		if dir == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return
			}
			dir = filepath.Join(home, ".qwid", "logs")
		}
		name = fmt.Sprintf("state-%d-mismatch.txt", height)
	} else if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	bw := bufio.NewWriter(f)
	// Stage 2D: the EVM section is the evmRoot and the overlay's changed
	// slot and record keys (against the stored state of E), not every slot.
	StateMutex.Lock()
	evmRoot, err := State.EVMRoot()
	if err == nil {
		fmt.Fprintf(bw, "evmRoot %x\nevm changes since the stored height %d:\n", evmRoot.GetBytes(), State.Height())
		err = State.WriteChanges(bw)
	}
	StateMutex.Unlock()
	if err != nil {
		fmt.Fprintf(bw, "evm state unreadable: %v\n", err)
		_ = bw.Flush()
		return
	}
	root, _ := computeStateRootWithEVMRoot(height-1, evmRoot, bw)
	fmt.Fprintf(bw, "root %x\n", root.GetBytes())
	_ = bw.Flush()
}

// Stage 3F (design 3.2): the state root is the hash of two sections, the
// native tree's root and the EVM store's contract-tree root, each written as
// rootWriter.bytes writes a field: u64(len) little-endian, then the bytes.
// Unused until the storage switch (stage 3F Task 23).
const (
	StateRootNativeSection = "native"
	StateRootEVMSection    = "evm"
)

// StateRootOf is H(bytes("native") || bytes(nativeRoot) || bytes("evm") ||
// bytes(evmRoot)), bytes(b) = u64(len(b)) little-endian || b: a function of
// the state alone, no height.
func StateRootOf(nativeRoot, evmRoot common.Hash) common.Hash {
	h, _ := blake2b.New256(nil)
	w := rootWriter{h: h}
	w.bytes([]byte(StateRootNativeSection))
	w.bytes(nativeRoot[:])
	w.bytes([]byte(StateRootEVMSection))
	w.bytes(evmRoot[:])
	var out common.Hash
	copy(out[:], h.Sum(nil))
	return out
}

// rootWriter writes length-delimited fields, and every variable-length list is
// preceded by its count (AUD-FINAL M1), so the encoding is prefix-free: two
// different states can never produce the same byte stream. With dump set it also writes
// each field as a text line.
type rootWriter struct {
	h    hash.Hash
	dump io.Writer
}

func (w rootWriter) bytes(b []byte) {
	w.h.Write(common.GetByteInt64(int64(len(b))))
	w.h.Write(b)
	if w.dump != nil {
		fmt.Fprintf(w.dump, "b %x\n", b)
	}
}
func (w rootWriter) i64(v int64) {
	w.h.Write(common.GetByteInt64(v))
	if w.dump != nil {
		fmt.Fprintf(w.dump, "i %d\n", v)
	}
}
func (w rootWriter) section(s string) {
	if w.dump != nil {
		fmt.Fprintf(w.dump, "## %s\n", s)
	}
	w.bytes([]byte(s))
}
func (w rootWriter) bool(v bool) {
	if v {
		w.i64(1)
	} else {
		w.i64(0)
	}
}
func (w rootWriter) i64s(vs []int64) {
	w.i64(int64(len(vs)))
	for _, v := range vs {
		w.i64(v)
	}
}

func sortedAddrKeys[V any](m map[[common.AddressLength]byte]V) [][common.AddressLength]byte {
	keys := make([][common.AddressLength]byte, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return bytes.Compare(keys[i][:], keys[j][:]) < 0 })
	return keys
}

// Crash consistency (S9-03, stage 2D). The state commit marker SC+height is
// the root of the state after block height. It is written in the EVM persist
// batch (PersistEVMState), the last write of a persist point, after the
// accounts, staking and DEX snapshots; start-up accepts a height only if the
// marker exists and the loaded state hashes to it.

// VerifyStateCommit checks the live state against SC+height.
func VerifyStateCommit(height int64) error {
	StateMutex.Lock()
	evmRoot, err := State.EVMRoot()
	StateMutex.Unlock()
	if err != nil {
		return fmt.Errorf("%w: EVM root: %v", ErrLocalStorage, err)
	}
	return VerifyStateCommitWithEVMRoot(height, evmRoot)
}

// VerifyStateCommitWithEVMRoot checks the loaded native state of height with
// evmRoot as its EVM section against SC+height.
func VerifyStateCommitWithEVMRoot(height int64, evmRoot common.Hash) error {
	want, err := database.MainDB.Get(stateCommitKey(height))
	if err != nil || len(want) != common.HashLength {
		return fmt.Errorf("height %d was never committed (no state commit marker)", height)
	}
	root, err := computeStateRootWithEVMRoot(height, evmRoot, nil)
	if err != nil {
		return err
	}
	if !bytes.Equal(root.GetBytes(), want) {
		return fmt.Errorf("stored state at height %d does not match its commit marker", height)
	}
	return nil
}

func stateCommitKey(height int64) []byte {
	return append(common.StateCommitDBPrefix[:], common.GetByteInt64(height)...)
}
