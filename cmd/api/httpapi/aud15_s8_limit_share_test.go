package httpapi

import (
	"fmt"
	"testing"

	"github.com/qwid-org/qwid-node/internal/clientip"
)

// Audit 2026-12-15 S8: one source range cannot take the whole table of the
// rate limiter. Rotating addresses inside one IPv6 allocation used to fill
// it, after which every source not seen yet was refused.
func TestOneRangeCannotFillTheLimiterTable(t *testing.T) {
	const maxKeys = 640
	l := newLimiter(readLimit, maxKeys)
	l.now = func() int64 { return 1_000_000 }
	share := maxKeys / clientip.RangeShareDivisor
	// An attacker walks /48s of one /32, one request each.
	admitted := 0
	for i := 0; i < 4*maxKeys; i++ {
		ip := fmt.Sprintf("2001:db8:%x:1::1", i)
		if l.allow(clientip.Keys(ip), clientip.Range(ip)) {
			admitted++
		}
	}
	if admitted == 0 {
		t.Fatal("the range was refused outright")
	}
	if n := len(l.counts); n > share+2 {
		t.Fatalf("one range holds %d of %d table entries, its share is %d", n, maxKeys, share)
	}
	// A client of another range still gets its first request, IPv6 or IPv4.
	for _, ip := range []string{"2a02:a31a:1:2::9", "198.51.100.7"} {
		if !l.allow(clientip.Keys(ip), clientip.Range(ip)) {
			t.Fatalf("%s was refused its first request while another range rotated addresses", ip)
		}
	}
	// A source already tracked inside the full range keeps its own limit.
	first := "2001:db8:0:1::1"
	for i := 1; i < readLimit; i++ {
		if !l.allow(clientip.Keys(first), clientip.Range(first)) {
			t.Fatalf("a tracked source of the full range was refused at request %d of %d", i+1, readLimit)
		}
	}
	if l.allow(clientip.Keys(first), clientip.Range(first)) {
		t.Fatal("a tracked source passed its own limit")
	}
	// The table as a whole is still bounded.
	for i := 0; i < 4*maxKeys; i++ {
		ip := fmt.Sprintf("2a%02x:%x:1:1::1", i%200, i)
		l.allow(clientip.Keys(ip), clientip.Range(ip))
	}
	if n := len(l.counts); n > maxKeys {
		t.Fatalf("%d table entries, bound %d", n, maxKeys)
	}
}

func TestSourceRange(t *testing.T) {
	for ip, want := range map[string]string{
		"2001:db8:1234:5678::1": "2001:db8::/32",
		"2001:db8:ffff::2":      "2001:db8::/32",
		"203.0.113.9":           "203.0.0.0/16",
		"::ffff:203.0.113.9":    "203.0.0.0/16",
		"not an address":        "?",
	} {
		if got := clientip.Range(ip); got != want {
			t.Errorf("clientip.Range(%q) = %q, want %q", ip, got, want)
		}
	}
}
