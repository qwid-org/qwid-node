package main

import (
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/qwid-org/qwid-node/cmd/saleBot/store"
)

// Offline store commands for the operator (runbook). All take the store lock,
// so they refuse to run while the bot is running on the store.
//
//	saleBot release -store FILE -id N     Foreign -> Accepted, after verifying on
//	                                      QWID that no delivery for N exists
//	saleBot park-restored -store FILE     every AcceptSent/Accepted -> Foreign;
//	                                      run on a restored backup before starting
//	saleBot ack-hot-tx -store FILE -hash H [-note TEXT] [-confirm]
//	                                      mark a hot-account transaction that is not
//	                                      a delivery of this store as known (a
//	                                      Foundation sweep or cancellation, a key
//	                                      registration, or a delivery a lost store
//	                                      signed - after park-restored). Refused
//	                                      while accept-sent/accepted records exist,
//	                                      unless -confirm
//	saleBot hot-checked -store FILE -count N
//	                                      the hot account's first N sent transactions
//	                                      are verified by hand (more than the node
//	                                      lists were sent while the bot was down)
//	saleBot ack-breaker -store FILE      acknowledge the circuit breaker's trips (a
//	                                      purchase unconfirmed at day 22), after
//	                                      settling each by hand (runbook): the bot
//	                                      accepts and delivers again
func isAdminCommand(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "release", "park-restored", "ack-hot-tx", "hot-checked", "ack-breaker":
		return true
	}
	return false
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
	hashHex := fs.String("hash", "", "QWID transaction hash, 64 hex digits (ack-hot-tx)")
	note := fs.String("note", "acknowledged by an operator", "why the transaction is known (ack-hot-tx)")
	count := fs.Int64("count", -1, "verified sent-transaction count (hot-checked)")
	confirm := fs.Bool("confirm", false, "acknowledge although accept-sent/accepted records exist (ack-hot-tx)")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *path == "" {
		return errors.New("required: -store")
	}
	if cmd == "release" && *id == 0 {
		return errors.New("required: -id")
	}
	var hash [32]byte
	if cmd == "ack-hot-tx" {
		b, err := hex.DecodeString(strings.TrimPrefix(*hashHex, "0x"))
		if err != nil || len(b) != 32 {
			return errors.New("required: -hash, a 32-byte transaction hash in hex")
		}
		copy(hash[:], b)
	}
	if cmd == "hot-checked" && *count < 0 {
		return errors.New("required: -count >= 0")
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
	defer func() {
		if err := st.Close(); err != nil {
			fmt.Fprintf(out, "WARNING: store %s: folding its journal failed, the journal keeps the change - start and stop the bot once before editing the store: %v\n", *path, err)
		}
	}()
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
	case "ack-hot-tx":
		// An unknown hot-account transaction may be a delivery a lost store
		// signed for one of these records; acknowledging it without parking
		// them lets the bot deliver that purchase a second time.
		if ids := unparkedIDs(st); len(ids) > 0 && !*confirm {
			return fmt.Errorf("the store holds accept-sent/accepted purchases %v: if this store was restored, run park-restored first; "+
				"a delivery of one of these would be paid twice (re-run with -confirm if the store was not restored)", ids)
		}
		if err := st.AckHotTx(hash, *note); err != nil {
			return err
		}
		fmt.Fprintf(out, "hot-account transaction %x acknowledged\n", hash)
	case "hot-checked":
		if err := st.SetHotSentChecked(*count); err != nil {
			return err
		}
		fmt.Fprintf(out, "hot-account history verified up to %d sent transactions\n", *count)
	case "ack-breaker":
		trips := st.BreakerTrips()
		ids, err := st.AckBreaker()
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			fmt.Fprintln(out, "the circuit breaker is not tripped")
			break
		}
		fmt.Fprintf(out, "circuit breaker acknowledged for purchase(s) %v (%s): the bot accepts and delivers again; only the causes named are acknowledged\n", ids, store.FormatTrips(trips))
	}
	return nil
}

// unparkedIDs returns the accept-sent and accepted purchases, in id order.
func unparkedIDs(st *store.Store) []uint64 {
	var ids []uint64
	for _, s := range []store.State{store.StateAcceptSent, store.StateAccepted} {
		for _, r := range st.ByState(s) {
			ids = append(ids, r.ID)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}
