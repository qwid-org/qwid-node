//go:build !windows

package core_test

import (
	"bytes"
	"crypto/rand"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/mobile/core"
)

var testTag = [32]byte{7, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31}

func rnd(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

func addr20(a common.Address) (o [20]byte) { copy(o[:], a.GetBytes()); return }

func TestHashAndLB(t *testing.T) {
	for _, n := range []int{0, 1, 70000} {
		b := rnd(t, n)
		want, _ := common.CalcHashToByte(b)
		if got := core.Hash(b); !bytes.Equal(got[:], want) {
			t.Fatal("hash differs at length", n)
		}
		if !bytes.Equal(core.LB(b), common.BytesToLenAndBytes(b)) {
			t.Fatal("LB differs at length", n)
		}
	}
}

// The phone's key id is the node's common.KeyID: the scheme's name is part
// of it (protocol 3G-1), so one key under two names has two ids.
func TestKeyIDEqualsCommonKeyID(t *testing.T) {
	for _, c := range []struct {
		scheme string
		n      int
	}{{common.SigName(), common.PubKeyLength()}, {common.SigName2(), common.PubKeyLength2()},
		{"SPHINCS+-SHA2-128s-simple", 32}, {"SPHINCS+-SHAKE-128s-simple", 32}} {
		pub := rnd(t, c.n)
		want, err := common.KeyID(c.scheme, pub)
		if err != nil {
			t.Fatal(err)
		}
		if got := core.KeyID(c.scheme, pub); got != addr20(want) {
			t.Fatalf("key id of a %s key differs from the node's", c.scheme)
		}
	}
	pub := rnd(t, 32)
	if core.KeyID("SPHINCS+-SHA2-128s-simple", pub) == core.KeyID("SPHINCS+-SHAKE-128s-simple", pub) {
		t.Fatal("one id for one key under two schemes")
	}
}

func TestIdentityAddressEqualsCommon(t *testing.T) {
	var a, b common.Address
	a.Init(rnd(t, 20))
	b.Init(rnd(t, 20))
	if got := core.IdentityAddress(addr20(a), addr20(b)); got != addr20(common.IdentityAddress(a, b)) {
		t.Fatal("identity address differs")
	}
	if core.IdentityAddress(addr20(a), addr20(b)) == core.IdentityAddress(addr20(b), addr20(a)) {
		t.Fatal("the order must matter")
	}
}

func TestSigningMessageEqualsCommon(t *testing.T) {
	common.SetChainTagForTest(t, testTag)
	h := rnd(t, 32)
	want, err := common.SigningMessage(common.KindTx, h)
	if err != nil {
		t.Fatal(err)
	}
	if got := core.SigningMessage(core.KindTx, testTag, h); !bytes.Equal(got, want) {
		t.Fatal("signing message differs")
	}
}

func TestRecipientRefusal(t *testing.T) {
	var sender, other common.Address
	sender.Init(rnd(t, 20))
	other.Init(rnd(t, 20))
	refused := map[string]common.Address{
		"bind": common.RecoveryBindAddress, "reveal": common.RecoveryRevealAddress,
		"commit": common.RecoveryCommitAddress, "keyreg": common.KeyRegisterAddress,
		"zero": {}, "self": sender,
	}
	for _, id := range []int16{1, 255, 256, 511, 513, 1000, 32767} {
		a := common.GetDelegatedAccountAddress(id)
		if _, err := account.IntDelegatedAccountFromAddress(a); err != nil {
			t.Fatal(id, err)
		}
		refused["delegated"+string(rune('a'+id%26))+a.GetHex()[:4]] = a
	}
	for name, a := range refused {
		if core.RecipientRefusal(addr20(a), addr20(sender)) == "" {
			t.Errorf("%s (%s) is allowed as a recipient", name, a.GetHex())
		}
	}
	for _, a := range []common.Address{common.RecoveryBindAddress, common.RecoveryRevealAddress, common.RecoveryCommitAddress, common.KeyRegisterAddress} {
		if !common.IsRecoveryAddress(a) {
			t.Fatal("test table out of date")
		}
	}
	if r := core.RecipientRefusal(addr20(other), addr20(sender)); r != "" {
		t.Fatal("an ordinary address is refused:", r)
	}
	// Delegated ids are unsigned 16 bit in the address: one above int16 too.
	var high [20]byte
	high[0], high[1] = 0xFF, 0xFE
	if core.RecipientRefusal(high, addr20(sender)) == "" {
		t.Fatal("delegated id 65534 is allowed")
	}
}

func TestParseHexAddress(t *testing.T) {
	var a common.Address
	a.Init(rnd(t, 20))
	got, err := core.ParseHexAddress(a.GetHex())
	if err != nil || got != addr20(a) {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "0x" + a.GetHex(), a.GetHex()[:39], a.GetHex() + "0", "zz" + a.GetHex()[2:], " " + a.GetHex(), a.Text()} {
		if _, err := core.ParseHexAddress(bad); err == nil {
			t.Errorf("%q parsed as a stored hex address", bad)
		}
	}
}

// A long amount is refused before it is converted, and leading zeros still do
// not count - as in common.ParseUnits.
func TestParseLongAmount(t *testing.T) {
	zeros := strings.Repeat("0", 1_000_000)
	for _, text := range []string{strings.Repeat("9", 1_000_000), zeros, zeros + "12.5", "92233720368.54775807",
		"92233720368.54775808", "9999999999999999999", "10000000000000000000"} {
		got, err := core.ParseAmount(text)
		want, wantErr := common.ParseUnits(text, 8)
		if got != want || (err == nil) != (wantErr == nil) {
			t.Errorf("%d characters: %d, %v; the node says %d, %v", len(text), got, err, want, wantErr)
		}
	}
}

func TestParseAmount(t *testing.T) {
	for _, text := range []string{"1", "0.00000001", "92233720368.54775807", "0", "007.5", "1.50"} {
		want, werr := common.ParseUnits(text, 8)
		got, err := core.ParseAmount(text)
		if werr != nil || err != nil || got != want {
			t.Errorf("%q: got %d %v, the node %d %v", text, got, err, want, werr)
		}
	}
	for _, text := range []string{"1.123456789", "1e3", "-1", "1,5", "", "92233720368.54775808", " 1", "1 ", ".5", "5.", "+1", "1.2.3", "٣"} {
		_, werr := common.ParseUnits(text, 8)
		_, err := core.ParseAmount(text)
		if err == nil || werr == nil {
			t.Errorf("%q: core err %v, node err %v - both must refuse", text, err, werr)
		}
	}
}

func TestFormatAmount(t *testing.T) {
	for units, want := range map[int64]string{150000000: "1.5", 1: "0.00000001", 0: "0", 100000000: "1", 9223372036854775807: "92233720368.54775807", 1234500: "0.012345"} {
		if got := core.FormatAmount(units); got != want {
			t.Errorf("%d: %q, want %q", units, got, want)
		}
		if back, err := core.ParseAmount(want); err != nil || back != units {
			t.Errorf("%q does not parse back", want)
		}
	}
}

func TestNewNetwork(t *testing.T) {
	n, err := core.NewNetwork(testTag[:], 23, common.SigName(), common.SigName2(), false, 0)
	if err != nil {
		t.Fatal(err)
	}
	if n.Primary.PubKeyLen != common.PubKeyLength() || n.Primary.SigLen != common.SignatureLength() ||
		n.Secondary.PubKeyLen != common.PubKeyLength2() || n.Secondary.SigLen != common.SignatureLength2() {
		t.Fatalf("scheme lengths differ from the node's: %+v", n)
	}
	if n.MaxGasPrice != 100000 || n.ChainID != 23 || n.ChainTag != testTag {
		t.Fatalf("%+v", n)
	}
}

func TestNewNetworkRefusals(t *testing.T) {
	ok := func(tag []byte, id int64, p, s string) error {
		_, err := core.NewNetwork(tag, id, p, s, false, 10)
		return err
	}
	if ok(testTag[:31], 23, common.SigName(), common.SigName2()) == nil {
		t.Error("a 31-byte chain tag")
	}
	if ok(make([]byte, 32), 23, common.SigName(), common.SigName2()) == nil {
		t.Error("the zero chain tag")
	}
	for _, id := range []int64{0, -1, 32768} {
		if ok(testTag[:], id, common.SigName(), common.SigName2()) == nil {
			t.Error("chain id", id)
		}
	}
	if ok(testTag[:], 23, "SPHINCS+-SHA2-128f-simple", common.SigName2()) == nil {
		t.Error("a scheme outside the protocol's list")
	}
	if ok(testTag[:], 23, "no-such-scheme", common.SigName2()) == nil {
		t.Error("an unknown scheme")
	}
	if ok(testTag[:], 23, common.SigName(), common.SigName()) == nil {
		t.Error("one scheme in both slots")
	}
	var e *core.Error
	err := ok(testTag[:31], 23, common.SigName(), common.SigName2())
	if !asError(err, &e) || e.Code != core.CodeNetworkInvalid {
		t.Errorf("code: %v", err)
	}
}

// Since protocol 3G-1 a key is identified by its scheme's NAME: two schemes
// of one public-key length may hold the two slots (the SPHINCS+ pair, 32-byte
// keys both; Dilithium2 and ML-DSA-44). The phone refused such a network, so
// after a vote for one every phone wallet stopped (review 2026-12-18).
func TestNewNetworkTakesTwoSchemesOfOneKeyLength(t *testing.T) {
	for _, pair := range [][2]string{
		{"SPHINCS+-SHA2-128s-simple", "SPHINCS+-SHAKE-128s-simple"},
		{"Dilithium2", "ML-DSA-44"},
	} {
		n, err := core.NewNetwork(testTag[:], 23, pair[0], pair[1], false, 10)
		if err != nil {
			t.Errorf("%s / %s: %v", pair[0], pair[1], err)
			continue
		}
		if n.Primary.PubKeyLen != n.Secondary.PubKeyLen {
			t.Errorf("%s / %s: the test needs schemes of one key length", pair[0], pair[1])
		}
	}
}
