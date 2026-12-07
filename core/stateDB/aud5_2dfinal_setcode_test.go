package stateDB

import (
	"encoding/hex"
	"strings"
	"testing"
)

// Stage 2D final review (rulings): SetCode's refusal to replace persisted
// code is a caller-bug guard, unreachable from block execution; were it
// reached, it surfaced only as a local storage fault on per-block nodes. It
// now leaves its own log line naming the address and the cause.
func TestSetCodeRefusalIsLogged(t *testing.T) {
	var got []string
	saved := codeRefusalLog
	codeRefusalLog = func(m string) { got = append(got, m) }
	t.Cleanup(func() { codeRefusalLog = saved })

	s := mustOpen(t, NewMemBackend())
	mustPersist(t, s, 0)
	a := tAddr(9)
	must(t, s.SetNonce(a, 1))
	must(t, s.SetCode(a, []byte{0x60, 0x00}))
	mustPersist(t, s, 1)
	must(t, s.SetCode(a, []byte{0x60, 0x00})) // the same code: no change, no line
	if len(got) != 0 {
		t.Fatalf("a no-change SetCode logged %q", got)
	}
	if err := s.SetCode(a, nil); err == nil {
		t.Fatal("clearing persisted code was accepted")
	}
	if len(got) != 1 {
		t.Fatalf("%d log lines, want 1", len(got))
	}
	if !strings.Contains(got[0], hex.EncodeToString(a[:])) || !strings.Contains(got[0], "caller bug") {
		t.Fatalf("the log line %q does not name the address and the caller bug", got[0])
	}
}
