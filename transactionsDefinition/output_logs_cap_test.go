package transactionsDefinition

import (
	"errors"
	"strings"
	"testing"
)

// Review 2026-12-18: the stored execution output had no bound. A loop of
// empty LOG0 events writes about 0.8 byte of log JSON per gas into every
// node's archive, for good. What a node keeps per transaction is bounded;
// the outcome header is always kept whole.
func TestExecutionOutputIsBounded(t *testing.T) {
	trace := strings.Repeat(`{"address":"0x00","topics":[],"data":"0x"},`, 400_000) // ~17 MB
	var tx Transaction
	tx.RecordExecution(trace, nil)
	if len(tx.OutputLogs) > MaxExecutionOutputBytes {
		t.Fatalf("kept %d bytes, the bound is %d", len(tx.OutputLogs), MaxExecutionOutputBytes)
	}
	if st, _ := tx.ExecutionResult(); st != "completed" {
		t.Fatalf("outcome %q after the cut, want completed", st)
	}
	if !strings.Contains(string(tx.OutputLogs), "not kept") {
		t.Fatal("the cut is not marked")
	}

	long := errors.New(strings.Repeat("x", 2*MaxExecutionOutputBytes))
	tx.RecordExecution(trace, long)
	if len(tx.OutputLogs) > MaxExecutionOutputBytes {
		t.Fatalf("failure: kept %d bytes", len(tx.OutputLogs))
	}
	if st, _ := tx.ExecutionResult(); st != "failed" {
		t.Fatalf("outcome %q, want failed", st)
	}

	tx.RecordExecution("short", nil)
	if string(tx.OutputLogs) != "QWID execution: completed\nshort" {
		t.Fatalf("a short output changed: %q", tx.OutputLogs)
	}
}

// Review 2026-12-19: the EVM log events come after the opcode trace
// (blocks/evaluate.go), and the trace of an ordinary token transfer passes
// 64 KiB, so the bound cut exactly the events. The trace is cut first; the
// events are kept whole while they fit.
func TestExecutionOutputKeepsEventsAfterALongTrace(t *testing.T) {
	trace := strings.Repeat("Scope: {stack and memory of one opcode}\n", 10_000) // ~400 KB
	events := "\nEVM Logs:\n" + `[{"address":"0x01","topics":["0xddf252ad"],"data":"0x2a"}]`
	var tx Transaction
	tx.RecordExecution(trace+events, nil)
	if len(tx.OutputLogs) > MaxExecutionOutputBytes {
		t.Fatalf("kept %d bytes, the bound is %d", len(tx.OutputLogs), MaxExecutionOutputBytes)
	}
	if !strings.HasSuffix(string(tx.OutputLogs), events) {
		t.Fatalf("the events were cut: output ends %q", tail(tx.OutputLogs))
	}
	if !strings.Contains(string(tx.OutputLogs), "not kept") {
		t.Fatal("the trace's cut is not marked")
	}
	if st, _ := tx.ExecutionResult(); st != "completed" {
		t.Fatalf("outcome %q, want completed", st)
	}
}

func tail(b []byte) string {
	if len(b) > 120 {
		return string(b[len(b)-120:])
	}
	return string(b)
}
