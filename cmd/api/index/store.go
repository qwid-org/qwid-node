package index

import "errors"

// BlockRow is an indexed block.
type BlockRow struct {
	Height       int64
	Hash, Parent [32]byte
	Time         int64
	Producer     [20]byte
	TxHashes     [][32]byte
}

// TxRow is an indexed transaction.
type TxRow struct {
	Hash              [32]byte
	Height            int64
	Index             int
	Sender, Recipient [20]byte
	Amount, Fee       int64
	Kind              Kind
	State             State
	// CreditHeight is the block at which the value reached the recipient's
	// balance, -1 while (or when) there is no credit.
	CreditHeight int64
	// DecidedAt is the indexed height at which a held transfer was seen
	// cancelled or expired, -1 otherwise. A rollback below it reopens it.
	DecidedAt int64
	// Names is the transaction an approval or a cancellation acts on.
	Names [32]byte
	// Pool is "escrow" or "multisig" for a transfer that was held, else "".
	Pool string
	Raw  []byte
}

const (
	EventCredit = "credit"
	EventRevert = "revert"
)

// Event is one entry of the append-only feed an exchange follows.
type Event struct {
	Seq     int64
	Type    string
	Address [20]byte
	TxHash  [32]byte
	Amount  int64
	Height  int64 // the credit's height, also on its revert
}

// Waiting is a transfer whose credit is not decided yet.
type Waiting struct {
	TxHash [32]byte
	Reason string // "escrow", "multisig", "deferred"
	Height int64  // the transfer's block
	// DueHeight (escrow) and DecideBy (deferred): the indexed height at which
	// the row is read again; 0 = no such height.
	DueHeight, DecideBy int64
	// Seq is the node's rewind sequence at the read DecideBy rests on; -1
	// when it no longer holds (a rollback).
	Seq int64
}

// Change is everything one block writes, applied in one transaction.
type Change struct {
	Block        BlockRow
	Txs          []TxRow
	Credits      []Event // Type credit; Seq assigned by the store
	SetWaiting   []Waiting
	ClearWaiting [][32]byte
	UpdateTx     []TxRow // state, credit, decision and pool of earlier rows, by hash
}

var (
	ErrOtherChain = errors.New("the index belongs to another chain")
	ErrLocked     = errors.New("another process holds the index")
)

// Store is the index's storage. One writer (the indexer); readers may be
// concurrent.
type Store interface {
	// Meta: indexed is -1 for an empty index.
	Meta() (chainTag [32]byte, indexID string, indexed int64, err error)
	// Pin binds the index to chainTag (first call, which also makes the
	// random index id) or checks it (ErrOtherChain).
	Pin(chainTag [32]byte) error
	BlockHash(height int64) ([32]byte, bool, error)
	Block(height int64) (BlockRow, bool, error)
	Tx(hash [32]byte) (TxRow, bool, error)
	// History lists addr's transactions newest first. before is the cursor
	// (0 = from the newest); next is 0 at the end.
	History(addr [20]byte, before int64, limit int) (rows []TxRow, next int64, err error)
	Events(addrs [][20]byte, afterSeq int64, limit int) ([]Event, error)
	WaitingDue(height int64, limit int) ([]Waiting, error)
	WaitingNamedBy(txHash [32]byte) (Waiting, bool, error)
	// WaitingAfter pages through all waiting rows in hash order.
	WaitingAfter(txHash [32]byte, limit int) ([]Waiting, error)
	// ApprovalsNaming: the height of the last indexed approval naming txHash.
	ApprovalsNaming(txHash [32]byte) (lastHeight int64, found bool, err error)

	// Apply writes the next block (Block.Height = indexed + 1).
	Apply(c Change) error
	// Rollback removes everything above toHeight: blocks and transactions
	// are deleted, every credit above it gets a revert event, and a held
	// transfer at or below it that settled or was voided above it is held
	// and waiting again.
	Rollback(toHeight int64) error
	Close() error
}
