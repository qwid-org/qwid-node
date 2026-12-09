package wallet

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

func TestFileRecoveryMigrationAndBackups(t *testing.T) {
	const password = "old-file-password"
	w := EmptyWallet(221, common.SigName(), common.SigName2())
	w.SetPassword(password)
	if err := w.GenerateIdentityAccounts(); err != nil {
		t.Fatal(err)
	}
	if err := w.StoreJSON(); err != nil {
		t.Fatal(err)
	}
	path := walletFileOf(&w)
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	backup := filepath.Join(dir, filepath.Base(path))
	if err := MigrateFileRecovery(path, backup, "wrong"); err == nil {
		t.Fatal("wrong password accepted")
	}
	if _, err := os.Stat(backup); !os.IsNotExist(err) {
		t.Fatal("unexpected backup", err)
	}
	if err := MigrateFileRecovery(path, path, password); err == nil {
		t.Fatal("source accepted as backup")
	}
	unchanged, _ := os.ReadFile(path)
	if !bytes.Equal(unchanged, original) {
		t.Fatal("failed migration rewrote source")
	}
	if err := MigrateFileRecovery(path, backup, password); err != nil {
		t.Fatal(err)
	}
	stored, _ := os.ReadFile(path)
	saved, _ := os.ReadFile(backup)
	if !bytes.Equal(stored, saved) || bytes.Equal(original, stored) {
		t.Fatal("backup differs from migrated file")
	}
	if err := MigrateFileRecovery(path, filepath.Join(dir, "second"), password); err == nil {
		t.Fatal("replaced existing root")
	}
	active, err := LoadJSON(w.WalletNumber, password, w.SigName, w.SigName2)
	if err != nil {
		t.Fatal(err)
	}
	defer active.Wipe()
	restored, err := LoadJSONFromDir(dir, w.WalletNumber, password, w.SigName, w.SigName2)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Wipe()
	expect, err := active.RecoveryCommitmentAddress(0)
	if err != nil {
		t.Fatal(err)
	}
	if active.HasSeed() || active.MainAddress != w.MainAddress {
		t.Fatal("migration changed phrase or identity")
	}
	check := func(w *Wallet) {
		t.Helper()
		_, _, c, err := w.OpeningData(false, true)
		if err != nil || c == nil || *c != expect {
			t.Fatalf("opening commitment %v, %v", c, err)
		}
		next, err := w.RecoveryCommitmentAddress(1)
		if err != nil || next == expect {
			t.Fatal("recovery rotation", err)
		}
	}
	check(restored)
	if err := active.ChangePassword(password, "new-file-password"); err != nil {
		t.Fatal(err)
	}
	if err := restored.ChangePasswordInPlace(password, "backup-password"); err != nil {
		t.Fatal(err)
	}
	check(active)
	check(restored)
	withSchemeChangeTarget(t)
	if err := active.AddNewEncryptionToActiveWallet(schemeChangeTarget, true); err != nil {
		t.Fatal(err)
	}
	after, err := LoadJSONFromDir(dir, w.WalletNumber, "backup-password", schemeChangeTarget, w.SigName2)
	if err != nil {
		t.Fatal(err)
	}
	defer after.Wipe()
	if active.Account1.Address != after.Account1.Address || active.MainAddress != after.MainAddress {
		t.Fatal("restored file derived another key after scheme replacement")
	}
	got, err := after.RecoveryCommitmentAddress(0)
	if err != nil || got != expect {
		t.Fatal("scheme replacement lost recovery root", err)
	}
	common.SetChainTagForTest(t, deriveTagB)
	other, err := active.RecoveryCommitmentAddress(0)
	if err != nil || other == expect {
		t.Fatal("commitment is not network bound", err)
	}
}
