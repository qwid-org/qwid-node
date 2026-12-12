package serverrpc

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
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

// loopbackPipe is one end of a pipe that reports a loopback peer, so
// acceptRPC takes it past the source check.
type loopbackPipe struct{ net.Conn }

func (loopbackPipe) RemoteAddr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 40000}
}

// HOSTSUPPLY-14: refusals at the connection cap go through the limiter too.
func TestRPCCapRefusalsLogBounded(t *testing.T) {
	logger.InitLogger()
	emptyRPCTable(t)
	now := time.Now()
	for i := 0; i < common.MaxConcurrentRPCConnections; i++ {
		c, _ := pipeCodec(t)
		if !admitRPCConn(c, now) {
			t.Fatalf("acquire %d/%d should succeed", i+1, common.MaxConcurrentRPCConnections)
		}
	}
	var out lockedLog
	end := logger.CaptureForTest(&out)
	defer end()
	const conns = 200
	for i := 0; i < conns; i++ {
		c, peer := net.Pipe()
		acceptRPC(loopbackPipe{c}, nil)
		peer.Close()
	}
	n := strings.Count(out.String(), "RPC connection cap")
	if n == 0 {
		t.Fatal("no connection was refused at the cap")
	}
	if n > 61 {
		t.Fatalf("%d connections refused at the cap wrote %d lines, want at most 61", conns, n)
	}
}
