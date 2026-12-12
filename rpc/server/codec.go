package serverrpc

import (
	"bufio"
	"encoding/gob"
	"errors"
	"io"
	"net"
	"net/rpc"
	"sync/atomic"
	"time"

	"github.com/qwid-org/qwid-node/common"
)

// Per-connection bounds (R4-RPC-01, R4-RPC-02, HOSTSUPPLY-05). A request is
// at most common.MaxMsgSizeRPC (plus a header allowance) and must arrive
// whole within rpcRequestDeadline of its first byte; at most rpcMaxInFlight
// requests of one connection are read or handled at once - the next one
// waits unread, so a client that pipelines requests is held by TCP, not by
// goroutines; a reply must be written within rpcReplyWriteDeadline, or the
// connection is closed. Tests shorten them; rpcRequestDeadline, which they
// set while the shared listener reads it, is atomic.
var (
	rpcRequestDeadline    = newAtomicDuration(30 * time.Second)
	rpcReplyWriteDeadline = 30 * time.Second
)

const rpcMaxInFlight = 4

// gobReader preserves the standard net/rpc wire format. Decode reads one
// length-prefixed gob message at a time. Implementing ReadByte prevents
// gob from buffering bytes from the next request against this one's budget.
type gobReader struct {
	*bufio.Reader
	left int64
}

func (r *gobReader) ReadByte() (byte, error) {
	if r.left <= 0 {
		return 0, errors.New("RPC request too large")
	}
	b, err := r.Reader.ReadByte()
	if err == nil {
		r.left--
	}
	return b, err
}
func (r *gobReader) Read(p []byte) (int, error) {
	if int64(len(p)) > r.left {
		return 0, errors.New("RPC request too large")
	}
	n, err := r.Reader.Read(p)
	r.left -= int64(n)
	return n, err
}

type limitedCodec struct {
	conn   net.Conn
	dl     *idleDeadlineConn // nil when conn is not one (tests over net.Pipe)
	input  *gobReader
	dec    *gob.Decoder
	enc    *gob.Encoder
	output *bufio.Writer
	// slots holds one token per request being read or handled: taken once
	// a request's first byte arrived, released by its reply (or by a
	// header that did not decode, which gets none).
	slots chan struct{}
	// lastReply is when the last reply was written (unix nanoseconds; 0:
	// none yet), for the slot table's eviction (HOSTSUPPLY-04).
	lastReply atomic.Int64
}

// evictableSince says whether the connection may be evicted at now, and
// since when it has been idle: no request read or in flight, and never used
// for rpcEvictUnusedAfter after accepted, or idle rpcEvictIdleAfter since its
// last reply. ponytail: a request whose first byte is in flight while the
// server decides is lost with the connection; only a client idle that long
// would send it.
func (c *limitedCodec) evictableSince(accepted, now time.Time) (time.Time, bool) {
	if len(c.slots) > 0 {
		return time.Time{}, false
	}
	if r := c.lastReply.Load(); r != 0 {
		t := time.Unix(0, r)
		return t, now.Sub(t) >= rpcEvictIdleAfter
	}
	return accepted, now.Sub(accepted) >= rpcEvictUnusedAfter.get()
}

func newLimitedCodec(conn net.Conn) *limitedCodec {
	input := &gobReader{Reader: bufio.NewReader(conn)}
	output := bufio.NewWriter(conn)
	dl, _ := conn.(*idleDeadlineConn)
	return &limitedCodec{conn: conn, dl: dl, input: input, dec: gob.NewDecoder(input), enc: gob.NewEncoder(output), output: output,
		slots: make(chan struct{}, rpcMaxInFlight)}
}

// setUntil sets the read deadline of the request being read; zero returns
// to the idle deadline between requests.
func (c *limitedCodec) setUntil(t time.Time) {
	if c.dl == nil {
		return
	}
	if t.IsZero() {
		c.dl.until.Store(0)
		return
	}
	c.dl.until.Store(t.UnixNano())
}

func (c *limitedCodec) ReadRequestHeader(h *rpc.Request) error {
	// Wait for the next request under the idle deadline, holding no slot:
	// an idle connection has no request in flight.
	if _, err := c.input.Reader.Peek(1); err != nil {
		return err
	}
	c.slots <- struct{}{}
	c.setUntil(time.Now().Add(rpcRequestDeadline.get()))
	c.input.left = int64(common.MaxMsgSizeRPC) + 65536
	if err := c.dec.Decode(h); err != nil {
		// net/rpc sends no reply for a header it could not read.
		c.setUntil(time.Time{})
		<-c.slots
		return err
	}
	return nil
}
func (c *limitedCodec) ReadRequestBody(body any) error {
	defer c.setUntil(time.Time{})
	err := c.dec.Decode(body)
	if err != nil {
		c.conn.Close()
	}
	return err
}

// WriteResponse is called exactly once per request whose header was read
// (net/rpc answers an unknown method and a body it could not decode too),
// under net/rpc's send lock.
func (c *limitedCodec) WriteResponse(h *rpc.Response, body any) (err error) {
	defer func() {
		c.lastReply.Store(time.Now().UnixNano())
		<-c.slots
	}()
	defer func() {
		if err != nil {
			c.conn.Close() // the replies queued behind it fail at once
		}
	}()
	_ = c.conn.SetWriteDeadline(time.Now().Add(rpcReplyWriteDeadline))
	if err := c.enc.Encode(h); err != nil {
		return err
	}
	if err := c.enc.Encode(body); err != nil {
		return err
	}
	return c.output.Flush()
}
func (c *limitedCodec) Close() error { return c.conn.Close() }

var _ io.ByteReader = (*gobReader)(nil)
