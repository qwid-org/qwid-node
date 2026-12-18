package main

import (
	"bufio"
	"context"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/qwid-org/qwid-node/cmd/website/handlers"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/keyactions"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/wallet"
)

//go:embed static/*
var staticFiles embed.FS

func main() {
	if len(os.Args) < 4 {
		fmt.Println("Usage: go run cmd/website/main.go <node_ip> <port> <wallet_num>")
		os.Exit(1)
	}

	ip := os.Args[1]
	port := os.Args[2]
	walletNum, err := strconv.Atoi(os.Args[3])
	if err != nil || walletNum < 0 || walletNum > 255 {
		fmt.Println("Invalid wallet number (0-255)")
		os.Exit(1)
	}
	// COORD-04: every welcome payment is signed at this price (default 10).
	// The chain this service signs for and words its pages and mails for
	// (audit 2026-12-15): CHAIN_ID, 1 = mainnet, any other id a test network.
	chainID, err := handlers.ChainIDFromEnv(os.Getenv("CHAIN_ID"))
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	common.SetChainID(chainID)
	clientrpc.ExpectChainID(chainID)
	if handlers.NetworkTexts().Mainnet {
		fmt.Println("Chain ID 1: this website serves QWID MAINNET - its texts describe real funds")
	} else {
		fmt.Printf("Chain ID %d: this website serves a TEST network - its texts describe test funds\n", chainID)
	}
	if err := handlers.SetWelcomeGasPrice(os.Getenv("WELCOME_GAS_PRICE")); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}

	fmt.Print("Enter wallet password: ")
	var walletPassword string
	if term.IsTerminal(int(os.Stdin.Fd())) {
		passwordBytes, err := term.ReadPassword(int(os.Stdin.Fd()))
		if err != nil {
			fmt.Println("\nFailed to read password:", err)
			os.Exit(1)
		}
		walletPassword = string(passwordBytes)
		fmt.Println() // newline after hidden input
	} else {
		scanner := bufio.NewScanner(os.Stdin)
		if scanner.Scan() {
			walletPassword = strings.TrimSpace(scanner.Text())
		}
	}

	if walletPassword == "" {
		fmt.Println("Password cannot be empty")
		os.Exit(1)
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	// Stage 3E section 6: the version gate. The schemes the node's ENCR
	// names are checked when its answer arrives (SetCurrentEncryptions); a
	// node that does not answer stops the website (websiteStartMode), and a
	// known-answer failure leaves it up without its paying wallet, refusing
	// to sign (oqs.KnownAnswerRefusal).
	oqs.RequireLibraryVersion()
	statistics.InitStatsManager()
	go clientrpc.ConnectRPC(ip)
	time.Sleep(time.Second)
	// Stage 2A: the network every signature is bound to comes from the node.
	// Without it the site still comes up, and every signing handler answers
	// why until a later attempt reaches the node.
	if err := clientrpc.EnsureChainTag(); err != nil {
		if errors.Is(err, clientrpc.ErrNodeOnAnotherNetwork) {
			fmt.Fprintln(os.Stderr, "Check CHAIN_ID and the configured node:", err)
			os.Exit(1)
		}
		fmt.Println("WARNING:", err, "- signing is refused until the node answers")
	}

	ipThis := tcpip.MyIP
	ipStr := net.IPv4(ipThis[0], ipThis[1], ipThis[2], ipThis[3])

	// Test which encryption the node is using and set accordingly
	handlers.TestAndSetEncryption()

	// Get encryption config from node via handleENCR - retry until node is ready
	sigName, sigName2 := "", ""

	for i := 0; i < 2; i++ {
		sigName, sigName2, err = handlers.SetCurrentEncryptions()
		if err == nil && sigName != "" && sigName2 != "" {
			fmt.Printf("Encryption config loaded: %s (paused=%v), %s (paused=%v)\n",
				sigName, common.IsPaused(), sigName2, common.IsPaused2())
			break
		}
		if oqs.KnownAnswerRefusal() != nil {
			fmt.Println("WARNING:", err, "- signing is refused")
			break
		}
		fmt.Printf("Waiting for node encryption config (attempt %d/15): %v\n", i+1, err)
		time.Sleep(2 * time.Second)
	}
	mode, err := websiteStartMode(sigName, sigName2)
	if err != nil {
		fmt.Println("Failed to load node wallet:", err)
		os.Exit(1)
	}

	handlers.SigName = sigName
	handlers.SigName2 = sigName2

	// Load node wallet for signing RPC messages - not after a known-answer
	// refusal (loadPayingWallet).
	nodeWallet, err := loadPayingWallet(mode, uint8(walletNum), walletPassword, sigName, sigName2)
	if err != nil {
		fmt.Println("Failed to load node wallet:", err)
		os.Exit(1)
	}
	if nodeWallet != nil {
		if err := refuseNodeWallet(nodeWallet, func(line []byte) []byte {
			return clientrpc.Call(clientrpc.SignRequest(nodeWallet, line))
		}); err != nil {
			fmt.Println("Refusing to start:", err)
			os.Exit(1)
		}
	}
	// A wallet file from before identity addresses moves on this load: say so
	// once, with the address it had and the copy kept of the file.
	if nodeWallet != nil {
		if m := nodeWallet.AddressMigration(); m != nil {
			fmt.Println(m.Notice())
		}
	}
	handlers.NodeWallet = nodeWallet
	handlers.NodeIP = ipStr.String()
	handlers.DelegatedAccount = int(common.NumericalDelegatedAccountAddress(common.GetDelegatedAccount()))

	// Initialize user registry
	homePath, err := os.UserHomeDir()
	if err != nil {
		fmt.Println("Failed to get home directory:", err)
		os.Exit(1)
	}
	basePath := homePath + "/.qwid/website"
	handlers.WebsiteBasePath = basePath

	if err := handlers.InitUserRegistry(basePath); err != nil {
		fmt.Println("Failed to initialize user registry:", err)
		os.Exit(1)
	}

	// QWID-2026-29: hard lifetime budget for the welcome faucet, persisted so it
	// survives restarts.
	if err := handlers.InitFaucetLedger(basePath); err != nil {
		fmt.Println("Failed to initialize faucet ledger:", err)
		os.Exit(1)
	}
	// M2: the total follows the durable claims (a stop mid-payment strands
	// a reservation no claim names).
	if err := handlers.Faucet.MatchClaims(handlers.Users); err != nil {
		fmt.Println("Failed to reconcile the faucet ledger:", err)
		os.Exit(1)
	}

	// Email verification: the welcome QWD is paid once the address is confirmed.
	if err := handlers.InitEmailVerifications(basePath); err != nil {
		fmt.Println("Failed to initialize email verifications:", err)
		os.Exit(1)
	}
	// The paying wallet must be funded and opened at its (identity) address:
	// a WARNING names what it lacks (final review I4).
	if mode == startNormal {
		handlers.CheckPayingWallet()
	}
	if os.Getenv("WEBSITE_PUBLIC_URL") == "" {
		fmt.Println("WARNING: WEBSITE_PUBLIC_URL is not set - confirmation mails cannot be sent, so no welcome QWD is paid")
	}

	mux := http.NewServeMux()

	// Public routes (no auth required)
	mux.HandleFunc("/api/stats", handlers.CorsMiddleware(handlers.PublicReadRateLimit(handlers.GetStats)))
	mux.HandleFunc("/api/details", handlers.CorsMiddleware(handlers.PublicReadRateLimit(handlers.GetDetails)))
	mux.HandleFunc("/api/register", handlers.CorsMiddleware(handlers.Register))
	mux.HandleFunc("/api/login", handlers.CorsMiddleware(handlers.Login))
	mux.HandleFunc("/api/verify-email", handlers.CorsMiddleware(handlers.VerifyEmail))
	mux.HandleFunc("/api/release-email", handlers.CorsMiddleware(handlers.ReleaseEmail))
	mux.HandleFunc("/api/email/resend", handlers.CorsMiddleware(handlers.AuthMiddleware(handlers.ResendVerification)))

	// Authenticated routes
	mux.HandleFunc("/api/logout", handlers.CorsMiddleware(handlers.AuthMiddleware(handlers.Logout)))
	mux.HandleFunc("/api/session", handlers.CorsMiddleware(handlers.AuthMiddleware(handlers.GetSessionInfo)))
	mux.HandleFunc("/api/wallet/info", handlers.CorsMiddleware(handlers.AuthMiddleware(handlers.GetWalletInfo)))
	mux.HandleFunc("/api/wallet/mnemonic", handlers.CorsMiddleware(handlers.AuthMiddleware(handlers.GetMnemonic)))
	mux.HandleFunc("/api/wallet/change-password", handlers.CorsMiddleware(handlers.AuthMiddleware(handlers.ChangePassword)))
	mux.HandleFunc("/api/account", handlers.CorsMiddleware(handlers.AuthMiddleware(handlers.AccountViewRateLimit(handlers.GetAccount))))
	mux.HandleFunc("/api/send", handlers.CorsMiddleware(handlers.AuthMiddleware(handlers.FinancialRateLimit(handlers.SendTransaction))))
	mux.HandleFunc("/api/register-key", handlers.CorsMiddleware(handlers.AuthMiddleware(handlers.FinancialRateLimit(handlers.RegisterKey))))
	mux.HandleFunc("/api/set-recovery-commitment", handlers.CorsMiddleware(handlers.AuthMiddleware(handlers.FinancialRateLimit(handlers.SetRecoveryCommitment))))
	mux.HandleFunc("/api/staking/execute", handlers.CorsMiddleware(handlers.AuthMiddleware(handlers.FinancialRateLimit(handlers.ExecuteStaking))))
	mux.HandleFunc("/api/dex/trade", handlers.CorsMiddleware(handlers.AuthMiddleware(handlers.FinancialRateLimit(handlers.TradeDex))))
	mux.HandleFunc("/api/dex/execute", handlers.CorsMiddleware(handlers.AuthMiddleware(handlers.FinancialRateLimit(handlers.ExecuteDex))))
	mux.HandleFunc("/api/token/create", handlers.CorsMiddleware(handlers.AuthMiddleware(handlers.FinancialRateLimit(handlers.CreateToken))))
	// WEB-06, R2-WEB-03: history, pending and the DEX views, behind an
	// established account and their limits.
	for path, h := range handlers.NodeViewRoutes() {
		mux.HandleFunc(path, h)
	}
	// SALE-8: Buy QWD (config, and KYC vouchers while SALE_VOUCHER_KEY_FILE is set).
	for path, h := range handlers.SaleRoutes() {
		mux.HandleFunc(path, h)
	}

	// Serve static files behind a security-headers middleware (QWID-2026-27).
	staticFS, _ := fs.Sub(staticFiles, "static")
	mux.Handle("/", staticSecurityHeaders(pageWithNetworkTexts(http.FileServer(http.FS(staticFS)))))

	fmt.Printf("\n===========================================\n")
	fmt.Printf("  QWID Public Wallet Website\n")
	fmt.Printf("===========================================\n")
	fmt.Printf("  Node IP: %s\n", ipStr.String())
	fmt.Printf("  Node Account: %d\n", handlers.DelegatedAccount)
	fmt.Printf("  Website: http://%s\n", net.JoinHostPort(websiteBindHost(), port))
	fmt.Printf("  Press Ctrl+C to stop\n")
	fmt.Printf("===========================================\n\n")

	// WH-M6: bind address is configurable. Public deployments should terminate
	// TLS at a reverse proxy and set BIND_ADDRESS=127.0.0.1 so plaintext HTTP is
	// never exposed directly on the network.
	bindHost := websiteBindHost()
	// Final review WEB-4: whatever the bind - the default loopback one sits
	// behind a TLS proxy too.
	if handlers.PublicOrigin() == "" {
		fmt.Println("WARNING: WEBSITE_PUBLIC_URL is not set: behind a TLS proxy every form POST is refused as cross-origin (WEB-09) unless TRUST_PROXY=true and the proxy sets X-Forwarded-Proto; set WEBSITE_PUBLIC_URL to the site's public https URL")
	}
	server := &http.Server{
		Addr:    bindHost + ":" + port,
		Handler: mux,
		// WH-M5: connection timeouts to mitigate Slowloris.
		ReadTimeout:       15 * time.Second,
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			fmt.Println("Failed to start server:", err)
			os.Exit(1)
		}
	}()

	<-stop
	fmt.Println("\nShutting down server...")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := server.Shutdown(ctx); err != nil {
		fmt.Println("Server shutdown error:", err)
	}
	// users.json holds every account while the website is stopped: the
	// journal of the changes since the last fold goes into it.
	if err := handlers.Users.Close(); err != nil {
		fmt.Println("WARNING: users.json: folding its journal failed - the journal keeps every change; start and stop once before editing users.json:", err)
	}
	fmt.Println("Server stopped")
}

// staticSecurityHeaders sets defense-in-depth response headers on the static
// site (QWID-2026-27). The single-page app carries inline <script>, inline
// <style>, and inline on*= handlers, so a fully strict CSP (as the explorer
// uses) would break it — that would require moving all inline code into separate
// files first, left as a follow-up. This pragmatic policy still adds real
// protection: default-src 'self' plus connect-src/img-src/font-src 'self' block
// exfiltration of a stolen session or data to an attacker-controlled host,
// object-src 'none' blocks plugin vectors, and frame-ancestors 'none' blocks
// clickjacking. 'unsafe-inline' is present ONLY for script-src/style-src, which
// the inline SPA requires.
// pageWithNetworkTexts serves the page with its network wording filled in
// for this service's chain id (handlers.RenderPage); every other file as is.
func pageWithNetworkTexts(files http.Handler) http.Handler {
	raw, err := staticFiles.ReadFile("static/index.html")
	if err != nil {
		panic(err) // embedded at build time
	}
	page := handlers.RenderPage(raw)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" && r.URL.Path != "/index.html" {
			files.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		if r.Method == http.MethodGet {
			w.Write(page)
		}
	})
}

func staticSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		if strings.HasPrefix(handlers.PublicOrigin(), "https://") {
			h.Set("Strict-Transport-Security", "max-age=31536000") // LEDGER-11
		}
		h.Set("Content-Security-Policy",
			"default-src 'self'; "+
				"script-src 'self' 'unsafe-inline'; "+
				"style-src 'self' 'unsafe-inline'; "+
				"img-src 'self' data:; "+
				"font-src 'self'; "+
				"connect-src 'self'; "+
				"object-src 'none'; "+
				"base-uri 'none'; "+
				"form-action 'self'; "+
				"frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

// websiteBindHost is the listener's host: BIND_ADDRESS, by default 127.0.0.1
// (LEDGER-24) - a public site sits behind a TLS reverse proxy; serving the
// network directly needs BIND_ADDRESS=0.0.0.0.
func websiteBindHost() string {
	if h := os.Getenv("BIND_ADDRESS"); h != "" {
		return h
	}
	return "127.0.0.1"
}

// startMode is how the website runs (stage 3E section 6).
type startMode int

const (
	// startNormal: the node answered its schemes and they passed their known
	// answers; the paying wallet is loaded under them.
	startNormal startMode = iota
	// startRefusing: this liboqs failed the known answer of a scheme the
	// node named. The site stays up for its open routes without the paying
	// wallet; signing, login, registration and identity completion answer
	// the operator text (oqs.KnownAnswerRefusal) until a restart.
	startRefusing
)

// websiteStartMode decides, at start, how the website runs, from the
// schemes its node answered (nodeSig1, nodeSig2: checked and installed by
// SetCurrentEncryptions, empty when it did not answer or was refused). A
// known-answer refusal is startRefusing; a node that did not answer is an
// error - the website exits, as it always did, and its supervisor restarts it
// until the node is up. It never falls back to the schemes stored in a
// wallet file: the website creates and completes its users' wallets under
// these names, and a retired scheme there would give users a permanent
// identity the chain does not run (fix round 3, I-1).
func websiteStartMode(nodeSig1, nodeSig2 string) (startMode, error) {
	if r := oqs.KnownAnswerRefusal(); r != nil {
		fmt.Println("WARNING:", r, "- the website stays up without its paying wallet; signing, login and registration are refused")
		return startRefusing, nil
	}
	if nodeSig1 == "" || nodeSig2 == "" {
		return startNormal, fmt.Errorf("the node did not answer its signature schemes (ENCR) - start the node first")
	}
	return startNormal, nil
}

// refuseNodeWallet (HOSTSUPPLY-12): the website faces the internet, so its
// paying wallet must be neither the node's own (WALL: the wallet that
// produces and stakes) nor the operator, current or recorded, of any
// delegated account (VALS). call sends one signed request to the node; a
// node that does not answer both refuses the start, as a silent ENCR does.
func refuseNodeWallet(w *wallet.Wallet, call func(line []byte) []byte) error {
	// Final review WEB-5: a node that read its wallet directory before this
	// wallet was made verifies the unnamed WALL only once a request naming
	// the wallet's address has made it read the directory again
	// (serverrpc.walletKeysHoldingAddress); the reply does not matter.
	call(append([]byte("ACCT"), w.MainAddress.GetBytes()...))
	var node wallet.PublicWalletView
	if reply := call([]byte("WALL")); json.Unmarshal(reply, &node) != nil {
		return fmt.Errorf("the node did not answer which wallet it runs (WALL: %.80q) - start the node first (restart the node if wallet %d was created after it started)", reply, w.WalletNumber)
	}
	ops, err := keyactions.ParseVALS(call([]byte("VALS")))
	if err != nil {
		return fmt.Errorf("the node did not answer its validators: %v", err)
	}
	const fix = "create a dedicated wallet (go run cmd/generateNewWallet/main.go, another wallet number) and fund it with the faucet budget only"
	if node.MainAddress.ByteValue == w.MainAddress.ByteValue {
		return fmt.Errorf("wallet %d is the node's own wallet: %s", w.WalletNumber, fix)
	}
	me := hex.EncodeToString(w.MainAddress.GetBytes())
	for id, op := range ops {
		if strings.EqualFold(op.Operator, me) || strings.EqualFold(op.PendingOperator, me) {
			return fmt.Errorf("wallet %d is an operator of delegated account %d: %s", w.WalletNumber, id, fix)
		}
	}
	return nil
}

// loadPayingWallet loads the paying wallet under the node's schemes - or,
// in the refusing state, not at all (nil, nil): nothing can be signed then,
// and a load re-encrypts the file and may migrate a legacy one under schemes
// that are not the chain's; a wallet file is never rewritten because of the
// library (fix round 3, I-2).
func loadPayingWallet(mode startMode, walletNum uint8, password, sigName, sigName2 string) (*wallet.Wallet, error) {
	if mode == startRefusing {
		return nil, nil
	}
	return wallet.LoadJSON(walletNum, password, sigName, sigName2)
}
