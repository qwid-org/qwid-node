package common

// SignatureFlag reads a QWID signature's slot flag (stage 3E section 5,
// CRYPTOIMPL-02): a signature is flag || body, the flag exactly 0 (the
// primary slot) or 1 (the secondary). ok is false for an empty signature and
// for any other flag - such a signature is invalid at every site, never read
// as "not primary, so secondary". Every reader of the flag goes through this
// function, so a signature passes all of them or none.
func SignatureFlag(sig []byte) (primary bool, ok bool) {
	if len(sig) < 1 || sig[0] > 1 {
		return false, false
	}
	return sig[0] == 0, true
}
