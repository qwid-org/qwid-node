// Command signSaleRecipient signs a sale delivery challenge with a local QWID wallet.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"os"

	"github.com/qwid-org/qwid-node/internal/salerecipient"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/wallet"
	"golang.org/x/term"
)

func run() error {
	file := flag.String("challenge", "", "downloaded sale challenge JSON")
	out := flag.String("out", "qwid-sale-proof.json", "new file for the public proof")
	number := flag.Uint("wallet", 0, "local wallet number")
	flag.Parse()
	if *number > 255 {
		return errors.New("wallet number must be 0..255")
	}
	data, err := os.ReadFile(*file)
	if err != nil {
		return err
	}
	var c salerecipient.Challenge
	if err = json.Unmarshal(data, &c); err != nil {
		return err
	}
	msg, err := c.Message()
	if err != nil {
		return err
	}
	n := uint8(*number)
	s1, s2, err := wallet.StoredSchemesOfWallet(n)
	if err != nil {
		return err
	}
	if err := oqs.CheckSchemes(os.Stderr, s1, s2); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "Verify the Ethereum payer, sale contract, networks and QWID recipient before signing:\n%s\nEnter local wallet password to approve: ", msg)
	pass, err := term.ReadPassword(int(os.Stdin.Fd()))
	if err != nil {
		return err
	}
	defer clear(pass)
	w, err := wallet.LoadJSON(n, string(pass), s1, s2)
	if err != nil {
		return err
	}
	defer w.Wipe()
	proof, err := c.Sign(w)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(*out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	err = json.NewEncoder(f).Encode(proof)
	closeErr := f.Close()
	return errors.Join(err, closeErr)
}
func main() {
	oqs.RequireLibraryVersion()
	logger.InitLogger()
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
