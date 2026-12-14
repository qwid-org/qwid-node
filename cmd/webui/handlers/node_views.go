package handlers

import (
	"encoding/hex"
	"net/netip"

	"github.com/qwid-org/qwid-node/common"
)

// The node's replies are not trusted to be text: a hostile node, or anyone on
// a non-loopback RPC link, could put markup in them, and the page holds the
// unlocked wallet. The views below re-emit only typed values checked against
// what an honest node sends; a reply with anything else is refused whole.

// hexOfLen gives s back as lower-case hex when it is the hex of exactly n bytes.
func hexOfLen(s string, n int) (string, bool) {
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != n {
		return "", false
	}
	return hex.EncodeToString(b), true
}

// ipv4Text gives a dotted IPv4 address back in canonical form (the node
// formats its [4]byte peers so, tcpip.formatIP).
func ipv4Text(s string) (string, bool) {
	a, err := netip.ParseAddr(s)
	if err != nil || !a.Is4() {
		return "", false
	}
	return a.String(), true
}

// peerTopics are the topic names of the node's PEER reply
// (tcpip.GetConnectedPeersInfo).
var peerTopics = map[string]bool{"transactions": true, "nonce": true, "self-nonce": true, "sync": true}

type peerView struct {
	IP         string   `json:"ip"`
	TrustLevel int      `json:"trustLevel"`
	IsNodePeer bool     `json:"isNodePeer"`
	Topics     []string `json:"topics"`
}

type bannedPeerView struct {
	IP            string `json:"ip"`
	RemainingTime int64  `json:"remainingTime"`
}

type peersView struct {
	ConnectedPeers []peerView       `json:"connectedPeers"`
	BannedPeers    []bannedPeerView `json:"bannedPeers"`
	WhitelistedIPs []string         `json:"whitelistedIPs"`
	PeerCount      int              `json:"peerCount"`
	BannedCount    int              `json:"bannedCount"`
}

// canonical checks every value and recomputes the counts.
func (v *peersView) canonical() bool {
	var ok bool
	for i := range v.ConnectedPeers {
		p := &v.ConnectedPeers[i]
		if p.IP, ok = ipv4Text(p.IP); !ok {
			return false
		}
		for _, t := range p.Topics {
			if !peerTopics[t] {
				return false
			}
		}
	}
	for i := range v.BannedPeers {
		if v.BannedPeers[i].IP, ok = ipv4Text(v.BannedPeers[i].IP); !ok {
			return false
		}
	}
	for i := range v.WhitelistedIPs {
		if v.WhitelistedIPs[i], ok = ipv4Text(v.WhitelistedIPs[i]); !ok {
			return false
		}
	}
	v.PeerCount, v.BannedCount = len(v.ConnectedPeers), len(v.BannedPeers)
	return true
}

// pubKeyView is what the page reads of PUBA: the registration flags and the
// registered key addresses.
type pubKeyView struct {
	HasPrimary   bool `json:"hasPrimary"`
	HasSecondary bool `json:"hasSecondary"`
	Addresses    []struct {
		// Address: the key id as text (qwdkey2…); AddressHex: its 20 bytes.
		// The node sends hex under "address"; both are written here from
		// the checked bytes, whatever the reply carried.
		Address    string `json:"address"`
		AddressHex string `json:"addressHex"`
		Primary    bool   `json:"primary"`
	} `json:"addresses"`
}

func (v *pubKeyView) canonical() bool {
	var ok bool
	for i := range v.Addresses {
		if v.Addresses[i].AddressHex, ok = hexOfLen(v.Addresses[i].Address, common.AddressLength); !ok {
			return false
		}
		v.Addresses[i].Address = keyIDTextOfHex(v.Addresses[i].AddressHex)
	}
	return true
}

// pendingPools are the pools the node's PEND reply names (rpc/server handlePEND).
var pendingPools = map[string]bool{"main": true, "escrow": true, "multisig": true}

type pendingView struct {
	Hash string `json:"hash"`
	// Sender, Recipient: text (qwd2…); the Hex fields the 20 bytes. The node
	// sends hex under "sender"/"recipient"; all four are written from the
	// checked bytes, whatever the reply carried.
	Sender       string  `json:"sender"`
	SenderHex    string  `json:"senderHex"`
	Recipient    string  `json:"recipient"`
	RecipientHex string  `json:"recipientHex"`
	Amount       float64 `json:"amount"`
	Height       int64   `json:"height"`
	Pool         string  `json:"pool"`
	MaturesAt    int64   `json:"maturesAt,omitempty"`
	Approves     string  `json:"approves,omitempty"`
	Approvals    int     `json:"approvals,omitempty"`
	Required     int     `json:"required,omitempty"`
}

func (p *pendingView) canonical() bool {
	var hashOK, senderOK, recipientOK bool
	p.Hash, hashOK = hexOfLen(p.Hash, common.HashLength)
	p.SenderHex, senderOK = hexOfLen(p.Sender, common.AddressLength)
	p.RecipientHex, recipientOK = hexOfLen(p.Recipient, common.AddressLength)
	p.Sender, p.Recipient = addressTextOfHex(p.SenderHex), addressTextOfHex(p.RecipientHex)
	if p.Approves != "" {
		var ok bool
		if p.Approves, ok = hexOfLen(p.Approves, common.HashLength); !ok {
			return false
		}
	}
	return hashOK && senderOK && recipientOK && pendingPools[p.Pool]
}

// txLocations are the places the node's DETS reply names (rpc/server
// txLocation, common.VoidedReason).
var txLocations = map[string]bool{
	"confirmed_db": true, "confirmed_db+escrow": true, "confirmed_db+multisig": true,
	"memory_main": true, "pool_db": true, "memory_escrow": true, "memory_multisign": true,
	"cancelled": true, "expired": true,
}

// knownLocation is a DETS location, or "unknown" for any other bytes.
func knownLocation(b []byte) string {
	if txLocations[string(b)] {
		return string(b)
	}
	return "unknown"
}
