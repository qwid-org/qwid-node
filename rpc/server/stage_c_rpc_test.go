package serverrpc

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/logger"
	nonceServices "github.com/qwid-org/qwid-node/services/nonceService"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// S7-06: the multisig pool decides settlement in ProcessTransactionsMultiSign,
// so removing a transaction from it on one node makes that node settle
// differently from the network. CNCL refuses.
func TestCancelLeavesMultisigPoolToConsensus(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	withEmptyPools(t)

	owner := addressEndingIn(31)
	tx := txFrom(owner, 7)
	transactionsPool.PoolTxMultiSign.AddTransaction(tx, tx.Hash)

	reply := []byte{}
	handleCNCL(append(owner.GetBytes(), tx.Hash.GetBytes()...), &reply)

	if !strings.Contains(string(reply), "cannot be cancelled locally") {
		t.Fatalf("reply = %q", reply)
	}
	if !transactionsPool.PoolTxMultiSign.TransactionExists(tx.Hash.GetBytes()) {
		t.Fatal("a multisig transaction was removed from this node's pool only")
	}
}

// TestMINEStartsNoListener (HOSTSUPPLY-03): cmd/mining starts the nonce
// service at start-up; MINE used to start it again on a node whose delegated
// account is not 1, and the second Listen on the nonce ports panicked the
// node. Runs in a child process with DELEGATED_ACCOUNT=2 (common reads it at
// init; the .env file does not override it).
func TestMINEStartsNoListener(t *testing.T) {
	if os.Getenv("QWID_MINE_CHILD") == "1" {
		for _, topic := range [][2]byte{tcpip.NonceTopic, tcpip.SelfNonceTopic} {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			tcpip.Ports[topic] = ln.Addr().(*net.TCPAddr).Port
			ln.Close()
		}
		nonceServices.InitNonceService() // as cmd/mining does at start-up
		var replies []string
		for i := 0; i < 2; i++ {
			var r []byte
			handleMINE(nil, &r)
			replies = append(replies, string(r))
		}
		time.Sleep(time.Second) // a second listener's panic ends the process here
		fmt.Printf("MINE replies: %q\n", replies)
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestMINEStartsNoListener$", "-test.count=1", "-test.v")
	cmd.Env = append(os.Environ(), "QWID_MINE_CHILD=1", "DELEGATED_ACCOUNT=2")
	out, err := cmd.CombinedOutput()
	want := `MINE replies: ["mining runs from start-up" "mining runs from start-up"]`
	if err != nil || !strings.Contains(string(out), want) {
		tail := string(out)
		if i := strings.Index(tail, "panic:"); i >= 0 {
			tail = tail[i:min(len(tail), i+300)]
		} else if len(tail) > 600 {
			tail = tail[len(tail)-600:]
		}
		t.Fatalf("two MINE calls after start-up on delegated account 2: %v\n%s", err, tail)
	}
}
