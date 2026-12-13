package main

import (
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/qwid-org/qwid-node/cmd/saleBot/qwid"
	"github.com/qwid-org/qwid-node/common"
)

// saleBot void-status -hash H [-node IP] prints what the QWID node holds about
// a delivery's void: its location, the block that voided it, the node's
// height and the earliest height at which an ownerRefund is safe
// (R2-SALE-02 review F1; docs/sale-runbook.md). It reads unsigned RPCs only:
// no wallet, no store and no store lock, so it runs beside the bot.

type voidReader interface {
	Location([32]byte) (qwid.Location, error)
	VoidHeight([32]byte) (int64, bool, error)
	Tip() (int64, uint64, error)
}

func runVoidStatus(args []string, out io.Writer, connect func(node string) voidReader) error {
	fs := flag.NewFlagSet("saleBot void-status", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	hashHex := fs.String("hash", "", "the delivery's QWID transaction hash, 64 hex digits")
	node := fs.String("node", "127.0.0.1", "QWID node IP (its wallet RPC)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	b, err := hex.DecodeString(strings.TrimPrefix(*hashHex, "0x"))
	if err != nil || len(b) != 32 {
		return errors.New("required: -hash, a 32-byte transaction hash in hex")
	}
	var hash [32]byte
	copy(hash[:], b)
	q := connect(*node)
	// The height first: judged against a later void block it can only make
	// the void look younger (R2-SALE-02 follow-up N6). The rewind sequence
	// is read with it and again after the two reads: a rewind between them
	// (a changed sequence, a lower tip) leaves no answer, since the void
	// read may be of a chain whose tip is lower than the height read.
	height, seq, err := q.Tip()
	if err != nil {
		return err
	}
	loc, err := q.Location(hash)
	if err != nil {
		return err
	}
	c, voided, err := q.VoidHeight(hash)
	if err != nil {
		return err
	}
	height2, seq2, err := q.Tip()
	if err != nil {
		return err
	}
	if seq2 != seq || height2 < height {
		return fmt.Errorf("the node rewound while the delivery was read (tip %d, then %d): run it again", height, height2)
	}
	if voided {
		if err := qwid.VoidBlockRefusal(c, height); err != nil {
			return err
		}
	}
	fmt.Fprintf(out, "delivery %x\nlocation: %s\nnode height: %d\n", hash, loc, height)
	switch {
	case !voided && loc != qwid.LocVoided:
		fmt.Fprintln(out, "no void record on this node: not cancelled or expired (a delivery never included: see the runbook's manual refund)")
	case !voided || loc != qwid.LocVoided:
		fmt.Fprintln(out, "the node's answers changed between two reads: run it again")
	case qwid.VoidFinal(c, height):
		fmt.Fprintf(out, "voided in block: %d\nearliest safe refund height: %d\nsafe to refund: yes, on this node - check a second, independent node too\n", c, c+common.MaxForkRewindDepth+1)
	default:
		fmt.Fprintf(out, "voided in block: %d\nearliest safe refund height: %d\nsafe to refund: no, wait %d more block(s)\n", c, c+common.MaxForkRewindDepth+1, c+common.MaxForkRewindDepth+1-height)
	}
	return nil
}
