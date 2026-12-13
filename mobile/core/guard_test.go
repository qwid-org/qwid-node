package core_test

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/internal/testhome"
)

func TestMain(m *testing.M) { os.Exit(testhome.Run(m)) }

const module = "github.com/qwid-org/qwid-node/"

// The phone cannot load the node's packages: common ends the process without
// a node's .env, and wallet and transactionsDefinition link RocksDB.
func TestCoreImportsNoNodePackage(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", module+"mobile/core", module+"mobile/bind").Output()
	if err != nil {
		// mobile/bind may not exist yet in an early task: list the core alone.
		out, err = exec.Command("go", "list", "-deps", module+"mobile/core").Output()
		if err != nil {
			t.Fatal(err)
		}
	}
	forbidden := []string{"common", "database", "account", "wallet", "transactionsDefinition", "pubkeys", "tcpip", "keyactions", "rpc/client", "rpc/server", "core/stateDB", "blocks"}
	for _, dep := range strings.Fields(string(out)) {
		for _, f := range forbidden {
			if dep == module+f {
				t.Errorf("the mobile core links %s", dep)
			}
		}
	}
}
