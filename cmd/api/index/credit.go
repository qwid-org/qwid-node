//go:build !qwid256

package index

import (
	"fmt"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/cmd/api/node"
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

	// persistMargin: node blocks after which a state the node answered is in
	// its last persist point (a sync batch persists at its end, at most 21
	// blocks), with room to spare.
	persistMargin = 64
)

// crediter decides credits by the rules of the design ("What counts as a
// credit", "Was it held?"). A credit is emitted only once its height is
// indexed and its facts cannot change without a rewind: late is allowed,
// early or missing is not.
//
// The indexer reads a block and runs OnBlock between two TIPS reads that
// agree in sequence and height. That does not mean every read saw the chain
// at nodeTip: the node shows a block's effects (pool removals, void markers,
// a settled location) while it applies it, before it publishes its height,
// and that block may still fail. So a read may hold block nodeTip+1, and
// nothing is decided from a single read:
//   - a void counts from its own block (RPC VOID), once that block is indexed;
//   - an escrow credit counts from its CRED record's block, once indexed;
//   - "settled" read for a multisig transfer is acted on only when the index
//     has passed nodeTip+1 of that read, the node has not rewound since (its
//     rewind sequence, and no rollback of ours), and it still reads settled;
//   - "never held" for an escrow sender's transfer likewise, persistMargin
//     blocks after the read (CRED answers from the node's last persist point).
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
	seq     int64
	senders map[[20]byte]account.Account
	seen    map[[32]byte]bool // waiting rows already read again in this block
}

func creditable(r *TxRow) bool {
	return r.Kind == KindTransfer && r.Amount > 0 && r.Sender != r.Recipient
}

func (cr *crediter) OnBlock(c *Change, locs map[[32]byte]node.Location, tip node.Tip) error {
	p := &pass{cr: cr, c: c, h: c.Block.Height, nodeTip: tip.Height, seq: int64(tip.Seq),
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
	p.c.SetWaiting = append(p.c.SetWaiting, Waiting{TxHash: r.Hash, Reason: reason, Height: r.Height,
		DueHeight: due, DecideBy: decideBy, Seq: p.seq})
}

func (p *pass) done(r *TxRow) { p.c.ClearWaiting = append(p.c.ClearWaiting, r.Hash) }

// credit records r's credit at height (<= the block being written).
func (p *pass) credit(r *TxRow, height int64) {
	r.State, r.CreditHeight = StateConfirmed, height
	p.c.Credits = append(p.c.Credits, Event{Type: EventCredit, Address: r.Recipient, TxHash: r.Hash, Amount: r.Amount, Height: height})
}

// voided handles a transfer the node shows cancelled or expired. It is
// recorded only when the node's void record names a block the index holds;
// until then it stays held and is read again at that block.
func (p *pass) voided(r *TxRow, st State) error {
	if r.Pool == "" {
		acc, err := p.sender(r.Sender)
		if err != nil {
			return err
		}
		r.Pool = waitMultisig
		if acc.TransactionDelay > 0 {
			r.Pool = waitEscrow
		}
	}
	at, found, err := p.cr.n.Void(r.Hash)
	if err != nil {
		return err
	}
	if found && at <= p.h {
		r.State, r.CreditHeight, r.DecidedAt = st, -1, at
		p.done(r)
		return nil
	}
	r.State = StateHeld
	p.wait(r, r.Pool, max(at, p.h+1), 0)
	return nil
}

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
		return p.voided(r, StateCancelled)
	case node.LocExpired:
		return p.voided(r, StateExpired)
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
		return p.escrowConfirmed(r, nil)
	case acc.MultiSignNumber > 0:
		// Held and settled, or sent before the policy took force: the
		// approvals naming it tell, once all of them are indexed.
		p.deferMultisig(r)
		return nil
	}
	p.credit(r, r.Height)
	return nil
}

// deferMultisig: a multisig sender's transfer reads settled. If it was held,
// its settling approval is at or below nodeTip+1; it is decided when the
// index is there.
func (p *pass) deferMultisig(r *TxRow) {
	r.State = StateHeld
	p.wait(r, waitDeferred, 0, p.nodeTip+1)
}

// escrowConfirmed decides a transfer of an escrow sender that reads
// confirmed. w is its waiting row, nil at its first read.
func (p *pass) escrowConfirmed(r *TxRow, w *Waiting) error {
	c, found, err := p.cr.n.Credit(r.Hash)
	if err != nil {
		return err
	}
	seenHeld := w != nil && w.Reason == waitEscrow
	switch {
	case found && c.Settled <= p.h:
		r.Pool = waitEscrow
		p.credit(r, c.Settled)
		p.done(r)
	case found:
		// Settled above the block being written: its credit waits for it.
		r.State, r.Pool = StateHeld, waitEscrow
		p.wait(r, waitEscrow, c.Settled, 0)
	case seenHeld:
		// It left the pool; its record is not at the node's persist point
		// yet.
		r.State = StateHeld
		p.wait(r, waitEscrow, p.h+1, 0)
	case w != nil && w.Reason == waitUnsure && w.Seq == p.seq && w.DecideBy <= p.h:
		// Still no record persistMargin blocks after the first read, on
		// the same chain: it was never held (sent before the policy took
		// force).
		p.credit(r, r.Height)
		p.done(r)
	case w != nil && w.Reason == waitUnsure && w.Seq == p.seq:
		// Undecided; read again at the next block for its record.
		r.State = StateHeld
		p.c.SetWaiting = append(p.c.SetWaiting, Waiting{TxHash: r.Hash, Reason: waitUnsure, Height: r.Height,
			DueHeight: p.h + 1, DecideBy: w.DecideBy, Seq: w.Seq})
	default:
		// First read, or the chain changed since it.
		r.State = StateHeld
		p.wait(r, waitUnsure, p.h+1, p.nodeTip+persistMargin)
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
	p.done(r)
	return nil
}

// again reads a waiting transfer once more and records what changed.
func (p *pass) again(w Waiting) error {
	if p.seen[w.TxHash] {
		return nil
	}
	p.seen[w.TxHash] = true
	if w.Reason == waitDeferred && w.DecideBy > p.h && w.Seq == p.seq {
		return nil // the approvals up to DecideBy are not all indexed yet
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
	case node.LocCancelled:
		err = p.voided(r, StateCancelled)
	case node.LocExpired:
		err = p.voided(r, StateExpired)
	case node.LocConfirmed:
		switch {
		case !creditable(r):
			r.State = StateConfirmed
			p.done(r)
		case w.Reason == waitEscrow || w.Reason == waitUnsure:
			err = p.escrowConfirmed(r, &w)
		case w.Reason == waitDeferred && w.Seq == p.seq:
			// Due, the node has not rewound since the read, and it still
			// reads settled.
			err = p.decideDeferred(r)
		default:
			// Seen leaving the multisig pool, or the chain changed since
			// the read the decision height rested on.
			if w.Reason == waitMultisig {
				r.Pool = waitMultisig
			}
			p.deferMultisig(r)
		}
	default:
		return fmt.Errorf("%w: waiting transfer %x is at %q", node.ErrNoAnswer, w.TxHash[:4], loc)
	}
	if err != nil {
		return err
	}
	if row.State != before.State || row.CreditHeight != before.CreditHeight || row.DecidedAt != before.DecidedAt || row.Pool != before.Pool {
		p.c.UpdateTx = append(p.c.UpdateTx, row)
	}
	return nil
}
