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

// Wallet holds the two keys a phrase derives for one network, in memory, until
// Close. Its address is the identity of the two keys.
type Wallet struct {
	mu      sync.Mutex
	net     *Network
	seed    []byte
	signer  [2]*oqs.Signature // primary, secondary; nil once closed
	pub     [2][]byte
	id      [2][20]byte
	address [20]byte
}

var errClosed = &Error{Code: CodeWalletClosed, Detail: "the wallet is locked"}

// OpenWallet derives both keys of the network's schemes from the phrase
// (wallet.GenerateIdentityAccounts). The caller zeroes the phrase.
func OpenWallet(net *Network, phrase []byte) (*Wallet, error) {
	if net == nil {
		return nil, errf(CodeNetworkInvalid, "no network")
	}
	seed, err := SeedFromPhrase(phrase)
	if err != nil {
		return nil, err
	}
	w := &Wallet{net: net, seed: seed}
	for i, s := range []Scheme{net.Primary, net.Secondary} {
		signer := &oqs.Signature{}
		if err := signer.Init(s.Name, nil); err != nil {
			w.Close()
			return nil, errf(CodeInternal, "this liboqs does not provide %s", s.Name)
		}
		w.signer[i] = signer
		keySeed := KeySeed(seed, s.Name, i == 0)
		pub, _, err := signer.GenerateKeyPairFromSeed(keySeed)
		Zero(keySeed)
		if err != nil || len(pub) != s.PubKeyLen {
			w.Close()
			return nil, errf(CodeInternal, "cannot derive the %s key", s.Name)
		}
		w.pub[i] = append([]byte(nil), pub...)
		w.id[i] = KeyID(pub)
	}
	w.address = IdentityAddress(w.id[0], w.id[1])
	return w, nil
}

// Address is the wallet's identity address.
func (w *Wallet) Address() [20]byte { return w.address }

// KeyIDs are the ids of the primary and the secondary key.
func (w *Wallet) KeyIDs() (primary, secondary [20]byte) { return w.id[0], w.id[1] }

// PublicKeys are copies of the two public keys.
func (w *Wallet) PublicKeys() (primary, secondary []byte) {
	return append([]byte(nil), w.pub[0]...), append([]byte(nil), w.pub[1]...)
}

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
	for i, s := range w.signer {
		if s != nil {
			s.Clean()
			w.signer[i] = nil
		}
	}
}
