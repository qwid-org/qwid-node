package nonceServices

import (
	"bytes"
	"slices"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/oracles"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
	"github.com/qwid-org/qwid-node/wallet"
	"github.com/stretchr/testify/require"
)

// The life of a signature-scheme vote on the node's own path: the operator's
// vote (SetEncryptionData, what RPC VOTE calls) goes into the validator's
// nonce, the nonce through the nonce handler into the proof store, the
// producer decides the header from the proofs and the block is applied.
//
// Four validators hold 2 node minimums each and the fixture's operator, who
// never votes, one: a vote weighs 2/9, so two votes pass a third and three are
// exactly two thirds.

type voter struct {
	w  *wallet.Wallet
	id int
}

type votingChain struct {
	c      *wiredchain.Chain
	voters []voter
	nonce  int64
}

const idleAccount = 99 // a delegated account nobody stakes in

func newVotingChain(t *testing.T) *votingChain {
	t.Helper()
	p, pl, ppriv, psig, pp := common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength(), common.IsPaused()
	s, sl, spriv, ssig, sp := common.SigName2(), common.PubKeyLength2(), common.PrivateKeyLength2(), common.SignatureLength2(), common.IsPaused2()
	savedWallet := wallet.GetActiveWallet()
	t.Cleanup(common.SetDelegatedAccountForTest(idleAccount))
	t.Cleanup(func() {
		common.SetEncryption(p, pl, ppriv, psig, pp, true)
		common.SetEncryption(s, sl, spriv, ssig, sp, false)
		wallet.SetActiveWallet(savedWallet)
		ResetToDefaultEncryptionOptData()
	})
	// A node minimum the fixture's sender can pay for four validators.
	savedMin := common.MinStakingForNode
	common.MinStakingForNode = 10_000_000_000
	t.Cleanup(func() { common.MinStakingForNode = savedMin })
	c, _ := wiredNode(t)
	x := account.GetAccount(c.X.Addr.ByteValue, 0)
	x.Balance -= 4 * 3 * common.MinStakingForNode
	account.SetAccountForTest(x)
	v := &votingChain{c: c}
	for id := 2; id <= 5; id++ {
		w := wallet.EmptyWallet(uint8(id), common.SigName(), common.SigName2())
		w.HomePath = t.TempDir()
		w.SetPassword("voting-test-password")
		w.Iv = wallet.GenerateNewIv()
		phrase, err := wallet.NewMnemonic24()
		require.NoError(t, err)
		require.NoError(t, w.RestoreSecretKeyFromMnemonic(string(phrase), true))
		for _, pk := range []common.PubKey{w.Account1.PublicKey, w.Account2.PublicKey} {
			pk.MainAddress = w.MainAddress
			require.NoError(t, blocks.RegisterGenesisKey(pk, common.SigName(), common.SigName2()))
		}
		account.SetAccountForTest(account.Account{Address: w.MainAddress.ByteValue, Balance: common.MinStakingForNode})
		func() {
			defer account.TakeWriterForTest()()
			require.NoError(t, account.Stake(w.MainAddress.ByteValue, id, 2*common.MinStakingForNode, 40, 1, true))
			account.RecordTouchedOperatorCandidates(40)
			account.PromoteDueOperators(40)
			account.ResetOperatorTriggers()
		}()
		v.voters = append(v.voters, voter{&w, id})
	}
	c.Next(t) // the stakes set above are in a stored state from here on
	view := account.LiveView(c.Tip.GetHeader().Height + 1)
	require.Equal(t, 9*common.MinStakingForNode, view.EligibleStake())
	ResetToDefaultEncryptionOptData()
	return v
}

func (v *votingChain) as(x voter) {
	wallet.SetActiveWallet(x.w)
	common.SetDelegatedAccountForTest(int16(x.id))
}

func scheme(t *testing.T, name string, paused bool) []byte {
	t.Helper()
	cfg, err := oqs.GenerateEncConfig(name)
	require.NoError(t, err)
	b, err := oqs.GenerateBytesFromParams(cfg.SigName, cfg.PubKeyLength, cfg.PrivateKeyLength, cfg.SignatureLength, paused)
	require.NoError(t, err)
	return b
}

// round has every validator send its nonce for the next height, the first
// voting ones carrying the votes, through the node's nonce handler.
func (v *votingChain) round(t *testing.T, voting int, vote1, vote2 []byte) {
	t.Helper()
	next := common.GetHeight() + 1
	for i, x := range v.voters {
		v.as(x)
		// The first nonce after a scheme change drops the standing vote.
		_, err := generateNonceMsg([2]byte{'N', 'N'})
		require.NoError(t, err)
		if i < voting {
			SetEncryptionData(vote1, vote2)
		} else {
			ResetToDefaultEncryptionOptData()
		}
		m, err := generateNonceMsg([2]byte{'N', 'N'})
		require.NoError(t, err)
		common.SetDelegatedAccountForTest(idleAccount) // receive only, produce nothing
		OnMessage(faultPeer, m.GetBytes())
		sent := m.TransactionsBytes[[2]byte{'N', 'N'}][0]
		require.True(t, slices.ContainsFunc(oracles.GenerateOracleProofs(next), func(p []byte) bool { return bytes.Equal(p, sent) }),
			"the nonce of validator %d was not taken", x.id)
	}
}

// produce is the first validator's block on the tip, built by the node's
// producer from the proofs it holds; it voted, so its own nonce triggers it.
func (v *votingChain) produce(t *testing.T, vote1, vote2 []byte, txs ...transactionsDefinition.Transaction) blocks.Block {
	t.Helper()
	v.as(v.voters[0])
	SetEncryptionData(vote1, vote2)
	m, err := generateNonceMsg([2]byte{'N', 'N'})
	require.NoError(t, err)
	var nonce transactionsDefinition.Transaction
	nonce, _, err = nonce.GetFromBytes(m.TransactionsBytes[[2]byte{'N', 'N'}][0])
	require.NoError(t, err)
	hashes := v.c.Pool(t, txs...)
	leaves := make([][]byte, 0, len(hashes))
	for _, h := range hashes {
		leaves = append(leaves, h.GetBytes())
	}
	tree, err := transactionsPool.BuildMerkleTree(common.GetHeight()+1, leaves, transactionsPool.GlobalMerkleTree.DB)
	require.NoError(t, err)
	defer tree.Destroy()
	bl, err := untilWinning(t, func() (blocks.Block, error) {
		b, _, err := services.CreateBlockFromNonceMessage([]transactionsDefinition.Transaction{nonce}, v.c.Tip, tree, hashes)
		return b, err
	})
	require.NoError(t, err)
	return bl
}

// apply applies bl; the other validators' wallets follow its schemes as each
// one's own node does.
func (v *votingChain) apply(t *testing.T, bl blocks.Block) {
	t.Helper()
	applied, err := wiredchain.ApplyLive(t, bl, v.c.Tip)
	require.NoError(t, err)
	v.c.Tip = applied
	v.follow(t)
}

func (v *votingChain) follow(t *testing.T) {
	t.Helper()
	for _, x := range v.voters {
		_, err := x.w.FollowSchemes(common.SigName(), common.SigName2())
		require.NoError(t, err)
	}
}

// forged is bl with its scheme slots replaced, signed again by the producer:
// what a producer ignoring the vote's rules would send. It must be refused
// with want, the node staying at its tip.
func (v *votingChain) forged(t *testing.T, bl blocks.Block, enc1, enc2 []byte, want string) {
	t.Helper()
	v.as(v.voters[0])
	if enc1 != nil {
		bl.BaseBlock.BaseHeader.Encryption1 = enc1
	}
	if enc2 != nil {
		bl.BaseBlock.BaseHeader.Encryption2 = enc2
	}
	bh := bl.BaseBlock.BaseHeader
	bh.Signature = common.Signature{}
	sig, _, err := bh.Sign(!common.IsPaused())
	require.NoError(t, err)
	bh.Signature = sig
	bl.BaseBlock.BlockHeaderHash, err = bh.CalcHash()
	require.NoError(t, err)
	bl.BaseBlock.BaseHeader = bh
	bl.BlockHash, err = bl.CalcBlockHash()
	require.NoError(t, err)
	name, name2, paused := common.SigName(), common.SigName2(), common.IsPaused()
	_, err = wiredchain.ApplyLive(t, bl, v.c.Tip)
	require.ErrorContains(t, err, want)
	require.True(t, services.ResetAccountsAndBlocksSync(v.c.Tip.GetHeader().Height))
	v.schemes(t, name, name2, paused)
}

func (v *votingChain) schemes(t *testing.T, primary, spare string, primaryPaused bool) {
	t.Helper()
	require.Equal(t, primary, common.SigName())
	require.Equal(t, spare, common.SigName2())
	require.Equal(t, primaryPaused, common.IsPaused())
	require.Equal(t, !primaryPaused, common.IsPaused2())
}

// refusal is the producer's reason not to adopt vote on the proofs it holds.
func (v *votingChain) refusal(vote []byte, primary bool) error {
	h := v.c.Tip.GetHeader().Height + 1
	proofs := blocks.AuthorizedOracleProofs(oracles.GenerateOracleProofs(h), v.c.Tip)
	return blocks.EncryptionChangeRefusal(proofs, v.c.Tip, vote, primary, h, v.voters[0].w.MainAddress)
}

func (v *votingChain) tx(t *testing.T, x voter, primary bool, to common.Address, amount int64, data []byte, key common.PubKey) transactionsDefinition.Transaction {
	t.Helper()
	v.nonce++
	tx := transactionsDefinition.Transaction{
		TxParam:  transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: x.w.MainAddress, SendingTime: 1, Nonce: v.nonce},
		TxData:   transactionsDefinition.TxData{Recipient: to, Amount: amount, OptData: data, Pubkey: key},
		Height:   common.GetHeight(),
		GasPrice: 1,
	}
	tx.GasUsage = tx.GasUsageEstimate()
	require.NoError(t, tx.CalcHashAndSet())
	require.NoError(t, tx.SignTx(x.w, primary))
	return tx
}

func verifiesNow(tx transactionsDefinition.Transaction) bool {
	return tx.Verify(common.SigName(), common.SigName2(), common.IsPaused(), common.IsPaused2())
}

func TestVotingLifePauseReplaceUnpause(t *testing.T) {
	v := newVotingChain(t)
	oldPrimary, spare := common.SigName(), common.SigName2()
	const newPrimary = "ML-DSA-44"
	require.NotEqual(t, newPrimary, oldPrimary)
	base := v.c.Tip.GetHeader().Height
	to := common.Address{ByteValue: [common.AddressLength]byte(bytes.Repeat([]byte{0x71}, common.AddressLength))}
	parent := func() blocks.BaseHeader { return v.c.Tip.GetHeader() }
	v.schemes(t, oldPrimary, spare, false)

	// Pausing the primary: 2/9 of the stake is under a third.
	pause := scheme(t, oldPrimary, true)
	v.round(t, 1, pause, nil)
	require.ErrorContains(t, v.refusal(pause, true), "not enough stake votes")
	bl := v.produce(t, pause, nil)
	require.Equal(t, parent().Encryption1, bl.GetHeader().Encryption1, "the producer adopted a vote without a third")
	require.Len(t, bl.BaseBlock.OracleProofs, 4)
	v.forged(t, bl, pause, nil, "not enough stake votes")
	v.apply(t, bl)
	v.schemes(t, oldPrimary, spare, false)

	// 4/9 is over it. A replacement of a live scheme is refused whoever votes.
	v.round(t, 2, pause, nil)
	require.NoError(t, v.refusal(pause, true))
	require.ErrorContains(t, v.refusal(scheme(t, newPrimary, true), true), "before replacing it")
	bl = v.produce(t, pause, nil)
	require.Equal(t, pause, bl.GetHeader().Encryption1)
	waiting := v.tx(t, v.voters[1], true, to, 5, nil, common.PubKey{})
	require.True(t, verifiesNow(waiting))
	v.c.Pool(t, waiting)
	v.apply(t, bl)
	pausedAt := v.c.Tip.GetHeader().Height
	v.schemes(t, oldPrimary, spare, true)
	require.False(t, transactionsPool.PoolsTx.TransactionExists(waiting.Hash.GetBytes()), "the pool kept a transaction of the paused scheme")
	require.False(t, verifiesNow(waiting), "the paused scheme still authorises a transfer")

	// The adopted vote does not stand any more: the next nonce carries none.
	v.as(v.voters[0])
	m, err := generateNonceMsg([2]byte{'N', 'N'})
	require.NoError(t, err)
	var after transactionsDefinition.Transaction
	after, _, err = after.GetFromBytes(m.TransactionsBytes[[2]byte{'N', 'N'}][0])
	require.NoError(t, err)
	require.Equal(t, append(common.BytesToLenAndBytes(nil), common.BytesToLenAndBytes(nil)...), after.TxData.OptData[56:64])

	// Replacing the paused primary needs two thirds: 4/9 is not enough, while
	// the chain goes on, signed by the spare.
	replace := scheme(t, newPrimary, true)
	v.round(t, 2, replace, nil)
	require.ErrorContains(t, v.refusal(replace, true), "not enough stake votes")
	bl = v.produce(t, replace, nil, v.tx(t, v.voters[1], false, to, 7, nil, common.PubKey{}))
	flag, ok := common.SignatureFlag(bl.GetHeader().Signature.GetBytes())
	require.True(t, ok)
	require.False(t, flag, "a block under the pause is signed by the paused primary")
	v.forged(t, bl, replace, nil, "not enough stake votes")
	v.c.Repool(t, bl)
	v.apply(t, bl)
	require.EqualValues(t, 7, account.GetBalance(to.ByteValue))

	// Exactly two thirds: replaced, and the new scheme starts paused.
	v.round(t, 3, replace, nil)
	require.ErrorContains(t, v.refusal(scheme(t, newPrimary, false), true), "has to start paused")
	require.NoError(t, v.refusal(replace, true))
	v.apply(t, v.produce(t, replace, nil))
	v.schemes(t, newPrimary, spare, true)
	retired, err := pubkeys.RetiredSchemeNamesAsOf(common.GetHeight())
	require.NoError(t, err)
	require.Contains(t, retired, oldPrimary)

	// All vote to un-pause it, but nobody registered a key of it: refused, or
	// the chain would halt. The registrations go in meanwhile.
	unpause := scheme(t, newPrimary, false)
	v.round(t, 4, unpause, nil)
	require.ErrorContains(t, v.refusal(unpause, true), "no registered key")
	var regs []transactionsDefinition.Transaction
	for _, x := range v.voters {
		key := x.w.Account1.PublicKey
		require.Equal(t, newPrimary, key.Scheme)
		key.MainAddress = x.w.MainAddress
		msg, err := common.KeyPossessionMessage(x.w.MainAddress, key.Address)
		require.NoError(t, err)
		proof, err := x.w.Sign(msg, true)
		require.NoError(t, err)
		recipient, data := transactionsDefinition.VouchedRegistration(key, proof.GetBytes())
		regs = append(regs, v.tx(t, x, false, recipient, 0, data, key))
	}
	bl = v.produce(t, unpause, nil, regs[:2]...)
	require.Equal(t, parent().Encryption1, bl.GetHeader().Encryption1)
	v.forged(t, bl, unpause, nil, "no registered key")
	v.c.Repool(t, bl)
	v.apply(t, bl)

	// The producer and one more hold a key now, 4/9 of the stake: still
	// refused, whoever votes. The other two register.
	v.round(t, 4, unpause, nil)
	require.ErrorContains(t, v.refusal(unpause, true), "register the keys first")
	bl = v.produce(t, unpause, nil, regs[2:]...)
	v.forged(t, bl, unpause, nil, "register the keys first")
	v.c.Repool(t, bl)
	v.apply(t, bl)

	// The keys are there: two votes are still too few, three un-pause.
	v.round(t, 2, unpause, nil)
	require.ErrorContains(t, v.refusal(unpause, true), "not enough stake votes")
	v.apply(t, v.produce(t, unpause, nil))
	v.schemes(t, newPrimary, spare, true)
	v.round(t, 3, unpause, nil)
	v.apply(t, v.produce(t, unpause, nil))
	v.schemes(t, newPrimary, spare, false)

	// The new primary signs nonces, blocks and transfers. The spare cannot be
	// replaced within a week of the last change, nor the retired scheme return.
	otherSpare := scheme(t, "ML-DSA-65", true)
	v.round(t, 4, nil, otherSpare)
	require.ErrorIs(t, v.refusal(otherSpare, false), blocks.ErrSpareReplacementSpaced)
	require.Error(t, v.refusal(scheme(t, oldPrimary, true), true))
	bl = v.produce(t, nil, otherSpare, v.tx(t, v.voters[2], true, to, 9, nil, common.PubKey{}))
	flag, ok = common.SignatureFlag(bl.GetHeader().Signature.GetBytes())
	require.True(t, ok)
	require.True(t, flag)
	require.Equal(t, parent().Encryption2, bl.GetHeader().Encryption2)
	v.forged(t, bl, nil, otherSpare, "spare replacement too soon")
	v.c.Repool(t, bl)
	v.apply(t, bl)
	require.EqualValues(t, 16, account.GetBalance(to.ByteValue))
	wiredchain.RequireNativeInvariants(t)

	// A rewind takes the changes back one by one.
	v.as(v.voters[0])
	require.True(t, services.ResetAccountsAndBlocksSync(pausedAt))
	v.schemes(t, oldPrimary, spare, true)
	retired, err = pubkeys.RetiredSchemeNamesAsOf(pubkeys.NoHeightLimit)
	require.NoError(t, err)
	require.NotContains(t, retired, oldPrimary)
	require.True(t, services.ResetAccountsAndBlocksSync(base))
	v.schemes(t, oldPrimary, spare, false)
	v.follow(t)
	require.True(t, verifiesNow(v.tx(t, v.voters[1], true, to, 5, nil, common.PubKey{})))
}
