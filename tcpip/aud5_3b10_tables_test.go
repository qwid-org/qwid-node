package tcpip

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// AUD5-3B-10 (design section 5 item 6): the per-IP rate tables drop windows
// that have passed and hold at most maxRateEntries entries, oldest out.

// isolateRateTables gives the test empty rate tables.
func isolateRateTables(t *testing.T) {
	t.Helper()
	msgRateMutex.Lock()
	savedMsg := msgRate
	msgRate = map[msgRateKey]*rateWindow{}
	msgRateMutex.Unlock()
	connRateMutex.Lock()
	savedConn := connRate
	connRate = map[[4]byte]*rateWindow{}
	connRateMutex.Unlock()
	t.Cleanup(func() {
		msgRateMutex.Lock()
		msgRate = savedMsg
		msgRateMutex.Unlock()
		connRateMutex.Lock()
		connRate = savedConn
		connRateMutex.Unlock()
	})
}

// manySourceIP is the i-th of many distinct foreign source addresses
// (outside loopback, the handle range and the whitelist).
func manySourceIP(i int) [4]byte {
	return [4]byte{100, 70 + byte(i>>16), byte(i >> 8), byte(i)}
}

func tableSizes() (conn, msg int) {
	connRateMutex.Lock()
	conn = len(connRate)
	connRateMutex.Unlock()
	msgRateMutex.Lock()
	msg = len(msgRate)
	msgRateMutex.Unlock()
	return conn, msg
}

// Each table holds at most maxRateEntries entries, whatever the number of
// sources; a source whose entry stays keeps its count exactly as before.
func TestRateMapsBounded(t *testing.T) {
	isolateRateTables(t)
	if maxRateEntries != 4096 {
		t.Fatalf("maxRateEntries = %d, want 4096", maxRateEntries)
	}
	for i := 0; i < 5000; i++ {
		AllowConnectionFromIP(manySourceIP(i))
		CheckMessageRate(manySourceIP(i), [2]byte{})
	}
	if c, m := tableSizes(); c > maxRateEntries || m > maxRateEntries {
		t.Fatalf("rate tables hold %d connection and %d message entries, bound %d", c, m, maxRateEntries)
	}
	// The newest source is in the table: its limit is the limit of before.
	last := manySourceIP(4999)
	for i := 1; i < common.ConnectionRateLimit; i++ {
		if !AllowConnectionFromIP(last) {
			t.Fatalf("connection %d within the limit refused", i+1)
		}
	}
	if AllowConnectionFromIP(last) {
		t.Fatalf("connection %d in one window was allowed", common.ConnectionRateLimit+1)
	}
	for i := 1; i < common.MessageRateLimit; i++ {
		if ok, _ := CheckMessageRate(last, [2]byte{}); !ok {
			t.Fatalf("message %d within the limit refused", i+1)
		}
	}
	if ok, penalise := CheckMessageRate(last, [2]byte{}); ok || !penalise {
		t.Fatalf("message %d in one window: allowed %v, penalised %v", common.MessageRateLimit+1, ok, penalise)
	}
}

// Below the bound nothing is evicted: a table that never fills behaves
// exactly as before, expired windows included (reset on their next event).
func TestRateMapBelowBoundUntouched(t *testing.T) {
	isolateRateTables(t)
	now := common.GetCurrentTimeStampInSecond()
	connRateMutex.Lock()
	for i := 0; i < maxRateEntries-1; i++ {
		connRate[manySourceIP(i)] = &rateWindow{windowStart: now - common.ConnectionRateWindowSeconds - 1, count: 1}
	}
	connRateMutex.Unlock()
	AllowConnectionFromIP([4]byte{198, 51, 100, 97})
	if c, _ := tableSizes(); c != maxRateEntries {
		t.Fatalf("a table below the bound lost entries: %d", c)
	}
}

func TestRateMapDropsExpiredFirst(t *testing.T) {
	isolateRateTables(t)
	now := common.GetCurrentTimeStampInSecond()
	live := map[[4]byte]bool{}
	connRateMutex.Lock()
	for i := 0; i < maxRateEntries; i++ {
		start := now
		if i%2 == 0 {
			start = now - common.ConnectionRateWindowSeconds - 1 // passed
		} else {
			live[manySourceIP(i)] = true
		}
		connRate[manySourceIP(i)] = &rateWindow{windowStart: start, count: 1}
	}
	connRateMutex.Unlock()
	newcomer := [4]byte{198, 51, 100, 99}
	if !AllowConnectionFromIP(newcomer) {
		t.Fatal("a new source was refused")
	}
	connRateMutex.Lock()
	defer connRateMutex.Unlock()
	for ip := range live {
		if _, ok := connRate[ip]; !ok {
			t.Fatalf("a live entry %v was evicted while expired ones stood", ip)
		}
	}
	for ip, w := range connRate {
		if now-w.windowStart >= common.ConnectionRateWindowSeconds {
			t.Fatalf("an expired entry %v survived the bound", ip)
		}
	}
	if _, ok := connRate[newcomer]; !ok {
		t.Fatal("the newcomer has no entry")
	}
}

// A source over the connection limit is banned through bannedIP (a table of
// its own); evicting its connRate entry does not lift the ban.
func TestBannedSourceStaysBannedAfterEviction(t *testing.T) {
	isolateRateTables(t)
	fakeBanClock(t, common.GetCurrentTimeStampInSecond())
	offender := [4]byte{198, 51, 100, 77}
	refused := false
	for i := 0; i <= common.ConnectionRateLimit; i++ {
		if !admitPeer(offender) {
			refused = true
			break
		}
	}
	if !refused || !IsIPBanned(offender) {
		t.Fatalf("over the connection limit: refused %v, banned %v", refused, IsIPBanned(offender))
	}
	for i := 0; i < 5000; i++ {
		AllowConnectionFromIP(manySourceIP(i))
	}
	connRateMutex.Lock()
	_, stays := connRate[offender]
	connRateMutex.Unlock()
	if stays {
		t.Fatal("setup: the offender's entry is still in the table")
	}
	if !IsIPBanned(offender) || admitPeer(offender) {
		t.Fatal("the offender's ban was lifted with its rate entry")
	}
}

// Documented limit (ruling R17, AUD5-3B-10): with more than maxRateEntries
// sources inside their windows at once, the oldest live window is evicted and
// its source starts a fresh one - an UNDER-limit count is forgotten (a source
// reaching the connection limit is banned, see above; one over the message
// limit is charged in the violation ledger). Carrying counts over in hashed
// slots would refuse honest sources on a collision, which R17 rejected. This
// test pins the behaviour so a change of it is a decision, not an accident.
func TestRateMapEvictsOldestLiveWindow(t *testing.T) {
	isolateRateTables(t)
	now := common.GetCurrentTimeStampInSecond()
	oldest := manySourceIP(0)
	connRateMutex.Lock()
	for i := 0; i < maxRateEntries; i++ {
		start := now
		if i == 0 {
			start = now - 5 // live, the oldest
		}
		connRate[manySourceIP(i)] = &rateWindow{windowStart: start, count: common.ConnectionRateLimit - 1}
	}
	connRateMutex.Unlock()
	AllowConnectionFromIP([4]byte{198, 51, 100, 98})
	connRateMutex.Lock()
	_, stays := connRate[oldest]
	n := len(connRate)
	connRateMutex.Unlock()
	if stays || n != maxRateEntries {
		t.Fatalf("the oldest live entry stays %v, table %d entries", stays, n)
	}
	// One attempt was left in its window; after the eviction it has a full one.
	for i := 0; i < common.ConnectionRateLimit; i++ {
		if !AllowConnectionFromIP(oldest) {
			t.Fatalf("ruling R17 limit changed: attempt %d of a fresh window refused after the eviction", i+1)
		}
	}
}

func TestNoVerifiedNodeIDsTable(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "verifiedNodeIDs") {
			t.Fatalf("%s still holds the write-only verifiedNodeIDs table", f)
		}
	}
}
