package wallet

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
)

const recoverySecretDomain = "qwid-recovery-secret"

// ErrNoRecoveryPhrase is what RecoverySecret returns for a wallet without a
// phrase or a file recovery root. It is the ONLY derivation failure that lets an account open
// without a recovery commitment (OpeningCommitments): any other one, the
// unset ChainTag above all, stops the opening.
var ErrNoRecoveryPhrase = errors.New("wallet has no recovery phrase: recovery secrets cannot be derived")

// EnableFileRecovery adds an independent encrypted root to a phrase-less wallet.
// Persist it before using the wallet to register a commitment.
func (w *Wallet) EnableFileRecovery() error {
	m := w.lock()
	m.Lock()
	defer m.Unlock()
	if len(w.EncryptedMnemonic) > 0 || len(w.seed) > 0 {
		return fmt.Errorf("wallet already has a recovery phrase")
	}
	if len(w.EncryptedRecoveryRoot) > 0 {
		return fmt.Errorf("wallet already has a file recovery root")
	}
	root := make([]byte, 32)
	defer ZeroBytes(root)
	if _, err := rand.Read(root); err != nil {
		return err
	}
	enc, err := w.encrypt(root)
	if err == nil {
		w.EncryptedRecoveryRoot = enc
	}
	return err
}

func (w *Wallet) HasRecoveryMaterial() bool {
	return w.HasSeed() || len(w.EncryptedRecoveryRoot) > 0
}

func (w *Wallet) fileRecoveryRoot() ([]byte, error) {
	root, err := w.decrypt(w.EncryptedRecoveryRoot)
	if err != nil || len(root) != 32 {
		ZeroBytes(root)
		return nil, fmt.Errorf("cannot read the wallet recovery root")
	}
	return root, nil
}

func (w *Wallet) reencryptRecoveryRoot(key []byte) ([]byte, error) {
	if len(w.EncryptedRecoveryRoot) == 0 {
		return nil, nil
	}
	root, err := w.fileRecoveryRoot()
	if err != nil {
		return nil, err
	}
	defer ZeroBytes(root)
	return w.encryptWithKey(key, root)
}

// RecoverySecret is S_n, the n-th one-time recovery secret of this identity
// (CLAUDE.md "Recovery commitment"). It is derived from the BIP39 seed or the encrypted file recovery root. There is deliberately no
// fallback to a secret key - breaking a signature scheme can expose secret
// keys, and S must survive exactly that.
//
// S_n = H( LB(domain) || ChainTag || LB(seed) || main || uint32 n ): it is per
// network (stage 2A, GENESIS-02), so a secret revealed on one network opens
// nothing on another, and it is refused while the ChainTag is unset.
func (w *Wallet) RecoverySecret(n uint32) ([]byte, error) {
	if w == nil {
		return nil, fmt.Errorf("no wallet")
	}
	m := w.lock()
	m.RLock()
	defer m.RUnlock()
	material := w.seed
	if len(w.EncryptedRecoveryRoot) > 0 {
		root, err := w.fileRecoveryRoot()
		if err != nil {
			return nil, err
		}
		defer ZeroBytes(root)
		material = root
	}
	if len(material) == 0 {
		return nil, ErrNoRecoveryPhrase
	}
	tag, err := common.ChainTag()
	if err != nil {
		return nil, err
	}
	b := common.BytesToLenAndBytes([]byte(recoverySecretDomain))
	b = append(b, tag[:]...)
	b = append(b, common.BytesToLenAndBytes(material)...)
	b = append(b, w.MainAddress.GetBytes()...)
	b = binary.BigEndian.AppendUint32(b, n)
	h, err := common.CalcHashToByte(b)
	ZeroBytes(b)
	return h, err
}

// RecoveryCommitmentAddress is C_n = H160(S_n), the value a registration
// carries in its Recipient.
func (w *Wallet) RecoveryCommitmentAddress(n uint32) (common.Address, error) {
	s, err := w.RecoverySecret(n)
	if err != nil {
		return common.Address{}, err
	}
	defer ZeroBytes(s)
	return common.RecoveryCommitment(s)
}

// FindRecoveryIndex finds n with C_n == c, so the wallet never has to store
// which secret is current: the chain holds C, the phrase holds every S.
func (w *Wallet) FindRecoveryIndex(c common.Address, limit uint32) (uint32, error) {
	for n := uint32(0); n < limit; n++ {
		cn, err := w.RecoveryCommitmentAddress(n)
		if err != nil {
			return 0, err
		}
		if bytes.Equal(cn.GetBytes(), c.GetBytes()) {
			return n, nil
		}
	}
	return 0, fmt.Errorf("commitment %s is not one of this wallet's first %d", c.GetHex(), limit)
}

// OpeningData is what the registration that opens this wallet's account
// carries (stage 2B, design section 2): key, the wallet's key of the LIVE slot
// (Account2 while the primary is paused, Account1 otherwise), which signs the
// opening itself; partner, the other identity key's id, which with key makes
// the wallet's address (common.ProvesIdentity) and becomes the spare in force;
// and recovery, C_0 (nil only for a wallet without recovery material). The caller turns
// partner and recovery into the transaction's Recipient and OptData with
// transactionsDefinition.CommitmentRegistration. For an identity that is
// already open the same shape is a commitment change, whose key must be
// registered.
//
// A key of the live slot that is not one of the identity keys - its scheme was
// replaced since the wallet was created - cannot open: the other slot's key
// is taken if it is one (an opening is valid whatever is paused), and an error
// returned if neither is.
//
// Any recovery derivation failure other than "no phrase" - the ChainTag not
// fetched yet, above all - is an error and nothing is to be sent: an opening
// without C_0 would leave a phrase wallet without recovery until a commitment
// change matures.
//
// A key of a paused slot opens with P only (recovery nil): a paused scheme
// sets no recovery commitment, and consensus refuses one.
func (w *Wallet) OpeningData(primaryPaused, secondaryPaused bool) (key common.PubKey, partner common.Address, recovery *common.Address, err error) {
	return w.openingData(primaryPaused, primaryPaused, secondaryPaused)
}

// openingData is OpeningData with the slot tried first chosen apart from the
// pause flags: the live slot first is preferSecondary = primaryPaused.
func (w *Wallet) openingData(preferSecondary, primaryPaused, secondaryPaused bool) (key common.PubKey, partner common.Address, recovery *common.Address, err error) {
	if key, partner, err = w.OpeningKey(preferSecondary); err != nil {
		return common.PubKey{}, common.Address{}, nil, err
	}
	if (key.Primary && primaryPaused) || (!key.Primary && secondaryPaused) {
		return common.PubKey{}, common.Address{}, nil, fmt.Errorf("a paused key cannot open an identity; use the live identity key or an address reveal")
	}
	c, err := w.RecoveryCommitmentAddress(0)
	switch {
	case err == nil:
		recovery = &c
	case !errors.Is(err, ErrNoRecoveryPhrase):
		return common.PubKey{}, common.Address{}, nil, fmt.Errorf("cannot derive the recovery commitment for the opening registration: %w", err)
	}
	return key, partner, recovery, nil
}

// OpeningFromPUBA is the spare and recovery commitment an opening of w's
// account carries, given the node's PUBA reply for it: ok false when the
// identity already has a commitment (in force or pending, spare or recovery)
// - then it needs no opening -, an error when the reply does not parse (the
// node did not say what is registered, and an opening sent blind could be a
// commitment change) or when the wallet's key in registerPrimary's slot is
// not one its address commits to. The web UI and Qt wallet build their
// opening with it.
func OpeningFromPUBA(w *Wallet, reply []byte, registerPrimary, primaryPaused, secondaryPaused bool) (spare common.Address, recovery []byte, ok bool, err error) {
	keys, perr := ParsePUBA(reply)
	if perr != nil {
		if len(reply) > 80 {
			reply = reply[:80]
		}
		return common.Address{}, nil, false, fmt.Errorf("node did not answer which keys are registered - try again (%q)", reply)
	}
	if keys.HasCommitments() {
		return common.Address{}, nil, false, nil
	}
	key, partner, rec, err := w.openingData(!registerPrimary, primaryPaused, secondaryPaused)
	if err != nil {
		return common.Address{}, nil, false, err
	}
	if key.Primary != registerPrimary {
		return common.Address{}, nil, false, fmt.Errorf("the wallet's %s key is not one its address commits to; "+
			"register the other key", map[bool]string{true: "primary", false: "secondary"}[registerPrimary])
	}
	if rec != nil {
		recovery = rec.GetBytes()
	}
	return partner, recovery, true, nil
}

// OpeningKey is the key an opening of this wallet's account encloses and the
// partner id it names (OpeningData without the recovery commitment): the live
// slot's key when it is one of the identity keys, else the other slot's, else
// an error.
func (w *Wallet) OpeningKey(primaryPaused bool) (key common.PubKey, partner common.Address, err error) {
	var zero [common.AddressLength]byte
	if w.IdentityKeys[0].ByteValue == zero || w.IdentityKeys[1].ByteValue == zero {
		return key, partner, fmt.Errorf("this wallet has no identity keys; reload it so its address can be derived from its keys")
	}
	slots := []bool{true, false}
	if primaryPaused {
		slots = []bool{false, true}
	}
	for _, primary := range slots {
		acc, idx := w.Account1, 0
		if !primary {
			acc, idx = w.Account2, 1
		}
		if len(acc.PublicKey.GetBytes()) == 0 || acc.Address.ByteValue != w.IdentityKeys[idx].ByteValue {
			continue
		}
		key = acc.PublicKey
		key.MainAddress = w.MainAddress
		return key, w.IdentityKeys[1-idx], nil
	}
	return common.PubKey{}, common.Address{}, fmt.Errorf("neither of this wallet's current keys is one its address %s "+
		"commits to (its schemes were replaced since it was created), so no opening registration can open it: if the chain "+
		"retired those schemes, open it by an address reveal (cmd/recoverKey prepare|bind|reveal, or the web UI's Recovery tab); "+
		"on a chain that never used them, restore the wallet from its recovery phrase under the chain's schemes "+
		"(cmd/generateNewWallet, choice 2)",
		w.MainAddress.GetHex())
}

// NewTestRecoveryWallet builds a wallet with a seed and a primary public key
// only - for tests of recovery tooling outside this package.
func NewTestRecoveryWallet(seed, primaryPub []byte) *Wallet {
	w := &Wallet{seed: seed}
	w.MainAddress.ByteValue[0] = 0xAA
	w.MainAddress.Primary = true
	_ = w.Account1.PublicKey.Init(common.SigName(), true, primaryPub, w.MainAddress)
	return w
}

// SignWithAddressKey signs msg with a key the wallet's address comes from -
// one of its identity keys: one that is none of the wallet's current keys
// (so of a scheme the chain retired, the only kind consensus lets sign an
// address reveal; stage 2C task 1, I-2) first, then the live slot's first
// (the primary's unless primaryPaused); for a wallet from before identity keys, the key whose id is
// the address - whichever scheme it belongs to, possibly one the chain no
// longer uses, so not Account1/Account2 any more. It is rederived from the
// phrase for each candidate scheme, or taken from the per-scheme key archive.
// Used to open an account that never registered a key (an address opening).
func (w *Wallet) SignWithAddressKey(msg []byte, schemes []string, primaryPaused bool) (sigName string, pub, sig []byte, err error) {
	var zero [common.AddressLength]byte
	// The key ids the address comes from, in slot order (live slot first).
	var wanted [][common.AddressLength]byte
	slots := []bool{true, false}
	if primaryPaused {
		slots = []bool{false, true}
	}
	if w.IdentityKeys[0].ByteValue != zero && w.IdentityKeys[1].ByteValue != zero {
		var current [][common.AddressLength]byte
		for _, primary := range slots {
			id := w.IdentityKeys[1].ByteValue
			if primary {
				id = w.IdentityKeys[0].ByteValue
			}
			if id == w.Account1.Address.ByteValue || id == w.Account2.Address.ByteValue {
				current = append(current, id)
			} else {
				wanted = append(wanted, id)
			}
		}
		wanted = append(wanted, current...)
	} else {
		wanted = [][common.AddressLength]byte{w.MainAddress.ByteValue}
	}
	for _, id := range wanted {
		if w.HasSeed() {
			for _, name := range schemes {
				for _, primary := range slots {
					acc, derr := GenerateNewAccountFromSeed(*w, name, primary)
					if derr != nil || acc.Address.ByteValue != id {
						continue
					}
					s, serr := acc.signer.Sign(msg)
					acc.signer.Clean()
					return name, acc.PublicKey.GetBytes(), s, serr
				}
			}
		}
		for name, a := range w.Accounts {
			if a.Address.ByteValue != id {
				continue
			}
			secret, derr := w.decryptSecretKey(a.EncryptedSecretKey, name)
			if derr != nil {
				continue
			}
			var signer oqs.Signature
			ierr := signer.Init(name, secret)
			if ierr != nil {
				ZeroBytes(secret)
				signer.Clean()
				continue
			}
			s, serr := signer.Sign(msg)
			signer.Clean()
			ZeroBytes(secret)
			return name, a.PublicKey.GetBytes(), s, serr
		}
	}
	return "", nil, nil, fmt.Errorf("no key of this wallet makes its address %s (tried %v and the key archive)",
		w.MainAddress.GetHex(), schemes)
}
