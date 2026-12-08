package syncServices

import (
	"math/big"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// AUD5-3A-5 (DELTA-03), stage 3E section 1.5: linkedHeader - behind branch
// evidence, the verified-ahead record that stops production, and the branch
// comparison - counts for a header's lottery only the attester stake this
// node authenticated on its snapshot at the parent
// (blocks.CheckLotteryEvidence; validators' oracle proofs count for nothing);
// the fork gate authorises the attesters of a competing block on the staking
// snapshot of its parent.

// withAttestationsOn switches attestations on for the test. Call it BEFORE
// the chain is stored: the block encoding depends on it.
func withAttestationsOn(t *testing.T) {
	t.Helper()
	savedSlots := common.AttestationSlots
	common.AttestationSlots = 127
	t.Cleanup(func() { common.AttestationSlots = savedSlots })
}

// h2AttesterStake is each test attester account's stake: just below the
// node minimum, so it is an attester and not a validator, and three of them
// beside the producer's node minimum give a real bonus (stage 3E: the bonus
// is the attested share of the eligible stake).
func h2AttesterStake() int64 { return common.MinStakingForNode - 1 }

// h2Bonus is the bonus n counting attestations of test attesters give a
// block at height on our live staking state (which the tests store as the
// parent's snapshot): stage 3E's q = min(1000, A*1000/E_all).
func h2Bonus(n int, height int64) int64 {
	if n <= 0 {
		return 0
	}
	eAll := account.LiveView(height).EAll()
	if eAll <= 0 {
		return 0
	}
	a := new(big.Int).Mul(big.NewInt(int64(n)), big.NewInt(h2AttesterStake()))
	a.Mul(a, big.NewInt(1000))
	a.Quo(a, big.NewInt(eAll))
	if a.Cmp(big.NewInt(1000)) > 0 {
		return 1000
	}
	return a.Int64()
}

// h2Attestation is k's nonce for delegated account id at height on
// parentHash; forged replaces its signature by bytes nobody signed.
func h2Attestation(t *testing.T, k *h2Key, id int16, height int64, parentHash common.Hash, forged bool) []byte {
	t.Helper()
	opt := common.GetByteInt64(height - 1)
	opt = append(opt, parentHash.GetBytes()...)
	opt = append(opt, common.GetByteInt64(0)...)
	opt = append(opt, common.GetByteInt64(0)...)
	opt = append(opt, common.BytesToLenAndBytes(nil)...)
	opt = append(opt, common.BytesToLenAndBytes(nil)...)
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.op, SendingTime: 1},
		TxData:  transactionsDefinition.TxData{Recipient: common.GetDelegatedAccountAddress(id), OptData: opt},
		Height:  height,
	}
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	msg, err := common.SigningMessage(common.KindNonce, tx.Hash.GetBytes())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := k.s.Sign(msg)
	if err != nil {
		t.Fatal(err)
	}
	if forged {
		for i := range raw {
			raw[i] ^= 0x5A
		}
	}
	if tx.Signature, err = common.GetSignatureFromBytes(append([]byte{0}, raw...), k.op); err != nil {
		t.Fatal(err)
	}
	return tx.GetBytes()
}

// stakeAttesters makes k the attester of accounts ids in our staking state -
// h2AttesterStake staked at height 1, as storeH2Chain stakes the producer -
// and rewrites our snapshots at heights.
func stakeAttesters(t *testing.T, k *h2Key, ids []int, heights ...int64) {
	t.Helper()
	stakeOperatorOf(t, k, ids, h2AttesterStake(), heights...)
}

// stakeOperatorOf makes k the operator of accounts ids with amount staked at
// height 1 and rewrites our snapshots at heights.
func stakeOperatorOf(t *testing.T, k *h2Key, ids []int, amount int64, heights ...int64) {
	t.Helper()
	var op [common.AddressLength]byte
	copy(op[:], k.op.GetBytes())
	for _, id := range ids {
		var del [common.AddressLength]byte
		delAddr := common.GetDelegatedAccountAddress(int16(id))
		copy(del[:], delAddr.GetBytes())
		account.StakingAccounts[id].AllStakingAccounts[op] = account.StakingAccount{
			StakedBalance:      amount,
			DelegatedAccount:   del,
			Address:            op,
			OperationalAccount: true,
			LastStakeHeight:    1,
			StakingDetails:     map[int64][]account.StakingDetail{1: {{Amount: amount, LastUpdated: 1}}},
		}
		account.RecordOperatorCandidate(id, 1)
	}
	for _, h := range heights {
		if err := account.StoreStakingAccounts(h); err != nil {
			t.Fatal(err)
		}
	}
}

// hardTip replaces our block 60 by one of difficulty 1000, so the lottery of
// the blocks above it is a real draw.
func hardTip(t *testing.T, chain []blocks.Block) blocks.Block {
	t.Helper()
	return hardBlock(t, chain, 60)
}

// hardBlock replaces our block h by one of difficulty 1000, carrying the
// schemes in force (an attestation counts only under its parent's schemes,
// blocks.ProofCounts).
func hardBlock(t *testing.T, chain []blocks.Block, h int64) blocks.Block {
	t.Helper()
	tip := chain[h]
	tip.BaseBlock.BaseHeader.Difficulty = 1000
	enc1, err := oqs.GenerateBytesFromParams(common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength(), common.IsPaused())
	if err != nil {
		t.Fatal(err)
	}
	enc2, err := oqs.GenerateBytesFromParams(common.SigName2(), common.PubKeyLength2(), common.PrivateKeyLength2(), common.SignatureLength2(), common.IsPaused2())
	if err != nil {
		t.Fatal(err)
	}
	tip.BaseBlock.BaseHeader.Encryption1, tip.BaseBlock.BaseHeader.Encryption2 = enc1, enc2
	hash, err := tip.CalcBlockHash()
	if err != nil {
		t.Fatal(err)
	}
	tip.BlockHash = hash
	if err := tip.StoreBlock(); err != nil {
		t.Fatal(err)
	}
	if got, err := blocks.LoadBlock(h); err != nil || got.GetHeader().Difficulty != 1000 {
		t.Fatalf("setup: our block %d was not replaced: %v", h, err)
	}
	return tip
}

// drawnH2Block is k's block on parent embedding atts, stamped with the first
// second from `from` on whose ticket wins with the bonus of len(atts)
// counting test attestations (h2Bonus) and - when atts is not empty - loses
// with one fewer. It returns the block and its second. The block lists txs.
// The precheck (CheckLottery) allows a block with attestations the full
// bonus, so the drawn block passes it.
func drawnH2Block(t *testing.T, k *h2Key, parent blocks.Block, from int64, atts [][]byte, txs []common.Hash) (blocks.Block, int64) {
	t.Helper()
	h := parent.GetHeader().Height + 1
	return drawnH2BlockWith(t, k, parent, from, atts, txs, h2Bonus(len(atts), h), h2Bonus(len(atts)-1, h),
		func(b *blocks.Block, items [][]byte) { b.BaseBlock.Attestations = items })
}

// drawnH2BlockProofs is k's block on parent embedding proofs as oracle
// proofs (with the price data they back), stamped with a second that wins
// only with the bonus of len(proofs) counting attestations.
func drawnH2BlockProofs(t *testing.T, k *h2Key, parent blocks.Block, from int64, proofs [][]byte) (blocks.Block, int64) {
	t.Helper()
	h := parent.GetHeader().Height + 1
	return drawnH2BlockWith(t, k, parent, from, proofs, []common.Hash{}, h2Bonus(len(proofs), h), 0, func(b *blocks.Block, items [][]byte) {
		b.BaseBlock.OracleProofs = items
		data, err := blocks.OracleDataFromProofs(items)
		if err != nil {
			t.Fatal(err)
		}
		b.BaseBlock.PriceOracleData = data
	})
}

func drawnH2BlockWith(t *testing.T, k *h2Key, parent blocks.Block, from int64, atts [][]byte, txs []common.Hash, qWith, qLess int64, put func(*blocks.Block, [][]byte)) (blocks.Block, int64) {
	t.Helper()
	if len(atts) > 0 && qWith <= qLess {
		t.Fatalf("setup: %d items give no more bonus (%d) than one fewer (%d)", len(atts), qWith, qLess)
	}
	bl := h2BlockWithTxs(t, k, parent, 0, txs)
	put(&bl, atts)
	pts := parent.GetBlockTimeStamp()
	h := bl.GetHeader().Height
	// The block's difficulty (h2BlockWithTxs) is one value whatever its
	// second (stage 3E section 4).
	stamp := func(b *blocks.Block, s int64) {
		b.BaseBlock.BlockTimeStamp = s
		b.BaseBlock.BaseHeader.SignatureMessage = blocks.NonceMessage(s, b.GetHeader().DelegatedAccount, parent, h)
	}
	for s := max(from, pts+1); s <= common.GetCurrentTimeStampInSecond(); s++ {
		stamp(&bl, s)
		if blocks.CheckLotteryWeighted(bl, parent, qWith) != nil {
			continue
		}
		if len(atts) > 0 && blocks.CheckLotteryWeighted(bl, parent, qLess) == nil {
			continue
		}
		sealH2Block(t, k, &bl)
		return bl, s
	}
	t.Fatal("no second whose lottery the test needs")
	return bl, 0
}

// paddedBatch is a batch 61..65 on our hard tip: 61 wins only with three
// attestations for accounts 200..202 (forged or genuine), the rest win
// without any. 61 lists two transactions we do not hold, so the batch is
// judged but never applied.
func paddedBatch(t *testing.T, k *h2Key, tip blocks.Block, forged bool) []blocks.Block {
	t.Helper()
	atts := [][]byte{
		h2Attestation(t, k, 200, 61, tip.BlockHash, forged),
		h2Attestation(t, k, 201, 61, tip.BlockHash, forged),
		h2Attestation(t, k, 202, 61, tip.BlockHash, forged),
	}
	from := common.GetCurrentTimeStampInSecond() - 400_000
	first, s := drawnH2Block(t, k, tip, from, atts, bogusHashes(2, 0xA5))
	batch := []blocks.Block{first}
	parent := first
	for i := 1; i < int(common.SyncedTolerance)+1; i++ {
		next, ns := drawnH2Block(t, k, parent, s+1, nil, []common.Hash{})
		batch = append(batch, next)
		parent, s = next, ns
	}
	return batch
}

func TestLinkedHeaderUsesEvidence(t *testing.T) {
	withAttestationsOn(t)
	chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
	stakeAttesters(t, k, []int{200, 201, 202}, 60)
	tip := hardTip(t, chain)
	withN01Node(t)
	withFreshMissingTx(t)
	withN01Clock(t)
	charges := countSyncCharges(t)
	n := int(common.SyncedTolerance) + 1

	padded := paddedBatch(t, k, tip, true)
	if err := blocks.CheckLottery(padded[0], tip); err != nil {
		t.Fatalf("setup: the padded header loses even by structure: %v", err)
	}
	if linkedHeader(padded[0], 61, tip, stakeSnapshots{}, blocks.StoredTimes(tip)) == linked {
		t.Fatal("a header winning only through unsigned attestations was linked")
	}
	if top, bodies := verifiedAheadTop(padded, heightsFrom(61, n), 60); top != 60 || len(bodies) != 0 {
		t.Fatalf("verifiedAheadTop over the padded batch = %d, want 60", top)
	}
	if got, _ := branchTipFrom(append([]blocks.Block{tip}, padded...), heightsFrom(60, n+1), 0, nil, blocks.StoredTimes(tip)); got != 60 {
		t.Fatalf("branchTipFrom passed the padded header: %d", got)
	}
	recordHeaderRequest(requestedPeer, 60, 70)
	OnMessage(requestedPeer, shMessage(heightsFrom(61, n), padded))
	if common.IsBehindNetwork() || common.VerifiedAhead() > 60 {
		t.Fatalf("the padded batch armed the verified-ahead record (%d)", common.VerifiedAhead())
	}
	if common.IsSyncing.Load() {
		t.Fatal("the padded batch set IsSyncing")
	}
	if *charges != 0 {
		t.Fatalf("the padded batch charged %d time(s): its refusal is on our state", *charges)
	}

	genuine := paddedBatch(t, k, tip, false)
	if linkedHeader(genuine[0], 61, tip, stakeSnapshots{}, blocks.StoredTimes(tip)) != linked {
		t.Fatal("a header winning through authentic attestations was not linked")
	}
	if top, _ := verifiedAheadTop(genuine, heightsFrom(61, n), 60); top != 60+int64(n) {
		t.Fatalf("verifiedAheadTop over the authentic batch = %d, want %d", top, 60+n)
	}
	if got, _ := branchTipFrom(append([]blocks.Block{tip}, genuine...), heightsFrom(60, n+1), 0, nil, blocks.StoredTimes(tip)); got != 60+int64(n) {
		t.Fatalf("branchTipFrom stopped at %d over the authentic batch", got)
	}
	recordHeaderRequest(requestedPeer, 60, 70)
	OnMessage(requestedPeer, shMessage(heightsFrom(61, n), genuine))
	if !common.IsBehindNetwork() {
		t.Fatal("the authentic batch did not arm the verified-ahead record")
	}
}

func TestForkGateAuthorizesAttestersOnSnapshot(t *testing.T) {
	withAttestationsOn(t)
	chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
	competing := func() blocks.Block {
		bl := h2Block(t, k, chain[58], 0)
		bl.BaseBlock.Attestations = [][]byte{h2Attestation(t, k, 200, 59, chain[58].BlockHash, false)}
		sealH2Block(t, k, &bl)
		return bl
	}
	// k signs the attestation, but is no attester of 200 in our snapshot.
	bl := competing()
	if trie, err := blocks.CheckBaseBlock(bl, chain[58], false); err != nil {
		t.Fatalf("setup: the competing block fails its stateless checks: %v", err)
	} else {
		trie.Destroy()
	}
	if v, err := competingBlockValidOn(bl, chain[58]); v != forkRefused {
		t.Fatalf("an attestation by a non-attester on our snapshot gave verdict %d (%v), want forkRefused", v, err)
	}
	// Once the snapshot of 58 names k the attester of 200, the block passes.
	stakeAttesters(t, k, []int{200}, 58)
	if v, err := competingBlockValidOn(bl, chain[58]); v != forkVerified {
		t.Fatalf("an authorised attestation gave verdict %d (%v), want forkVerified", v, err)
	}
}

// A registry read that fails while the evidence is judged (AUD5-3A-3) links
// nothing, lets no panic escape and charges nobody.
func TestLinkedHeaderEvidenceLocalFault(t *testing.T) {
	withAttestationsOn(t)
	chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
	stakeAttesters(t, k, []int{200, 201, 202}, 60)
	tip := hardTip(t, chain)
	charges := countSyncCharges(t)
	genuine := paddedBatch(t, k, tip, false)
	if linkedHeader(genuine[0], 61, tip, stakeSnapshots{}, blocks.StoredTimes(tip)) != linked {
		t.Fatal("setup: the authentic header is not linked")
	}
	hits := 0
	pubkeys.InvalidatePubKeyCache(k.op.GetBytes())
	restore := failSyncRegistryUnder("blocks.CheckLotteryEvidence", &hits)
	defer restore()
	func() {
		defer func() {
			if p := recover(); p != nil {
				t.Fatalf("a panic escaped linkedHeader: %v", p)
			}
		}()
		if linkedHeader(genuine[0], 61, tip, stakeSnapshots{}, blocks.StoredTimes(tip)) == linked {
			t.Error("a header was linked on evidence our registry could not read")
		}
	}()
	if hits == 0 {
		t.Fatal("setup: the evidence read no registry record")
	}
	if *charges != 0 {
		t.Fatalf("%d charge(s) for our own storage fault", *charges)
	}
}

// Fix round 1 (I-1, ruling R13), stage 3E: the fork gate's own block counts
// for its lottery only the attestations of attesters authorised on our
// snapshot. Validators' oracle proofs - fresh nonces whose signers block
// application authorises - count for nothing since stage 3E (owner decision
// 1): a block winning only through them fails the precheck itself. One
// registered key signing an attestation for every attester account is
// refused on our snapshot (A4) - an earlier winning second, and with it the
// equal-height order, cannot be bought.
func TestForkGateCountsOnlyAuthorisedFreshNonces(t *testing.T) {
	withAttestationsOn(t)
	var stranger *h2Key
	chain, k := withH2Chain(t, func() *h2Key {
		stranger = newH2Key(t) // registered, operates nothing
		return newH2Key(t)
	})
	stakeOperatorOf(t, k, []int{2, 3, 4}, common.MinStakingForNode, 58)
	stakeAttesters(t, k, []int{200, 201, 202}, 58)
	parent := hardBlock(t, chain, 58)
	charges := countSyncCharges(t)
	from := common.GetCurrentTimeStampInSecond() - 400_000
	nonces := func(signer *h2Key, ids ...int16) [][]byte {
		out := [][]byte{}
		for _, id := range ids {
			out = append(out, h2Attestation(t, signer, id, 59, parent.BlockHash, false))
		}
		return out
	}

	// The validators' own fresh nonces as oracle proofs: no bonus at all.
	proofs, _ := drawnH2BlockProofs(t, k, parent, from, nonces(k, 2, 3, 4))
	if err := blocks.CheckLottery(proofs, parent); err == nil {
		t.Fatal("a block winning only through oracle proofs passed the lottery precheck")
	}
	if v, _ := competingBlockValidOn(proofs, parent); v == forkVerified {
		t.Fatal("a fork block winning only through oracle proofs was verified")
	}

	// A stranger's attestations for the attester accounts.
	padded, s := drawnH2Block(t, k, parent, from, nonces(stranger, 200, 201, 202), []common.Hash{})
	if trie, err := blocks.CheckBaseBlock(padded, parent, false); err != nil {
		t.Fatalf("setup: the padded fork block fails its stateless checks: %v", err)
	} else {
		trie.Destroy()
	}
	if v, err := competingBlockValidOn(padded, parent); v != forkRefused {
		t.Fatalf("a fork block winning through a non-attester's nonces gave verdict %d (%v), want forkRefused", v, err)
	}
	if v := verifyCompetingBlock(padded, 59); v != forkRefused {
		t.Fatalf("verifyCompetingBlock gave %d, want forkRefused", v)
	}

	// Control: the same draw with the attesters' own nonces.
	genuine, gs := drawnH2Block(t, k, parent, from, nonces(k, 200, 201, 202), []common.Hash{})
	if gs != s {
		t.Fatalf("setup: the draws differ (%d, %d)", s, gs)
	}
	if v, err := competingBlockValidOn(genuine, parent); v != forkVerified {
		t.Fatalf("a fork block winning through authorised attestations gave verdict %d (%v), want forkVerified", v, err)
	}
	if *charges != 0 {
		t.Fatalf("%d charge(s): a refusal on our snapshot charges nobody", *charges)
	}
}

// Fix round 1 (M-2, ruling R14): a fork-branch header below our tip is judged
// on our key registry as of its parent - what consensus reads - not as of our
// tip, which holds our own branch's registrations above the fork point.
func TestLinkedHeaderBelowTipReadsRegistryAsOfParent(t *testing.T) {
	withAttestationsOn(t)
	var att *h2Key
	chain, k := withH2Chain(t, func() *h2Key {
		att = newH2Key(t)
		return newH2Key(t)
	})
	stakeAttesters(t, att, []int{200, 201, 202}, 58)
	parent := hardBlock(t, chain, 58)
	atts := [][]byte{
		h2Attestation(t, att, 200, 59, parent.BlockHash, false),
		h2Attestation(t, att, 201, 59, parent.BlockHash, false),
		h2Attestation(t, att, 202, 59, parent.BlockHash, false),
	}
	bl, _ := drawnH2Block(t, k, parent, common.GetCurrentTimeStampInSecond()-400_000, atts, []common.Hash{})
	register := func(h int64) {
		t.Helper()
		if err := pubkeys.StoreRegistrationHeight(att.op, h); err != nil {
			t.Fatal(err)
		}
		pubkeys.InvalidatePubKeyCache(att.op.GetBytes())
	}
	register(58)
	if linkedHeader(bl, 59, parent, stakeSnapshots{}, blocks.StoredTimes(parent)) != linked {
		t.Fatal("setup: a header whose attester key the parent holds was not linked")
	}
	register(59) // registered on our branch above the fork point, below our tip 60
	if linkedHeader(bl, 59, parent, stakeSnapshots{}, blocks.StoredTimes(parent)) == linked {
		t.Fatal("a header below our tip counted an attester key its parent does not hold")
	}
}

// Final review I-3, ruling R23: rule A4 refuses only on a snapshot AT the
// parent's height. On an older one (readStakingSnapshotNear may answer up to
// MinNumberOfBlocksInStake below) an attester whose role changed in the gap
// would make an honest competing block unadoptable for good; there the
// block is judged by the evidence (CheckLotteryEvidence counts only
// authorised signers) instead.
func TestForkGateA4OnlyOnSnapshotAtParent(t *testing.T) {
	withAttestationsOn(t)
	chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
	easyParent := chain[58]
	// k is no attester of 200 in our staking state; a snapshot 5 blocks
	// below the parent says so.
	older := easyParent.GetHeader().Height - 5
	if err := account.StoreStakingAccounts(older); err != nil {
		t.Fatal(err)
	}
	saved := readStakingSnapshotNear
	t.Cleanup(func() { readStakingSnapshotNear = saved })
	readAt := func(h int64) {
		readStakingSnapshotNear = func(int64, int64) (*account.StakingSnapshot, error) {
			return account.ReadStakingSnapshotAt(h)
		}
	}
	readAt(older)

	// A block whose lottery holds without the attestation: not refused by
	// A4 on the older snapshot.
	easy := h2Block(t, k, easyParent, 0)
	easy.BaseBlock.Attestations = [][]byte{h2Attestation(t, k, 200, 59, easyParent.BlockHash, false)}
	sealH2Block(t, k, &easy)
	if v, err := competingBlockValidOn(easy, easyParent); v != forkVerified {
		t.Fatalf("an attester unauthorised on a snapshot 5 blocks below the parent gave verdict %d (%v), want forkVerified (A4 skipped)", v, err)
	}

	// A block that wins only with the attestation: judged by the evidence,
	// which does not count the unauthorised attester.
	hardParent := hardBlock(t, chain, 58)
	from := common.GetCurrentTimeStampInSecond() - 400_000
	needy, _ := drawnH2Block(t, k, hardParent, from,
		[][]byte{h2Attestation(t, k, 200, 59, hardParent.BlockHash, false)}, []common.Hash{})
	v, err := competingBlockValidOn(needy, hardParent)
	if v != forkRefused || err == nil || !strings.Contains(err.Error(), "proof of synergy fails with the authenticated attestations") {
		t.Fatalf("a block winning only through an attester unauthorised on the older snapshot gave verdict %d (%v), want forkRefused by the evidence", v, err)
	}

	// On a snapshot at the parent's height A4 refuses, as before. The fork
	// gate judges a block on our stored block index-1 (its difficulty's
	// anchors are ours, stage 3E section 4.2): easyParent is ours again.
	if err := easyParent.StoreBlock(); err != nil {
		t.Fatal(err)
	}
	if err := account.StoreStakingAccounts(easyParent.GetHeader().Height); err != nil {
		t.Fatal(err)
	}
	readAt(easyParent.GetHeader().Height)
	v, err = competingBlockValidOn(easy, easyParent)
	if v != forkRefused || err == nil || !strings.Contains(err.Error(), "is not signed by the attester") {
		t.Fatalf("on a snapshot at the parent the unauthorised attester gave verdict %d (%v), want forkRefused by A4", v, err)
	}
}
