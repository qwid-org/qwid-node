//go:build !qwid256

package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/cmd/api/node"
)

// stalled is a client that never reads: its Write blocks until released.
type stalled struct {
	*httptest.ResponseRecorder
	started chan struct{}
	release chan struct{}
}

func (s *stalled) Write(b []byte) (int, error) {
	select {
	case s.started <- struct{}{}:
	default:
	}
	<-s.release
	return s.ResponseRecorder.Write(b)
}

func TestValidatorsStalledReaderBlocksNobody(t *testing.T) {
	e := stakingEnv(t, Config{})
	e.get("/v1/validators") // cached
	st := &stalled{httptest.NewRecorder(), make(chan struct{}, 1), make(chan struct{})}
	defer close(st.release)
	go e.h.ServeHTTP(st, httptest.NewRequest("GET", "/v1/validators", nil))
	<-st.started
	done := make(chan int, 1)
	go func() { done <- e.get("/v1/validators").Code }()
	select {
	case c := <-done:
		if c != http.StatusOK {
			t.Fatalf("%d", c)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("a reader that stopped reading holds the route for everyone")
	}
}

func TestValidatorsFailureNotRepeatedAtOnce(t *testing.T) {
	e := stakingEnv(t, Config{})
	e.f.FailNext("Validators", node.ErrNoAnswer)
	if r := e.get("/v1/validators"); r.Code != 503 {
		t.Fatalf("%d", r.Code)
	}
	n := e.f.ValidatorsCalls
	// The node answers again, but a request right behind the failure is not
	// a new build: waiting requests must not each repeat it.
	if r := e.get("/v1/validators"); r.Code != 503 || e.f.ValidatorsCalls != n {
		t.Fatalf("code %d, %d more node calls", r.Code, e.f.ValidatorsCalls-n)
	}
	defer func(d time.Duration) { valFailPause = d }(valFailPause)
	valFailPause = 0
	if r := e.get("/v1/validators"); r.Code != 200 {
		t.Fatalf("after the pause: %d", r.Code)
	}
}

func TestStakingTipMovedDuringReadIsRetried(t *testing.T) {
	e := stakingEnv(t, Config{})
	a := addr(7)
	e.f.SetPositions(a.ByteValue, nil)
	moved := false
	e.f.OnPositions = func() {
		if !moved {
			moved = true
			e.f.AddBlockWith(1, 200, nil)
		}
	}
	calls := e.f.PositionsCalls
	if r := e.get("/v1/accounts/" + hexOf(a.ByteValue[:]) + "/staking"); r.Code != 200 {
		t.Fatalf("%d %s", r.Code, r.Raw)
	}
	if e.f.PositionsCalls-calls != 2 {
		t.Fatalf("read %d time(s): an answer taken across a new block must be read again", e.f.PositionsCalls-calls)
	}
}
