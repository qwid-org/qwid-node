package transactionServices

import (
	"bytes"
	"errors"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

// The source of a gossiped transaction that fails Verify is charged only
// when the failure is INTRINSIC - true whatever chain state the receiver is
// in (task 5 fix round 1). Verify also fails for reasons a lagging receiver
// sees and an up-to-date relay does not: a key registered in a block not
// applied here, the spare rule, a paused scheme, a voided key. Charging those
// let anyone who registers a key every block and gossips transactions signed
// with it make slower nodes ban their honest relays (and BanIP severs sync).

// penaltyKeySettleBlocks: a sender whose newest visible key registration is
// younger than this may have registered another key in a block this node has
// not applied, so a signature failure of its transaction is not charged.
// About an hour of blocks: an attacker who wants charges must register a
// fresh key on a different funded identity for each, and wait this long.
const penaltyKeySettleBlocks int64 = 360

// maxIntrinsicChecksPerFrame bounds the extra signature work the check adds
// per gossip frame (it re-verifies against at most two keys).
const maxIntrinsicChecksPerFrame = 8

// intrinsicVerifyFailure reports, for a transaction that failed Verify,
// whether the failure is intrinsic: its hash does not match its body, it
// deploys initcode beyond EIP-3860's limit (stage 3E), its signature is
// empty, or its signature verifies against none of the keys it
// could be signed with - the key it encloses and the sender's newest
// registered key of the signature's slot and scheme - while the sender's key
// set is settled. Pause flags are ignored: a pause is state. A registry this
// node cannot read makes nothing intrinsic (AUD5-3A-3): our storage is no
// fault of the source.
func intrinsicVerifyFailure(t transactionsDefinition.Transaction) (intrinsic bool) {
	if fault := blocks.GuardLocalFault(func() { intrinsic = judgeIntrinsicFailure(t) }); fault != nil {
		noteTxLocalFault(fault)
		return false
	}
	return intrinsic
}

// judgeIntrinsicFailure is intrinsicVerifyFailure without the local-fault
// guard.
func judgeIntrinsicFailure(t transactionsDefinition.Transaction) bool {
	if !t.HashMatchesBody() {
		return true
	}
	// Initcode beyond EIP-3860's limit is wrong in the transaction's own
	// bytes, as an oversized field is (stage 3E, EVM-09).
	if transactionsDefinition.InitCodeSizeRefusal(t) != nil {
		return true
	}
	// So is an enclosed key naming no roster scheme, or of another length
	// than its named scheme's (protocol 3G-1, final review I2).
	if transactionsDefinition.NamedKeyShapeRefusal(t) != nil {
		return true
	}
	sig := t.GetSignature().GetBytes()
	if len(sig) < 2 {
		return true
	}
	// A slot flag other than 0 or 1 is wrong in the transaction's own bytes
	// (stage 3E section 5), as an empty signature is.
	primary, flagOK := common.SignatureFlag(sig)
	if !flagOK {
		return true
	}
	if badKeyPossession(t) {
		return true
	}
	if uncertainScheme(t.Height) {
		return false
	}
	scheme := common.SigName()
	if !primary {
		scheme = common.SigName2()
	}
	expLen, err := oqs.PubKeyLength(scheme)
	if err != nil {
		return false
	}
	sender := t.GetSenderAddress()
	var candidates [][]byte
	// A read error is "not intrinsic": our storage, not the source.
	addrs, err := pubkeys.LoadAddressesAsOf(sender, pubkeys.NoHeightLimit)
	if err != nil && !errors.Is(err, pubkeys.ErrKeyNotFound) {
		return false
	}
	if err == nil {
		for _, a := range addrs {
			h, herr := pubkeys.RegistrationHeight(a.GetBytes())
			if herr != nil || h+penaltyKeySettleBlocks > common.GetHeight() {
				return false
			}
		}
		pk, err := pubkeys.LoadPubKeyOfSchemeAsOf(sender, scheme, pubkeys.NoHeightLimit)
		if errors.Is(err, pubkeys.ErrRegistryRead) {
			return false
		}
		if err == nil {
			candidates = append(candidates, pk.GetBytes())
		}
	}
	// An enclosed key names its scheme: it is a candidate only for its own.
	if enclosed := t.TxData.GetPubKey(); enclosed.Scheme == scheme && len(enclosed.GetBytes()) == expLen {
		candidates = append(candidates, enclosed.GetBytes())
	}
	if len(candidates) == 0 {
		return false // a key this node does not know: state
	}
	// A body not of the exact length of the scheme of a key we hold for the
	// sender is wrong in its own bytes (stage 3E section 5) - unless it has
	// the length of another protocol scheme: then it may be honest under a
	// scheme replacement this node and the relay have not both applied
	// (R3-NETWORK-04). Judged only here, after a key of that scheme was
	// found. Either way it is refused before any liboqs work.
	if wallet.SignatureEncodingRefusal(sig, common.SigName(), common.SigName2()) != nil {
		return !protocolSignatureLength(len(sig) - 1)
	}
	// A right-length signature identifies no scheme since protocol 3G-1: a
	// scheme may be replaced by one of the same signature length. One
	// stamped before the chain's last scheme change may be honest under the
	// scheme replaced since, relayed by a node that has not applied the
	// change - state, not charged; an unreadable change record decides
	// nothing either (final review I4; the deferred path's rule, NET-1).
	if c, err := pubkeys.LastSchemeChangeAsOf(common.GetHeight()); err != nil || c > t.Height {
		return false
	}
	// The message Verify checks (stage 2A): on the bare hash every honest
	// transaction would look intrinsically broken. Without a tag nothing can
	// be judged, and our own state is no fault of the source.
	msg, err := common.SigningMessage(common.KindTx, t.Hash.GetBytes())
	if err != nil {
		return false
	}
	for _, key := range candidates {
		if wallet.Verify(msg, sig, key, common.SigName(), common.SigName2(), false, false) {
			return false
		}
	}
	return true
}

// uncertainScheme reports that a transaction stamped txHeight may be under
// a scheme this node has not applied: it is stamped above our height, or our
// state may lag the chain (uncertainState).
func uncertainScheme(txHeight int64) bool {
	return txHeight > common.GetHeight() || uncertainState()
}

// uncertainState reports that this node may lag the chain: it is syncing, it
// verified headers above its tip, it is below the operator's
// HEIGHT_OF_NETWORK or in the catch-up grace (common.IsBehindNetwork). No
// peer's height claim counts (R4-NETWORK-02): two lying 'hi' messages used to
// exempt every forged signature from the charge.
func uncertainState() bool {
	return common.IsSyncing.Load() || common.VerifiedAhead() > common.GetHeight() || common.IsBehindNetwork()
}

// badKeyPossession reports a transaction to the key-register address whose
// proof of possession is missing or does not verify (stage 2B, KEYS-09): like
// a bad signature it depends on the transaction's bytes alone. A key whose
// length fits no scheme in force here is not judged: a node behind a scheme
// change does not know the scheme it was made under.
func badKeyPossession(t transactionsDefinition.Transaction) bool {
	if !bytes.Equal(t.TxData.Recipient.GetBytes(), common.KeyRegisterAddress.GetBytes()) {
		return false
	}
	pk := t.TxData.Pubkey
	if len(pk.GetBytes()) == 0 || len(t.TxData.OptData) < 2 {
		return true
	}
	if uncertainScheme(t.Height) {
		return false
	}
	// The key names its scheme. One that is of neither scheme this node runs
	// may be honest across a scheme replacement one side has not applied:
	// state, never intrinsic.
	scheme := pk.Scheme
	if _, ours := common.SlotOfScheme(scheme, common.SigName(), common.SigName2()); !ours {
		return false
	}
	if expLen, err := oqs.PubKeyLength(scheme); err != nil || expLen != len(pk.GetBytes()) {
		return false
	}
	// The message the proof signs cannot be formed without the ChainTag:
	// that is this node's state, no fault of the source - as on the
	// signature path above.
	keyID, err := common.KeyID(pk.Scheme, pk.GetBytes())
	if err != nil {
		return false
	}
	if _, err := common.KeyPossessionMessage(t.GetSenderAddress(), keyID); err != nil {
		return false
	}
	return t.KeyPossessionRefusal(common.SigName(), common.SigName2()) != nil
}

// intrinsicBodyFailure is intrinsicVerifyFailure for a requested sync body
// (AUD5-3A-7, design section 6: bad by itself means "hash or shape"): only
// what the body's own bytes decide - its hash does not match it, it fails
// bodyShapeFailure, or it is a key registration whose proof of possession is
// missing or does not verify. It does not judge the
// signature against the sender's keys, as gossip does: a syncing node's
// registry may lag the block by any number of blocks, so a key settled here
// (penaltyKeySettleBlocks) says nothing about the block's parent - the
// sender may register, earlier in the same batch, the key it signs with (a
// vouched registration after its opening, a further key of the slot), and
// that honest body must be stored (provisional) and apply. A bad signature
// is caught when its block applies (the body is dropped without a ban and
// asked for again), and charges nobody: an honest relay cannot judge it
// either. A registry this node cannot read makes nothing intrinsic.
func intrinsicBodyFailure(t transactionsDefinition.Transaction) (intrinsic bool) {
	if fault := blocks.GuardLocalFault(func() {
		intrinsic = !t.HashMatchesBody() || bodyShapeFailure(t) || badKeyPossession(t)
	}); fault != nil {
		noteTxLocalFault(fault)
		return false
	}
	return intrinsic
}

// bodyShapeFailure is the part of intrinsicBodyFailure that needs no
// signature work and no state, so the bx handler judges it for every body of
// a frame: a signature too short to name a slot or with another flag,
// initcode beyond EIP-3860's limit (stage 3E), or declared gas outside
// [MinGasUsage, MaxGasUsage] (NETWORK-02) - Verify refuses each in every
// state, so no block can list such a body, and MinGasUsage reads the body's
// own bytes alone. Without the gas rule such a body was stored provisional.
func bodyShapeFailure(t transactionsDefinition.Transaction) bool {
	sig := t.GetSignature().GetBytes()
	_, flagOK := common.SignatureFlag(sig)
	return len(sig) < 2 || !flagOK || transactionsDefinition.InitCodeSizeRefusal(t) != nil ||
		transactionsDefinition.NamedKeyShapeRefusal(t) != nil ||
		t.GasUsage < t.MinGasUsage() || t.GasUsage > common.MaxGasUsage
}

// protocolSignatureLength reports whether n is the signature length of a
// scheme a chain may have in force (oqs.ProtocolSchemes).
func protocolSignatureLength(n int) bool {
	for _, s := range oqs.ProtocolSchemes() {
		if l, err := oqs.SignatureLengthOf(s); err == nil && l == n {
			return true
		}
	}
	return false
}
