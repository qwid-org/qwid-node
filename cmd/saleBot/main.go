// Command saleBot delivers QWD for purchases made through the QwidSale
// Ethereum contract: it accepts finalized purchases, sends each buyer's QWD
// from the hot sale account (an escrow account, delay 17280 blocks) and
// confirms the purchase once the delivery has settled. See
// docs/sale-runbook.md for setup and the manual procedures.
//
//	go run ./cmd/saleBot -eth-rpc URL -contract 0x... -confirmer-key FILE \
//	    -store FILE -start-block N [-node IP] [-wallet N] [-poll 15s] \
//	    [-accept-margin 4h] [-confirmations 6] [-delivery-fee 100000000]
//
// The QWID wallet password is read from the terminal without echo.
//
// Offline store commands (admin.go): saleBot release, park-restored,
// ack-hot-tx and hot-checked, each with -store FILE.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/qwid-org/qwid-node/cmd/saleBot/engine"
	"github.com/qwid-org/qwid-node/cmd/saleBot/eth"
	"github.com/qwid-org/qwid-node/cmd/saleBot/qwid"
	"github.com/qwid-org/qwid-node/cmd/saleBot/store"
	"github.com/qwid-org/qwid-node/common"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/wallet"
	"golang.org/x/term"
)

func main() {
	if isAdminCommand(os.Args[1:]) {
		if err := runAdmin(os.Args[1:], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "saleBot:", err)
			os.Exit(1)
		}
		return
	}
	cfg, err := parseConfig(os.Args[1:], os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "saleBot:", err)
		fmt.Fprintln(os.Stderr, "usage: saleBot -eth-rpc URL -contract 0x... -confirmer-key FILE -store FILE -start-block N [-node IP] [-wallet N] [-poll D] [-accept-margin D] [-confirmations N] [-delivery-fee N] [-block-range N]")
		os.Exit(2)
	}
	if err := run(cfg); err != nil {
		log.Printf("saleBot: %v", err)
		os.Exit(1)
	}
}

func run(cfg config) error {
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

	// QWID side: the node's live schemes first (ENCR needs no wallet), so
	// the wallet loads the keys of the schemes in force.
	go clientrpc.ConnectRPC(cfg.Node)
	q := qwid.NewRPCClient(nil)
	if err := q.RefreshEncryption(); err != nil {
		return fmt.Errorf("QWID node %s: %w", cfg.Node, err)
	}
	fmt.Print("QWID wallet password: ")
	password, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Println()
	if err != nil {
		return fmt.Errorf("reading password: %w", err)
	}
	sigName, sigName2 := common.SigName(), common.SigName2()
	wallet.InitActiveWallet(cfg.Wallet, string(password), sigName, sigName2) // exits on a wrong password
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
	cancel()
	if err != nil {
		return fmt.Errorf("Ethereum chain id: %w", err)
	}
	sale, err := eth.NewQwidSale(cfg.Contract, client)
	if err != nil {
		return err
	}
	ctx, cancel = context.WithTimeout(context.Background(), time.Minute)
	onChain, err := sale.Confirmer(&bind.CallOpts{Context: ctx})
	cancel()
	if err != nil {
		return fmt.Errorf("contract %s confirmer(): %w", cfg.Contract.Hex(), err)
	}
	if r := confirmerRefusal(crypto.PubkeyToAddress(key.PublicKey), onChain); r != "" {
		return fmt.Errorf("refusing to start: %s", r)
	}
	auth, err := bind.NewKeyedTransactorWithChainID(key, chainID)
	if err != nil {
		return err
	}
	chain, err := eth.NewContract(client, cfg.Contract, auth)
	if err != nil {
		return err
	}

	// A delivery is signed with the wallet, at the QWID height and against
	// the hot account as they are when it is built.
	build := func(to common.Address, amount int64) ([32]byte, []byte, error) {
		h, err := q.Height()
		if err != nil {
			return [32]byte{}, nil, err
		}
		acc, err := q.Account(hot)
		if err != nil {
			return [32]byte{}, nil, err
		}
		return qwid.BuildDelivery(w, to, amount, h, acc)
	}
	eng := engine.New(engine.Config{
		HotAddress:          hot,
		AcceptMargin:        cfg.AcceptMargin,
		SettleConfirmations: cfg.Confirmations,
		StartBlock:          cfg.StartBlock,
		BlockRange:          cfg.BlockRange,
		DeliveryFee:         cfg.DeliveryFee,
	}, st, chain, q, build, engine.LogAlerter{})

	log.Printf("saleBot: hot account %s, contract %s (chain %s), confirmer %s, polling every %v",
		hot.GetHex(), cfg.Contract.Hex(), chainID, crypto.PubkeyToAddress(key.PublicKey).Hex(), cfg.Poll)
	return loop(eng, cfg.Poll)
}

// loop runs Step every poll until SIGINT/SIGTERM, which is honoured between
// passes, never inside one. A fatal (store) error ends the bot; any other
// error is logged and the pass retried at the next poll.
func loop(eng *engine.Engine, poll time.Duration) error {
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(stop)
	t := time.NewTicker(poll)
	defer t.Stop()
	for {
		if err := eng.Step(); err != nil {
			if engine.IsFatal(err) {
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
