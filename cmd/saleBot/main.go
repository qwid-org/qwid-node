// Command saleBot delivers QWD for purchases made through the QwidSale
// Ethereum contract: it accepts finalized purchases, sends each buyer's QWD
// from the hot sale account (an escrow account, delay 720 blocks) and
// confirms the purchase once the delivery has settled. See
// docs/sale-runbook.md for setup and the manual procedures.
//
//	go run ./cmd/saleBot -eth-rpc URL -contract 0x... -confirmer-key FILE \
//	    -store FILE -start-block N [-node IP] [-wallet N] [-poll 15s] \
//	    [-accept-margin 4h] [-confirmations 6] [-delivery-fee 100000000] [-gas-price 10]
//
// The QWID wallet password is read from the terminal without echo.
//
// Offline store commands (admin.go): saleBot release, park-restored,
// ack-hot-tx and hot-checked, each with -store FILE. saleBot void-status
// -hash H [-node IP] (voidstatus.go) reads a delivery's void from the node.
// saleBot attest (attest.go) is an attester's approval of one delivery in an
// attested deployment.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/ethereum/go-ethereum/rpc"
	"log"
	"math/big"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	ethcommon "github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/qwid-org/qwid-node/cmd/saleBot/engine"
	"github.com/qwid-org/qwid-node/cmd/saleBot/eth"
	"github.com/qwid-org/qwid-node/cmd/saleBot/qwid"
	"github.com/qwid-org/qwid-node/cmd/saleBot/store"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/wallet"
	"golang.org/x/term"
)

func main() {
	if common.AddressLength != 20 {
		fmt.Fprintln(os.Stderr, "saleBot: this sale contract requires 20-byte QWID recipients")
		os.Exit(1)
	}
	if isAdminCommand(os.Args[1:]) {
		if err := runAdmin(os.Args[1:], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "saleBot:", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "attest" {
		if err := runAttest(os.Args[2:], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "saleBot attest:", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "void-status" {
		connect := func(node string) voidReader {
			go clientrpc.ConnectRPC(node)
			return qwid.NewRPCClient(nil)
		}
		if err := runVoidStatus(os.Args[2:], os.Stdout, connect); err != nil {
			fmt.Fprintln(os.Stderr, "saleBot void-status:", err)
			os.Exit(1)
		}
		return
	}
	cfg, err := parseConfig(os.Args[1:], os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "saleBot:", err)
		fmt.Fprintln(os.Stderr, "usage: saleBot -eth-rpc URL -contract 0x... -confirmer-key FILE -store FILE -start-block N [-node IP] [-wallet N] [-poll D] [-accept-margin D] [-confirmations N] [-delivery-fee N] [-gas-price N] [-block-range N]")
		os.Exit(2)
	}
	if err := run(cfg); err != nil {
		log.Printf("saleBot: %v", err)
		os.Exit(1)
	}
}

func run(cfg config) error {
	if cfg.WitnessRPC == "" || cfg.WitnessRPC == cfg.EthRPC {
		return errors.New("an independent -eth-witness-rpc is required")
	}
	spec, err := os.ReadFile(cfg.DeploymentFile)
	if err != nil {
		return fmt.Errorf("campaign deployment: %w", err)
	}
	var deployment eth.Deployment
	if err := json.Unmarshal(spec, &deployment); err != nil {
		return err
	}
	if _, err := deployment.Budget(); err != nil {
		return err
	}
	key, err := loadConfirmerKey(cfg.ConfirmerKey)
	if err != nil {
		return err
	}
	unlock, err := lockStore(cfg.Store)
	if err != nil {
		return err
	}
	defer unlock()
	st, err := store.Open(cfg.Store)
	if err != nil {
		return fmt.Errorf("store %s: %w", cfg.Store, err)
	}
	// The store file holds every record while the bot is stopped.
	defer func() {
		if err := st.Close(); err != nil {
			log.Printf("saleBot: WARNING: store %s: folding its journal failed, the journal keeps every change - start and stop the bot once before editing the store: %v", cfg.Store, err)
		}
	}()

	// Stage 3E section 6: the version gate; the schemes the node's ENCR
	// names are checked in RefreshEncryption (a failure stops the bot).
	oqs.RequireLibraryVersion()
	oqs.StopProcessOnKnownAnswerFailure()
	// QWID side: the node's live schemes first (ENCR needs no wallet), so
	// the wallet loads the keys of the schemes in force.
	go clientrpc.ConnectRPC(cfg.Node)
	q := qwid.NewRPCClient(nil)
	if err := q.RefreshEncryption(); err != nil {
		return fmt.Errorf("QWID node %s: %w", cfg.Node, err)
	}
	// Stage 2A: before anything can be accepted or delivered, the store is
	// bound to the network of this node.
	if err := bindStoreToNode(st, clientrpc.EnsureChainTag); err != nil {
		return fmt.Errorf("QWID node %s: %w", cfg.Node, err)
	}
	fmt.Print("QWID wallet password: ")
	password, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Println()
	if err != nil {
		return fmt.Errorf("reading password: %w", err)
	}
	sigName, sigName2 := common.SigName(), common.SigName2()
	wallet.InitActiveWallet(cfg.Wallet, password, sigName, sigName2) // exits on a wrong password; zeroes password
	w := wallet.GetActiveWallet()
	q.SetWallet(w, sigName, sigName2)
	hot := w.MainAddress

	accBytes, err := q.Account(hot)
	if err != nil {
		return fmt.Errorf("hot account: %w", err)
	}
	keys, err := wallet.ParsePUBA(clientrpc.Call(common.BytesToLenAndBytes(append([]byte("PUBA"), hot.GetBytes()...))))
	if err != nil {
		return fmt.Errorf("hot account keys (PUBA): %w", err)
	}
	if r := hotAccountRefusal(hot, accBytes, keys); r != "" {
		return fmt.Errorf("refusing to start: %s", r)
	}

	// Ethereum side.
	client, err := ethclient.Dial(cfg.EthRPC)
	if err != nil {
		return fmt.Errorf("Ethereum RPC: %w", err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	chainID, err := client.ChainID(ctx)
	if err == nil {
		if head, herr := client.HeaderByNumber(ctx, nil); herr != nil {
			err = herr
		} else {
			err = clockRefusal(time.Now(), head.Time)
		}
	}
	cancel()
	if err != nil {
		return fmt.Errorf("Ethereum chain id and head: %w", err)
	}
	sale, err := eth.NewQwidSale(cfg.Contract, client)
	if err != nil {
		return err
	}
	witness, err := ethclient.Dial(cfg.WitnessRPC)
	if err != nil {
		return err
	}
	defer witness.Close()
	for _, backend := range []*ethclient.Client{client, witness} {
		contract, err := eth.NewQwidSale(cfg.Contract, backend)
		if err != nil {
			return err
		}
		checkCtx, done := context.WithTimeout(context.Background(), time.Minute)
		err = deployment.Check(checkCtx, backend, contract, cfg.Contract)
		done()
		if err != nil {
			return err
		}
	}
	ctx, cancel = context.WithTimeout(context.Background(), time.Minute)
	tag, err := common.ChainTag()
	if err == nil {
		if len(hot.ByteValue) != 20 {
			cancel()
			return errors.New("sale campaign requires a 20-byte QWID delivery account")
		}
		err = eth.CheckCampaign(ctx, client, sale, cfg.Contract, tag, [20]byte(hot.ByteValue[:]))
	}
	if err != nil {
		cancel()
		return fmt.Errorf("sale campaign: %w", err)
	}
	onChain, err := sale.Confirmer(&bind.CallOpts{Context: ctx})
	cancel()
	if err != nil {
		return fmt.Errorf("contract %s confirmer(): %w", cfg.Contract.Hex(), err)
	}
	if r := confirmerRefusal(crypto.PubkeyToAddress(key.PublicKey), onChain); r != "" {
		return fmt.Errorf("refusing to start: %s", r)
	}
	if err := st.PinCampaign(chainID.String() + "/" + cfg.Contract.Hex()); err != nil {
		return err
	}
	auth, err := bind.NewKeyedTransactorWithChainID(key, chainID)
	if err != nil {
		return err
	}
	chain, err := eth.NewContract(client, cfg.Contract, auth)
	if err != nil {
		return err
	}

	build := deliveryBuilder(cfg, q, w, clientrpc.EnsureChainTag)
	ec, err := engineConfig(cfg, deployment, sale, witness, onChain, hot)
	if err != nil {
		return err
	}
	eng := engine.New(ec, st, chain, q, build, engine.LogAlerter{})

	log.Printf("saleBot: hot account %s, contract %s (chain %s), confirmer %s, polling every %v",
		hot.GetHex(), cfg.Contract.Hex(), chainID, crypto.PubkeyToAddress(key.PublicKey).Hex(), cfg.Poll)
	return loop(eng, cfg.Poll, clientrpc.EnsureChainTag)
}

// clockRefusal refuses a host clock more than 60 s behind the Ethereum head
// block's timestamp: a block's time never runs ahead of real time, so the
// clock is wrong - and the bot's clock decides the circuit breaker and the
// deadline alerts (bot review R2-D).
func clockRefusal(now time.Time, head uint64) error {
	if behind := int64(head) - now.Unix(); behind > 60 {
		return fmt.Errorf("refusing to start: the host clock (%s) is %d s behind the Ethereum head block's time (%s) - fix the host clock (NTP)",
			now.UTC().Format(time.RFC3339), behind, time.Unix(int64(head), 0).UTC().Format(time.RFC3339))
	}
	return nil
}

// buildDelivery is qwid.BuildDelivery; TestDeliveryBuilderGasPrice replaces it.
var buildDelivery = qwid.BuildDelivery

// deliveryBuilder is the engine's builder: a delivery signed with w at the
// QWID height and against the hot account as they are when it is built, at
// -gas-price.
func deliveryBuilder(cfg config, q interface {
	Height() (int64, error)
	Account(common.Address) ([]byte, error)
}, w *wallet.Wallet, ensureTag func() error) engine.BuildFunc {
	return func(id uint64, to common.Address, amount int64) ([32]byte, []byte, error) {
		if err := ensureTag(); err != nil {
			return [32]byte{}, nil, err
		}
		h, err := q.Height()
		if err != nil {
			return [32]byte{}, nil, err
		}
		acc, err := q.Account(w.MainAddress)
		if err != nil {
			return [32]byte{}, nil, err
		}
		return buildDelivery(w, id, to, amount, h, acc, cfg.GasPrice)
	}
}

// engineConfig is the engine's configuration over the primary's sale
// binding and the witness: the witness's status reads (witnessReads) and the
// pre-send checks, which read the delivery intent at the primary's finalized
// block (finalizedIntent) and simulate at the witness. run() and
// TestEngineConfigWiring call it, so neither wiring rests on review alone
// (R2-SALE-06 R3). The accept margin is at least the deployment's delivery
// budget: below it the bot would accept purchases CheckDelivery then
// refuses to deliver (TestEngineConfigAcceptMarginFloor).
func engineConfig(cfg config, d eth.Deployment, sale *eth.QwidSale, witness eth.Backend, confirmer ethcommon.Address, hot common.Address) (engine.Config, error) {
	budget, err := d.Budget()
	if err != nil {
		return engine.Config{}, err
	}
	witnessSale, err := eth.NewQwidSale(cfg.Contract, witness)
	if err != nil {
		return engine.Config{}, err
	}
	witnessChain, err := eth.NewContract(witness, cfg.Contract, nil) // reads only
	if err != nil {
		return engine.Config{}, err
	}
	checkOrder := func(rec store.Record, confirm bool) error {
		checkCtx, done := context.WithTimeout(context.Background(), time.Minute)
		defer done()
		intent, err := finalizedIntent(checkCtx, sale, rec)
		if err != nil {
			return err
		}
		if confirm {
			return d.CheckConfirmation(checkCtx, witness, witnessSale, rec.ID, rec.Qwid, rec.QwdAmount, intent, rec.QwidTxHash, cfg.Contract, confirmer)
		}
		return d.CheckDelivery(checkCtx, witness, witnessSale, rec.ID, rec.Qwid, rec.QwdAmount, intent)
	}
	return witnessReads(engine.Config{
		CheckProofClient: func() error {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			return d.Live(ctx, witness)
		},
		CheckDelivery:       func(r store.Record) error { return checkOrder(r, false) },
		CheckConfirmation:   func(r store.Record) error { return checkOrder(r, true) },
		Attested:            d.Mode == eth.ModeAttested,
		HotAddress:          hot,
		AcceptMargin:        max(cfg.AcceptMargin, budget),
		SettleConfirmations: cfg.Confirmations,
		StartBlock:          cfg.StartBlock,
		BlockRange:          cfg.BlockRange,
		DeliveryFee:         cfg.DeliveryFee,
	}, witnessChain), nil
}

// finalizedIntent reads rec's delivery intent at the primary's finalized
// block and checks it against the store's; a failure here is the primary's,
// not the witness's (engine.ErrPrimaryCheck, R2-SALE-06 N7).
func finalizedIntent(ctx context.Context, sale *eth.QwidSale, rec store.Record) ([32]byte, error) {
	intent, err := sale.AcceptIntent(&bind.CallOpts{Context: ctx, BlockNumber: big.NewInt(int64(rpc.FinalizedBlockNumber))}, new(big.Int).SetUint64(rec.ID))
	if err != nil {
		return intent, fmt.Errorf("%w: finalized delivery intent: %v", engine.ErrPrimaryCheck, err)
	}
	if !rec.ReleasedByOperator && rec.AcceptIntent != intent {
		return intent, fmt.Errorf("%w: finalized delivery intent changed", engine.ErrPrimaryCheck)
	}
	return intent, nil
}

// witnessReads gives the engine the witness's purchase status at its
// finalized block and at its head (R2-SALE-06), each read bounded to a minute
// as the other witness reads: a stalled witness must not hold up deliveries.
// engineConfig and TestWitnessReadsWiring call it.
func witnessReads(c engine.Config, w *eth.Contract) engine.Config {
	w.Timeout = time.Minute
	c.WitnessFinalizedStatus = w.FinalizedStatus
	c.WitnessHeadStatus = w.Status
	return c
}

// bindStoreToNode takes the ChainTag of the node's network (fetch sets it in
// the process) and pins the store to it (store.PinChainTag): a store of one
// network never drives deliveries on another.
func bindStoreToNode(st *store.Store, fetch func() error) error {
	if err := fetch(); err != nil {
		return fmt.Errorf("network tag: %w", err)
	}
	tag, err := common.ChainTag()
	if err != nil {
		return err
	}
	if err := st.PinChainTag(tag); err != nil {
		return fmt.Errorf("refusing to start: %w", err)
	}
	log.Printf("saleBot: QWID network (chain tag) %x", tag)
	return nil
}

// loop runs Step every poll until SIGINT/SIGTERM, which is honoured between
// passes, never inside one. A fatal (store) error ends the bot; any other
// error is logged and the pass retried at the next poll. Before each pass
// nodeCheck (clientrpc.EnsureChainTag) confirms the node still serves the
// store's network: a node now on another network ends the bot, one that
// cannot confirm it (unreachable) skips the pass. A pass that met the node on
// another network (the QWID client checks every request) ends it too.
func loop(eng *engine.Engine, poll time.Duration, nodeCheck func() error) error {
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(stop)
	t := time.NewTicker(poll)
	defer t.Stop()
	for {
		if err := nodeCheck(); err != nil {
			if errors.Is(err, clientrpc.ErrNodeOnAnotherNetwork) {
				return fmt.Errorf("fatal, stopping: %w", err)
			}
			log.Printf("saleBot: pass skipped, retrying in %v: %v", poll, err)
			eng.AlertDeadlines() // reads no chain
		} else if err := eng.Step(); err != nil {
			if engine.IsFatal(err) || errors.Is(err, clientrpc.ErrNodeOnAnotherNetwork) {
				return fmt.Errorf("fatal, stopping: %w", err)
			}
			log.Printf("saleBot: pass incomplete, retrying in %v: %v", poll, err)
		}
		select {
		case s := <-stop:
			log.Printf("saleBot: %v, stopped", s)
			return nil
		case <-t.C:
		}
	}
}
