package blocks

import (
	"math"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

func TestProducerShareAtInt64Limit(t *testing.T) {
	saved := common.AttestationProducerPerMille
	t.Cleanup(func() { common.AttestationProducerPerMille = saved })
	common.AttestationProducerPerMille = 900
	if got := producerShare(math.MaxInt64); got != 8301034833169298226 {
		t.Fatalf("producer share = %d", got)
	}
}
