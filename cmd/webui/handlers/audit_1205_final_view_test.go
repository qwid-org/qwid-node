package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/wallet"
)

// AUD5-FINAL: a VIEW the node answers with the view error prefix (reverted,
// out of gas) is shown as an error, not as success with that text as output.
func TestCallSmartContractShowsViewError(t *testing.T) {
	w := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	w.SetPassword("final-view-test-password")
	acc, err := wallet.GenerateNewAccount(w, common.SigName())
	if err != nil {
		t.Skipf("cannot build wallet: %v", err)
	}
	w.Account1 = acc
	saved := testCurrentWallet()
	testReplaceWallet(&w)
	t.Cleanup(func() { testInstallWallet(saved) })

	if statistics.GetStatsManager() == nil {
		statistics.InitStatsManager()
	}
	stat, err := common.Marshal(statistics.GetStatsManager().Stats, common.StatDBPrefix)
	if err != nil {
		t.Fatal(err)
	}
	viewErr := common.RPCViewErrorPrefix + "execution reverted"
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case msg := <-clientrpc.InRPC:
				line, _, _ := common.BytesWithLenToBytes(msg)
				if len(line) >= 4 && string(line[:4]) == "VIEW" {
					clientrpc.OutRPC <- []byte(viewErr)
				} else {
					clientrpc.OutRPC <- stat
				}
			case <-stop:
				return
			}
		}
	}()
	t.Cleanup(func() { stop <- struct{}{} })

	body := `{"address":"0x00000000000000000000000000000000000000aa","inputData":"01"}`
	req := httptest.NewRequest("POST", "/api/smartcontract/call", strings.NewReader(body))
	rec := httptest.NewRecorder()
	CallSmartContract(rec, req)
	var resp map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("bad response %s: %v", rec.Body.String(), err)
	}
	if resp["success"] == "true" || resp["error"] != viewErr || rec.Code == http.StatusOK {
		t.Fatalf("a failed view was not reported as an error: %d %s", rec.Code, rec.Body.String())
	}
}
