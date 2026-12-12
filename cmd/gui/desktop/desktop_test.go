package desktop

import (
	"os"
	"testing"

	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/internal/testhome"
	"github.com/qwid-org/qwid-node/wallet"
)

func TestMain(m *testing.M) { os.Exit(testhome.Run(m)) }
func TestNativePhraseRoundTrip(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	schemes := oqs.DefaultSchemes()
	words, err := wallet.NewMnemonic24()
	if err != nil {
		t.Fatal(err)
	}
	defer wallet.ZeroBytes(words)
	const password = "local-test-password"
	create := func(n uint8, phrase string) (string, error) {
		return saveWalletWords(n, password, phrase, schemes[0], schemes[1])
	}
	first, err := create(0, string(words))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := create(0, string(words)); err == nil {
		t.Fatal("overwrote existing wallet")
	}
	if _, err := readWalletWords(0, "incorrect"); err == nil {
		t.Fatal("revealed phrase with incorrect password")
	}
	got, err := readWalletWords(0, password)
	if err != nil || got != string(words) {
		t.Fatal("could not recover saved phrase")
	}
	if _, err := create(1, "invalid recovery words"); err == nil {
		t.Fatal("accepted invalid phrase")
	}
	restored, err := create(1, got)
	if err != nil || first != restored {
		t.Fatal("restored address differs", err)
	}
}
