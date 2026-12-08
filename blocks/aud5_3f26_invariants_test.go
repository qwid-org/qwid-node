package blocks_test

import (
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"testing"
)

func TestCheckInvariantsAfterEveryConvertedSuite(t *testing.T) {
	c := newAccountParityChain(t)
	for i := 0; i < 30; i++ {
		c.Next(t)
	}
	wiredchain.RequireNativeInvariants(t)
}
