package account

import (
	"bytes"
	"encoding/binary"
	"github.com/qwid-org/qwid-node/common"
	"math/rand"
	"testing"
)

func TestAccountReplyRoundTrip(t *testing.T) {
	r := rand.New(rand.NewSource(314))
	for i := 0; i < 70; i++ {
		var addr [common.AddressLength]byte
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
		if i == 0 && (binary.LittleEndian.Uint32(wire[common.AddressLength:]) != 9 || !bytes.Equal(wire[common.AddressLength+4:common.AddressLength+13], make([]byte, 9))) {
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
