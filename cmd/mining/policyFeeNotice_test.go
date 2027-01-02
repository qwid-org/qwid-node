package main

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/oracles"
)

func TestPolicyFeeNotice(t *testing.T) {
	from := blocks.PolicyFeeActivation()
	if from != 100_000 {
		t.Fatalf("the rule begins at %d; the release announces 100,000", from)
	}
	if oracles.NoPriceFrom() != from {
		t.Fatalf("the price ends at %d, the notice names %d", oracles.NoPriceFrom(), from)
	}
	if s := policyFeeNotice(from - 1); !strings.Contains(s, "100000") {
		t.Fatalf("%q", s)
	}
	if s := policyFeeNotice(from); s != "" {
		t.Fatalf("still announced once in force: %q", s)
	}
}
