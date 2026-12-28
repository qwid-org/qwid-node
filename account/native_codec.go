package account

// The native records of stage 3F (design 2.1, 2.2): type bytes, record
// structs, their canonical encodings and the key builders. These bytes are
// CONSENSUS for the committed types 0x01..0x08: a record's value is hashed
// into the native tree as it is stored (V = H(0x08 || type || value)).
//
// Canonical: an encoder emits exactly one byte string per value and a decoder
// accepts exactly what the encoder emits - the whole value consumed, no
// unknown mask or flag bit, lists in their stated order, no zero or negative
// amount, no duplicate or height-0 list item, no encoded default value (a
// default record has no key, 2.3). Anything else is a decode error, which the
// typed getters turn into a local storage fault (11.6), never "absent".
// An encoder returns nil for the default value, and panics on a value no rule
// may produce (its decoder would refuse it): writing undecodable bytes would
// make every later read of the record a storage fault.
//
// Integers are little-endian (i64 = the u64 of its two's complement, as
// common.GetByteInt64); u128 is 16 bytes little-endian (Lo, then Hi). Numbers
// inside INDEX keys are big-endian so that the keys sort by them.

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"github.com/qwid-org/qwid-node/common"
)

// Record types: the byte after the NV prefix. 0x01..0x3F are committed (a
// leaf of the native tree), 0x40..0xFF node-local (overlaid, journalled and
// rewound, never hashed).
const (
	TypeAccount      byte = 0x01 // key addr(20)
	TypeRecoveryBind byte = 0x02 // key bind key(32), common.RecoveryBindKey
	TypeDelegated    byte = 0x03 // key id(1), 1..255
	TypeStakingEntry byte = 0x04 // key id(1) + staker(20)
	TypeDexPool      byte = 0x05 // key token(20)
	TypeDexShare     byte = 0x06 // key token(20) + provider(20)
	TypeSupplyTotals byte = 0x07 // key empty
	TypeSchemeBreaks byte = 0x08 // key empty

	TypeHistoryCounters        byte = 0x40 // key addr(20)
	TypeEscrowCredit           byte = 0x41 // key tx hash(32), escrow_credit.go
	TypePolicyDueIndex         byte = 0x80 // key pendingHeight(u64be) + addr(20)
	TypeBindExpiryIndex        byte = 0x81 // key bindHeight(u64be) + bind key(32)
	TypeYoungLockIndex         byte = 0x82 // key initBlock(u64be) + id(1) + staker(20)
	TypeOperatorCandidateIndex byte = 0x83 // key id(1) + u64be(2^63-1-stake) + u64be(operationalSince) + staker(20)
	TypeLockExpiryIndex        byte = 0x85 // earliest full release height + id + staker
	TypePacingExpiryIndex      byte = 0x84 // key lastStakeHeight(u64be) + id(1) + staker(20)
)

// IndexValue is the value of every index record (types 0x80..0x84): a fresh
// slice each call, so no caller can change it for another.
func IndexValue() []byte { return []byte{0x01} }

// NativeTypeNames names the committed record types (for the protocol
// constants list).
func NativeTypeNames() map[byte]string {
	return map[byte]string{
		TypeAccount:      "account",
		TypeRecoveryBind: "recovery-bind",
		TypeDelegated:    "delegated-account",
		TypeStakingEntry: "staking-entry",
		TypeDexPool:      "dex-pool",
		TypeDexShare:     "dex-share",
		TypeSupplyTotals: "supply-totals",
		TypeSchemeBreaks: "scheme-breaks",
	}
}

// maxMaturityItems bounds the deposit list of an entry and the unmaturing
// schedule of a delegated record: the heights h-W..h of the last maturity cut,
// W = common.MinNumberOfBlocksInStake = 36, so 37 (design 4.2).
var maxMaturityItems = int(common.MinNumberOfBlocksInStake) + 1

// Account record mask bits (design 2.2; bit 5, the recovery bind epoch,
// KEYS-12; bit 6, the fee window of a policy account); bit 7 is zero.
const (
	accountPolicy        byte = 1 << 0
	accountRecovery      byte = 1 << 1
	accountSpare         byte = 1 << 2
	accountPendingCommit byte = 1 << 3
	accountPendingPolicy byte = 1 << 4
	accountRecoveryEpoch byte = 1 << 5
	accountPolicyFees    byte = 1 << 6
	accountKnownBits          = accountPolicy | accountRecovery | accountSpare | accountPendingCommit | accountPendingPolicy |
		accountRecoveryEpoch | accountPolicyFees
)

// Staking entry flag bits; bits 1-7 are zero.
const entryOperational byte = 1 << 0

// lockSlotBits: a lock's slot mask is a subset of slots 1 and 2.
const lockSlotBits uint8 = 0x03

const (
	lockBytes       = 8 + 8 + 8 + common.AddressLength + 1 // 45
	heightAmountLen = 16
)

// Lock is one lock of a staking entry, in creation order: Amount locked at
// InitBlock, released Release per block, paid by Sender, with the slot mask
// of the signature that made it (stage 2C).
type Lock struct {
	Amount, Release, InitBlock int64
	Sender                     [common.AddressLength]byte
	Slots                      uint8
}

// StakingEntry is record 0x04: the stake of Staker in one delegated account.
// Staker is the key's, not encoded.
type StakingEntry struct {
	Staker           [common.AddressLength]byte
	Stake, Rewards   int64
	AccPaid          U128
	LastStakeHeight  int64
	Operational      bool
	OperationalSince int64
	Locks            []Lock
	Deposits         []HeightAmount
}

// Delegated is record 0x03: the aggregates of one delegated account.
type Delegated struct {
	Total            int64
	Stakers          uint32
	StakeChangedAt   int64
	Operator         [common.AddressLength]byte
	PendingOperator  [common.AddressLength]byte
	PendingSince     int64
	RandCommit       [32]byte
	RandCommitHeight int64
	Acc, Rem         U128
	Unsettled        int64
	Schedule         []HeightAmount
}

// Pool is record 0x05: a DEX pool's recorded reserves and its total shares.
type Pool struct{ CoinPool, TokenPool, TotalShares int64 }

// SupplyTotals is record 0x07.
type SupplyTotals struct{ Balances, Staked, Rewards int64 }

// Counters is the node-local record 0x40 of an address.
type Counters struct{ Sent, Received, StakeEvents int64 }

// EncodeBug is the panic value of an encoder given a value its decoder would
// refuse: a caller bug (no rule may produce the value), never a storage fault
// and never written.
type EncodeBug struct {
	Record string // the record kind
	Err    error  // the refusal
}

func (e EncodeBug) Error() string {
	return fmt.Sprintf("encoding an invalid native %s record (a caller bug): %v", e.Record, e.Err)
}

func (e EncodeBug) Unwrap() error { return e.Err }

// ---- writer ----

type recWriter struct{ b []byte }

func (w *recWriter) u8(v uint8)   { w.b = append(w.b, v) }
func (w *recWriter) u16(v uint16) { w.b = binary.LittleEndian.AppendUint16(w.b, v) }
func (w *recWriter) u32(v uint32) { w.b = binary.LittleEndian.AppendUint32(w.b, v) }
func (w *recWriter) i64(v int64)  { w.b = binary.LittleEndian.AppendUint64(w.b, uint64(v)) }
func (w *recWriter) u128(v U128) {
	w.b = binary.LittleEndian.AppendUint64(w.b, v.Lo)
	w.b = binary.LittleEndian.AppendUint64(w.b, v.Hi)
}
func (w *recWriter) raw(v []byte) { w.b = append(w.b, v...) }

func (w *recWriter) heightAmounts(items []HeightAmount) {
	w.u16(uint16(len(items)))
	for _, it := range items {
		w.i64(it.Height)
		w.i64(it.Amount)
	}
}

// ---- reader ----

var errRecordShort = errors.New("value ends early")

type recReader struct {
	b   []byte
	err error
}

func (r *recReader) take(n int) []byte {
	if r.err != nil {
		return nil
	}
	if n < 0 || n > len(r.b) {
		r.err = errRecordShort
		return nil
	}
	out := r.b[:n:n]
	r.b = r.b[n:]
	return out
}

func (r *recReader) u8() uint8 {
	if b := r.take(1); b != nil {
		return b[0]
	}
	return 0
}

func (r *recReader) u16() uint16 {
	if b := r.take(2); b != nil {
		return binary.LittleEndian.Uint16(b)
	}
	return 0
}

func (r *recReader) u32() uint32 {
	if b := r.take(4); b != nil {
		return binary.LittleEndian.Uint32(b)
	}
	return 0
}

func (r *recReader) i64() int64 {
	if b := r.take(8); b != nil {
		return int64(binary.LittleEndian.Uint64(b))
	}
	return 0
}

func (r *recReader) u128() U128 {
	lo := r.i64()
	hi := r.i64()
	return U128{Hi: uint64(hi), Lo: uint64(lo)}
}

func (r *recReader) addr() (a [common.AddressLength]byte) {
	copy(a[:], r.take(common.AddressLength))
	return a
}

func (r *recReader) hash32() (h [32]byte) {
	copy(h[:], r.take(32))
	return h
}

// fits reports whether n items of size bytes each remain; it sets the error
// otherwise, so no list is allocated from a count the value cannot hold.
func (r *recReader) fits(n uint64, size int) bool {
	if r.err != nil {
		return false
	}
	if n > uint64(len(r.b))/uint64(size) {
		r.err = fmt.Errorf("a count of %d items exceeds the value", n)
		return false
	}
	return true
}

func (r *recReader) heightAmounts() []HeightAmount {
	n := r.u16()
	if !r.fits(uint64(n), heightAmountLen) || n == 0 {
		return nil
	}
	out := make([]HeightAmount, n)
	for i := range out {
		out[i] = HeightAmount{Height: r.i64(), Amount: r.i64()}
	}
	return out
}

// signers reads a u8 count and that many addresses.
func (r *recReader) signers() [][common.AddressLength]byte {
	n := r.u8()
	if !r.fits(uint64(n), common.AddressLength) || n == 0 {
		return nil
	}
	out := make([][common.AddressLength]byte, n)
	for i := range out {
		out[i] = r.addr()
	}
	return out
}

func (r *recReader) done() error {
	if r.err == nil && len(r.b) != 0 {
		r.err = fmt.Errorf("%d trailing bytes", len(r.b))
	}
	return r.err
}

func decodeError(what string, err error) error {
	return fmt.Errorf("native %s record: %w", what, err)
}

func encodePanic(what string, err error) {
	panic(EncodeBug{Record: what, Err: err})
}

// nonNegative refuses the first negative of the named i64 fields: every i64
// field of a native record is >= 0 (the value domain, ruling R18), so a
// corrupt value surfaces as a decode error, never as a negative reaching a
// rule or a key builder.
func nonNegative(fields ...any) error {
	for i := 0; i+1 < len(fields); i += 2 {
		if v := fields[i+1].(int64); v < 0 {
			return fmt.Errorf("%s is %d (fields are >= 0)", fields[i].(string), v)
		}
	}
	return nil
}

// ---- shared rules ----

// heightAmountsRefusal: at most maxMaturityItems items, heights > 0 strictly
// ascending, amounts > 0.
func heightAmountsRefusal(items []HeightAmount) error {
	if len(items) > maxMaturityItems {
		return fmt.Errorf("%d items, at most %d", len(items), maxMaturityItems)
	}
	prev := int64(0)
	for i, it := range items {
		if it.Height <= prev {
			if i == 0 {
				return fmt.Errorf("item at height %d (heights are > 0)", it.Height)
			}
			return fmt.Errorf("item heights not strictly ascending (%d after %d)", it.Height, prev)
		}
		if it.Amount <= 0 {
			return fmt.Errorf("item at height %d has amount %d (amounts are > 0)", it.Height, it.Amount)
		}
		prev = it.Height
	}
	return nil
}

var zeroAddr [common.AddressLength]byte

// ---- 0x01 account ----

func accountMask(a Account) byte {
	m := byte(0)
	if a.TransactionDelay != 0 || a.MultiSignNumber != 0 || len(a.MultiSignAddresses) > 0 {
		m |= accountPolicy
	}
	if a.RecoveryCommit != zeroAddr {
		m |= accountRecovery
	}
	if a.SpareCommit != zeroAddr {
		m |= accountSpare
	}
	if a.RecoveryPendingCommit != zeroAddr || a.SparePendingCommit != zeroAddr || a.RecoveryPendingHeight != 0 {
		m |= accountPendingCommit
	}
	if a.PendingTransactionDelay != 0 || a.PendingMultiSignNumber != 0 || len(a.PendingMultiSignAddresses) > 0 ||
		a.PolicyPendingHeight != 0 {
		m |= accountPendingPolicy
	}
	if a.RecoveryEpochCommit != zeroAddr || a.RecoveryEpochHeight != 0 {
		m |= accountRecoveryEpoch
	}
	if a.PolicyFeeStart != 0 || a.PolicyFees != 0 || a.PolicyRescueFees != 0 {
		m |= accountPolicyFees
	}
	return m
}

// accountRefusal: the value domain of a non-default account.
func accountRefusal(a Account) error {
	if len(a.MultiSignAddresses) > math.MaxUint8 || len(a.PendingMultiSignAddresses) > math.MaxUint8 {
		return errors.New("more than 255 multisig signers")
	}
	return nonNegative("balance", a.Balance, "transaction delay", a.TransactionDelay,
		"recovery pending height", a.RecoveryPendingHeight, "pending transaction delay", a.PendingTransactionDelay,
		"policy pending height", a.PolicyPendingHeight, "recovery epoch height", a.RecoveryEpochHeight,
		"policy fee start", a.PolicyFeeStart, "policy fees", a.PolicyFees, "policy rescue fees", a.PolicyRescueFees)
}

// EncodeAccount encodes record 0x01 (design 2.2): mask u8 || balance i64,
// then the groups of the set bits in bit order; the recovery epoch group
// (bit 5, KEYS-12) is commit(20) || height i64, absent while both are zero;
// the policy fee group (bit 6) is start i64 || fees i64 || rescue fees i64,
// absent while all three are zero. Address (the key), the
// transport slices and the history counters are not encoded. nil for the
// default account (balance 0, mask 0).
func EncodeAccount(a Account) []byte {
	m := accountMask(a)
	if m == 0 && a.Balance == 0 {
		return nil
	}
	if err := accountRefusal(a); err != nil {
		encodePanic("account", err)
	}
	w := recWriter{b: make([]byte, 0, 9)}
	w.u8(m)
	w.i64(a.Balance)
	if m&accountPolicy != 0 {
		w.i64(a.TransactionDelay)
		w.u8(a.MultiSignNumber)
		w.u8(uint8(len(a.MultiSignAddresses)))
		for _, s := range a.MultiSignAddresses {
			w.raw(s[:])
		}
	}
	if m&accountRecovery != 0 {
		w.raw(a.RecoveryCommit[:])
	}
	if m&accountSpare != 0 {
		w.raw(a.SpareCommit[:])
	}
	if m&accountPendingCommit != 0 {
		w.raw(a.RecoveryPendingCommit[:])
		w.raw(a.SparePendingCommit[:])
		w.i64(a.RecoveryPendingHeight)
	}
	if m&accountPendingPolicy != 0 {
		w.i64(a.PendingTransactionDelay)
		w.u8(a.PendingMultiSignNumber)
		w.u8(uint8(len(a.PendingMultiSignAddresses)))
		for _, s := range a.PendingMultiSignAddresses {
			w.raw(s[:])
		}
		w.i64(a.PolicyPendingHeight)
	}
	if m&accountRecoveryEpoch != 0 {
		w.raw(a.RecoveryEpochCommit[:])
		w.i64(a.RecoveryEpochHeight)
	}
	if m&accountPolicyFees != 0 {
		w.i64(a.PolicyFeeStart)
		w.i64(a.PolicyFees)
		w.i64(a.PolicyRescueFees)
	}
	return w.b
}

// DecodeAccount decodes record 0x01 stored under addr.
func DecodeAccount(addr [common.AddressLength]byte, b []byte) (Account, error) {
	r := recReader{b: b}
	a := Account{Address: addr}
	m := r.u8()
	a.Balance = r.i64()
	if r.err == nil && m&^accountKnownBits != 0 {
		return Account{}, decodeError("account", fmt.Errorf("unknown mask bits %#x", m&^accountKnownBits))
	}
	if m&accountPolicy != 0 {
		a.TransactionDelay = r.i64()
		a.MultiSignNumber = r.u8()
		a.MultiSignAddresses = r.signers()
	}
	if m&accountRecovery != 0 {
		a.RecoveryCommit = r.addr()
	}
	if m&accountSpare != 0 {
		a.SpareCommit = r.addr()
	}
	if m&accountPendingCommit != 0 {
		a.RecoveryPendingCommit = r.addr()
		a.SparePendingCommit = r.addr()
		a.RecoveryPendingHeight = r.i64()
	}
	if m&accountPendingPolicy != 0 {
		a.PendingTransactionDelay = r.i64()
		a.PendingMultiSignNumber = r.u8()
		a.PendingMultiSignAddresses = r.signers()
		a.PolicyPendingHeight = r.i64()
	}
	if m&accountRecoveryEpoch != 0 {
		a.RecoveryEpochCommit = r.addr()
		a.RecoveryEpochHeight = r.i64()
	}
	if m&accountPolicyFees != 0 {
		a.PolicyFeeStart = r.i64()
		a.PolicyFees = r.i64()
		a.PolicyRescueFees = r.i64()
	}
	if err := r.done(); err != nil {
		return Account{}, decodeError("account", err)
	}
	if got := accountMask(a); got != m {
		return Account{}, decodeError("account", fmt.Errorf("mask %#x names a group whose fields are all zero", m&^got))
	}
	if m == 0 && a.Balance == 0 {
		return Account{}, decodeError("account", errors.New("the default account is stored"))
	}
	if err := accountRefusal(a); err != nil {
		return Account{}, decodeError("account", err)
	}
	return a, nil
}

// ---- 0x02 recovery bind ----

// EncodeRecoveryBind encodes record 0x02: identity addr || payload(32) ||
// height i64 (60 bytes), height >= 1. A bind is never default (2.3): it
// exists from its bind transaction to its reveal or expiry.
func EncodeRecoveryBind(b RecoveryBind) []byte {
	if err := bindRefusal(b); err != nil {
		encodePanic("recovery bind", err)
	}
	w := recWriter{b: make([]byte, 0, 60)}
	w.raw(b.Identity[:])
	w.raw(b.Payload[:])
	w.i64(b.Height)
	return w.b
}

func bindRefusal(b RecoveryBind) error {
	if b.Height < 1 {
		return fmt.Errorf("bind height %d (a bind is made in a block >= 1)", b.Height)
	}
	return nil
}

// DecodeRecoveryBind decodes record 0x02.
func DecodeRecoveryBind(b []byte) (RecoveryBind, error) {
	r := recReader{b: b}
	v := RecoveryBind{Identity: r.addr(), Payload: r.hash32(), Height: r.i64()}
	if err := r.done(); err != nil {
		return RecoveryBind{}, decodeError("recovery bind", err)
	}
	if err := bindRefusal(v); err != nil {
		return RecoveryBind{}, decodeError("recovery bind", err)
	}
	return v, nil
}

// ---- 0x03 delegated account ----

func delegatedIsDefault(d Delegated) bool {
	return d.Total == 0 && d.Stakers == 0 && d.StakeChangedAt == 0 && d.Operator == zeroAddr &&
		d.PendingOperator == zeroAddr && d.PendingSince == 0 && d.RandCommit == [32]byte{} &&
		d.RandCommitHeight == 0 && d.Acc.IsZero() && d.Rem.IsZero() && d.Unsettled == 0 && len(d.Schedule) == 0
}

// delegatedRefusal: the value domain of a non-default delegated record.
func delegatedRefusal(d Delegated) error {
	if err := nonNegative("total", d.Total, "stakeChangedAt", d.StakeChangedAt, "pendingSince", d.PendingSince,
		"randCommitHeight", d.RandCommitHeight, "unsettled", d.Unsettled); err != nil {
		return err
	}
	if err := heightAmountsRefusal(d.Schedule); err != nil {
		return fmt.Errorf("schedule: %w", err)
	}
	return nil
}

// EncodeDelegated encodes record 0x03 (150 bytes + 16 per schedule item); nil
// for the default record.
func EncodeDelegated(d Delegated) []byte {
	if delegatedIsDefault(d) {
		return nil
	}
	if err := delegatedRefusal(d); err != nil {
		encodePanic("delegated", err)
	}
	w := recWriter{b: make([]byte, 0, 150+heightAmountLen*len(d.Schedule))}
	w.i64(d.Total)
	w.u32(d.Stakers)
	w.i64(d.StakeChangedAt)
	w.raw(d.Operator[:])
	w.raw(d.PendingOperator[:])
	w.i64(d.PendingSince)
	w.raw(d.RandCommit[:])
	w.i64(d.RandCommitHeight)
	w.u128(d.Acc)
	w.u128(d.Rem)
	w.i64(d.Unsettled)
	w.heightAmounts(d.Schedule)
	return w.b
}

// DecodeDelegated decodes record 0x03.
func DecodeDelegated(b []byte) (Delegated, error) {
	r := recReader{b: b}
	d := Delegated{}
	d.Total = r.i64()
	d.Stakers = r.u32()
	d.StakeChangedAt = r.i64()
	d.Operator = r.addr()
	d.PendingOperator = r.addr()
	d.PendingSince = r.i64()
	d.RandCommit = r.hash32()
	d.RandCommitHeight = r.i64()
	d.Acc = r.u128()
	d.Rem = r.u128()
	d.Unsettled = r.i64()
	d.Schedule = r.heightAmounts()
	if err := r.done(); err != nil {
		return Delegated{}, decodeError("delegated", err)
	}
	if delegatedIsDefault(d) {
		return Delegated{}, decodeError("delegated", errors.New("the default record is stored"))
	}
	if err := delegatedRefusal(d); err != nil {
		return Delegated{}, decodeError("delegated", err)
	}
	return d, nil
}

// ---- 0x04 staking entry ----

func entryIsDefault(e StakingEntry) bool {
	return e.Stake == 0 && e.Rewards == 0 && e.AccPaid.IsZero() && e.LastStakeHeight == 0 && !e.Operational &&
		e.OperationalSince == 0 && len(e.Locks) == 0 && len(e.Deposits) == 0
}

// entryRefusal: the canonical form of a non-default entry.
func entryRefusal(e StakingEntry) error {
	if err := nonNegative("stake", e.Stake, "rewards", e.Rewards, "lastStakeHeight", e.LastStakeHeight,
		"operationalSince", e.OperationalSince); err != nil {
		return err
	}
	if e.Stake == 0 && (!e.AccPaid.IsZero() || e.Operational || e.OperationalSince != 0 || len(e.Deposits) > 0 ||
		len(e.Locks) > 0) {
		return errors.New("an entry without stake has accPaid, the operational flag, operationalSince, locks or deposits")
	}
	if uint64(len(e.Locks)) > math.MaxUint32 {
		return fmt.Errorf("%d locks", len(e.Locks))
	}
	for i, l := range e.Locks {
		if l.Amount <= 0 {
			return fmt.Errorf("lock %d has amount %d (amounts are > 0)", i, l.Amount)
		}
		if l.Release < 0 || l.Release > l.Amount {
			return fmt.Errorf("lock %d releases %d of %d a block (0 <= release <= amount)", i, l.Release, l.Amount)
		}
		if l.InitBlock < 0 {
			return fmt.Errorf("lock %d made at height %d", i, l.InitBlock)
		}
		if l.Slots&^lockSlotBits != 0 {
			return fmt.Errorf("lock %d has slot mask %#x", i, l.Slots)
		}
	}
	if err := heightAmountsRefusal(e.Deposits); err != nil {
		return fmt.Errorf("deposits: %w", err)
	}
	return nil
}

// EncodeStakingEntry encodes record 0x04 (55 bytes + 45 per lock + 16 per
// deposit); Staker is the key's and not encoded. nil for the default entry.
func EncodeStakingEntry(e StakingEntry) []byte {
	if entryIsDefault(e) {
		return nil
	}
	if err := entryRefusal(e); err != nil {
		encodePanic("staking entry", err)
	}
	w := recWriter{b: make([]byte, 0, 55+lockBytes*len(e.Locks)+heightAmountLen*len(e.Deposits))}
	w.i64(e.Stake)
	w.i64(e.Rewards)
	w.u128(e.AccPaid)
	w.i64(e.LastStakeHeight)
	flags := byte(0)
	if e.Operational {
		flags |= entryOperational
	}
	w.u8(flags)
	w.i64(e.OperationalSince)
	w.u32(uint32(len(e.Locks)))
	for _, l := range e.Locks {
		w.i64(l.Amount)
		w.i64(l.Release)
		w.i64(l.InitBlock)
		w.raw(l.Sender[:])
		w.u8(l.Slots)
	}
	w.heightAmounts(e.Deposits)
	return w.b
}

// DecodeStakingEntry decodes record 0x04 of staker.
func DecodeStakingEntry(staker [common.AddressLength]byte, b []byte) (StakingEntry, error) {
	r := recReader{b: b}
	e := StakingEntry{Staker: staker}
	e.Stake = r.i64()
	e.Rewards = r.i64()
	e.AccPaid = r.u128()
	e.LastStakeHeight = r.i64()
	flags := r.u8()
	if r.err == nil && flags&^entryOperational != 0 {
		return StakingEntry{}, decodeError("staking entry", fmt.Errorf("unknown flag bits %#x", flags&^entryOperational))
	}
	e.Operational = flags&entryOperational != 0
	e.OperationalSince = r.i64()
	if n := r.u32(); r.fits(uint64(n), lockBytes) && n > 0 {
		e.Locks = make([]Lock, n)
		for i := range e.Locks {
			e.Locks[i] = Lock{Amount: r.i64(), Release: r.i64(), InitBlock: r.i64(), Sender: r.addr(), Slots: r.u8()}
		}
	}
	e.Deposits = r.heightAmounts()
	if err := r.done(); err != nil {
		return StakingEntry{}, decodeError("staking entry", err)
	}
	if entryIsDefault(e) {
		return StakingEntry{}, decodeError("staking entry", errors.New("the default entry is stored"))
	}
	if err := entryRefusal(e); err != nil {
		return StakingEntry{}, decodeError("staking entry", err)
	}
	return e, nil
}

// ---- fixed-size records: 0x05 pool, 0x06 share, 0x07 totals, 0x40 counters ----

func encodeThree(what string, a, b, c int64) []byte {
	if a == 0 && b == 0 && c == 0 {
		return nil
	}
	if a < 0 || b < 0 || c < 0 {
		encodePanic(what, fmt.Errorf("a negative field (%d, %d, %d; fields are >= 0)", a, b, c))
	}
	w := recWriter{b: make([]byte, 0, 24)}
	w.i64(a)
	w.i64(b)
	w.i64(c)
	return w.b
}

func decodeThree(what string, b []byte) (x, y, z int64, err error) {
	r := recReader{b: b}
	x, y, z = r.i64(), r.i64(), r.i64()
	if err := r.done(); err != nil {
		return 0, 0, 0, decodeError(what, err)
	}
	if x == 0 && y == 0 && z == 0 {
		return 0, 0, 0, decodeError(what, errors.New("the default record is stored"))
	}
	if x < 0 || y < 0 || z < 0 {
		return 0, 0, 0, decodeError(what, fmt.Errorf("a negative field (%d, %d, %d; fields are >= 0)", x, y, z))
	}
	return x, y, z, nil
}

// EncodePool encodes record 0x05: coinPool i64 || tokenPool i64 ||
// totalShares i64, each >= 0; nil when all are zero.
func EncodePool(p Pool) []byte {
	return encodeThree("dex pool", p.CoinPool, p.TokenPool, p.TotalShares)
}

// DecodePool decodes record 0x05.
func DecodePool(b []byte) (Pool, error) {
	x, y, z, err := decodeThree("dex pool", b)
	return Pool{CoinPool: x, TokenPool: y, TotalShares: z}, err
}

// EncodeShares encodes record 0x06: shares i64 (> 0); nil for 0.
func EncodeShares(z int64) []byte {
	if z == 0 {
		return nil
	}
	if z < 0 {
		encodePanic("dex share", fmt.Errorf("shares %d", z))
	}
	return binary.LittleEndian.AppendUint64(make([]byte, 0, 8), uint64(z))
}

// DecodeShares decodes record 0x06.
func DecodeShares(b []byte) (int64, error) {
	r := recReader{b: b}
	z := r.i64()
	if err := r.done(); err != nil {
		return 0, decodeError("dex share", err)
	}
	if z <= 0 {
		return 0, decodeError("dex share", fmt.Errorf("shares %d (shares are > 0)", z))
	}
	return z, nil
}

// EncodeSupplyTotals encodes record 0x07: balances i64 || staked i64 ||
// rewards i64; nil when all are zero.
func EncodeSupplyTotals(s SupplyTotals) []byte {
	return encodeThree("supply totals", s.Balances, s.Staked, s.Rewards)
}

// DecodeSupplyTotals decodes record 0x07.
func DecodeSupplyTotals(b []byte) (SupplyTotals, error) {
	x, y, z, err := decodeThree("supply totals", b)
	return SupplyTotals{Balances: x, Staked: y, Rewards: z}, err
}

// EncodeCounters encodes the node-local record 0x40: sent i64 || received
// i64 || stakeEvents i64; nil when all are zero.
func EncodeCounters(c Counters) []byte {
	return encodeThree("history counters", c.Sent, c.Received, c.StakeEvents)
}

// DecodeCounters decodes record 0x40.
func DecodeCounters(b []byte) (Counters, error) {
	x, y, z, err := decodeThree("history counters", b)
	return Counters{Sent: x, Received: y, StakeEvents: z}, err
}

// ---- 0x08 scheme breaks ----

func breaksRefusal(heights []int64) error {
	if uint64(len(heights)) > math.MaxUint32 {
		return fmt.Errorf("%d breaks", len(heights))
	}
	prev := int64(0)
	for i, h := range heights {
		if h <= prev {
			if i == 0 {
				return fmt.Errorf("a break at height %d (heights are > 0)", h)
			}
			return fmt.Errorf("break heights not strictly ascending (%d after %d)", h, prev)
		}
		prev = h
	}
	return nil
}

// EncodeSchemeBreaks encodes record 0x08: n u32 || n x height i64, strictly
// ascending heights > 0; nil for the empty list.
func EncodeSchemeBreaks(heights []int64) []byte {
	if len(heights) == 0 {
		return nil
	}
	if err := breaksRefusal(heights); err != nil {
		encodePanic("scheme breaks", err)
	}
	w := recWriter{b: make([]byte, 0, 4+8*len(heights))}
	w.u32(uint32(len(heights)))
	for _, h := range heights {
		w.i64(h)
	}
	return w.b
}

// DecodeSchemeBreaks decodes record 0x08.
func DecodeSchemeBreaks(b []byte) ([]int64, error) {
	r := recReader{b: b}
	n := r.u32()
	var out []int64
	if r.fits(uint64(n), 8) && n > 0 {
		out = make([]int64, n)
		for i := range out {
			out[i] = r.i64()
		}
	}
	if err := r.done(); err != nil {
		return nil, decodeError("scheme breaks", err)
	}
	if len(out) == 0 {
		return nil, decodeError("scheme breaks", errors.New("the empty list is stored"))
	}
	if err := breaksRefusal(out); err != nil {
		return nil, decodeError("scheme breaks", err)
	}
	return out, nil
}

// ---- keys ----

func delegatedID(n int) byte {
	if n < 1 || n > 255 {
		panic(fmt.Sprintf("native key: delegated account %d outside 1..255 (a caller bug)", n))
	}
	return byte(n)
}

// appendU64BE appends a non-negative number big-endian, so index keys sort
// by it; a negative one is a caller bug (it would sort above every other).
func appendU64BE(b []byte, v int64, what string) []byte {
	if v < 0 {
		panic(fmt.Sprintf("native key: negative %s %d (a caller bug)", what, v))
	}
	return binary.BigEndian.AppendUint64(b, uint64(v))
}

// KeyDelegated is the key of record 0x03: id(1).
func KeyDelegated(n int) []byte { return []byte{delegatedID(n)} }

// KeyStakingEntry is the key of record 0x04: id(1) || staker(20).
func KeyStakingEntry(n int, staker [common.AddressLength]byte) []byte {
	return append([]byte{delegatedID(n)}, staker[:]...)
}

// KeyDexShare is the key of record 0x06: token(20) || provider(20).
func KeyDexShare(token, provider [common.AddressLength]byte) []byte {
	return append(append(make([]byte, 0, 40), token[:]...), provider[:]...)
}

// KeyPolicyDue is the key of index 0x80: pendingHeight(u64be) || addr(20).
func KeyPolicyDue(pendingHeight int64, addr [common.AddressLength]byte) []byte {
	return append(appendU64BE(make([]byte, 0, 28), pendingHeight, "pending height"), addr[:]...)
}

// KeyBindExpiry is the key of index 0x81: bindHeight(u64be) || bind key(32).
func KeyBindExpiry(height int64, bindKey [32]byte) []byte {
	return append(appendU64BE(make([]byte, 0, 40), height, "bind height"), bindKey[:]...)
}

// KeyYoungLock is the key of index 0x82: initBlock(u64be) || id(1) ||
// staker(20).
func KeyYoungLock(initBlock int64, n int, staker [common.AddressLength]byte) []byte {
	b := appendU64BE(make([]byte, 0, 29), initBlock, "lock init block")
	return append(append(b, delegatedID(n)), staker[:]...)
}

// KeyOperatorCandidate is the key of index 0x83: id(1) ||
// u64be(2^63-1-stake) || u64be(operationalSince) || staker(20), so an id's
// keys sort by descending stake, then ascending operationalSince, then
// staker (design 6.1).
func KeyOperatorCandidate(n int, stake, operationalSince int64, staker [common.AddressLength]byte) []byte {
	b := append(make([]byte, 0, 37), delegatedID(n))
	if stake < 0 {
		panic(fmt.Sprintf("native key: negative stake %d (a caller bug)", stake))
	}
	b = binary.BigEndian.AppendUint64(b, uint64(math.MaxInt64-stake))
	b = appendU64BE(b, operationalSince, "operationalSince")
	return append(b, staker[:]...)
}

// KeyPacingExpiry is the key of index 0x84: lastStakeHeight(u64be) || id(1)
// || staker(20).
func KeyPacingExpiry(lastStakeHeight int64, n int, staker [common.AddressLength]byte) []byte {
	b := appendU64BE(make([]byte, 0, 29), lastStakeHeight, "lastStakeHeight")
	return append(append(b, delegatedID(n)), staker[:]...)
}
