package contractreply

import (
	"reflect"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

func TestReplyRoundTripAndNonAnswers(t *testing.T) {
	want := Reply{Status: Reverted, Height: 77, Gas: 1234, Data: []byte{1, 2, 3}}
	wire := want.Encode(CVEW)
	if got, err := Parse(CVEW, wire); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v %v", got, err)
	}
	badStatus := append([]byte{}, wire...)
	badStatus[2] = 3
	for _, b := range [][]byte{nil, wire[:18], badStatus, []byte(common.RPCViewBusyReply), []byte("CVEW: the node could not read its state"),
		[]byte("Invalid operation"), []byte("Invalid signature: a longer text"), Reply{Height: -1}.Encode(CVEW), Reply{Gas: -1}.Encode(CVEW), want.Encode("SM")} {
		if r, err := Parse(CVEW, b); err == nil {
			t.Errorf("%q read as %+v", b, r)
		}
	}
}
