package qtwidgets

import (
	"bytes"
	"fmt"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/keyactions"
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
	// Stage 3E section 6: nothing is signed after a known-answer failure of
	// this process's liboqs, until it is restarted (wallet.Sign refuses too).
	if err := oqs.KnownAnswerRefusal(); err != nil {
		return err
	}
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
	enc2, err := blocks.FromBytesToEncryptionConfig(enc2b, false)
	if err != nil {
		return "", "", err
	}
	// Stage 3E section 6: the node's schemes pass their known answers
	// (memoised) before either is installed. A failure installs nothing and
	// leaves the sticky refusal (oqs.KnownAnswerRefusal): the process stays
	// up for read-only views and signs nothing until restarted.
	if err := oqs.EnsureSchemesInForce(enc1.SigName, enc2.SigName); err != nil {
		return "", "", err
	}
	common.SetEncryption(enc1.SigName, enc1.PubKeyLength, enc1.PrivateKeyLength, enc1.SignatureLength, enc1.IsPaused, true)
	common.SetEncryption(enc2.SigName, enc2.PubKeyLength, enc2.PrivateKeyLength, enc2.SignatureLength, enc2.IsPaused, false)
	// The chain's attestation parameters follow: without them blocks of a
	// chain with attestations on do not decode here.
	if err := common.ApplyChainParams(left); err != nil {
		return "", "", err
	}
	return enc1.SigName, enc2.SigName, nil
}

// sendRefusalGUI reports why consensus would refuse tx because of the sender's
// keys (dual-key rule, paused-scheme rule; wallet.SendRefusal), or "" — also
// when the node cannot say which keys are registered, leaving it to consensus.
func sendRefusalGUI(tx *transactionsDefinition.Transaction, signPrimary bool) string {
	keys, err := wallet.ParsePUBA(nodeCall(keyactions.PUBARequest(MainWallet)))
	if err != nil {
		return tx.WalletShape().FieldRefusal()
	}
	signingPaused := (signPrimary && common.IsPaused()) || (!signPrimary && common.IsPaused2())
	return wallet.SendRefusal(keys, len(tx.TxData.Pubkey.GetBytes()) > 0, tx.IsKeyRegistration(), signingPaused,
		tx.CommitmentOptData(), wallet.CommittedSpareRegistration(keys, tx.TxData.Pubkey, tx.IsPureRegistration()), tx.WalletShape())
}

// encryptionErrorText is what the wallet shows when it cannot take the
// node's schemes: the known-answer refusal's operator step (stage 3E section
// 6) when that is why, else the generic text.
func encryptionErrorText(err error) string {
	if r := oqs.KnownAnswerRefusal(); r != nil {
		return r.Error()
	}
	return "error with retrieving current encryption"
}
