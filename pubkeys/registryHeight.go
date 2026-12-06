package pubkeys

import (
	"bytes"
	"fmt"
	"math"
	"sort"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
)

// The historical key registry (S3-06). The registry itself - the key records
// and each identity's address list - only ever holds the CURRENT set of keys.
// Next to it, every key registered by a block carries the height of that
// block, and the *AsOf readers below answer "which keys existed after block
// asOf". Block application reads the registry as of the parent block, which
// makes a verdict independent of
//   - registrations of the block being applied (ProcessBlockPubKey runs
//     between the check and apply passes, so the two passes saw different
//     registries), and
//   - a registration that outlived the apply attempt that wrote it.
// Those differences used to be papered over by skipping the key checks while
// syncing, a mode any peer can force on a node (S2-03).

// NoHeightLimit makes an *AsOf reader see every registered key: admission and
// gossip verify against the registry as it is now.
const NoHeightLimit int64 = math.MaxInt64

func registrationHeightKey(derived []byte) []byte {
	return append(append([]byte{}, common.PubKeyRegistrationHeightDBPrefix[:]...), derived...)
}

// StoreRegistrationHeight records that the key deriving `derived` was
// registered by the block at `height`, on its own authority (never voided).
func StoreRegistrationHeight(derived common.Address, height int64) error {
	return StoreRegistration(derived, height, 0)
}

// Voucher slots of a registration record (stage 2B, KEYS-13): 0 = never
// voidable, 1 = vouched for by a signature of slot 1 (the primary), 2 = by a
// signature of slot 2 (the spare). The same numbers are the bits of a scheme
// break's slot mask: a break voids a vouched key only when its voucher's slot
// is among the broken ones.
const (
	NotVoidable byte = 0
	Slot1       byte = 1
	Slot2       byte = 2
	BothSlots   byte = Slot1 | Slot2
)

// StoreRegistration records the block that registered the key deriving
// `derived` and the slot of the signature that vouched for it: a key that
// joined its identity on the strength of ANOTHER key's signature is worth
// exactly as much as that signature (see VoidedAsOf). The record is the
// height (8 bytes) followed, for a vouched key, by one byte: voucherSlot
// (Slot1 or Slot2). NotVoidable writes the height alone.
func StoreRegistration(derived common.Address, height int64, voucherSlot byte) error {
	if voucherSlot > Slot2 {
		return fmt.Errorf("voucher slot %d is neither 1 nor 2", voucherSlot)
	}
	rec := common.GetByteInt64(height)
	if voucherSlot != NotVoidable {
		rec = append(rec, voucherSlot)
	}
	return database.MainDB.Put(registrationHeightKey(derived.GetBytes()), rec)
}

// RegistrationRecord is the raw record of a key, nil without one; a rewind
// puts it back with RestoreRegistrationRecord.
func RegistrationRecord(derived common.Address) []byte {
	b, err := database.MainDB.Get(registrationHeightKey(derived.GetBytes()))
	if err != nil || (len(b) != 8 && len(b) != 9) {
		return nil
	}
	return b
}

func RestoreRegistrationRecord(derived common.Address, rec []byte) error {
	return database.MainDB.Put(registrationHeightKey(derived.GetBytes()), rec)
}

// DeleteRegistrationHeight drops the record when a rewind unregisters the key.
func DeleteRegistrationHeight(derived common.Address) error {
	return database.MainDB.Delete(registrationHeightKey(derived.GetBytes()))
}

// registration reads a key's record: its height and the slot of the
// signature that vouched for it (NotVoidable for a key on its own authority
// or without a record). Every voidability test goes through here: a slot of
// 1 or 2 is voidable.
func registration(derived []byte) (height int64, voucherSlot byte) {
	b, err := database.MainDB.Get(registrationHeightKey(derived))
	if err != nil || (len(b) != 8 && len(b) != 9) {
		return 0, NotVoidable
	}
	if len(b) == 9 && (b[8] == Slot1 || b[8] == Slot2) {
		voucherSlot = b[8]
	}
	return common.GetInt64FromByte(b[:8]), voucherSlot
}

// VoucherSlot is the slot of the signature that vouched for the key deriving
// `derived`, NotVoidable for a key that stands on its own authority.
func VoucherSlot(derived []byte) byte {
	_, slot := registration(derived)
	return slot
}

// RegistrationHeight returns the height of the block that registered the key
// deriving `derived`. A key without a record - a genesis key, or one stored
// before this index existed - counts as registered at height 0.
func RegistrationHeight(derived []byte) int64 {
	h, _ := registration(derived)
	return h
}

// Scheme breaks (P-01, KEYS-13). The blocks that marked a signature scheme
// as broken, ascending by height, in one record of 9-byte entries: height (8)
// followed by the mask of the slots the block broke (Slot1: a pause of the
// live primary, Slot2: a replacement of the spare, BothSlots: an unreadable
// configuration).

type schemeBreak struct {
	height int64
	slots  byte
}

const schemeBreakEntryLen = 9

func schemeBreaks() []schemeBreak {
	b, err := database.MainDB.Get(common.SchemeBreaksDBPrefix[:])
	if err != nil || len(b)%schemeBreakEntryLen != 0 {
		return nil
	}
	bs := make([]schemeBreak, 0, len(b)/schemeBreakEntryLen)
	for i := 0; i < len(b); i += schemeBreakEntryLen {
		bs = append(bs, schemeBreak{common.GetInt64FromByte(b[i : i+8]), b[i+8]})
	}
	return bs
}

func storeSchemeBreaks(bs []schemeBreak) error {
	b := make([]byte, 0, schemeBreakEntryLen*len(bs))
	for _, e := range bs {
		b = append(b, common.GetByteInt64(e.height)...)
		b = append(b, e.slots)
	}
	return database.MainDB.Put(common.SchemeBreaksDBPrefix[:], b)
}

// RecordSchemeBreak notes that the block at `height` marked the schemes of
// `slots` (a mask of Slot1 and Slot2) as broken. Applying the same block
// again changes nothing.
func RecordSchemeBreak(height int64, slots byte) error {
	if slots == 0 || slots&^BothSlots != 0 {
		return fmt.Errorf("scheme break at %d with slot mask %d", height, slots)
	}
	bs := schemeBreaks()
	i := sort.Search(len(bs), func(i int) bool { return bs[i].height >= height })
	if i < len(bs) && bs[i].height == height {
		if bs[i].slots|slots == bs[i].slots {
			return nil
		}
		bs[i].slots |= slots
		return storeSchemeBreaks(bs)
	}
	bs = append(bs, schemeBreak{})
	copy(bs[i+1:], bs[i:])
	bs[i] = schemeBreak{height, slots}
	return storeSchemeBreaks(bs)
}

// DropSchemeBreaksAbove forgets the breaks of rewound blocks.
func DropSchemeBreaksAbove(target int64) error {
	bs := schemeBreaks()
	i := sort.Search(len(bs), func(i int) bool { return bs[i].height > target })
	if i == len(bs) {
		return nil
	}
	return storeSchemeBreaks(bs[:i])
}

// Retired schemes (P-08): the signature schemes this chain replaced, with the
// height of the replacing block, in one record of height(8) ‖ LB(name)
// entries in block order.

type retiredScheme struct {
	height int64
	name   string
}

func retiredSchemes() []retiredScheme {
	b, err := database.MainDB.Get(common.RetiredSchemesDBPrefix[:])
	if err != nil {
		return nil
	}
	var out []retiredScheme
	for len(b) >= 8 {
		h := common.GetInt64FromByte(b[:8])
		name, rest, err := common.BytesWithLenToBytes(b[8:])
		if err != nil {
			return out
		}
		out = append(out, retiredScheme{h, string(name)})
		b = rest
	}
	return out
}

func storeRetiredSchemes(rs []retiredScheme) error {
	var b []byte
	for _, r := range rs {
		b = append(b, common.GetByteInt64(r.height)...)
		b = append(b, common.BytesToLenAndBytes([]byte(r.name))...)
	}
	return database.MainDB.Put(common.RetiredSchemesDBPrefix[:], b)
}

// RecordRetiredScheme notes that the block at `height` replaced the scheme
// `name`. Applying the same block again changes nothing.
func RecordRetiredScheme(height int64, name string) error {
	rs := retiredSchemes()
	for _, r := range rs {
		if r.height == height && r.name == name {
			return nil
		}
	}
	rs = append(rs, retiredScheme{height, name})
	sort.SliceStable(rs, func(i, j int) bool { return rs[i].height < rs[j].height })
	return storeRetiredSchemes(rs)
}

// DropRetiredSchemesAbove forgets the replacements of rewound blocks.
func DropRetiredSchemesAbove(target int64) error {
	rs := retiredSchemes()
	kept := rs[:0]
	for _, r := range rs {
		if r.height <= target {
			kept = append(kept, r)
		}
	}
	if len(kept) == len(rs) {
		return nil
	}
	return storeRetiredSchemes(kept)
}

// SchemeRetiredAsOf reports whether the chain had replaced the scheme `name`
// by block asOf.
func SchemeRetiredAsOf(name string, asOf int64) bool {
	for _, r := range retiredSchemes() {
		if r.name == name && r.height <= asOf {
			return true
		}
	}
	return false
}

// voidedBy reports whether a key registered at regHeight, vouched for by a
// signature of voucherSlot, is void as of block asOf: some block in
// [regHeight, regHeight+maturity), no later than asOf, marked the voucher's
// slot as broken. The rule is the one unmatured commitments get
// (account.VoidPendingRecoveryCommits): the signature that authorised the key
// may have been forged with the scheme that then turned out to be broken. A
// break of the OTHER slot says nothing about that signature (KEYS-13): a
// replacement of the spare must not void the primary keys the live primary
// vouched for. A key on its own authority (NotVoidable) is never void.
func voidedBy(breaks []schemeBreak, regHeight int64, voucherSlot byte, asOf int64) bool {
	if voucherSlot == NotVoidable {
		return false
	}
	for _, b := range breaks {
		if b.slots&voucherSlot != 0 && b.height >= regHeight &&
			b.height < regHeight+common.RecoveryCommitMaturityBlocks && b.height <= asOf {
			return true
		}
	}
	return false
}

// VoidedAsOf reports whether the key deriving `derived` was voided by a
// scheme break at or before block asOf. A voided key stays in its identity's
// address list - so the registry as of earlier blocks is unchanged and a
// rewind needs nothing put back - but no *AsOf reader returns it.
func VoidedAsOf(derived []byte, asOf int64) bool {
	h, slot := registration(derived)
	return voidedBy(schemeBreaks(), h, slot, asOf)
}

// SurvivesBreakAt reports whether the key would still stand if the block at
// breakHeight marked the schemes of brokenSlots as broken.
func SurvivesBreakAt(derived []byte, breakHeight int64, brokenSlots byte) bool {
	h, slot := registration(derived)
	return !voidedBy([]schemeBreak{{breakHeight, brokenSlots}}, h, slot, breakHeight)
}

// RegisteredAsOf reports whether the key deriving `derived` was registered by
// block asOf or earlier and not voided by then. NoHeightLimit asks about now.
func RegisteredAsOf(derived []byte, asOf int64) bool {
	h, slot := registration(derived)
	if asOf != NoHeightLimit && h > asOf {
		return false
	}
	return !voidedBy(schemeBreaks(), h, slot, asOf)
}

// IsRegisteredUnder reports whether `derived` is in mainAddress's address
// list - the authoritative membership test. (FindAddressForMainAddress
// compares the raw address against hashed trie leaves and never matches.)
func IsRegisteredUnder(mainAddress, derived common.Address) bool {
	addrs, err := LoadAddresses(mainAddress)
	if err != nil {
		return false
	}
	for _, a := range addrs {
		if bytes.Equal(a.GetBytes(), derived.GetBytes()) {
			return true
		}
	}
	return false
}

// LoadAddressesAsOf is LoadAddresses limited to keys registered by block asOf
// or earlier and not voided by then (with NoHeightLimit: the keys in force
// now - LoadAddresses itself also lists voided ones). An identity with no key by then reports "key not found", like
// one that never registered.
func LoadAddressesAsOf(mainAddress common.Address, asOf int64) ([]common.Address, error) {
	addrs, err := LoadAddresses(mainAddress)
	if err != nil {
		return addrs, err
	}
	kept := make([]common.Address, 0, len(addrs))
	for _, a := range addrs {
		if RegisteredAsOf(a.GetBytes(), asOf) {
			kept = append(kept, a)
		}
	}
	if len(kept) == 0 {
		return nil, fmt.Errorf("key not found")
	}
	return kept, nil
}

// LoadPubKeyAsOf is LoadPubKey limited to keys registered by block asOf or
// earlier.
func LoadPubKeyAsOf(a []byte, asOf int64) (common.PubKey, error) {
	if !RegisteredAsOf(a, asOf) {
		return common.PubKey{}, fmt.Errorf("key not registered as of height %d", asOf)
	}
	return LoadPubKey(a)
}

// LoadPubKeyWithPrimaryAsOf is LoadPubKeyWithPrimary limited to keys
// registered by block asOf or earlier.
func LoadPubKeyWithPrimaryAsOf(mainAddress common.Address, primary bool, asOf int64) (common.PubKey, error) {
	addresses, err := LoadAddressesAsOf(mainAddress, asOf)
	if err != nil {
		return common.PubKey{}, err
	}
	for i := len(addresses) - 1; i >= 0; i-- {
		if addresses[i].Primary == primary {
			return LoadPubKey(addresses[i].GetBytes())
		}
	}
	return common.PubKey{}, fmt.Errorf("no pubkey found")
}

// LoadPubKeyWithPrimaryOfLengthAsOf is LoadPubKeyWithPrimaryOfLength limited
// to keys registered by block asOf or earlier.
func LoadPubKeyWithPrimaryOfLengthAsOf(mainAddress common.Address, primary bool, length int, asOf int64) (common.PubKey, error) {
	addresses, err := LoadAddressesAsOf(mainAddress, asOf)
	if err != nil {
		return common.PubKey{}, err
	}
	for i := len(addresses) - 1; i >= 0; i-- {
		addr := addresses[i]
		if addr.Primary != primary {
			continue
		}
		pkm, err := LoadPubKey(addr.GetBytes())
		if err != nil {
			continue
		}
		if len(pkm.GetBytes()) == length {
			return pkm, nil
		}
	}
	return common.PubKey{}, fmt.Errorf("no pubkey of length %d found", length)
}

// HasKeySurvivingBreakAt reports whether mainAddress held, as of block asOf, a
// key of the given slot and length that a break of the schemes of brokenSlots
// at breakHeight would not void - a key it can still sign with after that
// block.
func HasKeySurvivingBreakAt(mainAddress common.Address, primary bool, length int, asOf, breakHeight int64, brokenSlots byte) bool {
	addresses, err := LoadAddressesAsOf(mainAddress, asOf)
	if err != nil {
		return false
	}
	for _, addr := range addresses {
		if addr.Primary != primary || !SurvivesBreakAt(addr.GetBytes(), breakHeight, brokenSlots) {
			continue
		}
		if pkm, err := LoadPubKey(addr.GetBytes()); err == nil && len(pkm.GetBytes()) == length {
			return true
		}
	}
	return false
}

// HasOperatorKeysAsOf reports whether mainAddress had both a primary and a
// secondary key registered by block asOf or earlier - the requirement for
// operational staking.
func HasOperatorKeysAsOf(mainAddress common.Address, asOf int64) bool {
	addrs, err := LoadAddressesAsOf(mainAddress, asOf)
	if err != nil {
		return false
	}
	hasPrimary, hasSecondary := false, false
	for _, a := range addrs {
		if a.Primary {
			hasPrimary = true
		} else {
			hasSecondary = true
		}
	}
	return hasPrimary && hasSecondary
}

// SecondFactorKeysAsOf returns the keys of mainAddress that may make its
// second signature as of asOf (audit 2026-11-14): in the given slot and of the
// given length, in force, and either not voidable - the key deriving the
// identity, a committed spare, a recovered key - or registered at least
// common.SecondFactorKeyAgeBlocks before asOf.
func SecondFactorKeysAsOf(mainAddress common.Address, primary bool, length int, asOf int64) []common.PubKey {
	addrs, err := LoadAddressesAsOf(mainAddress, asOf)
	if err != nil {
		return nil
	}
	var out []common.PubKey
	for _, a := range addrs {
		if a.Primary != primary {
			continue
		}
		h, slot := registration(a.GetBytes())
		if slot != NotVoidable && h > asOf-common.SecondFactorKeyAgeBlocks {
			continue
		}
		if pk, err := LoadPubKey(a.GetBytes()); err == nil && len(pk.GetBytes()) == length {
			out = append(out, pk)
		}
	}
	return out
}

// BoundElsewhereAsOf reports whether the key deriving `derived` is bound, as
// of block asOf, to an identity other than `identity`: it has a key record
// naming that identity, voided by a break or not (stage 2B, KEYS-01, design
// section 4). A record never moves (takeover is gone): it is written when the
// key is first registered and deleted only by a rewind of that registration.
// So "as of asOf" is "first registered by asOf", read from the registration
// record's height; with no registration record (genesis) the height is 0.
// The one record whose height moves is a voided key registered again by its
// own identity, which takes the new height: asked about a height between the
// two registrations, this answers false although the key was bound
// throughout. Precondition, which makes that harmless: asOf is NoHeightLimit
// or the height the registry stands at. No consensus path reads below the
// registry's height - only block application calls it with a height, the
// parent's, which is the registry's own - so the answer is always about the
// current record.
func BoundElsewhereAsOf(derived, identity common.Address, asOf int64) bool {
	pk, err := LoadPubKey(derived.GetBytes())
	if err != nil || bytes.Equal(pk.MainAddress.GetBytes(), identity.GetBytes()) {
		return false
	}
	return asOf == NoHeightLimit || RegistrationHeight(derived.GetBytes()) <= asOf
}
