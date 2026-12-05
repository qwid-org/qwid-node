package account

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
)

type StakingAccountsType struct {
	AllStakingAccounts map[[20]byte]StakingAccount `json:"all_staking_accounts"`
	// StakeChangedAt is the containing block timestamp of the change that most
	// recently established this delegated account's current total stake.
	StakeChangedAt int64 `json:"stake_changed_at,omitempty"`
}

var StakingAccounts [256]StakingAccountsType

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

	at.AllStakingAccounts = make(map[[common.AddressLength]byte]StakingAccount, safeMapHint(accountCount))

	// Read each account
	for i := int64(0); i < accountCount; i++ {
		var address [common.AddressLength]byte
		var acc StakingAccount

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

	return nil
}

// stakingCheckpointManifestKey returns the per-height completeness marker for a
// staking checkpoint (QWID-2026-15). It is written LAST, only after all 256
// shards persist, so its presence proves the whole checkpoint reached disk. The
// two-byte "OK" suffix cannot collide with a shard key, whose suffix is a single
// byte and whose 256 values (0x00..0xFF) are all in use.
func stakingCheckpointManifestKey(height int64) []byte {
	k := append(common.StakingAccountsDBPrefix[:], common.GetByteInt64(height)...)
	return append(k, 'O', 'K')
}

func StoreStakingAccounts(height int64) error {
	StakingRWMutex.Lock()
	defer StakingRWMutex.Unlock()
	for i := 0; i < 256; i++ {
		k := StakingAccounts[i].Marshal()
		hb := common.GetByteInt64(height)
		prefix := append(common.StakingAccountsDBPrefix[:], hb...)
		prefix = append(prefix, byte(i))
		if err := database.MainDB.Put(prefix, k[:]); err != nil {
			// A partial checkpoint must never be advertised as restorable: do
			// NOT write the completeness manifest or advance the last-height
			// meta, and surface the error so the caller learns the checkpoint
			// failed instead of trusting a hole in the validator set (QWID-2026-15).
			logger.GetLogger().Println("cannot store staking accounts shard", i, err)
			return fmt.Errorf("failed to store staking shard %d at height %d: %w", i, height, err)
		}
	}
	// All 256 shards persisted. Publish the completeness manifest LAST, then the
	// last-height meta; StakingAccountsStoredAtHeight and the restore chooser key
	// off the manifest, so a half-written checkpoint is never selected.
	if err := database.MainDB.Put(stakingCheckpointManifestKey(height), common.GetByteInt64(height)); err != nil {
		logger.GetLogger().Println("cannot store staking checkpoint manifest", err)
		return fmt.Errorf("failed to store staking checkpoint manifest at height %d: %w", height, err)
	}
	raiseLastStoredHeightMeta(common.StakingAccountsDBPrefix, height)
	return nil
}

func LoadStakingAccounts(height int64) error {
	var err error
	StakingRWMutex.Lock()
	defer StakingRWMutex.Unlock()
	if height < 0 {
		height, err = LastHeightStoredInStakingAccounts()
		if err != nil {
			logger.GetLogger().Println(err)
		}
	}

	loaded, err := readStakingShards(height)
	if err != nil {
		return err
	}
	StakingAccounts = *loaded
	return nil
}

// readStakingShards decodes the staking checkpoint at height without touching
// the live state, so a caller swaps it in only after every shard is present
// and decodes. A missing or corrupt shard is a real integrity failure (each of
// the 256 shards is always written by a complete StoreStakingAccounts), so it
// returns an error instead of silently leaving a zero/stale shard, and the live
// validator set is never half-replaced (QWID-2026-15).
func readStakingShards(height int64) (*[256]StakingAccountsType, error) {
	var loaded [256]StakingAccountsType
	for i := 0; i < 256; i++ {
		hb := common.GetByteInt64(height)
		prefix := append(common.StakingAccountsDBPrefix[:], hb...)
		prefix = append(prefix, byte(i))
		b, gerr := database.MainDB.Get(prefix)
		if gerr != nil || b == nil {
			logger.GetLogger().Println("cannot load staking accounts shard", i, gerr)
			return nil, fmt.Errorf("staking checkpoint at height %d is missing shard %d (err=%v)", height, i, gerr)
		}
		if uerr := (&loaded[i]).Unmarshal(b); uerr != nil {
			logger.GetLogger().Println("cannot unmarshal staking accounts shard", i, uerr)
			return nil, fmt.Errorf("staking checkpoint at height %d shard %d is corrupt: %w", height, i, uerr)
		}
	}
	return &loaded, nil
}

func GetStakingAccountByAddressBytes(address []byte, delegatedAccount int) StakingAccount {
	StakingRWMutex.RLock()
	defer StakingRWMutex.RUnlock()
	// AC-M2: bounds-check the delegated account index (0..255) before indexing
	// the fixed-size array, so an invalid index returns empty instead of panicking.
	if delegatedAccount < 0 || delegatedAccount >= len(StakingAccounts) {
		return StakingAccount{}
	}
	addrb := [common.AddressLength]byte{}
	copy(addrb[:], address[:common.AddressLength])
	return StakingAccounts[delegatedAccount].AllStakingAccounts[addrb]
}

func RemoveStakingAccountsFromDB(height int64) error {
	hb := common.GetByteInt64(height)
	base := append(common.StakingAccountsDBPrefix[:], hb...)
	for i := 0; i < 256; i++ {
		// AC-M3: build a fresh prefix per iteration. The previous code appended
		// byte(i) to the same accumulating slice, producing prefixes like
		// base+{0}, base+{0,1}, base+{0,1,2}, ... instead of base+{i}.
		prefix := make([]byte, len(base), len(base)+1)
		copy(prefix, base)
		prefix = append(prefix, byte(i))
		err := database.MainDB.Delete(prefix)
		if err != nil {
			logger.GetLogger().Println("cannot remove account", err)
			return err
		}
	}
	// Delete the completeness manifest too, so retention/rewind cannot leave a
	// dangling manifest that claims a checkpoint whose shards are gone
	// (QWID-2026-15). A missing manifest key deletes as a no-op.
	if err := database.MainDB.Delete(stakingCheckpointManifestKey(height)); err != nil {
		logger.GetLogger().Println("cannot remove staking checkpoint manifest", err)
		return err
	}
	return nil
}

// StakingAccountsStoredAtHeight reports whether a staking snapshot exists for
// height. Counterpart of AccountsStoredAtHeight for the rewind path.
func StakingAccountsStoredAtHeight(height int64) bool {
	if height < 0 {
		return false
	}
	// Check the completeness manifest, not a single shard: shard 1 can be
	// present while other shards are missing after a partial write, and the
	// restore chooser must not select such a height (QWID-2026-15).
	ok, err := database.MainDB.IsKey(stakingCheckpointManifestKey(height))
	return err == nil && ok
}

func LastHeightStoredInStakingAccounts() (int64, error) {
	// Meta key first - snapshot heights have gaps since they are stored once
	// per sync batch. The contiguity search is the pre-meta-database fallback.
	if h, ok := lastStoredHeightMeta(common.StakingAccountsDBPrefix); ok {
		return h, nil
	}
	return database.LastContiguousHeight(database.MainDB, func(h int64) []byte {
		prefix := append(common.StakingAccountsDBPrefix[:], common.GetByteInt64(h)...)
		return append(prefix, byte(1))
	})
}

func GetStakedInAllDelegatedAccounts() int64 {
	StakingRWMutex.RLock()
	defer StakingRWMutex.RUnlock()

	totalStaked := int64(0)

	for _, delegatedAccount := range StakingAccounts {
		for _, sa := range delegatedAccount.AllStakingAccounts {
			totalStaked += sa.StakedBalance
		}
	}

	return totalStaked
}

const MaxActiveStakingNodes = 128

// IsTop128StakingNode reports whether operator controls an eligible delegated
// account in the current staking-state snapshot. Equal delegated totals are
// ordered by the block time at which the current total was
// established; equal seconds are finally ordered by delegated-account ID.
func IsTop128StakingNode(delegatedAccount int, operator common.Address) bool {
	StakingRWMutex.RLock()
	defer StakingRWMutex.RUnlock()

	if delegatedAccount <= 0 || delegatedAccount >= len(StakingAccounts) {
		return false
	}
	totals := delegatedTotalsOf(&StakingAccounts)
	selected, ok := eligibleOperatorOf(&StakingAccounts, &totals, delegatedAccount)
	return ok && bytes.Equal(selected[:], operator.GetBytes())
}

// GetStakedInEligibleDelegatedAccounts is the stake that can vote: the sum
// over the delegated accounts IsTop128StakingNode admits (at least
// MinStakingForNode, an operator, ranked in the top 128). Every consensus
// threshold - price, scheme pause, replacement and un-pause - divides by it,
// because only these accounts can sign nonces. Dividing by all staked coins
// instead counted every coin staked below the node minimum or outside the top
// 128 as a permanent vote against: with 40% of the stake there, two thirds
// could never be reached, so a paused scheme could be neither replaced nor
// un-paused.
func GetStakedInEligibleDelegatedAccounts() int64 {
	StakingRWMutex.RLock()
	defer StakingRWMutex.RUnlock()
	totals := delegatedTotalsOf(&StakingAccounts)
	sum := int64(0)
	for id := 1; id < len(StakingAccounts); id++ {
		if _, ok := eligibleOperatorOf(&StakingAccounts, &totals, id); ok {
			sum += totals[id]
		}
	}
	return sum
}

// IsEligibleDelegatedAccount reports whether delegated account id can vote
// at all, whoever operates it.
func IsEligibleDelegatedAccount(id int) bool {
	StakingRWMutex.RLock()
	defer StakingRWMutex.RUnlock()
	if id <= 0 || id >= len(StakingAccounts) {
		return false
	}
	totals := delegatedTotalsOf(&StakingAccounts)
	_, ok := eligibleOperatorOf(&StakingAccounts, &totals, id)
	return ok
}

// delegatedTotalsOf sums every delegated account's stake in s. For the live
// state the caller holds StakingRWMutex.
func delegatedTotalsOf(s *[256]StakingAccountsType) [256]int64 {
	var totals [256]int64
	for id, delegated := range s {
		for _, staking := range delegated.AllStakingAccounts {
			totals[id] += staking.StakedBalance
		}
	}
	return totals
}

// eligibleOperatorOf returns the operator selected for delegatedAccount in s
// and whether the account is eligible to produce and vote. The caller passes
// delegatedTotalsOf(s); for the live state it holds StakingRWMutex.
func eligibleOperatorOf(s *[256]StakingAccountsType, totals *[256]int64, delegatedAccount int) ([common.AddressLength]byte, bool) {
	var selectedOperator [common.AddressLength]byte
	targetStake := totals[delegatedAccount]
	if targetStake < common.MinStakingForNode {
		return selectedOperator, false
	}

	selectedOperator, ok := selectOperatorOf(s, delegatedAccount)
	if !ok {
		return selectedOperator, false
	}

	targetTime := s[delegatedAccount].StakeChangedAt
	rank := 1
	for id, stake := range totals {
		if id == delegatedAccount {
			continue
		}
		candidateTime := s[id].StakeChangedAt
		if stake > targetStake ||
			(stake == targetStake && (candidateTime < targetTime ||
				(candidateTime == targetTime && id < delegatedAccount))) {
			rank++
		}
	}
	return selectedOperator, rank <= MaxActiveStakingNodes
}

// selectOperatorOf returns the operator of delegatedAccount in s: the
// operational staker with the largest stake, the earlier operational signal,
// then the smaller address. For the live state the caller holds
// StakingRWMutex.
func selectOperatorOf(s *[256]StakingAccountsType, delegatedAccount int) ([common.AddressLength]byte, bool) {
	var selectedOperator [common.AddressLength]byte
	selectedStake := int64(-1)
	selectedSince := int64(0)
	for address, staking := range s[delegatedAccount].AllStakingAccounts {
		if !staking.OperationalAccount {
			continue
		}
		if staking.StakedBalance > selectedStake ||
			(staking.StakedBalance == selectedStake &&
				(staking.OperationalSince < selectedSince ||
					(staking.OperationalSince == selectedSince && bytes.Compare(address[:], selectedOperator[:]) < 0))) {
			selectedStake = staking.StakedBalance
			selectedSince = staking.OperationalSince
			selectedOperator = address
		}
	}
	return selectedOperator, selectedStake >= 0
}

// IsAttester reports whether operator may attest for delegatedAccount in a
// block at height (docs/SPEC_attestation_difficulty.md): it operates the
// account, the account cannot produce (IsTop128StakingNode would admit it),
// and it holds at least MinStakingForAttester, matured over
// MinNumberOfBlocksInStake blocks - an account funded just before a payout
// cannot attest in it. Read against the staking state of the block's parent.
func IsAttester(delegatedAccount int, operator common.Address, height int64) bool {
	StakingRWMutex.RLock()
	if delegatedAccount <= 0 || delegatedAccount >= len(StakingAccounts) {
		StakingRWMutex.RUnlock()
		return false
	}
	totals := delegatedTotalsOf(&StakingAccounts)
	if _, validator := eligibleOperatorOf(&StakingAccounts, &totals, delegatedAccount); validator {
		StakingRWMutex.RUnlock()
		return false
	}
	selected, ok := selectOperatorOf(&StakingAccounts, delegatedAccount)
	enough := totals[delegatedAccount] >= common.MinStakingForAttester
	StakingRWMutex.RUnlock()
	if !ok || !enough || !bytes.Equal(selected[:], operator.GetBytes()) {
		return false
	}
	return MaturedStakeInDelegatedAccount(delegatedAccount, height-1, common.MinNumberOfBlocksInStake) >= common.MinStakingForAttester
}

// OperatorOfLocked is the operator consensus selects for delegatedAccount
// (selectOperatorOf), for readers such as RPC VALS. The caller holds
// StakingRWMutex.
func OperatorOfLocked(delegatedAccount int) ([common.AddressLength]byte, bool) {
	if delegatedAccount <= 0 || delegatedAccount >= len(StakingAccounts) {
		return [common.AddressLength]byte{}, false
	}
	return selectOperatorOf(&StakingAccounts, delegatedAccount)
}
