package qtwidgets

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/crypto"
)

// A contract call shows its values, with the hex kept; an error stays as sent.
func TestContractCallText(t *testing.T) {
	const abi = `[{"type":"function","name":"ticketsSold","inputs":[],"outputs":[{"type":"uint256","name":""}]}]`
	call := crypto.Keccak256([]byte("ticketsSold()"))[:4]
	three := strings.Repeat("0", 63) + "3"
	if m, out := contractCallText(abi, call, three); m != "3" || !strings.Contains(out, "Result:\n3\n") || !strings.HasSuffix(out, three) {
		t.Errorf("value: %q, %q", m, out)
	}
	if m, out := contractCallText("", call, three); !strings.HasPrefix(m, "Not decoded: ") || !strings.HasSuffix(out, three) {
		t.Errorf("no ABI: %q, %q", m, out)
	}
	if m, out := contractCallText(abi, call, "VIEW: execution reverted"); m != "VIEW: execution reverted" || out != m {
		t.Errorf("error: %q, %q", m, out)
	}
}
