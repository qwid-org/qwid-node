package blocks

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
	"sort"
	"sync/atomic"
)

func StoreAddress(mainAddress common.Address, pk common.PubKey) error {
	index, err := pubkeys.FindAddressForMainAddress(mainAddress, pk.Address)
	if err != nil {
		return err
	}
	if index >= 0 {
		return fmt.Errorf("address just stored before")
	}
	err = pubkeys.AddPubKeyToAddress(pk, mainAddress)
	if err != nil {
		return err
	}
	return nil
}

func AddNewPubKeyToActiveWallet(sigName string, primary bool, height int64) error {
	w := wallet.GetActiveWallet()
	if w == nil {
		// A process without a wallet (tools, tests) follows the chain's
		// config all the same; there is just no key to derive.
		return fmt.Errorf("no active wallet to adopt %q", sigName)
	}
	if w.GetSigName(primary) != sigName {
		// The scheme name is switched by AddNewEncryptionToActiveWallet itself,
		// under the wallet lock and only on success (S5-03): setting it here,
		// outside the lock, raced with a concurrent Sign or StoreJSON, and a
		// refusal (no recovery phrase) leaves it untouched.
		err := w.AddNewEncryptionToActiveWallet(sigName, primary)
		if err != nil {
			logger.GetLogger().Printf("CANNOT ADOPT THE NEW SIGNATURE SCHEME %q: %v — "+
				"this node keeps following the chain, but it now has NO key for %q and cannot produce "+
				"blocks or sign transactions under it until the operator restores this wallet from its "+
				"recovery phrase or from a wallet-file backup", sigName, err, sigName)
			return err
		}
	}
	if !primary {
		logger.GetLogger().Println("NEW SECONDARY KEY DERIVED AND STORED IN THE WALLET. It is NOT registered anywhere yet: " +
			"the operator must register it MANUALLY by sending a transaction with the pubkey included, signed with the new " +
			"key. Until that transaction is in a block, this node signs nonces and block headers with the primary key")
	}
	// Deliberately NOT registering the new key in the local pubkey DB/trie here.
	// Registration is consensus state with exactly one channel: a transaction
	// carrying the pubkey, sent manually by the operator and processed by
	// ProcessBlockPubKey on every node when its block is applied. Self-
	// registering here made the local DB diverge from the rest of the network
	// (this node considered its key known while no other node had it).
	err := w.StoreJSON()
	if err != nil {
		return err
	}
	return nil
}

//func GetMainAddress(a common.Address) (common.Address, error) {
//	pk, err := memDatabase.LoadPubKey(a.GetBytes())
//	if err != nil {
//		return common.Address{}, err
//	}
//	return pk.MainAddress, nil
//}

// namedKeyRefusal: pk must be a key of the scheme it names, that scheme must
// run in pk's slot of the configuration with sigName/sigName2 (the parent's;
// genesis: its own), and pk's id must be KeyID of that name and its bytes -
// common.NamedKeyInSlots, the rule Verify applies to an enclosed key.
func namedKeyRefusal(pk common.PubKey, sigName, sigName2 string) error {
	want, err := common.NamedKeyInSlots(pk.Scheme, pk.GetBytes(), sigName, sigName2)
	if err != nil {
		return err
	}
	if want.Primary != pk.Primary || want.Address.ByteValue != pk.Address.ByteValue {
		return fmt.Errorf("key %s does not carry the slot and id of a %s key", pk.Address.GetHex(), pk.Scheme)
	}
	return nil
}

func StorePubKey(pk common.PubKey) error {
	a, err := common.KeyID(pk.Scheme, pk.GetBytes())
	if err != nil {
		return err
	}
	if !bytes.Equal(a.GetBytes(), pk.Address.GetBytes()) {
		return fmt.Errorf("address is different in pubkey and recovered from bytes")
	}
	//err = memDatabase.MainDB.Put(append(common.PubKeyDBPrefix[:], a.GetBytes()...), pk.GetBytes())
	//if err != nil {
	//	return err
	//}
	pkm, err := json.Marshal(pk)
	if err != nil {
		return err
	}
	err = database.MainDB.Put(append(common.PubKeyMarshalDBPrefix[:], a.GetBytes()...), pkm)
	// Invalidate AFTER the write, so the database already holds the new record
	// when the cached decode is dropped. A reader that fetched the old record
	// just before this Put is handled by the cache's generation counter, which
	// makes it discard what it read rather than cache a superseded key.
	pubkeys.InvalidatePubKeyCache(a.GetBytes())
	return err
}

func StorePubKeyInPatriciaTrie(pk common.PubKey, sigName, sigName2 string) error {
	tree, err := planKeyListAdd(pk, sigName, sigName2)
	if err != nil || tree == nil {
		return err
	}
	return tree.StoreTree(pk.MainAddress)
}

// planKeyListAdd makes every read and check of adding pk to its identity's
// key list and returns the list's new tree, nil when pk is listed already. It
// writes nothing (AUD5-3A-1: a registration reads everything before its first
// write, so a failed read leaves the registry untouched).
func planKeyListAdd(pk common.PubKey, sigName, sigName2 string) (*pubkeys.MerkleTree, error) {
	// QWID-2026-16 (defense in depth): reject a key whose byte length is not
	// that of its slot's scheme even if it reached application.
	// Transaction.Verify already gates this, but application must not depend
	// on that alone — a key admitted through any other path (a future caller,
	// a verification bug) would otherwise bloat the trie with unverifiable
	// bytes. sigName/sigName2 are the schemes as of the parent (GOV-04;
	// genesis: its own), never this process's configuration.
	if err := namedKeyRefusal(pk, sigName, sigName2); err != nil {
		return nil, fmt.Errorf("refusing to register pubkey of length %d: %w", len(pk.GetBytes()), err)
	}
	// Only an identity without a list starts one; a failed read is an error.
	addresses, err := pubkeys.LoadAddresses(pk.MainAddress)
	if err != nil {
		if !errors.Is(err, pubkeys.ErrKeyNotFound) {
			logger.GetLogger().Println(err)
			return nil, err
		}
		addresses = []common.Address{}
	}
	// An identity with no list yet starts one with this key as its sole entry
	// (the append below, from an empty start). No identity is derived from a
	// key any more (stage 2B): its address is IdentityAddress of its two key
	// ids, and the key names it in pk.MainAddress.
	for _, a := range addresses {
		if bytes.Equal(a.GetBytes(), pk.Address.GetBytes()) {
			return nil, nil
		}
	}

	address, err := common.KeyID(pk.Scheme, pk.GetBytes())
	if err != nil {
		return nil, err
	}
	address.Primary = pk.Primary
	// QWID-2026-16: cap the number of keys one identity may register. Without
	// this an attacker holding a single identity could sign an unbounded stream
	// of distinct registrations, each growing this list (rebuilt in full on
	// every registration) without limit.
	// Keys a scheme break voided do not count: a forger of the broken scheme
	// could otherwise fill the allowance and leave the owner no room (P-01).
	inForce := 0
	for _, a := range addresses {
		registered, err := pubkeys.RegisteredAsOf(a.GetBytes(), pubkeys.NoHeightLimit)
		if err != nil {
			return nil, err
		}
		if registered {
			inForce++
		}
	}
	if inForce >= common.MaxKeysPerIdentity {
		return nil, fmt.Errorf("identity %s already registered the maximum %d public keys",
			pk.MainAddress.GetHex(), common.MaxKeysPerIdentity)
	}
	addresses = append(addresses, address)
	tree, err := pubkeys.BuildMerkleTree(pk.MainAddress, addresses, pubkeys.GlobalMerkleTree.DB)
	if err != nil {
		return nil, err
	}
	for _, a := range addresses {
		if !tree.IsAddressInTree(a) {
			return nil, fmt.Errorf("pubkey patricia trie fails to add pubkey")
		}
	}
	return tree, nil
}

// LoadPubKey : a - address in bytes of pubkey
//func LoadPubKey(a []byte, mainAddress common.Address) (pk *common.PubKey, err error) {
//	pkb, err := memDatabase.MainDB.Get(append(common.PubKeyDBPrefix[:], a...))
//	if err != nil {
//		return &common.PubKey{}, err
//	}
//	err = pk.Init(pkb, mainAddress)
//	if err != nil {
//		return &common.PubKey{}, err
//	}
//	return pk, nil
//}

// ProcessBlockPubKey : store pubkey on each transaction
func ProcessBlockPubKey(block, lastBlock Block) error {
	// A key's slot, id and length come from the schemes of the parent
	// (GOV-04): the parent's header, never the process-wide configuration,
	// which PubKey.Init decoded the key under. Block application installs
	// each block's config in the process (ProcessBlockEncryption, in a sync
	// batch too), but a node whose process config ever differs from the
	// header - a failed restore, a skipped change - must not assign another
	// slot and split.
	sigName, sigName2, _, _, err := lastBlock.GetSigNames()
	if err != nil {
		return fmt.Errorf("cannot read the schemes of block %d: %w", lastBlock.GetHeader().Height, err)
	}
	for _, txh := range block.TransactionsHashes {
		t, err := transactionsDefinition.LoadFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], txh.GetBytes())
		if err != nil {
			//TODO
			//transactionsDefinition.RemoveTransactionFromDBbyHash(common.TransactionPoolHashesDBPrefix[:], txh.GetBytes())
			return err
		}
		// Skip if pubkey bytes are empty (no pubkey included in transaction)
		if len(t.TxData.Pubkey.GetBytes()) == 0 {
			continue
		}
		pk, err := common.NamedKeyInSlots(t.TxData.Pubkey.Scheme, t.TxData.Pubkey.GetBytes(), sigName, sigName2)
		pk.MainAddress = t.TxData.Pubkey.MainAddress
		if err != nil {
			// Verify refused it as of the same parent: not in a checked block.
			return fmt.Errorf("tx %s: %w", txh.GetHex(), err)
		}
		t.TxData.Pubkey = pk
		// One line per registration, not the fifteen this used to emit. Every
		// fact those lines carried is either in the summary below or in the
		// error that reports the failure, and each error names the transaction
		// and the addresses itself so nothing depends on a preceding line
		// having survived. Registrations are rare on a live chain but arrive
		// back to back while syncing one, which is where the volume hurt.
		senderAddr := t.GetSenderAddress()

		// A key with no identity named is not registered: an identity is no
		// longer the key's own address (stage 2B), and Verify requires every
		// enclosed key to name its sender - the check below skips it.
		// Defence in depth. Verify() is the consensus gate and now requires the
		// enclosed key to name its sender as its identity, so this cannot fire
		// for a transaction that passed it. It is here because the binding
		// written below is what LoadPubKey later reports as "this key belongs
		// to X", and a signature made with the key then spends X's coins: any
		// future gap in Verify would become a permanent on-chain account
		// takeover the moment the block applied.
		//
		// Skipping rather than rejecting the block is deliberate. Refusing the
		// block would stall the node on a rewind-and-reapply loop — the failure
		// mode that stalled it once already — whereas skipping leaves the key
		// simply unbound, which is what an unproven claim deserves.
		if !bytes.Equal(pk.MainAddress.GetBytes(), senderAddr.GetBytes()) {
			logger.GetLogger().Printf("WARNING: refusing to register a key that names identity %s while sent by %s; key not bound",
				pk.MainAddress.GetHex(), senderAddr.GetHex())
			continue
		}

		height := block.GetHeader().Height
		if err := registerPubKey(pk, height, keyRegistrationSlots(t, pk, height, lastBlock), sigName, sigName2); err != nil {
			logger.GetLogger().Printf("ERROR: registering the key %s of identity %s from tx %s failed: %v",
				pk.Address.GetHex(), pk.MainAddress.GetHex(), txh.GetHex(), err)
			return err
		}
		logger.GetLogger().Printf("registered %s key %s (%d bytes) for identity %s from tx %s",
			map[bool]string{true: "primary", false: "secondary"}[pk.Primary],
			pk.Address.GetHex(), len(pk.GetBytes()), pk.MainAddress.GetHex(), txh.GetHex())
	}
	return nil
}

// keyRegistrationSlots is the slot mask recorded for the key a transaction
// of the block at `height` registers (P-01, KEYS-13): the slots whose break
// voids it, or pubkeys.NotVoidable for the registrations that need no
// signature of the identity. Decided by the transaction's shape:
//   - an opening (stage 2B): the address commits to the key and its partner,
//     and the key was unpublished until now;
//   - a recovery or address reveal: its authority is the revealed secret;
//   - the committed spare's own pure registration (the spare in force as of
//     the parent, so set when the account was opened or matured): the
//     commitment chose the key, whoever signed its registration.
//
// Every other key - a vouched registration, even of the committed spare - is
// vouched for by a key the identity already had, by a signature, which is
// what a forger of that key's scheme produces. Its mask is the slot of that
// signature, together with the mask of the vouching key itself while that
// key is voidable and younger than RecoveryCommitMaturityBlocks
// (pubkeys.InheritedSlots): a key a forger of one slot vouched in can vouch
// for a key of the other slot, and a break of the forged slot must void
// both. The vouching key is the one Verify authenticated the transaction
// with, as of the parent under the parent's schemes
// (Transaction.VoucherKeyAsOf). Such a key is voided if a slot of its mask is
// marked broken within RecoveryCommitMaturityBlocks (pubkeys.VoidedAsOf). A
// key whose id equals the identity's address is no exception: an address
// reveal publishes the key an old address hashed to, after which a forger of
// the identity's scheme could vouch it in.
func keyRegistrationSlots(tx transactionsDefinition.Transaction, pk common.PubKey, height int64, lastBlock Block) byte {
	sender := tx.GetSenderAddress()
	if tx.IsCommitmentRegistration() && opensAccount(sender, height) {
		return pubkeys.NotVoidable
	}
	if tx.IsRecoveryReveal() || tx.IsAddressReveal() {
		return pubkeys.NotVoidable
	}
	if tx.IsPureRegistration() && transactionsDefinition.IsCommittedSpare(sender, pk.Address, height-1) {
		return pubkeys.NotVoidable
	}
	return signerSlots(tx, height, lastBlock, "key "+pk.Address.GetHex())
}

// signerSlots is the slot mask of what tx's signature authorises in the
// block at height on lastBlock: the slot of the signature together with the
// mask its signing key inherits while voidable and younger than
// RecoveryCommitMaturityBlocks (pubkeys.InheritedSlots), the key read as of
// the parent under the parent's schemes (Transaction.VoucherKeyAsOf), as
// Verify authenticated it. Key registrations (keyRegistrationSlots) and
// locks (stage 2C) record it; what names what is being recorded, for the
// log. Errs to voiding (BothSlots) where the key is not there; a failed
// read of the registry is a local fault, never a guessed mask (AUD5-3A-2:
// the StorageError panic, recovered by block application).
func signerSlots(tx transactionsDefinition.Transaction, height int64, lastBlock Block, what string) byte {
	sender := tx.GetSenderAddress()
	slot := tx.SignatureSlot()
	if slot == 0 {
		// No signature: never in a verified block. Err to voiding.
		return pubkeys.BothSlots
	}
	sigName, sigName2, _, _, err := lastBlock.GetSigNames()
	if err != nil {
		logger.GetLogger().Printf("WARNING: cannot read the schemes of block %d to find the signing key of %s: %v; voidable by any break",
			lastBlock.GetHeader().Height, what, err)
		return pubkeys.BothSlots
	}
	// VoucherKeyAsOf raises a failed read of the registry (AUD5-3A-2).
	voucher, err := tx.VoucherKeyAsOf(sigName, sigName2, height-1)
	if err != nil {
		// Verify authenticated the transaction with this very key, so this
		// does not happen in a verified block. Err to voiding.
		logger.GetLogger().Printf("WARNING: no signing key of %s as of block %d for %s: %v; voidable by any break",
			sender.GetHex(), height-1, what, err)
		return pubkeys.BothSlots
	}
	inherited, err := pubkeys.InheritedSlots(voucher.Address.GetBytes(), height)
	transactionsDefinition.RaiseRegistryFault(err)
	if err != nil {
		logger.GetLogger().Printf("WARNING: cannot read the registration of the signing key of %s for %s: %v; voidable by any break",
			sender.GetHex(), what, err)
		return pubkeys.BothSlots
	}
	return slot | inherited
}

// registerPubKeyAtHeight registers pk on its own authority (genesis keys,
// tests): never voided.
func registerPubKeyAtHeight(pk common.PubKey, height int64, sigName, sigName2 string) error {
	return registerPubKey(pk, height, pubkeys.NotVoidable, sigName, sigName2)
}

// RegisterGenesisKey registers a key genesis names under its identity
// (pk.MainAddress) at height 0, through the routine block application uses:
// key record, list entry and registration record, never voidable (stage 2B,
// design section 7). A key already bound to another identity is an error.
func RegisterGenesisKey(pk common.PubKey, sigName, sigName2 string) error {
	return registerPubKeyAtHeight(pk, 0, sigName, sigName2)
}

// registerPubKey registers pk as of block `height`: the key record, the
// identity's address list, and - for a genuinely NEW registration - the
// registration record (height and voidability; historical registry, S3-06,
// P-01) and the rewind journal.
//
// One key, one identity (stage 2B, KEYS-01, design section 4): a key is bound
// to the first identity that registers it - its record names that identity,
// voided or not - and never moves. Every shape that registers a key refuses,
// in Verify as of the parent, a key bound to another identity
// (pubkeys.BoundElsewhereAsOf), and the block check refuses a block that
// registers one key id twice, so a block the check accepted never brings such
// a key here. Reaching this with one is a broken check: it fails the block.
// Takeover - a registration signed with the key itself taking it from the
// identity it was bound to (F-KEY-01) - is gone: squatting now needs a forged
// proof of possession.
//
// A key the identity already holds - in its list AND its record naming it -
// keeps its original record and gets no journal entry, so a duplicate
// registration in a later block (a commitment change enclosing it) neither
// makes the key look younger nor lets a rewind of that later block delete a
// key a still-canonical earlier block registered (QWID-2026-07 annex).
//
// The one exception is a key a scheme break voided: it is still in the list
// but in force nowhere, so registering it again is a new registration from
// this height. The journal keeps the record it replaces, and a rewind puts
// that back - the key is then voided again, as it was.
func registerPubKey(pk common.PubKey, height int64, slots byte, sigName, sigName2 string) error {
	if err := namedKeyRefusal(pk, sigName, sigName2); err != nil {
		return fmt.Errorf("key %s (%d bytes): %w", pk.Address.GetHex(), len(pk.GetBytes()), err)
	}
	// Every read comes before the first write (AUD5-3A-1): a failed read of
	// the registry returns ErrRegistryRead and writes nothing.
	prev, err := pubkeys.LoadPubKey(pk.Address.GetBytes())
	if err != nil && !errors.Is(err, pubkeys.ErrKeyNotFound) {
		return err
	}
	known := err == nil
	if known && !bytes.Equal(prev.MainAddress.GetBytes(), pk.MainAddress.GetBytes()) {
		return fmt.Errorf("key %s is bound to %s and cannot be registered for %s: the block check must refuse it",
			pk.Address.GetHex(), prev.MainAddress.GetHex(), pk.MainAddress.GetHex())
	}
	// Held: the record names the identity and the key is in its list. A
	// record naming it without a list entry is not written by any path (a
	// genesis transaction used to leave one, stage 2B removed that); should a
	// local database still hold one, it registers as new.
	if !known {
		return registerNew(pk, height, slots, nil, sigName, sigName2)
	}
	listed, err := pubkeys.IsRegisteredUnder(pk.MainAddress, pk.Address)
	if err != nil {
		return err
	}
	if !listed {
		return registerNew(pk, height, slots, nil, sigName, sigName2)
	}
	voided, err := pubkeys.VoidedAsOf(pk.Address.GetBytes(), height-1)
	if err != nil {
		return err
	}
	if !voided {
		tree, err := planKeyListAdd(pk, sigName, sigName2)
		if err != nil {
			return err
		}
		if err := StorePubKey(pk); err != nil {
			return err
		}
		if tree != nil {
			return tree.StoreTree(pk.MainAddress)
		}
		return nil
	}
	replaced, err := pubkeys.RegistrationRecord(pk.Address)
	if err != nil {
		return err
	}
	return registerNew(pk, height, slots, replaced, sigName, sigName2)
}

// registerNew writes a registration from this height: the key record, the
// list entry (kept when the key is a voided one of the identity's), the
// registration record and the journal entry, which carries `replaced` - the
// registration record of a voided key this revives, nil for a new key.
func registerNew(pk common.PubKey, height int64, slots byte, replaced []byte, sigName, sigName2 string) error {
	// Reads first: the list's tree is planned before the key record is
	// written, so a failed read writes nothing.
	tree, err := planKeyListAdd(pk, sigName, sigName2)
	if err != nil {
		return err
	}
	// PJ+TOP covers this height BEFORE anything of the registration is
	// written (AUD5-3B-8): start-up scans the journal only up to TOP, so an
	// entry above it would survive a stop before the block is stored. A
	// failed raise writes nothing and is a registry fault (a local fault).
	if err := raisePubKeyJournalTop(height); err != nil {
		return err
	}
	if err := journalPubKeyRegistration(height, pk.Address, pk.MainAddress, replaced); err != nil {
		return err
	}
	if err := StorePubKey(pk); err != nil {
		return err
	}
	if tree != nil {
		if err := tree.StoreTree(pk.MainAddress); err != nil {
			return err
		}
	}
	if err := pubkeys.StoreRegistration(pk.Address, height, slots); err != nil {
		return err
	}
	return nil
}

// pubKeyJournalKey builds the registration-journal key for one derived address
// at a block height (QWID-2026-07 annex).
func pubKeyJournalKey(height int64, derived common.Address) []byte {
	k := append(common.PubKeyRegistrationJournalDBPrefix[:], common.GetByteInt64(height)...)
	return append(k, derived.GetBytes()...)
}

// journalPubKeyRegistration records that block `height` newly registered
// `derived` under identity `mainAddr`, so UnregisterPubKeysAtHeight can undo
// exactly this registration if the block is later rewound. `replaced` is the
// record of a voided key this registration revived, nil otherwise.
func journalPubKeyRegistration(height int64, derived, mainAddr common.Address, replaced []byte) error {
	v := append(append([]byte{}, mainAddr.GetBytes()...), replaced...)
	return database.MainDB.Put(pubKeyJournalKey(height, derived), v)
}

// pubKeyJournalKeyLen is the length of a pubkey registration journal key:
// the PJ prefix, the height (8 bytes) and the registered key's id.
const pubKeyJournalKeyLen = 2 + 8 + common.AddressLength

// UnregisterPubKeysAtHeight undoes every pubkey registration the journal records
// for the given block height, called from RemoveBlockFromDB during a rewind so an
// orphaned branch's registrations do not persist and shadow the canonical chain
// (QWID-2026-07 annex). A failed read of the journal or of the registry stops
// it with ErrRegistryRead and leaves that entry, and the entries after it, in
// place (AUD5-3A-1). A failed write keeps the entry for retry.
func UnregisterPubKeysAtHeight(height int64) error {
	prefix := append(common.PubKeyRegistrationJournalDBPrefix[:], common.GetByteInt64(height)...)
	keys, err := database.MainDB.LoadAllKeys(prefix)
	if err != nil {
		return fmt.Errorf("%w: pubkey journal scan at height %d: %w", pubkeys.ErrRegistryRead, height, err)
	}
	for _, k := range keys {
		if len(k) != pubKeyJournalKeyLen {
			continue
		}
		if err := undoJournalEntry(k); err != nil {
			return err
		}
	}
	return nil
}

// undoJournalEntry undoes the registration one journal key records and
// deletes the key only after a successful undo. An unreadable entry is kept.
func undoJournalEntry(k []byte) error {
	var derived common.Address
	copy(derived.ByteValue[:], k[10:pubKeyJournalKeyLen])
	mainB, found, gerr := database.MainDB.GetOptional(k)
	if gerr != nil {
		return fmt.Errorf("%w: pubkey journal entry %x: %w", pubkeys.ErrRegistryRead, k, gerr)
	}
	if found {
		if len(mainB) != common.AddressLength && len(mainB) != common.AddressLength+8 && len(mainB) != common.AddressLength+9 {
			return fmt.Errorf("%w: malformed journal entry %x", pubkeys.ErrRegistryRead, k)
		}
		if err := undoPubKeyRegistration(derived, mainB); err != nil {
			return err
		}
	}
	return database.MainDB.Delete(k)
}

// undoPubKeyRegistration reverses one journalled registration: a new key is
// unregistered, a revived one gets back the record it had while voided.
func undoPubKeyRegistration(derived common.Address, journalled []byte) error {
	if replaced := journalled[common.AddressLength:]; len(replaced) > 0 {
		return pubkeys.RestoreRegistrationRecord(derived, replaced)
	}
	var mainAddr common.Address
	copy(mainAddr.ByteValue[:], journalled[:common.AddressLength])
	return unregisterPubKey(derived, mainAddr)
}

// UnregisterPubKeysAboveHeight undoes, in a SINGLE journal sweep, every pubkey
// registration recorded above target — the whole rewound range at once
// (QWID-2026-07 annex). It replaces calling UnregisterPubKeysAtHeight once per
// rewound block, which created a RocksDB iterator per block: on a deep rewind
// (common on a slow node that keeps falling behind) that was thousands of
// iterator allocations, almost all finding nothing, adding directly to the lag.
// Registrations are rare, so one scan of the small journal prefix is far cheaper.
//
// top is the highest height that may hold registrations (the pre-rewind tip).
// A rewind of up to journalPerHeightScanLimit blocks reads only those heights'
// journal prefixes; only a deeper one falls back to sweeping the whole
// journal, which grows with the chain's history (S9-04).
//
// It returns the first failed read (ErrRegistryRead, AUD5-3A-1) and stops
// there. A failed read of the scheme-break (PB) or retired-scheme (PS) record
// writes nothing: both are read before either is written. A failed read
// after them - of the journal or of a key's records - leaves the scheme
// records already cut to target and the registrations undone before it
// undone: a partly rewound registry. The caller, a rewind after its native
// loads, stops the node on any such error (fatal, as every failure past a
// rewind's checks). Start-up then continues from the last persist point and,
// before anything reads the registry, calls UnregisterPubKeysAboveStart with
// that height (services.undoRegistryAbove, final review I-1): it undoes every
// registration, scheme break and retired scheme above it, also those of a
// block whose application stopped before it was stored, reading the journal
// only up to PJ+TOP (AUD5-3B-8); it stops start-up if that fails.
func UnregisterPubKeysAboveHeight(target, top int64) error {
	if err := trimSchemeRecordsAbove(target); err != nil {
		return err
	}
	// Registrations are undone from the top height down, the reverse of the
	// order they were made in: a key registered, voided and registered again
	// above target is first given back its earlier record (by the later
	// registration's undo) and only then unregistered (by the earlier one's).
	// Bottom up, the later undo restored a record for a key already gone.
	// The caller's top is the last STORED block. A block that failed after
	// its registrations were written (application writes the registry before
	// the block is stored) left entries one height above it, which only the
	// journal's own top (PJ+TOP) names (audit 2026-12-15, low 2): scanned to
	// the caller's top alone, such a key stayed registered until the next
	// start. A database without the marker (written before stage 3B and not
	// restarted since) has its journal swept whole, as at start-up.
	journalTop, found, err := pubKeyJournalTop()
	if err != nil {
		return fmt.Errorf("%w: reading the key-registry journal top: %v", pubkeys.ErrRegistryRead, err)
	}
	if !found {
		return sweepJournalAbove(target)
	}
	top = max(top, journalTop)
	if top <= target {
		return nil
	}
	if top-target <= journalPerHeightScanLimit {
		for h := top; h > target; h-- {
			if err := UnregisterPubKeysAtHeight(h); err != nil {
				return err
			}
		}
		return nil
	}
	return sweepJournalAbove(target)
}

// trimSchemeRecordsAbove drops the scheme breaks (PB), retired schemes (PS)
// and scheme changes (PC, stage 3E section 7) recorded above target. All
// three records are read before any is written; a failed read is returned
// (ErrRegistryRead) and writes nothing, a failed write is logged.
func trimSchemeRecordsAbove(target int64) error {
	if err := pubkeys.SchemeRecordsReadable(); err != nil {
		return err
	}
	// The scheme breaks of the rewound blocks go with them: the keys they
	// voided are in force again (P-01).
	if err := pubkeys.DropSchemeBreaksAbove(target); err != nil {
		if errors.Is(err, pubkeys.ErrRegistryRead) {
			return err
		}
		logger.GetLogger().Println("cannot drop scheme breaks above", target, ":", err)
	}
	if err := pubkeys.DropRetiredSchemesAbove(target); err != nil {
		if errors.Is(err, pubkeys.ErrRegistryRead) {
			return err
		}
		logger.GetLogger().Println("cannot drop retired schemes above", target, ":", err)
	}
	// The spacing of spare replacements counts from the changes that stay.
	if err := pubkeys.DropSchemeChangesAbove(target); err != nil {
		if errors.Is(err, pubkeys.ErrRegistryRead) {
			return err
		}
		logger.GetLogger().Println("cannot drop scheme changes above", target, ":", err)
	}
	return nil
}

// fullJournalSweeps counts the sweeps of the whole journal (tests).
var fullJournalSweeps atomic.Int64

// FullJournalSweeps is how many times the whole registration journal was
// swept since the process started (tests of start-up, AUD5-3B-8).
func FullJournalSweeps() int64 { return fullJournalSweeps.Load() }

// sweepJournalAbove undoes, highest first, every journal entry above target
// found by one scan of the whole journal. Keys of another length than an
// entry's - the meta keys PJ+TOP and PJ+CUT among them - are skipped.
func sweepJournalAbove(target int64) error {
	fullJournalSweeps.Add(1)
	keys, err := database.MainDB.LoadAllKeys(common.PubKeyRegistrationJournalDBPrefix[:])
	if err != nil {
		return fmt.Errorf("%w: pubkey journal sweep: %w", pubkeys.ErrRegistryRead, err)
	}
	// Journal keys carry little-endian heights, so the scan is in no height
	// order: sort it, highest first.
	above := keys[:0]
	for _, k := range keys {
		if len(k) == pubKeyJournalKeyLen && common.GetInt64FromByte(k[2:10]) > target {
			above = append(above, k) // at or below the target stays canonical
		}
	}
	sort.SliceStable(above, func(i, j int) bool {
		return common.GetInt64FromByte(above[i][2:10]) > common.GetInt64FromByte(above[j][2:10])
	})
	for _, k := range above {
		if err := undoJournalEntry(k); err != nil {
			return err
		}
	}
	return nil
}

const journalPerHeightScanLimit = 2048

// unregisterPubKey removes one key record and drops its derived address from the
// identity's patricia trie (rebuilding the trie, or removing it entirely when the
// identity has no keys left). Mirror of StorePubKey + StorePubKeyInPatriciaTrie.
// The list is read first: a failed read removes nothing.
func unregisterPubKey(derived, mainAddr common.Address) error {
	if err := removeFromKeyList(derived, mainAddr); err != nil {
		return err
	}
	if err := database.MainDB.Delete(append(common.PubKeyMarshalDBPrefix[:], derived.GetBytes()...)); err != nil {
		return err
	}
	pubkeys.InvalidatePubKeyCache(derived.GetBytes())
	return pubkeys.DeleteRegistrationHeight(derived)
}

// removeFromKeyList drops derived from mainAddr's key list, rebuilding its
// trie or removing it when no key is left. An identity without a list has
// nothing to remove; a failed read of the list is returned and nothing is
// written. Write failures propagate to the rewind driver.
func removeFromKeyList(derived, mainAddr common.Address) error {
	addrs, err := pubkeys.LoadAddresses(mainAddr)
	if errors.Is(err, pubkeys.ErrKeyNotFound) {
		return pubkeys.RemoveMerkleTrieFromDB(mainAddr)
	}
	if err != nil {
		return err
	}
	kept := make([]common.Address, 0, len(addrs))
	for _, a := range addrs {
		if !bytes.Equal(a.GetBytes(), derived.GetBytes()) {
			kept = append(kept, a)
		}
	}
	if len(kept) == 0 {
		return pubkeys.RemoveMerkleTrieFromDB(mainAddr)
	}
	tree, err := pubkeys.BuildMerkleTree(mainAddr, kept, pubkeys.GlobalMerkleTree.DB)
	if err != nil {
		return err
	}
	return tree.StoreTree(mainAddr)
}

// The journal's meta keys (AUD5-3B-8). Five bytes long, so never a journal
// entry (pubKeyJournalKeyLen, 30 bytes), never under a height's 10-byte
// prefix, and skipped by the whole-journal sweep, which takes only keys of
// an entry's length. Each holds an 8-byte little-endian height
// (common.GetByteInt64).
var (
	// pubKeyJournalTopKey: PJ+TOP, at least every height the journal holds
	// an entry of. Raised before any write of a registration at a higher
	// height; start-up scans the heights above it continues from up to TOP
	// and then lowers TOP to that height.
	pubKeyJournalTopKey = append(common.PubKeyRegistrationJournalDBPrefix[:], 'T', 'O', 'P')
	// pubKeyJournalCutKey: PJ+CUT, the height up to which the journal's
	// entries were pruned (absent: none).
	pubKeyJournalCutKey = append(common.PubKeyRegistrationJournalDBPrefix[:], 'C', 'U', 'T')
)

// putJournalMeta writes a journal meta key (a test seam).
var putJournalMeta = func(k, v []byte) error { return database.MainDB.Put(k, v) }

// readJournalMeta reads a journal meta key. A failed read, or a value that
// is not 8 bytes, is an error wrapping ErrRegistryRead - never "absent".
func readJournalMeta(key []byte) (int64, bool, error) {
	if database.MainDB == nil {
		return 0, false, fmt.Errorf("%w: journal meta key %s: no database", pubkeys.ErrRegistryRead, key)
	}
	v, found, err := database.MainDB.GetOptional(key)
	if err != nil {
		return 0, false, fmt.Errorf("%w: journal meta key %s: %w", pubkeys.ErrRegistryRead, key, err)
	}
	if !found {
		return 0, false, nil
	}
	if len(v) != 8 {
		return 0, false, fmt.Errorf("%w: journal meta key %s holds %d bytes, not 8", pubkeys.ErrRegistryRead, key, len(v))
	}
	return common.GetInt64FromByte(v), true, nil
}

// pubKeyJournalTop is PJ+TOP; found is false for a database written before
// stage 3B. Read on every registration, never cached.
func pubKeyJournalTop() (top int64, found bool, err error) {
	return readJournalMeta(pubKeyJournalTopKey)
}

// raisePubKeyJournalTop makes PJ+TOP at least height: written when absent
// or lower. A failed read or write is ErrRegistryRead, and the caller then
// writes nothing of its registration.
func raisePubKeyJournalTop(height int64) error {
	top, found, err := pubKeyJournalTop()
	if err != nil {
		return fmt.Errorf("%w: raising the key-registry journal top to %d: %v", pubkeys.ErrRegistryRead, height, err)
	}
	if found && top >= height {
		return nil
	}
	if err := putJournalMeta(pubKeyJournalTopKey, common.GetByteInt64(height)); err != nil {
		return fmt.Errorf("%w: raising the key-registry journal top to %d: %v", pubkeys.ErrRegistryRead, height, err)
	}
	return nil
}

// UnregisterPubKeysAboveStart undoes, at start-up, every key-registry record
// above the height h the node continues from (final review I-1): the scheme
// breaks and retired schemes above h, then the journalled registrations
// above h. Those lie at heights h+1..TOP, scanned height by height (highest
// first); with TOP at or below h there is nothing to scan. A database
// written before stage 3B has no TOP: the whole journal is swept once. A
// TOP more than journalPerHeightScanLimit above h is swept whole too. After
// a scan TOP is lowered to h, so the next start reads nothing. Any failure
// is ErrRegistryRead-wrapped; start-up stops on it.
func UnregisterPubKeysAboveStart(h int64) error {
	return reconcileRegistrationsAtStart(h, nil)
}

func reconcileRegistrationsAtStart(h int64, classify func(common.PubKey) (bool, error)) error {
	if err := trimSchemeRecordsAbove(h); err != nil {
		return err
	}
	top, found, err := pubKeyJournalTop()
	if err != nil {
		return err
	}
	switch {
	case found && top <= h:
		if classify != nil {
			return migrateLegacyKeys(h, false, classify)
		}
		return nil
	case found && top-h <= journalPerHeightScanLimit:
		for ht := top; ht > h; ht-- {
			if err := UnregisterPubKeysAtHeight(ht); err != nil {
				return err
			}
		}
	default:
		if err := sweepJournalAbove(h); err != nil {
			return err
		}
	}
	// Keep TOP until the migration completes so an interrupted restart can
	// still distinguish an unfinished write from an unjournalled local key.
	if classify != nil {
		if err := migrateLegacyKeys(h, found && top > h, classify); err != nil {
			return err
		}
	}
	if err := putJournalMeta(pubKeyJournalTopKey, common.GetByteInt64(h)); err != nil {
		return fmt.Errorf("%w: lowering the key-registry journal top to %d: %v", pubkeys.ErrRegistryRead, h, err)
	}
	return nil
}

// pubKeyJournalPruneHeights is how many heights one PrunePubKeyJournal call
// prunes at most.
const pubKeyJournalPruneHeights = 64

// PrunePubKeyJournal deletes the journal entries of the next heights above
// PJ+CUT (absent: from height 0), at most pubKeyJournalPruneHeights of them,
// never above floor - the EVM journal floor F: no rewind targets a height
// below F and an undo touches only heights above its target, so no entry at
// or below F is read again. The deletes and the new CUT are one batch. It
// returns the CUT after the call (-1: nothing pruned yet). The registry's
// records (PM, key lists, PR, PB, PS) are never touched.
func PrunePubKeyJournal(floor int64) (cut int64, err error) {
	if database.MainDB == nil {
		return -1, nil
	}
	cut, found, err := readJournalMeta(pubKeyJournalCutKey)
	if err != nil {
		return -1, err
	}
	if !found {
		cut = -1
	}
	from := cut + 1
	to := min(cut+pubKeyJournalPruneHeights, floor)
	if to < from {
		return cut, nil
	}
	var doomed [][]byte
	for h := from; h <= to; h++ {
		keys, err := database.MainDB.LoadAllKeys(append(common.PubKeyRegistrationJournalDBPrefix[:], common.GetByteInt64(h)...))
		if err != nil {
			return cut, fmt.Errorf("%w: pubkey journal scan at height %d: %w", pubkeys.ErrRegistryRead, h, err)
		}
		doomed = append(doomed, keys...)
	}
	b := database.NewBatch()
	for _, k := range doomed {
		b.Delete(k)
	}
	b.Put(pubKeyJournalCutKey, common.GetByteInt64(to))
	if err := database.MainDB.CommitBatch(b); err != nil {
		return cut, fmt.Errorf("pruning the pubkey journal to %d: %w", to, err)
	}
	return to, nil
}

// pruneJournalAtPersist is PrunePubKeyJournal (a test seam).
var pruneJournalAtPersist = PrunePubKeyJournal

// FollowSchemesInActiveWallet makes the active wallet's slots run sigName and
// sigName2 (wallet.FollowSchemes) and stores the file when it switched one. A
// rewind calls it with its target block's schemes, which it has just
// installed in the process (report audit/2026-12-20/fork-vote.md): left on the
// abandoned branch's key, the node signed nonces that did not count - no
// vote, no price - until it was restarted. Nil without an active wallet.
func FollowSchemesInActiveWallet(sigName, sigName2 string) error {
	w := wallet.GetActiveWallet()
	if w == nil {
		return nil
	}
	changed, err := w.FollowSchemes(sigName, sigName2)
	if changed {
		logger.GetLogger().Printf("the wallet signs again under %s / %s, the schemes of the block the node rewound to", sigName, sigName2)
		if serr := w.StoreJSON(); serr != nil {
			err = errors.Join(err, serr)
		}
	}
	return err
}
