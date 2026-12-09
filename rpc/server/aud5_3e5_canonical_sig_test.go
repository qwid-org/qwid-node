package serverrpc

import (
	"bytes"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// Stage 3E section 5 (CRYPTOIMPL-02): a signed RPC request's signature
// follows the canonical encoding - flag exactly 0 or 1, the body exactly the
// scheme's length (the table of the other verify sites is
// blocks.TestSignatureFlagMustBeZeroOrOne).
func TestSignatureFlagMustBeZeroOrOne(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	withEmptyPools(t)
	_, user := withNodeAndUserWallets(t)
	line := append([]byte("PEND"), user.MainAddress.GetBytes()...)
	guardLen := len(common.BytesToLenAndBytes(line)) + common.RPCGuardLength
	send := func(req []byte) string {
		l := &Listener{remoteIP: "127.0.0.1"}
		var reply []byte
		if err := l.Send(req, &reply); err != nil {
			t.Fatal(err)
		}
		return string(reply)
	}
	accepted := func(reply string) bool { return strings.HasPrefix(reply, "[") }

	// A secondary-signed request under flags 2..255 (fresh guards: a refused
	// request does not use its guard up).
	if !common.IsPaused2() {
		if reply := send(signRequest(t, user, line, false)); !accepted(reply) {
			t.Fatalf("control: a canonical secondary-signed request was refused: %q", reply)
		}
	}
	for f := 2; f <= 255; f++ {
		req := signRequest(t, user, line, false)
		req[guardLen] = byte(f)
		if reply := send(req); accepted(reply) {
			t.Fatalf("a request signed under flag %d was accepted", f)
		}
	}

	// A primary signature with its trailing zeros removed.
	var req []byte
	for i := 0; i < 200 && (len(req) == 0 || req[len(req)-1] != 0); i++ {
		req = signRequest(t, user, line, true)
	}
	if req[len(req)-1] != 0 {
		t.Fatal("no primary signature ending in a zero byte in 200 draws")
	}
	trimmed := append(append([]byte(nil), req[:guardLen+1]...), bytes.TrimRight(req[guardLen+1:], "\x00")...)
	if reply := send(trimmed); accepted(reply) {
		t.Fatalf("a request whose signature lost its trailing zeros was accepted: %q", reply)
	}
	if reply := send(req); !accepted(reply) {
		t.Fatalf("control: the canonical primary-signed request was refused: %q", reply)
	}
}
