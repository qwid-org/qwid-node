package account

import (
	"encoding/binary"
	"testing"
)

func TestDexViewRoundTrip(t *testing.T) {
	v := DexView{50, 40, 30, 20, 10, 9, 8}
	b := EncodeDexView(v)
	if len(b) != 56 {
		t.Fatalf("length %d", len(b))
	}
	for i, want := range []uint64{50, 40, 30, 20, 10, 9, 8} {
		if got := binary.LittleEndian.Uint64(b[i*8:]); got != want {
			t.Fatalf("field %d = %d, want %d", i, got, want)
		}
	}
	if got, err := DecodeDexView(b); err != nil || got != v {
		t.Fatalf("decode = %+v, %v", got, err)
	}
	for _, bad := range [][]byte{b[:55], append(append([]byte{}, b...), 0), EncodeDexView(DexView{ProviderShares: 1})} {
		if _, err := DecodeDexView(bad); err == nil {
			t.Fatal("accepted invalid view")
		}
	}
}
