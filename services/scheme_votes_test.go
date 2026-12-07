package services

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
)

// KEYS-13: a block changes at most one signature-scheme slot, so a producer
// voting for both a pause of the primary and a spare replacement proposes
// the pause alone; the spare's vote is adopted only when the primary's
// changes nothing.
func TestOwnSchemeVotesProposeAtMostOneChange(t *testing.T) {
	parent1, parent2 := []byte("primary-live"), []byte("spare")
	pause, replace := []byte("primary-paused"), []byte("spare-replaced")
	last := blocks.Block{BaseBlock: blocks.BaseBlock{BaseHeader: blocks.BaseHeader{Encryption1: parent1, Encryption2: parent2}}}

	cases := []struct {
		name          string
		acceptPrimary bool
		acceptSpare   bool
		want1, want2  []byte
	}{
		{"both voted and authorised: the pause wins", true, true, pause, parent2},
		{"the pause refused: the replacement goes in", false, true, parent1, replace},
		{"only the pause authorised", true, false, pause, parent2},
		{"neither authorised", false, false, parent1, parent2},
	}
	for _, c := range cases {
		var tried []bool
		adopt := func(vote []byte, primary bool) []byte {
			tried = append(tried, primary)
			if primary {
				if c.acceptPrimary {
					return vote
				}
				return parent1
			}
			if c.acceptSpare {
				return vote
			}
			return parent2
		}
		e1, e2 := ownSchemeVotes(last, pause, replace, adopt)
		if !bytes.Equal(e1, c.want1) || !bytes.Equal(e2, c.want2) {
			t.Errorf("%s: header slots %q, %q; want %q, %q", c.name, e1, e2, c.want1, c.want2)
		}
		if c.acceptPrimary && len(tried) != 1 {
			t.Errorf("%s: the spare vote was tried next to an adopted primary change", c.name)
		}
	}
}
