package blocks

import (
	"fmt"
	"strings"

	"github.com/qwid-org/qwid-node/crypto/oqs"
)

// SchemeVoteRefusal says why a node will not put a vote for scheme name in
// slot primary (true) or the spare (false) into its nonces, nil when it will.
// A vote whose config is not oqs.CanonicalVote - a scheme outside the
// protocol's roster - makes every nonce carrying it invalid on every peer
// (nonceShapeError): the node's peers charge and ban it and it produces
// nothing (review 2026-12-18). A primary must also fit the handshake bounds,
// else no block could ever install it. Node-local: what a block may change is
// decided by checkEncryptionChangeShape.
func SchemeVoteRefusal(name string, primary bool) error {
	if !oqs.ProtocolSchemeAllowed(name) {
		return fmt.Errorf("scheme %q is not on the protocol's list of signature schemes: %s",
			name, strings.Join(oqs.ProtocolSchemes(), ", "))
	}
	cfg, err := oqs.GenerateEncConfig(name)
	if err != nil {
		return fmt.Errorf("scheme %q is not available in this node's liboqs: %v", name, err)
	}
	if primary {
		if err := PrimaryHandshakeBoundRefusal(name, cfg.PubKeyLength, cfg.SignatureLength); err != nil {
			return fmt.Errorf("scheme %q cannot be the primary: %v", name, err)
		}
	}
	return nil
}

// SchemeVoteChoices lists the schemes a vote may name to REPLACE slot primary
// (true) or the spare (false): the protocol's roster this liboqs runs, that
// slot's handshake bound applied, without the two schemes in force (a
// replacement by either is refused). The order is the roster's.
func SchemeVoteChoices(primary bool, inForce1, inForce2 string) []string {
	out := []string{}
	for _, name := range oqs.ProtocolSchemes() {
		if name == inForce1 || name == inForce2 {
			continue
		}
		if SchemeVoteRefusal(name, primary) == nil {
			out = append(out, name)
		}
	}
	return out
}
