package keyactions

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

func TestGasPrice(t *testing.T) {
	for text, want := range map[string]int64{"": DefaultGasPrice, " 1 ": 1, "100000": common.MaxGasPrice} {
		if got, err := GasPrice(text); err != nil || got != want {
			t.Fatalf("GasPrice(%q) = %d, %v; want %d", text, got, err, want)
		}
	}
	for _, text := range []string{"0", "-1", "100001", "1.5", "1e3", "x"} {
		if _, err := GasPrice(text); err == nil {
			t.Fatalf("GasPrice(%q) accepted", text)
		}
	}
}
