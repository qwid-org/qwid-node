package syncServices

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/message"
	"github.com/qwid-org/qwid-node/tcpip"
)

func hiWithPeers(pp [][]byte) []byte {
	m := message.TransactionsMessage{
		BaseMessage:       message.BaseMessage{Head: []byte("hi"), ChainID: common.GetChainID()},
		TransactionsBytes: map[[2]byte][][]byte{},
	}
	m.TransactionsBytes[[2]byte{'L', 'H'}] = [][]byte{common.GetByteInt64(1)}
	m.TransactionsBytes[[2]byte{'L', 'B'}] = [][]byte{bytes.Repeat([]byte{0x33}, 32)}
	m.TransactionsBytes[[2]byte{'G', 'B'}] = [][]byte{bytes.Repeat([]byte{0x11}, 32)}
	m.TransactionsBytes[[2]byte{'P', 'P'}] = pp
	return m.GetBytes()
}

func pendingFor(a [4]byte) int {
	connectingPeersMutex.Lock()
	defer connectingPeersMutex.Unlock()
	n := 0
	for k := range connectingPeers {
		if [4]byte{k[2], k[3], k[4], k[5]} == a {
			n++
		}
	}
	return n
}

func TestDialBudgetBlocksNPlusOneAndFreesSlot(t *testing.T) {
	connectingPeersMutex.Lock()
	saved := connectingPeers
	connectingPeers = map[[6]byte]bool{}
	budget := maxPendingDials()
	for i := 0; i < budget-1; i++ {
		connectingPeers[[6]byte{'X', 'X', 9, 9, byte(i >> 8), byte(i)}] = true
	}
	if !reserveDialSlot() {
		t.Fatal("slot below the budget refused")
	}
	connectingPeers[[6]byte{'X', 'X', 9, 9, 255, 255}] = true // N-th dial
	if reserveDialSlot() {
		t.Fatal("dial over the budget admitted")
	}
	delete(connectingPeers, [6]byte{'X', 'X', 9, 9, 255, 255}) // a dial ended
	if !reserveDialSlot() {
		t.Fatal("slot not freed after a dial ended")
	}
	connectingPeersMutex.Unlock()
	t.Cleanup(func() { connectingPeersMutex.Lock(); connectingPeers = saved; connectingPeersMutex.Unlock() })
}

func TestHiSkipsDialsAtBudgetAndNonPublic(t *testing.T) {
	withTempDB(t)
	blocks.InitStateDB()
	storeTestChain(t, 2)
	withMyIP(t, [4]byte{10, 0, 0, 7})
	withGenesisHash(t, bytes.Repeat([]byte{0x11}, 32))
	connectingPeersMutex.Lock()
	saved := connectingPeers
	connectingPeers = map[[6]byte]bool{}
	connectingPeersMutex.Unlock()
	t.Cleanup(func() { connectingPeersMutex.Lock(); connectingPeers = saved; connectingPeersMutex.Unlock() })
	tcpip.AllowPrivatePeers = false

	// RED before the fix: private/loopback/CGNAT/etc. addresses were dialled.
	bad := [][4]byte{{192, 168, 1, 9}, {10, 4, 4, 4}, {169, 254, 1, 1}, {100, 64, 3, 3}, {224, 1, 1, 1}, {240, 5, 5, 5}}
	var pp [][]byte
	for _, b := range bad {
		pp = append(pp, b[:])
	}
	withClaims(t, map[[4]byte]peerHeightClaim{}, func() { OnMessage([4]byte{203, 0, 113, 70}, hiWithPeers(pp)) })
	for _, b := range bad {
		if pendingFor(b) != 0 {
			t.Fatalf("non-public %v was dialled", b)
		}
	}

	// At the budget a public address is skipped, not queued.
	connectingPeersMutex.Lock()
	for i := 0; i < maxPendingDials(); i++ {
		connectingPeers[[6]byte{'X', 'X', 9, 9, byte(i >> 8), byte(i)}] = true
	}
	connectingPeersMutex.Unlock()
	pub := [4]byte{8, 8, 4, 4}
	withClaims(t, map[[4]byte]peerHeightClaim{}, func() { OnMessage([4]byte{203, 0, 113, 70}, hiWithPeers([][]byte{pub[:]})) })
	if pendingFor(pub) != 0 {
		t.Fatal("dial started over the budget")
	}
	connectingPeersMutex.Lock()
	n := len(connectingPeers)
	connectingPeersMutex.Unlock()
	if n != maxPendingDials() {
		t.Fatalf("pending dials %d, want exactly the budget %d", n, maxPendingDials())
	}
}
