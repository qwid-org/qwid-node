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
)

// Deployment pins deployed runtime code, including Solidity immutables.
// Approve these hashes from an independent build of the campaign contracts.
type Deployment struct {
	SaleCode, BridgeCode, ClientCode, VerifierCode, ProofBackendCode ec.Hash
	Bridge, Client, Verifier, ProofBackend                           ec.Address
	ChainGenesis                                                     ec.Hash
	DeliveryBudgetSeconds                                            uint64
}

func (d Deployment) Budget() (time.Duration, error) {
	if d.DeliveryBudgetSeconds == 0 || d.DeliveryBudgetSeconds >= 86400 {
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
	if now.Time < created || now.Time-created < 14*86400 || now.Time-created >= 15*86400-d.DeliveryBudgetSeconds {
		return fmt.Errorf("purchase %d outside measured delivery window", id)
	}
	return nil
}
