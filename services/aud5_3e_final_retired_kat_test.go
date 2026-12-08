package services

import (
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/stretchr/testify/require"
)

// Ruling R16: an address reveal verifies under a retired scheme by name and
// the fork gate under the schemes of our block index-1, which may since have
// been replaced - verdicts. So start-up checks the known answers of the
// schemes the chain retired by the tip as well as the two in force; a
// failure stops start-up as a failure of a scheme in force does.
func TestStartupChecksRetiredSchemesKnownAnswers(t *testing.T) {
	logger.InitLogger()
	withTempDB(t)
	storeLinkedChain(t, 5, func(int64) bool { return true })
	const retired = "Falcon-padded-1024"
	require.NoError(t, pubkeys.RecordRetiredScheme(3, retired))

	t.Cleanup(oqs.FailKnownAnswerForTest(retired))
	var stopped error
	t.Cleanup(oqs.SetKnownAnswerFailureHookForTest(func(err error) { stopped = err }))

	err := installTipSchemes(5)
	require.True(t, errors.Is(err, errLiboqsKnownAnswer), "error %v", err)
	var kae *oqs.KnownAnswerError
	require.True(t, errors.As(stopped, &kae), "the stop hook was not called: %v", stopped)
	require.Equal(t, retired, kae.Scheme)
	_, stop := startupStopMessage(err)
	require.True(t, stop)
}

// A retired scheme without a vector warns (memoised: once a process) and
// never stops; a scheme retired above the tip, or never in force, is not
// checked at all (ruling R12 holds).
func TestStartupRetiredSchemeWithoutVectorAndUnrelatedNames(t *testing.T) {
	logger.InitLogger()
	withTempDB(t)
	storeLinkedChain(t, 5, func(int64) bool { return true })
	const noVector = "OV-Is"
	require.False(t, oqs.HasKnownAnswer(noVector))
	require.NoError(t, pubkeys.RecordRetiredScheme(2, noVector))
	require.NoError(t, pubkeys.RecordRetiredScheme(9, "ML-DSA-65")) // above the tip

	var stopped error
	t.Cleanup(oqs.SetKnownAnswerFailureHookForTest(func(err error) { stopped = err }))
	require.NoError(t, installTipSchemes(5))
	require.NoError(t, installTipSchemes(5))
	require.NoError(t, stopped, "a retired scheme without a vector stopped the node")

	var checked []string
	old := tipKnownAnswers
	t.Cleanup(func() { tipKnownAnswers = old })
	tipKnownAnswers = func(schemes ...string) error { checked = append(checked, schemes...); return nil }
	require.NoError(t, installTipSchemes(5))
	require.Equal(t, []string{common.SigName(), common.SigName2(), noVector}, checked,
		"the schemes in force and those retired by the tip, nothing else")
}
