package genesis

import (
	"encoding/hex"
	"github.com/qwid-org/qwid-node/account"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// signableConfig is a config whose operator holds opFirst and opSecond, with one genesis
// transaction to recipient.
func signableConfig(t *testing.T, opFirst, opSecond string, recipient common.Address) Genesis {
	t.Helper()
	op := keyPair{first: opFirst, second: opSecond, id: identityOfHex(t, opFirst, opSecond)}
	g := identityConfig(op)
	g.Transactions = []GenesisTransactions{{Account: recipient.GetHex(), Amount: 1_000, DelegatedAccount: 1}}
	g.MessageInitialization = common.GetByteInt32(g.MaxMessageSizeBytes) // the pinned config's is not a valid pair
	return g
}

// SignConfig refuses at signing time what the node refuses at start: a
// genesis transaction that does not verify as InitGenesis verifies it - here
// one paying a reserved-range address (a number in the first two bytes, zeros
// after), which the node's verification routes to the DEX parser.
func TestSignConfigRefusesWhatTheNodeRefuses(t *testing.T) {
	logger.InitLogger()
	w := genesisTestWallet(t)
	first, second := hex.EncodeToString(w.Account1.PublicKey.GetBytes()), hex.EncodeToString(w.Account2.PublicKey.GetBytes())

	common.ClearChainTagForTest(t)
	reserved := common.GetDelegatedAccountAddress(0x2E01)
	g := signableConfig(t, first, second, reserved)
	if _, err := SignConfig(&g, w); err == nil || !strings.Contains(err.Error(), "transactions[0]") {
		t.Fatalf("a genesis transaction to a reserved address was signed: %v", err)
	}

	common.ClearChainTagForTest(t)
	ordinary := common.IdentityAddress(common.Address{ByteValue: [common.AddressLength]byte{7}}, common.Address{ByteValue: [common.AddressLength]byte{8}})
	g = signableConfig(t, first, second, ordinary)
	if _, err := SignConfig(&g, w); err != nil {
		t.Fatalf("a config the node accepts was refused: %v", err)
	}

	// A signature that is not the operator's (here: another config's) does
	// not verify as the node verifies it.
	common.ClearChainTagForTest(t)
	h := signableConfig(t, first, second, ordinary)
	h.Transactions[0].Amount++
	if _, err := SignConfig(&h, w); err != nil {
		t.Fatal(err)
	}
	common.ClearChainTagForTest(t)
	h.Transactions[0].Signature = g.Transactions[0].Signature
	h.Signature = "" // the header is not what this checks
	op, _, err := deriveGenesisIdentities(h)
	if err != nil {
		t.Fatal(err)
	}
	if err := applyGenesisParams(h); err != nil {
		t.Fatal(err)
	}
	if err := verifyAsNode(h, op); err == nil {
		t.Fatal("a genesis transaction signature over another transaction passed the node's check")
	}
}

func TestGenesisSignerChecksPoliciesOnFreshState(t *testing.T) {
	logger.InitLogger()
	w := genesisTestWallet(t)
	common.ClearChainTagForTest(t)
	t.Cleanup(account.SnapshotStateForTest())
	me := common.IdentityAddress(common.Address{ByteValue: [common.AddressLength]byte{21}}, common.Address{ByteValue: [common.AddressLength]byte{22}})
	account.SetAccountForTest(account.Account{Address: me.ByteValue, Balance: 9, TransactionDelay: 720})
	g := signableConfig(t, hex.EncodeToString(w.Account1.PublicKey.GetBytes()), hex.EncodeToString(w.Account2.PublicKey.GetBytes()), me)
	g.Transactions[0].EscrowTransactionsDelay = 720
	if _, err := SignConfig(&g, w); err != nil {
		t.Fatal(err)
	}
	if got := account.GetAccount(me.ByteValue, 0); got.Balance != 9 || got.TransactionDelay != 720 {
		t.Fatalf("signer changed ambient state: %+v", got)
	}
}
