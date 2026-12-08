package nonceServices

import (
	"testing"
	"time"
)

// Final wave D3 (Task 13 F5): an attester logs that it sent an attestation,
// at most once a minute; a validator's nonce is no attestation.
func TestAttestationSentLoggedOnceAMinute(t *testing.T) {
	lastAttestationSentLog.Store(0)
	t.Cleanup(func() { lastAttestationSentLog.Store(0) })
	now := time.Unix(1_800_000_000, 0)
	if noteAttestationSent(roleValidator, 10, 3, now) {
		t.Fatal("a validator's nonce was logged as an attestation")
	}
	if !noteAttestationSent(roleAttester, 10, 3, now) {
		t.Fatal("the first attestation sent was not logged")
	}
	if noteAttestationSent(roleAttester, 11, 3, now.Add(59*time.Second)) {
		t.Fatal("a second line within the minute")
	}
	if !noteAttestationSent(roleAttester, 12, 3, now.Add(61*time.Second)) {
		t.Fatal("no line after the minute")
	}
}
