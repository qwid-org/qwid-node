package handlers

import (
	"encoding/hex"

	"github.com/qwid-org/qwid-node/common"
)

// Addresses in the web UI (crypto-agility part B). A user GIVES an address as
// the text form "qwd2…" or as 0x and 40 hex digits; bare hex has no checksum
// and is refused with what to do. A reply SHOWS an address as the text form,
// with the hex beside it under "<name>Hex"; a key id is shown as "qwdkey2…".

// addressFromInput reads an address a user typed or pasted; the error's text
// is for the user.
func addressFromInput(s string) (common.Address, error) {
	b, err := common.ParseAddressInput(s)
	if err != nil {
		return common.Address{}, err
	}
	var a common.Address
	if err := a.Init(b[:]); err != nil {
		return common.Address{}, err
	}
	return a, nil
}

// addressTextOfHex and keyIDTextOfHex turn 40 checked hex digits into the
// text forms; anything else gives "".
func addressTextOfHex(h string) string {
	b, err := hex.DecodeString(h)
	if err != nil || len(b) != common.AddressLength {
		return ""
	}
	return common.AddressText([common.AddressLength]byte(b))
}

func keyIDTextOfHex(h string) string {
	b, err := hex.DecodeString(h)
	if err != nil || len(b) != common.AddressLength {
		return ""
	}
	return common.KeyIDText([common.AddressLength]byte(b))
}
