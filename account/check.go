package account

import (
	"bytes"
	"encoding/binary"
	"fmt"
	mathbig "math/big"
	"slices"
	"sort"

	"github.com/qwid-org/qwid-node/common"
)

// NativeChecker consumes the typed NV rows in database key order.
type NativeChecker struct {
	height               int64
	registered           func([common.AddressLength]byte) bool
	totals, recount      SupplyTotals
	delegated            [256]Delegated
	stakes               [256]stakeAudit
	reserves, dexBalance int64
	pools                map[[common.AddressLength]byte]Pool
	shares               map[[common.AddressLength]byte]int64
	indexes              map[string]bool
}

type stakeAudit struct {
	total   int64
	stakers uint64
	debt    mathbig.Int
	steps   map[int64]int64
}

func NewNativeChecker(height int64, registered func([common.AddressLength]byte) bool) *NativeChecker {
	return &NativeChecker{height: height, registered: registered, pools: map[[common.AddressLength]byte]Pool{}, shares: map[[common.AddressLength]byte]int64{}, indexes: map[string]bool{}}
}

type nativeInvariantError struct {
	key []byte
	err error
}

func (e *nativeInvariantError) Error() string     { return fmt.Sprintf("key %x: %v", e.key, e.err) }
func (e *nativeInvariantError) RecordKey() []byte { return e.key }
func (e *nativeInvariantError) Unwrap() error     { return e.err }
func recordError(typ byte, key []byte, err error) error {
	full := append([]byte{'N', 'V', typ}, key...)
	return &nativeInvariantError{full, err}
}

var nativeKeySizes = map[byte]int{
	TypeAccount: common.AddressLength, TypeRecoveryBind: 32, TypeDelegated: 1, TypeStakingEntry: 1 + common.AddressLength, TypeDexPool: common.AddressLength, TypeDexShare: 2 * common.AddressLength, TypeSupplyTotals: 0, TypeSchemeBreaks: 0, TypeHistoryCounters: common.AddressLength, TypeEscrowCredit: 32,
	TypePolicyDueIndex: 8 + common.AddressLength, TypeBindExpiryIndex: 40, TypeYoungLockIndex: 9 + common.AddressLength, TypeOperatorCandidateIndex: 17 + common.AddressLength, TypePacingExpiryIndex: 9 + common.AddressLength, TypeLockExpiryIndex: 9 + common.AddressLength,
}

func auditAdd(dst *int64, value int64) error {
	sum, ok := common.AddInt64Checked(*dst, value)
	if !ok {
		return fmt.Errorf("sum exceeds int64")
	}
	*dst = sum
	return nil
}

func canonicalRecord[T any](raw []byte, decode func([]byte) (T, error), encode func(T) []byte) (T, error) {
	v, err := decode(raw)
	if err == nil && (len(raw) == 0 || !bytes.Equal(encode(v), raw)) {
		err = fmt.Errorf("noncanonical or default record")
	}
	return v, err
}

func indexID(typ byte, k []byte) string { return string(append([]byte{typ}, k...)) }

func (c *NativeChecker) CheckRecord(typ byte, key, raw []byte) error {
	size, known := nativeKeySizes[typ]
	if !known || len(key) != size {
		return fmt.Errorf("invalid native type %02x or key length %d", typ, len(key))
	}
	if (typ == TypeDelegated || typ == TypeStakingEntry) && key[0] == 0 {
		return fmt.Errorf("delegated ID zero")
	}
	switch typ {
	case TypeAccount:
		addr := [common.AddressLength]byte(key)
		a, err := canonicalRecord(raw, func(b []byte) (Account, error) { return DecodeAccount(addr, b) }, EncodeAccount)
		if err != nil {
			return err
		}
		if a.HasPendingPolicy() {
			c.indexes[indexID(TypePolicyDueIndex, KeyPolicyDue(a.PolicyPendingHeight, addr))] = true
		}
		if addr == common.GetDexAccountAddress().ByteValue {
			c.dexBalance = a.Balance
		}
		return auditAdd(&c.recount.Balances, a.Balance)
	case TypeRecoveryBind:
		b, err := canonicalRecord(raw, DecodeRecoveryBind, EncodeRecoveryBind)
		if err == nil {
			c.indexes[indexID(TypeBindExpiryIndex, KeyBindExpiry(b.Height, [32]byte(key)))] = true
		}
		return err
	case TypeDelegated:
		d, err := canonicalRecord(raw, DecodeDelegated, EncodeDelegated)
		if err != nil {
			return err
		}
		c.delegated[key[0]] = d
		return auditAdd(&c.recount.Rewards, d.Unsettled)
	case TypeStakingEntry:
		a := [common.AddressLength]byte(key[1:])
		e, err := canonicalRecord(raw, func(b []byte) (StakingEntry, error) { return DecodeStakingEntry(a, b) }, EncodeStakingEntry)
		if err != nil {
			return err
		}
		return c.addEntry(int(key[0]), e)
	case TypeDexPool:
		token := [common.AddressLength]byte(key)
		p, err := canonicalRecord(raw, DecodePool, EncodePool)
		if err != nil {
			return err
		}
		if c.registered != nil && !c.registered(token) {
			return fmt.Errorf("pool token is unregistered")
		}
		c.pools[token] = p
		return auditAdd(&c.reserves, p.CoinPool)
	case TypeDexShare:
		token := [common.AddressLength]byte(key[:common.AddressLength])
		z, err := canonicalRecord(raw, DecodeShares, EncodeShares)
		if err != nil {
			return err
		}
		if _, ok := c.pools[token]; !ok {
			return fmt.Errorf("share without pool")
		}
		sum := c.shares[token]
		if err = auditAdd(&sum, z); err != nil {
			return err
		}
		c.shares[token] = sum
	case TypeSupplyTotals:
		t, err := canonicalRecord(raw, DecodeSupplyTotals, EncodeSupplyTotals)
		c.totals = t
		return err
	case TypeSchemeBreaks:
		_, err := canonicalRecord(raw, DecodeSchemeBreaks, EncodeSchemeBreaks)
		return err
	case TypeHistoryCounters:
		_, err := canonicalRecord(raw, DecodeCounters, EncodeCounters)
		return err
	case TypeEscrowCredit:
		_, err := canonicalRecord(raw, DecodeEscrowCredit, EncodeEscrowCredit)
		return err
	default:
		if !bytes.Equal(raw, IndexValue()) {
			return fmt.Errorf("invalid index value")
		}
		id := indexID(typ, key)
		cut := c.height - common.RecoveryCommitMaturityBlocks
		oldLock := typ == TypeYoungLockIndex && key[8] != 0 && cut >= 0 && binary.BigEndian.Uint64(key[:8]) <= uint64(cut)
		if !c.indexes[id] && !oldLock {
			return fmt.Errorf("stray index")
		}
		delete(c.indexes, id)
	}
	return nil
}

func uint128Big(v U128) *mathbig.Int {
	hi := new(mathbig.Int).Lsh(new(mathbig.Int).SetUint64(v.Hi), 64)
	return hi.Or(hi, new(mathbig.Int).SetUint64(v.Lo))
}

func (c *NativeChecker) addEntry(id int, e StakingEntry) error {
	s := &c.stakes[id]
	if err := auditAdd(&s.total, e.Stake); err != nil {
		return err
	}
	if e.Stake > 0 {
		s.stakers++
	}
	if err := auditAdd(&c.recount.Staked, e.Stake); err != nil {
		return err
	}
	if err := auditAdd(&c.recount.Rewards, e.Rewards); err != nil {
		return err
	}
	diff := new(mathbig.Int).Sub(uint128Big(c.delegated[id].Acc), uint128Big(e.AccPaid))
	if diff.Sign() < 0 {
		return fmt.Errorf("entry accumulator exceeds delegated accumulator")
	}
	s.debt.Add(&s.debt, diff.Mul(diff, mathbig.NewInt(e.Stake)))
	d := &c.delegated[id]
	// The stored schedule may include old entries. Every height in the
	// current window and every height from the first retained step is checkable.
	floor := c.height - common.MinNumberOfBlocksInStake
	if len(d.Schedule) > 0 {
		floor = min(floor, d.Schedule[0].Height)
	}
	for _, step := range EntrySteps(e.Stake, e.Deposits) {
		if step.Height < floor {
			continue
		}
		if s.steps == nil {
			s.steps = map[int64]int64{}
		}
		v := s.steps[step.Height]
		if err := auditAdd(&v, step.Amount); err != nil {
			return err
		}
		s.steps[step.Height] = v
	}
	if e.Operational {
		c.indexes[indexID(TypeOperatorCandidateIndex, KeyOperatorCandidate(id, e.Stake, e.OperationalSince, e.Staker))] = true
	}
	if e.Stake == 0 && e.Rewards == 0 && len(e.Locks) == 0 && e.LastStakeHeight > 0 {
		c.indexes[indexID(TypePacingExpiryIndex, KeyPacingExpiry(e.LastStakeHeight, id, e.Staker))] = true
	}
	if due, ok := earliestLockExpiry(e); ok {
		c.indexes[indexID(TypeLockExpiryIndex, KeyYoungLock(due, id, e.Staker))] = true
	}
	for _, l := range e.Locks {
		if l.Slots != 0 && l.InitBlock > c.height-common.RecoveryCommitMaturityBlocks {
			c.indexes[indexID(TypeYoungLockIndex, KeyYoungLock(l.InitBlock, id, e.Staker))] = true
		}
	}
	return nil
}

func (c *NativeChecker) Finish() error {
	for id := 1; id < len(c.delegated); id++ {
		d, s := c.delegated[id], &c.stakes[id]
		var err error
		switch {
		case d.Total != s.total || uint64(d.Stakers) != s.stakers:
			err = fmt.Errorf("delegated aggregate mismatch")
		case new(mathbig.Int).Add(&s.debt, uint128Big(d.Rem)).Cmp(new(mathbig.Int).Lsh(mathbig.NewInt(d.Unsettled), 64)) != 0:
			err = fmt.Errorf("reward accumulator mismatch")
		default:
			if len(d.Schedule) != len(s.steps) {
				err = fmt.Errorf("maturity schedule mismatch")
			} else {
				for _, step := range d.Schedule {
					if s.steps[step.Height] != step.Amount {
						err = fmt.Errorf("maturity schedule mismatch at height %d", step.Height)
						break
					}
				}
			}
		}
		if err != nil {
			return recordError(TypeDelegated, KeyDelegated(id), err)
		}
	}
	if c.totals != c.recount {
		return recordError(TypeSupplyTotals, nil, fmt.Errorf("stored totals %+v, recounted %+v", c.totals, c.recount))
	}
	tokens := make([][common.AddressLength]byte, 0, len(c.pools))
	for token := range c.pools {
		tokens = append(tokens, token)
	}
	sort.Slice(tokens, func(i, j int) bool { return bytes.Compare(tokens[i][:], tokens[j][:]) < 0 })
	for _, token := range tokens {
		want, ok := common.AddInt64Checked(c.shares[token], common.DexMinimumLiquidity)
		if !ok || c.pools[token].TotalShares != want {
			return recordError(TypeDexPool, token[:], fmt.Errorf("pool share total mismatch"))
		}
	}
	if c.dexBalance < c.reserves {
		addr := common.GetDexAccountAddress()
		return recordError(TypeAccount, addr.GetBytes(), fmt.Errorf("DEX balance below pool reserves"))
	}
	if len(c.indexes) > 0 {
		var first string
		for k := range c.indexes {
			if first == "" || k < first {
				first = k
			}
		}
		return recordError(first[0], []byte(first[1:]), fmt.Errorf("missing index"))
	}
	return nil
}

func (c *NativeChecker) ViewInputs() []byte {
	return EncodeViewInputs(c.totals, &c.delegated, c.height)
}

func CheckInvariants(kv KV, tokenRegistered func([common.AddressLength]byte) bool, dexAccountBalance int64) error {
	c := NewNativeChecker(common.GetHeight(), tokenRegistered)
	for typ := 1; typ <= 255; typ++ {
		var cursor []byte
		for {
			keys, values, err := kv.Scan(byte(typ), nil, cursor, 256)
			if err != nil {
				return err
			}
			for i, k := range keys {
				if err := c.CheckRecord(byte(typ), k, values[i]); err != nil {
					return recordError(byte(typ), k, err)
				}
			}
			if len(keys) < 256 {
				break
			}
			cursor = slices.Clone(keys[len(keys)-1])
		}
	}
	c.dexBalance = dexAccountBalance
	return c.Finish()
}
