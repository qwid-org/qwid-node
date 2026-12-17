package handlers

import (
	"bytes"
	"fmt"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
)

func SignMessage(line []byte) []byte {
	line = common.BytesToLenAndBytes(line)
	return line
}

// SyncEncryptionFromNode pulls the chain's current signature-scheme
// configuration from the node and applies it to this process.
//
// The explorer runs as its own process with its own copy of common's encryption
// config, and that copy starts at the build's compiled defaults. Nothing ever
// updated it, so after the chain voted in a different scheme the explorer went
// on decoding blocks and transactions with the wrong key and signature lengths
// and simply stopped working — and restarting it did not help, because it never
// asked the node in the first place.
//
// ENCR needs no wallet, which is why the explorer can call it at all.
func SyncEncryptionFromNode() error {
	reply := clientrpc.Call(SignMessage([]byte("ENCR")))
	if bytes.Equal(reply, []byte("Timeout")) {
		return fmt.Errorf("timeout asking the node for the encryption config")
	}
	enc1b, left, err := common.BytesWithLenToBytes(reply)
	if err != nil {
		return fmt.Errorf("cannot read primary encryption config: %w", err)
	}
	enc2b, left, err := common.BytesWithLenToBytes(left)
	if err != nil {
		return fmt.Errorf("cannot read secondary encryption config: %w", err)
	}
	// The chain's attestation parameters follow the two configs: blocks of a
	// chain with attestations on carry an extra field, and the explorer -
	// which does not read the genesis - read every one of them as malformed.
	if err := common.ApplyChainParams(left); err != nil {
		return fmt.Errorf("cannot read the chain parameters: %w", err)
	}
	enc1, err := blocks.FromBytesToEncryptionConfig(enc1b, true)
	if err != nil {
		return fmt.Errorf("cannot decode primary encryption config: %w", err)
	}
	enc2, err := blocks.FromBytesToEncryptionConfig(enc2b, false)
	if err != nil {
		return fmt.Errorf("cannot decode secondary encryption config: %w", err)
	}
	// A pause or un-pause changes no name: follow it too, or signatures are
	// judged under flags of the day this process started.
	adoptPauseFlags(enc1.SigName, enc1.IsPaused, enc2.SigName, enc2.IsPaused)
	if enc1.SigName == common.SigName() && enc2.SigName == common.SigName2() {
		return nil
	}
	logger.GetLogger().Printf("encryption config changed: primary %s -> %s, secondary %s -> %s",
		common.SigName(), enc1.SigName, common.SigName2(), enc2.SigName)
	common.SetEncryption(enc1.SigName, enc1.PubKeyLength, enc1.PrivateKeyLength, enc1.SignatureLength, enc1.IsPaused, true)
	common.SetEncryption(enc2.SigName, enc2.PubKeyLength, enc2.PrivateKeyLength, enc2.SignatureLength, enc2.IsPaused, false)
	return nil
}

// adoptPauseFlags sets the pause flags the node reports for the schemes this
// process already runs; a scheme that changed is installed whole by the caller.
func adoptPauseFlags(name1 string, paused1 bool, name2 string, paused2 bool) {
	if name1 == common.SigName() && paused1 != common.IsPaused() {
		common.SetIsPaused(paused1, true)
	}
	if name2 == common.SigName2() && paused2 != common.IsPaused2() {
		common.SetIsPaused(paused2, false)
	}
}
