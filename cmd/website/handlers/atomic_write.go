package handlers

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/qwid-org/qwid-node/internal/journal"
	"github.com/qwid-org/qwid-node/logger"
)

// atomicBeforeRename is a test seam: it runs after the temp file is written and
// synced, just before the rename, and before the fsync of a users.json journal
// record. An error simulates a crash or failure in the middle of a save.
var atomicBeforeRename func() error

// errNotDurable: the new file replaced the old one, or the journal that
// holds the record was created, but the directory holding it could not be
// synced - the content is visible, and a power cut may still lose it.
var errNotDurable = journal.ErrNotDurable

// written counts a save that is visible but not yet durable as done, with a
// WARNING (RF-9). Only a caller that acts on the record it saves - a voucher,
// a welcome payment, an account opening - reads errNotDurable itself: it keeps
// the record, which is visible, and withholds the act.
func written(err error) error {
	if errors.Is(err, errNotDurable) {
		logger.GetLogger().Println("WARNING:", err, "- kept; a power cut before the next save may lose it")
		return nil
	}
	return err
}

// syncDir makes a rename in dir durable; a variable so a test can fail it.
var syncDir = func(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// writeFileAtomic writes data to path through a same-directory temp file that is
// synced and renamed over the destination, then syncs the directory. A failure
// or crash before the rename leaves the previous file intact; a failed
// directory sync after it is errNotDurable (the new file is in place) (audit 2026-12-04 M4:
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
	if err := syncDir(dir); err != nil {
		return fmt.Errorf("%w: %s: %v", errNotDurable, path, err)
	}
	return nil
}
