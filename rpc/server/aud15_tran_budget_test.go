package serverrpc

import (
	"strings"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Audit 2026-12-15: RPC TRAN was outside every verification budget, so a
// local program (the website's users through it) could keep the node
// verifying signatures without bound. One budget for all RPC connections,
// apart from the gossip budget.

func TestTranBudgetWholeBatchOrNothing(t *testing.T) {
	b := &tranBudget{limit: tranVerifyBudget, window: tranVerifyWindow}
	now := time.Unix(1_800_000_000, 0)
	full := int(common.MaxTransactionsPerBlock)

	if ok, _ := b.reserve(full, now); !ok {
		t.Fatal("a full block's batch was refused on a free budget")
	}
	// Another connection draws on the same budget.
	if ok, _ := b.reserve(full, now.Add(time.Second)); !ok {
		t.Fatal("the second batch within the budget was refused")
	}
	ok, retry := b.reserve(1, now.Add(2*time.Second))
	if ok {
		t.Fatalf("budget %d exceeded by a third connection", tranVerifyBudget)
	}
	if retry <= 0 || retry > tranVerifyWindow {
		t.Fatalf("retry hint %v, want within the window", retry)
	}
	// The window over, service resumes.
	if ok, _ := b.reserve(full, now.Add(tranVerifyWindow)); !ok {
		t.Fatal("refused after the window passed")
	}
	// A batch that does not fit takes nothing.
	if ok, _ := b.reserve(full+1, now.Add(tranVerifyWindow)); ok {
		t.Fatal("a batch larger than what is left was taken")
	}
	if ok, _ := b.reserve(full, now.Add(tranVerifyWindow)); !ok {
		t.Fatal("the refused batch used budget: what was left no longer fits")
	}
	// A batch above the whole budget can never fit: refused, not waited for.
	if ok, _ := (&tranBudget{limit: 10, window: time.Second}).reserve(11, now); ok {
		t.Fatal("a batch above the whole budget was taken")
	}
}

func TestTRANOverBudgetIsRefusedWholeAndResumes(t *testing.T) {
	victim := m1RPCNewKey(t)
	m1RPCState(t, victim)
	saved := tranVerify
	clock := time.Unix(1_800_000_000, 0)
	tranVerify = &tranBudget{limit: 2, window: tranVerifyWindow}
	tranNow = func() time.Time { return clock }
	t.Cleanup(func() { tranVerify, tranNow = saved, time.Now })

	// A transaction that fails verification spends budget too.
	forged := m1RPCTransfer(victim.addr, 1)
	m1RPCNewKey(t).sign(t, &forged)
	if reply := m1TRAN(t, tcpip.TransactionTopic, forged); !strings.HasPrefix(reply, "transaction rejected") || strings.Contains(reply, "send it again later") {
		t.Fatalf("a forged transaction was answered %q", reply)
	}
	first := m1RPCTransfer(victim.addr, 2)
	victim.sign(t, &first)
	if reply := m1TRAN(t, tcpip.TransactionTopic, first); reply != "transaction sent" {
		t.Fatalf("a valid transaction within the budget was answered %q", reply)
	}

	second := m1RPCTransfer(victim.addr, 3)
	victim.sign(t, &second)
	reply := m1TRAN(t, tcpip.TransactionTopic, second)
	// "transaction rejected": a definite refusal, the wallet may send again;
	// "send it again later": what the public API maps to its busy reason.
	if !strings.HasPrefix(reply, "transaction rejected") || !strings.Contains(reply, "send it again later") {
		t.Fatalf("over budget the node answered %q", reply)
	}
	if transactionsPool.PoolsTx.TransactionExists(second.Hash.GetBytes()) {
		t.Fatal("a transaction refused for the budget was pooled")
	}

	clock = clock.Add(tranVerifyWindow)
	if reply := m1TRAN(t, tcpip.TransactionTopic, second); reply != "transaction sent" {
		t.Fatalf("after the window the same transaction was answered %q", reply)
	}
}
