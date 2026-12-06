package nonceServices

import (
	"os"
	"testing"

	"github.com/qwid-org/qwid-node/internal/testhome"
)

// TestMain runs the package's tests with HOME pointed at a temporary
// directory: they create wallets, which live under HOME, and no test may
// touch the real ~/.qwid.
func TestMain(m *testing.M) {
	os.Exit(testhome.Run(m))
}
