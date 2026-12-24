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
//	    Prints the ChainTag of a config and this binary's protocol digest:
//	    every operator's copy must give the same tag with the same release
//	    binary (the tag covers the binary's protocol constants too).
//
// No node and no database: keys and sign read the wallet file under
// ~/.qwid/wallet and ask for its password.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/genesis"
	"github.com/qwid-org/qwid-node/logger"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/wallet"
	"golang.org/x/term"
)

func usage() {
	fmt.Fprintln(os.Stderr, "usage: genesisTool keys [-wallet N] [-out file]")
	fmt.Fprintln(os.Stderr, "       genesisTool sign -genesis file [-wallet N] [-out file]")
	fmt.Fprintln(os.Stderr, "       genesisTool tag -genesis file")
	fmt.Fprintln(os.Stderr, "       genesisTool tag -node ip   (the tag the running node serves, RPC CHTG; its RPC port must be reachable)")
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
	nodeIP := fs.String("node", "", "node to ask for its chain tag (tag)")
	if err := fs.Parse(os.Args[2:]); err != nil || *walletNum > 255 {
		usage()
	}
	var err error
	if os.Args[1] == "keys" || os.Args[1] == "sign" {
		// Stage 3E section 6: the keys and signatures of a genesis are of the
		// compiled defaults; this liboqs must be the pinned one for them.
		oqs.RequireLibraryVersion()
		oqs.StopProcessOnKnownAnswerFailure()
		oqs.RequireKnownAnswers(oqs.DefaultSchemes()...)
	}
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
		switch {
		case *genesisPath != "" && *nodeIP == "":
			err = printFileTag(os.Stdout, *genesisPath)
		case *nodeIP != "" && *genesisPath == "":
			var tag [32]byte
			if tag, err = nodeChainTag(*nodeIP); err == nil {
				fmt.Printf("chain tag: %x\n", tag)
			}
		default:
			usage()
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
	if warn := nodeWalletWarning(n); warn != "" {
		fmt.Fprintln(os.Stderr, warn)
	}
	b, err := json.MarshalIndent(k, "", "    ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if out == "" {
		// The JSON alone on stdout (it is pasted into genesis.json, which
		// carries hex); the line for the operator on stderr.
		fmt.Fprintln(os.Stderr, keysSummary(k))
		_, err = os.Stdout.Write(b)
		return err
	}
	if err := os.WriteFile(out, b, 0o644); err != nil {
		return err
	}
	fmt.Printf("%s: keys written to %s\n", keysSummary(k), out)
	return nil
}

// keysSummary names the identity of the printed keys as people write an
// address, with the hex that the staking entry's "account" field carries.
func keysSummary(k genesis.WalletKeys) string {
	a, err := common.ParseAddressAny(k.Account)
	if err != nil {
		return "identity " + k.Account
	}
	return "identity " + common.AddressForCopy(a)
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

// keysOf is w's genesis entry (genesis.KeysOfWallet, which the mining
// node's start-up printout uses too).
func keysOf(w *wallet.Wallet) (genesis.WalletKeys, error) { return genesis.KeysOfWallet(w) }

// nodeWalletWarning is printed by keys for a wallet other than 0: the mining
// node signs with wallet 0 unless started with -wallet N, so the keys of another wallet in a genesis config
// are keys the operator's node never uses.
func nodeWalletWarning(n uint8) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("WARNING: these are the keys of wallet %d, but the mining node signs with wallet 0 unless it is started with -wallet N. "+
		"Put them in a genesis config only if the node will run this wallet "+
		"(docs/genesis-procedure.md, step 1).", n)
}

// signFile signs the config at in with the operator's wallet w
// (genesis.SignConfig) and writes it to out. The file is written as Go
// marshals the config; the ChainTag does not depend on the formatting.
func signFile(in, out string, w *wallet.Wallet) ([32]byte, error) {
	raw, err := os.ReadFile(in)
	if err != nil {
		return [32]byte{}, err
	}
	g, err := genesis.DecodeConfigForSigning(raw)
	if err != nil {
		return [32]byte{}, fmt.Errorf("cannot decode %s: %w", in, err)
	}
	tag, err := genesis.SignConfig(&g, w)
	if err != nil {
		return [32]byte{}, err
	}
	// R4-CONSENSUS-05: a config no delegated account can produce block 1
	// under is refused here; the node would start from it and stall at 0.
	common.BlockMutex.Lock()
	err = genesis.ProducerRefusal(g)
	common.BlockMutex.Unlock()
	if err != nil {
		return [32]byte{}, fmt.Errorf("%w; %s is unchanged", err, out)
	}
	b, err := json.MarshalIndent(g, "", "    ")
	if err != nil {
		return [32]byte{}, err
	}
	b = append(b, '\n')
	// The bytes about to replace the file must give the tag just signed for,
	// checked before the input is overwritten.
	if bytesTag, err := chainTagOfBytes(b); err != nil || bytesTag != tag {
		return [32]byte{}, fmt.Errorf("the signed config would give chain tag %x, signed for %x (%v); %s is unchanged", bytesTag, tag, err, out)
	}
	if err := writeFileAtomic(out, b); err != nil {
		return [32]byte{}, err
	}
	return tag, nil
}

// chainTagOfBytes is the ChainTag of a config file's contents, decoded as
// the node decodes genesis.json.
func chainTagOfBytes(b []byte) ([32]byte, error) {
	g, err := genesis.DecodeConfig(b)
	if err != nil {
		return [32]byte{}, err
	}
	return genesis.ChainTagOf(g)
}

// printFileTag prints the ChainTag of the config at path and the protocol
// digest of this binary (stage 3E section 11): a different tag between two
// operators means a different file or a different build.
func printFileTag(w io.Writer, path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	g, err := genesis.DecodeConfig(data)
	if err != nil {
		return err
	}
	tag, err := genesis.ChainTagOf(g)
	if err != nil {
		return err
	}
	pd := g.ProtocolDigest()
	_, err = fmt.Fprintf(w, "chain tag: %x\nprotocol digest: %x\n", tag, pd)
	return err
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
	w, err := wallet.LoadJSON(n, string(pass), common.SigName(), common.SigName2())
	if err != nil {
		return nil, err
	}
	// A wallet file from before identity addresses moves to its identity on
	// this load: say so (stderr - stdout carries the tool's output).
	if m := w.AddressMigration(); m != nil {
		fmt.Fprintln(os.Stderr, m.Notice())
	}
	return w, nil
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

// nodeChainTag asks the node at ip for the chain tag it serves (RPC CHTG,
// through clientrpc as every wallet does): what an operator compares with the
// tag sign printed, without a -log of the node (final fix wave C5).
func nodeChainTag(ip string) ([32]byte, error) {
	go clientrpc.ConnectRPC(ip)
	var err error
	for i := 0; i < 3; i++ { // the first try may come before the connection
		if err = clientrpc.EnsureChainTag(); err == nil {
			return common.ChainTag()
		}
	}
	return [32]byte{}, err
}
