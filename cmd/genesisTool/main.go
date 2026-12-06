// genesisTool prepares a new genesis config (docs/genesis-procedure.md).
//
//	go run ./cmd/genesisTool keys [-wallet N] [-out file]
//	    Prints the identity address and both public keys of wallet N (hex), as
//	    the staking-entry fields "account", "pub_key" and "pub_key_2" (for the
//	    operator: operator_pub_key and operator_pub_key_2). Each operator runs
//	    it and sends the output to the chain owner.
//
//	go run ./cmd/genesisTool sign -genesis file [-wallet N] [-out file]
//	    Signs every genesis transaction and then the header with the operator's
//	    wallet N, and writes the signed config (in place unless -out). Prints
//	    the network's ChainTag.
//
//	go run ./cmd/genesisTool tag -genesis file
//	    Prints the ChainTag of a config: every operator's copy must give the
//	    same one.
//
// No node and no database: keys and sign read the wallet file under
// ~/.qwid/wallet and ask for its password.
package main

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/genesis"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/wallet"
	"golang.org/x/term"
)

func usage() {
	fmt.Fprintln(os.Stderr, "usage: genesisTool keys [-wallet N] [-out file]")
	fmt.Fprintln(os.Stderr, "       genesisTool sign -genesis file [-wallet N] [-out file]")
	fmt.Fprintln(os.Stderr, "       genesisTool tag -genesis file")
	os.Exit(2)
}

func main() {
	logger.InitLogger()
	defer logger.CloseLogger()
	if len(os.Args) < 2 {
		usage()
	}
	fs := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	walletNum := fs.Uint("wallet", 0, "wallet number (0-255)")
	out := fs.String("out", "", "output file")
	genesisPath := fs.String("genesis", "", "genesis config file")
	if err := fs.Parse(os.Args[2:]); err != nil || *walletNum > 255 {
		usage()
	}
	var err error
	switch os.Args[1] {
	case "keys":
		err = runKeys(uint8(*walletNum), *out)
	case "sign":
		if *genesisPath == "" {
			usage()
		}
		dst := *out
		if dst == "" {
			dst = *genesisPath
		}
		err = runSign(*genesisPath, dst, uint8(*walletNum))
	case "tag":
		if *genesisPath == "" {
			usage()
		}
		var tag [32]byte
		if tag, err = genesis.ChainTagFromFile(*genesisPath); err == nil {
			fmt.Printf("chain tag: %x\n", tag)
		}
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "genesisTool:", err)
		os.Exit(1)
	}
}

func runKeys(n uint8, out string) error {
	w, err := promptWallet(n)
	if err != nil {
		return err
	}
	k, err := keysOf(w)
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(k, "", "    ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if out == "" {
		_, err = os.Stdout.Write(b)
		return err
	}
	if err := os.WriteFile(out, b, 0o644); err != nil {
		return err
	}
	fmt.Printf("identity %s: keys written to %s\n", k.Account, out)
	return nil
}

func runSign(in, out string, n uint8) error {
	w, err := promptWallet(n)
	if err != nil {
		return err
	}
	tag, err := signFile(in, out, w)
	if err != nil {
		return err
	}
	fmt.Printf("signed config written to %s\nchain tag: %x\n", out, tag)
	return nil
}

// genesisKeys is what an operator sends the chain owner: the fields of its
// staking entry. The operator of the genesis puts PubKey and PubKey2 into
// operator_pub_key and operator_pub_key_2 as well.
type genesisKeys struct {
	Account string `json:"account"`
	PubKey  string `json:"pub_key"`
	PubKey2 string `json:"pub_key_2"`
}

// keysOf is w's genesis entry: its two public keys and the identity they
// make, which must be the wallet's address.
func keysOf(w *wallet.Wallet) (genesisKeys, error) {
	k := genesisKeys{
		PubKey:  hex.EncodeToString(w.Account1.PublicKey.GetBytes()),
		PubKey2: hex.EncodeToString(w.Account2.PublicKey.GetBytes()),
	}
	id, err := genesis.IdentityFromKeys(k.PubKey, k.PubKey2)
	if err != nil {
		return genesisKeys{}, fmt.Errorf("wallet %d: %w", w.WalletNumber, err)
	}
	if id.ByteValue != w.MainAddress.ByteValue {
		return genesisKeys{}, fmt.Errorf("wallet %d: its address %s is not the identity %s of its two keys",
			w.WalletNumber, w.MainAddress.GetHex(), id.GetHex())
	}
	k.Account = id.GetHex()
	return k, nil
}

// signFile signs the config at in with the operator's wallet w
// (genesis.SignConfig) and writes it to out. The file is written as Go
// marshals the config; the ChainTag does not depend on the formatting.
func signFile(in, out string, w *wallet.Wallet) ([32]byte, error) {
	raw, err := os.ReadFile(in)
	if err != nil {
		return [32]byte{}, err
	}
	var g genesis.Genesis
	if err := json.Unmarshal(raw, &g); err != nil {
		return [32]byte{}, fmt.Errorf("cannot decode %s: %w", in, err)
	}
	tag, err := genesis.SignConfig(&g, w)
	if err != nil {
		return [32]byte{}, err
	}
	b, err := json.MarshalIndent(g, "", "    ")
	if err != nil {
		return [32]byte{}, err
	}
	b = append(b, '\n')
	if err := writeFileAtomic(out, b); err != nil {
		return [32]byte{}, err
	}
	if fileTag, err := genesis.ChainTagFromFile(out); err != nil || fileTag != tag {
		return [32]byte{}, fmt.Errorf("the written config gives chain tag %x, signed for %x (%v)", fileTag, tag, err)
	}
	return tag, nil
}

func writeFileAtomic(path string, b []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".genesis-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func promptWallet(n uint8) (*wallet.Wallet, error) {
	fmt.Fprintf(os.Stderr, "Password for wallet %d: ", n)
	pass, err := readPassword()
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return nil, err
	}
	if len(pass) == 0 {
		return nil, errors.New("empty password")
	}
	return wallet.LoadJSON(n, string(pass), common.SigName(), common.SigName2())
}

// readPassword reads without echo from a terminal, or one line from a pipe.
func readPassword() ([]byte, error) {
	if term.IsTerminal(int(os.Stdin.Fd())) {
		return term.ReadPassword(int(os.Stdin.Fd()))
	}
	line, err := bufio.NewReader(os.Stdin).ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return nil, err
	}
	return bytes.TrimRight(line, "\r\n"), nil
}
