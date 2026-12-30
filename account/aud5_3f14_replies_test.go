package account

import (
	"bytes"
	"encoding/binary"
	"github.com/qwid-org/qwid-node/common"
	"math/rand"
	"strings"
	"testing"
)

func TestAccountReplyRoundTrip(t *testing.T) {
	r := rand.New(rand.NewSource(314))
	for i := 0; i < 70; i++ {
		var addr [20]byte
		r.Read(addr[:])
		a := Account{Address: addr}
		if i != 0 {
			a.Balance = r.Int63()
			a.RecoveryPendingHeight = int64(i)
			r.Read(a.RecoveryPendingCommit[:])
			a.TransactionsRecipient = []common.Hash{{byte(i)}}
		}
		wire := EncodeAccountReply(addr, a, int64(i), int64(i*2))
		gotAddr, got, sent, received, err := DecodeAccountReply(wire)
		if err != nil || gotAddr != addr || sent != int64(i) || received != int64(i*2) || !bytes.Equal(got.ReplyBytes(), wire) {
			t.Fatalf("round trip %d: %v", i, err)
		}
		if i == 0 && (binary.LittleEndian.Uint32(wire[20:]) != 9 || !bytes.Equal(wire[24:33], make([]byte, 9))) {
			t.Fatal("incorrect default account encoding")
		}
		for cut := range wire {
			if _, _, _, _, err := DecodeAccountReply(wire[:cut]); err == nil {
				t.Fatalf("accepted truncation at %d", cut)
			}
		}
		if _, _, _, _, err := DecodeAccountReply(append(wire, 0)); err == nil {
			t.Fatal("accepted trailing byte")
		}
	}
}

// The node's own words come back; an account is never taken for them.
func TestAccountReplyNodeText(t *testing.T) {
	for _, text := range []string{"Invalid signature", "Private operations only allowed from localhost"} {
		var a Account
		if err := a.ReadReply([]byte(text)); err == nil || err.Error() != "the node answered: "+text {
			t.Fatalf("%q: %v", text, err)
		}
	}
	for _, b := range [][]byte{nil, []byte("line\nbreak"), []byte("esc\x1b[31m"), {0xff, 'a'}, []byte(strings.Repeat("a", maxNodeText+1))} {
		var a Account
		if err := a.ReadReply(b); err == nil || strings.Contains(err.Error(), "the node answered") {
			t.Fatalf("%q: %v", b, err)
		}
	}
	addr := [20]byte([]byte("Invalid signature..."))
	wire := EncodeAccountReply(addr, Account{Address: addr, Balance: 0x4141414141414141}, 0, 0)
	if got, a, _, _, err := DecodeAccountReply(wire); err != nil || got != addr || a.Balance != 0x4141414141414141 {
		t.Fatalf("an account of printable bytes: %v", err)
	}
}
