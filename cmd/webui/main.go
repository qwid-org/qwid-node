package main

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/qwid-org/qwid-node/cmd/webui/handlers"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/tcpip"
)

//go:embed static/*
var staticFiles embed.FS

func main() {
	var ip string
	port := "8080"

	if len(os.Args) > 1 {
		ip = os.Args[1]
	} else {
		ip = "127.0.0.1"
	}
	if len(os.Args) > 2 {
		port = os.Args[2]
	}

	// Set up signal handler early so Ctrl+C always works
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
	// Without it the UI still comes up, and every signing handler answers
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
		var err error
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
	if sigName == "" && oqs.KnownAnswerRefusal() == nil {
		// No node answered: this process works with the compiled defaults.
		if err := oqs.CheckProvisionalSchemes(os.Stdout, oqs.DefaultSchemes()...); err != nil {
			fmt.Println("WARNING:", err, "- signing is refused")
		}
	}

	// No wallet is published until LoadWallet/CreateWallet start a session
	// (AUD-H4): the open read routes need none.
	handlers.NodeIP = ipStr.String()
	handlers.DelegatedAccount = int(common.NumericalDelegatedAccountAddress(common.GetDelegatedAccount()))

	// Setup routes
	mux := http.NewServeMux()

	// API routes. WH-C3: wallet/load and wallet/create are open (they establish
	// the session); public read-only endpoints stay open; everything that spends
	// funds, mutates state, or reveals wallet data is wrapped in RequireAuth.
	auth := handlers.RequireAuth
	mux.HandleFunc("/api/stats", corsMiddleware(handlers.GetStats))
	mux.HandleFunc("/api/wallet/load", corsMiddleware(handlers.LoadWallet))
	mux.HandleFunc("/api/wallet/create", corsMiddleware(handlers.CreateWallet))
	mux.HandleFunc("/api/logout", corsMiddleware(handlers.Logout))
	mux.HandleFunc("/api/wallet/info", corsMiddleware(auth(handlers.GetWalletInfo)))
	mux.HandleFunc("/api/wallet/change-password", corsMiddleware(auth(handlers.ChangePassword)))
	mux.HandleFunc("/api/wallet/mnemonic", corsMiddleware(auth(handlers.GetMnemonic)))
	mux.HandleFunc("/api/account", corsMiddleware(auth(handlers.GetAccount)))
	mux.HandleFunc("/api/sale/sign-recipient", corsMiddleware(auth(handlers.SignSaleRecipient)))
	mux.HandleFunc("/api/send", corsMiddleware(auth(handlers.SendTransaction)))
	mux.HandleFunc("/api/registration-recipient", corsMiddleware(auth(handlers.RegistrationRecipient)))
	mux.HandleFunc("/api/register-key", corsMiddleware(auth(handlers.RegisterKey)))
	mux.HandleFunc("/api/set-recovery-commitment", corsMiddleware(auth(handlers.SetRecoveryCommitment)))
	mux.HandleFunc("/api/recovery/status", corsMiddleware(auth(handlers.RecoveryStatus)))
	mux.HandleFunc("/api/recovery/bind", corsMiddleware(auth(handlers.RecoveryBind)))
	mux.HandleFunc("/api/recovery/reveal", corsMiddleware(auth(handlers.RecoveryReveal)))
	mux.HandleFunc("/api/cancel", corsMiddleware(auth(handlers.CancelTransaction)))
	mux.HandleFunc("/api/staking/stake", corsMiddleware(auth(handlers.Stake)))
	mux.HandleFunc("/api/staking/unstake", corsMiddleware(auth(handlers.Unstake)))
	mux.HandleFunc("/api/staking/claim", corsMiddleware(auth(handlers.ClaimRewards)))
	mux.HandleFunc("/api/staking/execute", corsMiddleware(auth(handlers.ExecuteStaking)))
	mux.HandleFunc("/api/history", corsMiddleware(auth(handlers.GetHistory)))
	mux.HandleFunc("/api/pending", corsMiddleware(auth(handlers.GetPendingTransactions)))
	mux.HandleFunc("/api/details", corsMiddleware(auth(handlers.GetDetails)))
	mux.HandleFunc("/api/dex/tokens", corsMiddleware(handlers.GetTokens))
	mux.HandleFunc("/api/dex/pools", corsMiddleware(handlers.GetPools))
	mux.HandleFunc("/api/dex/trade", corsMiddleware(auth(handlers.TradeDex)))
	mux.HandleFunc("/api/dex/info", corsMiddleware(handlers.GetDexInfo))
	mux.HandleFunc("/api/dex/execute", corsMiddleware(auth(handlers.ExecuteDex)))
	mux.HandleFunc("/api/vote", corsMiddleware(auth(handlers.Vote)))
	mux.HandleFunc("/api/encryption-status", corsMiddleware(handlers.GetEncryptionStatus))
	mux.HandleFunc("/api/pubkey-info", corsMiddleware(auth(handlers.GetPubKeyInfo)))
	mux.HandleFunc("/api/escrow/modify", corsMiddleware(auth(handlers.ModifyEscrow)))
	mux.HandleFunc("/api/escrow/cancel-pending", corsMiddleware(auth(handlers.CancelPendingPolicy)))
	mux.HandleFunc("/api/smartcontract/call", corsMiddleware(auth(handlers.CallSmartContract)))
	mux.HandleFunc("/api/smartcontract/compile", corsMiddleware(auth(handlers.CompileSmartContract)))
	mux.HandleFunc("/api/smartcontract/selector", corsMiddleware(handlers.GetFunctionSelector))
	mux.HandleFunc("/api/logs", corsMiddleware(auth(handlers.GetLogs)))
	mux.HandleFunc("/api/logs/files", corsMiddleware(auth(handlers.GetLogFiles)))
	mux.HandleFunc("/api/peers", corsMiddleware(auth(handlers.GetPeers)))

	// Serve static files
	staticFS, _ := fs.Sub(staticFiles, "static")
	files := http.FileServer(http.FS(staticFS))
	mux.HandleFunc("/sale-sign.html", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; connect-src 'self'; style-src 'self'; font-src 'self'; img-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Cache-Control", "no-store")
		files.ServeHTTP(w, r)
	})
	mux.Handle("/", staticSecurityHeaders(files))

	fmt.Printf("\n===========================================\n")
	fmt.Printf("  QWID Wallet Web UI\n")
	fmt.Printf("===========================================\n")
	fmt.Printf("  Node IP: %s\n", ipStr.String())
	fmt.Printf("  Node Account: %d\n", handlers.DelegatedAccount)
	fmt.Printf("  Web UI: http://127.0.0.1:%s\n", port)
	fmt.Printf("  Press Ctrl+C to stop\n")
	fmt.Printf("===========================================\n\n")

	server := &http.Server{
		Addr:    "127.0.0.1:" + port,
		Handler: mux,
		// WH-M5: bound connection lifetimes to mitigate Slowloris-style attacks.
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

// maxRequestBodyBytes bounds request bodies (WH-H9). 2 MiB covers JSON and the
// 512 KB contract-compile payload.
const maxRequestBodyBytes = 2 << 20

// sameOrigin is the web UI's one origin rule (WEB-07): the request names
// this UI by a loopback name (127.0.0.1, ::1 or localhost - a DNS-rebound
// name is another Host), and its Origin - or, without one, its Referer's
// origin - is exactly "http://" + r.Host, port included, so a page another
// local program serves on another port does not pass. GET, HEAD and OPTIONS
// may carry neither header; every other method needs one.
func sameOrigin(r *http.Request) bool {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if host != "127.0.0.1" && host != "::1" && host != "localhost" {
		return false
	}
	own := "http://" + r.Host
	if o := r.Header.Get("Origin"); o != "" {
		return o == own
	}
	if ref := r.Header.Get("Referer"); ref != "" {
		u, err := url.Parse(ref)
		return err == nil && u.Scheme+"://"+u.Host == own
	}
	return r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions
}

// corsMiddleware refuses every request sameOrigin refuses (QWID-2026-28,
// WEB-07) and sets no Access-Control-Allow-Origin: the UI's own page needs
// none, and no other origin is served.
func corsMiddleware(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !sameOrigin(r) {
			jsonError(w, "cross-site requests to the wallet UI are refused", http.StatusForbidden)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes) // WH-H9
		// WH-H5: basic hardening headers.
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Type", "application/json")

		if r.Method == "OPTIONS" {
			w.WriteHeader(http.StatusOK)
			return
		}
		next(w, r)
	}
}

// staticSecurityHeaders (LEDGER-11): the page may load only from this UI and
// be framed by nobody. 'unsafe-inline' stays for the page's inline script,
// style and on* handlers. Referrer-Policy same-origin, not no-referrer: under
// no-referrer a browser sends "Origin: null" on the page's own POSTs, which
// sameOrigin refuses.
func staticSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self' 'unsafe-inline'; frame-ancestors 'none'")
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

func jsonResponse(w http.ResponseWriter, data interface{}) {
	json.NewEncoder(w).Encode(data)
}

func jsonError(w http.ResponseWriter, message string, code int) {
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": message})
}
