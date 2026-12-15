package pubkeys

import (
	"bytes"
	"errors"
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

// Slot masks (stage 2B, KEYS-13). A registration record carries the mask of
// the slots whose break voids the key: 0 = never voidable; otherwise the slot
// of the signature that vouched for it (1 the primary, 2 the spare), together
// with the mask the vouching key inherits while that key is itself young and
// voidable (InheritedSlots). A scheme break carries the mask of the slots it
// broke. A break voids a key when the two masks meet.
const (
	NotVoidable byte = 0
	Slot1       byte = 1
	Slot2       byte = 2
	BothSlots   byte = Slot1 | Slot2
)

// StoreRegistration records the block that registered the key deriving
// `derived` and the mask of the slots whose break voids it: a key that
// joined its identity on the strength of ANOTHER key's signature is worth
// exactly as much as that signature - and as the key that made it (see
// VoidedAsOf). The record is the height (8 bytes) followed, for a voidable
// key, by one byte: the mask (1, 2 or 3). NotVoidable writes the height
// alone.
func StoreRegistration(derived common.Address, height int64, slots byte) error {
	if slots&^BothSlots != 0 {
		return fmt.Errorf("slot mask %d is not one of 0..3", slots)
	}
	rec := common.GetByteInt64(height)
	if slots != NotVoidable {
		rec = append(rec, slots)
	}
	return database.MainDB.Put(registrationHeightKey(derived.GetBytes()), rec)
}

// RegistrationRecord is the raw record of a key, (nil, nil) without one; a
// rewind puts it back with RestoreRegistrationRecord. A failed read, or a
// record that does not decode, is ErrRegistryRead.
func RegistrationRecord(derived common.Address) ([]byte, error) {
	b, found, err := readRegistration(derived.GetBytes())
	if err != nil || !found {
		return nil, err
	}
	return b, nil
}

func RestoreRegistrationRecord(derived common.Address, rec []byte) error {
	return database.MainDB.Put(registrationHeightKey(derived.GetBytes()), rec)
}

// DeleteRegistrationHeight drops the record when a rewind unregisters the key.
func DeleteRegistrationHeight(derived common.Address) error {
	return database.MainDB.Delete(registrationHeightKey(derived.GetBytes()))
}

// readRegistration reads and checks the raw record of a key: the height (8
// bytes), followed for a voidable key by its mask (one byte, 1..3). Anything
// else stored there is undecodable - an error, no longer "a genesis key,
// never voidable" (AUD5-3A-1).
func readRegistration(derived []byte) (rec []byte, found bool, err error) {
	b, found, err := database.MainDB.GetOptional(registrationHeightKey(derived))
	if err != nil {
		return nil, false, readError(fmt.Sprintf("registration record of %x", derived), err)
	}
	if !found {
		return nil, false, nil
	}
	if len(b) != 8 && len(b) != 9 {
		return nil, false, readError(fmt.Sprintf("registration record of %x", derived),
			fmt.Errorf("%d bytes, not 8 or 9", len(b)))
	}
	if len(b) == 9 && (b[8] == NotVoidable || b[8]&^BothSlots != 0) {
		return nil, false, readError(fmt.Sprintf("registration record of %x", derived),
			fmt.Errorf("slot mask %d is not one of 1..3", b[8]))
	}
	return b, true, nil
}

// registration reads a key's record: its height and the mask of the slots
// whose break voids it (NotVoidable for a key on its own authority or
// without a record). Every voidability test goes through here: any non-zero
// mask is voidable.
func registration(derived []byte) (height int64, slots byte, err error) {
	b, found, err := readRegistration(derived)
	if err != nil || !found {
		return 0, NotVoidable, err
	}
	if len(b) == 9 {
		slots = b[8]
	}
	return common.GetInt64FromByte(b[:8]), slots, nil
}

// VoucherSlots is the mask of the slots whose break voids the key deriving
// `derived`, NotVoidable for a key that stands on its own authority.
func VoucherSlots(derived []byte) (byte, error) {
	_, slots, err := registration(derived)
	return slots, err
}

// InheritedSlots is the mask a key vouched for at `height` by the key
// deriving `voucher` inherits from it (KEYS-13): the voucher's own mask when
// the voucher is voidable and was registered less than
// RecoveryCommitMaturityBlocks before `height`, otherwise nothing. Without
// it, a forger of one slot vouches a key in through that slot and uses the
// new key, of the other slot, to vouch a third one, which a break of the
// forged slot would not void. A matured or non-voidable voucher passes on
// nothing: its own signature is all the new key stands on.
func InheritedSlots(voucher []byte, height int64) (byte, error) {
	h, slots, err := registration(voucher)
	if err != nil {
		return NotVoidable, err
	}
	if slots == NotVoidable || height-h >= common.RecoveryCommitMaturityBlocks {
		return NotVoidable, nil
	}
	return slots, nil
}

// RegistrationHeight returns the height of the block that registered the key
// deriving `derived`. A key without a record - a genesis key, or one stored
// before this index existed - counts as registered at height 0.
func RegistrationHeight(derived []byte) (int64, error) {
	h, _, err := registration(derived)
	return h, err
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

// schemeBreaks reads the record; none stored is no break.
func schemeBreaks() ([]schemeBreak, error) {
	b, found, err := database.MainDB.GetOptional(common.SchemeBreaksDBPrefix[:])
	if err != nil {
		return nil, readError("scheme breaks", err)
	}
	if !found {
		return nil, nil
	}
	if len(b)%schemeBreakEntryLen != 0 {
		return nil, readError("scheme breaks", fmt.Errorf("%d bytes, not a multiple of %d", len(b), schemeBreakEntryLen))
	}
	bs := make([]schemeBreak, 0, len(b)/schemeBreakEntryLen)
	for i := 0; i < len(b); i += schemeBreakEntryLen {
		bs = append(bs, schemeBreak{common.GetInt64FromByte(b[i : i+8]), b[i+8]})
	}
	return bs, nil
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
// again changes nothing. A failed read of the record writes nothing
// (ErrRegistryRead): rewriting it from an empty read would erase every
// earlier break.
func RecordSchemeBreak(height int64, slots byte) error {
	if slots == 0 || slots&^BothSlots != 0 {
		return fmt.Errorf("scheme break at %d with slot mask %d", height, slots)
	}
	bs, err := schemeBreaks()
	if err != nil {
		return err
	}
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

// DropSchemeBreaksAbove forgets the breaks of rewound blocks; a failed read
// writes nothing.
func DropSchemeBreaksAbove(target int64) error {
	bs, err := schemeBreaks()
	if err != nil {
		return err
	}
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

// retiredSchemes reads the record; none stored is no retired scheme. A
// record with a broken entry or trailing bytes is undecodable.
func retiredSchemes() ([]retiredScheme, error) {
	b, found, err := database.MainDB.GetOptional(common.RetiredSchemesDBPrefix[:])
	if err != nil {
		return nil, readError("retired schemes", err)
	}
	if !found {
		return nil, nil
	}
	var out []retiredScheme
	for len(b) > 0 {
		if len(b) < 8 {
			return nil, readError("retired schemes", fmt.Errorf("%d trailing bytes", len(b)))
		}
		h := common.GetInt64FromByte(b[:8])
		name, rest, err := common.BytesWithLenToBytes(b[8:])
		if err != nil {
			return nil, readError("retired schemes", err)
		}
		out = append(out, retiredScheme{h, string(name)})
		b = rest
	}
	return out, nil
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
// `name`. Applying the same block again changes nothing. A failed read
// writes nothing.
func RecordRetiredScheme(height int64, name string) error {
	rs, err := retiredSchemes()
	if err != nil {
		return err
	}
	for _, r := range rs {
		if r.height == height && r.name == name {
			return nil
		}
	}
	rs = append(rs, retiredScheme{height, name})
	sort.SliceStable(rs, func(i, j int) bool { return rs[i].height < rs[j].height })
	return storeRetiredSchemes(rs)
}

// DropRetiredSchemesAbove forgets the replacements of rewound blocks; a
// failed read writes nothing.
func DropRetiredSchemesAbove(target int64) error {
	rs, err := retiredSchemes()
	if err != nil {
		return err
	}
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

// RetiredSchemeNamesAsOf lists, in block order, the schemes the chain had
// replaced by block asOf (stage 3E section 8b: a replacement may not bring
// back the public-key length of any of them).
func RetiredSchemeNamesAsOf(asOf int64) ([]string, error) {
	rs, err := retiredSchemes()
	if err != nil {
		return nil, err
	}
	var names []string
	for _, r := range rs {
		if r.height <= asOf {
			names = append(names, r.name)
		}
	}
	return names, nil
}

// Scheme changes (stage 3E section 7): every block that changed a
// signature-scheme slot, ascending by height, in one record of 9-byte
// entries: height (8) followed by the kind of the change. Unlike PB and PS it
// also holds the un-pause, which a spare replacement is spaced after.
const (
	SchemeChangePausePrimary   byte = 1 // a pause of the live primary
	SchemeChangeReplacePrimary byte = 2 // a replacement of the (paused) primary
	SchemeChangeUnpausePrimary byte = 3 // an un-pause of the primary
	SchemeChangeReplaceSpare   byte = 4 // a replacement of the spare
)

type schemeChange struct {
	height int64
	kind   byte
}

const schemeChangeEntryLen = 9

func validSchemeChangeKind(kind byte) bool {
	return kind >= SchemeChangePausePrimary && kind <= SchemeChangeReplaceSpare
}

// schemeChanges reads the record; none stored is no change. A length not a
// multiple of 9, or a kind outside 1..4, is undecodable.
func schemeChanges() ([]schemeChange, error) {
	b, found, err := database.MainDB.GetOptional(common.SchemeChangesDBPrefix[:])
	if err != nil {
		return nil, readError("scheme changes", err)
	}
	if !found {
		return nil, nil
	}
	if len(b)%schemeChangeEntryLen != 0 {
		return nil, readError("scheme changes", fmt.Errorf("%d bytes, not a multiple of %d", len(b), schemeChangeEntryLen))
	}
	cs := make([]schemeChange, 0, len(b)/schemeChangeEntryLen)
	for i := 0; i < len(b); i += schemeChangeEntryLen {
		c := schemeChange{common.GetInt64FromByte(b[i : i+8]), b[i+8]}
		if !validSchemeChangeKind(c.kind) {
			return nil, readError("scheme changes", fmt.Errorf("entry at height %d has the kind %d", c.height, c.kind))
		}
		cs = append(cs, c)
	}
	return cs, nil
}

func storeSchemeChanges(cs []schemeChange) error {
	b := make([]byte, 0, schemeChangeEntryLen*len(cs))
	for _, c := range cs {
		b = append(b, common.GetByteInt64(c.height)...)
		b = append(b, c.kind)
	}
	return database.MainDB.Put(common.SchemeChangesDBPrefix[:], b)
}

// RecordSchemeChange notes that the block at `height` changed a scheme slot
// in the way `kind` says. A block changes at most one slot, so a height holds
// one entry: applying the same block again changes nothing, another kind at
// that height replaces it. A failed read of the record writes nothing
// (ErrRegistryRead): rewriting it from an empty read would erase every
// earlier change. No journal entry: rewinds cut it by height
// (DropSchemeChangesAbove), as PB and PS.
func RecordSchemeChange(height int64, kind byte) error {
	if !validSchemeChangeKind(kind) {
		return fmt.Errorf("scheme change at %d of kind %d", height, kind)
	}
	cs, err := schemeChanges()
	if err != nil {
		return err
	}
	i := sort.Search(len(cs), func(i int) bool { return cs[i].height >= height })
	if i < len(cs) && cs[i].height == height {
		if cs[i].kind == kind {
			return nil
		}
		cs[i].kind = kind
		return storeSchemeChanges(cs)
	}
	cs = append(cs, schemeChange{})
	copy(cs[i+1:], cs[i:])
	cs[i] = schemeChange{height, kind}
	return storeSchemeChanges(cs)
}

// DropSchemeChangesAbove forgets the changes of rewound blocks; a failed
// read writes nothing.
func DropSchemeChangesAbove(target int64) error {
	cs, err := schemeChanges()
	if err != nil {
		return err
	}
	i := sort.Search(len(cs), func(i int) bool { return cs[i].height > target })
	if i == len(cs) {
		return nil
	}
	return storeSchemeChanges(cs[:i])
}

// LastSchemeChangeAsOf is the height of the latest scheme change of any slot
// at or below block asOf, 0 when there is none (the genesis schemes are no
// change).
func LastSchemeChangeAsOf(asOf int64) (int64, error) {
	cs, err := schemeChanges()
	if err != nil {
		return 0, err
	}
	i := sort.Search(len(cs), func(i int) bool { return cs[i].height > asOf })
	if i == 0 {
		return 0, nil
	}
	return cs[i-1].height, nil
}

// SchemeRecordsReadable reads the scheme-break, retired-scheme and
// scheme-change records and returns ErrRegistryRead when any cannot be read
// or decoded: a rewind checks all three before it drops entries from any, so
// a failed read leaves them untouched.
func SchemeRecordsReadable() error {
	if _, err := schemeBreaks(); err != nil {
		return err
	}
	if _, err := retiredSchemes(); err != nil {
		return err
	}
	_, err := schemeChanges()
	return err
}

// SchemeRetiredAsOf reports whether the chain had replaced the scheme `name`
// by block asOf.
func SchemeRetiredAsOf(name string, asOf int64) (bool, error) {
	rs, err := retiredSchemes()
	if err != nil {
		return false, err
	}
	for _, r := range rs {
		if r.name == name && r.height <= asOf {
			return true, nil
		}
	}
	return false, nil
}

// voidedBy reports whether a key registered at regHeight with the slot mask
// `slots` is void as of block asOf: some block in [regHeight,
// regHeight+maturity), no later than asOf, broke a slot of the mask. The rule is the one unmatured commitments get
// (account.VoidPendingRecoveryCommits): the signature that authorised the key
// may have been forged with the scheme that then turned out to be broken. A
// break of the OTHER slot says nothing about that signature (KEYS-13): a
// replacement of the spare must not void the primary keys the live primary
// vouched for. A key on its own authority (NotVoidable) is never void.
func voidedBy(breaks []schemeBreak, regHeight int64, slots byte, asOf int64) bool {
	if slots == NotVoidable {
		return false
	}
	for _, b := range breaks {
		if b.slots&slots != 0 && b.height >= regHeight &&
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
func VoidedAsOf(derived []byte, asOf int64) (bool, error) {
	h, slot, err := registration(derived)
	if err != nil {
		return false, err
	}
	breaks, err := schemeBreaks()
	if err != nil {
		return false, err
	}
	return voidedBy(breaks, h, slot, asOf), nil
}

// SurvivesBreakAt reports whether the key would still stand if the block at
// breakHeight marked the schemes of brokenSlots as broken.
func SurvivesBreakAt(derived []byte, breakHeight int64, brokenSlots byte) (bool, error) {
	h, slot, err := registration(derived)
	if err != nil {
		return false, err
	}
	return !voidedBy([]schemeBreak{{breakHeight, brokenSlots}}, h, slot, breakHeight), nil
}

// RegisteredAsOf reports whether the key deriving `derived` was registered by
// block asOf or earlier and not voided by then. NoHeightLimit asks about now.
func RegisteredAsOf(derived []byte, asOf int64) (bool, error) {
	h, slot, err := registration(derived)
	if err != nil {
		return false, err
	}
	// The breaks are read before the height test, as they always were: a
	// failed read of them is an error whatever the key.
	breaks, err := schemeBreaks()
	if err != nil {
		return false, err
	}
	if asOf != NoHeightLimit && h > asOf {
		return false, nil
	}
	return !voidedBy(breaks, h, slot, asOf), nil
}

// IsRegisteredUnder reports whether `derived` is in mainAddress's address
// list - the authoritative membership test. (FindAddressForMainAddress
// compares the raw address against hashed trie leaves and never matches.)
// An identity without a list is (false, nil).
func IsRegisteredUnder(mainAddress, derived common.Address) (bool, error) {
	addrs, err := LoadAddresses(mainAddress)
	if errors.Is(err, ErrKeyNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, a := range addrs {
		if bytes.Equal(a.GetBytes(), derived.GetBytes()) {
			return true, nil
		}
	}
	return false, nil
}

// LoadAddressesAsOf is LoadAddresses limited to keys registered by block asOf
// or earlier and not voided by then (with NoHeightLimit: the keys in force
// now - LoadAddresses itself also lists voided ones). An identity with no key
// by then reports ErrKeyNotFound, like one that never registered.
func LoadAddressesAsOf(mainAddress common.Address, asOf int64) ([]common.Address, error) {
	addrs, err := LoadAddresses(mainAddress)
	if err != nil {
		return nil, err
	}
	kept := make([]common.Address, 0, len(addrs))
	for _, a := range addrs {
		ok, err := RegisteredAsOf(a.GetBytes(), asOf)
		if err != nil {
			return nil, err
		}
		if ok {
			kept = append(kept, a)
		}
	}
	if len(kept) == 0 {
		return nil, ErrKeyNotFound
	}
	return kept, nil
}

// LoadPubKeyAsOf is LoadPubKey limited to keys registered by block asOf or
// earlier.
func LoadPubKeyAsOf(a []byte, asOf int64) (common.PubKey, error) {
	ok, err := RegisteredAsOf(a, asOf)
	if err != nil {
		return common.PubKey{}, err
	}
	if !ok {
		return common.PubKey{}, fmt.Errorf("key not registered as of height %d: %w", asOf, ErrKeyNotFound)
	}
	return LoadPubKey(a)
}

// LoadPubKeyWithPrimaryAsOf is the newest key of mainAddress, registered by
// block asOf or earlier, that sits in the slot `primary` AND is of the
// scheme `scheme` - the scheme that slot runs for the operation being judged
// (audit 2026-12-15): the slot alone also matches a key of a scheme the
// chain has since replaced in that slot. A listed key whose record cannot be
// read is an error, never skipped for an older one.
func LoadPubKeyWithPrimaryAsOf(mainAddress common.Address, primary bool, scheme string, asOf int64) (common.PubKey, error) {
	addresses, err := LoadAddressesAsOf(mainAddress, asOf)
	if err != nil {
		return common.PubKey{}, err
	}
	for i := len(addresses) - 1; i >= 0; i-- {
		if addresses[i].Primary != primary {
			continue
		}
		pkm, err := LoadPubKey(addresses[i].GetBytes())
		if errors.Is(err, ErrRegistryRead) {
			return common.PubKey{}, err
		}
		if err == nil && pkm.Scheme == scheme {
			return pkm, nil
		}
	}
	return common.PubKey{}, fmt.Errorf("no %s key found in that slot: %w", scheme, ErrKeyNotFound)
}

// LoadPubKeyOfSchemeAsOf is the newest key of the signature scheme `scheme`
// registered for mainAddress by block asOf or earlier. A key is of a scheme
// by the NAME its record carries (protocol 3G-1), never by its length: two
// schemes of one key length are two sets of keys. After a scheme change an
// account holds keys of the old and the new scheme; a signature made under
// the superseded one (an oracle proof verified against the config at its own
// signing height) still finds the key it was made with. A listed key whose
// record cannot be read is an error, never skipped for an older one
// (AUD5-3A-1).
func LoadPubKeyOfSchemeAsOf(mainAddress common.Address, scheme string, asOf int64) (common.PubKey, error) {
	addresses, err := LoadAddressesAsOf(mainAddress, asOf)
	if err != nil {
		return common.PubKey{}, err
	}
	for i := len(addresses) - 1; i >= 0; i-- {
		pkm, err := LoadPubKey(addresses[i].GetBytes())
		if errors.Is(err, ErrRegistryRead) {
			return common.PubKey{}, err
		}
		if err != nil {
			continue
		}
		if pkm.Scheme == scheme {
			return pkm, nil
		}
	}
	return common.PubKey{}, fmt.Errorf("no %s key found: %w", scheme, ErrKeyNotFound)
}

// HasKeySurvivingBreakAt reports whether mainAddress held, as of block asOf, a
// key of the scheme `scheme` that a break of the schemes of brokenSlots at
// breakHeight would not void - a key it can still sign with after that block.
func HasKeySurvivingBreakAt(mainAddress common.Address, scheme string, asOf, breakHeight int64, brokenSlots byte) (bool, error) {
	addresses, err := LoadAddressesAsOf(mainAddress, asOf)
	if errors.Is(err, ErrKeyNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, addr := range addresses {
		survives, err := SurvivesBreakAt(addr.GetBytes(), breakHeight, brokenSlots)
		if err != nil {
			return false, err
		}
		if !survives {
			continue
		}
		pkm, err := LoadPubKey(addr.GetBytes())
		if errors.Is(err, ErrRegistryRead) {
			return false, err
		}
		if err == nil && pkm.Scheme == scheme {
			return true, nil
		}
	}
	return false, nil
}

// HasOperatorKeysAsOf reports whether mainAddress had, registered by block
// asOf or earlier, a key in the primary slot of the scheme sigName and a key
// in the secondary slot of the scheme sigName2 - the schemes the two slots
// run as of the judged block. It is the requirement for operational staking
// and the "both keys" arm of the spare rule. A key of a scheme the chain
// replaced in its slot does not count (audit 2026-12-15, consensus): after a
// spare replacement B -> C the old B key stays listed as a secondary key,
// and its holder cannot sign under C.
func HasOperatorKeysAsOf(mainAddress common.Address, sigName, sigName2 string, asOf int64) (bool, error) {
	addrs, err := LoadAddressesAsOf(mainAddress, asOf)
	if errors.Is(err, ErrKeyNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	hasPrimary, hasSecondary := false, false
	for _, a := range addrs {
		if (a.Primary && hasPrimary) || (!a.Primary && hasSecondary) {
			continue
		}
		pk, err := LoadPubKey(a.GetBytes())
		if errors.Is(err, ErrRegistryRead) {
			return false, err
		}
		if err != nil {
			continue
		}
		if a.Primary && pk.Scheme == sigName {
			hasPrimary = true
		} else if !a.Primary && pk.Scheme == sigName2 {
			hasSecondary = true
		}
		if hasPrimary && hasSecondary {
			return true, nil
		}
	}
	return false, nil
}

// SecondFactorKeysAsOf returns the keys of mainAddress that may make its
// second signature as of asOf (audit 2026-11-14): of the scheme `scheme`, in
// force, and either not voidable - the key deriving the identity, a committed
// spare, a recovered key - or registered at least
// common.SecondFactorKeyAgeBlocks before asOf. None is (nil, nil).
func SecondFactorKeysAsOf(mainAddress common.Address, scheme string, asOf int64) ([]common.PubKey, error) {
	addrs, err := LoadAddressesAsOf(mainAddress, asOf)
	if errors.Is(err, ErrKeyNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []common.PubKey
	for _, a := range addrs {
		pk, err := LoadPubKey(a.GetBytes())
		if errors.Is(err, ErrRegistryRead) {
			return nil, err
		}
		if err != nil || pk.Scheme != scheme {
			continue
		}
		h, slot, err := registration(a.GetBytes())
		if err != nil {
			return nil, err
		}
		if slot != NotVoidable && h > asOf-common.SecondFactorKeyAgeBlocks {
			continue
		}
		out = append(out, pk)
	}
	return out, nil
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
// current record. A key without a record is (false, nil).
func BoundElsewhereAsOf(derived, identity common.Address, asOf int64) (bool, error) {
	pk, err := LoadPubKey(derived.GetBytes())
	if errors.Is(err, ErrKeyNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if bytes.Equal(pk.MainAddress.GetBytes(), identity.GetBytes()) {
		return false, nil
	}
	if asOf == NoHeightLimit {
		return true, nil
	}
	h, err := RegistrationHeight(derived.GetBytes())
	if err != nil {
		return false, err
	}
	return h <= asOf, nil
}
