package handlers

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// "Review deployment" sends recipient 0 with the bytecode: that is a
// deployment. Without contract data 0 stays refused.
func TestDeploymentRecipient(t *testing.T) {
	if a, err := recipientFromInput("0", true); err != nil || a != common.EmptyAddress() {
		t.Errorf("deployment: %v, %v", a, err)
	}
	if a, err := recipientFromInput("7", false); err != nil || a != common.GetDelegatedAccountAddress(7) {
		t.Errorf("delegated account 7: %v, %v", a, err)
	}
	for _, bad := range []struct {
		text string
		data bool
	}{{"0", false}, {"", true}, {"256", true}, {"-1", true}, {"x", true}} {
		if _, err := recipientFromInput(bad.text, bad.data); err == nil {
			t.Errorf("%q (contract data %v) was accepted", bad.text, bad.data)
		}
	}
}
