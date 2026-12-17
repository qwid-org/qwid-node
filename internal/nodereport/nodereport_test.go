package nodereport

import (
	"bytes"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

func TestMain(m *testing.M) {
	if err := common.SetChainTag([32]byte{0x7E, 0x57}); err != nil {
		panic(err)
	}
	m.Run()
}

func sample() Report {
	return Report{Account: 7, Name: "tokyo-1", Operator: strings.Repeat("ab", 20), Scheme: "Falcon-padded-512",
		PubKey: []byte{1, 2, 3}, Height: 1234, TipHash: strings.Repeat("cd", 32), TipAppliedMs: 1797000000123,
		PeersNonce: 3, PeersTx: 4, PeersSync: 5, Pending: 9, Version: "3G-2", UptimeSec: 60, LatencyMs: 42, SentMs: 1797000001000}
}

// What the explorer verifies is exactly what the node signed: the envelope
// carries the report's bytes, and the signed message is bound to the network
// and to this purpose.
func TestEnvelopeRoundTrip(t *testing.T) {
	r := sample()
	var signed []byte
	env, err := Seal(r, func(msg []byte) ([]byte, error) { signed = msg; return []byte{0, 9, 9}, nil })
	if err != nil {
		t.Fatal(err)
	}
	got, msg, sig, err := Open(env)
	if err != nil {
		t.Fatal(err)
	}
	if got.Account != 7 || got.Name != "tokyo-1" || got.Height != 1234 || !bytes.Equal(got.PubKey, r.PubKey) || got.SentMs != r.SentMs {
		t.Fatalf("report changed on the way: %+v", got)
	}
	if !bytes.Equal(msg, signed) || !bytes.Equal(sig, []byte{0, 9, 9}) {
		t.Fatal("the message to verify is not the message that was signed")
	}
	// Another network signs another message for the same report.
	other, _ := SigningMessageFor([32]byte{0x01}, []byte(`{"account":7}`))
	ours, _ := SigningMessageFor([32]byte{0x7E, 0x57}, []byte(`{"account":7}`))
	if bytes.Equal(other, ours) {
		t.Fatal("the signed message does not depend on the network")
	}
	// Not a transaction's or a nonce's message for the same hash.
	h, _ := common.CalcHashToByte([]byte(`{"account":7}`))
	tx, _ := common.SigningMessage(common.KindTx, h)
	if bytes.Equal(tx, ours) {
		t.Fatal("a report's signature would verify as a transaction's")
	}
}

func TestOpenRefusesWhatIsNotAReport(t *testing.T) {
	for name, env := range map[string]string{
		"not json":      "hello",
		"no body":       `{"sig":"00"}`,
		"bad signature": `{"body":"{\"account\":1}","sig":"zz"}`,
		"body not json": `{"body":"x","sig":"00"}`,
		"unknown field": `{"body":"{\"account\":1,\"extra\":2}","sig":"00"}`,
	} {
		if _, _, _, err := Open([]byte(env)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, _, _, err := Open(bytes.Repeat([]byte("a"), MaxEnvelopeBytes+1)); err == nil {
		t.Error("an oversized envelope was accepted")
	}
}

func TestShapeRefusal(t *testing.T) {
	ok := sample()
	if err := ok.ShapeRefusal(); err != nil {
		t.Fatalf("a well-formed report refused: %v", err)
	}
	for name, change := range map[string]func(*Report){
		"account 0":      func(r *Report) { r.Account = 0 },
		"account 256":    func(r *Report) { r.Account = 256 },
		"long name":      func(r *Report) { r.Name = strings.Repeat("n", MaxNameBytes+1) },
		"name with tag":  func(r *Report) { r.Name = "<b>x" },
		"operator":       func(r *Report) { r.Operator = "abc" },
		"no key":         func(r *Report) { r.PubKey = nil },
		"no scheme":      func(r *Report) { r.Scheme = "" },
		"tip hash":       func(r *Report) { r.TipHash = "12" },
		"negative":       func(r *Report) { r.Height = -1 },
		"version":        func(r *Report) { r.Version = strings.Repeat("v", 65) },
		"negative peers": func(r *Report) { r.PeersSync = -1 },
	} {
		r := sample()
		change(&r)
		if r.ShapeRefusal() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// Reports tell the explorer the node's address: plain http only where nobody
// on the way can read it.
func TestURLRefusal(t *testing.T) {
	for u, want := range map[string]bool{
		"https://explorer.qwid.org/api/node-report": true,
		"http://127.0.0.1:8090/api/node-report":     true,
		"http://localhost:8090/api/node-report":     true,
		"http://10.0.0.5:8090/api/node-report":      true,
		"http://192.168.1.5/api/node-report":        true,
		"http://explorer.qwid.org/api/node-report":  false,
		"http://8.8.8.8/api/node-report":            false,
		"ftp://explorer.qwid.org/x":                 false,
		"explorer.qwid.org":                         false,
		"":                                          false,
		"https://user:pw@explorer.qwid.org/x":       false,
	} {
		if got := URLRefusal(u) == nil; got != want {
			t.Errorf("%q: allowed=%v, want %v", u, got, want)
		}
	}
}
