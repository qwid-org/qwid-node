package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/genesis"
	"github.com/qwid-org/qwid-node/internal/testhome"
	"github.com/qwid-org/qwid-node/keyactions"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

func TestMain(m *testing.M) { os.Exit(testhome.Run(m)) }

// The app refuses the same heights: it pins the same network and start.
func TestAppPinsTheSameMainnet(t *testing.T) {
	b, err := os.ReadFile("../../mobile/app/lib/api/network_guard.dart")
	if err != nil {
		t.Fatal(err)
	}
	for _, pin := range []string{"'" + mainnetTag + "'", fmt.Sprintf("mainnetStart = %d;", int64(mainnetStart))} {
		if !strings.Contains(string(b), pin) {
			t.Errorf("network_guard.dart does not hold %s", pin)
		}
	}
}

// The pinned network is the one genesis.json starts under this build, and the
// chain parameters a wallet's gas and hold fee read are the compiled ones: an
// API is asked for neither.
func TestMainnetTagIsTheShippedGenesis(t *testing.T) {
	const file = "../../genesis/config/genesis.json"
	tag, err := genesis.ChainTagFromFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if got := hex.EncodeToString(tag[:]); got != mainnetTag {
		t.Fatalf("the shipped genesis gives the chain tag %s, the pinned one is %s", got, mainnetTag)
	}
	g, _, err := genesis.ReadNetworkConfig(file)
	if err != nil {
		t.Fatal(err)
	}
	if g.Timestamp != mainnetStart || g.BlockTimeInterval != 10 {
		t.Fatalf("the genesis starts at %d with blocks of %d s: heightRefusal counts from %d in 10 s", g.Timestamp, g.BlockTimeInterval, int64(mainnetStart))
	}
	if g.ChainID != mainnetChainID || g.MaxGasUsage != common.MaxGasUsage || g.MaxGasPrice != common.MaxGasPrice ||
		g.MaxTransactionDelay != common.MaxTransactionDelay || g.MaxTransactionInMultiSigPool != common.MaxTransactionInMultiSigPool {
		t.Fatal("genesis.json sets a parameter the wallet uses to another value than the compiled one")
	}
}

func TestCheckAPIURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://api.example.org/": "https://api.example.org", "https://example.org/qwid": "https://example.org/qwid",
		"http://127.0.0.1:8091": "http://127.0.0.1:8091", "http://localhost:8091": "http://localhost:8091", "http://[::1]:8091": "http://[::1]:8091",
	} {
		if got, err := checkAPIURL(in); err != nil || got != want {
			t.Errorf("%q: %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "api.example.org", "http://api.example.org", "http://127.0.0.1.example.org", "http://localhost.example.org",
		"ftp://127.0.0.1", "https://user:pw@example.org", "https://example.org?x=1", "https://"} {
		if got, err := checkAPIURL(in); err == nil {
			t.Errorf("%q accepted as %q", in, got)
		}
	}
}

func TestParseAPIFlags(t *testing.T) {
	_, to := someAddress(t, 7)
	r, err := parseArgs([]string{"send", "-api", "https://a.example", "-to", to, "-amount", "1"})
	if err != nil || hex.EncodeToString(r.chainTag[:]) != mainnetTag || !newAPI(r).mainnet {
		t.Fatalf("%+v, %v", r, err)
	}
	other := strings.Repeat("ab", 32)
	if r, err = parseArgs([]string{"balance", "-api", "https://a.example", "-chain-tag", other}); err != nil || r.chainTag[0] != 0xab || newAPI(r).mainnet {
		t.Fatalf("%+v, %v", r, err)
	}
	for _, args := range [][]string{
		{"vote", "-api", "https://a.example", "-action", "pause-primary"},
		{"balance", "-api", "https://a.example", "-node", "10.0.0.1"},
		{"balance", "-api", "http://a.example"},
		{"balance", "-chain-tag", other},
		{"balance", "-api", "https://a.example", "-chain-tag", "abcd"},
		{"balance", "-api", "https://a.example", "-chain-tag", strings.Repeat("0", 64)},
	} {
		if _, err := parseArgs(args); err == nil {
			t.Errorf("%q accepted", args)
		}
	}
}

// fakeAPI answers as docs/api-v1.md says, for one wallet. A field changes what
// it says; replies replaces a whole route's answer.
type fakeAPI struct {
	t        *testing.T
	w        *wallet.Wallet
	tag      string
	chainID  int
	primary  string
	balance  string
	delay    int64
	signers  int
	height   int64
	gas      string
	run      map[string]any // the simulation's and the read's answer
	replies  map[string]func(http.ResponseWriter)
	sent     []transactionsDefinition.Transaction
	seen     []string
	contract string
}

func (f *fakeAPI) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/v1/")
	f.seen = append(f.seen, path)
	me := f.w.MainAddress
	answer := func(v map[string]any) {
		v["chainId"] = f.chainID
		_ = json.NewEncoder(rw).Encode(v)
	}
	for prefix, reply := range f.replies {
		if strings.HasPrefix(path, prefix) {
			reply(rw)
			return
		}
	}
	switch {
	case path == "network":
		answer(map[string]any{"chainTag": f.tag, "nodeHeight": f.height, "schemes": map[string]any{
			"primary":   map[string]any{"name": f.primary, "publicKeyBytes": common.PubKeyLength(), "signatureBytes": common.SignatureLength(), "paused": false},
			"secondary": map[string]any{"name": "MAYO-2", "publicKeyBytes": 4912, "signatureBytes": 186, "paused": true}}})
	case path == "accounts/"+me.Text():
		answer(map[string]any{"address": me.Text(), "addressHex": me.GetHex(), "balance": f.balance, "height": 1200,
			"policy": map[string]any{"escrowDelay": f.delay, "multisigThreshold": 0, "multisigSigners": []string{}, "multisigSignersHex": slices.Repeat([]string{me.GetHex()}, f.signers)}})
	case path == "accounts/"+me.Text()+"/staking":
		answer(map[string]any{"height": 1200, "positions": []any{map[string]any{"id": 1, "staked": "200000000000", "withdrawable": "4140000", "locked": "0"}}})
	case path == "accounts/"+me.Text()+"/keys":
		if ids := r.URL.Query()["keyId"]; len(ids) != 2 || ids[0] != "0x"+f.w.Account1.Address.GetHex() {
			f.t.Errorf("asked about the keys %q", ids)
		}
		answer(map[string]any{"addressHex": me.GetHex(), "hasPrimary": true, "anyPrimary": true, "hasSecondary": false, "anySecondary": false,
			"recoveryCommit": "", "recoveryPending": "", "spareCommitHex": f.w.Account2.Address.GetHex(), "sparePendingHex": "", "boundElsewhereHex": []string{},
			"keys": []any{map[string]any{"keyIdHex": f.w.Account1.Address.GetHex(), "primary": true, "scheme": f.w.SigName}}})
	case path == "transactions" && r.Method == "POST":
		var in struct{ Raw string }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			f.t.Error(err)
		}
		raw, _ := hex.DecodeString(in.Raw)
		var tx transactionsDefinition.Transaction
		tx, rest, err := tx.GetFromBytes(raw)
		if err != nil || len(rest) != 0 || !tx.HashMatchesBody() {
			f.t.Errorf("the submission is no transaction: %v", err)
		}
		key := f.w.Account1.PublicKey
		if sig := tx.Signature.GetBytes(); len(sig) > 0 && sig[0] == 1 {
			key = f.w.Account2.PublicKey
		}
		msg, err := common.SigningMessage(common.KindTx, tx.Hash.GetBytes())
		if err != nil || !wallet.Verify(msg, tx.Signature.GetBytes(), key.GetBytes(), f.w.SigName, f.w.SigName2, false, false) {
			f.t.Errorf("the submission is not signed for this network: %v", err)
		}
		f.sent = append(f.sent, tx)
		rw.WriteHeader(http.StatusAccepted)
		answer(map[string]any{"hash": tx.Hash.GetHex(), "state": "pending"})
	case strings.HasPrefix(path, "transactions/"):
		tx := f.sent[len(f.sent)-1]
		at := f.contract
		if at == "" && transactionsDefinition.IsContractDeployment(tx) {
			a := deployedAt(tx)
			at = a.GetHex()
		}
		answer(map[string]any{"hash": tx.Hash.GetHex(), "state": "confirmed", "executionStatus": "completed", "contractAddressHex": at})
	case strings.HasPrefix(path, "contracts/"):
		answer(f.run)
	default:
		f.t.Errorf("asked for %s", path)
	}
}

const apiTestWallet = 9

// apiTest is a fake API, a stored wallet and a password file.
func apiTest(t *testing.T) (*fakeAPI, func(args ...string) error) {
	t.Helper()
	executionPoll, executionWait = time.Millisecond, 50*time.Millisecond
	w := wallet.EmptyWallet(apiTestWallet, "Falcon-padded-512", "MAYO-2")
	w.SetPassword("api-test-password")
	if err := w.GenerateIdentityAccounts(); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(w.HomePath, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := w.StoreJSONReplacing("test"); err != nil {
		t.Fatal(err)
	}
	pass := filepath.Join(t.TempDir(), "pass")
	if err := os.WriteFile(pass, []byte("api-test-password\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := &fakeAPI{t: t, w: &w, tag: mainnetTag, chainID: 1, primary: "Falcon-padded-512", balance: "10000000000", height: 1200,
		run: map[string]any{"status": "ok", "output": "0x", "gas": "40000"}, replies: map[string]func(http.ResponseWriter){}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, func(args ...string) error {
		t.Helper()
		full := append([]string{args[0], "-api", srv.URL, "-wallet", fmt.Sprint(apiTestWallet), "-password-file", pass, "-yes"}, args[1:]...)
		r, err := parseArgs(full)
		if err == nil {
			err = r.prepareContract()
		}
		if err != nil {
			t.Fatal(err)
		}
		return run(r)
	}
}

func says(status int, body string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) { w.WriteHeader(status); fmt.Fprint(w, body) }
}

func TestAPICommands(t *testing.T) {
	f, qwid := apiTest(t)
	to, text := someAddress(t, 7)
	if err := qwid("balance"); err != nil {
		t.Fatal(err)
	}
	if err := qwid("send", "-to", text, "-amount", "2"); err != nil {
		t.Fatal(err)
	}
	if err := qwid("stake", "-account", "1", "-amount", "50"); err != nil {
		t.Fatal(err)
	}
	if err := qwid("call", "-amount", "1", text, "enter()"); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "a.bin")
	if err := os.WriteFile(bin, []byte("6001"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.run["gas"] = "90000"
	if err := qwid("deploy", "-bin", bin); err != nil {
		t.Fatal(err)
	}
	if len(f.sent) != 4 {
		t.Fatalf("%d transactions sent", len(f.sent))
	}
	send, call, deploy := f.sent[0], f.sent[2], f.sent[3]
	if send.TxData.Recipient != to || send.TxData.Amount != 2*qwd || send.Height != 1200 || send.TxParam.ChainID != 1 || send.GasPrice != 10 {
		t.Fatalf("sent %+v", send)
	}
	if call.TxData.Recipient != to || call.TxData.Amount != qwd || call.GasUsage != 40000 {
		t.Fatalf("called %+v", call)
	}
	if !transactionsDefinition.IsContractDeployment(deploy) || deploy.GasUsage != 90000 {
		t.Fatalf("deployed %+v", deploy)
	}
	// The other key is committed as the spare: it registers itself.
	if err := qwid("register"); err != nil {
		t.Fatal(err)
	}
	if reg := f.sent[4]; !reg.IsKeyRegistration() || reg.TxData.Amount != 0 || reg.Signature.GetBytes()[0] != 1 {
		t.Fatalf("registered %+v", reg)
	}
}

// Nothing is sent when the API is of another network, or says something that
// would change what is signed.
func TestAPILiesSendNothing(t *testing.T) {
	_, to := someAddress(t, 7)
	for name, lie := range map[string]func(f *fakeAPI){
		"another network":    func(f *fakeAPI) { f.tag = strings.Repeat("ab", 32) },
		"another chain ID":   func(f *fakeAPI) { f.chainID = 23 },
		"other scheme":       func(f *fakeAPI) { f.primary = "ML-DSA-44" },
		"unknown scheme":     func(f *fakeAPI) { f.primary = "Falcon-512" },
		"negative balance":   func(f *fakeAPI) { f.balance = "-5" },
		"impossible delay":   func(f *fakeAPI) { f.delay = common.MaxTransactionDelay + 1 },
		"escrow, unseen fee": func(f *fakeAPI) { f.delay = common.MaxTransactionDelay },
		"300 signers":        func(f *fakeAPI) { f.signers = 300 },
		"a height years off": func(f *fakeAPI) { f.height = 60_000_000 },
		"empty network":      func(f *fakeAPI) { f.replies["network"] = says(200, "{}") },
		"empty account":      func(f *fakeAPI) { f.replies["accounts/"] = says(200, "{}") },
		"redirect": func(f *fakeAPI) {
			f.replies["accounts/"] = func(w http.ResponseWriter) { w.Header().Set("Location", "/v1/network"); w.WriteHeader(307) }
		},
		"endless answer": func(f *fakeAPI) { f.replies["accounts/"] = says(200, strings.Repeat(" ", maxAPIReply+1)+"{}") },
		"no answer from node": func(f *fakeAPI) {
			f.replies["accounts/"] = says(503, `{"error":{"code":"node_unavailable","message":"x"}}`)
		},
	} {
		f, qwid := apiTest(t)
		lie(f)
		if err := qwid("send", "-to", to, "-amount", "2"); err == nil || len(f.sent) != 0 {
			t.Errorf("%s: %d sent, %v", name, len(f.sent), err)
		}
	}
	// Without the list of keys an account must not look unopened.
	f, qwid := apiTest(t)
	f.replies["accounts/"+f.w.MainAddress.Text()+"/keys"] = says(200, `{"addressHex":"`+f.w.MainAddress.GetHex()+`"}`)
	if err := qwid("register"); err == nil || len(f.sent) != 0 {
		t.Errorf("register without the keys: %d sent, %v", len(f.sent), err)
	}
}

// A transaction counts from the height it is stamped with: one far ahead could
// be kept and sent when its owner has long given it up.
func TestHeightRefusal(t *testing.T) {
	defer func() { clock = time.Now }()
	const year = 365 * 24 * 3600
	for _, c := range []struct {
		age, height int64
		ok          bool
	}{{0, 1, true}, {0, 8640, true}, {0, 8641, false}, {year, year / 10, true}, {year, year/10 + 8640, true}, {year, year/10 + 50_000, false},
		{-7200, 1, true}, {-year, 1, false}} {
		clock = func() time.Time { return time.Unix(mainnetStart+c.age, 0) }
		if err := heightRefusal(c.height); (err == nil) != c.ok {
			t.Errorf("height %d %d s after the start: %v", c.height, c.age, err)
		}
	}
	var r request
	tx := transactionsDefinition.Transaction{Height: 77}
	if r.api = "https://a.example"; !strings.Contains(heightNote(r, tx), "77") {
		t.Error("another network's height is not shown")
	}
	r.chainTag = mainnetTagBytes(t)
	if heightNote(r, tx) != "" {
		t.Error("the mainnet's height, which is checked, is shown")
	}
}

func mainnetTagBytes(t *testing.T) (tag [32]byte) {
	b, err := hex.DecodeString(mainnetTag)
	if err != nil {
		t.Fatal(err)
	}
	copy(tag[:], b)
	return tag
}

// An API that calls an open account unopened must not have it commit to its
// first recovery secret, which is public once the account was recovered.
func TestAPIRegistersWithoutRecoveryCommitment(t *testing.T) {
	first, second := someKey(t, 1), someKey(t, 2)
	recipient, with := transactionsDefinition.CommitmentRegistration(second, first.GetBytes())
	act := dropRecoveryCommitment(keyactions.Action{Kind: keyactions.Opening, Recipient: recipient, OptData: with})
	_, without := transactionsDefinition.CommitmentRegistration(second, nil)
	if !bytes.Equal(act.OptData, without) || bytes.Equal(with, without) || !strings.Contains(act.Note, "NO recovery commitment") {
		t.Fatalf("%x: %s", act.OptData, act.Note)
	}
}

func someKey(t *testing.T, b byte) common.Address {
	a, _ := someAddress(t, b)
	return a
}

// Nor does it change the commitments with nobody there to see it.
func TestAPICannotSetACommitmentUnseen(t *testing.T) {
	f, qwid := apiTest(t)
	f.replies["accounts/"+f.w.MainAddress.Text()+"/keys"] = says(200, `{"addressHex":"`+f.w.MainAddress.GetHex()+`","keys":[]}`)
	if err := qwid("register"); err == nil || !strings.Contains(err.Error(), "-yes") || len(f.sent) != 0 {
		t.Fatalf("%d sent, %v", len(f.sent), err)
	}
	asked := request{api: "https://a.example"}
	for _, k := range []keyactions.Kind{keyactions.Opening, keyactions.CommitmentChange} {
		if err := commitmentRefusal(asked, f.w, k); err != nil {
			t.Errorf("%s, with the user there: %v", k, err)
		}
		replaced := *f.w
		replaced.Account1.Address.ByteValue[0] ^= 1
		if err := commitmentRefusal(asked, &replaced, k); err == nil {
			t.Errorf("%s of a wallet with replaced keys passed", k)
		}
		if err := commitmentRefusal(request{yes: true}, &replaced, k); err != nil {
			t.Errorf("%s over the user's own node: %v", k, err)
		}
	}
	if err := commitmentRefusal(request{api: "x", yes: true}, f.w, keyactions.CommittedSpare); err != nil {
		t.Errorf("the committed spare: %v", err)
	}
}

func TestAPISubmissionOutcomes(t *testing.T) {
	_, to := someAddress(t, 7)
	for name, c := range map[string]struct {
		reply func(http.ResponseWriter)
		exit  int
	}{
		"refused":            {says(422, `{"error":{"code":"tx_rejected","reason":"pool_full","message":"full","resend":true}}`), 3},
		"refused, no resend": {says(422, `{"error":{"code":"tx_rejected","message":"full"}}`), 3},
		"malformed":          {says(400, `{"error":{"code":"bad_request","message":"x"}}`), 3},
		"rate limit":         {says(429, `{"error":{"code":"rate_limited","message":"x"}}`), 3},
		"outcome unknown":    {says(504, `{"error":{"code":"outcome_unknown","message":"x","resend":false}}`), 3},
		"a proxy's error":    {says(502, `<html>`), 3},
		"not found":          {says(404, `{}`), 3},
		"another hash":       {says(202, `{"hash":"`+strings.Repeat("00", 32)+`"}`), 3},
		"no JSON":            {says(202, `ok`), 3},
		"cut off":            {func(http.ResponseWriter) { panic(http.ErrAbortHandler) }, 3},
	} {
		f, qwid := apiTest(t)
		f.replies["transactions"] = c.reply
		err := qwid("send", "-to", to, "-amount", "2")
		if err == nil || exitStatus(err) != c.exit {
			t.Errorf("%s: exit %d, want %d: %v", name, exitStatus(err), c.exit, err)
			continue
		}
		if !strings.Contains(err.Error(), "transaction ") || strings.Contains(err.Error(), "send it again") {
			t.Errorf("%s says %q", name, err)
		}
	}
}

func TestAPISimulation(t *testing.T) {
	_, c := someAddress(t, 7)
	call := func(f *fakeAPI, qwid func(...string) error, flags ...string) (int64, error) {
		err := qwid(append(append([]string{"call"}, flags...), c, "enter()")...)
		if len(f.sent) == 0 {
			return 0, err
		}
		return f.sent[0].GasUsage, err
	}
	f, qwid := apiTest(t)
	f.replies["contracts/"] = says(404, `{"error":{"code":"disabled","message":"off"}}`)
	estimate, err := call(f, qwid)
	if err != nil || estimate < 200000 {
		t.Fatalf("no simulation: gas %d, %v", estimate, err)
	}
	for name, c := range map[string]struct {
		run   map[string]any
		flags []string
		gas   int64 // 0: nothing may be sent
	}{
		"reverted":          {map[string]any{"status": "reverted", "output": "0x", "reason": "execution reverted: closed"}, nil, 0},
		"failed":            {map[string]any{"status": "failed", "output": "0x", "reason": "out of gas"}, nil, 0},
		"reverted, forced":  {map[string]any{"status": "reverted", "output": "0x", "gas": "0"}, []string{"-force"}, estimate},
		"gas above the top": {map[string]any{"status": "ok", "output": "0x", "gas": "13700001"}, nil, estimate},
		"gas below minimum": {map[string]any{"status": "ok", "output": "0x", "gas": "1"}, nil, estimate},
		"own gas":           {map[string]any{"status": "ok", "output": "0x", "gas": "90000"}, []string{"-gas", "50000"}, 50000},
		"far above, unseen": {map[string]any{"status": "ok", "output": "0x", "gas": fmt.Sprint(10*estimate + 1)}, nil, 0},
		"at the bound":      {map[string]any{"status": "ok", "output": "0x", "gas": fmt.Sprint(10 * estimate)}, nil, 10 * estimate},
	} {
		f, qwid := apiTest(t)
		f.run = c.run
		gas, err := call(f, qwid, c.flags...)
		if gas != c.gas || (err == nil) != (c.gas != 0) {
			t.Errorf("%s: gas %d, want %d (%v)", name, gas, c.gas, err)
		}
	}
}

// A read needs no wallet and no password.
func TestAPIRead(t *testing.T) {
	f, _ := apiTest(t)
	srv := httptest.NewServer(f)
	defer srv.Close()
	_, c := someAddress(t, 7)
	read := func() error {
		return run(parsed(t, "read", "-api", srv.URL, "-wallet", "200", c, "total()(uint256)"))
	}
	f.run = map[string]any{"status": "ok", "output": "0x" + strings.Repeat("0", 62) + "2a", "gasUsed": "1", "height": 1200}
	if err := read(); err != nil {
		t.Fatal(err)
	}
	f.run = map[string]any{"status": "reverted", "output": "0x", "reason": "execution reverted: no\x1b[2J"}
	if err := read(); err == nil || !strings.Contains(err.Error(), `no\x1b[2J`) {
		t.Fatalf("a reverted read: %v", err)
	}
	f.replies["contracts/"] = says(404, `{}`)
	if err := read(); !errors.Is(err, errNotOffered) {
		t.Fatalf("a read that is switched off: %v", err)
	}
}

func TestAPIStatus(t *testing.T) {
	f, _ := apiTest(t)
	srv := httptest.NewServer(f)
	defer srv.Close()
	a := newAPI(request{api: srv.URL})
	var h common.Hash
	h.Set([]byte(strings.Repeat("\x05", 32)))
	hash := h.GetHex()
	for body, want := range map[string]executionStatus{
		`{"hash":"` + hash + `","state":"pending","executionStatus":"unknown"}`:                                                    {},
		`{"hash":"` + hash + `","state":"confirmed","indexing":true,"executionStatus":"completed"}`:                                {},
		`{"hash":"` + hash + `","state":"confirmed","executionStatus":"unknown"}`:                                                  {included: true},
		`{"hash":"` + hash + `","state":"confirmed","executionStatus":"failed","executionReason":"execution reverted: too early"}`: {included: true, result: "failed", reason: "execution reverted: too early"},
	} {
		f.replies["transactions/"] = says(200, body)
		if got, err := a.status(h); err != nil || got != want {
			t.Errorf("%s reads as %+v, %v", body, got, err)
		}
	}
	for _, body := range []string{`{"state":"confirmed","executionStatus":"completed"}`, `{"hash":"` + hash + `","state":"confirmed","executionStatus":"completed","contractAddressHex":"07"}`} {
		f.replies["transactions/"] = says(200, body)
		if got, err := a.status(h); err == nil {
			t.Errorf("%s reads as %+v", body, got)
		}
	}
}

func TestRunReply(t *testing.T) {
	head := func(tag string, status byte, gas int64) []byte {
		return append(append(append([]byte(tag), status), common.GetByteInt64(1200)...), common.GetByteInt64(gas)...)
	}
	if r, err := runReply("SM", append(head("SM", 0, 77), 1, 2)); err != nil || r.status != "ok" || r.gas != 77 || len(r.output) != 2 {
		t.Fatalf("%+v, %v", r, err)
	}
	message, _ := hex.DecodeString("08c379a0" + strings.Repeat("0", 62) + "20" + strings.Repeat("0", 62) + "02" + "6e6f" + strings.Repeat("0", 60))
	if r, err := runReply("CV", append(head("CV", 1, 5), message...)); err != nil || r.status != "reverted" || r.reason != "execution reverted: no" {
		t.Fatalf("%+v, %v", r, err)
	}
	if r, err := runReply("CV", append(head("CV", 2, 5), "out of gas"...)); err != nil || r.refusal() == nil || r.reason != "out of gas" || r.output != nil {
		t.Fatalf("%+v, %v", r, err)
	}
	for _, old := range []string{"Invalid operation", "Invalid signature with length 0", "Private operations only allowed from localhost"} {
		if _, err := runReply("CV", []byte(old)); !errors.Is(err, errNotOffered) {
			t.Errorf("%q: %v", old, err)
		}
	}
	for _, bad := range [][]byte{nil, []byte("Timeout"), []byte(common.RPCViewBusyReply), []byte("CVEW: no"), []byte("CV"), head("SM", 0, 1), head("CV", 3, 1), head("CV", 0, 1)[:18]} {
		if _, err := runReply("CV", bad); err == nil || errors.Is(err, errNotOffered) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestBusyIsAskedAgain(t *testing.T) {
	defer func(d time.Duration) { busyPause = d }(busyPause)
	busyPause = time.Millisecond
	_, nodeBusy := runReply("CV", []byte(common.RPCViewBusyReply))
	for _, c := range []struct {
		err     error
		repeats int
		asked   int
	}{{nodeBusy, 2, 3}, {&apiError{Code: "busy"}, 2, 3}, {nodeBusy, 100, busyTries}, {&apiError{Code: "too_slow"}, 100, 1}, {errNotOffered, 100, 1}} {
		asked := 0
		_, err := whileBusy(func() (callResult, error) {
			if asked++; asked <= c.repeats {
				return callResult{}, c.err
			}
			return callResult{status: "ok"}, nil
		})
		if asked != c.asked || (err == nil) != (c.asked > c.repeats) {
			t.Errorf("%v: asked %d times, then %v", c.err, asked, err)
		}
	}
}
