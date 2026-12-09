package serverrpc

import (
	"bufio"
	"encoding/gob"
	"errors"
	"io"
	"net"
	"net/rpc"
	"time"

	"github.com/qwid-org/qwid-node/common"
)

// A request can carry a full transaction message plus its RPC envelope.
var maxRPCPayload = int(common.MaxMsgSizeRPC)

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
	conn    net.Conn
	input   *gobReader
	dec     *gob.Decoder
	enc     *gob.Encoder
	output  *bufio.Writer
	pending chan struct{}
}

func newLimitedCodec(conn net.Conn) *limitedCodec {
	input := &gobReader{Reader: bufio.NewReader(conn)}
	output := bufio.NewWriter(conn)
	return &limitedCodec{conn, input, gob.NewDecoder(input), gob.NewEncoder(output), output, make(chan struct{}, 4)}
}
func (c *limitedCodec) ReadRequestHeader(h *rpc.Request) error {
	c.pending <- struct{}{}
	if err := c.conn.SetReadDeadline(time.Now().Add(rpcReadIdleTimeout)); err != nil {
		return err
	}
	// Wait for the first byte under the idle deadline, then cap the full request.
	if _, err := c.input.Peek(1); err != nil {
		return err
	}
	if err := c.conn.SetReadDeadline(time.Now().Add(30 * time.Second)); err != nil {
		return err
	}
	c.input.left = int64(maxRPCPayload) + 1024 // gob envelope
	return c.dec.Decode(h)
}
func (c *limitedCodec) ReadRequestBody(body any) error {
	err := c.dec.Decode(body)
	if err != nil {
		c.conn.Close()
	}
	return err
}
func (c *limitedCodec) WriteResponse(h *rpc.Response, body any) error {
	defer func() { <-c.pending }()
	if err := c.conn.SetWriteDeadline(time.Now().Add(30 * time.Second)); err != nil {
		return err
	}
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
