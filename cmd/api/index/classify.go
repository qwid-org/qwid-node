// Package index is cmd/api's own record of the chain: transactions by
// address, and the credit events an exchange follows.
package index

import (
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/cmd/api/node"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Kind is what a transaction is, decided from its own bytes.
type Kind string

const (
	KindTransfer     Kind = "transfer"
	KindContract     Kind = "contract"
	KindStaking      Kind = "staking"
	KindRegistration Kind = "registration"
	KindRecovery     Kind = "recovery"
	KindApproval     Kind = "approval"
	KindOther        Kind = "other"
)

// State is where a transaction stands, from the node's DETS location.
type State string

const (
	StatePending   State = "pending"
	StateHeld      State = "held"
	StateConfirmed State = "confirmed"
	StateCancelled State = "cancelled"
	StateExpired   State = "expired"
	StateUnknown   State = "unknown"
)

// Classify names tx's kind. Only KindTransfer is a plain move of QWD into
// the recipient's balance: a lock goes into a stake, a call's value moves
// only if its execution succeeds, and the rest move nothing to a recipient.
func Classify(tx transactionsDefinition.Transaction) Kind {
	d := tx.TxData
	switch {
	case blocks.IsStakingTx(tx):
		return KindStaking
	case d.Recipient == common.KeyRegisterAddress || d.Recipient == common.RecoveryCommitAddress:
		return KindRegistration
	case common.IsRecoveryAddress(d.Recipient):
		return KindRecovery
	case tx.TxParam.MultiSignTx != (common.Hash{}):
		return KindApproval
	}
	// A cancellation and a policy cancel carry OptData and run no EVM: they
	// are judged before the contract rule.
	if _, ok := tx.CancellationTarget(); ok {
		return KindOther
	}
	if transactionsDefinition.IsPolicyCancel(tx) || tx.HasPolicyFields() {
		return KindOther
	}
	// Delegated account 512: DEX operation 0 does not exist, nothing moves.
	if d.Recipient == common.GetDelegatedAccountAddress(512) {
		return KindOther
	}
	if d.Recipient == common.EmptyAddress() || len(d.OptData) > 0 {
		return KindContract
	}
	return KindTransfer
}

// Credits: tx, once its value has moved, is a credit to its recipient.
func Credits(tx transactionsDefinition.Transaction) bool {
	return Classify(tx) == KindTransfer && tx.TxData.Amount > 0 &&
		tx.TxData.Recipient.ByteValue != tx.TxParam.Sender.ByteValue
}

// Names is the transaction tx acts on: the multisig transaction an approval
// names, or the escrow transfer a cancellation targets.
func Names(tx transactionsDefinition.Transaction) ([32]byte, bool) {
	if tx.TxParam.MultiSignTx != (common.Hash{}) {
		return tx.TxParam.MultiSignTx, true
	}
	if h, ok := tx.CancellationTarget(); ok {
		return h, true
	}
	return [32]byte{}, false
}

// StateOf maps the node's location to a state.
func StateOf(loc node.Location) State {
	switch loc {
	case node.LocMain, node.LocPoolDB:
		return StatePending
	case node.LocConfEscrow, node.LocConfMulti, node.LocMemEscrow, node.LocMemMulti:
		return StateHeld
	case node.LocConfirmed:
		return StateConfirmed
	case node.LocCancelled:
		return StateCancelled
	case node.LocExpired:
		return StateExpired
	}
	return StateUnknown
}
