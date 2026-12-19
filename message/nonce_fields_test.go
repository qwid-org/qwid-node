package message

import (
	"errors"
	"testing"
)

// Review 2026-12-18: the nonce decoder verified every TT/BB item of an "nn"
// message - up to 5,000 signature checks per message, outside the gossip
// verification budget and uncharged. A nonce message carries one nonce,
// under NN or SS, and nothing else.
func nonceMsg(fields map[[2]byte][][]byte) TransactionsMessage {
	return TransactionsMessage{BaseMessage: BaseMessage{Head: []byte("nn")}, TransactionsBytes: fields}
}

func TestNonceMessageWithATransactionFieldIsRefused(t *testing.T) {
	for _, f := range [][2]byte{{'T', 'T'}, {'B', 'B'}, {'X', 'Y'}} {
		m := nonceMsg(map[[2]byte][][]byte{{'N', 'N'}: {[]byte{1}}, f: {[]byte{2}}})
		if _, err := m.GetNonceTransactionsFromBytes(); !errors.Is(err, ErrNonceMessageShape) {
			t.Errorf("field %q beside NN: err %v, want ErrNonceMessageShape", f, err)
		}
	}
}

func TestNonceMessageWithMoreThanOneItemIsRefused(t *testing.T) {
	m := nonceMsg(map[[2]byte][][]byte{{'N', 'N'}: {[]byte{1}, []byte{2}}})
	if _, err := m.GetNonceTransactionsFromBytes(); !errors.Is(err, ErrNonceMessageShape) {
		t.Fatalf("two items: err %v, want ErrNonceMessageShape", err)
	}
	m = nonceMsg(map[[2]byte][][]byte{{'N', 'N'}: {[]byte{1}}, {'S', 'S'}: {[]byte{2}}})
	if _, err := m.GetNonceTransactionsFromBytes(); !errors.Is(err, ErrNonceMessageShape) {
		t.Fatalf("NN and SS: err %v, want ErrNonceMessageShape", err)
	}
	if _, err := nonceMsg(map[[2]byte][][]byte{}).GetNonceTransactionsFromBytes(); !errors.Is(err, ErrNonceMessageShape) {
		t.Fatalf("no item: err %v, want ErrNonceMessageShape", err)
	}
}

// Review 2026-12-19: NN with no item beside SS with one counted as one item,
// and the decoder then read the field it visited last - in about half the
// runs the empty one, an index panic, uncharged. An empty field is a bad shape.
func TestNonceMessageWithAnEmptyFieldIsRefused(t *testing.T) {
	for i := 0; i < 64; i++ { // map order varies between runs
		m := nonceMsg(map[[2]byte][][]byte{{'N', 'N'}: {}, {'S', 'S'}: {[]byte{1}}})
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("panic: %v", r)
				}
			}()
			if _, err := m.GetNonceTransactionsFromBytes(); !errors.Is(err, ErrNonceMessageShape) {
				t.Fatalf("empty NN beside SS: err %v, want ErrNonceMessageShape", err)
			}
		}()
	}
}
