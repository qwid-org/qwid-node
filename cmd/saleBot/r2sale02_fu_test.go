package main

import (
	"bytes"
	"math"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/cmd/saleBot/qwid"
	"github.com/qwid-org/qwid-node/common"
)

// steppingVoidReader applies blocks between void-status's reads: each VOID
// read raises the height by step.
type steppingVoidReader struct {
	fakeVoidReader
	h    *int64
	step int64
}

func (s steppingVoidReader) VoidHeight([32]byte) (int64, bool, error) {
	*s.h += s.step
	return s.c, s.voided, s.err
}
func (s steppingVoidReader) Tip() (int64, uint64, error) { return *s.h, 2, nil }

func runVoidStatusWith(r voidReader) (string, error) {
	var out bytes.Buffer
	err := runVoidStatus([]string{"-hash", strings.Repeat("ab", 32)}, &out, func(string) voidReader { return r })
	return out.String(), err
}

// R2-SALE-02 follow-up N6: void-status judges the void block against a
// height read before it.
func TestVoidStatusReadsHeightFirst(t *testing.T) {
	h := int64(5050)
	out, err := runVoidStatusWith(steppingVoidReader{fakeVoidReader{loc: qwid.LocVoided, c: 5040, voided: true}, &h, 2 * common.MaxForkRewindDepth})
	if err != nil || strings.Contains(out, "safe to refund: yes") || !strings.Contains(out, "node height: 5050") {
		t.Fatalf("%v: %q", err, out)
	}
}

// N2: a void block above the node's tip + 1 is no answer, never "safe".
func TestVoidStatusRefusesVoidBlockAboveTip(t *testing.T) {
	out, err := runVoidStatusWith(fakeVoidReader{loc: qwid.LocVoided, c: math.MaxInt64 - 5, voided: true, height: 1000})
	if err == nil || out != "" {
		t.Fatalf("%v: %q", err, out)
	}
	if out, err := runVoidStatusWith(fakeVoidReader{loc: qwid.LocVoided, c: 1001, voided: true, height: 1000}); err != nil || !strings.Contains(out, "safe to refund: no") {
		t.Fatalf("tip + 1: %v: %q", err, out)
	}
}
