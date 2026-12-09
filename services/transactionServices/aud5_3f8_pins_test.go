package transactionServices

import (
	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"testing"
)

func TestSenderFundedInSameBlockIsUnpayableAtTip(t *testing.T) {
	k := admitSender(t, 0)
	account.ResetStateForTest()
	tx := k.signed(t, admitTx(k.addr, admitAddr(8), 1, common.GetHeight(), 2))
	if got := admitVerified(tx); got != refusedUnpayable {
		t.Fatalf("admission = %v, want refusedUnpayable", got)
	}
}
