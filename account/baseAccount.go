package account

import (
	"fmt"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/common/hexutil"
	"math"
	"strconv"
)

type Account struct {
	Balance            int64                        `json:"balance"`
	Address            [common.AddressLength]byte   `json:"address"`
	TransactionDelay   int64                        `json:"transactionDelay"`
	MultiSignNumber    uint8                        `json:"multiSignNumber"`
	MultiSignAddresses [][common.AddressLength]byte `json:"multiSignAddresses,omitempty"`
	// The RPC history window ends at SentCount and ReceivedCount. Native
	// account records contain neither the counters nor the hashes.
	TransactionsSender    []common.Hash `json:"transactionsSender,omitempty"`
	TransactionsRecipient []common.Hash `json:"transactionsRecipient,omitempty"`
	// SentCount/ReceivedCount are the lengths of this account's history in the
	// index. They are part of the state snapshot ON PURPOSE: a rewind restores
	// the counters, and subsequent re-applied transactions overwrite the index
	// entries above them - which rolls the visible history back without ever
	// scanning the index.
	SentCount     int64 `json:"sentCount,omitempty"`
	ReceivedCount int64 `json:"receivedCount,omitempty"`
	// Recovery commitment (CLAUDE.md "Recovery commitment"): C = H160(S) of
	// a phrase-derived secret. RecoveryCommit is active; a newer commitment
	// waits in RecoveryPending* for RecoveryCommitMaturityBlocks, and is
	// dropped if the signature schemes change before then.
	RecoveryCommit        [common.AddressLength]byte `json:"recoveryCommit,omitempty"`
	RecoveryPendingCommit [common.AddressLength]byte `json:"recoveryPendingCommit,omitempty"`
	RecoveryPendingHeight int64                      `json:"recoveryPendingHeight,omitempty"`
	// Spare commitment: the ADDRESS of the spare key, not the key. The spare's
	// public key stays unpublished until it is needed, so a scheme break gives
	// an attacker nothing to work on. It shares RecoveryPendingHeight with the
	// recovery commitment: both are set by the same registration.
	SpareCommit        [common.AddressLength]byte `json:"spareCommit,omitempty"`
	SparePendingCommit [common.AddressLength]byte `json:"sparePendingCommit,omitempty"`
	// Bind epoch of the recovery commitment (KEYS-12): the commitment and the
	// height of the first bind whose tag opened it while it was effective
	// (ApplyRecoveryBind). A commitment reveal counts only with a bind made
	// in the epoch's first common.RecoveryBindWindowBlocks blocks
	// (InRecoveryEpoch). Both zero while no epoch ran; a reveal clears them.
	RecoveryEpochCommit [common.AddressLength]byte `json:"recoveryEpochCommit,omitempty"`
	RecoveryEpochHeight int64                      `json:"recoveryEpochHeight,omitempty"`
	// What an account with a policy in force paid in fees since PolicyFeeStart,
	// the block of the window's first counted fee (policyFees.go). All zero
	// for every other account.
	PolicyFeeStart   int64 `json:"policyFeeStart,omitempty"`
	PolicyFees       int64 `json:"policyFees,omitempty"`
	PolicyRescueFees int64 `json:"policyRescueFees,omitempty"`
	// Account policy waiting to take force (stage 2C, spec section 4): a
	// policy transaction records the escrow delay or the multisig signers
	// here, with the height of its block; PromoteDuePolicies moves them into
	// the fields above at the end of block PolicyPendingHeight +
	// RecoveryCommitMaturityBlocks - 1, and a scheme break before then voids
	// them (VoidPendingPolicies). Nothing is pending when both
	// PendingTransactionDelay and PendingMultiSignNumber are zero
	// (HasPendingPolicy); every pending field is then zero. A policy is never
	// pending at height 0: genesis policies are in force at once.
	PendingTransactionDelay   int64                        `json:"pendingTransactionDelay,omitempty"`
	PendingMultiSignNumber    uint8                        `json:"pendingMultiSignNumber,omitempty"`
	PendingMultiSignAddresses [][common.AddressLength]byte `json:"pendingMultiSignAddresses,omitempty"`
	PolicyPendingHeight       int64                        `json:"policyPendingHeight,omitempty"`
}

func getAccountByAddressBytes(address []byte) (Account, bool) {
	accountsRWMutex.RLock()
	defer accountsRWMutex.RUnlock()
	addrb := [common.AddressLength]byte{}
	copy(addrb[:], address[:common.AddressLength])
	acc, ok := nativeAccounts.account(addrb)
	return acc, ok
}

// CanBeModifiedAccount reports whether a policy transaction may name the
// account: it exists and has no policy IN FORCE. A pending policy does not
// count - a newer one replaces it (stage 2C).
func CanBeModifiedAccount(address []byte) bool {
	return !GetAccount([20]byte(address), common.GetHeight()).PolicyInForce()
}

func (a *Account) ModifyAccountToEscrow(transactionDelay int64) error {
	if a.TransactionDelay > 0 {
		return fmt.Errorf("account is already escrow and cannot be modified")
	}
	if a.MultiSignNumber > 0 {
		return fmt.Errorf("account is multisign and cannot be converted to escrow")
	}
	if transactionDelay == 0 {
		return fmt.Errorf("transaction delay in escrow must be larger than 0")
	}
	if transactionDelay > common.MaxTransactionDelay {
		return fmt.Errorf("transaction delay in escrow must be less than %v", common.MaxTransactionDelay)
	}
	a.TransactionDelay = transactionDelay
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	return nativeAccounts.store(*a)
}

func (a *Account) ModifyAccountToMultiSign(numApprovals uint8, addresses []common.Address) error {
	if a.MultiSignNumber > 0 {
		return fmt.Errorf("account is already multisign and cannot be modified")
	}
	if a.TransactionDelay > 0 {
		return fmt.Errorf("account is escrow and cannot be converted to multisign")
	}
	if int(numApprovals) == 0 {
		return fmt.Errorf("MultiSign must have at least 1 Approval account")
	}
	if int(numApprovals) > len(addresses) {
		return fmt.Errorf("number of MultiSign approval addresses must be larger than number of Approvals %v", numApprovals)
	}
	a.MultiSignNumber = numApprovals

	addrs := make([][common.AddressLength]byte, len(addresses))
	for i, a := range addresses {
		copy(addrs[i][:], a.GetBytes())
	}
	a.MultiSignAddresses = addrs
	accountsRWMutex.Lock()
	defer accountsRWMutex.Unlock()
	return nativeAccounts.store(*a)
}

func setAccountByAddressBytes(address []byte) Account {
	return GetAccount([20]byte(address), 0)
}

// GetBalanceConfirmedFloat get amount of confirmed KURA in human-readable format
func (a *Account) GetBalanceConfirmedFloat() float64 {
	return float64(a.Balance) * math.Pow10(-int(common.Decimals))
}

func (a Account) GetString() string {
	r := "Address: " + hexutil.Encode(a.Address[:]) + "\n"
	r += "Balance: " + strconv.FormatInt(a.Balance, 10) + "\n"
	if a.TransactionDelay > 0 {
		r += "Escrow account with "
		r += "Transactions Delayed: " + strconv.FormatInt(a.TransactionDelay, 10) + " blocks\n"
	}
	if a.MultiSignNumber > 0 {
		r += "Multi Signature account with \n"
		r += "Signatures: " + strconv.FormatInt(int64(a.MultiSignNumber), 10) + "/" + strconv.FormatInt(int64(len(a.MultiSignAddresses)), 10) + "\n"
		r += "Multi Signature Addresses: \n"
		for i, msa := range a.MultiSignAddresses {
			r += "\t" + strconv.FormatInt(int64(i), 10) + ": " + hexutil.Encode(msa[:]) + "\n"
		}
	}
	if a.HasPendingPolicy() {
		r += "Pending policy, in force from block " + strconv.FormatInt(PolicyTakesForceAt(a), 10) + ": "
		if a.PendingTransactionDelay > 0 {
			r += "escrow, transactions delayed " + strconv.FormatInt(a.PendingTransactionDelay, 10) + " blocks\n"
		} else {
			r += "multi signature " + strconv.FormatInt(int64(a.PendingMultiSignNumber), 10) + "/" + strconv.FormatInt(int64(len(a.PendingMultiSignAddresses)), 10) + "\n"
		}
	}
	if len(a.TransactionsSender) > 0 {
		r += "Sent Transactions: \n"
		for _, txnHash := range a.TransactionsSender {
			r += txnHash.GetHex() + "\n"
		}
	}
	if len(a.TransactionsRecipient) > 0 {
		r += "Received Transactions: \n"
		for _, txnHash := range a.TransactionsRecipient {
			r += txnHash.GetHex() + "\n"
		}
	}
	return r
}
