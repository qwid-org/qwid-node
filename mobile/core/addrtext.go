package core

import (
	"encoding/hex"
	"strings"
)

// Address text: the mirror of the node's common/addrtext.go (this package
// imports no node package; TestAddressTextEqualsNode and
// TestParseAddressEqualsNode compare the two, and the self test replays
// vectors of it at start).
//
//	"qwd" ‖ V ‖ D ‖ C  over bech32's alphabet, lowercase: V = '2', D the 20
//	bytes in 5-bit groups, C the bech32m checksum with the prefix "qwd"
//	(42 characters); a key id the same under "qwdkey" (45 characters).
const (
	addressTextLen     = 42
	keyIDTextLen       = 45
	addressTextVersion = '2'

	addrTextHRP     = "qwd"
	keyIDTextHRP    = "qwdkey"
	addrTextCharset = "qpzry9x8gf2tvdw0s3jn54khce6mua7l"
	addrTextDataLen = 32
	addrTextSumLen  = 6
	bech32mConst    = 0x2bc830a3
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

func encodeAddrText(hrp string, a [20]byte) string {
	values := make([]byte, 0, 1+addrTextDataLen+addrTextSumLen)
	values = append(values, byte(addrTextValue[addressTextVersion]))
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
func AddressText(a [20]byte) string { return encodeAddrText(addrTextHRP, a) }

// KeyIDText is the text form of a key id: "qwdkey2…", 45 characters.
func KeyIDText(id [20]byte) string { return encodeAddrText(keyIDTextHRP, id) }

func formError() error {
	return errf(CodeRecipientFormat, "not an address: it is written qwd2… (42 characters) or 0x and 40 hex digits")
}

// decodeAddrText reads s under hrp. Order: case, length, prefix, alphabet,
// checksum, version (the node's order: a later version with a valid checksum
// is told apart from a typo).
func decodeAddrText(hrp, s string) (a [20]byte, err error) {
	// ASCII only, judged before case folding (the node's rule: the Kelvin
	// sign lower-cases to "k").
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return a, formError()
		}
	}
	if lower := strings.ToLower(s); lower != s {
		if strings.ToUpper(s) != s {
			return a, formError()
		}
		s = lower
	}
	if len(s) != len(hrp)+1+addrTextDataLen+addrTextSumLen || s[:len(hrp)] != hrp {
		return a, formError()
	}
	values := make([]byte, 0, 1+addrTextDataLen+addrTextSumLen)
	for i := len(hrp); i < len(s); i++ {
		c := s[i]
		if c >= 128 || addrTextValue[c] < 0 {
			return a, formError()
		}
		values = append(values, byte(addrTextValue[c]))
	}
	if addrTextPolymod(hrp, values) != bech32mConst {
		return a, errf(CodeAddressChecksum, "the address has a mistyped character (its checksum does not match)")
	}
	if s[len(hrp)] != addressTextVersion {
		return a, errf(CodeAddressVersion, "this address was made by a newer version of QWID")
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

func hex40(s string) (a [20]byte, ok bool) {
	if len(s) != 40 {
		return a, false
	}
	b, err := hex.DecodeString(s)
	if err != nil {
		return a, false
	}
	copy(a[:], b)
	return a, true
}

// parseInput is the shared body of ParseAddress and ParseKeyID: white space
// dropped, then 0x and 40 hex digits, or the text form under hrp. other is
// the prefix of the form that is NOT wanted here, with its length and code.
func parseInput(s, hrp string, otherHRP string, otherLen int, otherCode Code, otherText string) ([20]byte, error) {
	s = strings.Trim(s, " \t\r\n")
	if len(s) >= 2 && s[0] == '0' && (s[1] == 'x' || s[1] == 'X') {
		if a, ok := hex40(s[2:]); ok {
			return a, nil
		}
		return [20]byte{}, formError()
	}
	if _, ok := hex40(s); ok {
		return [20]byte{}, errf(CodeAddressBareHex, "an address is written qwd2… (42 characters); to give 40 hex digits put 0x in front")
	}
	if len(s) == otherLen && strings.EqualFold(s[:len(otherHRP)], otherHRP) {
		return [20]byte{}, errf(otherCode, "%s", otherText)
	}
	return decodeAddrText(hrp, s)
}

// parseAddressInput: see ParseAddress (address.go).
func parseAddressInput(s string) ([20]byte, error) {
	return parseInput(s, addrTextHRP, keyIDTextHRP, keyIDTextLen, CodeAddressKeyID, "this is a key id (qwdkey…), not an address")
}

// ParseKeyID reads a key id: "qwdkey2…" or 0x and 40 hex digits.
func ParseKeyID(s string) ([20]byte, error) {
	return parseInput(s, keyIDTextHRP, addrTextHRP, addressTextLen, CodeRecipientFormat, "this is an address (qwd…), not a key id")
}
