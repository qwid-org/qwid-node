package tcpip

import (
	"bytes"
	"testing"
)

// AUD5-3B-7 (stage 3B design section 5 item 7): a synchronous unicast enqueue
// that tells its caller whether the frame entered the peer's queue, under the
// same bounds LoopSend's dispatch applies.

func TestEnqueueUnicastReportsQueueFull(t *testing.T) {
	topic := SyncTopic
	isolateSenders(t)
	full := [4]byte{10, 87, 7, 1}
	free := [4]byte{10, 87, 7, 2}
	absent := [4]byte{10, 87, 7, 3}
	stalledPeer(t, topic, full)
	stalledPeer(t, topic, free)

	if n := QueueFramesForTest(topic, full, senderQueueFrames+10, []byte("filler")); n != senderQueueFrames {
		t.Fatalf("queued %d filler frames, want the frame bound %d", n, senderQueueFrames)
	}
	if EnqueueUnicast(topic, full, []byte("gh")) {
		t.Fatal("a frame was reported queued on a full queue")
	}
	if EnqueueUnicast(topic, absent, []byte("gh")) {
		t.Fatal("a frame was reported queued for a key with no connection")
	}
	if !EnqueueUnicast(topic, free, []byte("gh")) {
		t.Fatal("a frame was refused on a free queue")
	}
}

// The byte bounds and the small-frame bypass are dispatch's: a second frame
// of most of the topic's cap does not fit one connection's bytes, a small
// one still does.
func TestEnqueueUnicastAppliesTheByteBounds(t *testing.T) {
	topic := SyncTopic
	isolateSenders(t)
	key := [4]byte{10, 87, 7, 4}
	stalledPeer(t, topic, key)

	big := bytes.Repeat([]byte{7}, int(connByteBound(topic)*6/10))
	if !EnqueueUnicast(topic, key, big) {
		t.Fatal("the first large frame was refused")
	}
	if EnqueueUnicast(topic, key, big) {
		t.Fatal("a second large frame past the connection's byte bound was reported queued")
	}
	if !EnqueueUnicast(topic, key, []byte("gh")) {
		t.Fatal("a small frame was refused for bytes")
	}
}

// A refused trusted source (no validPeersConnected entry) is not a target,
// as for dispatch.
func TestEnqueueUnicastOnlyToTrustedSources(t *testing.T) {
	topic := SyncTopic
	isolateSenders(t)
	key := [4]byte{10, 87, 7, 5}
	stalledPeer(t, topic, key)
	PeersMutex.Lock()
	saved := validPeersConnected[key]
	delete(validPeersConnected, key)
	PeersMutex.Unlock()
	defer func() {
		PeersMutex.Lock()
		validPeersConnected[key] = saved
		PeersMutex.Unlock()
	}()
	if EnqueueUnicast(topic, key, []byte("gh")) {
		t.Fatal("a frame was queued for an untrusted source")
	}
}
