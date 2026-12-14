package static

import (
	"os"
	"strings"
	"testing"
)

// The DEX tab names a token by the value of its picker, taken from the node's
// token list, whose keys are 40 bare hex digits. Every DEX route reads a token
// address as a person's input, which refuses bare hex: the picker must hand
// on "0x" and the digits (final review C1 - the tab had no working path).
func TestTokenPickerSendsAPrefixedAddress(t *testing.T) {
	src, err := os.ReadFile("wallet.js")
	if err != nil {
		t.Fatal(err)
	}
	s := string(src)
	if strings.Contains(s, "opt.value = addr;") {
		t.Fatal("the token picker's value is the node's bare hex key, which /api/dex/* refuses")
	}
	if !strings.Contains(s, "opt.value = '0x' + addr;") {
		t.Fatal("the token picker does not set its value to 0x and the token's hex")
	}
}
