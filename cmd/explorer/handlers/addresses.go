package handlers

import (
	"encoding/hex"
	"strings"

	"github.com/qwid-org/qwid-node/common"
)

// Addresses in the explorer (crypto-agility part B). The explorer only reads,
// so a query names an address in any form - the text "qwd2…", 0x and 40 hex
// digits, or bare hex as links from before the text form carry it
// (common.ParseAddressAny). A reply shows the text form and keeps the hex
// beside it under "<name>Hex".

// looksLikeAddress says whether q was meant as an address in a prefixed
// form, so a mistake in it is told to the visitor and not answered "not found".
func looksLikeAddress(q string) bool {
	t := strings.ToLower(strings.TrimSpace(q))
	// 0x and 40 digits is an address; 0x before anything else (a hash an EVM
	// tool printed) is not judged as one.
	return strings.HasPrefix(t, "qwd") || (strings.HasPrefix(t, "0x") && len(t) == 2+2*common.AddressLength)
}

// putAddress sets m[name] to a's text form and m[name+"Hex"] to its hex.
func putAddress(m map[string]interface{}, name string, a common.Address) {
	m[name], m[name+"Hex"] = a.Text(), a.GetHex()
}

// textOfHex gives the text form of an address the node printed as hex;
// what is not 40 hex digits is passed on as it is.
func textOfHex(h string) string {
	b, err := hex.DecodeString(h)
	if err != nil || len(b) != common.AddressLength {
		return h
	}
	return common.AddressText([common.AddressLength]byte(b))
}
