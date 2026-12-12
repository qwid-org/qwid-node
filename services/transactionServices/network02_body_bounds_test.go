package transactionServices

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// NETWORK-02 / LEDGER-01 / H5: the bodies of the verified run had a count
// bound only. A body declaring gas outside [MinGasUsage, MaxGasUsage] fails
// Verify on every node and in every state, so on bx it is bad by itself.

func TestBxBodyOutsideGasBoundsIsBadByItself(t *testing.T) {
	c, charges := wiredPool(t)
	t.Cleanup(ClearExpectedTxBodies)
	over := transfer(t, c, 70)
	over.GasUsage = common.MaxGasUsage + 1
	c.X.SignTx(t, &over)
	under := transfer(t, c, 71)
	under.GasUsage = under.MinGasUsage() - 1
	c.X.SignTx(t, &under)
	deliverExpected(t, over, under)
	for name, tx := range map[string]transactionsDefinition.Transaction{"above MaxGasUsage": over, "below MinGasUsage": under} {
		h := tx.Hash.GetBytes()
		if storedInD0(tx) || transactionsPool.PoolsTx.IsProvisional(h) {
			t.Fatalf("%s: a body declaring gas outside its bounds was stored (provisional %v)", name, transactionsPool.PoolsTx.IsProvisional(h))
		}
		if !BodyExpected(h) {
			t.Fatalf("%s: the expectation was not put back", name)
		}
	}
	if *charges != 1 {
		t.Fatalf("a frame of bodies bad by themselves charged %d time(s), want once", *charges)
	}
}

// The rule is judged for every body of a frame, not only for the
// maxIntrinsicChecksPerFrame bodies whose key possession proof is checked.
func TestBxFrameOfBodiesOutsideGasBounds(t *testing.T) {
	_, charges := wiredPool(t)
	t.Cleanup(ClearExpectedTxBodies)
	frame := make([]transactionsDefinition.Transaction, 0, 3*maxIntrinsicChecksPerFrame)
	for i := 0; i < cap(frame); i++ {
		tx := keylessTxN(t, 0x700+i)
		tx.GasUsage = common.MaxGasUsage + 1
		if err := tx.CalcHashAndSet(); err != nil {
			t.Fatal(err)
		}
		frame = append(frame, tx)
	}
	deliverExpected(t, frame...)
	for i, tx := range frame {
		if storedInD0(tx) {
			t.Fatalf("body %d of %d declaring gas above MaxGasUsage was stored", i+1, len(frame))
		}
	}
	if *charges != 1 {
		t.Fatalf("the frame charged %d time(s), want once", *charges)
	}
}

// maxRunBody is the largest body the bx decoder takes: OptData up to the
// per-transaction gas ceiling and a signature at the decoder's 65,536 bytes,
// declaring exactly its floor.
func maxRunBody(t *testing.T, marker byte) transactionsDefinition.Transaction {
	t.Helper()
	tx := keylessTx(t, marker)
	tx.TxData.Recipient.ByteValue = [common.AddressLength]byte{0xD1, 0xD1, marker} // no DEX account
	tx.TxData.OptData = make([]byte, (common.MaxGasUsage-30_000)/100)
	tx.GasUsage = tx.MinGasUsage()
	sig, err := common.GetSignatureFromBytes(make([]byte, 65_536), tx.TxParam.Sender)
	if err != nil {
		t.Fatal(err)
	}
	tx.Signature = sig
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	return tx
}

// The largest run body bx stores provisional, and what the run's count share
// alone would let one batch of such bodies hold.
func TestLargestProvisionalRunBody(t *testing.T) {
	wiredPool(t)
	t.Cleanup(ClearExpectedTxBodies)
	big := maxRunBody(t, 0x71)
	deliverExpected(t, big)
	if !storedInD0(big) || !transactionsPool.PoolsTx.IsProvisional(big.Hash.GetBytes()) {
		t.Fatal("the largest decodable body was not stored provisional")
	}
	size := len(big.GetBytes())
	t.Logf("largest provisional run body: %d bytes; x %d marks = %d bytes; one account's run budget %d takes %d of them",
		size, transactionsPool.ProvisionalRunShare(), size*transactionsPool.ProvisionalRunShare(),
		transactionsPool.RunPayerBytes(), transactionsPool.RunPayerBytes()/size)
}

// listRun expects the bodies' hashes for the run header of payer.
func listRun(payer int, txs ...transactionsDefinition.Transaction) {
	hashes := make([][]byte, 0, len(txs))
	for _, tx := range txs {
		hashes = append(hashes, tx.Hash.GetBytes())
	}
	ListRunBodies(payer, false, hashes)
}

// The run's bx bodies are charged to the account of the run header listing
// them: one account past its budget refuses its own bodies - not stored, the
// expectation put back with its payer, nobody charged - and nobody else's.
func TestRunBodiesChargedToListingAccountOnBx(t *testing.T) {
	_, charges := wiredPool(t)
	withFreshBodyPool(t)
	t.Cleanup(ClearExpectedTxBodies)
	if got := transactionsPool.RunPayerBytes(); got != 743_505_000 {
		t.Fatalf("run budget per account %d, want 21 x FallbackPayerBytes() = 743,505,000", got)
	}
	own := []transactionsDefinition.Transaction{maxRunBody(t, 0x72), maxRunBody(t, 0x73), maxRunBody(t, 0x74)}
	other := maxRunBody(t, 0x75)
	size := len(own[0].GetBytes())
	saved := transactionsPool.RunPayerBytes
	transactionsPool.RunPayerBytes = func() int { return 2 * size }
	t.Cleanup(func() { transactionsPool.RunPayerBytes = saved })
	listRun(3, own...)
	listRun(4, other)
	OnMessage(provisionalPeer, bxMessage(append(own, other)...))
	stored := 0
	for _, tx := range own {
		switch {
		case storedInD0(tx):
			stored++
		case !BodyExpected(tx.Hash.GetBytes()):
			t.Fatal("the expectation of a body refused for its account's bytes was not put back")
		}
	}
	if stored != 2 || transactionsPool.PoolsTx.RunCharged(3) != 2*size {
		t.Fatalf("account 3: %d bodies stored, %d bytes charged - want 2 within its budget", stored, transactionsPool.PoolsTx.RunCharged(3))
	}
	if !storedInD0(other) || transactionsPool.PoolsTx.RunCharged(4) != size {
		t.Fatal("account 3's full budget refused a body account 4's header listed")
	}
	if *charges != 0 {
		t.Fatal("a body refused for its account's budget charged its relay")
	}
	// The put-back expectation kept its payer: account 4's header listing
	// the refused body too gives it room.
	var refused transactionsDefinition.Transaction
	for _, tx := range own {
		if !storedInD0(tx) {
			refused = tx
		}
	}
	listRun(4, refused)
	OnMessage(provisionalPeer, bxMessage(refused))
	if !storedInD0(refused) || transactionsPool.PoolsTx.RunCharged(4) != 2*size || transactionsPool.PoolsTx.RunCharged(3) != 2*size {
		t.Fatalf("the refused body listed by account 4 too: stored %v, charges 3=%d 4=%d", storedInD0(refused),
			transactionsPool.PoolsTx.RunCharged(3), transactionsPool.PoolsTx.RunCharged(4))
	}
}

// A verified run body is charged too, and refused when its account is full.
func TestVerifiedRunBodyChargedOnBx(t *testing.T) {
	c, charges := wiredPool(t)
	withFreshBodyPool(t)
	t.Cleanup(ClearExpectedTxBodies)
	a, b := transfer(t, c, 72), transfer(t, c, 73)
	saved := transactionsPool.RunPayerBytes
	transactionsPool.RunPayerBytes = func() int { return len(a.GetBytes()) }
	t.Cleanup(func() { transactionsPool.RunPayerBytes = saved })
	listRun(5, a, b)
	OnMessage(provisionalPeer, bxMessage(a))
	if !storedInD0(a) || transactionsPool.PoolsTx.IsProvisional(a.Hash.GetBytes()) {
		t.Fatal("a verified run body was not stored verified")
	}
	if got := transactionsPool.PoolsTx.RunCharged(5); got != len(a.GetBytes()) {
		t.Fatalf("a verified run body charged its account %d bytes, want %d", got, len(a.GetBytes()))
	}
	OnMessage(provisionalPeer, bxMessage(b))
	if storedInD0(b) || !BodyExpected(b.Hash.GetBytes()) {
		t.Fatal("a verified run body past its account's budget was stored, or its expectation lost")
	}
	if *charges != 0 {
		t.Fatal("a verified body refused for its account's budget charged its relay")
	}
}

// runHashes is n distinct hashes tagged tag.
func runHashes(tag byte, n int) [][]byte {
	out := make([][]byte, n)
	for i := range out {
		b := make([]byte, common.HashLength)
		b[0], b[1], b[2], b[3] = tag, byte(i>>16), byte(i>>8), byte(i)
		out[i] = b
	}
	return out
}

// The run's expectation set keeps a floor of one batch for a configured
// server's batch: other runs filling the shared part refuse it nothing.
func TestRunExpectationFloorForConfiguredServer(t *testing.T) {
	ClearExpectedTxBodies()
	t.Cleanup(ClearExpectedTxBodies)
	limit := common.MaxBatchBodies()
	if got := len(ListRunBodies(1, false, runHashes(0xA1, limit))); got != limit {
		t.Fatalf("fixture: %d of %d taken", got, limit)
	}
	if got := ListRunBodies(2, false, runHashes(0xA2, 1)); len(got) != 0 {
		t.Fatal("an unconfigured run took a hash past the shared part")
	}
	floor := runHashes(0xA9, limit)
	if got := len(ListRunBodies(9, true, floor)); got != limit {
		t.Fatalf("a configured server's batch had %d of %d hashes taken past a full shared part", got, limit)
	}
	if got := ListRunBodies(10, true, runHashes(0xAA, 1)); len(got) != 0 {
		t.Fatal("a hash past the floor was taken")
	}
	if !RunBodyFloor(floor[0]) || RunBodyFloor(runHashes(0xA1, 1)[0]) {
		t.Fatal("the floor mark is on the wrong hashes")
	}
	// A floor expectation taken and put back keeps its floor and its place.
	ok, _, payers, isFloor, rearm := takeExpectedBody(floor[0])
	if !ok || !isFloor || len(payers) != 1 || payers[0] != 9 {
		t.Fatalf("take: ok %v floor %v payers %v", ok, isFloor, payers)
	}
	rearm()
	if !RunBodyExpected(floor[0]) || !RunBodyFloor(floor[0]) {
		t.Fatal("the floor expectation was not put back")
	}
}

// End to end on bx: three accounts' runs fill the shared bytes and marks
// with provisional bodies; a fourth unconfigured account's body is refused,
// a configured server's batch is stored in full, nobody is charged.
func TestBxRunFloorForConfiguredServer(t *testing.T) {
	_, charges := wiredPool(t)
	withFreshBodyPool(t)
	t.Cleanup(ClearExpectedTxBodies)
	withRunShare(t, 2)
	n := 0x900
	next := func() transactionsDefinition.Transaction { n++; return keylessTxN(t, n) }
	probe := next()
	size := len(probe.GetBytes())
	saved := transactionsPool.RunPayerBytes
	transactionsPool.RunPayerBytes = func() int { return 2 * size }
	t.Cleanup(func() { transactionsPool.RunPayerBytes = saved })
	deliver := func(payer int, floor bool) transactionsDefinition.Transaction {
		t.Helper()
		tx := next()
		if len(tx.GetBytes()) != size {
			t.Fatalf("fixture: body of %d bytes, want %d", len(tx.GetBytes()), size)
		}
		ListRunBodies(payer, floor, [][]byte{tx.Hash.GetBytes()})
		OnMessage(provisionalPeer, bxMessage(tx))
		return tx
	}
	for id := 1; id <= 3; id++ {
		for i := 0; i < 2; i++ {
			if tx := deliver(id, false); !storedInD0(tx) {
				t.Fatalf("account %d's body %d within the shared part was not stored", id, i+1)
			}
		}
	}
	if tx := deliver(4, false); storedInD0(tx) || !BodyExpected(tx.Hash.GetBytes()) {
		t.Fatal("an unconfigured account's body past the shared part was stored, or its expectation lost")
	}
	for i := 0; i < 2; i++ {
		tx := deliver(9, true)
		if !storedInD0(tx) || !transactionsPool.PoolsTx.IsProvisional(tx.Hash.GetBytes()) {
			t.Fatalf("a configured server's body %d was not stored provisional past full shared parts", i+1)
		}
	}
	if *charges != 0 {
		t.Fatalf("charged %d time(s)", *charges)
	}
}
