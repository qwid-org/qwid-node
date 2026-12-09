package services

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/stretchr/testify/require"
)

func TestStartupConsistencyRejectsBlockWithoutPersistBatch(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	withTempDB(t)

	// Heights 0..9 fully committed; height 10 written without its marker.
	storeLinkedChain(t, 10, func(h int64) bool { return h < 10 })
	_, kept := account.TotalsAt(10)
	require.False(t, kept)

	require.Error(t, checkBlockConsistency(10),
		"a height whose persist batch never landed must not be accepted")
	require.NoError(t, checkBlockConsistency(9),
		"the last fully committed height must remain a valid tip")
}
