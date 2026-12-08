package account

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

func fillAccounts(n int) AccountsType {
	at := AccountsType{AllAccounts: map[[common.AddressLength]byte]Account{}}
	for i := 0; i < n; i++ {
		var a [common.AddressLength]byte
		a[0] = byte(i)
		a[1] = byte(i >> 8)
		at.AllAccounts[a] = Account{
			Address: a, Balance: int64(i+1) * 1_000_000,
			MultiSignAddresses: [][common.AddressLength]byte{},
			TransactionsSender: []common.Hash{}, TransactionsRecipient: []common.Hash{},
		}
	}
	at.Height = 100
	return at
}

func TestAccountsTypeMarshalIsByteDeterministic(t *testing.T) {
	at := fillAccounts(64)
	m1 := at.Marshal()
	m2 := at.Marshal()
	if !bytes.Equal(m1, m2) {
		t.Fatal("same account state has different snapshot bytes")
	}
	// Whatever the wire bytes, Unmarshal must reconstruct the same STATE.
	var decoded AccountsType
	if err := decoded.Unmarshal(m1); err != nil {
		t.Fatalf("Unmarshal(m1): %v", err)
	}
	if len(decoded.AllAccounts) != len(at.AllAccounts) {
		t.Fatalf("decoded %d accounts, want %d", len(decoded.AllAccounts), len(at.AllAccounts))
	}
	for a, acc := range at.AllAccounts {
		d, ok := decoded.AllAccounts[a]
		if !ok {
			t.Fatalf("account %v lost in round-trip", a)
		}
		if d.Balance != acc.Balance {
			t.Fatalf("account %v balance %d != %d", a, d.Balance, acc.Balance)
		}
	}
	// Round-trip again from the OTHER marshal: must also decode to the same state.
	var decoded2 AccountsType
	if err := decoded2.Unmarshal(m2); err != nil {
		t.Fatalf("Unmarshal(m2): %v", err)
	}
	for a, acc := range at.AllAccounts {
		d, ok := decoded2.AllAccounts[a]
		if !ok || d.Balance != acc.Balance {
			t.Fatalf("account %v diverged decoding m2", a)
		}
	}
}
