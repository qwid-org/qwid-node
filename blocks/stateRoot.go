package blocks

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"github.com/qwid-org/qwid-node/account"
	"hash"
	"io"
	"os"
	"path/filepath"
	"sort"

	"sync"
	"time"

	"github.com/qwid-org/qwid-node/common"

	"github.com/qwid-org/qwid-node/crypto/blake2b"
)

// ComputeStateRoot hashes the consensus state - accounts, staking, DEX and
// EVM - in a canonical order (S3-05). It is what a block's StateRoot commits
// to: the producer stamps the root of its state after the parent block, and
// every validator compares it with its own before applying the block.
//
// The native account and staking sections commit canonical record values.
// Eligibility windows are evaluated by readers of the stored schedules.
func ComputeStateRoot() (common.Hash, error) {
	StateMutex.Lock()
	defer StateMutex.Unlock()
	return computeStateRootLocked()
}

// computeStateRootLocked is ComputeStateRoot for a caller holding StateMutex
// (exclusively: every store call, reads included, needs it - store contract 2).
// A failed read of the EVM root is a local fault (ErrLocalStorage).
func computeStateRootLocked() (common.Hash, error) {
	evmRoot, err := State.EVMRoot()
	if err != nil {
		return common.Hash{}, fmt.Errorf("%w: EVM root: %v", ErrLocalStorage, err)
	}
	native, err := State.NativeRoot()
	if err != nil {
		return common.Hash{}, fmt.Errorf("%w: native root: %v", ErrLocalStorage, err)
	}
	return StateRootOf(native, evmRoot), nil
}

// ErrStateRootMismatch is VerifyStateRoot's answer for a block whose declared
// state root is not the root of the state we hold; any other error of
// VerifyStateRoot is a failure to compute ours.
var ErrStateRootMismatch = errors.New("state root mismatch")

// VerifyStateRoot checks a block's StateRoot against this node's current
// state, which must be the state after the block's parent. Height 0 has no
// parent state and carries none. It writes the diagnostics below for any
// block; block application dumps a mismatch only for an eligible producer's
// block (verifyStateRoot with its own predicate).
func VerifyStateRoot(block Block) error {
	return verifyStateRoot(block, func() bool { return true })
}

// CheckParentStateRoot compares the live state for peer attribution without writing diagnostics.
func CheckParentStateRoot(block Block) error { return verifyStateRoot(block, nil) }

// ParentStateMismatch carries the computed root for short-lived refusal accounting.
type ParentStateMismatch struct {
	LocalRoot common.Hash
	height    int64
	declared  common.Hash
}

func (e *ParentStateMismatch) Error() string {
	return fmt.Sprintf("%v: block %d state root %x does not match our state %x", ErrStateRootMismatch, e.height, e.declared[:8], e.LocalRoot[:8])
}
func (e *ParentStateMismatch) Unwrap() error { return ErrStateRootMismatch }

// verifyStateRoot compares block's StateRoot with our state. With
// dumpMismatch nil it writes nothing; otherwise it writes the opt-in
// pre-block dump and, on a mismatch, the mismatch dump when dumpMismatch()
// holds (a local fault while asking: no dump). The answer never depends on
// dumpMismatch.
func verifyStateRoot(block Block, dumpMismatch func() bool) error {
	if block.GetHeader().Height == 0 {
		return nil
	}
	ours, err := ComputeStateRoot()
	if err != nil {
		return err
	}
	if dumpMismatch != nil {
		dumpStateIfAsked(block.GetHeader().Height, false)
	}
	if !bytes.Equal(ours.GetBytes(), block.GetHeader().StateRoot.GetBytes()) {
		var dump bool
		if dumpMismatch != nil && GuardLocalFault(func() { dump = dumpMismatch() }) == nil && dump {
			dumpStateIfAsked(block.GetHeader().Height, true)
		}
		return &ParentStateMismatch{LocalRoot: ours, height: block.GetHeader().Height, declared: block.GetHeader().StateRoot}
	}
	return nil
}

// State dumps for diagnosing a state root mismatch. On a mismatch the state
// the block was checked against is written to the log directory as
// state-<height>-mismatch.txt - by block application only for a block whose
// producer passes the operator and eligibility rules, and once, at a height
// above every one this process dumped before, so no file is ever rewritten
// (R2-NETWORK-02: a stake-less key cannot make the node write; after a
// rewind a lower height is dumped again only after a restart); with
// QWID_STATE_DUMP_DIR set,
// the state before every verified block is written there as state-<height>.txt,
// so a diverged node can be diffed against a healthy one at the same height.
// The EVM part is the evmRoot and the slots and records changed since the
// store's last persist point E (printed), in a fixed order (stage 2D): the
// whole EVM state no longer lives in memory. Compare the evmRoot lines first:
// two nodes at one height may stand on different persist points (a live
// node persists every block, a syncing one per batch), so their change
// lists differ even when their states agree; the lists are comparable only
// between dumps with the same E. R2-NETWORK-02: a mismatch dump holds at
// most maxMismatchDumpBytes of state (then a line saying it was cut, and the
// roots), the directory keeps the newest keptMismatchDumps of them, and the
// logger's daily cleanup removes those older than 7 days.
var (
	maxMismatchDumpBytes  int64 = 16 << 20
	keptMismatchDumps           = 4
	highestDumpedMismatch int64 = -1
	lastMismatchTime      time.Time
	dumpedMismatchMu      sync.Mutex
)

func dumpStateIfAsked(height int64, mismatch bool) {
	dir := os.Getenv("QWID_STATE_DUMP_DIR")
	name := fmt.Sprintf("state-%d.txt", height)
	if mismatch {
		dumpedMismatchMu.Lock()
		done := height <= highestDumpedMismatch || time.Since(lastMismatchTime) < time.Minute
		if !done {
			highestDumpedMismatch = height
			lastMismatchTime = time.Now()
		}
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
	var out io.Writer = bw
	bound := &dumpBound{w: bw, left: maxMismatchDumpBytes}
	if mismatch {
		out = bound
		defer pruneMismatchDumps(dir, name)
	}
	// Stage 2D: the EVM section is the evmRoot and the overlay's changed
	// slot and record keys (against the stored state of E), not every slot.
	StateMutex.Lock()
	evmRoot, err := State.EVMRoot()
	nativeRoot, nerr := State.NativeRoot()
	if err == nil && nerr == nil {
		totals := account.Totals()
		fmt.Fprintf(out, "evmRoot %x\nnativeRoot %x\ntotals balances=%d staked=%d rewards=%d\n", evmRoot.GetBytes(), nativeRoot.GetBytes(), totals.Balances, totals.Staked, totals.Rewards)
		changes, changeErr := State.Native().ChangedRecords()
		err = changeErr
		for _, c := range changes {
			if bound.cut {
				break
			}
			if c.Value == nil {
				fmt.Fprintf(out, "%02x %x deleted\n", c.Key[0], c.Key[1:])
			} else {
				fmt.Fprintf(out, "%02x %x = %x\n", c.Key[0], c.Key[1:], c.Value)
			}
		}
		if err == nil && !bound.cut {
			fmt.Fprintf(out, "evm changes since the stored height %d:\n", State.Height())
			err = State.WriteChanges(out)
		}
	}
	StateMutex.Unlock()
	if bound.cut {
		if errors.Is(err, errDumpBound) {
			err = nil
		}
		fmt.Fprintf(bw, "\nstate dump cut at %d bytes\n", maxMismatchDumpBytes)
	}
	if err != nil || nerr != nil {
		fmt.Fprintf(bw, "state dump incomplete: %v\n", errors.Join(err, nerr))
		_ = bw.Flush()
		return
	}
	fmt.Fprintf(bw, "section native\n%x\nsection evm\n%x\n", nativeRoot, evmRoot)
	root := StateRootOf(nativeRoot, evmRoot)
	fmt.Fprintf(bw, "root %x\n", root.GetBytes())
	_ = bw.Flush()
}

// dumpBound passes at most left bytes to w, then refuses with errDumpBound.
type dumpBound struct {
	w    io.Writer
	left int64
	cut  bool
}

var errDumpBound = errors.New("state dump size bound reached")

func (d *dumpBound) Write(p []byte) (int, error) {
	if int64(len(p)) <= d.left {
		n, err := d.w.Write(p)
		d.left -= int64(n)
		return n, err
	}
	n, _ := d.w.Write(p[:d.left])
	d.left, d.cut = 0, true
	return n, errDumpBound
}

// pruneMismatchDumps keeps the dump just written and the newest
// keptMismatchDumps-1 other mismatch dumps in dir, by modification time.
func pruneMismatchDumps(dir, written string) {
	files, err := filepath.Glob(filepath.Join(dir, "state-*-mismatch.txt"))
	if err != nil {
		return
	}
	type dump struct {
		path string
		mod  time.Time
	}
	var older []dump
	for _, p := range files {
		if filepath.Base(p) == written {
			continue
		}
		if fi, err := os.Stat(p); err == nil {
			older = append(older, dump{p, fi.ModTime()})
		}
	}
	sort.Slice(older, func(i, j int) bool {
		if !older[i].mod.Equal(older[j].mod) {
			return older[i].mod.After(older[j].mod)
		}
		return older[i].path > older[j].path
	})
	for i := keptMismatchDumps - 1; i < len(older); i++ {
		_ = os.Remove(older[i].path)
	}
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

type rootWriter struct{ h hash.Hash }

func (w rootWriter) bytes(b []byte) {
	w.h.Write(common.GetByteInt64(int64(len(b))))
	w.h.Write(b)
}

// VerifyStateCommit checks the live state against SC+height.
func VerifyStateCommit(height int64) error {
	got, err := ComputeStateRoot()
	if err != nil {
		return err
	}
	want, err := readStateCommit(height)
	if err != nil {
		return err
	}
	if got != want.root {
		return fmt.Errorf("stored state at height %d does not match its commit marker", height)
	}
	return checkCommittedBlock(height, want.block)
}

func stateCommitKey(height int64) []byte {
	return append(common.StateCommitDBPrefix[:], common.GetByteInt64(height)...)
}
