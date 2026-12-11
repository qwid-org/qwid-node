package serverrpc

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/database"
)

// credState binds the state to a fresh RocksDB database, so a read fault can
// be injected, and binds the test's memory state again at the end.
func credState(t *testing.T) {
	t.Helper()
	pdb, err := (&database.BlockchainDB{}).InitPermanent(filepath.Join(t.TempDir(), "blockchain"))
	if err != nil {
		t.Skipf("RocksDB unavailable: %v", err)
	}
	saved := database.MainDB
	database.MainDB = pdb
	t.Cleanup(func() {
		database.MainDB = saved
		pdb.Close()
		blocks.InitStateDB()
	})
	blocks.InitStateDB()
	persistState(t, 0)
}

func persistState(t *testing.T, h int64) {
	t.Helper()
	blocks.StateMutex.Lock()
	defer blocks.StateMutex.Unlock()
	if err := blocks.State.Persist(h, nil, nil); err != nil {
		t.Fatal(err)
	}
}

// TestCRED (R3-WEB-02): an unsigned RPC answering a held transfer's escrow
// record as of the last persist point - 34 bytes, S, S's time, I, I's time,
// once credited; "CR" alone without a record, with only the inclusion, or
// with a credit not yet persisted; a "CRED:" text, longer than a record
// reply, for a malformed request or a read it could not make - never "not
// credited" and never a credit.
func TestCRED(t *testing.T) {
	defer account.TakeWriterForTest()()
	credState(t)
	credited, pending, later, absent := [32]byte{0xc1}, [32]byte{0xc2}, [32]byte{0xc3}, [32]byte{0xc4}
	account.SetEscrowCredit(credited, account.EscrowCredit{Included: 1040, IncludedTime: 1_700_000_100, Settled: 1760, SettledTime: 1_700_007_300})
	account.SetEscrowCredit(pending, account.EscrowCredit{Included: 1041, IncludedTime: 1_700_000_110})
	persistState(t, 1)
	account.SetEscrowCredit(later, account.EscrowCredit{Included: 1042, IncludedTime: 1_700_000_120, Settled: 1762, SettledTime: 1_700_007_320})

	want := []byte("CR")
	for _, v := range []int64{1760, 1_700_007_300, 1040, 1_700_000_100} {
		want = append(want, common.GetByteInt64(v)...)
	}
	if got := rpcUnsigned(t, "CRED", credited[:]); !bytes.Equal(got, want) || len(got) != 34 {
		t.Fatalf("credited: %x, want %x", got, want)
	}
	for name, h := range map[string][32]byte{"inclusion only": pending, "credit not persisted": later, "no record": absent} {
		if got := rpcUnsigned(t, "CRED", h[:]); string(got) != "CR" {
			t.Errorf("%s: %q", name, got)
		}
	}

	junk := [32]byte{0xc5}
	if err := database.MainDB.Put(append(append(common.NativeValueDBPrefix[:], account.TypeEscrowCredit), junk[:]...), []byte{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	texts := map[string][]byte{
		"short":       rpcUnsigned(t, "CRED", credited[:31]),
		"long":        rpcUnsigned(t, "CRED", append(append([]byte{}, credited[:]...), 0)),
		"empty":       rpcUnsigned(t, "CRED", nil),
		"undecodable": rpcUnsigned(t, "CRED", junk[:]),
	}
	key := append(append(common.NativeValueDBPrefix[:], account.TypeEscrowCredit), credited[:]...)
	stop := database.FailReadsWhereForTest(func(k []byte) bool { return bytes.Equal(k, key) })
	texts["read fault"] = rpcUnsigned(t, "CRED", credited[:])
	stop()
	want2 := map[string]string{"short": "CRED: needs", "long": "CRED: needs", "empty": "CRED: needs",
		"undecodable": "CRED: cannot read", "read fault": "CRED: cannot read"}
	for name, got := range texts {
		if !strings.HasPrefix(string(got), want2[name]) || len(got) <= 34 {
			t.Errorf("%s: %q", name, got)
		}
	}
	if got := rpcUnsigned(t, "CRED", credited[:]); !bytes.Equal(got, want) {
		t.Fatalf("after the fault: %x", got)
	}
}

type panicOnEscrowCredit struct{ stateDB.Backend }

func (p panicOnEscrowCredit) GetOptional(key []byte) ([]byte, bool, error) {
	if len(key) >= 3 && key[0] == 'N' && key[1] == 'V' && key[2] == account.TypeEscrowCredit {
		panic("injected backend panic")
	}
	return p.Backend.GetOptional(key)
}

// A panic in the handler is answered by safeDispatch's generic text (adopted
// from the independent review of R3-WEB-02, finding 1): 22 bytes, neither
// "CR" nor a 34-byte record, so a non-answer as the handler documents.
func TestRevAttestedNodeCREDPanicReply(t *testing.T) {
	credState(t)
	restore := blocks.WrapStateBackendForTest(func(b stateDB.Backend) stateDB.Backend { return panicOnEscrowCredit{b} })
	t.Cleanup(restore)
	blocks.InitStateDB()
	got := rpcUnsigned(t, "CRED", make([]byte, 32))
	if string(got) != "internal error in CRED" {
		t.Fatalf("reply %q", got)
	}
	t.Logf("panic reply %q, %d bytes", got, len(got))
}
