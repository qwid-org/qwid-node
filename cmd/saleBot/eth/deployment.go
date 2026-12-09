package eth

import (
	"bytes"
	"context"
	"fmt"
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

// Deployment pins deployed runtime code, including Solidity immutables.
// Approve these hashes from an independent build of the campaign contracts.
type Deployment struct {
	SaleCode, BridgeCode, ClientCode, VerifierCode, ProofBackendCode ec.Hash
	Bridge, Client, Verifier, ProofBackend                           ec.Address
	ChainGenesis                                                     ec.Hash
	DeliveryBudgetSeconds                                            uint64
	ProvingAndRelaySeconds                                           uint64
}

func (d Deployment) Budget() (time.Duration, error) {
	if d.ProvingAndRelaySeconds == 0 || d.ProvingAndRelaySeconds >= 86400 || d.DeliveryBudgetSeconds < uint64(qwid.EscrowDelayBlocks*common.BlockTimeInterval)+d.ProvingAndRelaySeconds || d.DeliveryBudgetSeconds >= 86400 {
		return 0, fmt.Errorf("measured delivery budget must fit in the 24-hour delivery window")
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
	for _, pin := range []struct {
		addr ec.Address
		hash ec.Hash
	}{{addr, d.SaleCode}, {d.Bridge, d.BridgeCode}, {d.Client, d.ClientCode}, {d.Verifier, d.VerifierCode}, {d.ProofBackend, d.ProofBackendCode}} {
		code, err := b.CodeAt(ctx, pin.addr, nil)
		if err != nil {
			return err
		}
		if len(code) == 0 || crypto.Keccak256Hash(code) != pin.hash {
			return fmt.Errorf("unapproved runtime code at %s", pin.addr)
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
	minimum := new(big.Int).Add(new(big.Int).SetBytes(confirmations), big.NewInt(qwid.EscrowDelayBlocks))
	minimum.Mul(minimum, big.NewInt(common.BlockTimeInterval))
	minimum.Add(minimum, new(big.Int).SetBytes(contest))
	minimum.Add(minimum, new(big.Int).SetUint64(d.ProvingAndRelaySeconds))
	if minimum.Cmp(new(big.Int).SetUint64(d.DeliveryBudgetSeconds)) > 0 {
		return fmt.Errorf("delivery budget below minimum of %s seconds", minimum)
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

func (d Deployment) Live(ctx context.Context, b Backend) error {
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
	return d.checkOrder(ctx, b, sale, id, to, amount, intent, d.DeliveryBudgetSeconds)
}

// CheckConfirmation uses the same witness up to the confirmation deadline.
// The delivery time budget applies only before sending native QWD.
func (d Deployment) CheckConfirmation(ctx context.Context, b Backend, sale *QwidSale, id uint64, to [20]byte, amount int64, intent, txHash [32]byte, saleAddress, confirmer ec.Address) error {
	if err := d.checkOrder(ctx, b, sale, id, to, amount, intent, 0); err != nil {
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

func (d Deployment) checkOrder(ctx context.Context, b Backend, sale *QwidSale, id uint64, to [20]byte, amount int64, intent [32]byte, reserve uint64) error {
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
	if now.Time < created || now.Time-created < 14*86400 || now.Time-created >= 15*86400-reserve {
		return fmt.Errorf("purchase %d outside measured delivery window", id)
	}
	return nil
}
