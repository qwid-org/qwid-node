package node

import (
	"fmt"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/rpc/contractreply"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

// Throttled is n with at most slots calls running at once; a call that
// finds none free within wait answers ErrNoAnswer (the routes' 503) without
// reaching the node.
//
// Audit 2026-12-15 S9: the indexer and every public read share ONE RPC
// connection, on which the node reads four requests at a time. Public reads
// alone could keep all four busy, the indexer's calls timed out and the
// deposit feed fell behind. The routes get a Throttled client of fewer
// slots than that; the indexer keeps the plain one, so what the throttle
// leaves is always its own.
func Throttled(n Node, slots int, wait time.Duration) Node {
	return &throttled{n: n, sem: make(chan struct{}, slots), wait: wait}
}

// PublicCallSlots is the number of node calls the public routes may have in
// flight: half of the four the node reads per connection.
const PublicCallSlots = 2

type throttled struct {
	n    Node
	sem  chan struct{}
	wait time.Duration
}

func (t *throttled) take(what string) (release func(), err error) {
	select {
	case t.sem <- struct{}{}:
		return func() { <-t.sem }, nil
	default:
	}
	timer := time.NewTimer(t.wait)
	defer timer.Stop()
	select {
	case t.sem <- struct{}{}:
		return func() { <-t.sem }, nil
	case <-timer.C:
		return nil, fmt.Errorf("%w: %s not asked - too many requests are reading the node", ErrNoAnswer, what)
	}
}

func (t *throttled) Tip() (v Tip, err error) {
	done, err := t.take("TIPS")
	if err != nil {
		return v, err
	}
	defer done()
	return t.n.Tip()
}

func (t *throttled) Block(height int64) (b blocks.Block, found bool, err error) {
	done, err := t.take("block")
	if err != nil {
		return b, false, err
	}
	defer done()
	return t.n.Block(height)
}

func (t *throttled) BlockHash(height int64) (h [32]byte, found bool, err error) {
	done, err := t.take("BHAT")
	if err != nil {
		return h, false, err
	}
	defer done()
	return t.n.BlockHash(height)
}

func (t *throttled) Tx(hash [32]byte) (l Location, tx transactionsDefinition.Transaction, err error) {
	done, err := t.take("transaction")
	if err != nil {
		return l, tx, err
	}
	defer done()
	return t.n.Tx(hash)
}

func (t *throttled) Credit(hash [32]byte) (c Credit, found bool, err error) {
	done, err := t.take("CRED")
	if err != nil {
		return c, false, err
	}
	defer done()
	return t.n.Credit(hash)
}

func (t *throttled) Void(hash [32]byte) (height int64, found bool, err error) {
	done, err := t.take("VOID")
	if err != nil {
		return 0, false, err
	}
	defer done()
	return t.n.Void(hash)
}

func (t *throttled) Account(addr [20]byte) (a account.Account, sent, received int64, err error) {
	done, err := t.take("account")
	if err != nil {
		return a, 0, 0, err
	}
	defer done()
	return t.n.Account(addr)
}

func (t *throttled) Keys(identity [20]byte, keyIDs [][20]byte) (k wallet.RegisteredKeys, err error) {
	done, err := t.take("PUBA")
	if err != nil {
		return k, err
	}
	defer done()
	return t.n.Keys(identity, keyIDs)
}

func (t *throttled) ChainTag() (tag [32]byte, err error) {
	done, err := t.take("CHTG")
	if err != nil {
		return tag, err
	}
	defer done()
	return t.n.ChainTag()
}

func (t *throttled) Schemes() (primary, secondary Scheme, err error) {
	done, err := t.take("ENCR")
	if err != nil {
		return primary, secondary, err
	}
	defer done()
	return t.n.Schemes()
}

// Submit waits like every other call. Without a slot nothing is sent; the
// error is ErrNoAnswer, which the submit route answers as "outcome unknown"
// - the safe side: the client sends the same bytes again, never new ones.
func (t *throttled) Submit(raw []byte) error {
	done, err := t.take("TRAN")
	if err != nil {
		return err
	}
	defer done()
	return t.n.Submit(raw)
}

func (t *throttled) Validators() ([]Validator, error) {
	done, err := t.take("VALS")
	if err != nil {
		return nil, err
	}
	defer done()
	return t.n.Validators()
}

func (t *throttled) Positions(addr [20]byte) ([]account.StakingPosition, error) {
	done, err := t.take("ACCS")
	if err != nil {
		return nil, err
	}
	defer done()
	return t.n.Positions(addr)
}

func (t *throttled) Stakers(id int, after [20]byte, limit int) (rows []account.StakerRow, more bool, err error) {
	done, err := t.take("STKR")
	if err != nil {
		return nil, false, err
	}
	defer done()
	return t.n.Stakers(id, after, limit)
}

func (t *throttled) ReadContract(contract [20]byte, data []byte) (r contractreply.Reply, err error) {
	done, err := t.take("CVEW")
	if err != nil {
		return r, err
	}
	defer done()
	return t.n.ReadContract(contract, data)
}

func (t *throttled) Simulate(sender, recipient [20]byte, amount, nonce int64, data []byte) (r contractreply.Reply, err error) {
	done, err := t.take("SIMU")
	if err != nil {
		return r, err
	}
	defer done()
	return t.n.Simulate(sender, recipient, amount, nonce, data)
}
