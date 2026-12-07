package main

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/pubkeys"
)

// AUD5-3A-3: a failed read of the key registry stops the tool naming the
// read failure; a key not found or another error is not this stop.
func TestRegistryReadStopsTheTool(t *testing.T) {
	fault := fmt.Errorf("%w: registration record of 00: disk", pubkeys.ErrRegistryRead)
	msg := registryReadStop("reading the key list", fault)
	if msg == "" || !strings.Contains(msg, pubkeys.ErrRegistryRead.Error()) || !strings.Contains(msg, "reading the key list") {
		t.Fatalf("a registry read fault gives %q", msg)
	}
	for _, err := range []error{nil, pubkeys.ErrKeyNotFound, errors.New("other")} {
		if msg := registryReadStop("x", err); msg != "" {
			t.Fatalf("%v stops the tool: %q", err, msg)
		}
	}
}
