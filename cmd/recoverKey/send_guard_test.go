package main

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/qwid-org/qwid-node/account"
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
	t.Cleanup(func() { stop <- struct{}{} })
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
			case bytes.Equal(body, []byte("CHTGID")):
				reply = n.chtg
			case bytes.Equal(body, []byte("STAT")):
				reply = stat
			case bytes.HasPrefix(body, []byte("TRAN")):
				n.trans++
				reply = []byte("transaction sent")
			case bytes.HasPrefix(body, []byte("RBND")) && len(body) == 4+32+common.AddressLength:
				// No bind, no commitment: an address opening's bind.
				reply = []byte(fmt.Sprintf(`{"exists":false,"identity":"%x"}`, body[4+32:]))
			case bytes.HasPrefix(body, []byte("ACCT")) && len(body) == 4+common.AddressLength:
				var a account.Account
				copy(a.Address[:], body[4:])
				a.Balance = 1 << 50
				reply = a.ReplyBytes()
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
	// bind signs its copies and sends the first (KEYS-12: it then keeps
	// sending until the bind is on chain; one poll is enough here).
	bind := func(w *wallet.Wallet, data string) error {
		l, err := signBind(w, data, common.MaxGasPrice, 1<<40)
		if err != nil || l == nil {
			return err
		}
		_, _, err = l.Poll(noWallet)
		return err
	}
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

// KEYS-12 (point 2, review F7 a): once the window of the commitment's epoch
// has closed, 'bind' signs the bind stamped at the block a new epoch can start
// and holds it, sending nothing before then, and says until when it must run;
// a bind that can no longer count is refused before anything is signed.
func TestBindHeldUntilANewEpochCanStart(t *testing.T) {
	common.SetChainTagForTest(t, [32]byte{0x7E, 0x57, 'b', 'i', 'n', 'd'})
	w := newSendTestWallet(t)
	bindData := make([]byte, common.RecoveryBindOptDataLength)
	copy(bindData, w.MainAddress.GetBytes())
	bindData[common.AddressLength] = 1
	var bindTag [32]byte
	copy(bindTag[:], bindData[common.AddressLength:])
	c := common.RecoveryCommitmentOfTag(bindTag)
	start := int64(1000)
	end, nextEpoch := start+common.RecoveryBindWindowBlocks, start+common.RecoveryBindWindowBlocks+common.RecoveryBindExpiryBlocks
	epoch := fmt.Sprintf(`"identity":"%x","commit":"%x","epochCommit":"%x","epochStart":%d,"windowEnd":%d,"nextEpochAt":%d`,
		w.MainAddress.GetBytes(), c.GetBytes(), c.GetBytes(), start, end, nextEpoch)
	rbnd, sent := `{"exists":false,`+epoch+`}`, 0
	node := func(op string, data []byte) []byte {
		switch op {
		case "STAT":
			out, _ := common.Marshal(&statistics.Stats{Height: end + 50}, common.StatDBPrefix)
			return out
		case "RBND":
			return []byte(rbnd)
		case "ACCT":
			return account.Account{Address: w.MainAddress.ByteValue, Balance: 1 << 50}.ReplyBytes()
		case "TRAN":
			sent++
			return []byte("transaction sent")
		}
		t.Fatalf("unexpected %s", op)
		return nil
	}
	// Review L1: no total, nothing signed - only what the copies could cost.
	if l, err := planBind(w, hex.EncodeToString(bindData), common.MaxGasPrice, 0, node); l != nil || err == nil ||
		!strings.Contains(err.Error(), "-max-bind-spend") || !strings.Contains(err.Error(), "costs at most") {
		t.Fatalf("a bind without a total spend: ladder signed %v, err %v", l != nil, err)
	}
	l, err := planBind(w, hex.EncodeToString(bindData), common.MaxGasPrice, 1<<40, node)
	if err != nil || l == nil || l.From != nextEpoch {
		t.Fatalf("bind after the window closed: ladder signed %v, err %v", l != nil, err)
	}
	if plan := l.Plan(recoveryplan.BindState{}, end+51); !strings.Contains(plan, fmt.Sprintf("until block %d", nextEpoch)) {
		t.Fatalf("the output does not say until when the bind is held: %s", plan)
	}
	if pending, _, err := l.Poll(node); !pending || err != nil || sent != 0 {
		t.Fatalf("a held bind was sent before a new epoch can start: pending %v, err %v, sent %d", pending, err, sent)
	}
	// Delta review M1: a bind that counts now is stamped at the next block,
	// never at the tip, where its commitment may still be pending.
	rbnd = fmt.Sprintf(`{"exists":false,"identity":"%x","commit":"%x"}`, w.MainAddress.GetBytes(), c.GetBytes())
	if l, err := planBind(w, hex.EncodeToString(bindData), common.MaxGasPrice, 1<<40, node); err != nil || l == nil || l.From != end+51 {
		t.Fatalf("a bind that counts now: ladder signed %v, err %v, stamped %v; want block %d", l != nil, err, l, end+51)
	}
	sent = 0

	rbnd = fmt.Sprintf(`{"exists":true,"height":1300,"expiresAt":%d,`, 1300+common.RecoveryBindExpiryBlocks) + epoch + `}`
	if l, err := planBind(w, hex.EncodeToString(bindData), common.MaxGasPrice, 1<<40, node); err == nil || l != nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("a bind on chain outside its window: ladder signed %v, err %v", l != nil, err)
	}
	if sent != 0 {
		t.Fatalf("%d transactions sent", sent)
	}
}
