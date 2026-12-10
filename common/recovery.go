package common

import (
	"bytes"
	"fmt"
	"hash"

	"github.com/qwid-org/qwid-node/crypto/blake2b"
)

// Hash-only key recovery (see CLAUDE.md "Recovery commitment"). Every value
// here is a hash of a secret S derived from the wallet's BIP39 phrase, so the
// protocol rests on Blake2b alone - no signature scheme, which is the point:
// it must still work when every signature scheme an identity holds is broken.
const (
	RecoveryCommitMaturityBlocks int64 = 60480 // ~1 week: a new commitment is effective after this
	// SchemeChangeSpacingBlocks: a replacement of the spare is refused
	// within this many blocks after the previous scheme change of any slot
	// (stage 3E section 7, KEYS-10): the primary keys the spare vouched for
	// after a primary replacement - registered before the un-pause - have
	// matured by then, so the slot-2 break of the replacement voids none.
	SchemeChangeSpacingBlocks int64 = RecoveryCommitMaturityBlocks
	// MaxPrimaryPubKeyHandshakeBytes and MaxPrimarySchemeHandshakeBytes bound
	// the scheme a primary replacement may vote in (stage 3E section 8a): the
	// P2P handshake carries the node's primary public key in msg1 and that
	// key with its signature in msg2, each within one 16,384-byte handshake
	// frame. msg1: 15-byte prelude, LB("ML-KEM-768") 14, LB(pub) 4, nonce 32,
	// LB(kemPub) 4 + 1,184 = pub + 1,253. msg2: LB(pub) 4, nonce 32, LB(kemCt)
	// 4 + 1,088, LB(sig) 4 + the slot byte = pub + sig + 1,133. Consensus
	// constants, kept apart from the P2P ones and tied to them only by tests
	// (tcpip TestHandshakeFitsPrimaryPubKeyBound / ...SchemeBound): a
	// handshake change that shrinks the room fails those tests, never a vote.
	MaxPrimaryPubKeyHandshakeBytes = 15131
	MaxPrimarySchemeHandshakeBytes = 15251
	// SecondFactorKeyAgeBlocks: a spare key registered on another key's word
	// (voidable) serves as a validator's second signature only this long after
	// its registration (audit 2026-11-14). An attacker who broke the primary
	// can attach its own spare to a validator; it must keep the break hidden
	// this long before that spare counts, and a pause within the maturity
	// period voids it anyway.
	SecondFactorKeyAgeBlocks int64 = 60480
	RecoveryBindDelayBlocks  int64 = 360    // ~1 h: minimum age of a bind before its reveal
	RecoveryBindExpiryBlocks int64 = 120960 // ~2 weeks: binds older than this are pruned
	// RecoveryBindWindowBlocks W: under consensus_rules v2 a commitment
	// reveal counts only with a bind made in the first W blocks of its
	// commitment's bind epoch (KEYS-12; listed in the v2 protocol constants
	// only; the epoch starts at the first bind whose tag opens the effective
	// commitment). W = RecoveryBindDelayBlocks - MaxForkRewindDepth - 1 (pinned
	// by TestBindWindowBelowDelayMinusRewind; MaxForkRewindDepth is a var): the
	// secret is public from tip bind+359 at the earliest, a fork the node
	// adopts after that shares its blocks up to tip-128 (MaxForkRewindDepth),
	// so a copier's bind lands at epoch+232 or later: past the window's first
	// outside height epoch+W, a block of margin (review F7 b).
	RecoveryBindWindowBlocks    int64 = 231
	RecoverySecretLength              = 32
	RecoveryBindOptDataLength         = AddressLength + 32 + 32
	RecoveryRevealOptDataLength       = RecoverySecretLength + AddressLength
	// RecoveryRevealGasPrice is the gas price the recovery tools start a reveal
	// at (audit 2026-12-05 KEYS-12); they re-sign it at a higher price while
	// it waits (fix plan 02). Producers place usable reveals first whatever
	// they pay; the price matters at producers that do not, and for a reveal
	// the pool does not protect.
	RecoveryRevealGasPrice int64 = 100
	// MaxProtectedReveals bounds the pooled recovery reveals exempt from
	// eviction by price - the oldest binds, one reveal per identity (KEYS-12).
	// Other eligible reveals are pooled as priced entries and take a place
	// when one frees (fix plan 02).
	MaxProtectedReveals = 1000
)

// PolicyCancelMarker is the whole OptData of the transaction that cancels an
// account's pending policy (stage 2C, spec section 4): sent to the sender
// itself, amount 0, no key, no lock or policy fields
// (transactionsDefinition.IsPolicyCancel). It differs from the escrow
// cancellation prefix ("QWID_CANCEL_V1" followed by a hash).
var PolicyCancelMarker = []byte("QWID_POLICY_CANCEL_V1")

// RevealLaneGasShare is the declared gas the producer's reveal lane may take
// of a block (one tenth of MaxGasUsagePerBlock); reveals past it compete by
// price (KEYS-12).
var RevealLaneGasShare = MaxGasUsagePerBlock / 10

// Reserved recipients. Not delegated-format (byte 2.. is non-zero), so they
// are never routed to staking, rewards or the DEX.
var (
	RecoveryBindAddress   = recoveryAddress('B')
	RecoveryRevealAddress = recoveryAddress('R')
	// RecoveryCommitAddress marks a commitment registration (P-05): the spare
	// key's address and the recovery commitment travel in OptData.
	RecoveryCommitAddress = recoveryAddress('C')
	// KeyRegisterAddress marks a vouched key registration (stage 2B, KEYS-09):
	// a key joins an identity on the signature of a registered live key of
	// the identity together with the new key's proof of possession, which
	// travels in OptData.
	KeyRegisterAddress = recoveryAddress('K')
)

func recoveryAddress(kind byte) Address {
	var a Address
	for i := 0; i < AddressLength-2; i++ {
		a.ByteValue[i] = 0xFF
	}
	a.ByteValue[AddressLength-2] = 'R'
	a.ByteValue[AddressLength-1] = kind
	a.Primary = true
	return a
}

func IsRecoveryAddress(a Address) bool {
	return bytes.Equal(a.GetBytes(), RecoveryBindAddress.GetBytes()) ||
		bytes.Equal(a.GetBytes(), RecoveryRevealAddress.GetBytes()) ||
		bytes.Equal(a.GetBytes(), RecoveryCommitAddress.GetBytes()) ||
		bytes.Equal(a.GetBytes(), KeyRegisterAddress.GetBytes())
}

// KeyPossessionMessage is what a key signs to prove it is held by whoever
// registers it into identity (stage 2B, KEYS-09): H( LB("QWID-key-pop-v1") ||
// ChainTag || identity(20) || keyID(20) ). Without it any registered key of an
// identity could vouch somebody else's published key into it. An error while
// the tag is unset.
func KeyPossessionMessage(identity, keyID Address) ([]byte, error) {
	tag, err := ChainTag()
	if err != nil {
		return nil, err
	}
	b := BytesToLenAndBytes([]byte(keyPossessionDomain))
	b = append(b, tag[:]...)
	b = append(b, identity.ByteValue[:]...)
	b = append(b, keyID.ByteValue[:]...)
	return CalcHashToByte(b)
}

const keyPossessionDomain = "QWID-key-pop-v1"

// The domains of the recovery and address-opening hashes (recoveryHash).
const (
	recoveryCommitDomain     = "qwid-recovery-commit"
	recoveryCommitDomainV2   = "qwid-recovery-commit-v2" // KEYS-12, consensus_rules v2 only
	recoveryTagDomain        = "qwid-recovery-tag"
	recoveryPayloadDomain    = "qwid-recovery-payload"
	recoveryBindKeyDomain    = "qwid-recovery-bind-key"
	addressOpenDomain        = "qwid-address-open"
	addressOpenPayloadDomain = "qwid-address-open-payload"
)

// HashDomains are the domain strings of every signing message and consensus
// hash defined in common - the signature kinds, key possession, identity
// address, recovery and address opening - and of the ChainTag derivation
// chain (protocol constants). They enter the protocol constants
// (genesis.ProtocolConstants, line SigningDomains): another domain is
// another network.
func HashDomains() []string {
	return []string{KindTx, KindNonce, KindHeader, KindRPC, KindP2P, keyPossessionDomain, identityDomain,
		recoveryCommitDomain, recoveryTagDomain, recoveryPayloadDomain, recoveryBindKeyDomain,
		addressOpenDomain, addressOpenPayloadDomain, ProtocolConstantsKind}
}

// HashDomainsV2 are the domains only consensus_rules v2 uses (KEYS-12): they
// enter the v2 protocol constants alone (genesis.protocolConstantsV2), so a
// legacy chain's ChainTag is unchanged.
func HashDomainsV2() []string { return []string{recoveryCommitDomainV2} }

func recoveryHash(size int, domain string, parts ...[]byte) ([]byte, error) {
	var h hash.Hash
	var err error
	if size == 20 {
		h, err = blake2b.New160(nil)
	} else {
		h, err = blake2b.New256(nil)
	}
	if err != nil {
		return nil, err
	}
	h.Write(BytesToLenAndBytes([]byte(domain)))
	for _, p := range parts {
		h.Write(BytesToLenAndBytes(p))
	}
	return h.Sum(nil), nil
}

// RecoveryCommitment is C, carried in a commitment registration's OptData:
// H160( LB("qwid-recovery-commit") || LB(S) ) on a legacy chain, and under
// consensus_rules v2 RecoveryCommitmentOfTag(RecoveryTag(S)) (KEYS-12). A
// wallet derives it only once it knows its chain's rule set
// (wallet.RecoveryCommitmentAddress).
func RecoveryCommitment(secret []byte) (Address, error) {
	if len(secret) != RecoverySecretLength {
		return Address{}, fmt.Errorf("recovery secret must be %d bytes, got %d", RecoverySecretLength, len(secret))
	}
	if ConsensusRules == ConsensusRulesV2 {
		tag, err := RecoveryTag(secret)
		if err != nil {
			return Address{}, err
		}
		return RecoveryCommitmentOfTag(tag), nil
	}
	b, err := recoveryHash(20, recoveryCommitDomain, secret)
	if err != nil {
		return Address{}, err
	}
	var a Address
	copy(a.ByteValue[:], b)
	a.Primary = true
	return a, nil
}

// RecoveryCommitmentOfTag is C = H160( LB("qwid-recovery-commit-v2") ||
// LB(tag) ): the commitment a bind's tag opens under consensus_rules v2
// (KEYS-12). Derived from the tag, so consensus can tell, when a bind is
// applied, whether it is a bind for the identity's effective commitment and
// start its bind epoch.
func RecoveryCommitmentOfTag(tag [32]byte) Address {
	b, _ := recoveryHash(20, recoveryCommitDomainV2, tag[:])
	var a Address
	copy(a.ByteValue[:], b)
	a.Primary = true
	return a
}

// RecoveryTag identifies S in a bind without revealing it. The tag itself is
// public as soon as a bind carrying it is in the mempool, so it proves nothing
// about who made a bind: what ties a bind to S is its payload.
func RecoveryTag(secret []byte) ([32]byte, error) {
	var t [32]byte
	b, err := recoveryHash(32, recoveryTagDomain, secret)
	if err != nil {
		return t, err
	}
	copy(t[:], b)
	return t, nil
}

// RecoveryPayload binds what the reveal will do: which key joins identity and
// which commitment replaces the consumed one.
func RecoveryPayload(identity, newKey, next Address, secret []byte) ([32]byte, error) {
	var p [32]byte
	b, err := recoveryHash(32, recoveryPayloadDomain, identity.GetBytes(), newKey.GetBytes(), next.GetBytes(), secret)
	if err != nil {
		return p, err
	}
	copy(p[:], b)
	return p, nil
}

// RecoveryBindKey is the bind store's key for (identity, tag, payload). The
// payload is part of it so that a bind copied from the mempool - same identity
// and tag, another payload, landed first - sits beside the owner's instead of
// taking its place (P-03): a reveal looks up the bind with exactly its own
// payload, and a payload made without S matches no reveal. Someone who learns
// S from a reveal in the mempool can bind a payload of its own, but that bind
// is RecoveryBindDelayBlocks away from being usable, and the owner's reveal,
// already matured, consumes the commitment long before.
func RecoveryBindKey(identity Address, tag, payload [32]byte) [32]byte {
	var k [32]byte
	b, _ := recoveryHash(32, recoveryBindKeyDomain, identity.GetBytes(), tag[:], payload[:])
	copy(k[:], b)
	return k
}

// AddressOpenMessage is what the old key signs when an account that never
// registered a key is opened by revealing that key (the address is the
// identity of its id and a partner id the reveal names, which this message
// need not cover: another partner makes another address): the identity, the new key that joins it, and both commitments it starts
// with. The signature makes the reveal useless to anyone who merely knows the
// old public key - for instance because it was published on another chain.
// It is bound to the network by the ChainTag (stage 2A; it used to carry the
// chain id, which every QWID network shares); an error while the tag is unset.
func AddressOpenMessage(identity, newKey, next, spare Address) ([]byte, error) {
	tag, err := ChainTag()
	if err != nil {
		return nil, err
	}
	return recoveryHash(32, addressOpenDomain, identity.GetBytes(), newKey.GetBytes(), next.GetBytes(), spare.GetBytes(),
		tag[:])
}

// AddressOpenPayload is the bind payload of an address opening: like
// RecoveryPayload, it fixes in advance everything the reveal will do.
func AddressOpenPayload(identity, newKey, next, spare Address, oldPub []byte) ([32]byte, error) {
	var p [32]byte
	b, err := recoveryHash(32, addressOpenPayloadDomain, identity.GetBytes(), newKey.GetBytes(), next.GetBytes(), spare.GetBytes(), oldPub)
	if err != nil {
		return p, err
	}
	copy(p[:], b)
	return p, nil
}
