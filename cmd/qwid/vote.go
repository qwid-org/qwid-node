package main

import (
	"fmt"
	"strings"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
)

// voteActions are the scheme votes a node can cast (the web UI's four): the
// spare is never paused on its own - it is usable exactly while the primary
// is paused.
var voteActions = []string{"pause-primary", "unpause-primary", "replace-primary", "replace-spare"}

// votePayload is the body of a VOTE request after the voting account: two
// length-prefixed scheme records, the slot not voted on empty. A pause or
// un-pause names the primary in force (inForce1); a replacement names a
// scheme the node will put into its nonces (blocks.SchemeVoteRefusal) and
// that is not already in force.
func votePayload(action, scheme, inForce1, inForce2 string) ([]byte, error) {
	var name string
	var primary, paused bool
	switch action {
	case "pause-primary", "unpause-primary":
		if scheme != "" {
			return nil, fmt.Errorf("%s names the primary in force (%s); -scheme is for a replacement", action, inForce1)
		}
		name, primary, paused = inForce1, true, action == "pause-primary"
	case "replace-primary", "replace-spare":
		primary = action == "replace-primary"
		if scheme == "" {
			return nil, fmt.Errorf("%s needs -scheme, one of: %s", action, strings.Join(blocks.SchemeVoteChoices(primary, inForce1, inForce2), ", "))
		}
		if scheme == inForce1 || scheme == inForce2 {
			return nil, fmt.Errorf("%s is already in force", scheme)
		}
		name, paused = scheme, true
	default:
		return nil, fmt.Errorf("-action must be one of: %s", strings.Join(voteActions, ", "))
	}
	if err := blocks.SchemeVoteRefusal(name, primary); err != nil {
		return nil, err
	}
	cfg, err := oqs.GenerateEncConfig(name)
	if err != nil {
		return nil, err
	}
	rec, err := oqs.GenerateBytesFromParams(cfg.SigName, cfg.PubKeyLength, cfg.PrivateKeyLength, cfg.SignatureLength, paused)
	if err != nil {
		return nil, err
	}
	if primary {
		return append(common.BytesToLenAndBytes(rec), common.BytesToLenAndBytes(nil)...), nil
	}
	return append(common.BytesToLenAndBytes(nil), common.BytesToLenAndBytes(rec)...), nil
}
