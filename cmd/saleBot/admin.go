package main

import (
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/qwid-org/qwid-node/cmd/saleBot/store"
)

// Offline store commands for the operator (runbook). Both take the store lock,
// so they refuse to run while the bot is running on the store.
//
//	saleBot release -store FILE -id N     Foreign -> Accepted, after verifying on
//	                                      QWID that no delivery for N exists
//	saleBot park-restored -store FILE     every AcceptSent/Accepted -> Foreign;
//	                                      run on a restored backup before starting
func isAdminCommand(args []string) bool {
	return len(args) > 0 && (args[0] == "release" || args[0] == "park-restored")
}

func runAdmin(args []string, out io.Writer) error {
	if !isAdminCommand(args) {
		return errors.New("not an admin command")
	}
	cmd := args[0]
	fs := flag.NewFlagSet("saleBot "+cmd, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	path := fs.String("store", "", "sale store file (required)")
	id := fs.Uint64("id", 0, "purchase id (release)")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *path == "" {
		return errors.New("required: -store")
	}
	if cmd == "release" && *id == 0 {
		return errors.New("required: -id")
	}
	unlock, err := lockStore(*path)
	if err != nil {
		return err
	}
	defer unlock()
	st, err := store.Open(*path)
	if err != nil {
		return fmt.Errorf("store %s: %w", *path, err)
	}
	switch cmd {
	case "release":
		if err := st.Release(*id); err != nil {
			return err
		}
		fmt.Fprintf(out, "purchase %d released: the bot will deliver it\n", *id)
	case "park-restored":
		ids, err := st.ParkUnsigned("parked after a store restore - verify on QWID that no delivery exists before release")
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "parked %d purchase(s): %v\n", len(ids), ids)
	}
	return nil
}
