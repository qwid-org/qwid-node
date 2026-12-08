//go:build qwid_assert

package serverrpc

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/stretchr/testify/require"
)

func TestLockOrder(t *testing.T) {
	logger.InitLogger()
	viewTestTip(t, 0)
	c := wiredchain.New(t)
	parent := c.Tip
	child := c.Seal(t, parent)
	h := parent.GetHeader().Height
	view, err := json.Marshal(blocks.PasiveFunction{Address: c.X.Addr, Height: h})
	require.NoError(t, err)
	cursor := make([]byte, 23)
	cursor[0], cursor[21] = 1, 10
	requests := []struct {
		name string
		body []byte
	}{
		{"ACCT", c.X.Addr.GetBytes()}, {"ACCS", c.X.Addr.GetBytes()}, {"VALS", nil},
		{"ADEX", append(c.Op.Addr.GetBytes(), c.X.Addr.GetBytes()...)}, {"STKR", cursor}, {"VIEW", view},
	}
	stop := make(chan struct{})
	var readers sync.WaitGroup
	defer func() { close(stop); readers.Wait() }()
	for _, req := range requests {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				var reply []byte
				err := blocks.GuardLocalFault(func() { dispatch(req.name, req.body, &reply) })
				if err != nil && !strings.Contains(err.Error(), "native state moved during read") {
					t.Errorf("%s: %v", req.name, err)
					return
				}
			}
		}()
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		_, err := wiredchain.ApplyLive(t, child, parent)
		require.NoError(t, err)
		common.BlockMutex.Lock()
		account.SetBalance(c.X.Addr.ByteValue, 1)
		discardErr := blocks.RewindState(h + 1)
		rewindErr := blocks.RewindState(h)
		common.SetHeight(h)
		common.BlockMutex.Unlock()
		require.NoError(t, discardErr)
		require.NoError(t, rewindErr)
		if time.Now().After(deadline) {
			break
		}
	}
}
