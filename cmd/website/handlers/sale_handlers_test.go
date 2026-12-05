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
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/accounts/abi"
	ethcommon "github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/common/math"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/signer/core/apitypes"

	"github.com/qwid-org/qwid-node/logger"
)

const (
	saleTestContract = "0xF62849F9A0B5Bf2913b396098F7c7019b51A820a"
	saleTestUSDC     = "0xA0b86991c6218b36c1d19D4a2e9Eb0cE3606eB48"
	saleTestBuyer    = "0x0000000000000000000000000000000000000B0B"
	// The session user's QWID main address (hex of 20 bytes, as the registry stores it).
	saleTestQwid = "00000000000000000000000000000000000a11ce"
)

type saleTestEnv struct {
	cookie  *http.Cookie
	user    string
	keyFile string
	signer  ethcommon.Address
}

// newSaleTestEnv: a registry with one logged-in user, the sale configured
// (chain 31337) and the gate on with a fresh voucher key.
func newSaleTestEnv(t *testing.T) *saleTestEnv {
	t.Helper()
	logger.InitLogger()
	dir := t.TempDir()
	savedUsers := Users
	t.Cleanup(func() { Users = savedUsers })
	if err := InitUserRegistry(dir); err != nil {
		t.Fatal(err)
	}
	user := "alice@example.com"
	Users.users[user] = &UserEntry{Address: saleTestQwid, Email: user}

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
	financialLimiter = &rateLimiter{entries: make(map[string][]time.Time)}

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
	if m["qwidAddress"] != saleTestQwid {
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

func requestVoucher(t *testing.T, env *saleTestEnv, body map[string]string) decodedVoucher {
	t.Helper()
	rec := saleRequest(t, "/api/sale/voucher", "POST", body, env.cookie)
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
		const wantDigest = "0x2c76a98fab2a012d6e0aaa08c6da40ef9ab432eae92f597d155344633d6fd20f"
		const wantSig = "0x9743f28fde7767a6dc584a8ed1c4480e960dd3d2161e599972995917e8490f345a63181a0b48991c7a7844f859bd1e1f3dcd065e372223ce3167179bb9a34a271b"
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
	qwid, _ := hex.DecodeString(saleTestQwid)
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

func TestVoucherQwidIsSessionNotRequest(t *testing.T) {
	env := newSaleTestEnv(t)
	env.approve()
	other := "00000000000000000000000000000000deadbeef"
	v := requestVoucher(t, env, map[string]string{
		"buyer": saleTestBuyer, "maxUsd": "100000000000",
		"qwid": other, "qwidAddress": other, "address": other,
	})
	own, _ := hex.DecodeString(saleTestQwid)
	forged, _ := hex.DecodeString(other)
	if got := recoverSigner(t, eip712Digest(t, 31337, saleTestContract, saleTestBuyer, own, v.maxUsd, v.expiry, v.nonce), v.sig); got != env.signer {
		t.Fatalf("voucher is not for the session's QWID address (recovers to %s)", got.Hex())
	}
	if got := recoverSigner(t, eip712Digest(t, 31337, saleTestContract, saleTestBuyer, forged, v.maxUsd, v.expiry, v.nonce), v.sig); got == env.signer {
		t.Fatal("voucher signs the QWID address taken from the request")
	}
}

func TestVoucherRefusesGroupOrOtherReadableKey(t *testing.T) {
	env := newSaleTestEnv(t)
	env.approve()
	body := map[string]string{"buyer": saleTestBuyer, "maxUsd": "100000000000"}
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
		if rec := saleRequest(t, "/api/sale/voucher", "POST", body, env.cookie); rec.Code != http.StatusOK {
			t.Fatalf("key mode %04o: %d, want 200 (%s)", mode, rec.Code, rec.Body.String())
		}
	}
}
