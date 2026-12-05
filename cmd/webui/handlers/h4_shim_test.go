package handlers

import (
	"net/http"
	"net/http/httptest"

	"github.com/qwid-org/qwid-node/wallet"
)

// Test shims over the package's wallet publication, so the H4 tests read the
// same before and after the fix.

// testInstallWallet publishes wl without a session (test setup only).
func testInstallWallet(wl *wallet.Wallet) {
	walletMu.Lock()
	mainWallet.Store(wl)
	walletMu.Unlock()
}

func testCurrentWallet() *wallet.Wallet { return currentWallet() }

// testReplaceWallet does what LoadWallet/CreateWallet do once the new wallet
// is decrypted: publish it and start its session. It acts for the session
// being replaced (the same browser), so the live-session check passes.
func testReplaceWallet(wl *wallet.Wallet) {
	r := httptest.NewRequest("POST", "/api/wallet/load", nil)
	sessionMu.RLock()
	tok := sessionToken
	sessionMu.RUnlock()
	r.AddCookie(&http.Cookie{Name: sessionCookieName, Value: tok})
	publishWallet(httptest.NewRecorder(), r, wl)
}

// testKeysPresent reports whether wl still holds usable keys, read under the
// wallet lock so it is ordered after any retirement (which wipes under the
// write lock).
func testKeysPresent(wl *wallet.Wallet) bool {
	walletMu.RLock()
	defer walletMu.RUnlock()
	return wl.Check() || wl.Check2()
}
