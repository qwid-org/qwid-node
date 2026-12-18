package main

import (
	"strings"
	"testing"
)

func TestChainIDRequiredBeforeReadingPhrase(t *testing.T) {
	for _, args := range [][]string{
		{"transfer"}, {"address", "-chain-id", "0"}, {"opening", "-chain-id", "-1"},
		{"stake", "-chain-id", "32768"},
	} {
		if err := run(args); err == nil || !strings.Contains(err.Error(), "-chain-id") {
			t.Fatalf("%v: want an explicit chain ID refusal, got %v", args, err)
		}
	}
}
