package genesis

import (
	"encoding/hex"
	"encoding/json"
	"github.com/qwid-org/qwid-node/internal/testkeys"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/wallet"
)

// keyPair is the two public keys (hex) of one genesis identity and the
// identity address they make.
type keyPair struct {
	first, second string
	id            common.Address
}

func newKeyPair(t *testing.T) keyPair {
	t.Helper()
	p := keyPair{first: newPubKeyHex(t, common.SigName()), second: newPubKeyHex(t, common.SigName2())}
	p.id = identityOfHex(t, p.first, p.second)
	return p
}

// identityOfHex is section 1 spelled out: IdentityAddress of the two keys'
// ids, the first derived as a primary key, the second as a secondary one.
func identityOfHex(t *testing.T, firstHex, secondHex string) common.Address {
	t.Helper()
	b1, _ := hex.DecodeString(firstHex)
	b2, _ := hex.DecodeString(secondHex)
	k1, err := testkeys.ID(b1, true)
	if err != nil {
		t.Fatal(err)
	}
	k2, err := testkeys.ID(b2, false)
	if err != nil {
		t.Fatal(err)
	}
	return common.IdentityAddress(k1, k2)
}

// identityConfig is a genesis config whose operator is op, with a staking
// entry for op and one for every other pair.
func identityConfig(op keyPair, others ...keyPair) Genesis {
	g := pinnedGenesis()
	// pinnedGenesis keeps its pinned digest; a config that loads declares a
	// difficulty within the stage 3E bounds (500..12800).
	g.Difficulty = 820
	// ... and a supply below 2^58 (R2-SWEEP-01); the pinned config's 2.3e18
	// is refused when a config is applied (SignConfig, the node's start).
	g.MaxTotalSupply, g.InitSupply = 230000000000000000, 23000000000000000
	g.OperatorPubKey, g.OperatorPubKey2 = op.first, op.second
	g.StakedBalances = []GenesisStaking{{
		Account: op.id.GetHex(), Amount: 5, DelegatedAccount: 1, OperationalAccount: true,
		PubKey: op.first, PubKey2: op.second,
	}}
	for i, o := range others {
		g.StakedBalances = append(g.StakedBalances, GenesisStaking{
			Account: o.id.GetHex(), Amount: 5, DelegatedAccount: int16(2 + i), OperationalAccount: true,
			PubKey: o.first, PubKey2: o.second,
		})
	}
	g.Transactions = nil
	return g
}

func loadConfig(t *testing.T, g Genesis) (Genesis, error) {
	t.Helper()
	b, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	return Load(writeGenesisFile(t, b))
}

func TestGenesisIdentitiesDeriveFromTheTwoKeys(t *testing.T) {
	logger.InitLogger()
	op, other := newKeyPair(t), newKeyPair(t)
	g := identityConfig(op, other)
	if _, err := loadConfig(t, g); err != nil {
		t.Fatalf("a config whose addresses are the identities of their keys was refused: %v", err)
	}
	opID, stakers, err := deriveGenesisIdentities(g)
	if err != nil {
		t.Fatal(err)
	}
	if opID.address != op.id {
		t.Fatalf("operator identity %s, want IdentityAddress of its two keys %s", opID.address.GetHex(), op.id.GetHex())
	}
	for i, want := range []common.Address{op.id, other.id} {
		if got := stakers[i].address; got != want {
			t.Fatalf("staking entry %d: identity %s, want %s", i, got.GetHex(), want.GetHex())
		}
	}
	if got, err := IdentityFromKeys(other.first, other.second); err != nil || got != other.id {
		t.Fatalf("IdentityFromKeys = %s, %v; want %s", got.GetHex(), err, other.id.GetHex())
	}
	// The order of the keys is the identity: swapped, they make another one.
	if swapped := identityOfHex(t, op.second, op.first); swapped == op.id {
		t.Fatal("swapping the keys gave the same identity")
	}
}

func TestGenesisRefusesStatedAddressThatDisagrees(t *testing.T) {
	logger.InitLogger()
	op, other := newKeyPair(t), newKeyPair(t)
	g := identityConfig(op, other)
	// What every shipped config states: the first key's own id.
	b1, _ := hex.DecodeString(other.first)
	kid1, _ := testkeys.ID(b1, true)
	g.StakedBalances[1].Account = kid1.GetHex()
	_, err := loadConfig(t, g)
	if err == nil {
		t.Fatal("a staking entry stating an address its keys do not make was loaded")
	}
	for _, want := range []string{"staked_balances[1]", kid1.GetHex(), other.id.GetHex()} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("the refusal does not name %s: %v", want, err)
		}
	}
}

func TestGenesisRefusesMissingSecondKey(t *testing.T) {
	logger.InitLogger()
	op, other := newKeyPair(t), newKeyPair(t)

	g := identityConfig(op, other)
	g.OperatorPubKey2 = ""
	if _, err := loadConfig(t, g); err == nil || !strings.Contains(err.Error(), "operator_pub_key_2") {
		t.Fatalf("an operator without operator_pub_key_2 was not refused by name: %v", err)
	}

	// A pre-2B config fails like this; the refusal sends the reader to the
	// procedure that regenerates it.
	if _, err := loadConfig(t, g); err == nil || !strings.Contains(err.Error(), "docs/genesis-procedure.md") {
		t.Fatalf("the refusal does not point to docs/genesis-procedure.md: %v", err)
	}

	// A primary-scheme key in the second key's place is not a pair either.
	g = identityConfig(op, other)
	g.OperatorPubKey2 = other.first
	if _, err := loadConfig(t, g); err == nil || !strings.Contains(err.Error(), "operator_pub_key_2") {
		t.Fatalf("a primary-scheme key as operator_pub_key_2 was not refused by name: %v", err)
	}

	g = identityConfig(op, other)
	g.StakedBalances[1].PubKey2 = ""
	if _, err := loadConfig(t, g); err == nil || !strings.Contains(err.Error(), "staked_balances[1]") ||
		!strings.Contains(err.Error(), "pub_key_2") {
		t.Fatalf("a staking entry without pub_key_2 was not refused by name: %v", err)
	}

	// A second key in the first key's place is not a pair.
	g = identityConfig(op, other)
	g.StakedBalances[1].PubKey = other.second
	if _, err := loadConfig(t, g); err == nil || !strings.Contains(err.Error(), "staked_balances[1]") {
		t.Fatalf("a secondary-scheme key as pub_key was not refused: %v", err)
	}
}

// One key, one identity (KEYS-01): two genesis entries naming different
// identities may not share a key. An entry repeating its own identity's keys
// (the operator and its staking entry) is fine.
func TestGenesisRefusesKeySharedBetweenIdentities(t *testing.T) {
	logger.InitLogger()
	op, other := newKeyPair(t), newKeyPair(t)

	g := identityConfig(op, other)
	if _, _, err := deriveGenesisIdentities(g); err != nil {
		t.Fatalf("the operator's own staking entry repeating its keys was refused: %v", err)
	}

	// Staking entry 1 takes the operator's first key with its own second key.
	g = identityConfig(op, other)
	g.StakedBalances[1].PubKey = op.first
	mixed := identityOfHex(t, op.first, other.second)
	g.StakedBalances[1].Account = mixed.GetHex()
	_, err := loadConfig(t, g)
	if err == nil {
		t.Fatal("two identities sharing a key were loaded")
	}
	for _, want := range []string{"operator", "staked_balances[1]"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("the refusal does not name %s: %v", want, err)
		}
	}

	// Two staking entries sharing a second key.
	third := newKeyPair(t)
	g = identityConfig(op, other, third)
	g.StakedBalances[2].PubKey2 = other.second
	mixed = identityOfHex(t, third.first, other.second)
	g.StakedBalances[2].Account = mixed.GetHex()
	if _, err := loadConfig(t, g); err == nil || !strings.Contains(err.Error(), "staked_balances[1]") ||
		!strings.Contains(err.Error(), "staked_balances[2]") {
		t.Fatalf("two staking entries sharing a key were not refused by name: %v", err)
	}
}

// Genesis registers both keys of an identity under it through the routine
// block application uses, never voidable: list entry and record for each.
func TestGenesisRegistersBothKeysUnderTheIdentity(t *testing.T) {
	logger.InitLogger()
	withTempRegistry(t)
	op := newKeyPair(t)
	id, err := genesisIdentityOf("operator", op.first, op.second)
	if err != nil {
		t.Fatal(err)
	}
	if err := registerGenesisIdentity(id); err != nil {
		t.Fatal(err)
	}
	// The same identity listed twice (operator and its staking entry).
	if err := registerGenesisIdentity(id); err != nil {
		t.Fatalf("registering the operator's keys again for its staking entry failed: %v", err)
	}
	for _, k := range []common.PubKey{id.first, id.second} {
		if !mustRead(pubkeys.IsRegisteredUnder(op.id, k.Address)) {
			t.Fatalf("key %s is not in the list of %s", k.Address.GetHex(), op.id.GetHex())
		}
		rec, err := pubkeys.LoadPubKey(k.Address.GetBytes())
		if err != nil || rec.MainAddress.ByteValue != op.id.ByteValue {
			t.Fatalf("key %s: record %v names %s, want %s", k.Address.GetHex(), err, rec.MainAddress.GetHex(), op.id.GetHex())
		}
		if r := mustRead(pubkeys.RegistrationRecord(k.Address)); len(r) != 8 || common.GetInt64FromByte(r) != 0 {
			t.Fatalf("key %s: registration record %x, want height 0 and no slot mask (never voidable)", k.Address.GetHex(), r)
		}
	}
	if !mustRead(pubkeys.HasOperatorKeysAsOf(op.id, common.SigName(), common.SigName2(), 0)) {
		t.Fatal("the identity does not hold both keys as of block 0")
	}
	if err := pubkeys.KeyListsNameTheirOwner(); err != nil {
		t.Fatal(err)
	}
}

// A genesis transaction's pub_key registers nothing (builder check A2/B3):
// it used to leave a record naming the recipient with no list entry.
func TestGenesisTransactionWritesNoKeyRecord(t *testing.T) {
	logger.InitLogger()
	withTempRegistry(t)
	common.SetChainTagForTest(t, [32]byte{0x6E, 0x6B})
	restore := account.SnapshotStateForTest()
	account.ResetStateForTest()
	t.Cleanup(restore)

	w := genesisTestWallet(t)
	opID, err := genesisIdentityOf("operator", hex.EncodeToString(w.Account1.PublicKey.GetBytes()), hex.EncodeToString(w.Account2.PublicKey.GetBytes()))
	if err != nil {
		t.Fatal(err)
	}
	if err := registerGenesisIdentity(opID); err != nil {
		t.Fatal(err)
	}
	stranger := newKeyPair(t)
	b, _ := hex.DecodeString(stranger.first)
	strangerKey, _ := testkeys.ID(b, true)
	recipient := common.IdentityAddress(strangerKey, strangerKey)

	const ts, nonce = int64(1_700_000_000), int64(0)
	genTx := GenesisTransactions{Account: recipient.GetHex(), Amount: 1_000, DelegatedAccount: 1, PubKey: stranger.first}
	tx, err := buildGenesisTransaction(w.MainAddress, recipient, genTx, nonce, ts)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.SignGenesisLegacy(w, true); err != nil {
		t.Fatal(err)
	}
	genTx.Signature = hex.EncodeToString(tx.Signature.GetBytes())
	GenesisTransaction(w.MainAddress, recipient, genTx, nonce, ts)

	if _, err := pubkeys.LoadPubKey(strangerKey.GetBytes()); err == nil {
		t.Fatal("a genesis transaction's pub_key was given a key record")
	}
	if _, err := pubkeys.LoadAddresses(recipient); err == nil {
		t.Fatal("a genesis transaction gave its recipient a key list")
	}
	if err := pubkeys.KeyListsNameTheirOwner(); err != nil {
		t.Fatal(err)
	}
}

// genesisTestWallet is an operator wallet with both keys and its identity
// address, as the generator makes one.
func genesisTestWallet(t *testing.T) *wallet.Wallet {
	t.Helper()
	w := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	w.SetPassword("genesis-identity-test")
	w.Iv = wallet.GenerateNewIv()
	acc1, err := wallet.GenerateNewAccount(w, common.SigName())
	if err != nil {
		t.Skipf("liboqs unavailable: %v", err)
	}
	acc2, err := wallet.GenerateNewAccount(w, common.SigName2())
	if err != nil {
		t.Skipf("liboqs unavailable: %v", err)
	}
	w.Account1, w.Account2 = acc1, acc2
	w.SetIdentityFromAccounts()
	return &w
}
