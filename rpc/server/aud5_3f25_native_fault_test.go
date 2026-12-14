package serverrpc

import (
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestNativeFaultAtRPCDispatch(t *testing.T) {
	viewTestTip(t, 0)
	blocks.State.Native().SetCacheSizeForTest(0)
	token := common.Address{ByteValue: [common.AddressLength]byte{4}}
	require.NoError(t, blocks.State.RegisterNewToken(token, "Token", "T", 8, 0))
	require.NoError(t, blocks.PersistState(0)) // ADEX knows persisted tokens only (R4-STATE-02)
	stop := database.FailReadsForTest(common.NativeValueDBPrefix)
	defer stop()
	stak := make([]byte, 21)
	stak[20] = 1
	for _, req := range []struct {
		name string
		body []byte
	}{
		{"ACCT", make([]byte, 20)}, {"ACCS", make([]byte, 20)}, {"STAK", stak}, {"ADEX", append(token.GetBytes(), make([]byte, 20)...)}, {"SHIS", append(make([]byte, 28), 1, 0)},
	} {
		var reply []byte
		safeDispatch(req.name, &reply, func() { dispatch(req.name, req.body, &reply) })
		require.Contains(t, string(reply), "error", req.name)
	}
	var reply []byte
	safeDispatch("VALS", &reply, func() { dispatch("VALS", nil, &reply) })
	require.True(t, len(reply) > 0 && reply[0] == '{', "VALS reads the delegated mirror")
}
