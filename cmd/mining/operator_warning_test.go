package main

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// Final review I2: a node whose wallet 0 is not the operator of its
// DELEGATED_ACCOUNT is told at start-up that it will not produce.
func TestOperatorMismatchWarning(t *testing.T) {
	var self, other [common.AddressLength]byte
	self[0], other[0] = 1, 2
	if msg := operatorMismatch(1, self, self, true, 0); msg != "" {
		t.Fatalf("the operator itself is warned: %s", msg)
	}
	for name, msg := range map[string]string{
		"another operator": operatorMismatch(1, self, other, true, 0),
		"no operator":      operatorMismatch(1, self, other, false, 0),
	} {
		if !strings.HasPrefix(msg, "WARNING: ") || !strings.Contains(msg, "will not produce") {
			t.Fatalf("%s: %q", name, msg)
		}
	}
}

// Stage 2C: a recorded operator change is announced - to the node it hands
// the account to and, as a WARNING, to the node it takes the account from.
func TestPendingOperatorNote(t *testing.T) {
	var self, other [common.AddressLength]byte
	self[0], other[0] = 1, 2
	if msg := pendingOperatorNote(1, self, other, false, other, 0); msg != "" {
		t.Fatalf("nothing pending, yet: %q", msg)
	}
	if msg := pendingOperatorNote(1, self, other, true, self, 9000); !strings.Contains(msg, "9000") || strings.HasPrefix(msg, "WARNING") {
		t.Fatalf("the next operator: %q", msg)
	}
	if msg := pendingOperatorNote(1, self, self, true, other, 9000); !strings.HasPrefix(msg, "WARNING: ") || !strings.Contains(msg, "9000") {
		t.Fatalf("the departing operator: %q", msg)
	}
	if msg := pendingOperatorNote(1, self, other, true, [common.AddressLength]byte{}, 9000); msg != "" {
		t.Fatalf("a change between other nodes: %q", msg)
	}
}
