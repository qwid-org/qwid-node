package tcpip

import (
	"bytes"
	"testing"
	"time"
)

// A successful large write qualifies a live connection for the reserved
// part of the topic budget. Exercise the normal sender and its release path.
func TestDrainingPeerCanUseReservedBytes(t *testing.T) {
	isolateSenders(t)
	key := [4]byte{127, 0, 0, 42}
	conn, received := readingPeer(t, SyncTopic, key)
	payload := bytes.Repeat([]byte{7}, smallFrameBytes+1)
	deliver := func() {
		t.Helper()
		dispatch(SyncTopic, unicastMsg(key, payload))
		select {
		case b := <-received:
			if !bytes.Equal(b, payload) {
				t.Fatal("payload changed")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("large frame was not delivered")
		}
	}
	deliver()
	if !waitFor(time.Second, func() bool {
		senderMutex.Lock()
		defer senderMutex.Unlock()
		s := senders[conn]
		return s != nil && time.Now().Before(s.healthyUntil) && s.frames == 0
	}) {
		t.Fatal("healthy write not recorded")
	}
	senderMutex.Lock()
	topicQueuedBytes[SyncTopic] = topicByteBudget(SyncTopic) - connByteBound(SyncTopic)
	senderMutex.Unlock()
	defer func() { senderMutex.Lock(); delete(topicQueuedBytes, SyncTopic); senderMutex.Unlock() }()
	deliver()
}
