package pubkeys

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/internal/testhome"
)

// TestMain binds the registry to a throw-away database: the package's tests
// write and read the key registry, and must not touch HOME. (RocksDB's memory
// environment cannot open a database here - "GetAbsolutePath" is not
// implemented - so the database lives in a temporary directory.)
func TestMain(m *testing.M) {
	os.Exit(runWithTempRegistry(m))
}

func runWithTempRegistry(m *testing.M) int {
	dir, err := os.MkdirTemp("", "qwid-pubkeys-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "cannot create a database directory:", err)
		return 1
	}
	defer os.RemoveAll(dir)
	db, err := (&database.BlockchainDB{}).InitPermanent(filepath.Join(dir, "blockchain"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "cannot open a database:", err)
		return 1
	}
	defer db.Close()
	database.MainDB = db
	GlobalMerkleTree = &MerkleTree{DB: db}
	return testhome.Run(m)
}

// The AUD5-3A-1 fixture. Identity I holds
//   - keyA, primary, registered at 100 on a slot-1 signature (voidable, PR
//     record of 9 bytes), voided by the slot-1 break at 150;
//   - keyB, secondary, registered at 50 on its own authority (8 bytes).
//
// The scheme "OLD" was retired at 120.
const (
	fxRegA     int64 = 100
	fxRegB     int64 = 50
	fxBreak    int64 = 150
	fxRetired  int64 = 120
	fxOldName        = "OLD-SCHEME"
	fxPrimLen        = 40
	fxSecLen         = 60
	fxPrimName       = "SCH-PRIMARY"
	fxSecName        = "SCH-SECONDARY"
	fxIdentity       = 0x11
)

type registryFixture struct {
	id, other  common.Address
	keyA, keyB common.PubKey
	fresh      common.Address // an identity with nothing registered
	unknownKey common.Address // a key id without any record
}

func fxAddress(b byte) common.Address {
	var a common.Address
	for i := range a.ByteValue {
		a.ByteValue[i] = b
	}
	return a
}

func fxKey(t *testing.T, id common.Address, fill byte, primary bool, n int) common.PubKey {
	t.Helper()
	kb := bytes.Repeat([]byte{fill}, n)
	scheme := fxSecName
	if primary {
		scheme = fxPrimName
	}
	derived, err := common.KeyID(scheme, kb)
	if err != nil {
		t.Fatal(err)
	}
	derived.Primary = primary
	return common.PubKey{ByteValue: kb, Scheme: scheme, Address: derived, MainAddress: id, Primary: primary}
}

func fxStoreKey(t *testing.T, pk common.PubKey) {
	t.Helper()
	b, err := json.Marshal(pk)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.MainDB.Put(append(append([]byte{}, common.PubKeyMarshalDBPrefix[:]...), pk.Address.GetBytes()...), b); err != nil {
		t.Fatal(err)
	}
	InvalidatePubKeyCache(pk.Address.GetBytes())
	if err := AddPubKeyToAddress(pk, pk.MainAddress); err != nil {
		t.Fatal(err)
	}
}

// newRegistryFixture empties the registry and writes the fixture.
func newRegistryFixture(t *testing.T) registryFixture {
	t.Helper()
	for _, p := range [][2]byte{common.PubKeyMarshalDBPrefix, common.PubKeyBytesMerkleTrieDBPrefix,
		common.PubKeyMerkleTrieDBPrefix, common.PubKeyRootHashMerkleTreeDBPrefix,
		common.PubKeyRegistrationHeightDBPrefix, common.SchemeBreaksDBPrefix, common.RetiredSchemesDBPrefix,
		common.SchemeChangesDBPrefix} {
		keys, err := database.MainDB.LoadAllKeys(p[:])
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range keys {
			if err := database.MainDB.Delete(k); err != nil {
				t.Fatal(err)
			}
		}
	}
	fx := registryFixture{id: fxAddress(fxIdentity), other: fxAddress(0x22), fresh: fxAddress(0x33)}
	fx.keyA = fxKey(t, fx.id, 0xA1, true, fxPrimLen)
	fx.keyB = fxKey(t, fx.id, 0xB2, false, fxSecLen)
	fx.unknownKey = fxKey(t, fx.fresh, 0xC3, true, fxPrimLen).Address
	fxStoreKey(t, fx.keyA)
	fxStoreKey(t, fx.keyB)
	if err := StoreRegistration(fx.keyA.Address, fxRegA, Slot1); err != nil {
		t.Fatal(err)
	}
	if err := StoreRegistration(fx.keyB.Address, fxRegB, NotVoidable); err != nil {
		t.Fatal(err)
	}
	if err := RecordSchemeBreak(fxBreak, Slot1); err != nil {
		t.Fatal(err)
	}
	if err := RecordRetiredScheme(fxRetired, fxOldName); err != nil {
		t.Fatal(err)
	}
	if err := RecordSchemeChange(fxRetired, SchemeChangeReplacePrimary); err != nil {
		t.Fatal(err)
	}
	return fx
}

func dropPubKeyCache() {
	pubKeyCacheMu.Lock()
	pubKeyCache = map[string]common.PubKey{}
	pubKeyCacheBytes = 0
	pubKeyCacheGen++
	pubKeyCacheMu.Unlock()
}

func TestRegistrationRecordThreeWay(t *testing.T) {
	fx := newRegistryFixture(t)

	rec, err := RegistrationRecord(fx.unknownKey)
	if err != nil || rec != nil {
		t.Fatalf("absent record: (%x, %v), want (nil, nil)", rec, err)
	}
	rec, err = RegistrationRecord(fx.keyA.Address)
	if err != nil || len(rec) != 9 || common.GetInt64FromByte(rec[:8]) != fxRegA || rec[8] != Slot1 {
		t.Fatalf("keyA record: (%x, %v)", rec, err)
	}
	rec, err = RegistrationRecord(fx.keyB.Address)
	if err != nil || len(rec) != 8 || common.GetInt64FromByte(rec) != fxRegB {
		t.Fatalf("keyB record: (%x, %v)", rec, err)
	}

	restore := database.FailReadsForTest(common.PubKeyRegistrationHeightDBPrefix)
	rec, err = RegistrationRecord(fx.keyA.Address)
	restore()
	if !errors.Is(err, ErrRegistryRead) || rec != nil {
		t.Fatalf("PR fault: (%x, %v), want ErrRegistryRead", rec, err)
	}

	// A record that exists but cannot be decoded is an error, no longer
	// "genesis, never voidable".
	for _, bad := range [][]byte{
		make([]byte, 7),
		append(common.GetByteInt64(5), 4),
		append(common.GetByteInt64(5), 0),
		make([]byte, 10),
	} {
		key := append(append([]byte{}, common.PubKeyRegistrationHeightDBPrefix[:]...), fx.keyA.Address.GetBytes()...)
		if err := database.MainDB.Put(key, bad); err != nil {
			t.Fatal(err)
		}
		if rec, err := RegistrationRecord(fx.keyA.Address); !errors.Is(err, ErrRegistryRead) || rec != nil {
			t.Fatalf("malformed record %x: (%x, %v), want ErrRegistryRead", bad, rec, err)
		}
		if v, err := VoidedAsOf(fx.keyA.Address.GetBytes(), fxBreak); !errors.Is(err, ErrRegistryRead) || v {
			t.Fatalf("malformed record %x: VoidedAsOf = (%v, %v), want ErrRegistryRead", bad, v, err)
		}
		if ok, err := RegisteredAsOf(fx.keyA.Address.GetBytes(), NoHeightLimit); !errors.Is(err, ErrRegistryRead) || ok {
			t.Fatalf("malformed record %x: RegisteredAsOf = (%v, %v), want ErrRegistryRead", bad, ok, err)
		}
	}
}

// A malformed PB or PS record is an error too.
func TestMalformedBreakAndRetiredRecordsAreErrors(t *testing.T) {
	fx := newRegistryFixture(t)
	if err := database.MainDB.Put(common.SchemeBreaksDBPrefix[:], make([]byte, 10)); err != nil {
		t.Fatal(err)
	}
	if v, err := VoidedAsOf(fx.keyA.Address.GetBytes(), fxBreak); !errors.Is(err, ErrRegistryRead) || v {
		t.Fatalf("malformed PB: VoidedAsOf = (%v, %v)", v, err)
	}
	if err := RecordSchemeBreak(fxBreak+1, Slot2); !errors.Is(err, ErrRegistryRead) {
		t.Fatalf("malformed PB: RecordSchemeBreak = %v", err)
	}
	for _, bad := range [][]byte{
		append(common.GetByteInt64(5), 0, 0, 0, 9, 'x'),                                            // LB says 9 bytes, 1 follows
		append(append(common.GetByteInt64(5), common.BytesToLenAndBytes([]byte("A"))...), 1, 2, 3), // trailing bytes
	} {
		if err := database.MainDB.Put(common.RetiredSchemesDBPrefix[:], bad); err != nil {
			t.Fatal(err)
		}
		if r, err := SchemeRetiredAsOf("A", NoHeightLimit); !errors.Is(err, ErrRegistryRead) || r {
			t.Fatalf("malformed PS %x: SchemeRetiredAsOf = (%v, %v)", bad, r, err)
		}
	}
}

// readerCall is one reader with its answer reduced to "zero" or not.
type readerCall struct {
	name string
	call func(fx registryFixture) (zero bool, err error)
}

func pkZero(pk common.PubKey) bool { return len(pk.GetBytes()) == 0 }

func readersOf(prefix [2]byte) []readerCall {
	a := func(fx registryFixture) []byte { return fx.keyA.Address.GetBytes() }
	pr := []readerCall{
		{"RegistrationRecord", func(fx registryFixture) (bool, error) {
			r, err := RegistrationRecord(fx.keyA.Address)
			return r == nil, err
		}},
		{"VoucherSlots", func(fx registryFixture) (bool, error) { s, err := VoucherSlots(a(fx)); return s == 0, err }},
		{"InheritedSlots", func(fx registryFixture) (bool, error) {
			s, err := InheritedSlots(a(fx), fxRegA+1)
			return s == 0, err
		}},
		{"RegistrationHeight", func(fx registryFixture) (bool, error) { h, err := RegistrationHeight(a(fx)); return h == 0, err }},
		{"SurvivesBreakAt", func(fx registryFixture) (bool, error) {
			ok, err := SurvivesBreakAt(a(fx), fxRegA+1, Slot2)
			return !ok, err
		}},
		{"BoundElsewhereAsOf(height)", func(fx registryFixture) (bool, error) {
			b, err := BoundElsewhereAsOf(fx.keyA.Address, fx.other, fxRegA+1)
			return !b, err
		}},
	}
	pb := []readerCall{
		{"VoidedAsOf(voided key)", func(fx registryFixture) (bool, error) { v, err := VoidedAsOf(a(fx), fxBreak); return !v, err }},
		{"VoidedAsOf(not voidable)", func(fx registryFixture) (bool, error) {
			v, err := VoidedAsOf(fx.keyB.Address.GetBytes(), fxBreak)
			return !v, err
		}},
		{"LoadAddressesAsOf(after the break)", func(fx registryFixture) (bool, error) {
			as, err := LoadAddressesAsOf(fx.id, fxBreak)
			return as == nil, err
		}},
	}
	both := []readerCall{
		{"RegisteredAsOf", func(fx registryFixture) (bool, error) {
			ok, err := RegisteredAsOf(a(fx), fxRegA+1)
			return !ok, err
		}},
		{"RegisteredAsOf(now)", func(fx registryFixture) (bool, error) {
			ok, err := RegisteredAsOf(fx.keyB.Address.GetBytes(), NoHeightLimit)
			return !ok, err
		}},
		{"LoadAddressesAsOf", func(fx registryFixture) (bool, error) {
			as, err := LoadAddressesAsOf(fx.id, fxRegA+1)
			return as == nil, err
		}},
		{"LoadPubKeyAsOf", func(fx registryFixture) (bool, error) {
			pk, err := LoadPubKeyAsOf(a(fx), fxRegA+1)
			return pkZero(pk), err
		}},
		{"LoadPubKeyWithPrimaryAsOf", func(fx registryFixture) (bool, error) {
			pk, err := LoadPubKeyWithPrimaryAsOf(fx.id, false, fxSecName, fxRegA+1)
			return pkZero(pk), err
		}},
		{"LoadPubKeyOfSchemeAsOf", func(fx registryFixture) (bool, error) {
			pk, err := LoadPubKeyOfSchemeAsOf(fx.id, fxPrimName, fxRegA+1)
			return pkZero(pk), err
		}},
		{"LoadPubKeyWithPrimary", func(fx registryFixture) (bool, error) {
			pk, err := LoadPubKeyWithPrimary(fx.id, false)
			return pkZero(pk), err
		}},
		{"HasKeySurvivingBreakAt", func(fx registryFixture) (bool, error) {
			ok, err := HasKeySurvivingBreakAt(fx.id, fxPrimName, fxRegA+1, fxRegA+2, Slot2)
			return !ok, err
		}},
		{"HasOperatorKeysAsOf", func(fx registryFixture) (bool, error) {
			ok, err := HasOperatorKeysAsOf(fx.id, fxPrimName, fxSecName, fxRegA+1)
			return !ok, err
		}},
		{"SecondFactorKeysAsOf", func(fx registryFixture) (bool, error) {
			ks, err := SecondFactorKeysAsOf(fx.id, fxSecName, fxRegA+1)
			return ks == nil, err
		}},
	}
	ps := []readerCall{
		{"SchemeRetiredAsOf", func(fx registryFixture) (bool, error) {
			r, err := SchemeRetiredAsOf(fxOldName, NoHeightLimit)
			return !r, err
		}},
	}
	pc := []readerCall{
		{"LastSchemeChangeAsOf", func(fx registryFixture) (bool, error) {
			c, err := LastSchemeChangeAsOf(NoHeightLimit)
			return c == 0, err
		}},
		{"SchemeRecordsReadable", func(fx registryFixture) (bool, error) { return true, SchemeRecordsReadable() }},
	}
	pm := []readerCall{
		{"LoadPubKey", func(fx registryFixture) (bool, error) { pk, err := LoadPubKey(a(fx)); return pkZero(pk), err }},
		{"LoadPubKeyAsOf", both[3].call},
		{"LoadPubKeyWithPrimaryAsOf", both[4].call},
		{"LoadPubKeyOfSchemeAsOf", both[5].call},
		{"LoadPubKeyWithPrimary", both[6].call},
		{"HasKeySurvivingBreakAt", both[7].call},
		{"SecondFactorKeysAsOf", both[9].call},
		{"BoundElsewhereAsOf", func(fx registryFixture) (bool, error) {
			b, err := BoundElsewhereAsOf(fx.keyA.Address, fx.other, NoHeightLimit)
			return !b, err
		}},
		{"KeyListsNameTheirOwner", func(fx registryFixture) (bool, error) { return true, KeyListsNameTheirOwner() }},
	}
	bk := append([]readerCall{
		{"LoadAddresses", func(fx registryFixture) (bool, error) { as, err := LoadAddresses(fx.id); return as == nil, err }},
		{"IsRegisteredUnder", func(fx registryFixture) (bool, error) {
			ok, err := IsRegisteredUnder(fx.id, fx.keyB.Address)
			return !ok, err
		}},
		{"KeyListsNameTheirOwner", pm[len(pm)-1].call},
		both[2], // LoadAddressesAsOf; LoadPubKeyAsOf (both[3]) reads no list
	}, both[4:]...)
	switch prefix {
	case common.PubKeyRegistrationHeightDBPrefix:
		return append(pr, both...)
	case common.SchemeBreaksDBPrefix:
		return append(pb, both...)
	case common.RetiredSchemesDBPrefix:
		return ps
	case common.SchemeChangesDBPrefix:
		return pc
	case common.PubKeyMarshalDBPrefix:
		return pm
	case common.PubKeyBytesMerkleTrieDBPrefix:
		return bk
	}
	return nil
}

// TestReadersNeverAnswerOnReadFault: with a read of the registry failing, no
// reader answers - it returns ErrRegistryRead and a zero answer. Before
// AUD5-3A-1 a failed PB read made a voided key in force again, and a failed PR
// read made every key a height-0, never-voidable one.
func TestReadersNeverAnswerOnReadFault(t *testing.T) {
	fx := newRegistryFixture(t)
	for _, prefix := range [][2]byte{
		common.PubKeyRegistrationHeightDBPrefix,
		common.SchemeBreaksDBPrefix,
		common.RetiredSchemesDBPrefix,
		common.SchemeChangesDBPrefix,
		common.PubKeyMarshalDBPrefix,
		common.PubKeyBytesMerkleTrieDBPrefix,
	} {
		calls := readersOf(prefix)
		if len(calls) == 0 {
			t.Fatalf("no readers listed for %s", prefix)
		}
		for _, c := range calls {
			t.Run(string(prefix[:])+"/"+c.name, func(t *testing.T) {
				dropPubKeyCache()
				restore := database.FailReadsForTest(prefix)
				zero, err := c.call(fx)
				restore()
				if !errors.Is(err, ErrRegistryRead) {
					t.Fatalf("err = %v, want ErrRegistryRead", err)
				}
				if !errors.Is(err, database.ErrInjectedReadFault) {
					t.Fatalf("err = %v does not carry the read error", err)
				}
				if !zero {
					t.Fatal("answered alongside the error")
				}
			})
		}
	}
}

// TestAbsentIsNotAnError: "not found" stays an ordinary answer - genesis and
// fresh identities depend on it.
func TestAbsentIsNotAnError(t *testing.T) {
	fx := newRegistryFixture(t)
	if as, err := LoadAddresses(fx.fresh); !errors.Is(err, ErrKeyNotFound) || errors.Is(err, ErrRegistryRead) || as != nil {
		t.Fatalf("LoadAddresses(fresh) = (%v, %v)", as, err)
	}
	if err := func() error { _, err := LoadAddresses(fx.fresh); return err }(); err.Error() != "key not found" {
		t.Fatalf("LoadAddresses(fresh) text = %q, want the old %q", err.Error(), "key not found")
	}
	if as, err := LoadAddressesAsOf(fx.fresh, NoHeightLimit); !errors.Is(err, ErrKeyNotFound) || errors.Is(err, ErrRegistryRead) || as != nil {
		t.Fatalf("LoadAddressesAsOf(fresh) = (%v, %v)", as, err)
	}
	// Keys exist, none by then.
	if as, err := LoadAddressesAsOf(fx.id, fxRegB-1); !errors.Is(err, ErrKeyNotFound) || errors.Is(err, ErrRegistryRead) || as != nil {
		t.Fatalf("LoadAddressesAsOf(id, before any key) = (%v, %v)", as, err)
	}
	if _, err := LoadPubKey(fx.unknownKey.GetBytes()); !errors.Is(err, ErrKeyNotFound) || errors.Is(err, ErrRegistryRead) {
		t.Fatalf("LoadPubKey(unknown) err = %v", err)
	}
	if _, err := LoadPubKeyAsOf(fx.unknownKey.GetBytes(), NoHeightLimit); !errors.Is(err, ErrKeyNotFound) || errors.Is(err, ErrRegistryRead) {
		t.Fatalf("LoadPubKeyAsOf(unknown) err = %v", err)
	}
	if _, err := LoadPubKeyWithPrimaryAsOf(fx.fresh, true, fxPrimName, NoHeightLimit); !errors.Is(err, ErrKeyNotFound) || errors.Is(err, ErrRegistryRead) {
		t.Fatalf("LoadPubKeyWithPrimaryAsOf(fresh) err = %v", err)
	}
	if _, err := LoadPubKeyOfSchemeAsOf(fx.id, "SCH-OTHER", NoHeightLimit); !errors.Is(err, ErrKeyNotFound) || errors.Is(err, ErrRegistryRead) {
		t.Fatalf("LoadPubKeyOfSchemeAsOf(no such scheme) err = %v", err)
	}
	if ok, err := IsRegisteredUnder(fx.fresh, fx.unknownKey); ok || err != nil {
		t.Fatalf("IsRegisteredUnder(fresh) = (%v, %v)", ok, err)
	}
	if ok, err := HasOperatorKeysAsOf(fx.fresh, fxPrimName, fxSecName, NoHeightLimit); ok || err != nil {
		t.Fatalf("HasOperatorKeysAsOf(fresh) = (%v, %v)", ok, err)
	}
	if ok, err := HasKeySurvivingBreakAt(fx.fresh, fxPrimName, NoHeightLimit, 1, Slot1); ok || err != nil {
		t.Fatalf("HasKeySurvivingBreakAt(fresh) = (%v, %v)", ok, err)
	}
	if b, err := BoundElsewhereAsOf(fx.unknownKey, fx.id, NoHeightLimit); b || err != nil {
		t.Fatalf("BoundElsewhereAsOf(unknown key) = (%v, %v)", b, err)
	}
	if ks, err := SecondFactorKeysAsOf(fx.fresh, fxSecName, NoHeightLimit); ks != nil || err != nil {
		t.Fatalf("SecondFactorKeysAsOf(fresh) = (%v, %v)", ks, err)
	}
	if h, err := RegistrationHeight(fx.unknownKey.GetBytes()); h != 0 || err != nil {
		t.Fatalf("RegistrationHeight(no record) = (%d, %v)", h, err)
	}
	if s, err := VoucherSlots(fx.unknownKey.GetBytes()); s != NotVoidable || err != nil {
		t.Fatalf("VoucherSlots(no record) = (%d, %v)", s, err)
	}
	if v, err := VoidedAsOf(fx.unknownKey.GetBytes(), NoHeightLimit); v || err != nil {
		t.Fatalf("VoidedAsOf(no record) = (%v, %v)", v, err)
	}
	if ok, err := RegisteredAsOf(fx.unknownKey.GetBytes(), 0); !ok || err != nil {
		t.Fatalf("RegisteredAsOf(no record, 0) = (%v, %v): a key without a record counts as height 0", ok, err)
	}
	// No PB and no PS record at all.
	for _, k := range [][]byte{common.SchemeBreaksDBPrefix[:], common.RetiredSchemesDBPrefix[:]} {
		if err := database.MainDB.Delete(k); err != nil {
			t.Fatal(err)
		}
	}
	if r, err := SchemeRetiredAsOf(fxOldName, NoHeightLimit); r || err != nil {
		t.Fatalf("SchemeRetiredAsOf without a record = (%v, %v)", r, err)
	}
	if v, err := VoidedAsOf(fx.keyA.Address.GetBytes(), fxBreak); v || err != nil {
		t.Fatalf("VoidedAsOf without breaks = (%v, %v)", v, err)
	}
}

func addrsEqual(got []common.Address, want ...common.PubKey) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if !bytes.Equal(got[i].GetBytes(), want[i].Address.GetBytes()) {
			return false
		}
	}
	return true
}

// TestAnswersUnchangedOnSuccessfulReads pins the answers the readers gave
// before AUD5-3A-1 on the fixture (voided, matured, not voidable, retired).
func TestAnswersUnchangedOnSuccessfulReads(t *testing.T) {
	fx := newRegistryFixture(t)
	a, b := fx.keyA.Address.GetBytes(), fx.keyB.Address.GetBytes()
	mat := common.RecoveryCommitMaturityBlocks
	must := func(what string, got, want bool, err error) {
		t.Helper()
		if err != nil || got != want {
			t.Fatalf("%s = (%v, %v), want %v", what, got, err, want)
		}
	}
	v, err := VoidedAsOf(a, fxBreak-1)
	must("VoidedAsOf(A, break-1)", v, false, err)
	v, err = VoidedAsOf(a, fxBreak)
	must("VoidedAsOf(A, break)", v, true, err)
	v, err = VoidedAsOf(b, fxBreak)
	must("VoidedAsOf(B, break)", v, false, err)
	r, err := RegisteredAsOf(a, fxRegA-1)
	must("RegisteredAsOf(A, reg-1)", r, false, err)
	r, err = RegisteredAsOf(a, fxRegA)
	must("RegisteredAsOf(A, reg)", r, true, err)
	r, err = RegisteredAsOf(a, fxBreak)
	must("RegisteredAsOf(A, break)", r, false, err)
	r, err = RegisteredAsOf(a, NoHeightLimit)
	must("RegisteredAsOf(A, now)", r, false, err)
	r, err = RegisteredAsOf(b, fxRegB-1)
	must("RegisteredAsOf(B, reg-1)", r, false, err)
	r, err = RegisteredAsOf(b, NoHeightLimit)
	must("RegisteredAsOf(B, now)", r, true, err)
	s, err := SurvivesBreakAt(a, fxRegA+10, Slot1)
	must("SurvivesBreakAt(A, slot 1)", s, false, err)
	s, err = SurvivesBreakAt(a, fxRegA+10, Slot2)
	must("SurvivesBreakAt(A, slot 2)", s, true, err)
	s, err = SurvivesBreakAt(a, fxRegA+mat, Slot1)
	must("SurvivesBreakAt(A, matured)", s, true, err)
	s, err = SurvivesBreakAt(b, fxRegB+1, BothSlots)
	must("SurvivesBreakAt(B)", s, true, err)

	if sl, err := VoucherSlots(a); sl != Slot1 || err != nil {
		t.Fatalf("VoucherSlots(A) = (%d, %v)", sl, err)
	}
	if sl, err := VoucherSlots(b); sl != NotVoidable || err != nil {
		t.Fatalf("VoucherSlots(B) = (%d, %v)", sl, err)
	}
	if sl, err := InheritedSlots(a, fxRegA+1); sl != Slot1 || err != nil {
		t.Fatalf("InheritedSlots(A, young) = (%d, %v)", sl, err)
	}
	if sl, err := InheritedSlots(a, fxRegA+mat); sl != NotVoidable || err != nil {
		t.Fatalf("InheritedSlots(A, matured) = (%d, %v)", sl, err)
	}
	if sl, err := InheritedSlots(b, fxRegB+1); sl != NotVoidable || err != nil {
		t.Fatalf("InheritedSlots(B) = (%d, %v)", sl, err)
	}
	if h, err := RegistrationHeight(a); h != fxRegA || err != nil {
		t.Fatalf("RegistrationHeight(A) = (%d, %v)", h, err)
	}
	if h, err := RegistrationHeight(b); h != fxRegB || err != nil {
		t.Fatalf("RegistrationHeight(B) = (%d, %v)", h, err)
	}

	if as, err := LoadAddresses(fx.id); err != nil || !addrsEqual(as, fx.keyA, fx.keyB) {
		t.Fatalf("LoadAddresses = (%v, %v)", as, err)
	}
	if as, err := LoadAddressesAsOf(fx.id, fxRegA); err != nil || !addrsEqual(as, fx.keyA, fx.keyB) {
		t.Fatalf("LoadAddressesAsOf(reg A) = (%v, %v)", as, err)
	}
	if as, err := LoadAddressesAsOf(fx.id, fxRegA-1); err != nil || !addrsEqual(as, fx.keyB) {
		t.Fatalf("LoadAddressesAsOf(reg A - 1) = (%v, %v)", as, err)
	}
	// The voided key is listed by LoadAddresses but by no *AsOf reader.
	if as, err := LoadAddressesAsOf(fx.id, fxBreak); err != nil || !addrsEqual(as, fx.keyB) {
		t.Fatalf("LoadAddressesAsOf(break) = (%v, %v)", as, err)
	}
	ok, err := IsRegisteredUnder(fx.id, fx.keyA.Address)
	must("IsRegisteredUnder(id, A)", ok, true, err)
	ok, err = IsRegisteredUnder(fx.other, fx.keyA.Address)
	must("IsRegisteredUnder(other, A)", ok, false, err)
	ok, err = HasOperatorKeysAsOf(fx.id, fxPrimName, fxSecName, fxRegA)
	must("HasOperatorKeysAsOf(reg A)", ok, true, err)
	ok, err = HasOperatorKeysAsOf(fx.id, fxPrimName, fxSecName, fxBreak)
	must("HasOperatorKeysAsOf(break)", ok, false, err)
	ok, err = HasKeySurvivingBreakAt(fx.id, fxPrimName, fxRegA, fxRegA+1, Slot2)
	must("HasKeySurvivingBreakAt(slot 2)", ok, true, err)
	ok, err = HasKeySurvivingBreakAt(fx.id, fxPrimName, fxRegA, fxRegA+1, Slot1)
	must("HasKeySurvivingBreakAt(slot 1)", ok, false, err)
	ok, err = HasKeySurvivingBreakAt(fx.id, "SCH-OTHER", fxRegA, fxRegA+1, Slot2)
	must("HasKeySurvivingBreakAt(other scheme)", ok, false, err)
	if ks, err := SecondFactorKeysAsOf(fx.id, fxSecName, fxRegA); err != nil || len(ks) != 1 || !bytes.Equal(ks[0].GetBytes(), fx.keyB.GetBytes()) {
		t.Fatalf("SecondFactorKeysAsOf(B) = (%v, %v)", ks, err)
	}
	if ks, err := SecondFactorKeysAsOf(fx.id, fxPrimName, fxRegA+1); err != nil || ks != nil {
		t.Fatalf("SecondFactorKeysAsOf(young voidable A) = (%v, %v)", ks, err)
	}
	ok, err = BoundElsewhereAsOf(fx.keyA.Address, fx.id, NoHeightLimit)
	must("BoundElsewhereAsOf(A, own)", ok, false, err)
	ok, err = BoundElsewhereAsOf(fx.keyA.Address, fx.other, NoHeightLimit)
	must("BoundElsewhereAsOf(A, other)", ok, true, err)
	ok, err = BoundElsewhereAsOf(fx.keyA.Address, fx.other, fxRegA-1)
	must("BoundElsewhereAsOf(A, other, before)", ok, false, err)
	ok, err = BoundElsewhereAsOf(fx.keyA.Address, fx.other, fxRegA)
	must("BoundElsewhereAsOf(A, other, at)", ok, true, err)
	ok, err = SchemeRetiredAsOf(fxOldName, fxRetired-1)
	must("SchemeRetiredAsOf(before)", ok, false, err)
	ok, err = SchemeRetiredAsOf(fxOldName, fxRetired)
	must("SchemeRetiredAsOf(at)", ok, true, err)
	ok, err = SchemeRetiredAsOf("NEW", NoHeightLimit)
	must("SchemeRetiredAsOf(other name)", ok, false, err)

	if pk, err := LoadPubKeyAsOf(a, fxRegA); err != nil || !bytes.Equal(pk.GetBytes(), fx.keyA.GetBytes()) {
		t.Fatalf("LoadPubKeyAsOf(A) = (%v, %v)", pk, err)
	}
	if _, err := LoadPubKeyAsOf(a, fxBreak); !errors.Is(err, ErrKeyNotFound) {
		t.Fatalf("LoadPubKeyAsOf(voided A) err = %v", err)
	}
	if pk, err := LoadPubKeyWithPrimaryAsOf(fx.id, false, fxSecName, NoHeightLimit); err != nil || !bytes.Equal(pk.GetBytes(), fx.keyB.GetBytes()) {
		t.Fatalf("LoadPubKeyWithPrimaryAsOf(B) = (%v, %v)", pk, err)
	}
	if pk, err := LoadPubKeyOfSchemeAsOf(fx.id, fxPrimName, fxRegA); err != nil || !bytes.Equal(pk.GetBytes(), fx.keyA.GetBytes()) {
		t.Fatalf("LoadPubKeyOfSchemeAsOf(A) = (%v, %v)", pk, err)
	}
	if _, err := LoadPubKeyWithPrimaryAsOf(fx.id, true, fxPrimName, fxBreak); !errors.Is(err, ErrKeyNotFound) {
		t.Fatalf("LoadPubKeyWithPrimaryAsOf(voided A) err = %v", err)
	}
	if err := KeyListsNameTheirOwner(); err != nil {
		t.Fatalf("KeyListsNameTheirOwner: %v", err)
	}
}

// AddPubKeyToAddress reads the list before it writes: a failed read writes
// nothing.
func TestAddPubKeyToAddressWritesNothingOnReadFault(t *testing.T) {
	fx := newRegistryFixture(t)
	before, err := database.MainDB.LoadAllKeys(common.PubKeyBytesMerkleTrieDBPrefix[:])
	if err != nil {
		t.Fatal(err)
	}
	extra := fxKey(t, fx.id, 0xD4, true, fxPrimLen)
	restore := database.FailReadsForTest(common.PubKeyBytesMerkleTrieDBPrefix)
	err = AddPubKeyToAddress(extra, fx.id)
	restore()
	if !errors.Is(err, ErrRegistryRead) {
		t.Fatalf("AddPubKeyToAddress = %v, want ErrRegistryRead", err)
	}
	if as, err := LoadAddresses(fx.id); err != nil || !addrsEqual(as, fx.keyA, fx.keyB) {
		t.Fatalf("list changed: (%v, %v)", as, err)
	}
	after, _ := database.MainDB.LoadAllKeys(common.PubKeyBytesMerkleTrieDBPrefix[:])
	if len(after) != len(before) {
		t.Fatalf("list keys %d -> %d", len(before), len(after))
	}
}
