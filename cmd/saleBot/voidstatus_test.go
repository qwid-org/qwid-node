package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/cmd/saleBot/qwid"
	"github.com/qwid-org/qwid-node/common"
)

type fakeVoidReader struct {
	loc    qwid.Location
	c      int64
	voided bool
	height int64
	err    error
	// after, when set, is the tip the second Tip read answers: a rewind
	// between the reads.
	after *tipRead
	tips  *int
}

type tipRead struct {
	height int64
	seq    uint64
}

func (f fakeVoidReader) Location([32]byte) (qwid.Location, error) { return f.loc, nil }
func (f fakeVoidReader) VoidHeight([32]byte) (int64, bool, error) { return f.c, f.voided, f.err }
func (f fakeVoidReader) Tip() (int64, uint64, error) {
	if f.tips != nil {
		*f.tips++
		if *f.tips > 1 && f.after != nil {
			return f.after.height, f.after.seq, nil
		}
	}
	return f.height, 2, nil
}

// R2-SALE-02 review F1: the runbook's wait needs the void's block, which no
// view showed (the explorer's "height" is the signing height). void-status
// prints it with the earliest safe refund height.
func TestVoidStatus(t *testing.T) {
	hash := strings.Repeat("ab", 32)
	run := func(f fakeVoidReader, args ...string) (string, error) {
		var out bytes.Buffer
		err := runVoidStatus(args, &out, func(string) voidReader { return f })
		return out.String(), err
	}
	safe := 5040 + common.MaxForkRewindDepth + 1
	for _, c := range []struct {
		f    fakeVoidReader
		want []string
	}{
		{fakeVoidReader{loc: qwid.LocVoided, c: 5040, voided: true, height: safe - 1}, []string{"voided in block: 5040", "earliest safe refund height: 5169", "safe to refund: no, wait 1 more block(s)"}},
		{fakeVoidReader{loc: qwid.LocVoided, c: 5040, voided: true, height: safe}, []string{"safe to refund: yes, on this node"}},
		{fakeVoidReader{loc: qwid.LocInEscrow, height: 5000}, []string{"location: in-escrow", "no void record on this node"}},
		{fakeVoidReader{loc: qwid.LocVoided, height: 5000}, []string{"run it again"}},
	} {
		out, err := run(c.f, "-hash", hash)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range c.want {
			if !strings.Contains(out, w) {
				t.Errorf("%+v: %q lacks %q", c.f, out, w)
			}
		}
		if strings.Contains(out, "safe to refund: yes") != (c.f.voided && c.f.height >= safe) {
			t.Errorf("%+v: %q", c.f, out)
		}
	}
	if out, err := run(fakeVoidReader{loc: qwid.LocVoided, err: errors.New("unexpected VOID reply")}, "-hash", hash); err == nil || out != "" {
		t.Fatalf("an unknown void block printed %q", out)
	}
	if _, err := run(fakeVoidReader{}, "-hash", "abc"); err == nil {
		t.Fatal("bad hash accepted")
	}
}

// A rewind between the height read and the void reads leaves no verdict:
// the void may be of a chain whose tip is lower than the height read, so
// "safe to refund" could count blocks the chain no longer has.
func TestVoidStatusRewindBetweenReads(t *testing.T) {
	hash := strings.Repeat("ab", 32)
	safe := 5040 + common.MaxForkRewindDepth + 1
	for name, after := range map[string]tipRead{
		"sequence changed": {height: safe + 5, seq: 4},
		"rewind under way": {height: safe, seq: 3},
		"tip fell":         {height: safe - 50, seq: 2},
	} {
		t.Run(name, func(t *testing.T) {
			tips := 0
			f := fakeVoidReader{loc: qwid.LocVoided, c: 5040, voided: true, height: safe, after: &after, tips: &tips}
			var out bytes.Buffer
			err := runVoidStatus([]string{"-hash", hash}, &out, func(string) voidReader { return f })
			if err == nil || !strings.Contains(err.Error(), "run it again") || out.Len() != 0 {
				t.Fatalf("error %v, output %q: want no verdict", err, out.String())
			}
			if tips != 2 {
				t.Fatalf("%d tip reads, want one before and one after", tips)
			}
		})
	}
}
