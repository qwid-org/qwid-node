package transactionsDefinition

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/wallet"
)

// IsCommitmentRegistration: a key registration sent to
// common.RecoveryCommitAddress sets the identity's commitments (CLAUDE.md
// "Recovery commitment"). OptData is the ADDRESS of the spare key (20 bytes) -
// its public key stays unpublished until needed - optionally followed by the
// recovery commitment C = H160(S) (20 bytes).
//
// The reserved recipient is an explicit marker (P-05). The registration used
// to be recognised by its shape - a key, no amount, a Recipient other than the
// sender - with the Recipient as the spare's address, so any zero-amount
// transaction that carried a key committed the sender to whatever address it
// was sent to.
func (tx *Transaction) IsCommitmentRegistration() bool {
	if !bytes.Equal(tx.TxData.Recipient.GetBytes(), common.RecoveryCommitAddress.GetBytes()) {
		return false
	}
	return tx.verifyCommitmentShape() == nil
}

// carriesPartnerWitness says whether tx is a commitment registration carrying
// the partner's witness after P and C: valid only as an opening (Verify), so
// dead once its identity is opened (KeyRegistrationDead, R4-KEYS-02).
func (tx *Transaction) carriesPartnerWitness() bool {
	return tx.IsCommitmentRegistration() && len(tx.TxData.OptData) > 2*common.AddressLength
}

// verifyCommitmentShape: a transaction to the commitment address is a
// commitment registration and nothing else.
func (tx *Transaction) verifyCommitmentShape() error {
	if len(tx.TxData.Pubkey.GetBytes()) == 0 || !noPolicyFields(tx) {
		return fmt.Errorf("a commitment registration must carry a key and nothing but its commitments")
	}
	opt := tx.TxData.OptData
	if len(opt) != common.AddressLength && len(opt) != 2*common.AddressLength {
		if len(opt) <= 2*common.AddressLength {
			return fmt.Errorf("invalid commitment data length")
		}
		pub, sig, err := common.BytesWithLenToBytes(opt[common.AddressLength:])
		if err != nil || len(pub) == 0 || len(sig) < 2 {
			return fmt.Errorf("malformed opening partner proof")
		}
	}
	if bytes.Equal(opt[:common.AddressLength], make([]byte, common.AddressLength)) {
		return fmt.Errorf("a commitment registration names no spare key address")
	}
	return nil
}

// CommitmentRegistration returns the Recipient and OptData of a registration
// that commits to the spare key's address and, if given (20 bytes), the
// recovery commitment.
func CommitmentRegistration(spare common.Address, recovery []byte) (common.Address, []byte) {
	opt := append([]byte{}, spare.GetBytes()...)
	if len(recovery) == common.AddressLength {
		opt = append(opt, recovery...)
	}
	return common.RecoveryCommitAddress, opt
}

// IdentityUnopened reports whether identity has no key in force and no
// commitments as of asOf: its next commitment registration is its OPENING
// (stage 2B design section 2). Account state is read as it stands, as for the
// spare rule: the parent's at the block check, the tip's at pool admission.
// A failed read of the key registry is raised (RaiseRegistryFault): the
// answer decides whether a key is voidable and a transaction held.
func IdentityUnopened(identity common.Address, asOf int64) bool {
	unopened, err := identityUnopened(identity, asOf)
	RaiseRegistryFault(err)
	return err == nil && unopened
}

// identityUnopened is IdentityUnopened with a failed read of the key registry
// returned (ErrRegistryRead) instead of answered.
func identityUnopened(identity common.Address, asOf int64) (bool, error) {
	_, err := pubkeys.LoadAddressesAsOf(identity, asOf)
	if err == nil {
		return false, nil
	}
	if !errors.Is(err, pubkeys.ErrKeyNotFound) {
		return false, err
	}
	acc := account.GetAccount(identity.ByteValue, recoveryHeight(asOf))
	return !acc.HasCommitments(), nil
}

// OpensAccount reports whether tx is the opening registration of its sender
// as of asOf. An opening is never held in the escrow or multisig pool and pays
// no hold fee: its spare must be in force at once (design section 2).
func OpensAccount(tx Transaction, asOf int64) bool {
	return tx.IsCommitmentRegistration() && IdentityUnopened(tx.GetSenderAddress(), asOf)
}

// keyBoundElsewhere is pubkeys.BoundElsewhereAsOf; a variable so the pure
// checks of openingRefusal can be tested without a key registry.
var keyBoundElsewhere = pubkeys.BoundElsewhereAsOf

// openingRefusal says why an opening registration does not open sender (nil
// when it does): the enclosed key, with the partner id its OptData names, must
// make the sender's address (common.ProvesIdentity) and sign the opening
// itself; from an account with an escrow or multisig policy the opening
// carries the partner only - its recovery commitment would otherwise apply
// outside the policy, so it is set afterwards by a commitment change, held as
// usual. A key of a paused scheme opens with the partner only; a key bound to
// another identity never opens.
func (tx *Transaction) openingRefusal(sender, keyID common.Address, sigPrimary, keyPrimary, signerPaused bool, asOf int64) error {
	if sigPrimary != keyPrimary {
		return fmt.Errorf("an opening must be signed by the key it registers")
	}
	opt := tx.TxData.OptData
	if signerPaused {
		return fmt.Errorf("a paused key cannot open an identity; use the live identity key or a verifiable address reveal")
	}
	var partner common.Address
	if err := partner.Init(opt[:common.AddressLength]); err != nil {
		return err
	}
	if !common.ProvesIdentity(sender, keyID, partner) {
		return fmt.Errorf("key %s with partner %s does not make the address %s", keyID.GetHex(), partner.GetHex(), sender.GetHex())
	}
	// An opening never takes a key bound to another identity (design
	// sections 2 and 4): its pause flags are off, so a forger of a paused
	// scheme could take keys of that scheme with it.
	if bound, err := keyBoundElsewhere(keyID, sender, asOf); err != nil {
		RaiseRegistryFault(err)
		return err
	} else if bound {
		return fmt.Errorf("key %s is bound to another identity", keyID.GetHex())
	}
	if account.GetAccount(sender.ByteValue, recoveryHeight(asOf)).PolicyInForce() && len(opt) == 2*common.AddressLength {
		return fmt.Errorf("an opening of an escrow or multisig account carries its partner only (%d bytes, got %d); "+
			"set the recovery commitment afterwards with a commitment change", common.AddressLength, len(opt))
	}
	return nil
}

// CommitmentOptData is the OptData of a commitment registration, nil for any
// other transaction (wallet.SendRefusal tells an opening by it).
func (tx *Transaction) CommitmentOptData() []byte {
	if !tx.IsCommitmentRegistration() {
		return nil
	}
	if tx.TxData.OptData == nil {
		return []byte{}
	}
	return tx.TxData.OptData
}

// CommitmentValues are what a commitment registration commits to: the spare
// key's address, and the recovery commitment (zero when absent, meaning
// "leave it as it is").
func (tx *Transaction) CommitmentValues() (spare, recovery [common.AddressLength]byte) {
	opt := tx.TxData.OptData
	if len(opt) >= common.AddressLength {
		copy(spare[:], opt[:common.AddressLength])
	}
	if len(opt) == 2*common.AddressLength {
		copy(recovery[:], opt[common.AddressLength:])
	}
	return spare, recovery
}

func (tx *Transaction) IsRecoveryBind() bool {
	return bytes.Equal(tx.TxData.Recipient.GetBytes(), common.RecoveryBindAddress.GetBytes())
}

func (tx *Transaction) IsRecoveryReveal() bool {
	return bytes.Equal(tx.TxData.Recipient.GetBytes(), common.RecoveryRevealAddress.GetBytes())
}

func BuildRecoveryBindOptData(identity common.Address, tag, payload [32]byte) []byte {
	b := append([]byte{}, identity.GetBytes()...)
	b = append(b, tag[:]...)
	return append(b, payload[:]...)
}

func ParseRecoveryBind(opt []byte) (identity common.Address, tag, payload [32]byte, err error) {
	if len(opt) != common.RecoveryBindOptDataLength {
		return identity, tag, payload, fmt.Errorf("recovery bind data must be %d bytes, got %d", common.RecoveryBindOptDataLength, len(opt))
	}
	if err = identity.Init(opt[:common.AddressLength]); err != nil {
		return
	}
	copy(tag[:], opt[common.AddressLength:common.AddressLength+32])
	copy(payload[:], opt[common.AddressLength+32:])
	return
}

func BuildRecoveryRevealOptData(secret []byte, next common.Address) []byte {
	return append(append([]byte{}, secret...), next.GetBytes()...)
}

func ParseRecoveryReveal(opt []byte) (secret []byte, next common.Address, err error) {
	if len(opt) != common.RecoveryRevealOptDataLength {
		return nil, next, fmt.Errorf("recovery reveal data must be %d bytes, got %d", common.RecoveryRevealOptDataLength, len(opt))
	}
	secret = append([]byte{}, opt[:common.RecoverySecretLength]...)
	err = next.Init(opt[common.RecoverySecretLength:])
	return
}

func noPolicyFields(tx *Transaction) bool {
	d := tx.TxData
	return d.Amount == 0 && d.LockedAmount == 0 && d.EscrowTransactionsDelay == 0 &&
		d.MultiSignNumber == 0 && len(d.MultiSignAddresses) == 0 &&
		bytes.Equal(tx.TxParam.MultiSignTx.GetBytes(), make([]byte, common.HashLength))
}

// verifyRecoveryBindShape: a bind records (identity, tag, payload) and does
// nothing else. It is signed normally by whoever pays for it.
func (tx *Transaction) verifyRecoveryBindShape() error {
	if !noPolicyFields(tx) || len(tx.TxData.Pubkey.GetBytes()) != 0 {
		return fmt.Errorf("recovery bind must carry nothing but its data")
	}
	identity, _, _, err := ParseRecoveryBind(tx.TxData.OptData)
	if err != nil {
		return err
	}
	if bytes.Equal(identity.GetBytes(), make([]byte, common.AddressLength)) {
		return fmt.Errorf("recovery bind names no identity")
	}
	return nil
}

// recoveryHeight is the height a recovery transaction is judged at: the block
// being applied, or the next block for pool admission.
func recoveryHeight(asOf int64) int64 {
	if asOf == pubkeys.NoHeightLimit {
		return common.GetHeight() + 1
	}
	return asOf + 1
}

// verifyRecoveryReveal: phase 2. Authority comes from S opening the identity's
// commitment and from the bind that committed to this exact key before S was
// public - never from a signature scheme the identity held, all of which may
// be broken. The revealed key signs for itself, exempt from pause, for the
// same reason the self-registration of an unpublished key is.
//
// The state checks (revealBind: commitment, matured bind with exactly this
// payload) come before any signature is verified, so a reveal without a bind -
// which costs its sender nothing - costs the node no signature work either.
func (tx *Transaction) verifyRecoveryReveal(msg []byte, sigName, sigName2 string, asOf int64) error {
	if !noPolicyFields(tx) {
		return fmt.Errorf("recovery reveal must not move coins or set account policy")
	}
	pk := tx.TxData.Pubkey
	pkb := pk.GetBytes()
	// The revealed (new) key's slot and length: set from the parent's schemes
	// by verify (common.PubKeyInSlots, GOV-04), the only caller.
	pkAddr, acc, err := tx.revealedKey(asOf)
	if err != nil {
		return err
	}
	// VerifyAsOf retains historical block validation. Live admission also
	// checks whether a new key fits the current identity.
	if asOf == pubkeys.NoHeightLimit {
		if err := tx.revealCapacity(asOf); err != nil {
			return err
		}
	}
	if _, err := tx.revealBind(pkAddr, acc, asOf); err != nil {
		return err
	}
	if tx.IsAddressReveal() {
		r, err := ParseAddressReveal(tx.TxData.OptData)
		if err != nil {
			return err
		}
		if err := verifyAddressOpening(tx.GetSenderAddress(), pkAddr, r, acc, asOf, sigName, sigName2); err != nil {
			return err
		}
	}
	sig := tx.GetSignature().GetBytes()
	if sigPrimary, ok := common.SignatureFlag(sig); !ok || sigPrimary != pk.Primary {
		return fmt.Errorf("recovery reveal must be signed by the revealed key")
	}
	if !wallet.Verify(msg, sig, pkb, sigName, sigName2, false, false) {
		return fmt.Errorf("recovery reveal signature does not verify against the revealed key")
	}
	return nil
}

// revealedKey checks the key a reveal registers - enclosed, naming the sender,
// its address derived from it, not registered to the sender already - and
// returns its address and the sender's account.
func (tx *Transaction) revealedKey(asOf int64) (common.Address, account.Account, error) {
	sender := tx.GetSenderAddress()
	pk := tx.TxData.Pubkey
	pkb := pk.GetBytes()
	if len(pkb) == 0 || !keyNamesSender(pk.MainAddress, sender) {
		return common.Address{}, account.Account{}, fmt.Errorf("recovery reveal must enclose a key naming its sender")
	}
	pkAddr, err := common.KeyID(pk.Scheme, pkb)
	if err != nil {
		return common.Address{}, account.Account{}, err
	}
	if !bytes.Equal(pk.Address.GetBytes(), pkAddr.GetBytes()) {
		return common.Address{}, account.Account{}, fmt.Errorf("revealed key's address does not derive from it")
	}
	// Registered to the sender already: nothing to recover with it.
	stored, err := pubkeys.LoadPubKeyAsOf(pkAddr.GetBytes(), asOf)
	RaiseRegistryFault(err)
	if err == nil && bytes.Equal(stored.MainAddress.GetBytes(), sender.GetBytes()) {
		return common.Address{}, account.Account{}, fmt.Errorf("revealed key is already registered")
	}
	// Bound to ANOTHER identity, in force or voided (stage 2B, KEYS-01,
	// design section 4): a key never moves, so this reveal can never apply
	// (RevealCanNeverApply). Wallets check before they publish the secret
	// (recoveryplan asks the node through PUBA).
	if bound, err := keyBoundElsewhere(pkAddr, sender, asOf); err != nil {
		RaiseRegistryFault(err)
		return common.Address{}, account.Account{}, err
	} else if bound {
		return common.Address{}, account.Account{}, fmt.Errorf("revealed key %s is bound to another identity", pkAddr.GetHex())
	}
	if !account.SenderKnown(sender.ByteValue, 0) {
		return common.Address{}, account.Account{}, fmt.Errorf("%w %s", ErrRevealNoAccount, sender.GetHex())
	}
	return pkAddr, account.GetAccount(sender.ByteValue, recoveryHeight(asOf)), nil
}

// ErrRevealBindImmature: the reveal's bind exists but is younger than
// RecoveryBindDelayBlocks; the reveal may apply later.
var ErrRevealBindImmature = errors.New("recovery bind has not matured")

// RevealLaneEligible reports whether a reveal may take the producer's reveal
// lane and a protected pool place (audit 2026-12-05 KEYS-12): it declares at
// most its own GasUsageEstimate - a reveal runs no EVM, and one declaring more
// would hold priority with gas it never uses. The pool and the lane use this
// one predicate so they cannot drift.
func RevealLaneEligible(tx Transaction) bool {
	return tx.IsRecoveryReveal() && tx.GasUsage <= tx.GasUsageEstimate()
}

// RevealRank is what decides between two reveals of ONE identity (fix plan
// 02, R4-KEYS-01; pool and producer policy, no validity rule).
type RevealRank struct {
	BindHeight, GasPrice, Height int64
	Eligible                     bool
	Hash                         common.Hash
}

// RankOfReveal is tx's rank on a bind of the given height.
func RankOfReveal(tx Transaction, bindHeight int64) RevealRank {
	return RevealRank{BindHeight: bindHeight, GasPrice: tx.GasPrice, Height: tx.Height, Eligible: RevealLaneEligible(tx), Hash: tx.Hash}
}

// RevealPreferred reports whether a beats b: the older bind; at an equal bind
// - only the owner's own copies share one, a copier binds after the secret is
// public - the lane-eligible one, the higher gas price, the later transaction
// height (a copy re-signed for its age), then the smaller hash. The pool
// (transactionsPool) and the producer (blocks.chooseReveals) both decide with
// it.
func RevealPreferred(a, b RevealRank) bool {
	switch {
	case a.BindHeight != b.BindHeight:
		return a.BindHeight < b.BindHeight
	case a.Eligible != b.Eligible:
		return a.Eligible
	case a.GasPrice != b.GasPrice:
		return a.GasPrice > b.GasPrice
	case a.Height != b.Height:
		return a.Height > b.Height
	}
	return bytes.Compare(a.Hash.GetBytes(), b.Hash.GetBytes()) < 0
}

// ErrRevealNoAccount: the reveal's sender has no account (yet).
var ErrRevealKeyLimit = fmt.Errorf("identity already holds the maximum of %d active keys", common.MaxKeysPerIdentity)

var ErrRevealNoAccount = errors.New("no account for")

// ErrRevealBindOutsideEpoch: a commitment reveal's bind lies outside the
// window of its commitment's bind epoch (KEYS-12) - made before the epoch
// started, too late in it, or for a commitment with no epoch. Any epoch that
// starts later starts above the bind, so the reveal can never apply.
var ErrRevealBindOutsideEpoch = errors.New("recovery bind lies outside its commitment's bind window")

// RevealCanNeverApply reports whether err, from RevealBindHeight, says the
// reveal can never apply on this chain - its commitment consumed or changed,
// its bind gone, expired or outside its commitment's bind window, its account
// opened, its key registered to it or bound to another identity - rather than
// not yet (bind immature, no account).
//
// A failed registry read never reaches it - RevealBindHeight raises it
// (RaiseRegistryFault) - and would judge nothing: the reveal is kept.
func RevealCanNeverApply(err error) bool {
	return err != nil && !errors.Is(err, ErrRevealBindImmature) && !errors.Is(err, ErrRevealNoAccount) &&
		!errors.Is(err, pubkeys.ErrRegistryRead)
}

// revealBind returns the bind that authorises the reveal, judged at the
// height after asOf: the secret (or, for an address opening, the old key)
// opens the account and a bind with exactly this reveal's payload has matured
// and not expired. The signatures are not checked here.
func (tx *Transaction) revealBind(pkAddr common.Address, acc account.Account, asOf int64) (account.RecoveryBind, error) {
	sender := tx.GetSenderAddress()
	height := recoveryHeight(asOf)
	// The two modes differ only in what opens the bind: the secret behind the
	// recovery commitment, or the key behind the address itself.
	var secret []byte
	var payload [32]byte
	var commit [common.AddressLength]byte // the commitment a commitment reveal opens
	if tx.IsAddressReveal() {
		r, err := ParseAddressReveal(tx.TxData.OptData)
		if err != nil {
			return account.RecoveryBind{}, err
		}
		if err := AddressOpeningRefusal(sender, acc, asOf); err != nil {
			return account.RecoveryBind{}, err
		}
		if err := r.provesSender(sender); err != nil {
			return account.RecoveryBind{}, err
		}
		// The old key bound to another identity (final review C1, rule b): a
		// forger who squatted it - a vouched registration with a forged proof
		// of possession - must not open the address with it as well. A record
		// never moves, so the reveal can never apply.
		oldID, err := common.KeyID(r.OldScheme, r.OldPub)
		if err != nil {
			return account.RecoveryBind{}, err
		}
		if bound, err := keyBoundElsewhere(oldID, sender, asOf); err != nil {
			RaiseRegistryFault(err)
			return account.RecoveryBind{}, err
		} else if bound {
			return account.RecoveryBind{}, fmt.Errorf("the revealed old key %s is bound to another identity", oldID.GetHex())
		}
		secret = r.OldPub
		if payload, err = common.AddressOpenPayload(sender, pkAddr, r.Next, r.Spare, r.OldPub); err != nil {
			return account.RecoveryBind{}, err
		}
	} else {
		var next common.Address
		var err error
		secret, next, err = ParseRecoveryReveal(tx.TxData.OptData)
		if err != nil {
			return account.RecoveryBind{}, err
		}
		commit = acc.EffectiveRecoveryCommit(height)
		if commit == ([common.AddressLength]byte{}) {
			return account.RecoveryBind{}, fmt.Errorf("%s has no effective recovery commitment", sender.GetHex())
		}
		c, err := common.RecoveryCommitment(secret)
		if err != nil {
			return account.RecoveryBind{}, err
		}
		if c.ByteValue != commit {
			return account.RecoveryBind{}, fmt.Errorf("secret does not open the recovery commitment")
		}
		if payload, err = common.RecoveryPayload(sender, pkAddr, next, secret); err != nil {
			return account.RecoveryBind{}, err
		}
	}

	tag, err := common.RecoveryTag(secret)
	if err != nil {
		return account.RecoveryBind{}, err
	}
	// The bind with exactly this reveal's payload (P-03): other binds of the
	// same tag - copies landed first by a front-runner - are not in the way.
	bind, ok := account.GetRecoveryBind(common.RecoveryBindKey(sender, tag, payload))
	if !ok || bind.Identity != sender.ByteValue || bind.Payload != payload {
		return account.RecoveryBind{}, fmt.Errorf("no recovery bind for this secret, key and next commitment")
	}
	// KEYS-12: a commitment reveal counts only with a bind of its epoch's
	// window. Checked before maturity: a bind outside it never counts, so
	// such a reveal leaves the pool at once. Address reveals keep the old
	// rule (their tag is a public key's hash; CLAUDE.md "Recovery
	// commitment").
	if !tx.IsAddressReveal() && !acc.InRecoveryEpoch(commit, bind.Height) {
		return account.RecoveryBind{}, fmt.Errorf("%w: bind from height %d, epoch of the commitment from %d",
			ErrRevealBindOutsideEpoch, bind.Height, acc.RecoveryEpochHeight)
	}
	if height < bind.Height+common.RecoveryBindDelayBlocks {
		return account.RecoveryBind{}, fmt.Errorf("%w: bind from height %d matures at %d", ErrRevealBindImmature, bind.Height, bind.Height+common.RecoveryBindDelayBlocks)
	}
	if height > bind.Height+common.RecoveryBindExpiryBlocks {
		return account.RecoveryBind{}, fmt.Errorf("recovery bind from height %d expired", bind.Height)
	}
	return bind, nil
}

// RevealBindHeight is the height of the bind that lets the reveal tx apply in
// the block after asOf, checked against the state as Verify checks it minus
// the signatures (pool admission verified those): the producer's reveal lane
// (audit 2026-12-05 KEYS-12) ranks competing reveals of one identity by it.
// ErrRevealBindImmature means the reveal may apply later; any other error that
// it never will on this chain.
func RevealBindHeight(tx Transaction, asOf int64) (int64, error) {
	if !tx.IsRecoveryReveal() {
		return 0, fmt.Errorf("not a recovery reveal")
	}
	if !noPolicyFields(&tx) {
		return 0, fmt.Errorf("recovery reveal must not move coins or set account policy")
	}
	if tx.IsAddressReveal() {
		r, err := ParseAddressReveal(tx.TxData.OptData)
		if err != nil {
			return 0, err
		}
		// The schemes in force here are the tip's: the pool, the reveal lane
		// (asOf = the tip) and the post-block pruning all judge against it.
		if err := addressRevealSchemeRefusal(r.OldScheme, common.SigName(), common.SigName2(), asOf); err != nil {
			return 0, err
		}
	}
	pkAddr, acc, err := tx.revealedKey(asOf)
	if err != nil {
		return 0, err
	}
	if err := tx.revealCapacity(asOf); err != nil {
		return 0, err
	}
	bind, err := tx.revealBind(pkAddr, acc, asOf)
	if err != nil {
		return 0, err
	}
	return bind.Height, nil
}

func (tx *Transaction) revealCapacity(asOf int64) error {
	held, err := pubkeys.LoadAddressesAsOf(tx.GetSenderAddress(), asOf)
	RaiseRegistryFault(err)
	if err != nil && !errors.Is(err, pubkeys.ErrKeyNotFound) {
		return err
	}
	if len(held) >= common.MaxKeysPerIdentity {
		return ErrRevealKeyLimit
	}
	return nil
}

// provesSender: the revealed old key with the partner id the reveal names
// makes the sender's address (common.ProvesIdentity; stage 2B design section
// 6). It used to be the hash of the old key alone.
func (r AddressReveal) provesSender(sender common.Address) error {
	oldID, err := common.KeyID(r.OldScheme, r.OldPub)
	if err != nil {
		return err
	}
	if !common.ProvesIdentity(sender, oldID, r.Partner) {
		return fmt.Errorf("the revealed old key %s with partner %s does not make the address %s",
			oldID.GetHex(), r.Partner.GetHex(), sender.GetHex())
	}
	return nil
}

// addressRevealSchemeRefusal says why an address reveal naming oldScheme for
// its old key cannot open an account: the scheme is one in force (sigName,
// sigName2; live or paused) - such an address opens with an opening
// registration, which is pause-exempt and fixed by the address (final review
// C1: a forger of an in-force scheme who squatted the victim's published
// opening key took the account for good through the reveal) - or the chain
// never retired it (P-08: the revealer used to name any scheme liboqs knows,
// so the account's safety rested on the weakest of them all).
func addressRevealSchemeRefusal(oldScheme, sigName, sigName2 string, asOf int64) error {
	if oldScheme == sigName || oldScheme == sigName2 {
		return fmt.Errorf("old signature scheme %q is in force: the account opens with an opening registration, not an address reveal", oldScheme)
	}
	retired, err := pubkeys.SchemeRetiredAsOf(oldScheme, asOf)
	if err != nil {
		RaiseRegistryFault(err)
		return err
	}
	if !retired {
		return fmt.Errorf("old signature scheme %q was never retired by this chain", oldScheme)
	}
	return nil
}

// verifyAddressOpening checks the authority of an address opening: the old
// key's scheme is one the chain retired (addressRevealSchemeRefusal), the
// account never registered a key nor set a commitment, the revealed old key
// with the partner id the reveal names makes its address (provesSender, also
// checked by revealBind, so by RevealBindHeight), and that key signed the
// opening. The retired scheme is verified by name through liboqs - the chain
// never signs with it again, it only checks this one signature.
func verifyAddressOpening(sender, newKey common.Address, r AddressReveal, acc account.Account, asOf int64, sigName, sigName2 string) error {
	if err := addressRevealSchemeRefusal(r.OldScheme, sigName, sigName2, asOf); err != nil {
		return err
	}
	// The old key is a key of the scheme it names - one the chain retired,
	// whose length need not be any slot's as of the parent (GOV-04) - never
	// judged against the slots.
	if l, err := oqs.PubKeyLength(r.OldScheme); err != nil || l != len(r.OldPub) {
		return fmt.Errorf("the old key is %d bytes, no key of %q", len(r.OldPub), r.OldScheme)
	}
	if err := AddressOpeningRefusal(sender, acc, asOf); err != nil {
		return err
	}
	if err := r.provesSender(sender); err != nil {
		return err
	}
	msg, err := common.AddressOpenMessage(sender, newKey, r.Next, r.Spare)
	if err != nil {
		return err
	}
	// One encoding (stage 3E section 5): the old signature carries no flag
	// and is exactly the retired scheme's signature length; a scheme outside
	// the fixed-length list was never in force and has none.
	want, err := oqs.SignatureLengthOf(r.OldScheme)
	if err != nil {
		return fmt.Errorf("old signature scheme %q: %w", r.OldScheme, err)
	}
	if len(r.OldSig) != want {
		return fmt.Errorf("the old signature is %d bytes, %s signatures are exactly %d", len(r.OldSig), r.OldScheme, want)
	}
	var v oqs.Signature
	defer v.Clean()
	if err := v.Init(r.OldScheme, nil); err != nil {
		return fmt.Errorf("unknown old signature scheme %q: %w", r.OldScheme, err)
	}
	ok, err := v.Verify(msg, r.OldSig, r.OldPub)
	if err != nil || !ok {
		return fmt.Errorf("the old key's signature over the opening does not verify")
	}
	return nil
}

// AddressOpeningRefusal says why sender's account can no longer be opened by
// an address reveal: a key of it registered by asOf, or commitments set. Both
// last (only a rewind undoes them), so a reveal refused here never applies.
func AddressOpeningRefusal(sender common.Address, acc account.Account, asOf int64) error {
	if _, err := pubkeys.LoadAddressesAsOf(sender, asOf); err == nil {
		return fmt.Errorf("%s has registered keys; it recovers through its commitments", sender.GetHex())
	} else if !errors.Is(err, pubkeys.ErrKeyNotFound) {
		RaiseRegistryFault(err)
		return err
	}
	if acc.HasCommitments() {
		return fmt.Errorf("%s already has commitments", sender.GetHex())
	}
	return nil
}

// hasSpareCover reports whether identity has a way out of a broken scheme: a
// commitment to its spare key's address (in force or pending), or both a
// primary and a spare key registered (validators keep the latter: they must
// sign at once when the primary is paused) - keys of the schemes the two
// slots run as of the judged block (sigName, sigName2), never of a scheme
// the chain replaced there.
func hasSpareCover(identity common.Address, sigName, sigName2 string, asOf int64) bool {
	acc := account.GetAccount(identity.ByteValue, recoveryHeight(asOf))
	var zero [common.AddressLength]byte
	if acc.SpareCommit != zero || acc.SparePendingCommit != zero {
		return true
	}
	has, err := pubkeys.HasOperatorKeysAsOf(identity, sigName, sigName2, asOf)
	RaiseRegistryFault(err)
	return err == nil && has
}

// isCommittedSpare reports whether keyAddr is the spare key address identity
// committed to, in force at the height the transaction is judged at.
// IsCommittedSpare is isCommittedSpare for block application, which decides
// with it whether a newly registered key is voidable (P-01).
func IsCommittedSpare(identity, keyAddr common.Address, asOf int64) bool {
	return isCommittedSpare(identity, keyAddr, asOf)
}

func isCommittedSpare(identity, keyAddr common.Address, asOf int64) bool {
	acc := account.GetAccount(identity.ByteValue, recoveryHeight(asOf))
	spare := acc.EffectiveSpareCommit(recoveryHeight(asOf))
	var zero [common.AddressLength]byte
	return spare != zero && spare == keyAddr.ByteValue
}

// AddressReveal is the data of a reveal that opens an account which never
// registered a key: the address is common.IdentityAddress of OldPub's key id
// and Partner (in either order, common.ProvesIdentity), OldPub a key of a
// scheme the chain may no longer use, and OldSig that key's signature over
// common.AddressOpenMessage. Partner is not signed: OldPub with any other
// partner makes another address.
type AddressReveal struct {
	Next      common.Address // recovery commitment the account starts with
	Spare     common.Address // spare key address the account starts with
	Partner   common.Address // id of the address's other key
	OldScheme string
	OldPub    []byte
	OldSig    []byte
}

// IsAddressReveal tells the two reveal kinds apart: a commitment reveal is
// exactly secret ‖ next; anything longer is an address opening.
func (tx *Transaction) IsAddressReveal() bool {
	return tx.IsRecoveryReveal() && len(tx.TxData.OptData) != common.RecoveryRevealOptDataLength
}

// addressRevealFixedLength is next ‖ spare ‖ partner, before the
// length-prefixed old scheme, key and signature.
const addressRevealFixedLength = 3 * common.AddressLength

// BuildAddressRevealOptData is next(20) ‖ spare(20) ‖ partner(20) ‖
// LB(oldScheme) ‖ LB(oldPub) ‖ LB(oldSig) (stage 2B, design section 6).
func BuildAddressRevealOptData(r AddressReveal) []byte {
	b := append(append([]byte{}, r.Next.GetBytes()...), r.Spare.GetBytes()...)
	b = append(b, r.Partner.GetBytes()...)
	b = append(b, common.BytesToLenAndBytes([]byte(r.OldScheme))...)
	b = append(b, common.BytesToLenAndBytes(r.OldPub)...)
	return append(b, common.BytesToLenAndBytes(r.OldSig)...)
}

// ParseAddressReveal reads BuildAddressRevealOptData's format. A zero spare
// is refused here, so on every path that reads a reveal: the reveal installs
// its spare commitment at once, and none would leave the account without a
// way out of a broken scheme.
func ParseAddressReveal(opt []byte) (AddressReveal, error) {
	var r AddressReveal
	if len(opt) <= addressRevealFixedLength {
		return r, fmt.Errorf("address reveal data too short")
	}
	if err := r.Next.Init(opt[:common.AddressLength]); err != nil {
		return r, err
	}
	if err := r.Spare.Init(opt[common.AddressLength : 2*common.AddressLength]); err != nil {
		return r, err
	}
	if r.Spare.ByteValue == ([common.AddressLength]byte{}) {
		return r, fmt.Errorf("an address reveal names no spare key address")
	}
	if err := r.Partner.Init(opt[2*common.AddressLength : addressRevealFixedLength]); err != nil {
		return r, err
	}
	rest := opt[addressRevealFixedLength:]
	scheme, rest, err := common.BytesWithLenToBytes(rest)
	if err != nil {
		return r, err
	}
	pub, rest, err := common.BytesWithLenToBytes(rest)
	if err != nil {
		return r, err
	}
	sig, rest, err := common.BytesWithLenToBytes(rest)
	if err != nil {
		return r, err
	}
	if len(rest) != 0 {
		return r, fmt.Errorf("address reveal data has %d trailing bytes", len(rest))
	}
	r.OldScheme, r.OldPub, r.OldSig = string(scheme), pub, sig
	return r, nil
}
