package recoveryplan

import (
	"fmt"
	"os"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/internal/testhome"
)

// TestMain binds the package's tests to one network (stage 2A): recovery
// secrets derive under the ChainTag. A test that needs another tag, or none,
// uses common.SetChainTagForTest / ClearChainTagForTest.
func TestMain(m *testing.M) {
	if err := common.SetChainTag([32]byte{0x7E, 0x57, 'p', 'l', 'a', 'n'}); err != nil {
		fmt.Fprintln(os.Stderr, "cannot set the test chain tag:", err)
		os.Exit(1)
	}
	// Wallets are created under HOME: never the real one.
	os.Exit(testhome.Run(m))
}
