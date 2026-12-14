package core

import (
	"encoding/binary"
	"sync"

	"github.com/qwid-org/qwid-node/crypto/oqs"
)

// Pinned by wallet/recovery.go and common/recovery.go.
const (
	recoverySecretDomain = "qwid-recovery-secret"
	recoveryTagDomain    = "qwid-recovery-tag"
	recoveryCommitDomain = "qwid-recovery-commit-v2"
)

// key is one key the phrase derives: its scheme, its signer and public half.
type key struct {
	scheme Scheme
	signer *oqs.Signature // nil once closed
	pub    []byte
	id     [20]byte
}

// Wallet holds the keys a phrase derives for one network, in memory, until
// Close. Its address is the identity of its two IDENTITY keys - the keys of
// the schemes the identity was created under - and never moves. Where the
// network has replaced a slot's scheme since, the slot also has a CURRENT key,
// of the network's scheme: the one that signs.
type Wallet struct {
	mu       sync.Mutex
	net      *Network
	seed     []byte
	identity [2]*key // primary, secondary
	current  [2]*key // the same key as identity[i] while the slot's scheme is unchanged
	address  [20]byte
}

var errClosed = &Error{Code: CodeWalletClosed, Detail: "the wallet is locked"}

func deriveKey(seed []byte, s Scheme, primary bool) (*key, error) {
	signer := &oqs.Signature{}
	if err := signer.Init(s.Name, nil); err != nil {
		return nil, errf(CodeInternal, "this liboqs does not provide %s", s.Name)
	}
	keySeed := KeySeed(seed, s.Name, primary)
	pub, _, err := signer.GenerateKeyPairFromSeed(keySeed)
	Zero(keySeed)
	if err != nil || len(pub) != s.PubKeyLen {
		signer.Clean()
		return nil, errf(CodeInternal, "cannot derive the %s key", s.Name)
	}
	return &key{scheme: s, signer: signer, pub: append([]byte(nil), pub...), id: KeyID(s.Name, pub)}, nil
}

// OpenWallet derives both keys of the network's schemes from the phrase
// (wallet.GenerateIdentityAccounts): the wallet of an identity created under
// the schemes the network runs now. The caller zeroes the phrase.
func OpenWallet(net *Network, phrase []byte) (*Wallet, error) {
	return OpenIdentity(net, phrase, "", "")
}

// OpenIdentity opens the wallet of the identity the phrase gives under the
// named schemes (empty: the network's), on a network that may have replaced
// either since. The caller zeroes the phrase.
func OpenIdentity(net *Network, phrase []byte, identityPrimary, identitySecondary string) (*Wallet, error) {
	if net == nil {
		return nil, errf(CodeNetworkInvalid, "no network")
	}
	seed, err := SeedFromPhrase(phrase)
	if err != nil {
		return nil, err
	}
	w := &Wallet{net: net, seed: seed}
	for i, name := range []string{identityPrimary, identitySecondary} {
		now := net.Primary
		if i == 1 {
			now = net.Secondary
		}
		was := now
		if name != "" && name != now.Name {
			if was, err = schemeOf(name); err != nil {
				w.Close()
				return nil, err
			}
		}
		if w.identity[i], err = deriveKey(seed, was, i == 0); err != nil {
			w.Close()
			return nil, err
		}
		w.current[i] = w.identity[i]
		if was.Name != now.Name {
			if w.current[i], err = deriveKey(seed, now, i == 0); err != nil {
				w.Close()
				return nil, err
			}
		}
	}
	w.address = IdentityAddress(w.identity[0].id, w.identity[1].id)
	return w, nil
}

// FindIdentitySchemes names the schemes of the protocol roster under which
// the phrase gives the two key ids: how a wallet record from before scheme
// names were stored learns its own. wallet_mismatch when the phrase does not
// give them under any.
func FindIdentitySchemes(phrase []byte, primaryKeyID, secondaryKeyID [20]byte) (primary, secondary string, err error) {
	seed, err := SeedFromPhrase(phrase)
	if err != nil {
		return "", "", err
	}
	defer Zero(seed)
	find := func(want [20]byte, isPrimary bool) string {
		for _, name := range oqs.ProtocolSchemes() {
			s, err := schemeOf(name)
			if err != nil {
				continue
			}
			k, err := deriveKey(seed, s, isPrimary)
			if err != nil {
				continue
			}
			k.signer.Clean()
			if k.id == want {
				return name
			}
		}
		return ""
	}
	primary, secondary = find(primaryKeyID, true), find(secondaryKeyID, false)
	if primary == "" || secondary == "" {
		return "", "", errf(CodeWalletMismatch, "the phrase does not give these keys under any scheme of the protocol")
	}
	return primary, secondary, nil
}

// Address is the wallet's identity address.
func (w *Wallet) Address() [20]byte { return w.address }

// KeyIDs are the ids of the identity's primary and secondary key.
func (w *Wallet) KeyIDs() (primary, secondary [20]byte) { return w.identity[0].id, w.identity[1].id }

// CurrentKeyIDs are the ids of the keys of the network's schemes: the
// identity's where a slot's scheme is unchanged.
func (w *Wallet) CurrentKeyIDs() (primary, secondary [20]byte) {
	return w.current[0].id, w.current[1].id
}

// IdentitySchemes are the schemes the identity's keys are of.
func (w *Wallet) IdentitySchemes() (primary, secondary string) {
	return w.identity[0].scheme.Name, w.identity[1].scheme.Name
}

// PublicKeys are copies of the identity's two public keys.
func (w *Wallet) PublicKeys() (primary, secondary []byte) {
	return append([]byte(nil), w.identity[0].pub...), append([]byte(nil), w.identity[1].pub...)
}

// CurrentPublicKeys are copies of the public keys of the network's schemes.
func (w *Wallet) CurrentPublicKeys() (primary, secondary []byte) {
	return append([]byte(nil), w.current[0].pub...), append([]byte(nil), w.current[1].pub...)
}

// replaced reports whether the network replaced the scheme of that slot
// since the identity was created.
func (w *Wallet) replaced(slot int) bool { return w.current[slot] != w.identity[slot] }

// RecoveryCommitment is C_0, what an opening commits to for key recovery:
// S = H(LB(domain) ‖ ChainTag ‖ LB(seed) ‖ identity ‖ u32BE(0))
// (wallet.RecoverySecret), tag = H(LB(tagDomain) ‖ LB(S)),
// C = H160(LB(commitDomain) ‖ LB(tag)) (common.RecoveryCommitment).
func (w *Wallet) RecoveryCommitment() ([20]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.seed == nil {
		return [20]byte{}, errClosed
	}
	b := LB([]byte(recoverySecretDomain))
	b = append(b, w.net.ChainTag[:]...)
	b = append(b, LB(w.seed)...)
	b = append(b, w.address[:]...)
	b = binary.BigEndian.AppendUint32(b, 0)
	secret := Hash(b)
	Zero(b)
	tagInput := append(LB([]byte(recoveryTagDomain)), LB(secret[:])...)
	tag := Hash(tagInput)
	Zero(tagInput)
	Zero(secret[:])
	return hash160(LB([]byte(recoveryCommitDomain)), LB(tag[:])), nil
}

// Close wipes the seed and the secret keys. The address and public keys stay
// readable; everything that needs a secret returns a wallet_closed error.
func (w *Wallet) Close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	Zero(w.seed)
	w.seed = nil
	for _, k := range [...]*key{w.identity[0], w.identity[1], w.current[0], w.current[1]} {
		if k != nil && k.signer != nil {
			k.signer.Clean()
			k.signer = nil
		}
	}
}
