package serverrpc

// R4-RPC-01, HOSTSUPPLY-05, R4-RPC-02 (adopted from the research lane
// r4-sweep, run 4): the real ListenRPC on a port of its own (19119), one
// starter for every test of the package that needs it.

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/gob"
	"fmt"
	"net"
	"net/rpc"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/tcpip"
)

const testRPCPort = 19119

var (
	testRPCOnce sync.Once
	testRPCAddr = fmt.Sprintf("127.0.0.1:%d", testRPCPort)
)

// startTestRPC runs ListenRPC once for the package and waits until every
// slot is free. ListenRPC records its start second, which refuses signed
// requests of that second; the record is cleared for the other tests.
func startTestRPC(t *testing.T) {
	t.Helper()
	testRPCOnce.Do(func() {
		logger.LoggingEnabled = false // the accept loop logs every refused connection
		logger.InitLogger()
		tcpip.Ports[tcpip.RPCTopic] = testRPCPort
		go ListenRPC()
		for i := 0; i < 100; i++ {
			if c, err := net.DialTimeout("tcp", testRPCAddr, time.Second); err == nil {
				c.Close()
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		rpcStartSec.Store(0)
	})
	if !waitSlots(0, 5*time.Second) {
		t.Fatalf("RPC slots in use at start: %d", rpcSlotsInUse())
	}
}

func rpcSlotsInUse() int64 {
	rpcTableMu.Lock()
	defer rpcTableMu.Unlock()
	return int64(len(rpcTable))
}

func waitSlots(want int64, d time.Duration) bool {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if rpcSlotsInUse() == want {
			return true
		}
	}
	return rpcSlotsInUse() == want
}

func heapInUse() uint64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapInuse
}

// gobBytesPrefix starts a gob message carrying a []byte of length l.
func gobBytesPrefix(l uint64) []byte {
	enc := func(v uint64) []byte {
		if v < 128 {
			return []byte{byte(v)}
		}
		var b [8]byte
		binary.BigEndian.PutUint64(b[:], v)
		i := 0
		for b[i] == 0 {
			i++
		}
		return append([]byte{byte(-(8 - i))}, b[i:]...)
	}
	lenEnc := enc(l)
	out := enc(uint64(2+len(lenEnc)) + l)
	out = append(out, 0x0A, 0x00)
	return append(out, lenEnc...)
}

func sendHeader() []byte {
	var hdr bytes.Buffer
	_ = gob.NewEncoder(&hdr).Encode(&rpc.Request{ServiceMethod: "Listener.Send", Seq: 1})
	return hdr.Bytes()
}

// HOSTSUPPLY-05: a request is at most common.MaxMsgSizeRPC. One declaring
// the old 16 MiB bound is refused before the server has read it.
func TestRPCRequestAboveMaxMsgSizeRPCRefused(t *testing.T) {
	startTestRPC(t)
	const oldBound = 16 << 20
	c, err := net.Dial("tcp", testRPCAddr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, _ = c.Write(sendHeader())
	_, _ = c.Write(gobBytesPrefix(oldBound - 1024))
	chunk := make([]byte, 1<<20)
	sent := 0
	_ = c.SetWriteDeadline(time.Now().Add(10 * time.Second))
	for sent < oldBound-1024 {
		n, err := c.Write(chunk[:min(len(chunk), oldBound-1024-sent)])
		sent += n
		if err != nil {
			t.Logf("the server stopped reading after %d bytes: %v", sent, err)
			return
		}
	}
	t.Fatalf("a %d-byte request was read whole (bound common.MaxMsgSizeRPC = %d)", sent, common.MaxMsgSizeRPC)
}

// R4-RPC-02: a request trickled one byte at a time past the idle deadline
// loses its connection once the per-request deadline passes; it no longer
// pins its slot and its buffer for as long as the trickle goes.
func TestRPCTrickledRequestLosesItsSlot(t *testing.T) {
	startTestRPC(t)
	saved := rpcReadIdleTimeout
	savedRequest := rpcRequestDeadline
	rpcReadIdleTimeout, rpcRequestDeadline = time.Second, 2*time.Second
	defer func() { rpcReadIdleTimeout, rpcRequestDeadline = saved, savedRequest }()

	const conns = 4
	const body = 1<<20 - 1024 // under the bound: the server must take it
	heap0 := heapInUse()
	chunk := make([]byte, 1<<20)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	var socks []net.Conn
	defer func() {
		select {
		case <-stop:
		default:
			close(stop)
		}
		wg.Wait()
		for _, c := range socks {
			c.Close()
		}
	}()
	for i := 0; i < conns; i++ {
		c, err := net.Dial("tcp", testRPCAddr)
		if err != nil {
			t.Fatal(err)
		}
		socks = append(socks, c)
		_, _ = c.Write(sendHeader())
		_, _ = c.Write(gobBytesPrefix(body))
		if _, err := c.Write(chunk[:body-4096]); err != nil {
			t.Fatalf("socket %d: the server refused a request under the bound: %v", i, err)
		}
		wg.Add(1)
		go func(c net.Conn) {
			defer wg.Done()
			tk := time.NewTicker(500 * time.Millisecond)
			defer tk.Stop()
			for {
				select {
				case <-stop:
					return
				case <-tk.C:
					_, _ = c.Write([]byte{'A'})
				}
			}
		}(c)
	}
	if !waitSlots(conns, 3*time.Second) {
		t.Fatalf("slots: %d", rpcSlotsInUse())
	}
	time.Sleep(6 * time.Second) // six idle deadlines of trickle
	held := rpcSlotsInUse()
	heap := heapInUse()
	close(stop)
	wg.Wait()
	t.Logf("%d sockets trickling 1 byte per 500 ms after %d of %d bytes: after 6 s %d slots held, heap %d -> %d MB",
		conns, body-4096, body, held, heap0>>20, heap>>20)
	if held != 0 {
		t.Fatalf("%d trickled requests still hold their slots past six idle deadlines: the per-request deadline is missing", held)
	}
}

// R4-RPC-01: one connection that writes requests and never reads the replies
// holds at most a few handler goroutines - no per-request goroutine pile-up
// behind a blocked reply write.
func TestRPCPipelinedRequestsWithUnreadRepliesBounded(t *testing.T) {
	startTestRPC(t)
	c, err := net.Dial("tcp", testRPCAddr)
	if err != nil {
		t.Fatal(err)
	}
	if tc, ok := c.(*net.TCPConn); ok {
		_ = tc.SetReadBuffer(4096) // the client reads nothing; keep its window small
	}
	g0 := runtime.NumGoroutine()
	var sent atomic.Int64
	done := make(chan struct{})
	go func() {
		defer close(done)
		w := bufio.NewWriterSize(c, 1<<16)
		enc := gob.NewEncoder(w)
		body := common.BytesToLenAndBytes([]byte("HELO"))
		for i := uint64(1); ; i++ {
			if enc.Encode(&rpc.Request{ServiceMethod: "Listener.Send", Seq: i}) != nil || enc.Encode(body) != nil {
				return
			}
			if i%256 == 0 {
				if w.Flush() != nil {
					return
				}
				sent.Store(int64(i))
			}
		}
	}()
	const limit = 64
	g := g0
	for start := time.Now(); time.Since(start) < 3*time.Second; time.Sleep(100 * time.Millisecond) {
		if g = runtime.NumGoroutine(); g-g0 > limit {
			break
		}
	}
	c.Close()
	<-done
	t.Logf("one connection, %d HELO requests written, no reply read: goroutines %d -> %d (+%d)", sent.Load(), g0, g, g-g0)
	if g-g0 > limit {
		t.Fatalf("one RPC connection that does not read its replies made the node hold %d more goroutines (bound %d)", g-g0, limit)
	}
}

// TestCodecInFlightReleasedOnEveryPath: every request slot the codec takes is
// given back - on an unknown method, a body that does not decode, a header
// that does not decode and a reply that cannot be written.
func TestCodecInFlightReleasedOnEveryPath(t *testing.T) {
	serve := func() (*limitedCodec, net.Conn, chan struct{}) {
		server, client := net.Pipe()
		_ = client.SetDeadline(time.Now().Add(10 * time.Second))
		srv := rpc.NewServer()
		if err := srv.Register(&Listener{}); err != nil {
			t.Fatal(err)
		}
		codec := newLimitedCodec(server)
		done := make(chan struct{})
		go func() { srv.ServeCodec(codec); close(done) }()
		return codec, client, done
	}
	empty := func(name string, c *limitedCodec, done chan struct{}) {
		t.Helper()
		if done != nil {
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatalf("%s: the connection was not served to its end", name)
			}
		}
		for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			if len(c.slots) == 0 {
				return
			}
		}
		t.Fatalf("%s: %d request slots still held", name, len(c.slots))
	}
	helo := common.BytesToLenAndBytes([]byte("HELO"))

	codec, client, _ := serve()
	rc := rpc.NewClient(client)
	var reply []byte
	if err := rc.Call("Listener.Nope", helo, &reply); err == nil {
		t.Fatal("unknown method answered without an error")
	}
	empty("unknown method", codec, nil)
	if err := rc.Call("Listener.Send", helo, &reply); err != nil || !bytes.HasPrefix(reply, []byte("Hi")) {
		t.Fatalf("the connection does not serve after an unknown method: %q %v", reply, err)
	}
	empty("after a served request", codec, nil)
	rc.Close()

	codec, client, done := serve()
	go func() {
		enc := gob.NewEncoder(client)
		_ = enc.Encode(&rpc.Request{ServiceMethod: "Listener.Send", Seq: 1})
		_ = enc.Encode(42) // not a []byte
	}()
	empty("body that does not decode", codec, done)
	client.Close()

	codec, client, done = serve()
	go func() { _, _ = client.Write([]byte{0x05, 0xff, 0xff, 0xff, 0xff, 0xff}) }()
	empty("header that does not decode", codec, done)
	client.Close()

	codec, client, done = serve()
	enc := gob.NewEncoder(client)
	if enc.Encode(&rpc.Request{ServiceMethod: "Listener.Send", Seq: 1}) != nil || enc.Encode(helo) != nil {
		t.Fatal("cannot send the request")
	}
	client.Close() // the reply cannot be written
	empty("reply that cannot be written", codec, done)
}
