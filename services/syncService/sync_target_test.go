package syncServices

import (
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
)

// withClaims installs a fresh peerHeightClaims map for the duration of fn.
func withClaims(t *testing.T, claims map[[4]byte]peerHeightClaim, fn func()) {
	t.Helper()
	peerHeightClaimsMutex.Lock()
	saved := peerHeightClaims
	peerHeightClaims = claims
	peerHeightClaimsMutex.Unlock()
	defer func() {
		peerHeightClaimsMutex.Lock()
		peerHeightClaims = saved
		peerHeightClaimsMutex.Unlock()
	}()
	fn()
}

// withSyncPeers pins the connected-sync-peer count the large-sync quorum sees,
// since tests have no real tcpip connections. It also pins the base quorum to
// its default: the test binary loads the real ~/.qwid/.env, so an operator's
// MIN_PEERS_FOR_LARGE_SYNC would otherwise leak into these tests (the same
// reason the tests pin HEIGHT_OF_NETWORK).
func withSyncPeers(t *testing.T, n int, fn func()) {
	t.Helper()
	saved := syncPeerCount
	syncPeerCount = func() int { return n }
	savedQuorum := common.MinPeersForLargeSync
	common.MinPeersForLargeSync = 3
	defer func() {
		syncPeerCount = saved
		common.MinPeersForLargeSync = savedQuorum
	}()
	fn()
}

func claim(height int64, age time.Duration) peerHeightClaim {
	return peerHeightClaim{height: height, timestamp: time.Now().Add(-age)}
}

func TestNetworkHeight(t *testing.T) {
	savedHint := common.CurrentHeightOfNetwork
	common.CurrentHeightOfNetwork = 23
	defer func() { common.CurrentHeightOfNetwork = savedHint }()

	tests := []struct {
		name   string
		claims map[[4]byte]peerHeightClaim
		want   int64
	}{
		{
			name:   "no claims falls back to the env hint",
			claims: map[[4]byte]peerHeightClaim{},
			want:   23,
		},
		{
			name:   "only expired claims fall back to the env hint",
			claims: map[[4]byte]peerHeightClaim{{1}: claim(105000, 2*ClaimExpiryDuration)},
			want:   23,
		},
		{
			name:   "single live peer is trusted",
			claims: map[[4]byte]peerHeightClaim{{1}: claim(105000, time.Second)},
			want:   105000,
		},
		{
			name: "two peers use the second highest so one liar cannot inflate",
			claims: map[[4]byte]peerHeightClaim{
				{1}: claim(999999, time.Second),
				{2}: claim(105000, time.Second),
			},
			want: 105000,
		},
		{
			name: "three peers use the second highest so one liar cannot deflate",
			claims: map[[4]byte]peerHeightClaim{
				{1}: claim(105000, time.Second),
				{2}: claim(105001, time.Second),
				{3}: claim(0, time.Second),
			},
			want: 105000,
		},
		{
			name: "expired claims are ignored when live ones exist",
			claims: map[[4]byte]peerHeightClaim{
				{1}: claim(105000, time.Second),
				{2}: claim(999999, 2*ClaimExpiryDuration),
			},
			want: 105000,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			withClaims(t, tc.claims, func() {
				if got := networkHeight(); got != tc.want {
					t.Fatalf("networkHeight() = %d, want %d", got, tc.want)
				}
			})
		})
	}
}

// TestBehindNetworkIgnoresHeightHint is the regression test for the reported bug:
// with HEIGHT_OF_NETWORK=0 the node used to declare itself synced after every
// sync batch and start producing its own blocks while 100k blocks behind.
// NETWORK-01: what makes it behind is now headers it verified above its tip
// (common.SetVerifiedAhead), not peers' claims - two of which used to suffice -
// and applying a batch up to their top opens the catch-up grace, so it is not
// "synced" at the batch boundary either. TestBehindThroughoutMultiBatchCatchUp
// drives the same through the sync handler, batch after batch.
func TestBehindNetworkIgnoresHeightHint(t *testing.T) {
	savedHint := common.CurrentHeightOfNetwork
	savedHeight := common.GetHeight()
	savedTarget := common.GetSyncTarget()
	defer func() {
		common.CurrentHeightOfNetwork = savedHint
		common.SetHeight(savedHeight)
		common.SetSyncTarget(savedTarget)
		common.ClearVerifiedAhead()
	}()

	common.CurrentHeightOfNetwork = 0
	common.SetHeight(500)
	common.ClearVerifiedAhead()

	withClaims(t, map[[4]byte]peerHeightClaim{
		{1}: claim(105000, time.Second),
		{2}: claim(105000, time.Second),
	}, func() {
		updateSyncTarget()
		if got := common.GetSyncTarget(); got != 105000 {
			t.Fatalf("GetSyncTarget() = %d, want 105000", got)
		}
		if common.IsBehindNetwork() {
			t.Fatal("claims alone, corroborated or not, must not stop production (NETWORK-01)")
		}
		common.SetVerifiedAhead(common.VerifiedAheadNow(), 520, time.Now().Add(time.Minute))
		if !common.IsBehindNetwork() {
			t.Fatal("node with verified headers 20 blocks above its tip must count as behind the network")
		}
		// The batch is applied: our height reaches the verified top, 104480
		// blocks below the claims. The node must not declare itself synced.
		common.SetHeight(520)
		common.StartCatchUpGrace([4]byte{1})
		if !common.IsBehindNetwork() {
			t.Fatal("node counted itself synced right after a sync batch, 104480 blocks behind")
		}
	})
}

// TestSingleClaimDoesNotStopProduction is the security property behind hardening
// 2+3: a single peer's height claim — honest, a lie, or two nodes behind one NAT
// collapsed to one claim — must make this node SYNC but never STOP PRODUCING.
// syncTarget follows the lone peer (so a two-node network catches up), yet
// IsBehindNetwork stays false because the height is uncorroborated.
func TestSingleClaimDoesNotStopProduction(t *testing.T) {
	savedHint := common.CurrentHeightOfNetwork
	savedHeight := common.GetHeight()
	savedTarget := common.GetSyncTarget()
	defer func() {
		common.CurrentHeightOfNetwork = savedHint
		common.SetHeight(savedHeight)
		common.SetSyncTarget(savedTarget)
	}()

	common.CurrentHeightOfNetwork = 0
	common.SetHeight(500)

	withClaims(t, map[[4]byte]peerHeightClaim{{1}: claim(999999, time.Second)}, func() {
		updateSyncTarget()
		if got := common.GetSyncTarget(); got != 999999 {
			t.Fatalf("GetSyncTarget() = %d, want 999999 (single peer still drives sync)", got)
		}
		if common.IsBehindNetwork() {
			t.Fatal("a single uncorroborated claim must NOT stop block production")
		}
	})
}

// TestNotBehindWithinTolerance guards the other direction: a node that is level
// with the network (or one block behind, which is the steady state) must be
// allowed to produce.
func TestNotBehindWithinTolerance(t *testing.T) {
	savedHint := common.CurrentHeightOfNetwork
	savedHeight := common.GetHeight()
	savedTarget := common.GetSyncTarget()
	defer func() {
		common.CurrentHeightOfNetwork = savedHint
		common.SetHeight(savedHeight)
		common.SetSyncTarget(savedTarget)
	}()

	common.CurrentHeightOfNetwork = 0
	common.SetHeight(105000)

	withClaims(t, map[[4]byte]peerHeightClaim{{1}: claim(105001, time.Second)}, func() {
		updateSyncTarget()
		if common.IsBehindNetwork() {
			t.Fatal("node one block behind the network must not count as behind")
		}
	})
}

// TestHeightHintOverridesPeers pins the configured behaviour: while the local
// height is below HEIGHT_OF_NETWORK the operator's figure wins outright, even
// when peers report a different height.
func TestHeightHintOverridesPeers(t *testing.T) {
	savedHint := common.CurrentHeightOfNetwork
	savedHeight := common.GetHeight()
	savedTarget := common.GetSyncTarget()
	defer func() {
		common.CurrentHeightOfNetwork = savedHint
		common.SetHeight(savedHeight)
		common.SetSyncTarget(savedTarget)
	}()

	common.CurrentHeightOfNetwork = 105000
	common.SetHeight(500)

	withClaims(t, map[[4]byte]peerHeightClaim{
		{1}: claim(200000, time.Second),
		{2}: claim(200000, time.Second),
	}, func() {
		updateSyncTarget()
		if got := common.GetSyncTarget(); got != 105000 {
			t.Fatalf("GetSyncTarget() = %d, want the configured 105000 to override the peer view", got)
		}
	})
}

// TestPeersTakeOverAboveHint is the other half: once the local chain reaches the
// configured height the setting is spent and the live peer view decides, so a
// stale HEIGHT_OF_NETWORK cannot pin the target below the real network height.
func TestPeersTakeOverAboveHint(t *testing.T) {
	savedHint := common.CurrentHeightOfNetwork
	savedHeight := common.GetHeight()
	savedTarget := common.GetSyncTarget()
	defer func() {
		common.CurrentHeightOfNetwork = savedHint
		common.SetHeight(savedHeight)
		common.SetSyncTarget(savedTarget)
	}()

	common.CurrentHeightOfNetwork = 105000
	common.SetHeight(105000)

	// Two peers corroborate 200000: once the hint is spent the sync target
	// follows them, but production stops only on verified headers (NETWORK-01).
	common.ClearVerifiedAhead()
	defer common.ClearVerifiedAhead()
	withClaims(t, map[[4]byte]peerHeightClaim{
		{1}: claim(200000, time.Second),
		{2}: claim(200000, time.Second),
	}, func() {
		updateSyncTarget()
		if got := common.GetSyncTarget(); got != 200000 {
			t.Fatalf("GetSyncTarget() = %d, want the peer view 200000 once the hint is reached", got)
		}
		if common.IsBehindNetwork() {
			t.Fatal("claims above a spent hint must not stop production (NETWORK-01)")
		}
		common.SetVerifiedAhead(common.VerifiedAheadNow(), 105020, time.Now().Add(time.Minute))
		if !common.IsBehindNetwork() {
			t.Fatal("node with verified headers 20 blocks above its tip must count as behind")
		}
	})
}

// TestSyncTargetFloorsAtHint keeps HEIGHT_OF_NETWORK working as a cold-start
// lower bound: a node with no peers still must not consider itself synced below
// the configured height.
func TestSyncTargetFloorsAtHint(t *testing.T) {
	savedHint := common.CurrentHeightOfNetwork
	savedHeight := common.GetHeight()
	savedTarget := common.GetSyncTarget()
	defer func() {
		common.CurrentHeightOfNetwork = savedHint
		common.SetHeight(savedHeight)
		common.SetSyncTarget(savedTarget)
	}()

	common.CurrentHeightOfNetwork = 105000
	common.SetHeight(500)
	common.SetSyncTarget(0)

	if got := common.GetSyncTarget(); got != 105000 {
		t.Fatalf("GetSyncTarget() = %d, want the env hint 105000 as a floor", got)
	}
	if !common.IsBehindNetwork() {
		t.Fatal("node below the configured network height must count as behind")
	}
}

// TestShouldSyncToHeightStepsByBucket documents the throttled step used when not
// enough peers confirm a large height claim and the operator has not confirmed
// it either. The hint is pinned low: the test binary may inherit a real
// HEIGHT_OF_NETWORK from the environment, which would legitimately lift the
// throttle.
func TestShouldSyncToHeightStepsByBucket(t *testing.T) {
	savedHint := common.CurrentHeightOfNetwork
	common.CurrentHeightOfNetwork = 23
	defer func() { common.CurrentHeightOfNetwork = savedHint }()

	// Two connected sync peers but only one claim at the height: the fixed
	// quorum of two applies and throttles the step.
	withSyncPeers(t, 2, func() {
		withClaims(t, map[[4]byte]peerHeightClaim{{1}: claim(105000, time.Second)}, func() {
			ok, target := shouldSyncToHeight(105000, 500)
			if !ok {
				t.Fatal("shouldSyncToHeight returned false for a higher claim")
			}
			if want := int64(500) + common.NumberOfHashesInBucket; target != want {
				t.Fatalf("throttled target = %d, want %d", target, want)
			}
		})
	})
}

// TestShouldSyncToHeightSinglePeerFullSpeed: with a single connected sync peer
// the quorum adapts to the network size — that peer's own claim approves the
// full target, so a two-node network syncs at full speed instead of one bucket
// per round (and instead of stalling entirely when a round's 'hi' is missed).
func TestShouldSyncToHeightSinglePeerFullSpeed(t *testing.T) {
	savedHint := common.CurrentHeightOfNetwork
	common.CurrentHeightOfNetwork = 23
	defer func() { common.CurrentHeightOfNetwork = savedHint }()

	withSyncPeers(t, 1, func() {
		withClaims(t, map[[4]byte]peerHeightClaim{{1}: claim(105000, time.Second)}, func() {
			ok, target := shouldSyncToHeight(105000, 500)
			if !ok || target != 105000 {
				t.Fatalf("shouldSyncToHeight = %v, %d; expected full approval to 105000 with the quorum adapted to one peer", ok, target)
			}
		})
	})
}

// TestShouldSyncToHeightTrustsOperatorHint: a claim within HEIGHT_OF_NETWORK is
// operator-confirmed and must be approved in full even with a single peer -
// this is what lets a lone-peer node sync at full speed instead of one bucket
// per round. Claims beyond the hint still need multi-peer consensus.
func TestShouldSyncToHeightTrustsOperatorHint(t *testing.T) {
	savedHint := common.CurrentHeightOfNetwork
	common.CurrentHeightOfNetwork = 110000
	defer func() { common.CurrentHeightOfNetwork = savedHint }()

	withClaims(t, map[[4]byte]peerHeightClaim{{1}: claim(105000, time.Second)}, func() {
		ok, target := shouldSyncToHeight(105000, 500)
		if !ok || target != 105000 {
			t.Fatalf("shouldSyncToHeight = %v, %d; expected the full height 105000 "+
				"(deklaracja w granicach HEIGHT_OF_NETWORK)", ok, target)
		}
		// Beyond the operator hint the throttle still applies.
		ok, target = shouldSyncToHeight(120000, 500)
		if !ok || target != 500+common.NumberOfHashesInBucket {
			t.Fatalf("shouldSyncToHeight above HEIGHT_OF_NETWORK = %v, %d; "+
				"expected throttling to %d", ok, target, 500+common.NumberOfHashesInBucket)
		}
	})
}

// TestAllowHeaderRequestThrottlesBursts: a burst of queued 'hi' messages must
// not turn into a burst of header requests - that salvo trips the peer's
// per-IP rate limiter and gets this node banned by its only sync source.
func TestAllowHeaderRequestThrottlesBursts(t *testing.T) {
	addr := [4]byte{9, 9, 9, 9}
	lastHeaderRequestMutex.Lock()
	delete(lastHeaderRequest, addr)
	lastHeaderRequestMutex.Unlock()

	if _, ok := allowHeaderRequest(addr); !ok {
		t.Fatal("first request must pass")
	}
	if _, ok := allowHeaderRequest(addr); ok {
		t.Fatal("second request within the interval must be dropped")
	}
	lastHeaderRequestMutex.Lock()
	lastHeaderRequest[addr] = headerRequestMark{at: time.Now().Add(-2 * headerRequestMinInterval)}
	lastHeaderRequestMutex.Unlock()
	if _, ok := allowHeaderRequest(addr); !ok {
		t.Fatal("request after the interval must pass")
	}
}
