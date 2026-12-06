package nonceServices

import (
	"path/filepath"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/oracles"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

// Final review Important 2 (stage 2A): the nonce a node BUILDS
// (generateNonceMsg) must pass the rules that JUDGE it once a producer embeds
// it as an oracle proof - proof ancestry (GENESIS-03), the nonce shape and the
// per-proof size cap (GENESIS-04) - and survive the producer filter
// (AuthorizedOracleProofs). Otherwise every honest validator's nonce would be
// refused, or silently left out, in every block. Checked at the bottom of the
// chain, where the rules read ancestors most differently: the nonce for block
// 1 (tip = genesis), embedded in block 1 and in block 2.

// ownNonceChain is a stored chain whose active wallet is the operator of the
// node's delegated account, with its primary key registered at genesis.
type ownNonceChain struct {
	t        *testing.T
	enc1     []byte
	enc2     []byte
	stored   []blocks.Block
	operator common.Address
}

func withOwnNonceChain(t *testing.T) *ownNonceChain {
	t.Helper()
	logger.InitLogger()
	common.SetChainTagForTest(t, [32]byte{0x7E, 0x57, 'n', 'o', 'n', 'c', 'e'})

	db := &database.BlockchainDB{}
	pdb, err := db.InitPermanent(filepath.Join(t.TempDir(), "blockchain"))
	if err != nil {
		t.Skipf("RocksDB unavailable: %v", err)
	}
	savedDB := database.MainDB
	database.MainDB = pdb
	savedTrie := pubkeys.GlobalMerkleTree
	pubkeys.InitPermanentTrie()
	savedWallet := wallet.GetActiveWallet()
	savedHeight := common.GetHeight()
	savedStaking := account.StakingAccounts
	t.Cleanup(func() {
		account.StakingAccounts = savedStaking
		common.SetHeight(savedHeight)
		wallet.SetActiveWallet(savedWallet)
		pubkeys.GlobalMerkleTree = savedTrie
		pdb.Close()
		database.MainDB = savedDB
	})
	if err := oracles.RefreshPrice(oracles.FixedQWDUSD); err != nil {
		t.Fatal(err)
	}

	// The node's wallet, its primary key registered (no PR record: height 0).
	w := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	w.SetPassword("own-nonce-test-password")
	acc, err := wallet.GenerateNewAccount(w, common.SigName())
	if err != nil {
		t.Skipf("cannot build wallet: %v", err)
	}
	w.Account1 = acc
	acc2, err := wallet.GenerateNewAccount(w, common.SigName2())
	if err != nil {
		t.Skipf("cannot build wallet: %v", err)
	}
	w.Account2 = acc2
	w.SetIdentityFromAccounts()
	wallet.SetActiveWallet(&w)
	pk := w.Account1.PublicKey
	pk.MainAddress = w.MainAddress
	if err := blocks.StorePubKey(pk); err != nil {
		t.Fatal(err)
	}
	if err := blocks.StorePubKeyInPatriciaTrie(pk, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}

	// It operates the node's delegated account with the node minimum.
	id, err := account.IntDelegatedAccountFromAddress(common.GetDelegatedAccount())
	if err != nil || id <= 0 || id >= 256 {
		t.Skipf("no delegated account configured for this node: %v", err)
	}
	for i := range account.StakingAccounts {
		account.StakingAccounts[i] = account.StakingAccountsType{
			AllStakingAccounts: map[[common.AddressLength]byte]account.StakingAccount{},
		}
	}
	var op, del [common.AddressLength]byte
	copy(op[:], w.MainAddress.GetBytes())
	delAddr := common.GetDelegatedAccount()
	copy(del[:], delAddr.GetBytes())
	account.StakingAccounts[id].AllStakingAccounts[op] = account.StakingAccount{
		StakedBalance:      common.MinStakingForNode,
		DelegatedAccount:   del,
		Address:            op,
		OperationalAccount: true,
		StakingDetails:     map[int64][]account.StakingDetail{0: {{Amount: common.MinStakingForNode}}},
	}
	account.RecordOperatorCandidate(id, 0)
	if !account.IsTop128StakingNode(id, w.MainAddress, common.GetHeight()+1) {
		t.Fatal("fixture: the node's wallet does not operate its delegated account")
	}

	c := &ownNonceChain{t: t, operator: w.MainAddress}
	if c.enc1, err = oqs.GenerateBytesFromParams(common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength(), common.IsPaused()); err != nil {
		t.Fatal(err)
	}
	if c.enc2, err = oqs.GenerateBytesFromParams(common.SigName2(), common.PubKeyLength2(), common.PrivateKeyLength2(), common.SignatureLength2(), common.IsPaused2()); err != nil {
		t.Fatal(err)
	}
	c.store() // genesis
	return c
}

// store appends a block on the stored tip and makes it the node's height.
func (c *ownNonceChain) store() blocks.Block {
	c.t.Helper()
	h := int64(len(c.stored))
	prev := common.EmptyHash()
	if h > 0 {
		prev = c.stored[h-1].BlockHash
	}
	sig, err := common.GetSignatureFromBytes(make([]byte, common.SignatureLength()), common.EmptyAddress())
	if err != nil {
		c.t.Fatal(err)
	}
	bl := blocks.Block{
		BaseBlock: blocks.BaseBlock{
			BaseHeader: blocks.BaseHeader{
				PreviousHash:     prev,
				DelegatedAccount: common.EmptyAddress(),
				OperatorAccount:  common.EmptyAddress(),
				Height:           h,
				Encryption1:      c.enc1,
				Encryption2:      c.enc2,
				SignatureMessage: []byte{1, 2, 3},
				Signature:        sig,
			},
			Supply:          1_000_000_000_000,
			PriceOracleData: []byte{},
			RandOracleData:  []byte{},
		},
		TransactionsHashes: []common.Hash{},
	}
	if bl.BlockHash, err = bl.CalcBlockHash(); err != nil {
		c.t.Fatal(err)
	}
	if err := bl.StoreBlock(); err != nil {
		c.t.Fatal(err)
	}
	c.stored = append(c.stored, bl)
	common.SetHeight(h)
	return bl
}

// ownNonce is what generateNonceMsg sends at the current tip, decoded as a
// receiver decodes it.
func (c *ownNonceChain) ownNonce() (transactionsDefinition.Transaction, []byte) {
	c.t.Helper()
	msg, err := generateNonceMsg([2]byte{'N', 'N'})
	if err != nil {
		c.t.Fatalf("generateNonceMsg: %v", err)
	}
	items := msg.TransactionsBytes[[2]byte{'N', 'N'}]
	if len(items) != 1 {
		c.t.Fatalf("generateNonceMsg sent %d nonces, want 1", len(items))
	}
	var tx transactionsDefinition.Transaction
	decoded, rest, err := tx.GetFromBytes(items[0])
	if err != nil || len(rest) != 0 {
		c.t.Fatalf("own nonce does not decode: %v, %d trailing bytes", err, len(rest))
	}
	if sender := decoded.GetSenderAddress(); sender != c.operator {
		c.t.Fatalf("own nonce sent by %s, want the node's wallet", sender.GetHex())
	}
	return decoded, items[0]
}

// mustPass asserts that the proof, embedded in a child of parent, passes every
// rule a validator applies to an embedded nonce that needs no staking state,
// and that the producer filter for that child keeps it.
func (c *ownNonceChain) mustPass(name string, proof transactionsDefinition.Transaction, raw []byte, parent blocks.Block) {
	c.t.Helper()
	child := blocks.Block{BaseBlock: blocks.BaseBlock{BaseHeader: blocks.BaseHeader{
		Height:       parent.GetHeader().Height + 1,
		PreviousHash: parent.BlockHash,
	}}}
	stored := func(height int64) ([]byte, bool) {
		if height > parent.GetHeader().Height {
			return nil, false
		}
		hb, err := blocks.LoadHashOfBlock(height)
		return hb, err == nil
	}
	if err := blocks.ProofAncestryRefusal(proof, child, stored); err != nil {
		c.t.Fatalf("%s: proof ancestry refuses the node's own nonce in block %d: %v", name, child.GetHeader().Height, err)
	}
	// The nonce shape rule runs inside VerifyNonceAsOf (nonceShapeError), as
	// in AuthenticateOracleProofs, with the key registry as of the parent.
	if !proof.VerifyNonceAsOf(common.SigName(), common.SigName2(), common.IsPaused(), common.IsPaused2(), parent.GetHeader().Height) {
		c.t.Fatalf("%s: the node's own nonce fails VerifyNonceAsOf (shape or signature) as of block %d", name, parent.GetHeader().Height)
	}
	if len(raw) > blocks.MaxOracleProofSize {
		c.t.Fatalf("%s: the node's own nonce takes %d bytes, over MaxOracleProofSize %d", name, len(raw), blocks.MaxOracleProofSize)
	}
	if kept := blocks.AuthorizedOracleProofs([][]byte{raw}, parent); len(kept) != 1 {
		c.t.Fatalf("%s: the producer filter for block %d leaves the node's own nonce out", name, child.GetHeader().Height)
	}
}

func TestOwnNonceForBlockOnePassesTheProofRules(t *testing.T) {
	c := withOwnNonceChain(t)
	genesis := c.stored[0]

	proof, raw := c.ownNonce() // tip = genesis: the nonce for block 1
	if proof.Height != 1 {
		t.Fatalf("own nonce at height %d, want 1", proof.Height)
	}
	c.mustPass("embedded in block 1", proof, raw, genesis)

	// Block 1 is stored; block 2 embeds the proof naming genesis.
	block1 := c.store()
	c.mustPass("embedded in block 2", proof, raw, block1)

	// And the nonce built on block 1, for block 2.
	proof2, raw2 := c.ownNonce()
	c.mustPass("the nonce for block 2", proof2, raw2, block1)
}
