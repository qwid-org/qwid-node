package tcpip

import (
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/wallet"
)

// withListenerWallet installs a real active wallet, which Accept needs to
// answer handshakes.
func withListenerWallet(t *testing.T) {
	t.Helper()
	w := wallet.EmptyWallet(250, common.SigName(), common.SigName2())
	w.SetPassword("listener-test-password")
	acc, err := wallet.GenerateNewAccount(w, common.SigName())
	if err != nil {
		t.Skipf("cannot build wallet: %v", err)
	}
	w.Account1 = acc
	prev := wallet.GetActiveWallet()
	wallet.SetActiveWallet(&w)
	t.Cleanup(func() { wallet.SetActiveWallet(prev) })
}

// S1-02: connections that never speak must not hold up the accept loop - an
// honest peer's handshake has to complete promptly behind them.
func TestSilentConnectionsDoNotDelayHonestHandshake(t *testing.T) {
	withListenerWallet(t)
	topic := SyncTopic
	// A free port, not a node port: the listener outlives the test (it
	// stops only on Quit), so a fixed port failed under -count>1.
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := free.Addr().(*net.TCPAddr).Port
	free.Close()
	setPortForTest(t, topic, port)
	go StartNewListener(topic)
	time.Sleep(300 * time.Millisecond)
	addr := fmt.Sprintf("127.0.0.1:%d", port)

	for i := 0; i < 3; i++ {
		c, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
	}
	time.Sleep(100 * time.Millisecond)

	honest, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer honest.Close()
	start := time.Now()
	_, _, hsErr := HandshakeInitiator(honest, newTestIdentity(t), topic)
	if el := time.Since(start); hsErr != nil || el > 2*time.Second {
		t.Fatalf("honest handshake behind 3 silent connections: err=%v after %s", hsErr, el.Truncate(time.Millisecond))
	}
}

// One source cannot hold more than its share of handshake slots.
func TestHandshakeSlotsAreBoundedPerSource(t *testing.T) {
	ip := [4]byte{198, 51, 100, 9}
	for i := 0; i < maxPendingHandshakesPerIP; i++ {
		if !tryReserveHandshake(NonceTopic, ip, false) {
			t.Fatalf("slot %d refused", i)
		}
	}
	if tryReserveHandshake(NonceTopic, ip, false) {
		t.Fatal("source got more than maxPendingHandshakesPerIP slots")
	}
	if !tryReserveHandshake(NonceTopic, [4]byte{198, 51, 100, 10}, false) {
		t.Fatal("another source was refused")
	}
	releaseHandshake(NonceTopic, [4]byte{198, 51, 100, 10}, false)
	for i := 0; i < maxPendingHandshakesPerIP; i++ {
		releaseHandshake(NonceTopic, ip, false)
	}
	if !tryReserveHandshake(NonceTopic, ip, false) {
		t.Fatal("slot not returned after release")
	}
	releaseHandshake(NonceTopic, ip, false)
}
