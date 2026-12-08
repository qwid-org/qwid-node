package account_test

import (
	"testing"

	"github.com/qwid-org/qwid-node/internal/statemapguard"
)

func TestNoTestOutsideAccountTouchesStateMaps(t *testing.T) {
	statemapguard.Check(t, "..", ".")
}
