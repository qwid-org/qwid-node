package main

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum"
	ethcommon "github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/rpc"
	"github.com/qwid-org/qwid-node/cmd/saleBot/engine"
	"github.com/qwid-org/qwid-node/cmd/saleBot/eth"
	"github.com/qwid-org/qwid-node/cmd/saleBot/store"
	"github.com/qwid-org/qwid-node/common"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
)

// saleBackend answers QwidSale's purchases() and acceptIntent() reads, by
// block: no network. The embedded Backend is nil; nothing else is called.
type saleBackend struct {
	eth.Backend
	finalized        int64
	headStatus       uint8 // purchases(id).status at the latest block
	finalizedStatus  uint8 // and at the finalized block
	intent           [32]byte
	intentErr        error
	intentBlock      *big.Int
	finalizedHeaders int
}

func (b *saleBackend) HeaderByNumber(_ context.Context, n *big.Int) (*types.Header, error) {
	if n == nil || n.Int64() != int64(rpc.FinalizedBlockNumber) {
		return nil, fmt.Errorf("unexpected header request %v", n)
	}
	b.finalizedHeaders++
	return &types.Header{Number: big.NewInt(b.finalized)}, nil
}

func (b *saleBackend) CallContract(_ context.Context, call ethereum.CallMsg, block *big.Int) ([]byte, error) {
	parsed, err := eth.QwidSaleMetaData.GetAbi()
	if err != nil {
		return nil, err
	}
	m, err := parsed.MethodById(call.Data)
	if err != nil {
		return nil, err
	}
	switch m.Name {
	case "purchases":
		st := b.headStatus
		if block != nil {
			if block.Int64() != b.finalized {
				return nil, fmt.Errorf("purchases() at block %v", block)
			}
			st = b.finalizedStatus
		}
		return m.Outputs.Pack(eth.QwidSalePurchase{AmountPaid: big.NewInt(1), Status: st})
	case "acceptIntent":
		b.intentBlock = block
		if b.intentErr != nil {
			return nil, b.intentErr
		}
		return m.Outputs.Pack(b.intent)
	}
	return nil, fmt.Errorf("unexpected call %s", m.Name)
}

var saleAt = [20]byte{0x5a}

// R2-SALE-06 N6 (G6): main gives the engine the witness's status at its head
// and at its finalized block, each read bounded to a minute.
func TestWitnessReadsWiring(t *testing.T) {
	b := &saleBackend{finalized: 7, headStatus: eth.StatusConfirmed, finalizedStatus: eth.StatusAccepted}
	w, err := eth.NewContract(b, saleAt, nil)
	if err != nil {
		t.Fatal(err)
	}
	c := witnessReads(engine.Config{}, w)
	if w.Timeout != time.Minute {
		t.Errorf("witness read timeout %v, want a minute", w.Timeout)
	}
	if c.WitnessHeadStatus == nil || c.WitnessFinalizedStatus == nil {
		t.Fatal("witness status reads not wired")
	}
	head, err := c.WitnessHeadStatus(1)
	if err != nil || head != eth.StatusConfirmed {
		t.Errorf("head status %d %v, want the latest block's %d", head, err, eth.StatusConfirmed)
	}
	fin, err := c.WitnessFinalizedStatus(1)
	if err != nil || fin != eth.StatusAccepted || b.finalizedHeaders != 1 {
		t.Errorf("finalized status %d %v (finalized header reads %d), want the finalized block's %d", fin, err, b.finalizedHeaders, eth.StatusAccepted)
	}
}

// R2-SALE-06 N7: the delivery intent is read at the primary's finalized
// block; a failed read or a changed intent is the primary's failure
// (engine.ErrPrimaryCheck), never the witness's.
func TestFinalizedIntentIsThePrimarys(t *testing.T) {
	b := &saleBackend{intent: [32]byte{1}}
	sale, err := eth.NewQwidSale(saleAt, b)
	if err != nil {
		t.Fatal(err)
	}
	rec := store.Record{ID: 1, AcceptIntent: [32]byte{1}}
	got, err := finalizedIntent(context.Background(), sale, rec)
	if err != nil || got != rec.AcceptIntent || b.intentBlock == nil || b.intentBlock.Int64() != int64(rpc.FinalizedBlockNumber) {
		t.Fatalf("intent %x %v at block %v", got, err, b.intentBlock)
	}
	b.intent = [32]byte{2}
	if _, err := finalizedIntent(context.Background(), sale, rec); !errors.Is(err, engine.ErrPrimaryCheck) || !strings.Contains(err.Error(), "changed") {
		t.Errorf("changed intent: %v", err)
	}
	rec.ReleasedByOperator = true
	if _, err := finalizedIntent(context.Background(), sale, rec); err != nil {
		t.Errorf("released by the operator: %v", err)
	}
	b.intentErr = errors.New("context deadline exceeded")
	if _, err := finalizedIntent(context.Background(), sale, rec); !errors.Is(err, engine.ErrPrimaryCheck) {
		t.Errorf("failed read: %v", err)
	}
}

type alertLog []string

func (a *alertLog) Alert(msg string) { *a = append(*a, msg) }

// R2-SALE-06 N6 (G6): a pass skipped because the node cannot confirm its
// network still raises the deadline alerts (they read neither chain).
func TestSkippedPassAlertsDeadlines(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "sale.json"))
	if err != nil {
		t.Fatal(err)
	}
	const created = 1_000_000
	r := store.Record{ID: 1, QwdAmount: 1, CreatedAt: created}
	for _, s := range []store.State{store.StateSeen, store.StateAcceptSent, store.StateAccepted, store.StateSigned, store.StateSettled} {
		r.State = s
		if s == store.StateSigned {
			r.QwidTxHash, r.QwidTxBytes = [32]byte{9}, []byte("tx")
		}
		if err := st.Put(r); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Unix(created+int64(engine.ConfirmDeadline/time.Second)-1800, 0)
	var alerts alertLog
	eng := engine.New(engine.Config{Clock: func() time.Time { return now }}, st, nil, nil, nil, &alerts)
	checks := 0
	err = loop(eng, time.Millisecond, func() error {
		checks++
		if checks == 1 {
			return errors.New("network tag not known yet: node unreachable")
		}
		return fmt.Errorf("%w (test)", clientrpc.ErrNodeOnAnotherNetwork)
	})
	if !errors.Is(err, clientrpc.ErrNodeOnAnotherNetwork) || len(alerts) != 1 || !strings.Contains(alerts[0], "the buyer can refund in 30 minutes") {
		t.Fatalf("loop %v, alerts %q", err, alerts)
	}
}

// R2-SALE-06 R3: run() builds the engine's configuration through
// engineConfig, which wires the witness's status reads to the witness and
// reads the delivery intent at the primary's finalized block, a failure there
// being the primary's (engine.ErrPrimaryCheck).
// attestedDeployment is a deployment Budget accepts, with a 20,000 s budget.
var attestedDeployment = eth.Deployment{Mode: eth.ModeAttested, Attesters: []ethcommon.Address{{1}, {2}, {3}}, DeliveryAccount: ethcommon.Address{4}, ChainTag: ethcommon.Hash{5}, DeliveryBudgetSeconds: 20000}

// G9 (bot review): the accept margin is at least the delivery budget, and
// the engine knows an attested campaign.
func TestEngineConfigAcceptMarginFloor(t *testing.T) {
	sale, err := eth.NewQwidSale(saleAt, &saleBackend{})
	if err != nil {
		t.Fatal(err)
	}
	for margin, want := range map[time.Duration]time.Duration{time.Hour: 20000 * time.Second, 8 * time.Hour: 8 * time.Hour} {
		c, err := engineConfig(config{Contract: saleAt, AcceptMargin: margin}, attestedDeployment, sale, &saleBackend{}, [20]byte{0xc0}, common.Address{})
		if err != nil {
			t.Fatal(err)
		}
		if c.AcceptMargin != want || !c.Attested {
			t.Errorf("-accept-margin %v: engine margin %v (want %v), attested %v", margin, c.AcceptMargin, want, c.Attested)
		}
	}
	if _, err := engineConfig(config{Contract: saleAt}, eth.Deployment{}, sale, &saleBackend{}, [20]byte{0xc0}, common.Address{}); err == nil {
		t.Error("a deployment without a valid budget accepted")
	}
}

func TestEngineConfigWiring(t *testing.T) {
	primary := &saleBackend{intentErr: errors.New("context deadline exceeded")}
	witness := &saleBackend{finalized: 7, headStatus: eth.StatusConfirmed, finalizedStatus: eth.StatusAccepted}
	sale, err := eth.NewQwidSale(saleAt, primary)
	if err != nil {
		t.Fatal(err)
	}
	c, err := engineConfig(config{Contract: saleAt}, attestedDeployment, sale, witness, [20]byte{0xc0}, common.Address{})
	if err != nil {
		t.Fatal(err)
	}
	if c.WitnessHeadStatus == nil || c.WitnessFinalizedStatus == nil {
		t.Fatal("witness status reads not wired")
	}
	if head, err := c.WitnessHeadStatus(1); err != nil || head != eth.StatusConfirmed {
		t.Errorf("head status %d %v", head, err)
	}
	if fin, err := c.WitnessFinalizedStatus(1); err != nil || fin != eth.StatusAccepted || witness.finalizedHeaders != 1 {
		t.Errorf("finalized status %d %v (witness finalized header reads %d)", fin, err, witness.finalizedHeaders)
	}
	for name, check := range map[string]func(store.Record) error{"CheckConfirmation": c.CheckConfirmation, "CheckDelivery": c.CheckDelivery} {
		primary.intentBlock = nil
		if err := check(store.Record{ID: 1}); !errors.Is(err, engine.ErrPrimaryCheck) {
			t.Errorf("%s with the primary's intent read failing: %v", name, err)
		}
		if primary.intentBlock == nil || primary.intentBlock.Int64() != int64(rpc.FinalizedBlockNumber) {
			t.Errorf("%s: intent read at the primary's block %v", name, primary.intentBlock)
		}
	}
}
