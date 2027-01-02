package stateDB

import (
	"bytes"
	"testing"
)

// Reading a contract's code allocates nothing, and a reader that appends to it
// does not reach the stored bytes.
func TestCodeReadDoesNotCopy(t *testing.T) {
	s, err := OpenStore(NewMemBackend())
	if err != nil {
		t.Fatal(err)
	}
	a := [20]byte{1}
	code := bytes.Repeat([]byte{0x5b}, 24576)
	if err := s.SetCode(a, code); err != nil {
		t.Fatal(err)
	}
	c, err := s.Code(a)
	if err != nil {
		t.Fatal(err)
	}
	if n := testing.AllocsPerRun(100, func() { _, _ = s.Code(a) }); n != 0 {
		t.Fatalf("%v allocations a read, want none", n)
	}
	_ = append(c, 0xff)
	if again, _ := s.Code(a); !bytes.Equal(again, code) || cap(again) != len(again) {
		t.Fatal("a reader reaches past the stored code")
	}
}
