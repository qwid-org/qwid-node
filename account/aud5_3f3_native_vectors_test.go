package account_test

// Frozen test vectors of the native records, the native tree and the 3F
// state root (design "Frozen vectors", sections 1-3; Task 4 adds 4-7). The
// file testdata/native_vectors.json is generated here, from the codecs of
// package account, stateDB.NativePath/NativeLeafValue/ReferenceRoot and the
// state-root formula, and only under -update-native-vectors:
//
//	go test ./account -run TestNativeVectors -update-native-vectors -v
//
// TestNativeVectors fails whenever a codec, the tree or the root computes
// something else than the file; TestNativeVectorFileIsGeneratorOutput fails
// on a hand edit. Regenerating the file changes consensus.

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"math/big"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
)

var updateNativeVectors = flag.Bool("update-native-vectors", false,
	"regenerate testdata/native_vectors.json from the code; the file is frozen consensus data: regenerating it changes consensus")

var nativeVectorsPath = func() string {
	if common.AddressLength == 32 {
		return "testdata/native_vectors_pq256.json"
	}
	return "testdata/native_vectors.json"
}()

// The engine's native space is the store account binds (design 15).
var _ account.KV = (*stateDB.NativeSpace)(nil)

type nativeVectorFile struct {
	Comment    string               `json:"comment"`
	Records    []nativeRecordVector `json:"records"`
	Trees      []nativeTreeVector   `json:"trees"`
	StateRoots []stateRootVector    `json:"state_roots"`
	// sections 4-7 (stage 3F Task 4, aud5_3f4_native_vectors_test.go)
	Accumulator accumulatorSection `json:"accumulator"`
	Maturity    maturitySection    `json:"maturity"`
	DexShares   dexSection         `json:"dex_shares"`
	LazyBreaks  breaksSection      `json:"lazy_breaks"`
	Refused     []refusedVector    `json:"refused"`
}

// refusedVector: a value that must NOT decode as a record of Type (one per
// refusal class of the value domain and canonical form).
type refusedVector struct {
	Name  string `json:"name"`
	Type  byte   `json:"type"`
	Key   string `json:"key"`
	Value string `json:"value"`
}

// nativeRecordVector: Record is the decoded value (recordView: the encoded
// fields of the record struct by Go name, byte arrays in hex; the key's
// fields are in Key); Value its bytes; Path = H(type || key); V = H(0x08 ||
// type || value).
type nativeRecordVector struct {
	Name   string          `json:"name"`
	Type   byte            `json:"type"`
	Key    string          `json:"key"`
	Record json.RawMessage `json:"record"`
	Value  string          `json:"value"`
	Path   string          `json:"path"`
	V      string          `json:"v"`
}

type nativeLeaf struct {
	Type  byte   `json:"type"`
	Key   string `json:"key"`
	Value string `json:"value"`
}

// nativeTreeVector: Set is applied to an empty tree (Root after it); then the
// leaves Delete names are removed (RootAfterDelete).
type nativeTreeVector struct {
	Name            string       `json:"name"`
	Set             []nativeLeaf `json:"set"`
	Root            string       `json:"root"`
	Delete          []nativeLeaf `json:"delete,omitempty"`
	RootAfterDelete string       `json:"root_after_delete,omitempty"`
}

type stateRootVector struct {
	NativeRoot string `json:"native_root"`
	EVMRoot    string `json:"evm_root"`
	StateRoot  string `json:"state_root"`
}

func hx(b []byte) string { return hex.EncodeToString(b) }

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("bad hex %q: %v", s, err)
	}
	return b
}

// decodeRecord decodes value as a committed record of typ and returns the
// decoded value and its re-encoding.
func decodeRecord(typ byte, key, value []byte) (any, []byte, error) {
	var k20 [common.AddressLength]byte
	switch typ {
	case account.TypeAccount:
		copy(k20[:], key)
		v, err := account.DecodeAccount(k20, value)
		if err != nil {
			return nil, nil, err
		}
		return v, account.EncodeAccount(v), nil
	case account.TypeRecoveryBind:
		v, err := account.DecodeRecoveryBind(value)
		if err != nil {
			return nil, nil, err
		}
		return v, account.EncodeRecoveryBind(v), nil
	case account.TypeDelegated:
		v, err := account.DecodeDelegated(value)
		if err != nil {
			return nil, nil, err
		}
		return v, account.EncodeDelegated(v), nil
	case account.TypeStakingEntry:
		copy(k20[:], key[1:])
		v, err := account.DecodeStakingEntry(k20, value)
		if err != nil {
			return nil, nil, err
		}
		return v, account.EncodeStakingEntry(v), nil
	case account.TypeDexPool:
		v, err := account.DecodePool(value)
		if err != nil {
			return nil, nil, err
		}
		return v, account.EncodePool(v), nil
	case account.TypeDexShare:
		v, err := account.DecodeShares(value)
		if err != nil {
			return nil, nil, err
		}
		return v, account.EncodeShares(v), nil
	case account.TypeSupplyTotals:
		v, err := account.DecodeSupplyTotals(value)
		if err != nil {
			return nil, nil, err
		}
		return v, account.EncodeSupplyTotals(v), nil
	case account.TypeSchemeBreaks:
		v, err := account.DecodeSchemeBreaks(value)
		if err != nil {
			return nil, nil, err
		}
		return v, account.EncodeSchemeBreaks(v), nil
	}
	return nil, nil, fmt.Errorf("type %#x is not committed", typ)
}

// keyLen is the fixed key length per committed type (2.1).
var keyLen = map[byte]int{account.TypeAccount: common.AddressLength, account.TypeRecoveryBind: 32, account.TypeDelegated: 1,
	account.TypeStakingEntry: 1 + common.AddressLength, account.TypeDexPool: common.AddressLength, account.TypeDexShare: 2 * common.AddressLength,
	account.TypeSupplyTotals: 0, account.TypeSchemeBreaks: 0}

// ---- generator ----

func addrOf(b byte) (a [common.AddressLength]byte) {
	for i := range a {
		a[i] = b + byte(i)
	}
	return a
}

func seqItems(n int, from int64) []account.HeightAmount {
	out := make([]account.HeightAmount, n)
	for i := range out {
		out[i] = account.HeightAmount{Height: from + int64(i), Amount: int64(1000*i + 7)}
	}
	return out
}

func signerList(n int, seed byte) [][common.AddressLength]byte {
	out := make([][common.AddressLength]byte, n)
	for i := range out {
		out[i] = addrOf(seed + byte(i))
		out[i][19] = byte(i)
	}
	return out
}

// notEncoded: fields of the record structs that are not part of the value
// (the key's, and the account's transport fields and history counters).
var notEncoded = map[string]bool{"Address": true, "Staker": true, "TransactionsSender": true,
	"TransactionsRecipient": true, "SentCount": true, "ReceivedCount": true}

// absentWhenZero: fields of a record group the encoding omits while zero (the
// account's recovery bind epoch, KEYS-12, appended after the file was
// frozen); the view omits them while zero too, so the file's vectors - none
// of which starts an epoch - stay byte-identical.
var absentWhenZero = map[string]bool{"RecoveryEpochCommit": true, "RecoveryEpochHeight": true}

var u128Type = reflect.TypeOf(account.U128{})

func u128Big(u account.U128) *big.Int {
	b := new(big.Int).SetUint64(u.Hi)
	return b.Lsh(b, 64).Or(b, new(big.Int).SetUint64(u.Lo))
}

// recordView is the JSON form of a record in the vector file: structs as
// objects of their encoded fields, byte arrays as hex, lists as arrays,
// every i64 / u64 / u128 as a DECIMAL STRING (JSON numbers lose precision
// above 2^53 in many implementations), u8 / u32 / bool as JSON values.
func recordView(v reflect.Value) any {
	if v.Type() == u128Type {
		return u128Big(v.Interface().(account.U128)).String()
	}
	switch v.Kind() {
	case reflect.Int64:
		return strconv.FormatInt(v.Int(), 10)
	case reflect.Uint64:
		return strconv.FormatUint(v.Uint(), 10)
	case reflect.Array:
		if v.Type().Elem().Kind() == reflect.Uint8 {
			b := make([]byte, v.Len())
			reflect.Copy(reflect.ValueOf(b), v)
			return hx(b)
		}
	case reflect.Slice:
		out := make([]any, v.Len())
		for i := range out {
			out[i] = recordView(v.Index(i))
		}
		return out
	case reflect.Struct:
		out := map[string]any{}
		for i := 0; i < v.NumField(); i++ {
			if f := v.Type().Field(i); !notEncoded[f.Name] && !(absentWhenZero[f.Name] && v.Field(i).IsZero()) {
				out[f.Name] = recordView(v.Field(i))
			}
		}
		return out
	}
	return v.Interface()
}

var (
	signedDecimal   = regexp.MustCompile(`^(0|-?[1-9][0-9]*)$`)
	unsignedDecimal = regexp.MustCompile(`^(0|[1-9][0-9]*)$`)
)

// parseDecimal parses a decimal string strictly: no leading zeros, no plus
// sign, no "-0", no sign at all for an unsigned field, within bits.
func parseDecimal(s string, signed bool, bits int) (*big.Int, error) {
	re := unsignedDecimal
	if signed {
		re = signedDecimal
	}
	if !re.MatchString(s) {
		return nil, fmt.Errorf("%q is not a canonical decimal", s)
	}
	n, _ := new(big.Int).SetString(s, 10)
	lo, hi := new(big.Int), new(big.Int).Lsh(big.NewInt(1), uint(bits))
	if signed {
		hi.Rsh(hi, 1)
		lo.Neg(hi)
	}
	if n.Cmp(lo) < 0 || n.Cmp(hi) >= 0 {
		return nil, fmt.Errorf("%s outside %d bits", s, bits)
	}
	return n, nil
}

// recordFromView fills v (settable) from its JSON view, strictly: decimal
// strings for i64 / u64 / u128, lowercase hex of the exact length for byte
// arrays, objects with exactly the encoded fields.
func recordFromView(view any, v reflect.Value) error {
	if v.Type() == u128Type {
		s, ok := view.(string)
		if !ok {
			return fmt.Errorf("u128 is %T, want a decimal string", view)
		}
		n, err := parseDecimal(s, false, 128)
		if err != nil {
			return err
		}
		lo := new(big.Int).And(n, new(big.Int).SetUint64(math.MaxUint64))
		v.Set(reflect.ValueOf(account.U128{Hi: new(big.Int).Rsh(n, 64).Uint64(), Lo: lo.Uint64()}))
		return nil
	}
	switch v.Kind() {
	case reflect.Int64, reflect.Uint64:
		s, ok := view.(string)
		if !ok {
			return fmt.Errorf("%s is %T, want a decimal string", v.Kind(), view)
		}
		n, err := parseDecimal(s, v.Kind() == reflect.Int64, 64)
		if err != nil {
			return err
		}
		if v.Kind() == reflect.Int64 {
			v.SetInt(n.Int64())
		} else {
			v.SetUint(n.Uint64())
		}
	case reflect.Uint8, reflect.Uint32:
		num, ok := view.(json.Number)
		if !ok {
			return fmt.Errorf("%s is %T, want a number", v.Kind(), view)
		}
		n, err := parseDecimal(num.String(), false, v.Type().Bits())
		if err != nil {
			return err
		}
		v.SetUint(n.Uint64())
	case reflect.Bool:
		b, ok := view.(bool)
		if !ok {
			return fmt.Errorf("bool is %T", view)
		}
		v.SetBool(b)
	case reflect.Array:
		s, ok := view.(string)
		if !ok || s != strings.ToLower(s) || len(s) != 2*v.Len() {
			return fmt.Errorf("byte array %v, want %d bytes of lowercase hex", view, v.Len())
		}
		b, err := hex.DecodeString(s)
		if err != nil {
			return err
		}
		reflect.Copy(v, reflect.ValueOf(b))
	case reflect.Slice:
		items, ok := view.([]any)
		if !ok {
			return fmt.Errorf("list is %T", view)
		}
		if len(items) == 0 {
			v.Set(reflect.Zero(v.Type())) // the decoders give nil for an empty list
			return nil
		}
		out := reflect.MakeSlice(v.Type(), len(items), len(items))
		for i, it := range items {
			if err := recordFromView(it, out.Index(i)); err != nil {
				return err
			}
		}
		v.Set(out)
	case reflect.Struct:
		obj, ok := view.(map[string]any)
		if !ok {
			return fmt.Errorf("struct is %T", view)
		}
		want := 0
		for i := 0; i < v.NumField(); i++ {
			f := v.Type().Field(i)
			if notEncoded[f.Name] {
				continue
			}
			fv, ok := obj[f.Name]
			if !ok && absentWhenZero[f.Name] {
				continue
			}
			want++
			if !ok {
				return fmt.Errorf("field %s missing", f.Name)
			}
			if err := recordFromView(fv, v.Field(i)); err != nil {
				return fmt.Errorf("%s: %w", f.Name, err)
			}
		}
		if len(obj) != want {
			return fmt.Errorf("%d fields, want %d", len(obj), want)
		}
	default:
		return fmt.Errorf("unexpected kind %s", v.Kind())
	}
	return nil
}

// parseRecordJSON reads a record's JSON view into a value of rec's type, the
// key fields (not in the view) copied from rec.
func parseRecordJSON(raw []byte, rec any) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var view any
	if err := dec.Decode(&view); err != nil {
		return nil, err
	}
	out := reflect.New(reflect.TypeOf(rec)).Elem()
	if err := recordFromView(view, out); err != nil {
		return nil, err
	}
	if out.Kind() == reflect.Struct {
		src := reflect.ValueOf(rec)
		for i := 0; i < out.NumField(); i++ {
			if notEncoded[out.Type().Field(i).Name] {
				out.Field(i).Set(src.Field(i))
			}
		}
	}
	return out.Interface(), nil
}

func TestStrictDecimal(t *testing.T) {
	for _, c := range []struct {
		s      string
		signed bool
		bits   int
		ok     bool
	}{
		{"0", false, 64, true}, {"18446744073709551615", false, 64, true}, {"18446744073709551616", false, 64, false},
		{"9223372036854775807", true, 64, true}, {"9223372036854775808", true, 64, false}, {"-1", true, 64, true},
		{"-1", false, 64, false}, {"01", false, 64, false}, {"+1", true, 64, false}, {"-0", true, 64, false},
		{" 1", false, 64, false}, {"1.0", false, 64, false}, {"1e3", false, 64, false}, {"", false, 64, false},
		{"340282366920938463463374607431768211455", false, 128, true}, {"340282366920938463463374607431768211456", false, 128, false},
	} {
		if _, err := parseDecimal(c.s, c.signed, c.bits); (err == nil) != c.ok {
			t.Errorf("parseDecimal(%q, %v, %d): %v", c.s, c.signed, c.bits, err)
		}
	}
	if _, err := parseRecordJSON([]byte(`{"CoinPool":1,"TokenPool":"0","TotalShares":"1"}`), account.Pool{}); err == nil {
		t.Error("an i64 as a JSON number was accepted")
	}
	if _, err := parseRecordJSON([]byte(`{"CoinPool":"01","TokenPool":"0","TotalShares":"1"}`), account.Pool{}); err == nil {
		t.Error("a leading zero was accepted")
	}
}

func recordJSON(rec any) []byte {
	js, err := json.Marshal(recordView(reflect.ValueOf(rec)))
	if err != nil {
		panic(err)
	}
	return js
}

func recordVector(name string, typ byte, key []byte, rec any, value []byte) nativeRecordVector {
	p := stateDB.NativePath(typ, key)
	v := stateDB.NativeLeafValue(typ, value)
	return nativeRecordVector{Name: name, Type: typ, Key: hx(key), Record: json.RawMessage(recordJSON(rec)), Value: hx(value), Path: hx(p[:]), V: hx(v[:])}
}

func generateRecordVectors() []nativeRecordVector {
	var out []nativeRecordVector
	acc := func(name string, a account.Account) {
		out = append(out, recordVector(name, account.TypeAccount, a.Address[:], a, account.EncodeAccount(a)))
	}
	acc("account minimal", account.Account{Address: addrOf(1), Balance: 1})
	acc("account every group", account.Account{Address: addrOf(2), Balance: 123456789,
		TransactionDelay: 0, MultiSignNumber: 2, MultiSignAddresses: signerList(3, 40),
		RecoveryCommit: addrOf(50), SpareCommit: addrOf(60),
		RecoveryPendingCommit: addrOf(70), SparePendingCommit: addrOf(80), RecoveryPendingHeight: 4321,
		PendingTransactionDelay: 60480, PolicyPendingHeight: 4400})
	acc("account largest signer lists", account.Account{Address: addrOf(3), Balance: 0,
		MultiSignNumber: 255, MultiSignAddresses: signerList(255, 90),
		PendingMultiSignNumber: 128, PendingMultiSignAddresses: signerList(255, 100), PolicyPendingHeight: 77})
	acc("account boundary", account.Account{Address: addrOf(4), Balance: math.MaxInt64,
		TransactionDelay: math.MaxInt64, RecoveryPendingHeight: math.MaxInt64, SparePendingCommit: addrOf(5)})
	acc("account zero balance spare only", account.Account{Address: addrOf(6), SpareCommit: addrOf(7)})

	bind := func(name string, key [32]byte, b account.RecoveryBind) {
		out = append(out, recordVector(name, account.TypeRecoveryBind, key[:], b, account.EncodeRecoveryBind(b)))
	}
	bind("bind minimal", [32]byte{1}, account.RecoveryBind{Identity: addrOf(9), Height: 1})
	bind("bind typical", [32]byte{2, 2}, account.RecoveryBind{Identity: addrOf(10), Payload: [32]byte{0xaa, 0xbb, 0xcc}, Height: 120960})
	bind("bind full payload", [32]byte{3, 3, 3}, account.RecoveryBind{Identity: addrOf(11), Payload: [32]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32}, Height: 5})
	bind("bind boundary", [32]byte{0xff}, account.RecoveryBind{Identity: addrOf(12), Payload: [32]byte{0xff}, Height: math.MaxInt64})

	del := func(name string, n int, d account.Delegated) {
		out = append(out, recordVector(name, account.TypeDelegated, account.KeyDelegated(n), d, account.EncodeDelegated(d)))
	}
	del("delegated minimal", 1, account.Delegated{Total: 1, Stakers: 1})
	del("delegated every field", 2, account.Delegated{Total: 100000000000000, Stakers: 3, StakeChangedAt: 1765000000,
		Operator: addrOf(20), PendingOperator: addrOf(21), PendingSince: 8640, RandCommit: [32]byte{7, 7}, RandCommitHeight: 99,
		Acc: account.U128{Hi: 1, Lo: 2}, Rem: account.U128{Lo: 3}, Unsettled: 41, Schedule: seqItems(2, 1000)})
	del("delegated 37 schedule items", 3, account.Delegated{Total: 5000000, Stakers: 37, Schedule: seqItems(37, 500)})
	del("delegated boundary", 255, account.Delegated{Total: math.MaxInt64, Stakers: math.MaxUint32, StakeChangedAt: math.MaxInt64,
		PendingSince: math.MaxInt64, RandCommitHeight: math.MaxInt64,
		Acc: account.U128{Hi: math.MaxUint64, Lo: math.MaxUint64}, Rem: account.U128{Hi: math.MaxUint64, Lo: math.MaxUint64},
		Unsettled: math.MaxInt64, Schedule: []account.HeightAmount{{Height: math.MaxInt64, Amount: math.MaxInt64}}})
	del("delegated operator only", 4, account.Delegated{Operator: addrOf(30)})

	entry := func(name string, n int, e account.StakingEntry) {
		out = append(out, recordVector(name, account.TypeStakingEntry, account.KeyStakingEntry(n, e.Staker), e, account.EncodeStakingEntry(e)))
	}
	entry("entry minimal", 1, account.StakingEntry{Staker: addrOf(40), Stake: 1})
	entry("entry every field", 2, account.StakingEntry{Staker: addrOf(41), Stake: 2000000, Rewards: 17, AccPaid: account.U128{Hi: 5, Lo: 6},
		LastStakeHeight: 300, Operational: true, OperationalSince: 1765000123,
		Locks: []account.Lock{{Amount: 1000, Release: 1, InitBlock: 290, Sender: addrOf(42), Slots: 1},
			{Amount: 500, Release: 500, InitBlock: 299, Sender: addrOf(41), Slots: 3}},
		Deposits: seqItems(3, 280)})
	entry("entry 37 deposits", 3, account.StakingEntry{Staker: addrOf(43), Stake: 100000000, LastStakeHeight: 536,
		Deposits: seqItems(37, 500), Locks: []account.Lock{{Amount: 7, Release: 7, InitBlock: 500, Sender: addrOf(44)}}})
	entry("entry boundary", 255, account.StakingEntry{Staker: addrOf(45), Stake: math.MaxInt64, Rewards: math.MaxInt64,
		AccPaid: account.U128{Hi: math.MaxUint64, Lo: math.MaxUint64}, LastStakeHeight: math.MaxInt64, Operational: true,
		OperationalSince: math.MaxInt64,
		Locks:            []account.Lock{{Amount: math.MaxInt64, Release: math.MaxInt64, InitBlock: math.MaxInt64, Sender: addrOf(46), Slots: 2}},
		Deposits:         []account.HeightAmount{{Height: math.MaxInt64, Amount: math.MaxInt64}}})
	entry("entry rewards after exit", 5, account.StakingEntry{Staker: addrOf(47), Rewards: 12, LastStakeHeight: 900})
	entry("entry pacing memory only", 6, account.StakingEntry{Staker: addrOf(48), LastStakeHeight: 901})

	pool := func(name string, token [common.AddressLength]byte, p account.Pool) {
		out = append(out, recordVector(name, account.TypeDexPool, token[:], p, account.EncodePool(p)))
	}
	pool("pool minimal", addrOf(60), account.Pool{TotalShares: 1})
	pool("pool typical", addrOf(61), account.Pool{CoinPool: 1000000, TokenPool: 2000000, TotalShares: 1414213})
	pool("pool first deposit", addrOf(62), account.Pool{CoinPool: 1001, TokenPool: 1001, TotalShares: 1001})
	pool("pool boundary", addrOf(63), account.Pool{CoinPool: math.MaxInt64, TokenPool: math.MaxInt64, TotalShares: math.MaxInt64})

	share := func(name string, token, provider [common.AddressLength]byte, z int64) {
		out = append(out, recordVector(name, account.TypeDexShare, account.KeyDexShare(token, provider), z, account.EncodeShares(z)))
	}
	share("share minimal", addrOf(61), addrOf(70), 1)
	share("share typical", addrOf(61), addrOf(71), 1413213)
	share("share locked minimum", addrOf(62), addrOf(72), 1000)
	share("share boundary", addrOf(63), addrOf(73), math.MaxInt64)

	tot := func(name string, s account.SupplyTotals) {
		out = append(out, recordVector(name, account.TypeSupplyTotals, nil, s, account.EncodeSupplyTotals(s)))
	}
	tot("totals minimal", account.SupplyTotals{Balances: 1})
	tot("totals every field", account.SupplyTotals{Balances: 23000000000000000, Staked: 100000000000000, Rewards: 3726000000})
	tot("totals staked only", account.SupplyTotals{Staked: 5})
	tot("totals boundary", account.SupplyTotals{Balances: math.MaxInt64, Staked: math.MaxInt64, Rewards: math.MaxInt64})

	br := func(name string, hs []int64) {
		out = append(out, recordVector(name, account.TypeSchemeBreaks, nil, hs, account.EncodeSchemeBreaks(hs)))
	}
	br("breaks minimal", []int64{1})
	br("breaks three", []int64{60480, 120960, 120961})
	many := make([]int64, 100)
	for i := range many {
		many[i] = int64(i*1000 + 1)
	}
	br("breaks one hundred", many)
	br("breaks boundary", []int64{1, math.MaxInt64})
	return out
}

// patchI64 returns b with the i64 at off replaced by v.
func patchI64(b []byte, off int, v int64) []byte {
	out := append([]byte(nil), b...)
	binary.LittleEndian.PutUint64(out[off:], uint64(v))
	return out
}

// generateRefusedVectors: per committed type, values that must not decode -
// one per refusal class of the value domain (R18/R19: a negative i64, a bind
// height 0, a lock release above its amount, stake 0 with a lock) and of the
// canonical form (an encoded default, a trailing byte).
func generateRefusedVectors() []refusedVector {
	var out []refusedVector
	add := func(name string, typ byte, key, value []byte) {
		out = append(out, refusedVector{Name: name, Type: typ, Key: hx(key), Value: hx(value)})
	}
	a := addrOf(1)
	// account: mask(1) balance(8); policy group at 9: delay(8) ms(1) n(1);
	// pending pair at 9: rec(20) spare(20) height(8); pending policy at 9:
	// delay(8) ms(1) n(1) height(8)
	plain := account.EncodeAccount(account.Account{Balance: 5})
	add("account negative balance", account.TypeAccount, a[:], patchI64(plain, 1, -5))
	add("account negative policy delay", account.TypeAccount, a[:],
		patchI64(account.EncodeAccount(account.Account{Balance: 1, TransactionDelay: 5}), 9, -5))
	add("account negative recovery pending height", account.TypeAccount, a[:],
		patchI64(account.EncodeAccount(account.Account{Balance: 1, RecoveryPendingCommit: addrOf(2), RecoveryPendingHeight: 5}), 9+2*common.AddressLength, -5))
	pp := account.EncodeAccount(account.Account{Balance: 1, PendingTransactionDelay: 5, PolicyPendingHeight: 7})
	add("account negative pending delay", account.TypeAccount, a[:], patchI64(pp, 9, -5))
	add("account negative policy pending height", account.TypeAccount, a[:], patchI64(pp, 19, -7))
	add("account encoded default", account.TypeAccount, a[:], make([]byte, 9))
	add("account trailing byte", account.TypeAccount, a[:], append(append([]byte(nil), plain...), 0))

	bk := [32]byte{1}
	bind := account.EncodeRecoveryBind(account.RecoveryBind{Identity: a, Height: 9})
	add("bind height 0", account.TypeRecoveryBind, bk[:], patchI64(bind, 32+common.AddressLength, 0))
	add("bind negative height", account.TypeRecoveryBind, bk[:], patchI64(bind, 32+common.AddressLength, -9))
	add("bind trailing byte", account.TypeRecoveryBind, bk[:], append(append([]byte(nil), bind...), 0))

	// delegated: total 0, stakers 8, stakeChangedAt 12, pendingSince 60,
	// randCommitHeight 100, acc 108, rem 124, unsettled 140, n 148
	d := account.EncodeDelegated(account.Delegated{Total: 9, Stakers: 1, StakeChangedAt: 9, PendingSince: 9, RandCommitHeight: 9, Unsettled: 9})
	dk := account.KeyDelegated(1)
	add("delegated negative total", account.TypeDelegated, dk, patchI64(d, 0, -9))
	add("delegated negative stakeChangedAt", account.TypeDelegated, dk, patchI64(d, 12, -9))
	add("delegated negative pendingSince", account.TypeDelegated, dk, patchI64(d, 20+2*common.AddressLength, -9))
	add("delegated negative randCommitHeight", account.TypeDelegated, dk, patchI64(d, 60+2*common.AddressLength, -9))
	add("delegated negative unsettled", account.TypeDelegated, dk, patchI64(d, 100+2*common.AddressLength, -9))
	add("delegated schedule amount 0", account.TypeDelegated, dk,
		patchI64(account.EncodeDelegated(account.Delegated{Total: 1, Schedule: seqItems(1, 3)}), 118+2*common.AddressLength, 0))
	add("delegated encoded default", account.TypeDelegated, dk, make([]byte, 110+2*common.AddressLength))

	// entry: stake 0, rewards 8, accPaid 16, lastStakeHeight 32, flags 40,
	// operationalSince 41, nLocks 49; lock 0 at 53: amount, release 61,
	// initBlock 69, sender 77, slots 97; nDeposits 98
	ek := account.KeyStakingEntry(1, addrOf(3))
	e := account.EncodeStakingEntry(account.StakingEntry{Stake: 9, Rewards: 9, LastStakeHeight: 9, Operational: true,
		OperationalSince: 9, Locks: []account.Lock{{Amount: 5, Release: 2, InitBlock: 9, Sender: addrOf(4), Slots: 1}}})
	add("entry negative stake", account.TypeStakingEntry, ek, patchI64(e, 0, -9))
	add("entry negative rewards", account.TypeStakingEntry, ek, patchI64(e, 8, -9))
	add("entry negative lastStakeHeight", account.TypeStakingEntry, ek, patchI64(e, 32, -9))
	add("entry negative operationalSince", account.TypeStakingEntry, ek, patchI64(e, 41, -9))
	add("entry lock release above amount", account.TypeStakingEntry, ek, patchI64(e, 61, 6))
	add("entry negative lock release", account.TypeStakingEntry, ek, patchI64(e, 61, -1))
	add("entry negative lock initBlock", account.TypeStakingEntry, ek, patchI64(e, 69, -9))
	add("entry lock amount 0", account.TypeStakingEntry, ek, patchI64(patchI64(e, 61, 0), 53, 0))
	e0 := account.EncodeStakingEntry(account.StakingEntry{Stake: 9, Rewards: 1, Locks: []account.Lock{{Amount: 5, Release: 5}}})
	add("entry stake 0 with a lock", account.TypeStakingEntry, ek, patchI64(e0, 0, 0))
	add("entry encoded default", account.TypeStakingEntry, ek, make([]byte, 55))

	pk := addrOf(5)
	pool := account.EncodePool(account.Pool{CoinPool: 9, TokenPool: 9, TotalShares: 9})
	add("pool negative coin pool", account.TypeDexPool, pk[:], patchI64(pool, 0, -9))
	add("pool negative token pool", account.TypeDexPool, pk[:], patchI64(pool, 8, -9))
	add("pool negative total shares", account.TypeDexPool, pk[:], patchI64(pool, 16, -9))
	add("pool encoded default", account.TypeDexPool, pk[:], make([]byte, 24))

	sk := account.KeyDexShare(pk, addrOf(6))
	add("share 0", account.TypeDexShare, sk, make([]byte, 8))
	add("share negative", account.TypeDexShare, sk, patchI64(make([]byte, 8), 0, -1))

	tot := account.EncodeSupplyTotals(account.SupplyTotals{Balances: 9, Staked: 9, Rewards: 9})
	add("totals negative balances", account.TypeSupplyTotals, nil, patchI64(tot, 0, -9))
	add("totals negative staked", account.TypeSupplyTotals, nil, patchI64(tot, 8, -9))
	add("totals negative rewards", account.TypeSupplyTotals, nil, patchI64(tot, 16, -9))
	add("totals encoded default", account.TypeSupplyTotals, nil, make([]byte, 24))

	br := account.EncodeSchemeBreaks([]int64{5, 9})
	add("breaks height 0", account.TypeSchemeBreaks, nil, patchI64(br, 4, 0))
	add("breaks negative height", account.TypeSchemeBreaks, nil, patchI64(br, 4, -5))
	add("breaks not ascending", account.TypeSchemeBreaks, nil, patchI64(br, 12, 5))
	add("breaks encoded default", account.TypeSchemeBreaks, nil, make([]byte, 4))
	return out
}

// seededLeaves: n committed records of every type, seeded; small records so
// the 1,000-record set stays readable.
func seededLeaves(seed int64, n int) []nativeLeaf {
	r := rand.New(rand.NewSource(seed))
	out := make([]nativeLeaf, 0, n)
	used := map[string]bool{}
	for len(out) < n {
		var a, b [common.AddressLength]byte
		r.Read(a[:])
		r.Read(b[:])
		var typ byte
		var key, value []byte
		switch r.Intn(8) {
		case 0, 1, 2:
			typ, key, value = account.TypeAccount, a[:], account.EncodeAccount(account.Account{Balance: 1 + r.Int63n(1<<40)})
		case 3:
			var k [32]byte
			r.Read(k[:])
			typ, key, value = account.TypeRecoveryBind, k[:], account.EncodeRecoveryBind(account.RecoveryBind{Identity: a, Height: 1 + r.Int63n(1000)})
		case 4:
			typ, key, value = account.TypeDelegated, account.KeyDelegated(1+r.Intn(255)), account.EncodeDelegated(account.Delegated{Total: 1 + r.Int63n(1<<50), Stakers: 1})
		case 5:
			typ, key, value = account.TypeStakingEntry, account.KeyStakingEntry(1+r.Intn(255), b), account.EncodeStakingEntry(account.StakingEntry{Stake: 1 + r.Int63n(1<<50)})
		case 6:
			typ, key, value = account.TypeDexPool, a[:], account.EncodePool(account.Pool{CoinPool: r.Int63n(1 << 40), TokenPool: r.Int63n(1 << 40), TotalShares: 1 + r.Int63n(1<<40)})
		case 7:
			typ, key, value = account.TypeDexShare, account.KeyDexShare(a, b), account.EncodeShares(1+r.Int63n(1<<40))
		}
		id := string(append([]byte{typ}, key...))
		if used[id] {
			continue
		}
		used[id] = true
		out = append(out, nativeLeaf{Type: typ, Key: hx(key), Value: hx(value)})
	}
	return out
}

func leafPairs(leaves []nativeLeaf) map[common.Hash]common.Hash {
	m := map[common.Hash]common.Hash{}
	for _, l := range leaves {
		k, _ := hex.DecodeString(l.Key)
		v, _ := hex.DecodeString(l.Value)
		m[stateDB.NativePath(l.Type, k)] = stateDB.NativeLeafValue(l.Type, v)
	}
	return m
}

func referenceRootOf(leaves []nativeLeaf) common.Hash {
	return stateDB.ReferenceRoot(stateDB.NativeTreeTags, leafPairs(leaves))
}

func without(leaves, del []nativeLeaf) []nativeLeaf {
	gone := map[string]bool{}
	for _, d := range del {
		gone[fmt.Sprint(d.Type, d.Key)] = true
	}
	var out []nativeLeaf
	for _, l := range leaves {
		if !gone[fmt.Sprint(l.Type, l.Key)] {
			out = append(out, l)
		}
	}
	return out
}

// collapsingDelete: three leaves of which two share their first path bit;
// deleting one of those two leaves its sibling alone in that subtree, which
// collapses to a leaf one level up.
func collapsingDelete() (set, del []nativeLeaf) {
	for seed := int64(1); ; seed++ {
		ls := seededLeaves(1000+seed, 3)
		p := make([]common.Hash, 3)
		for i, l := range ls {
			k, _ := hex.DecodeString(l.Key)
			p[i] = stateDB.NativePath(l.Type, k)
		}
		// exactly two share bit 0, and those two differ at bit 1 (a subtree
		// of two leaves under the root's child)
		for i := 0; i < 3; i++ {
			for j := i + 1; j < 3; j++ {
				o := 3 - i - j
				if stateDB.PathBit(p[i], 0) == stateDB.PathBit(p[j], 0) && stateDB.PathBit(p[o], 0) != stateDB.PathBit(p[i], 0) &&
					stateDB.PathBit(p[i], 1) != stateDB.PathBit(p[j], 1) {
					return ls, []nativeLeaf{ls[j]}
				}
			}
		}
	}
}

func generateTreeVectors() []nativeTreeVector {
	var out []nativeTreeVector
	for _, n := range []int{0, 1, 2, 3, 17, 1000} {
		ls := seededLeaves(int64(n)+7, n)
		if ls == nil {
			ls = []nativeLeaf{}
		}
		root := referenceRootOf(ls)
		out = append(out, nativeTreeVector{Name: fmt.Sprintf("%d records", n), Set: ls, Root: hx(root[:])})
	}
	set, del := collapsingDelete()
	before, after := referenceRootOf(set), referenceRootOf(without(set, del))
	out = append(out, nativeTreeVector{Name: "delete collapsing a subtree", Set: set, Root: hx(before[:]),
		Delete: del, RootAfterDelete: hx(after[:])})
	return out
}

// stateRootFormula is design 3.2, written here independently of
// blocks.StateRootOf (which blocks' TestStateRootOf checks against this file).
func stateRootFormula(nativeRoot, evmRoot common.Hash) common.Hash {
	var b []byte
	for _, part := range [][]byte{[]byte("native"), nativeRoot[:], []byte("evm"), evmRoot[:]} {
		b = binary.LittleEndian.AppendUint64(b, uint64(len(part)))
		b = append(b, part...)
	}
	h, err := common.CalcHashToByte(b)
	if err != nil {
		panic(err)
	}
	return common.Hash(h)
}

func generateStateRootVectors(trees []nativeTreeVector) []stateRootVector {
	h := func(s string) (x common.Hash) {
		b, _ := hex.DecodeString(s)
		copy(x[:], b)
		return x
	}
	evm, _ := common.CalcHashToByte([]byte("an evm root"))
	pairs := [][2]common.Hash{
		{stateDB.EmptyRoot, stateDB.EmptyRoot},
		{h(trees[4].Root), stateDB.EmptyRoot},
		{h(trees[5].Root), common.Hash(evm)},
	}
	var out []stateRootVector
	for _, p := range pairs {
		sr := stateRootFormula(p[0], p[1])
		out = append(out, stateRootVector{NativeRoot: hx(p[0][:]), EVMRoot: hx(p[1][:]), StateRoot: hx(sr[:])})
	}
	return out
}

func generateNativeVectors() nativeVectorFile {
	trees := generateTreeVectors()
	return nativeVectorFile{
		Comment: "QWID stage 3F native state vectors (frozen consensus data; regenerate only with -update-native-vectors). " +
			"records: value = the record bytes of design 2.2, path = H(type || key), v = H(0x08 || type || value). " +
			"trees: nativeRoot over the set (leaf tag 0x06, inner 0x07). state_roots: H(u64le(6) || \"native\" || u64le(32) || nativeRoot || u64le(3) || \"evm\" || u64le(32) || evmRoot).",
		Records:     generateRecordVectors(),
		Refused:     generateRefusedVectors(),
		Trees:       trees,
		StateRoots:  generateStateRootVectors(trees),
		Accumulator: generateAccumulatorSection(),
		Maturity:    generateMaturitySection(),
		DexShares:   generateDexSection(),
		LazyBreaks:  generateBreaksSection(),
	}
}

func marshalNativeVectors() ([]byte, error) {
	b, err := json.MarshalIndent(generateNativeVectors(), "", " ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// ---- checks ----

func readNativeVectors(t *testing.T) nativeVectorFile {
	t.Helper()
	raw, err := os.ReadFile(nativeVectorsPath)
	if err != nil {
		t.Fatal(err)
	}
	var f nativeVectorFile
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

// engineRoot computes the native root of leaves through the engine itself
// (NativeSpace over a memory backend), then removes del and computes again.
func engineRoot(t *testing.T, leaves, del []nativeLeaf) (common.Hash, common.Hash) {
	t.Helper()
	s, err := stateDB.OpenStore(stateDB.NewMemBackend())
	if err != nil {
		t.Fatal(err)
	}
	var kv account.KV = s.Native()
	for _, l := range leaves {
		if err := kv.Put(l.Type, unhex(t, l.Key), unhex(t, l.Value)); err != nil {
			t.Fatal(err)
		}
	}
	r1, err := s.NativeRoot()
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range del {
		if err := kv.Delete(l.Type, unhex(t, l.Key)); err != nil {
			t.Fatal(err)
		}
	}
	r2, err := s.NativeRoot()
	if err != nil {
		t.Fatal(err)
	}
	return r1, r2
}

func TestNativeVectors(t *testing.T) {
	if *updateNativeVectors {
		b, err := marshalNativeVectors()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(nativeVectorsPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(nativeVectorsPath, b, 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %s (%d bytes)", nativeVectorsPath, len(b))
	}
	f := readNativeVectors(t)

	// Section 1: at least four records per committed type.
	perType := map[byte]int{}
	for _, v := range f.Records {
		key, value := unhex(t, v.Key), unhex(t, v.Value)
		if want, ok := keyLen[v.Type]; !ok || len(key) != want {
			t.Fatalf("%s: type %#x key of %d bytes", v.Name, v.Type, len(key))
		}
		rec, re, err := decodeRecord(v.Type, key, value)
		if err != nil {
			t.Fatalf("%s: does not decode: %v", v.Name, err)
		}
		if !bytes.Equal(re, value) {
			t.Fatalf("%s: re-encodes to %x", v.Name, re)
		}
		var fileJS bytes.Buffer
		if err := json.Compact(&fileJS, v.Record); err != nil {
			t.Fatal(err)
		}
		if js := recordJSON(rec); !bytes.Equal(js, fileJS.Bytes()) {
			t.Fatalf("%s: decodes to %s, file says %s", v.Name, js, fileJS.Bytes())
		}
		parsed, err := parseRecordJSON(v.Record, rec)
		if err != nil {
			t.Fatalf("%s: record JSON: %v", v.Name, err)
		}
		if !reflect.DeepEqual(parsed, rec) {
			t.Fatalf("%s: record JSON parses to %+v, value decodes to %+v", v.Name, parsed, rec)
		}
		p, lv := stateDB.NativePath(v.Type, key), stateDB.NativeLeafValue(v.Type, value)
		if hx(p[:]) != v.Path || hx(lv[:]) != v.V {
			t.Fatalf("%s: path/V differ", v.Name)
		}
		perType[v.Type]++
	}
	for typ := range account.NativeTypeNames() {
		if perType[typ] < 4 {
			t.Errorf("type %#x has %d record vectors, want at least 4", typ, perType[typ])
		}
	}

	// Committed types lie below the engine's local range, local ones in it.
	for typ := range account.NativeTypeNames() {
		if typ == 0 || typ >= stateDB.NativeLocalTypeMin {
			t.Errorf("committed type %#x outside 0x01..NativeLocalTypeMin-1", typ)
		}
	}
	for _, typ := range []byte{account.TypeHistoryCounters, account.TypePolicyDueIndex, account.TypeBindExpiryIndex,
		account.TypeYoungLockIndex, account.TypeOperatorCandidateIndex, account.TypePacingExpiryIndex} {
		if typ < stateDB.NativeLocalTypeMin {
			t.Errorf("local type %#x below NativeLocalTypeMin", typ)
		}
	}

	// Refused values: none decodes; every committed type has some.
	refusedPerType := map[byte]int{}
	for _, v := range f.Refused {
		if _, _, err := decodeRecord(v.Type, unhex(t, v.Key), unhex(t, v.Value)); err == nil {
			t.Errorf("refused vector %q decodes", v.Name)
		}
		refusedPerType[v.Type]++
	}
	for typ := range account.NativeTypeNames() {
		if refusedPerType[typ] == 0 {
			t.Errorf("type %#x has no refused vector", typ)
		}
	}

	// Section 2: reference root and the engine's root.
	sizes := map[int]bool{}
	collapse := false
	for _, tv := range f.Trees {
		sizes[len(tv.Set)] = true
		ref := referenceRootOf(tv.Set)
		if hx(ref[:]) != tv.Root {
			t.Fatalf("%s: reference root %x, file %s", tv.Name, ref, tv.Root)
		}
		r1, r2 := engineRoot(t, tv.Set, tv.Delete)
		if hx(r1[:]) != tv.Root {
			t.Fatalf("%s: engine root %x, file %s", tv.Name, r1, tv.Root)
		}
		if len(tv.Delete) > 0 {
			collapse = true
			after := referenceRootOf(without(tv.Set, tv.Delete))
			if hx(after[:]) != tv.RootAfterDelete || hx(r2[:]) != tv.RootAfterDelete {
				t.Fatalf("%s: root after delete: reference %x engine %x file %s", tv.Name, after, r2, tv.RootAfterDelete)
			}
		}
	}
	for _, n := range []int{0, 1, 2, 3, 17, 1000} {
		if !sizes[n] {
			t.Errorf("no tree vector of %d records", n)
		}
	}
	if !collapse {
		t.Error("no tree vector with a collapsing delete")
	}
	if f.Trees[0].Root != hx(stateDB.EmptyRoot[:]) {
		t.Error("the empty tree's root is not 32 zero bytes")
	}

	// Section 3: state roots, the all-empty state included.
	if len(f.StateRoots) < 3 {
		t.Fatalf("%d state-root vectors", len(f.StateRoots))
	}
	emptySeen := false
	for _, v := range f.StateRoots {
		var nr, er common.Hash
		copy(nr[:], unhex(t, v.NativeRoot))
		copy(er[:], unhex(t, v.EVMRoot))
		if got := stateRootFormula(nr, er); hx(got[:]) != v.StateRoot {
			t.Fatalf("state root of (%s, %s): %x, file %s", v.NativeRoot, v.EVMRoot, got, v.StateRoot)
		}
		emptySeen = emptySeen || (nr == stateDB.EmptyRoot && er == stateDB.EmptyRoot)
	}
	if !emptySeen {
		t.Error("no state-root vector of the all-empty state")
	}

	// Sections 4-7: replayed through the rule library.
	checkAccumulatorSection(t, f.Accumulator)
	checkMaturitySection(t, f.Maturity)
	checkDexSection(t, f.DexShares)
	checkBreaksSection(t, f.LazyBreaks)
}

// TestNativeVectorFileIsGeneratorOutput: the committed file is byte-equal to
// what the generator produces, so a hand edit of inputs and outputs together
// (or a change of a codec or of the generator) fails here.
func TestNativeVectorFileIsGeneratorOutput(t *testing.T) {
	want, err := marshalNativeVectors()
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(nativeVectorsPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatalf("%s differs from the generator's output (%d vs %d bytes); regenerating changes consensus", nativeVectorsPath, len(got), len(want))
	}
}
