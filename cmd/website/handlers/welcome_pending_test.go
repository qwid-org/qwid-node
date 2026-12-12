package handlers

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// R2-WEB-02, website half (fix plan 07; adopted from the research test
// TestResearchR2Web02_PendingWelcomeNeedsSupport): DETS's pool_db is a body
// waiting for a block, not a void. Inside the payment's window it is pending,
// never "contact support".
func TestPendingWelcomeIsNotSentToSupport(t *testing.T) {
	e := newM2Env(t)
	m2Verified(t, "eve")
	tryPayWelcome("eve") // sent; the pool took it
	e.loc = "pool_db"
	e.nodeHeight = m2TxHeight + 1
	msg := tryPayWelcome("eve")
	if strings.Contains(msg, "support") || !strings.Contains(msg, "still being processed") {
		t.Fatalf("R2-WEB-02: a welcome payment pending in the node's pool database was answered %q", msg)
	}
	if e.builds != 1 || !Users.GetEntry("eve").WelcomePaid {
		t.Fatalf("a pending payment was released: builds=%d", e.builds)
	}
}

// After the window the pool_db body can no longer be included: the claim is
// released and paid once more, as for an unknown hash.
func TestStalePoolBodyWelcomeIsRepaidOnce(t *testing.T) {
	e := newM2Env(t)
	m2Verified(t, "eve")
	tryPayWelcome("eve")
	e.loc = "pool_db"
	e.nodeHeight = m2TxHeight + common.MaxTransactionAgeBlocks + common.MaxForkRewindDepth + 1
	tryPayWelcome("eve")
	if e.builds != 2 || e.submits != 2 {
		t.Fatalf("a pool_db body past its window: builds=%d submits=%d, want one repayment", e.builds, e.submits)
	}
	tryPayWelcome("eve") // the new payment is confirmed (h[0] != 1)
	if e.builds != 2 {
		t.Fatalf("paid a third time: builds=%d", e.builds)
	}
}
