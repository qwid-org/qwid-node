// Command api is the public QWID API: an indexer that follows one node over
// its loopback RPC into a SQLite index, and the /v1 HTTP interface on both
// (docs/api-v1.md, docs/api-runbook.md). It holds no key and signs nothing.
package main

import (
	"bufio"
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/qwid-org/qwid-node/cmd/api/httpapi"
	"github.com/qwid-org/qwid-node/cmd/api/index"
	"github.com/qwid-org/qwid-node/cmd/api/node"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/genesis"
	"github.com/qwid-org/qwid-node/logger"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
)

// deps are the parts of start-up a test replaces.
type deps struct {
	// connect reaches the node at ip and returns once its chain tag is
	// known.
	connect func(ip string) (node.Node, error)
	// genesis reads the network tag, ID and optional HTTP metadata.
	genesis func(path string) ([32]byte, *httpapi.GenesisInfo, error)
	// ready is called with the listener's address once the API serves.
	ready func(addr string)
}

const connectWait = 30 * time.Second

func connectNode(ip string) (node.Node, error) {
	go clientrpc.ConnectRPC(ip)
	var err error
	for deadline := time.Now().Add(connectWait); ; time.Sleep(time.Second) {
		if err = clientrpc.EnsureChainTag(); err == nil {
			return node.NewRPC(), nil
		}
		if errors.Is(err, clientrpc.ErrNodeOnAnotherNetwork) || errors.Is(err, clientrpc.ErrChainIDUnavailable) {
			return nil, err
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("the node at %s did not answer its chain tag: %v", ip, err)
		}
	}
}

func readGenesis(path string) ([32]byte, *httpapi.GenesisInfo, error) {
	g, tag, err := genesis.ReadNetworkConfig(path)
	if err != nil {
		return tag, nil, err
	}
	return tag, &httpapi.GenesisInfo{ChainID: g.ChainID, BlockInterval: g.BlockTimeInterval, MaxGasPrice: g.MaxGasPrice, MinStake: g.MinStakingUser, MaxSupply: g.MaxTotalSupply}, nil
}

// readAPIKeys reads "<sha256 hex of the key> <consumer name>" lines; empty
// lines and lines starting with # are skipped.
func readAPIKeys(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	keys := map[string]string{}
	sc := bufio.NewScanner(f)
	for line := 1; sc.Scan(); line++ {
		text := strings.TrimSpace(sc.Text())
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		fields := strings.Fields(text)
		sum, err := hex.DecodeString(fields[0])
		if len(fields) != 2 || err != nil || len(sum) != 32 {
			return nil, fmt.Errorf("API keys file %s, line %d: want \"<64 hex characters: the SHA-256 of the key> <name>\"", path, line)
		}
		keys[strings.ToLower(fields[0])] = fields[1]
	}
	return keys, sc.Err()
}

// maxNonCirculating bounds the node calls one supply figure costs (two per
// account).
const maxNonCirculating = 100

// readNonCirculating reads "<address> <label>" lines, the project's accounts
// the circulating supply leaves out. Empty lines and # lines are skipped. A
// line it cannot use stops the start: a figure without that account would be
// wrong, and published.
func readNonCirculating(path string) ([]httpapi.NonCirculating, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var list []httpapi.NonCirculating
	seen := map[[20]byte]bool{}
	sc := bufio.NewScanner(f)
	for line := 1; sc.Scan(); line++ {
		text := strings.TrimSpace(sc.Text())
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		fields := strings.Fields(text)
		a, err := common.ParseAddressInput(fields[0])
		if err != nil {
			return nil, fmt.Errorf("non-circulating file %s, line %d: %v", path, line, err)
		}
		label := strings.Join(fields[1:], " ")
		if label == "" || len(label) > 80 {
			return nil, fmt.Errorf("non-circulating file %s, line %d: want \"<address> <label>\", the label at most 80 bytes", path, line)
		}
		if seen[a] {
			return nil, fmt.Errorf("non-circulating file %s, line %d: the address is listed twice", path, line)
		}
		seen[a] = true
		list = append(list, httpapi.NonCirculating{Address: a, Label: label})
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(list) == 0 || len(list) > maxNonCirculating {
		return nil, fmt.Errorf("non-circulating file %s names %d accounts, want 1 to %d", path, len(list), maxNonCirculating)
	}
	return list, nil
}

// publicCallWait is how long a public request waits for one of the node
// call slots before it is answered 503.
const publicCallWait = 5 * time.Second

func defaultDB() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "index.db"
	}
	return filepath.Join(home, ".qwid", "api", "index.db")
}

// run starts the service and serves until ctx ends. An error is a start-up
// refusal or a listener failure.
func run(ctx context.Context, args []string, d deps) error {
	fs := flag.NewFlagSet("api", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	nodeIP := fs.String("node", "127.0.0.1", "IP of the node whose RPC this service reads")
	listen := fs.String("listen", "127.0.0.1:8091", "address the HTTP API listens on")
	dbPath := fs.String("db", defaultDB(), "the index file")
	genesisPath := fs.String("genesis", "", "pin the network tag and ID from genesis.json (required with a tag-only RPC node)")
	keysPath := fs.String("api-keys", "", "file of API keys: \"<sha256 hex> <name>\" per line")
	nonCirculating := fs.String("non-circulating", "", "file of the project's accounts: \"<address> <label>\" per line; without it no circulating supply is served")
	contractReads := fs.Bool("contract-reads", true, "serve /v1/contracts: run contracts for a caller without a transaction (-contract-reads=false: 404)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	cfg := httpapi.Config{TrustProxy: os.Getenv("TRUST_PROXY") == "true", NoContractReads: !*contractReads}
	for _, o := range strings.Split(os.Getenv("CORS_ALLOWED_ORIGINS"), ",") {
		if o = strings.TrimSpace(o); o != "" {
			cfg.CORSOrigins = append(cfg.CORSOrigins, o)
		}
	}
	if *keysPath != "" {
		keys, err := readAPIKeys(*keysPath)
		if err != nil {
			return err
		}
		cfg.APIKeyHashes = keys
	}
	if *nonCirculating != "" {
		list, err := readNonCirculating(*nonCirculating)
		if err != nil {
			return err
		}
		cfg.NonCirculating = list
	}
	if h := os.Getenv("BIND_ADDRESS"); h != "" {
		_, port, err := net.SplitHostPort(*listen)
		if err != nil {
			return fmt.Errorf("-listen %s: %v", *listen, err)
		}
		*listen = net.JoinHostPort(h, port)
	}

	// 1. Pin the optional file before contacting the node. Older RPC
	// servers can confirm its tag but cannot supply the numeric ID.
	var fileTag [32]byte
	if *genesisPath != "" {
		var err error
		fileTag, cfg.Genesis, err = d.genesis(*genesisPath)
		if err != nil {
			return fmt.Errorf("genesis file %s: %v", *genesisPath, err)
		}
		if err := clientrpc.PinGenesis(fileTag, cfg.Genesis.ChainID); err != nil {
			return fmt.Errorf("genesis file %s: %w", *genesisPath, err)
		}
	}

	// 2. Confirm the network before serving or touching the index.
	n, err := d.connect(*nodeIP)
	if err != nil {
		return err
	}
	tag, err := n.ChainTag()
	if err != nil {
		return fmt.Errorf("the node did not answer its chain tag: %v", err)
	}
	if cfg.Genesis != nil && fileTag != tag {
		return fmt.Errorf("genesis file %s is of chain tag %x, the node answers %x", *genesisPath, fileTag, tag)
	}
	// 3. The signature schemes in force: blocks and transactions decode
	// under them.
	if _, _, err := n.Schemes(); err != nil {
		return fmt.Errorf("the node did not answer its signature schemes: %v", err)
	}
	// 4. The index, bound to this network.
	if err := os.MkdirAll(filepath.Dir(*dbPath), 0o700); err != nil {
		return err
	}
	store, err := index.OpenSQLite(*dbPath)
	if errors.Is(err, index.ErrLocked) {
		return fmt.Errorf("another cmd/api holds %s", *dbPath)
	}
	if err != nil {
		return fmt.Errorf("index %s: %v", *dbPath, err)
	}
	defer store.Close()
	if err := store.Pin(tag); err != nil {
		if errors.Is(err, index.ErrOtherChain) {
			held, _, _, _ := store.Meta()
			return fmt.Errorf("index %s belongs to chain tag %x, the node answers %x: start with a new -db file", *dbPath, held, tag)
		}
		return fmt.Errorf("index %s: %v", *dbPath, err)
	}

	// 5. Follow and serve.
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		return err
	}
	work, stop := context.WithCancel(ctx)
	ix := index.NewIndexer(n, store, index.NewCrediter(n, store))
	indexerDone := make(chan struct{})
	go func() { ix.Run(work); close(indexerDone) }()
	go refreshSchemes(work, n, cfg.Genesis)

	srv := &http.Server{
		// The routes read the node through fewer calls at once than the
		// RPC connection carries; the indexer above keeps the rest (S9).
		Handler:           httpapi.New(node.Throttled(n, node.PublicCallSlots, publicCallWait), store, ix, cfg),
		ReadTimeout:       15 * time.Second,
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	logger.GetLogger().Printf("api: serving /v1 on %s, node %s, index %s, chain tag %x", ln.Addr(), *nodeIP, *dbPath, tag[:8])
	if d.ready != nil {
		d.ready(ln.Addr().String())
	}

	select {
	case err = <-served:
	case <-ctx.Done():
		shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		srv.Shutdown(shut)
		cancel()
		err = nil
	}
	// The indexer finishes its block before the store closes.
	stop()
	<-indexerDone
	return err
}

// refreshSchemes re-reads the schemes in force once a block interval: a
// chain vote can replace one, and later blocks decode under the new one.
func refreshSchemes(ctx context.Context, n node.Node, g *httpapi.GenesisInfo) {
	every := 10 * time.Second
	if g != nil && g.BlockInterval > 0 {
		every = time.Duration(g.BlockInterval) * time.Second
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			n.Schemes()
		}
	}
}

func main() {
	oqs.RequireLibraryVersion()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, os.Args[1:], deps{connect: connectNode, genesis: readGenesis}); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(os.Stderr, "usage: api [-node 127.0.0.1] [-listen 127.0.0.1:8091] [-db ~/.qwid/api/index.db] [-genesis <file>] [-api-keys <file>] [-non-circulating <file>] [-contract-reads=false]")
			os.Exit(2)
		}
		fmt.Fprintln(os.Stderr, "FATAL:", err)
		os.Exit(1)
	}
}
