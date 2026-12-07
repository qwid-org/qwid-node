package syncServices

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// AUD5-3A-5 (DELTA-03): linkedHeader - behind branch evidence, the
// verified-ahead record that stops production, and the branch comparison -
// counts for a header's lottery only the attestations and fresh nonces this
// node authenticated (blocks.CheckLotteryEvidence); the fork gate authorises
// the attesters of a competing block on the staking snapshot of its parent.

// withAttestationsOn switches attestations on (with a bonus denominator of
// d) for the test. Call it BEFORE the chain is stored: the block encoding
// depends on it.
func withAttestationsOn(t *testing.T, d int64) {
	t.Helper()
	savedSlots, savedD := common.AttestationSlots, common.AttestationBonusDenominator
	common.AttestationSlots = 127
	common.AttestationBonusDenominator = d
	t.Cleanup(func() {
		common.AttestationSlots = savedSlots
		common.AttestationBonusDenominator = savedD
	})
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
// MinStakingForAttester staked at height 1, as storeH2Chain stakes the
// producer - and rewrites our snapshots at heights.
func stakeAttesters(t *testing.T, k *h2Key, ids []int, heights ...int64) {
	t.Helper()
	var op [common.AddressLength]byte
	copy(op[:], k.op.GetBytes())
	for _, id := range ids {
		var del [common.AddressLength]byte
		delAddr := common.GetDelegatedAccountAddress(int16(id))
		copy(del[:], delAddr.GetBytes())
		account.StakingAccounts[id].AllStakingAccounts[op] = account.StakingAccount{
			StakedBalance:      common.MinStakingForAttester,
			DelegatedAccount:   del,
			Address:            op,
			OperationalAccount: true,
			LastStakeHeight:    1,
			StakingDetails:     map[int64][]account.StakingDetail{1: {{Amount: common.MinStakingForAttester, LastUpdated: 1}}},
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
	tip := chain[60]
	tip.BaseBlock.BaseHeader.Difficulty = 1000
	hash, err := tip.CalcBlockHash()
	if err != nil {
		t.Fatal(err)
	}
	tip.BlockHash = hash
	if err := tip.StoreBlock(); err != nil {
		t.Fatal(err)
	}
	if got, err := blocks.LoadBlock(60); err != nil || got.GetHeader().Difficulty != 1000 {
		t.Fatalf("setup: our block 60 was not replaced: %v", err)
	}
	return tip
}

// drawnH2Block is k's block on parent embedding atts, stamped with the first
// second from `from` on whose lottery (by structure, CheckLottery) wins with
// atts and - when atts is not empty - loses with one fewer. It returns the
// block and its second. The block lists txs.
func drawnH2Block(t *testing.T, k *h2Key, parent blocks.Block, from int64, atts [][]byte, txs []common.Hash) (blocks.Block, int64) {
	t.Helper()
	bl := h2BlockWithTxs(t, k, parent, 0, txs)
	bl.BaseBlock.Attestations = atts
	pts := parent.GetBlockTimeStamp()
	h := bl.GetHeader().Height
	stamp := func(b *blocks.Block, s int64) {
		b.BaseBlock.BlockTimeStamp = s
		b.BaseBlock.BaseHeader.Difficulty = blocks.AdjustDifficulty(parent.GetHeader().Difficulty, s-pts)
		b.BaseBlock.BaseHeader.SignatureMessage = blocks.NonceMessage(s, b.GetHeader().DelegatedAccount, parent, h)
	}
	fewer := bl
	if len(atts) > 0 {
		fewer.BaseBlock.Attestations = atts[:len(atts)-1]
	}
	for s := from; s <= common.GetCurrentTimeStampInSecond(); s++ {
		stamp(&bl, s)
		if blocks.CheckLottery(bl, parent) != nil {
			continue
		}
		if len(atts) > 0 {
			stamp(&fewer, s)
			if blocks.CheckLottery(fewer, parent) == nil {
				continue
			}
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
	withAttestationsOn(t, 3)
	chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
	stakeAttesters(t, k, []int{200, 201, 202}, 60)
	tip := hardTip(t, chain)
	withN01Node(t)
	withFreshMissingTx(t)
	withN01Clock(t)
	n := int(common.SyncedTolerance) + 1

	padded := paddedBatch(t, k, tip, true)
	if err := blocks.CheckLottery(padded[0], tip); err != nil {
		t.Fatalf("setup: the padded header loses even by structure: %v", err)
	}
	if linkedHeader(padded[0], 61, tip, stakeSnapshots{}) {
		t.Fatal("a header winning only through unsigned attestations was linked")
	}
	if top, bodies := verifiedAheadTop(padded, heightsFrom(61, n), 60); top != 60 || len(bodies) != 0 {
		t.Fatalf("verifiedAheadTop over the padded batch = %d, want 60", top)
	}
	if got := branchTipFrom(append([]blocks.Block{tip}, padded...), heightsFrom(60, n+1), 0, nil); got != 60 {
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

	genuine := paddedBatch(t, k, tip, false)
	if !linkedHeader(genuine[0], 61, tip, stakeSnapshots{}) {
		t.Fatal("a header winning through authentic attestations was not linked")
	}
	if top, _ := verifiedAheadTop(genuine, heightsFrom(61, n), 60); top != 60+int64(n) {
		t.Fatalf("verifiedAheadTop over the authentic batch = %d, want %d", top, 60+n)
	}
	if got := branchTipFrom(append([]blocks.Block{tip}, genuine...), heightsFrom(60, n+1), 0, nil); got != 60+int64(n) {
		t.Fatalf("branchTipFrom stopped at %d over the authentic batch", got)
	}
	recordHeaderRequest(requestedPeer, 60, 70)
	OnMessage(requestedPeer, shMessage(heightsFrom(61, n), genuine))
	if !common.IsBehindNetwork() {
		t.Fatal("the authentic batch did not arm the verified-ahead record")
	}
}

func TestForkGateAuthorizesAttestersOnSnapshot(t *testing.T) {
	withAttestationsOn(t, 3)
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
	withAttestationsOn(t, 3)
	chain, k := withH2Chain(t, func() *h2Key { return newH2Key(t) })
	stakeAttesters(t, k, []int{200, 201, 202}, 60)
	tip := hardTip(t, chain)
	charges := countSyncCharges(t)
	genuine := paddedBatch(t, k, tip, false)
	if !linkedHeader(genuine[0], 61, tip, stakeSnapshots{}) {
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
		if linkedHeader(genuine[0], 61, tip, stakeSnapshots{}) {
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
