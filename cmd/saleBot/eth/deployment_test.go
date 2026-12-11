package eth

import (
	"context"
	"encoding/json"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	ec "github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient/simulated"
	"github.com/qwid-org/qwid-node/cmd/saleBot/qwid"
	"github.com/qwid-org/qwid-node/common"
)

// B = T(E+I) + 3T sqrt(E+I) + F, recomputed here in integers from the
// constants it is made of; the manifest refuses one second less.
func TestBudgetFloorDerived(t *testing.T) {
	n := int64(qwid.EscrowDelayBlocks + InclusionAllowanceBlocks)
	root := int64(0)
	for root*root < n {
		root++
	}
	want := qwid.BlockIntervalSeconds*n + 3*qwid.BlockIntervalSeconds*root + common.MaxBlockForwardInTime
	if got := BudgetFloorSeconds(); got != uint64(want) {
		t.Fatalf("BudgetFloorSeconds() = %d, derived %d", got, want)
	}
	t.Logf("budget floor B = %d s (T %d, E %d, I %d, F %d)", want, qwid.BlockIntervalSeconds, qwid.EscrowDelayBlocks, InclusionAllowanceBlocks, common.MaxBlockForwardInTime)
	att := Deployment{Mode: ModeAttested, Attesters: someAttesters(), DeliveryAccount: ec.Address{2}, ChainTag: ec.Hash{1}, DeliveryBudgetSeconds: uint64(want)}
	lc := Deployment{Mode: ModeLightClient, ProvingAndRelaySeconds: 600, DeliveryBudgetSeconds: uint64(want) + 600}
	for _, d := range []Deployment{att, lc} {
		if got, err := d.Budget(); err != nil || got != time.Duration(d.DeliveryBudgetSeconds)*time.Second {
			t.Fatalf("%s at the floor: %v %v", d.Mode, got, err)
		}
		d.DeliveryBudgetSeconds--
		if _, err := d.Budget(); err == nil {
			t.Fatalf("%s one second below the floor accepted", d.Mode)
		}
		d.DeliveryBudgetSeconds = 86400
		if _, err := d.Budget(); err == nil {
			t.Fatalf("%s budget of the whole delivery window accepted", d.Mode)
		}
	}
}

func someAttesters() []ec.Address {
	return []ec.Address{ec.HexToAddress("0xa1"), ec.HexToAddress("0xa2"), ec.HexToAddress("0xa3")}
}

// A manifest is of one mode: neither an unknown mode nor a mix of the two
// modes' fields loads.
func TestDeploymentModes(t *testing.T) {
	floor := BudgetFloorSeconds()
	attested := func(f func(*Deployment)) Deployment {
		d := Deployment{Mode: ModeAttested, Attesters: someAttesters(), DeliveryAccount: ec.Address{2}, ChainTag: ec.Hash{1}, DeliveryBudgetSeconds: floor}
		f(&d)
		return d
	}
	lightClient := func(f func(*Deployment)) Deployment {
		d := Deployment{Mode: ModeLightClient, ProvingAndRelaySeconds: 600, DeliveryBudgetSeconds: floor + 600}
		f(&d)
		return d
	}
	a := someAttesters()
	for name, d := range map[string]Deployment{
		"no mode":                         attested(func(d *Deployment) { d.Mode = "" }),
		"unknown mode":                    attested(func(d *Deployment) { d.Mode = "trustless" }),
		"attested with a client":          attested(func(d *Deployment) { d.Client = ec.HexToAddress("0xc1") }),
		"attested with client code":       attested(func(d *Deployment) { d.ClientCode = ec.Hash{1} }),
		"attested with verifier":          attested(func(d *Deployment) { d.Verifier = ec.HexToAddress("0xc2") }),
		"attested with verifier code":     attested(func(d *Deployment) { d.VerifierCode = ec.Hash{1} }),
		"attested with proof backend":     attested(func(d *Deployment) { d.ProofBackend = ec.HexToAddress("0xc3") }),
		"attested with backend code":      attested(func(d *Deployment) { d.ProofBackendCode = ec.Hash{1} }),
		"attested with proving time":      attested(func(d *Deployment) { d.ProvingAndRelaySeconds = 1 }),
		"two attesters":                   attested(func(d *Deployment) { d.Attesters = a[:2] }),
		"four attesters":                  attested(func(d *Deployment) { d.Attesters = append(someAttesters(), ec.HexToAddress("0xa4")) }),
		"zero attester":                   attested(func(d *Deployment) { d.Attesters[1] = ec.Address{} }),
		"attester twice (0, 1)":           attested(func(d *Deployment) { d.Attesters[1] = d.Attesters[0] }),
		"attester twice (1, 2)":           attested(func(d *Deployment) { d.Attesters[2] = d.Attesters[1] }),
		"attester twice (0, 2)":           attested(func(d *Deployment) { d.Attesters[2] = d.Attesters[0] }),
		"light client with attesters":     lightClient(func(d *Deployment) { d.Attesters = someAttesters() }),
		"light client with an account":    lightClient(func(d *Deployment) { d.DeliveryAccount = ec.Address{2} }),
		"light client with a chain tag":   lightClient(func(d *Deployment) { d.ChainTag = ec.Hash{1} }),
		"attested without an account":     attested(func(d *Deployment) { d.DeliveryAccount = ec.Address{} }),
		"attested without a chain tag":    attested(func(d *Deployment) { d.ChainTag = ec.Hash{} }),
		"light client without proving":    lightClient(func(d *Deployment) { d.ProvingAndRelaySeconds = 0 }),
		"light client with a day proving": lightClient(func(d *Deployment) { d.ProvingAndRelaySeconds = 86400 }),
	} {
		if _, err := d.Budget(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	var d Deployment
	manifest := `{"Mode":"attested","Attesters":["0x00000000000000000000000000000000000000a1","0x00000000000000000000000000000000000000a2","0x00000000000000000000000000000000000000a3"],"DeliveryAccount":"0x0200000000000000000000000000000000000000","ChainTag":"0x0100000000000000000000000000000000000000000000000000000000000000","DeliveryBudgetSeconds":` + big.NewInt(int64(floor)).String() + `}`
	if err := json.Unmarshal([]byte(manifest), &d); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Budget(); err != nil || d.Attesters[2] != a[2] || d.DeliveryAccount != (ec.Address{2}) || d.ChainTag != (ec.Hash{1}) {
		t.Fatalf("attested manifest: %+v %v", d, err)
	}
}

// The order checks read at a block hash; the simulated client implements
// that, its interface type does not say so.
type atHash interface {
	CallContractAtHash(context.Context, ethereum.CallMsg, ec.Hash) ([]byte, error)
	CodeAtHash(context.Context, ec.Address, ec.Hash) ([]byte, error)
}

func (m minedClient) CallContractAtHash(ctx context.Context, call ethereum.CallMsg, h ec.Hash) ([]byte, error) {
	return m.Client.(atHash).CallContractAtHash(ctx, call, h)
}

func (m minedClient) CodeAtHash(ctx context.Context, a ec.Address, h ec.Hash) ([]byte, error) {
	return m.Client.(atHash).CodeAtHash(ctx, a, h)
}

// liar answers one call of its own; every other goes to the chain.
type liar struct {
	minedClient
	selector []byte
	answer   []byte
}

func (l liar) CallContract(ctx context.Context, call ethereum.CallMsg, block *big.Int) ([]byte, error) {
	if len(call.Data) >= 4 && string(call.Data[:4]) == string(l.selector) {
		return l.answer, nil
	}
	return l.minedClient.CallContract(ctx, call, block)
}

type attestedCampaign struct {
	b          *simulated.Backend
	client     minedClient
	owner      *bind.TransactOpts
	buyer      *bind.TransactOpts
	attesters  [3]*bind.TransactOpts
	sale       *QwidSale
	saleAddr   ec.Address
	bridge     *QwidAttestedBridge
	bridgeAddr ec.Address
	tag        [32]byte
	hot        [20]byte
	d          Deployment
}

// newAttestedCampaign deploys a QwidSale whose delivery bridge is a
// QwidAttestedBridge bound to it (the sale's address is predicted from the
// owner's nonce) and the manifest that approves both.
func newAttestedCampaign(t *testing.T, voucherSigner ec.Address) *attestedCampaign {
	t.Helper()
	eth100 := new(big.Int).Mul(big.NewInt(100), big.NewInt(1e18))
	keys := make([]*bind.TransactOpts, 5)
	alloc := types.GenesisAlloc{ec.HexToAddress("0x1001"): {Code: ec.FromHex("0x600660005260206000f3")}}
	chainID := big.NewInt(1337)
	for i := range keys {
		k, _ := crypto.GenerateKey()
		keys[i], _ = bind.NewKeyedTransactorWithChainID(k, chainID)
		keys[i].GasLimit = 8_000_000
		alloc[keys[i].From] = types.Account{Balance: eth100}
	}
	b := simulated.NewBackend(alloc)
	t.Cleanup(func() { b.Close() })
	c := &attestedCampaign{b: b, client: minedClient{Client: b.Client(), b: b}, owner: keys[0], buyer: keys[1],
		attesters: [3]*bind.TransactOpts{keys[2], keys[3], keys[4]}, tag: [32]byte{1}, hot: [20]byte{2}}
	ctx := context.Background()
	feedAddr, tx, _, err := DeployMockFeed(c.owner, c.client, big.NewInt(3000e8))
	c.mined(t, tx, err)
	buyerCap := big.NewInt(0)
	if voucherSigner != (ec.Address{}) {
		buyerCap = big.NewInt(1000e8) // required with vouchers
	}
	nonce, err := c.client.PendingNonceAt(ctx, c.owner.From)
	if err != nil {
		t.Fatal(err)
	}
	predicted := crypto.CreateAddress(c.owner.From, nonce+1)
	c.bridgeAddr, tx, c.bridge, err = DeployQwidAttestedBridge(c.owner, c.client,
		[3]ec.Address{c.attesters[0].From, c.attesters[1].From, c.attesters[2].From}, c.tag, c.hot, predicted)
	c.mined(t, tx, err)
	c.saleAddr, tx, c.sale, err = DeployQwidSale(c.owner, c.client, c.owner.From, c.owner.From, ec.HexToAddress("0xAe"),
		ec.HexToAddress("0x1001"), feedAddr, feedAddr, big.NewInt(1e7), 0, ^uint64(0), c.bridgeAddr, voucherSigner, buyerCap)
	c.mined(t, tx, err)
	if c.saleAddr != predicted {
		t.Fatalf("sale at %s, predicted %s", c.saleAddr, predicted)
	}
	codeHash := func(a ec.Address) ec.Hash {
		code, err := c.client.CodeAt(ctx, a, nil)
		if err != nil || len(code) == 0 {
			t.Fatalf("code at %s: %v", a, err)
		}
		return crypto.Keccak256Hash(code)
	}
	genesis, err := c.client.HeaderByNumber(ctx, big.NewInt(0))
	if err != nil {
		t.Fatal(err)
	}
	c.d = Deployment{Mode: ModeAttested, SaleCode: codeHash(c.saleAddr), BridgeCode: codeHash(c.bridgeAddr), Bridge: c.bridgeAddr,
		Attesters:       []ec.Address{c.attesters[0].From, c.attesters[1].From, c.attesters[2].From},
		DeliveryAccount: c.hot, ChainTag: c.tag, ChainGenesis: genesis.Hash(), DeliveryBudgetSeconds: BudgetFloorSeconds()}
	return c
}

func (c *attestedCampaign) mined(t *testing.T, tx *types.Transaction, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	r, err := bind.WaitMined(context.Background(), c.client, tx)
	if err != nil || r.Status != types.ReceiptStatusSuccessful {
		t.Fatalf("tx failed: %v %v", r, err)
	}
}

// advanceTo moves the simulated head to the requested Unix timestamp.
func (c *attestedCampaign) advanceTo(t *testing.T, target uint64) {
	t.Helper()
	// A receipt can be visible before the pool has removed the mined tx.
	// Commit synchronizes the pool before sealing this empty block.
	c.b.Commit()
	head, err := c.client.HeaderByNumber(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if head.Time >= target {
		t.Fatalf("cannot advance from %d to %d", head.Time, target)
	}
	if err := c.b.AdjustTime(time.Duration(target-head.Time) * time.Second); err != nil {
		t.Fatal(err)
	}
}

// Attested mode: the manifest pins the sale's and the bridge's code and the
// three attesters in order, and its gate re-reads them at the endpoint it is
// given. The campaign check covers the attested bridge and PROOF_GRACE.
func TestAttestedDeploymentCheck(t *testing.T) {
	c := newAttestedCampaign(t, ec.HexToAddress("0x5160"))
	ctx := context.Background()
	if err := c.d.Check(ctx, c.client, c.sale, c.saleAddr); err != nil {
		t.Fatal(err)
	}
	if err := c.d.Live(ctx, c.client); err != nil {
		t.Fatal(err)
	}
	if err := CheckCampaign(ctx, c.client, c.sale, c.saleAddr, c.tag, c.hot); err != nil {
		t.Fatal(err)
	}
	if err := CheckCampaign(ctx, c.client, c.sale, c.saleAddr, [32]byte{9}, c.hot); err == nil {
		t.Fatal("another chain tag accepted")
	}
	swapped := c.d
	swapped.Attesters = []ec.Address{c.d.Attesters[1], c.d.Attesters[0], c.d.Attesters[2]}
	stranger := c.d
	stranger.Attesters = []ec.Address{c.d.Attesters[0], c.d.Attesters[1], c.owner.From}
	otherBridge := c.d
	otherBridge.BridgeCode = ec.Hash{1}
	otherSale := c.d
	otherSale.SaleCode = ec.Hash{1}
	otherAccount := c.d
	otherAccount.DeliveryAccount = ec.Address{0xee}
	otherTag := c.d
	otherTag.ChainTag = ec.Hash{0x99}
	for name, d := range map[string]Deployment{"attesters swapped": swapped, "a stranger attests": stranger, "bridge code": otherBridge,
		"delivery account": otherAccount, "chain tag": otherTag} {
		if err := d.Live(ctx, c.client); err == nil {
			t.Errorf("Live, %s: accepted", name)
		}
		if err := d.Check(ctx, c.client, c.sale, c.saleAddr); err == nil {
			t.Errorf("Check, %s: accepted", name)
		}
	}
	if err := otherSale.Check(ctx, c.client, c.sale, c.saleAddr); err == nil {
		t.Error("Check, sale code: accepted")
	}
	otherChain := c.d // a manifest of another Ethereum chain (review rev-attested-bot E11)
	otherChain.ChainGenesis = ec.Hash{1}
	if err := otherChain.Check(ctx, c.client, c.sale, c.saleAddr); err == nil || !strings.Contains(err.Error(), "genesis") {
		t.Errorf("Check, Ethereum genesis: %v", err)
	}

	abi, err := QwidSaleMetaData.GetAbi()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{"PROOF_GRACE", "REFUND_TIMEOUT", "WITHDRAWAL_PERIOD"} {
		l := liar{minedClient: c.client, selector: abi.Methods[m].ID, answer: ec.LeftPadBytes(big.NewInt(8*86400).Bytes(), 32)}
		sale, err := NewQwidSale(c.saleAddr, l)
		if err != nil {
			t.Fatal(err)
		}
		if err := CheckCampaign(ctx, l, sale, c.saleAddr, c.tag, c.hot); err == nil || !strings.Contains(err.Error(), "window") {
			t.Errorf("CheckCampaign with %s of 8 days: %v", m, err)
		}
	}

	// An attester holding one of the sale's roles is refused (review
	// rev-attested-a L-1): each role moved to an attester, then back.
	a1 := c.attesters[1].From
	for _, role := range []struct {
		name     string
		set      func(*bind.TransactOpts, ec.Address) (*types.Transaction, error)
		original ec.Address
	}{{"confirmer", c.sale.SetConfirmer, c.owner.From}, {"treasury", c.sale.SetTreasury, ec.HexToAddress("0xAe")},
		{"voucher signer", c.sale.SetVoucherSigner, ec.HexToAddress("0x5160")}} {
		tx, err := role.set(c.owner, a1)
		c.mined(t, tx, err)
		if err := c.d.Check(ctx, c.client, c.sale, c.saleAddr); err == nil || !strings.Contains(err.Error(), "the sale's "+role.name) {
			t.Errorf("attester as %s: %v", role.name, err)
		}
		tx, err = role.set(c.owner, role.original)
		c.mined(t, tx, err)
	}
	tx, err := c.sale.TransferOwnership(c.owner, a1)
	c.mined(t, tx, err)
	if err := c.d.Check(ctx, c.client, c.sale, c.saleAddr); err == nil || !strings.Contains(err.Error(), "the sale's pending owner") {
		t.Errorf("attester as pending owner: %v", err)
	}
	tx, err = c.sale.AcceptOwnership(c.attesters[1])
	c.mined(t, tx, err)
	if err := c.d.Check(ctx, c.client, c.sale, c.saleAddr); err == nil || !strings.Contains(err.Error(), "the sale's owner") {
		t.Errorf("attester as owner: %v", err)
	}

	// Without vouchers the campaign is refused.
	open := newAttestedCampaign(t, ec.Address{})
	if err := open.d.Check(ctx, open.client, open.sale, open.saleAddr); err == nil {
		t.Fatal("a campaign without vouchers accepted")
	}
}

// The order windows: a delivery only before REFUND_TIMEOUT less the budget,
// a confirmation until REFUND_TIMEOUT + PROOF_GRACE (the 7-day grace), both
// through the attested gate.
func TestAttestedOrderWindows(t *testing.T) {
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
	created := p.CreatedAt
	at := func(offset uint64) {
		t.Helper()
		c.advanceTo(t, created+offset)
		for i := 0; i < 40; i++ { // finalized
			c.b.Commit()
		}
	}
	intent := [32]byte{7}
	at(WithdrawalPeriodSeconds)
	tx, err = c.sale.AcceptWithIntent(c.owner, big.NewInt(1), intent)
	c.mined(t, tx, err)
	at(WithdrawalPeriodSeconds + 60)
	amount := int64(p.QwdAmount)
	if err := c.d.CheckDelivery(ctx, c.client, c.sale, 1, to, amount, intent); err != nil {
		t.Fatalf("delivery on day 14: %v", err)
	}
	if err := c.d.CheckDelivery(ctx, c.client, c.sale, 1, to, amount+1, intent); err == nil {
		t.Fatal("delivery of another amount accepted")
	}
	txHash := [32]byte{0xde, 0xad}
	confirm := func() error {
		return c.d.CheckConfirmation(ctx, c.client, c.sale, 1, to, amount, intent, txHash, c.saleAddr, c.owner.From)
	}
	if err := confirm(); err == nil {
		t.Fatal("confirmation without the attesters accepted")
	}
	earliest, deadline := created+WithdrawalPeriodSeconds, created+RefundTimeoutSeconds
	for _, a := range c.attesters[:2] {
		tx, err := c.bridge.Approve(a, big.NewInt(1), txHash, to, p.QwdAmount, earliest, deadline)
		c.mined(t, tx, err)
	}
	at(RefundTimeoutSeconds - BudgetFloorSeconds())
	if err := c.d.CheckDelivery(ctx, c.client, c.sale, 1, to, amount, intent); err == nil {
		t.Fatal("delivery inside the budget before the deadline accepted")
	}
	at(RefundTimeoutSeconds + 86400) // day 16: in the proof grace
	if err := confirm(); err != nil {
		t.Fatalf("confirmation in the proof grace: %v", err)
	}
	at(RefundTimeoutSeconds + ProofGraceSeconds)
	if err := confirm(); err == nil {
		t.Fatal("confirmation after the proof grace accepted")
	}
}
