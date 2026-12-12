// Package engine drives each sale purchase from the Ethereum contract to a QWD
// delivery on the QWID chain and back to confirm().
//
// One Step is one idempotent pass; a crash at any point is resumed by the next
// Step over the same store. The rules it keeps:
//   - a delivery is stored (hash and bytes) before it is broadcast, and a
//     purchase is never signed for twice: until it expires (S4-01: a block
//     includes a transaction only up to common.MaxTransactionAgeBlocks = 8640
//     above its stamped Height) a broadcast delivery can still be included,
//     so a second signature could pay a buyer twice. Broadcast failures only
//     lead to re-broadcasting the same bytes;
//   - a delivery still not on chain once the QWID height is past its stamp +
//     8640 + common.MaxForkRewindDepth can never be included, not even by a
//     block a fork rewind brings back: it is Halted ("safe to ownerRefund")
//     with an alert, never re-signed. That height is paired with the status
//     only while the rewind sequence read with it is still that even value;
//   - a delivery's state comes from Location(hash) alone, never from amounts
//     or the (truncated) pending list;
//   - a delivery is built only once accept() is final (the purchase reads
//     Accepted at the finalized block);
//   - the intent to accept (AcceptSent) is stored before accept() is sent;
//     a purchase the contract says is Accepted without that intent (a lost
//     or restored store) is parked as Foreign and never delivered by the bot
//     (an operator checks QWID, then releases it);
//   - nothing is accepted and nothing is built while the hot account has no
//     registered key of the scheme it would sign with (qwid.Client.CanSign:
//     after a primary pause, until the committed spare is registered; after
//     a scheme replacement, until a restart loads the new key), nor while
//     the restored-store guard (hotGuard) finds a hot-account transaction
//     this store does not know;
//   - confirm() only after the delivery left escrow as a completed transfer,
//     plus SettleConfirmations blocks (129 once it ever read voided); a
//     delivery moves to Settled, and confirm() is sent, only after RPC VOID
//     answers that the node holds no void record for it (noVoidRecord);
//   - every store write error is fatal (IsFatal): the caller must stop.
//
// Ruling on purchases refunded on Ethereum while the bot was down (or at any
// time): Seen or AcceptSent -> Rejected without accept(); Accepted with no delivery signed
// -> Rejected without building one; Signed -> never broadcast again, never
// re-signed, alert once; it stays Signed until the delivery is voided
// (-> Halted, the runbook's cancel) or settles (-> Halted with an alert: QWD
// was delivered for a refunded purchase). For a Signed or Settled record the
// alert and the halt also need the witness's finalized block to read the
// purchase Refunded; otherwise one alert names the disagreement and the
// record stays (refundFinal, R2-SALE-06 N3).
package engine

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"math"
	"time"

	"github.com/qwid-org/qwid-node/cmd/saleBot/eth"
	"github.com/qwid-org/qwid-node/cmd/saleBot/qwid"
	"github.com/qwid-org/qwid-node/cmd/saleBot/store"
	"github.com/qwid-org/qwid-node/common"
)

// MaxHotSentReorgDrop is the largest fall of the hot account's sent count
// below the guard's checked index that is taken for a reorg (the index
// follows it down). A larger fall blocks deliveries until the node catches up.
const MaxHotSentReorgDrop = 3

// WithdrawalPeriod is QwidSale.WITHDRAWAL_PERIOD, RefundTimeout its
// REFUND_TIMEOUT - the settlement deadline: the bridge recognizes only a
// delivery credited on QWID before createdAt + RefundTimeout - and
// ProofGrace its PROOF_GRACE: confirm() is accepted until createdAt +
// ConfirmDeadline, and an Accepted purchase refunds only from then.
const WithdrawalPeriod = 14 * 24 * time.Hour
const RefundTimeout = WithdrawalPeriod + 24*time.Hour
const ProofGrace = time.Duration(eth.ProofGraceSeconds) * time.Second
const ConfirmDeadline = RefundTimeout + ProofGrace

type Config struct {
	// Production hooks verify the independent Ethereum RPC before spending.
	CheckProofClient  func() error
	CheckDelivery     func(store.Record) error
	CheckConfirmation func(store.Record) error
	// WitnessFinalizedStatus reads a purchase's status at the independent
	// RPC's finalized block. When set, a purchase is stored Confirmed only
	// once it reads Confirmed there (R2-SALE-06), never on the primary's word.
	WitnessFinalizedStatus func(id uint64) (uint8, error)
	// WitnessHeadStatus reads it at the independent RPC's latest block, to
	// tell Ethereum finality from a confirm() the witness never saw. Nil: the
	// finalized status stands in for it (a confirm() not yet final reads as
	// unseen).
	WitnessHeadStatus func(id uint64) (uint8, error)
	// Clock is the bot's own clock for the witness alerts, which neither
	// Ethereum RPC can fake. Default time.Now.
	Clock func() time.Time
	// Attested: the campaign settles through QwidAttestedBridge
	// (eth.ModeAttested). confirm()'s simulation then fails until 2 of its 3
	// attesters approved, which none does before the credit is
	// MaxForkRewindDepth + 1 blocks deep, so its alert waits
	// attestedSimAlert.
	Attested bool

	// HotAddress is the QWID sale account deliveries are sent from.
	HotAddress common.Address
	// AcceptMargin: a purchase is accepted only while now < createdAt +
	// RefundTimeout - AcceptMargin. Default 4h.
	AcceptMargin time.Duration
	// SettleConfirmations: QWID blocks after settlement before confirm().
	// Default 6.
	SettleConfirmations int64
	// StartBlock is the first Ethereum block scanned (the contract's
	// deployment block). Default 0.
	StartBlock uint64
	// BlockRange caps one FinalizedPurchases query. Default 2000.
	BlockRange uint64
	// DeliveryFee is reserved per outstanding delivery for its fees (minimum
	// fee plus the escrow hold fee, about 0.012 QWD). Base units; default
	// 1 QWD.
	DeliveryFee int64
}

func (c Config) withDefaults() Config {
	if c.AcceptMargin == 0 {
		c.AcceptMargin = 4 * time.Hour
	}
	if c.SettleConfirmations == 0 {
		c.SettleConfirmations = 6
	}
	if c.BlockRange == 0 {
		c.BlockRange = 2000
	}
	if c.DeliveryFee == 0 {
		c.DeliveryFee = 100_000_000
	}
	if c.Clock == nil {
		c.Clock = time.Now
	}
	return c
}

// BuildFunc builds and signs one delivery (qwid.BuildDelivery bound to the
// wallet, the current height and the sale account). Every call yields a new
// transaction; the engine calls it at most once per purchase.
type BuildFunc func(id uint64, to common.Address, amount int64) (hash [32]byte, txBytes []byte, err error)

// Alerter tells a human something needs attention.
type Alerter interface {
	Alert(msg string)
}

// LogAlerter writes alerts to the standard logger.
type LogAlerter struct{}

func (LogAlerter) Alert(msg string) { log.Printf("ALERT: %s", msg) }

var errStore = errors.New("sale store write failed")

// IsFatal reports whether Step failed writing the store; the bot must stop.
func IsFatal(err error) bool { return errors.Is(err, errStore) }

type Engine struct {
	cfg     Config
	st      *store.Store
	chain   eth.Chain
	q       qwid.Client
	build   BuildFunc
	al      Alerter
	alerted map[string]bool
	// witnessDownSince is when the witness stopped answering the confirm
	// side's reads (zero while it answers; memory only).
	witnessDownSince time.Time
	// canSign is this pass's qwid.Client.CanSign answer (false on error).
	canSign bool
	// hotClean is this pass's restored-store guard answer (hotGuard): every
	// transaction the hot account sent, on chain or pending, is known to this
	// store. False on any error.
	hotClean bool
	// stamp reads a stored delivery's stamped QWID height (qwid.StampHeight;
	// replaced in tests).
	stamp func(txBytes []byte) (int64, error)
	// deadlinesAt is the bot's clock at AlertDeadlines' last run (memory
	// only: a restart runs it at once).
	deadlinesAt time.Time
	// escrowSeen: per delivery, the QWID tip read right after this run first
	// read it in escrow (memory only; forgotten at any other read). Its
	// including block is at or below it.
	escrowSeen map[[32]byte]int64
	// credWaitSince: per purchase, the bot's clock at the first CRED read
	// that gave no credit time for a delivery read settled after the
	// settlement deadline (lateSettled; memory only: a restart waits again).
	credWaitSince map[uint64]int64
}

func New(cfg Config, st *store.Store, chain eth.Chain, q qwid.Client, build BuildFunc, al Alerter) *Engine {
	if al == nil {
		al = LogAlerter{}
	}
	return &Engine{cfg: cfg.withDefaults(), st: st, chain: chain, q: q, build: build, al: al, alerted: map[string]bool{}, stamp: qwid.StampHeight, escrowSeen: map[[32]byte]int64{}, credWaitSince: map[uint64]int64{}}
}

// alertOnce raises msg once per key for the life of this Engine.
func (e *Engine) alertOnce(key, msg string) {
	if e.alerted[key] {
		return
	}
	e.alerted[key] = true
	e.al.Alert(msg)
}

func (e *Engine) put(r store.Record) error {
	if err := e.st.Put(r); err != nil {
		return fmt.Errorf("%w: purchase %d: %v", errStore, r.ID, err)
	}
	return nil
}

// Step runs one pass. A fatal error (IsFatal) is returned at once; other
// errors (an RPC down, a refused call) are collected and returned after the
// pass, and the affected purchase is retried next Step. Each purchase moves
// at most one state per Step.
func (e *Engine) Step() error {
	e.AlertDeadlines()
	if err := e.breaker(); err != nil {
		return err
	}
	// Load the node's live schemes before anything can be signed: after a
	// primary pause a delivery signed with the paused scheme would never be
	// included, and could never be replaced.
	if err := e.q.RefreshEncryption(); err != nil {
		return fmt.Errorf("refresh encryption: %w", err)
	}
	var errs []error
	ok, err := e.q.CanSign()
	replaced := errors.Is(err, qwid.ErrSchemeReplaced)
	if err != nil {
		if !replaced {
			errs = append(errs, fmt.Errorf("can sign: %w", err))
		}
		ok = false
	}
	e.canSign = ok
	switch {
	case ok:
		delete(e.alerted, "cansign") // alert again on the next loss
	case replaced:
		// The wallet holds the superseded scheme's signer until a restart.
		e.alertOnce("schemereplaced", "cannot sign deliveries: "+qwid.ErrSchemeReplaced.Error()+
			"; not accepting purchases, not building deliveries (runbook: After a scheme replacement)")
	case err == nil:
		e.alertOnce("cansign", "cannot sign deliveries: the hot account has no registered key of the signature scheme in force that is this wallet's own, as its newest key of that slot (primary paused?): "+
			"not accepting purchases, not building deliveries; stop the bot, register the committed spare key, ack-hot-tx the registration and restart (runbook)")
	}
	if err := e.hotGuard(); err != nil {
		if IsFatal(err) {
			return err
		}
		errs = append(errs, err)
	}
	for _, phase := range []func() error{e.ingest, e.settled, e.signed, e.accepted, e.acceptSent, e.foreign, e.seen} {
		if err := phase(); err != nil {
			if IsFatal(err) {
				return err
			}
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// ingest stores new finalized purchases as Seen.
func (e *Engine) ingest() error {
	for {
		from := e.st.LastEthBlock() + 1
		if from < e.cfg.StartBlock {
			from = e.cfg.StartBlock
		}
		to := from + e.cfg.BlockRange - 1
		ps, last, err := e.chain.FinalizedPurchases(from, to)
		if err != nil {
			return fmt.Errorf("purchases %d..%d: %w", from, to, err)
		}
		var rs []store.Record
		for _, p := range ps {
			if _, ok := e.st.Get(p.ID); ok {
				continue
			}
			r := store.Record{ID: p.ID, Buyer: p.Buyer.Hex(), Qwid: p.Qwid, CreatedAt: p.CreatedAt, State: store.StateSeen}
			if p.QwdAmount > math.MaxInt64 {
				// QWID amounts are int64; such a purchase stays Pending
				// for its buyer to refund. QwdAmount 0 marks it.
				r.Note = fmt.Sprintf("qwdAmount %d does not fit int64", p.QwdAmount)
			} else {
				r.QwdAmount = int64(p.QwdAmount)
			}
			rs = append(rs, r)
		}
		cursor := e.st.LastEthBlock()
		if last >= from {
			cursor = last
		}
		// The range's purchases and its last block in one write (RF-11): a
		// write per purchase rewrote the whole store for each.
		if len(rs) > 0 || cursor != e.st.LastEthBlock() {
			if err := e.st.AddSeen(rs, cursor); err != nil {
				return fmt.Errorf("%w: purchases %d..%d: %v", errStore, from, last, err)
			}
		}
		if last < from || last < to {
			return nil
		}
	}
}

func qwidAddress(b [20]byte) common.Address {
	var a common.Address
	_ = a.Init(b[:]) // 20 bytes: cannot fail
	return a
}

// outstanding is what the hot account still owes: every AcceptSent, Accepted
// or Signed (not yet settled) delivery, with its fee reserve.
func (e *Engine) outstanding() int64 {
	var sum int64
	for _, st := range []store.State{store.StateAcceptSent, store.StateAccepted, store.StateSigned} {
		for _, r := range e.st.ByState(st) {
			sum += r.QwdAmount + e.cfg.DeliveryFee
		}
	}
	return sum
}

// seen accepts or rejects new purchases.
func (e *Engine) seen() error {
	recs := e.st.ByState(store.StateSeen)
	if len(recs) == 0 {
		return nil
	}
	balance, err := e.q.Balance(e.cfg.HotAddress)
	if err != nil {
		return fmt.Errorf("hot balance: %w", err)
	}
	owed := e.outstanding()
	var errs []error
	for _, r := range recs {
		e.AlertDeadlines() // a slow pass must not hold the deadline alert back (R1)
		if r.QwdAmount <= 0 {
			e.alertOnce(fmt.Sprintf("amount:%d", r.ID), fmt.Sprintf("purchase %d not accepted: %s; left for the buyer to refund", r.ID, r.Note))
			continue
		}
		st, err := e.chain.Status(r.ID)
		if err != nil {
			errs = append(errs, fmt.Errorf("purchase %d status: %w", r.ID, err))
			continue
		}
		switch st {
		case eth.StatusPending:
		case eth.StatusRefunded:
			// Rejected only once the witness's finalized block reads it
			// refunded too, and alerted (bot review R3-B, as R2-C).
			if err := e.rejectRefunded(r, "refunded on Ethereum before acceptance"); err != nil {
				if IsFatal(err) {
					return err
				}
				errs = append(errs, err)
			}
			continue
		case eth.StatusAccepted:
			// No stored intent to accept: this store is not the one that
			// accepted it (lost, or restored from a backup), so a delivery
			// may already exist on QWID. Never deliver it from here.
			r.State, r.Note = store.StateForeign, "accepted on chain without our intent - possible lost/restored store"
			if err := e.put(r); err != nil {
				return err
			}
			e.alertOnce(fmt.Sprintf("foreign:%d", r.ID), fmt.Sprintf("purchase %d: Accepted on chain without our intent - possible lost/restored store; parked, not delivering. Operator must verify on QWID that no delivery exists, then release it (saleBot release, runbook) or ownerRefund", r.ID))
			continue
		default:
			e.alertOnce(fmt.Sprintf("status:%d", r.ID), fmt.Sprintf("purchase %d: contract status %d for an unaccepted purchase", r.ID, st))
			continue
		}
		isToken, err := e.q.IsToken(qwidAddress(r.Qwid))
		if err != nil {
			errs = append(errs, fmt.Errorf("purchase %d token lookup: %w", r.ID, err))
			continue // neither accepted nor rejected on no answer
		}
		if reason := qwid.RecipientRefusal(qwidAddress(r.Qwid), e.cfg.HotAddress, isToken); reason != "" {
			if err := e.chain.Reject(r.ID); err != nil {
				errs = append(errs, fmt.Errorf("purchase %d reject: %w", r.ID, err))
				continue
			}
			r.State, r.Note = store.StateRejected, "recipient refused: "+reason
			if err := e.put(r); err != nil {
				return err
			}
			continue
		}
		if !e.mayDeliver() {
			continue // alerted once in Step / hotGuard
		}
		// Read for each purchase: an earlier accept() of this pass may have
		// waited minutes for its receipt (RF-7).
		now, err := e.chain.Now()
		if err != nil {
			errs = append(errs, fmt.Errorf("purchase %d: ethereum time: %w", r.ID, err))
			continue
		}
		if now < r.CreatedAt+int64(WithdrawalPeriod/time.Second) {
			continue
		}
		if now >= e.lastAccept(r) {
			e.alertOnce(fmt.Sprintf("late:%d", r.ID), fmt.Sprintf("purchase %d not accepted: within %s of the refund timeout; left for the buyer to refund", r.ID, e.cfg.AcceptMargin+acceptFinality))
			continue
		}
		need := r.QwdAmount + e.cfg.DeliveryFee
		if balance-owed < need {
			e.alertOnce(fmt.Sprintf("balance:%d", r.ID), fmt.Sprintf("purchase %d waiting: hot balance %d, owed %d, needs %d more; top up the sale account", r.ID, balance, owed, need))
			continue
		}
		// Store the intent before sending: only an AcceptSent purchase may
		// later be adopted as Accepted.
		if _, err := rand.Read(r.AcceptIntent[:]); err != nil {
			return err
		}
		r.State = store.StateAcceptSent
		if err := e.put(r); err != nil {
			return err
		}
		owed += need
		if err := e.accept(r.ID, r.AcceptIntent); err != nil {
			errs = append(errs, fmt.Errorf("purchase %d accept: %w", r.ID, err))
			continue
		}
		r.State = store.StateAccepted
		if err := e.put(r); err != nil {
			return err
		}
	}
	return errors.Join(errs...)
}

func (e *Engine) accept(id uint64, intent [32]byte) error {
	if e.cfg.CheckProofClient != nil {
		if err := e.cfg.CheckProofClient(); err != nil {
			return err
		}
	}
	return e.chain.Accept(id, intent)
}

// acceptDeadline is the last moment (exclusive, Ethereum time) a delivery
// may be built for r: AcceptMargin before the buyer may refund a Pending
// purchase.
func (e *Engine) acceptDeadline(r store.Record) int64 {
	return r.CreatedAt + int64((RefundTimeout-e.cfg.AcceptMargin)/time.Second)
}

// acceptFinality: accept() is sent only until acceptFinality before
// acceptDeadline. accepted() builds a delivery once accept() is final AND
// before acceptDeadline; an accept() final after it is never delivered, and
// the Accepted purchase refunds only from day 22 (bot review finding 4).
// Ethereum finality takes about 13-15 minutes (two epochs); 20 minutes
// covers it and the accept()'s own inclusion with a margin.
const acceptFinality = 20 * time.Minute

// lastAccept is the last moment (exclusive, Ethereum time) accept() may be
// sent for r.
func (e *Engine) lastAccept(r store.Record) int64 {
	return e.acceptDeadline(r) - int64(acceptFinality/time.Second)
}

// acceptSent resolves purchases whose accept() was sent (the intent stored)
// but not yet recorded as mined.
func (e *Engine) acceptSent() error {
	recs := e.st.ByState(store.StateAcceptSent)
	if len(recs) == 0 {
		return nil
	}
	var errs []error
	for _, r := range recs {
		e.AlertDeadlines() // a slow pass must not hold the deadline alert back (R1)
		st, err := e.chain.Status(r.ID)
		if err != nil {
			errs = append(errs, fmt.Errorf("purchase %d status: %w", r.ID, err))
			continue
		}
		switch st {
		case eth.StatusAccepted:
			// Our accept() was mined, then the bot stopped (or the call
			// reported an error) before storing it.
			r.State = store.StateAccepted
			if err := e.put(r); err != nil {
				return err
			}
		case eth.StatusRefunded:
			if err := e.rejectRefunded(r, "refunded on Ethereum before accept() was mined"); err != nil {
				if IsFatal(err) {
					return err
				}
				errs = append(errs, err)
			}
		case eth.StatusPending:
			// accept() never mined: send it again, only while still before
			// the deadline margin and while a delivery could be signed.
			if !e.mayDeliver() {
				continue
			}
			// Read for each purchase, as in seen (RF-7).
			now, err := e.chain.Now()
			if err != nil {
				errs = append(errs, fmt.Errorf("purchase %d: ethereum time: %w", r.ID, err))
				continue
			}
			if now < r.CreatedAt+int64(WithdrawalPeriod/time.Second) {
				continue
			}
			if now >= e.lastAccept(r) {
				e.alertOnce(fmt.Sprintf("late:%d", r.ID), fmt.Sprintf("purchase %d: accept() sent but not mined, and now within %s of the refund timeout; not resending, left for the buyer to refund", r.ID, e.cfg.AcceptMargin+acceptFinality))
				continue
			}
			if err := e.accept(r.ID, r.AcceptIntent); err != nil {
				errs = append(errs, fmt.Errorf("purchase %d accept (resend): %w", r.ID, err))
				continue
			}
			r.State = store.StateAccepted
			if err := e.put(r); err != nil {
				return err
			}
		default:
			e.alertOnce(fmt.Sprintf("status:%d", r.ID), fmt.Sprintf("purchase %d: accept sent but contract status %d; waiting", r.ID, st))
		}
	}
	return errors.Join(errs...)
}

// foreign keeps parked purchases parked; only a refund on Ethereum moves one
// (to Rejected). Release is an operator's act (store.Release).
func (e *Engine) foreign() error {
	var errs []error
	for _, r := range e.st.ByState(store.StateForeign) {
		e.AlertDeadlines() // a slow status read must not hold the deadline alert back (R1)
		st, err := e.chain.Status(r.ID)
		if err != nil {
			errs = append(errs, fmt.Errorf("purchase %d status: %w", r.ID, err))
			continue
		}
		if st == eth.StatusRefunded {
			if err := e.rejectRefunded(r, "refunded on Ethereum while parked ("+r.Note+")"); err != nil {
				if IsFatal(err) {
					return err
				}
				errs = append(errs, err)
			}
			continue
		}
		e.alertOnce(fmt.Sprintf("foreign:%d", r.ID), fmt.Sprintf("purchase %d parked (%s): not delivering; verify on QWID that no delivery exists, then release it (saleBot release, runbook) or ownerRefund", r.ID, r.Note))
	}
	return errors.Join(errs...)
}

// accepted signs, stores and broadcasts each accepted purchase's delivery.
func (e *Engine) accepted() error {
	recs := e.st.ByState(store.StateAccepted)
	if len(recs) == 0 {
		return nil
	}
	now, err := e.chain.Now()
	if err != nil {
		return fmt.Errorf("ethereum time: %w", err)
	}
	deliver := e.mayDeliver() // closed: alerted once in Step / hotGuard
	var errs []error
	for _, r := range recs {
		e.AlertDeadlines() // a slow pass must not hold the deadline alert back (R1)
		if !deliver && now < e.acceptDeadline(r) {
			continue // wait as Accepted; past the deadline it is alerted below
		}
		st, err := e.chain.Status(r.ID)
		if err != nil {
			errs = append(errs, fmt.Errorf("purchase %d status: %w", r.ID, err))
			continue
		}
		switch st {
		case eth.StatusAccepted:
			// Build only once accept() is final: before that a reorg can
			// drop it and leave the purchase refundable. Wait, never
			// re-send accept() while the latest block says Accepted.
			fst, err := e.chain.FinalizedStatus(r.ID)
			if err != nil {
				errs = append(errs, fmt.Errorf("purchase %d finalized status: %w", r.ID, err))
				continue
			}
			if fst != eth.StatusAccepted {
				continue
			}
			if !r.ReleasedByOperator {
				intent, err := e.chain.FinalizedIntent(r.ID)
				if err != nil {
					errs = append(errs, fmt.Errorf("purchase %d finalized intent: %w", r.ID, err))
					continue
				}
				if r.AcceptIntent == ([32]byte{}) || intent != r.AcceptIntent {
					r.State, r.Note = store.StateForeign, "finalized acceptance belongs to another delivery intent"
					if err := e.put(r); err != nil {
						return err
					}
					e.al.Alert(fmt.Sprintf("purchase %d: %s", r.ID, r.Note))
					continue
				}
			}
		case eth.StatusRefunded:
			if err := e.rejectRefunded(r, "refunded on Ethereum before the delivery was signed"); err != nil {
				if IsFatal(err) {
					return err
				}
				errs = append(errs, err)
			}
			continue
		default:
			e.alertOnce(fmt.Sprintf("status:%d", r.ID), fmt.Sprintf("purchase %d: stored accepted but contract status %d; not delivering", r.ID, st))
			continue
		}
		if now >= e.acceptDeadline(r) {
			// Accepted and never to be delivered: only the owner can refund
			// it before day 22 (an accept() final too late, a bot down).
			e.alertOnce(fmt.Sprintf("undelivered:%d", r.ID), fmt.Sprintf("purchase %d: accepted on Ethereum but past its delivery deadline (%s before day 15) with no delivery built; the bot never delivers it, and the buyer can refund it only from creation + %d days - stop the bot and ownerRefund it now (runbook, \"Manual refund of an Accepted purchase\", case \"No delivery signed\")", r.ID, e.cfg.AcceptMargin, ConfirmDeadline/(24*time.Hour)))
			continue
		}
		to := qwidAddress(r.Qwid)
		isToken, err := e.q.IsToken(to)
		if err != nil {
			errs = append(errs, fmt.Errorf("purchase %d token lookup: %w", r.ID, err))
			continue // no delivery on no answer
		}
		if reason := qwid.RecipientRefusal(to, e.cfg.HotAddress, isToken); reason != "" {
			e.alertOnce(fmt.Sprintf("refused:%d", r.ID), fmt.Sprintf("purchase %d accepted but its recipient is now refused (%s); not delivering, needs ownerRefund", r.ID, reason))
			continue
		}
		if e.cfg.CheckDelivery != nil {
			if err := e.cfg.CheckDelivery(r); err != nil {
				errs = append(errs, err)
				continue
			}
		}
		hash, txBytes, err := e.build(r.ID, to, r.QwdAmount)
		if err != nil {
			errs = append(errs, fmt.Errorf("purchase %d build: %w", r.ID, err))
			continue
		}
		r.State, r.QwidTxHash, r.QwidTxBytes = store.StateSigned, hash, txBytes
		if err := e.put(r); err != nil {
			return err // never broadcast what is not stored
		}
		if err := e.q.Broadcast(txBytes); err != nil {
			errs = append(errs, fmt.Errorf("purchase %d broadcast %x: %w", r.ID, hash, err))
		}
	}
	return errors.Join(errs...)
}

// seqGate reads the rewind sequence once for one decision in a pass.
type seqGate struct {
	done bool
	ok   bool
	err  error
}

func (g *seqGate) allow(q qwid.Client, seq uint64) bool {
	if !g.done {
		g.done = true
		_, now, err := q.Tip()
		if err != nil {
			g.err = err
			return false
		}
		g.ok = now%2 == 0 && now == seq
	}
	return g.ok && g.err == nil
}

// signed follows each stored delivery by its hash.
func (e *Engine) signed() error {
	var errs []error
	// The QWID height and rewind sequence, read once per pass immediately
	// before the first delivery status, and not at all when the pass reads
	// no status. A height taken after the status can be from a later chain.
	// A decision that pairs this height with a status reads the sequence
	// again (one read for that decision, shared by every record). An odd or
	// changed sequence leaves the record as it was.
	var height int64
	var seq uint64
	haveHeight := false
	var expiryGate, settleGate, voidGate seqGate
	refuse := func(id uint64, g *seqGate) bool {
		if g.allow(e.q, seq) {
			return false
		}
		if g.err != nil {
			errs = append(errs, fmt.Errorf("purchase %d: rewind sequence: %w", id, g.err))
		} else {
			errs = append(errs, fmt.Errorf("purchase %d: the node's rewind sequence changed; not acting this pass", id))
		}
		return true
	}
	var matures map[[32]byte]int64 // escrowDeadline's PEND read, once per pass
	for _, r := range e.st.ByState(store.StateSigned) {
		e.AlertDeadlines() // a slow pass must not hold the deadline alert back (N2)
		st, err := e.chain.Status(r.ID)
		if err != nil {
			errs = append(errs, fmt.Errorf("purchase %d status: %w", r.ID, err))
			continue
		}
		if !haveHeight {
			if height, seq, err = e.q.Tip(); err != nil {
				errs = append(errs, fmt.Errorf("height: %w", err))
				continue
			}
			haveHeight = true
		}
		loc, err := e.q.Location(r.QwidTxHash)
		if err != nil {
			errs = append(errs, fmt.Errorf("purchase %d location: %w", r.ID, err))
			continue
		}
		// HeldSettled is set again below while the delivery reads settled
		// and stays signed; any other put of r clears it.
		wasHeld := r.HeldSettled
		r.HeldSettled = ""
		if wasHeld != "" && loc != qwid.LocSettled {
			if err := e.put(r); err != nil {
				return err
			}
		}
		h := hex.EncodeToString(r.QwidTxHash[:])
		if loc != qwid.LocInEscrow {
			delete(e.escrowSeen, r.QwidTxHash) // a rewind can include it again, higher
		}
		if loc != qwid.LocVoided && r.VoidedHeight != 0 {
			// A rewind undid the void (R2-SALE-02). VoidedHeight stays: its
			// settlement is confirmed only as deep as the void had to be.
			where := fmt.Sprintf("in QWID block %d", r.VoidedHeight)
			if r.VoidedHeight == store.VoidBlockUnknown {
				where = "(the node did not say in which block)"
			}
			e.alertOnce(fmt.Sprintf("unvoided:%d:%d", r.ID, r.VoidedHeight), fmt.Sprintf("purchase %d: delivery %s is %s again after reading voided %s; carrying on - it settles unless cancelled again before it matures", r.ID, h, loc, where))
		}
		if loc == qwid.LocPending || loc == qwid.LocUnknown || loc == qwid.LocSettled {
			stamped, err := e.stamp(r.QwidTxBytes)
			if err != nil {
				e.alertOnce(fmt.Sprintf("stamp:%d", r.ID), fmt.Sprintf("purchase %d: stored delivery %s unreadable (%v); cannot tell when it expires or settles", r.ID, h, err))
				if loc == qwid.LocSettled {
					loc = qwid.LocInEscrow // cannot show the escrow delay has passed
				}
			} else {
				useHeight := loc == qwid.LocSettled || common.NeverIncludable(stamped, height) || height >= stamped+eth.InclusionAllowanceBlocks
				if useHeight && refuse(r.ID, &expiryGate) {
					continue
				}
				if loc == qwid.LocSettled {
					// Never settled before stamp + the escrow delay (M6).
					loc = qwid.SettledNotBefore(loc, stamped, height)
				} else if common.NeverIncludable(stamped, height) {
					// No block above stamp + 8640 includes it, and a fork
					// rewind brings back no block that deep (R2-SALE-02
					// follow-up N3, qwid.VoidFinal's margin).
					r.State, r.Note = store.StateHalted, "delivery expired unincluded - safe to ownerRefund"
					if err := e.put(r); err != nil {
						return err
					}
					e.alertOnce(fmt.Sprintf("expired:%d", r.ID), fmt.Sprintf("purchase %d: delivery %s (stamped at QWID height %d) expired unincluded at height %d; halted, safe to ownerRefund (runbook); no new delivery is signed", r.ID, h, stamped, height))
					continue
				} else if height >= stamped+eth.InclusionAllowanceBlocks {
					// The delivery budget allows InclusionAllowanceBlocks for
					// inclusion: past it the escrow may settle after the
					// settlement deadline (escrowDeadline judges it once included).
					e.alertOnce(fmt.Sprintf("uninclusion:%d", r.ID), fmt.Sprintf("purchase %d: delivery %s (stamped at QWID height %d) is not included at height %d, %d blocks after its stamp: its escrow may settle after the settlement deadline; the bot alerts again if it is included too late (runbook)", r.ID, h, stamped, height, height-stamped))
				}
			}
		}
		switch loc {
		case qwid.LocPending, qwid.LocUnknown, qwid.LocInEscrow:
			if loc == qwid.LocInEscrow {
				// Before the refund branch: a primary reading Refunded
				// must not silence it (bot review R2-B).
				if err := e.escrowDeadline(r, &matures); err != nil {
					errs = append(errs, err)
				}
			}
			if st == eth.StatusRefunded {
				// Not re-broadcast either way (st is not Accepted).
				if final, err := e.refundFinal(r.ID); err != nil {
					errs = append(errs, err)
				} else if final {
					e.alertOnce(fmt.Sprintf("refunded:%d", r.ID), fmt.Sprintf("purchase %d was refunded on Ethereum while its delivery %s is %s: not re-broadcasting; cancel it or drain the hot account (runbook)", r.ID, h, loc))
				}
				continue
			}
			if loc == qwid.LocInEscrow {
				continue
			}
			now, err := e.chain.Now()
			if err != nil {
				errs = append(errs, err)
				continue
			}
			if now >= e.acceptDeadline(r) {
				continue
			}
			if st != eth.StatusAccepted {
				continue
			}
			if e.cfg.CheckDelivery != nil {
				if err := e.cfg.CheckDelivery(r); err != nil {
					errs = append(errs, err)
					continue
				}
			}
			if err := e.q.Broadcast(r.QwidTxBytes); err != nil {
				errs = append(errs, fmt.Errorf("purchase %d re-broadcast %s: %w", r.ID, h, err))
			}
		case qwid.LocSettled:
			wait := false
			if wasHeld == "" {
				var err error
				if wait, err = e.lateSettled(r, h); err != nil {
					return err
				}
				// Still signed, not held: judged again next pass. A refund
				// does not wait: a final one halts and trips below at once.
				if wait && st != eth.StatusRefunded {
					continue
				}
			}
			if st == eth.StatusRefunded {
				if final, err := e.refundFinal(r.ID); err != nil || !final {
					if err != nil {
						errs = append(errs, err)
					}
					if wait {
						continue // not held either: the CRED wait goes on
					}
					if err := e.holdSettled(r, wasHeld, heldRefund); err != nil {
						return err
					}
					continue
				}
				r.State, r.Note = store.StateHalted, noteRefundedSigned
				if err := e.haltAndTrip(r); err != nil { // the QWD delivered, the payment refunded (R2-D)
					return err
				}
				e.al.Alert(fmt.Sprintf("purchase %d: delivery %s settled but the purchase was refunded on Ethereum; halted", r.ID, h))
				continue
			}
			if err := e.noVoidRecord(r, "moving it to settled"); err != nil {
				errs = append(errs, err)
				if err := e.holdSettled(r, wasHeld, heldVoid); err != nil {
					return err
				}
				continue
			}
			// height was read above, for the escrow-delay check.
			if refuse(r.ID, &settleGate) {
				continue
			}
			if r.VoidedHeight != 0 {
				// The pass's height can lie below the fork that undid the
				// void: count from the tip as it is after this DETS read
				// (R2-SALE-02 review F5).
				if height, err = e.q.Height(); err != nil {
					errs = append(errs, fmt.Errorf("height: %w", err))
					continue
				}
			}
			r.State, r.SettledHeight = store.StateSettled, height
			if err := e.put(r); err != nil {
				return err
			}
		case qwid.LocVoided:
			// The depth counts from the block that voided it, as the node
			// holds it now: a void undone and redone higher up while the bot
			// was not looking starts again (R2-SALE-02 review F2, F3). The
			// height is read first: judged against a later void block it
			// can only make the void look younger (follow-up N6).
			if height, err = e.q.Height(); err != nil {
				errs = append(errs, fmt.Errorf("height: %w", err))
				continue
			}
			haveHeight = true
			c, voided, err := e.q.VoidHeight(r.QwidTxHash)
			if refuse(r.ID, &voidGate) {
				continue
			}
			if err == nil && !voided {
				err = errors.New("DETS reads it voided, VOID finds no void record")
			}
			refused := false
			if err == nil {
				err = qwid.VoidBlockRefusal(c, height)
				refused = err != nil
			}
			if err != nil {
				if r.VoidedHeight == 0 {
					// It read voided: a settlement that follows a rewind
					// waits as deep as after a known void (follow-up N1).
					r.VoidedHeight = store.VoidBlockUnknown
					if err := e.put(r); err != nil {
						return err
					}
				}
				if refused {
					// A sync batch can apply block c and more between the
					// height read and VOID, so an honest c is refused once;
					// keyed by c, a later refusal alerts again.
					e.alertOnce(fmt.Sprintf("void-block:%d:%d", r.ID, c), fmt.Sprintf("purchase %d: delivery %s reads voided, but %v; not halting - the node may still be syncing (read again every poll) or have a bug; a later settlement is confirmed only %d blocks after it", r.ID, h, err, common.MaxForkRewindDepth+1))
				} else {
					e.alertOnce(fmt.Sprintf("void-block:%d", r.ID), fmt.Sprintf("purchase %d: delivery %s reads voided but the node does not say in which block (%v); not halting, and a later settlement is confirmed only %d blocks after it - upgrade the node if it does not know VOID", r.ID, h, err, common.MaxForkRewindDepth+1))
				}
				errs = append(errs, fmt.Errorf("purchase %d void block: %w", r.ID, err))
				continue
			}
			if r.VoidedHeight != c {
				r.VoidedHeight = c
				if err := e.put(r); err != nil {
					return err
				}
			}
			if !qwid.VoidFinal(c, height) {
				e.alertOnce(fmt.Sprintf("voided:%d:%d", r.ID, c), fmt.Sprintf("purchase %d: delivery %s reads voided in QWID block %d (tip %d); a rewind can still undo it, halting at height %d if it stays voided - do not refund yet (saleBot void-status)", r.ID, h, c, height, c+common.MaxForkRewindDepth+1))
				continue
			}
			r.State, r.Note = store.StateHalted, "delivery voided (cancelled or expired)"
			if err := e.put(r); err != nil {
				return err
			}
			e.al.Alert(fmt.Sprintf("purchase %d: delivery %s was voided in QWID block %d (tip %d); halted, needs a human (no new delivery is signed)", r.ID, h, c, height))
		default:
			e.alertOnce(fmt.Sprintf("loc:%d", r.ID), fmt.Sprintf("purchase %d: delivery %s in unexpected state %s; waiting", r.ID, h, loc))
		}
	}
	return errors.Join(errs...)
}

// Why a delivery that reads settled on QWID stays signed (Record.HeldSettled),
// each naming the runbook row of the alert that raised the hold.
const (
	heldRefund = `the primary Ethereum RPC reads the purchase refunded and the witness's finalized block does not (or cannot be read) - runbook row of "the primary Ethereum RPC reads it refunded"`
	heldVoid   = `the node gives no clean "no void record" answer - runbook row of "reads settled but the node gives no clean"`
)

// holdSettled stores why r, read settled on QWID, stays signed, when it
// changed since the last pass (was): the deadline alert says so after a
// restart too (R2-SALE-06 R2).
func (e *Engine) holdSettled(r store.Record, was, why string) error {
	if was == why {
		return nil
	}
	r.HeldSettled = why
	return e.put(r)
}

// AlertDeadlines alerts once per purchase, on the bot's own clock and reading
// neither chain, whose delivery is signed but not settled confirmAlertMargin
// before the settlement deadline (createdAt + RefundTimeout; a credit at or
// after it can never be confirmed), or settled - or read settled on QWID and
// held in Signed (Record.HeldSettled) - but not stored as confirmed
// graceAlertMargin before the buyer can refund it (createdAt +
// ConfirmDeadline): whatever keeps it from Confirmed, a human hears of it in
// time (R2-SALE-06, D2) - for a settled delivery a refusing or silent witness,
// a confirmer without ETH, a proof not relayed or attesters not approving; for
// a signed one a delivery still pending or in escrow (the QWID node down, the
// chain stalled), which an escrow cancellation can still stop (N5); a held one
// says not to cancel (R2); one alerted as unsettled that then settles gets a
// correction at once. Step runs it first and before each record of every
// phase but ingest (a slow pass, N2, R1); the main loop also on a pass it
// skips. It scans the store at most once a minute of the bot's clock (R4: per
// record it made a pass quadratic), so the alert comes within a minute of its
// margin.
func (e *Engine) AlertDeadlines() {
	now := e.cfg.Clock()
	if d := now.Sub(e.deadlinesAt); !e.deadlinesAt.IsZero() && d >= 0 && d < time.Minute {
		return
	}
	e.deadlinesAt = now
	clock := now.Unix()
	for _, st := range []store.State{store.StateSigned, store.StateSettled} {
		for _, r := range e.st.ByStateWithoutTx(st) {
			unsettled := st == store.StateSigned && r.HeldSettled == ""
			deadline, margin := r.CreatedAt+int64(ConfirmDeadline/time.Second), graceAlertMargin
			if unsettled {
				deadline, margin = r.CreatedAt+int64(RefundTimeout/time.Second), confirmAlertMargin
			}
			// A delivery alerted as unsettled that then settled (held or
			// not) gets a correction of the "cancel it" text at once, under
			// its own key: its deadline alert below still comes at its margin.
			if !unsettled && e.alerted[fmt.Sprintf("unsettled-deadline:%d", r.ID)] && !e.alerted[fmt.Sprintf("late-settled:%d", r.ID)] {
				why := "; it is no longer at risk of the settlement deadline"
				if r.HeldSettled != "" {
					why = " but held as signed: " + r.HeldSettled
				}
				e.alertOnce(fmt.Sprintf("settled-after-alert:%d", r.ID), fmt.Sprintf("purchase %d: delivery %x settled on QWID%s; disregard the earlier \"signed but not settled\" alert - do not cancel or refund on it (runbook)", r.ID, r.QwidTxHash, why))
			}
			if clock < deadline-int64(margin/time.Second) {
				continue
			}
			if st == store.StateSigned && r.HeldSettled != "" {
				// Its own key: a hold found after the other text went out
				// (a restart or a settlement in the last hour) corrects it.
				e.alertOnce(fmt.Sprintf("held-deadline:%d", r.ID), fmt.Sprintf("purchase %d: delivery %x settled on QWID but held as signed: %s; the buyer can refund in %d minutes - do not cancel or refund on this alert", r.ID, r.QwidTxHash, r.HeldSettled, max(0, deadline-clock)/60))
			} else if st == store.StateSigned {
				e.alertOnce(fmt.Sprintf("unsettled-deadline:%d", r.ID), fmt.Sprintf("purchase %d: delivery %x signed but not settled on QWID; it can be confirmed only if it settles within %d minutes (the settlement deadline) - if it cannot, cancel it while it is in escrow, then refund (runbook)", r.ID, r.QwidTxHash, max(0, deadline-clock)/60))
			} else {
				e.alertOnce(fmt.Sprintf("unconfirmed:%d", r.ID), fmt.Sprintf("purchase %d: delivered and settled but not stored as confirmed; the buyer can refund in %d minutes (runbook)", r.ID, max(0, deadline-clock)/60))
			}
		}
	}
}

// breaker trips the circuit breaker (R3-WEB-02) for every purchase whose
// delivery is signed or settled, not stored as confirmed, when the bot's clock
// reaches createdAt + ConfirmDeadline: the buyer can now refund a purchase whose
// QWD may have reached it. The trip is kept in the store; until an operator
// acknowledges it (saleBot ack-breaker) no purchase is accepted and no delivery
// built (mayDeliver), while deliveries already signed settle and confirm as
// before. Store only, so a QWID or Ethereum fault never holds it back; a
// failed write is fatal.
func (e *Engine) breaker() error {
	// An earlier version may have left such a purchase halted without its
	// trip: the oldest wrote none, a later one wrote it in a second store
	// write that a stop could lose.
	for _, r := range e.st.ByStateWithoutTx(store.StateHalted) {
		if r.Note != noteRefundedSigned && r.Note != noteRefundedSettled {
			continue
		}
		added, err := e.st.TripBreaker(r.ID, store.CauseRefunded)
		if err != nil {
			return fmt.Errorf("%w: purchase %d: circuit breaker: %v", errStore, r.ID, err)
		}
		if added {
			e.alertOnce(fmt.Sprintf("refund-trip:%d", r.ID), fmt.Sprintf("purchase %d: halted (%s) with no circuit breaker trip in the store (written by an earlier version); tripped now (runbook)", r.ID, r.Note))
		}
	}
	clock := e.cfg.Clock().Unix()
	for _, st := range []store.State{store.StateSigned, store.StateSettled} {
		for _, r := range e.st.ByStateWithoutTx(st) {
			if clock < r.CreatedAt+int64(ConfirmDeadline/time.Second) {
				continue
			}
			if err := e.trip(r.ID, store.CauseUnconfirmed); err != nil {
				return err
			}
		}
	}
	if trips := e.st.BreakerTrips(); len(trips) > 0 {
		var ids []uint64
		for _, t := range trips {
			ids = append(ids, t.ID)
		}
		causes := store.FormatTrips(trips)
		e.alertOnce("breaker:"+causes, fmt.Sprintf("circuit breaker tripped by purchase(s) %v (%s): the QWD possibly delivered for a purchase that will not be confirmed; not accepting purchases, not building deliveries until an operator runs saleBot ack-breaker (runbook)", ids, causes))
	}
	return nil
}

// The notes of a purchase halted because its refund became final after its
// delivery settled: read settled for the first time (signed) and stored
// settled. Such a record always carries a store.CauseRefunded trip.
const (
	noteRefundedSigned  = "delivery settled but the purchase was refunded on Ethereum"
	noteRefundedSettled = "payment refunded after native delivery settled"
)

// haltAndTrip stores r, halted on a final refund after its delivery settled,
// and its store.CauseRefunded trip in one write (RF-3): written one after the
// other, a stop between them left a halted record that no pass trips again,
// and sales resumed unacknowledged. A failed write is fatal.
func (e *Engine) haltAndTrip(r store.Record) error {
	if err := e.st.PutAndTrip(r, store.CauseRefunded); err != nil {
		return fmt.Errorf("%w: purchase %d: halt and circuit breaker: %v", errStore, r.ID, err)
	}
	return nil
}

// trip trips the circuit breaker for purchase id and cause
// (store.TripBreaker: once per cause; an acknowledged cause never again). A
// failed write is fatal.
func (e *Engine) trip(id uint64, cause string) error {
	if _, err := e.st.TripBreaker(id, cause); err != nil {
		return fmt.Errorf("%w: purchase %d: circuit breaker: %v", errStore, id, err)
	}
	return nil
}

// credWait is how long lateSettled waits for CRED to give a credit time for
// a delivery read settled after the settlement deadline before the bot's
// clock decides.
const credWait = time.Hour

// lateSettled judges a delivery read settled for the first time (bot review
// R2-A, R3-A). The node's own credit record decides, by the attesters' rule
// (attestRefusal): credited before createdAt + RefundTimeout, the bridge
// recognizes it - nothing trips, and a "signed but not settled" alert gets its
// correction; credited at or after it, the buyer can refund from day 22 and
// keep the QWD. While CRED answers no credit, no answer or a fault and the
// bot's clock is past the deadline, it reports wait: the record stays signed
// and is judged again next pass, for up to credWait from the first such read;
// then the bot's clock stands in for the credit time, conservatively, and the
// breaker trips. A failed trip write is fatal.
func (e *Engine) lateSettled(r store.Record, h string) (wait bool, err error) {
	deadline := r.CreatedAt + int64(RefundTimeout/time.Second)
	var what string
	c, ok, err := e.q.Credit(r.QwidTxHash)
	now := e.cfg.Clock().Unix()
	since, waiting := e.credWaitSince[r.ID]
	delete(e.credWaitSince, r.ID)
	switch {
	case err == nil && ok && c.SettledTime < deadline:
		return false, nil
	case err == nil && ok:
		what = fmt.Sprintf("credited on QWID at %s (block %d), after the settlement deadline (creation + %d days):", time.Unix(c.SettledTime, 0).UTC().Format(time.RFC3339), c.Settled, RefundTimeout/(24*time.Hour))
	case now < deadline:
		return false, nil
	default:
		node := "holds no credit for it (CRED)"
		if err != nil {
			node = fmt.Sprintf("did not answer for its credit (%v)", err)
		}
		if !waiting {
			since = now
		}
		if now < since+int64(credWait/time.Second) {
			e.credWaitSince[r.ID] = since
			e.alertOnce(fmt.Sprintf("late-settled-unknown:%d", r.ID), fmt.Sprintf("purchase %d: delivery %s reads settled on QWID after the settlement deadline (creation + %d days) by the bot's clock, and the node %s: the bot cannot tell whether it settled before the deadline (it is settled: do not cancel or refund on it). Retrying each poll; the circuit breaker trips on the bot's clock after %d h without a credit time, and in any case at day %d if the purchase is unconfirmed - check that the node answers CRED, and saleBot attest -dry-run (runbook)", r.ID, h, RefundTimeout/(24*time.Hour), node, credWait/time.Hour, ConfirmDeadline/(24*time.Hour)))
			return true, nil
		}
		what = fmt.Sprintf("first read settled on QWID after the settlement deadline (creation + %d days) and the node %s: unless its credit is earlier,", RefundTimeout/(24*time.Hour), node)
	}
	if err := e.trip(r.ID, store.CauseLateSettle); err != nil {
		return false, err
	}
	e.alertOnce(fmt.Sprintf("late-settled:%d", r.ID), fmt.Sprintf("purchase %d: delivery %s %s the bridge will not recognize it and the buyer can refund on day %d and keep the QWD - a loss; circuit breaker tripped (runbook)", r.ID, h, what, ConfirmDeadline/(24*time.Hour)))
	return false, nil
}

// rejectRefunded moves r, which the primary reads Refunded and for which no
// delivery was signed, to Rejected once the witness's finalized block reads
// it refunded too (refundFinal: one primary read used to end an Accepted
// purchase for good, undelivered and unalerted, bot review R2-C), and
// alerts once. A failed write is fatal (IsFatal).
func (e *Engine) rejectRefunded(r store.Record, note string) error {
	if final, err := e.refundFinal(r.ID); err != nil || !final {
		return err
	}
	r.State, r.Note = store.StateRejected, note
	if err := e.put(r); err != nil {
		return err
	}
	e.alertOnce(fmt.Sprintf("rejected:%d", r.ID), fmt.Sprintf("purchase %d: %s; record rejected, nothing delivered", r.ID, note))
	return nil
}

// escrowDeadline alerts once per purchase whose delivery, in escrow, may
// settle at or after the settlement deadline (createdAt + RefundTimeout): the
// bridge never recognizes such a credit, while the buyer keeps the QWD and
// refunds the purchase from day 22 - it must be cancelled before it leaves
// escrow. The settle height is PEND's (exact; *matures caches the hot
// account's escrow list for the pass) or, for a delivery PEND does not list
// (it lists 50 per pool) or on a PEND fault, the tip this run first read it in
// escrow at plus the escrow delay: never below the true one, so the alert can
// come early, never late. The time is the bot's clock plus BlocksSecondsBound
// of the blocks left.
func (e *Engine) escrowDeadline(r store.Record, matures *map[[32]byte]int64) error {
	height, err := e.q.Height() // after this pass's DETS read of r
	if err != nil {
		return fmt.Errorf("height: %w", err)
	}
	seen, ok := e.escrowSeen[r.QwidTxHash]
	if !ok {
		seen = height
		e.escrowSeen[r.QwidTxHash] = seen
	}
	var perr error
	if *matures == nil {
		*matures = map[[32]byte]int64{}
		ps, err := e.q.PendingFrom(e.cfg.HotAddress)
		if err != nil {
			perr = fmt.Errorf("purchase %d: escrow settle height: %w", r.ID, err)
		}
		for _, p := range ps {
			if p.Pool == "escrow" && p.MaturesAt > 0 {
				(*matures)[p.Hash] = p.MaturesAt
			}
		}
	}
	settle, exact := (*matures)[r.QwidTxHash]
	basis := "the node's escrow list"
	if !exact {
		settle, basis = seen+qwid.EscrowDelayBlocks, fmt.Sprintf("at the latest: first read in escrow at height %d", seen)
	}
	deadline := r.CreatedAt + int64(RefundTimeout/time.Second)
	if at := e.cfg.Clock().Unix() + int64(eth.BlocksSecondsBound(settle-height)); at >= deadline {
		e.alertOnce(fmt.Sprintf("late-settle:%d", r.ID), fmt.Sprintf("purchase %d: delivery %x is in escrow and settles at QWID height %d (%s; tip %d), which may be after the settlement deadline: the bridge would never recognize it while the buyer keeps the QWD and refunds - cancel it in its 720-block escrow window, then refund (runbook)", r.ID, r.QwidTxHash, settle, basis, height))
	}
	return perr
}

// settled confirms deliveries SettleConfirmations blocks after settlement.
func (e *Engine) settled() error {
	recs := e.st.ByState(store.StateSettled)
	if len(recs) == 0 {
		return nil
	}
	height, err := e.q.Height()
	if err != nil {
		return fmt.Errorf("height: %w", err)
	}
	var errs []error
	for _, r := range recs {
		e.AlertDeadlines() // a slow pass must not hold the deadline alert back (N2)
		st, err := e.chain.Status(r.ID)
		if err != nil {
			errs = append(errs, fmt.Errorf("purchase %d status: %w", r.ID, err))
			continue
		}
		switch st {
		case eth.StatusAccepted:
		case eth.StatusRefunded:
			if final, err := e.refundFinal(r.ID); err != nil || !final {
				if err != nil {
					errs = append(errs, err)
				}
				continue
			}
			r.State, r.Note = store.StateHalted, noteRefundedSettled
			if err := e.haltAndTrip(r); err != nil { // the QWD delivered, the payment refunded (R2-D)
				return err
			}
			e.al.Alert(fmt.Sprintf("purchase %d: %s; QWID transaction %x", r.ID, r.Note, r.QwidTxHash))
			continue
		case eth.StatusConfirmed:
			// The primary reads confirm() mined (in an earlier pass, or
			// before a stop).
			send, err := e.storeConfirmed(&r)
			if err != nil {
				if IsFatal(err) {
					return err
				}
				errs = append(errs, err)
				continue
			}
			if !send {
				continue
			}
			// The witness does not see it: confirm through the witness
			// checks below, never trusting the primary's status alone.
		default:
			e.alertOnce(fmt.Sprintf("status:%d", r.ID), fmt.Sprintf("purchase %d: delivered but contract status %d; cannot confirm", r.ID, st))
			continue
		}
		depth := e.cfg.SettleConfirmations
		if r.VoidedHeight != 0 {
			// It read voided before: a rewind back to the cancellation's
			// branch voids it again, so it is confirmed only as deep as a
			// void would be final (R2-SALE-02 review F5).
			depth = max(depth, common.MaxForkRewindDepth+1)
		}
		if height < r.SettledHeight+depth {
			continue
		}
		loc, err := e.q.Location(r.QwidTxHash)
		if err != nil {
			errs = append(errs, fmt.Errorf("purchase %d location: %w", r.ID, err))
			continue
		}
		if loc == qwid.LocSettled {
			stamped, err := e.stamp(r.QwidTxBytes)
			if err != nil {
				loc = qwid.LocInEscrow
			} else {
				loc = qwid.SettledNotBefore(loc, stamped, height)
			}
		}
		if loc != qwid.LocSettled {
			e.alertOnce(fmt.Sprintf("unsettled:%d", r.ID), fmt.Sprintf("purchase %d: delivery %x was settled, now %s; not confirming", r.ID, r.QwidTxHash, loc))
			continue
		}
		if err := e.noVoidRecord(r, "confirming"); err != nil {
			errs = append(errs, err)
			continue
		}
		now, err := e.chain.Now()
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if now >= r.CreatedAt+int64(ConfirmDeadline/time.Second) {
			e.alertOnce(fmt.Sprintf("proof-deadline:%d", r.ID), fmt.Sprintf("purchase %d: delivery proof deadline (confirm() before creation + %d days) passed; buyer can reclaim payment", r.ID, ConfirmDeadline/(24*time.Hour)))
			continue
		}
		if e.cfg.CheckConfirmation != nil {
			if err := e.cfg.CheckConfirmation(r); err != nil {
				errs = append(errs, e.confirmCheckFailed(&r, fmt.Errorf("purchase %d: confirm() not sent; pre-send check: %w", r.ID, err)))
				continue
			}
			e.witnessUp()
			if r.CheckFailSince != 0 {
				r.CheckFailSince = 0
				if err := e.put(r); err != nil {
					return err
				}
			}
		}
		if err := e.chain.Confirm(r.ID, r.QwidTxHash); err != nil {
			errs = append(errs, fmt.Errorf("purchase %d confirm: %w", r.ID, err))
			continue
		}
		if e.cfg.WitnessFinalizedStatus != nil && (r.ConfirmSince == 0 || (st == eth.StatusAccepted && r.ConfirmSeen)) {
			// The witness clock starts at the first confirm() the primary
			// reports mined, and again at one sent after the witness had read
			// the last one at its head - a reorg dropped it (N4); never for a
			// receipt the witness never saw (F2). A crash before this write
			// costs one early alert.
			r.ConfirmSince, r.ConfirmSeen = e.cfg.Clock().Unix(), false
			if err := e.put(r); err != nil {
				return err
			}
		}
		if _, err := e.storeConfirmed(&r); err != nil {
			if IsFatal(err) {
				return err
			}
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Witness alert bounds (R2-SALE-06), on the bot's own clock.
const (
	// witnessSeen: how long after its own confirm() was sent the bot lets the
	// witness's head not see it (inclusion and the witness lagging a block or
	// two) before it alerts and sends again.
	witnessSeen = 2 * time.Minute
	// witnessFinalityAlert: how long the witness may see confirm() at its
	// head but not at its finalized block (Ethereum finality, about 15
	// minutes) before the bot alerts.
	witnessFinalityAlert = time.Hour
	// witnessDownAlert: how long the witness reads may fail before the bot
	// alerts.
	witnessDownAlert = 5 * time.Minute
	// confirmAlertMargin: a signed delivery not settled this long before the
	// settlement deadline gets an alert. One twenty-fourth of the delivery
	// window (RefundTimeout - WithdrawalPeriod, 24 h): the bot delivers no
	// later than AcceptMargin (at least the 9,915 s budget floor) before the
	// deadline and the budget covers inclusion and the 720-block escrow, so
	// an honest delivery is settled more than this before it.
	confirmAlertMargin = (RefundTimeout - WithdrawalPeriod) / 24
	// graceAlertMargin: a settled purchase not stored confirmed this long
	// before the buyer can refund it (ConfirmDeadline) gets an alert. One
	// day of the seven-day proof grace: an honest purchase is settled before
	// day 15 and confirmed within AttesterAllowance and a few blocks after
	// it, and a day leaves time to fund the confirmer, restore a witness,
	// relay a proof or reach an attester.
	graceAlertMargin = ProofGrace / 7
	// AttesterAllowance: in attested mode, how long after the earliest
	// approval (the credit MaxForkRewindDepth + 1 blocks deep) the bot waits
	// for 2 of the 3 attesters (saleBot attest, run by each attester) before
	// it alerts (witness-sim). One day of the seven-day proof grace.
	AttesterAllowance = 24 * time.Hour
)

// attestedSimAlert is witness-sim's bound in attested mode: the blocks from
// the bot's first pre-send check (SettleConfirmations after the credit) to the
// earliest approval, with margin (eth.BlocksSecondsBound), plus
// AttesterAllowance.
func (e *Engine) attestedSimAlert() time.Duration {
	n := common.MaxForkRewindDepth + 1 - e.cfg.SettleConfirmations
	return AttesterAllowance + time.Duration(eth.BlocksSecondsBound(n))*time.Second
}

// storeConfirmed stores r as Confirmed (terminal) once the witness reads it
// Confirmed at its finalized block (R2-SALE-06): the primary's status or
// receipt alone may be made up, and a record stored Confirmed is never
// confirmed again while the buyer refunds the purchase at day 15. Until then
// r stays settled. It reports send when the witness does not see confirm()
// at all, neither at its finalized block nor at its head, beyond witnessSeen
// after this store's own confirm(): the caller then confirms through the
// witness checks again. It alerts once per purchase for a disagreement - at
// once when the witness does not see confirm() at all, after
// witnessFinalityAlert when it sees it only at its head - and once more if
// the witness's finalized block reads neither Accepted nor Confirmed (the
// buyer refunded). The witness is never asked isSettled at its finalized
// block: confirm() checks it on chain, so Confirmed there implies it held,
// and the pre-send check (Config.CheckConfirmation) simulates confirm() at
// the witness's head, which reads it with the exact arguments.
func (e *Engine) storeConfirmed(r *store.Record) (send bool, err error) {
	if e.cfg.WitnessFinalizedStatus == nil {
		r.State = store.StateConfirmed
		return false, e.put(*r)
	}
	fin, err := e.cfg.WitnessFinalizedStatus(r.ID)
	head := fin
	if err == nil && fin == eth.StatusAccepted && e.cfg.WitnessHeadStatus != nil {
		head, err = e.cfg.WitnessHeadStatus(r.ID)
	}
	if err != nil {
		return false, e.witnessDown(fmt.Errorf("purchase %d: confirm() mined per the primary RPC; witness read: %w", r.ID, err))
	}
	e.witnessUp()
	now := e.cfg.Clock().Unix()
	switch {
	case fin == eth.StatusConfirmed:
		r.State = store.StateConfirmed
		return false, e.put(*r)
	case fin != eth.StatusAccepted:
		e.alertOnce(fmt.Sprintf("witness-status:%d", r.ID), fmt.Sprintf("purchase %d: the primary Ethereum RPC reads confirm() mined, the witness reads status %d at its finalized block; not stored as confirmed", r.ID, fin))
		return false, nil
	case head == eth.StatusConfirmed: // Ethereum finality
		if r.ConfirmSince == 0 || !r.ConfirmSeen {
			if r.ConfirmSince == 0 {
				r.ConfirmSince = now
			}
			r.ConfirmSeen = true
			if err := e.put(*r); err != nil {
				return false, err
			}
		}
		if now-r.ConfirmSince >= int64(witnessFinalityAlert/time.Second) {
			e.alertOnce(fmt.Sprintf("witness-final:%d", r.ID), fmt.Sprintf("purchase %d: the witness Ethereum RPC reads confirm() at its head but not at its finalized block, %d minutes on; not stored as confirmed (Ethereum finality stalled, or the witness's finalized block is stale)", r.ID, (now-r.ConfirmSince)/60))
		}
		return false, nil
	case r.ConfirmSince != 0 && now-r.ConfirmSince < int64(witnessSeen/time.Second):
		return false, nil // this store's confirm() may be just mined
	default:
		e.alertOnce(fmt.Sprintf("witness-seen:%d", r.ID), fmt.Sprintf("purchase %d: the primary Ethereum RPC reads confirm() mined, the witness does not (status %d at its head); confirming through the witness checks again - one of the two RPCs is wrong (runbook)", r.ID, head))
		return true, nil
	}
}

// witnessDown notes a failed witness read or check and alerts once when the
// witness reads have failed, with no success in between, for
// witnessDownAlert: fail-closed, never silent (no confirm() is sent and none
// stored while the witness does not answer). It returns err.
func (e *Engine) witnessDown(err error) error {
	now := e.cfg.Clock()
	if e.witnessDownSince.IsZero() {
		e.witnessDownSince = now
	}
	if d := now.Sub(e.witnessDownSince); d >= witnessDownAlert {
		e.alertOnce("witness-down", fmt.Sprintf("the witness Ethereum RPC reads have failed for %v: no confirm() is sent and none stored as confirmed until it answers (last: %v)", d.Truncate(time.Second), err))
	}
	return err
}

// ErrPrimaryCheck marks a failure of confirm()'s pre-send check at the
// primary Ethereum RPC - its read of the purchase's finalized delivery
// intent - rather than at the witness (R2-SALE-06 N7); Config.
// CheckConfirmation wraps it.
var ErrPrimaryCheck = errors.New("primary Ethereum RPC")

// confirmCheckFailed notes a failed pre-send check of confirm() (err, from
// Config.CheckConfirmation). One that failed at the witness while its status
// read fails too counts toward the down alert. Otherwise - the witness
// answers and refused or failed the confirm() simulation (the delivery proof
// not relayed yet, a disagreement, its eth_call alone failing), or the
// primary failed (ErrPrimaryCheck) - it alerts once per purchase
// witnessFinalityAlert after the first such failure on the bot's clock, kept
// in the store across restarts (CheckFailSince; F4 residual), naming the RPC
// that failed last; in attested mode a simulation failure only after
// attestedSimAlert (the attesters' approvals come later than a relayed
// proof). The two share the clock: a primary failure after a long attested
// wait alerts at once. It returns err.
func (e *Engine) confirmCheckFailed(r *store.Record, err error) error {
	if e.cfg.WitnessFinalizedStatus == nil {
		return err
	}
	primary := errors.Is(err, ErrPrimaryCheck)
	if !primary {
		if _, rerr := e.cfg.WitnessFinalizedStatus(r.ID); rerr != nil {
			return e.witnessDown(err)
		}
		e.witnessUp()
	}
	now := e.cfg.Clock().Unix()
	if r.CheckFailSince == 0 {
		r.CheckFailSince = now
		if perr := e.put(*r); perr != nil {
			return perr
		}
	}
	failed := now - r.CheckFailSince
	switch {
	case primary:
		if failed >= int64(witnessFinalityAlert/time.Second) {
			e.alertOnce(fmt.Sprintf("primary-check:%d", r.ID), fmt.Sprintf("purchase %d: confirm()'s pre-send check has failed for %d minutes, last at the primary Ethereum RPC reading the purchase's finalized delivery intent; confirm() not sent (last: %v)", r.ID, failed/60, err))
		}
	case e.cfg.Attested:
		if failed >= int64(e.attestedSimAlert()/time.Second) {
			e.alertOnce(fmt.Sprintf("witness-sim:%d", r.ID), fmt.Sprintf("purchase %d: confirm()'s pre-send check has failed for %d minutes, last because the witness Ethereum RPC, which answers, refused or failed the confirm() simulation; confirm() not sent (2 of the 3 attesters have not approved the delivery - saleBot attest, runbook - or the witness's eth_call fails; last: %v)", r.ID, failed/60, err))
		}
	default:
		if failed >= int64(witnessFinalityAlert/time.Second) {
			e.alertOnce(fmt.Sprintf("witness-sim:%d", r.ID), fmt.Sprintf("purchase %d: confirm()'s pre-send check has failed for %d minutes, last because the witness Ethereum RPC, which answers, refused or failed the confirm() simulation; confirm() not sent (delivery proof not relayed, or the witness's eth_call failing; last: %v)", r.ID, failed/60, err))
		}
	}
	return err
}

// noVoidRecord requires the node's clean "no void record" answer (RPC VOID)
// for a delivery DETS reads settled, before it is moved to Settled and again
// before confirm() is sent: a VOID fault, an older node's reply, anything
// unparseable, or a void record DETS did not show (a rewind between the two
// reads; DETS reads an unreadable void record as none) moves nothing and
// confirms nothing (R2-SALE-02 follow-up N1, F5(b)).
func (e *Engine) noVoidRecord(r store.Record, step string) error {
	c, voided, err := e.q.VoidHeight(r.QwidTxHash)
	if err == nil && voided {
		err = fmt.Errorf("VOID holds a void record in block %d", c)
	}
	if err != nil {
		// One key per step: a settle-time alert must not hide the confirm-time one.
		e.alertOnce(fmt.Sprintf("void-check:%d:%s", r.ID, step), fmt.Sprintf("purchase %d: delivery %x reads settled but the node gives no clean \"no void record\" answer (%v); not %s - upgrade the node if it does not know VOID, otherwise check its disk (runbook)", r.ID, r.QwidTxHash, err, step))
		return fmt.Errorf("purchase %d void check: %w", r.ID, err)
	}
	return nil
}

// refundFinal reports whether purchase id, which the primary reads
// Refunded, reads Refunded at the witness's finalized block too. A halt is
// terminal and the primary's word alone halts nothing: a lying primary would
// leave a delivered purchase unconfirmed until the buyer refunds it too
// (R2-SALE-06 N3). While the witness's head does not read Refunded either it
// alerts once; the record stays as it is either way. A failed witness read
// counts toward the down alert. Without a witness (Config) the primary
// decides.
func (e *Engine) refundFinal(id uint64) (bool, error) {
	if e.cfg.WitnessFinalizedStatus == nil {
		return true, nil
	}
	fin, err := e.cfg.WitnessFinalizedStatus(id)
	head := fin
	if err == nil && fin != eth.StatusRefunded && e.cfg.WitnessHeadStatus != nil {
		head, err = e.cfg.WitnessHeadStatus(id)
	}
	if err != nil {
		return false, e.witnessDown(fmt.Errorf("purchase %d: refunded per the primary RPC; witness read: %w", id, err))
	}
	e.witnessUp()
	if fin == eth.StatusRefunded {
		return true, nil
	}
	if head != eth.StatusRefunded {
		e.alertOnce(fmt.Sprintf("witness-refund:%d", id), fmt.Sprintf("purchase %d: the primary Ethereum RPC reads it refunded, the witness reads status %d at its head; not halting - one of the two RPCs is wrong (runbook)", id, head))
	}
	return false, nil
}

func (e *Engine) witnessUp() {
	e.witnessDownSince = time.Time{}
	delete(e.alerted, "witness-down") // alert again on the next outage
}

// mayDeliver: new purchases may be accepted and deliveries built this pass,
// and the circuit breaker is not tripped (breaker). Settling and confirming
// deliveries already signed never depend on it.
func (e *Engine) mayDeliver() bool {
	return e.canSign && e.hotClean && len(e.st.BreakerTripped()) == 0
}

// hotGuard is the restored-store guard and the hot-account watchdog. It sets
// e.hotClean only when every transaction the hot account sent - on chain
// (its sent history since the store's checked index) and pending (PEND) - is
// a delivery of this store or one an operator acknowledged.
//
// Why: a store restored from a backup has forgotten the deliveries signed
// after the backup; its AcceptSent/Accepted records would be delivered a
// second time. Those deliveries are on QWID, sent by the hot account, and
// unknown to the restored store - so the bot stops accepting and building
// until an operator parks the restored records (saleBot park-restored) and
// acknowledges the transactions (saleBot ack-hot-tx). The same check catches
// a transfer someone else signed with the hot key. Settlement and confirm of
// known deliveries go on regardless.
func (e *Engine) hotGuard() error {
	e.hotClean = false
	hot := e.cfg.HotAddress
	count, recent, err := e.q.SentHistory(hot)
	if err != nil {
		return fmt.Errorf("hot account history: %w", err)
	}
	hotHex := hex.EncodeToString(hot.GetBytes())
	checked, initialised := e.st.HotSentChecked()
	switch stored := e.st.HotSentAddress(); {
	case !initialised:
		// First run of the guard on this store: account for the history
		// from here.
		if err := e.st.ResetHotSent(hotHex, count); err != nil {
			return fmt.Errorf("%w: hot sent index: %v", errStore, err)
		}
		checked = count
	case stored == "":
		// A guard from before the address was recorded: it counted for
		// this account (the checks below still apply to its index).
		if err := e.st.ResetHotSent(hotHex, checked); err != nil {
			return fmt.Errorf("%w: hot sent index: %v", errStore, err)
		}
	case stored != hotHex:
		// The index counts another account's history: start over for this
		// one, keeping the acknowledgements.
		if err := e.st.ResetHotSent(hotHex, count); err != nil {
			return fmt.Errorf("%w: hot sent index: %v", errStore, err)
		}
		checked = count
		e.alertOnce("hotchanged:"+hotHex, "hot account changed: restored-store guard restarted for the new account "+hot.GetHex()+
			fmt.Sprintf(" at its sent index %d (was %s)", count, stored))
	}
	if count < checked {
		if checked-count > MaxHotSentReorgDrop {
			// Not a reorg: the node is behind or lost its history. Keep
			// the index; deliveries made meanwhile stay unverifiable.
			e.alertOnce(fmt.Sprintf("hotbehind:%d", checked), fmt.Sprintf("restored-store guard: the node reports %d sent hot-account transactions, below the store's checked %d: "+
				"the node is behind or its history was lost; not accepting or delivering until it catches up", count, checked))
			return nil
		}
		// A small reorg removed a few of them: account from here.
		if err := e.st.SetHotSentChecked(count); err != nil {
			return fmt.Errorf("%w: hot sent index: %v", errStore, err)
		}
		checked = count
	}
	first := count - int64(len(recent))
	if checked < first {
		e.alertOnce(fmt.Sprintf("hotgap:%d", checked), fmt.Sprintf("restored-store guard: the hot account sent %d transactions since this store last checked (index %d), more than the node lists (%d); "+
			"not accepting or delivering. Verify them with the explorer, then run saleBot ack-hot-tx for each that is not a delivery of this store, and saleBot hot-checked -count %d (runbook)",
			count-checked, checked, len(recent), count))
		return nil
	}
	clean := true
	for _, h := range recent[checked-first:] {
		if e.st.KnownHotTx(h) {
			continue
		}
		clean = false
		x := hex.EncodeToString(h[:])
		e.alertOnce("hottx:"+x, "restored-store guard: hot account transaction "+x+" is on QWID but unknown to this store - the store may be a restored backup, or someone else used the hot key; "+
			"not accepting or delivering. If the store was restored: stop the bot, run saleBot park-restored, then saleBot ack-hot-tx -hash "+x+" (runbook)")
	}
	if !clean {
		return nil
	}
	if count > checked {
		if err := e.st.SetHotSentChecked(count); err != nil {
			return fmt.Errorf("%w: hot sent index: %v", errStore, err)
		}
	}
	ps, err := e.q.PendingFrom(hot)
	if err != nil {
		return fmt.Errorf("pending: %w", err)
	}
	for _, p := range ps {
		if p.Sender.ByteValue != hot.ByteValue || e.st.KnownHotTx(p.Hash) {
			continue
		}
		clean = false
		x := hex.EncodeToString(p.Hash[:])
		if isKeyRegistration(p, hot) {
			// The runbook's spare or new-key registration, most likely; it
			// still blocks until an operator acknowledges it.
			e.alertOnce("pendtx:"+x, fmt.Sprintf("watchdog: hot account key registration %s pending: if you sent it, ack-hot-tx it (stop the bot, saleBot ack-hot-tx -hash %s, restart; runbook). "+
				"Otherwise treat the hot key as compromised. Not accepting or delivering until then", x, x))
			continue
		}
		e.alertOnce("pendtx:"+x, fmt.Sprintf("watchdog: hot account transaction %s (%d base units to %s, pool %s) is not a sale delivery; not accepting or delivering. "+
			"Cancel it within the escrow window, or if the Foundation sent it run saleBot ack-hot-tx -hash %s (runbook)", x, p.Amount, p.Recipient.GetHex(), p.Pool, x))
	}
	e.hotClean = clean
	return nil
}

// isKeyRegistration: what PEND shows of a key registration from the hot
// account - amount 0, to the account itself or to the commitment marker
// (common.RecoveryCommitAddress). PEND does not say whether a key is carried,
// so this only words the alert; it never clears the transaction.
func isKeyRegistration(p qwid.PendingTx, hot common.Address) bool {
	if p.Amount != 0 {
		return false
	}
	to := p.Recipient.ByteValue
	return to == hot.ByteValue || to == common.RecoveryCommitAddress.ByteValue
}
