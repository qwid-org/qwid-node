package nonceServices

import (
	"os"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/internal/testhome"
)

// TestMain runs the package's tests with HOME pointed at a temporary
// directory: they create wallets, which live under HOME, and no test may
// touch the real ~/.qwid.
func TestMain(m *testing.M) {
	// The EVM state of tests that open no database lives in memory; a
	// node binds it to its database or stops (stage 2D).
	blocks.UseMemStateBackendForTest()
	os.Exit(testhome.Run(m))
}
