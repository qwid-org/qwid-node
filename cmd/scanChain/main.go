// Command scanChain checks a node's stored chain for history that the rules
// tightened by the 2026-12-05 audit (stage 1) would judge differently. Run it
// on a synced node BEFORE upgrading that network in place:
//
//	A. a transaction whose Amount, LockedAmount or ReleasePerBlock lies beyond
//	   the total supply (COORD-06: now refused by Verify);
//	B. a height at which more than one escrow transfer fell due (STATE-04: the
//	   settlement order is now height-then-hash; it matters only where one
//	   transfer depended on another - those groups are marked DEPENDENT);
//	C. a DEX order naming a contract that was not a registered token when it
//	   executed - registered neither by an earlier block nor by a deployment
//	   earlier in the same block (EVM-05: its balanceOf is no longer called);
//	D. a registered token whose name or symbol is not clean UTF-8 (EVM-04).
//
// Usage:
//
//	go run ./cmd/scanChain                 # whole chain
//	go run ./cmd/scanChain 1000 2000       # a range of heights
//
// It opens the database read-only (RocksDB secondary instance) and writes
// nothing, so it is safe while the node runs; a running node may hold
// unflushed blocks the scan cannot see yet, so the last few heights are best
// scanned with the node stopped. Check B takes each sender's escrow delay from
// the newest account snapshot: a delay changed after a transfer shifts its due
// height. Blocks and transactions are decoded with the signature
// schemes this build starts with: on a chain that voted in other schemes the
// scan reports what it cannot read instead of guessing. Exit status: 0 nothing found, 2 findings, 1 the scan could not run
// or could not read part of the chain.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// loadTx reads a transaction of a block without the delete-on-empty side
// effect of transactionsDefinition.LoadFromDBPoolTx.
func loadTx(hash []byte) (transactionsDefinition.Transaction, error) {
	var lastErr error
	for _, prefix := range [][]byte{common.TransactionDBPrefix[:], common.TransactionPoolHashesDBPrefix[:]} {
		bt, err := database.MainDB.Get(append(append([]byte{}, prefix...), hash...))
		if err != nil || len(bt) == 0 {
			lastErr = fmt.Errorf("not stored")
			continue
		}
		mt := &transactionsDefinition.Transaction{}
		tx, _, err := mt.GetFromBytes(bt)
		if err != nil {
			lastErr = err
			continue
		}
		return tx, nil
	}
	return transactionsDefinition.Transaction{}, lastErr
}

// applyGenesis sets, from genesis.json and without loading a wallet, the
// parameters the scan needs: the total supply (check A) and the attestation
// parameters, without which blocks of a chain with attestations do not decode.
func applyGenesis() (int64, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return 0, err
	}
	content, err := os.ReadFile(filepath.Join(home, ".qwid", "genesis", "config", "genesis.json"))
	if err != nil {
		return 0, err
	}
	var g struct {
		MaxTotalSupply              int64 `json:"max_total_supply"`
		AttestationSlots            int64 `json:"attestation_slots"`
		AttestationProducerPerMille int64 `json:"attestation_producer_per_mille"`
		AttestationBonusDenominator int64 `json:"attestation_bonus_denominator"`
		MinStakingForAttester       int64 `json:"min_staking_for_attester"`
	}
	if err := json.Unmarshal(content, &g); err != nil {
		return 0, err
	}
	if g.MaxTotalSupply <= 0 {
		return 0, fmt.Errorf("genesis.json has no positive max_total_supply")
	}
	common.MaxTotalSupply = g.MaxTotalSupply
	// As genesis.applyAttestationParams.
	common.AttestationSlots = g.AttestationSlots
	if g.AttestationProducerPerMille != 0 {
		common.AttestationProducerPerMille = g.AttestationProducerPerMille
	}
	if g.AttestationBonusDenominator != 0 {
		common.AttestationBonusDenominator = g.AttestationBonusDenominator
	}
	if g.MinStakingForAttester != 0 {
		common.MinStakingForAttester = g.MinStakingForAttester
	}
	return g.MaxTotalSupply, nil
}

// registeredBefore answers whether contract was a registered token in the
// state a block at height was applied on. Stage 2D: the EVM store holds the
// tip's state only, and a token's record carries the height of the block
// whose execution registered it (RegHeight); a registration is never undone
// except by a rewind, so "registered before height" is RegHeight <=
// height-1 - exact, from one read of the tip registry.
func registeredBefore(tokens map[[20]byte]stateDB.TokenInfo, contract common.Address, height int64) bool {
	ti, ok := tokens[contract.ByteValue]
	return ok && ti.RegHeight <= height-1
}

// registeredFor answers whether a DEX order naming contract in the block at
// height executed against a registered token: registered before the block,
// or registered by the block itself through a deployment placed EARLIER in
// it (deployedEarlier: the contracts the block's transactions before the
// order created) - block application runs the transactions in order and
// registers a token at its deploying transaction.
func registeredFor(tokens map[[20]byte]stateDB.TokenInfo, contract common.Address, height int64, deployedEarlier map[[20]byte]bool) bool {
	if registeredBefore(tokens, contract, height) {
		return true
	}
	ti, ok := tokens[contract.ByteValue]
	return ok && ti.RegHeight == height && deployedEarlier[contract.ByteValue]
}

func short(b []byte) string { return fmt.Sprintf("%x", b) }

func main() {
	supply, err := applyGenesis()
	if err != nil {
		fmt.Println("cannot read the chain parameters from genesis.json:", err)
		os.Exit(1)
	}

	if err := database.InitDBReadOnly(filepath.Join(os.TempDir(), "qwid-scanchain-secondary")); err != nil {
		fmt.Println("cannot open database:", err)
		os.Exit(1)
	}
	defer database.CloseDB()

	top, err := blocks.LastHeightStoredInBlocks()
	if err != nil || top < 0 {
		fmt.Println("cannot determine last stored block height:", err)
		os.Exit(1)
	}
	from, to := int64(0), top
	if len(os.Args) >= 3 {
		f, err1 := strconv.ParseInt(os.Args[1], 10, 64)
		t, err2 := strconv.ParseInt(os.Args[2], 10, 64)
		if err1 != nil || err2 != nil || f < 0 || t < f {
			fmt.Println("usage: scanChain [fromHeight toHeight]")
			os.Exit(1)
		}
		from = f
		if t < to {
			to = t
		}
	}
	fmt.Printf("scanning heights %d..%d (last stored block %d), total supply %d\n", from, to, top, supply)

	// Escrow delays as of the newest account snapshot (check B).
	accountsLoaded := false
	if ah, err := account.LastHeightStoredInAccounts(); err == nil && ah >= 0 {
		if err := account.LoadAccounts(ah); err == nil {
			accountsLoaded = true
		}
	}
	if !accountsLoaded {
		fmt.Println("WARNING: no account snapshot could be loaded - check B (escrow settlements) is skipped")
	}

	// The token registry of the tip, read once (checks C and D).
	evmState, err := stateDB.OpenStateDB(stateDB.NewDBBackend(database.MainDB))
	if err != nil {
		fmt.Println("UNREADABLE EVM state:", err)
		os.Exit(1)
	}
	tokens, err := evmState.GetAllRegisteredTokens()
	if err != nil {
		fmt.Println("UNREADABLE token registry at the tip:", err)
		os.Exit(1)
	}
	var findings, unread, txCount, dexOrders int
	var settlements []settlement

	for h := from; h <= to; h++ {
		block, err := blocks.LoadBlock(h)
		if err != nil {
			fmt.Printf("UNREADABLE block %d: %v\n", h, err)
			unread++
			continue
		}
		deployedEarlier := map[[20]byte]bool{} // contracts created by this block so far
		for _, hash := range block.GetBlockTransactionsHashes() {
			tx, err := loadTx(hash.GetBytes())
			if err != nil {
				fmt.Printf("UNREADABLE tx %s of block %d: %v\n", short(hash.GetBytes()), h, err)
				unread++
				continue
			}
			txCount++
			sender := tx.GetSenderAddress()

			if bad := outOfRangeFields(tx); len(bad) > 0 {
				findings++
				fmt.Printf("A block %d tx %s sender %s: %v beyond the total supply (amount=%d locked=%d releasePerBlock=%d)\n",
					h, short(hash.GetBytes()), sender.GetHex(), bad, tx.TxData.Amount, tx.GetLockedAmount(), tx.GetReleasePerBlock())
			}

			if isDexOrder(tx) {
				dexOrders++
				if !registeredFor(tokens, tx.ContractAddress, h, deployedEarlier) {
					findings++
					fmt.Printf("C block %d tx %s sender %s: DEX order names contract %s, not a registered token before this block\n",
						h, short(hash.GetBytes()), sender.GetHex(), tx.ContractAddress.GetHex())
				}
			}

			// A deployment's stored body carries the contract it created
			// (an execution output, written by block application).
			if tx.TxData.Recipient == common.EmptyAddress() && tx.ContractAddress.ByteValue != ([20]byte{}) {
				deployedEarlier[tx.ContractAddress.ByteValue] = true
			}

			if accountsLoaded {
				acc, exists := account.GetAccountByAddressBytes(sender.GetBytes())
				if exists && transactionsDefinition.HeldPoolOf(tx, acc, exists) == transactionsDefinition.HeldEscrow && !tx.IsCommitmentRegistration() {
					settlements = append(settlements, settlement{
						Hash: hash, Sender: sender, Recipient: tx.TxData.Recipient,
						TxHeight: tx.GetHeight(), Due: tx.GetHeight() + acc.TransactionDelay,
					})
				}
			}
		}
		if (h-from+1)%10000 == 0 {
			fmt.Printf("... height %d, %d transactions\n", h, txCount)
		}
	}

	var infoGroups int
	for _, g := range groupSettlements(settlements, top) {
		if !g.Dependent {
			infoGroups++
			continue
		}
		findings++
		fmt.Printf("B height %d: %d escrow transfers due together, DEPENDENT (settlement order can decide which are paid):\n", g.Height, len(g.Entries))
		for _, e := range g.Entries {
			fmt.Printf("    tx %s height %d %s -> %s\n", short(e.Hash.GetBytes()), e.TxHeight, e.Sender.GetHex(), e.Recipient.GetHex())
		}
	}

	// Check D: the token registry at the tip, in address order.
	addrs := make([][20]byte, 0, len(tokens))
	for a := range tokens {
		addrs = append(addrs, a)
	}
	sort.Slice(addrs, func(i, j int) bool { return bytes.Compare(addrs[i][:], addrs[j][:]) < 0 })
	for _, a := range addrs {
		if ti := tokens[a]; badTokenText(ti.Name) || badTokenText(ti.Symbols) {
			findings++
			fmt.Printf("D token %x: name %q symbol %q is not clean UTF-8\n", a, ti.Name, ti.Symbols)
		}
	}
	tokenCount := len(tokens)

	fmt.Printf("\nscanned %d blocks, %d transactions, %d DEX orders, %d escrow transfers, %d registered tokens\n",
		to-from+1, txCount, dexOrders, len(settlements), tokenCount)
	if infoGroups > 0 {
		fmt.Printf("info: %d heights had several independent escrow transfers due together (order cannot matter)\n", infoGroups)
	}
	switch {
	case findings > 0:
		fmt.Printf("RESULT: %d finding(s) - do not upgrade this network in place before each is understood\n", findings)
		if unread > 0 {
			fmt.Printf("        and %d item(s) could not be read\n", unread)
		}
		database.CloseDB()
		os.Exit(2)
	case unread > 0:
		fmt.Printf("RESULT: nothing found, but %d item(s) could not be read - the scan is incomplete\n", unread)
		database.CloseDB()
		os.Exit(1)
	default:
		fmt.Println("RESULT: nothing found")
	}
}
