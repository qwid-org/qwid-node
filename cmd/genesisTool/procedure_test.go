package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/genesis"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/transactionsPool"
	"github.com/qwid-org/qwid-node/wallet"
)

// newOperatorWallet creates wallet n under the (temporary) HOME as the
// generator does: two fresh keys, the identity address of the two, stored
// encrypted with the password.
func newOperatorWallet(t *testing.T, n uint8, password string) {
	t.Helper()
	w := wallet.EmptyWallet(n, common.SigName(), common.SigName2())
	w.SetPassword(password)
	w.Iv = wallet.GenerateNewIv()
	acc1, err := wallet.GenerateNewAccount(w, w.SigName)
	if err != nil {
		t.Skipf("liboqs unavailable: %v", err)
	}
	acc2, err := wallet.GenerateNewAccount(w, w.SigName2)
	if err != nil {
		t.Skipf("liboqs unavailable: %v", err)
	}
	w.Account1, w.Account2 = acc1, acc2
	w.SetIdentityFromAccounts()
	if err := w.StoreJSON(); err != nil {
		t.Fatal(err)
	}
}

func loadOperatorWallet(t *testing.T, n uint8, password string) *wallet.Wallet {
	t.Helper()
	w, err := wallet.LoadJSON(n, password, common.SigName(), common.SigName2())
	if err != nil {
		t.Fatalf("cannot load wallet %d: %v", n, err)
	}
	return w
}

// procedureConfig is the config the owner assembles: the first operator runs
// the genesis (operator keys, delegated account 1), the second stakes in
// delegated account 2, and two genesis transactions pay the second operator
// and a bare address.
func procedureConfig(op, second genesis.WalletKeys, bare common.Address) genesis.Genesis {
	return genesis.Genesis{
		Timestamp:               1_765_000_000,
		ChainID:                 23,
		Difficulty:              820, // stage 3E: within 500..12800
		RewardRatio:             2e-08,
		BlockTimeInterval:       10,
		MaxTotalSupply:          230000000000000000,
		InitSupply:              23000000000000000,
		DifficultyMultiplier:    10,
		DifficultyChange:        10,
		MaxGasUsage:             13700000,
		MaxGasPrice:             100000,
		MaxTransactionsPerBlock: 5000,
		MaxTransactionInPool:    50000,
		MaxPeersConnected:       6,
		NumberOfHashesInBucket:  20,
		NumberOfBlocksInBucket:  20,
		MinStakingForNode:       100000000000000,
		MinStakingUser:          100000000000,
		OraclesHeightDistance:   6,
		VotingHeightDistance:    60,
		StakedBalances: []genesis.GenesisStaking{
			{Account: op.Account, Amount: 100000000000000, DelegatedAccount: 1, OperationalAccount: true, PubKey: op.PubKey, PubKey2: op.PubKey2},
			{Account: second.Account, Amount: 100000000000000, DelegatedAccount: 2, OperationalAccount: true, PubKey: second.PubKey, PubKey2: second.PubKey2},
		},
		Transactions: []genesis.GenesisTransactions{
			{Account: second.Account, Amount: 1000000000000, DelegatedAccount: 1},
			{Account: bare.GetHex(), Amount: 500000000000, DelegatedAccount: 1},
		},
		OperatorPubKey:               op.PubKey,
		OperatorPubKey2:              op.PubKey2,
		MaxTransactionDelay:          60480,
		MaxTransactionInMultiSigPool: 60480,
		MessageInitialization:        common.GetByteInt32(151126018),
		MaxMessageSizeBytes:          151126018,
	}
}

// openNodeState opens what cmd/mining opens before it creates block 0 on an
// empty database.
func openNodeState(t *testing.T, dir string) {
	t.Helper()
	db := &database.BlockchainDB{}
	pdb, err := db.InitPermanent(filepath.Join(dir, "blockchain"))
	if err != nil {
		t.Skipf("RocksDB unavailable: %v", err)
	}
	savedDB, savedTrie, savedPool := database.MainDB, pubkeys.GlobalMerkleTree, transactionsPool.GlobalMerkleTree
	savedAccounts, savedStaking := account.Accounts, account.StakingAccounts
	t.Cleanup(func() {
		pdb.Close()
		database.MainDB, pubkeys.GlobalMerkleTree, transactionsPool.GlobalMerkleTree = savedDB, savedTrie, savedPool
		account.Accounts, account.StakingAccounts = savedAccounts, savedStaking
	})
	database.MainDB = pdb
	pubkeys.InitPermanentTrie()
	transactionsPool.InitPermanentTrie()
	account.Accounts = account.AccountsType{AllAccounts: map[[common.AddressLength]byte]account.Account{}}
	for i := 1; i < 256; i++ {
		account.StakingAccounts[i] = account.StakingAccountsType{AllStakingAccounts: map[[common.AddressLength]byte]account.StakingAccount{}}
	}
	blocks.InitStateDB()
}

// The procedure of docs/genesis-procedure.md, end to end: two operators
// generate wallets and send their keys (keys), the owner assembles the
// config and the first operator signs it (sign), every copy gives the same
// ChainTag (tag), and a node started from it with the first operator's wallet
// creates block 0 with both identities' keys registered, never voidable.
func TestGenesisProcedureEndToEnd(t *testing.T) {
	logger.InitLogger()
	home := t.TempDir()
	t.Setenv("HOME", home)

	// 1. Each operator generates a wallet and prints its genesis keys.
	const pw0, pw1 = "operator-one-password", "operator-two-password"
	newOperatorWallet(t, 0, pw0)
	newOperatorWallet(t, 1, pw1)
	w0, w1 := loadOperatorWallet(t, 0, pw0), loadOperatorWallet(t, 1, pw1)
	k0, err := keysOf(w0)
	if err != nil {
		t.Fatal(err)
	}
	k1, err := keysOf(w1)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		k genesis.WalletKeys
		w *wallet.Wallet
	}{{k0, w0}, {k1, w1}} {
		want := common.IdentityAddress(c.w.Account1.Address, c.w.Account2.Address)
		if c.k.Account != want.GetHex() || c.k.Account != c.w.MainAddress.GetHex() {
			t.Fatalf("keys prints account %s, want the identity of the wallet's two keys %s", c.k.Account, want.GetHex())
		}
	}

	// 2. The owner assembles the config; the first operator signs it.
	// An ordinary address nobody has a key for yet (mostly-zero addresses
	// - a number in the first two bytes, zeros after - are the delegated,
	// reward and DEX accounts).
	bare := common.IdentityAddress(common.Address{ByteValue: [common.AddressLength]byte{1}}, common.Address{ByteValue: [common.AddressLength]byte{2}})
	cfgDir := filepath.Join(home, ".qwid", "genesis", "config")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(cfgDir, "genesis.json")
	raw, err := json.MarshalIndent(procedureConfig(k0, k1, bare), "", "    ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := signFile(cfgPath, cfgPath, w1); err == nil {
		t.Fatal("the config was signed with a wallet that is not the operator's")
	}
	common.ClearChainTagForTest(t)
	tag, err := signFile(cfgPath, cfgPath, w0)
	if err != nil {
		t.Fatal(err)
	}

	// 3. Every copy of the config gives the same ChainTag.
	if fileTag, err := genesis.ChainTagFromFile(cfgPath); err != nil || fileTag != tag {
		t.Fatalf("tag of the signed file %x (%v), sign printed %x", fileTag, err, tag)
	}

	// 4. The first operator starts its node on an empty database.
	common.ClearChainTagForTest(t)
	openNodeState(t, t.TempDir())
	savedWallet := wallet.GetActiveWallet()
	wallet.SetActiveWallet(w0)
	t.Cleanup(func() { wallet.SetActiveWallet(savedWallet) })
	genesis.InitGenesis(true)

	if got, err := common.ChainTag(); err != nil || got != tag {
		t.Fatalf("the node's chain tag %x (%v), want %x", got, err, tag)
	}
	bl, err := blocks.LoadBlock(0)
	if err != nil {
		t.Fatal(err)
	}
	if bl.BaseBlock.BaseHeader.OperatorAccount.ByteValue != w0.MainAddress.ByteValue {
		t.Fatalf("block 0 names operator %s, want the identity %s", bl.BaseBlock.BaseHeader.OperatorAccount.GetHex(), w0.MainAddress.GetHex())
	}
	if len(bl.TransactionsHashes) != 2 {
		t.Fatalf("block 0 carries %d transactions, want 2", len(bl.TransactionsHashes))
	}

	// Both identities: both keys registered under them, never voidable.
	for _, w := range []*wallet.Wallet{w0, w1} {
		for _, acc := range []wallet.Account{w.Account1, w.Account2} {
			kid := acc.PublicKey.Address
			if !mustRead(pubkeys.IsRegisteredUnder(w.MainAddress, kid)) {
				t.Fatalf("key %s is not in the list of %s", kid.GetHex(), w.MainAddress.GetHex())
			}
			rec, err := pubkeys.LoadPubKey(kid.GetBytes())
			if err != nil || rec.MainAddress.ByteValue != w.MainAddress.ByteValue || !bytes.Equal(rec.GetBytes(), acc.PublicKey.GetBytes()) {
				t.Fatalf("key %s: record (%v) names %s", kid.GetHex(), err, rec.MainAddress.GetHex())
			}
			if r := mustRead(pubkeys.RegistrationRecord(kid)); len(r) != 8 || common.GetInt64FromByte(r) != 0 {
				t.Fatalf("key %s: registration record %x, want height 0, slot mask 0", kid.GetHex(), r)
			}
		}
		if !mustRead(pubkeys.HasOperatorKeysAsOf(w.MainAddress, 0)) {
			t.Fatalf("%s does not hold both keys as of block 0", w.MainAddress.GetHex())
		}
	}
	if err := pubkeys.KeyListsNameTheirOwner(); err != nil {
		t.Fatal(err)
	}
	// The bare recipient has its coins and no key: its owner opens it.
	if _, err := pubkeys.LoadAddresses(bare); err == nil {
		t.Fatal("the bare genesis recipient was given a key list")
	}
	if acc := account.Accounts.AllAccounts[bare.ByteValue]; acc.Balance != 500000000000 {
		t.Fatalf("the bare recipient holds %d, want 500000000000", acc.Balance)
	}

	// The first operator signs as its identity: its own key is registered in
	// the live slot.
	if slot, ok := services.SigningSlot(w0.MainAddress, true, w0.Account1.PublicKey.GetBytes(), w0.Account2.PublicKey.GetBytes()); !ok || !slot {
		t.Fatalf("SigningSlot(operator) = primary %v, ok %v", slot, ok)
	}
	if _, ok := services.SigningSlot(w0.MainAddress, true, w1.Account1.PublicKey.GetBytes(), w1.Account2.PublicKey.GetBytes()); ok {
		t.Fatal("another wallet's keys sign as the operator")
	}
}
