package clientip

import (
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// WEB-02/WEB-08: one source-key function for the website and the explorer.
func TestClientKeys(t *testing.T) {
	for _, c := range []struct {
		in   string
		want []string
	}{
		{"203.0.113.7", []string{"203.0.113.7"}},
		{"::ffff:203.0.113.7", []string{"203.0.113.7"}},
		{"2001:db8:0:1::5", []string{"2001:db8:0:1::/64", "2001:db8::/48"}},
		{"2001:db8:0:1:ffff:ffff:ffff:ffff", []string{"2001:db8:0:1::/64", "2001:db8::/48"}},
		{"2001:db8:7:2::1", []string{"2001:db8:7:2::/64", "2001:db8:7::/48"}},
	} {
		if got := Keys(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("Keys(%.20q) = %v, want %v", c.in, got, c.want)
		}
	}
	// Garbage: one bounded key per distinct input.
	a, b := Keys("not an ip"), Keys(strings.Repeat("x", 500))
	if len(a) != 1 || len(b) != 1 || len(a[0]) != 33 || len(b[0]) != 33 || a[0][0] != '?' || a[0] == b[0] {
		t.Errorf("garbage keys %v %v: want one 33-byte \"?\" key each, distinct", a, b)
	}
}

// WEB-03: a proxy that adds its own X-Forwarded-For line leaves the client's
// line first; the proxy's (last) address is the one used.
func TestFromRequestReadsEveryForwardedLine(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "127.0.0.1:5555"
	r.Header.Add("X-Forwarded-For", "192.0.2.66")              // sent by the client
	r.Header.Add("X-Forwarded-For", "192.0.2.1, 198.51.100.7") // the proxy's line
	if got := FromRequest(r, true); got != "198.51.100.7" {
		t.Fatalf("FromRequest = %q, want the proxy-appended 198.51.100.7", got)
	}
	if got := FromRequest(r, false); got != "127.0.0.1" {
		t.Fatalf("untrusted: FromRequest = %q, want the transport peer", got)
	}
}
