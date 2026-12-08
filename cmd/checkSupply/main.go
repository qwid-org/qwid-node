// Command checkSupply compares retained NW supply totals with stored blocks.
// With no arguments it checks all retained heights in order. With two heights
// it reports every height in the range, including missing view records.
// The diff subcommand compares account balances at two rewindable heights.
package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/internal/chainparams"
)

// loadChainParams applies the chain parameters of the genesis config at path.
func loadChainParams(path string) error {
	_, err := chainparams.ApplyGenesisFile(path)
	return err
}

// exitStatus is the tool's exit status after failed heights could not be
// read or decoded: any is an incomplete run.
func exitStatus(failed int) int {
	if failed > 0 {
		return 1
	}
	return 0
}

// scanRange evaluates every height of [from, to] with eval, printing a verdict
// per height (OK or BAD) or the reason it could not be read, and returns how
// many heights could not be read.
func scanRange(from, to int64, eval func(int64) (snapshot, error), out io.Writer) int {
	failed := 0
	prev := int64(0)
	for h := from; h <= to; h++ {
		s, err := eval(h)
		if err != nil {
			fmt.Fprintln(out, err)
			if !errors.Is(err, errNotKept) {
				failed++
			}
			continue
		}
		mark := "OK "
		if s.delta != 0 {
			mark = "BAD"
		}
		fmt.Fprintf(out, "%s %s (change vs previous: %+d)\n", mark, s, s.delta-prev)
		prev = s.delta
	}
	return failed
}

type snapshot struct {
	height   int64
	accounts int64
	staked   int64
	rewarded int64
	blockFee int64
	supply   int64
	delta    int64
}

func (s snapshot) String() string {
	return fmt.Sprintf("h=%d accounts=%d staked=%d rewarded=%d blockFee=%d supply=%d delta=%d",
		s.height, s.accounts, s.staked, s.rewarded, s.blockFee, s.supply, s.delta)
}

var errNotKept = errors.New("totals not kept")

// at loads the stored state for a height and evaluates the invariant.
func at(height int64) (snapshot, error) {
	s := snapshot{height: height}
	var totals account.SupplyTotals
	var kept bool
	if err := blocks.GuardLocalFault(func() { totals, kept = account.TotalsAt(height) }); err != nil {
		return s, err
	}
	if !kept {
		return s, fmt.Errorf("height %d: %w", height, errNotKept)
	}
	block, err := blocks.LoadBlock(height)
	if err != nil {
		return s, fmt.Errorf("cannot load block %d: %w", height, err)
	}
	s.accounts = totals.Balances
	s.staked, s.rewarded = totals.Staked, totals.Rewards
	s.blockFee = block.BlockFee
	s.supply = block.GetBlockSupply()
	s.delta = s.accounts + s.staked + s.rewarded + s.blockFee - s.supply
	return s, nil
}

// balancesAt returns a copy of the account balances stored for a height.
func balancesAt(height int64) (map[[common.AddressLength]byte]int64, error) {
	store, err := stateDB.OpenStore(stateDB.NewDBBackend(database.MainDB))
	if err != nil {
		return nil, err
	}
	if _, _, _, err := store.PrepareRewind(height); err != nil {
		return nil, fmt.Errorf("balances at height %d are unavailable: %w", height, err)
	}
	return account.BalancesFromStore(store.Native())
}

// diffHeights prints every account whose balance differs between two snapshots.
func diffHeights(h1, h2 int64) error {
	b1, err := balancesAt(h1)
	if err != nil {
		return err
	}
	b2, err := balancesAt(h2)
	if err != nil {
		return err
	}
	seen := map[[common.AddressLength]byte]bool{}
	total := int64(0)
	n := 0
	report := func(a [common.AddressLength]byte) {
		if seen[a] {
			return
		}
		seen[a] = true
		if b1[a] == b2[a] {
			return
		}
		n++
		total += b2[a] - b1[a]
		fmt.Printf("  %x: %d -> %d (%+d)\n", a[:8], b1[a], b2[a], b2[a]-b1[a])
	}
	for a := range b1 {
		report(a)
	}
	for a := range b2 {
		report(a)
	}
	fmt.Printf("accounts differing between %d and %d: %d, net change %+d\n", h1, h2, n, total)
	return nil
}

func main() {
	path, err := chainparams.DefaultGenesisPath()
	if err == nil {
		err = loadChainParams(path)
	}
	if err != nil {
		fmt.Println("cannot read the chain parameters from genesis.json:", err)
		os.Exit(1)
	}

	secondary := filepath.Join(os.TempDir(), "qwid-checksupply-secondary")
	if err := database.InitDBReadOnly(secondary); err != nil {
		fmt.Println("cannot open database:", err)
		os.Exit(1)
	}
	defer database.CloseDB()

	top, err := blocks.LastHeightStoredInBlocks()
	if err != nil || top < 0 {
		fmt.Println("cannot determine last stored block height:", err)
		os.Exit(1)
	}
	fmt.Printf("last stored block height: %d\n", top)

	// Diff mode: which accounts changed between two stored snapshots.
	if len(os.Args) >= 4 && os.Args[1] == "diff" {
		h1, err1 := strconv.ParseInt(os.Args[2], 10, 64)
		h2, err2 := strconv.ParseInt(os.Args[3], 10, 64)
		if err1 != nil || err2 != nil {
			fmt.Println("usage: checkSupply diff <height1> <height2>")
			os.Exit(1)
		}
		if err := diffHeights(h1, h2); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	// Explicit range: linear scan, printing every height.
	if len(os.Args) >= 3 {
		from, err1 := strconv.ParseInt(os.Args[1], 10, 64)
		to, err2 := strconv.ParseInt(os.Args[2], 10, 64)
		if err1 != nil || err2 != nil || from < 0 || to < from {
			fmt.Println("usage: checkSupply [fromHeight toHeight]")
			os.Exit(1)
		}
		if to > top {
			to = top
		}
		if failed := scanRange(from, to, at, os.Stdout); failed > 0 {
			fmt.Printf("%d height(s) could not be read or decoded: the scan is incomplete\n", failed)
			database.CloseDB()
			os.Exit(exitStatus(failed))
		}
		return
	}

	if err := scanKept(top, database.MainDB.KeysAfter, at, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func scanKept(top int64, page func([]byte, []byte, int) ([][]byte, error), eval func(int64) (snapshot, error), out io.Writer) error {
	var after []byte
	count := 0
	last := int64(-1)
	for {
		keys, err := page(common.NativeViewDBPrefix[:], after, 256)
		if err != nil {
			return err
		}
		if len(keys) == 0 {
			break
		}
		for _, k := range keys {
			if len(k) != 10 || binary.BigEndian.Uint64(k[2:]) > math.MaxInt64 {
				return fmt.Errorf("invalid NW key %x", k)
			}
			h := int64(binary.BigEndian.Uint64(k[2:]))
			if h > top {
				return fmt.Errorf("NW height %d above last stored block %d", h, top)
			}
			if h <= last {
				return fmt.Errorf("NW height %d out of order after %d", h, last)
			}
			if h > 0 && last < h-1 {
				fmt.Fprintf(out, "heights %d..%d: totals not kept\n", last+1, h-1)
			}
			last = h
			s, err := eval(h)
			if err != nil {
				return err
			}
			count++
			if s.delta != 0 {
				fmt.Fprintf(out, "first supply mismatch: %s\n", s)
				return nil
			}
			fmt.Fprintln(out, s)
		}
		after = keys[len(keys)-1]
	}
	if last < top {
		fmt.Fprintf(out, "heights %d..%d: totals not kept\n", last+1, top)
	}
	fmt.Fprintf(out, "checked %d retained heights through block %d\n", count, top)
	return nil
}
