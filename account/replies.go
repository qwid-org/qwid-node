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

// maxNodeText bounds a text the node answers in place of an account.
const maxNodeText = 256

// nodeText is b when all of it is short printable ASCII: the node's own words
// ("Invalid signature" for a wallet it does not know), not an account.
func nodeText(b []byte) (string, bool) {
	if len(b) == 0 || len(b) > maxNodeText {
		return "", false
	}
	for _, c := range b {
		if c < ' ' || c > '~' {
			return "", false
		}
	}
	return string(b), true
}

// DecodeAccountReply decodes EncodeAccountReply. Only a reply that does not
// decode is read as text, so an account is never taken for one.
func DecodeAccountReply(b []byte) (addr [20]byte, a Account, sent, received int64, err error) {
	addr, a, sent, received, err = decodeAccountReply(b)
	if err != nil {
		if text, ok := nodeText(b); ok {
			err = fmt.Errorf("the node answered: %s", text)
		}
	}
	return
}

func decodeAccountReply(b []byte) (addr [20]byte, a Account, sent, received int64, err error) {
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

func EncodePosition(p StakingPosition) []byte {
	var w recWriter
	b := EncodeStakingEntry(p.Entry)
	w.u8(byte(p.ID))
	w.i64(p.Accrued)
	w.i64(p.Locked)
	w.u32(uint32(len(b)))
	w.raw(b)
	return w.b
}

func DecodePosition(b []byte) (StakingPosition, int, error) {
	r := recReader{b: b}
	p := StakingPosition{ID: int(r.u8()), Accrued: r.i64(), Locked: r.i64()}
	n := r.u32()
	if r.err != nil || uint64(n) > uint64(len(r.b)) || !inView(p.ID) || p.Accrued < 0 || p.Locked < 0 {
		return p, 0, fmt.Errorf("invalid position header")
	}
	if n > 0 {
		e, err := DecodeStakingEntry([20]byte{}, r.take(int(n)))
		if err != nil {
			return p, 0, err
		}
		p.Entry = e
	} else if p.Accrued != 0 || p.Locked != 0 {
		return p, 0, fmt.Errorf("amount on absent position")
	}
	return p, len(b) - len(r.b), nil
}

func EncodePositions(ps []StakingPosition) []byte {
	var w recWriter
	w.u32(uint32(len(ps)))
	for _, p := range ps {
		w.raw(EncodePosition(p))
	}
	return w.b
}

func DecodePositions(b []byte) ([]StakingPosition, error) {
	r := recReader{b: b}
	count := r.u32()
	if count > 255 {
		return nil, fmt.Errorf("invalid position count")
	}
	var ps []StakingPosition
	prev := 0
	for i := uint32(0); i < count; i++ {
		p, n, err := DecodePosition(r.b)
		if err != nil {
			return nil, err
		}
		if p.ID <= prev || entryIsDefault(p.Entry) {
			return nil, fmt.Errorf("unordered or absent position")
		}
		ps = append(ps, p)
		prev = p.ID
		r.take(n)
	}
	return ps, r.done()
}

func EncodeStakingEvents(events []StakingEvent, seqs []int64, next int64) []byte {
	var w recWriter
	w.u16(uint16(len(events)))
	w.i64(next)
	for i, e := range events {
		w.i64(seqs[i])
		w.stakingEvent(e)
	}
	return w.b
}

func DecodeStakingEvents(b []byte) (events []StakingEvent, seqs []int64, next int64, err error) {
	r := recReader{b: b}
	count := int(r.u16())
	next = r.i64()
	if count > 100 || next < 0 || len(r.b) != count*46 {
		return nil, nil, 0, fmt.Errorf("invalid event page")
	}
	for i := 0; i < count; i++ {
		seq := r.i64()
		e, err := r.stakingEvent()
		if err != nil {
			return nil, nil, 0, err
		}
		if seq < 0 || (i > 0 && seq != seqs[i-1]-1) {
			return nil, nil, 0, fmt.Errorf("invalid event sequence")
		}
		events = append(events, e)
		seqs = append(seqs, seq)
	}
	if (count == 0 && next != 0) || (count > 0 && next != seqs[count-1]) {
		return nil, nil, 0, fmt.Errorf("invalid event cursor")
	}
	return events, seqs, next, r.done()
}

type StakerRow struct {
	Staker                  [20]byte
	Stake, Rewards, Accrued int64
	Flags                   uint8
}

func StakerPage(n int, after [20]byte, limit int) ([]StakerRow, bool) {
	if !inView(n) || limit <= 0 || limit > 200 {
		return nil, false
	}
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	type page struct {
		rows []StakerRow
		more bool
	}
	result := generationRead(liveStaking.kv, func() page {
		entries := scanStakersLocked(n, after, limit+1)
		var rows []StakerRow
		for _, e := range entries[:min(len(entries), limit)] {
			row := StakerRow{Staker: e.Staker, Stake: e.Stake, Rewards: e.Rewards, Accrued: Accrued(liveStaking.delegated[n], e)}
			if e.Operational {
				row.Flags |= 1
			}
			if len(e.Locks) > 0 {
				row.Flags |= 2
			}
			rows = append(rows, row)
		}
		return page{rows, len(entries) > limit}
	})
	return result.rows, result.more
}
func EncodeStakers(rows []StakerRow, more bool) []byte {
	var w recWriter
	w.u16(uint16(len(rows)))
	var flag byte
	if more {
		flag = 1
	}
	w.u8(flag)
	for _, r := range rows {
		w.raw(r.Staker[:])
		w.i64(r.Stake)
		w.i64(r.Rewards)
		w.i64(r.Accrued)
		w.u8(r.Flags)
	}
	return w.b
}
func DecodeStakers(b []byte) ([]StakerRow, bool, error) {
	r := recReader{b: b}
	count := int(r.u16())
	flag := r.u8()
	if count > 200 || flag > 1 || len(r.b) != count*45 || (count == 0 && flag != 0) {
		return nil, false, fmt.Errorf("invalid staker page")
	}
	var rows []StakerRow
	for i := 0; i < count; i++ {
		row := StakerRow{Staker: r.addr(), Stake: r.i64(), Rewards: r.i64(), Accrued: r.i64(), Flags: r.u8()}
		if row.Flags > 3 || row.Stake < 0 || row.Rewards < 0 || row.Accrued < 0 || (i > 0 && bytes.Compare(rows[i-1].Staker[:], row.Staker[:]) >= 0) {
			return nil, false, fmt.Errorf("invalid staker row")
		}
		rows = append(rows, row)
	}
	return rows, flag == 1, r.done()
}
