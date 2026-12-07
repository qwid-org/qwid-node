package tcpip

import (
	"fmt"
	"os"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/internal/testhome"
)

// TestMain runs the package's tests with HOME pointed at a temporary
// directory: they create wallets, which live under HOME, and no test may
// touch the real ~/.qwid. It sets a ChainTag, as the node does before its
// listeners start: handshake v2 signs common.SigningMessage(KindP2P, ...)
// and carries the network in its hello. Tests replace it with
// common.SetChainTagForTest / ClearChainTagForTest, which restore this one.
func TestMain(m *testing.M) {
	if err := common.SetChainTag([32]byte{0x7E, 0x57, 0x7A, 0x67}); err != nil {
		fmt.Fprintln(os.Stderr, "cannot set the test chain tag:", err)
		os.Exit(1)
	}
	os.Exit(testhome.Run(m))
}
