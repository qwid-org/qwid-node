//go:build !windows

package core_test

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/mobile/core"
)

type nodeAddrVectors struct {
	Addresses []struct{ Hex, Text, KeyID string }
	Refused   []struct{ Text, Error string }
}

func loadNodeAddrVectors(t *testing.T) nodeAddrVectors {
	t.Helper()
	raw, err := os.ReadFile("../../common/testdata/addrtext_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v nodeAddrVectors
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Addresses) == 0 || len(v.Refused) == 0 {
		t.Fatal("empty vectors")
	}
	return v
}

// The phone writes an address exactly as the node does.
func TestAddressTextEqualsNode(t *testing.T) {
	check := func(a [20]byte) {
		if got, want := core.AddressText(a), common.AddressText(a); got != want {
			t.Fatalf("%x: phone %s, node %s", a, got, want)
		}
		if got, want := core.KeyIDText(a), common.KeyIDText(a); got != want {
			t.Fatalf("key id %x: phone %s, node %s", a, got, want)
		}
	}
	for _, e := range loadNodeAddrVectors(t).Addresses {
		b, _ := hex.DecodeString(e.Hex)
		var a [20]byte
		copy(a[:], b)
		check(a)
		if core.AddressText(a) != e.Text {
			t.Fatalf("%s: phone %s, vectors %s", e.Hex, core.AddressText(a), e.Text)
		}
	}
	for i := 0; i < 500; i++ {
		var a [20]byte
		copy(a[:], rnd(t, 20))
		check(a)
	}
}

// The phone reads and refuses exactly what the node's wallet input does, with
// a code per reason.
func TestParseAddressEqualsNode(t *testing.T) {
	codes := map[string]core.Code{
		"bare_hex": core.CodeAddressBareHex, "key_id": core.CodeAddressKeyID, "checksum": core.CodeAddressChecksum,
		"version": core.CodeAddressVersion, "form": core.CodeRecipientFormat,
	}
	nodeErrs := map[string]error{
		"bare_hex": common.ErrAddressBareHex, "key_id": common.ErrAddressIsKeyID, "checksum": common.ErrAddressChecksum,
		"version": common.ErrAddressVersion, "form": common.ErrAddressForm,
	}
	v := loadNodeAddrVectors(t)
	for _, r := range v.Refused {
		_, err := core.ParseAddress(r.Text)
		if codeOf(err) != codes[r.Error] {
			t.Errorf("%q: phone code %q, want %q", r.Text, codeOf(err), codes[r.Error])
		}
		if _, nerr := common.ParseAddressInput(r.Text); !errors.Is(nerr, nodeErrs[r.Error]) {
			t.Errorf("%q: node %v, want %s", r.Text, nerr, r.Error)
		}
	}
	for _, e := range v.Addresses {
		for _, in := range []string{e.Text, " " + e.Text + "\n", strings.ToUpper(e.Text), "0x" + e.Hex, "0X" + strings.ToUpper(e.Hex)} {
			got, err := core.ParseAddress(in)
			want, werr := common.ParseAddressInput(in)
			if err != nil || werr != nil || got != want {
				t.Errorf("%q: phone %x (%v), node %x (%v)", in, got, err, want, werr)
			}
		}
	}
	// Random noise never parses on one side only.
	for i := 0; i < 2000; i++ {
		b := rnd(t, 42)
		in := "qwd2" + string(b[:38])
		_, err := core.ParseAddress(in)
		_, werr := common.ParseAddressInput(in)
		if (err == nil) != (werr == nil) {
			t.Fatalf("%q: phone %v, node %v", in, err, werr)
		}
	}
}

// The start-up self test replays address vectors: a core whose address text
// drifted refuses to run.
func TestSelfTestCoversAddressText(t *testing.T) {
	v, err := core.EmbeddedVectors()
	if err != nil {
		t.Fatal(err)
	}
	if len(v.AddressTexts) < 2 {
		t.Fatalf("the embedded vectors hold %d address texts, want at least 2", len(v.AddressTexts))
	}
	if err := v.Replay(); err != nil {
		t.Fatal(err)
	}
	v.AddressTexts[0].Text = v.AddressTexts[1].Text
	if err := v.Replay(); codeOf(err) != core.CodeSelfTestVectors {
		t.Fatalf("an altered address vector passed the self test: %v", err)
	}
}

// The node's rule: no character outside ASCII, judged before case folding.
func TestParseAddressRefusesNonASCII(t *testing.T) {
	var a [20]byte
	for i := range a {
		a[i] = byte(0xb0 + i)
	}
	up := strings.ToUpper(core.AddressText(a))
	if !strings.Contains(up, "K") {
		t.Skip("this address has no K")
	}
	if got, err := core.ParseAddress(up); err != nil || got != a {
		t.Fatalf("plain capitals: %x %v", got, err)
	}
	if got, err := core.ParseAddress(strings.Replace(up, "K", "K", 1)); err == nil {
		t.Fatalf("the Kelvin sign was read as %x", got)
	}
}
