package common

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// Address text (crypto-agility part B). An address is 20 bytes on the chain;
// people read and type it as
//
//	"qwd" ‖ V ‖ D ‖ C
//
// over bech32's alphabet, lowercase: V the version of the address rules ('2':
// QWID-identity-v2 / QWID-key-v2), D the 20 bytes in 5-bit groups (32
// characters), C the 6-character bech32m checksum computed with the
// human-readable part "qwd" over the values of V ‖ D. 42 characters; there is
// no "1" separator, so a standard bech32 decoder does not read it. A key id
// is written the same way under the prefix "qwdkey" (45 characters), so it
// cannot be pasted as a recipient. Text exists only where a person meets an
// address: chain bytes, RPC payloads, database keys and stored files keep
// the bytes (or their hex).
const (
	AddressTextLen     = 42
	KeyIDTextLen       = 45
	AddressTextVersion = '2'

	addrTextHRP     = "qwd"
	keyIDTextHRP    = "qwdkey"
	addrTextCharset = "qpzry9x8gf2tvdw0s3jn54khce6mua7l"
	addrTextDataLen = 32
	addrTextSumLen  = 6
	bech32mConst    = 0x2bc830a3
)

var (
	// ErrAddressBareHex: 40 hex digits without 0x, where a checked form is
	// required.
	ErrAddressBareHex = errors.New("an address is written qwd2… (42 characters); to give 40 hex digits put 0x in front")
	// ErrAddressIsKeyID: a key id where an address is wanted.
	ErrAddressIsKeyID = errors.New("this is a key id (qwdkey…), not an address")
	// ErrKeyIDIsAddress: an address where a key id is wanted.
	ErrKeyIDIsAddress = errors.New("this is an address (qwd…), not a key id")
	// ErrAddressChecksum: well-formed text whose checksum does not match.
	ErrAddressChecksum = errors.New("the address has a mistyped character (its checksum does not match)")
	// ErrAddressVersion: a valid text of another version of the address rules.
	ErrAddressVersion = errors.New("this address was made by a newer version of QWID")
	// ErrAddressForm: wrong length, a character outside the alphabet, mixed
	// case, a malformed 0x form.
	ErrAddressForm = errors.New("not an address: it is written qwd2… (42 characters) or 0x and 40 hex digits")
)

var addrTextValue = func() (m [128]int8) {
	for i := range m {
		m[i] = -1
	}
	for i, c := range addrTextCharset {
		m[c] = int8(i)
	}
	return m
}()

func addrTextPolymod(hrp string, values []byte) uint32 {
	gen := [5]uint32{0x3b6a57b2, 0x26508e6d, 0x1ea119fa, 0x3d4233dd, 0x2a1462b3}
	chk := uint32(1)
	step := func(v byte) {
		top := chk >> 25
		chk = (chk&0x1ffffff)<<5 ^ uint32(v)
		for i := 0; i < 5; i++ {
			if (top>>uint(i))&1 == 1 {
				chk ^= gen[i]
			}
		}
	}
	for i := 0; i < len(hrp); i++ {
		step(hrp[i] >> 5)
	}
	step(0)
	for i := 0; i < len(hrp); i++ {
		step(hrp[i] & 31)
	}
	for _, v := range values {
		step(v)
	}
	return chk
}

// encodeAddrText writes a under the prefix hrp with the version character v.
func encodeAddrText(hrp string, v byte, a [AddressLength]byte) string {
	values := make([]byte, 0, 1+addrTextDataLen+addrTextSumLen)
	values = append(values, byte(addrTextValue[v]))
	var acc uint32
	bits := 0
	for _, b := range a {
		acc = acc<<8 | uint32(b)
		bits += 8
		for bits >= 5 {
			bits -= 5
			values = append(values, byte(acc>>uint(bits))&31)
		}
	}
	sum := addrTextPolymod(hrp, append(values, 0, 0, 0, 0, 0, 0)) ^ bech32mConst
	for i := 0; i < addrTextSumLen; i++ {
		values = append(values, byte(sum>>uint(5*(addrTextSumLen-1-i)))&31)
	}
	out := make([]byte, 0, len(hrp)+len(values))
	out = append(out, hrp...)
	for _, x := range values {
		out = append(out, addrTextCharset[x])
	}
	return string(out)
}

// AddressText is the text form of an address: "qwd2…", 42 characters.
func AddressText(a [AddressLength]byte) string {
	return encodeAddrText(addrTextHRP, AddressTextVersion, a)
}

// Text is AddressText of a.
func (a Address) Text() string { return AddressText(a.ByteValue) }

// KeyIDText is the text form of a key id: "qwdkey2…", 45 characters.
func KeyIDText(id [AddressLength]byte) string {
	return encodeAddrText(keyIDTextHRP, AddressTextVersion, id)
}

// decodeAddrText reads s as the text form under hrp. Order: case, length,
// prefix, alphabet, checksum, version - so a later version with a valid
// checksum is told apart from a typo.
func decodeAddrText(hrp, s string) (a [AddressLength]byte, err error) {
	// ASCII only, judged before case folding: some characters outside it
	// lower-case INTO it (the Kelvin sign into "k"), which would give an
	// address a second spelling.
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return a, ErrAddressForm
		}
	}
	if lower := strings.ToLower(s); lower != s {
		if strings.ToUpper(s) != s {
			return a, fmt.Errorf("%w (mixed upper and lower case)", ErrAddressForm)
		}
		s = lower
	}
	if len(s) != len(hrp)+1+addrTextDataLen+addrTextSumLen || s[:len(hrp)] != hrp {
		return a, ErrAddressForm
	}
	values := make([]byte, 0, 1+addrTextDataLen+addrTextSumLen)
	for i := len(hrp); i < len(s); i++ {
		c := s[i]
		if c >= 128 || addrTextValue[c] < 0 {
			return a, fmt.Errorf("%w (the character %q is never used)", ErrAddressForm, string(rune(c)))
		}
		values = append(values, byte(addrTextValue[c]))
	}
	if addrTextPolymod(hrp, values) != bech32mConst {
		return a, ErrAddressChecksum
	}
	if s[len(hrp)] != AddressTextVersion {
		return a, ErrAddressVersion
	}
	var acc uint32
	bits, n := 0, 0
	for _, v := range values[1 : 1+addrTextDataLen] {
		acc = acc<<5 | uint32(v)
		bits += 5
		if bits >= 8 {
			bits -= 8
			a[n] = byte(acc >> uint(bits))
			n++
		}
	}
	return a, nil
}

// looksLikeKeyID / looksLikeAddress decide by length first, then the prefix.
func looksLikeKeyID(s string) bool {
	return len(s) == KeyIDTextLen && strings.EqualFold(s[:len(keyIDTextHRP)], keyIDTextHRP)
}

func looksLikeAddress(s string) bool {
	return len(s) == AddressTextLen && strings.EqualFold(s[:len(addrTextHRP)], addrTextHRP)
}

// ParseAddressText reads the "qwd…" form, nothing else.
func ParseAddressText(s string) ([AddressLength]byte, error) {
	if looksLikeKeyID(s) {
		return [AddressLength]byte{}, ErrAddressIsKeyID
	}
	return decodeAddrText(addrTextHRP, s)
}

// ParseKeyIDText reads the "qwdkey…" form, nothing else.
func ParseKeyIDText(s string) ([AddressLength]byte, error) {
	if looksLikeAddress(s) {
		return [AddressLength]byte{}, ErrKeyIDIsAddress
	}
	return decodeAddrText(keyIDTextHRP, s)
}

// hex40 reads exactly 40 hex digits of any case.
func hex40(s string) (a [AddressLength]byte, ok bool) {
	if len(s) != 2*AddressLength {
		return a, false
	}
	b, err := hex.DecodeString(s)
	if err != nil {
		return a, false
	}
	copy(a[:], b)
	return a, true
}

func trimASCIISpace(s string) string { return strings.Trim(s, " \t\r\n") }

// parseInput is the shared body of the two input parsers.
func parseInput(s string, text func(string) ([AddressLength]byte, error), bare error) ([AddressLength]byte, error) {
	s = trimASCIISpace(s)
	if len(s) >= 2 && s[0] == '0' && (s[1] == 'x' || s[1] == 'X') {
		if a, ok := hex40(s[2:]); ok {
			return a, nil
		}
		return [AddressLength]byte{}, fmt.Errorf("%w (after 0x come exactly 40 hex digits)", ErrAddressForm)
	}
	if _, ok := hex40(s); ok {
		return [AddressLength]byte{}, bare
	}
	return text(s)
}

// ParseAddressInput reads an address a person typed, pasted or scanned:
// surrounding white space is dropped, then "qwd…" or 0x and 40 hex digits
// (any case, no EIP-55 check). Bare hex is ErrAddressBareHex: it has no
// checksum, which is what the text form is for.
func ParseAddressInput(s string) ([AddressLength]byte, error) {
	return parseInput(s, ParseAddressText, ErrAddressBareHex)
}

// ParseKeyIDInput is ParseAddressInput for a key id ("qwdkey…" or 0x…).
func ParseKeyIDInput(s string) ([AddressLength]byte, error) {
	return parseInput(s, ParseKeyIDText, fmt.Errorf("%w (a key id is written qwdkey2…; to give 40 hex digits put 0x in front)", ErrAddressBareHex))
}

// ParseAddressAny also takes bare 40 hex digits: for the explorer's search
// and for command-line arguments, where scripts and the genesis file hand
// hex around - never for a wallet's recipient.
func ParseAddressAny(s string) ([AddressLength]byte, error) {
	if a, ok := hex40(trimASCIISpace(s)); ok {
		return a, nil
	}
	return ParseAddressInput(s)
}

// AddressForCopy is how a tool prints an address a person will copy: the
// text form, then the hex - "qwd2… (0x<40 hex>)" - which scripts, genesis.json
// and EVM tools take.
func AddressForCopy(a [AddressLength]byte) string {
	return AddressText(a) + " (0x" + hex.EncodeToString(a[:]) + ")"
}

// KeyIDForCopy is AddressForCopy for a key id: "qwdkey2… (0x<40 hex>)".
func KeyIDForCopy(id [AddressLength]byte) string {
	return KeyIDText(id) + " (0x" + hex.EncodeToString(id[:]) + ")"
}
