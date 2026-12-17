// Package nodereport is the wire format of the report a node may send to an
// explorer about itself (docs/explorer-node-reports.md): what the node signs,
// what the explorer verifies. It is no consensus rule and no node-to-node
// message: a node sends reports only when its operator set STATS_URL.
package nodereport

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/qwid-org/qwid-node/common"
)

const (
	// Kind is the signing domain of a report: its signature verifies as
	// nothing else (a transaction, a nonce, a header, an RPC request). It is
	// not a consensus domain and enters no protocol digest.
	Kind = "QWID-node-report-v1"
	// MaxEnvelopeBytes bounds a report on the wire; the largest part is the
	// public key (base64 of at most 15,095 bytes for a primary scheme).
	MaxEnvelopeBytes = 32 << 10
	// MaxNameBytes bounds the operator-chosen label.
	MaxNameBytes = 32
)

// Report is what a node says about itself. Only Account, Operator, Scheme and
// PubKey are checked against the chain; the rest is the node's own word.
type Report struct {
	Account  int    `json:"account"`  // delegated account, 1..255
	Name     string `json:"name"`     // operator's label, may be empty
	Operator string `json:"operator"` // 40 hex digits
	Scheme   string `json:"scheme"`   // scheme of PubKey
	PubKey   []byte `json:"pubKey"`   // the key the report is signed with

	Height       int64  `json:"height"`
	TipHash      string `json:"tipHash"`      // 64 hex digits
	TipAppliedMs int64  `json:"tipAppliedMs"` // node clock, 0 when not known
	PeersNonce   int    `json:"peersNonce"`
	PeersTx      int    `json:"peersTx"`
	PeersSync    int    `json:"peersSync"`
	Syncing      bool   `json:"syncing"`
	Pending      int    `json:"pending"`
	Version      string `json:"version"`
	UptimeSec    int64  `json:"uptimeSec"`
	LatencyMs    int64  `json:"latencyMs"` // round trip of the previous report, -1 when none
	SentMs       int64  `json:"sentMs"`    // node clock
}

type envelope struct {
	Body string `json:"body"` // the report's JSON, the exact bytes signed
	Sig  string `json:"sig"`  // hex of the wallet signature (slot flag first)
}

// SigningMessageFor is the message a report with these bytes signs on the
// network of tag: H(LB(Kind) ‖ tag ‖ H(body)), the rule of common.SigningMessage.
func SigningMessageFor(tag [32]byte, body []byte) ([]byte, error) {
	h, err := common.CalcHashToByte(body)
	if err != nil {
		return nil, err
	}
	b := common.BytesToLenAndBytes([]byte(Kind))
	b = append(b, tag[:]...)
	return common.CalcHashToByte(append(b, h...))
}

// SigningMessage is SigningMessageFor on this process's network.
func SigningMessage(body []byte) ([]byte, error) {
	tag, err := common.ChainTag()
	if err != nil {
		return nil, err
	}
	return SigningMessageFor(tag, body)
}

// Seal encodes r and signs it with sign, which receives the message to sign.
func Seal(r Report, sign func(msg []byte) ([]byte, error)) ([]byte, error) {
	body, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	msg, err := SigningMessage(body)
	if err != nil {
		return nil, err
	}
	sig, err := sign(msg)
	if err != nil {
		return nil, err
	}
	return json.Marshal(envelope{Body: string(body), Sig: hex.EncodeToString(sig)})
}

// Open decodes an envelope: the report, the message its signature must
// verify for on this network, and the signature. It verifies nothing.
func Open(env []byte) (r Report, msg, sig []byte, err error) {
	if len(env) > MaxEnvelopeBytes {
		return r, nil, nil, errors.New("report too large")
	}
	var e envelope
	if err = strictDecode(env, &e); err != nil {
		return r, nil, nil, errors.New("not a node report")
	}
	if e.Body == "" {
		return r, nil, nil, errors.New("not a node report")
	}
	if sig, err = hex.DecodeString(e.Sig); err != nil || len(sig) == 0 {
		return r, nil, nil, errors.New("report signature is not hex")
	}
	if err = strictDecode([]byte(e.Body), &r); err != nil {
		return r, nil, nil, errors.New("report body does not decode")
	}
	msg, err = SigningMessage([]byte(e.Body))
	return r, msg, sig, err
}

func strictDecode(b []byte, v interface{}) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if d.More() {
		return errors.New("trailing data")
	}
	return nil
}

func isHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

// plainText: printable ASCII without the characters a page gives meaning to.
func plainText(s string) bool {
	for _, c := range s {
		if c < 0x20 || c > 0x7e || strings.ContainsRune("<>&\"'`", c) {
			return false
		}
	}
	return true
}

// ShapeRefusal says why r is not a well-formed report, nil when it is.
func (r Report) ShapeRefusal() error {
	switch {
	case r.Account < 1 || r.Account > 255:
		return errors.New("delegated account must be 1..255")
	case len(r.Name) > MaxNameBytes || !plainText(r.Name):
		return fmt.Errorf("name must be at most %d plain characters", MaxNameBytes)
	case !isHex(r.Operator, 2*common.AddressLength):
		return errors.New("operator must be 40 hex digits")
	case r.Scheme == "" || len(r.Scheme) > 32 || !plainText(r.Scheme):
		return errors.New("scheme name missing")
	case len(r.PubKey) == 0:
		return errors.New("public key missing")
	case !isHex(r.TipHash, 64):
		return errors.New("tip hash must be 64 hex digits")
	case len(r.Version) > 64 || !plainText(r.Version):
		return errors.New("version must be at most 64 plain characters")
	case r.Height < 0 || r.TipAppliedMs < 0 || r.PeersNonce < 0 || r.PeersTx < 0 || r.PeersSync < 0 ||
		r.Pending < 0 || r.UptimeSec < 0 || r.LatencyMs < -1 || r.SentMs <= 0:
		return errors.New("a figure is out of range")
	}
	return nil
}

// URLRefusal says why a node must not send reports to u, nil when it may:
// https anywhere, plain http only to this host or a private address, where
// nobody on the way reads the report or learns the node's address from it.
func URLRefusal(u string) error {
	p, err := url.Parse(u)
	if err != nil || p.Host == "" {
		return errors.New("not a URL")
	}
	if p.User != nil {
		return errors.New("a URL with credentials is not accepted")
	}
	switch p.Scheme {
	case "https":
		return nil
	case "http":
		host := p.Hostname()
		if host == "localhost" {
			return nil
		}
		if ip := net.ParseIP(host); ip != nil && (ip.IsLoopback() || ip.IsPrivate()) {
			return nil
		}
		return errors.New("plain http is accepted only for this host or a private address - use https")
	}
	return errors.New("the URL must start with https://")
}
