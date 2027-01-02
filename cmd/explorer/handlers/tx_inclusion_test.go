package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// A transaction's page names the block that carries it, not the height it was
// signed for, says when its contract failed, and keeps every digit of the nonce.
func TestTransactionInclusionAndResult(t *testing.T) {
	block59 := "IH" + string(common.GetByteInt64(59))
	const nonce = 5302952656238188768
	for name, c := range map[string]struct {
		location, incl string
		run            func(*transactionsDefinition.Transaction)
		block          any
		status, reason any
	}{
		"failed call": {"confirmed_db", block59, func(tx *transactionsDefinition.Transaction) {
			tx.RecordExecution("trace", errors.New("execution reverted: too early"))
		}, 59.0, "failed", "execution reverted: too early"},
		"completed call":  {"confirmed_db", block59, func(tx *transactionsDefinition.Transaction) { tx.RecordExecution("trace", nil) }, 59.0, "completed", nil},
		"transfer":        {"confirmed_db", block59, nil, 59.0, nil, nil},
		"older body":      {"confirmed_db", block59, func(tx *transactionsDefinition.Transaction) { tx.OutputLogs = []byte("PC 0 PUSH1\nfailed") }, 59.0, nil, nil},
		"held in escrow":  {"confirmed_db+escrow", block59, nil, 59.0, nil, nil},
		"older node":      {"confirmed_db", "Invalid signature with length 0", nil, nil, nil, nil},
		"node read fault": {"confirmed_db", "INCL: cannot read the transaction index: x", nil, nil, nil, nil},
		"pending":         {"memory_main", block59, func(tx *transactionsDefinition.Transaction) { tx.RecordExecution("", errors.New("undone")) }, nil, nil, nil},
	} {
		tx := transactionsDefinition.Transaction{Height: 58, GasPrice: 10}
		tx.TxParam.Nonce = nonce
		if err := tx.CalcHashAndSet(); err != nil {
			t.Fatal(err)
		}
		var err error
		if tx.Signature, err = common.GetSignatureFromBytes(make([]byte, common.SignatureLength()), tx.TxParam.Sender); err != nil {
			t.Fatal(err)
		}
		if c.run != nil {
			c.run(&tx)
		}
		dets := append(append([]byte("TX"), byte(len(c.location))), append([]byte(c.location), tx.GetBytes()...)...)
		stop, done := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(done)
			for {
				select {
				case <-stop:
					return
				case req := <-clientrpc.InRPC:
					if bytes.Contains(req, []byte("INCL")) && bytes.HasSuffix(req, tx.Hash.GetBytes()) {
						clientrpc.OutRPC <- []byte(c.incl)
					} else {
						clientrpc.OutRPC <- dets
					}
				}
			}
		}()
		code, m, body := get(GetTransaction, "/api/tx?hash="+tx.Hash.GetHex())
		close(stop)
		<-done
		if code != 200 || m["blockHeight"] != c.block || m["executionStatus"] != c.status || m["executionReason"] != c.reason ||
			m["height"] != 58.0 || m["nonce"] != "5302952656238188768" {
			t.Errorf("%s: %d %s", name, code, body)
		}
	}
}

func TestPageShowsFailureAndBlock(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed: the page's functions are not run")
	}
	js, err := os.ReadFile("../static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	script := ""
	for _, name := range []string{"esc", "locationBadge", "statusBadge", "txHeight"} {
		f := regexp.MustCompile(`(?s)\nfunction ` + name + `\(\w+\) \{.*?\n\}\n`).Find(js)
		if f == nil {
			t.Fatalf("app.js has no %s", name)
		}
		script += string(f)
	}
	script += `const c = 'confirmed_db';
process.stdout.write(JSON.stringify([statusBadge({location: c, executionStatus: 'failed'}), statusBadge({location: c, executionStatus: 'completed'}),
  statusBadge({location: c}), txHeight({height: 58, blockHeight: 59}), txHeight({height: 58}), txHeight({height: 0, blockHeight: 0})]));`
	out, err := exec.Command(nodeBin, "-e", script).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var got []any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	str := func(i int, key string) string {
		if m, ok := got[i].(map[string]any); ok {
			return m[key].(string)
		}
		return got[i].(string)
	}
	if !strings.Contains(str(0, ""), "Failed") || strings.Contains(str(0, ""), "Confirmed") ||
		!strings.Contains(str(1, ""), "Confirmed") || !strings.Contains(str(2, ""), "Confirmed") ||
		str(3, "label") != "Block Height" || !strings.Contains(str(3, "html"), "#/block/59") ||
		str(4, "label") != "Signed at Height" || str(4, "html") != "58" || !strings.Contains(str(5, "html"), "#/block/0") {
		t.Errorf("%s", out)
	}
}
