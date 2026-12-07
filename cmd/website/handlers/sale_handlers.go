package handlers

// SALE-8: the "Buy QWD" view. Buyers pay from their own Ethereum wallet into
// the QwidSale contract (ethereum/sale); this server only tells the page where
// the contract is and, while the KYC gate is on, signs vouchers (EIP-712) for
// logged-in, KYC-approved users. The voucher key can only authorise purchases
// - it moves no funds - and the server holds no other Ethereum key.

import (
	"crypto/ecdsa"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum/accounts/abi"
	ethcommon "github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/crypto"
)

const (
	// saleVoucherLifetime: a voucher is valid for one hour after it is issued.
	saleVoucherLifetime = time.Hour
	// saleMaxUsdDigits bounds the requested maxUsd (8 decimals): 10^24 USD is
	// far above any purchase limit, and keeps the value well inside uint256.
	saleMaxUsdDigits = 32
)

var (
	voucherTypeHash = crypto.Keccak256([]byte("Voucher(address buyer,bytes20 qwid,uint256 maxUsd,uint64 expiry,uint256 nonce)"))
	domainTypeHash  = crypto.Keccak256([]byte("EIP712Domain(string name,string version,uint256 chainId,address verifyingContract)"))
	saleNameHash    = crypto.Keccak256([]byte("QwidSale"))
	saleVersionHash = crypto.Keccak256([]byte("1"))
)

// SaleRoutes are the sale endpoints with their middleware, for main to mount.
func SaleRoutes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"/api/sale/config":  CorsMiddleware(AuthMiddleware(GetSaleConfig)),
		"/api/sale/voucher": CorsMiddleware(AuthMiddleware(FinancialRateLimit(IssueSaleVoucher))),
	}
}

type saleConfig struct {
	contract ethcommon.Address
	chainID  *big.Int
	usdc     ethcommon.Address
	keyFile  string // gate on when set
}

// loadSaleConfig reads SALE_CONTRACT, SALE_CHAIN_ID, SALE_USDC and
// SALE_VOUCHER_KEY_FILE; it fails when the sale is not (validly) configured.
func loadSaleConfig() (*saleConfig, error) {
	contract := strings.TrimSpace(os.Getenv("SALE_CONTRACT"))
	chain := strings.TrimSpace(os.Getenv("SALE_CHAIN_ID"))
	usdc := strings.TrimSpace(os.Getenv("SALE_USDC"))
	if contract == "" || chain == "" || usdc == "" {
		return nil, fmt.Errorf("sale not configured")
	}
	if !ethcommon.IsHexAddress(contract) || !ethcommon.IsHexAddress(usdc) {
		return nil, fmt.Errorf("sale misconfigured: bad address")
	}
	id, err := strconv.ParseUint(chain, 10, 64)
	if err != nil || id == 0 {
		return nil, fmt.Errorf("sale misconfigured: bad chain id")
	}
	return &saleConfig{
		contract: ethcommon.HexToAddress(contract),
		chainID:  new(big.Int).SetUint64(id),
		usdc:     ethcommon.HexToAddress(usdc),
		keyFile:  strings.TrimSpace(os.Getenv("SALE_VOUCHER_KEY_FILE")),
	}, nil
}

// sessionQwid returns the session user's own QWID main address - the only
// address the sale view buys for.
func sessionQwid(r *http.Request) (string, [20]byte, bool) {
	var out [20]byte
	sess := GetSession(r.Context())
	if sess == nil {
		return "", out, false
	}
	entry := Users.GetEntry(sess.Username)
	// A one-key wallet's stored address is not the address its completed
	// wallet will have (stage 2B): nothing is bought for it.
	if entry == nil || entry.KeysIncomplete {
		return "", out, false
	}
	b, err := hex.DecodeString(strings.TrimPrefix(entry.Address, "0x"))
	if err != nil || len(b) != 20 {
		return "", out, false
	}
	copy(out[:], b)
	return hex.EncodeToString(b), out, true
}

// GetSaleConfig: GET /api/sale/config.
func GetSaleConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		JsonError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	cfg, err := loadSaleConfig()
	if err != nil {
		JsonError(w, "The QWD sale is not available", http.StatusServiceUnavailable)
		return
	}
	qwid, _, ok := sessionQwid(r)
	if !ok {
		JsonError(w, "Your account has no usable QWID address (a wallet with one key: log in and complete it first)", http.StatusConflict)
		return
	}
	JsonResponse(w, map[string]interface{}{
		"contract":    cfg.contract.Hex(),
		"chainId":     cfg.chainID.Uint64(),
		"usdc":        cfg.usdc.Hex(),
		"qwidAddress": qwid,
		"gateOn":      cfg.keyFile != "",
	})
}

// IssueSaleVoucher: POST /api/sale/voucher {buyer, maxUsd}.
func IssueSaleVoucher(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		JsonError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	cfg, err := loadSaleConfig()
	if err != nil {
		JsonError(w, "The QWD sale is not available", http.StatusServiceUnavailable)
		return
	}
	if cfg.keyFile == "" {
		JsonError(w, "Vouchers are not used: the sale needs no KYC", http.StatusNotFound)
		return
	}
	sess := GetSession(r.Context())
	if sess == nil || !Users.IsKycApproved(sess.Username) {
		JsonError(w, "Your account is not KYC-approved for the QWD sale", http.StatusForbidden)
		return
	}
	var req struct {
		Buyer  string `json:"buyer"`
		MaxUsd string `json:"maxUsd"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		JsonError(w, "Invalid request", http.StatusBadRequest)
		return
	}
	buyer := strings.TrimSpace(req.Buyer)
	if !ethcommon.IsHexAddress(buyer) || ethcommon.HexToAddress(buyer) == (ethcommon.Address{}) {
		JsonError(w, "Invalid buyer address", http.StatusBadRequest)
		return
	}
	maxUsd, ok := parseSaleUsd(req.MaxUsd)
	if !ok {
		JsonError(w, "maxUsd must be a positive whole number of USD base units (8 decimals)", http.StatusBadRequest)
		return
	}
	_, qwid, ok := sessionQwid(r)
	if !ok {
		JsonError(w, "Your account has no usable QWID address (a wallet with one key: log in and complete it first)", http.StatusConflict)
		return
	}
	key, err := loadVoucherKey(cfg.keyFile)
	if err != nil {
		JsonError(w, "Voucher signing is unavailable", http.StatusServiceUnavailable)
		return
	}
	nonce, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 256))
	if err != nil {
		JsonError(w, "Voucher signing is unavailable", http.StatusInternalServerError)
		return
	}
	v := saleVoucher{
		ChainID:  cfg.chainID,
		Contract: cfg.contract,
		Buyer:    ethcommon.HexToAddress(buyer),
		Qwid:     qwid,
		MaxUsd:   maxUsd,
		Expiry:   uint64(time.Now().Add(saleVoucherLifetime).Unix()),
		Nonce:    nonce,
	}
	sig, err := v.sign(key)
	if err != nil {
		JsonError(w, "Voucher signing failed", http.StatusInternalServerError)
		return
	}
	enc, err := v.encode(sig)
	if err != nil {
		JsonError(w, "Voucher signing failed", http.StatusInternalServerError)
		return
	}
	JsonResponse(w, map[string]interface{}{
		"voucher": hexutil.Encode(enc),
		"expiry":  v.Expiry,
	})
}

func parseSaleUsd(s string) (*big.Int, bool) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > saleMaxUsdDigits {
		return nil, false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return nil, false
		}
	}
	v, ok := new(big.Int).SetString(s, 10)
	if !ok || v.Sign() <= 0 {
		return nil, false
	}
	return v, true
}

// loadVoucherKey reads the voucher signer's secp256k1 key: hex, optional 0x.
// Like saleBot's confirmer key, a file that is not regular or that group or
// others may access (any of mode 0o077) is refused; the caller answers a
// generic 503 and logs nothing about the key.
func loadVoucherKey(path string) (*ecdsa.PrivateKey, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || fi.Mode().Perm()&0o077 != 0 {
		return nil, errors.New("voucher key file must be a regular file of mode 0600 or 0400")
	}
	b, err := io.ReadAll(io.LimitReader(f, 4096))
	if err != nil {
		return nil, err
	}
	return crypto.HexToECDSA(strings.TrimPrefix(strings.TrimSpace(string(b)), "0x"))
}

// saleVoucher is QwidSale's EIP-712 Voucher with its domain.
type saleVoucher struct {
	ChainID  *big.Int
	Contract ethcommon.Address
	Buyer    ethcommon.Address
	Qwid     [20]byte
	MaxUsd   *big.Int
	Expiry   uint64
	Nonce    *big.Int
}

func word(b *big.Int) []byte { return ethcommon.LeftPadBytes(b.Bytes(), 32) }

// digest is the EIP-712 hash QwidSale._checkVoucher recovers from. bytes20 is
// LEFT-aligned in its slot (right-padded), as abi.encode lays it out.
func (v saleVoucher) digest() [32]byte {
	domain := crypto.Keccak256(
		domainTypeHash, saleNameHash, saleVersionHash,
		word(v.ChainID), ethcommon.LeftPadBytes(v.Contract.Bytes(), 32),
	)
	structHash := crypto.Keccak256(
		voucherTypeHash,
		ethcommon.LeftPadBytes(v.Buyer.Bytes(), 32),
		ethcommon.RightPadBytes(v.Qwid[:], 32),
		word(v.MaxUsd),
		word(new(big.Int).SetUint64(v.Expiry)),
		word(v.Nonce),
	)
	var out [32]byte
	copy(out[:], crypto.Keccak256([]byte("\x19\x01"), domain, structHash))
	return out
}

// sign returns r||s||v with v 27/28, as OpenZeppelin's ECDSA expects.
func (v saleVoucher) sign(key *ecdsa.PrivateKey) ([]byte, error) {
	d := v.digest()
	sig, err := crypto.Sign(d[:], key)
	if err != nil {
		return nil, err
	}
	sig[64] += 27
	return sig, nil
}

// encode is the voucher argument of buyWithETH/buyWithUSDC:
// abi.encode(uint256 maxUsd, uint64 expiry, uint256 nonce, bytes signature).
func (v saleVoucher) encode(sig []byte) ([]byte, error) {
	u256, _ := abi.NewType("uint256", "", nil)
	u64, _ := abi.NewType("uint64", "", nil)
	byt, _ := abi.NewType("bytes", "", nil)
	return abi.Arguments{{Type: u256}, {Type: u64}, {Type: u256}, {Type: byt}}.Pack(v.MaxUsd, v.Expiry, v.Nonce, sig)
}
