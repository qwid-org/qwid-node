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
	if _, err := blocks.ProcessBlockTransfers(bl, bl, blocks.GenesisSettlement(account.GetReward(common.InitSupply)), trie); err != nil {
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
	// The genesis's own max_transaction_delay bounds its policies, whatever
	// the process holds (fix round 1, M2).
	saved := common.MaxTransactionDelay
	t.Cleanup(func() { common.MaxTransactionDelay = saved })
	common.MaxTransactionDelay = 1_000_000
	short := base()
	short.MaxTransactionDelay = 100
	short.Transactions[0].EscrowTransactionsDelay = 200
	if err := validateGenesisPolicies(short); err == nil {
		t.Fatal("a delay beyond the genesis's own max_transaction_delay was accepted")
	}
	common.MaxTransactionDelay = 10
	long := base()
	long.MaxTransactionDelay = 70_000
	long.Transactions[0].EscrowTransactionsDelay = 65_000
	if err := validateGenesisPolicies(long); err != nil {
		t.Fatalf("a delay within the genesis's own max_transaction_delay was refused: %v", err)
	}
	common.MaxTransactionDelay = saved
	opErr := func() error {
		g := base()
		g.Transactions[0].Account = op.GetHex()
		return validateGenesisPolicies(g)
	}()
	if opErr == nil || !strings.Contains(opErr.Error(), "genesis transactions") {
		t.Fatalf("the operator refusal does not say why: %v", opErr)
	}

	common.ClearChainTagForTest(t)
	g := base()
	g.Transactions[0].MultiSignNumber, g.Transactions[0].MultiSignAddresses = 1, s1
	if _, err := SignConfig(&g, w); err == nil {
		t.Fatal("SignConfig signed a config the node refuses (escrow and multisig)")
	}
}

// A GENESIS-kind transaction carrying a policy to a delegated recipient does
// not verify, while the same transaction without the policy does (fix round
// 1, M4): the policy rule refuses it, not the signature or the recipient.
func TestGenesisKindPolicyToADelegatedRecipientDoesNotVerify(t *testing.T) {
	logger.InitLogger()
	w := genesisTestWallet(t)
	first, second := hex.EncodeToString(w.Account1.PublicKey.GetBytes()), hex.EncodeToString(w.Account2.PublicKey.GetBytes())
	delegated := common.GetDelegatedAccountAddress(1)
	common.ClearChainTagForTest(t)
	g := signableConfig(t, first, second, delegated)
	g.Transactions[0].Amount = common.MinStakingUser
	if _, err := SignConfig(&g, w); err != nil {
		t.Fatalf("setup: a genesis stake without a policy was refused: %v", err)
	}
	op, _, err := deriveGenesisIdentities(g)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyAsNode(g, op); err != nil {
		t.Fatalf("setup: the genesis stake does not verify: %v", err)
	}
	g.Transactions[0].EscrowTransactionsDelay = 17280
	tx, err := buildGenesisTransaction(op.address, delegated, g.Transactions[0], 0, g.Timestamp)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.SignGenesisLegacy(w, true); err != nil {
		t.Fatal(err)
	}
	g.Transactions[0].Signature = tx.Signature.GetHex()
	if err := verifyAsNode(g, op); err == nil {
		t.Fatal("a genesis transaction carrying a policy to a delegated account verifies")
	}
}

// Task 11 fix round 1: the DEX pool account never gets a genesis policy
// (docs/genesis-procedure.md lists it among the reserved addresses).
func TestGenesisPolicyRefusedForTheDexAccount(t *testing.T) {
	logger.InitLogger()
	w := genesisTestWallet(t)
	first, second := hex.EncodeToString(w.Account1.PublicKey.GetBytes()), hex.EncodeToString(w.Account2.PublicKey.GetBytes())
	g := signableConfig(t, first, second, policyHot())
	dex := common.GetDexAccountAddress()
	g.Transactions[0].Account = hex.EncodeToString(dex.ByteValue[:])
	g.Transactions[0].EscrowTransactionsDelay = 17280
	if err := validateGenesisPolicies(g); err == nil || !strings.Contains(err.Error(), "reserved") {
		t.Fatalf("a genesis policy for the DEX account: %v", err)
	}
}
