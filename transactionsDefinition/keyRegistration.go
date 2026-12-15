package transactionsDefinition

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/qwid-org/qwid-node/crypto/oqs"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/wallet"
)

// A public key travels only in a registration (stage 2B, KEYS-09, design
// section 3). A transaction carrying a key is valid only as one of five
// shapes: an opening, a commitment change (enclosing a key already registered
// to the sender), the committed spare's pure registration, a recovery or
// address reveal, and the vouched registration below. Anything else carrying
// a key is refused by Verify.

// VouchedRegistration returns the Recipient and OptData of a vouched
// registration of key: it joins the sender's identity on the signature of a
// registered key of a live scheme of the identity (the transaction's own
// signature) together with proof, key's signature over
// common.KeyPossessionMessage(sender, key id) - wallet.Sign output, its
// first byte the key's slot. The transaction carries key as its Pubkey, no
// amount and no account policy.
func VouchedRegistration(key common.PubKey, proof []byte) (common.Address, []byte) {
	return common.KeyRegisterAddress, append([]byte{}, proof...)
}

// IsVouchedRegistration reports whether tx is a vouched key registration:
// sent to common.KeyRegisterAddress, carrying a key, its proof of possession
// in OptData, and nothing else.
func (tx *Transaction) IsVouchedRegistration() bool {
	return tx.sentToKeyRegister() && tx.verifyVouchedShape() == nil
}

func (tx *Transaction) sentToKeyRegister() bool {
	return bytes.Equal(tx.TxData.Recipient.GetBytes(), common.KeyRegisterAddress.GetBytes())
}

// verifyVouchedShape: a transaction to the key-register address registers
// the key it carries and does nothing else (fee only).
func (tx *Transaction) verifyVouchedShape() error {
	if len(tx.TxData.Pubkey.GetBytes()) == 0 || !noPolicyFields(tx) {
		return fmt.Errorf("a vouched registration must carry a key and nothing but its proof of possession")
	}
	if len(tx.TxData.OptData) < 2 {
		return fmt.Errorf("a vouched registration carries no proof of possession")
	}
	return nil
}

// keyPossessionRefusal says why the proof of possession of a vouched
// registration does not hold (nil when it does): it must be a signature by
// the enclosed key, in the key's own slot, over
// common.KeyPossessionMessage(identity, key id), under the scheme in force
// for that slot (sigName, sigName2: the parent's config). It proves
// possession, not authority, so the pause flags are off: a key of a paused
// scheme may be added (the voucher's signature, of a live scheme, is the
// authority).
func keyPossessionRefusal(identity, keyID common.Address, key []byte, keyPrimary bool, proof []byte, sigName, sigName2 string) error {
	if len(proof) < 2 {
		return fmt.Errorf("no proof of possession")
	}
	proofPrimary, ok := common.SignatureFlag(proof)
	if !ok {
		return fmt.Errorf("the proof of possession has slot flag %d, neither 0 nor 1", proof[0])
	}
	if proofPrimary != keyPrimary {
		return fmt.Errorf("the proof of possession is not in the key's slot")
	}
	msg, err := common.KeyPossessionMessage(identity, keyID)
	if err != nil {
		return err
	}
	if !wallet.Verify(msg, proof, key, sigName, sigName2, false, false) {
		return fmt.Errorf("the proof of possession does not verify against key %s for identity %s", keyID.GetHex(), identity.GetHex())
	}
	return nil
}

// KeyPossessionRefusal is keyPossessionRefusal for a vouched registration as
// a whole (nil when its proof holds), for the gossip penalty: a bad proof
// depends on the transaction's bytes only, like a bad signature.
func (tx *Transaction) KeyPossessionRefusal(sigName, sigName2 string) error {
	if err := tx.verifyVouchedShape(); err != nil {
		return err
	}
	// The key's slot and id under the given schemes, as Verify takes them.
	pk, err := common.NamedKeyInSlots(tx.TxData.Pubkey.Scheme, tx.TxData.Pubkey.GetBytes(), sigName, sigName2)
	if err != nil {
		return err
	}
	return keyPossessionRefusal(tx.GetSenderAddress(), pk.Address, pk.GetBytes(), pk.Primary, tx.TxData.OptData, sigName, sigName2)
}

// RegisteredKeyID reports the key id tx registers as a NEW key of its sender
// as of asOf (ok=false when it registers none): every key-carrying
// transaction except one enclosing a key already in force for the sender - a
// commitment change. A block registers a given key id at most once (design
// section 3): two such transactions are a block error.
func (tx *Transaction) RegisteredKeyID(asOf int64) (common.Address, bool) {
	pk := tx.TxData.Pubkey
	if len(pk.GetBytes()) == 0 {
		return common.Address{}, false
	}
	keyID, err := common.KeyID(pk.Scheme, pk.GetBytes())
	if err != nil {
		return common.Address{}, false
	}
	if keyInForceFor(keyID, tx.GetSenderAddress(), asOf) {
		return common.Address{}, false
	}
	return keyID, true
}

// KeyRegistrationDead says why a pooled key-carrying transaction can never
// verify again after block asOf (nil when it may; stage 2B final review I1,
// stage 2C task 1). It reads the facts Verify reads as of asOf, without the
// signature, and says "dead" only where Verify refuses and no later block
// can change the verdict short of a scheme change or pause flip, which
// flushes the pool (ProcessBlockEncryption):
//   - its key is bound to another identity;
//   - anything but a commitment registration enclosing a key already in
//     force for the sender (with a key in force a commitment registration is
//     a commitment change, which stays alive);
//   - a commitment registration from an identity that is no longer unopened,
//     enclosing a key not in force for it (the identity's second opening
//     with its other key, once the first applied), or carrying the partner's
//     witness, which only an opening may (R4-KEYS-02);
//   - a commitment registration from an opened identity signed in a paused
//     slot (a commitment change is not pause-exempt; only an opening is);
//   - a new key for an identity that already holds MaxKeysPerIdentity keys.
//
// Reveals are judged by RevealCanNeverApply. The producer filter and the
// post-block pool cleanup DROP such a transaction: held back, it stayed
// pooled after the block that made it unverifiable and broke the next
// candidate. Pool admission would refuse it at this tip anyway. asOf is the
// registry's height (see pubkeys.BoundElsewhereAsOf); primaryPaused and
// secondaryPaused are the pause flags in force after block asOf.
func KeyRegistrationDead(tx Transaction, asOf int64, primaryPaused, secondaryPaused bool) error {
	if tx.IsRecoveryReveal() {
		return nil
	}
	pk := tx.TxData.Pubkey
	if len(pk.GetBytes()) == 0 {
		return nil
	}
	keyID, err := common.KeyID(pk.Scheme, pk.GetBytes())
	if err != nil {
		return nil
	}
	sender := tx.GetSenderAddress()
	// A failed registry read judges nothing: it is raised
	// (RaiseRegistryFault), and the producer filter and the post-block
	// cleanup, under blocks.GuardLocalFault, keep the transaction pooled.
	if bound, err := keyBoundElsewhere(keyID, sender, asOf); err != nil {
		RaiseRegistryFault(err)
		return nil
	} else if bound {
		return fmt.Errorf("key %s is bound to another identity", keyID.GetHex())
	}
	inForce, err := keyInForce(keyID, sender, asOf)
	if err != nil {
		RaiseRegistryFault(err)
		return nil
	}
	unopened, err := identityUnopened(sender, asOf)
	if err != nil {
		RaiseRegistryFault(err)
		return nil
	}
	if !tx.IsCommitmentRegistration() {
		if inForce {
			return fmt.Errorf("key %s is already registered to %s", keyID.GetHex(), sender.GetHex())
		}
	} else if !unopened {
		if tx.carriesPartnerWitness() {
			return fmt.Errorf("%s is opened: a registration carrying the partner's witness is no opening", sender.GetHex())
		}
		if !inForce {
			return fmt.Errorf("%s is opened and key %s is not registered to it: no opening, no commitment change",
				sender.GetHex(), keyID.GetHex())
		}
		if sigPrimary, ok := common.SignatureFlag(tx.GetSignature().GetBytes()); ok &&
			((sigPrimary && primaryPaused) || (!sigPrimary && secondaryPaused)) {
			return fmt.Errorf("a commitment change of %s is signed in a paused slot", sender.GetHex())
		}
		// Only the current key of its scheme signs a commitment change
		// (audit 2026-12-15): one enclosing a key a newer key replaced is
		// refused by every block check, so it leaves the pool - its sender
		// signs it again with the current key.
		current, cerr := pubkeys.LoadPubKeyOfSchemeAsOf(sender, pk.Scheme, asOf)
		if cerr != nil && !errors.Is(cerr, pubkeys.ErrKeyNotFound) {
			RaiseRegistryFault(cerr)
			return nil
		}
		if cerr == nil && current.Address.ByteValue != keyID.ByteValue {
			return fmt.Errorf("a commitment change of %s encloses key %s, which a newer %s key replaced",
				sender.GetHex(), keyID.GetHex(), pk.Scheme)
		}
	}
	if !inForce {
		held, herr := pubkeys.LoadAddressesAsOf(sender, asOf)
		if herr != nil && !errors.Is(herr, pubkeys.ErrKeyNotFound) {
			RaiseRegistryFault(herr)
			return nil
		}
		if herr == nil && len(held) >= common.MaxKeysPerIdentity {
			return fmt.Errorf("%s already holds the maximum %d keys", sender.GetHex(), common.MaxKeysPerIdentity)
		}
	}
	return nil
}

// keyInForceFor reports whether the key with id keyID is in force for
// identity as of asOf (its record names identity and no break voided it). A
// failed read is raised (RaiseRegistryFault): the answer decides whether a
// block registers the key (RegisteredKeyID).
func keyInForceFor(keyID, identity common.Address, asOf int64) bool {
	inForce, err := keyInForce(keyID, identity, asOf)
	RaiseRegistryFault(err)
	return err == nil && inForce
}

// keyInForce is keyInForceFor with a failed read of the key registry
// returned (ErrRegistryRead) instead of answered.
func keyInForce(keyID, identity common.Address, asOf int64) (bool, error) {
	stored, err := pubkeys.LoadPubKeyAsOf(keyID.GetBytes(), asOf)
	if errors.Is(err, pubkeys.ErrRegistryRead) {
		return false, err
	}
	return err == nil && bytes.Equal(stored.MainAddress.GetBytes(), identity.GetBytes()), nil
}

// vouchedRefusal says why a vouched registration of the key with id keyID
// may not join sender (nil when it may), as of asOf: the key is new to the
// identity, bound to no other identity (its record naming another, voided or
// not - a key belongs to the first identity that registers it), and its
// proof of possession holds. The voucher's signature is checked by Verify,
// against a registered key of a live scheme.
func (tx *Transaction) vouchedRefusal(sender, keyID common.Address, alreadyInForce bool, sigName, sigName2 string, asOf int64) error {
	if alreadyInForce {
		return fmt.Errorf("key %s is already registered to %s", keyID.GetHex(), sender.GetHex())
	}
	if bound, err := keyBoundElsewhere(keyID, sender, asOf); err != nil {
		RaiseRegistryFault(err)
		return err
	} else if bound {
		return fmt.Errorf("key %s is bound to another identity", keyID.GetHex())
	}
	pk := tx.TxData.Pubkey
	return keyPossessionRefusal(sender, keyID, pk.GetBytes(), pk.Primary, tx.TxData.OptData, sigName, sigName2)
}

// ErrKeyOutsideRegistration is what a wallet answers when a key would ride
// on a transaction that is no key registration (KEYS-09): the node refuses
// every such transaction.
var ErrKeyOutsideRegistration = fmt.Errorf("a public key travels only in a key registration: " +
	"send it alone (amount 0, no data, to your own address), then send the transaction without the key")

// PrepareKeyRegistration readies a wallet-built transaction that carries
// one of w's own keys, before it is hashed and signed in slot signPrimary
// (KEYS-09). A transaction carrying no key, an opening or a commitment
// change is left as it is. A pure registration (amount 0, no data, to the
// sender) signed by the key it carries - the committed spare - too. A pure
// registration signed in the other slot is the vouched kind: it becomes one,
// sent to common.KeyRegisterAddress with the key's proof of possession,
// signed here with w's key of the key's slot. Any other transaction carrying
// a key is refused with ErrKeyOutsideRegistration.
func PrepareKeyRegistration(tx *Transaction, w *wallet.Wallet, signPrimary bool) error {
	pk := tx.TxData.Pubkey
	if len(pk.GetBytes()) == 0 || tx.IsCommitmentRegistration() || tx.IsVouchedRegistration() {
		return nil
	}
	if !tx.isPureRegistration() {
		return ErrKeyOutsideRegistration
	}
	if pk.Primary == signPrimary {
		return nil
	}
	own := w.Account2.PublicKey
	if pk.Primary {
		own = w.Account1.PublicKey
	}
	if !bytes.Equal(own.GetBytes(), pk.GetBytes()) {
		return fmt.Errorf("the key to register is not this wallet's key of its slot")
	}
	keyID, err := common.KeyID(pk.Scheme, pk.GetBytes())
	if err != nil {
		return err
	}
	msg, err := common.KeyPossessionMessage(tx.GetSenderAddress(), keyID)
	if err != nil {
		return err
	}
	proof, err := w.Sign(msg, pk.Primary)
	if err != nil {
		return fmt.Errorf("cannot sign the key's proof of possession: %w", err)
	}
	tx.TxData.Recipient, tx.TxData.OptData = VouchedRegistration(pk, proof.GetBytes())
	return nil
}

// NamedKeyShapeRefusal is non-nil when the transaction encloses a key that no
// chain could accept, whatever its state (protocol 3G-1, final review I2):
// the key names a scheme outside the protocol roster (oqs.ProtocolSchemes),
// or its length is not that scheme's public-key length. Both facts are in the
// transaction's own bytes and the compiled roster, so a relay of such a
// transaction is charged (an intrinsic failure of gossip and of a sync
// body). A well-formed key of a roster scheme that is not in force as of the
// parent is refused by Verify too, but that is state - a replacement one side
// has not applied - and is not judged here.
func NamedKeyShapeRefusal(tx Transaction) error {
	pk := tx.TxData.Pubkey
	if len(pk.GetBytes()) == 0 {
		return nil
	}
	if !oqs.ProtocolSchemeAllowed(pk.Scheme) {
		return fmt.Errorf("the enclosed key names %q, which is no scheme of the protocol roster", pk.Scheme)
	}
	want, err := oqs.PubKeyLength(pk.Scheme)
	if err != nil {
		return fmt.Errorf("the enclosed key's scheme %q: %w", pk.Scheme, err)
	}
	if len(pk.GetBytes()) != want {
		return fmt.Errorf("the enclosed %d-byte key is no %s key (%d bytes)", len(pk.GetBytes()), pk.Scheme, want)
	}
	return nil
}
