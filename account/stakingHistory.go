package account

import (
	"encoding/binary"
	"fmt"
	"math"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
)

const (
	EventStake uint8 = iota + 1
	EventUnstake
	EventLockReceived
	EventLockPaid
	EventRewardWithdrawal
	EventLockReturned
	EventLockUnlocked
)

type StakingEvent struct {
	Kind, ID       uint8
	Height, Amount int64
	Counterparty   [common.AddressLength]byte
}

func (w *recWriter) stakingEvent(e StakingEvent) {
	w.u8(e.Kind)
	w.u8(e.ID)
	w.i64(e.Height)
	w.i64(e.Amount)
	w.raw(e.Counterparty[:])
}
func (r *recReader) stakingEvent() (StakingEvent, error) {
	e := StakingEvent{Kind: r.u8(), ID: r.u8(), Height: r.i64(), Amount: r.i64(), Counterparty: r.addr()}
	if r.err != nil {
		return e, r.err
	}
	if e.Kind < EventStake || e.Kind > EventLockUnlocked || e.ID == 0 || e.Height <= 0 {
		return e, fmt.Errorf("invalid staking event")
	}
	return e, nil
}

func stakingEventKey(staker [common.AddressLength]byte, seq int64) []byte {
	key := make([]byte, 0, 10+common.AddressLength)
	key = append(key, common.StakingHistoryDBPrefix[:]...)
	key = append(key, staker[:]...)
	return binary.BigEndian.AppendUint64(key, uint64(seq))
}

func AppendStakingEvent(staker [common.AddressLength]byte, e StakingEvent) {
	AssertWriterRole()
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	appendStakingEventLocked(staker, e)
}

func appendStakingEventLocked(staker [common.AddressLength]byte, e StakingEvent) {
	if e.Height == 0 || database.MainDB == nil {
		return
	}
	c := nativeAccounts.counters(staker)
	if c.StakeEvents == math.MaxInt64 {
		logger.GetLogger().Println("staking history sequence exhausted")
		return
	}
	var w recWriter
	w.stakingEvent(e)
	if err := database.MainDB.Put(stakingEventKey(staker, c.StakeEvents), w.b); err != nil {
		logger.GetLogger().Println("cannot store staking event", err)
		return
	}
	c.StakeEvents++
	nativeAccounts.setCounters(staker, c)
}

func ReadStakingEvents(staker [common.AddressLength]byte, before int64, limit int) (events []StakingEvent, seqs []int64, next int64, err error) {
	if before < 0 || limit < 1 || limit > 100 {
		return nil, nil, 0, fmt.Errorf("invalid staking history cursor or limit")
	}
	accountsRWMutex.RLock()
	defer accountsRWMutex.RUnlock()
	end := nativeAccounts.counters(staker).StakeEvents
	if before > 0 {
		end = min(before, end)
	}
	next = max(0, end-int64(limit))
	for seq := end - 1; seq >= next; seq-- {
		b, err := database.MainDB.Get(stakingEventKey(staker, seq))
		if err != nil {
			return nil, nil, 0, err
		}
		r := recReader{b: b}
		e, err := r.stakingEvent()
		if err != nil {
			return nil, nil, 0, err
		}
		if err = r.done(); err != nil {
			return nil, nil, 0, err
		}
		seqs = append(seqs, seq)
		events = append(events, e)
	}
	return
}
