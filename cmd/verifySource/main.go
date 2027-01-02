// Command verifySource checks that a Solidity file is the source of a deployed
// contract and writes what the explorer shows for it
// (docs/explorer-verified-source.md).
package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/qwid-org/qwid-node/cmd/explorer/handlers"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/contracttool"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

func main() {
	txHash := flag.String("tx", "", "hash of the transaction that deployed the contract")
	name := flag.String("contract", "", "the contract's name, when the file holds several")
	node := flag.String("node", "127.0.0.1", "the node to ask")
	out := flag.String("out", "", "directory to write to: the explorer's EXPLORER_SOURCE_DIR")
	allowNonASCII := flag.Bool("allow-non-ascii", false, "publish a source with characters outside ASCII, whose lines you have read")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: verifySource -tx <deployment hash> [-contract Name] [-node IP] [-allow-non-ascii] -out <dir> <file.sol>")
		flag.PrintDefaults()
	}
	flag.Parse()
	hash, err := hex.DecodeString(*txHash)
	if err != nil || len(hash) != common.HashLength || *out == "" || flag.NArg() != 1 {
		flag.Usage()
		os.Exit(2)
	}
	path, err := verify(*node, hash, *name, *out, flag.Arg(0), *allowNonASCII)
	if err != nil {
		fmt.Fprintln(os.Stderr, "NOT verified, nothing written:", err)
		os.Exit(1)
	}
	fmt.Println("source verified:", path)
}

func verify(node string, hash []byte, name, dir, file string, allowNonASCII bool) (string, error) {
	source, err := readSource(file)
	if err != nil {
		return "", err
	}
	go clientrpc.ConnectRPC(node)
	// The node's schemes, as the explorer takes them: a transaction is decoded
	// under them.
	for i := 0; ; i++ {
		if err = handlers.SyncEncryptionFromNode(); err == nil {
			break
		}
		if i == 10 {
			return "", err
		}
		time.Sleep(500 * time.Millisecond)
	}
	tx, err := deployment(hash, clientrpc.Call(handlers.SignMessage(append([]byte("DETS"), hash...))))
	if err != nil {
		return "", err
	}
	v, err := contracttool.VerifySource(tx, source, name)
	if err != nil {
		return "", err
	}
	if odd := contracttool.NonASCIILines(source); len(odd) > 0 {
		for _, l := range odd {
			fmt.Fprintln(os.Stderr, "  "+l)
		}
		if !allowNonASCII {
			return "", errors.New("the code matches, but the lines above hold characters that may look like others: read them, then add -allow-non-ascii")
		}
	}
	return write(dir, v)
}

func readSource(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, contracttool.MaxSourceBytes+1)) // Compile refuses the longer one
	return string(b), err
}

// deployment reads the node's DETS reply for hash: a transaction in a block,
// since only a block writes its outcome and contract address.
func deployment(hash, reply []byte) (tx transactionsDefinition.Transaction, err error) {
	loc, err := common.DETSLocation(reply)
	if err != nil {
		return tx, err
	}
	if loc == "" {
		return tx, errors.New("the node does not know this transaction")
	}
	if loc != "confirmed_db" {
		return tx, fmt.Errorf("the transaction is not confirmed (%s)", loc)
	}
	tx, _, err = tx.GetFromBytes(reply[3+len(loc):])
	if err == nil && !bytes.Equal(tx.Hash.GetBytes(), hash) {
		err = errors.New("the node answered another transaction")
	}
	return tx, err
}

// write puts v into dir under the contract's address, whole or not at all.
func write(dir string, v contracttool.VerifiedSource) (string, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	if b.Len() > contracttool.MaxVerifiedBytes {
		return "", errors.New("the source and ABI are too large for the explorer")
	}
	f, err := os.CreateTemp(dir, ".verify-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name()) // gone already once renamed
	_, err = f.Write(b.Bytes())
	// The explorer may run as another user.
	err = errors.Join(err, f.Chmod(0o644), f.Sync(), f.Close())
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, v.Address+".json")
	return path, os.Rename(f.Name(), path)
}
