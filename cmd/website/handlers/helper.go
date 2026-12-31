package handlers

import (
	"bytes"
	"fmt"
	"net/http"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/logger"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

// SignMessage builds an RPC request signed, where the operation needs it, by
// the site's node wallet. A request that carries a chain signature is built
// only once the process holds its node's ChainTag (clientrpc.SignRequest);
// otherwise nothing is sent and the reply says why.
func SignMessage(line []byte) []byte {
	return clientrpc.SignRequest(NodeWallet, line)
}

// chainTagReady is the check in front of every handler that signs (a
// transaction or a request): false, with the reason answered, while this
// process does not hold the ChainTag of its node's network - not fetched yet
// (node unreachable) or the node now serves another network (stage 2A).
//
// It also answers the sticky known-answer refusal (stage 3E section 6): after
// this process's liboqs failed a scheme's known answer, no handler signs
// until the process is restarted on liboqs 0.13.0 (wallet.Sign refuses too).
func chainTagReady(w http.ResponseWriter) bool {
	if err := oqs.KnownAnswerRefusal(); err != nil {
		JsonError(w, err.Error(), http.StatusServiceUnavailable)
		return false
	}
	if err := clientrpc.EnsureChainTag(); err != nil {
		JsonError(w, err.Error(), http.StatusServiceUnavailable)
		return false
	}
	return true
}

func SetCurrentEncryptions() (string, string, error) {
	reply := clientrpc.Call(SignMessage([]byte("ENCR")))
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

// TestAndSetEncryption sends HELO to the node, which returns "Hi" signed
// with the non-paused encryption. We verify the signature to determine
// which encryption to use.
func TestAndSetEncryption() {

	reply := clientrpc.Call(SignMessage([]byte("HELO")))
	if len(reply) < 3 || string(reply[:2]) != "Hi" {
		logger.GetLogger().Println("HELO test: invalid response")
		return
	}
	usePrimary := reply[2] == '0' // the character: Hi0 or Hi1

	if usePrimary {
		common.SetEncryption(common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength(), false, true)
		logger.GetLogger().Println("Encryption test: primary verified")
	} else {
		common.SetEncryption(common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength(), true, true)
		logger.GetLogger().Println("Encryption test: secondary verified (primary paused)")
	}

}

// sendRefusalFor reports why consensus would refuse tx because of the sender's
// keys (dual-key rule, paused-scheme rule; wallet.SendRefusal), or "" — also
// when the node cannot say which keys are registered, leaving it to consensus.
func sendRefusalFor(mainAddress common.Address, tx *transactionsDefinition.Transaction, signPrimary bool) string {
	keys, err := wallet.ParsePUBA(clientrpc.Call(SignMessage(append([]byte("PUBA"), mainAddress.GetBytes()...))))
	if err != nil {
		return tx.WalletShape().FieldRefusal()
	}
	signingPaused := (signPrimary && common.IsPaused()) || (!signPrimary && common.IsPaused2())
	return wallet.SendRefusal(keys, len(tx.TxData.Pubkey.GetBytes()) > 0, tx.IsKeyRegistration(), signingPaused,
		tx.CommitmentOptData(), wallet.CommittedSpareRegistration(keys, tx.TxData.Pubkey, tx.IsPureRegistration()), tx.WalletShape())
}
