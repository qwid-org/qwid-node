package clientip

import "testing"

// Every key a source gets is booked to that source's range; an account's or a
// site-wide key to none.
func TestKeyRange(t *testing.T) {
	for _, ip := range []string{"203.0.113.7", "::ffff:203.0.113.7", "2001:db8:7:2::1", "not an ip"} {
		for _, k := range Keys(ip) {
			if got := KeyRange(k); got != Range(ip) {
				t.Errorf("KeyRange(%q) = %q, want %q", k, got, Range(ip))
			}
		}
	}
	if Range("203.0.113.7") != "203.0.0.0/16" || Range("2001:db8:7:2::1") != "2001:db8::/32" {
		t.Error("ranges are not the IPv4 /16 and the IPv6 /32")
	}
	for _, k := range []string{"a:0123456789abcdef0123456789abcdef", "l:0123", "global", "register", "site", ""} {
		if got := KeyRange(k); got != "" {
			t.Errorf("KeyRange(%q) = %q, want none", k, got)
		}
	}
}
