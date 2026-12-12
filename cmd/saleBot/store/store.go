// Package store is the sale bot's durable, crash-safe record of purchases.
//
// The invariant it protects: the signed QWID transaction of a delivery (bytes
// and hash) is persisted before it is broadcast and can never be replaced.
// A broadcast QWID transaction can be included until its stamped height is
// common.MaxTransactionAgeBlocks (8640) below the tip, so re-signing a delivery
// could pay a buyer twice. Put enforces the state machine and that
// immutability.
//
// Pure Go, no cgo. The store is one JSON file and a journal of the changes
// since it, <path>.journal (internal/journal): a durable write appends one
// record and returns once it is fsynced; the file is replaced atomically
// (write path.tmp, fsync, rename, fsync the directory) when the journal is
// folded - at its size, at Open after a stop that left changes, and at Close.
package store

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/qwid-org/qwid-node/internal/journal"
)

// State is a purchase's position in the delivery state machine.
type State string

const (
	StateSeen State = "seen"
	// StateAcceptSent: the bot's intent to accept, stored BEFORE accept() is
	// sent. Only a purchase in this state may be adopted as Accepted when
	// the contract already says Accepted (a crash after accept() was mined).
	StateAcceptSent State = "accept-sent"
	StateAccepted   State = "accepted"
	StateSigned     State = "signed"
	StateSettled    State = "settled"
	StateConfirmed  State = "confirmed" // terminal
	StateRejected   State = "rejected"  // terminal (bad recipient, or refunded before signing)
	// StateHalted: delivery cancelled/voided or unexpected state; needs a
	// human. Terminal.
	StateHalted State = "halted"
	// StateForeign: the contract says Accepted but this store holds no intent
	// to accept (a lost or restored store), or an operator parked it after a
	// restore (ParkUnsigned). A delivery may already exist on QWID, so the bot
	// never delivers it; an operator checks QWID and either Releases it
	// (-> Accepted) or leaves it. Terminal for the bot except Refunded ->
	// Rejected.
	StateForeign State = "foreign"
)

// allowed lists every permitted change of state. Same-state rewrites are
// permitted separately (see check).
var allowed = map[State]map[State]bool{
	StateSeen: {StateAcceptSent: true, StateRejected: true, StateForeign: true},
	// AcceptSent -> Rejected: refunded on Ethereum before accept() was mined.
	StateAcceptSent: {StateAccepted: true, StateRejected: true, StateForeign: true},
	// Accepted -> Rejected: the purchase was refunded on Ethereum (owner
	// refund) before any delivery was signed; nothing can reach the buyer.
	// Accepted -> Foreign: ParkUnsigned after a store restore.
	StateAccepted: {StateSigned: true, StateRejected: true, StateForeign: true},
	// Foreign -> Accepted only through Release (an operator, after checking
	// QWID); Foreign -> Rejected when refunded on Ethereum.
	StateForeign: {StateAccepted: true, StateRejected: true},
	StateSigned:  {StateSettled: true, StateHalted: true},
	StateSettled: {StateConfirmed: true, StateHalted: true},
}

// VoidBlockUnknown is Record.VoidedHeight for a delivery that read voided
// (DETS) while the node did not say in which block (RPC VOID failed): nothing
// is halted on it, but a settlement that follows is confirmed only as deep as
// after a known void (R2-SALE-02 follow-up N1).
const VoidBlockUnknown = -1

// Record is one purchase.
type Record struct {
	ID                 uint64
	Buyer              string
	Qwid               [20]byte
	QwdAmount          int64
	CreatedAt          int64
	State              State
	QwidTxHash         [32]byte
	QwidTxBytes        []byte
	AcceptIntent       [32]byte
	ReleasedByOperator bool
	SettledHeight      int64
	// VoidedHeight is the height of the QWID block that voided the delivery,
	// as the node last reported it (RPC VOID; 0: never read voided;
	// VoidBlockUnknown: read voided while VOID gave no answer). A rewind
	// can undo the void until it is final (qwid.VoidFinal); the field stays
	// when it does, so a settlement that follows is confirmed only as deep as
	// the void would have to be (R2-SALE-02).
	VoidedHeight int64
	// ConfirmSince is the bot's clock (Unix seconds) when the primary first
	// reported this store's confirm() mined (again after a reorg, see
	// ConfirmSeen), or when the witness first read confirm() at its head (0:
	// neither); the witness alerts count from it (R2-SALE-06).
	ConfirmSince int64
	// ConfirmSeen: the witness read this store's last confirm() at its head.
	// A confirm() sent again after that (a reorg dropped it on both RPCs)
	// restarts ConfirmSince (R2-SALE-06 N4); one the witness never saw does
	// not.
	ConfirmSeen bool
	// CheckFailSince is the bot's clock (Unix seconds) when confirm()'s
	// pre-send check first failed in the current run of failures - the
	// witness, its status reads working, refused or failed the simulation, or
	// the primary failed its read (0: none, or the last check passed); the
	// per-purchase check alert counts from it (R2-SALE-06, F4 residual, N7).
	CheckFailSince int64
	// HeldSettled: why a delivery the node last read settled on QWID stays
	// signed (the VOID check or a refund only the primary reads; empty:
	// not held so); the deadline alert says not to cancel it (R2-SALE-06).
	HeldSettled string `json:",omitempty"`
	Note        string
}

type fileFormat struct {
	LastEthBlock uint64
	Records      map[uint64]Record
	// HotSent is the restored-store guard: how much of the hot account's
	// on-chain sent history this store has accounted for. Absent in a store
	// that never ran the guard (nil).
	HotSent *HotSentState `json:",omitempty"`
	// ChainTag (hex) is the QWID network this store delivers on (stage 2A),
	// pinned on the first run against a node (PinChainTag). Absent in a store
	// that never ran with one.
	ChainTag string `json:",omitempty"`
	Campaign string `json:",omitempty"`
	// Breaker is the circuit breaker's first format (purchase id ->
	// acknowledged, no cause). Open moves it into Trips under CauseUnrecorded;
	// nothing writes it.
	Breaker map[uint64]bool `json:",omitempty"`
	// Trips holds the circuit breaker's trips (R3-WEB-02): purchase id ->
	// cause -> acknowledged (saleBot ack-breaker). Any unacknowledged trip
	// stops accept() and new deliveries. An acknowledgement covers only the
	// causes it saw: another cause of the same purchase trips again (bot
	// review R3-A).
	Trips map[uint64]map[string]bool `json:",omitempty"`
}

// The causes of a circuit-breaker trip.
const (
	CauseUnconfirmed = "unconfirmed at day 22"
	CauseLateSettle  = "settled late"
	CauseRefunded    = "refunded after settlement"
	CauseUnrecorded  = "cause not recorded"
)

// Trip is one purchase's unacknowledged trip and its causes, sorted.
type Trip struct {
	ID     uint64
	Causes []string
}

// FormatTrips names each purchase and its causes: "1: settled late; 3:
// unconfirmed at day 22".
func FormatTrips(trips []Trip) string {
	parts := make([]string, len(trips))
	for i, t := range trips {
		parts[i] = fmt.Sprintf("%d: %s", t.ID, strings.Join(t.Causes, ", "))
	}
	return strings.Join(parts, "; ")
}

// HotSentState: every transaction the hot account sent on QWID below index
// Checked (its account's SentCount) is a delivery in this store or an
// operator-acknowledged one (Acked: hex hash -> note). A restored backup has an
// older Checked than the chain, and the deliveries signed after the backup are
// unknown to it - which is how a restore is detected.
type HotSentState struct {
	Checked int64
	// Initialized: Checked was set by the guard (an ack alone does not
	// initialise it).
	Initialized bool
	// HotAddress is the hot account (20-byte hex) Checked counts for. Empty
	// in a store whose guard predates it.
	HotAddress string            `json:",omitempty"`
	Acked      map[string]string `json:",omitempty"`
}

// change is one journal record: what one durable write changed. Records are
// whole, Trips whole per purchase named, LastEthBlock and HotSent set when
// they changed.
type change struct {
	Records      []Record                   `json:",omitempty"`
	Trips        map[uint64]map[string]bool `json:",omitempty"`
	LastEthBlock *uint64                    `json:",omitempty"`
	HotSent      *HotSentState              `json:",omitempty"`
	ChainTag     string                     `json:",omitempty"`
	Campaign     string                     `json:",omitempty"`
}

func (s *Store) apply(c change) {
	for _, r := range c.Records {
		s.data.Records[r.ID] = r
	}
	for id, causes := range c.Trips {
		if s.data.Trips == nil {
			s.data.Trips = map[uint64]map[string]bool{}
		}
		s.data.Trips[id] = causes
	}
	if c.LastEthBlock != nil {
		s.data.LastEthBlock = *c.LastEthBlock
	}
	if c.HotSent != nil {
		s.data.HotSent = c.HotSent
	}
	if c.ChainTag != "" {
		s.data.ChainTag = c.ChainTag
	}
	if c.Campaign != "" {
		s.data.Campaign = c.Campaign
	}
}

// tripsOf is the cause maps of the purchases ids, for a change.
func (s *Store) tripsOf(ids ...uint64) map[uint64]map[string]bool {
	m := map[uint64]map[string]bool{}
	for _, id := range ids {
		m[id] = s.data.Trips[id]
	}
	return m
}

// Store is safe for concurrent use.
type Store struct {
	mu   sync.Mutex
	path string
	data fileFormat
	j    *journal.Journal
	// writesLeft, when set, is how many more durable writes may succeed;
	// every later one fails (LimitWrites).
	writesLeft *int
}

// errWriteLimit is the failure LimitWrites injects.
var errWriteLimit = errors.New("store write refused (write limit)")

// LimitWrites lets the next n durable writes of s succeed and fails every
// later one, as a stop after the n-th write leaves the file. Tests use it;
// the bot never calls it.
func (s *Store) LimitWrites(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writesLeft = &n
}

// Open loads the store at path and its journal, creating an empty store if
// neither exists, and folds what a stop without Close left in the journal. A
// leftover path.tmp (a crash before the rename) is ignored. A journal damaged
// before its last record, or a store file changed while the journal holds
// changes, is refused: restore the pair from one backup.
func Open(path string) (*Store, error) {
	s := &Store{path: path, data: fileFormat{Records: map[uint64]Record{}}}
	j, b, changes, err := journal.Open(path, journal.Options{
		Snapshot:      func() ([]byte, error) { return json.Marshal(s.data) },
		WriteSnapshot: writeFile,
		SyncDir:       func(dir string) error { return syncDir(dir) },
		Perm:          0o600,
	})
	if err != nil {
		return nil, err
	}
	s.j = j
	if b != nil {
		if err := json.Unmarshal(b, &s.data); err != nil {
			return nil, fmt.Errorf("store %s: %w", path, err)
		}
	}
	if s.data.Records == nil {
		s.data.Records = map[uint64]Record{}
	}
	for id, acked := range s.data.Breaker {
		if s.data.Trips == nil {
			s.data.Trips = map[uint64]map[string]bool{}
		}
		if s.data.Trips[id] == nil {
			s.data.Trips[id] = map[string]bool{}
		}
		s.data.Trips[id][CauseUnrecorded] = acked
	}
	s.data.Breaker = nil
	// After the migration: a journalled trip holds the whole cause map.
	for _, raw := range changes {
		var c change
		if err := json.Unmarshal(raw, &c); err != nil {
			return nil, fmt.Errorf("store %s journal: %w", path, err)
		}
		s.apply(c)
	}
	if err := j.Fold(); err != nil {
		log.Printf("saleBot: WARNING: store %s: folding its journal failed, the journal keeps every change: %v", path, err)
	}
	return s, nil
}

// Close folds the journal into the store file, so the file holds the whole
// store while the bot is stopped. The store stays usable.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.j.Fold()
}

// TripBreaker records that purchase id tripped the circuit breaker for cause
// and reports whether it had not before: a purchase trips it once per cause,
// so an acknowledged trip comes back only for another cause.
func (s *Store) TripBreaker(id uint64, cause string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.data.Trips[id][cause]; ok {
		return false, nil
	}
	if s.data.Trips == nil {
		s.data.Trips = map[uint64]map[string]bool{}
	}
	if s.data.Trips[id] == nil {
		s.data.Trips[id] = map[string]bool{}
	}
	s.data.Trips[id][cause] = false
	if err := s.flush(change{Trips: s.tripsOf(id)}); err != nil {
		delete(s.data.Trips[id], cause) // an empty cause map is no trip
		return false, err
	}
	return true, nil
}

// PutAndTrip stores r, validated as by Put, and trips the circuit breaker for
// its purchase and cause (once per cause, as TripBreaker) in one durable
// write: a stop can never leave the record without its trip. On error the
// stored state is unchanged.
func (s *Store) PutAndTrip(r Record, cause string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, exists := s.data.Records[r.ID]
	if err := check(old, exists, r); err != nil {
		return err
	}
	_, had := s.data.Trips[r.ID][cause]
	if !had {
		if s.data.Trips == nil {
			s.data.Trips = map[uint64]map[string]bool{}
		}
		if s.data.Trips[r.ID] == nil {
			s.data.Trips[r.ID] = map[string]bool{}
		}
		s.data.Trips[r.ID][cause] = false
	}
	if err := s.write(r, r.ID); err != nil {
		if !had {
			delete(s.data.Trips[r.ID], cause) // an empty cause map is no trip
		}
		return err
	}
	return nil
}

// BreakerTripped returns the purchases with an unacknowledged trip, in id
// order; none means the breaker is closed.
func (s *Store) BreakerTripped() []uint64 {
	var ids []uint64
	for _, t := range s.BreakerTrips() {
		ids = append(ids, t.ID)
	}
	return ids
}

// BreakerTrips returns the unacknowledged trips, in id order.
func (s *Store) BreakerTrips() []Trip {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tripped()
}

func (s *Store) tripped() []Trip {
	var trips []Trip
	for id, causes := range s.data.Trips {
		t := Trip{ID: id}
		for cause, acked := range causes {
			if !acked {
				t.Causes = append(t.Causes, cause)
			}
		}
		if len(t.Causes) > 0 {
			sort.Strings(t.Causes)
			trips = append(trips, t)
		}
	}
	sort.Slice(trips, func(i, j int) bool { return trips[i].ID < trips[j].ID })
	return trips
}

// AckBreaker acknowledges every unacknowledged trip (saleBot ack-breaker) and
// returns the purchases it acknowledged.
func (s *Store) AckBreaker() ([]uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	trips := s.tripped()
	set := func(acked bool) {
		for _, t := range trips {
			for _, cause := range t.Causes {
				s.data.Trips[t.ID][cause] = acked
			}
		}
	}
	set(true)
	var ids []uint64
	for _, t := range trips {
		ids = append(ids, t.ID)
	}
	if err := s.flush(change{Trips: s.tripsOf(ids...)}); err != nil {
		set(false)
		return nil, err
	}
	return ids, nil
}

// PinChainTag binds the store to the QWID network whose ChainTag its node
// answered (stage 2A), before the bot can accept or deliver anything: a store
// from one network must never drive deliveries on another. The first run
// records the tag; the same tag again is a no-op and another one an error. A
// store without a tag is adopted only while it holds no purchase records and
// no hot-account sent-history state - one with either belongs to the chain
// before the new genesis.
func (s *Store) PinChainTag(tag [32]byte) error {
	if tag == ([32]byte{}) {
		return errors.New("chain tag must not be zero")
	}
	want := hex.EncodeToString(tag[:])
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.data.ChainTag == want:
		return nil
	case s.data.ChainTag != "":
		return fmt.Errorf("store %s belongs to the QWID network with chain tag %s, but the node answers %s: refusing to deliver on another network", s.path, s.data.ChainTag, want)
	case len(s.data.Records) > 0:
		return fmt.Errorf("store %s holds %d purchase records but no chain tag: it belongs to the chain before the new genesis; settle it with the bot version that wrote it and start this network with a new store", s.path, len(s.data.Records))
	case s.data.HotSent != nil:
		return fmt.Errorf("store %s holds the hot account's sent-history state but no chain tag: it belongs to the chain before the new genesis; start this network with a new store", s.path)
	}
	s.data.ChainTag = want
	if err := s.flush(change{ChainTag: want}); err != nil {
		s.data.ChainTag = ""
		return err
	}
	return nil
}

// PinCampaign prevents an old scan cursor or signed delivery from being
// applied to the same numerical order ID in a different Ethereum deployment.
func (s *Store) PinCampaign(campaign string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if campaign == "" {
		return errors.New("empty campaign identity")
	}
	if s.data.Campaign == campaign {
		return nil
	}
	if s.data.Campaign != "" || len(s.data.Records) != 0 || s.data.LastEthBlock != 0 || s.data.HotSent != nil {
		return fmt.Errorf("store %s contains another or unidentified sale campaign; use the original deployment and a separate store", s.path)
	}
	s.data.Campaign = campaign
	if err := s.flush(change{Campaign: campaign}); err != nil {
		s.data.Campaign = ""
		return err
	}
	return nil
}

func clone(r Record) Record {
	r.QwidTxBytes = append([]byte(nil), r.QwidTxBytes...)
	if len(r.QwidTxBytes) == 0 {
		r.QwidTxBytes = nil
	}
	return r
}

// Get returns a copy of the record.
func (s *Store) Get(id uint64) (Record, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.data.Records[id]
	return clone(r), ok
}

// ByState returns copies of the records in state st, ordered by ID.
func (s *Store) ByState(st State) []Record {
	return s.byState(st, clone)
}

// ByStateWithoutTx is ByState with QwidTxBytes left nil: for a scan that
// does not read them, without copying them (R2-SALE-06 R4).
func (s *Store) ByStateWithoutTx(st State) []Record {
	return s.byState(st, func(r Record) Record { r.QwidTxBytes = nil; return r })
}

func (s *Store) byState(st State, cp func(Record) Record) []Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Record
	for _, r := range s.data.Records {
		if r.State == st {
			out = append(out, cp(r))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// AddSeen stores the new purchases rs and sets the last ingested Ethereum
// block to last in one durable write, so a stop keeps all of them with the
// block or none. Each record must start Seen; one already stored, or repeated
// in rs, is left as it is. On error the stored state is unchanged.
func (s *Store) AddSeen(rs []Record, last uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var add []Record
	ids := map[uint64]bool{}
	for _, r := range rs {
		if _, ok := s.data.Records[r.ID]; ok || ids[r.ID] {
			continue
		}
		if err := check(Record{}, false, r); err != nil {
			return err
		}
		ids[r.ID] = true
		add = append(add, clone(r))
	}
	old := s.data.LastEthBlock
	for _, r := range add {
		s.data.Records[r.ID] = r
	}
	s.data.LastEthBlock = last
	if err := s.flush(change{Records: add, LastEthBlock: &last}); err != nil {
		for _, r := range add {
			delete(s.data.Records, r.ID)
		}
		s.data.LastEthBlock = old
		return err
	}
	return nil
}

func (s *Store) LastEthBlock() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.data.LastEthBlock
}

func (s *Store) SetLastEthBlock(n uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.data.LastEthBlock
	s.data.LastEthBlock = n
	if err := s.flush(change{LastEthBlock: &n}); err != nil {
		s.data.LastEthBlock = old
		return err
	}
	return nil
}

// HotSentChecked returns the guard's checked index and whether the guard was
// ever initialised in this store.
func (s *Store) HotSentChecked() (int64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data.HotSent == nil {
		return 0, false
	}
	return s.data.HotSent.Checked, s.data.HotSent.Initialized
}

// SetHotSentChecked durably records that the hot account's sent history below
// n is accounted for (initialising the guard if needed).
func (s *Store) SetHotSentChecked(n int64) error {
	if n < 0 {
		return fmt.Errorf("hot sent index %d < 0", n)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.data.HotSent
	next := &HotSentState{Checked: n, Initialized: true}
	if old != nil {
		next.Acked, next.HotAddress = old.Acked, old.HotAddress
	}
	s.data.HotSent = next
	if err := s.flush(change{HotSent: next}); err != nil {
		s.data.HotSent = old
		return err
	}
	return nil
}

// HotSentAddress returns the hot account (hex) the guard's checked index
// counts for, "" if none is recorded.
func (s *Store) HotSentAddress() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data.HotSent == nil {
		return ""
	}
	return s.data.HotSent.HotAddress
}

// ResetHotSent durably (re)starts the guard for hot account hot (hex) at its
// sent index n, keeping the acknowledgements.
func (s *Store) ResetHotSent(hot string, n int64) error {
	if n < 0 {
		return fmt.Errorf("hot sent index %d < 0", n)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.data.HotSent
	next := &HotSentState{Checked: n, Initialized: true, HotAddress: hot}
	if old != nil {
		next.Acked = old.Acked
	}
	s.data.HotSent = next
	if err := s.flush(change{HotSent: next}); err != nil {
		s.data.HotSent = old
		return err
	}
	return nil
}

// AckHotTx durably marks a hot-account transaction that is not a delivery of
// this store as known (an operator's sweep or escrow cancellation, or - after
// park-restored - a delivery a lost store had signed). Only an operator calls
// it (saleBot ack-hot-tx).
func (s *Store) AckHotTx(hash [32]byte, note string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.data.HotSent
	next := &HotSentState{Acked: map[string]string{}}
	if old != nil {
		next.Checked, next.Initialized, next.HotAddress = old.Checked, old.Initialized, old.HotAddress
		for k, v := range old.Acked {
			next.Acked[k] = v
		}
	}
	next.Acked[hex.EncodeToString(hash[:])] = note
	s.data.HotSent = next
	if err := s.flush(change{HotSent: next}); err != nil {
		s.data.HotSent = old
		return err
	}
	return nil
}

// KnownHotTx reports whether hash is a delivery signed in this store (any
// record holding it) or an acknowledged hot-account transaction.
func (s *Store) KnownHotTx(hash [32]byte) bool {
	if hash == ([32]byte{}) {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data.HotSent != nil {
		if _, ok := s.data.HotSent.Acked[hex.EncodeToString(hash[:])]; ok {
			return true
		}
	}
	for _, r := range s.data.Records {
		if r.QwidTxHash == hash {
			return true
		}
	}
	return false
}

func hasTx(r Record) bool {
	return len(r.QwidTxBytes) > 0 && r.QwidTxHash != [32]byte{}
}

// check validates replacing old (if any) with r.
func check(old Record, exists bool, r Record) error {
	if !exists {
		if r.State != StateSeen {
			return fmt.Errorf("purchase %d: new record must start %q, not %q", r.ID, StateSeen, r.State)
		}
		if len(r.QwidTxBytes) > 0 || r.QwidTxHash != [32]byte{} {
			return fmt.Errorf("purchase %d: new record cannot carry a signed transaction", r.ID)
		}
		return nil
	}
	if r.State != old.State && !allowed[old.State][r.State] {
		return fmt.Errorf("purchase %d: transition %q -> %q not allowed", r.ID, old.State, r.State)
	}
	// Once set, the signed transaction can never change or disappear.
	if hasTx(old) || len(old.QwidTxBytes) > 0 || old.QwidTxHash != [32]byte{} {
		if r.QwidTxHash != old.QwidTxHash || !bytes.Equal(r.QwidTxBytes, old.QwidTxBytes) {
			return fmt.Errorf("purchase %d: signed transaction is immutable", r.ID)
		}
	}
	if r.State == StateSigned && !hasTx(r) {
		return fmt.Errorf("purchase %d: %q needs the signed transaction bytes and hash", r.ID, StateSigned)
	}
	if (r.State == StateSettled || r.State == StateConfirmed || r.State == StateHalted) && !hasTx(r) {
		return fmt.Errorf("purchase %d: missing signed transaction", r.ID)
	}
	return nil
}

// Put stores r, durably, after validating the transition. It returns only
// once the record is on disk; on error the stored state is unchanged.
func (s *Store) Put(r Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, exists := s.data.Records[r.ID]
	if err := check(old, exists, r); err != nil {
		return err
	}
	return s.write(r)
}

// Release hands a Foreign purchase back to the bot as Accepted, so it delivers
// it. Only an operator calls it (saleBot release), after verifying on QWID
// that no delivery for this purchase exists.
func (s *Store) Release(id uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.data.Records[id]
	if !ok {
		return fmt.Errorf("purchase %d: not in the store", id)
	}
	if old.State != StateForeign {
		return fmt.Errorf("purchase %d: state %q, only %q can be released", id, old.State, StateForeign)
	}
	r := clone(old)
	r.State = StateAccepted
	r.ReleasedByOperator = true
	r.Note = "released by an operator (was: " + old.Note + ")"
	if err := check(old, true, r); err != nil {
		return err
	}
	return s.write(r)
}

// ParkUnsigned moves every AcceptSent or Accepted purchase (no delivery signed
// in this store) to Foreign with note, and returns their IDs in order. Run on a
// restored backup before the bot starts: a later store may have signed a
// delivery for any of them.
func (s *Store) ParkUnsigned(note string) ([]uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var ids []uint64
	for id, r := range s.data.Records {
		if r.State == StateAcceptSent || r.State == StateAccepted {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		old := s.data.Records[id]
		r := clone(old)
		r.State, r.Note = StateForeign, note
		if err := check(old, true, r); err != nil {
			return nil, err
		}
		if err := s.write(r); err != nil {
			return nil, err
		}
	}
	return ids, nil
}

// putUnchecked bypasses validation (tests only).
func (s *Store) putUnchecked(r Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.write(r)
}

// write stores r and the trips of the purchases tripIDs in one durable write.
func (s *Store) write(r Record, tripIDs ...uint64) error {
	old, existed := s.data.Records[r.ID]
	s.data.Records[r.ID] = clone(r)
	c := change{Records: []Record{s.data.Records[r.ID]}}
	if len(tripIDs) > 0 {
		c.Trips = s.tripsOf(tripIDs...)
	}
	if err := s.flush(c); err != nil {
		if existed {
			s.data.Records[r.ID] = old
		} else {
			delete(s.data.Records, r.ID)
		}
		return err
	}
	return nil
}

// flush appends c to the journal and returns once it is fsynced. Any error is
// a failed write and the caller undoes c in memory; after ErrNotDurable (a new
// journal whose directory did not sync) the journal still holds c, as the
// file held a write whose directory sync failed before: a crash before the
// next fold reads it back, a record whose act was withheld.
func (s *Store) flush(c change) error {
	if s.writesLeft != nil {
		if *s.writesLeft <= 0 {
			return errWriteLimit
		}
		*s.writesLeft--
	}
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return s.j.Append(b)
}

// writeFile replaces path with b: path.tmp, fsync, rename, fsync the
// directory.
func writeFile(path string, b []byte) error {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	return syncDir(filepath.Dir(path))
}

// syncDir fsyncs a directory; a variable for the tests.
var syncDir = func(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
