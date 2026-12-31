package handlers

import (
	"fmt"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/internal/clientip"
)

// Addresses rotated inside one IPv6 /32 or IPv4 /16 fill that range's share of a
// table, not the table: visitors from elsewhere, and the range's known sources,
// go on. The share comes back when the entries expire or are dropped.
func TestOneRangeCannotFillALimiter(t *testing.T) {
	const share = maxLimiterKeys / clientip.RangeShareDivisor
	for name, c := range map[string]struct {
		ip    func(i int) string
		keys  int
		other string
	}{
		"IPv6": {func(i int) string { return fmt.Sprintf("2001:db8:%x::1", i) }, 2, "2001:db9::1"},
		"IPv4": {func(i int) string { return fmt.Sprintf("198.51.%d.%d", i/256, i%256) }, 1, "198.52.0.1"},
	} {
		t.Run(name, func(t *testing.T) {
			rl := newRateLimiter()
			ask := func(ip string) limitVerdict { return rl.allowSource(ip, 5, 10*time.Minute) }
			ok := 0
			for i := range 25_000 {
				if ask(c.ip(i)) == limitOK {
					ok++
				}
			}
			if ok != share/c.keys {
				t.Fatalf("%d new sources of one range admitted, want %d", ok, share/c.keys)
			}
			if got := ask(c.ip(25_000)); got != limitFull {
				t.Fatalf("one more of the range: %v", got)
			}
			if ask(c.other) != limitOK || ask("203.0.113.7") != limitOK || ask(c.ip(0)) != limitOK {
				t.Fatal("another range, or a known source, is refused")
			}
			if rl.take([]string{accountKey("someone")}, []int{5}, time.Minute) != limitOK {
				t.Fatal("an account is refused")
			}
			for _, k := range clientip.Keys(c.ip(1)) {
				rl.clearFailures(k)
			}
			if got := ask(c.ip(25_000)); got != limitOK {
				t.Fatalf("a dropped source's place is not free: %v", got)
			}
			for _, e := range rl.entries {
				e.start = e.start.Add(-time.Hour)
			}
			rl.purged = time.Time{}
			if got := ask(c.ip(25_001)); got != limitOK {
				t.Fatalf("after the entries expired: %v", got)
			}
			booked := 0
			for _, n := range rl.ranges {
				booked += n
			}
			if booked != len(rl.entries) {
				t.Fatalf("%d entries booked, %d held", booked, len(rl.entries))
			}
		})
	}
}
