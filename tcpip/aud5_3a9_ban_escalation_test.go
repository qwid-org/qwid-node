package tcpip

import (
	"sync/atomic"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// fakeBanClock replaces the ban clock (unix seconds) for one test and
// empties the ban table and history around it.
func fakeBanClock(t *testing.T, start int64) *atomic.Int64 {
	t.Helper()
	var now atomic.Int64
	now.Store(start)
	bannedIPMutex.Lock()
	saved, savedBans, savedHist := banNow, bannedIP, banHistory
	banNow = now.Load
	bannedIP = map[[4]byte]int64{}
	banHistory = map[[4]byte]banRecord{}
	bannedIPMutex.Unlock()
	t.Cleanup(func() {
		bannedIPMutex.Lock()
		banNow, bannedIP, banHistory = saved, savedBans, savedHist
		bannedIPMutex.Unlock()
	})
	return &now
}

func banExpiry(ip [4]byte) (int64, bool) {
	bannedIPMutex.RLock()
	defer bannedIPMutex.RUnlock()
	exp, ok := bannedIP[ip]
	return exp, ok
}

// banAt bans ip at the clock's time and returns the ban's duration.
func banAt(t *testing.T, now *atomic.Int64, ip [4]byte) int64 {
	t.Helper()
	BanIP(ip)
	exp, ok := banExpiry(ip)
	if !ok {
		t.Fatalf("%v not banned", ip)
	}
	return exp - now.Load()
}

// NETWORK-06: repeated bans double from 60 s up to 1 h; a ban-free hour
// halves the next one; a BanIP while a ban runs changes nothing (R9).
func TestBanEscalatesAndDecays(t *testing.T) {
	if common.MaxBannedTimeSeconds != 3600 || common.BannedTimeSeconds != 60 {
		t.Fatalf("ban bounds %d..%d, want 60..3600", common.BannedTimeSeconds, common.MaxBannedTimeSeconds)
	}
	now := fakeBanClock(t, 1_000_000)
	ip := [4]byte{203, 0, 113, 94}
	for i, want := range []int64{60, 120, 240, 480, 960, 1920, 3600, 3600} {
		got := banAt(t, now, ip)
		if got != want {
			t.Fatalf("ban %d lasts %d s, want %d", i+1, got, want)
		}
		if !IsIPBanned(ip) {
			t.Fatalf("ban %d not in force", i+1)
		}
		if i == 2 {
			// R9: a ban during the running one neither extends nor escalates.
			exp, _ := banExpiry(ip)
			now.Add(10)
			BanIP(ip)
			if again, _ := banExpiry(ip); again != exp {
				t.Fatalf("BanIP during a running ban moved its expiry %d -> %d", exp, again)
			}
			now.Add(-10)
		}
		exp, _ := banExpiry(ip)
		now.Store(exp) // the next ban comes as this one ends
		if IsIPBanned(ip) {
			t.Fatalf("ban %d still in force at its expiry", i+1)
		}
	}

	// Decay: three bans (60, 120, 240), then an hour without a ban - the next
	// is 240, not 480.
	other := [4]byte{203, 0, 113, 95}
	for _, want := range []int64{60, 120, 240} {
		if got := banAt(t, now, other); got != want {
			t.Fatalf("ban lasts %d s, want %d", got, want)
		}
		exp, _ := banExpiry(other)
		now.Store(exp)
	}
	now.Add(3600)
	if got := banAt(t, now, other); got != 240 {
		t.Fatalf("after a ban-free hour the ban lasts %d s, want 240", got)
	}
	// Six more ban-free hours bring it back to 60.
	exp, _ := banExpiry(other)
	now.Store(exp + 6*3600)
	if got := banAt(t, now, other); got != 60 {
		t.Fatalf("after six ban-free hours the ban lasts %d s, want 60", got)
	}
}

// NETWORK-06: the history holds at most maxBanHistory IPs; past it the record
// whose ban ended longest ago leaves. A live ban is never lifted by it.
func TestBanHistoryBound(t *testing.T) {
	if maxBanHistory != 4096 {
		t.Fatalf("maxBanHistory = %d, want 4096", maxBanHistory)
	}
	now := fakeBanClock(t, 5_000_000)
	first := [4]byte{198, 18, 0, 0}
	BanIP(first) // in force until start + 60
	for i := 1; i <= maxBanHistory; i++ {
		if i%128 == 1 {
			now.Add(1) // 32 s in all: first's ban is still running at the end
		}
		BanIP([4]byte{198, 18, byte(i >> 8), byte(i)})
	}
	bannedIPMutex.RLock()
	n := len(banHistory)
	_, firstKept := banHistory[first]
	bannedIPMutex.RUnlock()
	if n != maxBanHistory {
		t.Fatalf("%d records, want %d", n, maxBanHistory)
	}
	if firstKept {
		t.Fatal("the oldest record was kept")
	}
	if !IsIPBanned(first) {
		t.Fatal("dropping the history record lifted a running ban")
	}
}

// NETWORK-06: an operator-chosen source (here a CLI peer) keeps the flat
// 60 s ban and gets no history record; WHITELIST_IP is never banned.
func TestOperatorChosenSourceFlatBan(t *testing.T) {
	now := fakeBanClock(t, 7_000_000)
	ip := [4]byte{203, 0, 113, 96}
	AddOperatorPeer(ip)
	t.Cleanup(func() {
		operatorPeersMutex.Lock()
		delete(operatorPeers, ip)
		operatorPeersMutex.Unlock()
	})
	for i := 0; i < 5; i++ {
		if got := banAt(t, now, ip); got != common.BannedTimeSeconds {
			t.Fatalf("ban %d of an operator-chosen source lasts %d s, want %d", i+1, got, common.BannedTimeSeconds)
		}
		exp, _ := banExpiry(ip)
		now.Store(exp)
	}
	bannedIPMutex.RLock()
	_, recorded := banHistory[ip]
	bannedIPMutex.RUnlock()
	if recorded {
		t.Fatal("an operator-chosen source got an escalation record")
	}

	white := [4]byte{203, 0, 113, 97}
	AddWhiteListIPs(white)
	t.Cleanup(func() {
		bannedIPMutex.Lock()
		delete(whiteListIPs, white)
		bannedIPMutex.Unlock()
	})
	BanIP(white)
	if IsIPBanned(white) {
		t.Fatal("a WHITELIST_IP address was banned")
	}
}

// rateBan drives admitPeer past the connection rate limit until it bans ip
// and returns the ban's duration.
func rateBan(t *testing.T, now *atomic.Int64, ip [4]byte) int64 {
	t.Helper()
	for i := 0; i < 10_000; i++ {
		if !admitPeer(ip) {
			exp, ok := banExpiry(ip)
			if !ok {
				t.Fatalf("admitPeer refused %v without a ban", ip)
			}
			return exp - now.Load()
		}
	}
	t.Fatal("the connection rate limit never refused")
	return 0
}

// Ruling R24 (final review I-4): the connection-RATE ban does not escalate -
// two honest nodes behind one address re-dialling three topics exceed the
// rate limit - it lasts the flat BannedTimeSeconds and leaves the escalation
// history alone; a misbehaviour ban of the same address still escalates.
func TestConnectionRateBanDoesNotEscalate(t *testing.T) {
	now := fakeBanClock(t, 2_000_000)
	ip := [4]byte{203, 0, 113, 95}
	t.Cleanup(func() { pruneRateLimits(ip) })
	for i := 0; i < 4; i++ {
		if d := rateBan(t, now, ip); d != common.BannedTimeSeconds {
			t.Fatalf("rate ban %d lasts %d s, want the flat %d", i+1, d, common.BannedTimeSeconds)
		}
		exp, _ := banExpiry(ip)
		now.Store(exp)
	}
	for i, want := range []int64{60, 120} {
		if d := banAt(t, now, ip); d != want {
			t.Fatalf("misbehaviour ban %d after rate bans lasts %d s, want %d", i+1, d, want)
		}
		exp, _ := banExpiry(ip)
		now.Store(exp)
	}
}
