package httpapi

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/wallet"
)

// Every address a reply shows is the text form with a hex sibling.
func TestAddressesInRepliesAreText(t *testing.T) {
	e := newEnv(t, Config{})
	e.f.SetKeys(addr(7).ByteValue, wallet.RegisteredKeys{HasPrimary: true, AnyPrimary: true, SpareCommit: addr(40),
		Keys: []wallet.RegisteredKey{{Address: addr(41).ByteValue, Primary: true, Scheme: "Falcon-padded-512"}}, BoundElsewhere: [][20]byte{addr(50).ByteValue}})
	for _, path := range []string{"/v1/accounts/" + txtAddr(7), "/v1/accounts/" + txtAddr(7) + "/keys?keyId=" + common.KeyIDText(addr(50).ByteValue)} {
		r := e.get(path)
		if r.Code != 200 {
			t.Fatalf("%s: %d %s", path, r.Code, r.Raw)
		}
		if requireAddressText(t, path, r.Body) == 0 {
			t.Errorf("%s: no address field found in %s", path, r.Raw)
		}
		if r.Body["address"] != txtAddr(7) || r.Body["addressHex"] != hexAddr(7) {
			t.Errorf("%s: address %v / %v", path, r.Body["address"], r.Body["addressHex"])
		}
	}
	r := e.get("/v1/accounts/" + txtAddr(7) + "/keys?keyId=" + common.KeyIDText(addr(50).ByteValue))
	if b, _ := r.Body["boundElsewhere"].([]any); len(b) != 1 || b[0] != common.KeyIDText(addr(50).ByteValue) {
		t.Errorf("boundElsewhere %v", r.Body["boundElsewhere"])
	}
	if b, _ := r.Body["boundElsewhereHex"].([]any); len(b) != 1 || b[0] != hexAddr(50) {
		t.Errorf("boundElsewhereHex %v", r.Body["boundElsewhereHex"])
	}
}

// What a client may put in a path: the text form (any single case) or 0x and
// 40 hex digits. Bare hex has no checksum and is refused with what to do.
func TestAddressInputForms(t *testing.T) {
	e := newEnv(t, Config{})
	text := txtAddr(7)
	for _, in := range []string{text, strings.ToUpper(text), "0x" + hexAddr(7), "0X" + strings.ToUpper(hexAddr(7))} {
		if r := e.get("/v1/accounts/" + in); r.Code != 200 || r.Body["addressHex"] != hexAddr(7) {
			t.Errorf("%s: %d %s", in, r.Code, r.Raw)
		}
	}
	typo := text[:41] + "q"
	if typo == text {
		typo = text[:41] + "p"
	}
	for in, say := range map[string]string{
		hexAddr(7):                          "0x",
		typo:                                "checksum",
		common.KeyIDText(addr(7).ByteValue): "key id",
		text[:40]:                           "qwd2",
	} {
		r := e.get("/v1/accounts/" + in)
		if r.Code != 400 || r.errCode() != "bad_request" || !strings.Contains(r.Raw, say) {
			t.Errorf("%s: %d %s (want 400 saying %q)", in, r.Code, r.Raw, say)
		}
	}
}

// A keyId is the key id text or 0x…; an address text there is refused.
func TestKeyIdQueryForms(t *testing.T) {
	e := newEnv(t, Config{})
	base := "/v1/accounts/" + txtAddr(7) + "/keys?keyId="
	for _, in := range []string{common.KeyIDText(addr(50).ByteValue), "0x" + hexAddr(50)} {
		if r := e.get(base + in); r.Code != 200 {
			t.Errorf("keyId=%s: %d %s", in, r.Code, r.Raw)
		}
		if got := e.f.KeysAsked; len(got) != 1 || got[0] != addr(50).ByteValue {
			t.Errorf("keyId=%s reached the node as %x", in, got)
		}
	}
	for _, in := range []string{hexAddr(50), txtAddr(50), "zz"} {
		if r := e.get(base + in); r.Code != 400 {
			t.Errorf("keyId=%s: %d, want 400", in, r.Code)
		}
	}
}
