package wallet

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// The one-time notice about a moved address shows the new address as a
// person will use it (qwd2…) and as hex, for both kinds of move.
func TestAddressMigrationNoticeShowsBothForms(t *testing.T) {
	var o, n common.Address
	for i := range o.ByteValue {
		o.ByteValue[i], n.ByteValue[i] = byte(0x10+i), byte(0x80+i)
	}
	for _, keyRule := range []bool{true, false} {
		m := &AddressMigration{Old: o, New: n, Backup: "/tmp/wallet0.json.pre", KeyRule: keyRule}
		got := m.Notice()
		for _, want := range []string{n.Text(), n.GetHex(), o.Text(), o.GetHex()} {
			if !strings.Contains(got, want) {
				t.Errorf("keyRule=%v: the notice lacks %s:\n%s", keyRule, want, got)
			}
		}
	}
}
