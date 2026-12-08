package vm

import (
	"os"
	"testing"

	"github.com/qwid-org/qwid-node/account"
)

func TestMain(m *testing.M) {
	account.UseMemStoreForTest()
	os.Exit(m.Run())
}
