package common

import (
	"bytes"
	"testing"
)

// abiString is the ABI encoding of a string return value: an offset word,
// a length word and the text padded to a whole word, then extra trailing
// bytes.
func abiString(offset uint64, length uint64, text []byte, trailing int) []byte {
	out := make([]byte, 64)
	for i := 0; i < 8; i++ {
		out[31-i] = byte(offset >> (8 * i))
		out[63-i] = byte(length >> (8 * i))
	}
	out = append(out, text...)
	if pad := len(text) % 32; pad != 0 {
		out = append(out, make([]byte, 32-pad)...)
	}
	return append(out, make([]byte, trailing)...)
}

func textOf(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte('a' + i%26)
	}
	return b
}

// The ABI string rule (stage 2D, EVM-06): offset word 0x20 in full, a length
// 1..MaxTokenTextBytes in the low 8 bytes of the second word, the text
// present; the text is ret[64:64+L], byte-exact.
func TestTokenTextFromABI(t *testing.T) {
	invalidUTF8 := []byte{0xff, 0xfe, 'x'}
	cases := []struct {
		name string
		ret  []byte
		ok   bool
		text []byte
	}{
		{"L=1", abiString(0x20, 1, textOf(1), 0), true, textOf(1)},
		{"L=32", abiString(0x20, 32, textOf(32), 0), true, textOf(32)},
		{"L=64", abiString(0x20, 64, textOf(64), 0), true, textOf(64)},
		{"invalid UTF-8 kept", abiString(0x20, 3, invalidUTF8, 0), true, invalidUTF8},
		{"L=64 with 100 trailing bytes", abiString(0x20, 64, textOf(64), 100), true, textOf(64)},
		{"offset 0x21", abiString(0x21, 3, textOf(3), 0), false, nil},
		{"offset 0x20 with a non-zero byte in the first 31", func() []byte {
			b := abiString(0x20, 3, textOf(3), 0)
			b[5] = 1
			return b
		}(), false, nil},
		{"a set bit in the length word's top 24 bytes", func() []byte {
			b := abiString(0x20, 3, textOf(3), 0)
			b[32+23] = 0x80
			return b
		}(), false, nil},
		{"L=0", abiString(0x20, 0, nil, 32), false, nil},
		{"L=65", abiString(0x20, 65, textOf(65), 0), false, nil},
		{"one byte short", abiString(0x20, 5, textOf(5), 0)[:64+5-1], false, nil},
		{"63 bytes", abiString(0x20, 1, textOf(1), 0)[:63], false, nil},
		{"nil", nil, false, nil},
		{"huge length", abiString(0x20, 1<<63, textOf(1), 0), false, nil},
	}
	for _, c := range cases {
		text, ok := TokenTextFromABI(c.ret)
		if ok != c.ok {
			t.Errorf("%s: ok = %v, want %v", c.name, ok, c.ok)
			continue
		}
		if ok && !bytes.Equal(text, c.text) {
			t.Errorf("%s: text = %x, want %x", c.name, text, c.text)
		}
		if !ok && text != nil {
			t.Errorf("%s: a refused return gave text %x", c.name, text)
		}
	}
}

// The text is a copy: the caller may keep it after the return data is reused.
func TestTokenTextFromABICopies(t *testing.T) {
	ret := abiString(0x20, 3, []byte("abc"), 0)
	text, ok := TokenTextFromABI(ret)
	if !ok {
		t.Fatal("refused")
	}
	ret[64] = 'z'
	if string(text) != "abc" {
		t.Fatalf("text aliases the return data: %q", text)
	}
}
