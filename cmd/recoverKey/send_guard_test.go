package main

import (
	"bytes"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/recoveryplan"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

// channelNode serves clientrpc's channel pair (no direct connection in this
// test process) as a node would: CHTG answers chtg, STAT a height, TRAN is
// recorded and accepted.
type channelNode struct {
	mu    sync.Mutex
	chtg  []byte
	trans int
}

func (n *channelNode) setCHTG(b []byte) { n.mu.Lock(); n.chtg = b; n.mu.Unlock() }
func (n *channelNode) sent() int        { n.mu.Lock(); defer n.mu.Unlock(); return n.trans }

func startChannelNode(t *testing.T) *channelNode {
	t.Helper()
	n := &channelNode{}
	stat, err := common.Marshal(&statistics.Stats{Height: 7}, common.StatDBPrefix)
	if err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	go func() {
		for {
			var line []byte
			select {
			case line = <-clientrpc.InRPC:
			case <-stop:
				return
			}
			body, _, _ := common.BytesWithLenToBytes(line)
			var reply []byte
			n.mu.Lock()
			switch {
			case bytes.Equal(body, []byte("CHTG")):
				reply = n.chtg
			case bytes.Equal(body, []byte("STAT")):
				reply = stat
			case bytes.HasPrefix(body, []byte("TRAN")):
				n.trans++
				reply = []byte("transaction sent")
			default:
				reply = []byte("unexpected")
			}
			n.mu.Unlock()
			clientrpc.OutRPC <- reply
		}
	}()
	return n
}

func newSendTestWallet(t *testing.T) *wallet.Wallet {
	t.Helper()
	w := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	w.SetPassword("recoverkey-test-password")
	acc, err := wallet.GenerateNewAccount(w, common.SigName())
	if err != nil {
		t.Skipf("cannot build wallet: %v", err)
	}
	w.Account1 = acc
	acc2, err := wallet.GenerateNewAccount(w, common.SigName2())
	if err != nil {
		t.Skipf("cannot build wallet: %v", err)
	}
	w.Account2 = acc2
	w.SetIdentityFromAccounts()
	return &w
}

// Final review Important 1: a tag taken from genesis.json is unconfirmed, and
// recoverKey sends nothing until its node answers the same tag. A reveal
// carries the recovery secret in clear: sent to a node of another network, it
// would hand that secret over for nothing.
func TestRecoverKeySendsNothingUntilTheNodeConfirmsTheFileTag(t *testing.T) {
	common.ClearChainTagForTest(t)
	fileTag, err := resolveChainTagFromFileForTest(t)
	if err != nil {
		t.Fatal(err)
	}
	node := startChannelNode(t)
	w := newSendTestWallet(t)
	bindData := make([]byte, common.RecoveryBindOptDataLength)
	copy(bindData, w.MainAddress.GetBytes())
	bindData[common.AddressLength] = 1
	bindHex := hex.EncodeToString(bindData)
	revealTx := func() *transactionsDefinition.Transaction {
		tx := newTx(w.MainAddress, common.RecoveryRevealAddress, make([]byte, common.RecoveryRevealOptDataLength), w.Account1.PublicKey)
		return &tx
	}

	// The node does not answer (unreachable at send time): nothing is sent.
	node.setCHTG([]byte("Timeout"))
	if err := bind(w, bindHex); err == nil || !strings.Contains(err.Error(), "unreachable") {
		t.Fatalf("bind with the node unreachable: %v", err)
	}
	if err := signAndSend(w, revealTx(), true, &recoveryplan.Submission{}); err == nil {
		t.Fatal("reveal sent with the node unreachable")
	}
	if node.sent() != 0 {
		t.Fatalf("%d transactions sent before the tag was confirmed", node.sent())
	}

	// The node answers the file's tag: confirmed, the send goes out.
	node.setCHTG(fileTag[:])
	if err := bind(w, bindHex); err != nil {
		t.Fatalf("bind after the node confirmed the tag: %v", err)
	}
	if node.sent() != 1 {
		t.Fatalf("sent %d, want 1", node.sent())
	}

	// The file tag again unconfirmed, and the node serves another network:
	// neither bind nor reveal is sent, and the refusal says why.
	clientrpc.MarkChainTagUnconfirmed()
	other := fileTag
	other[0] ^= 0xff
	node.setCHTG(other[:])
	if err := bind(w, bindHex); err == nil || !strings.Contains(err.Error(), "another network") {
		t.Fatalf("bind to a node of another network: %v", err)
	}
	if err := signAndSend(w, revealTx(), true, &recoveryplan.Submission{}); err == nil || !strings.Contains(err.Error(), "another network") {
		t.Fatalf("reveal to a node of another network: %v", err)
	}
	if node.sent() != 1 {
		t.Fatalf("%d transactions sent to a node of another network", node.sent()-1)
	}
	if got, _ := common.ChainTag(); got != fileTag {
		t.Fatalf("process tag replaced by %x", got)
	}
}

// resolveChainTagFromFileForTest runs resolveChainTag as main does when no
// node answers at start, with the genesis test fixture (shippedGenesis).
func resolveChainTagFromFileForTest(t *testing.T) ([32]byte, error) {
	t.Helper()
	noNode := func() error { return errors.New("node unreachable") }
	if _, err := resolveChainTag(noNode, shippedGenesis); err != nil {
		return [32]byte{}, err
	}
	return common.ChainTag()
}
