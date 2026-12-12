package main

import "testing"

// OPS-11: the explorer listens on loopback unless BIND_ADDRESS says
// otherwise.
func TestDefaultBindIsLoopback(t *testing.T) {
	t.Setenv("BIND_ADDRESS", "")
	if h := explorerBindHost(); h != "127.0.0.1" {
		t.Fatalf("default bind host %q, want 127.0.0.1", h)
	}
	t.Setenv("BIND_ADDRESS", "0.0.0.0")
	if h := explorerBindHost(); h != "0.0.0.0" {
		t.Fatalf("BIND_ADDRESS=0.0.0.0 gave %q", h)
	}
}
