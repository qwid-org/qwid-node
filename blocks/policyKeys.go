package blocks

import (
	"errors"
	"fmt"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Keys of escrow and multisig accounts (GHSA-cx8j-22c5-582f). A vouched
// registration is never held, and only the newest key of a scheme verifies: one
// stolen key could replace the owner's and fill all MaxKeysPerIdentity places,
// past the delay, the approvals and the recovery. So the keys of an account
// with a policy in force follow two rules:
//
//  1. no vouched key of a scheme the account already holds a key in force of
//     (policyKeyRefusal, as of the parent);
//  2. one new key of the account per block, whatever its shape (policyKeys):
//     rule 1 reads the parent, and a thief's key after the owner's spare in one
//     block would be the newer one for good.
//
// The committed spare, a recovery reveal and the first key of a new scheme pass.
//
// The pool and the producer keep the rules at every height; from
// policyFeeActivation they are consensus (checkPolicyKey).

// ErrPolicyKey: PolicyKeyRefusal refuses the transaction.
var ErrPolicyKey = errors.New("an escrow or multisig account cannot replace a key by another of its scheme")

// PolicyKeyRefusal is rule 1 for tx in the block at height. A failed registry
// read is raised as the storage fault: call it under GuardLocalFault.
func PolicyKeyRefusal(tx transactionsDefinition.Transaction, height int64) error {
	if !tx.IsVouchedRegistration() {
		return nil
	}
	return policyKeyRefusal(&tx, account.GetAccount(tx.TxParam.Sender.ByteValue, height-1), height-1)
}

// policyKeyRefusal is rule 1 for a sender whose account is acc as of block asOf.
func policyKeyRefusal(tx *transactionsDefinition.Transaction, acc account.Account, asOf int64) error {
	if !tx.IsVouchedRegistration() || !acc.PolicyInForce() {
		return nil
	}
	sender, scheme := tx.GetSenderAddress(), tx.TxData.Pubkey.Scheme
	_, err := pubkeys.LoadPubKeyOfSchemeAsOf(sender, scheme, asOf)
	if errors.Is(err, pubkeys.ErrKeyNotFound) {
		return nil
	}
	if err != nil {
		transactionsDefinition.RaiseRegistryFault(err)
		return err
	}
	return fmt.Errorf("%w: %s holds a %s key", ErrPolicyKey, sender.GetHex(), scheme)
}

// policyKeys is the accounts under a policy a block's transactions so far
// register a key of.
type policyKeys map[[common.AddressLength]byte]bool

// take is rule 2: it reports whether the block has room for a new key of acc,
// the sender's account as of the parent, and takes it.
func (p policyKeys) take(acc account.Account) bool {
	if !acc.PolicyInForce() {
		return true
	}
	if p[acc.Address] {
		return false
	}
	p[acc.Address] = true
	return true
}

// checkPolicyKey is the consensus rule on tx in the block at height, sender acc
// as its parent left it; p carries the block's earlier transactions.
func (p policyKeys) checkPolicyKey(tx *transactionsDefinition.Transaction, acc account.Account, height int64) error {
	if !policyFeesBind(height) || !acc.PolicyInForce() {
		return nil
	}
	if err := policyKeyRefusal(tx, acc, height-1); err != nil {
		return err
	}
	if _, registers := tx.RegisteredKeyID(height - 1); registers && !p.take(acc) {
		return fmt.Errorf("%w: a second new key of %x in block %d", ErrPolicyKey, acc.Address, height)
	}
	return nil
}
