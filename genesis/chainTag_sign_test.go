package genesis

import (
	"bytes"
	"encoding/hex"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

// Stage 2A genesis exemption: a genesis TRANSACTION's signature is part of
// the config digest the ChainTag comes from, so it signs the bare hash
// (SignGenesisLegacy) and GenesisTransaction verifies it through
// VerifyGenesis, whatever the tag. (The genesis HEADER signs the tagged
// message: blocks.TestGenesisHeaderSignsTaggedMessage.)
func TestGenesisTransactionSignatureIsTagIndependent(t *testing.T) {
	logger.InitLogger()
	withTempRegistry(t)
	savedAccounts := account.Accounts
	account.Accounts = account.AccountsType{AllAccounts: map[[common.AddressLength]byte]account.Account{}}
	t.Cleanup(func() { account.Accounts = savedAccounts })
	w := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	w.SetPassword("genesis-tag-test")
	w.Iv = wallet.GenerateNewIv()
	acc, err := wallet.GenerateNewAccount(w, w.SigName)
	if err != nil {
		t.Skipf("liboqs unavailable: %v", err)
	}
	w.MainAddress = acc.Address
	acc.PublicKey.MainAddress = w.MainAddress
	w.Account1 = acc

	const ts, nonce = int64(1_700_000_000), int64(3)
	genTx := GenesisTransactions{Amount: 1_000, DelegatedAccount: 1, PubKey: hex.EncodeToString(acc.PublicKey.GetBytes())}
	// The transaction GenesisTransaction rebuilds from these fields.
	tx := transactionsDefinition.Transaction{
		TxData: transactionsDefinition.TxData{
			Recipient: w.MainAddress, Amount: genTx.Amount,
			DelegatedAccountForLocking: common.GetDelegatedAccountAddress(genTx.DelegatedAccount),
			MultiSignAddresses:         [][common.AddressLength]byte{},
		},
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: w.MainAddress, SendingTime: ts, Nonce: nonce},
	}
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	if err := tx.SignGenesisLegacy(&w, true); err != nil {
		t.Fatal(err)
	}
	genTx.Signature = hex.EncodeToString(tx.Signature.GetBytes())
	storeGenesisPubKey(genTx.PubKey, true) // the operator, registered first as in CreateBlockFromGenesis

	for _, tag := range [][32]byte{{0xA1, 0x6E}, {0xB1, 0x6E}} {
		common.SetChainTagForTest(t, tag)
		got := GenesisTransaction(w.MainAddress, w.MainAddress, genTx, nonce, ts)
		if !bytes.Equal(got.Hash.GetBytes(), tx.Hash.GetBytes()) {
			t.Fatal("the test does not rebuild GenesisTransaction's transaction")
		}
	}
}
