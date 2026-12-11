package account

import (
	"errors"
	"fmt"
)

// EscrowCredit is the node-local record 0x41 of a transfer an escrow account
// sent (key: its transaction hash): the height and timestamp of the block
// that included it and, once ProcessTransactionsEscrow credited its
// recipient, of the block that settled it (Settled == 0: included and held,
// not credited). Every time is the timestamp of a block of the chain the
// record belongs to, taken when that block is applied; nothing is read back
// by height. Node-local (journalled, rewound, never hashed): the saleBot's
// attesters read the settled form through RPC CRED (R3-WEB-02).
type EscrowCredit struct {
	Included, IncludedTime int64
	Settled, SettledTime   int64
}

// IsSettled reports whether the recipient was credited.
func (c EscrowCredit) IsSettled() bool { return c.Settled != 0 }

func escrowCreditRefusal(c EscrowCredit) error {
	switch {
	case c.Included < 0 || c.IncludedTime < 0 || c.Settled < 0 || c.SettledTime < 0:
		return fmt.Errorf("a negative field (%+v)", c)
	case c == EscrowCredit{}:
		return errors.New("the default record is stored")
	case c.Settled == 0 && c.SettledTime != 0:
		return fmt.Errorf("a settlement time %d without a settlement height", c.SettledTime)
	case c.Settled != 0 && c.Settled <= c.Included:
		return fmt.Errorf("settled at %d, not after its inclusion at %d", c.Settled, c.Included)
	}
	return nil
}

// EncodeEscrowCredit encodes record 0x41: included i64 || includedTime i64 ||
// settled i64 || settledTime i64.
func EncodeEscrowCredit(c EscrowCredit) []byte {
	if err := escrowCreditRefusal(c); err != nil {
		encodePanic("escrow credit", err)
	}
	w := recWriter{b: make([]byte, 0, 32)}
	w.i64(c.Included)
	w.i64(c.IncludedTime)
	w.i64(c.Settled)
	w.i64(c.SettledTime)
	return w.b
}

// DecodeEscrowCredit decodes record 0x41.
func DecodeEscrowCredit(b []byte) (EscrowCredit, error) {
	r := recReader{b: b}
	c := EscrowCredit{Included: r.i64(), IncludedTime: r.i64(), Settled: r.i64(), SettledTime: r.i64()}
	if err := r.done(); err != nil {
		return EscrowCredit{}, decodeError("escrow credit", err)
	}
	if err := escrowCreditRefusal(c); err != nil {
		return EscrowCredit{}, decodeError("escrow credit", err)
	}
	return c, nil
}

// GetEscrowCredit reads record 0x41 of a transaction hash.
func GetEscrowCredit(hash [32]byte) (EscrowCredit, bool) {
	accountsRWMutex.RLock()
	defer accountsRWMutex.RUnlock()
	b := nativeAccounts.read(TypeEscrowCredit, string(hash[:]))
	if b == nil {
		return EscrowCredit{}, false
	}
	return decoded(DecodeEscrowCredit(b)), true
}

// SetEscrowCredit writes record 0x41; the zero value deletes it.
func SetEscrowCredit(hash [32]byte, c EscrowCredit) {
	AssertWriterRole()
	var v []byte
	if c != (EscrowCredit{}) {
		v = EncodeEscrowCredit(c)
	}
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	nativeAccounts.put(TypeEscrowCredit, string(hash[:]), v)
}
