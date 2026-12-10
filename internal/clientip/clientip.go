// Package clientip attributes an HTTP request to a source for rate limiting.
// The website and the explorer share it, so both read a proxy's header and key
// an IPv6 visitor the same way (audit 2026-12-09 WEB-03, WEB-02, WEB-08).
package clientip

import (
	"crypto/sha256"
	"encoding/hex"
	"net"
	"net/http"
	"strings"
)

// FromRequest is the address the request is attributed to. With trustProxy
// the proxy in front APPENDS the address it saw to X-Forwarded-For, so the
// last element is the only trustworthy one; a proxy may add its own header
// line instead of appending to the client's (RFC 9110 5.3 makes the two
// equivalent), so every line is read, joined in order. Without trustProxy,
// or without the header, it is the transport peer.
func FromRequest(r *http.Request, trustProxy bool) string {
	if trustProxy {
		parts := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
		if last := strings.TrimSpace(parts[len(parts)-1]); last != "" {
			return last
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// Keys are the rate-limit keys of source ip, narrowest first: an IPv4
// address (IPv4-mapped IPv6 included) is its own key; an IPv6 address gives
// its /64 and its /48, since one subscriber commonly holds a whole /64 or
// /48. Anything else is "?" and 32 hex characters of its SHA-256, so every
// key is at most 40 bytes.
func Keys(ip string) []string {
	a := net.ParseIP(ip)
	if a == nil {
		sum := sha256.Sum256([]byte(ip))
		return []string{"?" + hex.EncodeToString(sum[:])[:32]}
	}
	if v4 := a.To4(); v4 != nil {
		return []string{v4.String()}
	}
	return []string{
		(&net.IPNet{IP: a.Mask(net.CIDRMask(64, 128)), Mask: net.CIDRMask(64, 128)}).String(),
		(&net.IPNet{IP: a.Mask(net.CIDRMask(48, 128)), Mask: net.CIDRMask(48, 128)}).String(),
	}
}
