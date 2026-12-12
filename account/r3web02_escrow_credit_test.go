package account

import (
	"encoding/binary"
	"testing"
)

// R3-WEB-02: record 0x41 is canonical - the encoder's bytes and nothing else.
func TestEscrowCreditCodec(t *testing.T) {
	for _, c := range []EscrowCredit{
		{Included: 100, IncludedTime: 1000},
		{Included: 100, IncludedTime: 1000, Settled: 820, SettledTime: 8200},
	} {
		b := EncodeEscrowCredit(c)
		if len(b) != 32 {
			t.Fatalf("%+v: %d bytes", c, len(b))
		}
		got, err := DecodeEscrowCredit(b)
		if err != nil || got != c {
			t.Fatalf("%+v: decoded %+v, %v", c, got, err)
		}
	}
	raw := func(v ...int64) []byte {
		b := []byte{}
		for _, x := range v {
			b = binary.LittleEndian.AppendUint64(b, uint64(x))
		}
		return b
	}
	for name, b := range map[string][]byte{
		"default":                      raw(0, 0, 0, 0),
		"negative":                     raw(-1, 1000, 0, 0),
		"settlement time, no height":   raw(100, 1000, 0, 5),
		"settled at its inclusion":     raw(100, 1000, 100, 1000),
		"settled before its inclusion": raw(100, 1000, 99, 1000),
		"short":                        raw(100, 1000, 120)[:24],
		"long":                         append(raw(100, 1000, 120, 1200), 0),
	} {
		if _, err := DecodeEscrowCredit(b); err == nil {
			t.Errorf("%s: decoded", name)
		}
	}
	defer func() {
		if recover() == nil {
			t.Fatal("encoded a credit settled before its inclusion")
		}
	}()
	EncodeEscrowCredit(EscrowCredit{Included: 100, IncludedTime: 1000, Settled: 99})
}
