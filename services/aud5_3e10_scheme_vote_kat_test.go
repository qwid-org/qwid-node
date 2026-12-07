package services

import (
	"bytes"
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/stretchr/testify/require"
)

// Stage 3E section 6: a producer never proposes a scheme whose liboqs
// implementation this build cannot check against a known answer (the OV
// variants): the slot keeps the parent's config, and the other slot's vote
// is still tried.
func TestNoVoteForSchemeWithoutVector(t *testing.T) {
	cfg := func(name string, paused bool) []byte {
		c, err := oqs.GenerateEncConfig(name)
		if err != nil {
			t.Skipf("liboqs has no %s: %v", name, err)
		}
		b, err := oqs.GenerateBytesFromParams(name, c.PubKeyLength, c.PrivateKeyLength, c.SignatureLength, paused)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	parent1, parent2 := cfg("Falcon-padded-512", false), cfg("MAYO-2", false)
	last := blocks.Block{BaseBlock: blocks.BaseBlock{BaseHeader: blocks.BaseHeader{Encryption1: parent1, Encryption2: parent2}}}
	adopt := func(vote []byte, primary bool) []byte {
		if len(vote) > 0 {
			return vote
		}
		if primary {
			return parent1
		}
		return parent2
	}

	ov, mldsa := cfg("OV-Is", true), cfg("ML-DSA-44", true)
	if oqs.HasKnownAnswer("OV-Is") || !oqs.HasKnownAnswer("ML-DSA-44") {
		t.Fatal("the test needs OV-Is without a vector and ML-DSA-44 with one")
	}

	e1, e2 := ownSchemeVotes(last, nil, ov, adopt)
	if !bytes.Equal(e1, parent1) || !bytes.Equal(e2, parent2) {
		t.Fatal("an OV spare replacement was proposed")
	}
	e1, e2 = ownSchemeVotes(last, ov, mldsa, adopt)
	if !bytes.Equal(e1, parent1) || !bytes.Equal(e2, mldsa) {
		t.Fatal("dropping the OV primary vote did not leave the spare's vote to be tried")
	}
	// A scheme with a vector is proposed as before; so is a pause of the
	// scheme already in the slot.
	e1, e2 = ownSchemeVotes(last, nil, mldsa, adopt)
	if !bytes.Equal(e1, parent1) || !bytes.Equal(e2, mldsa) {
		t.Fatal("a scheme with a vector was not proposed")
	}
	pause := cfg("Falcon-padded-512", true)
	e1, _ = ownSchemeVotes(last, pause, nil, adopt)
	if !bytes.Equal(e1, pause) {
		t.Fatal("a pause of the primary in force was dropped")
	}
}

// Stage 3E section 6: start-up checks the known answers of the tip's two
// schemes once it installed them; a failure stops the node with its own
// message (install liboqs 0.13.0), never the wipe-the-database prompt.
func TestStartupChecksTipSchemesKnownAnswers(t *testing.T) {
	logger.InitLogger()
	withTempDB(t)
	storeLinkedChain(t, 5, func(int64) bool { return true })

	var checked []string
	old := tipKnownAnswers
	t.Cleanup(func() { tipKnownAnswers = old })
	tipKnownAnswers = func(schemes ...string) error { checked = append(checked, schemes...); return nil }
	require.NoError(t, installTipSchemes(5))
	require.Equal(t, []string{common.SigName(), common.SigName2()}, checked, "the tip's schemes")

	failure := errors.New("this liboqs does not implement MAYO-2 as the pinned release does - install liboqs 0.13.0")
	tipKnownAnswers = func(...string) error { return failure }
	err := installTipSchemes(5)
	require.True(t, errors.Is(err, errLiboqsKnownAnswer), "error %v", err)
	msg, stop := startupStopMessage(err)
	require.True(t, stop, "a failed known answer must stop start-up without the wipe prompt")
	require.Contains(t, msg, "install liboqs 0.13.0")
}
