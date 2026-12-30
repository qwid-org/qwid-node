// Command tool is the client side of cmd/api's end-to-end run (../run.sh): it
// makes a wallet file, signs a transfer offline - as a wallet on a phone
// would, knowing only what /v1/network told it - and speaks HTTP for
// containers that have no curl.
//
//	tool mkwallet <password> [number]              wallet 0 (or number) under $HOME/.qwid/wallet
//	tool sign <password> <chainTag> <chainId> <height> <recipient> <amount>   prints "HASH <hex>" and "RAW <hex>"
//	tool get <url>
//	tool post <url> <json>
package main

import (
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

func fail(v ...any) {
	fmt.Fprintln(os.Stderr, append([]any{"tool:"}, v...)...)
	os.Exit(1)
}

func mkwallet(password string, number uint8) {
	w := wallet.EmptyWallet(number, common.SigName(), common.SigName2())
	w.SetPassword(password)
	w.Iv = wallet.GenerateNewIv()
	if err := w.EnableFileRecovery(); err != nil {
		fail(err)
	}
	if err := w.GenerateIdentityAccounts(); err != nil {
		fail(err)
	}
	if err := os.MkdirAll(os.Getenv("HOME")+common.DefaultWalletHomePath, 0o700); err != nil {
		fail(err)
	}
	if err := w.StoreJSON(); err != nil {
		fail(err)
	}
	fmt.Println("\nADDRESS", w.MainAddress.GetHex())
}

func sign(password, tagHex, idText, heightText, recipientHex, amountText string) {
	var tag [32]byte
	if b, err := hex.DecodeString(tagHex); err != nil || len(b) != 32 {
		fail("chain tag:", tagHex)
	} else {
		copy(tag[:], b)
	}
	if err := common.SetChainTag(tag); err != nil {
		fail(err)
	}
	id, err := strconv.ParseInt(idText, 10, 16)
	if err != nil || id <= 0 {
		fail("chain ID:", idText)
	}
	common.SetChainID(int16(id))
	height, err := strconv.ParseInt(heightText, 10, 64)
	if err != nil {
		fail(err)
	}
	amount, err := strconv.ParseInt(amountText, 10, 64)
	if err != nil {
		fail(err)
	}
	var recipient common.Address
	if b, err := hex.DecodeString(recipientHex); err != nil || len(b) != 20 {
		fail("recipient:", recipientHex)
	} else {
		copy(recipient.ByteValue[:], b)
	}
	w, err := wallet.LoadJSON(0, password, common.SigName(), common.SigName2())
	if err != nil {
		fail(err)
	}
	t := transactionsDefinition.Transaction{
		TxData: transactionsDefinition.TxData{Recipient: recipient, Amount: amount},
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: w.MainAddress,
			SendingTime: common.GetCurrentTimeStampInSecond(), Nonce: time.Now().UnixNano() % 65000},
		Height:   height,
		GasPrice: 10,
	}
	t.GasUsage = t.GasUsageEstimate()
	if err := t.CalcHashAndSet(); err != nil {
		fail(err)
	}
	if err := t.SignTx(w, true); err != nil {
		fail(err)
	}
	// The node packages print their configuration to stdout at start: every
	// answer starts on a line of its own.
	fmt.Println("\nHASH", hex.EncodeToString(t.Hash[:]))
	fmt.Println("RAW", hex.EncodeToString(t.GetBytes()))
}

func request(method, url, body string) {
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		fail(err)
	}
	c := http.Client{Timeout: 20 * time.Second}
	resp, err := c.Do(req)
	if err != nil {
		fail(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	fmt.Printf("\nHTTP %d %s\n", resp.StatusCode, strings.TrimSpace(string(b)))
}

func main() {
	logger.InitLogger()
	a := os.Args[1:]
	switch {
	case len(a) == 2 && a[0] == "mkwallet":
		mkwallet(a[1], 0)
	case len(a) == 3 && a[0] == "mkwallet":
		n, err := strconv.ParseUint(a[2], 10, 8)
		if err != nil {
			fail("wallet number:", a[2])
		}
		mkwallet(a[1], uint8(n))
	case len(a) == 7 && a[0] == "sign":
		sign(a[1], a[2], a[3], a[4], a[5], a[6])
	case len(a) == 2 && a[0] == "get":
		request("GET", a[1], "")
	case len(a) == 3 && a[0] == "post":
		request("POST", a[1], a[2])
	default:
		fail("usage: mkwallet <password> [number] | sign <password> <chainTag> <chainId> <height> <recipient> <amount> | get <url> | post <url> <json>")
	}
}
