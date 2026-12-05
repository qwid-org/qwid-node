package serverrpc

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/wallet"
)

// AUD-M7: the legacy unnamed CNCL (a bare 32-byte hash) resolves its owner from
// the node's ACTIVE wallet, so it may only be authenticated by that wallet's
// keys - any other local wallet's signature would cancel the active wallet's
// transaction.

func activeWalletWithKeys(t *testing.T, addr common.Address, primary, secondary byte) {
	t.Helper()
	saved := wallet.GetActiveWallet()
	w := &wallet.Wallet{MainAddress: addr}
	w.Account1.PublicKey.ByteValue = []byte{primary}
	w.Account2.PublicKey.ByteValue = []byte{secondary}
	wallet.SetActiveWallet(w)
	t.Cleanup(func() { wallet.SetActiveWallet(saved) })
}

func TestUnnamedCancelAcceptsOnlyTheActiveWalletKeys(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	withStubbedLocalWallets(t, []wallet.WalletPublicKeys{
		{Number: 0, MainAddress: addressEndingIn(1), Primary: []byte{0x01}, Secondary: []byte{0x11}},
		{Number: 10, MainAddress: addressEndingIn(2), Primary: []byte{0x02}, Secondary: []byte{0x12}},
	})
	activeWalletWithKeys(t, addressEndingIn(1), 0x01, 0x11)

	bare := make([]byte, common.HashLength)
	for _, primary := range []bool{true, false} {
		got := candidateVerificationKeys("CNCL", bare, primary)
		if len(got) != 1 {
			t.Fatalf("primary=%v: want exactly the active wallet's key, got %v", primary, firstBytes(got))
		}
		want := byte(0x01)
		if !primary {
			want = 0x11
		}
		if got[0][0] != want {
			t.Fatalf("primary=%v: offered key %x, want %x", primary, got[0][0], want)
		}
	}
}

func TestUnnamedCancelWithoutActiveWalletHasNoKeys(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	withStubbedLocalWallets(t, []wallet.WalletPublicKeys{
		{Number: 10, MainAddress: addressEndingIn(2), Primary: []byte{0x02}},
	})
	saved := wallet.GetActiveWallet()
	wallet.SetActiveWallet(nil)
	t.Cleanup(func() { wallet.SetActiveWallet(saved) })

	if got := candidateVerificationKeys("CNCL", make([]byte, common.HashLength), true); len(got) != 0 {
		t.Fatalf("no active wallet but keys offered: %v", firstBytes(got))
	}
}

func TestNamedCancelKeepsItsAccountBinding(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	registered := make([]byte, common.PubKeyLength(false))
	registered[0] = 0xAB
	withStubbedPubKeyLookup(t, registered, nil)
	withStubbedLocalWallets(t, nil)
	activeWalletWithKeys(t, addressEndingIn(1), 0x01, 0x11)

	payload := append(addressBytesEndingIn(7), make([]byte, common.HashLength)...)
	got := candidateVerificationKeys("CNCL", payload, true)
	if len(got) != 1 || got[0][0] != 0xAB {
		t.Fatalf("named CNCL verified with %v, want the named account's registered key", firstBytes(got))
	}
}
