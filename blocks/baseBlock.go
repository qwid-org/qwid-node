package blocks

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

type BaseHeader struct {
	PreviousHash     common.Hash    `json:"previous_hash"`
	Difficulty       int32          `json:"difficulty"`
	Height           int64          `json:"height"`
	DelegatedAccount common.Address `json:"delegated_account"`
	OperatorAccount  common.Address `json:"operator_account"`
	RootMerkleTree   common.Hash    `json:"root_merkle_tree"`
	// BodyHash commits the signed header to the rest of the block (S3-04):
	// timestamp, reward percentage, supply and the oracle values, data and
	// proofs. Without it a relay could edit any of them and present another
	// valid block under the producer's signature.
	BodyHash common.Hash `json:"body_hash"`
	// StateRoot is the root of the state after the PARENT block (S3-05) - the
	// state the producer holds when it builds this block. Every validator
	// compares it with its own state before applying, so a divergence is
	// caught one block later instead of never.
	StateRoot        common.Hash      `json:"state_root"`
	Encryption1      []byte           `json:"encryption_1"`
	Encryption2      []byte           `json:"encryption_2"`
	Signature        common.Signature `json:"signature"`
	SignatureMessage []byte           `json:"signature_message"`
}

type BaseBlock struct {
	BaseHeader       BaseHeader  `json:"header"`
	BlockHeaderHash  common.Hash `json:"block_header_hash"`
	BlockTimeStamp   int64       `json:"block_time_stamp"`
	RewardPercentage int16       `json:"reward_percentage"`
	Supply           int64       `json:"supply"`
	PriceOracle      int64       `json:"price_oracle"`
	RandOracle       int64       `json:"rand_oracle"`
	PriceOracleData  []byte      `json:"price_oracle_data"`
	RandOracleData   []byte      `json:"rand_oracle_data"`
	// OracleProofs carries the signed oracle nonce transactions backing the
	// PriceOracleData/RandOracleData entries, so validators can re-verify their
	// provenance instead of trusting the producer's reconstructed triples.
	OracleProofs [][]byte `json:"oracle_proofs"`
	// RANDAO (S4-06, randao.go). RandReveal is the seed behind the producer's
	// previous commitment (empty when it has none), RandCommit its commitment
	// for its next block, RandMix the accumulator after this block. RandOracle
	// is derived from RandMix.
	RandReveal []byte      `json:"rand_reveal"`
	RandCommit common.Hash `json:"rand_commit"`
	RandMix    common.Hash `json:"rand_mix"`
	// Attestations are the nonces of attesting operators (outside the top
	// 128) embedded in this block (docs/SPEC_attestation_difficulty.md).
	// Encoded, and covered by BodyHash, only while common.AttestationsEnabled.
	Attestations [][]byte `json:"attestations"`
}

const (
	// There are only 255 encodable delegated ids (with zero reserved). Keep
	// parser limits explicit so peer-controlled counts cannot drive allocations.
	MaxOracleProofs     int32 = 255
	MaxOracleProofSize        = 1 << 20
	MaxOracleProofBytes       = 16 << 20
)

// bytesSliceToBytes length-prefixes a slice of byte slices for block encoding.
func bytesSliceToBytes(items [][]byte) []byte {
	out := common.GetByteInt32(int32(len(items)))
	for _, it := range items {
		out = append(out, common.BytesToLenAndBytes(it)...)
	}
	return out
}

// bytesSliceFromBytes reverses bytesSliceToBytes, returning the decoded items
// and the remaining bytes.
func bytesSliceFromBytes(b []byte) ([][]byte, []byte, error) {
	if len(b) < 4 {
		return nil, nil, fmt.Errorf("not enough bytes to decode byte-slice length")
	}
	n := common.GetInt32FromByte(b[:4])
	b = b[4:]
	if n < 0 {
		return nil, nil, fmt.Errorf("negative byte-slice count: %d", n)
	}
	if n > MaxOracleProofs {
		return nil, nil, fmt.Errorf("byte-slice count %d exceeds limit %d", n, MaxOracleProofs)
	}
	// Every item needs at least its four-byte length prefix. Check this before
	// allocating the slice, otherwise a four-byte hostile input can request many
	// gigabytes of capacity.
	if int64(n) > int64(len(b))/4 {
		return nil, nil, fmt.Errorf("byte-slice count %d cannot fit in %d bytes", n, len(b))
	}
	items := make([][]byte, 0, n)
	total := 0
	for i := int32(0); i < n; i++ {
		if len(b) < 4 {
			return nil, nil, fmt.Errorf("not enough bytes for item %d length", i)
		}
		itemLen := int64(binary.BigEndian.Uint32(b[:4]))
		if itemLen > MaxOracleProofSize {
			return nil, nil, fmt.Errorf("byte-slice item %d length %d is invalid", i, itemLen)
		}
		total += int(itemLen)
		if total > MaxOracleProofBytes {
			return nil, nil, fmt.Errorf("byte-slice payload exceeds limit %d", MaxOracleProofBytes)
		}
		var it []byte
		var err error
		it, b, err = common.BytesWithLenToBytes(b)
		if err != nil {
			return nil, nil, err
		}
		items = append(items, it)
	}
	return items, b, nil
}

func FromBytesToEncryptionConfig(bb []byte, primary bool) (oqs.ConfigEnc, error) {
	// Empty bytes mean "unchanged": the header is not carrying a new config, so
	// the answer is whatever the current one is — pause flag included.
	//
	// This must NOT be gated on the scheme being live. Describing a scheme and
	// being allowed to sign with it are different questions, and the pause flag
	// is part of the description. Gating it made every header with an empty slot
	// unreadable the moment that slot's scheme was paused, which takes down
	// GetSigNames and with it block verification, node startup and oracle-proof
	// checks — for a header that says nothing more than "no change".
	if len(bb) == 0 {
		if primary {
			return oqs.CreateEncryptionScheme(common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength(), common.IsPaused()), nil
		}
		return oqs.CreateEncryptionScheme(common.SigName2(), common.PubKeyLength2(), common.PrivateKeyLength2(), common.SignatureLength2(), common.IsPaused2()), nil
	}
	return oqs.FromBytesToEncryptionConfig(bb[:])
}

// GetString returns a string representation of BaseHeader.
func (b *BaseHeader) GetString() string {

	enc1String := ""
	enc1, err := FromBytesToEncryptionConfig(b.Encryption1[:], true)
	if err != nil {
		enc1String = fmt.Sprint(err)
	}
	enc1String = enc1.ToString()
	enc2String := ""
	enc2, err := FromBytesToEncryptionConfig(b.Encryption2[:], false)
	if err != nil {
		enc2String = fmt.Sprint(err)
	}
	enc2String = enc2.ToString()
	return fmt.Sprintf("PreviousHash: %s\nDifficulty: %d\nHeight: %d\nDelegatedAccount: %s\nOperatorAccount: %s\nRootMerkleTree: %s\nEncryption1: %s\nEncryption2: %s\nSignature: %s\nSignatureMessage: %x",
		b.PreviousHash.GetHex(), b.Difficulty, b.Height, b.DelegatedAccount.GetHex(), b.OperatorAccount.GetHex(), b.RootMerkleTree.GetHex(), enc1String, enc2String, b.Signature.GetHex(), b.SignatureMessage)
}

// GetString returns a string representation of BaseBlock.
func (b *BaseBlock) GetString() string {
	return fmt.Sprintf("Header: {%s}\nBlockHeaderHash: %s\nBlockTimeStamp: %d\nRewardPercentage: %d\nSupply: %d\nPriceOracle: %d\nRandOracle: %d\n",
		b.BaseHeader.GetString(), b.BlockHeaderHash.GetHex(), b.BlockTimeStamp, b.RewardPercentage, b.Supply, b.PriceOracle, b.RandOracle)
}

func (b *BaseHeader) GetBytesWithoutSignature() []byte {
	rb := b.PreviousHash.GetBytes()
	rb = append(rb, common.GetByteInt32(b.Difficulty)...)
	rb = append(rb, common.GetByteInt64(b.Height)...)
	rb = append(rb, b.DelegatedAccount.GetBytes()...)
	rb = append(rb, b.OperatorAccount.GetBytesWithPrimary()...)
	rb = append(rb, b.RootMerkleTree.GetBytes()...)
	rb = append(rb, b.BodyHash.GetBytes()...)
	rb = append(rb, b.StateRoot.GetBytes()...)
	rb = append(rb, common.BytesToLenAndBytes(b.Encryption1)...)
	rb = append(rb, common.BytesToLenAndBytes(b.Encryption2)...)
	return rb
}

func (b *BaseHeader) GetBytes() []byte {
	rb := b.PreviousHash.GetBytes()
	rb = append(rb, common.GetByteInt32(b.Difficulty)...)
	rb = append(rb, common.GetByteInt64(b.Height)...)
	rb = append(rb, b.DelegatedAccount.GetBytes()...)
	rb = append(rb, b.OperatorAccount.GetBytesWithPrimary()...)
	rb = append(rb, b.RootMerkleTree.GetBytes()...)
	rb = append(rb, b.BodyHash.GetBytes()...)
	rb = append(rb, b.StateRoot.GetBytes()...)

	rb = append(rb, common.BytesToLenAndBytes(b.Encryption1)...)
	rb = append(rb, common.BytesToLenAndBytes(b.Encryption2)...)

	rb = append(rb, common.BytesToLenAndBytes(b.SignatureMessage)...)
	rb = append(rb, common.BytesToLenAndBytes(b.Signature.GetBytes())...)
	//logger.GetLogger().Println("block ", b.Height, " len bytes ", len(rb))
	return rb
}

// headerKeyAsOf is the key a header of operator a, signed in the slot whose
// scheme is schemeName, is verified with: the operator's key of that scheme,
// by name, in force as of asOf - and no other. There is no fallback to "the
// operator's newest key of the slot" (final review I1): since protocol 3G-1
// two schemes of one key length may follow each other, so that key may be of
// the scheme the chain just retired, and a header under the new scheme would
// verify with it.
func headerKeyAsOf(a common.Address, schemeName string, primary bool, asOf int64) (common.PubKey, error) {
	return pubkeys.LoadPubKeyOfSchemeAsOf(a, schemeName, asOf)
}

func (bh *BaseHeader) Verify(sigName, sigName2 string, isPaused, isPaused2 bool) bool {
	signatureBlockHeaderMessage := bh.GetBytesWithoutSignature()
	// SignatureMessage is the block nonce from height 1 on, checked against the
	// fields it derives from in CheckLottery; genesis keeps the header bytes.
	if bh.Height == 0 && !bytes.Equal(signatureBlockHeaderMessage, bh.SignatureMessage) {
		logger.GetLogger().Println("signatures are different")
		return false
	}
	msg, err := bh.HeaderSigningMessage()
	if err != nil {
		logger.GetLogger().Println("header verify:", err)
		return false
	}
	a := bh.OperatorAccount
	// The slot flag is exactly 0 or 1 (stage 3E section 5); wallet.Verify
	// refuses any other too, but the key is chosen by it first.
	primary, flagOK := common.SignatureFlag(bh.Signature.GetBytes())
	if !flagOK {
		logger.GetLogger().Println("header verify: the signature has no valid slot flag")
		return false
	}
	//logger.GetLogger().Println("a:", a, "primary:", primary)
	// Select the operator key matching the scheme this header is verified
	// under: after a scheme change the account carries keys of both the old and
	// the new scheme with the same primary flag, and the newest one is not
	// necessarily the one this (possibly historical) header was signed with.
	schemeName := sigName
	if !primary {
		schemeName = sigName2
	}
	// Keys as of the parent block, never the live registry (P-07): the
	// verdict must not depend on what this node has applied since, and a key
	// voided by a scheme break (P-01) signs no later header.
	asOf := bh.Height - 1
	if asOf < 0 {
		asOf = 0
	}
	pk, err := headerKeyAsOf(a, schemeName, primary, asOf)
	// A failed read of the registry is a local fault, never a verdict on
	// the header (AUD5-3A-2): no fallback past it.
	transactionsDefinition.RaiseRegistryFault(err)
	if err != nil {
		logger.GetLogger().Println(err)
		return false
	}
	ok := wallet.Verify(msg, bh.Signature.GetBytes(), pk.GetBytes(), sigName, sigName2, isPaused, isPaused2)
	if !ok {
		// Diagnostic: a header rejection is otherwise indistinguishable between
		// "wrong signature", "scheme not accepted right now" and "the operator
		// key we loaded is not the one that signed". Name all three.
		logger.GetLogger().Printf(
			"header verify FAILED height=%d operator=%s signedWith=%s (primary=%v) schemes=[%s/%s] paused=[%v/%v] loadedPubKeyLen=%d",
			bh.Height, a.GetHex(), schemeName, primary, sigName, sigName2, isPaused, isPaused2, len(pk.GetBytes()))
	}
	return ok
}

// HeaderSigningMessage is what a header signature signs:
// SigningMessage(KindHeader, H(header bytes without the signature)), bound to
// the network (stage 2A). The genesis header is no exception: the config
// digest blanks the top-level signature, which is the header's. An error
// while the tag is unset.
func (bh *BaseHeader) HeaderSigningMessage() ([]byte, error) {
	h, err := common.CalcHashToByte(bh.GetBytesWithoutSignature())
	if err != nil {
		return nil, err
	}
	return common.SigningMessage(common.KindHeader, h)
}

func (bh *BaseHeader) Sign(primary bool) (common.Signature, []byte, error) {
	signatureBlockHeaderMessage := bh.GetBytesWithoutSignature()
	msg, err := bh.HeaderSigningMessage()
	if err != nil {
		return common.Signature{}, nil, err
	}
	w := wallet.GetActiveWallet()
	sign, err := w.Sign(msg, primary)
	if err != nil {
		return common.Signature{}, nil, err
	}
	return *sign, signatureBlockHeaderMessage, nil
}

// baseHeaderFixedBytes is the fixed-offset part of a serialized header:
// previous hash 32, difficulty 4, height 8, delegated account 20, operator
// account 21, merkle root 32, body hash 32, state root 32.
const baseHeaderFixedBytes = 181

func (bh *BaseHeader) GetFromBytes(b []byte) ([]byte, error) {
	//logger.GetLogger().Println("block decompile len bytes ", len(b))
	if len(b) < baseHeaderFixedBytes {
		return nil, fmt.Errorf("not enough bytes to decode BaseHeader")
	}

	bh.PreviousHash = common.GetHashFromBytes(b[:32])
	bh.Difficulty = common.GetInt32FromByte(b[32:36])
	bh.Height = common.GetInt64FromByte(b[36:44])
	address, err := common.BytesToAddress(b[44:64])
	if err != nil {
		return nil, err
	}
	bh.DelegatedAccount = address
	opAddress, err := common.BytesToAddress(b[64:85])
	if err != nil {
		return nil, err
	}
	bh.OperatorAccount = opAddress
	bh.RootMerkleTree = common.GetHashFromBytes(b[85:117])
	bh.BodyHash = common.GetHashFromBytes(b[117:149])
	bh.StateRoot = common.GetHashFromBytes(b[149:baseHeaderFixedBytes])

	msgb, b, err := common.BytesWithLenToBytes(b[baseHeaderFixedBytes:])
	if err != nil {
		return nil, err
	}
	bh.Encryption1 = msgb
	msgb, b, err = common.BytesWithLenToBytes(b[:])
	if err != nil {
		return nil, err
	}
	bh.Encryption2 = msgb

	msgb, b, err = common.BytesWithLenToBytes(b[:])
	if err != nil {
		return nil, err
	}
	bh.SignatureMessage = msgb
	sigBytes, b, err := common.BytesWithLenToBytes(b[:])
	if err != nil {
		return nil, err
	}
	sig, err := common.GetSignatureFromBytes(sigBytes, opAddress)
	if err != nil {
		return nil, err
	}
	bh.Signature = sig
	return b, nil
}

func (bb *BaseBlock) GetBytes() []byte {
	b := bb.BaseHeader.GetBytes()
	b = append(b, bb.BlockHeaderHash.GetBytes()...)
	b = append(b, common.GetByteInt64(bb.BlockTimeStamp)...)
	b = append(b, common.GetByteInt16(bb.RewardPercentage)...)
	b = append(b, common.GetByteInt64(bb.Supply)...)
	b = append(b, common.GetByteInt64(bb.PriceOracle)...)
	b = append(b, common.GetByteInt64(bb.RandOracle)...)
	b = append(b, common.BytesToLenAndBytes(bb.PriceOracleData)...)
	b = append(b, common.BytesToLenAndBytes(bb.RandOracleData)...)
	// Always serialized: BodyHash covers the proofs (S3-04). An activation
	// height that dropped them below 24 made every early block fail its own
	// body hash at the receiver; the chain starts from a new genesis, so no
	// historical encoding has to be kept.
	b = append(b, bytesSliceToBytes(bb.OracleProofs)...)
	b = append(b, bb.randaoBytes()...)
	b = append(b, bb.attestationBytes()...)
	return b
}

// attestationBytes encodes the attestations - nothing at all while they are
// switched off, so such a chain keeps the former encoding.
func (bb *BaseBlock) attestationBytes() []byte {
	if !common.AttestationsEnabled() {
		return nil
	}
	return bytesSliceToBytes(bb.Attestations)
}

// randaoBytes encodes the RANDAO fields: reveal (length-prefixed), commitment,
// mix.
// bytesForHash is GetBytes with the header taken without its signature.
func (bb *BaseBlock) bytesForHash() []byte {
	full := bb.BaseHeader.GetBytes()
	return append(bb.BaseHeader.bytesForHash(), bb.GetBytes()[len(full):]...)
}

func (bb *BaseBlock) randaoBytes() []byte {
	b := common.BytesToLenAndBytes(bb.RandReveal)
	b = append(b, bb.RandCommit.GetBytes()...)
	return append(b, bb.RandMix.GetBytes()...)
}

func (bb *BaseBlock) GetFromBytes(b []byte) ([]byte, error) {
	return bb.decode(b, common.AttestationsEnabled())
}
func (bb *BaseBlock) decode(b []byte, attestations bool) ([]byte, error) {
	//logger.GetLogger().Println("bytes to decode BaseBlock", len(b))
	if len(b) < baseHeaderFixedBytes+44+16 {
		return nil, fmt.Errorf("not enough bytes to decode BaseBlock")
	}
	b, err := bb.BaseHeader.GetFromBytes(b)
	if err != nil {
		return nil, err
	}
	// The 176-byte floor above was measured on the ORIGINAL input, but
	// BaseHeader.GetFromBytes consumes four variable-length fields, so the
	// remainder can be shorter than the 66-byte fixed tail sliced below. Re-check
	// the remainder before slicing, or b[42:50]/b[58:66] panic (QWID-2026-17).
	if len(b) < 66 {
		return nil, fmt.Errorf("not enough bytes for BaseBlock fixed fields after header: have %d", len(b))
	}
	bb.BlockHeaderHash = common.GetHashFromBytes(b[:32])
	bb.BlockTimeStamp = common.GetInt64FromByte(b[32:40])
	bb.RewardPercentage = common.GetInt16FromByte(b[40:42])
	bb.Supply = common.GetInt64FromByte(b[42:50])
	bb.PriceOracle = common.GetInt64FromByte(b[50:58])
	bb.RandOracle = common.GetInt64FromByte(b[58:66])
	bb.PriceOracleData, b, err = common.BytesWithLenToBytes(b[66:])
	if err != nil {
		return nil, err
	}
	bb.RandOracleData, b, err = common.BytesWithLenToBytes(b[:])
	if err != nil {
		return nil, err
	}
	bb.OracleProofs, b, err = bytesSliceFromBytes(b[:])
	if err != nil {
		return nil, err
	}
	bb.RandReveal, b, err = common.BytesWithLenToBytes(b[:])
	if err != nil {
		return nil, err
	}
	if len(bb.RandReveal) == 0 {
		bb.RandReveal = nil // one representation of "no reveal" for re-encoding
	}
	if len(b) < 2*common.HashLength {
		return nil, fmt.Errorf("not enough bytes for the RANDAO commitment and mix: have %d", len(b))
	}
	bb.RandCommit = common.GetHashFromBytes(b[:common.HashLength])
	bb.RandMix = common.GetHashFromBytes(b[common.HashLength : 2*common.HashLength])
	b = b[2*common.HashLength:]
	bb.Attestations = nil
	if attestations {
		bb.Attestations, b, err = bytesSliceFromBytes(b)
		if err != nil {
			return nil, fmt.Errorf("attestations: %w", err)
		}
		if len(bb.Attestations) == 0 {
			bb.Attestations = nil
		}
	}
	return b, nil
}

// bodyBytes is everything of the block body that BodyHash commits to: the
// BaseBlock fields after the header and its hash.
func (bb *BaseBlock) bodyBytes() []byte {
	b := common.GetByteInt64(bb.BlockTimeStamp)
	b = append(b, common.GetByteInt16(bb.RewardPercentage)...)
	b = append(b, common.GetByteInt64(bb.Supply)...)
	b = append(b, common.GetByteInt64(bb.PriceOracle)...)
	b = append(b, common.GetByteInt64(bb.RandOracle)...)
	b = append(b, common.BytesToLenAndBytes(bb.PriceOracleData)...)
	b = append(b, common.BytesToLenAndBytes(bb.RandOracleData)...)
	b = append(b, bytesSliceToBytes(bb.OracleProofs)...)
	b = append(b, bb.randaoBytes()...)
	b = append(b, bb.attestationBytes()...)
	return b
}

// CalcBodyHash returns the hash the header's BodyHash must hold (S3-04).
func (bb *BaseBlock) CalcBodyHash() (common.Hash, error) {
	return common.CalcHashFromBytes(bb.bodyBytes())
}

// bytesForHash is the header without its signature: the header hash, and with
// it the block's identity, does not change when the same header is signed once
// more (audit 2026-11-12 F-CONS-01).
func (b *BaseHeader) bytesForHash() []byte {
	return append(b.GetBytesWithoutSignature(), common.BytesToLenAndBytes(b.SignatureMessage)...)
}

func (b *BaseHeader) CalcHash() (common.Hash, error) {
	toByte, err := common.CalcHashToByte(b.bytesForHash())
	if err != nil {
		return common.Hash{}, err
	}
	hash := common.GetHashFromBytes(toByte)
	return hash, nil
}
