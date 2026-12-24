package serverrpc

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/recoveryplan"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
	"github.com/qwid-org/qwid-node/wallet"
	"github.com/stretchr/testify/require"
)

// Recovering a wallet, from its owner's side: the wallet is lost, rebuilt from
// its phrase or its backup file, and its coins are spent again - on real
// signed blocks, the wallet reading the node's own PUBA and RBND answers.

const (
	recPassword = "recovery-test-password"
	recFunds    = int64(50_000_000_000)
)

type recTx = transactionsDefinition.Transaction

var recNonce int64 = 70_000

func recWallet(t *testing.T, dir, password string) *wallet.Wallet {
	t.Helper()
	w := wallet.EmptyWallet(1, common.SigName(), common.SigName2())
	w.HomePath = dir
	w.SetPassword(password)
	w.Iv = wallet.GenerateNewIv()
	return &w
}

// phraseWallet is the wallet phrase restores into dir, stored and loaded.
func phraseWallet(t *testing.T, dir, password, phrase string) *wallet.Wallet {
	t.Helper()
	w := recWallet(t, dir, password)
	require.NoError(t, w.RestoreSecretKeyFromMnemonic(phrase, true))
	require.NoError(t, w.StoreJSON())
	return loadWallet(t, dir, password)
}

func loadWallet(t *testing.T, dir, password string) *wallet.Wallet {
	t.Helper()
	w, err := wallet.LoadJSONFromDir(dir, 1, password, common.SigName(), common.SigName2())
	require.NoError(t, err)
	return w
}

// recUnsigned is sender's transaction at the tip, before it is signed.
func recUnsigned(sender, to common.Address, amount int64, data []byte, pub common.PubKey) recTx {
	recNonce++
	tx := recTx{
		TxParam:  transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: sender, SendingTime: 1, Nonce: recNonce},
		TxData:   transactionsDefinition.TxData{Recipient: to, Amount: amount, OptData: data, Pubkey: pub},
		Height:   common.GetHeight(),
		GasPrice: 1,
	}
	tx.GasUsage = tx.GasUsageEstimate()
	return tx
}

func walletTx(t *testing.T, w *wallet.Wallet, primary bool, to common.Address, amount int64, data []byte, pub common.PubKey) recTx {
	t.Helper()
	tx := recUnsigned(w.MainAddress, to, amount, data, pub)
	require.NoError(t, tx.CalcHashAndSet())
	require.NoError(t, tx.SignTx(w, primary))
	return tx
}

func chainTx(t *testing.T, k *wiredchain.Key, to common.Address, amount int64, data []byte) recTx {
	t.Helper()
	tx := recUnsigned(k.Addr, to, amount, data, common.PubKey{})
	k.SignTx(t, &tx)
	return tx
}

func recFee(t *testing.T, tx recTx) int64 {
	t.Helper()
	fee, err := tx.CalcFee()
	require.NoError(t, err)
	return fee
}

func recBalance(a common.Address) int64 { return account.GetBalance(a.ByteValue) }

func recVerifies(tx recTx) bool {
	return tx.Verify(common.SigName(), common.SigName2(), false, false)
}

// nodeAnswers is the wallet's node: its PUBA and RBND handlers.
func nodeAnswers(op string, body []byte) (reply []byte) {
	switch op {
	case "PUBA":
		handlePUBA(body, &reply)
	case "RBND":
		handleRBND(body, &reply)
	}
	return reply
}

// planFor is the recovery the tools plan for w at the tip.
func planFor(t *testing.T, w *wallet.Wallet) (recoveryplan.Plan, recoveryplan.BindState, error) {
	t.Helper()
	keys, err := wallet.ParsePUBA(nodeAnswers("PUBA", wallet.PUBAPayload(w.MainAddress, w.Account1.Address, w.Account2.Address)))
	require.NoError(t, err)
	return recoveryplan.Prepare(w, keys, false, nil, nodeAnswers, common.GetHeight()+1)
}

// openAccount funds w's address and opens it with its primary key.
func openAccount(t *testing.T, c *wiredchain.Chain, w *wallet.Wallet) {
	t.Helper()
	c.Next(t, chainTx(t, c.X, w.MainAddress, recFunds, nil))
	puba := nodeAnswers("PUBA", wallet.PUBAPayload(w.MainAddress))
	spare, commit, ok, err := wallet.OpeningFromPUBA(w, puba, true, false, false)
	require.NoError(t, err)
	require.True(t, ok)
	require.Len(t, commit, common.AddressLength, "the opening carries no recovery commitment")
	to, data := transactionsDefinition.CommitmentRegistration(spare, commit)
	c.Next(t, walletTx(t, w, true, to, 0, data, w.Account1.PublicKey))
}

// openedWhilePrimaryPaused leaves w's account as an opening by its second key
// does, made while the primary scheme was paused: only that key registered, the
// first named as spare, the recovery commitment pending. The chain here runs
// with the primary live, so no block of it could carry that opening.
func openedWhilePrimaryPaused(t *testing.T, c *wiredchain.Chain, w *wallet.Wallet) {
	t.Helper()
	c.Next(t, chainTx(t, c.X, w.MainAddress, recFunds, nil))
	key, spare, commit, err := w.OpeningData(true, false)
	require.NoError(t, err)
	require.False(t, key.Primary)
	require.NotNil(t, commit)
	key.MainAddress = w.MainAddress
	require.NoError(t, blocks.RegisterGenesisKey(key, common.SigName(), common.SigName2()))
	func() {
		defer account.TakeWriterForTest()()
		require.NoError(t, account.OpenAccountCommitments(w.MainAddress.ByteValue, spare.ByteValue, commit.ByteValue, common.GetHeight()))
	}()
	c.Next(t)
}

// refusedBlock: a block carrying tx is refused and the node stays at its tip.
func refusedBlock(t *testing.T, c *wiredchain.Chain, what string, tx recTx) {
	t.Helper()
	keep := *c
	_, err := wiredchain.ApplyLive(t, c.Seal(t, c.Tip, tx), c.Tip)
	require.Error(t, err, what)
	t.Logf("refused %s: %v", what, err)
	services.ResetAccountsAndBlocksSync(keep.Tip.GetHeader().Height)
	transactionsPool.PoolsTx.RemoveTransactionByHash(tx.Hash.GetBytes())
	*c = keep
}

// The wallet file is gone, the phrase is left: another machine and password
// give the same address and keys, and the coins move.
func TestLostWalletRestoredFromItsPhraseSpends(t *testing.T) {
	onChainDB(t)
	c := wiredchain.New(t)
	phrase, err := wallet.NewMnemonic24()
	require.NoError(t, err)
	oldDir := t.TempDir()
	old := phraseWallet(t, oldDir, recPassword, string(phrase))
	address, key1, key2 := old.MainAddress, old.Account1.PublicKey.GetBytes(), old.Account2.PublicKey.GetBytes()
	openAccount(t, c, old)
	old.Wipe()
	require.NoError(t, os.RemoveAll(oldDir))

	newDir := t.TempDir()
	w := phraseWallet(t, newDir, "another-password", string(phrase))
	require.Equal(t, address.ByteValue, w.MainAddress.ByteValue)
	require.Equal(t, key1, w.Account1.PublicKey.GetBytes())
	require.Equal(t, key2, w.Account2.PublicKey.GetBytes())
	words, err := w.BackupMnemonicWords()
	require.NoError(t, err)
	require.Equal(t, string(phrase), words)
	_, err = wallet.LoadJSONFromDir(newDir, 1, recPassword, common.SigName(), common.SigName2())
	require.Error(t, err, "the lost wallet's password opens the restored one")

	_, _, err = planFor(t, w)
	require.ErrorContains(t, err, "nothing to recover")
	to, before := addressEndingIn(0x61), recBalance(address)
	tx := walletTx(t, w, true, to, 1234, nil, common.PubKey{})
	c.Next(t, tx)
	require.EqualValues(t, 1234, recBalance(to))
	require.Equal(t, before-1234-recFee(t, tx), recBalance(address))

	// Another phrase, or this one with a word changed, is another wallet or none.
	other, err := wallet.NewMnemonic24()
	require.NoError(t, err)
	require.NotEqual(t, address.ByteValue, phraseWallet(t, t.TempDir(), recPassword, string(other)).MainAddress.ByteValue)
	require.Error(t, recWallet(t, t.TempDir(), recPassword).RestoreSecretKeyFromMnemonic(string(phrase)+" abandon", true))
}

// The chain does not hold the wallet's key of the live primary scheme: the
// recovery commitment registers it, through the bind, its hour and the
// reveal. From a phrase, and from the backup file of a web wallet, which has
// no phrase.
func TestAccountRecoveredByItsCommitment(t *testing.T) {
	for _, tc := range []struct {
		name string
		// lose makes the owner's wallet and returns it with what rebuilds it
		// once it is lost.
		lose func(t *testing.T) (*wallet.Wallet, func() *wallet.Wallet)
	}{
		{"from the phrase", func(t *testing.T) (*wallet.Wallet, func() *wallet.Wallet) {
			phrase, err := wallet.NewMnemonic24()
			require.NoError(t, err)
			return phraseWallet(t, t.TempDir(), recPassword, string(phrase)), func() *wallet.Wallet {
				return phraseWallet(t, t.TempDir(), "another-password", string(phrase))
			}
		}},
		{"from a web wallet's backup file", func(t *testing.T) (*wallet.Wallet, func() *wallet.Wallet) {
			dir, backup := t.TempDir(), t.TempDir()
			w := recWallet(t, dir, recPassword)
			require.NoError(t, w.GenerateIdentityAccounts())
			require.NoError(t, w.EnableFileRecovery())
			require.NoError(t, w.StoreJSON())
			data, err := os.ReadFile(filepath.Join(dir, "wallet1.json"))
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(backup, "wallet1.json"), data, 0o600))
			return loadWallet(t, dir, recPassword), func() *wallet.Wallet { return loadWallet(t, backup, recPassword) }
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			onChainDB(t)
			c := wiredchain.NewAged(t, 20_000) // the bind waits 360 real blocks
			lost, rebuild := tc.lose(t)
			address := lost.MainAddress
			openedWhilePrimaryPaused(t, c, lost)
			lost.Wipe()
			w := rebuild()
			require.Equal(t, address.ByteValue, w.MainAddress.ByteValue)
			recoverAccount(t, c, w)
		})
	}
}

func recoverAccount(t *testing.T, c *wiredchain.Chain, w *wallet.Wallet) {
	address, to := w.MainAddress, addressEndingIn(0x62)
	spend := func() recTx { return walletTx(t, w, true, to, 777, nil, common.PubKey{}) }
	require.False(t, recVerifies(spend()), "setup: the primary key already signs for the account")

	// The commitment of the opening matures for a week. That week alone is not
	// sealed: the account is put in the state it has after it.
	_, _, err := planFor(t, w)
	require.ErrorIs(t, err, recoveryplan.ErrCommitmentPending)
	func() {
		defer account.TakeWriterForTest()()
		acc := account.GetAccount(address.ByteValue, common.GetHeight())
		acc.RecoveryCommit = acc.RecoveryPendingCommit
		acc.RecoveryPendingCommit, acc.SparePendingCommit, acc.RecoveryPendingHeight = [common.AddressLength]byte{}, [common.AddressLength]byte{}, 0
		account.SetAccountForTest(acc)
	}()
	c.Next(t)

	p, st, err := planFor(t, w)
	require.NoError(t, err)
	require.True(t, p.SlotPrimary)
	require.False(t, p.AddressMode)
	require.Equal(t, recoveryplan.BindSend, st.Verdict(p.Commit, common.GetHeight()+1))
	balance := recBalance(address)
	bound := c.Next(t, chainTx(t, c.X, common.RecoveryBindAddress, 0, p.BindData)).GetHeader().Height
	require.Equal(t, balance, recBalance(address), "the payer pays the bind, not the lost account")

	reveal := func() recTx {
		return walletTx(t, w, true, common.RecoveryRevealAddress, 0, p.RevealOptData(), p.NewKey)
	}
	for common.GetHeight() < bound+common.RecoveryBindDelayBlocks-2 {
		c.Next(t)
	}
	refusedBlock(t, c, "a reveal one block early", reveal())
	c.Next(t)
	_, st, err = planFor(t, w)
	require.NoError(t, err)
	require.Equal(t, recoveryplan.BindCounts, st.Verdict(p.Commit, common.GetHeight()+1))
	require.Equal(t, common.GetHeight()+1, st.ReadyAt)

	// The reveal is public. Whoever copies its secret gets nowhere: not with
	// another key under the owner's bind, nor with a bind of their own.
	owner := reveal()
	thief := phraseWallet(t, t.TempDir(), recPassword, mustPhrase(t))
	thiefKey := thief.Account1.PublicKey
	tag, err := common.RecoveryTag(p.Secret)
	require.NoError(t, err)
	payload, err := common.RecoveryPayload(address, thiefKey.Address, p.Next, p.Secret)
	require.NoError(t, err)
	stolen := recUnsigned(address, common.RecoveryRevealAddress, 0, p.RevealOptData(), thiefKey)
	stolen.TxData.Pubkey.MainAddress = address
	require.NoError(t, stolen.CalcHashAndSet())
	require.NoError(t, stolen.SignTx(thief, true))
	require.False(t, recVerifies(stolen))
	refusedBlock(t, c, "a copied secret with another key", stolen)
	c.Next(t, chainTx(t, c.X, common.RecoveryBindAddress, 0, transactionsDefinition.BuildRecoveryBindOptData(address, tag, payload)))
	_, stored := account.GetRecoveryBind(common.RecoveryBindKey(address, tag, payload))
	require.False(t, stored, "a bind made after the secret was public is stored")

	parent := c.Tip
	bl := c.Next(t, owner)
	recovered := func(ctx string) {
		t.Helper()
		acc := account.GetAccount(address.ByteValue, common.GetHeight())
		require.Equal(t, p.Next.ByteValue, acc.RecoveryCommit, "%s: the next commitment", ctx)
		require.Equal(t, balance-recFee(t, owner), recBalance(address), "%s: the coins", ctx)
		require.True(t, recVerifies(spend()), "%s: the recovered key does not sign", ctx)
	}
	recovered("revealed")
	root := wiredchain.StateRootAt(t, bl.GetHeader().Height)

	// A rewind takes the key away; the same block gives it back.
	require.True(t, services.ResetAccountsAndBlocksSync(parent.GetHeader().Height))
	require.False(t, recVerifies(spend()), "the key outlived the block that registered it")
	c.Repool(t, bl)
	bl, err = wiredchain.ApplyLive(t, bl, parent)
	require.NoError(t, err)
	c.Tip = bl
	recovered("re-applied")
	require.Equal(t, root, wiredchain.StateRootAt(t, bl.GetHeader().Height))

	tx := spend()
	c.Next(t, tx)
	require.EqualValues(t, 777, recBalance(to))
	require.Equal(t, balance-recFee(t, owner)-777-recFee(t, tx), recBalance(address))

	// The used secret opens nothing any more, and there is nothing to recover.
	refusedBlock(t, c, "the same reveal again", reveal())
	_, _, err = planFor(t, w)
	require.ErrorContains(t, err, "nothing to recover")
	wiredchain.RequireNativeInvariants(t)
}

func mustPhrase(t *testing.T) string {
	t.Helper()
	p, err := wallet.NewMnemonic24()
	require.NoError(t, err)
	return string(p)
}
