package qtwidgets

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
	"os"
)

// SignMessage builds an RPC request signed, where the operation needs it,
// by MainWallet. A request that carries a chain signature is built only once
// the process holds its node's ChainTag (clientrpc.SignRequest); otherwise
// nothing is sent and the reply says why.
func SignMessage(line []byte) []byte {
	return clientrpc.SignRequest(MainWallet, line)
}

// signTxForNode signs tx with MainWallet only while the process holds the
// ChainTag of its node's network (stage 2A): not fetched yet (node
// unreachable) or the node now serves another network is an error to show.
func signTxForNode(tx *transactionsDefinition.Transaction, primary bool) error {
	if err := clientrpc.EnsureChainTag(); err != nil {
		return err
	}
	return tx.SignTx(MainWallet, primary)
}

func StoreWalletNewGenerated(w *wallet.Wallet) error {
	if err != nil {
		logger.GetLogger().Printf("Can not create wallet. Error %v", err)
	}
	folderPath := w.HomePath
	err = os.MkdirAll(w.HomePath, 0700) // CW-H3: owner-only; matches StoreJSON's 0700 (MkdirAll won't chmod an existing dir)
	if err != nil {
		logger.GetLogger().Fatal(err)
	}
	fileInfo, err := os.Stat(folderPath)
	if err != nil {
		return fmt.Errorf("Error getting folder info: %v", err)
	}
	// Get the folder permissions
	permissions := fileInfo.Mode().Perm()
	fmt.Printf("Folder permissions: %v\n", permissions)
	// Check if the current user has read, write, and execute permissions
	hasReadPermission := permissions&0400 != 0
	hasWritePermission := permissions&0200 != 0
	hasExecutePermission := permissions&0100 != 0
	fmt.Printf("Read permission: %v\n", hasReadPermission)
	fmt.Printf("Write permission: %v\n", hasWritePermission)
	fmt.Printf("Execute permission: %v\n", hasExecutePermission)

	err = w.StoreJSON()
	if err != nil {
		return err
	}
	return nil
}

func SetCurrentEncryptions() (string, string, error) {
	clientrpc.InRPC <- SignMessage([]byte("ENCR"))
	var reply []byte
	reply = <-clientrpc.OutRPC
	if bytes.Equal(reply, []byte("Timeout")) {
		return "", "", fmt.Errorf("timout")
	}
	enc1b, left, err := common.BytesWithLenToBytes(reply)
	if err != nil {
		return "", "", err
	}
	enc2b, left, err := common.BytesWithLenToBytes(left)
	if err != nil {
		return "", "", err
	}
	enc1, err := blocks.FromBytesToEncryptionConfig(enc1b, true)
	if err != nil {
		return "", "", err
	}
	common.SetEncryption(enc1.SigName, enc1.PubKeyLength, enc1.PrivateKeyLength, enc1.SignatureLength, enc1.IsPaused, true)
	enc2, err := blocks.FromBytesToEncryptionConfig(enc2b, false)
	if err != nil {
		return "", "", err
	}
	common.SetEncryption(enc2.SigName, enc2.PubKeyLength, enc2.PrivateKeyLength, enc2.SignatureLength, enc2.IsPaused, false)
	// The chain's attestation parameters follow: without them blocks of a
	// chain with attestations on do not decode here.
	if err := common.ApplyChainParams(left); err != nil {
		return "", "", err
	}
	return enc1.SigName, enc2.SigName, nil
}

// registrationSignPrimaryGUI picks which key must SIGN a key-carrying
// registration transaction: the enclosed key itself when nothing is registered
// (bootstrap), a REGISTERED key otherwise (wallet.RegistrationSigningPrimary;
// incident 2026-09-08). Falls back to defaultPrimary when the node cannot
// answer the PUBA query.
func registrationSignPrimaryGUI(registerPrimary, defaultPrimary bool) bool {
	clientrpc.InRPC <- SignMessage(append([]byte("PUBA"), MainWallet.MainAddress.GetBytes()...))
	reply := <-clientrpc.OutRPC
	if bytes.Equal(reply, []byte("Timeout")) {
		logger.GetLogger().Println("could not ask the node which keys are registered; signing registration with the default key")
		return defaultPrimary
	}
	var resp struct {
		HasPrimary   bool `json:"hasPrimary"`
		HasSecondary bool `json:"hasSecondary"`
	}
	if err := json.Unmarshal(reply, &resp); err != nil {
		logger.GetLogger().Println("could not read the registered-key reply; signing registration with the default key:", err)
		return defaultPrimary
	}
	chosen := wallet.RegistrationSigningPrimary(resp.HasPrimary, resp.HasSecondary, registerPrimary, defaultPrimary)
	if chosen != defaultPrimary {
		logger.GetLogger().Printf("registration transaction will be signed with the %s key (registered: primary=%v secondary=%v)",
			map[bool]string{true: "primary", false: "secondary"}[chosen], resp.HasPrimary, resp.HasSecondary)
	}
	return chosen
}

// openingCommitmentsGUI mirrors the webui's openingCommitments: the account's
// opening registration points at the spare key's address and carries C_0.
// An error when the recovery commitment of a phrase wallet cannot be derived:
// the caller sends nothing (stage 2A, GENESIS-02).
func openingCommitmentsGUI(registerPrimary bool) (spare common.Address, recovery []byte, ok bool, err error) {
	clientrpc.InRPC <- SignMessage(append([]byte("PUBA"), MainWallet.MainAddress.GetBytes()...))
	return openingCommitmentsFromPUBA(MainWallet, <-clientrpc.OutRPC, registerPrimary)
}

// openingCommitmentsFromPUBA is openingCommitmentsGUI on the node's PUBA
// reply; an error when the reply does not parse - the node did not say which
// keys are registered, and a plain self-registration would open the account
// without its commitments.
func openingCommitmentsFromPUBA(w *wallet.Wallet, reply []byte, registerPrimary bool) (spare common.Address, recovery []byte, ok bool, err error) {
	keys, perr := wallet.ParsePUBA(reply)
	if perr != nil {
		if len(reply) > 80 {
			reply = reply[:80]
		}
		return common.Address{}, nil, false, fmt.Errorf("node did not answer which keys are registered - try again (%q)", reply)
	}
	if keys.HasCommitments() {
		return common.Address{}, nil, false, nil
	}
	// The opening names the other identity key as its partner (stage 2B,
	// wallet.OpeningData); the key it encloses is the one in registerPrimary's
	// slot, which must be one the address commits to.
	key, partner, rec, err := w.OpeningData(!registerPrimary)
	if err != nil {
		return common.Address{}, nil, false, err
	}
	if key.Primary != registerPrimary {
		return common.Address{}, nil, false, fmt.Errorf("the wallet's %s key is not one its address commits to; "+
			"register the other key", map[bool]string{true: "primary", false: "secondary"}[registerPrimary])
	}
	if rec != nil {
		recovery = rec.GetBytes()
	}
	return partner, recovery, true, nil
}

// sendRefusalGUI reports why consensus would refuse tx because of the sender's
// keys (dual-key rule, paused-scheme rule; wallet.SendRefusal), or "" — also
// when the node cannot say which keys are registered, leaving it to consensus.
func sendRefusalGUI(tx *transactionsDefinition.Transaction, signPrimary bool) string {
	clientrpc.InRPC <- SignMessage(append([]byte("PUBA"), MainWallet.MainAddress.GetBytes()...))
	keys, err := wallet.ParsePUBA(<-clientrpc.OutRPC)
	if err != nil {
		return ""
	}
	signingPaused := (signPrimary && common.IsPaused()) || (!signPrimary && common.IsPaused2())
	return wallet.SendRefusal(keys, len(tx.TxData.Pubkey.GetBytes()) > 0, tx.IsKeyRegistration(), signingPaused)
}
