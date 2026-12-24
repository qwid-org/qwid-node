package keyactions

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// W1 (audit 2026-12-18): a delegated account's number and both forms of its
// address name the same operation, for every account.
func TestStakingRecipientSameForEveryInputForm(t *testing.T) {
	for n := 1; n <= 255; n++ {
		a := common.GetDelegatedAccountAddress(int16(n))
		for _, in := range []string{fmt.Sprint(n), a.Text(), fmt.Sprintf("0x%x", a.GetBytes()), " " + a.Text() + "\n"} {
			for withdraw, want := range map[bool]int{false: n, true: n + 256} {
				got, err := StakingRecipient(in, withdraw)
				w := common.GetDelegatedAccountAddress(int16(want))
				if err != nil || !bytes.Equal(got.GetBytes(), w.GetBytes()) {
					t.Fatalf("StakingRecipient(%q, %v) = %x, %v; want account %d", in, withdraw, got.GetBytes(), err, want)
				}
			}
		}
	}
}

func TestStakingRecipientRefusesOtherAccounts(t *testing.T) {
	in := []string{"", "x", "7.0", "-7", "0", "256", "263", "511", "65543", "99999999999999999999",
		"0x" + fmt.Sprintf("%040x", 0xabcdef)}
	for _, n := range []int16{0, 256, 263, 511, 512} { // reward and DEX accounts
		a := common.GetDelegatedAccountAddress(n)
		in = append(in, a.Text(), fmt.Sprintf("0x%x", a.GetBytes()))
	}
	for _, s := range in {
		for _, withdraw := range []bool{false, true} {
			if a, err := StakingRecipient(s, withdraw); err == nil {
				t.Errorf("StakingRecipient(%q, %v) = %x, want a refusal", s, withdraw, a.GetBytes())
			}
		}
	}
}
