package common

import "encoding/binary"

// TokenTextFromABI reads a token's name() or symbol() return data by the ABI
// string rule (stage 2D, EVM-06; consensus - it decides registration):
//
//  1. len(ret) >= 64;
//  2. the first 32-byte word is 0x20 in full (31 zero bytes, then 0x20);
//  3. in the second word the top 24 bytes are zero and the low 8 bytes,
//     big-endian, give a length L with 1 <= L <= MaxTokenTextBytes;
//  4. len(ret) >= 64 + L.
//
// The text is a copy of ret[64:64+L], byte-exact (invalid UTF-8 kept);
// padding and trailing bytes are ignored. Any other shape is not ok. The
// return data is contract-controlled: nothing about it is assumed.
func TokenTextFromABI(ret []byte) ([]byte, bool) {
	if len(ret) < 64 {
		return nil, false
	}
	for _, b := range ret[:31] {
		if b != 0 {
			return nil, false
		}
	}
	if ret[31] != 0x20 {
		return nil, false
	}
	for _, b := range ret[32:56] {
		if b != 0 {
			return nil, false
		}
	}
	l := binary.BigEndian.Uint64(ret[56:64])
	if l < 1 || l > uint64(MaxTokenTextBytes) || uint64(len(ret)) < 64+l {
		return nil, false
	}
	return append([]byte(nil), ret[64:64+l]...), true
}
