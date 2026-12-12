package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	ethcommon "github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/qwid-org/qwid-node/cmd/saleBot/eth"
	"github.com/qwid-org/qwid-node/cmd/saleBot/qwid"
	"github.com/qwid-org/qwid-node/common"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// saleBot attest -eth-rpc URL -deployment FILE -contract 0x... -attester-key
// FILE -id N -tx H [-node IP] [-dry-run] approves, as one of the attested bridge's three
// attesters, purchase N's delivery H once this attester's own QWID node shows
// it credited as the statement says (R3-WEB-02; docs/sale-runbook.md,
// "Attester procedure"). The statement's fields come from the finalized
// purchase and the manifest pinned against the bridge, never from the command line; every
// answer it cannot read is a refusal. No wallet, no store.

// attestDepthBlocks: an attester approves a credit only this many blocks
// below its node's tip - one more than any fork or start-up rewind removes.
var attestDepthBlocks = common.MaxForkRewindDepth + 1

// attestNode is the attester's QWID node (qwid.RPCClient).
type attestNode interface {
	Credit([32]byte) (qwid.Credit, bool, error)
	BlockHash(int64) ([32]byte, error)
	Delivery([32]byte) (qwid.Location, transactionsDefinition.Transaction, error)
	VoidHeight([32]byte) (int64, bool, error)
	Height() (int64, error)
}

// attestRefusal is nil only when the node of network tag shows delivery hash
// of order o credited: the bridge's network; CRED's credit, included at or
// after the earliest delivery and credited before the deadline, in a block
// the node stores (BHAT) at least attestDepthBlocks deep; the transaction at
// confirmed_db and o's delivery; no void record. CRED and BHAT are read again
// after the other reads and must not have changed.
func attestRefusal(tag [32]byte, n attestNode, o eth.AttestedOrder, hash [32]byte) error {
	if tag != o.ChainTag {
		return fmt.Errorf("the node serves QWID network %x, the bridge is bound to %x", tag, o.ChainTag)
	}
	c, credited, err := n.Credit(hash)
	if err != nil {
		return err
	}
	if !credited {
		return errors.New("not credited on this node: no settled escrow credit for this transaction (pending, voided or unknown)")
	}
	if uint64(c.IncludedTime) < o.EarliestDelivery {
		return fmt.Errorf("included at %d (block %d), before the earliest delivery %d", c.IncludedTime, c.Included, o.EarliestDelivery)
	}
	if uint64(c.SettledTime) >= o.SettleDeadline {
		return fmt.Errorf("credited at %d (block %d), not before the settlement deadline %d", c.SettledTime, c.Settled, o.SettleDeadline)
	}
	stored, err := n.BlockHash(c.Settled)
	if err != nil {
		return fmt.Errorf("the crediting block %d: %w", c.Settled, err)
	}
	loc, tx, err := n.Delivery(hash)
	if err != nil {
		return err
	}
	if loc != qwid.LocSettled {
		return fmt.Errorf("the node has the transaction %s, not confirmed_db", loc)
	}
	if r := qwid.DeliveryRefusal(tx, hash, o.DeliveryAccount, o.ID, o.Recipient, o.Amount); r != "" {
		return errors.New(r)
	}
	if h, voided, err := n.VoidHeight(hash); err != nil || voided {
		return fmt.Errorf("void record: voided %v at %d (%v)", voided, h, err)
	}
	tip, err := n.Height()
	if err != nil {
		return err
	}
	if tip-c.Settled < attestDepthBlocks {
		return fmt.Errorf("credited in block %d, only %d below the tip %d: run it again from height %d", c.Settled, tip-c.Settled, tip, c.Settled+attestDepthBlocks)
	}
	again, credited, err := n.Credit(hash)
	if err != nil || !credited || again != c {
		return fmt.Errorf("the node's credit changed between two reads (%+v, %v): run it again", again, err)
	}
	if after, err := n.BlockHash(c.Settled); err != nil || after != stored {
		return fmt.Errorf("the block the node stores at %d changed between two reads (%v): run it again", c.Settled, err)
	}
	return nil
}

func runAttest(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("saleBot attest", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	ethRPC := fs.String("eth-rpc", "", "this attester's Ethereum RPC")
	manifest := fs.String("deployment", "", "the approved campaign manifest (Mode attested)")
	contract := fs.String("contract", "", "QwidSale address")
	keyFile := fs.String("attester-key", "", "file holding this attester's secp256k1 key in hex (owner-only)")
	id := fs.Uint64("id", 0, "purchase id")
	txHex := fs.String("tx", "", "the delivery's QWID transaction hash, 64 hex digits")
	node := fs.String("node", "127.0.0.1", "this attester's QWID node (its wallet RPC)")
	dryRun := fs.Bool("dry-run", false, "run every check, print the crediting block and the tip to compare with a second node; loads no key, sends nothing")
	if err := fs.Parse(args); err != nil {
		return err
	}
	b, err := hex.DecodeString(strings.TrimPrefix(*txHex, "0x"))
	if err != nil || len(b) != 32 || *id == 0 || *ethRPC == "" || !ethcommon.IsHexAddress(*contract) || (*keyFile == "" && !*dryRun) {
		return errors.New("required: -eth-rpc, -deployment, -contract, -id, -tx (32 bytes in hex) and, unless -dry-run, -attester-key")
	}
	hash := [32]byte(b)
	spec, err := os.ReadFile(*manifest)
	if err != nil {
		return fmt.Errorf("campaign deployment: %w", err)
	}
	var d eth.Deployment
	if err := json.Unmarshal(spec, &d); err != nil {
		return err
	}
	client, err := ethclient.Dial(*ethRPC)
	if err != nil {
		return fmt.Errorf("Ethereum RPC: %w", err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	saleAddr := ethcommon.HexToAddress(*contract)
	// The order is the same whichever attester reads it: the key is loaded
	// only after the dry-run return, to send.
	reader := ethcommon.Address{}
	if len(d.Attesters) > 0 {
		reader = d.Attesters[0]
	}
	o, err := d.AttestedOrder(ctx, client, saleAddr, reader, *id) // runs d.Check
	if err != nil {
		return err
	}

	go clientrpc.ConnectRPC(*node)
	if err := clientrpc.EnsureChainTag(); err != nil {
		return fmt.Errorf("QWID node %s: %w", *node, err)
	}
	tag, err := common.ChainTag()
	if err != nil {
		return err
	}
	q := qwid.NewRPCClient(nil)
	if err := attestRefusal(tag, q, o, hash); err != nil {
		return fmt.Errorf("no approval of purchase %d delivery %x: %w", *id, hash, err)
	}
	if *dryRun {
		c, _, err := q.Credit(hash)
		if err != nil {
			return err
		}
		at, err := q.BlockHash(c.Settled)
		if err != nil {
			return err
		}
		tip, err := q.Height()
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "every check holds, nothing sent: purchase %d delivery %x credited in QWID block %d (hash %x), node tip %d - compare both with a second, independent node, then run without -dry-run\n", o.ID, hash, c.Settled, at, tip)
		return nil
	}

	key, err := loadConfirmerKey(*keyFile)
	if err != nil {
		return err
	}
	me := crypto.PubkeyToAddress(key.PublicKey)
	if !slices.Contains(d.Attesters, me) {
		return fmt.Errorf("key %s is not one of the deployment's attesters", me)
	}
	chainID, err := client.ChainID(ctx)
	if err != nil {
		return err
	}
	auth, err := bind.NewKeyedTransactorWithChainID(key, chainID)
	if err != nil {
		return err
	}
	sent, err := d.Approve(ctx, client, auth, o, hash)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "attester %s approved purchase %d: delivery %x to %x of %d base units, included at or after %d, credited before %d; Ethereum transaction %s\n",
		me, o.ID, hash, o.Recipient, o.Amount, o.EarliestDelivery, o.SettleDeadline, sent.Hex())
	return nil
}
