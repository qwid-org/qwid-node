package core_test

import (
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/crypto/oqs"
)

// The phone's liboqs is built with the protocol's roster only
// (mobile/build/liboqs-android.sh, ALGS). A scheme the chain can vote in but
// the phone's library lacks would lock every wallet out after that vote: the
// list must be exactly oqs.ProtocolSchemes.
func TestRosterBuiltForPhones(t *testing.T) {
	b, err := os.ReadFile("../build/liboqs-android.sh")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^ALGS="([^"]+)"`).FindSubmatch(b)
	if m == nil {
		t.Fatal("no ALGS list in liboqs-android.sh")
	}
	var built []string
	for _, a := range strings.Split(string(m[1]), ";") {
		built = append(built, a)
	}
	var want []string
	for _, name := range oqs.ProtocolSchemes() {
		want = append(want, "SIG_"+strings.ToLower(strings.NewReplacer("-", "_", "+", "", "Dilithium", "dilithium_").Replace(name)))
	}
	sort.Strings(built)
	sort.Strings(want)
	if strings.Join(built, ";") != strings.Join(want, ";") {
		t.Fatalf("phone build list\n %v\nprotocol roster\n %v", built, want)
	}
}
