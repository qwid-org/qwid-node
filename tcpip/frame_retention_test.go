package tcpip

import (
	"bytes"
	"testing"
)

func TestNextFramePrefixReleasesLargeReceiveBuffer(t *testing.T) {
	a := frameAssembler{topic: SyncTopic}
	large := bytes.Repeat([]byte{1}, 96<<10)
	next := encodeFrame([]byte("next"))
	out, bad := a.push(append(encodeFrame(large), next[:3]...))
	if bad || len(out) != 1 || !bytes.Equal(out[0], large) || cap(a.buf) > 64<<10 {
		t.Fatalf("first frame: count %d, violation %v, retained capacity %d", len(out), bad, cap(a.buf))
	}
	out, bad = a.push(next[3:])
	if bad || len(out) != 1 || string(out[0]) != "next" {
		t.Fatal("second frame did not survive the buffer change")
	}
}
