package common

import (
	"errors"
	"testing"
)

// TestStorageErrorTextAndUnwrap: the store's fault type lives in common
// (design D15) so account can raise what blocks already recovers.
func TestStorageErrorTextAndUnwrap(t *testing.T) {
	inner := errors.New("disk gone")
	var err error = StorageError{Err: inner}
	if err.Error() != "state storage: disk gone" {
		t.Fatalf("text %q", err.Error())
	}
	if !errors.Is(err, inner) {
		t.Fatal("StorageError does not unwrap to its cause")
	}
}
