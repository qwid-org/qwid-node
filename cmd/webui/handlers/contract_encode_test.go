package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEncodeContractCallRoute(t *testing.T) {
	ask := func(args string) (int, map[string]string) {
		body, _ := json.Marshal(map[string]string{
			"abi":       `[{"type":"function","name":"mint","inputs":[{"name":"amount","type":"uint256"}],"outputs":[]}]`,
			"signature": "mint(uint256)", "arguments": args,
		})
		w := httptest.NewRecorder()
		EncodeContractCall(w, httptest.NewRequest("POST", "/api/smartcontract/encode", strings.NewReader(string(body))))
		out := map[string]string{}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return w.Code, out
	}
	code, out := ask("20000000000000000000")
	if code != http.StatusOK || out["data"] != "a0712d68"+strings.Repeat("0", 47)+"1158e460913d00000" || out["readable"] != "amount: 20000000000000000000" {
		t.Fatalf("%d %v", code, out)
	}
	if code, out = ask("1e18"); code != http.StatusBadRequest || out["data"] != "" || !strings.Contains(out["error"], "argument 1 (uint256 amount)") {
		t.Fatalf("%d %v", code, out)
	}
}
