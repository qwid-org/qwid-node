package handlers

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/accounts/abi"
	ethcommon "github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/common/math"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/signer/core/apitypes"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/internal/salerecipient"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/wallet"
)

const (
	saleTestContract = "0x5991A2dF15A8F6A256D3Ec51E99254Cd3fb576A9"
	saleTestUSDC     = "0xA0b86991c6218b36c1d19D4a2e9Eb0cE3606eB48"
	saleTestBuyer    = "0x0000000000000000000000000000000000000B0B"
	// The session user's QWID main address (hex of 20 bytes, as the registry stores it).
	saleTestQwid = "00000000000000000000000000000000000a11ce"
	// saleTestBudget is SALE_USER_BUDGET_USD in the tests: 2,000 USD.
	saleTestBudget = "200000000000"
)

type saleTestEnv struct {
	external *wallet.Wallet
	cookie   *http.Cookie
	user     string
	keyFile  string
	signer   ethcommon.Address
}

// newSaleTestEnv: a registry with one logged-in user, the sale configured
// (chain 31337) and the gate on with a fresh voucher key.
func newSaleTestEnv(t *testing.T) *saleTestEnv {
	t.Helper()
	logger.InitLogger()
	common.SetChainTagForTest(t, [32]byte{1})
	previous := saleRecipientKeys
	saleRecipientKeys = func(_, _, _ common.Address) (wallet.RegisteredKeys, error) { return wallet.RegisteredKeys{}, nil }
	t.Cleanup(func() { saleRecipientKeys = previous })
	dir := t.TempDir()
	savedUsers := Users
	t.Cleanup(func() { Users = savedUsers })
	if err := InitUserRegistry(dir); err != nil {
		t.Fatal(err)
	}
	user := "alice@example.com"
	Users.users[user] = &UserEntry{Address: saleTestQwid, Email: user, EmailVerified: true}

	token, err := Sessions.Create(user, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { Sessions.Delete(token) })

	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(dir, "voucher.key")
	if err := os.WriteFile(keyFile, []byte("0x"+hex.EncodeToString(crypto.FromECDSA(key))+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SALE_CONTRACT", saleTestContract)
	t.Setenv("SALE_CHAIN_ID", "31337")
	t.Setenv("SALE_USDC", saleTestUSDC)
	t.Setenv("SALE_VOUCHER_KEY_FILE", keyFile)
	t.Setenv("SALE_USER_BUDGET_USD", saleTestBudget)
	financialLimiter = newRateLimiter()

	return &saleTestEnv{
		cookie:  &http.Cookie{Name: sessionCookieName, Value: token},
		user:    user,
		keyFile: keyFile,
		signer:  crypto.PubkeyToAddress(key.PublicKey),
	}
}

func (e *saleTestEnv) approve() { Users.users[e.user].KycApproved = true }

func saleRequest(t *testing.T, path, method string, body interface{}, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	h, ok := SaleRoutes()[strings.SplitN(path, "?", 2)[0]]
	if !ok {
		t.Fatalf("no sale route %s", path)
	}
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	r := httptest.NewRequest(method, "http://wallet.example"+path, rd)
	r.Host = "wallet.example"
	r.Header.Set("Origin", "http://wallet.example")
	r.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		r.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	h(rec, r)
	return rec
}

func decodeJSON(t *testing.T, rec *httptest.ResponseRecorder) map[string]interface{} {
	t.Helper()
	var m map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("response is not JSON: %q", rec.Body.String())
	}
	return m
}

func TestSaleConfigRequiresLogin(t *testing.T) {
	newSaleTestEnv(t)
	if rec := saleRequest(t, "/api/sale/config", "GET", nil, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("config without login: %d, want 401", rec.Code)
	}
	if rec := saleRequest(t, "/api/sale/voucher", "POST", map[string]string{"buyer": saleTestBuyer, "maxUsd": "100000000000"}, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("voucher without login: %d, want 401", rec.Code)
	}
	bogus := &http.Cookie{Name: sessionCookieName, Value: strings.Repeat("ab", 32)}
	if rec := saleRequest(t, "/api/sale/config", "GET", nil, bogus); rec.Code != http.StatusUnauthorized {
		t.Fatalf("config with an unknown session: %d, want 401", rec.Code)
	}
}

func TestSaleConfigUsesSessionAddress(t *testing.T) {
	env := newSaleTestEnv(t)
	rec := saleRequest(t, "/api/sale/config?qwidAddress=00000000000000000000000000000000deadbeef", "GET", nil, env.cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("config: %d %s", rec.Code, rec.Body.String())
	}
	m := decodeJSON(t, rec)
	if m["historyKey"] != saleTestQwid || m["qwidAddress"] != nil {
		t.Fatalf("qwidAddress = %v, want the session's %s", m["qwidAddress"], saleTestQwid)
	}
	if m["contract"] != saleTestContract || m["usdc"] != saleTestUSDC {
		t.Fatalf("contract/usdc = %v/%v", m["contract"], m["usdc"])
	}
	if m["chainId"] != float64(31337) {
		t.Fatalf("chainId = %v, want 31337", m["chainId"])
	}
	if m["gateOn"] != true {
		t.Fatalf("gateOn = %v with SALE_VOUCHER_KEY_FILE set", m["gateOn"])
	}

	t.Setenv("SALE_VOUCHER_KEY_FILE", "")
	if m := decodeJSON(t, saleRequest(t, "/api/sale/config", "GET", nil, env.cookie)); m["gateOn"] != false {
		t.Fatalf("gateOn = %v without a voucher key", m["gateOn"])
	}

	for _, unset := range []string{"SALE_CONTRACT", "SALE_CHAIN_ID", "SALE_USDC"} {
		t.Run(unset, func(t *testing.T) {
			t.Setenv(unset, "")
			if rec := saleRequest(t, "/api/sale/config", "GET", nil, env.cookie); rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("config with %s unset: %d, want 503", unset, rec.Code)
			}
		})
	}
	t.Run("invalid contract", func(t *testing.T) {
		t.Setenv("SALE_CONTRACT", "not-an-address")
		if rec := saleRequest(t, "/api/sale/config", "GET", nil, env.cookie); rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("config with a bad contract: %d, want 503", rec.Code)
		}
	})
}

// SALE_DEPLOY_BLOCK is the sale contract's deployment block. Unset is 0.
// A value that is not a decimal block number makes the sale unavailable.
func TestSaleConfigDeployBlock(t *testing.T) {
	env := newSaleTestEnv(t)
	t.Run("unset", func(t *testing.T) {
		t.Setenv("SALE_DEPLOY_BLOCK", "")
		m := decodeJSON(t, saleRequest(t, "/api/sale/config", "GET", nil, env.cookie))
		if m["deployBlock"] != float64(0) {
			t.Fatalf("unset deployBlock = %v, want 0", m["deployBlock"])
		}
	})
	t.Run("set", func(t *testing.T) {
		t.Setenv("SALE_DEPLOY_BLOCK", "12345678")
		rec := saleRequest(t, "/api/sale/config", "GET", nil, env.cookie)
		if rec.Code != http.StatusOK {
			t.Fatalf("config: %d %s", rec.Code, rec.Body.String())
		}
		if decodeJSON(t, rec)["deployBlock"] != float64(12345678) {
			t.Fatalf("deployBlock = %v, want 12345678", decodeJSON(t, rec)["deployBlock"])
		}
	})
	t.Run("invalid", func(t *testing.T) {
		t.Setenv("SALE_DEPLOY_BLOCK", "nope")
		if rec := saleRequest(t, "/api/sale/config", "GET", nil, env.cookie); rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("invalid deploy block: %d, want 503", rec.Code)
		}
	})
}

func TestVoucherRefusedWithoutKyc(t *testing.T) {
	env := newSaleTestEnv(t)
	body := map[string]string{"buyer": saleTestBuyer, "maxUsd": "100000000000"}
	if rec := saleRequest(t, "/api/sale/voucher", "POST", body, env.cookie); rec.Code != http.StatusForbidden {
		t.Fatalf("voucher without KYC: %d, want 403 (%s)", rec.Code, rec.Body.String())
	}
	if strings.Contains(saleRequest(t, "/api/sale/voucher", "POST", body, env.cookie).Body.String(), "voucher\":") {
		t.Fatal("a voucher was returned to an unapproved user")
	}

	env.approve()
	t.Setenv("SALE_VOUCHER_KEY_FILE", "")
	if rec := saleRequest(t, "/api/sale/voucher", "POST", body, env.cookie); rec.Code != http.StatusNotFound {
		t.Fatalf("voucher with the gate off: %d, want 404", rec.Code)
	}
}

func TestVoucherRejectsBadInput(t *testing.T) {
	env := newSaleTestEnv(t)
	env.approve()
	for name, body := range map[string]map[string]string{
		"bad buyer":     {"buyer": "0x1234", "maxUsd": "100"},
		"zero buyer":    {"buyer": "0x0000000000000000000000000000000000000000", "maxUsd": "100"},
		"zero maxUsd":   {"buyer": saleTestBuyer, "maxUsd": "0"},
		"neg maxUsd":    {"buyer": saleTestBuyer, "maxUsd": "-5"},
		"float maxUsd":  {"buyer": saleTestBuyer, "maxUsd": "1.5"},
		"huge maxUsd":   {"buyer": saleTestBuyer, "maxUsd": "1" + strings.Repeat("0", 40)},
		"missing buyer": {"maxUsd": "100"},
	} {
		if rec := saleRequest(t, "/api/sale/voucher", "POST", body, env.cookie); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", name, rec.Code)
		}
	}
	if rec := saleRequest(t, "/api/sale/voucher", "GET", nil, env.cookie); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET voucher: %d, want 405", rec.Code)
	}
}

// eip712Digest rebuilds the voucher digest independently, with go-ethereum's
// EIP-712 implementation (bytes20 right-padded in its slot, like Solidity).
func eip712Digest(t *testing.T, chainID int64, contract, buyer string, qwid []byte, maxUsd, expiry, nonce *big.Int) []byte {
	t.Helper()
	td := apitypes.TypedData{
		Types: apitypes.Types{
			"EIP712Domain": {
				{Name: "name", Type: "string"},
				{Name: "version", Type: "string"},
				{Name: "chainId", Type: "uint256"},
				{Name: "verifyingContract", Type: "address"},
			},
			"Voucher": {
				{Name: "buyer", Type: "address"},
				{Name: "qwid", Type: "bytes20"},
				{Name: "maxUsd", Type: "uint256"},
				{Name: "expiry", Type: "uint64"},
				{Name: "nonce", Type: "uint256"},
			},
		},
		PrimaryType: "Voucher",
		Domain: apitypes.TypedDataDomain{
			Name:              "QwidSale",
			Version:           "1",
			ChainId:           math.NewHexOrDecimal256(chainID),
			VerifyingContract: contract,
		},
		Message: apitypes.TypedDataMessage{
			"buyer":  buyer,
			"qwid":   hexutil.Encode(qwid),
			"maxUsd": (*math.HexOrDecimal256)(maxUsd),
			"expiry": (*math.HexOrDecimal256)(expiry),
			"nonce":  (*math.HexOrDecimal256)(nonce),
		},
	}
	digest, _, err := apitypes.TypedDataAndHash(td)
	if err != nil {
		t.Fatal(err)
	}
	return digest
}

type decodedVoucher struct {
	maxUsd, expiry, nonce *big.Int
	sig                   []byte
}

func decodeVoucher(t *testing.T, v []byte) decodedVoucher {
	t.Helper()
	u256, _ := abi.NewType("uint256", "", nil)
	u64, _ := abi.NewType("uint64", "", nil)
	byt, _ := abi.NewType("bytes", "", nil)
	vals, err := abi.Arguments{{Type: u256}, {Type: u64}, {Type: u256}, {Type: byt}}.Unpack(v)
	if err != nil {
		t.Fatalf("voucher is not abi.encode(uint256,uint64,uint256,bytes): %v", err)
	}
	return decodedVoucher{
		maxUsd: vals[0].(*big.Int),
		expiry: new(big.Int).SetUint64(vals[1].(uint64)),
		nonce:  vals[2].(*big.Int),
		sig:    vals[3].([]byte),
	}
}

func recoverSigner(t *testing.T, digest, sig []byte) ethcommon.Address {
	t.Helper()
	if len(sig) != 65 || (sig[64] != 27 && sig[64] != 28) {
		t.Fatalf("signature is not r||s||v with v 27/28: %x", sig)
	}
	s := append([]byte(nil), sig...)
	s[64] -= 27
	pub, err := crypto.SigToPub(digest, s)
	if err != nil {
		t.Fatal(err)
	}
	return crypto.PubkeyToAddress(*pub)
}

func signedCheckout(t *testing.T, env *saleTestEnv, body map[string]string) map[string]interface{} {
	t.Helper()
	if env.external == nil {
		w := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
		w.SetPassword("test-sale-key")
		var err error
		w.Account1, err = wallet.GenerateNewAccount(w, w.SigName)
		if err != nil {
			t.Fatal(err)
		}
		w.Account2, err = wallet.GenerateNewAccount(w, w.SigName2)
		if err != nil {
			t.Fatal(err)
		}
		w.MainAddress = common.IdentityAddress(w.Account1.Address, w.Account2.Address)
		env.external = &w
		t.Cleanup(w.Wipe)
	}
	qwid := env.external.MainAddress.Text()
	rec := saleRequest(t, "/api/sale/challenge", "POST", map[string]string{"buyer": body["buyer"], "qwid": qwid}, env.cookie)
	var c salerecipient.Challenge
	if rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &c); err != nil {
		t.Fatal(err)
	}
	proof, err := c.Sign(env.external)
	if err != nil {
		t.Fatal(err)
	}
	return map[string]interface{}{"buyer": body["buyer"], "maxUsd": body["maxUsd"], "qwid": qwid, "proof": proof}
}

func requestVoucher(t *testing.T, env *saleTestEnv, body map[string]string) decodedVoucher {
	t.Helper()
	rec := saleRequest(t, "/api/sale/voucher", "POST", signedCheckout(t, env, body), env.cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("voucher: %d %s", rec.Code, rec.Body.String())
	}
	m := decodeJSON(t, rec)
	s, _ := m["voucher"].(string)
	raw, err := hexutil.Decode(s)
	if err != nil {
		t.Fatalf("voucher %q is not 0x-hex: %v", s, err)
	}
	return decodeVoucher(t, raw)
}

func TestVoucherSignatureRecoversToSigner(t *testing.T) {
	// The pinned vector of ethereum/sale/test/QwidSaleGate.t.sol test_pinnedVector
	// (Task 3): the same digest and signature the contract accepts.
	t.Run("pinned vector", func(t *testing.T) {
		key, err := crypto.ToECDSA(ethcommon.LeftPadBytes(big.NewInt(0x5167).Bytes(), 32))
		if err != nil {
			t.Fatal(err)
		}
		if got := crypto.PubkeyToAddress(key.PublicKey).Hex(); got != "0xd73764acCE7E1813C35c3B347201d6407DcAdA32" {
			t.Fatalf("vector signer = %s", got)
		}
		qwid := ethcommon.HexToAddress("0x0000000000000000000000000000000000001234").Bytes()
		p := saleVoucher{
			ChainID:  big.NewInt(31337),
			Contract: ethcommon.HexToAddress(saleTestContract),
			Buyer:    ethcommon.HexToAddress(saleTestBuyer),
			MaxUsd:   big.NewInt(100000000000),
			Expiry:   2000000000,
			Nonce:    big.NewInt(42),
		}
		copy(p.Qwid[:], qwid)
		const wantDigest = "0xda014576036482aed0d55b7dd252e699aa409dc22d436f4ce9269f8a7718223e"
		const wantSig = "0x0eaeb4497faf266821da860e02c47b3ff32ad2c3d00a379ff4a089c1915f95cd1908674517e5529b44a55acab24f5d67ea3f4e89e212e2ca01c1dbc54d53e7051c"
		digest := p.digest()
		if hexutil.Encode(digest[:]) != wantDigest {
			t.Fatalf("digest = %x, want %s", digest, wantDigest)
		}
		indep := eip712Digest(t, 31337, saleTestContract, saleTestBuyer, qwid, p.MaxUsd, big.NewInt(2000000000), p.Nonce)
		if hexutil.Encode(indep) != wantDigest {
			t.Fatalf("apitypes digest = %x, want %s", indep, wantDigest)
		}
		sig, err := p.sign(key)
		if err != nil {
			t.Fatal(err)
		}
		if hexutil.Encode(sig) != wantSig {
			t.Fatalf("signature = %x, want %s", sig, wantSig)
		}
	})

	env := newSaleTestEnv(t)
	env.approve()
	before := time.Now().Unix()
	v := requestVoucher(t, env, map[string]string{"buyer": saleTestBuyer, "maxUsd": "100000000000"})
	if v.maxUsd.Cmp(big.NewInt(100000000000)) != 0 {
		t.Fatalf("maxUsd = %s", v.maxUsd)
	}
	if exp := v.expiry.Int64(); exp < before+3600-5 || exp > time.Now().Unix()+3600+5 {
		t.Fatalf("expiry %d is not now+1h", exp)
	}
	if v.nonce.Sign() == 0 || v.nonce.BitLen() < 128 {
		t.Fatalf("nonce %s does not look like a random 256-bit value", v.nonce)
	}
	qwid, _ := hex.DecodeString(env.external.MainAddress.GetHex())
	digest := eip712Digest(t, 31337, saleTestContract, saleTestBuyer, qwid, v.maxUsd, v.expiry, v.nonce)
	if got := recoverSigner(t, digest, v.sig); got != env.signer {
		t.Fatalf("voucher recovers to %s, want the key file's %s", got.Hex(), env.signer.Hex())
	}

	// Nonces are global in the contract: two vouchers never share one.
	v2 := requestVoucher(t, env, map[string]string{"buyer": saleTestBuyer, "maxUsd": "100000000000"})
	if v2.nonce.Cmp(v.nonce) == 0 {
		t.Fatal("two vouchers share a nonce")
	}
}

func TestSaleExternalRecipient(t *testing.T) {
	env := newSaleTestEnv(t)
	env.approve()
	for _, addr := range []string{"0x" + saleTestQwid, saleTestQwid, "0x0", "0x0000000000000000000000000000000000000000"} {
		rec := saleRequest(t, "/api/sale/challenge", "POST", map[string]string{"buyer": saleTestBuyer, "qwid": addr}, env.cookie)
		if rec.Code != 400 {
			t.Fatal(rec.Code)
		}
	}
	body := signedCheckout(t, env, map[string]string{"buyer": saleTestBuyer, "maxUsd": "1000"})
	run := func(want int) {
		t.Helper()
		rec := saleRequest(t, "/api/sale/checkout", "POST", body, env.cookie)
		if rec.Code != want {
			t.Fatalf("got %d want %d: %s", rec.Code, want, rec.Body.String())
		}
	}
	addr := body["qwid"]
	body["qwid"] = "0x" + saleTestQwid
	run(403)
	body["qwid"] = addr
	body["buyer"] = saleTestUSDC
	run(403)
	body["buyer"] = saleTestBuyer
	proof := body["proof"].(salerecipient.Proof)
	forged := proof
	forged.Signatures[1] = proof.Signatures[0]
	body["proof"] = forged
	run(403)
	body["proof"] = proof
	original := saleRecipientKeys
	saleRecipientKeys = func(_, first, second common.Address) (wallet.RegisteredKeys, error) {
		return wallet.RegisteredKeys{AnyPrimary: true, Keys: []wallet.RegisteredKey{{Address: first.ByteValue, Primary: true}, {Address: [20]byte{1}, Primary: true}}}, nil
	}
	run(403)
	saleRecipientKeys = original
	run(200)
	run(403)
	t.Setenv("SALE_VOUCHER_KEY_FILE", "")
	run(403)
	body = signedCheckout(t, env, map[string]string{"buyer": saleTestBuyer, "maxUsd": "1000"})
	run(200)
}

func TestVoucherRefusesGroupOrOtherReadableKey(t *testing.T) {
	env := newSaleTestEnv(t)
	env.approve()
	base := map[string]string{"buyer": saleTestBuyer, "maxUsd": "100000000000"}
	body := signedCheckout(t, env, base)
	for _, mode := range []os.FileMode{0o640, 0o604, 0o660, 0o644, 0o610} {
		if err := os.Chmod(env.keyFile, mode); err != nil {
			t.Fatal(err)
		}
		rec := saleRequest(t, "/api/sale/voucher", "POST", body, env.cookie)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("key mode %04o: %d, want 503 (%s)", mode, rec.Code, rec.Body.String())
		}
		if s := rec.Body.String(); strings.Contains(s, "voucher\":") || strings.Contains(s, env.keyFile) || strings.Contains(s, "mode") {
			t.Fatalf("key mode %04o: response says too much: %s", mode, s)
		}
	}
	for _, mode := range []os.FileMode{0o600, 0o400} {
		if err := os.Chmod(env.keyFile, mode); err != nil {
			t.Fatal(err)
		}
		if rec := saleRequest(t, "/api/sale/voucher", "POST", signedCheckout(t, env, base), env.cookie); rec.Code != http.StatusOK {
			t.Fatalf("key mode %04o: %d, want 200 (%s)", mode, rec.Code, rec.Body.String())
		}
	}
}

// voucherAt asks path for a voucher of maxUsd with a fresh challenge of the
// session behind cookie.
func voucherAt(t *testing.T, env *saleTestEnv, cookie *http.Cookie, path, maxUsd string) *httptest.ResponseRecorder {
	t.Helper()
	e := *env
	e.cookie = cookie
	body := signedCheckout(t, &e, map[string]string{"buyer": saleTestBuyer, "maxUsd": maxUsd})
	env.external = e.external
	return saleRequest(t, path, "POST", body, cookie)
}

// R3-WEB-03: one budget, one predicate (voucherBudgetRefusal), whichever
// route signs the voucher.
func TestVoucherBudgetBothRoutes(t *testing.T) {
	env := newSaleTestEnv(t)
	env.approve()
	if rec := voucherAt(t, env, env.cookie, "/api/sale/checkout", "150000000000"); rec.Code != http.StatusOK {
		t.Fatalf("checkout within the budget: %d %s", rec.Code, rec.Body.String())
	}
	rec := voucherAt(t, env, env.cookie, "/api/sale/voucher", "100000000000")
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "$500.00 left") {
		t.Fatalf("voucher route over what checkout left: %d %s", rec.Code, rec.Body.String())
	}
	if rec := voucherAt(t, env, env.cookie, "/api/sale/voucher", "50000000000"); rec.Code != http.StatusOK {
		t.Fatalf("voucher route for the rest: %d %s", rec.Code, rec.Body.String())
	}
	rec = voucherAt(t, env, env.cookie, "/api/sale/checkout", "1")
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "used up") {
		t.Fatalf("checkout after the voucher route spent the budget: %d %s", rec.Code, rec.Body.String())
	}
	if got := Users.GetEntry(env.user).SaleVoucherUsd; got != saleTestBudget {
		t.Fatalf("spend %q, want %s", got, saleTestBudget)
	}
}

// Two sessions of one account ask at once for vouchers that together exceed
// the budget: exactly one is signed, and the spend is that one's maxUsd.
func TestVoucherBudgetConcurrentSessions(t *testing.T) {
	env := newSaleTestEnv(t)
	env.approve()
	token, err := Sessions.Create(env.user, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { Sessions.Delete(token) })
	cookies := []*http.Cookie{env.cookie, {Name: sessionCookieName, Value: token}}
	const sixty = "120000000000" // 60% of the budget
	var bodies []interface{}
	for _, c := range cookies {
		e := *env
		e.cookie = c
		bodies = append(bodies, signedCheckout(t, &e, map[string]string{"buyer": saleTestBuyer, "maxUsd": sixty}))
		env.external = e.external
	}
	codes := make([]int, len(cookies))
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range cookies {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			codes[i] = saleRequest(t, "/api/sale/voucher", "POST", bodies[i], cookies[i]).Code
		}(i)
	}
	close(start)
	wg.Wait()
	ok := 0
	for _, c := range codes {
		if c == http.StatusOK {
			ok++
		} else if c != http.StatusForbidden {
			t.Fatalf("codes %v", codes)
		}
	}
	if ok != 1 {
		t.Fatalf("%d of two 60%% vouchers signed (codes %v), want exactly 1", ok, codes)
	}
	if got := Users.GetEntry(env.user).SaleVoucherUsd; got != sixty {
		t.Fatalf("spend %q, want %s", got, sixty)
	}
}

// The spend is in users.json before the voucher is returned: a restart keeps
// it. A spend that does not read as a whole number refuses (fails closed).
func TestVoucherBudgetSurvivesRestart(t *testing.T) {
	env := newSaleTestEnv(t)
	env.approve()
	if rec := voucherAt(t, env, env.cookie, "/api/sale/voucher", "150000000000"); rec.Code != http.StatusOK {
		t.Fatalf("first voucher: %d %s", rec.Code, rec.Body.String())
	}
	if err := InitUserRegistry(filepath.Dir(Users.filePath)); err != nil {
		t.Fatal(err)
	}
	if got := Users.GetEntry(env.user).SaleVoucherUsd; got != "150000000000" {
		t.Fatalf("spend after the restart %q", got)
	}
	if rec := voucherAt(t, env, env.cookie, "/api/sale/voucher", "100000000000"); rec.Code != http.StatusForbidden {
		t.Fatalf("over the budget after the restart: %d %s", rec.Code, rec.Body.String())
	}
	for _, bad := range []string{"+5", "-1", "1e9", "x"} {
		Users.users[env.user].SaleVoucherUsd = saleSpent(bad)
		rec := voucherAt(t, env, env.cookie, "/api/sale/voucher", "1")
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "unreadable") {
			t.Fatalf("stored spend %q: %d %s", bad, rec.Code, rec.Body.String())
		}
	}
}

// With the gate on and no valid SALE_USER_BUDGET_USD no voucher is signed
// and nothing is charged.
func TestVoucherBudgetUnsetIssuesNothing(t *testing.T) {
	env := newSaleTestEnv(t)
	env.approve()
	for _, v := range []string{"", "0", "-1", "2000.5", "abc"} {
		t.Setenv("SALE_USER_BUDGET_USD", v)
		financialLimiter = newRateLimiter()
		for _, path := range []string{"/api/sale/voucher", "/api/sale/checkout"} {
			rec := voucherAt(t, env, env.cookie, path, "1")
			if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "0x") {
				t.Fatalf("budget %q, %s: %d %s", v, path, rec.Code, rec.Body.String())
			}
		}
	}
	if got := Users.GetEntry(env.user).SaleVoucherUsd; got != "" {
		t.Fatalf("charged %q without a budget", got)
	}
}

// Adopted from lane r4-web (audit run 4, 731543a), inverted: one approved
// account used to collect full-cap vouchers as fast as FinancialRateLimit
// allowed. Now a second full-budget voucher and an over-budget maxUsd are
// both refused (R3-WEB-03).
func TestResearchR4WebFullCapVoucherStockpile(t *testing.T) {
	env := newSaleTestEnv(t)
	env.approve()
	over := new(big.Int)
	over.SetString(saleTestBudget, 10)
	over.Add(over, big.NewInt(1))
	if rec := voucherAt(t, env, env.cookie, "/api/sale/voucher", over.String()); rec.Code != http.StatusForbidden {
		t.Fatalf("an over-budget maxUsd: %d %s", rec.Code, rec.Body.String())
	}
	issued := 0
	for i := 0; i < 5; i++ {
		if voucherAt(t, env, env.cookie, "/api/sale/voucher", saleTestBudget).Code == http.StatusOK {
			issued++
		}
	}
	if issued != 1 {
		t.Fatalf("%d full-budget vouchers for one account, want 1", issued)
	}
}
