package serverrpc

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"

	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/wallet"
)

type lockedLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedLog) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedLog) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// HOSTSUPPLY-14: WALL logs the size and digest of its payload, never the
// payload, and connection refusals at accept go through the process-wide
// limiter - at most 61 lines a minute however many sources connect.
func TestRPCLogsNeitherWALLPayloadNorEveryRefusal(t *testing.T) {
	logger.InitLogger()
	var out lockedLog
	end := logger.CaptureForTest(&out)
	defer end()

	old := wallet.GetActiveWallet()
	defer wallet.SetActiveWallet(old)
	wallet.SetActiveWallet(&wallet.Wallet{WalletNumber: 7})
	payload := []byte("WALL-PAYLOAD-MARKER signed request bytes")
	var reply []byte
	handleWALL(payload, &reply)
	if strings.Contains(out.String(), "WALL-PAYLOAD-MARKER") {
		t.Fatalf("WALL logged its payload: %q", out.String())
	}
	if want := fmt.Sprintf("bytes=%d sha256=%x", len(payload), sha256.Sum256(payload)); !strings.Contains(out.String(), want) {
		t.Fatalf("WALL did not log the payload's size and digest %q: %q", want, out.String())
	}

	// A pipe's address is not loopback: every connection is refused at accept.
	const conns = 200
	for i := 0; i < conns; i++ {
		c, peer := net.Pipe()
		acceptRPC(c, nil)
		peer.Close()
	}
	if n := strings.Count(out.String(), "not loopback and not in RPC_ALLOWED_IPS"); n > 61 {
		t.Fatalf("%d refused connections wrote %d refusal lines, want at most 61", conns, n)
	}
}
