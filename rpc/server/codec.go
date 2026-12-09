package serverrpc

import (
	"bufio"
	"encoding/gob"
	"errors"
	"io"
	"net"
	"net/rpc"
)

// A request can carry a full transaction message plus its RPC envelope.
const maxRPCPayload = 16 << 20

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
	input  *gobReader
	dec    *gob.Decoder
	enc    *gob.Encoder
	output *bufio.Writer
}

func newLimitedCodec(conn net.Conn) *limitedCodec {
	input := &gobReader{Reader: bufio.NewReader(conn)}
	output := bufio.NewWriter(conn)
	return &limitedCodec{conn, input, gob.NewDecoder(input), gob.NewEncoder(output), output}
}
func (c *limitedCodec) ReadRequestHeader(h *rpc.Request) error {
	c.input.left = maxRPCPayload + 65536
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
