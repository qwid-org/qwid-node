package blocks

// Stage 3E, Task 9 (design section 10, EVM-09; NOT consensus): how many
// seconds does a block take whose whole gas (common.MaxGasUsagePerBlock)
// goes to one class of expensive EVM work? The owner uses the numbers to
// decide on the block gas limit. Heavy: only with QWID_HEAVY_TESTS=1 and
// never under -short.
//
// Every class runs through the block path: its transactions are stored in
// the pool DB (D0) and executed by EvaluateSCForBlock (EvaluateSC with
// evmExecutionConfig, OutputLogs formatted and stored), then
// PersistState makes the height a persist point (state root + the EVM
// persist batch). The EVM state is the RocksDB-backed store on a temp
// directory (QWID_BENCH_DB_DIR to place it elsewhere), pre-populated with
// one contract holding 10^6 slots. Each transaction is a call into a loop
// contract that repeats its operation while GAS stays above the cost of one
// more iteration, then returns the gas it has left: the reply proves the
// transaction succeeded and gives its gas used.

import (
	"encoding/binary"
	"fmt"
	"math"
	"math/big"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/linxGnu/grocksdb"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	vm "github.com/qwid-org/qwid-node/core/evm"
	"github.com/qwid-org/qwid-node/crypto"
	"github.com/qwid-org/qwid-node/crypto/bn256"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/params"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// ---- a small assembler for the loop contracts ----

const (
	opSTOP         = 0x00
	opADD          = 0x01
	opMUL          = 0x02
	opMOD          = 0x06
	opGT           = 0x11
	opEQ           = 0x14
	opISZERO       = 0x15
	opOR           = 0x17
	opSHA3         = 0x20
	opCALLDATALOAD = 0x35
	opCODECOPY     = 0x39
	opEXTCODESIZE  = 0x3b
	opBLOCKHASH    = 0x40
	opNUMBER       = 0x43
	opSUB          = 0x03
	opEXTCODECOPY  = 0x3c
	opPOP          = 0x50
	opMSTORE       = 0x52
	opSLOAD        = 0x54
	opSSTORE       = 0x55
	opJUMP         = 0x56
	opJUMPI        = 0x57
	opGAS          = 0x5a
	opJUMPDEST     = 0x5b
	opPUSH1        = 0x60
	opPUSH2        = 0x61
	opDUP1         = 0x80
	opDUP2         = 0x81
	opDUP3         = 0x82
	opDUP4         = 0x83
	opDUP6         = 0x85
	opSWAP1        = 0x90
	opLOG4         = 0xa4
	opCREATE       = 0xf0
	opCALL         = 0xf1
	opCREATE2      = 0xf5
	opBALANCE      = 0x31
	opRETURN       = 0xf3
	opSTATICCALL   = 0xfa
	opINVALID      = 0xfe
)

type benchAsm struct {
	code     []byte
	labels   map[string]int
	refs     map[int]string // position of a PUSH2 operand -> label
	dataRefs map[int]int    // position of a PUSH2 operand -> offset in the data
}

func newBenchAsm() *benchAsm {
	return &benchAsm{labels: map[string]int{}, refs: map[int]string{}, dataRefs: map[int]int{}}
}

func (a *benchAsm) op(b ...byte) { a.code = append(a.code, b...) }

// pushBytes pushes b (1..32 bytes) with the shortest PUSH.
func (a *benchAsm) pushBytes(b []byte) {
	for len(b) > 1 && b[0] == 0 {
		b = b[1:]
	}
	a.op(byte(opPUSH1 + len(b) - 1))
	a.op(b...)
}

func (a *benchAsm) push(v uint64) {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], v)
	a.pushBytes(b[:])
}

func (a *benchAsm) pushBig(v *big.Int) {
	if v.Sign() == 0 {
		a.push(0)
		return
	}
	a.pushBytes(v.Bytes())
}

func (a *benchAsm) pushLabel(l string) {
	a.refs[len(a.code)+1] = l
	a.op(opPUSH2, 0, 0)
}

// pushData pushes the code offset of byte off of the data appended to the
// code by assemble.
func (a *benchAsm) pushData(off int) {
	a.dataRefs[len(a.code)+1] = off
	a.op(opPUSH2, 0, 0)
}

func (a *benchAsm) label(l string) {
	a.labels[l] = len(a.code)
	a.op(opJUMPDEST)
}

// loop repeats body while GAS > threshold; threshold must exceed the gas
// of one iteration (a call forwarding GAS gets 63/64 of it).
func (a *benchAsm) loop(name string, threshold uint64, body func()) {
	a.label(name)
	a.push(threshold)
	a.op(opGAS, opGT, opISZERO)
	a.pushLabel(name + "_end")
	a.op(opJUMPI)
	body()
	a.pushLabel(name)
	a.op(opJUMP)
	a.label(name + "_end")
}

// finish returns two words: the gas left and, with counter, the stack top
// (the gas the loops charged to precompiles; else 0). "fail" makes the
// transaction fail (an assertion inside a loop).
func (a *benchAsm) finish(counter bool) {
	if !counter {
		a.push(0)
	}
	a.push(32)
	a.op(opMSTORE)
	a.op(opGAS)
	a.push(0)
	a.op(opMSTORE)
	a.push(64)
	a.push(0)
	a.op(opRETURN)
	a.label("fail")
	a.op(opINVALID)
}

func (a *benchAsm) failUnless() { // jumps to fail when the top of the stack is zero
	a.op(opISZERO)
	a.pushLabel("fail")
	a.op(opJUMPI)
}

func (a *benchAsm) assemble(tb testing.TB, data []byte) []byte {
	tb.Helper()
	code := append([]byte{}, a.code...)
	for pos, l := range a.refs {
		at, ok := a.labels[l]
		if !ok {
			tb.Fatalf("assembler: no label %q", l)
		}
		binary.BigEndian.PutUint16(code[pos:], uint16(at))
	}
	for pos, off := range a.dataRefs {
		binary.BigEndian.PutUint16(code[pos:], uint16(len(code)+off))
	}
	code = append(code, data...)
	if len(code) > params.MaxCodeSize {
		tb.Fatalf("assembler: %d bytes of code, over MaxCodeSize", len(code))
	}
	return code
}

// fillRandomMemory writes n bytes (a multiple of 32) of pseudo-random words
// at memory 0 (a 256-bit LCG): log data and the like that does not compress.
func (a *benchAsm) fillRandomMemory(n uint64) {
	mulA, _ := new(big.Int).SetString("5851F42D4C957F2D14057B7EF767814F9E3779B97F4A7C15F39CC0605CEDC835", 16)
	addC, _ := new(big.Int).SetString("14057B7EF767814F5851F42D4C957F2DB5AD4ECEDA1CE2A9D1B54A32D192ED03", 16)
	a.pushBytes(crypto.Keccak256Hash([]byte("qwid-bench-seed")).Bytes()) // x
	a.push(0)                                                            // w
	a.label("fill")
	a.op(opDUP1)
	a.push(n)
	a.op(opGT, opISZERO) // !(n > w)
	a.pushLabel("fill_end")
	a.op(opJUMPI)
	a.op(opSWAP1)
	a.pushBig(mulA)
	a.op(opMUL)
	a.pushBig(addC)
	a.op(opADD)          // [w, x']
	a.op(opDUP1, opDUP3) // [w, x', x', w]
	a.op(opMSTORE)       // mem[w] = x'
	a.op(opSWAP1)
	a.push(32)
	a.op(opADD) // [x', w+32]
	a.pushLabel("fill")
	a.op(opJUMP)
	a.label("fill_end")
	a.op(opPOP, opPOP)
}

// ---- the store and the classes ----

const (
	benchStorageSlots = 1_000_000
	benchCodeBytes    = params.MaxCodeSize // populated contracts: 24,576 bytes of distinct code
)

var (
	benchSlotPrefix    = func() *big.Int { return new(big.Int).Lsh(big.NewInt(0x51), 248) }()
	benchNewSlotPrefix = func() *big.Int { return new(big.Int).Lsh(big.NewInt(0x52), 248) }()
)

func benchAddr(b0, b1 byte, index uint32) common.Address {
	var a common.Address
	a.ByteValue[0], a.ByteValue[1] = b0, b1
	binary.BigEndian.PutUint32(a.ByteValue[16:], index)
	return a
}

var coldBenchStore func(*testing.T, string)

// benchEnv is the RocksDB-backed EVM state the classes run on.
type benchEnv struct {
	dir     string
	t       *testing.T
	sender  common.Address
	height  int64
	nonce   int64
	storage common.Address // the contract holding 10^6 slots
}

func (e *benchEnv) persist() {
	e.t.Helper()
	StateMutex.Lock()
	State.ResetTransient()
	StateMutex.Unlock()
	indexTestBlock(e.t, e.height)
	if err := PersistState(e.height); err != nil {
		e.t.Fatalf("persist at %d: %v", e.height, err)
	}
	e.height++
	StateMutex.Lock()
	err := State.DropCleanReads()
	StateMutex.Unlock()
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *benchEnv) install(addr common.Address, code []byte) {
	e.t.Helper()
	StateMutex.Lock()
	State.SetCode(addr, code)
	State.SetNonce(addr, 1)
	State.ResetTransient()
	StateMutex.Unlock()
}

// openBenchStore opens a fresh RocksDB under QWID_BENCH_DB_DIR or a temp
// dir and binds the EVM state to it; cleanup restores the memory state.
func openBenchStore(t *testing.T) string {
	t.Helper()
	parent := os.Getenv("QWID_BENCH_DB_DIR")
	if parent == "" {
		parent = t.TempDir()
	}
	dir, err := os.MkdirTemp(parent, "qwid-gas-bench-")
	if err != nil {
		t.Fatal(err)
	}
	pdb, err := (&database.BlockchainDB{}).InitPermanent(filepath.Join(dir, "blockchain"))
	if err != nil {
		t.Skipf("RocksDB unavailable: %v", err)
	}
	saved := database.MainDB
	database.MainDB = pdb
	t.Cleanup(func() {
		pdb.Close()
		database.MainDB = saved
		InitStateDB()
		os.RemoveAll(dir)
	})
	InitStateDB()
	initNativeAccountsBlocks()
	initTestStaking()
	return dir
}

// populateStorage writes 10^6 slots (key 0x51.. | i, value i+1) of the
// storage contract, persisted in chunks of 100,000.
func (e *benchEnv) populateStorage(code []byte) {
	e.t.Helper()
	e.install(e.storage, code)
	for i := 0; i < benchStorageSlots; i++ {
		var v common.Hash
		binary.BigEndian.PutUint64(v[24:], uint64(i)+1)
		StateMutex.Lock()
		State.SetState(e.storage, benchSlotKey(i), v)
		StateMutex.Unlock()
		if (i+1)%slotStoreChunk == 0 {
			e.persist()
		}
	}
}

// populateContracts gives n addresses of set b1 distinct 24,576-byte code
// (a STOP, then random bytes), persisted every 2,000 contracts. With
// jumpTail the code starts PUSH2 24575 JUMP and ends with 33 zero bytes and
// a JUMPDEST: a call jumps to the last byte, which makes the interpreter
// analyse the whole code (codeBitmap, once per contract and transaction).
func (e *benchEnv) populateContracts(b1 byte, n int, jumpTail bool) {
	e.t.Helper()
	code := make([]byte, benchCodeBytes)
	for i := 0; i < n; i++ {
		r := rand.New(rand.NewChaCha8([32]byte{b1, byte(i), byte(i >> 8), byte(i >> 16), byte(i >> 24)}))
		for j := 1; j < len(code); j += 8 {
			var w [8]byte
			binary.LittleEndian.PutUint64(w[:], r.Uint64())
			copy(code[j:], w[:])
		}
		code[0] = opSTOP
		if jumpTail {
			last := len(code) - 1
			copy(code, []byte{opPUSH2, byte(last >> 8), byte(last), opJUMP})
			for j := last - 33; j < last; j++ {
				code[j] = 0 // no PUSH operand reaches the last byte
			}
			code[last] = opJUMPDEST
		}
		e.install(benchAddr(0xC0, b1, uint32(i)+1), code)
		if (i+1)%2000 == 0 || i == n-1 {
			e.persist()
		}
	}
	StateMutex.Lock()
	last := State.GetCodeSize(benchAddr(0xC0, b1, uint32(n)))
	StateMutex.Unlock()
	if last != benchCodeBytes {
		e.t.Fatalf("contract set %#x: the last of %d contracts has %d bytes of code", b1, n, last)
	}
}

// benchClass is one class: its loop contract and its calldata per
// transaction; prepare runs before the timed block (untimed).
type benchClass struct {
	name    string
	note    string
	addr    common.Address // the contract the transactions call
	code    []byte         // installed at addr unless nil (already there)
	data    func(tx int) []byte
	prepare func(e *benchEnv, txs int)
	oneCall uint64 // precompile classes: the gas of one call of the main shape
}

type benchResult struct {
	oneCall, pcGas uint64
	name, note     string
	target, used   int64
	txs            int
	exec, commit   time.Duration
}

func word(v uint64) []byte {
	var w [32]byte
	binary.BigEndian.PutUint64(w[24:], v)
	return w[:]
}

func calldata(words ...uint64) []byte {
	var out []byte
	for _, w := range words {
		out = append(out, word(w)...)
	}
	return out
}

// txGasList splits target evenly into the fewest transactions of at most
// MaxGasUsage (150M: 11 of 13,636,363-13,636,364 gas).
func txGasList(target int64) []int64 {
	n := (target + common.MaxGasUsage - 1) / common.MaxGasUsage
	out := make([]int64, n)
	for i := range out {
		out[i] = target / n
		if int64(i) < target%n {
			out[i]++
		}
	}
	return out
}

func (e *benchEnv) run(c benchClass, target int64) benchResult {
	e.t.Helper()
	gas := txGasList(target)
	if c.code != nil {
		e.install(c.addr, c.code)
	}
	if c.prepare != nil {
		c.prepare(e, len(gas))
	}
	e.persist() // the class's setup is state below the measured block
	// The memtables go to SST files, where a node's state lives: the
	// measured block reads through RocksDB's files, not its write buffer.
	fo := grocksdb.NewDefaultFlushOptions()
	fo.SetWait(true)
	err := database.MainDB.GetLdb().Flush(fo)
	fo.Destroy()
	if err != nil {
		e.t.Fatalf("flush: %v", err)
	}
	if os.Getenv("QWID_BENCH_COLD") == "1" {
		if coldBenchStore == nil {
			e.t.Fatal("this platform cannot evict benchmark file pages")
		}
		coldBenchStore(e.t, e.dir)
	}
	txs := make([]transactionsDefinition.Transaction, len(gas))
	hashes := make([]common.Hash, len(gas))
	for i, g := range gas {
		e.nonce++
		tx := transactionsDefinition.Transaction{
			TxParam:  transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: e.sender, Nonce: e.nonce},
			TxData:   transactionsDefinition.TxData{Recipient: c.addr, OptData: c.data(i)},
			GasPrice: 1, GasUsage: g, Height: e.height,
		}
		ivPool(e.t, &tx)
		txs[i], hashes[i] = tx, tx.Hash
	}
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: e.height}, BlockTimeStamp: 1_700_000_000 + e.height*10},
		TransactionsHashes: hashes}

	start := time.Now()
	ok, _, _, _, rets := EvaluateSCForBlock(bl)
	exec := time.Since(start)
	if !ok {
		e.t.Fatalf("%s: the block failed", c.name)
	}
	start = time.Now()
	indexTestBlock(e.t, e.height)
	if err := PersistState(e.height); err != nil {
		e.t.Fatalf("%s: persist: %v", c.name, err)
	}
	commit := time.Since(start)
	e.height++
	StateMutex.Lock()
	err = State.DropCleanReads()
	StateMutex.Unlock()
	if err != nil {
		e.t.Fatal(err)
	}

	r := benchResult{oneCall: c.oneCall, name: c.name, note: c.note, target: target, txs: len(gas), exec: exec, commit: commit}
	for i, tx := range txs {
		ret, found := rets[[common.HashLength]byte(tx.Hash)]
		if !found || len(ret) != 64 {
			e.t.Fatalf("%s: transaction %d failed (no reply: %v, %d bytes)", c.name, i, found, len(ret))
		}
		left := new(big.Int).SetBytes(ret[:32]).Int64()
		r.used += gas[i] - left
		r.pcGas += new(big.Int).SetBytes(ret[32:]).Uint64()
	}
	return r
}

// precompileClass calls the precompile at `at` with each phase's input,
// the later phases using up what the first leaves. A cheap call is unrolled
// (up to 32 calls per loop test, about 4,000 gas of precompile) so the
// class measures the precompile, not the loop; the stack keeps the gas
// charged to the precompile, which finish returns.
func precompileClass(t *testing.T, name, note string, at common.Address, inputs ...[]byte) benchClass {
	t.Helper()
	pc := vm.PrecompiledContractsBerlin[at]
	if pc == nil {
		t.Fatalf("no precompile %x", at.GetBytes())
	}
	atWord := new(big.Int).SetBytes(at.ByteValue[:])
	var oneCall uint64
	var data []byte
	offs := make([]int, len(inputs))
	for i, in := range inputs {
		offs[i] = len(data)
		data = append(data, in...)
		for len(data)%32 != 0 {
			data = append(data, 0)
		}
	}
	retOff := uint64(len(data))
	a := newBenchAsm()
	if len(data) > 0 {
		a.push(uint64(len(data)))
		a.pushData(0)
		a.push(0)
		a.op(opCODECOPY)
	}
	a.push(0) // the precompile gas counter
	for i, in := range inputs {
		inOff, inLen := uint64(offs[i]), uint64(len(in))
		if in == nil { // a large zero input above the copied data
			inOff, inLen = retOff+64, sha256InputBytes
		}
		req := pc.RequiredGas(make([]byte, inLen))
		if in != nil {
			req = pc.RequiredGas(in)
		}
		if i == 0 {
			oneCall = req
		}
		k := min(max(4000/req, 1), 32)
		a.loop(fmt.Sprintf("p%d", i), k*(req*64/63+60)+3000, func() {
			for j := uint64(0); j < k; j++ {
				a.push(32)
				a.push(retOff)
				a.push(inLen)
				a.push(inOff)
				a.pushBig(atWord)
				a.op(opGAS, opSTATICCALL)
				a.failUnless()
			}
			a.push(k * req)
			a.op(opADD)
		})
	}
	a.finish(true)
	return benchClass{name: name, note: note, oneCall: oneCall, addr: benchAddr(0xBE, 0, 1), code: a.assemble(t, data),
		data: func(int) []byte { return calldata(1) }}
}

const sha256InputBytes = 32 * 1024

func modexpInput(base, exp, mod []byte) []byte {
	in := append(word(uint64(len(base))), word(uint64(len(exp)))...)
	in = append(in, word(uint64(len(mod)))...)
	in = append(in, base...)
	in = append(in, exp...)
	return append(in, mod...)
}

var modexpAt = common.BytesToVMAddress([]byte{5})

func evenModulus(seed byte, n int) []byte { m := oddModulus(seed, n); m[n-1] &^= 1; return m }

// longModexpClass calls MODEXP with base and mod and a 1,024-byte all-ones
// exponent; what a transaction has left below one such call goes to the
// same operands with a 32-byte all-ones exponent, so the class fills its
// target gas.
func longModexpClass(t *testing.T, name, note string, base, mod []byte) benchClass {
	t.Helper()
	long, short := modexpInput(base, allOnes(1024), mod), modexpInput(base, allOnes(32), mod)
	pc := vm.PrecompiledContractsBerlin[modexpAt]
	note = fmt.Sprintf("%s (%d gas); each tx's last calls with a 32-byte exponent (%d gas)", note, pc.RequiredGas(long), pc.RequiredGas(short))
	return precompileClass(t, name, note, modexpAt, long, short)
}

func randomBytes(seed byte, n int) []byte {
	r := rand.New(rand.NewChaCha8([32]byte{seed}))
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(r.Uint32())
	}
	return b
}

func oddModulus(seed byte, n int) []byte {
	m := randomBytes(seed, n)
	m[0] |= 0x80
	m[n-1] |= 1
	return m
}

func allOnes(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = 0xFF
	}
	return b
}

func blake2fInput(rounds uint32) []byte {
	in := make([]byte, 213)
	binary.BigEndian.PutUint32(in, rounds)
	copy(in[4:], randomBytes(9, 208))
	in[212] = 1
	return in
}

func pairingInput() []byte {
	g1 := new(bn256.G1).ScalarBaseMult(big.NewInt(7))
	g2 := new(bn256.G2).ScalarBaseMult(big.NewInt(11))
	return append(g1.Marshal(), g2.Marshal()...)
}

// opcodeClass is a loop contract whose state on the stack starts at the
// first calldata word.
func opcodeClass(t *testing.T, name, note string, b1 byte, setup func(a *benchAsm), loops ...struct {
	threshold uint64
	body      func(a *benchAsm)
}) benchClass {
	t.Helper()
	a := newBenchAsm()
	if setup != nil {
		setup(a)
	}
	a.push(0)
	a.op(opCALLDATALOAD) // [i]
	for k, l := range loops {
		body := l.body
		a.loop(fmt.Sprintf("l%d", k), l.threshold, func() { body(a) })
	}
	a.finish(false)
	return benchClass{name: name, note: note, addr: benchAddr(0xBE, b1, 1), code: a.assemble(t, nil),
		data: func(int) []byte { return calldata(1) }}
}

type benchLoop = struct {
	threshold uint64
	body      func(a *benchAsm)
}

// storageCode is the 10^6-slot contract's code: calldata (start, mode);
// mode 0 reads populated slots (start + k*7919 mod 10^6, k = 1..) and
// requires them non-zero, mode 1 writes new slots 0x52.. | start+k, mode 2
// reads populated slots like mode 0 and overwrites each with another
// non-zero value (2^32 + i).
func storageCode(t *testing.T) []byte {
	a := newBenchAsm()
	a.push(0)
	a.op(opCALLDATALOAD)
	a.push(32)
	a.op(opCALLDATALOAD) // [start, mode]
	a.op(opDUP1)
	a.push(1)
	a.op(opEQ)
	a.pushLabel("sstore")
	a.op(opJUMPI)
	a.push(2)
	a.op(opEQ)
	a.pushLabel("overwrite")
	a.op(opJUMPI) // [start]
	a.loop("sload", 3000, func() {
		a.push(7919)
		a.op(opADD)
		a.push(benchStorageSlots)
		a.op(opSWAP1, opMOD, opDUP1)
		a.pushBig(benchSlotPrefix)
		a.op(opOR, opSLOAD)
		a.failUnless()
	})
	a.pushLabel("done")
	a.op(opJUMP)
	a.label("overwrite")
	a.loop("sow", 8000, func() {
		a.push(7919)
		a.op(opADD)
		a.push(benchStorageSlots)
		a.op(opSWAP1, opMOD, opDUP1)
		a.pushBig(benchSlotPrefix)
		a.op(opOR) // [i, key]
		a.op(opDUP1, opSLOAD)
		a.failUnless()
		a.op(opDUP2)
		a.push(1 << 32)
		a.op(opADD, opSWAP1, opSSTORE) // slot[key] = 2^32 + i
	})
	a.pushLabel("done")
	a.op(opJUMP)
	a.label("sstore")
	a.op(opPOP)
	a.loop("sst", 25000, func() {
		a.op(opDUP1)
		a.push(1)
		a.op(opADD, opDUP2)
		a.pushBig(benchNewSlotPrefix)
		a.op(opOR, opSSTORE)
		a.push(1)
		a.op(opADD)
	})
	a.label("done")
	a.finish(false)
	return a.assemble(t, nil)
}

// contractSetClass walks contract set b1 from calldata start: body gets
// the address of contract i on the stack top ([i, addr]) and must leave [i].
func contractSetClass(t *testing.T, name, note string, b1 byte, minIterGas int64, threshold uint64, jumpTail bool, setup func(a *benchAsm), body func(a *benchAsm)) benchClass {
	first := benchAddr(0xC0, b1, 1)
	base := new(big.Int).SetBytes(first.ByteValue[:])
	c := opcodeClass(t, name, note, b1, setup, benchLoop{threshold: threshold, body: func(a *benchAsm) {
		a.op(opDUP1)
		a.pushBig(base)
		a.op(opADD) // [i, addr]
		body(a)
		a.push(1)
		a.op(opADD)
	}})
	perTx := common.MaxGasUsage/minIterGas + 1
	c.data = func(tx int) []byte { return calldata(uint64(int64(tx) * perTx)) }
	c.prepare = func(e *benchEnv, txs int) { e.populateContracts(b1, int(int64(txs)*perTx)+1, jumpTail) }
	return c
}

func cpuModel() string {
	b, err := os.ReadFile("/proc/cpuinfo")
	if err != nil {
		return "unknown (" + err.Error() + ")"
	}
	for _, line := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(k) == "model name" {
			return strings.TrimSpace(v)
		}
	}
	return "unknown"
}

// TestWorstCaseBlockSeconds prints, per class of expensive EVM work, the
// seconds a block filling MaxGasUsagePerBlock with it takes on this
// machine. It fails only when a class uses less than 99% of its target gas
// (it then measures nothing). QWID_BENCH_FRACTION (0 < f <= 1, default 1)
// runs every class at that fraction of the block, extrapolated linearly.
func TestWorstCaseBlockSeconds(t *testing.T) {
	if testing.Short() || !heavyTests() {
		t.Skip("worst-case block benchmark: heavy (a RocksDB store of 10^6 slots and ~5 GB of contract code; ~1.5 min and ~4.6 GB of RAM on a Ryzen 9 7900X) - only with QWID_HEAVY_TESTS=1, never under -short")
	}
	fraction := 1.0
	if s := os.Getenv("QWID_BENCH_FRACTION"); s != "" {
		f, err := strconv.ParseFloat(s, 64)
		if err != nil || f <= 0 || f > 1 {
			t.Fatalf("QWID_BENCH_FRACTION=%q: want 0 < f <= 1", s)
		}
		fraction = f
	}
	target := int64(float64(common.MaxGasUsagePerBlock) * fraction)

	dir := openBenchStore(t)
	sender := testAddress(0x81)
	account.ResetStateForTest()
	account.SetAccountForTest(account.Account{Address: sender.ByteValue, Balance: 1_000_000_000})
	e := &benchEnv{dir: dir, t: t, sender: sender, storage: benchAddr(0xBE, 0x5A, 1)}
	setupStart := time.Now()
	e.populateStorage(storageCode(t))
	t.Logf("store: RocksDB in %s, %d slots of one contract populated in %s", dir, benchStorageSlots, time.Since(setupStart).Round(time.Millisecond))

	initcodeWord := new(big.Int).Lsh(big.NewInt(0x61BFFE56), 224) // PUSH2 0xBFFE JUMP ...
	initcodeSetup := func(a *benchAsm) {
		a.pushBig(initcodeWord)
		a.push(0)
		a.op(opMSTORE)
		a.push(0x5B00) // JUMPDEST STOP at 49150..49151
		a.push(params.MaxInitCodeSize - 32)
		a.op(opMSTORE)
	}
	classes := []benchClass{
		precompileClass(t, "MODEXP 32/32/32", "32-byte base and odd modulus, 32-byte all-ones exponent (16 x 255 = 4,080 gas)", modexpAt,
			modexpInput(randomBytes(1, 32), allOnes(32), oddModulus(2, 32))),
		precompileClass(t, "MODEXP 32/4/32", "32-byte base and odd modulus, 4-byte all-ones exponent: the most work at the 500-gas floor (16 x 31 = 496)", modexpAt,
			modexpInput(randomBytes(20, 32), allOnes(4), oddModulus(21, 32))),
		precompileClass(t, "MODEXP 1/32/1", "1-byte base and modulus, 32-byte all-ones exponent (16 x 255 = 4,080 gas)", modexpAt,
			modexpInput([]byte{0x03}, allOnes(32), []byte{0xFB})),
		precompileClass(t, "MODEXP 512/32/512", "512-byte base and odd modulus, 32-byte all-ones exponent (2 x 64^2 x 255); each tx's last <16% with exponent 3", modexpAt,
			modexpInput(randomBytes(3, 512), allOnes(32), oddModulus(4, 512)),
			modexpInput(randomBytes(3, 512), []byte{3}, oddModulus(4, 512))),
		longModexpClass(t, "MODEXP 1/1024/1", "1-byte base and modulus 0xFB, 1,024-byte all-ones exponent (8,191 squarings)", []byte{0x03}, []byte{0xFB}),
		longModexpClass(t, "MODEXP 1/1024/1 ev", "as MODEXP 1/1024/1 with an EVEN modulus (0xFA: big.Int.Exp without Montgomery)", []byte{0x03}, []byte{0xFA}),
		longModexpClass(t, "MODEXP 8/1024/8", "8-byte base and odd modulus, 1,024-byte all-ones exponent", randomBytes(7, 8), oddModulus(8, 8)),
		longModexpClass(t, "MODEXP 8/1024/8 ev", "as MODEXP 8/1024/8 with an EVEN modulus (no Montgomery)", randomBytes(7, 8), evenModulus(8, 8)),
		longModexpClass(t, "MODEXP 16/1024/16", "16-byte base and odd modulus, 1,024-byte all-ones exponent", randomBytes(12, 16), oddModulus(13, 16)),
		longModexpClass(t, "MODEXP 16/1024/16 ev", "as MODEXP 16/1024/16 with an EVEN modulus", randomBytes(12, 16), evenModulus(13, 16)),
		longModexpClass(t, "MODEXP 32/1024/32", "32-byte base and odd modulus, 1,024-byte all-ones exponent: the largest operands of complexity 16", randomBytes(14, 32), oddModulus(15, 32)),
		longModexpClass(t, "MODEXP 32/1024/32 ev", "as MODEXP 32/1024/32 with an EVEN modulus", randomBytes(14, 32), evenModulus(15, 32)),
		longModexpClass(t, "MODEXP 33/1024/33", "33-byte base and odd modulus, 1,024-byte all-ones exponent: the smallest operands of complexity 2 x words^2 (50)", randomBytes(16, 33), oddModulus(17, 33)),
		longModexpClass(t, "MODEXP 33/1024/33 ev", "as MODEXP 33/1024/33 with an EVEN modulus", randomBytes(16, 33), evenModulus(17, 33)),
		longModexpClass(t, "MODEXP 40/1024/40", "40-byte base and odd modulus, 1,024-byte all-ones exponent: the largest operands of complexity 50", randomBytes(18, 40), oddModulus(19, 40)),
		longModexpClass(t, "MODEXP 40/1024/40 ev", "as MODEXP 40/1024/40 with an EVEN modulus", randomBytes(18, 40), evenModulus(19, 40)),
		longModexpClass(t, "MODEXP 64/1024/64", "64-byte base and odd modulus, 1,024-byte all-ones exponent", randomBytes(10, 64), oddModulus(11, 64)),
		precompileClass(t, "ORACLE 0x100", "the QWID price oracle precompile (100 gas), no input", vm.QwidPriceOracleAddress, []byte{}),
		precompileClass(t, "ORACLE 0x101", "the QWID rand oracle precompile (100 gas), no input", vm.QwidRandOracleAddress, []byte{}),
		precompileClass(t, "BN256 pairing", "0x08, one pair (k=1: 79,000 gas, the worst per gas), full Miller loop + final exp", common.BytesToVMAddress([]byte{8}),
			pairingInput()),
		opcodeClass(t, "BLOCKHASH", "the parent's hash, 400 times per loop test (25 gas each): read from the index once per execution", 0x40,
			nil,
			benchLoop{threshold: 11_000, body: func(a *benchAsm) {
				a.push(1)
				a.op(opNUMBER, opSUB)
				for range 400 {
					a.op(opDUP1, opBLOCKHASH, opPOP)
				}
				a.op(opPOP)
			}}),
		precompileClass(t, "BLAKE2F", "0x09, 50,000 rounds per call (1 gas per round)", common.BytesToVMAddress([]byte{9}),
			blake2fInput(50_000)),
		precompileClass(t, "SHA256 32 KiB", "0x02 over 32 KiB of memory per call", common.BytesToVMAddress([]byte{2}), nil),
		precompileClass(t, "RIPEMD160 32 KiB", "0x03 over 32 KiB per call; each tx's last <1% over 64 bytes", common.BytesToVMAddress([]byte{3}),
			nil, randomBytes(6, 64)),
		opcodeClass(t, "KECCAK256 1 MiB", "1 MiB of memory (its expansion, ~2.2M gas, once per tx); each tx's last <2% over 1 KiB", 0x20,
			nil,
			benchLoop{threshold: 200_000, body: func(a *benchAsm) { a.push(1 << 20); a.push(0); a.op(opSHA3, opPOP) }},
			benchLoop{threshold: 1_000, body: func(a *benchAsm) { a.push(1024); a.push(0); a.op(opSHA3, opPOP) }}),
		{name: "SLOAD cold", note: "distinct populated slots of the 10^6-slot contract, stride 7919, each checked non-zero",
			addr: e.storage, data: func(tx int) []byte {
				return calldata(uint64(int64(tx)*10_000*7919%benchStorageSlots), 0)
			}},
		{name: "SSTORE new", note: "new slots of the 10^6-slot contract (22,100 gas each); root and persist in commit",
			addr: e.storage, data: func(tx int) []byte { return calldata(uint64(tx)*1_000_000, 1) }},
		opcodeClass(t, "CREATE 49,152 B", "CREATE of 49,152-byte initcode jumping to its last byte (full JUMPDEST analysis), empty code, new record", 0xF0,
			initcodeSetup,
			benchLoop{threshold: 40_000, body: func(a *benchAsm) {
				a.push(params.MaxInitCodeSize)
				a.push(0)
				a.push(0)
				a.op(opCREATE)
				a.failUnless()
			}}),
		create2Class(t, initcodeSetup),
		{name: "SSTORE overwrite", note: "existing distinct slots of the 10^6-slot contract, non-zero -> other non-zero (5,000 gas each, read checked); root and persist in commit",
			addr: e.storage, data: func(tx int) []byte {
				return calldata(uint64(int64(tx+20)*10_000*7919%benchStorageSlots), 2) // cycle positions SLOAD cold does not use
			}},
		contractSetClass(t, "EXTCODESIZE cold", "distinct contracts with distinct 24,576-byte code, size checked", 0xE1, 2600, 4000, false, nil,
			func(a *benchAsm) {
				a.op(opEXTCODESIZE)
				a.push(benchCodeBytes)
				a.op(opEQ)
				a.failUnless()
			}),
		contractSetClass(t, "EXTCODECOPY cold", "the whole 24,576-byte distinct code of distinct contracts", 0xE2, 4900, 8000, false, nil,
			func(a *benchAsm) { // [i, addr]
				a.push(benchCodeBytes)
				a.op(opSWAP1)
				a.push(0)
				a.op(opSWAP1)
				a.push(0)
				a.op(opSWAP1) // [i, size, 0, 0, addr]
				a.op(opEXTCODECOPY)
			}),
		contractSetClass(t, "CALL cold", "CALL (no value) of distinct contracts with distinct 24,576-byte code (STOP first)", 0xE3, 2600, 5000, false, nil, benchCall),
		contractSetClass(t, "CALL cold+JUMPDEST", "CALL of distinct contracts, distinct 24,576-byte code starting PUSH2 24575 JUMP: codeBitmap of the whole code per call", 0xE4, 2600, 5000, true, nil, benchCall),
		opcodeClass(t, "LOG4 32 KiB", "LOG4 of 32 KiB of random memory (formatted into OutputLogs and stored); each tx's last <2% 256 bytes", 0xA4,
			func(a *benchAsm) { a.fillRandomMemory(32 * 1024) },
			benchLoop{threshold: 270_000, body: func(a *benchAsm) { benchLog(a, 32*1024) }},
			benchLoop{threshold: 5_000, body: func(a *benchAsm) { benchLog(a, 256) }}),
		balanceClass(t), // last: its 58,000 native accounts stay in every later state root
	}

	for i := range classes { // one fresh address per loop contract: code is set once
		if classes[i].code != nil {
			classes[i].addr = benchAddr(0xBD, byte(i+1), 1)
		}
	}
	var results []benchResult
	for _, c := range classes {
		r := e.run(c, target)
		t.Logf("%-20s %d txs, gas %d of %d, exec %s, commit %s", r.name, r.txs, r.used, r.target, r.exec.Round(time.Microsecond), r.commit.Round(time.Microsecond))
		results = append(results, r)
	}

	slowest := 0
	perBlock := func(r benchResult) float64 {
		return (r.exec + r.commit).Seconds() * float64(common.MaxGasUsagePerBlock) / float64(r.used)
	}
	for i, r := range results {
		if perBlock(r) > perBlock(results[slowest]) {
			slowest = i
		}
	}
	var out strings.Builder
	fmt.Fprintf(&out, "\nWORST-CASE BLOCK SECONDS (block gas %d)\n", common.MaxGasUsagePerBlock)
	fmt.Fprintf(&out, "machine: %s, %d cores, GOMAXPROCS %d, %s/%s, %s\n", cpuModel(), runtime.NumCPU(), runtime.GOMAXPROCS(0), runtime.GOOS, runtime.GOARCH, runtime.Version())
	fmt.Fprintf(&out, "each class at %.4g%% of the block (%d gas), s/150M extrapolated linearly; every class through the block path\n",
		100*fraction, target)
	fmt.Fprintf(&out, "(EvaluateSCForBlock + PersistState on RocksDB, 10^6-slot contract); exec = EVM, commit = state root + persist batch\n")
	fmt.Fprintf(&out, "%-20s %12s %7s %9s %9s %9s %8s %10s %8s %6s\n", "class", "gas used", "%", "exec s", "commit s", "total s", "Mgas/s", "s/150M", "1 call", "pc %")
	for i, r := range results {
		mark := ""
		if i == slowest {
			mark = "  <- slowest"
		}
		if r.used*100 < r.target*99 {
			mark += "  UNDER 99% OF THE TARGET GAS: measures less than a block"
		}
		total := (r.exec + r.commit).Seconds()
		call, share := "", ""
		if r.oneCall > 0 {
			call = strconv.FormatUint(r.oneCall, 10)
			share = fmt.Sprintf("%.1f", 100*float64(r.pcGas)/float64(r.used))
		}
		fmt.Fprintf(&out, "%-20s %12d %6.2f%% %9.3f %9.3f %9.3f %8.1f %10.3f %8s %6s%s\n", r.name, r.used,
			100*float64(r.used)/float64(r.target), r.exec.Seconds(), r.commit.Seconds(), total,
			float64(r.used)/total/1e6, perBlock(r), call, share, mark)
	}
	w := results[slowest]
	gasPerSec := float64(w.used) / (w.exec + w.commit).Seconds()
	fmt.Fprintf(&out, "slowest: %s, %.3f s per 150M-gas block; it stays under 2 s up to %.0fM gas and under 5 s up to %.0fM gas per block on this machine (linear, floored to whole millions)\n",
		w.name, perBlock(w), math.Floor(2*gasPerSec/1e6), math.Floor(5*gasPerSec/1e6))
	slowestOther := -1 // the slowest class that is not MODEXP
	for i, r := range results {
		if !isModexpClass(r) && (slowestOther < 0 || perBlock(r) > perBlock(results[slowestOther])) {
			slowestOther = i
		}
	}
	fmt.Fprintf(&out, "slowest non-MODEXP class: %s, %.3f s per 150M-gas block - no MODEXP class may be slower (design section 13)\n",
		results[slowestOther].name, perBlock(results[slowestOther]))
	fmt.Fprintf(&out, "1 call = the gas of one precompile call of the class's main shape; pc %% = share of the gas used charged by the precompile itself (the rest: CALL, stack, loop)\n")
	fmt.Fprintf(&out, "notes:\n")
	for _, r := range results {
		fmt.Fprintf(&out, "  %-20s %s\n", r.name, r.note)
	}
	if os.Getenv("QWID_BENCH_COLD") == "1" {
		fmt.Fprintln(&out, "  caches: RocksDB reopened and POSIX_FADV_DONTNEED applied to synced benchmark files before every measured block")
	} else {
		fmt.Fprintf(&out, "  caches: the OS page cache is WARM (the store was written by this process minutes before; nothing evicts it)\n")
		fmt.Fprintf(&out, "  and RocksDB's 256 MiB block cache may hold blocks the setup wrote; before every measured block the memtables\n")
		fmt.Fprintf(&out, "  are flushed to SST files and the EVM store's overlay read cache is dropped, so the cold-read classes read\n")
		fmt.Fprintf(&out, "  through RocksDB's files; no warm-up block runs before a measured one. A node whose state is not in RAM is slower.\n")
	}
	t.Log(out.String())

	for _, r := range results {
		if r.used*100 < r.target*99 {
			t.Errorf("%s used %d of %d gas (< 99%%): the class measures less than a full block", r.name, r.used, r.target)
		}
	}
	// The acceptance of the MODEXP pricing (stage 3E task 14, design section
	// 13): a block full of MODEXP is no slower than the slowest other class.
	if heavyTests() {
		for _, r := range results {
			if isModexpClass(r) && perBlock(r) > perBlock(results[slowestOther]) {
				t.Errorf("%s takes %.3f s per 150M-gas block, more than the slowest non-MODEXP class %s (%.3f s)",
					r.name, perBlock(r), results[slowestOther].name, perBlock(results[slowestOther]))
			}
		}
	}
}

func isModexpClass(r benchResult) bool { return strings.HasPrefix(r.name, "MODEXP ") }

// benchCall CALLs the address on the stack top ([i, addr] -> [i]) with no
// value, input or output, and requires success.
func benchCall(a *benchAsm) {
	for k := 0; k < 5; k++ { // retSize retOff argsSize argsOff value
		a.push(0)
		a.op(opSWAP1)
	}
	a.op(opGAS, opCALL)
	a.failUnless()
}

// create2Class CREATE2s the 49,152-byte initcode with a distinct salt per
// call (the calldata start, +1 a call): 32,000 + word gas + the Keccak of
// the initcode per call.
func create2Class(t *testing.T, setup func(a *benchAsm)) benchClass {
	c := opcodeClass(t, "CREATE2 49,152 B", "CREATE2 of the same 49,152-byte initcode as CREATE, distinct salts (initcode hashed per call)", 0xF5,
		setup,
		benchLoop{threshold: 60_000, body: func(a *benchAsm) {
			a.op(opDUP1) // salt
			a.push(params.MaxInitCodeSize)
			a.push(0)
			a.push(0)
			a.op(opCREATE2)
			a.failUnless()
			a.push(1)
			a.op(opADD)
		}})
	c.data = func(tx int) []byte { return calldata(uint64(tx)*1_000_000 + 1) }
	return c
}

// balanceClass reads BALANCE of distinct addresses, each a native account
// (balance 1) the class adds before its block: a cold account access that
// reads the native account map. The accounts stay, so every later state
// root covers them.
func balanceClass(t *testing.T) benchClass {
	const b1 = 0xBA
	first := benchAddr(0xC0, b1, 1)
	base := new(big.Int).SetBytes(first.ByteValue[:])
	c := opcodeClass(t, "BALANCE cold", "BALANCE of distinct addresses holding native accounts (balance checked non-zero); commit covers ~58,000 more accounts", b1, nil,
		benchLoop{threshold: 4000, body: func(a *benchAsm) {
			a.op(opDUP1)
			a.pushBig(base)
			a.op(opADD, opBALANCE)
			a.failUnless()
			a.push(1)
			a.op(opADD)
		}})
	perTx := common.MaxGasUsage/2600 + 1
	c.data = func(tx int) []byte { return calldata(uint64(int64(tx) * perTx)) }
	c.prepare = func(e *benchEnv, txs int) {
		for i := 0; i <= txs*int(perTx); i++ {
			a := benchAddr(0xC0, b1, uint32(i)+1)
			account.SetAccountForTest(account.Account{Address: a.ByteValue, Balance: 1})
		}
	}
	return c
}

func benchLog(a *benchAsm, size uint64) {
	for k := 0; k < 4; k++ {
		a.pushBytes(crypto.Keccak256Hash([]byte{byte(k)}).Bytes())
	}
	a.push(size)
	a.push(0)
	a.op(opLOG4)
}
