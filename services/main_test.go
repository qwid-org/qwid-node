package services

import (
	"os"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/internal/testhome"
)

// TestMain runs the package's tests with HOME pointed at a temporary
// directory, and the EVM state of tests that open no database in memory: a
// node binds it to its database or stops (stage 2D).
func TestMain(m *testing.M) {
	blocks.UseMemStateBackendForTest()
	os.Exit(testhome.Run(m))
}
