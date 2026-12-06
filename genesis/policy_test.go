package genesis

import (
	"encoding/hex"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Stage 2C, spec section 4 (Task 6): a genesis transaction's policy fields
// make its RECIPIENT an escrow or multisig account, in force from height 0.

func policyHot() common.Address {
	return common.IdentityAddress(common.Address{ByteValue: [common.AddressLength]byte{7}}, common.Address{ByteValue: [common.AddressLength]byte{8}})
}

func TestGenesisPolicyMakesTheRecipientEscrowFromHeightZero(t *testing.T) {
	logger.InitLogger()
	withTempRegistry(t)
	transactionsPool.InitPermanentTrie()
	savedStaking, savedAccounts := account.StakingAccounts, account.Accounts
	t.Cleanup(func() { account.StakingAccounts, account.Accounts = savedStaking, savedAccounts })
	for i := range account.StakingAccounts {
		account.StakingAccounts[i] = account.StakingAccountsType{AllStakingAccounts: map[[common.AddressLength]byte]account.StakingAccount{}}
	}
	account.Accounts = account.AccountsType{AllAccounts: map[[common.AddressLength]byte]account.Account{}}

	w := genesisTestWallet(t)
	first, second := hex.EncodeToString(w.Account1.PublicKey.GetBytes()), hex.EncodeToString(w.Account2.PublicKey.GetBytes())
	hot := policyHot()
	g := signableConfig(t, first, second, hot)
	g.Transactions[0].EscrowTransactionsDelay = 17280
	common.ClearChainTagForTest(t)
	if _, err := SignConfig(&g, w); err != nil {
		t.Fatalf("a config giving a genesis recipient an escrow policy was refused: %v", err)
	}
	bl := CreateBlockFromGenesis(g)
	trie, err := transactionsPool.BuildMerkleTree(0, [][]byte{bl.TransactionsHashes[0].GetBytes()}, transactionsPool.GlobalMerkleTree.DB)
	if err != nil {
		t.Fatal(err)
	}
	defer trie.Destroy()
	if _, err := blocks.ProcessBlockTransfers(bl, bl, account.GetReward(common.InitSupply), trie); err != nil {
		t.Fatal(err)
	}
	acc, ok := account.GetAccountByAddressBytes(hot.GetBytes())
	if !ok || acc.TransactionDelay != 17280 || acc.HasPendingPolicy() || acc.Balance != 1_000 {
		t.Fatalf("genesis recipient: %+v", acc)
	}
	tx, err := transactionsDefinition.LoadFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], bl.TransactionsHashes[0].GetBytes())
	if err != nil {
		t.Fatal(err)
	}
	if tx.TxData.EscrowTransactionsDelay != 17280 {
		t.Fatal("setup: the genesis transaction does not carry the policy")
	}
}

func TestGenesisPoliciesAreValidatedLikeAnyPolicy(t *testing.T) {
	logger.InitLogger()
	w := genesisTestWallet(t)
	first, second := hex.EncodeToString(w.Account1.PublicKey.GetBytes()), hex.EncodeToString(w.Account2.PublicKey.GetBytes())
	hot := policyHot()
	s1, s2 := strings.Repeat("11", common.AddressLength), strings.Repeat("22", common.AddressLength)
	base := func() Genesis {
		g := signableConfig(t, first, second, hot)
		g.Transactions[0].EscrowTransactionsDelay = 17280
		return g
	}
	if err := validateGenesisPolicies(base()); err != nil {
		t.Fatalf("a valid genesis policy was refused: %v", err)
	}
	multi := base()
	multi.Transactions[0].EscrowTransactionsDelay = 0
	multi.Transactions[0].MultiSignNumber, multi.Transactions[0].MultiSignAddresses = 2, s1+","+s2
	if err := validateGenesisPolicies(multi); err != nil {
		t.Fatalf("a valid genesis multisig policy was refused: %v", err)
	}
	op := identityOfHex(t, first, second)
	bad := map[string]func(*Genesis){
		"a delay beyond the maximum": func(g *Genesis) { g.Transactions[0].EscrowTransactionsDelay = g.MaxTransactionDelay + 1 },
		"escrow and multisig": func(g *Genesis) {
			g.Transactions[0].MultiSignNumber, g.Transactions[0].MultiSignAddresses = 1, s1
		},
		"a repeated signer": func(g *Genesis) {
			g.Transactions[0].EscrowTransactionsDelay = 0
			g.Transactions[0].MultiSignNumber, g.Transactions[0].MultiSignAddresses = 2, s1+","+s1
		},
		"more approvals than signers": func(g *Genesis) {
			g.Transactions[0].EscrowTransactionsDelay = 0
			g.Transactions[0].MultiSignNumber, g.Transactions[0].MultiSignAddresses = 2, s1
		},
		"a lock": func(g *Genesis) {
			g.Transactions[0].LockedAmount, g.Transactions[0].ReleasedPerBlock = 1_000, 1_000
		},
		"a delegated recipient": func(g *Genesis) {
			d := common.GetDelegatedAccountAddress(1)
			g.Transactions[0].Account = d.GetHex()
		},
		"the operator as recipient": func(g *Genesis) { g.Transactions[0].Account = op.GetHex() },
		"two policies for one account": func(g *Genesis) {
			g.Transactions = append(g.Transactions, g.Transactions[0])
		},
	}
	for name, spoil := range bad {
		g := base()
		spoil(&g)
		if err := validateGenesisPolicies(g); err == nil {
			t.Errorf("a genesis policy with %s was accepted", name)
		}
	}
	common.ClearChainTagForTest(t)
	g := base()
	g.Transactions[0].MultiSignNumber, g.Transactions[0].MultiSignAddresses = 1, s1
	if _, err := SignConfig(&g, w); err == nil {
		t.Fatal("SignConfig signed a config the node refuses (escrow and multisig)")
	}
}
