package clientrpc

import (
	"errors"
	"fmt"
	"net"
	"net/rpc"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/tcpip"
)

const (
	initialBackoff = 1 * time.Second  // NP-M6
	maxBackoff     = 30 * time.Second // NP-M6
)

// nextBackoff doubles cur, capped at maxBackoff. Pure/deterministic. NP-M6.
func nextBackoff(cur time.Duration) time.Duration {
	next := cur * 2
	if next > maxBackoff {
		return maxBackoff
	}
	return next
}

var InRPC = make(chan []byte)
var OutRPC = make(chan []byte)
var muRPC = sync.Mutex{}

// reqMu serializes a full request/response pair for callers that use Call().
// WH-C6: request/response are already paired correctly by the single ConnectRPC
// goroutine over unbuffered channels (a second InRPC send cannot complete until
// the previous reply has been consumed), so there is no cross-caller response
// mixup. Call() makes that atomicity explicit and is the preferred API; the
// remaining limitation is that all RPC is serialized over one connection (a slow
// call delays others) — removing that needs connection pooling / correlation IDs.
var reqMu = sync.Mutex{}

// Concurrent calls (S7-02). net/rpc correlates replies by sequence number and
// the node's server runs each call in its own goroutine, so Call shares one
// connection without serializing: a slow request no longer stalls every other
// user of the website, and none waits longer than callTimeout. The channel
// pair (InRPC/OutRPC) stays for the GUI and tools that drive it directly.
var (
	directMu    sync.RWMutex
	direct      *rpc.Client
	directAddr  string
	redialing   atomic.Bool
	callTimeout = 30 * time.Second

	// AUD-M8: the node closes a connection that sends nothing for 10 minutes.
	// A connection idle for longer than idleRedialAfter is replaced BEFORE a
	// request is written, so a request is never written to a connection the
	// server has already dropped. Never after: a TRAN written to a connection
	// that then fails may have reached the node and must not be resent.
	idleRedialAfter = 5 * time.Minute
	nowFunc         = time.Now
	lastUsedNano    atomic.Int64 // last activity on the direct connection
	redialMu        sync.Mutex
)

func touchDirect() { lastUsedNano.Store(nowFunc().UnixNano()) }

func directIdle() time.Duration {
	return nowFunc().Sub(time.Unix(0, lastUsedNano.Load()))
}

// freshDirect returns the direct connection, replacing it first when it has
// been idle too long. ok is false when that replacement failed (nothing was
// sent).
func freshDirect() (c *rpc.Client, ok bool) {
	directMu.RLock()
	c, addr := direct, directAddr
	directMu.RUnlock()
	if c == nil || directIdle() <= idleRedialAfter {
		return c, true
	}
	redialMu.Lock()
	defer redialMu.Unlock()
	if directIdle() <= idleRedialAfter { // another caller already redialled
		directMu.RLock()
		c = direct
		directMu.RUnlock()
		return c, true
	}
	if err := connectDirect(addr); err != nil {
		// R2-LEDGER-01: the working connection is kept; at worst the
		// node dropped it and the call answers "Timeout", as a failed
		// redial did.
		logger.GetLogger().Printf("RPC redial after idle failed, keeping the connection: %v", err)
	}
	directMu.RLock()
	c = direct
	directMu.RUnlock()
	return c, true
}

// heloProbe is the request dialWorking sends; probeTimeout bounds the dial
// and its answer.
var (
	heloProbe    = common.BytesToLenAndBytes([]byte("HELO"))
	probeTimeout = 5 * time.Second
)

// dialWorking dials the node and returns the connection only once the node
// has answered a HELO on it (R2-LEDGER-01): the node accepts every TCP
// connection before it refuses one over its slot cap, so a connect alone
// proves nothing. A failed probe closes only the new connection.
func dialWorking(addr string) (*rpc.Client, error) {
	conn, err := net.DialTimeout("tcp", addr, probeTimeout)
	if err != nil {
		return nil, err
	}
	c := rpc.NewClient(conn)
	var reply []byte
	call := c.Go("Listener.Send", heloProbe, &reply, make(chan *rpc.Call, 1))
	select {
	case d := <-call.Done:
		if d.Error == nil {
			return c, nil
		}
		err = fmt.Errorf("RPC server at %s did not answer on a new connection: %w", addr, d.Error)
	case <-time.After(probeTimeout):
		err = fmt.Errorf("RPC server at %s did not answer on a new connection within %v", addr, probeTimeout)
	}
	c.Close()
	return nil, err
}

func connectDirect(addr string) error {
	c, err := dialWorking(addr)
	if err != nil {
		return err
	}
	directMu.Lock()
	old := direct
	direct, directAddr = c, addr
	directMu.Unlock()
	touchDirect()
	markTagStale() // a new connection: the node's tag is asked again
	if old != nil {
		old.Close()
	}
	return nil
}

func disconnectDirect() {
	directMu.Lock()
	old := direct
	direct = nil
	directMu.Unlock()
	if old != nil {
		old.Close()
	}
}

// redialDirect replaces a broken connection in the background, once at a time.
func redialDirect() {
	if !redialing.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer redialing.Store(false)
		directMu.RLock()
		addr := directAddr
		directMu.RUnlock()
		backoff := initialBackoff
		for connectDirect(addr) != nil {
			time.Sleep(backoff)
			backoff = nextBackoff(backoff)
		}
	}()
}

// Call performs one request/response, bounded by callTimeout. Without a
// direct connection it falls back to the serialized channel pair.
//
// A nil msg is a request SignRequest refused to build: it is answered with
// the reason and nothing is sent.
func Call(msg []byte) []byte {
	if msg == nil {
		return refusedReply()
	}
	c, ok := freshDirect()
	if !ok {
		// Nothing was written; "Timeout" is also what callers treat as
		// "outcome unknown", the safe reading for a TRAN.
		return []byte("Timeout")
	}
	if c == nil {
		reqMu.Lock()
		defer reqMu.Unlock()
		InRPC <- msg
		return <-OutRPC
	}
	touchDirect()
	var reply []byte
	call := c.Go("Listener.Send", msg, &reply, make(chan *rpc.Call, 1))
	timer := time.NewTimer(callTimeout)
	defer timer.Stop()
	select {
	case done := <-call.Done:
		touchDirect()
		if done.Error != nil {
			logger.GetLogger().Printf("RPC call failed: %v", done.Error)
			if done.Error == rpc.ErrShutdown {
				redialDirect()
			}
			return []byte("Timeout")
		}
		return reply
	case <-timer.C:
		logger.GetLogger().Printf("RPC call timed out after %v", callTimeout)
		return []byte("Timeout")
	}
}

func ConnectRPC(ip string) {
	address := ip + ":" + strconv.Itoa(tcpip.Ports[tcpip.RPCTopic])
	var client *rpc.Client
	var err error
	backoff := initialBackoff
	for {
		client, err = dialWorking(address)
		if err == nil {
			break
		}
		logger.GetLogger().Printf("Failed to connect to RPC server at %s: %v. Retrying in %v...", address, err, backoff)
		time.Sleep(backoff)
		backoff = nextBackoff(backoff) // NP-M6: exponential backoff
	}

	// The concurrent path used by Call gets its own connection.
	if err := connectDirect(address); err != nil {
		logger.GetLogger().Printf("concurrent RPC connection failed: %v; Call falls back to the shared channel", err)
	}

	// WH-C6: block on InRPC instead of polling with a 100ms sleep, which added
	// latency to every RPC and burned a wakeup 10x/second while idle.
	lastUse := nowFunc()
	for {
		line := <-InRPC
		if line == nil {
			// A request SignRequest refused to build: nothing is sent.
			OutRPC <- refusedReply()
			continue
		}
		muRPC.Lock()
		if nowFunc().Sub(lastUse) > idleRedialAfter {
			// AUD-M8: replace an idle connection before writing to it.
			if nc, derr := dialWorking(address); derr == nil {
				client.Close()
				client = nc
				markTagStale()
			}
		}
		var reply []byte // NP-M7: net/rpc gob sizes the reply slice itself; no fixed pre-alloc
		err = client.Call("Listener.Send", line, &reply)
		if err != nil {
			logger.GetLogger().Printf("RPC call failed: %v. Reconnecting...", err)
			OutRPC <- []byte("Timeout")
			reconnectBackoff := initialBackoff
			for {
				client, err = dialWorking(address)
				if err == nil {
					markTagStale()
					break
				}
				logger.GetLogger().Printf("Failed to reconnect to RPC server at %s: %v. Retrying in %v...", address, err, reconnectBackoff)
				time.Sleep(reconnectBackoff)
				reconnectBackoff = nextBackoff(reconnectBackoff) // NP-M6
			}
		} else {
			OutRPC <- reply
		}
		lastUse = nowFunc()
		muRPC.Unlock()
	}
}

// TransactionAccepted turns the node's reply to TRAN into an error unless the
// node actually accepted the transaction (S7-05): callers used to ignore the
// reply and tell the user "success" for a rejected transaction.
func TransactionAccepted(reply []byte) error {
	if string(reply) == "transaction sent" {
		return nil
	}
	if len(reply) == 0 {
		return errors.New("node gave no answer")
	}
	return errors.New(string(reply))
}

// SubmitTransaction sends a signed TRAN request and reports whether the node
// accepted it.
func SubmitTransaction(signedMsg []byte) error {
	return TransactionAccepted(Call(signedMsg))
}

// chainTagFromReply reads a CHTG answer: exactly 32 bytes, not all zero.
// Anything else ("Timeout", the node's error text) is no tag.
func chainTagFromReply(reply []byte) ([32]byte, error) {
	var tag [32]byte
	if len(reply) != len(tag) {
		return [32]byte{}, fmt.Errorf("node gave no chain tag: %q", reply)
	}
	copy(tag[:], reply)
	if tag == ([32]byte{}) {
		return [32]byte{}, errors.New("node answered a zero chain tag")
	}
	return tag, nil
}
