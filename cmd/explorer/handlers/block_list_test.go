package handlers

import (
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
)

func TestBlockListNamesProducerAndAttestations(t *testing.T) {
	b := blocks.Block{}
	b.BaseBlock.BaseHeader.DelegatedAccount = common.GetDelegatedAccountAddress(57)
	b.BaseBlock.Attestations = make([][]byte, 3)
	got := blockListItem(b)
	if got["producer"] != 57 || got["attestations"] != 3 {
		t.Errorf("producer %v, attestations %v; want 57 and 3", got["producer"], got["attestations"])
	}
}
