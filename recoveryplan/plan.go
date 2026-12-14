// Package recoveryplan works out a key recovery - by recovery commitment, or
// by opening an account that never registered a key - from a wallet and the
// node's answer about its identity. Shared by cmd/recoverKey and the web UI so
// the rules exist once (CLAUDE.md "Recovery commitment").
package recoveryplan

import (
	"errors"
	"fmt"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

// maxRecoveryIndex bounds the search for the secret behind a commitment.
const maxRecoveryIndex = 1000

// errNothingToRecover: the account still has a registered key of the live
// scheme, so it signs as it is.
var errNothingToRecover = fmt.Errorf("nothing to recover: your registered key of the live signature scheme still works")

// Plan is everything both recovery phases need: which slot the new key
// joins, the new key, the secret that opens the bind and the commitments the
// account ends with - for either mode.
type Plan struct {
	SlotPrimary bool
	NewKey      common.PubKey
	Secret      []byte // S (commitment mode) or the old public key (address mode)
	Next        common.Address
	BindData    []byte   // OptData of the bind transaction
	BindKey     [32]byte // where the bind is stored on chain

	// Commit is the commitment in force that the reveal opens: its bind counts
	// only inside the window of the commitment's bind epoch (KEYS-12). Zero
	// for an address opening, whose bind has no window (BindState.Verdict).
	Commit common.Address

	// Address opening: the account never registered a key, so one of the two
	// keys its address is the identity of - of a scheme the chain retired -
	// opens it, naming the other key's id as its partner.
	AddressMode bool
	Spare       common.Address
	Partner     common.Address
	OldScheme   string
	OldPub      []byte
	OldSig      []byte
}

// planRecovery works out everything both phases need, from the phrase and the
// node's PUBA answer only: which slot lacks a key of the current scheme, the
// wallet's key for it, the secret opening the effective commitment, and the
// commitment that replaces it.
// Make plans a recovery for wallet w from the node's PUBA answer: address
// opening for an account with no key and no commitments, otherwise recovery
// through its recovery commitment. defaultSchemes are the built-in schemes,
// where an old address key may come from.
func Make(w *wallet.Wallet, keys wallet.RegisteredKeys, primaryPaused bool, defaultSchemes []string) (Plan, error) {
	var r Plan
	if len(keys.Keys) >= common.MaxKeysPerIdentity {
		return r, transactionsDefinition.ErrRevealKeyLimit
	}
	if !keys.AnyPrimary && !keys.AnySecondary && !keys.HasCommitments() {
		return planAddressOpening(w, keys, primaryPaused, defaultSchemes)
	}
	// A registered key of the live scheme still signs: nothing to recover. A
	// missing spare is no reason - it stays unpublished on purpose, behind its
	// committed address, until the live key's scheme fails.
	if (keys.HasPrimary && !primaryPaused) || (keys.HasSecondary && primaryPaused) {
		return r, errNothingToRecover
	}
	r.SlotPrimary = !primaryPaused
	if r.SlotPrimary {
		r.NewKey = w.Account1.PublicKey
	} else {
		r.NewKey = w.Account2.PublicKey
	}
	if len(r.NewKey.GetBytes()) == 0 {
		return r, fmt.Errorf("the wallet has no key for the slot to recover; load it with the current schemes")
	}
	if err := refuseKeyBoundElsewhere(keys, r.NewKey.Address, w.MainAddress); err != nil {
		return r, err
	}
	var zero common.Address
	if keys.RecoveryCommit == zero && keys.RecoveryPending != zero {
		return r, ErrCommitmentPending
	}
	if keys.RecoveryCommit == zero {
		return r, fmt.Errorf("the identity has no effective recovery commitment")
	}
	n, err := w.FindRecoveryIndex(keys.RecoveryCommit, maxRecoveryIndex)
	if err != nil {
		return r, err
	}
	if r.Secret, err = w.RecoverySecret(n); err != nil {
		return r, err
	}
	if r.Next, err = w.RecoveryCommitmentAddress(n + 1); err != nil {
		return r, err
	}
	r.NewKey.MainAddress = w.MainAddress
	tag, err := common.RecoveryTag(r.Secret)
	if err != nil {
		return r, err
	}
	payload, err := common.RecoveryPayload(w.MainAddress, r.NewKey.Address, r.Next, r.Secret)
	if err != nil {
		return r, err
	}
	r.BindData = transactionsDefinition.BuildRecoveryBindOptData(w.MainAddress, tag, payload)
	r.BindKey = common.RecoveryBindKey(w.MainAddress, tag, payload)
	r.Commit = keys.RecoveryCommit
	return r, nil
}

// ErrCommitmentPending: the identity's recovery commitment is still maturing.
// A bind made now starts no epoch and its reveal cannot apply (KEYS-12).
var ErrCommitmentPending = errors.New("your recovery commitment is still maturing: recovery is possible once it is in force")

// planAddressOpening opens an account that never registered a key and whose
// address commits to two keys of schemes the chain retired: the new key is
// the wallet's key of the LIVE scheme, the spare commitment points at its
// other key, the recovery commitment is C_0, and one of the identity keys
// behind the address signs all of it, naming the other as its partner (stage
// 2B design section 6). Consensus refuses the reveal only when the key that
// SIGNS it is of a scheme in force (final review C1): an address with one key
// of a retired scheme and one in force opens by a reveal signed with the
// retired one (stage 2C task 1, I-2); one whose keys are both in force opens
// with an opening registration instead. A wallet without identity keys - its
// address the hash of one key, from before stage 2B - cannot make an opening
// consensus accepts.
func planAddressOpening(w *wallet.Wallet, keys wallet.RegisteredKeys, primaryPaused bool, defaultSchemes []string) (Plan, error) {
	r := Plan{AddressMode: true, SlotPrimary: !primaryPaused}
	var zero common.Address
	if w.IdentityKeys[0].ByteValue == zero.ByteValue || w.IdentityKeys[1].ByteValue == zero.ByteValue {
		return r, fmt.Errorf("this wallet has no identity keys, so its address %s cannot be opened by an address reveal; "+
			"reload it with this version so its address is derived from its two keys", w.MainAddress.Text())
	}
	if err := refuseInForceAddressKey(w, keys); err != nil {
		return r, err
	}
	if r.SlotPrimary {
		r.NewKey, r.Spare = w.Account1.PublicKey, w.Account2.Address
	} else {
		r.NewKey, r.Spare = w.Account2.PublicKey, w.Account1.Address
	}
	if len(r.NewKey.GetBytes()) == 0 {
		return r, fmt.Errorf("the wallet has no key of the live scheme; load it with the current schemes")
	}
	if err := refuseKeyBoundElsewhere(keys, r.NewKey.Address, w.MainAddress); err != nil {
		return r, err
	}
	r.NewKey.MainAddress = w.MainAddress
	// Only a wallet without a phrase opens without C_0; any other failure
	// (the ChainTag unset above all) stops the plan (stage 2A, GENESIS-02).
	if c, err := w.RecoveryCommitmentAddress(0); err == nil {
		r.Next = c
	} else if !errors.Is(err, wallet.ErrNoRecoveryPhrase) {
		return r, fmt.Errorf("cannot derive the recovery commitment: %w", err)
	}
	msg, err := common.AddressOpenMessage(w.MainAddress, r.NewKey.Address, r.Next, r.Spare)
	if err != nil {
		return r, err
	}
	schemes := append(append([]string{}, defaultSchemes...), w.SigName, w.SigName2)
	if r.OldScheme, r.OldPub, r.OldSig, err = w.SignWithAddressKey(msg, schemes, primaryPaused); err != nil {
		return r, err
	}
	// Consensus opens by address reveal only with a key of a scheme the chain
	// retired (final review C1); the wallet's own schemes are the ones in force.
	if r.OldScheme == w.SigName || r.OldScheme == w.SigName2 {
		return r, fmt.Errorf("the key that would open %s is of the %s scheme, which is in force: %s",
			w.MainAddress.Text(), r.OldScheme, openWithRegistration)
	}
	oldID, err := common.KeyID(r.OldScheme, r.OldPub)
	if err != nil {
		return r, err
	}
	if keys.KeyBoundElsewhere(oldID.ByteValue) {
		return r, fmt.Errorf("the old key %s behind your address is bound to another identity on chain: "+
			"consensus refuses an address reveal with it, and nothing was planned", common.KeyIDText(oldID.ByteValue))
	}
	switch oldID.ByteValue {
	case w.IdentityKeys[0].ByteValue:
		r.Partner = w.IdentityKeys[1]
	case w.IdentityKeys[1].ByteValue:
		r.Partner = w.IdentityKeys[0]
	default:
		return r, fmt.Errorf("the key that signed the opening is neither of the wallet's identity keys")
	}
	if !common.ProvesIdentity(w.MainAddress, oldID, r.Partner) {
		return r, fmt.Errorf("the wallet's identity keys do not make its address %s", w.MainAddress.Text())
	}
	tag, err := common.RecoveryTag(r.OldPub)
	if err != nil {
		return r, err
	}
	payload, err := common.AddressOpenPayload(w.MainAddress, r.NewKey.Address, r.Next, r.Spare, r.OldPub)
	if err != nil {
		return r, err
	}
	r.BindData = transactionsDefinition.BuildRecoveryBindOptData(w.MainAddress, tag, payload)
	r.BindKey = common.RecoveryBindKey(w.MainAddress, tag, payload)
	return r, nil
}

// openWithRegistration tells the user how an account with a key of a scheme
// in force is opened instead of by an address reveal.
const openWithRegistration = "such an account is opened by an opening registration " +
	"(\"Register key\" in the web UI or the Qt wallet; a website account opens itself on its first send), " +
	"never by an address reveal - nothing was planned"

// refuseInForceAddressKey stops an address opening for an account whose
// address commits to two of the wallet's current keys - keys of the schemes
// in force: every reveal it could sign is one consensus refuses (final review
// C1), and the opening registration, which is pause-exempt, opens the
// account. If one of them is bound to another identity, the account opens
// with its other key. An address with a key of a retired scheme is not
// refused here: that key signs the reveal (SignWithAddressKey prefers it).
func refuseInForceAddressKey(w *wallet.Wallet, keys wallet.RegisteredKeys) error {
	var inForce []common.Address
	for _, a := range []common.Address{w.Account1.Address, w.Account2.Address} {
		if a.ByteValue == w.IdentityKeys[0].ByteValue || a.ByteValue == w.IdentityKeys[1].ByteValue {
			inForce = append(inForce, a)
		}
	}
	if len(inForce) < 2 {
		return nil
	}
	var free, bound []common.Address
	for _, a := range inForce {
		if keys.KeyBoundElsewhere(a.ByteValue) {
			bound = append(bound, a)
		} else {
			free = append(free, a)
		}
	}
	switch {
	case len(free) == 0:
		return fmt.Errorf("the key(s) of a scheme in force behind %s are bound to another identity on chain, so it can be "+
			"opened neither by an opening registration with them nor by an address reveal; nothing was planned", w.MainAddress.Text())
	case len(bound) > 0:
		return fmt.Errorf("your key %s is bound to another identity on chain: open %s with an opening registration "+
			"by your other key %s (\"Register key\" in the web UI or the Qt wallet) - an address reveal would be refused; "+
			"nothing was planned", common.KeyIDText(bound[0].ByteValue), w.MainAddress.Text(), common.KeyIDText(free[0].ByteValue))
	}
	return fmt.Errorf("%s commits to your key %s of a scheme in force: %s", w.MainAddress.Text(), common.KeyIDText(free[0].ByteValue), openWithRegistration)
}

// refuseKeyBoundElsewhere stops a plan whose new key the node says is bound
// to another identity (stage 2B, KEYS-01): consensus never registers it for
// this one, so the reveal could never apply - and it would publish the
// recovery secret (or the old address key) for nothing. Ask PUBA with the
// wallet's key ids (wallet.PUBAPayload) so the node can say.
func refuseKeyBoundElsewhere(keys wallet.RegisteredKeys, newKey, identity common.Address) error {
	if keys.KeyBoundElsewhere(newKey.ByteValue) {
		return fmt.Errorf("the wallet's key %s for the slot to recover is bound to another identity on chain: "+
			"no reveal can register it for %s, and one would publish your recovery secret for nothing; nothing was planned",
			common.KeyIDText(newKey.ByteValue), identity.Text())
	}
	return nil
}

// RevealOptData is the OptData of the reveal transaction for this plan.
func (p Plan) RevealOptData() []byte {
	if p.AddressMode {
		return transactionsDefinition.BuildAddressRevealOptData(transactionsDefinition.AddressReveal{
			Next: p.Next, Spare: p.Spare, Partner: p.Partner, OldScheme: p.OldScheme, OldPub: p.OldPub, OldSig: p.OldSig,
		})
	}
	return transactionsDefinition.BuildRecoveryRevealOptData(p.Secret, p.Next)
}
