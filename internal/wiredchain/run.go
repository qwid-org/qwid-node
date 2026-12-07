package wiredchain

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Run is the scenario of the rewind-equality tests (stage 2D, T4): a chain
// at P with what the database held there, and the real blocks P+1..P+m
// applied above it on the live path. The reference "database that stopped
// at P" is PDump: a byte dump of every EVM and SC key of THIS database,
// taken when it stood at P - before any block above P existed, so it is
// exactly what a second database stopped at P would hold (the fixture keeps
// no second database). Re-application helpers re-store the blocks'
// transaction bodies in the pool where the path needs them (Repool); a node
// fetches them again. The kept-suffix path needs none: its re-application
// finds the bodies the first application stored.
type Run struct {
	C       *Chain
	P       int64
	PDump   map[string]string // every EVM and SC key at P
	PRoot   common.Hash       // the state root at P
	ParentP blocks.Block      // the block at P
	Above   []blocks.Block    // P+1..P+m as applied
	TipRoot common.Hash
	TipEVM  common.Hash
	// S (slots 1, 2, 3) and S2 (slot 1) are storage contracts deployed
	// below P; Token, Created and Destroyed are deployed by P+1.
	S, S2, Token, Created, Destroyed common.Address
}

// NewRun builds the chain (New) on the open database, deploys S and S2 at
// Base+1, records the database at P = Base+2, then applies m >= 2 blocks
// live: P+1 registers a token, creates a contract, creates and destroys one
// in a single transaction, zeroes S's slot 1 and empties S2's storage tree;
// every later block rewrites S's slot 3, the last also slot 2.
func NewRun(t *testing.T, m int) *Run {
	t.Helper()
	c := New(t)
	r := &Run{C: c}
	dS, s := c.Deploy(t, StorageInit([2]byte{1, 11}, [2]byte{2, 12}, [2]byte{3, 13}))
	dS2, s2 := c.Deploy(t, StorageInit([2]byte{1, 21}))
	r.S, r.S2 = s, s2
	c.Next(t, dS, dS2)
	if Storage(s, 3)[31] != 13 || Storage(s2, 1)[31] != 21 {
		t.Fatal("the storage contracts were not deployed")
	}
	r.ParentP = c.Next(t)
	r.P = r.ParentP.GetHeader().Height
	r.PDump = EVMDump(t)
	r.PRoot = StateRootAt(t, r.P)

	tok, token := c.Deploy(t, TokenInit("Wired", "WRD", 8))
	mk, created := c.Deploy(t, StorageInit([2]byte{5, 55}))
	cd, destroyed := c.Deploy(t, CreateAndDestroyInit(c.X.Addr))
	r.Token, r.Created, r.Destroyed = token, created, destroyed
	r.Above = append(r.Above, c.Next(t, tok, mk, cd, c.Tx(t, s, SetSlot(1, 0)), c.Tx(t, s2, SetSlot(1, 0))))
	switch {
	case Tokens(t) != 1:
		t.Fatal("the token was not registered")
	case Storage(created, 5)[31] != 55:
		t.Fatal("the contract was not created")
	case Nonce(destroyed) != 0 || Stored(t, append(common.EVMRecordDBPrefix[:], destroyed.GetBytes()...)):
		t.Fatal("the contract created and destroyed in one transaction left a record")
	case Storage(s, 1) != common.Hash{}:
		t.Fatal("the slot was not zeroed")
	case Storage(s2, 1) != common.Hash{}:
		t.Fatal("the storage tree was not emptied")
	}
	for i := 2; i <= m; i++ {
		txs := []transactionsDefinition.Transaction{c.Tx(t, s, SetSlot(3, byte(100+i)))}
		if i == m {
			txs = append(txs, c.Tx(t, s, SetSlot(2, 0xEE)))
		}
		r.Above = append(r.Above, c.Next(t, txs...))
	}
	r.TipRoot = StateRootAt(t, c.Tip.GetHeader().Height)
	r.TipEVM = EVMRoot(t)
	return r
}

// Tip is the height of the last block above P.
func (r *Run) Tip() int64 { return r.P + int64(len(r.Above)) }

// CheckAtP fails unless the node is at P with the state root of P and every
// EVM and SC key byte-equal to the database that stopped at P; it moves the
// fixture's tip back to P.
func (r *Run) CheckAtP(t *testing.T, ctx string) {
	t.Helper()
	if h := common.GetHeight(); h != r.P {
		t.Fatalf("%s: the node is at %d, want P = %d", ctx, h, r.P)
	}
	if got := StateRootAt(t, r.P); got != r.PRoot {
		t.Fatalf("%s: the state root %x, P's is %x", ctx, got, r.PRoot)
	}
	RequireSameEVMDump(t, r.PDump, EVMDump(t), ctx)
	if err := blocks.VerifyStateCommit(r.P); err != nil {
		t.Fatalf("%s: %v", ctx, err)
	}
	r.C.Tip = r.ParentP
}

// ReapplyLive applies the blocks above P again on the live path and checks
// the original tip root.
func (r *Run) ReapplyLive(t *testing.T, ctx string) {
	t.Helper()
	r.C.Repool(t, r.Above...)
	parent := r.ParentP
	for _, bl := range r.Above {
		applied, err := ApplyLive(t, bl, parent)
		if err != nil {
			t.Fatalf("%s: block %d re-applied: %v", ctx, bl.GetHeader().Height, err)
		}
		parent = applied
	}
	r.C.Tip = parent
	r.CheckTip(t, ctx)
}

// CheckTip fails unless the node is at the run's tip with its state root
// and EVM root.
func (r *Run) CheckTip(t *testing.T, ctx string) {
	t.Helper()
	if h := common.GetHeight(); h != r.Tip() {
		t.Fatalf("%s: the node is at %d, want the tip %d", ctx, h, r.Tip())
	}
	if got := StateRootAt(t, r.Tip()); got != r.TipRoot {
		t.Fatalf("%s: the tip's state root %x, want %x", ctx, got, r.TipRoot)
	}
	if got := EVMRoot(t); got != r.TipEVM {
		t.Fatalf("%s: the tip's EVM root %x, want %x", ctx, got, r.TipEVM)
	}
}

// SCHeights lists the heights above P with a state commit marker.
func (r *Run) SCHeights(t testing.TB) []int64 {
	t.Helper()
	var out []int64
	for h := r.P + 1; h <= r.Tip(); h++ {
		if Stored(t, append(common.StateCommitDBPrefix[:], common.GetByteInt64(h)...)) {
			out = append(out, h)
		}
	}
	return out
}

// Stored reports whether key is in the database.
func Stored(t testing.TB, key []byte) bool {
	t.Helper()
	_, found, err := database.MainDB.GetOptional(key)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// StateRootAt is ComputeStateRoot(h) over the state held now.
func StateRootAt(t testing.TB, h int64) common.Hash {
	t.Helper()
	r, err := blocks.ComputeStateRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// EVMDump is every key of EVMPrefixes with its value.
func EVMDump(t testing.TB) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, p := range EVMPrefixes {
		keys, err := database.MainDB.LoadAllKeys(p[:])
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range keys {
			v, err := database.MainDB.Get(k)
			if err != nil {
				t.Fatal(err)
			}
			out[string(k)] = string(v)
		}
	}
	return out
}

// RequireSameEVMDump fails naming the first keys that differ.
func RequireSameEVMDump(t testing.TB, want, got map[string]string, ctx string) {
	t.Helper()
	if d := DumpDiff(want, got); d != "" {
		t.Fatalf("%s: the EVM and SC keys differ:\n%s", ctx, d)
	}
}

// DumpDiff lists the keys missing from, extra in or different in got
// against want (at most 12 lines); "" when equal.
func DumpDiff(want, got map[string]string) string {
	var diff []string
	for k, v := range want {
		if g, ok := got[k]; !ok {
			diff = append(diff, fmt.Sprintf("missing %x", k))
		} else if g != v {
			diff = append(diff, fmt.Sprintf("differs %x", k))
		}
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			diff = append(diff, fmt.Sprintf("extra %x", k))
		}
	}
	sort.Strings(diff)
	if len(diff) > 12 {
		diff = append(diff[:12], fmt.Sprintf("... %d in all", len(diff)))
	}
	return strings.Join(diff, "\n")
}

// FatalStop is the panic value of StopOnFatal's EVMStateFatal.
type FatalStop struct{ Msg string }

// StopOnFatal replaces blocks.EVMStateFatal by one that records the message
// and STOPS like the real one (it panics with FatalStop; the real one exits
// the process): nothing after a fatal persist failure runs. Run the code
// under test through RunUntilFatal.
func StopOnFatal(t testing.TB) *[]string {
	t.Helper()
	msgs := &[]string{}
	saved := blocks.EVMStateFatal
	blocks.EVMStateFatal = func(m string) {
		*msgs = append(*msgs, m)
		panic(FatalStop{Msg: m})
	}
	t.Cleanup(func() { blocks.EVMStateFatal = saved })
	return msgs
}

// RunUntilFatal runs f; a FatalStop panic ends it (stopped = true), any
// other panic propagates.
func RunUntilFatal(f func()) (stopped bool) {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(FatalStop); !ok {
				panic(r)
			}
			stopped = true
		}
	}()
	f()
	return false
}

// RequireNativeFirst is the ordering guard of a persist point whose EVM
// persist batch failed (stage 2D: the native snapshots BEFORE the EVM batch
// with SC): the accounts, staking and DEX snapshots of h are stored, SC+h
// is not. Run after StopOnFatal stopped the persist of h - with the order
// reversed the stop comes before any native snapshot is written.
func RequireNativeFirst(t testing.TB, h int64, ctx string) {
	t.Helper()
	switch {
	case !account.AccountsStoredAtHeight(h):
		t.Fatalf("%s: the EVM persist batch of %d ran before the accounts snapshot", ctx, h)
	case !account.StakingAccountsStoredAtHeight(h):
		t.Fatalf("%s: the EVM persist batch of %d ran before the staking snapshot", ctx, h)
	case !Stored(t, append(common.DexAccountsDBPrefix[:], common.GetByteInt64(h)...)):
		t.Fatalf("%s: the EVM persist batch of %d ran before the DEX snapshot", ctx, h)
	case Stored(t, append(common.StateCommitDBPrefix[:], common.GetByteInt64(h)...)):
		t.Fatalf("%s: SC+%d is stored although its EVM persist batch failed", ctx, h)
	}
}
