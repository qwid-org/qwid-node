package blocks

import (
	"fmt"
	"github.com/qwid-org/qwid-node/account"
	"github.com/stretchr/testify/require"
	"os"
	"path/filepath"
	"testing"
)

func TestStateDumpListsChangedNativeRecords(t *testing.T) {
	defer account.TakeWriterForTest()()
	switchDB(t)
	a, b := [20]byte{1}, [20]byte{2}
	account.SetBalance(a, 7)
	indexTestBlock(t, 0)
	require.NoError(t, PersistState(0))
	account.SetBalance(a, 0)
	account.SetBalance(b, 9)
	dir := t.TempDir()
	t.Setenv("QWID_STATE_DUMP_DIR", dir)
	dumpStateIfAsked(1, false)
	data, err := os.ReadFile(filepath.Join(dir, "state-1.txt"))
	require.NoError(t, err)
	require.Contains(t, string(data), "nativeRoot ")
	require.Contains(t, string(data), "totals balances=9 staked=0 rewards=0")
	require.Contains(t, string(data), fmt.Sprintf("01 %x deleted\n01 %x = %x\n", a, b, account.EncodeAccount(account.Account{Address: b, Balance: 9})))
}
