package oracles

import (
	"errors"
	"fmt"
	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"sort"
	"sync"
)

type PriceOracle struct {
	Price  int64 `json:"price"`
	Height int64 `json:"height"`
	Staked int64 `json:"staked"`
}

var (
	PriceOracles        = make(map[uint8]PriceOracle)
	PriceOraclesRWMutex sync.RWMutex

	// oracleProofs retains the raw signed nonce-transaction bytes per delegated
	// id so a block producer can embed them as provenance proofs for the
	// aggregated oracle values.
	oracleProofs        = make(map[uint8]oracleProof)
	oracleProofsRWMutex sync.RWMutex
)

type oracleProof struct {
	height  int64
	txBytes []byte
}

// SaveOracleProof stores the signed nonce transaction backing a delegated
// account's oracle submission, keeping only the most recent height (mirroring
// SavePriceOracle).
func SaveOracleProof(delegatedAccount common.Address, height int64, txBytes []byte) error {
	return saveOracleProof(delegatedAccount, height, txBytes, false)
}

// ReplaceOracleProof is SaveOracleProof that also replaces the proof stored
// for the same height: the nonce service's KEYS-04 replacement of a nonce
// that does not count (blocks.ProofCounts) by one that does. It goes with
// ReplacePriceOracle, so the two stores keep one submission.
func ReplaceOracleProof(delegatedAccount common.Address, height int64, txBytes []byte) error {
	return saveOracleProof(delegatedAccount, height, txBytes, true)
}

func saveOracleProof(delegatedAccount common.Address, height int64, txBytes []byte, replace bool) error {
	id, err := common.GetIDFromDelegatedAccountAddress(delegatedAccount)
	if err != nil {
		return err
	}
	if (id <= 0) || (id >= 256) {
		return fmt.Errorf("delegated account is invalid: %d", id)
	}
	oracleProofsRWMutex.Lock()
	defer oracleProofsRWMutex.Unlock()

	// See SavePriceOracle: the proof must back the submission that was
	// actually retained, so it follows the same strictly-newer rule.
	p, exists := oracleProofs[uint8(id)]
	if !exists || p.height < height || (replace && p.height == height) {
		cp := make([]byte, len(txBytes))
		copy(cp, txBytes)
		oracleProofs[uint8(id)] = oracleProof{height: height, txBytes: cp}
	}
	return nil
}

// GenerateOracleProofs returns the stored proof transactions for delegated
// accounts whose submission is still fresh at height, in strictly ascending id
// order (matching GeneratePriceData).
func GenerateOracleProofs(height int64) [][]byte {
	oracleProofsRWMutex.RLock()
	defer oracleProofsRWMutex.RUnlock()
	ids := make([]uint8, 0, len(oracleProofs))
	for id, p := range oracleProofs {
		// Not from the future either: blocks.authenticateOracleProofs rejects a
		// proof above the block's height, and after a rewind the store can
		// still hold submissions from the abandoned, higher branch.
		if p.height <= height && height <= p.height+common.OraclesHeightDistance {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(a, b int) bool { return ids[a] < ids[b] })
	out := make([][]byte, 0, len(ids))
	for _, id := range ids {
		out = append(out, oracleProofs[id].txBytes)
	}
	return out
}

func SavePriceOracle(price int64, height int64, delegatedAccount common.Address, staked int64) error {
	return savePriceOracle(price, height, delegatedAccount, staked, false)
}

// ReplacePriceOracle is SavePriceOracle that also replaces the submission of
// the same height (KEYS-04, see ReplaceOracleProof).
func ReplacePriceOracle(price int64, height int64, delegatedAccount common.Address, staked int64) error {
	return savePriceOracle(price, height, delegatedAccount, staked, true)
}

func savePriceOracle(price int64, height int64, delegatedAccount common.Address, staked int64, replace bool) error {
	id, err := common.GetIDFromDelegatedAccountAddress(delegatedAccount)
	if err != nil {
		return err
	}

	if (id <= 0) || (id >= 256) {
		return fmt.Errorf("delegated account is invalid: %d", id)
	}
	PriceOraclesRWMutex.Lock()
	defer PriceOraclesRWMutex.Unlock()

	// Strictly newer only: accepting a resubmission at the same height let a
	// delegated account replace its submission after seeing the others'.
	// SaveOracleProof follows the same rule - blocks.matchOracleData requires
	// the (id, height, value) triple in a block to equal the one inside the
	// signed proof, so the two stores must keep the same submission.
	po, exists := PriceOracles[uint8(id)]
	if !exists || po.Height < height || (replace && po.Height == height) {
		PriceOracles[uint8(id)] = PriceOracle{
			Price:  price,
			Height: height,
			Staked: staked,
		}
	} else {
		return errors.New("invalid height in price oracle")
	}

	return nil
}

func GeneratePriceData(height int64) ([]byte, []int64, int64) {
	priceData := make([]byte, 0)
	prices := []int64{}
	staked := int64(0)
	PriceOraclesRWMutex.RLock()
	defer PriceOraclesRWMutex.RUnlock()
	ids := make([]uint8, 0, len(PriceOracles))
	for i := range PriceOracles {
		ids = append(ids, i)
	}
	sort.Slice(ids, func(a, b int) bool { return ids[a] < ids[b] })
	for _, i := range ids {
		po := PriceOracles[i]
		// Same window as GenerateOracleProofs - the block's price data must be
		// exactly the values of its proofs.
		if po.Height <= height && height <= po.Height+common.OraclesHeightDistance && po.Price > 0 {
			priceData = append(priceData, i)
			priceData = append(priceData, common.GetByteInt64(po.Height)...)
			priceData = append(priceData, common.GetByteInt64(po.Price)...)
			prices = append(prices, po.Price)
			staked += po.Staked
		}
	}
	return priceData, prices, staked
}

func ParsePriceData(priceData []byte) (map[uint8]PriceOracle, []int64, int64, error) {
	parsedData := make(map[uint8]PriceOracle)
	dataLen := len(priceData)
	prices := []int64{}
	allStaked := int64(0)

	if dataLen%17 != 0 {
		return nil, nil, 0, fmt.Errorf("invalid priceData length: %d", dataLen)
	}

	prevID := -1
	for i := 0; i < dataLen; i += 17 {
		id := priceData[i]
		// Require strictly ascending delegated ids. This makes the aggregation
		// canonical (no producer-controlled ordering) and forbids repeating one
		// id to inflate the represented stake past the 2/3 threshold.
		if int(id) <= prevID {
			return nil, nil, 0, fmt.Errorf("priceData delegated ids must be strictly ascending, got %d after %d", id, prevID)
		}
		prevID = int(id)
		height := common.GetInt64FromByte(priceData[i+1 : i+9])
		price := common.GetInt64FromByte(priceData[i+9 : i+17])
		// S4-09: generation only ever proposes positive prices; so must data.
		if price <= 0 {
			return nil, nil, 0, fmt.Errorf("priceData entry for delegated id %d has non-positive price %d", id, price)
		}
		prices = append(prices, price)
		staked := account.GetDelegated(int(id)).Total
		allStaked += staked
		parsedData[id] = PriceOracle{
			Price:  price,
			Height: height,
			Staked: staked,
		}
	}

	return parsedData, prices, allStaked, nil
}

// noPriceFrom is the first block without a QWD price: QWD is not traded, so
// there is none to report. From it on a block's price is 0, "not established",
// whatever its proofs submit; blocks below keep the one they carry. A listing
// needs a release that sets the height a price starts at. Like
// blocks.PolicyFeeActivation, which it equals, it changes the live network
// without a new genesis and so is NOT in the protocol constants. A variable
// for the tests alone.
var noPriceFrom int64 = 100_000

// NoPriceFrom is that block, for the operator's log.
func NoPriceFrom() int64 { return noPriceFrom }

// SetNoPriceFromForTest moves it and returns what restores it.
func SetNoPriceFromForTest(height int64) func() {
	saved := noPriceFrom
	noPriceFrom = height
	return func() { noPriceFrom = saved }
}

// BlockPrice is the price the block at height carries, the one rule producer
// and validator share: 0 from noPriceFrom on, else the price of its data
// (PriceFromData), else - none established - its parent's (S4-06): accepting 0
// there let any producer zero the price by embedding too few proofs. Data that
// does not parse is an error at every height.
func BlockPrice(height, totalStaked int64, priceData []byte, parent int64) (int64, error) {
	price, err := PriceFromData(priceData, totalStaked)
	switch {
	case err != nil && !errors.Is(err, ErrPriceNotEstablished):
		return 0, err
	case height >= noPriceFrom:
		return 0, nil
	case err != nil:
		return parent, nil
	}
	return price, nil
}

// PriceWhereNone reports whether a block at height carries a price although
// none may: what a header shows before any state is read. A node without the
// rule goes on carrying the old price, and its branch, sound in every other
// check, would make this node rewind for it again and again.
func PriceWhereNone(height, price int64) bool { return height >= noPriceFrom && price != 0 }

// VerifyPriceOracle checks a block's price against its oracle data (BlockPrice);
// fallback is the parent's price. Stake comes from the current snapshot, which
// block application keeps at the parent's.
func VerifyPriceOracle(height int64, totalStaked int64, priceBlock int64, priceData []byte, fallback int64) bool {
	price, err := BlockPrice(height, totalStaked, priceData, fallback)
	return err == nil && price == priceBlock
}

// CalculatePriceOracle is the price of the submissions this node holds for
// height, computed exactly as a block's price is (PriceFromData).
func CalculatePriceOracle(height int64, totalStaked int64) (int64, []byte, error) {
	priceData, _, _ := GeneratePriceData(height)
	price, err := PriceFromData(priceData, totalStaked)
	return price, priceData, err
}

func Median(prices []int64) int64 {
	mid := len(prices) / 2
	if len(prices)%2 == 0 {
		// a + (b-a)/2: (a+b)/2 overflowed for large prices (S4-09). Prices are
		// positive (ParsePriceData), so b-a cannot overflow.
		a, b := prices[mid-1], prices[mid]
		return a + (b-a)/2
	}
	return prices[mid]
}

// ErrPriceNotEstablished is PriceFromData's answer when the data sets no
// price: the block carries its parent's price forward.
var ErrPriceNotEstablished = errors.New("price not established: the embedded submissions carry at most 2/3 of the eligible stake, or no price has more than half of it on each side")

// PriceFromData computes a block's price from its oracle data, the one rule
// VerifyPriceOracle checks and the producer applies: stake from the current
// (parent) snapshot, totalStaked the eligible stake T. ErrPriceNotEstablished
// means the block carries the parent's price forward; any other error is
// data that does not parse.
func PriceFromData(priceData []byte, totalStaked int64) (int64, error) {
	parsed, _, staked, err := ParsePriceData(priceData)
	if err != nil {
		return 0, err
	}
	if staked <= 2*totalStaked/3 {
		return 0, ErrPriceNotEstablished
	}
	return majorityPrice(parsed, staked, totalStaked)
}

// majorityPrice is the chain price (R2-SALE-07; audit 2026-11-12 F-CONS-02
// weighed the submissions by stake): with the submissions ordered by price, L
// is the lowest price with more than half of the eligible stake T at or below
// it, and it is the price only when more than half of T also lies at or above
// it. Otherwise - an exact half split included - no price is established.
//
// The producer chooses which proofs to embed (it alone knows which nonces it
// received), up to a third of T may be missing, and the median of what was
// embedded let a producer holding just over a third of T set the price: it
// embedded its own submissions and only as much honest stake as the 2/3 bar
// needed. Measured against T, moving the price outside every honest report
// takes more than half of T. Freezing it takes less, as before: a third of T
// withheld keeps every block below the 2/3 bar, and half of T reporting
// another price leaves no majority. Every term is at most the supply (below
// 2^58), so the doubled sums fit an int64.
func majorityPrice(subs map[uint8]PriceOracle, embedded, total int64) (int64, error) {
	type entry struct{ price, stake int64 }
	entries := make([]entry, 0, len(subs))
	for _, po := range subs {
		entries = append(entries, entry{po.Price, po.Staked})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].price < entries[j].price })
	below, cum := int64(0), int64(0) // below: the stake at prices under the current one
	for i, e := range entries {
		if i > 0 && e.price != entries[i-1].price {
			below = cum
		}
		cum += e.stake
		if 2*cum > total {
			if 2*(embedded-below) > total {
				return e.price, nil
			}
			return 0, ErrPriceNotEstablished
		}
	}
	return 0, ErrPriceNotEstablished
}

// DropSubmissionsAbove forgets price submissions and their proofs from heights
// above height. A rewind calls it with the new tip + 1 (the height of the next
// block's nonces): entries from the abandoned branch would otherwise sit above
// the chain, where the strictly-newer save rule refuses every fresh submission
// until the chain regrows past them, and the producer embeds proofs the block
// verifier rejects as "not fresh".
func DropSubmissionsAbove(height int64) {
	PriceOraclesRWMutex.Lock()
	for id, po := range PriceOracles {
		if po.Height > height {
			delete(PriceOracles, id)
		}
	}
	PriceOraclesRWMutex.Unlock()
	oracleProofsRWMutex.Lock()
	for id, p := range oracleProofs {
		if p.height > height {
			delete(oracleProofs, id)
		}
	}
	oracleProofsRWMutex.Unlock()
}
