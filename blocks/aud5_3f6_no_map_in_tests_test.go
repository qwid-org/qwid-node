package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/internal/statemapguard"
)

func TestBlocksTestsDoNotTouchStateMaps(t *testing.T) {
	statemapguard.Check(t, "..", "blocks")
}
