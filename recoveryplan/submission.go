package recoveryplan

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/qwid-org/qwid-node/common"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/wallet"
)

// Submission keeps the already signed TRAN body during a wallet recovery.
type Submission struct {
	Identity, Key common.Address
	Primary       bool
	Bind          [32]byte
	Height        int64
	Hash          string
	Message       []byte
}

// Poll checks chain state before transmitting the original bytes. A pending
// result also carries the node's last refusal, so a busy pool is visible.
func (s Submission) Poll(w *wallet.Wallet) (pending bool, message string, err error) {
	if w.MainAddress != s.Identity {
		return false, "", errors.New("Recovery belongs to a different wallet")
	}
	if err := clientrpc.EnsureChainTag(); err != nil {
		return true, err.Error(), nil
	}
	call := func(op string, data []byte) []byte {
		return clientrpc.Call(clientrpc.SignRequest(w, append([]byte(op), data...)))
	}
	return s.poll(call)
}

func (s Submission) poll(call func(string, []byte) []byte) (pending bool, message string, err error) {
	keys, err := wallet.ParsePUBA(call("PUBA", wallet.PUBAPayload(s.Identity, s.Key)))
	if err != nil {
		return true, "Waiting for the node's key registry", nil
	}
	if keys.HasKey(s.Key.ByteValue, s.Primary) {
		return false, "Recovery confirmed: the new key is registered", nil
	}
	var st struct {
		Height *int64 `json:"height"`
	}
	reply := call("STAT", nil)
	if !bytes.HasPrefix(reply, common.StatDBPrefix[:]) || common.Unmarshal(reply, common.StatDBPrefix, &st) != nil || st.Height == nil {
		return true, "Waiting for the node height", nil
	}
	next := *st.Height + 1
	if next-s.Height > common.MaxTransactionAgeBlocks {
		return false, "", errors.New("The signed recovery transaction expired")
	}
	var b struct {
		Exists             *bool
		ReadyAt, ExpiresAt int64
	}
	if err := json.Unmarshal(call("RBND", s.Bind[:]), &b); err != nil || b.Exists == nil {
		return true, "Waiting for the node's recovery bind record", nil
	}
	if !*b.Exists {
		return true, "Waiting for the recovery bind to appear on chain", nil
	}
	if next > b.ExpiresAt {
		return false, "", errors.New("the recovery bind expired")
	}
	if next < b.ReadyAt || next < s.Height {
		return true, fmt.Sprintf("Waiting for the bind and signed transaction to mature (next block %d)", next), nil
	}
	if len(keys.Keys) >= common.MaxKeysPerIdentity {
		return true, "Waiting for a free key slot on the identity", nil
	}
	if keys.KeyBoundElsewhere(s.Key.ByteValue) {
		return false, "", errors.New("The identity cannot register the recovery key")
	}
	if err := clientrpc.TransactionAccepted(call("TRAN", s.Message)); err != nil {
		return true, err.Error(), nil
	}
	return true, "Submitted; waiting for the new key to be registered", nil
}
