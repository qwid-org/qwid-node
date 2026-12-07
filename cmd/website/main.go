package main

import (
	"bufio"
	"context"
	"embed"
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
	// names are checked when its answer arrives (SetCurrentEncryptions), the
	// compiled defaults only when no node answers; a known-answer failure
	// leaves the process up, refusing to sign (oqs.KnownAnswerRefusal).
	oqs.RequireLibraryVersion()
	statistics.InitStatsManager()
	go clientrpc.ConnectRPC(ip)
	time.Sleep(time.Second)
	// Stage 2A: the network every signature is bound to comes from the node.
	// Without it the site still comes up, and every signing handler answers
	// why until a later attempt reaches the node.
	if err := clientrpc.EnsureChainTag(); err != nil {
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
	sigName, sigName2, err = nodeWalletSchemes(sigName, sigName2, uint8(walletNum))
	if err != nil {
		fmt.Println("Failed to load node wallet:", err)
		os.Exit(1)
	}

	handlers.SigName = sigName
	handlers.SigName2 = sigName2

	// Load node wallet for signing RPC messages
	nodeWallet, err := wallet.LoadJSON(uint8(walletNum), walletPassword, sigName, sigName2)
	if err != nil {
		fmt.Println("Failed to load node wallet:", err)
		os.Exit(1)
	}
	// A wallet file from before identity addresses moves on this load: say so
	// once, with the address it had and the copy kept of the file.
	if m := nodeWallet.AddressMigration(); m != nil {
		fmt.Println(m.Notice())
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

	// Email verification: the welcome QWD is paid once the address is confirmed.
	if err := handlers.InitEmailVerifications(basePath); err != nil {
		fmt.Println("Failed to initialize email verifications:", err)
		os.Exit(1)
	}
	// The paying wallet must be funded and opened at its (identity) address:
	// a WARNING names what it lacks (final review I4).
	handlers.CheckPayingWallet()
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
	mux.HandleFunc("/api/history", handlers.CorsMiddleware(handlers.AuthMiddleware(handlers.GetHistory)))
	mux.HandleFunc("/api/pending", handlers.CorsMiddleware(handlers.AuthMiddleware(handlers.GetPending)))
	mux.HandleFunc("/api/staking/execute", handlers.CorsMiddleware(handlers.AuthMiddleware(handlers.FinancialRateLimit(handlers.ExecuteStaking))))
	mux.HandleFunc("/api/dex/tokens", handlers.CorsMiddleware(handlers.AuthMiddleware(handlers.GetTokens)))
	mux.HandleFunc("/api/dex/info", handlers.CorsMiddleware(handlers.AuthMiddleware(handlers.DexViewRateLimit(handlers.GetDexInfo))))
	mux.HandleFunc("/api/dex/trade", handlers.CorsMiddleware(handlers.AuthMiddleware(handlers.FinancialRateLimit(handlers.TradeDex))))
	mux.HandleFunc("/api/dex/execute", handlers.CorsMiddleware(handlers.AuthMiddleware(handlers.FinancialRateLimit(handlers.ExecuteDex))))
	mux.HandleFunc("/api/token/create", handlers.CorsMiddleware(handlers.AuthMiddleware(handlers.FinancialRateLimit(handlers.CreateToken))))
	// SALE-8: Buy QWD (config, and KYC vouchers while SALE_VOUCHER_KEY_FILE is set).
	for path, h := range handlers.SaleRoutes() {
		mux.HandleFunc(path, h)
	}

	// Serve static files behind a security-headers middleware (QWID-2026-27).
	staticFS, _ := fs.Sub(staticFiles, "static")
	mux.Handle("/", staticSecurityHeaders(http.FileServer(http.FS(staticFS))))

	fmt.Printf("\n===========================================\n")
	fmt.Printf("  QWID Public Wallet Website\n")
	fmt.Printf("===========================================\n")
	fmt.Printf("  Node IP: %s\n", ipStr.String())
	fmt.Printf("  Node Account: %d\n", handlers.DelegatedAccount)
	fmt.Printf("  Website: http://0.0.0.0:%s\n", port)
	fmt.Printf("  Press Ctrl+C to stop\n")
	fmt.Printf("===========================================\n\n")

	// WH-M6: bind address is configurable. Public deployments should terminate
	// TLS at a reverse proxy and set BIND_ADDRESS=127.0.0.1 so plaintext HTTP is
	// never exposed directly on the network.
	bindHost := os.Getenv("BIND_ADDRESS")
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
func staticSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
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

// nodeWalletSchemes decides, at start, the schemes the website loads its
// paying wallet and its users' wallets under (stage 3E section 6, fix round
// 2). With the node's schemes (nodeSig1, nodeSig2: checked and installed by
// SetCurrentEncryptions) those. Without them - the node silent, or this
// liboqs refused a scheme the node named - the schemes stored in the paying
// wallet's own file: never empty names (the scheme-change branch of the
// wallet load would stop the website), and never a scheme change, so no
// wallet file is rewritten because of the node or the library. With the
// node silent those schemes are checked provisionally; in the refusing state
// the website stays up for its open routes, and every signing handler,
// login and registration answer the operator text (oqs.KnownAnswerRefusal).
func nodeWalletSchemes(nodeSig1, nodeSig2 string, walletNum uint8) (string, string, error) {
	if nodeSig1 != "" && nodeSig2 != "" {
		return nodeSig1, nodeSig2, nil
	}
	s1, s2, err := wallet.StoredSchemesOfWallet(walletNum)
	if err != nil {
		return "", "", err
	}
	if r := oqs.KnownAnswerRefusal(); r != nil {
		fmt.Println("WARNING:", r, "- the website stays up; signing, login and registration are refused")
		return s1, s2, nil
	}
	if err := oqs.CheckProvisionalSchemes(os.Stdout, s1, s2); err != nil {
		fmt.Println("WARNING:", err, "- signing is refused until the node answers")
	}
	return s1, s2, nil
}
