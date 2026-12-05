package handlers

import (
	"os"
	"path/filepath"
)

// atomicBeforeRename is a test seam: it runs after the temp file is written and
// synced, just before the rename. An error simulates a crash or failure in the
// middle of a save.
var atomicBeforeRename func() error

// writeFileAtomic writes data to path through a same-directory temp file that is
// synced and renamed over the destination, then syncs the directory. A failure
// or crash at any point leaves the previous file intact (audit 2026-12-04 M4:
// os.WriteFile truncates in place, and a partial users.json stops the website at
// startup). Same pattern as wallet.atomicWriteFile.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	renamed := false
	defer func() {
		if !renamed {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if atomicBeforeRename != nil {
		if err := atomicBeforeRename(); err != nil {
			return err
		}
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	renamed = true
	if d, derr := os.Open(dir); derr == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}
