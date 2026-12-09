package recoveryplan

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

func TestRetrySignedRecovery(t *testing.T) {
	s := Submission{Height: 100, Primary: true, Message: []byte("signed body")}
	s.Key.ByteValue[0] = 9
	var sent int
	height := int64(100)
	keys := `{"addresses":[]}`
	call := func(op string, data []byte) []byte {
		switch op {
		case "STAT":
			out, _ := common.Marshal(map[string]int64{"height": height}, common.StatDBPrefix)
			return out
		case "RBND":
			return []byte(`{"exists":true,"readyAt":102,"expiresAt":110}`)
		case "PUBA":
			return []byte(keys)
		case "TRAN":
			if !bytes.Equal(data, s.Message) {
				t.Fatal("signed body changed")
			}
			sent++
			if sent == 1 {
				return []byte("pool full")
			}
			return []byte("transaction sent")
		}
		t.Fatalf("unexpected operation %s", op)
		return nil
	}
	check := func(wantPending bool, wantError bool, wantSent int) {
		t.Helper()
		pending, msg, err := s.poll(call)
		if pending != wantPending || (err != nil) != wantError || sent != wantSent {
			t.Fatalf("height %d: pending %v, sent %d, status %q, err %v", height, pending, sent, msg, err)
		}
	}
	check(true, false, 0)
	height++
	check(true, false, 1)
	height++
	check(true, false, 2)
	keys = fmt.Sprintf(`{"addresses":[{"address":"%s","primary":true}]}`, s.Key.GetHex())
	check(false, false, 2)
	keys = `{}`
	height = 110
	check(false, true, 2)
}
