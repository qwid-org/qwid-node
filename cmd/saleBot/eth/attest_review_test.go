package eth

// Adopted from the independent review rev-attested-bot (audit 2026-12-09),
// inverted where the review reproduced a defect: the attested manifest and
// the attester's Ethereum reads.

import (
	"context"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	ec "github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
)

// revAcceptedPurchase buys, accepts and finalizes purchase 1 of c.
func revAcceptedPurchase(t *testing.T, c *attestedCampaign) {
	t.Helper()
	ctx := context.Background()
	tx, err := c.sale.SetLimits(c.owner, big.NewInt(1), big.NewInt(1e15))
	c.mined(t, tx, err)
	tx, err = c.sale.SetRemainingQwd(c.owner, 1e17)
	c.mined(t, tx, err)
	o := *c.buyer
	o.Value = big.NewInt(1e18)
	tx, err = c.sale.BuyWithETH(&o, [20]byte{0x51, 19: 0x07}, 0, nil)
	c.mined(t, tx, err)
	p, err := c.sale.Purchases(&bind.CallOpts{}, big.NewInt(1))
	if err != nil {
		t.Fatal(err)
	}
	head, err := c.client.HeaderByNumber(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.b.AdjustTime(time.Duration(p.CreatedAt+WithdrawalPeriodSeconds-head.Time) * time.Second); err != nil {
		t.Fatal(err)
	}
	tx, err = c.sale.AcceptWithIntent(c.owner, big.NewInt(1), [32]byte{7})
	c.mined(t, tx, err)
	for i := 0; i < 40; i++ {
		c.b.Commit()
	}
}

// TestRevAttestedBotRPCChoosesDeliveryAccount (finding 5): the delivery
// account the attester checks on its node is the manifest's. An endpoint
// answering another deliveryAccount() at the finalized block is not followed,
// and one answering it at its head fails Live and Check (the manifest is
// pinned against the bridge).
func TestRevAttestedBotRPCChoosesDeliveryAccount(t *testing.T) {
	revPinnedAgainstEndpoint(t, "deliveryAccount()", ec.RightPadBytes([]byte{0xee, 19: 0xee}, 32),
		func(o AttestedOrder) bool { return o.DeliveryAccount == [20]byte{2} })
}

// TestRevAttestedBotRPCChoosesChainTag (finding 5): the same for qwidChainTag().
func TestRevAttestedBotRPCChoosesChainTag(t *testing.T) {
	revPinnedAgainstEndpoint(t, "qwidChainTag()", []byte{0x99, 31: 0x99},
		func(o AttestedOrder) bool { return o.ChainTag == [32]byte{1} })
}

func revPinnedAgainstEndpoint(t *testing.T, method string, answer []byte, manifests func(AttestedOrder) bool) {
	t.Helper()
	ctx := context.Background()
	selector := crypto.Keccak256([]byte(method))[:4]
	c := newAttestedCampaign(t, ec.Address{})
	revAcceptedPurchase(t, c)
	o, err := c.d.attestedOrder(ctx, hashLiar{minedClient: c.client, selector: selector, answer: answer}, c.saleAddr, c.attesters[0].From, 1)
	if err != nil || !manifests(o) {
		t.Fatalf("an endpoint's %s at the finalized block was taken: %+v %v", method, o, err)
	}
	head := liar{minedClient: c.client, selector: selector, answer: answer}
	if _, err := c.d.attestedOrder(ctx, head, c.saleAddr, c.attesters[0].From, 1); err == nil || !strings.Contains(err.Error(), "unexpected "+method) {
		t.Errorf("attestedOrder with another %s at the head: %v", method, err)
	}
	v := newAttestedCampaign(t, ec.HexToAddress("0x5160"))
	sale, err := NewQwidSale(v.saleAddr, liar{minedClient: v.client, selector: selector, answer: answer})
	if err != nil {
		t.Fatal(err)
	}
	if err := v.d.Check(ctx, liar{minedClient: v.client, selector: selector, answer: answer}, sale, v.saleAddr); err == nil || !strings.Contains(err.Error(), "unexpected "+method) {
		t.Errorf("Check with another %s: %v", method, err)
	}
}

// TestRevAttestedBotPartialManifestOnAttestPath (finding 6, G6): AttestedOrder
// runs Check itself, so the attest path refuses a 1-attester manifest by its
// shape and a campaign Check refuses (here: no vouchers).
func TestRevAttestedBotPartialManifestOnAttestPath(t *testing.T) {
	ctx := context.Background()
	c := newAttestedCampaign(t, ec.HexToAddress("0x5160"))
	d := c.d
	d.Attesters = d.Attesters[:1]
	if _, err := d.AttestedOrder(ctx, c.client, c.saleAddr, c.attesters[0].From, 1); err == nil || !strings.Contains(err.Error(), "attesters") {
		t.Errorf("AttestedOrder with a 1-attester manifest: %v", err)
	}
	open := newAttestedCampaign(t, ec.Address{})
	revAcceptedPurchase(t, open)
	if _, err := open.d.AttestedOrder(ctx, open.client, open.saleAddr, open.attesters[0].From, 1); err == nil || !strings.Contains(err.Error(), "vouchers") {
		t.Errorf("AttestedOrder on a campaign Check refuses: %v", err)
	}
	if _, err := open.d.attestedOrder(ctx, open.client, open.saleAddr, open.attesters[0].From, 1); err != nil {
		t.Fatalf("the same order without Check: %v", err)
	}
}

// TestRevAttestedBotBridgeAddressPinned: a second QwidAttestedBridge with the
// same constructor arguments has the same runtime code (immutables included)
// and so the same code hash. A manifest naming it instead of the sale's bridge
// must fail Check: its approvals would land where QwidSale never looks.
func TestRevAttestedBotBridgeAddressPinned(t *testing.T) {
	c := newAttestedCampaign(t, ec.HexToAddress("0x5160"))
	ctx := context.Background()
	twin, tx, _, err := DeployQwidAttestedBridge(c.owner, c.client,
		[3]ec.Address{c.attesters[0].From, c.attesters[1].From, c.attesters[2].From}, c.tag, c.hot, c.saleAddr)
	c.mined(t, tx, err)
	code, err := c.client.CodeAt(ctx, twin, nil)
	if err != nil || crypto.Keccak256Hash(code) != c.d.BridgeCode {
		t.Fatalf("twin code hash differs: %v", err)
	}
	d := c.d
	d.Bridge = twin
	if err := d.Live(ctx, c.client); err != nil {
		t.Logf("Live refuses the twin: %v", err)
	}
	if err := d.Check(ctx, c.client, c.sale, c.saleAddr); err == nil {
		t.Error("Check accepted a manifest naming a bridge the sale does not use")
	} else {
		t.Logf("Check refuses the twin: %v", err)
	}
}

// TestRevAttestedBotMockBridgeRefused: an attested manifest that pins a
// MockDeliveryBridge (its own code hash, three made-up attesters) is refused
// by Live and Check.
func TestRevAttestedBotMockBridgeRefused(t *testing.T) {
	c := newAttestedCampaign(t, ec.HexToAddress("0x5160"))
	ctx := context.Background()
	mock, tx, _, err := DeployMockDeliveryBridge(c.owner, c.client)
	c.mined(t, tx, err)
	code, err := c.client.CodeAt(ctx, mock, nil)
	if err != nil {
		t.Fatal(err)
	}
	d := c.d
	d.Bridge, d.BridgeCode = mock, crypto.Keccak256Hash(code)
	if err := d.Live(ctx, c.client); err == nil {
		t.Error("Live accepted a mock bridge under an attested manifest")
	} else {
		t.Logf("Live: %v", err)
	}
	if err := d.Check(ctx, c.client, c.sale, c.saleAddr); err == nil {
		t.Error("Check accepted a mock bridge under an attested manifest")
	}
}

// TestRevAttestedBotBudgetFloorValue pins the owner's figure: T(E+I) +
// 3T*sqrt(E+I) + F = 10*900 + 3*10*30 + 15 = 9,915 s. The package's own test
// recomputes the formula from the same constants, so a constant changed in
// the code (E or I to 0) passes it.
func TestRevAttestedBotBudgetFloorValue(t *testing.T) {
	if got := BudgetFloorSeconds(); got != 9915 {
		t.Errorf("BudgetFloorSeconds() = %d, the owner's terms give 9915", got)
	}
}
