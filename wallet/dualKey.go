package wallet

import (
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
)

// RegisteredKeys is the node's PUBA answer about one identity.
//
// HasPrimary/HasSecondary say whether a key of the CURRENT scheme is
// registered in each slot (what can sign right now); AnyPrimary/AnySecondary
// whether any key at all is, which is what the consensus dual-key rule counts.
type RegisteredKeys struct {
	HasPrimary      bool
	HasSecondary    bool
	AnyPrimary      bool
	AnySecondary    bool
	RecoveryCommit  common.Address // effective recovery commitment, zero if none
	RecoveryPending common.Address // commitment still maturing, zero if none
	SpareCommit     common.Address // spare key address in force, zero if none
	SparePending    common.Address // spare key address still maturing, zero if none
	// Keys lists the addresses of the keys in force (PUBA "addresses"): the
	// hash of each key's bytes with its slot. Comparing an own key's address
	// against it tells "this exact key is registered" apart from "some key of
	// this length is" (HasPrimary/HasSecondary only check the length, and
	// Falcon-512 and Falcon-padded-512 keys share one). In PUBA's order,
	// which is registration order (see NewestKey).
	Keys []RegisteredKey
	// BoundElsewhere lists the key ids, of those the PUBA request named after
	// the identity (PUBAPayload), whose key record names ANOTHER identity -
	// in force or voided (stage 2B, KEYS-01): consensus registers such a key
	// for nobody else. Empty from a node that predates the field.
	BoundElsewhere [][common.AddressLength]byte
}

// PUBAPayload is the body of a PUBA request: the identity, then the key ids
// the node should say are bound to another identity (BoundElsewhere).
func PUBAPayload(identity common.Address, keyIDs ...common.Address) []byte {
	b := append([]byte{}, identity.GetBytes()...)
	for _, k := range keyIDs {
		b = append(b, k.GetBytes()...)
	}
	return b
}

// KeyBoundElsewhere reports whether the node named the key id as bound to
// another identity.
func (k RegisteredKeys) KeyBoundElsewhere(id [common.AddressLength]byte) bool {
	for _, b := range k.BoundElsewhere {
		if b == id {
			return true
		}
	}
	return false
}

// RegisteredKey is one key in force: its address and slot.
type RegisteredKey struct {
	Address [common.AddressLength]byte
	Primary bool
}

// HasKey reports whether the key with address addr is registered in force in
// the given slot.
func (k RegisteredKeys) HasKey(addr [common.AddressLength]byte, primary bool) bool {
	for _, r := range k.Keys {
		if r.Address == addr && r.Primary == primary {
			return true
		}
	}
	return false
}

// NewestKey returns the address of the last key in force of the given slot.
// PUBA lists the identity's keys in registration order (every registration
// appends to the address list, blocks.StorePubKeyInPatriciaTrie), and the node verifies
// a transaction that carries no key with the newest key of its slot and
// length (pubkeys.LoadPubKeyWithPrimaryOfLengthAsOf walks the list from its
// end).
func (k RegisteredKeys) NewestKey(primary bool) ([common.AddressLength]byte, bool) {
	for i := len(k.Keys) - 1; i >= 0; i-- {
		if k.Keys[i].Primary == primary {
			return k.Keys[i].Address, true
		}
	}
	return [common.AddressLength]byte{}, false
}

// ParsePUBA reads the node's PUBA reply. A reply carrying a non-empty
// "error" field - the node could not read its key registry (AUD5-3A) - is an
// error, never "no keys": read as no keys, a wallet would plan an opening for
// an opened account.
func ParsePUBA(reply []byte) (RegisteredKeys, error) {
	var resp struct {
		Error        string `json:"error"`
		HasPrimary   bool   `json:"hasPrimary"`
		HasSecondary bool   `json:"hasSecondary"`
		Addresses    []struct {
			Address string `json:"address"`
			Primary bool   `json:"primary"`
		} `json:"addresses"`
		RecoveryCommit  string   `json:"recoveryCommit"`
		RecoveryPending string   `json:"recoveryPending"`
		SpareCommit     string   `json:"spareCommit"`
		SparePending    string   `json:"sparePending"`
		BoundElsewhere  []string `json:"boundElsewhere"`
	}
	if err := json.Unmarshal(reply, &resp); err != nil {
		return RegisteredKeys{}, err
	}
	if resp.Error != "" {
		return RegisteredKeys{}, fmt.Errorf("node did not answer which keys are registered - try again: %s", resp.Error)
	}
	k := RegisteredKeys{HasPrimary: resp.HasPrimary, HasSecondary: resp.HasSecondary}
	for _, a := range resp.Addresses {
		if b, err := hex.DecodeString(a.Address); err == nil && len(b) == common.AddressLength {
			var rk RegisteredKey
			copy(rk.Address[:], b)
			rk.Primary = a.Primary
			k.Keys = append(k.Keys, rk)
		}
		if a.Primary {
			k.AnyPrimary = true
		} else {
			k.AnySecondary = true
		}
	}
	// A current-scheme key is a key; never report fewer than that.
	k.AnyPrimary = k.AnyPrimary || k.HasPrimary
	k.AnySecondary = k.AnySecondary || k.HasSecondary
	for _, f := range []struct {
		hexv string
		dst  *common.Address
	}{{resp.RecoveryCommit, &k.RecoveryCommit}, {resp.RecoveryPending, &k.RecoveryPending},
		{resp.SpareCommit, &k.SpareCommit}, {resp.SparePending, &k.SparePending}} {
		if f.hexv == "" {
			continue
		}
		b, err := hex.DecodeString(f.hexv)
		if err != nil {
			return RegisteredKeys{}, err
		}
		if err := f.dst.Init(b); err != nil {
			return RegisteredKeys{}, err
		}
	}
	for _, h := range resp.BoundElsewhere {
		b, err := hex.DecodeString(h)
		if err != nil || len(b) != common.AddressLength {
			return RegisteredKeys{}, fmt.Errorf("PUBA boundElsewhere entry %q is no key id", h)
		}
		var id [common.AddressLength]byte
		copy(id[:], b)
		k.BoundElsewhere = append(k.BoundElsewhere, id)
	}
	return k, nil
}

// HasSpareCover mirrors the consensus spare rule: a spare key address
// committed to (in force or maturing), or both slots registered.
func (k RegisteredKeys) HasSpareCover() bool {
	var zero common.Address
	return k.SpareCommit != zero || k.SparePending != zero || (k.AnyPrimary && k.AnySecondary)
}

// HasCommitments reports whether the identity has any commitment yet.
func (k RegisteredKeys) HasCommitments() bool {
	var zero common.Address
	return k.RecoveryCommit != zero || k.RecoveryPending != zero || k.SpareCommit != zero || k.SparePending != zero
}

// TxShape is what SendRefusal judges of a transaction beyond its keys: its
// lock fields and the account policy it carries (stage 2C). The zero value
// is a transaction with neither.
type TxShape struct {
	DeploymentError    error
	LockedAmount       int64
	ReleasePerBlock    int64
	EscrowDelay        int64
	MultiSignNumber    uint8
	MultiSignAddresses [][common.AddressLength]byte
}

func (s TxShape) hasPolicy() bool {
	return s.EscrowDelay != 0 || s.MultiSignNumber != 0 || len(s.MultiSignAddresses) != 0
}

// FieldRefusal mirrors the stage 2C validity rules on a transaction's own
// fields, with the node's words: a lock releases in full within
// common.MaxLockBlocks (account.LockScheduleRefusal), and a policy is
// escrow or multisig with distinct signers its threshold can reach
// (account.PolicyShapeRefusal), riding on no lock.
func (s TxShape) FieldRefusal() string {
	if s.DeploymentError != nil {
		return s.DeploymentError.Error()
	}
	if err := account.LockScheduleRefusal(s.LockedAmount, s.ReleasePerBlock); err != nil {
		return "Lock: " + err.Error()
	}
	if !s.hasPolicy() {
		return ""
	}
	if err := account.PolicyShapeRefusal(s.EscrowDelay, s.MultiSignNumber, s.MultiSignAddresses); err != nil {
		return "Policy: " + err.Error()
	}
	if s.LockedAmount != 0 || s.ReleasePerBlock != 0 {
		return "Policy: a policy rides on no lock"
	}
	return ""
}

// SendRefusal mirrors, for a wallet about to send, the consensus rules a
// transaction can break through its keys and its own fields alone, so the
// operator is told why instead of the node dropping the transaction. It
// returns "" when none applies.
//
//   - Shape (stage 2C, shape: the transaction's lock and policy fields): a
//     lock needs a release per block and releases in full within
//     common.MaxLockBlocks; a policy must be a valid escrow or multisig
//     policy (account.PolicyShapeRefusal).
//
//   - Spare rule: until an identity has a way out of a broken scheme - a
//     commitment to its spare key's address, or both keys registered - it may
//     send only key registrations (amount 0).
//
//   - Paused schemes authorise no new key, except through an opening
//     (stage 2B): consensus checks an opening with the pause flags off, but
//     one signed by a paused scheme's key carries the partner only - a
//     paused scheme sets no recovery commitment (KEYS-02).
//
// commitmentOpt is the OptData of a commitment registration, nil for any
// other transaction; with no key and no commitment registered the
// registration is the account's opening. committedSpare marks the committed
// spare's own pure registration (CommittedSpareRegistration): consensus
// authorises it by the address match, whatever is paused (final fix wave C5).
func SendRefusal(keys RegisteredKeys, carriesKey, pureRegistration, signingPaused bool, commitmentOpt []byte, committedSpare bool, shape TxShape) string {
	if r := shape.FieldRefusal(); r != "" {
		return r
	}
	opening := carriesKey && commitmentOpt != nil && !keys.AnyPrimary && !keys.AnySecondary &&
		len(keys.Keys) == 0 && !keys.HasCommitments()
	if carriesKey && signingPaused && !(committedSpare && pureRegistration) {
		if !opening {
			return "The key that would sign this registration belongs to a PAUSED signature scheme. A paused scheme " +
				"is presumed broken, so it can no longer vouch for a new key; only the identity's other, live key can. " +
				"Without one, wait until the scheme is un-paused."
		}
		if len(commitmentOpt) != common.AddressLength {
			return "This opening is signed by a key of a PAUSED signature scheme, which may not set a recovery " +
				"commitment: send it with the spare key's address only, and set the recovery commitment later with the live key."
		}
	}
	if !keys.HasSpareCover() && !(carriesKey && pureRegistration) {
		return "This identity has no spare yet, so it can send nothing but a key registration. Open the account " +
			"with \"Register key\" (the opening registration, which commits to your spare key's address)."
	}
	return ""
}

// CommittedSpareRegistration reports whether a pure registration (pure: the
// transaction's IsPureRegistration) carrying pk registers exactly the spare
// whose address the identity committed to (in force): the committed spare
// registering itself, which consensus accepts in a paused slot too.
func CommittedSpareRegistration(keys RegisteredKeys, pk common.PubKey, pure bool) bool {
	var zero common.Address
	if !pure || len(pk.GetBytes()) == 0 || keys.SpareCommit == zero {
		return false
	}
	addr, err := common.PubKeyToAddress(pk.GetBytes(), pk.Primary)
	return err == nil && addr == keys.SpareCommit
}
