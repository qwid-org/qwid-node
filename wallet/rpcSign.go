package wallet

import (
	"bytes"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// SignRPCRequest frames line (operation || payload) for the node's RPC and,
// for an operation that needs it, signs it with w under the live scheme
// together with a replay guard (common.NewRPCGuard, S7-07); the signature is
// over RPCSigningMessage, bound to the ChainTag. Without the tag (or a
// wallet) it signs nothing and returns the bare line, which the node refuses.
// It is the one implementation behind every client's SignMessage.
func SignRPCRequest(w *Wallet, line []byte) []byte {
	if len(line) < 4 {
		return common.BytesToLenAndBytes(line)
	}
	for _, op := range common.ConnectionsWithoutVerification {
		if bytes.Equal(line[:4], op) {
			return common.BytesToLenAndBytes(line)
		}
	}
	if w == nil || !w.Check() || !w.Check2() {
		logger.GetLogger().Println("wallet not loaded yet")
		return line
	}
	msg := append(common.BytesToLenAndBytes(line), common.NewRPCGuard()...)
	signed, err := RPCSigningMessage(msg)
	if err != nil {
		// No tag, no signature: the request goes out unsigned, as with no
		// wallet, and the node refuses it.
		logger.GetLogger().Println("RPC request not signed:", err)
		return line
	}
	sign, err := w.sign(signed, !common.IsPaused()) // not refused on a known-answer failure: node-local
	if err != nil {
		logger.GetLogger().Println(err)
		return msg
	}
	return append(msg, sign.GetBytes()...)
}

// RPCSigningMessage is what a signed RPC request signs over the framed
// request and its guard (LB(line) || guard): SigningMessage(KindRPC,
// H(request || guard)), bound to the network (stage 2A). The node's RPC
// server verifies the same; an error while the tag is unset.
func RPCSigningMessage(requestAndGuard []byte) ([]byte, error) {
	h, err := common.CalcHashToByte(requestAndGuard)
	if err != nil {
		return nil, err
	}
	return common.SigningMessage(common.KindRPC, h)
}
