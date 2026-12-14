// Package qwid is the sale bot's QWID-node side: which recipients a delivery
// must never go to, how a delivery is built and signed, how the node's DETS
// locations map onto the bot's states, and a thin RPC client.
//
// It changes nothing on the node: every request is one the website or the
// wallets already send.
package qwid

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

// Location is where the node says a delivery is.
type Location int

const (
	LocUnknown  Location = iota // the node knows no such transaction
	LocPending                  // waiting for a block: pool_db, memory_main
	LocInEscrow                 // in a block, value held in escrow: confirmed_db+escrow, memory_escrow
	LocSettled                  // in a block, nothing outstanding: confirmed_db
	LocVoided                   // value never moved: cancelled, expired
	LocOther                    // any other state (multisig, a string this bot does not know)
)

func (l Location) String() string {
	switch l {
	case LocUnknown:
		return "unknown"
	case LocPending:
		return "pending"
	case LocInEscrow:
		return "in-escrow"
	case LocSettled:
		return "settled"
	case LocVoided:
		return "voided"
	}
	return "other"
}

// EscrowDelayBlocks is the hot sale account's escrow delay (2 hours at 10 s per
// block). A delivery leaves escrow at the earliest this many blocks after the
// block that included it, and that block is at or above its stamped height.
const EscrowDelayBlocks = 720

// SettledNotBefore never lets a delivery count as settled before the QWID
// height reaches its stamped height + EscrowDelayBlocks: before that its value
// can only still be in escrow, whatever the node's location string says (final
// review M6). Any other location is returned unchanged.
func SettledNotBefore(loc Location, stamped, height int64) Location {
	if loc == LocSettled && height < stamped+EscrowDelayBlocks {
		return LocInEscrow
	}
	return loc
}

// VoidFinal reports whether the block at voidBlock that voided a delivery
// (VoidHeight) is out of reach of a rewind at height: one fork rewind or one
// start-up rewind to a consistent tip removes at most
// common.MaxForkRewindDepth blocks below the tip (R2-SALE-02). It is no bound
// on chained fork rewinds or on start-up's fallback below that depth, and it
// trusts this one node's chain (docs/sale-runbook.md). Written as a
// difference: a void block near MaxInt64 cannot wrap it (follow-up N2).
func VoidFinal(voidBlock, height int64) bool {
	return height-voidBlock > common.MaxForkRewindDepth
}

// VoidBlockRefusal refuses a void block above the node's height + 1, read
// before it (a block being applied can show its void record before it is
// stored): a sane node never reports one, so it is no answer (R2-SALE-02
// follow-up N2).
func VoidBlockRefusal(voidBlock, height int64) error {
	if voidBlock-1 > height {
		return fmt.Errorf("VOID names block %d, above the node's tip %d", voidBlock, height)
	}
	return nil
}

// ParseVOID reads the node's VOID reply (rpc/server handleVOID): "CX" alone
// when no void record is stored, "CX" and the 9-byte record (the voiding
// block's height, 8 bytes little-endian, then the reason) when one is.
// Anything else - an older node's "Invalid signature with length 0" (from
// loopback; "Private operations only allowed from localhost" from another
// host), a "VOID:" text, a timeout - is an error, never "not voided".
func ParseVOID(reply []byte) (height int64, voided bool, err error) {
	switch {
	case string(reply) == "CX":
		return 0, false, nil
	case len(reply) == 11 && string(reply[:2]) == "CX":
		if h := common.GetInt64FromByte(reply[2:10]); h > 0 {
			return h, true, nil
		}
	}
	return 0, false, fmt.Errorf("unexpected VOID reply %.60q (a node older than this bot does not answer VOID)", reply)
}

// ParseDETSLocation reads the node's DETS reply for a 32-byte hash:
// "TX" + 1 byte length + location + transaction bytes, or a bare "TX" when the
// node has no such transaction (rpc/server/server.go handleDETS, txLocation).
// Anything else - "Timeout", an error text, a truncated reply - is an error,
// never LocUnknown: "unknown" is what lets a caller conclude a broadcast was
// lost.
func ParseDETSLocation(reply []byte) (Location, error) {
	if len(reply) < 2 || string(reply[:2]) != "TX" {
		return LocUnknown, fmt.Errorf("unexpected DETS reply: %.40q", reply)
	}
	if len(reply) == 2 {
		return LocUnknown, nil
	}
	n := int(reply[2])
	if n == 0 || len(reply) < 3+n {
		return LocUnknown, fmt.Errorf("malformed DETS location: %.40q", reply)
	}
	switch string(reply[3 : 3+n]) {
	case "pool_db", "memory_main":
		return LocPending, nil
	case "confirmed_db+escrow", "memory_escrow":
		return LocInEscrow, nil
	case "confirmed_db":
		return LocSettled, nil
	case "cancelled", "expired":
		return LocVoided, nil
	}
	return LocOther, nil
}

// RecipientRefusal says why a plain transfer must not go to addr, or "" when
// it may. Each refused address is one where a plain transfer stakes, withdraws,
// trades, runs the EVM or vanishes instead of delivering. tokens are the DEX's
// registered token contracts (RPC LTKN); isToken says whether addr is one
// (Client.IsToken); hot is the sale account itself.
//
// Arbitrary contracts that are not registered tokens cannot be recognised
// through the node's RPC; that residual risk is accepted (design spec).
func RecipientRefusal(addr, hot common.Address, isToken bool) string {
	b := addr.GetBytes()
	if len(b) != common.AddressLength {
		return "not a 20-byte address"
	}
	if allZero(b[:common.AddressLength-2]) {
		return "zero or precompile address"
	}
	if n, err := account.IntDelegatedAccountFromAddress(addr); err == nil && n > 0 {
		switch {
		case n < 256:
			return fmt.Sprintf("delegated account %d: a transfer would stake", n)
		case n < 512:
			return fmt.Sprintf("delegated account %d: a transfer would withdraw rewards", n)
		}
		return fmt.Sprintf("delegated account %d: a transfer would be a DEX operation", n)
	}
	// Defence in depth: the delegated-account shape itself (non-zero first two
	// bytes, eighteen zero bytes), whatever the helper above accepts.
	if allZero(b[2:]) {
		return "delegated-account-shaped address"
	}
	if dex := common.GetDexAccountAddress(); bytes.Equal(b, dex.GetBytes()) {
		return "the DEX account"
	}
	if common.IsRecoveryAddress(addr) {
		return "a key-recovery address"
	}
	if isToken {
		return "a registered DEX token contract"
	}
	if bytes.Equal(b, hot.GetBytes()) {
		return "the sale account itself"
	}
	return ""
}

func allZero(b []byte) bool {
	for _, x := range b {
		if x != 0 {
			return false
		}
	}
	return true
}

// registeredKeys returns the identity's registered keys and commitments (RPC
// PUBA, public), read only while the node is confirmed to serve this
// process's network (as RPCClient.request). A variable so tests need no node.
var registeredKeys = func(a common.Address) (wallet.RegisteredKeys, error) {
	reply, err := (&RPCClient{}).request(append([]byte("PUBA"), a.GetBytes()...))
	if err != nil {
		return wallet.RegisteredKeys{}, err
	}
	return wallet.ParsePUBA(reply)
}

// DeliveryFeeAt is the fee of a delivery signed at gasPrice from the hot
// account (escrow delay EscrowDelayBlocks): the price times the gas, raised to
// cover the hold as BuildDelivery raises it. The bot's -delivery-fee reserve
// must cover it.
func DeliveryFeeAt(gasPrice int64) (int64, error) {
	tx := transactionsDefinition.Transaction{GasPrice: gasPrice}
	tx.GasUsage = tx.GasUsageEstimate()
	if err := transactionsDefinition.ApplyHoldFee(&tx, common.HoldFee(EscrowDelayBlocks)); err != nil {
		return 0, err
	}
	return tx.CalcFee()
}

// BuildDelivery builds and signs the plain transfer of amount base units from
// w's main address to `to`: no OptData (OptData to a non-delegated recipient
// runs the EVM), no key, no lock; signed with the live scheme; the escrow hold
// fee included. senderAccount is the sale account's bare account encoding (the
// DETS "AC" reply without its prefix); it must be that account, so the hold fee
// can never be skipped silently. The returned hash identifies txBytes.
// gasPrice (the bot's -gas-price, keyactions.GasPrice) is the least price it
// signs at; the hold fee may raise it (ApplyHoldFee: about 41 for the hot
// account's 720-block hold).
//
// The dedicated campaign account uses the purchase ID as its signed nonce.
// Signing can yield distinct transactions: the caller must store the
// result before broadcasting and never call this twice for one purchase.
func BuildDelivery(w *wallet.Wallet, id uint64, to common.Address, amount int64, height int64, senderAccount []byte, gasPrice int64) (hash [32]byte, txBytes []byte, err error) {
	if id == 0 || id > 1<<63-1 {
		return hash, nil, errors.New("purchase id does not fit a QWID nonce")
	}
	if w == nil {
		return hash, nil, errors.New("no wallet")
	}
	if amount <= 0 {
		return hash, nil, fmt.Errorf("amount must be positive, got %d", amount)
	}
	if gasPrice < 1 || gasPrice > common.MaxGasPrice {
		return hash, nil, fmt.Errorf("gas price %d outside 1..%d", gasPrice, common.MaxGasPrice)
	}
	sender := w.MainAddress
	if r := RecipientRefusal(to, sender, false); r != "" {
		return hash, nil, fmt.Errorf("refused recipient %x: %s", to.GetBytes(), r)
	}
	var acc account.Account
	if err := acc.ReadReply(senderAccount); err != nil {
		return hash, nil, fmt.Errorf("sender account unreadable: %w", err)
	}
	if !bytes.Equal(acc.Address[:], sender.GetBytes()) {
		return hash, nil, fmt.Errorf("sender account bytes are for %x, not %x", acc.Address[:], sender.GetBytes())
	}

	// Exactly one scheme is in force (common.IsPaused2 is !IsPaused): the
	// primary while it is live, else the secondary.
	primary := !common.IsPaused()
	tx := transactionsDefinition.Transaction{
		TxData: transactionsDefinition.TxData{
			Recipient:                  to,
			Amount:                     amount,
			OptData:                    nil,
			Pubkey:                     common.PubKey{},
			DelegatedAccountForLocking: common.GetDelegatedAccountAddress(1),
		},
		TxParam: transactionsDefinition.TxParam{
			ChainID:     common.GetChainID(),
			Sender:      sender,
			SendingTime: common.GetCurrentTimeStampInSecond(),
			Nonce:       int64(id),
		},
		Height:   height,
		GasPrice: gasPrice,
	}
	tx.GasUsage = tx.GasUsageEstimate()
	if err := transactionsDefinition.ApplyHoldFee(&tx, transactionsDefinition.RequiredHoldFee(tx, acc)); err != nil {
		return hash, nil, err
	}
	if err := tx.CalcHashAndSet(); err != nil {
		return hash, nil, err
	}

	keys, err := registeredKeys(sender)
	if err != nil {
		return hash, nil, fmt.Errorf("cannot read the sale account's keys: %w", err)
	}
	// A plain transfer carries no key, so the paused-scheme rule of
	// SendRefusal does not apply; the spare rule does.
	if r := wallet.SendRefusal(keys, false, false, false, nil, false, wallet.TxShape{}); r != "" {
		return hash, nil, errors.New(r)
	}
	if !CanSignWith(keys, w, !primary) {
		return hash, nil, errors.New("the sale account has no registered key of the signature scheme in force; the node would refuse the delivery (after a primary pause: register the committed spare, runbook)")
	}
	if err := tx.SignTx(w, primary); err != nil {
		return hash, nil, err
	}
	copy(hash[:], tx.Hash.GetBytes())
	return hash, tx.GetBytes(), nil
}

// CanSignWith reports whether w can sign a transaction the node accepts for an
// identity with keys: w's OWN key of the scheme in force - the primary while
// it is live, the secondary once the primary is paused - is registered in
// force as the NEWEST key of its slot, and is of that scheme's key length.
// PUBA's HasPrimary/HasSecondary alone are not enough: they compare key
// lengths only, so after a replacement by a scheme with the same key length
// (Falcon-512 -> Falcon-padded-512) the superseded key still passes. Same rule
// as services.SigningSlot, which compares key bytes; a key's address is the
// hash of its bytes and slot. Newest: the node verifies a transaction that
// carries no key with the last key of the slot and length it has registered
// (wallet.RegisteredKeys.NewestKey); requiring the last of the slot is that
// rule or stricter (PUBA gives no key lengths).
func CanSignWith(keys wallet.RegisteredKeys, w *wallet.Wallet, primaryPaused bool) bool {
	if w == nil {
		return false
	}
	primary := !primaryPaused
	pk, n, has := w.Account1.PublicKey.GetBytes(), common.PubKeyLength(), keys.HasPrimary
	if !primary {
		pk, n, has = w.Account2.PublicKey.GetBytes(), common.PubKeyLength2(), keys.HasSecondary
	}
	if !has || len(pk) == 0 || len(pk) != n {
		return false
	}
	own, err := common.PubKeyToAddress(pk, primary)
	if err != nil {
		return false
	}
	newest, ok := keys.NewestKey(primary)
	return ok && newest == own.ByteValue
}

// StampHeight returns the QWID height stamped in a delivery's signed bytes
// (Transaction.Height): blocks above that height + common.MaxTransactionAgeBlocks
// can no longer include it (S4-01).
func StampHeight(txBytes []byte) (int64, error) {
	var tx transactionsDefinition.Transaction
	tx, _, err := tx.GetFromBytes(txBytes)
	if err != nil {
		return 0, fmt.Errorf("delivery bytes: %w", err)
	}
	return tx.Height, nil
}

// PendingTx is one entry of the node's PEND answer.
type PendingTx struct {
	Hash      [32]byte
	Sender    common.Address
	Recipient common.Address
	Amount    int64 // base units
	Pool      string
	// MaturesAt: for an escrow entry, the height its escrow settles at
	// (inclusion + the sender's delay); 0 otherwise.
	MaturesAt int64
}

// Client is what the sale engine needs from a QWID node.
type Client interface {
	// RefreshEncryption loads the node's signature schemes (which is live,
	// which paused) into this process, so the next delivery is signed with
	// a live one.
	RefreshEncryption() error
	// CanSign reports whether the hot account has a registered key of the
	// scheme the bot signs with now (RPC PUBA; see CanSignWith). Call after
	// RefreshEncryption. An error wrapping ErrSchemeReplaced: the scheme in
	// force is not the one the wallet was loaded with.
	CanSign() (bool, error)
	Height() (int64, error)
	// Tip is the node's height and rewind sequence from one TIPS reply. A
	// rewind under way, or a node without TIPS, is an error: the bot decides
	// nothing on a height it cannot pair with the sequence.
	Tip() (height int64, rewinds uint64, err error)
	Balance(common.Address) (int64, error)
	// SentHistory returns how many transactions a has sent on chain (its
	// SentCount) and the hashes of the most recent of them, oldest first:
	// recent[i] is sent-history entry count-len(recent)+i. The node returns
	// at most 50.
	SentHistory(a common.Address) (count int64, recent [][32]byte, err error)
	Location(hash [32]byte) (Location, error)
	// VoidHeight returns the height of the block that voided hash, as the
	// node holds it now (RPC VOID), and false when it holds no void record.
	// An error - an older node, a read fault - is no answer.
	VoidHeight(hash [32]byte) (height int64, voided bool, err error)
	// Credit reads the node's settled escrow credit for hash (RPC CRED) and
	// false when it holds none. An error - an older node, a read fault - is
	// no answer.
	Credit(hash [32]byte) (Credit, bool, error)
	Broadcast(txBytes []byte) error
	PendingFrom(common.Address) ([]PendingTx, error)
	// IsToken says whether a is a registered DEX token (RPC LTKN ‖ a). An
	// error is no answer: the caller delivers nothing to a on it.
	IsToken(a common.Address) (bool, error)
}

// RPCClient is Client over the node's wallet RPC (clientrpc.ConnectRPC must be
// running). PEND and LTKN are signed with W: PEND names the sale account, so
// the node checks the request against that account's registered key; LTKN
// against the wallets on the node's machine.
type RPCClient struct {
	W    *wallet.Wallet
	call func([]byte) []byte
	// guard confirms the node still serves this process's network
	// (clientrpc.EnsureChainTag when nil); see request.
	guard func() error
	// sigName, sigName2: the primary and secondary schemes W's keys and
	// signers were loaded for (SetWallet). The wallet never reloads them, so
	// once the scheme in force differs W would sign with a superseded one.
	sigName, sigName2 string
}

// ErrSchemeReplaced: the signature scheme in force is not the one the wallet
// was loaded with; only a restart loads the new key and signer.
var ErrSchemeReplaced = errors.New("signature scheme replaced since the bot started: restart the bot (and register the new key)")

// SetWallet sets the wallet and the schemes (common.SigName, SigName2 at the
// time) it was loaded with.
func (c *RPCClient) SetWallet(w *wallet.Wallet, sigName, sigName2 string) {
	c.W, c.sigName, c.sigName2 = w, sigName, sigName2
}

var _ Client = (*RPCClient)(nil)

func NewRPCClient(w *wallet.Wallet) *RPCClient {
	return &RPCClient{W: w, call: clientrpc.Call}
}

// request sends line and returns the node's answer only while the node is
// confirmed to serve this process's network (stage 2A), for reads as much as
// for signed requests: a delivery's state decided from another network's
// answers (an unknown hash, a far height) would be wrong. The guard runs
// before the call and again after it - a reconnection during the call may
// have reached a node of another network, and then the answer is discarded.
func (c *RPCClient) request(line []byte) ([]byte, error) {
	call := c.call
	if call == nil {
		call = clientrpc.Call
	}
	guard := c.guard
	if guard == nil {
		guard = clientrpc.EnsureChainTag
	}
	if err := guard(); err != nil {
		return nil, err
	}
	reply := call(clientrpc.SignRequest(c.W, line))
	if err := guard(); err != nil {
		return nil, err
	}
	return reply, nil
}

func (c *RPCClient) Height() (int64, error) {
	h, _, err := c.Tip()
	return h, err
}

// Tip asks TIPS, which reads no block and no supply totals. An older node
// answers something else and Tip fails: beside it the bot stamps, halts and
// settles nothing (node and bot ship together).
func (c *RPCClient) Tip() (int64, uint64, error) {
	reply, err := c.request([]byte("TIPS"))
	if err != nil {
		return 0, 0, fmt.Errorf("TIPS: %w", err)
	}
	return common.ParseTipReply(reply)
}

func (c *RPCClient) Balance(a common.Address) (int64, error) {
	reply, err := c.request(common.AccountDetailsRequest(a.GetBytes()))
	if err != nil {
		return 0, fmt.Errorf("DETS account: %w", err)
	}
	if len(reply) < 2 || string(reply[:2]) != "AC" {
		return 0, fmt.Errorf("DETS account: unexpected reply %.40q", reply)
	}
	var acc account.Account
	if err := acc.ReadReply(reply[2:]); err != nil {
		return 0, fmt.Errorf("DETS account: %w", err)
	}
	return acc.Balance, nil
}

// sentHistoryListed is how many of an account's last sent hashes the node's
// DETS reply lists (rpc/server handleDETS).
const sentHistoryListed = 50

// SentHistory implements Client (RPC DETS: the account with its SentCount and
// its last 50 sent-transaction hashes).
func (c *RPCClient) SentHistory(a common.Address) (int64, [][32]byte, error) {
	reply, err := c.request(common.AccountDetailsRequest(a.GetBytes()))
	if err != nil {
		return 0, nil, fmt.Errorf("DETS account: %w", err)
	}
	if len(reply) < 2 || string(reply[:2]) != "AC" {
		return 0, nil, fmt.Errorf("DETS account: unexpected reply %.40q", reply)
	}
	var acc account.Account
	if err := acc.ReadReply(reply[2:]); err != nil {
		return 0, nil, fmt.Errorf("DETS account: %w", err)
	}
	// The node lists the last 50 entries ending at SentCount. Fewer means a
	// hole in its history index (it skips unreadable entries), which would
	// misalign list entry i with history entry SentCount-len+i: the guard
	// would check the wrong transactions. Never trusted.
	want := acc.SentCount
	if want > sentHistoryListed {
		want = sentHistoryListed
	}
	if int64(len(acc.TransactionsSender)) != want {
		return 0, nil, fmt.Errorf("DETS account: %d sent hashes for SentCount %d, want %d (history index incomplete on the node)", len(acc.TransactionsSender), acc.SentCount, want)
	}
	recent := make([][32]byte, len(acc.TransactionsSender))
	for i, h := range acc.TransactionsSender {
		copy(recent[i][:], h.GetBytes())
	}
	return acc.SentCount, recent, nil
}

// Account returns a's bare account encoding, as BuildDelivery takes it.
func (c *RPCClient) Account(a common.Address) ([]byte, error) {
	reply, err := c.request(common.AccountDetailsRequest(a.GetBytes()))
	if err != nil {
		return nil, fmt.Errorf("DETS account: %w", err)
	}
	if len(reply) < 2 || string(reply[:2]) != "AC" {
		return nil, fmt.Errorf("DETS account: unexpected reply %.40q", reply)
	}
	return reply[2:], nil
}

func (c *RPCClient) Location(hash [32]byte) (Location, error) {
	reply, err := c.request(append([]byte("DETS"), hash[:]...))
	if err != nil {
		return LocUnknown, fmt.Errorf("DETS: %w", err)
	}
	return ParseDETSLocation(reply)
}

func (c *RPCClient) VoidHeight(hash [32]byte) (int64, bool, error) {
	reply, err := c.request(append([]byte("VOID"), hash[:]...))
	if err != nil {
		return 0, false, fmt.Errorf("VOID: %w", err)
	}
	return ParseVOID(reply)
}

// Broadcast submits signed transaction bytes (from BuildDelivery) unchanged.
func (c *RPCClient) Broadcast(txBytes []byte) error {
	var tx transactionsDefinition.Transaction
	tx, rest, err := tx.GetFromBytes(txBytes)
	if err != nil {
		return fmt.Errorf("transaction bytes: %w", err)
	}
	if len(rest) != 0 || !tx.HashMatchesBody() {
		return errors.New("transaction bytes are not one well-formed transaction")
	}
	msg, err := transactionServices.GenerateTransactionMsg([]transactionsDefinition.Transaction{tx}, []byte("tx"), [2]byte{'T', 'T'})
	if err != nil {
		return err
	}
	reply, err := c.request(append([]byte("TRAN"), msg.GetBytes()...))
	if err != nil {
		return fmt.Errorf("TRAN not sent: %w", err)
	}
	return clientrpc.TransactionAccepted(reply)
}

// CanSign implements Client for the wallet's main address (the hot account).
func (c *RPCClient) CanSign() (bool, error) {
	if c.W == nil {
		return false, errors.New("no wallet")
	}
	if c.sigName == "" || c.sigName2 == "" {
		return false, errors.New("the wallet's signature schemes are not recorded (SetWallet)")
	}
	loaded, now := c.sigName, common.SigName()
	if common.IsPaused() {
		loaded, now = c.sigName2, common.SigName2()
	}
	if loaded != now {
		return false, fmt.Errorf("%w (wallet loaded for %s, in force now %s)", ErrSchemeReplaced, loaded, now)
	}
	keys, err := registeredKeys(c.W.MainAddress)
	if err != nil {
		return false, fmt.Errorf("PUBA: %w", err)
	}
	return CanSignWith(keys, c.W, common.IsPaused()), nil
}

// RefreshEncryption reads the node's schemes (RPC ENCR, as the website's
// SetCurrentEncryptions) and applies them only once the whole reply parsed.
func (c *RPCClient) RefreshEncryption() error {
	reply, err := c.request([]byte("ENCR"))
	if err != nil {
		return fmt.Errorf("ENCR: %w", err)
	}
	if bytes.Equal(reply, []byte("Timeout")) {
		return errors.New("ENCR: timeout")
	}
	enc1b, left, err := common.BytesWithLenToBytes(reply)
	if err != nil {
		return fmt.Errorf("ENCR: %w", err)
	}
	enc2b, left, err := common.BytesWithLenToBytes(left)
	if err != nil {
		return fmt.Errorf("ENCR: %w", err)
	}
	enc1, err := blocks.FromBytesToEncryptionConfig(enc1b, true)
	if err != nil {
		return fmt.Errorf("ENCR primary: %w", err)
	}
	enc2, err := blocks.FromBytesToEncryptionConfig(enc2b, false)
	if err != nil {
		return fmt.Errorf("ENCR secondary: %w", err)
	}
	// Stage 3E section 6: the node's schemes against their known answers
	// before the bot verifies or signs with them.
	oqs.RequireKnownAnswers(enc1.SigName, enc2.SigName)
	common.SetEncryption(enc1.SigName, enc1.PubKeyLength, enc1.PrivateKeyLength, enc1.SignatureLength, enc1.IsPaused, true)
	common.SetEncryption(enc2.SigName, enc2.PubKeyLength, enc2.PrivateKeyLength, enc2.SignatureLength, enc2.IsPaused, false)
	if err := common.ApplyChainParams(left); err != nil {
		return fmt.Errorf("ENCR: %w", err)
	}
	return nil
}

// PendingFrom returns the transactions a sent that the node lists as pending
// (RPC PEND; the node also lists what a receives, which is dropped here). The
// node caps each pool at 50 entries, so this is best-effort: a delivery's
// state comes from Location, never from this list.
func (c *RPCClient) PendingFrom(a common.Address) ([]PendingTx, error) {
	reply, err := c.request(append([]byte("PEND"), a.GetBytes()...))
	if err != nil {
		return nil, fmt.Errorf("PEND: %w", err)
	}
	var raw []struct {
		Hash      string      `json:"hash"`
		Sender    string      `json:"sender"`
		Recipient string      `json:"recipient"`
		Amount    json.Number `json:"amount"`
		Pool      string      `json:"pool"`
		MaturesAt int64       `json:"maturesAt"`
	}
	dec := json.NewDecoder(bytes.NewReader(reply))
	dec.UseNumber()
	if err := dec.Decode(&raw); err != nil {
		return nil, fmt.Errorf("PEND: %w (reply %.40q)", err, reply)
	}
	out := make([]PendingTx, 0, len(raw))
	for _, r := range raw {
		var p PendingTx
		hb, err := hex.DecodeString(r.Hash)
		if err != nil || len(hb) != common.HashLength {
			return nil, fmt.Errorf("PEND: bad hash %q", r.Hash)
		}
		copy(p.Hash[:], hb)
		sb, err := hex.DecodeString(r.Sender)
		if err != nil {
			return nil, fmt.Errorf("PEND: bad sender %q", r.Sender)
		}
		if err := p.Sender.Init(sb); err != nil {
			return nil, fmt.Errorf("PEND: bad sender %q: %w", r.Sender, err)
		}
		rb, err := hex.DecodeString(r.Recipient)
		if err != nil {
			return nil, fmt.Errorf("PEND: bad recipient %q", r.Recipient)
		}
		if err := p.Recipient.Init(rb); err != nil {
			return nil, fmt.Errorf("PEND: bad recipient %q: %w", r.Recipient, err)
		}
		if p.Amount, err = qwdToBaseUnits(r.Amount); err != nil {
			return nil, fmt.Errorf("PEND: amount %q: %w", r.Amount, err)
		}
		p.Pool, p.MaturesAt = r.Pool, r.MaturesAt
		if p.Sender.ByteValue != a.ByteValue {
			continue
		}
		out = append(out, p)
	}
	return out, nil
}

// qwdToBaseUnits converts PEND's amount (float64 QWD, Amount/1e8 on the node)
// to base units. The JSON number is read as an exact decimal and rounded to
// the nearest base unit, so every amount below 2^53 base units comes back
// exactly; the delivery hash, not the amount, is what identifies a delivery.
func qwdToBaseUnits(n json.Number) (int64, error) {
	r, ok := new(big.Rat).SetString(string(n))
	if !ok {
		return 0, errors.New("not a number")
	}
	r.Mul(r, big.NewRat(100_000_000, 1))
	// Round half away from zero.
	num, den := r.Num(), r.Denom()
	q, m := new(big.Int).QuoRem(num, den, new(big.Int))
	if new(big.Int).Mul(new(big.Int).Abs(m), big.NewInt(2)).Cmp(den) >= 0 {
		if num.Sign() < 0 {
			q.Sub(q, big.NewInt(1))
		} else {
			q.Add(q, big.NewInt(1))
		}
	}
	if !q.IsInt64() {
		return 0, errors.New("out of range")
	}
	return q.Int64(), nil
}

// IsToken asks the node whether a is a registered DEX token (LTKN ‖ a,
// R4-STATE-02). An empty reply is "not registered"; a JSON object is
// "registered" when it holds a (an older node answers the whole list);
// anything else is an error, never "not a token".
func (c *RPCClient) IsToken(a common.Address) (bool, error) {
	reply, err := c.request(append([]byte("LTKN"), a.GetBytes()...))
	if err != nil {
		return false, fmt.Errorf("LTKN: %w", err)
	}
	if len(reply) == 0 {
		return false, nil
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(reply, &raw); err != nil {
		return false, fmt.Errorf("LTKN: %w (reply %.40q)", err, reply)
	}
	_, found := raw[hex.EncodeToString(a.GetBytes())]
	return found, nil
}
