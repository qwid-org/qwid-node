package eth

import (
	"context"
	"fmt"
	"math/big"
	"slices"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	ec "github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/rpc"
)

// AttestedOrder is what an attester approves for a purchase besides the QWID
// transaction hash: the arguments QwidSale.confirm passes to the bridge's
// isSettled, and the bridge's delivery account and chain tag, which the
// attester's node must show - the manifest's, pinned against the bridge.
type AttestedOrder struct {
	ID               uint64
	Recipient        [20]byte
	Amount           uint64
	EarliestDelivery uint64 // createdAt + WITHDRAWAL_PERIOD
	SettleDeadline   uint64 // createdAt + REFUND_TIMEOUT
	DeliveryAccount  [20]byte
	ChainTag         [32]byte
}

// AttestedOrder checks the deployment (Check) and reads purchase id for
// attester at Ethereum's finalized block, from the sale and the code-pinned
// bridge. The attester must be one of the manifest's, the bridge bound to the
// sale, the purchase Accepted. The delivery account and chain tag are the
// manifest's: the bridge puts its own immutables into the statement, so an
// endpoint answering others would make the attester check another
// deployment's delivery (review rev-attested-bot finding 5). Nothing comes
// from the caller but the id.
func (d Deployment) AttestedOrder(ctx context.Context, b Backend, saleAddr, attester ec.Address, id uint64) (AttestedOrder, error) {
	sale, err := NewQwidSale(saleAddr, b)
	if err != nil {
		return AttestedOrder{}, err
	}
	if err := d.Check(ctx, b, sale, saleAddr); err != nil {
		return AttestedOrder{}, err
	}
	return d.attestedOrder(ctx, b, saleAddr, attester, id)
}

// attestedOrder is AttestedOrder without Check (tests run it on a campaign
// without vouchers).
func (d Deployment) attestedOrder(ctx context.Context, b Backend, saleAddr, attester ec.Address, id uint64) (AttestedOrder, error) {
	if d.Mode != ModeAttested {
		return AttestedOrder{}, fmt.Errorf("deployment mode %q has no attesters", d.Mode)
	}
	if !slices.Contains(d.Attesters, attester) {
		return AttestedOrder{}, fmt.Errorf("key %s is not one of the deployment's attesters", attester)
	}
	if err := d.Live(ctx, b); err != nil {
		return AttestedOrder{}, err
	}
	fin, err := b.HeaderByNumber(ctx, big.NewInt(int64(rpc.FinalizedBlockNumber)))
	if err != nil {
		return AttestedOrder{}, err
	}
	opts := &bind.CallOpts{Context: ctx, BlockHash: fin.Hash()}
	bridge, err := NewQwidAttestedBridge(d.Bridge, b)
	if err != nil {
		return AttestedOrder{}, err
	}
	if bound, err := bridge.SaleContract(opts); err != nil || bound != saleAddr {
		return AttestedOrder{}, fmt.Errorf("the bridge serves sale %s, not %s (%v)", bound, saleAddr, err)
	}
	sale, err := NewQwidSale(saleAddr, b)
	if err != nil {
		return AttestedOrder{}, err
	}
	p, err := sale.Purchases(opts, new(big.Int).SetUint64(id))
	if err != nil {
		return AttestedOrder{}, err
	}
	if p.Status != StatusAccepted {
		return AttestedOrder{}, fmt.Errorf("purchase %d has status %d at Ethereum's finalized block, not Accepted", id, p.Status)
	}
	return AttestedOrder{ID: id, Recipient: p.Qwid, Amount: p.QwdAmount,
		EarliestDelivery: p.CreatedAt + WithdrawalPeriodSeconds, SettleDeadline: p.CreatedAt + RefundTimeoutSeconds,
		DeliveryAccount: d.DeliveryAccount, ChainTag: d.ChainTag}, nil
}

// Approve sends auth's approval of o's statement with txHash and waits for a
// successful receipt. The same approval runs as an eth_call first: one that
// would revert (already approved, not an attester, a malformed statement)
// sends nothing.
func (d Deployment) Approve(ctx context.Context, b Backend, auth *bind.TransactOpts, o AttestedOrder, txHash [32]byte) (ec.Hash, error) {
	spec, err := QwidAttestedBridgeMetaData.GetAbi()
	if err != nil {
		return ec.Hash{}, err
	}
	id := new(big.Int).SetUint64(o.ID)
	data, err := spec.Pack("approve", id, txHash, o.Recipient, o.Amount, o.EarliestDelivery, o.SettleDeadline)
	if err != nil {
		return ec.Hash{}, err
	}
	if _, err := b.CallContract(ctx, ethereum.CallMsg{From: auth.From, To: &d.Bridge, Data: data}, nil); err != nil {
		return ec.Hash{}, fmt.Errorf("approve would revert, nothing sent: %w", err)
	}
	bridge, err := NewQwidAttestedBridge(d.Bridge, b)
	if err != nil {
		return ec.Hash{}, err
	}
	opts := *auth
	opts.Context = ctx
	tx, err := bridge.Approve(&opts, id, txHash, o.Recipient, o.Amount, o.EarliestDelivery, o.SettleDeadline)
	if err != nil {
		return ec.Hash{}, fmt.Errorf("approve: %w", err)
	}
	r, err := bind.WaitMined(ctx, b, tx)
	if err != nil {
		return tx.Hash(), fmt.Errorf("approve %s: %w", tx.Hash().Hex(), err)
	}
	if r.Status != types.ReceiptStatusSuccessful {
		return tx.Hash(), fmt.Errorf("approve %s: %w", tx.Hash().Hex(), errReverted)
	}
	return tx.Hash(), nil
}
