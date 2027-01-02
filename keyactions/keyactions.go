// Package keyactions is what the front ends (website, web UI, Qt wallet)
// send to open an account or to add a key (stage 2B, design sections 2, 3
// and 8). A public key travels only in a key registration (KEYS-09); the
// front ends offer exactly two such actions, built here so their logic is
// one and tested outside any GUI:
//
//   - the account's OPENING: one registration to common.RecoveryCommitAddress
//     carrying whichever identity key belongs to a live scheme, its partner
//     id and - only from a live scheme of a wallet with a recovery phrase -
//     the recovery commitment C_0 (wallet.OpeningData). An identity that
//     already has a key but no commitments sends the same shape as a
//     commitment change, enclosing a key registered to it.
//   - "Register key": the wallet's key the chain does not hold yet - the
//     committed spare's own pure registration, signed by itself, when the key
//     is the committed spare in force (never voidable, valid at any time);
//     any other key VOUCHED for by the identity's registered key of the
//     other, live, slot (to common.KeyRegisterAddress with the key's proof of
//     possession, transactionsDefinition.PrepareKeyRegistration).
//   - "Set recovery commitment": for an opened identity with no recovery
//     commitment (opened from an escrow/multisig account, or by a paused
//     scheme's key, both of which carry the partner only) and a wallet with a
//     phrase, the commitment change that sets C, keeping the spare in force.
//
// Nothing here sends: Build returns the hashed, unsigned transaction; the
// front end signs it with Action.SignPrimary and submits it.
package keyactions

import (
	"bytes"
	"errors"
	"fmt"
	"github.com/qwid-org/qwid-node/crypto/oqs"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

// Kind names a key registration shape.
type Kind string

const (
	// Opening opens an unopened account (no key in force, no commitments).
	Opening Kind = "opening"
	// CommitmentChange sets the first commitments of an identity that has a
	// key but none; it encloses that registered key.
	CommitmentChange Kind = "commitment change"
	// Vouched registers a new key on the signature of a registered live key
	// of the other slot, with the new key's proof of possession.
	Vouched Kind = "vouched registration"
	// CommittedSpare is the committed spare's own pure registration.
	CommittedSpare Kind = "committed spare registration"
	// RecoveryCommitment sets the recovery commitment of an opened identity
	// that has none: a commitment change keeping its spare.
	RecoveryCommitment Kind = "recovery commitment"
)

// PolicyAccount reports whether the node's account record of sender
// (acctReply: an ACCT reply, or a DETS reply without its "AC" tag) has an
// escrow or multisig policy. An opening from such an account carries the
// partner only (transactionsDefinition openingRefusal). No record, or one of
// another address, has no policy.
func PolicyAccount(acctReply []byte, sender common.Address) (bool, error) {
	var acc account.Account
	if err := acc.ReadReply(acctReply); err != nil {
		return false, err
	}
	return acc.Address == sender.ByteValue && acc.PolicyInForce(), nil
}

// Action is one key registration, ready to be built.
type Action struct {
	Kind Kind
	// Key is the public key the transaction carries; it names the wallet's
	// identity.
	Key common.PubKey
	// SignPrimary is the slot whose key signs the transaction.
	SignPrimary  bool
	PartnerProof bool
	// Recipient is the transaction's recipient as sent: the commitment
	// address, the key-register address, or the sender itself.
	Recipient common.Address
	// OptData is the commitment data (partner/spare id [‖ C]); empty for a
	// pure registration, and filled with the proof of possession by Build for
	// a vouched one.
	OptData []byte
	// Note says, for the user, what the transaction does.
	Note string
	// GasPrice is the price Build signs at; 0 is DefaultGasPrice (COORD-04).
	GasPrice int64
}

// PUBARequest is the PUBA request line for w's identity that also asks the
// node which of w's two current keys are bound to another identity
// (wallet.RegisteredKeys.BoundElsewhere).
func PUBARequest(w *wallet.Wallet) []byte {
	return append([]byte("PUBA"), wallet.PUBAPayload(w.MainAddress, w.Account1.Address, w.Account2.Address)...)
}

// Unopened reports whether the node says the identity has no key in force
// and no commitments: its next key registration is its opening.
func Unopened(keys wallet.RegisteredKeys) bool {
	return len(keys.Keys) == 0 && !keys.AnyPrimary && !keys.AnySecondary && !keys.HasCommitments()
}

func slotName(primary bool) string {
	if primary {
		return "primary"
	}
	return "secondary"
}

func slotPaused(primary, primaryPaused, secondaryPaused bool) bool {
	if primary {
		return primaryPaused
	}
	return secondaryPaused
}

func walletAccount(w *wallet.Wallet, primary bool) wallet.Account {
	if primary {
		return w.Account1
	}
	return w.Account2
}

// ownKey is the wallet's current key of a slot, naming the wallet's identity.
func ownKey(w *wallet.Wallet, primary bool) common.PubKey {
	k := walletAccount(w, primary).PublicKey
	k.Primary = primary
	k.MainAddress = w.MainAddress
	return k
}

// recoveryCommitment is C_0 of a wallet with a phrase, nil without one; any
// other derivation failure (the ChainTag not known yet) is an error, so no
// opening of a phrase wallet goes out without it (stage 2A, GENESIS-02).
func recoveryCommitment(w *wallet.Wallet) ([]byte, error) {
	c, err := w.RecoveryCommitmentAddress(0)
	switch {
	case err == nil:
		return c.GetBytes(), nil
	case errors.Is(err, wallet.ErrNoRecoveryPhrase):
		return nil, nil
	}
	return nil, fmt.Errorf("cannot derive the recovery commitment: %w", err)
}

// AccountOpening is the registration that gives the identity its spare
// cover: the opening of an unopened account, or the commitment change of an
// identity with a key but no commitments. An identity with any commitment
// needs neither (error).
//
// The opening carries the identity key of the live slot (the second while the
// primary is paused), or the other identity key when the node reports that
// one bound to another identity (a squatted key: the owner opens with its
// other key). Its partner id is the other identity key. C_0 is attached only
// when the signing key's scheme is live, the wallet has recovery material and the
// account has no escrow or multisig policy (policy, from PolicyAccount): the
// node refuses an opening of a policy account carrying C - set it afterwards
// with SetRecoveryCommitment. An opening by a paused slot's key whose partner
// is no current key (of a retired scheme) is refused: it would leave the
// account frozen; the address reveal opens it.
func AccountOpening(w *wallet.Wallet, keys wallet.RegisteredKeys, policy, primaryPaused, secondaryPaused bool) (Action, error) {
	if keys.HasCommitments() {
		return Action{}, fmt.Errorf("this account already has a commitment; it needs no opening")
	}
	if !Unopened(keys) {
		return commitmentChange(w, keys, primaryPaused, secondaryPaused)
	}
	var lastErr error
	for _, preferSecondary := range []bool{primaryPaused, !primaryPaused} {
		key, partner, err := w.OpeningKey(preferSecondary)
		if err != nil {
			lastErr = err
			continue
		}
		if keys.KeyBoundElsewhere(key.Address.ByteValue) {
			lastErr = fmt.Errorf("the wallet's %s key %s is bound to another identity on chain", slotName(key.Primary), common.KeyIDText(key.Address.ByteValue))
			continue
		}
		// Opened with a paused slot's key whose partner is no key of a
		// current scheme, the account would hold only that key, and a spare
		// that can never register: frozen while the slot stays paused. The
		// partner is of a retired scheme, so the address reveal signed with
		// it opens the account (stage 2C task 1, I-2).
		if slotPaused(key.Primary, primaryPaused, secondaryPaused) &&
			partner.ByteValue != w.Account1.Address.ByteValue && partner.ByteValue != w.Account2.Address.ByteValue {
			lastErr = fmt.Errorf("your only key of a scheme in force behind %s, %s, is of the paused %s slot, and its partner %s "+
				"is of a retired scheme: an opening would leave the account holding only a paused key, unable to send anything. "+
				"Open it by an address reveal instead (cmd/recoverKey prepare|bind|reveal, or the web UI's Recovery tab)",
				w.MainAddress.Text(), common.KeyIDText(key.Address.ByteValue), slotName(key.Primary), common.KeyIDText(partner.ByteValue))
			continue
		}
		needsProof := slotPaused(key.Primary, primaryPaused, secondaryPaused)
		if needsProof && slotPaused(!key.Primary, primaryPaused, secondaryPaused) {
			lastErr = fmt.Errorf("the partner scheme is paused")
			continue
		}
		var rec []byte
		if !policy && !slotPaused(key.Primary, primaryPaused, secondaryPaused) {
			if rec, err = recoveryCommitment(w); err != nil {
				return Action{}, err
			}
		}
		recipient, opt := transactionsDefinition.CommitmentRegistration(partner, rec)
		note := "This registration opens your account with your " + slotName(key.Primary) + " key (" +
			common.KeyIDText(key.Address.ByteValue) + "); it names your other key's address (" + common.KeyIDText(partner.ByteValue) +
			") as the spare without publishing that key"
		if rec != nil {
			note += ", and attaches your recovery commitment"
		} else if policy && w.HasRecoveryMaterial() {
			note += "; an escrow or multisig account opens without its recovery commitment - set it afterwards with \"Set recovery commitment\""
		}
		return Action{Kind: Opening, PartnerProof: needsProof, Key: key, SignPrimary: key.Primary, Recipient: recipient, OptData: opt,
			Note: note + ". Fee only."}, nil
	}
	return Action{}, fmt.Errorf("no key of this wallet can open its account: %v", lastErr)
}

// commitmentChange: an identity with a key in force but no commitments sends
// the opening's shape as a commitment change. Its enclosed key must be one
// registered to it, of a live scheme (a paused scheme sets no commitment);
// the spare is the wallet's key of the other slot.
func commitmentChange(w *wallet.Wallet, keys wallet.RegisteredKeys, primaryPaused, secondaryPaused bool) (Action, error) {
	for _, primary := range []bool{true, false} {
		if slotPaused(primary, primaryPaused, secondaryPaused) {
			continue
		}
		acc := walletAccount(w, primary)
		if len(acc.PublicKey.GetBytes()) == 0 || !keys.HasKey(acc.Address.ByteValue, primary) {
			continue
		}
		spare := walletAccount(w, !primary).Address
		var zero [common.AddressLength]byte
		if spare.ByteValue == zero {
			return Action{}, fmt.Errorf("the wallet has no %s key to name as its spare", slotName(!primary))
		}
		rec, err := recoveryCommitment(w)
		if err != nil {
			return Action{}, err
		}
		recipient, opt := transactionsDefinition.CommitmentRegistration(spare, rec)
		return Action{Kind: CommitmentChange, Key: ownKey(w, primary), SignPrimary: primary, Recipient: recipient,
			OptData: opt, Note: "Your account has a registered key but no spare: this commits to your " +
				slotName(!primary) + " key's address (" + common.KeyIDText(spare.ByteValue) + ") as the spare, without publishing it. Fee only."}, nil
	}
	return Action{}, fmt.Errorf("none of this wallet's keys registered on chain belongs to a live signature scheme, " +
		"which alone may set a spare commitment; wait until its scheme is un-paused")
}

// RegisterKey is the one action that adds a key. An unopened account is
// opened (the opening registers its key). Otherwise it registers the wallet's
// key the chain does not hold for the identity yet - after a voted scheme
// change, or the second identity key so it can sign:
//
//   - when the key is the committed spare (SpareCommit in force), always its
//     own pure registration signed by itself: never voidable and valid
//     whatever is paused, where a vouched registration of it would be
//     voidable by a break of the voucher's scheme;
//   - otherwise vouched for by the identity's newest registered key of the
//     other slot, when that is the wallet's key and its scheme is live;
//   - otherwise an error saying why no registration can work now.
func RegisterKey(w *wallet.Wallet, keys wallet.RegisteredKeys, policy, primaryPaused, secondaryPaused bool) (Action, error) {
	if Unopened(keys) {
		return AccountOpening(w, keys, policy, primaryPaused, secondaryPaused)
	}
	var reasons []string
	candidates := 0
	for _, primary := range []bool{true, false} {
		acc := walletAccount(w, primary)
		if len(acc.PublicKey.GetBytes()) == 0 || keys.HasKey(acc.Address.ByteValue, primary) {
			continue
		}
		candidates++
		if keys.KeyBoundElsewhere(acc.Address.ByteValue) {
			reasons = append(reasons, fmt.Sprintf("your %s key %s is bound to another identity on chain; generate another key of that scheme",
				slotName(primary), common.KeyIDText(acc.Address.ByteValue)))
			continue
		}
		voucher := walletAccount(w, !primary)
		newest, ok := keys.NewestKey(!primary)
		voucherLive := ok && newest == voucher.Address.ByteValue && !slotPaused(!primary, primaryPaused, secondaryPaused)
		var zero [common.AddressLength]byte
		committed := keys.SpareCommit.ByteValue != zero && keys.SpareCommit.ByteValue == acc.Address.ByteValue
		key := ownKey(w, primary)
		switch {
		case committed:
			return Action{Kind: CommittedSpare, Key: key, SignPrimary: primary, Recipient: w.MainAddress,
				Note: "Registers your committed spare key (" + common.KeyIDText(acc.Address.ByteValue) + "), signed by itself: your account " +
					"committed to its address, so no other key has to vouch for it and no scheme break can void it. " +
					"Sent to your own address, amount 0. Fee only."}, nil
		case policy && holdsScheme(keys, key.Scheme):
			reasons = append(reasons, fmt.Sprintf("your account is an escrow or multisig account and already holds another %s key, which the network does not let it replace; "+
				"use the recovery phrase, or move the coins to a new account", slotName(primary)))
		case voucherLive:
			return Action{Kind: Vouched, Key: key, SignPrimary: !primary, Recipient: common.KeyRegisterAddress,
				Note: "Registers your " + slotName(primary) + " key (" + common.KeyIDText(acc.Address.ByteValue) + "), vouched for by your registered " +
					slotName(!primary) + " key, with the new key's proof of possession; sent to the key-register address " +
					common.KeyRegisterAddress.Text() + ". Fee only."}, nil
		case !ok || newest != voucher.Address.ByteValue:
			reasons = append(reasons, fmt.Sprintf("your %s key needs your registered %s key to vouch for it, and this wallet's %s key is not the one registered on chain",
				slotName(primary), slotName(!primary), slotName(!primary)))
		default:
			reasons = append(reasons, fmt.Sprintf("your %s key needs your %s key to vouch for it, and that scheme is paused - a paused scheme vouches for no key; wait until it is un-paused",
				slotName(primary), slotName(!primary)))
		}
	}
	if candidates == 0 {
		return Action{}, fmt.Errorf("both keys of this wallet are registered on chain; there is no key to register")
	}
	return Action{}, fmt.Errorf("no key registration can work now: %s", joinReasons(reasons))
}

// holdsScheme reports whether a key in force of the account is of scheme.
func holdsScheme(keys wallet.RegisteredKeys, scheme string) bool {
	for _, k := range keys.Keys {
		if scheme != "" && k.Scheme == scheme {
			return true
		}
	}
	return false
}

// NeedsRecoveryCommitment reports whether "Set recovery commitment" applies:
// the identity is open, has neither a recovery commitment in force nor one
// pending, and the wallet has a phrase to derive one from.
func NeedsRecoveryCommitment(w *wallet.Wallet, keys wallet.RegisteredKeys) bool {
	var zero [common.AddressLength]byte
	return !Unopened(keys) && w.HasRecoveryMaterial() &&
		keys.RecoveryCommit.ByteValue == zero && keys.RecoveryPending.ByteValue == zero
}

// SetRecoveryCommitment is the commitment change that gives an opened
// identity its recovery commitment C_0 (an opening from an escrow or multisig
// account, or by a paused scheme's key, carried the partner only). It keeps
// the spare: the one pending, else the one in force, else the wallet's key of
// the other slot. It encloses a key registered to the identity, of a live
// scheme (a paused scheme sets no commitment), which signs it. From a policy
// account it is held like a transfer, and Build charges the hold.
func SetRecoveryCommitment(w *wallet.Wallet, keys wallet.RegisteredKeys, primaryPaused, secondaryPaused bool) (Action, error) {
	if Unopened(keys) {
		return Action{}, fmt.Errorf("the account is not open yet: open it with \"Register key\" first")
	}
	if !w.HasRecoveryMaterial() {
		return Action{}, fmt.Errorf("this wallet has no recovery phrase or file recovery root")
	}
	if !NeedsRecoveryCommitment(w, keys) {
		return Action{}, fmt.Errorf("this account already has a recovery commitment (in force or maturing)")
	}
	rec, err := recoveryCommitment(w)
	if err != nil {
		return Action{}, err
	}
	var zero [common.AddressLength]byte
	for _, primary := range []bool{true, false} {
		if slotPaused(primary, primaryPaused, secondaryPaused) {
			continue
		}
		acc := walletAccount(w, primary)
		if len(acc.PublicKey.GetBytes()) == 0 || !keys.HasKey(acc.Address.ByteValue, primary) {
			continue
		}
		// The spare in force first: a pending one may have been set by a
		// signature that is not the owner's, and naming it here would
		// re-affirm it under the owner's own (final fix wave C5).
		spare := keys.SpareCommit
		if spare.ByteValue == zero {
			spare = keys.SparePending
		}
		if spare.ByteValue == zero {
			spare = walletAccount(w, !primary).Address
		}
		if spare.ByteValue == zero {
			return Action{}, fmt.Errorf("the wallet has no %s key to name as its spare", slotName(!primary))
		}
		recipient, opt := transactionsDefinition.CommitmentRegistration(spare, rec)
		return Action{Kind: RecoveryCommitment, Key: ownKey(w, primary), SignPrimary: primary, Recipient: recipient,
			OptData: opt, Note: "Sets your recovery commitment (derived from your recovery phrase), keeping " + common.KeyIDText(spare.ByteValue) +
				" as your spare. It matures like any commitment change; from an escrow or multisig account it waits for " +
				"the delay or the approvals first, and pays the hold."}, nil
	}
	return Action{}, fmt.Errorf("none of this wallet's keys registered on chain belongs to a live signature scheme, " +
		"which alone may set a commitment; wait until its scheme is un-paused")
}

func joinReasons(r []string) string {
	var b bytes.Buffer
	for i, s := range r {
		if i > 0 {
			b.WriteString("; ")
		}
		b.WriteString(s)
	}
	return b.String()
}

// Build assembles the action's transaction from w's identity at height:
// a vouched registration gets its proof of possession (signed here with the
// new key), the declared gas is the estimate and, from an escrow or multisig
// account, the fee covers the hold (acctReply: the node's account record of
// the sender; keys: its PUBA answer, which tells an opening - never held -
// from a commitment change). The transaction is hashed, not signed: the
// front end signs it in slot a.SignPrimary.
func Build(w *wallet.Wallet, a Action, keys wallet.RegisteredKeys, height int64, acctReply []byte) (transactionsDefinition.Transaction, error) {
	recipient, opt := a.Recipient, a.OptData
	if a.Kind == Vouched {
		// PrepareKeyRegistration turns a pure registration signed in the
		// other slot into the vouched one, proof of possession included.
		recipient, opt = w.MainAddress, nil
	}
	tx := transactionsDefinition.Transaction{
		TxData: transactionsDefinition.TxData{
			Recipient:                  recipient,
			OptData:                    append([]byte{}, opt...),
			Pubkey:                     a.Key,
			DelegatedAccountForLocking: common.GetDelegatedAccountAddress(1),
		},
		TxParam: transactionsDefinition.TxParam{
			ChainID:     common.GetChainID(),
			Sender:      w.MainAddress,
			SendingTime: common.GetCurrentTimeStampInSecond(),
			Nonce:       common.RandomNonce(),
		},
		GasPrice: priceOrDefault(a.GasPrice),
	}
	if err := transactionsDefinition.PrepareKeyRegistration(&tx, w, a.SignPrimary); err != nil {
		return transactionsDefinition.Transaction{}, err
	}
	if !tx.IsKeyRegistration() {
		return transactionsDefinition.Transaction{}, fmt.Errorf("internal error: the %s is not a key registration", a.Kind)
	}
	var partnerKey common.PubKey
	if a.PartnerProof {
		partnerKey = w.Account1.PublicKey
		scheme := w.SigName
		if a.SignPrimary {
			partnerKey = w.Account2.PublicKey
			scheme = w.SigName2
		}
		if !bytes.Equal(opt, partnerKey.Address.GetBytes()) {
			return transactionsDefinition.Transaction{}, fmt.Errorf("live key does not match opening partner")
		}
		n, err := oqs.SignatureLengthOf(scheme)
		if err != nil {
			return transactionsDefinition.Transaction{}, err
		}
		tx.TxData.OptData = transactionsDefinition.OpeningPartnerData(opt, partnerKey.GetBytes(), make([]byte, n+1))
	}
	tx.GasUsage = tx.GasUsageEstimate()
	tx.Height = height
	if err := transactionsDefinition.ApplyHoldFeeFromAccountAndKeys(&tx, acctReply, keys); err != nil {
		return transactionsDefinition.Transaction{}, err
	}
	if a.PartnerProof {
		msg, err := transactionsDefinition.OpeningPartnerMessage(tx)
		if err != nil {
			return transactionsDefinition.Transaction{}, err
		}
		sig, err := w.Sign(msg, !a.SignPrimary)
		if err != nil {
			return transactionsDefinition.Transaction{}, err
		}
		tx.TxData.OptData = transactionsDefinition.OpeningPartnerData(opt, partnerKey.GetBytes(), sig.GetBytes())
	}
	if err := tx.CalcHashAndSet(); err != nil {
		return transactionsDefinition.Transaction{}, fmt.Errorf("failed to calculate hash: %w", err)
	}
	return tx, nil
}
