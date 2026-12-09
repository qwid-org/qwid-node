package blocks

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/qwid-org/qwid-node/database"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

func init() { coldBenchStore = reopenColdBenchStore }

// Evict only the isolated benchmark database's pages.
func reopenColdBenchStore(t *testing.T, dir string) {
	t.Helper()
	db := database.MainDB
	db.Close()
	path := filepath.Join(dir, "blockchain")
	require.NoError(t, filepath.WalkDir(path, func(p string, d os.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		if err = f.Sync(); err != nil {
			return err
		}
		return unix.Fadvise(int(f.Fd()), 0, 0, unix.FADV_DONTNEED)
	}))
	_, err := db.InitPermanent(path)
	require.NoError(t, err)
	InitStateDB()
}
