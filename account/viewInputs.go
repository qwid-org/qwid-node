package account

import (
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
)

var ErrNoViewInputs = errors.New("no view inputs near the parent")

// EncodeViewInputs keeps the aggregates and maturity schedule used for
// eligibility. Staker entries and reward accumulator values are not needed.
func EncodeViewInputs(t SupplyTotals, records *[256]Delegated, height int64) []byte {
	w := recWriter{}
	w.i64(t.Balances)
	w.i64(t.Staked)
	w.i64(t.Rewards)
	w.u16(0)
	var count uint16
	for id := 1; id < len(records); id++ {
		d := &records[id]
		if delegatedIsDefault(*d) {
			continue
		}
		count++
		w.u8(byte(id))
		w.i64(d.Total)
		w.i64(d.StakeChangedAt)
		w.raw(d.Operator[:])
		w.raw(d.PendingOperator[:])
		w.i64(d.PendingSince)
		w.heightAmounts(CutBelow(d.Schedule, height))
	}
	binary.LittleEndian.PutUint16(w.b[24:26], count)
	return w.b
}

func DecodeViewInputs(b []byte) (SupplyTotals, *[256]Delegated, error) {
	r := recReader{b: b}
	t := SupplyTotals{Balances: r.i64(), Staked: r.i64(), Rewards: r.i64()}
	if err := nonNegative("balances", t.Balances, "staked", t.Staked, "rewards", t.Rewards); err != nil {
		return SupplyTotals{}, nil, err
	}
	count := int(r.u16())
	if count > 255 {
		return SupplyTotals{}, nil, fmt.Errorf("invalid number of delegated accounts: %d", count)
	}
	records := new([256]Delegated)
	prev := byte(0)
	for i := 0; i < count; i++ {
		id := r.u8()
		if id <= prev {
			return SupplyTotals{}, nil, fmt.Errorf("unordered delegated id %d", id)
		}
		d := Delegated{Total: r.i64(), StakeChangedAt: r.i64(), Operator: r.addr(), PendingOperator: r.addr(), PendingSince: r.i64(), Schedule: r.heightAmounts()}
		if err := delegatedRefusal(d); err != nil {
			return SupplyTotals{}, nil, err
		}
		if int64(len(d.Schedule)) > common.MinNumberOfBlocksInStake+1 {
			return SupplyTotals{}, nil, fmt.Errorf("too many maturity steps for delegated id %d", id)
		}
		records[id] = d
		prev = id
	}
	if err := r.done(); err != nil {
		return SupplyTotals{}, nil, err
	}
	return t, records, nil
}

func ViewInputsKey(h int64) []byte {
	return binary.BigEndian.AppendUint64(append([]byte(nil), common.NativeViewDBPrefix[:]...), uint64(h))
}

func ViewInputsPut(height int64) (key, value []byte) {
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	accountsRWMutex.RLock()
	defer accountsRWMutex.RUnlock()
	return ViewInputsKey(height), EncodeViewInputs(nativeAccounts.supplyTotals(), &liveStaking.delegated, height)
}

func StoreViewInputs(height int64) error { return database.MainDB.Put(ViewInputsPut(height)) }

func ViewInputsPrune(height int64, limit int) ([][]byte, error) {
	floor := height - common.NativeViewRetentionBlocks()
	if floor <= 0 || limit <= 0 {
		return nil, nil
	}
	keys, err := database.MainDB.KeysAfter(common.NativeViewDBPrefix[:], nil, min(64, limit))
	if err != nil {
		return nil, err
	}
	for i, k := range keys {
		if len(k) != 10 {
			return nil, fmt.Errorf("invalid NW key length %d", len(k))
		}
		if binary.BigEndian.Uint64(k[2:]) >= uint64(floor) {
			return keys[:i], nil
		}
	}
	return keys, nil
}

func deleteViewKeys(keys [][]byte) error {
	if len(keys) == 0 {
		return nil
	}
	batch := database.NewBatch()
	for _, k := range keys {
		batch.Delete(k)
	}
	return database.MainDB.CommitBatch(batch)
}

func PruneViewInputs(height int64) error {
	keys, err := ViewInputsPrune(height, 64)
	if err != nil {
		return err
	}
	return deleteViewKeys(keys)
}

func RemoveViewInputsAbove(height int64) error {
	for {
		keys, err := database.MainDB.KeysAfter(common.NativeViewDBPrefix[:], ViewInputsKey(height), 64)
		if err != nil {
			return err
		}
		if err = deleteViewKeys(keys); err != nil {
			return err
		}
		if len(keys) < 64 {
			return nil
		}
	}
}

func readViewInputs(key []byte) (SupplyTotals, *[256]Delegated, bool) {
	b, found, err := database.MainDB.GetOptional(key)
	if err != nil {
		panic(common.StorageError{Err: err})
	}
	if !found {
		return SupplyTotals{}, nil, false
	}
	t, d, err := DecodeViewInputs(b)
	if err != nil {
		panic(common.StorageError{Err: fmt.Errorf("view inputs %x: %w", key, err)})
	}
	return t, d, true
}

func TotalsAt(height int64) (SupplyTotals, bool) {
	t, _, ok := readViewInputs(ViewInputsKey(height))
	return t, ok
}

func HistoricalView(blockHeight, maxGap int64) (*DelegatedView, int64, error) {
	if blockHeight <= 0 || maxGap < 0 {
		return nil, 0, ErrNoViewInputs
	}
	parent := blockHeight - 1
	k, err := database.MainDB.KeyAtOrBefore(common.NativeViewDBPrefix[:], ViewInputsKey(parent))
	if err != nil {
		panic(common.StorageError{Err: err})
	}
	if k == nil {
		return nil, 0, ErrNoViewInputs
	}
	if len(k) != 10 {
		panic(common.StorageError{Err: fmt.Errorf("invalid NW key length %d", len(k))})
	}
	q := int64(binary.BigEndian.Uint64(k[2:]))
	if parent-q > maxGap {
		return nil, 0, ErrNoViewInputs
	}
	_, d, ok := readViewInputs(k)
	if !ok {
		return nil, 0, ErrNoViewInputs
	}
	v := NewDelegatedView(d, blockHeight)
	v.stateHeight = q
	return v, q, nil
}
