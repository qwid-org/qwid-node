package message

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Envelope limits apply across ALL fields, including unrecognized field keys.
// Current producers use at most four fields (hi). Leave bounded headroom for
// extensions without allowing arbitrary map growth. The largest normal item
// batch is transaction gossip/live recovery; sh has two items per block.
const maxMessageFields = 16

type TransactionsMessage struct {
	BaseMessage       BaseMessage          `json:"base_message"`
	TransactionsBytes map[[2]byte][][]byte `json:"transactions_bytes"`
}

func (a TransactionsMessage) GetTransactionsBytes() map[[2]byte][][]byte {
	return a.TransactionsBytes
}

// DecodedTransactions is a transaction message decoded for pool admission:
// the transactions under the transaction topic (TT), NOT verified - pool
// admission verifies each one itself (transactionServices.admitToPool) - and
// what the message carried besides them.
type DecodedTransactions struct {
	Transactions []transactionsDefinition.Transaction
	// ForeignFields counts the fields under any key other than TT, empty or
	// not. Gossip and RPC TRAN take the transaction topic only; every honest
	// sender files transactions under TT (audit 2026-12-04 M1).
	ForeignFields int
	// Undecodable counts the TT items that do not decode to exactly one
	// transaction; FirstDecodeErr is the first such failure.
	Undecodable    int
	FirstDecodeErr error
}

// DecodeTransactionTopic decodes the TT items of a transaction message
// WITHOUT verifying them, for the paths that end in pool admission: tx gossip
// and RPC TRAN. Verification happens once, in admitToPool, before any pool,
// pending-spend or D0 change.
//
// These paths used the nonce decoder (GetNonceTransactionsFromBytes), which skips
// Verify for items under NN and SS - keys the SENDER chooses - so a forged
// transaction filed under NN went straight into the pool (audit 2026-12-04
// M1). Fields under other keys are not decoded at all, only counted.
func (a TransactionsMessage) DecodeTransactionTopic() DecodedTransactions {
	var d DecodedTransactions
	for key, items := range a.TransactionsBytes {
		if key != tcpip.TransactionTopic {
			d.ForeignFields++
			continue
		}
		for _, tb := range items {
			tx := transactionsDefinition.Transaction{}
			at, rest, err := tx.GetFromBytes(tb)
			if err != nil || len(rest) > 0 {
				d.Undecodable++
				if d.FirstDecodeErr == nil {
					if err != nil {
						d.FirstDecodeErr = err
					} else {
						d.FirstDecodeErr = fmt.Errorf("%v trailing bytes after transaction", len(rest))
					}
				}
				continue
			}
			d.Transactions = append(d.Transactions, at)
		}
	}
	if d.Undecodable > 0 {
		if ok, skipped := shouldLogDropSummary(); ok {
			logger.GetLogger().Printf("warning: dropped %d undecodable transaction(s) from this message; first decode error: %v%s",
				d.Undecodable, d.FirstDecodeErr, dropSummarySuppressed(skipped))
		}
	}
	return d
}

// GetNonceTransactionsFromBytes decodes a NONCE-topic message (head "nn") for
// the nonce service, and only for it: the one nonce under NN or SS is
// returned WITHOUT verification, because the nonce service checks it with
// VerifyNonce itself; any other shape is ErrNonceMessageShape. Never use it
// on a path that admits to the transaction pool -
// the topic key is the sender's choice (audit 2026-12-04 M1); use
// DecodeTransactionTopic there.
func (a TransactionsMessage) GetNonceTransactionsFromBytes() (map[[2]byte][]transactionsDefinition.Transaction, error) {
	// A nonce message carries exactly one nonce, under NN or SS (what
	// generateNonceMsg sends). Anything else is refused before any decoding:
	// items under TT/BB used to be verified here as transactions - up to
	// MaxTransactionsPerBlock signature checks per message, outside the
	// gossip verification budget and uncharged (review 2026-12-18).
	var topic [2]byte
	items := 0
	for k, v := range a.TransactionsBytes {
		if k != tcpip.NonceTopic && k != tcpip.SelfNonceTopic {
			return nil, fmt.Errorf("%w: field %q", ErrNonceMessageShape, k[:])
		}
		if len(v) == 0 {
			return nil, fmt.Errorf("%w: field %q is empty", ErrNonceMessageShape, k[:])
		}
		topic = k
		items += len(v)
	}
	if items != 1 {
		return nil, fmt.Errorf("%w: %d items", ErrNonceMessageShape, items)
	}
	tx := transactionsDefinition.Transaction{}
	at, rest, err := tx.GetFromBytes(a.TransactionsBytes[topic][0])
	if err != nil {
		return nil, err
	}
	if len(rest) > 0 {
		return nil, fmt.Errorf("%d trailing bytes after the nonce", len(rest))
	}
	return map[[2]byte][]transactionsDefinition.Transaction{topic: {at}}, nil
}

// ErrNonceMessageShape: a nonce message that is not one nonce under NN or SS.
// No honest node sends one; the nonce service charges its sender.
var ErrNonceMessageShape = errors.New("a nonce message carries exactly one nonce under NN or SS")

func (b TransactionsMessage) GetHead() []byte {
	return b.BaseMessage.Head
}

func (b TransactionsMessage) GetChainID() int16 {
	return b.BaseMessage.ChainID
}

func (a TransactionsMessage) GetBytes() []byte {

	b := a.BaseMessage.GetBytes()
	b = append(b, common.GetByteInt32(int32(len(a.TransactionsBytes)))...)
	for key, sb := range a.TransactionsBytes {
		b = append(b, key[:]...)
		b = append(b, common.GetByteInt32(int32(len(sb)))...)
		for _, v := range sb {
			b = append(b, common.BytesToLenAndBytes(v)...)
		}
	}
	return b
}

func (a TransactionsMessage) GetFromBytes(b []byte) (AnyMessage, error) {
	// Also protect direct callers (e.g. decompression) that bypass transport
	// framing. Payloads below are zero-copy slices of this bounded input.
	if len(b) > int(common.MaxMessageSizeBytes) {
		return nil, fmt.Errorf("message exceeds byte limit %d", common.MaxMessageSizeBytes)
	}
	if len(b) < 4 {
		return nil, fmt.Errorf("insufficient bytes for base message")
	}

	var err error
	a.BaseMessage.GetFromBytes(b[:4])

	b = b[4:]

	if len(b) < 4 {
		return nil, fmt.Errorf("insufficient bytes for transactions length")
	}

	n := common.GetInt32FromByte(b[:4])
	b = b[4:]
	// Each field needs a two-byte key and a four-byte count. Check before
	// allocating the map, even if the declared count is within the policy cap.
	if n < 0 || int(n) > maxMessageFields || int(n) > len(b)/6 {
		return nil, fmt.Errorf("invalid message field count: %d", n)
	}

	a.TransactionsBytes = make(map[[2]byte][][]byte)
	maxMessageItems := max(int(common.MaxTransactionsPerBlock),
		common.MaxNumberTransactionInChunk, 2*(int(common.NumberOfHashesInBucket)+1),
		common.MaxPeersSharedInHi+3)
	totalItems := 0

	for i := int32(0); i < n; i++ {
		if len(b) < 2 {
			return nil, fmt.Errorf("insufficient bytes for key")
		}
		var key [2]byte
		copy(key[:], b[:2])
		b = b[2:]
		if _, exists := a.TransactionsBytes[key]; exists {
			return nil, fmt.Errorf("duplicate message field: %x", key)
		}

		if len(b) < 4 {
			return nil, fmt.Errorf("insufficient bytes for transactions size")
		}

		size := common.GetInt32FromByte(b[:4])
		b = b[4:]
		// Every item costs at least four wire bytes, but that wire-derived
		// bound alone allows millions of slice headers. Enforce the remaining
		// aggregate policy budget before allocating any item slice.
		if size < 0 || int(size) > maxMessageItems-totalItems || int(size) > len(b)/4 {
			return nil, fmt.Errorf("invalid item count %d in message field %x", size, key)
		}
		totalItems += int(size)

		var sb []byte
		var transactions [][]byte
		if size > 0 {
			transactions = make([][]byte, int(size))
		}
		for j := int32(0); j < size; j++ {
			if len(b) < 4 {
				return nil, fmt.Errorf("insufficient bytes for transaction length")
			}

			sb, b, err = common.BytesWithLenToBytes(b)
			if err != nil {
				logger.GetLogger().Println("unmarshal AnyNonceMessage from bytes fails")
				return nil, err
			}
			transactions[j] = sb
		}

		a.TransactionsBytes[key] = transactions
	}
	if len(b) != 0 {
		return nil, fmt.Errorf("trailing bytes after message: %d", len(b))
	}

	return AnyMessage(a), nil
}

// One report per interval for refused transactions, carrying how many messages
// were suppressed meanwhile. Global rather than per-peer: this decoder does not
// know which peer sent the message, and the point is to bound the total volume
// an attacker can force, not to attribute it.
var (
	dropLogMutex    sync.Mutex
	dropLogLast     time.Time
	dropLogSkipped  int
	dropLogInterval = 30 * time.Second
)

func shouldLogDropSummary() (bool, int) {
	now := time.Now()
	dropLogMutex.Lock()
	defer dropLogMutex.Unlock()
	if !dropLogLast.IsZero() && now.Sub(dropLogLast) < dropLogInterval {
		dropLogSkipped++
		return false, 0
	}
	dropLogLast = now
	n := dropLogSkipped
	dropLogSkipped = 0
	return true, n
}

func dropSummarySuppressed(skipped int) string {
	if skipped == 0 {
		return ""
	}
	return fmt.Sprintf(" (%d further message(s) with refused transactions were suppressed)", skipped)
}
