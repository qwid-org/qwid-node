package genesis

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/pubkeys"
)

// A genesis transaction that carries BOTH keys of its recipient registers
// them at height 0, as a staking entry's are: the recipient holds a way out
// of a broken scheme from the first block, without staking anything.
func TestGenesisTransactionWithBothKeysRegistersItsRecipient(t *testing.T) {
	logger.InitLogger()
	withTempRegistry(t)
	op, payee := newKeyPair(t), newKeyPair(t)
	g := identityConfig(op)
	g.Transactions = []GenesisTransactions{{Account: payee.id.GetHex(), Amount: 7, PubKey: payee.first, PubKey2: payee.second}}

	owners, err := RegisteredKeyOwners(g)
	if err != nil {
		t.Fatal(err)
	}
	named := 0
	for _, owner := range owners {
		if owner == payee.id.ByteValue {
			named++
		}
	}
	if named != 2 {
		t.Fatalf("genesis names %d keys of the paid identity, want its two", named)
	}

	_, ids, err := deriveGenesisIdentities(g)
	if err != nil {
		t.Fatal(err)
	}
	if err := registerGenesisTransactionIdentities(g, ids); err != nil {
		t.Fatal(err)
	}
	if !mustRead(pubkeys.HasOperatorKeysAsOf(payee.id, common.SigName(), common.SigName2(), 0)) {
		t.Fatal("the paid identity does not hold both keys as of block 0")
	}
	if err := pubkeys.KeyListsNameTheirOwner(); err != nil {
		t.Fatal(err)
	}
}

func TestGenesisTransactionKeysMustMakeItsAccount(t *testing.T) {
	op, payee, other := newKeyPair(t), newKeyPair(t), newKeyPair(t)
	mixed := identityOfHex(t, op.first, other.second)
	for name, c := range map[string]struct {
		tx   GenesisTransactions
		want string
	}{
		"another account": {GenesisTransactions{Account: other.id.GetHex(), Amount: 7, PubKey: payee.first, PubKey2: payee.second}, "is not the identity"},
		"second key only": {GenesisTransactions{Account: payee.id.GetHex(), Amount: 7, PubKey2: payee.second}, "pub_key_2 without pub_key"},
		"operator's key":  {GenesisTransactions{Account: mixed.GetHex(), Amount: 7, PubKey: op.first, PubKey2: other.second}, "one key belongs to one identity"},
	} {
		g := identityConfig(op)
		g.Transactions = []GenesisTransactions{c.tx}
		if _, _, err := deriveGenesisIdentities(g); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want a refusal naming %q", name, err, c.want)
		}
	}
	// pub_key alone stays what it was: ignored, no key registered.
	g := identityConfig(op)
	g.Transactions = []GenesisTransactions{{Account: payee.id.GetHex(), Amount: 7, PubKey: payee.first}}
	owners, err := RegisteredKeyOwners(g)
	if err != nil {
		t.Fatal(err)
	}
	for _, owner := range owners {
		if owner == payee.id.ByteValue {
			t.Fatal("a genesis transaction with pub_key alone registered a key")
		}
	}
}
