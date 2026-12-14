//go:build !qwid256

package networkprofile

const AddressBytes = 20
const PrimarySignature = "Falcon-padded-512"
const ConsensusRules = "v2"
const SpareSignature = "MAYO-2"
const AttestationBudget = 512 << 10
const ChainTagRPC = "CHTG"
