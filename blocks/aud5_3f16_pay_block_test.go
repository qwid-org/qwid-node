package blocks

import (
	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"math/rand"
	"testing"
)

func rewardBlock(id int, op [common.AddressLength]byte, h int64, pct int16) Block {
	return Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: h, DelegatedAccount: common.GetDelegatedAccountAddress(int16(id)), OperatorAccount: common.Address{ByteValue: op}}, RewardPercentage: pct}}
}

func TestRewardWritesOneDelegatedRecord(t *testing.T) {
	defer account.TakeWriterForTest()()

	t.Cleanup(account.SnapshotStateForTest())
	account.ResetStateForTest()
	op := [common.AddressLength]byte{0xce, 0xfa}
	for i := 0; i < 10000; i++ {
		account.SetStakingEntryForTest(7, account.StakingEntry{Staker: [common.AddressLength]byte{byte(i), byte(i >> 8)}, Stake: 1})
	}
	d, e := account.StakingWritesForTest()
	if err := payBlockRewards(rewardBlock(7, op, 51, 200), AttestationSettlement{Minted: 1000}); err != nil {
		t.Fatal(err)
	}
	dd, ee := account.StakingWritesForTest()
	if dd-d != 1 || ee-e != 1 || account.Withdrawable(7, op) != 200 {
		t.Fatalf("writes delegated %d entry %d, operator %d", dd-d, ee-e, account.Withdrawable(7, op))
	}
	d, e = dd, ee
	if err := payBlockRewards(rewardBlock(7, op, 52, 200), AttestationSettlement{}); err != nil {
		t.Fatal(err)
	}
	_ = account.Withdrawable(7, op)
	if err := account.WithdrawReward(op, 7, -201, 52); err == nil {
		t.Fatal("excess withdrawal accepted")
	}
	if dd, ee = account.StakingWritesForTest(); dd != d || ee != e {
		t.Fatal("zero reward, read or refused withdrawal wrote a record")
	}
}

func TestAttestationPayeeRuleAndZeroProducerStake(t *testing.T) {
	defer account.TakeWriterForTest()()

	t.Cleanup(account.SnapshotStateForTest())
	account.ResetStateForTest()
	op, attester, staker := [common.AddressLength]byte{1}, [common.AddressLength]byte{2}, [common.AddressLength]byte{3}
	account.SetStakingEntryForTest(2, account.StakingEntry{Staker: staker, Stake: 4})
	s := AttestationSettlement{Minted: 100, Payees: []AttestationPayee{{ID: 2, Signer: attester, Pay: 32}, {ID: 3, Signer: attester, Pay: 16}}}
	if err := payBlockRewards(rewardBlock(1, op, 50, 200), s); err != nil {
		t.Fatal(err)
	}
	if account.Withdrawable(2, staker) != 32 || account.Withdrawable(2, attester) != 0 || account.Withdrawable(1, op) != 68 || account.GetStakingEntry(1, op).Stake != 0 || account.Totals().Rewards != 100 {
		t.Fatal("payouts disagree with post-transaction stake")
	}
}

func TestRewardParityWithLiveBlockPayout(t *testing.T) {
	defer account.TakeWriterForTest()()

	t.Cleanup(account.SnapshotStateForTest())
	account.ResetStateForTest()
	op, a, b := [common.AddressLength]byte{1}, [common.AddressLength]byte{2}, [common.AddressLength]byte{3}
	account.SetStakingEntryForTest(1, account.StakingEntry{Staker: a, Stake: 3})
	account.SetStakingEntryForTest(1, account.StakingEntry{Staker: b, Stake: 4})
	account.SetStakingEntryForTest(2, account.StakingEntry{Staker: b, Stake: 11})
	producer, attester := newNewAccount3F(), newNewAccount3F()
	producer.d.Total, producer.d.Stakers = 7, 2
	producer.entry(a).Stake, producer.entry(b).Stake = 3, 4
	attester.d.Total, attester.d.Stakers = 11, 1
	attester.entry(b).Stake = 11
	r := rand.New(rand.NewSource(316))
	var total int64
	for h := int64(1); h <= 2000; h++ {
		amount := 1 + r.Int63n(10000)
		pay := r.Int63n(amount)
		pct := r.Intn(501)
		s := AttestationSettlement{Minted: amount, Payees: []AttestationPayee{{ID: 2, Signer: b, Pay: pay}}}
		if err := payBlockRewards(rewardBlock(1, op, h, int16(pct)), s); err != nil {
			t.Fatal(err)
		}
		if err := attester.d.Distribute(pay); err != nil {
			t.Fatal(err)
		}
		cut := (amount - pay) * int64(pct) / 1000
		if err := producer.d.Distribute(amount - pay - cut); err != nil {
			t.Fatal(err)
		}
		producer.entry(op).Rewards += cut
		total += amount
		for i, oracle := range []*newAccount3F{producer, attester} {
			n := i + 1
			for _, addr := range [][common.AddressLength]byte{op, a, b} {
				if got, want := account.Withdrawable(n, addr), account.EntryWithdrawable(oracle.d, *oracle.entry(addr)); got != want {
					t.Fatalf("height %d id %d reward %d, want %d", h, n, got, want)
				}
			}
			if !account.AccumulatorInvariantHolds(account.GetDelegated(n), account.AllStakingEntriesForTest(n)) {
				t.Fatalf("height %d id %d: invariant", h, n)
			}
		}
		if got := account.Totals().Rewards; got != total {
			t.Fatalf("height %d minted %d, recorded %d", h, total, got)
		}
	}
}
