package serverrpc

import (
	"encoding/hex"
	"encoding/json"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// RBND lets a wallet see whether its recovery bind is on chain and from which
// height, so it can tell the owner when the reveal becomes possible.
func TestRBNDReportsABind(t *testing.T) {
	defer account.TakeWriterForTest()()

	logger.InitLogger()
	defer logger.CloseLogger()
	initTestAccountsRPC()
	key := [32]byte{7}
	account.AddRecoveryBind(key, account.RecoveryBind{Identity: rpcAddress(1).ByteValue, Height: 120})
	t.Cleanup(func() {
		defer account.TakeWriterForTest()()
		account.DeleteRecoveryBind(key)
	})

	var reply []byte
	handleRBND(key[:], &reply)
	var got struct {
		Exists  bool  `json:"exists"`
		Height  int64 `json:"height"`
		ReadyAt int64 `json:"readyAt"`
	}
	if err := json.Unmarshal(reply, &got); err != nil {
		t.Fatalf("%v: %s", err, reply)
	}
	if !got.Exists || got.Height != 120 || got.ReadyAt != 120+common.RecoveryBindDelayBlocks {
		t.Fatalf("got %+v", got)
	}
	handleRBND(make([]byte, 32), &reply)
	if err := json.Unmarshal(reply, &got); err != nil || got.Exists {
		t.Fatalf("an absent bind was reported: %s", reply)
	}
}

// KEYS-12: RBND tells a wallet the identity's commitment in force and its bind
// epoch - for the bind's identity, or the identity named after the key when
// no bind is stored - so the wallet can decide whether a bind can still count.
func TestRBNDReportsTheBindEpoch(t *testing.T) {
	common.SetConsensusRulesForTest(t, common.ConsensusRulesV2) // KEYS-12 is a v2 rule
	defer account.TakeWriterForTest()()

	logger.InitLogger()
	defer logger.CloseLogger()
	initTestAccountsRPC()
	saved := common.GetHeight()
	common.SetHeight(1000)
	t.Cleanup(func() { common.SetHeight(saved) })
	id := rpcAddress(2)
	c, pending := [20]byte{0xC0}, [20]byte{0xC1}
	account.SetAccountForTest(account.Account{Address: id.ByteValue, Balance: 1, RecoveryCommit: c,
		RecoveryPendingCommit: pending, RecoveryPendingHeight: 900, RecoveryEpochCommit: c, RecoveryEpochHeight: 950})
	inside, outside := [32]byte{8}, [32]byte{9}
	account.AddRecoveryBind(inside, account.RecoveryBind{Identity: id.ByteValue, Height: 950 + common.RecoveryBindWindowBlocks - 1})
	account.AddRecoveryBind(outside, account.RecoveryBind{Identity: id.ByteValue, Height: 950 + common.RecoveryBindWindowBlocks})
	t.Cleanup(func() {
		defer account.TakeWriterForTest()()
		account.DeleteRecoveryBind(inside)
		account.DeleteRecoveryBind(outside)
	})
	type rbnd struct {
		Exists                                        bool
		Identity, Commit, EpochCommit                 string
		PendingAt, EpochStart, WindowEnd, NextEpochAt int64
		InWindow                                      bool
	}
	ask := func(line []byte) rbnd {
		t.Helper()
		var reply []byte
		handleRBND(line, &reply)
		var got rbnd
		if err := json.Unmarshal(reply, &got); err != nil {
			t.Fatalf("%v: %s", err, reply)
		}
		return got
	}
	want := rbnd{Identity: hex.EncodeToString(id.GetBytes()), Commit: hex.EncodeToString(c[:]), EpochCommit: hex.EncodeToString(c[:]),
		PendingAt: 900 + common.RecoveryCommitMaturityBlocks, EpochStart: 950, WindowEnd: 950 + common.RecoveryBindWindowBlocks,
		NextEpochAt: 950 + common.RecoveryBindWindowBlocks + common.RecoveryBindExpiryBlocks}
	in := want
	in.Exists, in.InWindow = true, true
	if got := ask(inside[:]); got != in {
		t.Fatalf("bind in the window: %+v, want %+v", got, in)
	}
	out := want
	out.Exists = true
	if got := ask(outside[:]); got != out {
		t.Fatalf("bind outside the window: %+v, want %+v", got, out)
	}
	if got := ask(append(make([]byte, 32), id.GetBytes()...)); got != want {
		t.Fatalf("no bind, identity named: %+v, want %+v", got, want)
	}
	if got := ask(make([]byte, 32)); got != (rbnd{}) {
		t.Fatalf("no bind, no identity: %+v", got)
	}
}

// On a legacy chain RBND answers what it answered before KEYS-12, byte for
// byte: the four fields of the bind, nothing about epochs.
func TestRBNDLegacyAnswerUnchanged(t *testing.T) {
	common.SetConsensusRulesForTest(t, "")
	defer account.TakeWriterForTest()()

	logger.InitLogger()
	defer logger.CloseLogger()
	initTestAccountsRPC()
	key := [32]byte{9}
	account.AddRecoveryBind(key, account.RecoveryBind{Identity: rpcAddress(1).ByteValue, Height: 120})
	t.Cleanup(func() {
		defer account.TakeWriterForTest()()
		account.DeleteRecoveryBind(key)
	})
	var reply []byte
	id := rpcAddress(1)
	handleRBND(append(key[:], id.GetBytes()...), &reply)
	want, _ := json.Marshal(struct {
		Exists    bool  `json:"exists"`
		Height    int64 `json:"height,omitempty"`
		ReadyAt   int64 `json:"readyAt,omitempty"`
		ExpiresAt int64 `json:"expiresAt,omitempty"`
	}{true, 120, 120 + common.RecoveryBindDelayBlocks, 120 + common.RecoveryBindExpiryBlocks})
	if string(reply) != string(want) {
		t.Fatalf("legacy RBND answered %s, want %s", reply, want)
	}
}
