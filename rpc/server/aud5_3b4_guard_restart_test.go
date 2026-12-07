package serverrpc

import (
	"errors"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
)

// setRPCStartForTest records sec as the RPC listener's start and restores
// "not recorded" (0) when the test ends.
func setRPCStartForTest(t testing.TB, sec int64) {
	t.Helper()
	markRPCStart(sec)
	t.Cleanup(func() { rpcStartSec.Store(0) })
}

// guardAt returns a fresh guard carrying the request time sec.
func guardAt(sec int64) []byte {
	g := common.NewRPCGuard()
	copy(g[:8], common.GetByteInt64(sec))
	return g
}

func guardSeen(g []byte) bool {
	var k [common.RPCGuardLength]byte
	copy(k[:], g)
	rpcGuardMu.Lock()
	defer rpcGuardMu.Unlock()
	_, ok := rpcGuardSeen[k]
	return ok
}

// GENESIS-06 remainder (stage 3B, design section 4): the replay cache is
// memory-only, so a request captured before a restart must not be accepted
// after it. A guard whose time is at or before the second the RPC listener
// started is refused, and nothing is stored for it.
func TestGuardSignedBeforeStartRefused(t *testing.T) {
	now := time.Now().Unix()
	setRPCStartForTest(t, now)

	before := guardAt(now - 5)
	if err := acceptRPCGuard(before, now); !errors.Is(err, errRPCSignedBeforeStart) {
		t.Fatalf("a guard signed 5 s before the start: got %v, want errRPCSignedBeforeStart", err)
	}
	same := guardAt(now)
	if err := acceptRPCGuard(same, now); !errors.Is(err, errRPCSignedBeforeStart) {
		t.Fatalf("a guard signed in the start second: got %v, want errRPCSignedBeforeStart", err)
	}
	if guardSeen(before) || guardSeen(same) {
		t.Fatal("a refused guard was stored in the replay cache")
	}

	after := guardAt(now + 1)
	if err := acceptRPCGuard(after, now+1); err != nil {
		t.Fatalf("a guard signed after the start was refused: %v", err)
	}
	if !guardSeen(after) {
		t.Fatal("an accepted guard was not stored in the replay cache")
	}
	// The replay cache still works after the start rule.
	if err := acceptRPCGuard(after, now+1); err == nil || errors.Is(err, errRPCSignedBeforeStart) {
		t.Fatalf("a replayed guard: got %v, want the replay refusal", err)
	}
}

// With no start recorded (tests, tools that do not run ListenRPC) the rule
// is off: a fresh guard is accepted as before.
func TestGuardWithoutRecordedStartUnaffected(t *testing.T) {
	rpcStartSec.Store(0)
	g := common.NewRPCGuard()
	if err := acceptRPCGuard(g, common.RPCGuardTime(g)); err != nil {
		t.Fatalf("a fresh guard with no recorded start was refused: %v", err)
	}
}
