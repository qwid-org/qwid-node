// Package desktop hosts the local wallet in Qt. Recovery words only cross
// the in-process native dialog boundary.
package desktop

/*
#cgo pkg-config: Qt5WebEngineWidgets
#cgo CXXFLAGS: -std=c++17 -fPIC
#include <stdlib.h>
#ifdef __cplusplus
extern "C"
#endif
void runWalletWindow(char *url);
*/
import "C"

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"github.com/qwid-org/qwid-node/cmd/webui/handlers"
	"github.com/qwid-org/qwid-node/wallet"
)

func Run(url string) {
	address := C.CString(url)
	defer C.free(unsafe.Pointer(address))
	C.runWalletWindow(address)
}

//export generateWords
func generateWords(result **C.char) *C.char {
	words, err := wallet.NewMnemonic24()
	if err != nil {
		return C.CString(err.Error())
	}
	defer wallet.ZeroBytes(words)
	*result = C.CString(string(words))
	return nil
}

//export readWords
func readWords(number C.int, password *C.char, result **C.char) *C.char {
	words, err := readWalletWords(uint8(number), C.GoString(password))
	if err != nil {
		return C.CString(err.Error())
	}
	*result = C.CString(words)
	return nil
}

func readWalletWords(number uint8, password string) (string, error) {
	// Loading a wallet for signing can migrate and rewrite its file. Showing
	// words only needs its encrypted phrase and password-derived key.
	w := wallet.EmptyWallet(number, "", "")
	data, err := os.ReadFile(filepath.Join(w.HomePath, fmt.Sprintf("wallet%d.json", number)))
	if err != nil {
		return "", err
	}
	if err := json.Unmarshal(data, &w); err != nil {
		return "", err
	}
	defer w.Wipe()
	w.SetPassword(password)
	return w.GetMnemonicWords(true)
}

//export saveWords
func saveWords(number C.int, password, phrase *C.char, result **C.char) *C.char {
	first, second, err := handlers.SetCurrentEncryptions()
	if err != nil {
		return C.CString("Cannot read the active signature schemes from the node: " + err.Error())
	}
	address, err := saveWalletWords(uint8(number), C.GoString(password), C.GoString(phrase), first, second)
	if err != nil {
		return C.CString(err.Error())
	}
	*result = C.CString(address)
	return nil
}

func saveWalletWords(number uint8, password, phrase, first, second string) (string, error) {
	if err := wallet.ValidatePasswordStrength(password); err != nil {
		return "", err
	}
	w := wallet.EmptyWallet(number, first, second)
	defer w.Wipe()
	w.SetPassword(password)
	w.Iv = wallet.GenerateNewIv()
	words := []byte(strings.Join(strings.Fields(phrase), " "))
	defer wallet.ZeroBytes(words)
	if err := w.SetMnemonic(words); err != nil {
		return "", err
	}
	if err := w.GenerateIdentityAccounts(); err != nil {
		return "", err
	}
	if err := w.StoreNewJSON(); err != nil {
		if errors.Is(err, os.ErrExist) {
			return "", fmt.Errorf("wallet %d already exists; choose an unused wallet number", number)
		}
		return "", err
	}
	return w.MainAddress.GetHex(), nil
}
