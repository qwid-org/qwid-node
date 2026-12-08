package account

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
)

type StakingAccountsType struct {
	AllStakingAccounts map[[20]byte]StakingAccount `json:"all_staking_accounts"`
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

var stakingState [256]StakingAccountsType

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

func stakingSnapshotKey(height int64) []byte {
	return append(common.StakingAccountsDBPrefix[:], common.GetByteInt64(height)...)
}

func StoreStakingAccounts(height int64) error {
	if height < 0 {
		height = common.GetHeight()
	}
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	f, err := stakingFamilyFromGroups(&stakingState)
	if err != nil {
		return err
	}
	if err := database.MainDB.Put(stakingSnapshotKey(height), encodeFamilySnapshot(f.rows)); err != nil {
		return err
	}
	raiseLastStoredHeightMeta(common.StakingAccountsDBPrefix, height)
	return nil
}

func readStakingFamily(height int64) (*stakingFamily, error) {
	b, found, err := database.MainDB.GetOptional(stakingSnapshotKey(height))
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("missing staking snapshot at height %d", height)
	}
	return decodeStakingFamily(b)
}

func LoadStakingAccounts(height int64) error {
	stakingRWMutex.Lock()
	defer stakingRWMutex.Unlock()
	if height < 0 {
		var err error
		height, err = LastHeightStoredInStakingAccounts()
		if err != nil {
			return err
		}
	}
	f, err := readStakingFamily(height)
	if err != nil {
		return err
	}
	stakingState = *f.accountGroups()
	BumpStakingGeneration()
	return nil
}

func getStakingAccountByAddressBytes(address []byte, delegatedAccount int) StakingAccount {
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	// AC-M2: bounds-check the delegated account index (0..255) before indexing
	// the fixed-size array, so an invalid index returns empty instead of panicking.
	if delegatedAccount < 0 || delegatedAccount >= len(stakingState) {
		return StakingAccount{}
	}
	addrb := [common.AddressLength]byte{}
	copy(addrb[:], address[:common.AddressLength])
	return stakingState[delegatedAccount].AllStakingAccounts[addrb]
}

func RemoveStakingAccountsFromDB(height int64) error {
	return database.MainDB.Delete(stakingSnapshotKey(height))
}

func StakingAccountsStoredAtHeight(height int64) bool {
	if height < 0 {
		return false
	}
	ok, err := database.MainDB.IsKey(stakingSnapshotKey(height))
	return err == nil && ok
}

func LastHeightStoredInStakingAccounts() (int64, error) {
	if h, ok := lastStoredHeightMeta(common.StakingAccountsDBPrefix); ok {
		return h, nil
	}
	return database.LastContiguousHeight(database.MainDB, stakingSnapshotKey)
}

func GetStakedInAllDelegatedAccounts() int64 {
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()

	totalStaked := int64(0)

	for _, delegatedAccount := range stakingState {
		for _, sa := range delegatedAccount.AllStakingAccounts {
			totalStaked += sa.StakedBalance
		}
	}

	return totalStaked
}

const MaxActiveStakingNodes = 128

// IsTop128StakingNode reports whether operator operates an eligible delegated
// account for the block at height (OperatorAt), in the current staking state:
// at least MinStakingForNode, an operator, ranked in the top 128. Equal
// delegated totals are ordered by the block time at which the current total
// was established; equal seconds are finally ordered by delegated-account ID
// (DelegatedView). A reader asking more than one question of one height
// builds a LiveView once instead.
func IsTop128StakingNode(delegatedAccount int, operator common.Address, height int64) bool {
	return LiveView(height).IsTop128StakingNode(delegatedAccount, operator)
}

// GetStakedInEligibleDelegatedAccounts is the stake that can vote in the
// block at height: the sum over the delegated accounts IsTop128StakingNode
// admits (at least MinStakingForNode, an operator, ranked in the top 128).
// Every consensus threshold - price, scheme pause, replacement and un-pause -
// divides by it, because only these accounts can sign nonces. Dividing by all
// staked coins instead counted every coin staked below the node minimum or
// outside the top 128 as a permanent vote against: with 40% of the stake
// there, two thirds could never be reached, so a paused scheme could be
// neither replaced nor un-paused.
func GetStakedInEligibleDelegatedAccounts(height int64) int64 {
	return LiveView(height).EligibleStake()
}

// IsEligibleDelegatedAccount reports whether delegated account id can vote
// in the block at height at all, whoever operates it.
func IsEligibleDelegatedAccount(id int, height int64) bool {
	return LiveView(height).IsEligible(id)
}

// IsAttester reports whether operator may attest for delegatedAccount in a
// block at height (docs/SPEC_attestation_difficulty.md): it operates the
// account for that block (OperatorAt - the same stored operator and delay as
// producers), the account cannot produce (IsTop128StakingNode would admit
// it), and it holds at least MinStakingForAttester, matured over
// MinNumberOfBlocksInStake blocks - an account funded just before a payout
// cannot attest in it. Read against the staking state of the block's parent.
func IsAttester(delegatedAccount int, operator common.Address, height int64) bool {
	return LiveView(height).IsAttester(delegatedAccount, operator)
}

// OperatorOf is the operator of delegatedAccount for the block at
// height (OperatorAt), for readers such as RPC VALS; ok is false when it has
// none.
func OperatorOf(delegatedAccount int, height int64) ([common.AddressLength]byte, bool) {
	stakingRWMutex.RLock()
	defer stakingRWMutex.RUnlock()
	var none [common.AddressLength]byte
	if delegatedAccount <= 0 || delegatedAccount >= len(stakingState) {
		return none, false
	}
	op := operatorAt(&stakingState[delegatedAccount], height)
	return op, op != none
}
