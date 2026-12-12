package blocks

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
)

// R2-NETWORK-02 (b): state mismatch dumps are bounded - each holds at most
// maxMismatchDumpBytes of state and still ends with the roots, and the
// directory keeps only the newest keptMismatchDumps of them.
func TestMismatchDumpsBoundedInSizeAndCount(t *testing.T) {
	ResetMismatchDumpsForTest(t)
	_ = evmTestSender(t)
	defer account.TakeWriterForTest()()
	indexTestBlock(t, 10)
	if err := PersistState(10); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("QWID_STATE_DUMP_DIR", "")
	savedMax := maxMismatchDumpBytes
	maxMismatchDumpBytes = 4096
	t.Cleanup(func() { maxMismatchDumpBytes = savedMax })
	for i := 0; i < 2000; i++ {
		var a [common.AddressLength]byte
		a[0], a[1], a[2], a[19] = 0x56, byte(i>>8), byte(i), 0x01
		account.SetBalance(a, int64(1000+i))
	}
	dir := filepath.Join(home, ".qwid", "logs")
	for h := int64(11); h <= 18; h++ {
		ElapseMismatchIntervalForTest()
		bad := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: h}}}
		if err := VerifyStateRoot(bad); err == nil {
			t.Fatal("a wrong state root passed")
		}
	}
	m, err := filepath.Glob(filepath.Join(dir, "state-*-mismatch.txt"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range m {
		names = append(names, filepath.Base(p))
	}
	sort.Strings(names)
	want := []string{"state-15-mismatch.txt", "state-16-mismatch.txt", "state-17-mismatch.txt", "state-18-mismatch.txt"}
	if strings.Join(names, " ") != strings.Join(want, " ") {
		t.Fatalf("mismatch dumps kept after 8 mismatches: %v, want %v", names, want)
	}
	b, err := os.ReadFile(filepath.Join(dir, "state-18-mismatch.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if len(b) > 4096+512 {
		t.Fatalf("mismatch dump of 2000 changed accounts holds %d bytes, bound 4096", len(b))
	}
	if !strings.Contains(string(b), "state dump cut at 4096 bytes") || !strings.Contains(string(b), "\nroot ") {
		t.Fatalf("a cut dump does not say so or lost its roots:\n%s", b[len(b)-200:])
	}
}
