// Command checkEVMState checks the EVM state a node stored in its database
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
//	go run ./cmd/checkEVMState                    # the node's database (~/.qwid/db/blockchain)
//	go run ./cmd/checkEVMState -db /path/to/db    # another database directory
//
// It opens the database read-only and writes nothing. Run it while the node
// is stopped: a running node keeps writing, and a read-only open sees a
// point in time that may lie between two of its writes. Output: one line per
// error, naming the key. Exit status: 0 the store is sound, 1 errors were
// found, 2 the check could not run.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/database"
)

func main() {
	dbPath := flag.String("db", "", "database directory (default: the node's, ~/.qwid/db/blockchain)")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: checkEVMState [-db <database directory>]")
		fmt.Fprintln(os.Stderr, "Checks the node's stored EVM state. Stop the node first; the database is opened read-only.")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	path := *dbPath
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			fmt.Println("cannot find the home directory:", err)
			os.Exit(2)
		}
		path = filepath.Join(home, common.DefaultBlockchainHomePath)
	}
	// No secondary instance: a plain read-only open writes nothing anywhere.
	db, err := (&database.BlockchainDB{}).InitReadOnly(path, "")
	if err != nil {
		fmt.Println("cannot open the database read-only:", err)
		os.Exit(2)
	}
	defer db.Close()
	b := stateDB.NewDBBackend(db)
	st, err := stateDB.OpenStore(b)
	if err != nil {
		fmt.Println("cannot read the store's meta key:", err)
	} else {
		fmt.Printf("EVM store at %s: stored height E = %d, journal floor F = %d\n", path, st.Height(), st.JournalFloor())
	}
	errs := stateDB.CheckStore(b)
	for _, e := range errs {
		fmt.Println("ERROR", e)
	}
	if len(errs) > 0 {
		fmt.Printf("RESULT: %d error(s)\n", len(errs))
		db.Close()
		os.Exit(1)
	}
	fmt.Println("RESULT: the EVM store is sound")
}
