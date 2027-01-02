// Package node is cmd/api's view of its QWID node: the RPC commands that need
// no wallet signature, each reply read as a verdict or as no answer at all.
package node

import (
	"errors"
	"fmt"
	"strings"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/rpc/contractreply"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

// Tip is the node's height with the rewind sequence read before it.
type Tip struct {
	Height int64
	Seq    uint64
}

// Location is the node's DETS location of a transaction, as it prints it.
type Location string

const (
	LocUnknown    Location = "" // bare "TX": the node holds no such transaction
	LocMain       Location = "memory_main"
	LocPoolDB     Location = "pool_db"
	LocMemEscrow  Location = "memory_escrow"
	LocMemMulti   Location = "memory_multisign"
	LocConfirmed  Location = "confirmed_db"
	LocConfEscrow Location = "confirmed_db+escrow"
	LocConfMulti  Location = "confirmed_db+multisig"
	LocCancelled  Location = "cancelled"
	LocExpired    Location = "expired"
)

var knownLocations = map[Location]bool{
	LocMain: true, LocPoolDB: true, LocMemEscrow: true, LocMemMulti: true, LocConfirmed: true,
	LocConfEscrow: true, LocConfMulti: true, LocCancelled: true, LocExpired: true,
}

// Credit is the node's record of a settled escrow transfer (RPC CRED).
type Credit struct{ Settled, SettledTime, Included, IncludedTime int64 }

// Scheme is one signature scheme in force.
type Scheme struct {
	Name              string
	PubKeyLen, SigLen int
	Paused            bool
}

// ErrNoAnswer wraps every reply that is not a verdict: "Timeout", a text
// where a tagged reply was expected, a rewind under way, a chain-tag guard
// refusal. A caller decides nothing from it.
var ErrNoAnswer = errors.New("node gave no answer")

// ErrBusy: the node applies a block or already runs contract reads.
var ErrBusy = errors.New("the node is busy")

// ErrTooSlow: a simulation ran out of the node's time. No verdict.
var ErrTooSlow = errors.New("the simulation ran out of time")

// ErrMalformed: the bytes given to Submit are not exactly one well-formed
// transaction. Nothing was sent.
var ErrMalformed = errors.New("not one well-formed transaction")

// Node is what cmd/api asks its node.
type Node interface {
	Tip() (Tip, error)
	Block(height int64) (b blocks.Block, found bool, err error)
	BlockHash(height int64) (h [32]byte, found bool, err error)
	Tx(hash [32]byte) (Location, transactionsDefinition.Transaction, error)
	Credit(hash [32]byte) (c Credit, found bool, err error)
	// Void: the height of the block that cancelled or expired a held
	// transfer, when the node holds a void record for it.
	Void(hash [32]byte) (height int64, found bool, err error)
	Account(addr [20]byte) (a account.Account, sent, received int64, err error)
	Keys(identity [20]byte, keyIDs [][20]byte) (wallet.RegisteredKeys, error)
	ChainTag() ([32]byte, error)
	// Schemes reads the schemes in force and applies them to this process,
	// which decodes blocks and transactions under them.
	Schemes() (primary, secondary Scheme, err error)
	// Submit sends one TRAN. nil: accepted or already known. ErrMalformed:
	// nothing sent. Otherwise the node's answer as an error
	// (clientrpc.TransactionAccepted), for keyactions.DefiniteRefusal.
	Submit(raw []byte) error
	// Validators: every delegated account holding stake (VALS).
	Validators() ([]Validator, error)
	// Positions: a staker's positions, ascending by delegated account (ACCS).
	Positions(addr [20]byte) ([]account.StakingPosition, error)
	// Stakers: one page (limit 1..200) of a delegated account's stakers
	// after the cursor address, ascending (STKR).
	Stakers(id int, after [20]byte, limit int) (rows []account.StakerRow, more bool, err error)
	// ReadContract runs a read-only call on the node's tip (CVEW). ErrBusy:
	// the node runs no contract for a reader just now.
	ReadContract(contract [20]byte, data []byte) (contractreply.Reply, error)
	// Simulate runs a call, or a deployment with a zero recipient, as the
	// next block would, and undoes it (SIMU). ErrBusy as above.
	Simulate(sender, recipient [20]byte, amount, nonce int64, data []byte) (contractreply.Reply, error)
}

// parseContract reads a CVEW or SIMU answer.
func parseContract(tag string, reply []byte) (contractreply.Reply, error) {
	if string(reply) == common.RPCViewBusyReply {
		return contractreply.Reply{}, ErrBusy
	}
	r, err := contractreply.Parse(tag, reply)
	if err != nil && strings.Contains(string(reply), contractreply.TooSlow) {
		return r, ErrTooSlow
	}
	if err != nil {
		return r, fmt.Errorf("%w: %v", ErrNoAnswer, err)
	}
	return r, nil
}

func noAnswer(what string, reply []byte) error {
	return fmt.Errorf("%w: %s answered %.60q", ErrNoAnswer, what, reply)
}

func parseTip(reply []byte) (Tip, error) {
	h, seq, err := common.ParseTipReply(reply)
	if err != nil {
		return Tip{}, fmt.Errorf("%w: %v", ErrNoAnswer, err)
	}
	return Tip{Height: h, Seq: seq}, nil
}

func parseBlock(reply []byte) (blocks.Block, bool, error) {
	if len(reply) < 2 || string(reply[:2]) != "BL" {
		return blocks.Block{}, false, noAnswer("DETS(height)", reply)
	}
	if len(reply) == 2 {
		return blocks.Block{}, false, nil
	}
	b, err := (blocks.Block{}).GetFromBytes(reply[2:])
	if err != nil {
		return blocks.Block{}, false, fmt.Errorf("%w: block does not decode: %v", ErrNoAnswer, err)
	}
	return b, true, nil
}

func parseTx(reply []byte) (Location, transactionsDefinition.Transaction, error) {
	var tx transactionsDefinition.Transaction
	if len(reply) < 2 || string(reply[:2]) != "TX" {
		return LocUnknown, tx, noAnswer("DETS(hash)", reply)
	}
	if len(reply) == 2 {
		return LocUnknown, tx, nil
	}
	n := int(reply[2])
	if n == 0 || len(reply) < 3+n {
		return LocUnknown, tx, noAnswer("DETS(hash)", reply)
	}
	loc := Location(reply[3 : 3+n])
	if !knownLocations[loc] {
		return LocUnknown, tx, fmt.Errorf("%w: unknown transaction location %q", ErrNoAnswer, loc)
	}
	tx, rest, err := tx.GetFromBytes(reply[3+n:])
	if err != nil || len(rest) != 0 {
		return LocUnknown, tx, fmt.Errorf("%w: transaction does not decode (%v, %d bytes after it)", ErrNoAnswer, err, len(rest))
	}
	return loc, tx, nil
}

func parseCredit(reply []byte) (Credit, bool, error) {
	if string(reply) == "CR" {
		return Credit{}, false, nil
	}
	if len(reply) == 34 && string(reply[:2]) == "CR" {
		v := func(i int) int64 { return common.GetInt64FromByte(reply[2+8*i : 10+8*i]) }
		return Credit{Settled: v(0), SettledTime: v(1), Included: v(2), IncludedTime: v(3)}, true, nil
	}
	return Credit{}, false, noAnswer("CRED", reply)
}

func parseVoid(reply []byte) (int64, bool, error) {
	if string(reply) == "CX" {
		return 0, false, nil
	}
	if len(reply) == 11 && string(reply[:2]) == "CX" {
		return common.GetInt64FromByte(reply[2:10]), true, nil
	}
	return 0, false, noAnswer("VOID", reply)
}

func parseBlockHash(reply []byte) ([32]byte, bool, error) {
	if len(reply) == 32 {
		return [32]byte(reply), true, nil
	}
	if strings.HasPrefix(string(reply), "BHAT: no block is stored") {
		return [32]byte{}, false, nil
	}
	return [32]byte{}, false, noAnswer("BHAT", reply)
}

func parseAccount(reply []byte) (account.Account, int64, int64, error) {
	if len(reply) < 2 || string(reply[:2]) != "AC" {
		return account.Account{}, 0, 0, noAnswer("DETS(address)", reply)
	}
	_, a, sent, received, err := account.DecodeAccountReply(reply[2:])
	if err != nil {
		return account.Account{}, 0, 0, fmt.Errorf("%w: account does not decode: %v", ErrNoAnswer, err)
	}
	return a, sent, received, nil
}
