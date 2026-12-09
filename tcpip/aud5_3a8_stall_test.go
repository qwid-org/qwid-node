package tcpip

import (
	"bytes"
	"io"
	"net"
	"testing"
	"time"

	"golang.org/x/crypto/chacha20poly1305"
)

// AUD5-3A-8 fix round 1 (ruling R18 b): a frame's socket writes are cut to
// writeSliceBytes, each with writeStallTimeout, below the encryption - no
// wire byte changes; a peer that reads slowly but steadily is served.

// TestSlowSteadyReaderGetsLargeFrame: a peer taking one 64 KiB slice per
// third of the stall timeout receives a 640 KiB frame whole and stays
// connected.
func TestSlowSteadyReaderGetsLargeFrame(t *testing.T) {
	stall := 300 * time.Millisecond
	setWriteStallTimeout(t, stall)
	isolateSenders(t)
	topic := SyncTopic
	key := [4]byte{10, 88, 6, 1}
	local, remote := net.Pipe()
	t.Cleanup(func() { remote.Close() })
	registerSendConn(t, topic, key, local)
	got := make(chan []byte, 1)
	go func() {
		fa := frameAssembler{topic: topic}
		buf := make([]byte, writeSliceBytes)
		for {
			time.Sleep(stall / 3)
			n, err := remote.Read(buf)
			if err != nil {
				return
			}
			if ps, _ := fa.push(buf[:n]); len(ps) > 0 {
				got <- ps[0]
				return
			}
		}
	}()
	body := bytes.Repeat([]byte{'b', 'x'}, 320<<10) // 640 KiB: ten slices
	dispatch(topic, unicastMsg(key, body))
	select {
	case p := <-got:
		if !bytes.Equal(p, body) {
			t.Fatalf("frame arrived as %d bytes, want %d", len(p), len(body))
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the slow reader did not receive the frame")
	}
	if !registered(topic, key) {
		t.Fatal("a slow but steady reader was closed")
	}
}

// capture writes with write on one end of a pipe and returns every byte the
// other end received until the writer closed.
func capture(t *testing.T, write func(w net.Conn) net.Conn) []byte {
	t.Helper()
	a, b := net.Pipe()
	out := make(chan []byte, 1)
	go func() {
		all, _ := io.ReadAll(b)
		out <- all
	}()
	w := write(a)
	w.Close()
	select {
	case all := <-out:
		return all
	case <-time.After(10 * time.Second):
		t.Fatal("capture did not finish")
		return nil
	}
}

func testKeys(t *testing.T) *SessionKeys {
	t.Helper()
	k := bytes.Repeat([]byte{7}, chacha20poly1305.KeySize)
	return &SessionKeys{WriteKey: k, ReadKey: k}
}

// unslicedEncryptedConn is the encrypted connection as it was before the
// sliced writer: the records go straight to the raw connection.
func unslicedEncryptedConn(t *testing.T, raw net.Conn) net.Conn {
	t.Helper()
	keys := testKeys(t)
	wa, _ := chacha20poly1305.New(keys.WriteKey)
	ra, _ := chacha20poly1305.New(keys.ReadKey)
	return &encryptedConn{raw: raw, writeAEAD: wa, readAEAD: ra}
}

// TestSlicedWriteWireEquality: the bytes a peer receives for a large frame
// (over 40 records) through the sliced write path are those of the unsliced
// one, encrypted (same records, same counters) and plain, with slices that
// cut through records.
func TestSlicedWriteWireEquality(t *testing.T) {
	setWriteStallTimeout(t, 5*time.Second)
	frame := make([]byte, 0, 700<<10)
	for i := 0; len(frame) < 700<<10; i++ {
		frame = append(frame, byte(i*31+i/251))
	}
	frame = encodeFrame(frame)

	twice := func(w net.Conn, write func(net.Conn) error) net.Conn {
		// Two frames, so the record counter carries over between writes.
		for i := 0; i < 2; i++ {
			if err := write(w); err != nil {
				t.Fatalf("write: %v", err)
			}
		}
		return w
	}
	plainWrite := func(c net.Conn) error { _, err := c.Write(frame); return err }
	sliced := func(c net.Conn) error { return writeEncodedFrame(c, frame) }

	// Slices of 1000 bytes split every record (16 KiB + 20 on the wire) at
	// a non-aligned place, so the comparison crosses slice and record
	// boundaries alike.
	savedSlice := writeSliceBytes
	writeSliceBytes = 1000
	t.Cleanup(func() { writeSliceBytes = savedSlice })
	if len(frame) < 4*maxRecordPayload {
		t.Fatalf("the frame spans fewer than 4 records")
	}
	refEnc := capture(t, func(raw net.Conn) net.Conn { return twice(unslicedEncryptedConn(t, raw), plainWrite) })
	newEnc := capture(t, func(raw net.Conn) net.Conn {
		ec, err := newEncryptedConn(raw, testKeys(t))
		if err != nil {
			t.Fatal(err)
		}
		return twice(ec, sliced)
	})
	if !bytes.Equal(refEnc, newEnc) {
		t.Fatalf("encrypted wire bytes differ: %d vs %d bytes", len(refEnc), len(newEnc))
	}
	if len(refEnc) <= 2*len(frame) {
		t.Fatalf("encrypted capture has %d bytes for %d plaintext bytes", len(refEnc), 2*len(frame))
	}

	refPlain := capture(t, func(raw net.Conn) net.Conn { return twice(raw, plainWrite) })
	newPlain := capture(t, func(raw net.Conn) net.Conn { return twice(raw, sliced) })
	if !bytes.Equal(refPlain, newPlain) || !bytes.Equal(refPlain, append(append([]byte{}, frame...), frame...)) {
		t.Fatalf("plain wire bytes differ: %d vs %d bytes", len(refPlain), len(newPlain))
	}
}

// TestStalledSliceFailsWrite: a slice that does not complete within
// writeStallTimeout fails the write well before the size-based deadline.
func TestStalledSliceFailsWrite(t *testing.T) {
	setWriteStallTimeout(t, 200*time.Millisecond)
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	ec, _ := newEncryptedConn(a, testKeys(t))
	frame := encodeFrame(make([]byte, 1<<20)) // size-based deadline 20 s
	start := time.Now()
	if err := writeEncodedFrame(ec, frame); err == nil {
		t.Fatal("a write nobody reads succeeded")
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("the stalled write failed after %v, want about the stall timeout", took)
	}
}

// TestHalfRecordThenCloseIsABrokenStream: when a write fails inside a record
// and the connection is closed, the peer's encrypted reader gets an error,
// never data.
func TestHalfRecordThenCloseIsABrokenStream(t *testing.T) {
	a, b := net.Pipe() // writer side
	c, d := net.Pipe() // what the peer's reader sees
	ec := unslicedEncryptedConn(t, a)
	rc := unslicedEncryptedConn(t, d)
	// The relay passes the first record's header and part of its ciphertext,
	// then the connection goes away.
	go func() {
		buf := make([]byte, 4+5000)
		io.ReadFull(b, buf)
		c.Write(buf)
		c.Close()
		b.Close()
	}()
	go ec.Write(make([]byte, maxRecordPayload)) // fails when the relay closes
	_ = rc.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, err := rc.Read(make([]byte, maxRecordPayload))
	if err == nil || n != 0 {
		t.Fatalf("a half record read as %d byte(s), err %v; want an error and no data", n, err)
	}
	a.Close()
	d.Close()
}
