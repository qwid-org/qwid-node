// Package genesis maintains access to the genesis file.
package genesis

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
	"github.com/qwid-org/qwid-node/wallet"
	"math"
	"os"
	"path/filepath"
	"strings"
)

type GenesisStaking struct {
	Account            string `json:"account"`
	Amount             int64  `json:"amount"`
	LockedAmount       int64  `json:"locked_amount"`
	ReleasedPerBlock   int64  `json:"released_per_block"`
	DelegatedAccount   int16  `json:"delegated_account"`
	OperationalAccount bool   `json:"operational_account"`
	// pub_key and pub_key_2 make the entry's identity, which Account must
	// equal; both or neither (a bare address).
	PubKey  string `json:"pub_key"`
	PubKey2 string `json:"pub_key_2,omitempty"`
}

type GenesisTransactions struct {
	Account                 string `json:"account"`
	Amount                  int64  `json:"amount"`
	LockedAmount            int64  `json:"locked_amount"`
	ReleasedPerBlock        int64  `json:"released_per_block"`
	DelegatedAccount        int16  `json:"delegated_account"`
	PubKey                  string `json:"pub_key"` // ignored (stage 2B): genesis transactions register no key
	Signature               string `json:"signature"`
	EscrowTransactionsDelay int64  `json:"escrow_transactions_delay"`
	MultiSignNumber         uint8  `json:"multi_sign_number"`
	MultiSignAddresses      string `json:"multi_sign_addresses"`
}

// Genesis represents the genesis file.
type Genesis struct {
	EVMAliases             map[string]string     `json:"evm_aliases,omitempty"`
	MultisigExpiryHeight   int64                 `json:"multisig_expiry_height,omitempty"`
	ConsensusRules         string                `json:"consensus_rules,omitempty"`
	Timestamp              int64                 `json:"date"`
	ChainID                int16                 `json:"chain_id"`   // The chain id represents an unique id for this running instance.
	Difficulty             int32                 `json:"difficulty"` // How difficult it needs to be to solve the work problem.
	RewardRatio            float64               `json:"reward_ratio"`
	BlockTimeInterval      int64                 `json:"block_time_interval"`
	MaxTotalSupply         int64                 `json:"max_total_supply"`
	InitSupply             int64                 `json:"init_supply"`
	MaxGasUsage            int64                 `json:"max_gas_usage"`
	MaxGasPrice            int64                 `json:"max_gas_price"`
	MaxPeersConnected      int                   `json:"max_peers_connected"`
	NumberOfHashesInBucket int64                 `json:"number_of_hashes_in_bucket"`
	NumberOfBlocksInBucket int64                 `json:"number_of_blocks_in_bucket"`
	MinStakingForNode      int64                 `json:"min_staking_for_node"`
	MinStakingUser         int64                 `json:"min_staking_user"`
	OraclesHeightDistance  int64                 `json:"oracles_height_distance"`
	VotingHeightDistance   int64                 `json:"voting_height_distance"`
	StakedBalances         []GenesisStaking      `json:"staked_balances"`
	Transactions           []GenesisTransactions `json:"transactions"`
	Signature              string                `json:"signature"`
	OperatorPubKey         string                `json:"operator_pub_key"`
	// The operator's second key. Required (stage 2B): the operator's
	// identity is IdentityAddress of the ids of operator_pub_key and this key.
	// omitempty only keeps the digest of configs without it (the pinned test
	// config) as it was; such a config is refused at load.
	OperatorPubKey2              string `json:"operator_pub_key_2,omitempty"`
	MaxTransactionDelay          int64  `json:"max_transaction_delay"`
	MaxTransactionInMultiSigPool int64  `json:"max_transaction_in_multi_sig_pool"`
	MessageInitialization        []byte `json:"message_initialization"`
	MaxMessageSizeBytes          int32  `json:"max_message_size_bytes"`
	// Attestations (docs/SPEC_attestation_difficulty.md). Optional:
	// omitempty keeps the digest of a genesis without them unchanged, and an
	// absent attestation_slots leaves attestations off.
	AttestationSlots            int64 `json:"attestation_slots,omitempty"`
	AttestationProducerPerMille int64 `json:"attestation_producer_per_mille,omitempty"`
	MinStakingForAttester       int64 `json:"min_staking_for_attester,omitempty"`
}

// genesisDigestKind is the domain of GenesisConfigDigest (v2: with the
// binary's protocol constants, stage 3E section 11).
const genesisDigestKind = "QWID-genesis-v2"

// networkAliases checks the native spelling before any allocation is copied into
// a fixed-size key. A flagged, short or overlong account would credit another key.
func (g Genesis) networkAliases() (*common.EVMAliasTable, error) {
	table, err := common.ParseEVMAliases(g.EVMAliases)
	if err != nil || common.AddressLength == 20 {
		return table, err
	}
	check := func(text string) error {
		raw, err := hex.DecodeString(text)
		if err != nil || len(raw) != common.AddressLength {
			return fmt.Errorf("expected a %d-byte native address", common.AddressLength)
		}
		if table.Shadows(common.SetByteAddress([common.AddressLength]byte(raw))) {
			return fmt.Errorf("EVM alias supplied as a native address")
		}
		return nil
	}
	for i, st := range g.StakedBalances {
		if err := check(st.Account); err != nil {
			return nil, fmt.Errorf("staked_balances[%d].account: %w", i, err)
		}
	}
	for i, tx := range g.Transactions {
		if err := check(tx.Account); err != nil {
			return nil, fmt.Errorf("transactions[%d].account: %w", i, err)
		}
		for _, signer := range strings.Split(tx.MultiSignAddresses, ",") {
			if signer == "" {
				continue
			}
			if err := check(signer); err != nil {
				return nil, fmt.Errorf("transactions[%d].multi_sign_addresses: %w", i, err)
			}
		}
	}
	return table, nil
}

// GenesisConfigDigest hashes the whole genesis configuration - consensus
// parameters, staking allocation, genesis transactions - except the header
// signature, which signs over this digest (S9-01), together with the
// binary's protocol constants (stage 3E section 11, DOCS-03):
//
//	H( LB("QWID-genesis-v2") || H(canonical JSON, signature blanked) || ProtocolConstantsDigest )
//
// so it covers the config AND the compiled consensus values: two builds that
// judge blocks differently give two digests, two ChainTags, two networks. It
// is stored as the genesis block's StateRoot, so it enters the genesis
// BlockHash that peers compare in the hi handshake (GB): a node started from
// a different genesis.json - or another build - has a different chain
// identity and is refused, instead of syncing and then forking on the first
// block the two judge apart. Genesis has no parent state to commit to, so the
// field is free at height 0 (VerifyStateRoot skips it).
func GenesisConfigDigest(g Genesis) (common.Hash, error) {
	if !common.SupportsConsensusRules(g.ConsensusRules) {
		return common.Hash{}, fmt.Errorf("unknown consensus_rules %q", g.ConsensusRules)
	}
	if g.MultisigExpiryHeight < 0 {
		return common.Hash{}, fmt.Errorf("negative multisig_expiry_height")
	}
	if _, err := g.networkAliases(); err != nil {
		return common.Hash{}, err
	}
	g.Signature = ""
	b, err := json.Marshal(g)
	if err != nil {
		return common.Hash{}, err
	}
	configHash, err := common.CalcHashToByte(b)
	if err != nil {
		return common.Hash{}, err
	}
	pd := g.ProtocolDigest()
	pre := common.BytesToLenAndBytes([]byte(genesisDigestKind))
	pre = append(pre, configHash...)
	pre = append(pre, pd[:]...)
	h, err := common.CalcHashToByte(pre)
	if err != nil {
		return common.Hash{}, err
	}
	return common.GetHashFromBytes(h), nil
}

// ErrRemovedGenesisField: a genesis config carries a field stage 3E removed.
var ErrRemovedGenesisField = errors.New("genesis config carries a removed field")

// removedGenesisFields are the genesis.json keys stage 3E removed (rollout
// table, ruling R1): the difficulty controller's constants and the block and
// pool sizes are compiled (sections 4 and 11), the attestation bonus is
// stake-weighted (section 1). A config still carrying one is refused rather
// than read with the value silently ignored.
var removedGenesisFields = []struct{ key, why string }{
	{"difficulty_multiplier", "the difficulty controller's constants are compiled"},
	{"difficulty_change", "the difficulty controller's constants are compiled"},
	{"max_transactions_per_block", "the block size is a compiled protocol constant (5000)"},
	{"max_transaction_in_pool", "the pool size is a compiled protocol constant (50000)"},
	{"attestation_bonus_denominator", "the attestation bonus is stake-weighted"},
}

// DecodeConfig decodes a genesis.json as every reader of one does (the
// node's Load, ChainTagFromFile, genesisTool): a config carrying a removed
// field is refused, naming it.
func DecodeConfig(content []byte) (Genesis, error) {
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(content, &keys); err != nil {
		return Genesis{}, err
	}
	for _, f := range removedGenesisFields {
		if _, ok := keys[f.key]; ok {
			return Genesis{}, fmt.Errorf("%w: %q is no longer a genesis field (%s); remove it and sign the "+
				"config again (docs/genesis-procedure.md)", ErrRemovedGenesisField, f.key, f.why)
		}
	}
	var g Genesis
	if err := json.Unmarshal(content, &g); err != nil {
		return Genesis{}, err
	}
	return g, nil
}

// genesisIdentity is an identity genesis registers keys for. Its address is
// derived from its two public keys (stage 2B, design sections 1 and 7):
// IdentityAddress(key id of the first, key id of the second). Nothing in the
// config states it except a staking entry's "account", which must agree.
type genesisIdentity struct {
	entry   string        // the config entry it comes from, for messages
	first   common.PubKey // slot 1: operator_pub_key / pub_key
	second  common.PubKey // slot 2: operator_pub_key_2 / pub_key_2
	address common.Address
}

// genesisSchemes are the signature schemes of genesis' two slots: the
// compiled defaults (crypto/oqs NewConfigEnc1/2, from which common's init
// sets the configuration a fresh node starts with); genesis.json names none.
// Everything genesis judges by scheme - its keys' lengths, its header's
// scheme bytes, its header and transaction signatures - reads them here,
// never the process-wide configuration (GOV-04), which on a node that has
// followed the chain holds its later schemes.
func genesisSchemes() (*oqs.ConfigEnc, *oqs.ConfigEnc) {
	return oqs.NewConfigEnc1(), oqs.NewConfigEnc2()
}

// genesisSigNames are the names of genesisSchemes.
func genesisSigNames() (string, string) {
	c1, c2 := genesisSchemes()
	return c1.SigName, c2.SigName
}

// genesisSigName is genesisSigNames' name of one slot.
func genesisSigName(primary bool) string {
	n1, n2 := genesisSigNames()
	return common.SchemeOfSlot(primary, n1, n2)
}

// genesisSchemesRefusal says why genesis cannot start on these two schemes
// (nil when it can): each must be a fixed-length scheme
// (oqs.FixedLengthSignatureSchemes, stage 3E section 5), the primary must fit
// the P2P handshake (blocks.PrimaryHandshakeBoundRefusal, ruling R10), and a key's slot is
// told by its length
// (common.PubKeyInSlots), so the two slots never run schemes of one
// public-key length - slot 2 would be unregistrable. Scheme replacements keep
// the rule (blocks.checkEncryptionChangeShape).
func genesisSchemesRefusal(sigName, sigName2 string) error {
	// Only fixed-length schemes are ever in force (stage 3E section 5): one
	// signature length, so one encoding per signature.
	for _, s := range []struct{ slot, name string }{{"primary", sigName}, {"secondary", sigName2}} {
		if oqs.IsFixedLengthSignatureScheme(s.name) && !oqs.ProtocolSchemeAllowed(s.name) {
			return fmt.Errorf("genesis %s scheme %q is excluded from the protocol roster", s.slot, s.name)
		}
		if !oqs.IsFixedLengthSignatureScheme(s.name) {
			return fmt.Errorf("genesis %s scheme %q is not a fixed-length signature scheme", s.slot, s.name)
		}
	}
	l1, err := oqs.PubKeyLength(sigName)
	if err != nil {
		return fmt.Errorf("genesis primary scheme %q: %w", sigName, err)
	}
	l2, err := oqs.PubKeyLength(sigName2)
	if err != nil {
		return fmt.Errorf("genesis secondary scheme %q: %w", sigName2, err)
	}
	if l1 == l2 {
		return fmt.Errorf("genesis schemes %q and %q have one public-key length (%d): the slots must differ in it", sigName, sigName2, l1)
	}
	// The primary key and its signature travel in the P2P handshake: the
	// bounds a voted primary obeys hold for the default too (ruling R10).
	sig1, err := oqs.SignatureLengthOf(sigName)
	if err != nil {
		return fmt.Errorf("genesis primary scheme %q: %w", sigName, err)
	}
	if err := blocks.PrimaryHandshakeBoundRefusal(sigName, l1, sig1); err != nil {
		return fmt.Errorf("genesis primary %w", err)
	}
	return nil
}

// genesisKey decodes one public key of a genesis entry for its slot.
func genesisKey(entry, field, keyHex string, primary bool) (common.PubKey, error) {
	if keyHex == "" {
		return common.PubKey{}, fmt.Errorf("%s: %s is required - an identity is derived from its two keys "+
			"(go run ./cmd/genesisTool keys prints both)", entry, field)
	}
	b, err := hex.DecodeString(keyHex)
	if err != nil {
		// The wallet file stores keys as base64 (PubKey.ByteValue is a
		// []byte), so pasting one from there lands here.
		return common.PubKey{}, fmt.Errorf("%s: %s is not hex (%d characters): %v - "+
			"take the keys from go run ./cmd/genesisTool keys, not from the wallet file", entry, field, len(keyHex), err)
	}
	sigName, sigName2 := genesisSigNames()
	if !common.IsValidPubKeyLength(len(b), primary, sigName, sigName2) {
		slot := "secondary"
		if primary {
			slot = "primary"
		}
		return common.PubKey{}, fmt.Errorf("%s: %s is %d bytes, which is no key of the %s scheme %s",
			entry, field, len(b), slot, common.SchemeOfSlot(primary, sigName, sigName2))
	}
	id, err := common.PubKeyToAddress(b, primary)
	if err != nil {
		return common.PubKey{}, fmt.Errorf("%s: %s: %w", entry, field, err)
	}
	return common.PubKey{ByteValue: b, Address: id, Primary: primary}, nil
}

// genesisIdentityOf derives the identity of a genesis entry from its two
// keys; both are required.
func genesisIdentityOf(entry, firstHex, secondHex string) (genesisIdentity, error) {
	firstField, secondField := "pub_key", "pub_key_2"
	if entry == "operator" {
		firstField, secondField = "operator_pub_key", "operator_pub_key_2"
	}
	first, err := genesisKey(entry, firstField, firstHex, true)
	if err != nil {
		return genesisIdentity{}, err
	}
	second, err := genesisKey(entry, secondField, secondHex, false)
	if err != nil {
		return genesisIdentity{}, err
	}
	if first.Address.ByteValue == second.Address.ByteValue {
		return genesisIdentity{}, fmt.Errorf("%s: %s and %s are one key", entry, firstField, secondField)
	}
	id := common.IdentityAddress(first.Address, second.Address)
	first.MainAddress, second.MainAddress = id, id
	return genesisIdentity{entry: entry, first: first, second: second, address: id}, nil
}

// IdentityFromKeys is the identity address a genesis entry with these two
// public keys (hex: pub_key and pub_key_2, or operator_pub_key and
// operator_pub_key_2) stands for.
func IdentityFromKeys(firstHex, secondHex string) (common.Address, error) {
	id, err := genesisIdentityOf("keys", firstHex, secondHex)
	return id.address, err
}

// WalletKeys is a wallet's genesis entry, what an operator sends the chain
// owner: the fields of its staking entry. The genesis operator's PubKey and
// PubKey2 are also operator_pub_key and operator_pub_key_2.
type WalletKeys struct {
	Account string `json:"account"`
	PubKey  string `json:"pub_key"`
	PubKey2 string `json:"pub_key_2"`
}

// KeysOfWallet is w's genesis entry: its two public keys (hex) and the
// identity they make, which must be the wallet's address - a wallet still on
// another address would put an identity into the config that its node does
// not sign as.
func KeysOfWallet(w *wallet.Wallet) (WalletKeys, error) {
	if w == nil {
		return WalletKeys{}, fmt.Errorf("no wallet")
	}
	k := WalletKeys{
		PubKey:  hex.EncodeToString(w.Account1.PublicKey.GetBytes()),
		PubKey2: hex.EncodeToString(w.Account2.PublicKey.GetBytes()),
	}
	id, err := IdentityFromKeys(k.PubKey, k.PubKey2)
	if err != nil {
		return WalletKeys{}, fmt.Errorf("wallet %d: %w", w.WalletNumber, err)
	}
	if id.ByteValue != w.MainAddress.ByteValue {
		return WalletKeys{}, fmt.Errorf("wallet %d: its address %s is not the identity %s of its two keys",
			w.WalletNumber, w.MainAddress.GetHex(), id.GetHex())
	}
	k.Account = id.GetHex()
	return k, nil
}

// deriveGenesisIdentities derives the operator's identity and that of every
// staking entry carrying keys (stakers, by entry index), and refuses a config
// that cannot be right:
//   - a missing second key (operator_pub_key_2, or pub_key_2 next to a
//     pub_key): an identity is derived from both;
//   - a staking entry whose "account" is not the identity of its keys;
//   - two entries of different identities sharing a key (one key, one
//     identity, KEYS-01). An entry repeating its own identity's keys - the
//     operator and its staking entry - is fine.
//
// Staking entries without keys stay bare addresses, as do genesis
// transaction recipients: their owners open them on chain.
func deriveGenesisIdentities(g Genesis) (genesisIdentity, map[int]genesisIdentity, error) {
	if err := genesisSchemesRefusal(genesisSigNames()); err != nil {
		return genesisIdentity{}, nil, err
	}
	op, err := genesisIdentityOf("operator", g.OperatorPubKey, g.OperatorPubKey2)
	if err != nil {
		return genesisIdentity{}, nil, err
	}
	owners := map[[common.AddressLength]byte]genesisIdentity{}
	claim := func(id genesisIdentity) error {
		for _, k := range []common.PubKey{id.first, id.second} {
			prev, seen := owners[k.Address.ByteValue]
			if seen && prev.address != id.address {
				return fmt.Errorf("key %s is a key of %s (identity %s) and of %s (identity %s): "+
					"one key belongs to one identity", k.Address.GetHex(), prev.entry, prev.address.GetHex(),
					id.entry, id.address.GetHex())
			}
			if !seen {
				owners[k.Address.ByteValue] = id
			}
		}
		return nil
	}
	if err := claim(op); err != nil {
		return genesisIdentity{}, nil, err
	}
	stakers := map[int]genesisIdentity{}
	for i, s := range g.StakedBalances {
		entry := fmt.Sprintf("staked_balances[%d] (account %s)", i, s.Account)
		if s.PubKey == "" && s.PubKey2 == "" {
			continue
		}
		if s.PubKey == "" {
			return genesisIdentity{}, nil, fmt.Errorf("%s: pub_key_2 without pub_key", entry)
		}
		id, err := genesisIdentityOf(entry, s.PubKey, s.PubKey2)
		if err != nil {
			return genesisIdentity{}, nil, err
		}
		stated, err := hex.DecodeString(s.Account)
		if err != nil || !bytes.Equal(stated, id.address.GetBytes()) {
			return genesisIdentity{}, nil, fmt.Errorf("staked_balances[%d]: account %s is not the identity %s its pub_key and pub_key_2 make "+
				"(an identity address is derived from both keys: go run ./cmd/genesisTool keys prints it)",
				i, s.Account, id.address.GetHex())
		}
		if err := claim(id); err != nil {
			return genesisIdentity{}, nil, err
		}
		stakers[i] = id
	}
	return op, stakers, nil
}

// initGenesisOperators sets each delegated account's operator to the
// candidate of the genesis staking allocation (stage 2C), from height 0,
// nothing pending; none when no operational staker holds stake in it. A
// genesis lock is the staker's own, so it counts in full.
func initGenesisOperators() {
	for n := 1; n < 256; n++ {
		account.RecordOperatorCandidate(n, 0)
	}
}

// isDexAccountHex reports whether acc, a config's hex account, is the DEX
// pool account (common.GetDexAccountAddress). An account that does not decode
// is not it; other checks refuse such an entry.
func isDexAccountHex(acc string) bool {
	b, err := hex.DecodeString(acc)
	if err != nil {
		return false
	}
	a, err := common.BytesToAddress(b)
	return err == nil && a.ByteValue == common.GetDexAccountAddress().ByteValue
}

// validateGenesisStakePositions checks the same address and delegated id used
// as the staking key, before allocating supply or registering identities.
func validateGenesisStakePositions(g Genesis) error {
	type position struct {
		addr [common.AddressLength]byte
		id   int16
	}
	seen := make(map[position]int, len(g.StakedBalances))
	for i, allocation := range g.StakedBalances {
		addr, err := hex.DecodeString(allocation.Account)
		if err != nil {
			return fmt.Errorf("staked_balances[%d]: invalid account: %w", i, err)
		}
		key := position{id: allocation.DelegatedAccount}
		copy(key.addr[:], addr)
		if previous, ok := seen[key]; ok {
			return fmt.Errorf("staked_balances[%d] duplicates staked_balances[%d] for account %x in delegated account %d", i, previous, key.addr, key.id)
		}
		seen[key] = i
	}
	return nil
}

// validateGenesisLocks refuses a genesis allocation or transaction whose
// lock breaks the schedule rule (stage 2C: every lock releases in full
// within common.MaxLockBlocks), naming the entry and the minimum release
// rate. 0/0 - no lock - is valid. A lock never names the DEX pool account
// as its staker (Task 11 fix round 1). A staking position - staker and
// delegated id, over staked_balances and transactions alike - holds at most
// common.MaxActiveLocks genesis locks (R4-STATE-01): every genesis lock is
// the staker's own and unreleased at height 0, so the block that would add
// one more is refused at creation (account.LockCounts.CanAdd).
func validateGenesisLocks(g Genesis) error {
	type position struct {
		addr [common.AddressLength]byte
		id   int16
	}
	locks := map[position]account.LockCounts{}
	check := func(entry, acc string, id int16, locked, release int64) error {
		if locked != 0 && isDexAccountHex(acc) {
			return fmt.Errorf("%s (account %s): a genesis lock cannot name the DEX account as its staker", entry, acc)
		}
		if err := transactionsDefinition.LockScheduleRefusal(locked, release); err != nil {
			return fmt.Errorf("%s (account %s): locked_amount %d at released_per_block %d is refused "+
				"(minimum release rate %d per block, ~5 years at most): %w", entry, acc, locked, release,
				account.MinLockRelease(locked), err)
		}
		if locked == 0 {
			return nil
		}
		addr, err := hex.DecodeString(acc)
		if err != nil {
			return fmt.Errorf("%s: invalid account: %w", entry, err)
		}
		key := position{id: id}
		copy(key.addr[:], addr) // as SetGenesisStake and genesisRecipient read it
		c := locks[key]
		if !c.CanAdd(false) {
			return fmt.Errorf("%s (account %s): more than %d genesis locks in delegated account %d",
				entry, acc, common.MaxActiveLocks, id)
		}
		c.Total++
		locks[key] = c
		return nil
	}
	for i, s := range g.StakedBalances {
		if err := check(fmt.Sprintf("staked_balances[%d]", i), s.Account, s.DelegatedAccount, s.LockedAmount, s.ReleasedPerBlock); err != nil {
			return err
		}
	}
	for i, tx := range g.Transactions {
		if err := check(fmt.Sprintf("transactions[%d]", i), tx.Account, tx.DelegatedAccount, tx.LockedAmount, tx.ReleasedPerBlock); err != nil {
			return err
		}
	}
	return nil
}

// registerGenesisIdentity registers both keys of a genesis identity under it
// at height 0, never voidable, through the routine block application uses
// (list entry and record for each, so the key lists name their owner).
func registerGenesisIdentity(id genesisIdentity) error {
	sigName, sigName2 := genesisSigNames()
	for _, k := range []common.PubKey{id.first, id.second} {
		if err := blocks.RegisterGenesisKey(k, sigName, sigName2); err != nil {
			return fmt.Errorf("%s: cannot register key %s: %w", id.entry, k.Address.GetHex(), err)
		}
	}
	return nil
}

func CreateBlockFromGenesis(genesis Genesis) blocks.Block {
	if err := validateGenesisStakePositions(genesis); err != nil {
		logger.GetLogger().Fatal("genesis: ", err)
	}
	initSupplyWithoutStaked := common.InitSupply
	for _, balance := range genesis.StakedBalances {
		initSupplyWithoutStaked -= balance.Amount
	}
	op, stakers, err := deriveGenesisIdentities(genesis)
	if err != nil {
		logger.GetLogger().Fatalf("genesis: %v", err)
	}
	if err := registerGenesisIdentity(op); err != nil {
		logger.GetLogger().Fatalf("genesis: %v", err)
	}
	addressOp1 := op.address
	account.SetBalance(addressOp1.ByteValue, initSupplyWithoutStaked)

	walletNonce := int64(0)
	blockTransactionsHashesBytes := [][]byte{}
	blockTransactionsHashes := []common.Hash{}
	for _, genTx := range genesis.Transactions {
		a, err := genesisRecipient(genTx)
		if err != nil {
			logger.GetLogger().Fatalf("genesis: %v", err)
		}
		tx := GenesisTransaction(addressOp1, a, genTx, walletNonce, genesis.Timestamp)
		err = tx.StoreToDBPoolTx(common.TransactionPoolHashesDBPrefix[:])
		if err != nil {
			logger.GetLogger().Fatalf("cannot store transaction of genesis block %v", err)
		}
		blockTransactionsHashesBytes = append(blockTransactionsHashesBytes, tx.GetHash().GetBytes())
		blockTransactionsHashes = append(blockTransactionsHashes, tx.GetHash())
		walletNonce++
	}
	for i, stkTx := range genesis.StakedBalances {

		ab, err := hex.DecodeString(stkTx.Account)
		if err != nil {
			logger.GetLogger().Fatal("cannot decode address from string in genesis block")
		}
		addrb := [common.AddressLength]byte{}
		copy(addrb[:], ab)
		if id, ok := stakers[i]; ok {
			if err := registerGenesisIdentity(id); err != nil {
				logger.GetLogger().Fatalf("genesis: %v", err)
			}
		}
		if err := account.SetGenesisStake(addrb, int(stkTx.DelegatedAccount), stkTx.Amount, stkTx.LockedAmount, stkTx.ReleasedPerBlock, genesis.Timestamp, stkTx.OperationalAccount); err != nil {
			logger.GetLogger().Fatalf("genesis: %v", err)
		}
	}
	initGenesisOperators()
	genesisMerkleTrie, err := transactionsPool.BuildMerkleTree(0, blockTransactionsHashesBytes, transactionsPool.GlobalMerkleTree.DB)
	if err != nil {
		logger.GetLogger().Fatalf("cannot generate genesis merkleTrie %v", err)
	}
	defer genesisMerkleTrie.Destroy()

	err = genesisMerkleTrie.StoreTree(0)
	if err != nil {
		logger.GetLogger().Fatalf("cannot store genesis merkleTrie %v", err)
	}
	rootHash := common.Hash{}
	rootHash.Set(genesisMerkleTrie.GetRootHash())

	bb, err := genesisBaseBlock(genesis, addressOp1, rootHash)
	if err != nil {
		logger.GetLogger().Fatalf("genesis: %v", err)
	}
	bh := bb.BaseHeader

	// The header signature comes from genesis.json. A node signs nothing from
	// the config file (S9-06): only when that signature fails to verify AND
	// this node runs the operator's wallet does it print the signature the
	// file needs, and stop. go run ./cmd/genesisTool sign signs a new config
	// in one step (docs/genesis-procedure.md).
	signature, err := common.GetSignatureFromString(genesis.Signature, addressOp1)
	if err == nil {
		bh.Signature = signature
	}
	headerOK := false
	if err == nil {
		var verr error
		headerOK, verr = guardedVerify("the genesis header signature", func() bool {
			return bh.Verify(genesisSigName(true), genesisSigName(false), false, false)
		})
		if verr != nil {
			logger.GetLogger().Fatalf("genesis: %v - the node stops; check the disk and start it again", verr)
		}
	}
	if !headerOK {
		myWallet := wallet.GetActiveWallet()
		if myWallet != nil && bytes.Equal(myWallet.MainAddress.GetBytes(), addressOp1.GetBytes()) {
			// The genesis header signs the tagged message like every header
			// (stage 2A): BaseHeader.Sign, with the active (operator) wallet.
			if sign, _, serr := bh.Sign(true); serr == nil {
				logger.GetLogger().Println("Block Signature:", sign.GetHex())
			} else {
				logger.GetLogger().Println("cannot sign the genesis header:", serr)
			}
		}
		logger.GetLogger().Fatal("Block Header signature in genesis block fails to verify " +
			"(sign the config with go run ./cmd/genesisTool sign, docs/genesis-procedure.md)")
	}

	bhHash, err := bh.CalcHash()
	if err != nil {
		logger.GetLogger().Fatalf("cannot calculate hash of genesis block header %v", err)
	}
	bb.BaseHeader = bh
	bb.BlockHeaderHash = bhHash

	bl := blocks.Block{
		BaseBlock:          bb,
		TransactionsHashes: blockTransactionsHashes,
		BlockHash:          common.EmptyHash(),
	}
	hash, err := bl.CalcBlockHash()
	if err != nil {
		logger.GetLogger().Fatalf("cannot calculate hash of genesis block %v", err)
	}
	bl.BlockHash = hash

	return bl
}

// genesisRecipient is the account a genesis transaction pays.
func genesisRecipient(genTx GenesisTransactions) (common.Address, error) {
	ab, err := hex.DecodeString(genTx.Account)
	if err != nil {
		return common.Address{}, fmt.Errorf("genesis transaction account %q is not hex: %w", genTx.Account, err)
	}
	a, err := common.BytesToAddress(ab)
	if err != nil {
		return common.Address{}, fmt.Errorf("genesis transaction account %q: %w", genTx.Account, err)
	}
	return a, nil
}

// genesisBaseBlock is block 0's body and unsigned header: what
// CreateBlockFromGenesis builds and what SignConfig signs. It reads the
// consensus parameters genesis sets (applyGenesisParams) and the database
// not at all; root is the merkle root of the genesis transactions.
func genesisBaseBlock(genesis Genesis, operator common.Address, root common.Hash) (blocks.BaseBlock, error) {
	// The schemes of genesisSchemes: the primary live (pause byte 0) and the
	// spare paused (pause byte 1, derived from the live primary) - the bytes
	// every genesis had when a fresh node built it from its configuration,
	// now independent of the process.
	c1, c2 := genesisSchemes()
	enc1, err := oqs.GenerateBytesFromParams(c1.SigName, c1.PubKeyLength, c1.PrivateKeyLength, c1.SignatureLength, false)
	if err != nil {
		return blocks.BaseBlock{}, fmt.Errorf("cannot generate encryption bytes: %w", err)
	}
	enc2, err := oqs.GenerateBytesFromParams(c2.SigName, c2.PubKeyLength, c2.PrivateKeyLength, c2.SignatureLength, true)
	if err != nil {
		return blocks.BaseBlock{}, fmt.Errorf("cannot generate encryption bytes: %w", err)
	}
	// The header signature covers the body through BodyHash (S3-04), so the
	// body is fixed first. StateRoot carries the config digest (S9-01).
	bb := blocks.BaseBlock{
		BlockTimeStamp:   genesis.Timestamp,
		RewardPercentage: 0,
		Supply:           common.InitSupply + account.GetReward(common.InitSupply),
	}
	bodyHash, err := bb.CalcBodyHash()
	if err != nil {
		return blocks.BaseBlock{}, fmt.Errorf("cannot calculate hash of genesis block body: %w", err)
	}
	configDigest, err := GenesisConfigDigest(genesis)
	if err != nil {
		return blocks.BaseBlock{}, fmt.Errorf("cannot hash genesis config: %w", err)
	}
	bh := blocks.BaseHeader{
		PreviousHash:     common.EmptyHash(),
		Difficulty:       genesis.Difficulty,
		Height:           0,
		DelegatedAccount: common.GetDelegatedAccountAddress(1),
		OperatorAccount:  operator,
		RootMerkleTree:   root,
		BodyHash:         bodyHash,
		StateRoot:        configDigest,
		Encryption1:      enc1,
		Encryption2:      enc2,
		Signature:        common.Signature{},
		SignatureMessage: []byte{},
	}
	bh.SignatureMessage = bh.GetBytesWithoutSignature()
	bb.BaseHeader = bh
	return bb, nil
}

// buildGenesisTransaction is a genesis transaction without its signature,
// hash set. The transaction's pub_key plays no part: genesis registers keys
// only for the identities of the operator and the staking entries.
func buildGenesisTransaction(sender common.Address, recipient common.Address, genTx GenesisTransactions, walletNonce int64, timestamp int64) (transactionsDefinition.Transaction, error) {
	msa, err := genesisSigners(genTx.MultiSignAddresses)
	if err != nil {
		return transactionsDefinition.Transaction{}, err
	}

	txdata := transactionsDefinition.TxData{
		Recipient:                  recipient,
		Amount:                     genTx.Amount,
		OptData:                    nil,
		LockedAmount:               genTx.LockedAmount,
		ReleasePerBlock:            genTx.ReleasedPerBlock,
		DelegatedAccountForLocking: common.GetDelegatedAccountAddress(genTx.DelegatedAccount),
		EscrowTransactionsDelay:    genTx.EscrowTransactionsDelay,
		MultiSignNumber:            genTx.MultiSignNumber,
		MultiSignAddresses:         msa,
	}
	txParam := transactionsDefinition.TxParam{
		ChainID:     common.GetChainID(),
		Sender:      sender,
		SendingTime: timestamp,
		Nonce:       walletNonce,
	}
	t := transactionsDefinition.Transaction{
		TxData:    txdata,
		TxParam:   txParam,
		Hash:      common.Hash{},
		Signature: common.Signature{},
		Height:    0,
		GasPrice:  0,
		GasUsage:  0,
	}
	if err := t.CalcHashAndSet(); err != nil {
		return transactionsDefinition.Transaction{}, fmt.Errorf("cannot hash genesis transaction: %w", err)
	}
	return t, nil
}

// genesisSigners parses a genesis transaction's multi_sign_addresses
// (comma-separated hex addresses).
func genesisSigners(list string) ([][common.AddressLength]byte, error) {
	msa := [][common.AddressLength]byte{}
	for _, as := range strings.Split(list, ",") {
		if as == "" {
			continue
		}
		a, err := hex.DecodeString(as)
		if err != nil {
			return nil, fmt.Errorf("multi_sign_addresses %q: %w", as, err)
		}
		if len(a) < common.AddressLength {
			return nil, fmt.Errorf("multi_sign_addresses %q is shorter than an address", as)
		}
		ab := [common.AddressLength]byte{}
		copy(ab[:], a[:common.AddressLength])
		msa = append(msa, ab)
	}
	return msa, nil
}

// validateGenesisPolicies checks the account policies genesis sets (stage 2C,
// spec section 4): a genesis transaction's escrow_transactions_delay or
// multi_sign_* fields make its RECIPIENT an escrow or multisig account, in
// force from height 0 (how a sale hot account is escrow on the first day).
// Each is validated like any policy (account.PolicyShapeRefusal: escrow or
// multisig, a delay within max_transaction_delay, a threshold its distinct
// signers reach), rides on no lock, names an ordinary recipient - not the
// operator, whose later genesis transfers it would hold, and not a delegated,
// reward, DEX, recovery or empty address - and is the only policy of that
// recipient. The delay bound is the config's own max_transaction_delay.
func validateGenesisPolicies(g Genesis) error {
	seen := map[[common.AddressLength]byte]int{}
	var operator *common.Address
	for i, tx := range g.Transactions {
		signers, err := genesisSigners(tx.MultiSignAddresses)
		if err != nil {
			return fmt.Errorf("transactions[%d]: %w", i, err)
		}
		if tx.EscrowTransactionsDelay == 0 && tx.MultiSignNumber == 0 && len(signers) == 0 {
			continue
		}
		entry := fmt.Sprintf("transactions[%d] (account %s)", i, tx.Account)
		if err := account.PolicyShapeRefusalWithin(tx.EscrowTransactionsDelay, tx.MultiSignNumber, signers, g.MaxTransactionDelay); err != nil {
			return fmt.Errorf("%s: policy refused: %w", entry, err)
		}
		if tx.LockedAmount != 0 || tx.ReleasedPerBlock != 0 {
			return fmt.Errorf("%s: a policy rides on no lock; give the lock its own transaction", entry)
		}
		recipient, err := genesisRecipient(tx)
		if err != nil {
			return fmt.Errorf("%s: %w", entry, err)
		}
		if _, derr := account.IntDelegatedAccountFromAddress(recipient); derr == nil ||
			common.IsRecoveryAddress(recipient) || recipient.ByteValue == ([common.AddressLength]byte{}) ||
			recipient.ByteValue == common.GetDexAccountAddress().ByteValue {
			return fmt.Errorf("%s: a policy needs an ordinary account, not a reserved address", entry)
		}
		if operator == nil {
			op, _, err := deriveGenesisIdentities(g)
			if err != nil {
				return err
			}
			operator = &op.address
		}
		if recipient.ByteValue == operator.ByteValue {
			return fmt.Errorf("%s: the genesis operator's account cannot get a policy: it would hold the operator's later genesis transactions", entry)
		}
		if j, dup := seen[recipient.ByteValue]; dup {
			return fmt.Errorf("%s: transactions[%d] already sets this account's policy", entry, j)
		}
		seen[recipient.ByteValue] = i
	}
	return nil
}

// guardedVerify runs a signature check of genesis creation under
// blocks.GuardLocalFault (AUD5-3B-9, design section 5 item 8): a failed read
// of the key registry is an error naming it, never a raw panic and never a
// verdict on the config.
func guardedVerify(what string, verify func() bool) (bool, error) {
	ok := false
	if err := blocks.GuardLocalFault(func() { ok = verify() }); err != nil {
		return false, fmt.Errorf("cannot read the key registry while verifying %s: %w", what, err)
	}
	return ok, nil
}

// GenesisTransaction rebuilds a genesis transaction from the config and
// verifies its signature. It registers no key (stage 2B): the recipient of a
// genesis transaction is a bare address its owner opens on chain.
func GenesisTransaction(sender common.Address, recipient common.Address, genTx GenesisTransactions, walletNonce int64, timestamp int64) transactionsDefinition.Transaction {
	t, err := buildGenesisTransaction(sender, recipient, genTx, walletNonce, timestamp)
	if err != nil {
		logger.GetLogger().Fatal("genesis: ", err)
	}

	signature, err := common.GetSignatureFromString(genTx.Signature, sender)

	if err != nil {
		logger.GetLogger().Fatal(err)
	}
	t.Signature = signature

	verified, verr := guardedVerify("a genesis transaction", func() bool {
		return t.VerifyGenesis(genesisSigName(true), genesisSigName(false), false, false)
	})
	if verr != nil {
		logger.GetLogger().Fatalf("genesis: %v - the node stops; check the disk and start it again", verr)
	}
	if !verified {
		// As for the header: only the operator's own node prints the
		// signature genesis.json needs (S9-06).
		myWallet := wallet.GetActiveWallet()
		if myWallet != nil && bytes.Equal(myWallet.MainAddress.GetBytes(), sender.GetBytes()) {
			// Legacy: a genesis transaction signs its bare hash, its
			// signature being part of the digest the tag comes from.
			if err := t.SignGenesisLegacy(myWallet, true); err == nil {
				logger.GetLogger().Println("Genesis transaction signature:", t.Signature.GetHex())
			}
		}
		logger.GetLogger().Fatal("genesis transaction cannot be verified " +
			"(sign the config with go run ./cmd/genesisTool sign, docs/genesis-procedure.md)")
	}
	logger.GetLogger().Println("transaction signature: ", t.Signature.GetHex())
	return t
}

// SignConfig signs genesis config g with the operator's wallet w, as
// cmd/genesisTool sign does: every genesis transaction (its bare hash, the
// genesis exemption - those signatures are part of the config digest), then
// the header, over the tagged message of the network the completed config
// makes. It applies g's consensus parameters and sets the process ChainTag
// to g's, as a node starting from g does, so it belongs in a process of its
// own. It returns that ChainTag.
func SignConfig(g *Genesis, w *wallet.Wallet) ([32]byte, error) {
	op, _, err := deriveGenesisIdentities(*g)
	if err != nil {
		return [32]byte{}, err
	}
	if w == nil || !bytes.Equal(w.Account1.PublicKey.GetBytes(), op.first.GetBytes()) ||
		!bytes.Equal(w.Account2.PublicKey.GetBytes(), op.second.GetBytes()) {
		return [32]byte{}, fmt.Errorf("this wallet does not hold operator_pub_key and operator_pub_key_2 "+
			"of the config (operator identity %s): sign with the operator's wallet", op.address.GetHex())
	}
	if err := applyGenesisParams(*g); err != nil {
		return [32]byte{}, err
	}
	hashes := make([][]byte, 0, len(g.Transactions))
	for i := range g.Transactions {
		recipient, err := genesisRecipient(g.Transactions[i])
		if err != nil {
			return [32]byte{}, fmt.Errorf("transactions[%d]: %w", i, err)
		}
		tx, err := buildGenesisTransaction(op.address, recipient, g.Transactions[i], int64(i), g.Timestamp)
		if err != nil {
			return [32]byte{}, fmt.Errorf("transactions[%d]: %w", i, err)
		}
		if err := tx.SignGenesisLegacy(w, true); err != nil {
			return [32]byte{}, fmt.Errorf("transactions[%d]: cannot sign: %w", i, err)
		}
		g.Transactions[i].Signature = tx.Signature.GetHex()
		hashes = append(hashes, tx.Hash.GetBytes())
	}
	tag, err := ChainTagOf(*g)
	if err != nil {
		return [32]byte{}, err
	}
	if err := common.SetChainTag(tag); err != nil {
		return [32]byte{}, err
	}
	root, err := genesisMerkleRoot(hashes)
	if err != nil {
		return [32]byte{}, err
	}
	bb, err := genesisBaseBlock(*g, op.address, root)
	if err != nil {
		return [32]byte{}, err
	}
	msg, err := bb.BaseHeader.HeaderSigningMessage()
	if err != nil {
		return [32]byte{}, err
	}
	sig, err := w.Sign(msg, true)
	if err != nil {
		return [32]byte{}, fmt.Errorf("cannot sign the genesis header: %w", err)
	}
	if !wallet.Verify(msg, sig.GetBytes(), op.first.GetBytes(), genesisSigName(true), genesisSigName(false), false, false) {
		return [32]byte{}, fmt.Errorf("the genesis header signature does not verify with operator_pub_key")
	}
	g.Signature = sig.GetHex()
	// Refuse now what the node would refuse at start: verify the signed
	// config the way CreateBlockFromGenesis does, on a registry of its own.
	if err := verifyAsNode(*g, op); err != nil {
		return [32]byte{}, err
	}
	return tag, nil
}

// verifyAsNode checks a signed config's genesis transactions and header the
// way a node starting from it does (GenesisTransaction's VerifyGenesis, the
// header's Verify), against a temporary key registry holding the operator's
// keys as genesis registers them. It swaps the process's database and key
// registry while it runs, so it is for a process that has neither open (the
// signing tool) or a test. The header is checked only when signed; the
// consensus parameters (applyGenesisParams) must be set, and for the header
// the ChainTag too.
func verifyAsNode(g Genesis, op genesisIdentity) error {
	return withScratchState(func() error { return verifyOnScratchState(g, op) })
}

// withScratchState runs fn on a temporary database, key registry and native
// state of its own, empty at the start, and puts the process's back after.
func withScratchState(fn func() error) error {
	dir, err := os.MkdirTemp("", "qwid-genesis-check-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	pdb, err := (&database.BlockchainDB{}).InitPermanent(filepath.Join(dir, "blockchain"))
	if err != nil {
		return fmt.Errorf("cannot open a temporary registry to check the config: %w", err)
	}
	savedDB, savedTrie := database.MainDB, pubkeys.GlobalMerkleTree
	defer func() {
		pdb.Close()
		database.MainDB, pubkeys.GlobalMerkleTree = savedDB, savedTrie
	}()
	database.MainDB = pdb
	store, err := stateDB.OpenStore(stateDB.NewDBBackend(pdb))
	if err != nil {
		return fmt.Errorf("open temporary genesis state: %w", err)
	}
	defer account.BindTemporaryStore(store.Native())()
	pubkeys.InitPermanentTrie()
	return fn()
}

func verifyOnScratchState(g Genesis, op genesisIdentity) (err error) {
	if err := registerGenesisIdentity(op); err != nil {
		return err
	}
	hashes := make([][]byte, 0, len(g.Transactions))
	for i, genTx := range g.Transactions {
		recipient, err := genesisRecipient(genTx)
		if err != nil {
			return fmt.Errorf("transactions[%d]: %w", i, err)
		}
		tx, err := buildGenesisTransaction(op.address, recipient, genTx, int64(i), g.Timestamp)
		if err != nil {
			return fmt.Errorf("transactions[%d]: %w", i, err)
		}
		if tx.Signature, err = common.GetSignatureFromString(genTx.Signature, op.address); err != nil {
			return fmt.Errorf("transactions[%d]: signature: %w", i, err)
		}
		verified, verr := guardedVerify(fmt.Sprintf("transactions[%d]", i), func() bool {
			return tx.VerifyGenesis(genesisSigName(true), genesisSigName(false), false, false)
		})
		if verr != nil {
			return verr
		}
		if !verified {
			return fmt.Errorf("transactions[%d] (account %s) does not verify as the node verifies it "+
				"(is the recipient an ordinary address, not a delegated, reward or DEX account?)", i, genTx.Account)
		}
		hashes = append(hashes, tx.Hash.GetBytes())
	}
	if g.Signature == "" {
		return nil
	}
	root, err := genesisMerkleRoot(hashes)
	if err != nil {
		return err
	}
	bb, err := genesisBaseBlock(g, op.address, root)
	if err != nil {
		return err
	}
	bh := bb.BaseHeader
	if bh.Signature, err = common.GetSignatureFromString(g.Signature, op.address); err != nil {
		return fmt.Errorf("header signature: %w", err)
	}
	verified, verr := guardedVerify("the genesis header signature", func() bool {
		return bh.Verify(genesisSigName(true), genesisSigName(false), false, false)
	})
	if verr != nil {
		return verr
	}
	if !verified {
		return fmt.Errorf("the genesis header signature does not verify as the node verifies it")
	}
	return nil
}

// ProducerRefusal reports why no delegated account of config g could
// produce block 1, or nil when one can (R4-CONSENSUS-05): a chain started
// from such a config never makes its second block. It builds, on a scratch
// state, the staking state genesis leaves - the staking allocation, the
// genesis operators, the genesis transactions (their locks stake at height
// 0) and the operator step, through the functions genesis creation calls -
// and judges every delegated account with the producer rules of block
// application at height 1 (blocks.ProducerEligibleIn: an operator, the node
// minimum staked and matured - genesis stake matures at once - and a place
// in the top 128). It applies g's consensus parameters. The caller holds
// common.BlockMutex, as genesis creation does. A signing preflight only:
// the node does not refuse such a config.
func ProducerRefusal(g Genesis) error {
	if err := applyGenesisParams(g); err != nil {
		return err
	}
	op, stakers, err := deriveGenesisIdentities(g)
	if err != nil {
		return err
	}
	return withScratchState(func() error {
		if err := registerGenesisIdentity(op); err != nil {
			return err
		}
		free := common.InitSupply
		for i, st := range g.StakedBalances {
			free -= st.Amount
			if id, ok := stakers[i]; ok {
				if err := registerGenesisIdentity(id); err != nil {
					return err
				}
			}
			ab, err := hex.DecodeString(st.Account)
			if err != nil {
				return fmt.Errorf("staked_balances[%d]: %w", i, err)
			}
			var addr [common.AddressLength]byte
			copy(addr[:], ab)
			if err := account.SetGenesisStake(addr, int(st.DelegatedAccount), st.Amount, st.LockedAmount, st.ReleasedPerBlock, g.Timestamp, st.OperationalAccount); err != nil {
				return fmt.Errorf("staked_balances[%d]: %w", i, err)
			}
		}
		account.SetBalance(op.address.ByteValue, free)
		initGenesisOperators()
		for i, genTx := range g.Transactions {
			recipient, err := genesisRecipient(genTx)
			if err != nil {
				return fmt.Errorf("transactions[%d]: %w", i, err)
			}
			tx, err := buildGenesisTransaction(op.address, recipient, genTx, int64(i), g.Timestamp)
			if err != nil {
				return fmt.Errorf("transactions[%d]: %w", i, err)
			}
			if err := blocks.ProcessTransaction(tx, 0, g.Timestamp); err != nil {
				return fmt.Errorf("transactions[%d]: %w", i, err)
			}
		}
		blocks.ApplyGenesisOperatorChanges()
		return firstBlockProducerRefusal(account.LiveView(1))
	})
}

// firstBlockProducerRefusal is nil when a delegated account of view, the
// staking view for block 1, may produce that block, else a refusal naming
// what each staked account lacks.
func firstBlockProducerRefusal(view *account.DelegatedView) error {
	var why []string
	for n := 1; n < 256; n++ {
		if view.Total(n) <= 0 {
			continue
		}
		op := view.Operator(n)
		if op.ByteValue == ([common.AddressLength]byte{}) {
			why = append(why, fmt.Sprintf("delegated account %d: %d staked, no operational staker (no operator)", n, view.Total(n)))
			continue
		}
		header := blocks.BaseHeader{Height: 1, DelegatedAccount: common.GetDelegatedAccountAddress(int16(n)), OperatorAccount: op}
		err := blocks.ProducerEligibleIn(view, blocks.Block{BaseBlock: blocks.BaseBlock{BaseHeader: header}})
		if err == nil {
			return nil
		}
		why = append(why, fmt.Sprintf("delegated account %d: %d staked, %d matured: %v", n, view.Total(n), view.Matured(n), err))
	}
	if len(why) == 0 {
		why = append(why, "nothing is staked")
	}
	return fmt.Errorf("no delegated account could produce block 1 under this config, so the chain would never grow "+
		"(a producer's delegated account needs an operational staker and min_staking_for_node = %d staked, "+
		"among the top %d): %s", common.MinStakingForNode, account.MaxActiveStakingNodes, strings.Join(why, "; "))
}

// genesisMerkleRoot is the root BuildMerkleTree gives the genesis
// transaction hashes, without a database.
func genesisMerkleRoot(hashes [][]byte) (common.Hash, error) {
	nodes, err := transactionsPool.NewMerkleTree(hashes)
	if err != nil {
		return common.Hash{}, err
	}
	root := common.EmptyHash()
	if len(nodes) > 0 {
		root.Set(nodes[0].Data)
	}
	return root, nil
}

func checkGenesisSupply(totals account.SupplyTotals, fee, expected int64) error {
	actual := totals.Balances
	for _, v := range []int64{totals.Staked, totals.Rewards, fee} {
		var ok bool
		if actual, ok = common.AddInt64Checked(actual, v); !ok {
			return fmt.Errorf("genesis: state totals overflow")
		}
	}
	if actual != expected {
		return fmt.Errorf("genesis: the state totals %d differ from the supply %d", actual, expected)
	}
	return nil
}

// InitGenesis sets initial values written in genesis conf file
func InitGenesis(processTransactions bool) {
	pathhome, err := os.UserHomeDir()
	if err != nil {
		logger.GetLogger().Fatal(err)
	}
	genesis, err := Load(pathhome + "/.qwid/genesis/config/genesis.json")
	if err != nil {
		logger.GetLogger().Fatal(err)
	}
	if !processTransactions {

		setInitParams(genesis)
	} else {
		setInitParams(genesis)
		common.BlockMutex.Lock()
		defer common.BlockMutex.Unlock()
		genesisBlock := CreateBlockFromGenesis(genesis)

		merkleTrie, err := blocks.CheckBaseBlock(genesisBlock, genesisBlock, false)
		defer merkleTrie.Destroy()
		if err != nil {
			logger.GetLogger().Fatal(err)
			return
		}
		err = merkleTrie.StoreTree(0)
		if err != nil {
			logger.GetLogger().Fatal(err)
			return
		}
		hashes := genesisBlock.TransactionsHashes
		for _, h := range hashes {
			tx, err := transactionsDefinition.LoadFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], h.GetBytes())
			if err != nil {
				logger.GetLogger().Fatal(err)
				return
			}
			err = tx.StoreToDBPoolTx(common.TransactionDBPrefix[:])
			if err != nil {
				logger.GetLogger().Fatal(err)
				return
			}

		}
		reward := account.GetReward(common.InitSupply)
		_, err = blocks.ProcessBlockTransfers(genesisBlock, genesisBlock, blocks.GenesisSettlement(reward), merkleTrie)
		if err != nil {
			logger.GetLogger().Fatalf("cannot process transactions in genesis block %v", err)
		}
		blocks.ApplyGenesisOperatorChanges()
		if err := checkGenesisSupply(account.Totals(), genesisBlock.BlockFee, genesisBlock.GetBlockSupply()); err != nil {
			logger.GetLogger().Fatal(err)
			return
		}
		err = genesisBlock.StoreBlock()

		if err != nil {
			logger.GetLogger().Fatal(err)
		}
		// Stage 2D: genesis is a persist point like any other - accounts,
		// staking and its own DEX snapshot AT 0 (a rewind to 0 needs no
		// fallback), then the EVM persist batch with SC+0, last; any
		// failure is fatal.
		blocks.StorePersistPoint(genesisBlock.GetHeader().Height)
	}
}

func setInitParams(genesisConfig Genesis) {
	if err := applyGenesisParams(genesisConfig); err != nil {
		logger.GetLogger().Fatal("genesis: ", err)
	}
	// The network every signature is bound to, set before anything signs or
	// verifies: before the pools reload, the RPC server, sync and nonces.
	tag, err := startChainTag(genesisConfig)
	if err != nil {
		logger.GetLogger().Fatal("genesis: ", err)
	}
	if err := common.SetChainTag(tag); err != nil {
		logger.GetLogger().Fatal("genesis: ", err)
	}
	logger.GetLogger().Printf("chain tag: %x", tag)
}

// applyGenesisParams checks the consensus parameters of a genesis config and
// sets them - everything setInitParams does but the ChainTag.
func applyGenesisParams(genesisConfig Genesis) error {
	if genesisConfig.MultisigExpiryHeight < 0 {
		return fmt.Errorf("negative multisig_expiry_height")
	}
	if !common.SupportsConsensusRules(genesisConfig.ConsensusRules) {
		return fmt.Errorf("unknown consensus_rules %q", genesisConfig.ConsensusRules)
	}
	if genesisConfig.ConsensusRules != "" {
		if genesisConfig.AttestationSlots > 0 && genesisConfig.MinStakingForAttester < common.MinAttesterStakeV2 {
			return fmt.Errorf("consensus_rules v2 requires an attester minimum of at least 1000 QWD")
		}
		c1, c2 := genesisSchemes()
		if err := blocks.NonceSignatureBudgetRefusal(c1.SignatureLength, c2.SignatureLength); err != nil {
			return err
		}
	}
	if err := validateGenesisStakePositions(genesisConfig); err != nil {
		return err
	}
	if err := validateGenesisLocks(genesisConfig); err != nil {
		return err
	}
	ratioE10, err := rewardRatioToE10(genesisConfig.RewardRatio)
	if err != nil {
		return err
	}
	if err := validateWireParams(genesisConfig); err != nil {
		return err
	}
	if err := validateAttestationParams(genesisConfig); err != nil {
		return err
	}
	if err := validateOraclesHeightDistance(genesisConfig); err != nil {
		return err
	}
	if err := validateDifficultyParams(genesisConfig); err != nil {
		return err
	}
	if err := common.MaxTotalSupplyRefusal(genesisConfig.MaxTotalSupply, genesisConfig.InitSupply); err != nil {
		return err
	}
	if err := validateRequiredParams(genesisConfig); err != nil {
		return err
	}
	table, err := genesisConfig.networkAliases()
	if err != nil {
		return err
	}
	common.SetGenesisEVMAliases(table)
	common.MultisigExpiryHeight = genesisConfig.MultisigExpiryHeight
	common.ConsensusRules = genesisConfig.ConsensusRules
	common.SetHeight(0)
	common.SetChainID(genesisConfig.ChainID)
	common.RewardRatio = genesisConfig.RewardRatio
	common.RewardRatioPerE10 = ratioE10
	applyAttestationParams(genesisConfig)
	common.BlockTimeInterval = genesisConfig.BlockTimeInterval
	common.MaxTotalSupply = genesisConfig.MaxTotalSupply
	common.InitSupply = genesisConfig.InitSupply
	common.MaxGasUsage = genesisConfig.MaxGasUsage
	common.MaxGasPrice = genesisConfig.MaxGasPrice
	common.MaxPeersConnected = genesisConfig.MaxPeersConnected
	common.NumberOfHashesInBucket = genesisConfig.NumberOfHashesInBucket
	common.NumberOfBlocksInBucket = genesisConfig.NumberOfBlocksInBucket
	common.MinStakingForNode = genesisConfig.MinStakingForNode
	common.MinStakingUser = genesisConfig.MinStakingUser
	common.OraclesHeightDistance = genesisConfig.OraclesHeightDistance
	common.VotingHeightDistance = genesisConfig.VotingHeightDistance
	common.MaxTransactionDelay = genesisConfig.MaxTransactionDelay
	common.MaxTransactionInMultiSigPool = genesisConfig.MaxTransactionInMultiSigPool
	if len(genesisConfig.MessageInitialization) == 4 { // validated above
		common.MessageInitialization = [4]byte{genesisConfig.MessageInitialization[0],
			genesisConfig.MessageInitialization[1],
			genesisConfig.MessageInitialization[2],
			genesisConfig.MessageInitialization[3]}
		common.MaxMessageSizeBytes = genesisConfig.MaxMessageSizeBytes
	}
	// Against the max_transaction_delay just set.
	return validateGenesisPolicies(genesisConfig)
}

// Load opens and consumes the genesis file.
func Load(path string) (Genesis, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return Genesis{}, err
	}

	genesis, err := DecodeConfig(content)
	if err != nil {
		return Genesis{}, fmt.Errorf("genesis config %s: %w", path, err)
	}
	if err := validateDifficultyParams(genesis); err != nil {
		return Genesis{}, fmt.Errorf("genesis config %s: %w", path, err)
	}

	op, _, err := deriveGenesisIdentities(genesis)
	if err != nil {
		return Genesis{}, fmt.Errorf("genesis config %s: %w (a config from before stage 2B identity "+
			"addresses must be regenerated: docs/genesis-procedure.md)", path, err)
	}

	mainWallet := wallet.GetActiveWallet()
	if mainWallet == nil {
		return genesis, nil
	}
	// Labelled, and through the logger. A bare address printed on its own line
	// immediately above a failure that mentions "address" is what suggested the
	// check compares addresses.
	logger.GetLogger().Println("Active wallet identity:", mainWallet.MainAddress.GetHex())

	// The node producing for delegated account 1 is the genesis operator: its
	// wallet must hold both operator keys, whose identity signs the genesis.
	// Compare bounded prefixes: operator_pub_key is hand-edited text.
	del1 := common.GetDelegatedAccountAddress(1)
	delegatedAccount := common.GetDelegatedAccount()
	if delegatedAccount.GetHex() == del1.GetHex() && len(mainWallet.Account1.PublicKey.GetBytes()) > 0 &&
		(common.HexPrefix(genesis.OperatorPubKey, 100) != common.HexPrefix(mainWallet.Account1.PublicKey.GetHex(), 100) ||
			common.HexPrefix(genesis.OperatorPubKey2, 100) != common.HexPrefix(mainWallet.Account2.PublicKey.GetHex(), 100)) {
		// Name the fields that disagree, show both sides, and say which file
		// was read: the node reads the copy under ~/.qwid, which is easily
		// not the one just edited in the repo.
		return Genesis{}, fmt.Errorf(
			"genesis mismatch: operator_pub_key / operator_pub_key_2 in %s are not this wallet's keys.\n"+
				"  genesis operator identity %s: %s / %s\n"+
				"  wallet identity %s:           %s / %s\n"+
				"Start the node with the operator's wallet, or rebuild the config (docs/genesis-procedure.md).",
			path,
			op.address.GetHex(), common.HexPrefix(genesis.OperatorPubKey, 40), common.HexPrefix(genesis.OperatorPubKey2, 40),
			mainWallet.MainAddress.GetHex(),
			common.HexPrefix(mainWallet.Account1.PublicKey.GetHex(), 40), common.HexPrefix(mainWallet.Account2.PublicKey.GetHex(), 40))
	}
	return genesis, nil
}

// rewardRatioToE10 converts genesis reward_ratio to the exact integer units
// of 1e-10 that account.GetReward computes with (S9-02). A ratio that is not
// a whole number of those units is refused rather than silently rounded.
func rewardRatioToE10(r float64) (int64, error) {
	if !(r > 0 && r < 1) {
		return 0, fmt.Errorf("reward_ratio %g must be in (0, 1)", r)
	}
	scaled := r * 1e10
	n := math.Round(scaled)
	if n < 1 || math.Abs(scaled-n) > 1e-6 {
		return 0, fmt.Errorf("reward_ratio %g is not a whole multiple of 1e-10", r)
	}
	return int64(n), nil
}

// validateWireParams checks that the frame marker encodes the message size,
// as common's init() checks for the built-in defaults - which genesis then
// overwrote unchecked (S9-02). Absent fields keep the defaults.
func validateWireParams(g Genesis) error {
	if len(g.MessageInitialization) == 0 && g.MaxMessageSizeBytes == 0 {
		return nil
	}
	if len(g.MessageInitialization) != 4 {
		return fmt.Errorf("message_initialization must be 4 bytes, got %d", len(g.MessageInitialization))
	}
	if !bytes.Equal(g.MessageInitialization, common.GetByteInt32(g.MaxMessageSizeBytes)) {
		return fmt.Errorf("message_initialization %v does not encode max_message_size_bytes %d (want %v)",
			g.MessageInitialization, g.MaxMessageSizeBytes, common.GetByteInt32(g.MaxMessageSizeBytes))
	}
	return nil
}

// validateRequiredParams refuses a config missing a consensus parameter that
// genesis sets with no compiled fallback (DOCS-02): an absent key decodes as
// 0, and the node used to run with it. The fields with their own rule
// (difficulty, block_time_interval, reward_ratio, oracles_height_distance,
// the supply, the attestation fields) are judged there.
func validateRequiredParams(g Genesis) error {
	for _, p := range []struct {
		key string
		v   int64
	}{
		{"chain_id", int64(g.ChainID)},
		{"max_gas_usage", g.MaxGasUsage},
		{"max_gas_price", g.MaxGasPrice},
		{"max_peers_connected", int64(g.MaxPeersConnected)},
		{"number_of_hashes_in_bucket", g.NumberOfHashesInBucket},
		{"number_of_blocks_in_bucket", g.NumberOfBlocksInBucket},
		{"min_staking_for_node", g.MinStakingForNode},
		{"min_staking_user", g.MinStakingUser},
		{"voting_height_distance", g.VotingHeightDistance},
		{"max_transaction_delay", g.MaxTransactionDelay},
		{"max_transaction_in_multi_sig_pool", g.MaxTransactionInMultiSigPool},
	} {
		if p.v <= 0 {
			return fmt.Errorf("%s %d must be positive (a missing key reads as 0)", p.key, p.v)
		}
	}
	return nil
}

// validateAttestationParams refuses attestation parameters the consensus code
// cannot work with. Without attestation_slots attestations are off and the
// other fields are not read.
func validateAttestationParams(g Genesis) error {
	if g.AttestationSlots == 0 {
		return nil
	}
	if g.AttestationSlots < 0 || g.AttestationSlots > 255 {
		return fmt.Errorf("attestation_slots %d must be in 1..255", g.AttestationSlots)
	}
	if g.AttestationProducerPerMille <= 0 || g.AttestationProducerPerMille > 1000 {
		return fmt.Errorf("attestation_producer_per_mille %d must be in 1..1000", g.AttestationProducerPerMille)
	}
	if g.MinStakingForAttester <= 0 {
		return fmt.Errorf("min_staking_for_attester %d must be positive", g.MinStakingForAttester)
	}
	return nil
}

// applyAttestationParams sets the attestation parameters from the genesis.
// attestation_slots always (absent = off); the others only when present, so
// the defaults in common stay for a genesis that leaves them out.
func applyAttestationParams(g Genesis) {
	common.AttestationSlots = g.AttestationSlots
	if g.AttestationProducerPerMille != 0 {
		common.AttestationProducerPerMille = g.AttestationProducerPerMille
	}
	if g.MinStakingForAttester != 0 {
		common.MinStakingForAttester = g.MinStakingForAttester
	}
}

// RegisteredKeyOwners returns the bindings created by genesis, using the
// same derivation and validation as block zero.
func RegisteredKeyOwners(g Genesis) (map[[common.AddressLength]byte][common.AddressLength]byte, error) {
	op, stakers, err := deriveGenesisIdentities(g)
	if err != nil {
		return nil, err
	}
	owners := make(map[[common.AddressLength]byte][common.AddressLength]byte)
	add := func(id genesisIdentity) {
		for _, key := range []common.PubKey{id.first, id.second} {
			owners[key.Address.ByteValue] = id.address.ByteValue
		}
	}
	add(op)
	for _, id := range stakers {
		add(id)
	}
	return owners, nil
}
