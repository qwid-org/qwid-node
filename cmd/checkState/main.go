// Command checkState checks the EVM and native state a node stored in its database
// (stage 2D, design sec. 7): every storage root is recomputed from the slot
// values with the naive reference and compared with the records and the
// stored tree nodes (each re-hashed); the contract root with EM and the
// contract-tree nodes; the token index and the code keys against the
// records; the undo journal from the stored height E down to the floor F,
// each record undone in memory against the root it names. The node itself
// trusts the tree nodes it reads, so this is the only detector of a
// corrupted EVM key.
//
// Usage (with the node STOPPED):
//
//	go run ./cmd/checkState                         # the node's database (~/.qwid/db/blockchain)
//	go run ./cmd/checkState -db /path/to/db         # another database directory
//	go run ./cmd/checkState -journal=false          # journal structure only, no replay
//	go run ./cmd/checkState -journal-depth 128      # replay only the newest 128 records
//
// It opens the database read-only and writes nothing to it. It does NOT
// detect a running node: run it only while the node is stopped. Beside a
// live node a read-only open sees one point in time, misses every later
// write and can fail reading files the node compacted away - such failures
// are reported as an incomplete check, never as corruption. The journal
// replay costs O(records x contracts) hashing: on a large state limit it
// with -journal-depth or skip it with -journal=false.
//
// Output: one line per corrupted key, then a RESULT line naming the replay
// mode. Exit status (as cmd/scanChain): 0 the store is sound, 2 corruption
// found, 1 the check could not run or could not read part of the store
// (incomplete).
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/database"
)

func main() {
	dbPath := flag.String("db", "", "database directory (default: the node's, ~/.qwid/db/blockchain)")
	journal := flag.Bool("journal", true, "replay the undo journal against the roots it names (false: check its structure only)")
	depth := flag.Int("journal-depth", 0, "replay only the newest N journal records (0: all)")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: checkState [-db <database directory>] [-journal=false] [-journal-depth N]")
		fmt.Fprintln(os.Stderr, "Checks the node's stored native and EVM state, read-only. STOP THE NODE FIRST: a running node is not detected.")
		fmt.Fprintln(os.Stderr, "Exit status: 0 sound, 2 corruption found, 1 could not run or the check is incomplete.")
		fmt.Fprintln(os.Stderr, "The independent reference root uses about 64 bytes per native leaf for its hash pairs, plus Go map overhead.")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() != 0 || *depth < 0 {
		flag.Usage()
		os.Exit(1)
	}
	path := *dbPath
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			fmt.Println("cannot find the home directory:", err)
			os.Exit(1)
		}
		path = filepath.Join(home, common.DefaultBlockchainHomePath)
	}
	// No secondary instance: a plain read-only open writes nothing anywhere.
	db, err := (&database.BlockchainDB{}).InitReadOnly(path, "")
	if err != nil {
		fmt.Println("cannot open the database read-only:", err)
		os.Exit(1)
	}
	b := stateDB.NewDBBackend(db)
	if st, err := stateDB.OpenStore(b); err == nil {
		fmt.Printf("EVM store at %s: stored height E = %d, journal floor F = %d\n", path, st.Height(), st.JournalFloor())
	}
	r := checkState(b, !*journal, *depth)
	db.Close()
	for _, e := range r.Findings {
		fmt.Println("CORRUPT", e)
	}
	for _, e := range r.ReadErrors {
		fmt.Println("UNREADABLE", e)
	}
	fmt.Println("journal replay:", r.JournalReplay)
	switch {
	case len(r.Findings) > 0:
		fmt.Printf("RESULT: %d corrupted key(s) found\n", len(r.Findings))
		if len(r.ReadErrors) > 0 {
			fmt.Println("        and the check is incomplete: part of the store could not be read")
		}
		os.Exit(2)
	case len(r.ReadErrors) > 0:
		fmt.Println("RESULT: check incomplete - part of the store could not be read (is the node running?)")
		os.Exit(1)
	default:
		fmt.Println("RESULT: the state store is sound")
	}
}

func checkState(b stateDB.Backend, skipJournal bool, depth int) stateDB.CheckResult {
	r := stateDB.CheckStoreWith(b, stateDB.CheckOptions{SkipJournalReplay: skipJournal, JournalDepth: depth, NewNativeChecker: func(h int64, registered func([common.AddressLength]byte) bool) stateDB.NativeChecker {
		return account.NewNativeChecker(h, registered)
	}})
	checkArchive(b, &r)
	return r
}
