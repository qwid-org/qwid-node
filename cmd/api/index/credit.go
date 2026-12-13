package index

import (
	"fmt"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/cmd/api/node"
	"github.com/qwid-org/qwid-node/common"
)

// Reasons a transfer waits (Waiting.Reason).
const (
	waitEscrow   = "escrow"    // seen in the escrow pool
	waitMultisig = "multisig"  // seen in the multisig pool
	waitDeferred = "deferred"  // confirmed, from a multisig sender: held or not is decided at DecideBy
	waitUnsure   = "undecided" // confirmed, from an escrow sender, no CRED yet, near the tip
)

const (
	dueBatch   = 500 // waiting rows read again per block because their height came
	sweepBatch = 50  // waiting rows read again per block in rotation
)

// crediter decides credits by the rules of the design ("What counts as a
// credit", "Was it held?"). A credit is emitted only once its height is
// indexed and its facts cannot change without a rewind: late is allowed,
// early or missing is not.
//
// The indexer reads a block and runs OnBlock between two TIPS reads that
// agree in sequence and height, so every node read here saw the node at
// nodeTip.
type crediter struct {
	n     node.Node
	s     Store
	sweep [32]byte // the rotation's cursor
}

func NewCrediter(n node.Node, s Store) Crediter { return &crediter{n: n, s: s} }

// pass is the state of one OnBlock call.
type pass struct {
	cr      *crediter
	c       *Change
	h       int64 // the block being written
	nodeTip int64
	senders map[[20]byte]account.Account
	seen    map[[32]byte]bool // waiting rows already read again in this block
}

func creditable(r *TxRow) bool {
	return r.Kind == KindTransfer && r.Amount > 0 && r.Sender != r.Recipient
}

func (cr *crediter) OnBlock(c *Change, locs map[[32]byte]node.Location, nodeTip int64) error {
	p := &pass{cr: cr, c: c, h: c.Block.Height, nodeTip: nodeTip,
		senders: map[[20]byte]account.Account{}, seen: map[[32]byte]bool{}}
	for i := range c.Txs {
		if err := p.first(&c.Txs[i], locs[c.Txs[i].Hash]); err != nil {
			return err
		}
	}
	// Earlier transfers this block may have moved: the ones its approvals
	// and cancellations name, the ones whose height came, and a rotation.
	for i := range c.Txs {
		if c.Txs[i].Names == ([32]byte{}) {
			continue
		}
		w, found, err := cr.s.WaitingNamedBy(c.Txs[i].Names)
		if err != nil {
			return err
		}
		if found {
			if err := p.again(w); err != nil {
				return err
			}
		}
	}
	due, err := cr.s.WaitingDue(p.h, dueBatch)
	if err != nil {
		return err
	}
	rot, err := cr.s.WaitingAfter(cr.sweep, sweepBatch)
	if err != nil {
		return err
	}
	if len(rot) < sweepBatch {
		cr.sweep = [32]byte{}
	} else {
		cr.sweep = rot[len(rot)-1].TxHash
	}
	for _, w := range append(due, rot...) {
		if err := p.again(w); err != nil {
			return err
		}
	}
	return nil
}

func (p *pass) sender(a [20]byte) (account.Account, error) {
	if acc, ok := p.senders[a]; ok {
		return acc, nil
	}
	acc, _, _, err := p.cr.n.Account(a)
	if err == nil {
		p.senders[a] = acc
	}
	return acc, err
}

func (p *pass) wait(r *TxRow, reason string, due, decideBy int64) {
	p.c.SetWaiting = append(p.c.SetWaiting, Waiting{TxHash: r.Hash, Reason: reason, Height: r.Height, DueHeight: due, DecideBy: decideBy})
}

// credit records r's credit at height (<= the block being written).
func (p *pass) credit(r *TxRow, height int64) {
	r.State, r.CreditHeight = StateConfirmed, height
	p.c.Credits = append(p.c.Credits, Event{Type: EventCredit, Address: r.Recipient, TxHash: r.Hash, Amount: r.Amount, Height: height})
}

// void records that a held transfer was cancelled or expired. DecidedAt is
// the node's height, an upper bound of the voiding block: a rollback below
// it opens the transfer again.
func (p *pass) void(r *TxRow, st State) {
	r.State, r.DecidedAt = st, p.nodeTip
	if r.Pool == "" {
		r.Pool = waitEscrow
		if st == StateExpired {
			r.Pool = waitMultisig
		}
	}
}

// multisigWindowEnd: no approval naming a transfer of block h lies above it.
func multisigWindowEnd(h int64) int64 { return h + common.MaxTransactionInMultiSigPool }

// first decides a transaction of the block being written.
func (p *pass) first(r *TxRow, loc node.Location) error {
	switch loc {
	case node.LocConfEscrow:
		acc, err := p.sender(r.Sender)
		if err != nil {
			return err
		}
		r.Pool = waitEscrow
		p.wait(r, waitEscrow, max(r.Height+acc.TransactionDelay, p.h+1), 0)
		return nil
	case node.LocConfMulti:
		r.Pool = waitMultisig
		p.wait(r, waitMultisig, 0, 0)
		return nil
	case node.LocCancelled:
		p.void(r, StateCancelled)
		return nil
	case node.LocExpired:
		p.void(r, StateExpired)
		return nil
	}
	// confirmed_db: the value of a transfer moved - now, or when it settled.
	if !creditable(r) {
		return nil
	}
	acc, err := p.sender(r.Sender)
	if err != nil {
		return err
	}
	switch {
	case acc.TransactionDelay > 0:
		return p.escrowConfirmed(r, false)
	case acc.MultiSignNumber > 0:
		// Held and settled, or sent before the policy took force: the
		// approvals naming it, all at or below the node's height, tell.
		r.State = StateHeld
		p.wait(r, waitDeferred, 0, max(min(multisigWindowEnd(r.Height), p.nodeTip), p.h+1))
		return nil
	}
	p.credit(r, r.Height)
	return nil
}

// escrowConfirmed decides a transfer of an escrow sender that reads
// confirmed. seenHeld: the index saw it in the escrow pool.
func (p *pass) escrowConfirmed(r *TxRow, seenHeld bool) error {
	c, found, err := p.cr.n.Credit(r.Hash)
	if err != nil {
		return err
	}
	switch {
	case found && c.Settled <= p.h:
		r.Pool = waitEscrow
		p.credit(r, c.Settled)
		p.c.ClearWaiting = append(p.c.ClearWaiting, r.Hash)
	case found:
		// Settled above the block being written: its credit waits for it.
		r.State, r.Pool = StateHeld, waitEscrow
		p.wait(r, waitEscrow, c.Settled, 0)
	case !seenHeld && p.nodeTip-r.Height > common.MaxForkRewindDepth:
		// No record this deep: it was never held (sent before the policy
		// took force).
		p.credit(r, r.Height)
		p.c.ClearWaiting = append(p.c.ClearWaiting, r.Hash)
	default:
		// Settled above the node's last persist point, or never held:
		// undecided until the record appears or the depth is reached.
		r.State = StateHeld
		reason := waitUnsure
		if seenHeld {
			reason = waitEscrow
		}
		p.wait(r, reason, p.h+1, 0)
	}
	return nil
}

// decideDeferred settles a multisig sender's transfer once every approval
// naming it is indexed (or in this block).
func (p *pass) decideDeferred(r *TxRow) error {
	last, found, err := p.cr.s.ApprovalsNaming(r.Hash)
	if err != nil {
		return err
	}
	for i := range p.c.Txs {
		if t := &p.c.Txs[i]; t.Kind == KindApproval && t.Names == r.Hash {
			last, found = p.h, true
		}
	}
	if found {
		r.Pool = waitMultisig
		p.credit(r, last)
	} else {
		p.credit(r, r.Height) // never held
	}
	p.c.ClearWaiting = append(p.c.ClearWaiting, r.Hash)
	return nil
}

// again reads a waiting transfer once more and records what changed.
func (p *pass) again(w Waiting) error {
	if p.seen[w.TxHash] {
		return nil
	}
	p.seen[w.TxHash] = true
	if w.Reason == waitDeferred && w.DecideBy > p.h {
		return nil // approvals up to DecideBy are not all indexed yet
	}
	row, found, err := p.cr.s.Tx(w.TxHash)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("waiting transfer %x is not in the index", w.TxHash[:4])
	}
	loc, _, err := p.cr.n.Tx(w.TxHash)
	if err != nil {
		return err
	}
	before := row
	r := &row
	switch loc {
	case node.LocConfEscrow:
		r.State, r.Pool = StateHeld, waitEscrow
		if w.Reason != waitEscrow || (w.DueHeight > 0 && w.DueHeight <= p.h) {
			p.wait(r, waitEscrow, p.h+1, 0)
		}
	case node.LocConfMulti:
		r.State, r.Pool = StateHeld, waitMultisig
		if w.Reason != waitMultisig {
			p.wait(r, waitMultisig, 0, 0)
		}
	case node.LocCancelled, node.LocExpired:
		st := StateCancelled
		if loc == node.LocExpired {
			st = StateExpired
		}
		p.void(r, st)
		p.c.ClearWaiting = append(p.c.ClearWaiting, r.Hash)
	case node.LocConfirmed:
		switch {
		case !creditable(r):
			r.State = StateConfirmed
			p.c.ClearWaiting = append(p.c.ClearWaiting, r.Hash)
		case w.Reason == waitEscrow || w.Reason == waitUnsure:
			// An "escrow" row was seen in the pool or has a CRED record.
			if err := p.escrowConfirmed(r, w.Reason == waitEscrow); err != nil {
				return err
			}
		case w.Reason == waitMultisig:
			// It settled at or below the node's height: the approvals up
			// to there decide its block.
			r.Pool = waitMultisig
			if p.nodeTip <= p.h {
				if err := p.decideDeferred(r); err != nil {
					return err
				}
			} else {
				p.wait(r, waitDeferred, 0, p.nodeTip)
			}
		default: // deferred, due
			if err := p.decideDeferred(r); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("%w: waiting transfer %x is at %q", node.ErrNoAnswer, w.TxHash[:4], loc)
	}
	if row.State != before.State || row.CreditHeight != before.CreditHeight || row.DecidedAt != before.DecidedAt || row.Pool != before.Pool {
		p.c.UpdateTx = append(p.c.UpdateTx, row)
	}
	return nil
}
