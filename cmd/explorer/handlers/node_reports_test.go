package handlers

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/internal/nodereport"
	"github.com/qwid-org/qwid-node/wallet"
)

const opHex = "abababababababababababababababababababab"

type bookFixture struct {
	book    *reportBook
	now     time.Time
	lookups int
}

// newBookFixture: account 3 is operated by opHex, whose registered primary key
// is {7}; a signature is "valid" when it is {0, 1}.
func newBookFixture(t *testing.T) *bookFixture {
	t.Helper()
	common.SetChainTagForTest(t, [32]byte{0x7E, 0x57, 0x02})
	f := &bookFixture{now: time.UnixMilli(1_797_000_000_000)}
	keyID, _ := common.KeyID("Falcon-padded-512", []byte{7})
	f.book = &reportBook{
		now: func() time.Time { return f.now },
		operatorOf: func(account int) (string, error) {
			f.lookups++
			if account == 3 {
				return opHex, nil
			}
			return "", nil
		},
		keyOf: func(operator, scheme string, id common.Address) (bool, bool, error) {
			return true, operator == opHex && scheme == "Falcon-padded-512" && id == keyID, nil
		},
		verify: func(msg, sig, pub []byte, primary bool) bool { return primary && len(sig) == 2 && sig[1] == 1 },
		locate: func(ip string) nodeLocation {
			if ip == "203.0.113.7" {
				return nodeLocation{City: "Tokyo", Country: "JP", Lat: 35.6895, Lon: 139.6917, OK: true}
			}
			return nodeLocation{}
		},
	}
	return f
}

func (f *bookFixture) report(change func(*nodereport.Report)) []byte {
	r := nodereport.Report{Account: 3, Name: "n3", Operator: opHex, Scheme: "Falcon-padded-512", PubKey: []byte{7},
		Height: 100, TipHash: strings.Repeat("cd", 32), TipAppliedMs: f.now.UnixMilli() - 500, PeersNonce: 2, PeersTx: 3, PeersSync: 4,
		Version: "3G-2", LatencyMs: 40, SentMs: f.now.UnixMilli()}
	sig := []byte{0, 1}
	if change != nil {
		change(&r)
	}
	if r.Name == "forged" {
		sig = []byte{0, 2}
	}
	env, err := nodereport.Seal(r, func([]byte) ([]byte, error) { return sig, nil })
	if err != nil {
		panic(err)
	}
	return env
}

func TestReportOfTheOperatorIsShown(t *testing.T) {
	f := newBookFixture(t)
	if code, why := f.book.accept(f.report(nil), "203.0.113.7"); code != http.StatusOK {
		t.Fatalf("refused: %d %s", code, why)
	}
	n, ok := f.book.view()[3]
	if !ok {
		t.Fatal("the node is not listed")
	}
	if !n.Online || n.Name != "n3" || n.Height != 100 || n.Peers != 4 || n.LatencyMs != 40 || n.Version != "3G-2" {
		t.Fatalf("node view %+v", n)
	}
	// City level only: coordinates rounded to a tenth of a degree.
	if !n.Located || n.City != "Tokyo" || n.Country != "JP" || n.Lat != 35.7 || n.Lon != 139.7 {
		t.Fatalf("location %+v", n)
	}
}

// Nobody can put figures or a dot on the page for an account it does not operate.
func TestReportsOfOthersAreRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*nodereport.Report)
		code   int
	}{
		"another account":         {func(r *nodereport.Report) { r.Account = 4 }, http.StatusForbidden},
		"not the operator":        {func(r *nodereport.Report) { r.Operator = strings.Repeat("cd", 20) }, http.StatusForbidden},
		"a key not registered":    {func(r *nodereport.Report) { r.PubKey = []byte{8} }, http.StatusForbidden},
		"another scheme's name":   {func(r *nodereport.Report) { r.Scheme = "MAYO-2" }, http.StatusForbidden},
		"a signature not the key": {func(r *nodereport.Report) { r.Name = "forged" }, http.StatusForbidden},
		"a clock a minute ahead":  {func(r *nodereport.Report) { r.SentMs += 61_000 }, http.StatusBadRequest},
		"an old report":           {func(r *nodereport.Report) { r.SentMs -= 61_000 }, http.StatusBadRequest},
		"a malformed report":      {func(r *nodereport.Report) { r.TipHash = "12" }, http.StatusBadRequest},
	} {
		f := newBookFixture(t)
		if code, _ := f.book.accept(f.report(tc.change), "203.0.113.7"); code != tc.code {
			t.Errorf("%s: answered %d, want %d", name, code, tc.code)
		}
		if len(f.book.view()) != 0 {
			t.Errorf("%s: something was listed", name)
		}
	}
	f := newBookFixture(t)
	if code, _ := f.book.accept([]byte("junk"), "203.0.113.7"); code != http.StatusBadRequest {
		t.Errorf("junk answered %d", code)
	}
}

// A captured report cannot be sent again, and one account cannot flood.
func TestReportReplayAndPace(t *testing.T) {
	f := newBookFixture(t)
	env := f.report(nil)
	if code, _ := f.book.accept(env, "203.0.113.7"); code != http.StatusOK {
		t.Fatal("first report refused")
	}
	f.now = f.now.Add(5 * time.Second)
	if code, _ := f.book.accept(env, "203.0.113.7"); code != http.StatusConflict {
		t.Fatalf("a replayed report answered %d, want 409", code)
	}
	if code, _ := f.book.accept(f.report(func(r *nodereport.Report) { r.SentMs -= 6000 }), "203.0.113.7"); code != http.StatusConflict {
		t.Fatalf("a report older than the last accepted answered %d, want 409", code)
	}
	f.now = f.now.Add(1 * time.Second)
	if code, _ := f.book.accept(f.report(nil), "203.0.113.7"); code != http.StatusOK {
		t.Fatal("the next report, 6 s later, refused")
	}
	f.now = f.now.Add(1 * time.Second)
	if code, _ := f.book.accept(f.report(nil), "203.0.113.7"); code != http.StatusTooManyRequests {
		t.Fatalf("a report 1 s after the last answered %d, want 429", code)
	}
}

// The chain is asked who operates an account once, not for every report; a
// forged report never makes the answer stick.
func TestChainLookupsAreRemembered(t *testing.T) {
	f := newBookFixture(t)
	for i := 0; i < 5; i++ {
		if code, why := f.book.accept(f.report(nil), "203.0.113.7"); code != http.StatusOK {
			t.Fatalf("report %d refused: %s", i, why)
		}
		f.now = f.now.Add(10 * time.Second)
	}
	if f.lookups != 1 {
		t.Fatalf("%d operator lookups for 5 reports within a minute, want 1", f.lookups)
	}
	f.now = f.now.Add(2 * time.Minute)
	f.book.accept(f.report(nil), "203.0.113.7")
	if f.lookups != 2 {
		t.Fatalf("the operator was not asked again after the memory lapsed (%d lookups)", f.lookups)
	}
	// The node not answering is no verdict.
	g := newBookFixture(t)
	g.book.operatorOf = func(int) (string, error) { return "", errors.New("timeout") }
	if code, _ := g.book.accept(g.report(nil), "203.0.113.7"); code != http.StatusServiceUnavailable {
		t.Fatalf("an unanswered lookup answered %d, want 503", code)
	}
}

func TestNodeGoesLateThenLeaves(t *testing.T) {
	f := newBookFixture(t)
	f.book.accept(f.report(nil), "198.51.100.1")
	if n := f.book.view()[3]; n.Located {
		t.Fatal("an address the database does not know got a place")
	}
	f.now = f.now.Add(45 * time.Second)
	if n := f.book.view()[3]; n.Online || n.AgeSec != 45 {
		t.Fatalf("45 s silent: %+v", n)
	}
	f.now = f.now.Add(10 * time.Minute)
	if _, ok := f.book.view()[3]; ok {
		t.Fatal("a node silent for ten minutes is still listed")
	}
}

// Propagation: how long after the first node that reported a block this one
// applied it.
func TestBlockPropagation(t *testing.T) {
	f := newBookFixture(t)
	keyID4, _ := common.KeyID("Falcon-padded-512", []byte{9})
	f.book.operatorOf = func(account int) (string, error) {
		return map[int]string{3: opHex, 4: strings.Repeat("ef", 20)}[account], nil
	}
	keyID3, _ := common.KeyID("Falcon-padded-512", []byte{7})
	f.book.keyOf = func(operator, scheme string, id common.Address) (bool, bool, error) {
		return true, (operator == opHex && id == keyID3) || (operator == strings.Repeat("ef", 20) && id == keyID4), nil
	}
	base := f.now.UnixMilli()
	f.book.accept(f.report(func(r *nodereport.Report) { r.TipAppliedMs = base - 300 }), "203.0.113.7")
	f.book.accept(f.report(func(r *nodereport.Report) {
		r.Account, r.Operator, r.PubKey, r.TipAppliedMs = 4, strings.Repeat("ef", 20), []byte{9}, base-800
	}), "203.0.113.8")
	v := f.book.view()
	if v[4].PropagationMs != 0 || v[3].PropagationMs != 500 {
		t.Fatalf("propagation: account 4 %d ms, account 3 %d ms; want 0 and 500", v[4].PropagationMs, v[3].PropagationMs)
	}
	// Another block: unknown until someone reports its time.
	f.now = f.now.Add(10 * time.Second)
	f.book.accept(f.report(func(r *nodereport.Report) { r.TipHash, r.TipAppliedMs = strings.Repeat("11", 32), 0 }), "203.0.113.7")
	if p := f.book.view()[3].PropagationMs; p != -1 {
		t.Fatalf("propagation without an applied time: %d, want -1", p)
	}
}

// The real check: a report signed by a wallet verifies under its key with the
// explorer's rule, and not once a byte of it changed.
func TestLiveVerifyWithARealWallet(t *testing.T) {
	common.SetChainTagForTest(t, [32]byte{0x7E, 0x57, 0x03})
	w := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	w.SetPassword("node-report-test-password")
	if err := w.GenerateIdentityAccounts(); err != nil {
		t.Fatal(err)
	}
	pub := w.Account1.PublicKey.GetBytes()
	env, err := nodereport.Seal(nodereport.Report{Account: 1, Operator: w.MainAddress.GetHex(), Scheme: common.SigName(), PubKey: pub,
		TipHash: strings.Repeat("00", 32), SentMs: 1}, func(msg []byte) ([]byte, error) {
		sig, err := w.Sign(msg, true)
		if err != nil {
			return nil, err
		}
		return sig.GetBytes(), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_, msg, sig, err := nodereport.Open(env)
	if err != nil {
		t.Fatal(err)
	}
	if !liveVerify(msg, sig, pub, true) {
		t.Fatal("a wallet's own report does not verify")
	}
	if liveVerify(msg, sig, pub, false) {
		t.Fatal("a primary signature verified as the secondary slot's")
	}
	msg[0] ^= 1
	if liveVerify(msg, sig, pub, true) {
		t.Fatal("a changed report still verifies")
	}
}
