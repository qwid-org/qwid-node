package node

import (
	"fmt"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/message"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/rpc/contractreply"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

// rpcNode asks the node over rpc/client. Every request is one no-wallet
// command; the chain-tag guard runs before and after it, so no answer of a
// node that moved to another network is used.
type rpcNode struct {
	call  func([]byte) []byte
	guard func() error
}

// NewRPC is the Node behind this process's rpc/client connection.
func NewRPC() Node {
	return &rpcNode{call: clientrpc.Call, guard: clientrpc.EnsureChainTag}
}

func (n *rpcNode) request(op string, payload []byte) ([]byte, error) {
	if err := n.guard(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNoAnswer, err)
	}
	reply := n.call(clientrpc.SignRequest(nil, append([]byte(op), payload...)))
	if err := n.guard(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNoAnswer, err)
	}
	return reply, nil
}

func (n *rpcNode) Tip() (Tip, error) {
	r, err := n.request("TIPS", nil)
	if err != nil {
		return Tip{}, err
	}
	return parseTip(r)
}

func (n *rpcNode) Block(height int64) (blocks.Block, bool, error) {
	r, err := n.request("DETS", common.GetByteInt64(height))
	if err != nil {
		return blocks.Block{}, false, err
	}
	return parseBlock(r)
}

func (n *rpcNode) BlockHash(height int64) ([32]byte, bool, error) {
	r, err := n.request("BHAT", common.GetByteInt64(height))
	if err != nil {
		return [32]byte{}, false, err
	}
	return parseBlockHash(r)
}

func (n *rpcNode) Tx(hash [32]byte) (Location, transactionsDefinition.Transaction, error) {
	r, err := n.request("DETS", hash[:])
	if err != nil {
		return LocUnknown, transactionsDefinition.Transaction{}, err
	}
	return parseTx(r)
}

func (n *rpcNode) Credit(hash [32]byte) (Credit, bool, error) {
	r, err := n.request("CRED", hash[:])
	if err != nil {
		return Credit{}, false, err
	}
	return parseCredit(r)
}

func (n *rpcNode) Void(hash [32]byte) (int64, bool, error) {
	r, err := n.request("VOID", hash[:])
	if err != nil {
		return 0, false, err
	}
	return parseVoid(r)
}

func (n *rpcNode) Account(addr [20]byte) (account.Account, int64, int64, error) {
	r, err := n.request("DETS", addr[:])
	if err != nil {
		return account.Account{}, 0, 0, err
	}
	return parseAccount(r)
}

func (n *rpcNode) Keys(identity [20]byte, keyIDs [][20]byte) (wallet.RegisteredKeys, error) {
	ids := make([]common.Address, len(keyIDs))
	for i, k := range keyIDs {
		ids[i] = common.Address{ByteValue: k}
	}
	r, err := n.request("PUBA", wallet.PUBAPayload(common.Address{ByteValue: identity}, ids...))
	if err != nil {
		return wallet.RegisteredKeys{}, err
	}
	keys, err := wallet.ParsePUBA(r)
	if err != nil {
		return wallet.RegisteredKeys{}, fmt.Errorf("%w: %v", ErrNoAnswer, err)
	}
	return keys, nil
}

func (n *rpcNode) ChainTag() ([32]byte, error) {
	if err := n.guard(); err != nil {
		return [32]byte{}, fmt.Errorf("%w: %v", ErrNoAnswer, err)
	}
	return common.ChainTag()
}

// Schemes asks ENCR and applies the answer, as the explorer does
// (cmd/explorer/handlers.SyncEncryptionFromNode).
func (n *rpcNode) Schemes() (Scheme, Scheme, error) {
	r, err := n.request("ENCR", nil)
	if err != nil {
		return Scheme{}, Scheme{}, err
	}
	enc1b, left, err := common.BytesWithLenToBytes(r)
	if err != nil {
		return Scheme{}, Scheme{}, noAnswer("ENCR", r)
	}
	enc2b, left, err := common.BytesWithLenToBytes(left)
	if err != nil {
		return Scheme{}, Scheme{}, noAnswer("ENCR", r)
	}
	if err := common.ApplyChainParams(left); err != nil {
		return Scheme{}, Scheme{}, fmt.Errorf("%w: chain parameters: %v", ErrNoAnswer, err)
	}
	enc1, err := blocks.FromBytesToEncryptionConfig(enc1b, true)
	if err != nil {
		return Scheme{}, Scheme{}, fmt.Errorf("%w: primary scheme: %v", ErrNoAnswer, err)
	}
	enc2, err := blocks.FromBytesToEncryptionConfig(enc2b, false)
	if err != nil {
		return Scheme{}, Scheme{}, fmt.Errorf("%w: secondary scheme: %v", ErrNoAnswer, err)
	}
	if enc1.SigName != common.SigName() || enc2.SigName != common.SigName2() ||
		enc1.IsPaused != common.IsPaused() || enc2.IsPaused != common.IsPaused2() {
		common.SetEncryption(enc1.SigName, enc1.PubKeyLength, enc1.PrivateKeyLength, enc1.SignatureLength, enc1.IsPaused, true)
		common.SetEncryption(enc2.SigName, enc2.PubKeyLength, enc2.PrivateKeyLength, enc2.SignatureLength, enc2.IsPaused, false)
	}
	return Scheme{enc1.SigName, enc1.PubKeyLength, enc1.SignatureLength, enc1.IsPaused},
		Scheme{enc2.SigName, enc2.PubKeyLength, enc2.SignatureLength, enc2.IsPaused}, nil
}

func (n *rpcNode) ReadContract(contract [20]byte, data []byte) (contractreply.Reply, error) {
	r, err := n.request("CVEW", append(contract[:], data...))
	if err != nil {
		return contractreply.Reply{}, err
	}
	return parseContract(contractreply.CVEW, r)
}

func (n *rpcNode) Simulate(sender, recipient [20]byte, amount, nonce int64, data []byte) (contractreply.Reply, error) {
	p := append(sender[:], recipient[:]...)
	p = append(p, common.GetByteInt64(amount)...)
	p = append(p, common.GetByteInt64(nonce)...)
	r, err := n.request("SIMU", append(p, data...))
	if err != nil {
		return contractreply.Reply{}, err
	}
	return parseContract(contractreply.SIMU, r)
}

func (n *rpcNode) Submit(raw []byte) error {
	var tx transactionsDefinition.Transaction
	tx, rest, err := tx.GetFromBytes(raw)
	if err != nil || len(rest) != 0 || !tx.HashMatchesBody() {
		return ErrMalformed
	}
	// The TRAN payload is the transaction-topic message the wallets send
	// (transactionServices.GenerateTransactionMsg), built here so this
	// process does not link the node's services.
	msg := message.TransactionsMessage{
		BaseMessage:       message.BaseMessage{Head: []byte("tx"), ChainID: common.GetChainID()},
		TransactionsBytes: map[[2]byte][][]byte{{'T', 'T'}: {tx.GetBytes()}},
	}
	reply, err := n.request("TRAN", msg.GetBytes())
	if err != nil {
		// The guard refused: either nothing was sent, or the answer is not
		// to be trusted. Unknown outcome, never "send again".
		return err
	}
	return clientrpc.TransactionAccepted(reply)
}
