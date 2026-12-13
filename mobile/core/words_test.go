package core_test

import (
	"reflect"
	"testing"

	"github.com/qwid-org/qwid-node/crypto/oqs"
	core "github.com/qwid-org/qwid-node/mobile/core"
)

func TestWordsWithPrefix(t *testing.T) {
	for _, c := range []struct {
		prefix string
		want   []string
	}{
		{"zo", []string{"zone", "zoo"}},
		{"ZoN", []string{"zone"}},
		{"abs", []string{"absent", "absorb", "abstract", "absurd"}},
		{"zoo", []string{"zoo"}},
		{"qq", nil},
		{"", nil},
		{"a", nil}, // too many to be a help: nothing below two letters
		{"ab1", nil},
	} {
		if got := core.WordsWithPrefix(c.prefix, 6); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q: %v, want %v", c.prefix, got, c.want)
		}
	}
	if got := core.WordsWithPrefix("ab", 3); len(got) != 3 || got[0] != "abandon" {
		t.Errorf("limit: %v", got)
	}
}

// The library on this machine has the whole roster, so the roster check of
// the self-test passes here; a phone library built without one fails it.
func TestRosterCheck(t *testing.T) {
	if err := core.CheckRoster(oqs.IsSigEnabled); err != nil {
		t.Fatal(err)
	}
	missing := func(name string) bool { return name != "MAYO-3" && oqs.IsSigEnabled(name) }
	err := core.CheckRoster(missing)
	if codeOf(err) != core.CodeSelfTestLiboqs {
		t.Fatalf("a library without MAYO-3: %v", err)
	}
}
