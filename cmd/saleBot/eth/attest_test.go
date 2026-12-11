package eth

import (
	"context"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	ec "github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
)

// hashLiar answers one call made at a block hash; every other goes to the chain.
type hashLiar struct {
	minedClient
	selector, answer []byte
}

func (l hashLiar) CallContractAtHash(ctx context.Context, call ethereum.CallMsg, h ec.Hash) ([]byte, error) {
	if len(call.Data) >= 4 && string(call.Data[:4]) == string(l.selector) {
		return l.answer, nil
	}
	return l.minedClient.CallContractAtHash(ctx, call, h)
}

// TestAttestedOrderAndApprove (R3-WEB-02, saleBot attest): the statement comes
// from the finalized purchase, the pinned bridge and the manifest alone (a
// campaign without vouchers, so attestedOrder, AttestedOrder without Check), two approvals of
// it let QwidSale.confirm pay, and an approval that would revert is never
// sent.
func TestAttestedOrderAndApprove(t *testing.T) {
	c := newAttestedCampaign(t, ec.Address{}) // no vouchers: a plain buy
	ctx := context.Background()
	tx, err := c.sale.SetLimits(c.owner, big.NewInt(1), big.NewInt(1e15))
	c.mined(t, tx, err)
	tx, err = c.sale.SetRemainingQwd(c.owner, 1e17)
	c.mined(t, tx, err)
	o := *c.buyer
	o.Value = big.NewInt(1e18)
	to := [20]byte{0x51, 19: 0x07}
	tx, err = c.sale.BuyWithETH(&o, to, 0, nil)
	c.mined(t, tx, err)
	p, err := c.sale.Purchases(&bind.CallOpts{}, big.NewInt(1))
	if err != nil {
		t.Fatal(err)
	}
	finalize := func() {
		for i := 0; i < 40; i++ {
			c.b.Commit()
		}
	}
	me := c.attesters[0]
	order := func() (AttestedOrder, error) { return c.d.attestedOrder(ctx, c.client, c.saleAddr, me.From, 1) }

	finalize()
	if _, err := order(); err == nil || !strings.Contains(err.Error(), "not Accepted") {
		t.Fatalf("a Pending purchase: %v", err)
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
	if _, err := order(); err == nil {
		t.Fatal("an Accepted purchase not yet finalized was read as Accepted")
	}
	finalize()
	got, err := order()
	want := AttestedOrder{ID: 1, Recipient: to, Amount: p.QwdAmount, EarliestDelivery: p.CreatedAt + 14*86400,
		SettleDeadline: p.CreatedAt + 15*86400, DeliveryAccount: c.hot, ChainTag: c.tag}
	if err != nil || got != want {
		t.Fatalf("order %+v, want %+v: %v", got, want, err)
	}

	stranger := *c.buyer
	if _, err := c.d.attestedOrder(ctx, c.client, c.saleAddr, stranger.From, 1); err == nil {
		t.Error("a key outside the deployment's attesters read an order")
	}
	if _, err := c.d.attestedOrder(ctx, c.client, c.owner.From, me.From, 1); err == nil {
		t.Error("another sale's address accepted")
	}
	elsewhere := hashLiar{minedClient: c.client, selector: crypto.Keccak256([]byte("saleContract()"))[:4],
		answer: ec.LeftPadBytes(c.owner.From.Bytes(), 32)}
	if _, err := c.d.attestedOrder(ctx, elsewhere, c.saleAddr, me.From, 1); err == nil || !strings.Contains(err.Error(), "serves sale") {
		t.Errorf("a bridge bound to another sale accepted: %v", err)
	}
	swapped := c.d
	swapped.Attesters = []ec.Address{c.d.Attesters[1], c.d.Attesters[0], c.d.Attesters[2]}
	if _, err := swapped.attestedOrder(ctx, c.client, c.saleAddr, me.From, 1); err == nil {
		t.Error("a manifest whose attesters the bridge does not have accepted")
	}
	light := c.d
	light.Mode = ModeLightClient
	if _, err := light.attestedOrder(ctx, c.client, c.saleAddr, me.From, 1); err == nil || !strings.Contains(err.Error(), "no attesters") {
		t.Error("a light-client manifest read an attested order")
	}

	txHash := [32]byte{0xde, 0xad}
	nonce := func(a ec.Address) uint64 {
		n, err := c.client.PendingNonceAt(ctx, a)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	refused := func(auth *bind.TransactOpts, why string) {
		t.Helper()
		before := nonce(auth.From)
		if _, err := c.d.Approve(ctx, c.client, auth, got, txHash); err == nil || !strings.Contains(err.Error(), "nothing sent") {
			t.Errorf("%s: %v", why, err)
		}
		if nonce(auth.From) != before {
			t.Errorf("%s: a transaction was sent", why)
		}
	}
	refused(&stranger, "a stranger's approval")
	for _, a := range c.attesters[:2] {
		if _, err := c.d.Approve(ctx, c.client, a, got, txHash); err != nil {
			t.Fatal(err)
		}
	}
	refused(me, "a second approval of one attester")
	tx, err = c.sale.Confirm(c.owner, big.NewInt(1), txHash)
	c.mined(t, tx, err)
	if st, err := c.sale.Purchases(&bind.CallOpts{}, big.NewInt(1)); err != nil || st.Status != StatusConfirmed {
		t.Fatalf("not confirmed after two approvals: %d %v", st.Status, err)
	}
}
