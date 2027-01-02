package index

import (
	"os"
	"testing"

	"github.com/qwid-org/qwid-node/cmd/api/node"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

func TestMain(m *testing.M) {
	if err := common.SetChainTag([32]byte{1}); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

func addr(b byte) common.Address {
	var a common.Address
	a.ByteValue[0], a.ByteValue[19] = 0xA0, b
	return a
}

// transfer is a plain transfer of amount from sender s to recipient r.
func transfer(s, r byte, amount int64) transactionsDefinition.Transaction {
	tx := transactionsDefinition.EmptyTransaction()
	tx.TxParam.Sender = addr(s)
	tx.TxData.Recipient = addr(r)
	tx.TxData.Amount = amount
	return tx
}

func TestClassify(t *testing.T) {
	with := func(f func(*transactionsDefinition.Transaction)) transactionsDefinition.Transaction {
		tx := transfer(1, 2, 5)
		f(&tx)
		return tx
	}
	cases := []struct {
		name string
		tx   transactionsDefinition.Transaction
		want Kind
	}{
		{"plain transfer", transfer(1, 2, 5), KindTransfer},
		{"stake", with(func(tx *transactionsDefinition.Transaction) {
			tx.TxData.Recipient = common.GetDelegatedAccountAddress(3)
		}), KindStaking},
		{"account 512, no DEX operation", with(func(tx *transactionsDefinition.Transaction) {
			tx.TxData.Recipient = common.GetDelegatedAccountAddress(512)
		}), KindOther},
		{"account 512 with data", with(func(tx *transactionsDefinition.Transaction) {
			tx.TxData.Recipient, tx.TxData.OptData = common.GetDelegatedAccountAddress(512), make([]byte, 8)
		}), KindOther},
		{"reward withdrawal", with(func(tx *transactionsDefinition.Transaction) {
			tx.TxData.Recipient = common.GetDelegatedAccountAddress(300)
		}), KindStaking},
		{"lock to an ordinary address", with(func(tx *transactionsDefinition.Transaction) {
			tx.TxData.LockedAmount, tx.TxData.ReleasePerBlock = 5, 1
			tx.TxData.DelegatedAccountForLocking = common.GetDelegatedAccountAddress(3)
		}), KindStaking},
		{"vouched registration", with(func(tx *transactionsDefinition.Transaction) { tx.TxData.Recipient = common.KeyRegisterAddress }), KindRegistration},
		{"commitment registration", with(func(tx *transactionsDefinition.Transaction) { tx.TxData.Recipient = common.RecoveryCommitAddress }), KindRegistration},
		{"recovery bind", with(func(tx *transactionsDefinition.Transaction) { tx.TxData.Recipient = common.RecoveryBindAddress }), KindRecovery},
		{"recovery reveal", with(func(tx *transactionsDefinition.Transaction) { tx.TxData.Recipient = common.RecoveryRevealAddress }), KindRecovery},
		{"approval", with(func(tx *transactionsDefinition.Transaction) {
			tx.TxParam.MultiSignTx = common.Hash{9}
			tx.TxData.Amount = 0
		}), KindApproval},
		{"escrow cancellation", with(func(tx *transactionsDefinition.Transaction) {
			tx.TxData.Recipient, tx.TxData.Amount = tx.TxParam.Sender, 0
			tx.TxData.OptData = transactionsDefinition.CancellationOptData(common.Hash{7})
		}), KindOther},
		{"policy cancel", with(func(tx *transactionsDefinition.Transaction) {
			tx.TxData.Recipient, tx.TxData.Amount = tx.TxParam.Sender, 0
			tx.TxData.OptData = common.PolicyCancelMarker
		}), KindOther},
		{"policy", with(func(tx *transactionsDefinition.Transaction) {
			tx.TxData.Recipient, tx.TxData.Amount = tx.TxParam.Sender, 0
			tx.TxData.EscrowTransactionsDelay = 10
		}), KindOther},
		{"contract call", with(func(tx *transactionsDefinition.Transaction) { tx.TxData.OptData = []byte{1, 2, 3, 4} }), KindContract},
		{"deployment", with(func(tx *transactionsDefinition.Transaction) {
			tx.TxData.Recipient = common.EmptyAddress()
			tx.TxData.OptData = []byte{0x60}
		}), KindContract},
	}
	for _, c := range cases {
		if got := Classify(c.tx); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestCredits(t *testing.T) {
	if !Credits(transfer(1, 2, 5)) {
		t.Error("a plain transfer must credit")
	}
	if Credits(transfer(1, 1, 5)) {
		t.Error("a transfer to the sender itself must not credit")
	}
	if Credits(transfer(1, 2, 0)) {
		t.Error("a transfer of nothing must not credit")
	}
	call := transfer(1, 2, 5)
	call.TxData.OptData = []byte{1}
	if Credits(call) {
		t.Error("a contract call with an amount must not credit")
	}
	lock := transfer(1, 2, 5)
	lock.TxData.LockedAmount, lock.TxData.ReleasePerBlock = 5, 1
	if Credits(lock) {
		t.Error("a lock paid to an ordinary address must not credit")
	}
}

func TestNames(t *testing.T) {
	a := transfer(1, 2, 0)
	a.TxParam.MultiSignTx = common.Hash{9}
	if n, ok := Names(a); !ok || n != [32]byte{9} {
		t.Error("an approval names its multisig transaction")
	}
	c := transfer(1, 1, 0)
	c.TxData.OptData = transactionsDefinition.CancellationOptData(common.Hash{7})
	if n, ok := Names(c); !ok || n != [32]byte{7} {
		t.Error("a cancellation names its target")
	}
	if _, ok := Names(transfer(1, 2, 5)); ok {
		t.Error("a transfer names nothing")
	}
}

func TestStateOf(t *testing.T) {
	want := map[node.Location]State{
		node.LocMain: StatePending, node.LocPoolDB: StatePending,
		node.LocConfEscrow: StateHeld, node.LocConfMulti: StateHeld,
		node.LocMemEscrow: StateHeld, node.LocMemMulti: StateHeld,
		node.LocConfirmed: StateConfirmed,
		node.LocCancelled: StateCancelled, node.LocExpired: StateExpired,
		node.LocUnknown: StateUnknown,
	}
	if len(want) != 10 {
		t.Fatal("ten locations")
	}
	for loc, st := range want {
		if got := StateOf(loc); got != st {
			t.Errorf("%q: %q, want %q", loc, got, st)
		}
	}
}
