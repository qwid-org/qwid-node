package clientip

import (
	"net"
	"strings"
)

// RangeShareDivisor: one source range (Range) holds at most 1/64 of a rate
// table that refuses new keys when full (audit 2026-12-15 S8). Addresses
// rotated inside one allocation used to fill it, and every visitor not seen yet
// was then refused.
const RangeShareDivisor = 64

// Range is the range a source's table entries are booked to: the /32 of an IPv6
// address (what one provider or hosting customer is commonly allocated), the
// /16 of an IPv4 one, "?" for anything else.
func Range(ip string) string {
	a := net.ParseIP(ip)
	if a == nil {
		return "?"
	}
	if v4 := a.To4(); v4 != nil {
		return (&net.IPNet{IP: v4.Mask(net.CIDRMask(16, 32)), Mask: net.CIDRMask(16, 32)}).String()
	}
	return (&net.IPNet{IP: a.Mask(net.CIDRMask(32, 128)), Mask: net.CIDRMask(32, 128)}).String()
}

// KeyRange is Range of the source a key of Keys stands for, and "" for a key
// that is no source's: an account, a site-wide total.
func KeyRange(key string) string {
	if strings.HasPrefix(key, "?") {
		return "?"
	}
	ip, _, _ := strings.Cut(key, "/")
	if net.ParseIP(ip) == nil {
		return ""
	}
	return Range(ip)
}
