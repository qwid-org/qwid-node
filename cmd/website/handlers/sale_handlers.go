package handlers

// SALE-8: the "Buy QWD" view. Buyers pay from their own Ethereum wallet into
// the QwidSale contract (ethereum/sale); this server only tells the page where
// the contract is and, while the KYC gate is on, signs vouchers (EIP-712) for
// logged-in, KYC-approved users. The voucher key can only authorise purchases
// - it moves no funds - and the server holds no other Ethereum key.

import (
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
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

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/internal/salerecipient"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/wallet"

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

// saleUnconfirmed refuses the sale routes to an account that is not established.
const saleUnconfirmed = "Confirm your email address before buying QWD."

var (
	voucherTypeHash = crypto.Keccak256([]byte("Voucher(address buyer,bytes20 qwid,uint256 maxUsd,uint64 expiry,uint256 nonce)"))
	domainTypeHash  = crypto.Keccak256([]byte("EIP712Domain(string name,string version,uint256 chainId,address verifyingContract)"))
	saleNameHash    = crypto.Keccak256([]byte("QwidSale"))
	saleVersionHash = crypto.Keccak256([]byte("1"))
)

// SaleRoutes are the sale endpoints with their middleware, for main to mount.
// The challenge, checkout and voucher routes open only for an established
// account (accountEstablished, as the node views), with the KYC gate on or
// off: a KYC approval never applies to an unconfirmed sign-up, whose name a
// release can hand to someone else.
func SaleRoutes() map[string]http.HandlerFunc {
	gated := func(h http.HandlerFunc) http.HandlerFunc {
		return CorsMiddleware(AuthMiddleware(establishedOr(saleUnconfirmed, FinancialRateLimit(h))))
	}
	return map[string]http.HandlerFunc{
		"/api/sale/challenge": gated(issueSaleChallenge),
		"/api/sale/checkout":  gated(IssueSaleVoucher),
		"/api/sale/config":    CorsMiddleware(AuthMiddleware(GetSaleConfig)),
		"/api/sale/voucher":   gated(IssueSaleVoucher),
	}
}

type saleConfig struct {
	contract ethcommon.Address
	chainID  *big.Int
	usdc     ethcommon.Address
	keyFile  string // gate on when set
	// budget is SALE_USER_BUDGET_USD: what the vouchers of one account may
	// add up to (USD base units, 8 decimals; R3-WEB-03). Nil when unset,
	// zero or malformed: then no voucher is signed.
	budget *big.Int
	// deployBlock is SALE_DEPLOY_BLOCK: the sale contract's deployment
	// block. 0 when unset.
	deployBlock uint64
}

// loadSaleConfig reads SALE_CONTRACT, SALE_CHAIN_ID, SALE_USDC,
// SALE_VOUCHER_KEY_FILE, SALE_USER_BUDGET_USD and SALE_DEPLOY_BLOCK; it
// fails when the sale is not (validly) configured. An empty deploy block is
// 0. Any other value that is not a decimal block number is misconfigured.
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
	deploy, err := saleDeployBlock()
	if err != nil {
		return nil, err
	}
	budget, _ := parseSaleUsd(os.Getenv("SALE_USER_BUDGET_USD"))
	return &saleConfig{
		contract:    ethcommon.HexToAddress(contract),
		chainID:     new(big.Int).SetUint64(id),
		usdc:        ethcommon.HexToAddress(usdc),
		keyFile:     strings.TrimSpace(os.Getenv("SALE_VOUCHER_KEY_FILE")),
		budget:      budget,
		deployBlock: deploy,
	}, nil
}

// saleDeployBlock reads SALE_DEPLOY_BLOCK: empty is 0, otherwise a decimal
// block number.
func saleDeployBlock() (uint64, error) {
	s := strings.TrimSpace(os.Getenv("SALE_DEPLOY_BLOCK"))
	if s == "" {
		return 0, nil
	}
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("sale misconfigured: bad deploy block")
	}
	return n, nil
}

// voucherBudgetRefusal is the one judgement of a sale voucher against an
// account's budget (R3-WEB-03), for both voucher routes: spent is the
// account's SaleVoucherUsd, the maxUsd of every voucher signed for it. It
// returns the refusal text, or "" when maxUsd fits what is left. A spend that
// does not read as a whole number refuses (the field is edited by hand).
func voucherBudgetRefusal(spent saleSpent, maxUsd, budget *big.Int) string {
	s, ok := saleSpend(spent)
	if !ok {
		return "Your QWD sale budget record is unreadable - contact support"
	}
	left := new(big.Int).Sub(budget, s)
	if left.Sign() <= 0 {
		return "Your QWD sale budget of " + saleUsdText(budget) + " is used up by the vouchers already issued (used or not) - contact support"
	}
	if maxUsd.Cmp(left) > 0 {
		return "This purchase needs a voucher for up to " + saleUsdText(maxUsd) + ", but your QWD sale budget has " + saleUsdText(left) + " left - buy less"
	}
	return ""
}

// saleSpend reads an account's SaleVoucherUsd: "" is 0, else digits only.
func saleSpend(s saleSpent) (*big.Int, bool) {
	if s == "" {
		return new(big.Int), true
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return nil, false
		}
	}
	return new(big.Int).SetString(string(s), 10)
}

// saleSpent is UserEntry.SaleVoucherUsd. An admin edits it by hand, so it
// reads from a quoted string or a bare JSON number: a number of digits is
// that spend, any other value is kept as written and saleSpend refuses it -
// that account's vouchers stop, never the whole registry (R3-WEB-03 Low-3).
// null reads as no spend, like an absent key.
type saleSpent string

func (s *saleSpent) UnmarshalJSON(b []byte) error {
	var text string
	if json.Unmarshal(b, &text) != nil {
		text = string(b)
	}
	*s = saleSpent(text)
	return nil
}

// saleUsdText shows USD base units (8 decimals) as dollars and cents, the
// cents rounded down.
func saleUsdText(v *big.Int) string {
	q, r := new(big.Int).QuoRem(v, big.NewInt(1e8), new(big.Int))
	return fmt.Sprintf("$%s.%02d", q, r.Int64()/1e6)
}

func externalRecipient(raw string) (string, bool) {
	// What the buyer typed: "qwd2…" or 0x and 40 hex digits (bare hex has no
	// checksum and is refused). What leaves here is the 40 hex digits the
	// signed challenge and the contract carry - the same 20 bytes.
	b, err := common.ParseAddressInput(raw)
	if err != nil || b == ([common.AddressLength]byte{}) {
		return "", false
	}
	recipient := hex.EncodeToString(b[:])
	Users.mu.RLock()
	defer Users.mu.RUnlock()
	for _, e := range Users.users {
		if e != nil && strings.TrimPrefix(strings.ToLower(e.Address), "0x") == recipient {
			return "", false
		}
	}
	return recipient, true
}

var saleRecipientKeys = func(identity, first, second common.Address) (wallet.RegisteredKeys, error) {
	if err := clientrpc.EnsureChainTag(); err != nil {
		return wallet.RegisteredKeys{}, err
	}
	return wallet.ParsePUBA(clientrpc.Call(SignMessage(append([]byte("PUBA"), wallet.PUBAPayload(identity, first, second)...))))
}

func recipientControlsKeys(identity common.Address, p salerecipient.Proof) (bool, error) {
	first, err := common.KeyID(p.Schemes[0], p.PublicKeys[0])
	if err != nil {
		return false, err
	}
	second, err := common.KeyID(p.Schemes[1], p.PublicKeys[1])
	if err != nil {
		return false, err
	}
	keys, err := saleRecipientKeys(identity, first, second)
	if err != nil {
		return false, err
	}
	if first.ByteValue == second.ByteValue || keys.KeyBoundElsewhere(first.ByteValue) || keys.KeyBoundElsewhere(second.ByteValue) {
		return false, nil
	}
	id1, has1 := keys.NewestKey(true)
	id2, has2 := keys.NewestKey(false)
	registered1 := has1 && id1 == first.ByteValue
	registered2 := has2 && id2 == second.ByteValue
	if registered1 && registered2 {
		return true, nil
	}
	// An unopened wallet has no PUBA entry. Its original public keys derive
	// its identity. For a partially opened wallet also check every occupied slot.
	matchesSpare := func(addr common.Address) bool {
		return addr.ByteValue == ([20]byte{}) || addr.ByteValue == first.ByteValue || addr.ByteValue == second.ByteValue
	}
	return common.IdentityAddress(first, second).ByteValue == identity.ByteValue &&
		(!keys.AnyPrimary || registered1) && (!keys.AnySecondary || registered2) &&
		matchesSpare(keys.SpareCommit) && matchesSpare(keys.SparePending), nil
}

func issueSaleChallenge(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		JsonError(w, "Method not allowed", 405)
		return
	}
	cfg, err := loadSaleConfig()
	tag, tagErr := common.ChainTag()
	if err != nil || tagErr != nil {
		JsonError(w, "Sale networks unavailable", 503)
		return
	}
	var req struct{ Buyer, Qwid string }
	if err = json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&req); err != nil || !ethcommon.IsHexAddress(req.Buyer) || ethcommon.HexToAddress(req.Buyer) == (ethcommon.Address{}) {
		JsonError(w, "Invalid payer", 400)
		return
	}
	recipient, ok := externalRecipient(req.Qwid)
	if !ok {
		JsonError(w, "Enter an external QWID wallet address you control", 400)
		return
	}
	var nonce [32]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		JsonError(w, "Challenge unavailable", 503)
		return
	}
	c := salerecipient.Challenge{Buyer: hex.EncodeToString(ethcommon.HexToAddress(req.Buyer).Bytes()), Recipient: recipient, Contract: hex.EncodeToString(cfg.contract.Bytes()), ChainID: cfg.chainID.Uint64(), ChainTag: hex.EncodeToString(tag[:]), Nonce: hex.EncodeToString(nonce[:]), Expires: time.Now().Add(10 * time.Minute).Unix()}
	sess := GetSession(r.Context())
	sess.saleMu.Lock()
	sess.saleChallenge = c
	sess.saleMu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	JsonResponse(w, c)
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
	sess := GetSession(r.Context())
	historyKey := fmt.Sprintf("%x", sha256.Sum256([]byte(sess.Username)))
	if e := Users.GetEntry(sess.Username); e != nil && ethcommon.IsHexAddress(e.Address) {
		historyKey = hex.EncodeToString(ethcommon.HexToAddress(e.Address).Bytes())
	}
	JsonResponse(w, map[string]interface{}{
		"contract":    cfg.contract.Hex(),
		"chainId":     cfg.chainID.Uint64(),
		"usdc":        cfg.usdc.Hex(),
		"historyKey":  historyKey,
		"gateOn":      cfg.keyFile != "",
		"deployBlock": cfg.deployBlock,
	})
}

// IssueSaleVoucher checks the external recipient proof and signs a voucher when gated.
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
	if cfg.keyFile == "" && r.URL.Path != "/api/sale/checkout" {
		JsonError(w, "Vouchers are not used: the sale needs no KYC", http.StatusNotFound)
		return
	}
	if cfg.keyFile != "" && cfg.budget == nil {
		JsonError(w, "Voucher signing is unavailable: no per-account budget is configured", http.StatusServiceUnavailable)
		return
	}
	sess := GetSession(r.Context())
	if sess == nil || (cfg.keyFile != "" && !Users.IsKycApproved(sess.Username)) {
		JsonError(w, "Your account is not KYC-approved for the QWD sale", http.StatusForbidden)
		return
	}
	var req struct {
		Qwid   string
		Proof  salerecipient.Proof
		Buyer  string `json:"buyer"`
		MaxUsd string `json:"maxUsd"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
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
	if cfg.keyFile != "" {
		// Early, so a refused request keeps its challenge; the charge below decides.
		if msg := Users.SaleVoucherRefusal(sess.Username, maxUsd, cfg.budget); msg != "" {
			JsonError(w, msg, http.StatusForbidden)
			return
		}
	}
	recipient, ok := externalRecipient(req.Qwid)
	sess.saleMu.Lock()
	c := sess.saleChallenge
	sess.saleMu.Unlock()
	if !ok || c.Recipient != recipient || c.Buyer != hex.EncodeToString(ethcommon.HexToAddress(buyer).Bytes()) || c.Contract != hex.EncodeToString(cfg.contract.Bytes()) || c.ChainID != cfg.chainID.Uint64() || req.Proof.Schemes != [2]string{common.SigName(), common.SigName2()} || !c.VerifySignatures(req.Proof) {
		JsonError(w, "Sign a fresh challenge with your external QWID wallet", 403)
		return
	}
	identity, _ := common.BytesToAddress(ethcommon.HexToAddress(recipient).Bytes())
	controls, err := recipientControlsKeys(identity, req.Proof)
	if err != nil {
		JsonError(w, "QWID key registry unavailable", 503)
		return
	}
	if !controls {
		JsonError(w, "Sign with the current keys of the recipient QWID wallet", 403)
		return
	}
	var key *ecdsa.PrivateKey
	if cfg.keyFile != "" {
		key, err = loadVoucherKey(cfg.keyFile)
		if err != nil {
			JsonError(w, "Voucher signing is unavailable", 503)
			return
		}
	}
	sess.saleMu.Lock()
	if sess.saleChallenge != c || time.Now().Unix() >= c.Expires {
		sess.saleMu.Unlock()
		JsonError(w, "Challenge expired or already used", 403)
		return
	}
	sess.saleChallenge = salerecipient.Challenge{}
	sess.saleMu.Unlock()
	if key == nil {
		JsonResponse(w, map[string]string{"voucher": "0x"})
		return
	}
	qwid := [20]byte(ethcommon.HexToAddress(recipient))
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
	// Charged and saved before the voucher is signed; never given back.
	if msg, err := Users.ChargeSaleVoucher(sess.Username, maxUsd, cfg.budget); err != nil {
		JsonError(w, "Voucher signing is unavailable", http.StatusServiceUnavailable)
		return
	} else if msg != "" {
		JsonError(w, msg, http.StatusForbidden)
		return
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
