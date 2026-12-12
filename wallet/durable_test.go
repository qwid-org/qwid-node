package wallet

import (
	"errors"
	"testing"
)

// A wallet file renamed into place whose directory does not sync: every
// writer but ChangePasswordInPlace returns what it returned before (nil, with
// a WARNING); ChangePasswordInPlace returns ErrNotDurable, the file in place
// under the new password.
func TestDirectorySyncFailureReachesOnlyThePasswordChange(t *testing.T) {
	w := newSeedTestWallet(t, 212)
	if err := w.GenerateIdentityAccounts(); err != nil {
		t.Fatal(err)
	}
	if err := w.StoreJSON(); err != nil {
		t.Fatal(err)
	}
	saved := syncDir
	t.Cleanup(func() { syncDir = saved })
	syncDir = func(string) error { return errors.New("injected directory sync failure") }

	if err := w.StoreJSON(); err != nil {
		t.Fatalf("StoreJSON with a directory that does not sync: %v", err)
	}
	if _, err := w.StoreJSONReplacing("pre-test"); err != nil {
		t.Fatalf("StoreJSONReplacing with a directory that does not sync: %v", err)
	}
	if err := w.ChangePasswordInPlace("test-password-123", "new-password-456"); !errors.Is(err, ErrNotDurable) {
		t.Fatalf("ChangePasswordInPlace with a directory that does not sync: %v", err)
	}
	if _, err := LoadJSONFromDir(w.HomePath, 212, "new-password-456", w.SigName, w.SigName2); err != nil {
		t.Fatalf("the file is not in place under the new password: %v", err)
	}
	syncDir = saved
	if err := w.ChangePasswordInPlace("new-password-456", "third-password-789"); err != nil {
		t.Fatalf("ChangePasswordInPlace with a directory that syncs: %v", err)
	}
}
