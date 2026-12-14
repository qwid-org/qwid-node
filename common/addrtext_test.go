package common

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"strings"
	"testing"
)

var updateAddrTextVectors = flag.Bool("update-addrtext-vectors", false,
	"rewrite common/testdata/addrtext_vectors.json from the code (only for a deliberate change of the address text form)")

const addrTextAlphabet = "qpzry9x8gf2tvdw0s3jn54khce6mua7l"

func addrOfSeed(seed byte) (a [AddressLength]byte) {
	x := uint32(seed)*2654435761 + 1
	for i := range a {
		x = x*1664525 + 1013904223
		a[i] = byte(x >> 24)
	}
	return a
}

var allOnes = func() (a [AddressLength]byte) {
	for i := range a {
		a[i] = 0xff
	}
	return a
}()

func TestAddressTextShape(t *testing.T) {
	for _, a := range [][AddressLength]byte{{}, allOnes, addrOfSeed(7)} {
		s := AddressText(a)
		if len(s) != AddressTextLen || !strings.HasPrefix(s, "qwd2") {
			t.Fatalf("%x: %q", a, s)
		}
		for _, c := range s[3:] {
			if !strings.ContainsRune(addrTextAlphabet, c) {
				t.Fatalf("%q holds %q, outside the alphabet", s, c)
			}
		}
		if got, err := ParseAddressText(s); err != nil || got != a {
			t.Fatalf("%q does not read back: %x, %v", s, got, err)
		}
		if (Address{ByteValue: a}).Text() != s {
			t.Fatal("Address.Text differs from AddressText")
		}
		k := KeyIDText(a)
		if len(k) != KeyIDTextLen || !strings.HasPrefix(k, "qwdkey2") {
			t.Fatalf("key id %q", k)
		}
		if got, err := ParseKeyIDText(k); err != nil || got != a {
			t.Fatalf("key id %q does not read back: %v", k, err)
		}
		if s[3:] == k[6:] {
			t.Fatal("an address and a key id of the same bytes share their tail: the prefix is not in the checksum")
		}
	}
}

// refBech32m verifies a standard bech32m string (BIP-350): written apart from
// the code under test.
func refBech32m(s string) (hrp string, ok bool) {
	pos := strings.LastIndexByte(s, '1')
	if pos < 1 || pos+7 > len(s) {
		return "", false
	}
	hrp = s[:pos]
	var values []int
	for _, c := range hrp {
		values = append(values, int(c)>>5)
	}
	values = append(values, 0)
	for _, c := range hrp {
		values = append(values, int(c)&31)
	}
	for _, c := range s[pos+1:] {
		i := strings.IndexRune(addrTextAlphabet, c)
		if i < 0 {
			return "", false
		}
		values = append(values, i)
	}
	gen := []uint32{0x3b6a57b2, 0x26508e6d, 0x1ea119fa, 0x3d4233dd, 0x2a1462b3}
	chk := uint32(1)
	for _, v := range values {
		top := chk >> 25
		chk = (chk&0x1ffffff)<<5 ^ uint32(v)
		for i := 0; i < 5; i++ {
			if (top>>uint(i))&1 == 1 {
				chk ^= gen[i]
			}
		}
	}
	return hrp, chk == 0x2bc830a3
}

func TestAddressTextIsBech32mWithoutSeparator(t *testing.T) {
	for _, valid := range []string{"a1lqfn3a", "abcdef1l7aum6echk45nj3s0wdvt2fg8x9yrzpqzd3ryx"} {
		if _, ok := refBech32m(valid); !ok {
			t.Fatalf("the reference verifier refuses BIP-350's valid %q", valid)
		}
	}
	if _, ok := refBech32m("a1lqfn3q"); ok {
		t.Fatal("the reference verifier accepts a broken checksum")
	}
	for seed := 0; seed < 100; seed++ {
		a := addrOfSeed(byte(seed))
		s, k := AddressText(a), KeyIDText(a)
		if hrp, ok := refBech32m("qwd1" + s[3:]); !ok || hrp != "qwd" {
			t.Fatalf("%q is no bech32m data part under qwd", s)
		}
		if hrp, ok := refBech32m("qwdkey1" + k[6:]); !ok || hrp != "qwdkey" {
			t.Fatalf("%q is no bech32m data part under qwdkey", k)
		}
	}
}

func TestAddressTextDetectsMistakes(t *testing.T) {
	s := AddressText(addrOfSeed(42))
	for i := 0; i < len(s); i++ {
		for _, c := range addrTextAlphabet {
			if byte(c) == s[i] {
				continue
			}
			bad := s[:i] + string(c) + s[i+1:]
			if _, err := ParseAddressText(bad); err == nil {
				t.Fatalf("a substitution at %d (%q) was accepted", i, bad)
			}
		}
	}
	for i := 0; i+1 < len(s); i++ {
		if s[i] == s[i+1] {
			continue
		}
		bad := s[:i] + string(s[i+1]) + string(s[i]) + s[i+2:]
		if _, err := ParseAddressText(bad); err == nil {
			t.Fatalf("a swap at %d (%q) was accepted", i, bad)
		}
	}
	for _, bad := range []string{s[:len(s)-1], s + "q", s[:10] + s[11:]} {
		if _, err := ParseAddressText(bad); !errors.Is(err, ErrAddressForm) {
			t.Fatalf("%d characters: %v, want ErrAddressForm", len(bad), err)
		}
	}
}

func TestAddressTextCase(t *testing.T) {
	a := addrOfSeed(3)
	s := AddressText(a)
	if got, err := ParseAddressText(strings.ToUpper(s)); err != nil || got != a {
		t.Fatalf("all-uppercase refused: %v", err)
	}
	mixed := strings.ToUpper(s[:1]) + s[1:]
	if _, err := ParseAddressText(mixed); !errors.Is(err, ErrAddressForm) {
		t.Fatalf("mixed case: %v, want ErrAddressForm", err)
	}
}

// withVersion re-encodes s's data under another version character, with a
// checksum valid for that string.
func withVersion(t *testing.T, a [AddressLength]byte, v byte) string {
	t.Helper()
	return encodeAddrText("qwd", v, a)
}

func TestAddressTextVersion(t *testing.T) {
	a := addrOfSeed(9)
	later := withVersion(t, a, '3')
	if _, err := ParseAddressText(later); !errors.Is(err, ErrAddressVersion) {
		t.Fatalf("version 3 with a valid checksum: %v, want ErrAddressVersion", err)
	}
	broken := later[:len(later)-1] + "q"
	if broken == later {
		broken = later[:len(later)-1] + "p"
	}
	if _, err := ParseAddressText(broken); !errors.Is(err, ErrAddressChecksum) {
		t.Fatalf("version 3 with a broken checksum: %v, want ErrAddressChecksum", err)
	}
}

func TestParseAddressInput(t *testing.T) {
	a := addrOfSeed(5)
	s, h := AddressText(a), hex.EncodeToString(a[:])
	for _, in := range []string{"  " + s + "\n", s, strings.ToUpper(s), "0x" + h, "0X" + strings.ToUpper(h), "\t0x" + h[:20] + strings.ToUpper(h[20:]) + " "} {
		if got, err := ParseAddressInput(in); err != nil || got != a {
			t.Errorf("%q refused: %v", in, err)
		}
	}
	for in, want := range map[string]error{
		h:                     ErrAddressBareHex,
		strings.ToUpper(h):    ErrAddressBareHex,
		KeyIDText(a):          ErrAddressIsKeyID,
		"0x" + h[1:]:          ErrAddressForm,
		"0x" + h + "0":        ErrAddressForm,
		"0x" + h[:39] + "g":   ErrAddressForm,
		"":                    ErrAddressForm,
		"qwd2":                ErrAddressForm,
		s[:20] + " " + s[20:]: ErrAddressForm,
	} {
		if _, err := ParseAddressInput(in); !errors.Is(err, want) {
			t.Errorf("%q: %v, want %v", in, err, want)
		}
	}
	if _, err := ParseAddressInput(h); err == nil || !strings.Contains(err.Error(), "0x") || !strings.Contains(err.Error(), "qwd2") {
		t.Errorf("the bare-hex message does not say what to do: %v", err)
	}
	k := KeyIDText(a)
	for _, in := range []string{k, " " + strings.ToUpper(k) + " ", "0x" + h} {
		if got, err := ParseKeyIDInput(in); err != nil || got != a {
			t.Errorf("key id %q refused: %v", in, err)
		}
	}
	if _, err := ParseKeyIDInput(s); !errors.Is(err, ErrKeyIDIsAddress) {
		t.Errorf("an address as a key id: %v", err)
	}
	if got, err := ParseAddressAny(h); err != nil || got != a {
		t.Errorf("ParseAddressAny refuses bare hex: %v", err)
	}
	if got, err := ParseAddressAny(s); err != nil || got != a {
		t.Errorf("ParseAddressAny refuses the text form: %v", err)
	}
	if _, err := ParseAddressAny(h[1:]); err == nil {
		t.Error("ParseAddressAny accepts 39 hex digits")
	}
}

type addrTextVectors struct {
	Addresses []struct {
		Hex   string `json:"hex"`
		Text  string `json:"text"`
		KeyID string `json:"keyId"`
	} `json:"addresses"`
	Refused []struct {
		Text  string `json:"text"`
		Error string `json:"error"`
	} `json:"refused"`
}

var addrTextErrorNames = map[string]error{
	"bare_hex": ErrAddressBareHex, "key_id": ErrAddressIsKeyID, "checksum": ErrAddressChecksum,
	"version": ErrAddressVersion, "form": ErrAddressForm,
}

func TestAddressTextVectors(t *testing.T) {
	const path = "testdata/addrtext_vectors.json"
	if *updateAddrTextVectors {
		var v addrTextVectors
		add := func(a [AddressLength]byte) {
			v.Addresses = append(v.Addresses, struct {
				Hex   string `json:"hex"`
				Text  string `json:"text"`
				KeyID string `json:"keyId"`
			}{hex.EncodeToString(a[:]), AddressText(a), KeyIDText(a)})
		}
		add([AddressLength]byte{})
		add(allOnes)
		for seed := byte(1); seed <= 14; seed++ {
			add(addrOfSeed(seed))
		}
		a := addrOfSeed(1)
		s, h := AddressText(a), hex.EncodeToString(a[:])
		last := "q"
		if s[len(s)-1] == 'q' {
			last = "p"
		}
		for _, r := range [][2]string{
			{h, "bare_hex"}, {strings.ToUpper(h), "bare_hex"}, {KeyIDText(a), "key_id"},
			{s[:len(s)-1] + last, "checksum"}, {s[:5] + last + s[6:], "checksum"},
			{withVersion(t, a, '3'), "version"}, {withVersion(t, a, 'q'), "version"},
			{s[:len(s)-1], "form"}, {s + "q", "form"}, {"Q" + s[1:], "form"},
			{s[:8] + "b" + s[9:], "form"}, {"0x" + h[1:], "form"},
		} {
			if r[1] == "checksum" && r[0] == s {
				t.Fatal("a refused vector equals the valid text")
			}
			v.Refused = append(v.Refused, struct {
				Text  string `json:"text"`
				Error string `json:"error"`
			}{r[0], r[1]})
		}
		b, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(b, '\n'), 0644); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (generate with -update-addrtext-vectors)", err)
	}
	var v addrTextVectors
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Addresses) != 16 || len(v.Refused) != 12 {
		t.Fatalf("%d addresses, %d refused; want 16 and 12", len(v.Addresses), len(v.Refused))
	}
	for _, e := range v.Addresses {
		b, _ := hex.DecodeString(e.Hex)
		var a [AddressLength]byte
		copy(a[:], b)
		if AddressText(a) != e.Text || KeyIDText(a) != e.KeyID {
			t.Errorf("%s: %s / %s, vectors say %s / %s", e.Hex, AddressText(a), KeyIDText(a), e.Text, e.KeyID)
		}
		if got, err := ParseAddressInput(e.Text); err != nil || got != a {
			t.Errorf("%s does not read back: %v", e.Text, err)
		}
	}
	for _, r := range v.Refused {
		if _, err := ParseAddressInput(r.Text); !errors.Is(err, addrTextErrorNames[r.Error]) {
			t.Errorf("%q: %v, want %s", r.Text, err, r.Error)
		}
	}
}

// AddressForCopy is what a tool prints for an address a person will copy:
// the text form, then the hex a script or genesis.json needs.
func TestAddressForCopy(t *testing.T) {
	var a [AddressLength]byte
	for i := range a {
		a[i] = byte(i + 1)
	}
	want := AddressText(a) + " (0x" + hex.EncodeToString(a[:]) + ")"
	if got := AddressForCopy(a); got != want {
		t.Fatalf("AddressForCopy = %q, want %q", got, want)
	}
	if got := KeyIDForCopy(a); got != KeyIDText(a)+" (0x"+hex.EncodeToString(a[:])+")" {
		t.Fatalf("KeyIDForCopy = %q", got)
	}
}

// One spelling per address: a character outside ASCII is refused before any
// case folding (the Kelvin sign U+212A lower-cases to "k", so an all-capitals
// address with it in place of K would otherwise read as the same address).
func TestAddressTextRefusesNonASCII(t *testing.T) {
	var a [AddressLength]byte
	for i := range a {
		a[i] = byte(0xb0 + i) // gives a text holding "k"
	}
	up := strings.ToUpper(AddressText(a))
	if !strings.Contains(up, "K") {
		t.Skip("this address has no K")
	}
	if _, err := ParseAddressInput(up); err != nil {
		t.Fatalf("the plain capitals form: %v", err)
	}
	kelvin := strings.Replace(up, "K", "K", 1)
	if got, err := ParseAddressInput(kelvin); err == nil {
		t.Fatalf("an address with the Kelvin sign was read as %x", got)
	}
	if _, err := ParseAddressAny(kelvin); err == nil {
		t.Fatal("ParseAddressAny read an address with the Kelvin sign")
	}
}
