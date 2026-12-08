package account

import (
	"bytes"
	"fmt"
	"github.com/qwid-org/qwid-node/common"
)

// EncodeAccountReply appends the two history windows after the record and counters.
// Each window keeps the i64 count followed by that many 32-byte hashes,
// sent first and received second, including zero counts for empty windows.
func EncodeAccountReply(addr [20]byte, a Account, sent, received int64) []byte {
	record := EncodeAccount(a)
	if record == nil {
		record = make([]byte, 9)
	}
	var w recWriter
	w.raw(addr[:])
	w.u32(uint32(len(record)))
	w.raw(record)
	w.i64(sent)
	w.i64(received)
	for _, list := range [][]common.Hash{a.TransactionsSender, a.TransactionsRecipient} {
		w.i64(int64(len(list)))
		for _, hash := range list {
			w.raw(hash[:])
		}
	}
	return w.b
}

func decodeReplyHashes(r *recReader) ([]common.Hash, error) {
	n := r.i64()
	if r.err != nil {
		return nil, r.err
	}
	if n < 0 || n > int64(len(r.b))/32 {
		return nil, fmt.Errorf("invalid history window length %d", n)
	}
	hashes := make([]common.Hash, int(n))
	for i := range hashes {
		copy(hashes[i][:], r.take(32))
	}
	return hashes, nil
}

func DecodeAccountReply(b []byte) (addr [20]byte, a Account, sent, received int64, err error) {
	r := recReader{b: b}
	addr = r.addr()
	n := r.u32()
	if uint64(n) > uint64(len(b)) {
		err = fmt.Errorf("invalid account reply record length %d", n)
		return
	}
	record := r.take(int(n))
	if r.err != nil {
		err = r.err
		return
	}
	a.Address = addr
	if !bytes.Equal(record, make([]byte, 9)) {
		a, err = DecodeAccount(addr, record)
		if err != nil {
			return
		}
	}
	sent, received = r.i64(), r.i64()
	if r.err != nil {
		err = r.err
		return
	}
	if sent < 0 || received < 0 {
		err = fmt.Errorf("negative account history counter")
		return
	}
	a.SentCount, a.ReceivedCount = sent, received
	if a.TransactionsSender, err = decodeReplyHashes(&r); err != nil {
		return
	}
	if a.TransactionsRecipient, err = decodeReplyHashes(&r); err != nil {
		return
	}
	err = r.done()
	return
}

// ReadReply replaces the destination only after decoding the complete reply.
func (a *Account) ReadReply(b []byte) error {
	_, reply, _, _, err := DecodeAccountReply(b)
	if err == nil {
		*a = reply
	}
	return err
}

// ReplyBytes encodes an Account whose counters and history have been populated.
func (a Account) ReplyBytes() []byte {
	return EncodeAccountReply(a.Address, a, a.SentCount, a.ReceivedCount)
}
