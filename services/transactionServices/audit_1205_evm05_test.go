package transactionServices

import (
	"bytes"
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Audit 2026-12-05 EVM-05: the pool does not hold a DEX order naming a
// contract that is not a registered token; execution would skip it.
func TestDexOrderForUnregisteredContractRefusedAtAdmission(t *testing.T) {
	sender := admitAddr(0x51)
	blocks.InitStateDB()
	withAdmissionState(t, map[common.Address]int64{sender: 1_000_000_000_000})
	token := admitAddr(0x52)
	order := func(nonce int64) transactionsDefinition.Transaction {
		tx := transactionsDefinition.Transaction{
			TxParam:         transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: sender, SendingTime: 1, Nonce: nonce},
			TxData:          transactionsDefinition.TxData{Recipient: common.GetDelegatedAccountAddress(512 + 3), OptData: common.GetByteInt64(100)},
			ContractAddress: token,
			Height:          common.GetHeight(), GasPrice: 1, GasUsage: 100_000,
		}
		_ = tx.CalcHashAndSet()
		return tx
	}

	if got := admitVerified(order(1)); got != refusedDexToken {
		t.Fatalf("a DEX order naming an unregistered contract was answered %v", got)
	}
	blocks.StateMutex.Lock()
	blocks.State.RegisterNewToken(token, "T", "T", 8, 0)
	err := blocks.State.Persist(blocks.State.Height()+1, nil, nil) // as every applied block does
	blocks.StateMutex.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if got := admitVerified(order(2)); got != admitted {
		t.Fatalf("a DEX order naming a registered token was answered %v", got)
	}
}

// faultyRecordBackend fails the read of one key.
type faultyRecordBackend struct {
	stateDB.Backend
	key   []byte
	reads int
}

func (f *faultyRecordBackend) GetOptional(key []byte) ([]byte, bool, error) {
	if bytes.Equal(key, f.key) {
		f.reads++
		return nil, false, errors.New("injected read fault")
	}
	return f.Backend.GetOptional(key)
}

// Stage 2D ruling 1, admission: a DEX order whose token record cannot be read
// is refused as this node's local fault - not as the order's, and not as a
// failure the source is charged for (only refusedSignature can lead to a
// charge); nothing is pooled, and the same order is admitted once the fault
// is gone.
func TestTokenLookupFaultIsLocal(t *testing.T) {
	sender := admitAddr(0x53)
	withAdmissionState(t, map[common.Address]int64{sender: 1_000_000_000_000})
	token := admitAddr(0x54)
	// A registered token, persisted in a memory backend.
	mem := stateDB.NewMemBackend()
	good, err := stateDB.OpenStateDB(mem)
	if err != nil {
		t.Fatal(err)
	}
	if err := good.RegisterNewToken(token, "T", "T", 8, 0); err != nil {
		t.Fatal(err)
	}
	if err := good.Persist(1, nil, nil); err != nil {
		t.Fatal(err)
	}

	order := transactionsDefinition.Transaction{
		TxParam:         transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: sender, SendingTime: 1, Nonce: 1},
		TxData:          transactionsDefinition.TxData{Recipient: common.GetDelegatedAccountAddress(512 + 3), OptData: common.GetByteInt64(100)},
		ContractAddress: token,
		Height:          common.GetHeight(), GasPrice: 1, GasUsage: 100_000,
	}
	_ = order.CalcHashAndSet()
	recordKey := append(append([]byte{}, common.EVMRecordDBPrefix[:]...), token.GetBytes()...)

	// The persisted state reopened over a backend failing the token's record.
	fb := &faultyRecordBackend{Backend: mem, key: recordKey}
	open := func(b stateDB.Backend) {
		restore := blocks.WrapStateBackendForTest(func(stateDB.Backend) stateDB.Backend { return b })
		defer restore()
		blocks.InitStateDB()
	}
	t.Cleanup(func() { open(stateDB.NewMemBackend()) }) // not the database, which closes with this test
	open(fb)
	account.SetAccountForTest(account.Account{Address: sender.ByteValue, Balance: 1_000_000_000_000})

	if got := admitVerified(order); got != refusedLocalFault {
		t.Fatalf("a DEX order whose token lookup failed was answered %v, want refusedLocalFault", got)
	}
	if fb.reads == 0 {
		t.Fatal("the faulty key was never read")
	}
	if transactionsPool.PoolsTx.TransactionExists(order.Hash.GetBytes()) {
		t.Fatal("the order was pooled")
	}

	open(mem)
	account.SetAccountForTest(account.Account{Address: sender.ByteValue, Balance: 1_000_000_000_000})
	if got := admitVerified(order); got != admitted {
		t.Fatalf("the order is not admitted once the fault is gone: %v", got)
	}
}
