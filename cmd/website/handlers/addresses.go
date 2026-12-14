package handlers

import (
	"github.com/qwid-org/qwid-node/common"
)

// Addresses on the website (crypto-agility part B). A user GIVES an address
// as the text form "qwd2…" or as 0x and 40 hex digits; bare hex has no
// checksum and is refused with what to do. A reply SHOWS an address as the
// text form, with the hex beside it under "<name>Hex" where a script needs
// the bytes. users.json and the session keep hex.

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

// putAddress sets m[name] to a's text form and m[name+"Hex"] to its hex.
func putAddress(m map[string]interface{}, name string, a common.Address) {
	m[name], m[name+"Hex"] = a.Text(), a.GetHex()
}

// storedAddressText is the text form of an address kept as hex (users.json);
// what is not an address is shown as it is.
func storedAddressText(h string) string {
	b, err := common.ParseAddressAny(h)
	if err != nil {
		return h
	}
	return common.AddressText(b)
}
