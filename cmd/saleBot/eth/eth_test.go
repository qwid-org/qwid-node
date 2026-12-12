package eth

import (
	"context"
	"math/big"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	ethcommon "github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient/simulated"
)

// adjustTime moves the simulated chain's clock by d. go-ethereum's
// SimulatedBeacon refuses while its pool still lists a transaction, and the
// pool drops a mined one asynchronously after Commit: retry that one refusal
// for up to 5 s, fail at once on any other error.
func adjustTime(t *testing.T, b *simulated.Backend, d time.Duration) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		err := b.AdjustTime(d)
		if err == nil {
			return
		}
		if err.Error() != "could not adjust time on non-empty block" || time.Now().After(deadline) {
			t.Fatal(err)
		}
	}
}

// minedClient mines a block after every transaction, so WaitMined returns.
type minedClient struct {
	simulated.Client
	b *simulated.Backend
}

func (m minedClient) SendTransaction(ctx context.Context, tx *types.Transaction) error {
	if err := m.Client.SendTransaction(ctx, tx); err != nil {
		return err
	}
	m.b.Commit()
	return nil
}

func TestContractAgainstSimulatedChain(t *testing.T) {
	ownerKey, _ := crypto.GenerateKey()
	buyerKey, _ := crypto.GenerateKey()
	owner := crypto.PubkeyToAddress(ownerKey.PublicKey)
	buyer := crypto.PubkeyToAddress(buyerKey.PublicKey)
	treasury := ethcommon.HexToAddress("0x00000000000000000000000000000000000000Ae")
	eth100 := new(big.Int).Mul(big.NewInt(100), big.NewInt(1e18))
	// Stub decimals() = 6 for the token unused by this ETH-only test.
	usdc := ethcommon.HexToAddress("0x1001")
	b := simulated.NewBackend(types.GenesisAlloc{usdc: {Code: ethcommon.FromHex("0x600660005260206000f3")}, owner: {Balance: eth100}, buyer: {Balance: eth100}})
	defer b.Close()
	client := minedClient{Client: b.Client(), b: b}
	chainID := big.NewInt(1337)
	ownerAuth, _ := bind.NewKeyedTransactorWithChainID(ownerKey, chainID)
	buyerAuth, _ := bind.NewKeyedTransactorWithChainID(buyerKey, chainID)
	// Setup transactions get a fixed limit: the simulated backend underestimates
	// contract creation.
	ownerAuth.GasLimit, buyerAuth.GasLimit = 8_000_000, 8_000_000
	ctx := context.Background()
	wait := func(tx *types.Transaction, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		r, err := bind.WaitMined(ctx, client, tx)
		if err != nil || r.Status != types.ReceiptStatusSuccessful {
			t.Fatalf("tx failed: %v %v", r, err)
		}
	}

	feedAddr, tx, _, err := DeployMockFeed(ownerAuth, client, big.NewInt(3000e8))
	wait(tx, err)
	// The owner is also the confirmer here; USDC is unused by ETH purchases.
	bridgeAddr, tx, bridge, err := DeployMockDeliveryBridge(ownerAuth, client)
	wait(tx, err)
	saleAddr, tx, sale, err := DeployQwidSale(ownerAuth, client, owner, owner, treasury, usdc, feedAddr, feedAddr, big.NewInt(1e7), 0, ^uint64(0), bridgeAddr, ethcommon.Address{}, big.NewInt(0))
	wait(tx, err)
	tag, hot := [32]byte{1}, [20]byte{2}
	wait(bridge.Configure(ownerAuth, saleAddr, tag, hot))
	if err := CheckCampaign(ctx, client, sale, saleAddr, tag, hot); err != nil {
		t.Fatal(err)
	}
	if err := CheckCampaign(ctx, client, sale, saleAddr, tag, [20]byte{3}); err == nil {
		t.Fatal("mismatched delivery wallet allowed")
	}
	wait(sale.SetLimits(ownerAuth, big.NewInt(1), big.NewInt(1e15)))
	wait(sale.SetRemainingQwd(ownerAuth, 1e17))

	buy := func() {
		t.Helper()
		o := *buyerAuth
		o.Value = big.NewInt(1e18)
		var qwid [20]byte
		qwid[0], qwid[19] = 0x51, 0x07
		wait(sale.BuyWithETH(&o, qwid, 0, nil))
	}
	buy()
	buy()
	head, _ := client.HeaderByNumber(ctx, nil)

	// The bot's own calls estimate their gas.
	botAuth, _ := bind.NewKeyedTransactorWithChainID(ownerKey, chainID)
	c, err := NewContract(client, saleAddr, botAuth)
	if err != nil {
		t.Fatal(err)
	}

	// Not finalized yet: nothing, and the covered range stops below from.
	ps, last, err := c.FinalizedPurchases(1, 1000)
	if err != nil || len(ps) != 0 || last >= head.Number.Uint64() {
		t.Fatalf("before finality: %v %d %v", ps, last, err)
	}
	for i := 0; i < 40; i++ {
		b.Commit()
	}
	ps, last, err = c.FinalizedPurchases(1, 1000)
	if err != nil || len(ps) != 2 {
		t.Fatalf("FinalizedPurchases = %v %d %v", ps, last, err)
	}
	p := ps[0]
	// 1 ETH at 3000 USD, 0.10 USD per QWD: 30000 QWD.
	if p.ID != 1 || p.Buyer != buyer || p.Qwid[0] != 0x51 || p.Qwid[19] != 0x07 ||
		p.QwdAmount != 30000*1e8 || p.CreatedAt == 0 || p.Block == 0 || p.Block > head.Number.Uint64() {
		t.Fatalf("purchase = %+v", p)
	}
	if last < head.Number.Uint64() || last > 1000 {
		t.Fatalf("covered up to %d", last)
	}
	// A narrower range is honoured.
	if ps, last, err := c.FinalizedPurchases(1, p.Block); err != nil || len(ps) != 1 || last != p.Block {
		t.Fatalf("narrow range: %v %d %v", ps, last, err)
	}

	now, err := c.Now()
	if err != nil || now < p.CreatedAt {
		t.Fatalf("Now = %d %v", now, err)
	}
	if st, err := c.Status(1); err != nil || st != StatusPending {
		t.Fatalf("Status = %d %v", st, err)
	}
	if err := c.Accept(1, [32]byte{1}); err == nil {
		t.Fatal("accepted during withdrawal window")
	}
	adjustTime(t, b, 14*24*time.Hour)
	if err := c.Accept(1, [32]byte{1}); err != nil {
		t.Fatal(err)
	}
	if st, _ := c.Status(1); st != StatusAccepted {
		t.Fatalf("after accept: %d", st)
	}
	// Not final yet; final after an epoch.
	if st, err := c.FinalizedStatus(1); err != nil || st != StatusPending {
		t.Fatalf("finalized status right after accept = %d %v", st, err)
	}
	for i := 0; i < 40; i++ {
		b.Commit()
	}
	if st, err := c.FinalizedStatus(1); err != nil || st != StatusAccepted {
		t.Fatalf("finalized status = %d %v", st, err)
	}
	if err := c.Confirm(1, [32]byte{0xde, 0xad}); err == nil {
		t.Fatal("unproven delivery paid")
	}
	wait(bridge.Record(ownerAuth, saleAddr, big.NewInt(1), [32]byte{0xde, 0xad}, p.Qwid, p.QwdAmount, uint64(p.CreatedAt)+14*86400, uint64(p.CreatedAt)+15*86400))
	if err := c.Confirm(1, [32]byte{0xde, 0xad}); err != nil {
		t.Fatal(err)
	}
	if st, _ := c.Status(1); st != StatusConfirmed {
		t.Fatalf("after confirm: %d", st)
	}
	if bal, _ := client.BalanceAt(ctx, treasury, nil); bal.Cmp(big.NewInt(1e18)) != 0 {
		t.Fatalf("treasury got %s", bal)
	}

	if err := c.Reject(2); err != nil {
		t.Fatal(err)
	}
	if st, _ := c.Status(2); st != StatusRefunded {
		t.Fatalf("after reject: %d", st)
	}
	// A call the contract refuses is an error, not a silent success.
	if err := c.Accept(2, [32]byte{2}); err == nil {
		t.Fatal("accept of a refunded purchase succeeded")
	}
	if st, _ := c.Status(99); st != StatusNone {
		t.Fatalf("unknown purchase status %d", st)
	}
}
