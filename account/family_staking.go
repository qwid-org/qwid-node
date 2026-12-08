package account

import (
	"fmt"
	"slices"
)

// stakingFamily keeps the canonical entry bytes and a decoded copy of each
// delegated record. The copy lets a view read every schedule without decoding
// entries or retaining any caller-owned slices.
type stakingFamily struct {
	rows      familyRecords
	delegated [256]Delegated
}

func (f *stakingFamily) putDelegated(n int, d Delegated) {
	key := string(KeyDelegated(n))
	b := EncodeDelegated(d)
	if f.rows == nil {
		f.rows = familyRecords{}
	}
	if f.rows.put(TypeDelegated, key, b) {
		d.Schedule = slices.Clone(d.Schedule)
		f.delegated[n] = d
	}
}

func (f *stakingFamily) putEntry(n int, e StakingEntry) {
	if f.rows == nil {
		f.rows = familyRecords{}
	}
	f.rows.put(TypeStakingEntry, string(KeyStakingEntry(n, e.Staker)), EncodeStakingEntry(e))
}

func (f *stakingFamily) entry(n int, addr [20]byte) StakingEntry {
	b := f.rows[TypeStakingEntry][string(KeyStakingEntry(n, addr))]
	if b == nil {
		return StakingEntry{Staker: addr}
	}
	return decoded(DecodeStakingEntry(addr, b))
}

func decodeStakingFamily(b []byte) (*stakingFamily, error) {
	f := new(stakingFamily)
	rows, err := decodeFamilySnapshot(b, func(typ byte, key, val []byte) error {
		if len(key) == 0 || key[0] == 0 {
			return fmt.Errorf("missing delegated account id")
		}
		switch typ {
		case TypeDelegated:
			if len(key) == 1 {
				d, err := DecodeDelegated(val)
				f.delegated[key[0]] = d
				return err
			}
		case TypeStakingEntry:
			if len(key) == 21 {
				_, err := DecodeStakingEntry([20]byte(key[1:]), val)
				return err
			}
		}
		return fmt.Errorf("invalid staking record type %02x or key length %d", typ, len(key))
	})
	if err != nil {
		return nil, err
	}
	f.rows = rows
	return f, nil
}
