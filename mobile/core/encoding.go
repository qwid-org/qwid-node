// Package core is the part of a QWID wallet a phone needs: keys from a
// recovery phrase, the identity address, and a signed transfer or account
// opening. It repeats, in a few small functions, what packages common, wallet
// and transactionsDefinition define - those cannot be loaded on a phone
// (common ends the process without a node's .env; the others link RocksDB).
// The parity tests in this directory compare every function here with the
// node's, byte for byte: change neither side without the other.
package core

import (
	"encoding/binary"
	"fmt"

	"github.com/qwid-org/qwid-node/crypto/blake2b"
)

// Code names an error for the app, which shows a translated text for it.
type Code string

const (
	CodePhraseWordCount   Code = "phrase_word_count"
	CodePhraseUnknownWord Code = "phrase_unknown_word"
	CodePhraseChecksum    Code = "phrase_checksum"
	CodeRecipientFormat   Code = "recipient_format"
	CodeAddressBareHex    Code = "address_bare_hex"
	CodeAddressChecksum   Code = "address_checksum"
	CodeAddressKeyID      Code = "address_key_id"
	CodeAddressVersion    Code = "address_version"
	CodeRecipientReserved Code = "recipient_reserved"
	CodeRecipientSelf     Code = "recipient_self"
	CodeAmountFormat      Code = "amount_format"
	CodeAmountRange       Code = "amount_range"
	CodeStakeAccountRange Code = "stake_account_range"
	CodeGasPriceRange     Code = "gas_price_range"
	CodeTxField           Code = "tx_field"
	CodeABIFunction       Code = "abi_function"
	CodeABIArguments      Code = "abi_arguments"
	CodeContractData      Code = "contract_data"
	CodeContractResult    Code = "contract_result"
	CodeWalletClosed      Code = "wallet_closed"
	CodeWalletMismatch    Code = "wallet_mismatch"
	CodeSchemeReplaced    Code = "scheme_replaced"
	CodeSelfTestLiboqs    Code = "selftest_liboqs"
	CodeSelfTestVectors   Code = "selftest_vectors"
	CodeNetworkInvalid    Code = "network_invalid"
	CodeInternal          Code = "internal"
)

// Error is every error this package returns: a code and a detail in English
// that never holds a phrase word, a seed or a key.
type Error struct {
	Code   Code
	Detail string
}

func (e *Error) Error() string { return string(e.Code) + ": " + e.Detail }

func errf(code Code, format string, a ...any) *Error {
	return &Error{Code: code, Detail: fmt.Sprintf(format, a...)}
}

// Hash is BLAKE2b-256 (common.CalcHashToByte).
func Hash(b []byte) [32]byte { return blake2b.Sum256(b) }

func hash160(parts ...[]byte) (o [20]byte) {
	h, err := blake2b.New160(nil)
	if err != nil {
		panic(err) // only for an over-long MAC key; nil is none
	}
	for _, p := range parts {
		h.Write(p)
	}
	copy(o[:], h.Sum(nil))
	return o
}

// LB is b behind its 4-byte big-endian length (common.BytesToLenAndBytes).
func LB(b []byte) []byte {
	out := make([]byte, 4, 4+len(b))
	binary.BigEndian.PutUint32(out, uint32(len(b)))
	return append(out, b...)
}

// le16 and le64 are the node's integer encodings (common.GetByteInt16/64).
func le16(v int16) []byte { return binary.LittleEndian.AppendUint16(nil, uint16(v)) }
func le64(v int64) []byte { return binary.LittleEndian.AppendUint64(nil, uint64(v)) }

// KindTx is the signing kind of a transaction (common.KindTx).
const KindTx = "QWID-tx-v1"

// SigningMessage is what a signature covers: H(LB(kind) ‖ ChainTag ‖ hash)
// (common.SigningMessage).
func SigningMessage(kind string, chainTag [32]byte, hash []byte) []byte {
	b := LB([]byte(kind))
	b = append(b, chainTag[:]...)
	b = append(b, hash...)
	h := Hash(b)
	return h[:]
}
