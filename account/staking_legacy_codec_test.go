package account

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"github.com/qwid-org/qwid-node/common"
	"sort"
)

// Marshal converts StakingAccount to a binary format.
func (sa legacyStakingAccount) Marshal() []byte {

	var buffer bytes.Buffer

	// StakedBalance, StakingRewards
	buffer.Write(common.GetByteInt64(sa.StakedBalance))
	buffer.Write(common.GetByteInt64(sa.StakingRewards))
	numLocked := len(sa.LockedAmount)
	buffer.Write(common.GetByteInt64(int64(numLocked)))
	for ind := 0; ind < numLocked; ind++ {
		buffer.Write(common.GetByteInt64(sa.LockedAmount[ind]))
		buffer.Write(common.GetByteInt64(sa.ReleasePerBlock[ind]))
		buffer.Write(common.GetByteInt64(sa.LockedInitBlock[ind]))
	}
	// Address length and Address
	buffer.Write(sa.DelegatedAccount[:])
	// Address length and Address
	buffer.Write(sa.Address[:])
	buffer.Write([]byte{common.BoolToByte(sa.OperationalAccount)})
	// StakingDetails count
	buffer.Write(common.GetByteInt64(int64(len(sa.StakingDetails))))

	// StakingDetails, in ascending key order: ranging over the map wrote a
	// different byte order every time, so two nodes' snapshots of the same
	// state never compared equal (S4-10).
	keys := make([]int64, 0, len(sa.StakingDetails))
	for key := range sa.StakingDetails {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	for _, key := range keys {
		details := sa.StakingDetails[key]
		buffer.Write(common.GetByteInt64(key))
		buffer.Write(common.GetByteInt64(int64(len(details))))

		for _, detail := range details {
			buffer.Write(common.GetByteInt64(detail.Amount))
			buffer.Write(common.GetByteInt64(detail.Reward))
			buffer.Write(common.GetByteInt64(detail.LastUpdated))
		}
	}
	// Appended for backward-compatible decoding of existing snapshots.
	buffer.Write(common.GetByteInt64(sa.OperationalSince))
	// LastStakeHeight gates the MinNumberOfBlocksInStake delay in Stake and
	// Unstake, so it is consensus data and has to round-trip. Appended last,
	// for the same backward-compatible reason as OperationalSince.
	buffer.Write(common.GetByteInt64(sa.LastStakeHeight))
	// Lock records (stage 2C), one per lock in LockedAmount's order: sender
	// (20 bytes) and slot mask (1 byte), after their count. Appended last.
	buffer.Write(common.GetByteInt64(int64(numLocked)))
	for ind := 0; ind < numLocked; ind++ {
		sender := sa.LockSenderOf(ind)
		buffer.Write(sender[:])
		buffer.WriteByte(sa.LockSlotsOf(ind))
	}

	return buffer.Bytes()
}

// Unmarshal decodes StakingAccount from a binary format.
func (sa *legacyStakingAccount) Unmarshal(data []byte) error {

	buffer := bytes.NewBuffer(data)
	// Ensure there's enough data for StakedBalance and StakingRewards
	if buffer.Len() < 16+8+2*common.AddressLength {
		return fmt.Errorf("insufficient data for StakedBalance and StakingRewards")
	}
	// StakedBalance, StakingRewards
	sa.StakedBalance = common.GetInt64FromByte(buffer.Next(8))
	sa.StakingRewards = common.GetInt64FromByte(buffer.Next(8))
	numLocked := common.GetInt64FromByte(buffer.Next(8))
	// Each locked entry is three int64s (24 bytes). Bound the count by the bytes
	// present so a corrupt count cannot drive an out-of-range read inside the
	// loop, and reject a negative one (QWID-2026-14).
	if numLocked < 0 || numLocked > int64(buffer.Len())/24 {
		return fmt.Errorf("invalid locked-amount count %d for %d bytes", numLocked, buffer.Len())
	}

	sa.LockedAmount = []int64{}
	sa.ReleasePerBlock = []int64{}
	sa.LockedInitBlock = []int64{}
	for ind := int64(0); ind < numLocked; ind++ {
		sa.LockedAmount = append(sa.LockedAmount, common.GetInt64FromByte(buffer.Next(8)))
		sa.ReleasePerBlock = append(sa.ReleasePerBlock, common.GetInt64FromByte(buffer.Next(8)))
		sa.LockedInitBlock = append(sa.LockedInitBlock, common.GetInt64FromByte(buffer.Next(8)))
	}
	// The two addresses, the one-byte operational flag, and the 8-byte details
	// count must all be present before they are read: buffer.Next(1)[0] panics
	// on an empty buffer and GetInt64FromByte panics on a short slice (QWID-2026-14).
	if buffer.Len() < 2*common.AddressLength+1+8 {
		return fmt.Errorf("insufficient data for staking account addresses and details count")
	}
	// Address
	copy(sa.DelegatedAccount[:], buffer.Next(common.AddressLength))
	copy(sa.Address[:], buffer.Next(common.AddressLength))
	sa.OperationalAccount = false
	if buffer.Next(1)[0] > 0 {
		sa.OperationalAccount = true
	}
	// StakingDetails. Each outer entry is at least a key + inner count (16 bytes).
	detailsCount := common.GetInt64FromByte(buffer.Next(8))
	if detailsCount < 0 || detailsCount > int64(buffer.Len())/16 {
		return fmt.Errorf("invalid staking details count %d for %d bytes", detailsCount, buffer.Len())
	}
	sa.StakingDetails = make(map[int64][]StakingDetail, safeMapHint(detailsCount))

	for i := int64(0); i < detailsCount; i++ {
		// Ensure there's enough data for the key and the detail count
		if buffer.Len() < 16 {
			return fmt.Errorf("insufficient data for key and detail count at detail %d", i)
		}
		key := common.GetInt64FromByte(buffer.Next(8))
		detailCount := common.GetInt64FromByte(buffer.Next(8))
		// Each StakingDetail is three int64s (24 bytes); bound the count by the
		// bytes present and reject a negative one before make (QWID-2026-14).
		if detailCount < 0 || detailCount > int64(buffer.Len())/24 {
			return fmt.Errorf("invalid staking detail count %d for %d bytes at detail %d", detailCount, buffer.Len(), i)
		}

		details := make([]StakingDetail, detailCount)
		for j := int64(0); j < detailCount; j++ {
			// Ensure there's enough data for each StakingDetail
			if buffer.Len() < 24 {
				return fmt.Errorf("insufficient data for StakingDetail at detail %d, entry %d", i, j)
			}
			amount := common.GetInt64FromByte(buffer.Next(8))
			reward := common.GetInt64FromByte(buffer.Next(8))
			lastUpdated := common.GetInt64FromByte(buffer.Next(8))

			details[j] = StakingDetail{
				Amount:      amount,
				Reward:      reward,
				LastUpdated: lastUpdated,
			}
		}

		sa.StakingDetails[key] = details
	}
	if buffer.Len() >= 8 {
		sa.OperationalSince = common.GetInt64FromByte(buffer.Next(8))
	}
	if buffer.Len() >= 8 {
		sa.LastStakeHeight = common.GetInt64FromByte(buffer.Next(8))
	}
	return sa.unmarshalLockRecords(buffer)
}

// unmarshalLockRecords reads the lock-record section Marshal appends last.
// Data written before it has none: its locks are the staker's own, mask 0.
func (sa *legacyStakingAccount) unmarshalLockRecords(buffer *bytes.Buffer) error {
	sa.LockSender, sa.LockSlots = nil, nil
	if buffer.Len() == 0 {
		sa.fillLockRecords()
		return nil
	}
	const entry = int64(common.AddressLength + 1)
	if buffer.Len() < 8 {
		return fmt.Errorf("insufficient data for the lock-record count")
	}
	count := common.GetInt64FromByte(buffer.Next(8))
	if count != int64(len(sa.LockedAmount)) || int64(buffer.Len()) != count*entry {
		return fmt.Errorf("lock records: count %d for %d locks and %d bytes", count, len(sa.LockedAmount), buffer.Len())
	}
	sa.LockSender = make([]common.Address, 0, count)
	sa.LockSlots = make([]byte, 0, count)
	for i := int64(0); i < count; i++ {
		var a common.Address
		copy(a.ByteValue[:], buffer.Next(common.AddressLength))
		sa.LockSender = append(sa.LockSender, a)
		sa.LockSlots = append(sa.LockSlots, buffer.Next(1)[0])
	}
	return nil
}

// Marshal converts AccountsType to a binary format.
func (at StakingAccountsType) Marshal() []byte {
	var buffer bytes.Buffer

	// Number of accounts
	accountCount := len(at.AllStakingAccounts)
	buffer.Write(common.GetByteInt64(int64(accountCount)))

	// Iterate over map and marshal each account
	for address, acc := range at.AllStakingAccounts {
		buffer.Write(address[:]) // Write address
		accb := acc.Marshal()
		buffer.Write(common.BytesToLenAndBytes(accb)) // Marshal and write account
	}
	buffer.Write(common.GetByteInt64(at.StakeChangedAt))
	buffer.Write(at.Operator[:])
	buffer.Write(at.PendingOperator[:])
	buffer.Write(common.GetByteInt64(at.PendingSince))
	buffer.Write(at.RandCommit[:])
	buffer.Write(common.GetByteInt64(at.RandCommitHeight))

	return buffer.Bytes()
}

// Unmarshal decodes AccountsType from a binary format.
func (at *StakingAccountsType) Unmarshal(data []byte) error {
	buffer := bytes.NewBuffer(data)

	// Number of accounts. GetInt64FromByte panics on fewer than 8 bytes, so
	// guard the read; then bound the count by the bytes present (each account is
	// at least a 20-byte address) and reject a negative count before make (QWID-2026-14).
	if buffer.Len() < 8 {
		return fmt.Errorf("not enough data to unmarshal staking accounts: have %d", buffer.Len())
	}
	accountCount := common.GetInt64FromByte(buffer.Next(8))
	if accountCount < 0 || accountCount > int64(buffer.Len())/int64(common.AddressLength) {
		return fmt.Errorf("invalid staking account count %d for %d bytes", accountCount, buffer.Len())
	}

	at.AllStakingAccounts = make(map[[common.AddressLength]byte]legacyStakingAccount, safeMapHint(accountCount))

	// Read each account
	for i := int64(0); i < accountCount; i++ {
		var address [common.AddressLength]byte
		var acc legacyStakingAccount

		// Read address
		if n, err := buffer.Read(address[:]); err != nil || n != common.AddressLength {
			return fmt.Errorf("failed to read address: %w", err)
		}

		// The rest of the data is for the StakingAccount; unmarshal it. Guard the
		// 4-byte length read and reject a length beyond the remaining bytes
		// (QWID-2026-14).
		if buffer.Len() < 4 {
			return fmt.Errorf("not enough data for staking account length at index %d", i)
		}
		nb := int(binary.BigEndian.Uint32(buffer.Next(4)))
		if nb > buffer.Len() {
			return fmt.Errorf("staking account length %d exceeds remaining %d at index %d", nb, buffer.Len(), i)
		}

		if err := acc.Unmarshal(buffer.Next(nb)); err != nil {
			return fmt.Errorf("failed to unmarshal account: %w", err)
		}

		at.AllStakingAccounts[address] = acc
	}
	if buffer.Len() >= 8 {
		at.StakeChangedAt = common.GetInt64FromByte(buffer.Next(8))
	}
	// Stage 2C: the stored operator; an encoding without it has none.
	if buffer.Len() >= 2*common.AddressLength+8 {
		copy(at.Operator[:], buffer.Next(common.AddressLength))
		copy(at.PendingOperator[:], buffer.Next(common.AddressLength))
		at.PendingSince = common.GetInt64FromByte(buffer.Next(8))
	}
	// Stage 2C (GOV-03): the account's RANDAO commitment; none without it.
	if buffer.Len() >= common.HashLength+8 {
		copy(at.RandCommit[:], buffer.Next(common.HashLength))
		at.RandCommitHeight = common.GetInt64FromByte(buffer.Next(8))
	}

	return nil
}

// snapshotDecode.go holds shared helpers for the state-snapshot decoders
// (QWID-2026-14). The snapshot format is fully attacker-controlled once an
// adversary can write the node's blockchain database or a storage/upgrade fault
// corrupts it, so every decoder must return a recoverable error rather than
// panic. These helpers bound the counts read from a snapshot before they are
// used to size allocations.

// maxSnapshotMapHint caps the preallocation hint passed to make() for a decoded
// map. A decoder still validates the count against the bytes actually present
// (a count larger than the remaining data is rejected), but the hint is capped
// independently so that even a count which passes the byte bound on a very large
// buffer cannot request an enormous single allocation up front. The loop that
// follows grows the map as needed, so a capped hint never loses data.
const maxSnapshotMapHint = 1 << 16

// safeMapHint converts a decoded (already non-negative) count into a bounded
// make() size hint. Callers reject negative counts as integrity errors before
// calling this; the extra guard here keeps a stray negative from ever reaching
// make(), which panics on a negative size.
func safeMapHint(count int64) int {
	if count <= 0 {
		return 0
	}
	if count > maxSnapshotMapHint {
		return maxSnapshotMapHint
	}
	return int(count)
}

type StakingDetail struct {
	Amount      int64 `json:"amount"`
	Reward      int64 `json:"reward"`
	LastUpdated int64 `json:"last_updated"`
}

type legacyStakingAccount struct {
	StakingAccount
	StakingDetails map[int64][]StakingDetail
}
type StakingAccountsType struct {
	AllStakingAccounts map[[common.AddressLength]byte]legacyStakingAccount `json:"all_staking_accounts"`
	// StakeChangedAt is the containing block timestamp of the change that most
	// recently established this delegated account's current total stake.
	StakeChangedAt int64 `json:"stake_changed_at,omitempty"`
	// Operator is the account's operator (stage 2C, GOV-02; zero: none),
	// PendingOperator the recorded change to it and PendingSince the height
	// of the block that recorded it (0: nothing pending). The change takes
	// effect for the blocks from PendingSince + OperatorChangeDelayBlocks on
	// (account/operator.go, OperatorAt).
	Operator        [common.AddressLength]byte `json:"operator"`
	PendingOperator [common.AddressLength]byte `json:"pending_operator"`
	PendingSince    int64                      `json:"pending_since,omitempty"`
	// RandCommit is the RANDAO commitment made in the last block produced
	// for this delegated account, at height RandCommitHeight (0: none). The
	// account's next block must reveal the seed behind it (S4-06,
	// blocks/randao.go). It is the account's, not its operator's (stage 2C,
	// GOV-03), and a promotion of a new operator clears it: the new operator
	// cannot open the old one's commitment.
	RandCommit       [common.HashLength]byte `json:"rand_commit"`
	RandCommitHeight int64                   `json:"rand_commit_height,omitempty"`
}

func (f *stakingFamily) group(n int) StakingAccountsType {
	d := f.delegated[n]
	g := StakingAccountsType{AllStakingAccounts: make(map[[common.AddressLength]byte]legacyStakingAccount), StakeChangedAt: d.StakeChangedAt, Operator: d.Operator, PendingOperator: d.PendingOperator, PendingSince: d.PendingSince, RandCommit: d.RandCommit, RandCommitHeight: d.RandCommitHeight}
	for key, b := range f.records(TypeStakingEntry, []byte{byte(n)}) {
		addr := [common.AddressLength]byte([]byte(key[1:]))
		g.AllStakingAccounts[addr] = legacyStakingAccount{StakingAccount: stakingAccountFromEntry(n, decoded(DecodeStakingEntry(addr, b)))}
	}
	return g
}

func (t *StakingAccountsType) hasPendingOperator() bool {
	return t.PendingSince > 0
}
func operatorAt(t *StakingAccountsType, height int64) [common.AddressLength]byte {
	if t.hasPendingOperator() && height >= t.PendingSince+common.OperatorChangeDelayBlocks {
		return t.PendingOperator
	}
	return t.Operator
}

// operatorCandidateOf is the candidate of t at height: the operational staker
// with the largest OWN stake (StakingAccount.OwnStake: stake locked by a
// third party does not count), then the earlier OperationalSince, then the
// smaller address. ok is false when no operational staker holds own stake.
func operatorCandidateOf(t *StakingAccountsType, height int64) ([common.AddressLength]byte, bool) {
	var selected [common.AddressLength]byte
	selectedStake := int64(0)
	selectedSince := int64(0)
	for address, staking := range t.AllStakingAccounts {
		if !staking.OperationalAccount {
			continue
		}
		own := staking.OwnStake(height)
		if own <= 0 {
			continue
		}
		if own > selectedStake ||
			(own == selectedStake &&
				(staking.OperationalSince < selectedSince ||
					(staking.OperationalSince == selectedSince && bytes.Compare(address[:], selected[:]) < 0))) {
			selectedStake = own
			selectedSince = staking.OperationalSince
			selected = address
		}
	}
	return selected, selectedStake > 0
}

// holdsOperationalStake: address has an entry in t flagged operational with
// own stake at height.
func holdsOperationalStake(t *StakingAccountsType, address [common.AddressLength]byte, height int64) bool {
	sa, ok := t.AllStakingAccounts[address]
	return ok && sa.OperationalAccount && sa.OwnStake(height) > 0
}
