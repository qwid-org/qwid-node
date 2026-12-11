package eth

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"math/big"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	ec "github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/rpc"
	"github.com/qwid-org/qwid-node/cmd/saleBot/qwid"
	"github.com/qwid-org/qwid-node/common"
)

// Settlement modes of a campaign (Deployment.Mode).
const (
	// ModeLightClient: QwidDeliveryBridge over the QWID light client, its
	// validity verifier and proof backend.
	ModeLightClient = "light-client"
	// ModeAttested: QwidAttestedBridge, 2 of 3 fixed attesters, disclosed to
	// buyers (docs/qwid-delivery-bridge.md).
	ModeAttested = "attested"
)

// InclusionAllowanceBlocks is I, the blocks a delivery may wait for its
// inclusion (30 minutes at 10 s): the escrow settles EscrowDelayBlocks after
// the block that INCLUDES it (inclusion resets its height, S4-02), not after
// its stamp. Owner-visible parameter.
const InclusionAllowanceBlocks = 180

// BudgetFloorSeconds is the least DeliveryBudgetSeconds of either mode:
// B = BlocksSecondsBound(E+I) (E = EscrowDelayBlocks, I =
// InclusionAllowanceBlocks): the time to inclusion and settlement. A
// light-client deployment adds its ProvingAndRelaySeconds.
func BudgetFloorSeconds() uint64 {
	return BlocksSecondsBound(qwid.EscrowDelayBlocks + InclusionAllowanceBlocks)
}

// BlocksSecondsBound is the time n QWID blocks take, with margin: Tn + 3T
// ceil(sqrt n) + F - their mean (T the block interval), three standard
// deviations of the sum of n geometric block times, and the largest forward
// stamp of a block (F). n <= 0 gives F.
func BlocksSecondsBound(n int64) uint64 {
	if n <= 0 {
		return uint64(common.MaxBlockForwardInTime)
	}
	t := uint64(qwid.BlockIntervalSeconds)
	return t*uint64(n) + 3*t*uint64(math.Ceil(math.Sqrt(float64(n)))) + uint64(common.MaxBlockForwardInTime)
}

// Deployment pins deployed runtime code, including Solidity immutables.
// Approve these hashes from an independent build of the campaign contracts.
// Mode decides which fields a manifest carries: the light client's
// (ClientCode..ProofBackend, ProvingAndRelaySeconds) or the three Attesters,
// never both.
type Deployment struct {
	Mode                                                             string
	SaleCode, BridgeCode, ClientCode, VerifierCode, ProofBackendCode ec.Hash
	Bridge, Client, Verifier, ProofBackend                           ec.Address
	// Attesters are the attested bridge's attester0..attester2, in order;
	// DeliveryAccount and ChainTag its deliveryAccount() and qwidChainTag()
	// (the QWID hot account and network Deploy's approved commitment names).
	// An attester checks its node against these, never against an eth_call
	// its endpoint answers (review rev-attested-bot finding 5).
	Attesters              []ec.Address
	DeliveryAccount        ec.Address
	ChainTag               ec.Hash
	ChainGenesis           ec.Hash
	DeliveryBudgetSeconds  uint64
	ProvingAndRelaySeconds uint64
}

// shapeRefusal refuses a manifest of no known mode and a mixed one.
func (d Deployment) shapeRefusal() error {
	lightClient := d.ClientCode != (ec.Hash{}) || d.VerifierCode != (ec.Hash{}) || d.ProofBackendCode != (ec.Hash{}) ||
		d.Client != (ec.Address{}) || d.Verifier != (ec.Address{}) || d.ProofBackend != (ec.Address{}) || d.ProvingAndRelaySeconds != 0
	switch d.Mode {
	case ModeLightClient:
		if len(d.Attesters) != 0 || d.DeliveryAccount != (ec.Address{}) || d.ChainTag != (ec.Hash{}) {
			return errors.New("light-client deployment names attesters, a delivery account or a chain tag: a mixed manifest is refused")
		}
		if d.ProvingAndRelaySeconds == 0 || d.ProvingAndRelaySeconds >= 86400 {
			return errors.New("light-client deployment needs a measured ProvingAndRelaySeconds below 24 hours")
		}
	case ModeAttested:
		if lightClient {
			return errors.New("attested deployment carries light-client fields: a mixed manifest is refused")
		}
		if len(d.Attesters) != 3 {
			return fmt.Errorf("attested deployment names %d attesters, want 3", len(d.Attesters))
		}
		a, zero := d.Attesters, ec.Address{}
		if a[0] == zero || a[1] == zero || a[2] == zero || a[0] == a[1] || a[1] == a[2] || a[0] == a[2] {
			return errors.New("attested deployment needs three distinct non-zero attesters")
		}
		if d.DeliveryAccount == zero || d.ChainTag == (ec.Hash{}) {
			return errors.New("attested deployment needs the bridge's DeliveryAccount and ChainTag")
		}
	default:
		return fmt.Errorf("deployment mode %q: want %q or %q", d.Mode, ModeLightClient, ModeAttested)
	}
	return nil
}

func (d Deployment) Budget() (time.Duration, error) {
	if err := d.shapeRefusal(); err != nil {
		return 0, err
	}
	floor := BudgetFloorSeconds() + d.ProvingAndRelaySeconds
	if d.DeliveryBudgetSeconds < floor || d.DeliveryBudgetSeconds >= 86400 {
		return 0, fmt.Errorf("delivery budget %d s outside %d..86399 s: it must cover inclusion, the %d-block escrow and its variance, and fit in the 24-hour delivery window", d.DeliveryBudgetSeconds, floor, qwid.EscrowDelayBlocks)
	}
	return time.Duration(d.DeliveryBudgetSeconds) * time.Second, nil
}

func (d Deployment) Check(ctx context.Context, b Backend, sale *QwidSale, addr ec.Address) error {
	if _, err := d.Budget(); err != nil {
		return err
	}
	h, err := b.HeaderByNumber(ctx, big.NewInt(0))
	if err != nil {
		return err
	}
	if h.Hash() != d.ChainGenesis {
		return fmt.Errorf("Ethereum genesis mismatch")
	}
	if err := codePin(ctx, b, addr, d.SaleCode); err != nil {
		return err
	}
	if d.Mode == ModeAttested {
		if err := d.attestedPins(ctx, b); err != nil {
			return err
		}
	} else {
		for _, pin := range []struct {
			addr ec.Address
			hash ec.Hash
		}{{d.Bridge, d.BridgeCode}, {d.Client, d.ClientCode}, {d.Verifier, d.VerifierCode}, {d.ProofBackend, d.ProofBackendCode}} {
			if err := codePin(ctx, b, pin.addr, pin.hash); err != nil {
				return err
			}
		}
	}
	opts := &bind.CallOpts{Context: ctx}
	required, err := sale.VoucherRequired(opts)
	if err != nil {
		return err
	}
	if !required {
		return fmt.Errorf("campaign must require recipient vouchers")
	}
	bridge, err := sale.DeliveryBridge(opts)
	if err != nil {
		return err
	}
	if bridge != d.Bridge {
		return fmt.Errorf("unapproved bridge")
	}
	if d.Mode == ModeAttested {
		return d.attestersHoldNoRole(opts, sale)
	}
	for _, link := range []struct {
		parent, child ec.Address
		method        string
	}{{bridge, d.Client, "client()"}, {d.Client, d.Verifier, "verifier()"}, {d.Verifier, d.ProofBackend, "implementation()"}} {
		word, err := readWord(ctx, b, link.parent, link.method)
		if err != nil {
			return err
		}
		if !bytes.Equal(word, ec.LeftPadBytes(link.child.Bytes(), 32)) {
			return fmt.Errorf("unexpected %s", link.method)
		}
	}
	confirmations, err := readWord(ctx, b, d.Bridge, "confirmations()")
	if err != nil {
		return err
	}
	contest, err := readWord(ctx, b, d.Client, "contestInterval()")
	if err != nil {
		return err
	}
	minimum := new(big.Int).Add(new(big.Int).SetBytes(confirmations), big.NewInt(qwid.EscrowDelayBlocks+InclusionAllowanceBlocks))
	minimum.Mul(minimum, big.NewInt(qwid.BlockIntervalSeconds))
	minimum.Add(minimum, new(big.Int).SetBytes(contest))
	minimum.Add(minimum, new(big.Int).SetUint64(d.ProvingAndRelaySeconds))
	if minimum.Cmp(new(big.Int).SetUint64(d.DeliveryBudgetSeconds)) > 0 {
		return fmt.Errorf("delivery budget below minimum of %s seconds", minimum)
	}
	return nil
}

func codePin(ctx context.Context, b Backend, at ec.Address, want ec.Hash) error {
	code, err := b.CodeAt(ctx, at, nil)
	if err != nil {
		return err
	}
	if len(code) == 0 || crypto.Keccak256Hash(code) != want {
		return fmt.Errorf("unapproved runtime code at %s", at)
	}
	return nil
}

// attestedPins: the attested bridge's code, its three attesters in order, its
// delivery account (bytes20, left-aligned) and chain tag.
func (d Deployment) attestedPins(ctx context.Context, b Backend) error {
	if err := codePin(ctx, b, d.Bridge, d.BridgeCode); err != nil {
		return err
	}
	type pin struct {
		method string
		want   []byte
	}
	pins := []pin{{"deliveryAccount()", ec.RightPadBytes(d.DeliveryAccount.Bytes(), 32)}, {"qwidChainTag()", d.ChainTag.Bytes()}}
	for i, a := range d.Attesters {
		pins = append(pins, pin{fmt.Sprintf("attester%d()", i), ec.LeftPadBytes(a.Bytes(), 32)})
	}
	for _, p := range pins {
		word, err := readWord(ctx, b, d.Bridge, p.method)
		if err != nil {
			return err
		}
		if !bytes.Equal(word, p.want) {
			return fmt.Errorf("unexpected %s", p.method)
		}
	}
	return nil
}

// attestersHoldNoRole refuses an attester that is one of the sale's roles -
// owner, pending owner, confirmer, treasury, voucher signer - so the seller
// holds at most its one attester key (review rev-attested-a L-1). The deployer
// is not recorded on chain: Deploy.s.sol refuses it there.
func (d Deployment) attestersHoldNoRole(opts *bind.CallOpts, sale *QwidSale) error {
	for _, role := range []struct {
		name string
		read func(*bind.CallOpts) (ec.Address, error)
	}{{"owner", sale.Owner}, {"pending owner", sale.PendingOwner}, {"confirmer", sale.Confirmer},
		{"treasury", sale.Treasury}, {"voucher signer", sale.VoucherSigner}} {
		holder, err := role.read(opts)
		if err != nil {
			return fmt.Errorf("reading the sale's %s: %w", role.name, err)
		}
		for i, a := range d.Attesters {
			if a == holder {
				return fmt.Errorf("attester%d %s is the sale's %s: the seller holds at most one attester key", i, a, role.name)
			}
		}
	}
	return nil
}

func readWord(ctx context.Context, b Backend, to ec.Address, method string) ([]byte, error) {
	data, err := b.CallContract(ctx, ethereum.CallMsg{To: &to, Data: crypto.Keccak256([]byte(method))[:4]}, nil)
	if err != nil {
		return nil, err
	}
	if len(data) != 32 {
		return nil, fmt.Errorf("invalid %s reply", method)
	}
	return data, nil
}

// Live is the gate before an accept or a delivery: the light client is live
// and uncontested, or, in attested mode, the bridge's code and attesters are
// still the approved ones on this (witness) endpoint.
func (d Deployment) Live(ctx context.Context, b Backend) error {
	if d.Mode == ModeAttested {
		return d.attestedPins(ctx, b)
	}
	word, err := readWord(ctx, b, d.Client, "isLive()")
	if err != nil {
		return err
	}
	if new(big.Int).SetBytes(word).Cmp(big.NewInt(1)) != 0 {
		return fmt.Errorf("delivery proof client is stale or contested")
	}
	return nil
}

// CheckDelivery compares the exact order against an independent finalized
// Ethereum view immediately before signing the native transfer.
func (d Deployment) CheckDelivery(ctx context.Context, b Backend, sale *QwidSale, id uint64, to [20]byte, amount int64, intent [32]byte) error {
	return d.checkOrder(ctx, b, sale, id, to, amount, intent, RefundTimeoutSeconds-d.DeliveryBudgetSeconds)
}

// CheckConfirmation uses the same witness up to the confirmation deadline,
// REFUND_TIMEOUT + PROOF_GRACE. The delivery time budget applies only before
// sending native QWD.
func (d Deployment) CheckConfirmation(ctx context.Context, b Backend, sale *QwidSale, id uint64, to [20]byte, amount int64, intent, txHash [32]byte, saleAddress, confirmer ec.Address) error {
	if err := d.checkOrder(ctx, b, sale, id, to, amount, intent, RefundTimeoutSeconds+ProofGraceSeconds); err != nil {
		return err
	}
	abi, err := QwidSaleMetaData.GetAbi()
	if err != nil {
		return err
	}
	data, err := abi.Pack("confirm", new(big.Int).SetUint64(id), txHash)
	if err != nil {
		return err
	}
	_, err = b.CallContract(ctx, ethereum.CallMsg{From: confirmer, To: &saleAddress, Data: data}, nil)
	return err
}

// checkOrder: the order as accepted, at the witness's finalized block and
// head, at least WITHDRAWAL_PERIOD and less than end seconds after its
// creation.
func (d Deployment) checkOrder(ctx context.Context, b Backend, sale *QwidSale, id uint64, to [20]byte, amount int64, intent [32]byte, end uint64) error {
	if err := d.Live(ctx, b); err != nil {
		return err
	}
	fin, err := b.HeaderByNumber(ctx, big.NewInt(int64(rpc.FinalizedBlockNumber)))
	if err != nil {
		return err
	}
	now, err := b.HeaderByNumber(ctx, nil)
	if err != nil {
		return err
	}
	// An operator refund may already be visible at the head and still be
	// absent at finalized. Use the same block for both fields at each level.
	order := new(big.Int).SetUint64(id)
	var created uint64
	for i, hash := range []ec.Hash{fin.Hash(), now.Hash()} {
		opts := &bind.CallOpts{Context: ctx, BlockHash: hash}
		p, err := sale.Purchases(opts, order)
		if err != nil {
			return err
		}
		accepted, err := sale.AcceptIntent(opts, order)
		if err != nil {
			return err
		}
		if p.Status != StatusAccepted || p.Qwid != to || int64(p.QwdAmount) != amount || intent != accepted {
			return fmt.Errorf("independent Ethereum view disagrees on purchase %d", id)
		}
		if i > 0 && created != p.CreatedAt {
			return fmt.Errorf("purchase %d creation time changed", id)
		}
		created = p.CreatedAt
	}
	if now.Time < created || now.Time-created < WithdrawalPeriodSeconds || now.Time-created >= end {
		return fmt.Errorf("purchase %d outside measured delivery window", id)
	}
	return nil
}
