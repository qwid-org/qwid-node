package common

import (
	"bytes"
	"testing"
)

// Reading the tag before the node (or a wallet) set it is an error: no zero
// tag, no default.
func TestChainTagUnsetIsError(t *testing.T) {
	ClearChainTagForTest(t)
	if _, err := ChainTag(); err == nil {
		t.Fatal("ChainTag answered while unset")
	}
	if _, err := SigningMessage(KindTx, make([]byte, 32)); err == nil {
		t.Fatal("SigningMessage answered while the tag is unset")
	}
}

func TestSetChainTagOnceAndRefusesAnother(t *testing.T) {
	ClearChainTagForTest(t)
	a := [32]byte{1}
	if err := SetChainTag([32]byte{}); err == nil {
		t.Fatal("the zero tag was accepted")
	}
	if err := SetChainTag(a); err != nil {
		t.Fatal(err)
	}
	if err := SetChainTag(a); err != nil {
		t.Fatalf("setting the same tag again: %v", err)
	}
	if err := SetChainTag([32]byte{2}); err == nil {
		t.Fatal("a second, different tag replaced the first")
	}
	if got, err := ChainTag(); err != nil || got != a {
		t.Fatalf("ChainTag = %x, %v; want %x", got, err, a)
	}
}

func TestSetChainTagForTestRestoresUnset(t *testing.T) {
	ClearChainTagForTest(t)
	t.Run("inner", func(t *testing.T) {
		SetChainTagForTest(t, [32]byte{7})
		if got, err := ChainTag(); err != nil || got != ([32]byte{7}) {
			t.Fatalf("ChainTag = %x, %v", got, err)
		}
		SetChainTagForTest(t, [32]byte{8})
		if got, _ := ChainTag(); got != ([32]byte{8}) {
			t.Fatalf("SetChainTagForTest did not replace: %x", got)
		}
	})
	if _, err := ChainTag(); err == nil {
		t.Fatal("the tag set by a finished test is still in force")
	}
}

func TestSigningMessageDiffersByKindAndTag(t *testing.T) {
	hash := bytes.Repeat([]byte{0xab}, 32)
	SetChainTagForTest(t, [32]byte{1})
	tx, err := SigningMessage(KindTx, hash)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := SigningMessage(KindTx, hash)
	if !bytes.Equal(tx, again) {
		t.Fatal("equal inputs gave different messages")
	}
	if len(tx) != 32 {
		t.Fatalf("message is %d bytes, want 32", len(tx))
	}
	seen := map[string]string{string(tx): KindTx}
	for _, kind := range []string{KindNonce, KindHeader, KindRPC} {
		m, err := SigningMessage(kind, hash)
		if err != nil {
			t.Fatal(err)
		}
		if prev, dup := seen[string(m)]; dup {
			t.Fatalf("kinds %s and %s give the same message", prev, kind)
		}
		seen[string(m)] = kind
	}
	if bytes.Equal(tx, hash) {
		t.Fatal("the message is the bare hash")
	}

	// H( LB(kind) || tag || hash ), spelled out.
	tag := [32]byte{1}
	want, _ := CalcHashToByte(append(append(BytesToLenAndBytes([]byte(KindTx)), tag[:]...), hash...))
	if !bytes.Equal(tx, want) {
		t.Fatalf("message %x, want %x", tx, want)
	}

	SetChainTagForTest(t, [32]byte{2})
	other, _ := SigningMessage(KindTx, hash)
	if bytes.Equal(tx, other) {
		t.Fatal("different tags give the same message")
	}
}

func TestKindsVerbatim(t *testing.T) {
	for got, want := range map[string]string{
		KindTx: "QWID-tx-v1", KindNonce: "QWID-nonce-v1", KindHeader: "QWID-header-v1", KindRPC: "QWID-rpc-v1",
	} {
		if got != want {
			t.Errorf("kind %q, want %q", got, want)
		}
	}
	if MaxOraclesHeightDistance != 64 {
		t.Errorf("MaxOraclesHeightDistance = %d, want 64", MaxOraclesHeightDistance)
	}
}
