package transactionsDefinition

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/params"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/wallet"
)

var cancelTransactionPrefix = []byte("QWID_CANCEL_V1")

// CancellationOptData returns the consensus payload for cancelling a delayed
// escrow transaction. The payload is covered by the transaction hash/signature.
func CancellationOptData(target common.Hash) []byte {
	payload := make([]byte, 0, len(cancelTransactionPrefix)+common.HashLength)
	payload = append(payload, cancelTransactionPrefix...)
	payload = append(payload, target.GetBytes()...)
	return payload
}

// CancellationTarget identifies a protocol cancellation transaction.
func (tx Transaction) CancellationTarget() (common.Hash, bool) {
	data := tx.TxData.OptData
	if len(data) != len(cancelTransactionPrefix)+common.HashLength ||
		!bytes.Equal(data[:len(cancelTransactionPrefix)], cancelTransactionPrefix) {
		return common.Hash{}, false
	}
	return common.GetHashFromBytes(data[len(cancelTransactionPrefix):]), true
}

// WalletShape is what wallet.SendRefusal judges of tx beyond its keys: its
// lock fields and the account policy it carries.
func (tx Transaction) WalletShape() wallet.TxShape {
	d := tx.TxData
	return wallet.TxShape{
		DeploymentError:    InitCodeSizeRefusal(tx),
		LockedAmount:       d.LockedAmount,
		ReleasePerBlock:    d.ReleasePerBlock,
		EscrowDelay:        d.EscrowTransactionsDelay,
		MultiSignNumber:    d.MultiSignNumber,
		MultiSignAddresses: d.MultiSignAddresses,
	}
}

// HasPolicyFields reports whether tx carries escrow or multisig settings.
func (tx Transaction) HasPolicyFields() bool {
	d := tx.TxData
	return d.EscrowTransactionsDelay != 0 || d.MultiSignNumber != 0 || len(d.MultiSignAddresses) != 0
}

// IsPolicyCancel reports whether tx cancels its sender's pending account
// policy (stage 2C, spec section 4): sent to the sender itself, amount 0, no
// key, no lock or policy fields, not an approval, OptData exactly
// common.PolicyCancelMarker. It is an ordinary transaction otherwise - the
// spare rule applies, it runs no EVM, and from an account with a policy in
// force it is a self transfer of nothing, held like any other, clearing
// nothing (an account with a policy in force has none pending).
func IsPolicyCancel(tx Transaction) bool {
	d := tx.TxData
	return bytes.Equal(d.Recipient.GetBytes(), tx.TxParam.Sender.GetBytes()) && d.Amount == 0 &&
		len(d.Pubkey.GetBytes()) == 0 && d.LockedAmount == 0 && d.ReleasePerBlock == 0 &&
		!tx.HasPolicyFields() && !tx.IsApproval() && bytes.Equal(d.OptData, common.PolicyCancelMarker)
}

type Transaction struct {
	TxData          TxData           `json:"tx_data"`
	TxParam         TxParam          `json:"tx_param"`
	Hash            common.Hash      `json:"hash"`
	Signature       common.Signature `json:"signature"`
	Height          int64            `json:"height"`
	GasPrice        int64            `json:"gas_price"`
	GasUsage        int64            `json:"gas_usage"`
	OutputLogs      []byte           `json:"outputLogs,omitempty"`
	ContractAddress common.Address   `json:"contractAddress,omitempty"`
}

func (mt *Transaction) GetData() TxData {
	return mt.TxData
}

func (mt *Transaction) GetParam() TxParam {
	return mt.TxParam
}

// IsContractDeployment reports whether tx creates a contract: no recipient,
// and code (the initcode) in OptData. The one predicate of the deployment
// floor, Verify's initcode limit and EvaluateSC's routing to VM.Create.
func IsContractDeployment(tx Transaction) bool {
	return tx.TxData.Recipient == common.EmptyAddress() && len(tx.TxData.OptData) > 0
}

// InitCodeSizeRefusal refuses a deployment whose initcode is longer than
// params.MaxInitCodeSize (EIP-3860, stage 3E EVM-09, a validity rule from
// genesis): wrong in the transaction's own bytes, so Verify refuses it - pool
// admission, the block check and the producer alike - and gossip and sync
// bodies charge their source for it (an intrinsic failure).
func InitCodeSizeRefusal(tx Transaction) error {
	if IsContractDeployment(tx) && len(tx.TxData.OptData) > params.MaxInitCodeSize {
		return fmt.Errorf("deployment initcode of %d bytes exceeds the limit of %d bytes",
			len(tx.TxData.OptData), params.MaxInitCodeSize)
	}
	return nil
}

// initCodeWordGas is EIP-3860's word gas of a deployment's initcode,
// params.InitCodeWordGas per 32-byte word; 0 for anything else.
func (mt *Transaction) initCodeWordGas() int64 {
	if !IsContractDeployment(*mt) {
		return 0
	}
	return int64(params.InitCodeWordGas) * ((int64(len(mt.TxData.OptData)) + 31) / 32)
}

// MinGasUsage is the least gas a transaction may declare: size-based, plus
// the token call a DEX operation executes (S6-03), plus a deployment's
// initcode word gas (EIP-3860, stage 3E: in the floor only, not taken from
// the constructor's budget), plus the gas of the implicit views block
// execution makes for it (ImplicitViewReserve, stage 2D EVM-02).
func (mt *Transaction) MinGasUsage() int64 {
	gas := int64(len(mt.TxData.OptData)) * 100
	gas += int64(len(mt.TxData.Pubkey.WireBytes())) * 100
	gas += 30000
	if isDexOperation(mt.TxData.Recipient) {
		gas += common.DexTokenCallGas
	}
	gas += mt.initCodeWordGas()
	return gas + mt.ImplicitViewReserve()
}

// GasUsageEstimate is what wallets declare. A contract call or deployment
// gets EVMGasEstimateHeadroom times its minimum without the view reserve,
// plus the reserve (the headroom multiplies the EVM part only), capped at
// MaxGasUsage: the EVM runs on exactly the declared gas less the reserve, so
// the sender pays for the headroom.
func (mt *Transaction) GasUsageEstimate() int64 {
	gas := mt.MinGasUsage()
	if mt.runsEVM() {
		reserve := mt.ImplicitViewReserve()
		evmPart := gas - reserve
		if evmPart > (common.MaxGasUsage-reserve)/common.EVMGasEstimateHeadroom {
			return common.MaxGasUsage
		}
		gas = reserve + evmPart*common.EVMGasEstimateHeadroom
	}
	return gas
}

// ErrLockCarriesData: LockDataRefusal's refusal.
var ErrLockCarriesData = errors.New("a lock paid into another address's stake carries no OptData")

// LockDataRefusal refuses a lock paid into ANOTHER address's stake that
// carries OptData (audit 2026-12-19 round 4, E1; a validity rule since
// protocol 3G-3, in Verify). Such a lock has an ordinary recipient, so block
// execution ran it as a contract call first - the EVM stage reads only the
// recipient and OptData - and moved its amount to the recipient; the native
// stage then staked the amount and debited the sender again. The block check
// counts the amount once and runs no EVM: with a balance under twice the
// amount the block failed on application on every node, and with more the
// sender paid twice. An own lock keeps its OptData: there it is the operator
// flag, and the EVM transfer is to the sender itself.
func LockDataRefusal(tx *Transaction) error {
	if tx.GetLockedAmount() <= 0 || len(tx.TxData.OptData) == 0 {
		return nil
	}
	sender, recipient := tx.GetSenderAddress(), tx.TxData.Recipient
	if recipient.ByteValue == sender.ByteValue {
		return nil
	}
	return fmt.Errorf("%w (lock %x of %s into the stake of %s)", ErrLockCarriesData,
		tx.Hash.GetBytes()[:8], sender.GetHex(), recipient.GetHex())
}

// runsEVM mirrors the transaction-side part of blocks.isContractCallTx:
// OptData for a non-delegated recipient that is not a recovery address
// (binds, reveals and commitments carry recovery data, not EVM input, and
// used to declare 10x their floor for nothing - KEYS-12).
func (mt *Transaction) runsEVM() bool {
	if len(mt.TxData.OptData) == 0 || common.IsRecoveryAddress(mt.TxData.Recipient) || IsPolicyCancel(*mt) {
		return false
	}
	_, err := account.IntDelegatedAccountFromAddress(mt.TxData.Recipient)
	return err != nil
}

func (mt *Transaction) GetGasUsage() int64 {
	return 2100
}

// CalcFee returns GasPrice*GasUsage with overflow and sign checking (AC-C2).
// The prior `GasPrice * GasUsage` could overflow int64 and wrap to a negative
// value, bypassing fee checks. Callers must treat a non-nil error as an invalid
// transaction.
func (mt *Transaction) CalcFee() (int64, error) {
	if mt.GasPrice < 0 || mt.GasUsage < 0 {
		return 0, fmt.Errorf("negative gas price (%d) or usage (%d)", mt.GasPrice, mt.GasUsage)
	}
	fee := mt.GasPrice * mt.GasUsage
	// Detect overflow: if either operand is non-zero, dividing back must recover it.
	if mt.GasPrice != 0 && fee/mt.GasPrice != mt.GasUsage {
		return 0, fmt.Errorf("fee overflow: GasPrice=%d GasUsage=%d", mt.GasPrice, mt.GasUsage)
	}
	return fee, nil
}

func (mt *Transaction) GetSignature() common.Signature {
	return mt.Signature
}

func (mt *Transaction) GetHeight() int64 {
	return mt.Height
}

func (mt *Transaction) GetHash() common.Hash {
	return mt.Hash
}

// MaxExecutionOutputBytes bounds the execution output a node keeps with a
// transaction (OutputLogs: the outcome header, the trace and the EVM log
// events). The output is outside the transaction hash and the state root and
// every node writes it into its archive for good; unbounded, a loop of empty
// LOG0 events stored about 0.8 byte per gas - some 120 MB per full block -
// on every node (review 2026-12-18). Node-local: no consensus rule reads it.
const MaxExecutionOutputBytes = 64 << 10

// maxOutcomeHeaderBytes bounds the header line (a failure's reason).
const maxOutcomeHeaderBytes = 1024

// RecordExecution stores the local execution result with the unsigned trace,
// at most MaxExecutionOutputBytes; a longer output is cut and the cut marked.
func (tx *Transaction) RecordExecution(trace string, failure error) {
	header := "QWID execution: completed"
	if failure != nil {
		reason := strings.ReplaceAll(failure.Error(), "\n", " ")
		if len(reason) > maxOutcomeHeaderBytes {
			reason = reason[:maxOutcomeHeaderBytes]
		}
		header = "QWID execution: failed: " + reason
	}
	out := header + "\n" + trace
	if len(out) > MaxExecutionOutputBytes {
		// The EVM log events follow the opcode trace (blocks/evaluate.go) and
		// an ordinary contract call's trace passes the bound: cut the trace
		// first and keep the events whole while they fit (review 2026-12-19).
		head, events := out, ""
		if i := strings.LastIndex(out, evmLogsMarker); i >= 0 {
			head, events = out[:i], out[i:]
		}
		note := fmt.Sprintf("\n... the rest of %d bytes of execution output not kept", len(out))
		if room := MaxExecutionOutputBytes - len(note) - len(events); room >= len(header)+1 {
			out = head[:min(len(head), room)] + note + events
		} else {
			out = out[:MaxExecutionOutputBytes-len(note)] + note
		}
	}
	tx.OutputLogs = []byte(out)
}

// evmLogsMarker opens the EVM log events in an execution output
// (blocks.formatEVMLogs writes it).
const evmLogsMarker = "\nEVM Logs:\n"

// ExecutionResult leaves older bodies without a recorded outcome undecided.
func (tx *Transaction) ExecutionResult() (status, reason string) {
	header, _, _ := bytes.Cut(tx.OutputLogs, []byte("\n"))
	if bytes.Equal(header, []byte("QWID execution: completed")) {
		return "completed", ""
	}
	if reason, ok := bytes.CutPrefix(header, []byte("QWID execution: failed: ")); ok {
		return "failed", string(reason)
	}
	return "", ""
}

func (tx *Transaction) GetString() string {
	t := "Common parameters:\n" + tx.TxParam.GetString() + "\n"
	t += "Data:\n" + tx.TxData.GetString() + "\n"
	t += "Block Height: " + strconv.FormatInt(tx.Height, 10) + "\n"
	t += "Gas Price: " + strconv.FormatInt(tx.GasPrice, 10) + "\n"
	t += "Gas Usage: " + strconv.FormatInt(tx.GasUsage, 10) + "\n"
	t += "Hash: " + tx.Hash.GetHex() + "\n"
	t += "Signature: " + tx.Signature.GetHex() + "\n"
	t += "Contract Address: " + tx.ContractAddress.GetHex() + "\n"
	t += "Contract Logs:\n" + string(tx.OutputLogs) + "\n"
	return t
}

func (tx *Transaction) GetSenderAddress() common.Address {
	return tx.TxParam.Sender
}

// txFixedFieldsBytes is what Transaction.GetFromBytes reads by fixed offset once
// TxParam and TxData are consumed: height, gas price, gas usage (8 each) and the
// transaction hash (32).
const txFixedFieldsBytes = 24 + common.HashLength

// minTransactionBytes is the structural lower bound on a serialised transaction,
// independent of ANY signature scheme: TxParam (43) + TxData (33) + the fixed
// fields above (56) + the signature length header (4) + the contract address
// (20) + the output-log length header (4).
//
// The bound deliberately excludes the signature body. It used to be derived from
// common.SignatureLength(true)/SignatureLength2(true) — the schemes THIS node
// currently runs — which made decoding depend on local state that a syncing node
// has wrong by definition: a node behind the chain still holds the schemes from
// its own height, so every transaction signed under a newer (and possibly much
// shorter) scheme was rejected here before it was ever parsed. That is fatal
// during sync, because this same decoder handles the "bx" answers carrying the
// very transactions the node is missing, and because a rejected transaction
// never enters the pool the peer re-gossips it forever.
//
// Whether the signature is well-formed is the signature check's business
// (Transaction.Verify), which resolves the scheme from the block being verified
// rather than from local configuration.
const minTransactionBytes = 43 + 33 + txFixedFieldsBytes + 4 + common.AddressLength + 4

func (tx *Transaction) GetFromBytes(b []byte) (Transaction, []byte, error) {

	if len(b) < minTransactionBytes {
		return Transaction{}, nil, fmt.Errorf("Not enough bytes for transaction unmarshal len bytes %v < %v", len(b), minTransactionBytes)
	}
	tp := TxParam{}
	tp, b, err := tp.GetFromBytes(b)
	if err != nil {
		return Transaction{}, nil, err
	}
	td := TxData{}
	adata, b, err := td.GetFromBytes(b)
	if err != nil {
		return Transaction{}, nil, err
	}
	// TxParam/TxData are variable-length, so the top-level bound above says
	// nothing about what is left for the fixed fields read by offset below.
	if len(b) < txFixedFieldsBytes {
		return Transaction{}, nil, fmt.Errorf("not enough bytes for transaction fixed fields %v < %v", len(b), txFixedFieldsBytes)
	}
	at := Transaction{
		TxData:    adata,
		TxParam:   tp,
		Hash:      common.Hash{},
		Signature: common.Signature{},
		Height:    common.GetInt64FromByte(b[:8]),
		GasPrice:  common.GetInt64FromByte(b[8:16]),
		GasUsage:  common.GetInt64FromByte(b[16:24]),
	}
	at.Hash = common.GetHashFromBytes(b[24:txFixedFieldsBytes])
	vb, leftb, err := common.BytesWithLenToBytes(b[txFixedFieldsBytes:])
	if err != nil {
		return Transaction{}, nil, err
	}
	signature, err := common.GetSignatureFromBytes(vb, tp.Sender)
	if err != nil {
		return Transaction{}, nil, err
	}
	at.Signature = signature
	if len(leftb) < common.AddressLength {
		return Transaction{}, nil, fmt.Errorf("not enough bytes for contract address %v < %v", len(leftb), common.AddressLength)
	}
	err = at.ContractAddress.Init(leftb[:common.AddressLength])
	if err != nil {
		return Transaction{}, nil, err
	}
	toBytes, leftb2, err := common.BytesWithLenToBytes(leftb[common.AddressLength:])
	if err != nil {
		return Transaction{}, nil, err
	}
	at.OutputLogs = toBytes[:]
	return at, leftb2, nil
}

func (mt *Transaction) GetGasPrice() int64 {
	return mt.GasPrice
}

func (tx *Transaction) GetBytesWithoutSignature(withHash bool) []byte {

	b := tx.TxParam.GetBytes()
	bd, err := tx.TxData.GetBytes()
	if err != nil {
		return nil
	}
	b = append(b, bd...)
	b = append(b, common.GetByteInt64(tx.Height)...)
	b = append(b, common.GetByteInt64(tx.GasPrice)...)
	b = append(b, common.GetByteInt64(tx.GasUsage)...)
	if withHash {
		b = append(b, tx.GetHash().GetBytes()...)
	}
	return b
}

// HashMatchesBody reports whether tx.Hash is the hash of tx's own signed body.
// The decoder takes Hash from the wire, so every trust boundary that stores or
// executes a transaction by its hash must check this (S2-02/S3-01): otherwise
// any body can be filed under the hash of a transaction a block commits to.
func (mt *Transaction) HashMatchesBody() bool {
	recomputed, err := common.CalcHashFromBytes(mt.hashPreimage())
	if err != nil {
		return false
	}
	return bytes.Equal(recomputed.GetBytes(), mt.Hash.GetBytes())
}

// hashPreimage is what the transaction hash - and so the signature - covers.
//
// ContractAddress is included only for DEX operations (recipient a delegated
// account above 512), where it is an INPUT: the token whose pool the order
// trades. Left out of the hash, any relay could swap the token of a signed
// order (S3-02). For contract calls and deployments it is an OUTPUT that block
// execution writes after the fact, so including it there would change the
// hash of a stored transaction.
func (mt *Transaction) hashPreimage() []byte {
	b := mt.GetBytesWithoutSignature(false)
	if mt.contractAddressSigned() {
		b = append(b, mt.ContractAddress.GetBytes()...)
	}
	return b
}

// contractAddressSigned reports whether ContractAddress is part of the hash
// preimage (a DEX order's token) rather than an execution output.
func (mt *Transaction) contractAddressSigned() bool {
	return isDexOperation(mt.TxData.Recipient)
}

// ClearUnsignedFields empties what the transaction hash does not cover:
// OutputLogs always, ContractAddress unless it is signed (contractAddressSigned).
// Block execution writes both; a transaction arriving from outside carries
// them only as unsigned, unbounded padding (audit 2026-12-05 NETWORK-02), so
// every receive path clears them before verification, storage or relay. The
// hash is unchanged.
func (mt *Transaction) ClearUnsignedFields() {
	mt.OutputLogs = nil
	if !mt.contractAddressSigned() {
		mt.ContractAddress = common.Address{}
	}
}

func isDexOperation(recipient common.Address) bool {
	n, err := account.IntDelegatedAccountFromAddress(recipient)
	return err == nil && n > 512
}

func (mt *Transaction) CalcHashAndSet() error {
	b := mt.hashPreimage()
	hash, err := common.CalcHashFromBytes(b)
	if err != nil {
		return err
	}
	mt.Hash = hash
	return nil
}

func (mt *Transaction) GetBytes() []byte {
	if mt != nil {
		b := mt.GetBytesWithoutSignature(true)
		sb := common.BytesToLenAndBytes(mt.GetSignature().GetBytes())
		b = append(b, sb...)
		b = append(b, mt.ContractAddress.GetBytes()...)
		olb := common.BytesToLenAndBytes(mt.OutputLogs)
		b = append(b, olb...)

		return b
	}
	return nil
}

func (mt *Transaction) StoreToDBPoolTx(prefix []byte) error {
	prefix = append(prefix, mt.GetHash().GetBytes()...)
	bt := mt.GetBytes()
	if len(bt) == 0 {
		return fmt.Errorf("transaction has no body. storing fails: StoreToDBPoolTx")
	}
	err := database.MainDB.Put(prefix, bt)
	if err != nil {
		return err
	}
	return nil
}

func (mt *Transaction) RemoveFromDBPoolTx(prefix []byte) error {
	prefix = append(prefix, mt.GetHash().GetBytes()...)
	err := database.MainDB.Delete(prefix)
	if err != nil {
		return err
	}
	return nil
}

func RemoveTransactionFromDBbyHash(prefix []byte, hash []byte) error {
	prefix = append(prefix, hash...)
	err := database.MainDB.Delete(prefix)
	if err != nil {
		return err
	}
	return nil
}

func LoadFromDBPoolTx(prefix []byte, hashTransaction []byte) (Transaction, error) {
	prefix2 := append(prefix, hashTransaction...)
	bt, err := database.MainDB.Get(prefix2)
	if err != nil {
		return Transaction{}, err
	}
	if len(bt) == 0 {
		err = database.MainDB.Delete(prefix2)
		if err != nil {
			return Transaction{}, err
		}
		return Transaction{}, fmt.Errorf("in database transaction has no bytes stored: %v", hashTransaction)
		//logger.GetLogger().Println("in database transaction has no bytes stored")
	}
	mt := &Transaction{}
	at, restb, err := mt.GetFromBytes(bt)
	if err != nil {
		return Transaction{}, err
	}
	if len(restb) > 0 {
		logger.GetLogger().Println("len(restb)", len(restb))
	}
	// Block application executes whatever body sits under a hash, so the body
	// must be the one that hash commits to (S3-01). A mismatching pool entry is
	// removed, so an honest copy can be fetched in its place.
	if !bytes.Equal(at.Hash.GetBytes(), hashTransaction) || !at.HashMatchesBody() {
		if bytes.Equal(prefix, common.TransactionPoolHashesDBPrefix[:]) {
			_ = database.MainDB.Delete(prefix2)
		}
		return Transaction{}, fmt.Errorf("stored transaction body does not match its hash %x", hashTransaction)
	}
	return at, nil
}

func CheckFromDBPoolTx(prefix []byte, hashTransaction []byte) bool {
	prefix = append(prefix, hashTransaction...)
	isKey, err := database.MainDB.IsKey(prefix)
	if err != nil {
		return false
	}
	return isKey
}

// AmountOutOfRange reports whether an amount lies beyond the total supply in
// either direction (audit 2026-12-05 COORD-06). It reads MaxTotalSupply at
// call time: genesis sets it.
func AmountOutOfRange(amount int64) bool {
	return amount > common.MaxTotalSupply || amount < -common.MaxTotalSupply
}

// Verify - checking if hash is correct and signature
// txKind says in which role a transaction is verified. The gas exemption used
// to follow from fields the sender chooses - Height==0 meant "genesis", a
// zero transfer to a delegated account meant "nonce" - so anyone could sign
// free, foreign-chain transactions (S4-01, S4-04). The role now comes from
// the caller, which knows the context.
type txKind int

const (
	txKindRegular txKind = iota // pool, gossip, blocks: full fee and gas rules
	txKindNonce                 // a validator nonce message / oracle proof
	txKindGenesis               // a transaction of the genesis block
)

// Verify checks an ordinary transaction (pool admission, gossip, blocks).
func (tx *Transaction) Verify(sigName, sigName2 string, isPausedTmp, isPaused2Tmp bool) bool {
	return tx.verify(txKindRegular, sigName, sigName2, isPausedTmp, isPaused2Tmp, pubkeys.NoHeightLimit)
}

// VerifyAsOf is Verify against the key registry as it was after block asOf
// (S3-06). Block application passes the parent's height together with the
// parent's scheme config, so the verdict is the same on every node and in
// every mode - live, syncing, or re-applying after a rewind.
func (tx *Transaction) VerifyAsOf(sigName, sigName2 string, isPausedTmp, isPaused2Tmp bool, asOf int64) bool {
	return tx.verify(txKindRegular, sigName, sigName2, isPausedTmp, isPaused2Tmp, asOf)
}

// VerifyNonce checks a validator nonce message (also embedded in blocks as an
// oracle proof): a zero-amount transaction to a delegated account 1..255,
// exempt from gas.
func (tx *Transaction) VerifyNonce(sigName, sigName2 string, isPausedTmp, isPaused2Tmp bool) bool {
	return tx.verify(txKindNonce, sigName, sigName2, isPausedTmp, isPaused2Tmp, pubkeys.NoHeightLimit)
}

// VerifyNonceAsOf is VerifyNonce against the key registry as it was after
// block asOf (audit 2026-12-04 H1). A nonce embedded in a block - an oracle
// proof or an attestation - is verified with asOf = the block's parent, so a
// key the parent superseded or voided no longer verifies it, in every mode:
// batched sync applies a block only after its parent's registrations and
// scheme breaks are in the registry, like a live node.
func (tx *Transaction) VerifyNonceAsOf(sigName, sigName2 string, isPausedTmp, isPaused2Tmp bool, asOf int64) bool {
	return tx.verify(txKindNonce, sigName, sigName2, isPausedTmp, isPaused2Tmp, asOf)
}

// VerifyGenesis checks a transaction of the genesis block, exempt from gas.
func (tx *Transaction) VerifyGenesis(sigName, sigName2 string, isPausedTmp, isPaused2Tmp bool) bool {
	return tx.verify(txKindGenesis, sigName, sigName2, isPausedTmp, isPaused2Tmp, pubkeys.NoHeightLimit)
}

func (tx *Transaction) verify(kind txKind, sigName, sigName2 string, isPausedTmp, isPaused2Tmp bool, asOf int64) bool {
	// An enclosed key's slot and id are the ones the schemes of the parent
	// (sigName/sigName2) give it, never the slot PubKey.Init picked by this
	// process's configuration (GOV-04): everything below - the opening, the
	// vouched and committed-spare shapes, the reveals - reads the key from
	// this copy. A key of neither slot's scheme is refused here (QWID-2026-16:
	// PubKeyToAddress hashes any input, so junk of any length would otherwise
	// derive a valid-looking id and bloat the pubkey trie and decode cache).
	if len(tx.TxData.Pubkey.GetBytes()) > 0 {
		pk, err := common.NamedKeyInSlots(tx.TxData.Pubkey.Scheme, tx.TxData.Pubkey.GetBytes(), sigName, sigName2)
		pk.MainAddress = tx.TxData.Pubkey.MainAddress
		if err != nil {
			sender := tx.GetSenderAddress()
			logger.Limited().Printf("Verify: sender %s enclosed a key: %v", sender.GetHex(), err)
			return false
		}
		cp := *tx
		cp.TxData.Pubkey = pk
		tx = &cp
	}
	recipientAddress := tx.TxData.Recipient
	n, err := account.IntDelegatedAccountFromAddress(recipientAddress)
	switch kind {
	case txKindNonce:
		if err != nil || n <= 0 || n >= 256 || tx.GetData().Amount != 0 {
			return false
		}
		if flag, ok := common.SignatureFlag(tx.Signature.GetBytes()); !ok || flag == isPausedTmp {
			return false
		}
		if serr := nonceShapeError(*tx); serr != nil {
			logger.Limited().Println("Verify: nonce:", serr)
			return false
		}
		_, second, err := splitNonceOptData(tx.TxData.OptData)
		if err != nil {
			return false
		}
		if len(second) > 0 {
			n, err := oqs.SignatureLengthOf(sigName2)
			if err != nil || isPausedTmp || len(second) != n+1 || second[0] != 1 {
				return false
			}
		}
	case txKindGenesis:
		if tx.Height != 0 {
			return false
		}
	}
	// EIP-3860 (stage 3E): initcode beyond the limit, whatever the kind.
	if err := InitCodeSizeRefusal(*tx); err != nil {
		logger.Limited().Println("Verify:", err)
		return false
	}
	// AC-H3: reject transactions carrying a foreign chain ID to prevent
	// cross-chain replay (e.g. testnet txs replayed on mainnet). No exemption:
	// genesis transactions carry the chain id too.
	if tx.TxParam.ChainID != common.GetChainID() {
		logger.Limited().Println("transaction chain ID mismatch: expected", common.GetChainID(), "got", tx.TxParam.ChainID)
		return false
	}
	if kind == txKindRegular {
		if tx.GasPrice <= 0 {
			logger.Limited().Println("transaction gas price must be greater than 0")
			return false
		}
		if tx.GasUsage < tx.MinGasUsage() {
			logger.Limited().Println("transaction gas usage must be at least ", tx.MinGasUsage())
			return false
		}
		// Upper bounds too (QWID-2026-11). MaxGasUsage/MaxGasPrice existed as
		// constants but nothing enforced them, so the declared block gas limit
		// was not a limit at all: with gas price 1, a modestly funded sender
		// could request billions of gas and every validator would execute it —
		// the fee only prices the gas, it does not bound the computation.
		if tx.GasUsage > common.MaxGasUsage {
			logger.Limited().Printf("transaction gas usage %d exceeds the protocol maximum %d", tx.GasUsage, common.MaxGasUsage)
			return false
		}
		if tx.GasPrice > common.MaxGasPrice {
			logger.Limited().Printf("transaction gas price %d exceeds the protocol maximum %d", tx.GasPrice, common.MaxGasPrice)
			return false
		}
	}
	// A negative amount is an unstake (delegated account 1..255) or a reward
	// withdrawal (256..511) and nothing else. Addressed to the DEX it used to
	// pass, and the pool and the block check then counted it as a CREDIT of
	// the sender, hiding transfers the sender could not pay (audit 2026-11-12
	// F-TX-03).
	if tx.GetData().Amount < 0 && !(err == nil && n > 0 && n < 512) {
		logger.Limited().Println("transaction amount has to be larger or equal 0")
		return false
	}
	// |Amount| <= MaxTotalSupply, and the same for the locking fields
	// (audit 2026-12-05 COORD-06). Unbounded, fee+amount wrapped in the pool's
	// and the block check's balance accounting: a stake of MaxInt64 after a
	// spend of the whole balance passed the check and applied as a credit of
	// ~2^63, and a transfer of MaxInt64 passed the check and failed on apply.
	// With every amount within the supply and the fee within
	// MaxGasPrice*MaxGasUsage, no such sum can wrap.
	if AmountOutOfRange(tx.GetData().Amount) || AmountOutOfRange(tx.GetLockedAmount()) ||
		AmountOutOfRange(tx.GetReleasePerBlock()) {
		logger.Limited().Println("transaction amount is beyond the total supply")
		return false
	}
	// Protocol 3G-3: a lock paid into another address's stake carries no
	// OptData (LockDataRefusal).
	if err := LockDataRefusal(tx); err != nil {
		logger.Limited().Println(err)
		return false
	}
	// If operator staking transaction, verify both pubkeys are registered
	if n > 0 && n < 256 && len(tx.TxData.OptData) > 0 && tx.GetData().Amount > 0 {
		has, err := pubkeys.HasOperatorKeysAsOf(tx.GetSenderAddress(), sigName, sigName2, asOf)
		RaiseRegistryFault(err)
		if err != nil || !has {
			logger.Limited().Println("operator must have both primary and secondary pubkeys registered: Verify")
			return false
		}
	}
	// Spare rule: an identity may send nothing but key registrations until it
	// has a way out of a broken scheme - a commitment to its spare key's
	// ADDRESS, or a registered spare. When one scheme breaks, its signatures
	// prove nothing about a published key, so the replacement must come from
	// something independent of it. Committing to the spare's address instead
	// of publishing the spare keeps its public key out of an attacker's reach
	// until it is needed (registering both keys at once widened the attack
	// surface for nothing).
	if sender := tx.GetSenderAddress(); kind == txKindRegular && !tx.IsKeyRegistration() && !tx.IsRecoveryReveal() &&
		!hasSpareCover(sender, sigName, sigName2, asOf) {
		logger.Limited().Printf("Verify: sender %s has no spare: it must commit to its spare key's address "+
			"(the Recipient of a key registration) before sending anything else",
			sender.GetHex())
		return false
	}
	// Every lock releases in full within MaxLockBlocks, and a release needs
	// a lock (stage 2C, from genesis).
	if err := LockScheduleRefusal(tx.GetLockedAmount(), tx.GetReleasePerBlock()); err != nil {
		logger.Limited().Println("transaction lock:", err)
		return false
	}
	if tx.GetLockedAmount() > 0 {
		n, err := account.IntDelegatedAccountFromAddress(tx.GetDelegatedAccountForLocking())

		if n < 0 || n > 256 || err != nil {
			logger.Limited().Println("transaction locking must have delegated account properly set")
			return false
		}
		if tx.GetLockedAmount() > tx.GetData().Amount {
			logger.Limited().Println("transaction locked amount has to be less or equal amount")
			return false
		}
	}

	if err := tx.policyRefusal(kind); err != nil {
		logger.Limited().Println("transaction policy:", err)
		return false
	}

	// DEX shape check at admission, not only at execution. A recipient that is
	// a delegated account above 512 routes this transaction into the DEX parser
	// during block application, where OptData's first eight bytes are the token
	// amount. Rejecting the wrong shape here keeps such a transaction out of
	// pools and candidate blocks entirely; the parser re-checks it regardless,
	// because admission rules can drift and the executor must never rely on
	// them (QWID-2026-13).
	if n, derr := account.IntDelegatedAccountFromAddress(tx.TxData.Recipient); derr == nil && n > 512 {
		if _, _, _, err := DexShapeRefusal(tx.TxData.OptData, n-512, tx.TxData.Amount); err != nil {
			logger.Limited().Println(err)
			return false
		}
	}
	if tx.IsRecoveryBind() {
		if err := tx.verifyRecoveryBindShape(); err != nil {
			logger.Limited().Println("Verify:", err)
			return false
		}
	}
	// The commitment address takes commitment registrations only (P-05); a
	// multisig approval of one repeats its recipient and is judged as an
	// approval.
	if bytes.Equal(tx.TxData.Recipient.GetBytes(), common.RecoveryCommitAddress.GetBytes()) &&
		bytes.Equal(tx.TxParam.MultiSignTx.GetBytes(), make([]byte, common.HashLength)) {
		if err := tx.verifyCommitmentShape(); err != nil {
			logger.Limited().Println("Verify:", err)
			return false
		}
	}
	// The key-register address takes vouched registrations only (KEYS-09).
	// They are never held, so no approval names one.
	if tx.sentToKeyRegister() {
		if err := tx.verifyVouchedShape(); err != nil {
			logger.Limited().Println("Verify:", err)
			return false
		}
	}
	b := tx.GetHash().GetBytes()
	err = tx.CalcHashAndSet()
	if err != nil {
		return false
	}
	// logger.Limited().Println("transaction hash: ", tx.GetHash().GetHex())
	if !bytes.Equal(b, tx.GetHash().GetBytes()) {
		logger.Limited().Println("check transaction hash fails")
		return false
	}
	// What the signature signs: SigningMessage of the caller's role (stage
	// 2A), so a signature made on another network or for the other role does
	// not verify. A genesis transaction alone signs the bare hash, checked by
	// verifyGenesisLegacySignature below.
	var msg []byte
	if kind != txKindGenesis {
		role := common.KindTx
		if kind == txKindNonce {
			role = common.KindNonce
		}
		if msg, err = common.SigningMessage(role, b); err != nil {
			logger.Limited().Println("Verify:", err)
			return false
		}
	}
	if tx.IsRecoveryReveal() {
		if kind != txKindRegular {
			return false
		}
		if err := tx.verifyRecoveryReveal(msg, sigName, sigName2, asOf); err != nil {
			logger.Limited().Printf("Verify: recovery reveal refused: %v", err)
			return false
		}
		return true
	}
	signature := tx.GetSignature()
	// The slot flag is exactly 0 or 1 (stage 3E section 5); any other, or no
	// signature, verifies nowhere.
	primary, flagOK := common.SignatureFlag(signature.GetBytes())
	if !flagOK {
		return false
	}

	pk := tx.TxData.GetPubKey()
	pkb := pk.GetBytes()
	// Effective pause flags for the final signature verification. The pubkey-
	// carrying branch below clears them for exactly two registrations whose
	// authority is not a signature of the identity: an opening (the address
	// commits to the key) and the committed spare (the commitment named the
	// key) - see the comments at those sites. Everything else verifies under
	// the real flags.
	effPaused, effPaused2 := isPausedTmp, isPaused2Tmp
	if len(pkb) == 0 {
		senderAddr := tx.GetSenderAddress()
		// Prefer the sender key whose length matches the scheme this signature
		// is verified under: after a scheme change the newest registered key
		// belongs to the new scheme, while a signature made earlier (an oracle
		// proof verified against the config at its signing height) needs the
		// superseded key it was made with.
		schemeName := sigName
		if !primary {
			schemeName = sigName2
		}
		var pkp common.PubKey
		{
			var err error
			pkp, err = pubkeys.LoadPubKeyOfSchemeAsOf(senderAddr, schemeName, asOf)
			RaiseRegistryFault(err)
			if err != nil {
				// Deliberately NOT falling back to "any key in this slot". Key
				// length identifies the scheme here, so a key of a different
				// length cannot verify a signature made under this one — the
				// fallback could only ever produce a rejection, while replacing
				// the real reason with an obscure "LengthPublicKey: 1793
				// len(pubkey): 897" from the verifier.
				//
				// This is what a signature-scheme change looks like before the
				// new key has been registered on-chain: registration happens
				// only when the operator sends a transaction carrying the
				// pubkey, and until then nothing this account signs can be
				// verified by anyone.
				logger.Limited().Printf("Verify: sender %s has no registered %s key in the %s slot; "+
					"the key for the current scheme must be registered by sending a transaction that carries the pubkey: %v",
					senderAddr.GetHex(), schemeName, map[bool]string{true: "primary", false: "secondary"}[primary], err)
				return false
			}
		}
		pkb = pkp.GetBytes()
	} else {
		// If pubkey is included in transaction, verify it matches the sender address
		senderAddr := tx.GetSenderAddress()
		// No narration on the way in. This branch runs for every transaction
		// that carries a key — which any sender may do — and it used to emit
		// about ten lines before deciding anything. The facts those lines
		// carried are folded into the single line each failure below reports,
		// so nothing is lost except the volume an attacker could conjure.

		// The key's slot, settled against the parent's schemes at the top
		// (common.PubKeyInSlots, GOV-04), as is its length.
		pkPrimary := pk.Primary
		pkAddr, err := common.KeyID(pk.Scheme, pkb)
		if err != nil {
			logger.Limited().Printf("Verify: sender %s enclosed a key whose address cannot be derived: %v",
				senderAddr.GetHex(), err)
			return false
		}

		// Which identity a key belongs to is ON-CHAIN state, so read it from the
		// key registry rather than believing what the transaction asserts.
		// LoadPubKey resolves the key's own derived address to the record stored
		// when it was registered, and that record's MainAddress is the binding
		// consensus already agreed on.
		//
		// This matters beyond tidiness. The pk.MainAddress field travels inside
		// the transaction, so taking it at face value let a sender nominate any
		// identity it liked for a key it controls; the registry cannot be talked
		// into a claim it never recorded.
		//
		// It also handles the case the derived-address rule could not express: a
		// key of a NEWLY voted-in scheme has an address of its own, different
		// from the identity it serves, exactly as a secondary key always has.
		addressMatch := false
		resolvedFromRegistry := false
		stored, lerr := pubkeys.LoadPubKeyAsOf(pkAddr.GetBytes(), asOf)
		RaiseRegistryFault(lerr)
		if lerr == nil && bytes.Equal(stored.MainAddress.GetBytes(), senderAddr.GetBytes()) {
			addressMatch = true
			resolvedFromRegistry = true
		}
		// One key, one identity (stage 2B, KEYS-01, design section 4): a key
		// whose record names another identity as of asOf - in force or voided
		// by a break - is bound to it for good, and no shape registers it for
		// anybody else: not an opening, a committed spare, a vouched
		// registration, nor a reveal (revealedKey). Takeover by a
		// registration signed with the key itself is gone; a squatter needs
		// a forged proof of possession.
		bound, berr := keyBoundElsewhere(pkAddr, senderAddr, asOf)
		RaiseRegistryFault(berr)
		if berr != nil || bound {
			logger.Limited().Printf("Verify: key %s enclosed by %s is bound to another identity",
				pkAddr.GetHex(), senderAddr.GetHex())
			return false
		}
		// The per-identity key limit, here and not only when the block is
		// applied (F-TX-04): a registration over the limit used to verify and
		// then invalidate the block that carried it.
		if !resolvedFromRegistry {
			held, herr := pubkeys.LoadAddressesAsOf(senderAddr, asOf)
			RaiseRegistryFault(herr)
			if herr == nil && len(held) >= common.MaxKeysPerIdentity {
				logger.Limited().Printf("Verify: sender %s already holds the maximum %d keys",
					senderAddr.GetHex(), common.MaxKeysPerIdentity)
				return false
			}
		}
		// Opening (stage 2B, KEYS-03): a commitment registration from an
		// identity with no key in force and no commitments as of asOf. Its
		// authority is the address itself: the identity is IdentityAddress of
		// the enclosed key's id and the partner id the registration names
		// (common.ProvesIdentity), so a forged opening can only open the
		// owner's address with the owner's keys and the owner's spare. The
		// signature is the enclosed key's own. A paused key also needs
		// the live partner to sign the same opening.
		opening := tx.IsCommitmentRegistration() && IdentityUnopened(senderAddr, asOf)
		hasProof := tx.carriesPartnerWitness()
		if hasProof && (!opening || !tx.partnerProofValid(primary, sigName, sigName2, isPausedTmp, isPaused2Tmp)) {
			return false
		}
		if opening {
			if err := tx.openingRefusal(senderAddr, pkAddr, primary, pkPrimary,
				!hasProof && ((primary && isPausedTmp) || (!primary && isPaused2Tmp)), asOf); err != nil {
				logger.Limited().Printf("Verify: opening of %s refused: %v", senderAddr.GetHex(), err)
				return false
			}
			addressMatch = true
			effPaused, effPaused2 = false, false
		} else if tx.IsCommitmentRegistration() && !resolvedFromRegistry {
			// A commitment change carries a key already registered to the
			// sender; a new key never rides on one.
			logger.Limited().Printf("Verify: commitment change of %s encloses key %s, which is not registered to it",
				senderAddr.GetHex(), pkAddr.GetHex())
			return false
		}
		// A commitment change is signed by the account's CURRENT key of the
		// enclosed key's scheme, as of the parent (audit 2026-12-15,
		// consensus): the newest key of that scheme in force, the one a
		// transaction without a key verifies under. Any registered key used
		// to do - also one the owner replaced because it may be known to
		// somebody else, who could then still set the account's recovery
		// commitment. A change made before the rotation and judged after it
		// is refused alike; a block before it is judged by the key current
		// then.
		if !opening && tx.IsCommitmentRegistration() {
			current, cerr := pubkeys.LoadPubKeyOfSchemeAsOf(senderAddr, pk.Scheme, asOf)
			RaiseRegistryFault(cerr)
			if cerr != nil || !bytes.Equal(current.Address.GetBytes(), pkAddr.GetBytes()) {
				logger.Limited().Printf("Verify: commitment change of %s is signed by key %s, which is not its current %s key",
					senderAddr.GetHex(), pkAddr.GetHex(), pk.Scheme)
				return false
			}
		}
		// Committed spare: a pure registration of exactly the key whose
		// address the identity committed to, signed by that key itself. The
		// match with the committed address is the authority - the key was
		// unpublished until now, so no signature forgery can produce it - which
		// is why this works while the identity's other scheme is paused (the
		// case it exists for) and needs no other key to vouch for it.
		spareReveal := !resolvedFromRegistry && tx.isPureRegistration() && primary == pkPrimary &&
			isCommittedSpare(senderAddr, pkAddr, asOf)
		// A key travels only in a registration (stage 2B, KEYS-09, design
		// section 3): an opening, a commitment change, the committed spare,
		// a reveal (handled above) or a vouched registration. Any other
		// transaction carrying a key - a transfer, a stake, a DEX order, a
		// contract call, a pure registration of anything but the committed
		// spare - is refused: a key riding on it was registered as a side
		// effect, vouched for by the sender's signature alone.
		vouched := tx.IsVouchedRegistration()
		if !opening && !tx.IsCommitmentRegistration() && !spareReveal && !vouched {
			logger.Limited().Printf("Verify: sender %s enclosed key %s in a transaction that is no key registration",
				senderAddr.GetHex(), pkAddr.GetHex())
			return false
		}
		if vouched {
			if err := tx.vouchedRefusal(senderAddr, pkAddr, resolvedFromRegistry, sigName, sigName2, asOf); err != nil {
				logger.Limited().Printf("Verify: vouched registration of key %s by %s refused: %v",
					pkAddr.GetHex(), senderAddr.GetHex(), err)
				return false
			}
		}
		if spareReveal {
			addressMatch = true
			// The pause exemption rests on the key being unpublished, which
			// the commitment to its address and the refusal above of a key
			// bound elsewhere stand for.
			if primary {
				effPaused = false
			} else {
				effPaused2 = false
			}
		}
		if !resolvedFromRegistry && !spareReveal && !opening {
			// A vouched registration (the only shape left here): the key is
			// new, so the transaction has to demonstrate authority over the
			// identity it names; the key's proof of possession, checked
			// above, shows only that its holder agrees.
			//
			// It does that by being SIGNED WITH A KEY ALREADY REGISTERED under
			// that identity, while the new key rides along as data. Signing with
			// the enclosed key would prove only that the sender owns that key,
			// which is no argument for attaching it to somebody's identity.
			//
			// This is also the only way a new PRIMARY key can ever be introduced:
			// a scheme replacement arrives paused, so the incoming primary
			// cannot sign anything — the spare, live exactly while the primary
			// is paused, is what authorises it.
			authorised := false
			if existing, aerr := voucherKeyAsOf(senderAddr, primary, sigName, sigName2, asOf); aerr == nil {
				// Verify the signature against the REGISTERED key, not the
				// enclosed one.
				pkb = existing.GetBytes()
				addressMatch = bytes.Equal(pk.MainAddress.GetBytes(), senderAddr.GetBytes())
				authorised = true
			}
			// No pause exemption on this path. The stranded-identity escape
			// hatch (incident 2026-09-08) admitted a registration signed with
			// the PAUSED scheme when the sender held no key in the enclosed
			// key's slot. But a scheme is paused because it is presumed
			// broken, and the authorising key here is registered, i.e.
			// published: its signature is exactly what a forger produces. The
			// forger enclosed its own spare, named the victim, and then signed
			// as the victim with the live spare. A new key is therefore
			// authorised only by a key of a LIVE scheme; the dual-key rule
			// guarantees every identity that can send anything holds one.
			if !authorised {
				// Nothing is registered for this sender in the signing slot, so
				// no key of the identity can vouch for this one. An identity's
				// first key arrives only through its opening (a commitment
				// registration, above), whose authority is the address; the
				// pure self-registration of a key the address hashed to is gone
				// (stage 2B): it proved one key, not the pair the address
				// commits to.
				logger.Limited().Printf("Verify: key %s cannot be registered by %s: no key of the identity in the signing slot "+
					"vouches for it, and a first key opens an account only through an opening registration",
					pkAddr.GetHex(), senderAddr.GetHex())
				return false
			}
		}

		// Whichever branch established authority, the key must also NAME the
		// sender as its identity. This is a separate question from who is
		// allowed to register it, and it needs its own check because
		// ProcessBlockPubKey stores pk.MainAddress verbatim without consulting
		// the sender: a key admitted while naming somebody else would be
		// recorded against them, which is the same account takeover by a
		// different route.
		if addressMatch && !keyNamesSender(pk.MainAddress, senderAddr) {
			logger.Limited().Printf("Verify: rejected a key naming identity %s while sent by %s",
				pk.MainAddress.GetHex(), senderAddr.GetHex())
			return false
		}

		if !addressMatch {
			logger.Limited().Printf("Verify: key %s does not belong to sender %s (key names %s)",
				pkAddr.GetHex(), senderAddr.GetHex(), pk.MainAddress.GetHex())
			return false
		}

		// The enclosed key is DATA — the key being registered. What SIGNED the
		// transaction is a separate question, answered by the signature's own
		// scheme flag, and the two differ in the case that matters: a key
		// arrives paused and cannot sign for itself, so the live scheme signs
		// for it.
		//
		// Verify against a key of the SIGNING scheme, therefore, not against
		// whatever was enclosed. Using the enclosed key produced the misleading
		// "LengthPublicKey: 66576 len(pubkey): 1793" — a signature made with the
		// spare checked against the primary's key.
		if pk.Scheme != signingSchemeName(primary, sigName, sigName2) {
			signer, serr := pubkeys.LoadPubKeyOfSchemeAsOf(senderAddr, signingSchemeName(primary, sigName, sigName2), asOf)
			RaiseRegistryFault(serr)
			if serr != nil {
				logger.Limited().Printf("  cannot verify: the transaction is signed with %s but sender %s has no registered %s key: %v",
					signingSchemeName(primary, sigName, sigName2), senderAddr.GetHex(),
					signingSchemeName(primary, sigName, sigName2), serr)
				return false
			}
			logger.Limited().Printf("  enclosed key is the one being registered; verifying the signature against the sender's registered %s key",
				signingSchemeName(primary, sigName, sigName2))
			pkb = signer.GetBytes()
		}
		// Store pubkey immediately so it's available for nonce verification
		// storePubKeyImmediately(pk, senderAddr)
	}
	//logger.Limited().Println(sigName, sigName2, isPausedTmp, isPaused2Tmp)
	if kind == txKindGenesis {
		return verifyGenesisLegacySignature(b, signature.GetBytes(), pkb, sigName, sigName2, effPaused, effPaused2)
	}
	return wallet.Verify(msg, signature.GetBytes(), pkb, sigName, sigName2, effPaused, effPaused2)
}

// verifyGenesisLegacySignature is the legacy branch of VerifyGenesis: a
// genesis transaction signs its bare hash (its signature is inside the config
// digest the ChainTag comes from). Nothing else may verify a bare hash.
func verifyGenesisLegacySignature(hash, sig, pubkey []byte, sigName, sigName2 string, isPaused, isPaused2 bool) bool {
	return wallet.Verify(hash, sig, pubkey, sigName, sigName2, isPaused, isPaused2)
}

// policyRefusal judges the escrow/multisig settings a transaction carries
// (stage 2C, spec section 4). A policy rides only on its own transaction: a
// transfer to the sender itself, with no lock, no key and no approval -
// never on a staking, reward, DEX, recovery or key-registration
// transaction, where it used to be applied with the stake or ignored. Its
// values are a policy (account.PolicyShapeRefusal: escrow or multisig, never
// both, an escrow delay within MaxTransactionDelay - F-TX-04 - a multisig
// threshold its distinct signers can reach). The account may not have a
// policy in force; a pending one is replaced (CanBeModifiedAccount).
//
// A genesis transaction's policy applies to its RECIPIENT, in force from
// height 0 (the sender is the genesis operator); the config is checked as a
// whole when it is loaded (genesis.validateGenesisPolicies).
//
// Self only (QWID-2026-05): without it a third party could send a
// zero-amount transfer naming a victim as recipient and impose an escrow
// delay or an attacker-controlled multisig policy on an account it does not
// own.
func (tx *Transaction) policyRefusal(kind txKind) error {
	if !tx.HasPolicyFields() {
		return nil
	}
	d := tx.TxData
	if err := account.PolicyShapeRefusal(d.EscrowTransactionsDelay, d.MultiSignNumber, d.MultiSignAddresses); err != nil {
		return err
	}
	if d.LockedAmount != 0 || d.ReleasePerBlock != 0 {
		return fmt.Errorf("a policy rides on no lock")
	}
	if len(d.Pubkey.GetBytes()) != 0 {
		return fmt.Errorf("a policy rides on no key registration")
	}
	if tx.IsApproval() {
		return fmt.Errorf("a policy rides on no multisig approval")
	}
	if _, err := account.IntDelegatedAccountFromAddress(d.Recipient); err == nil {
		return fmt.Errorf("a policy rides on no staking, reward or DEX transaction")
	}
	if common.IsRecoveryAddress(d.Recipient) || d.Recipient.ByteValue == ([common.AddressLength]byte{}) {
		return fmt.Errorf("a policy rides on no recovery transaction or contract deployment")
	}
	if kind == txKindGenesis {
		if account.GetAccount(d.Recipient.ByteValue, 0).PolicyInForce() {
			return fmt.Errorf("genesis account %s already has a policy", d.Recipient.GetHex())
		}
		return nil
	}
	if !bytes.Equal(d.Recipient.GetBytes(), tx.TxParam.Sender.GetBytes()) {
		return fmt.Errorf("escrow/multisig policy may only be set on the sender's own account")
	}
	if !account.CanBeModifiedAccount(d.Recipient.GetBytes()) {
		return fmt.Errorf("account %s has a policy in force and cannot be modified", d.Recipient.GetHex())
	}
	return nil
}

// nonceShapeError: a validator nonce has exactly one shape - OptData is the
// height, the parent hash, the price, a zero rand slot and, optionally, the two
// length-prefixed votes with nothing after them; the nonce number, gas, key and
// every policy field are zero. Its free fields used to let one validator sign
// any number of distinct nonces for one height, each a block candidate to every
// receiver (audit 2026-11-13).
//
// Nor may a nonce carry anything outside its signature (GENESIS-04):
// OutputLogs and ContractAddress are serialized after the signature and
// outside the hash. The nonce topic clears them on receipt, but a nonce
// embedded in a block - an oracle proof or an attestation - is under the
// block's body hash and cannot be cleared, so there they are a refusal.
func nonceShapeError(tx Transaction) error {
	const head = 8 + common.HashLength + 16
	d := tx.TxData
	if tx.TxParam.Nonce != 0 || tx.GasPrice != 0 || tx.GasUsage != 0 {
		return fmt.Errorf("nonce number and gas must be zero")
	}
	if len(tx.OutputLogs) != 0 || tx.ContractAddress.ByteValue != [common.AddressLength]byte{} {
		return fmt.Errorf("a nonce carries nothing outside its signature (output logs, contract address)")
	}
	if len(d.Pubkey.GetBytes()) != 0 || d.LockedAmount != 0 || d.ReleasePerBlock != 0 || d.EscrowTransactionsDelay != 0 ||
		d.MultiSignNumber != 0 || len(d.MultiSignAddresses) != 0 ||
		!bytes.Equal(tx.TxParam.MultiSignTx.GetBytes(), make([]byte, common.HashLength)) {
		return fmt.Errorf("a nonce carries no key and no account policy")
	}
	if len(d.OptData) < head {
		return fmt.Errorf("nonce data too short: %d", len(d.OptData))
	}
	if !bytes.Equal(d.OptData[head-8:head], make([]byte, 8)) {
		return fmt.Errorf("the nonce's rand slot must be zero")
	}
	if len(d.OptData) == head {
		return nil
	}
	rest := d.OptData[head:]
	for i := 0; i < 2; i++ {
		vote, tail, err := common.BytesWithLenToBytes(rest)
		if err != nil {
			return fmt.Errorf("nonce vote %d: %w", i+1, err)
		}
		rest = tail
		if len(vote) > 0 && !oqs.CanonicalVote(vote) {
			return fmt.Errorf("invalid encryption vote in slot %d", i+1)
		}
	}
	if len(rest) == 0 {
		return nil
	}
	// The optional second signature (audit 2026-11-14).
	_, rest, err := common.BytesWithLenToBytes(rest)
	if err != nil {
		return fmt.Errorf("nonce second signature: %w", err)
	}
	if len(rest) != 0 {
		return fmt.Errorf("%d bytes after the nonce's second signature", len(rest))
	}
	return nil
}

// pureShape: no amount, no data, no escrow, multisig or locking settings -
// a transaction whose only possible effect is registering the key it carries.
func (tx *Transaction) pureShape() bool {
	d := tx.TxData
	return d.Amount == 0 && len(d.OptData) == 0 && d.LockedAmount == 0 &&
		d.EscrowTransactionsDelay == 0 && d.MultiSignNumber == 0 && len(d.MultiSignAddresses) == 0 &&
		bytes.Equal(tx.TxParam.MultiSignTx.GetBytes(), make([]byte, common.HashLength))
}

// isPureRegistration reports whether the transaction's only effect is to
// register the key it carries: pure shape, addressed to the sender. Only such
// a transaction may still be signed with a paused scheme (S4-03) - and a
// commitment registration never may: its Recipient would let a forger of the
// paused scheme plant its own recovery commitment.
func (tx *Transaction) isPureRegistration() bool {
	return tx.pureShape() && bytes.Equal(tx.TxData.Recipient.GetBytes(), tx.TxParam.Sender.GetBytes())
}

// IsPureRegistration is isPureRegistration for block application, which
// tells the committed spare's own registration (never voidable) from a
// vouched one by its shape (KEYS-13).
func (tx *Transaction) IsPureRegistration() bool {
	return tx.isPureRegistration()
}

// voucherKeyAsOf is the registered key a vouched registration's signature is
// verified under: the sender's newest key in force as of asOf in the
// signature's slot, of the length of that slot's scheme (sigName, sigName2:
// the parent's config).
func voucherKeyAsOf(sender common.Address, primary bool, sigName, sigName2 string, asOf int64) (common.PubKey, error) {
	scheme := sigName
	if !primary {
		scheme = sigName2
	}
	// A failed read is raised (RaiseRegistryFault): Verify must not refuse,
	// and block application must not record a guessed mask, on it.
	pk, err := pubkeys.LoadPubKeyOfSchemeAsOf(sender, scheme, asOf)
	RaiseRegistryFault(err)
	return pk, err
}

// VoucherKeyAsOf is the key a vouched registration was authenticated with
// when verified as of asOf under sigName, sigName2 - exactly the key Verify
// checks its signature against. Block application reads it to give the new
// key the slots of a young voidable voucher (KEYS-13,
// pubkeys.InheritedSlots).
func (tx *Transaction) VoucherKeyAsOf(sigName, sigName2 string, asOf int64) (common.PubKey, error) {
	slot := tx.SignatureSlot()
	if slot == 0 {
		return common.PubKey{}, fmt.Errorf("transaction is not signed")
	}
	return voucherKeyAsOf(tx.GetSenderAddress(), slot == 1, sigName, sigName2, asOf)
}

// SignatureSlot is the slot of the transaction's signature: 1 for the
// primary, 2 for the secondary (the signature's flag byte), 0 without one or
// under a flag other than 0 or 1 (common.SignatureFlag).
func (tx *Transaction) SignatureSlot() byte {
	primary, ok := common.SignatureFlag(tx.GetSignature().GetBytes())
	if !ok {
		return 0
	}
	if primary {
		return 1
	}
	return 2
}

// IsKeyRegistration reports whether the transaction is a registration that
// actually carries a key - a pure registration, a commitment registration or
// a vouched registration (KEYS-09) - the only kind an identity without spare
// cover may send. Exported so wallets apply the same definition before
// sending.
func (tx *Transaction) IsKeyRegistration() bool {
	return len(tx.TxData.Pubkey.GetBytes()) > 0 &&
		(tx.isPureRegistration() || tx.IsCommitmentRegistration() || tx.IsVouchedRegistration())
}

// keyNamesSender reports whether an enclosed key claims the sender as its
// identity. Required however the key earned the right to be registered:
// ProcessBlockPubKey stores the claimed identity verbatim, so a key admitted
// while naming somebody else is recorded against them and its holder can then
// sign as them.
func keyNamesSender(pkMainAddress, senderAddr common.Address) bool {
	return bytes.Equal(pkMainAddress.GetBytes(), senderAddr.GetBytes())
}

// signingSchemeName returns the scheme a signature was made under, chosen by
// the flag the signature carries rather than by anything the transaction body
// claims.
func signingSchemeName(primary bool, sigName, sigName2 string) string {
	if primary {
		return sigName
	}
	return sigName2
}

// SignTx signs an ordinary transaction: SigningMessage(KindTx, hash), bound
// to this process's ChainTag (stage 2A). An error while the tag is unset.
func (tx *Transaction) SignTx(w *wallet.Wallet, primary bool) error {
	return tx.signTagged(w, primary, common.KindTx)
}

// SignNonce signs a validator nonce (an oracle proof or attestation once a
// block embeds it): SigningMessage(KindNonce, hash).
func (tx *Transaction) SignNonce(w *wallet.Wallet, primary bool) error {
	return tx.signTagged(w, primary, common.KindNonce)
}

func (tx *Transaction) signTagged(w *wallet.Wallet, primary bool, kind string) error {
	msg, err := common.SigningMessage(kind, tx.GetHash().GetBytes())
	if err != nil {
		return err
	}
	sign, err := w.Sign(msg, primary)
	if err != nil {
		return err
	}
	tx.Signature = *sign
	return nil
}

// SignGenesisLegacy signs the bare transaction hash. Genesis preparation
// only: a genesis transaction's signature is part of the config digest the
// ChainTag is derived from, so it cannot sign over the tag. VerifyGenesis is
// the only verifier that accepts it.
func (tx *Transaction) SignGenesisLegacy(w *wallet.Wallet, primary bool) error {
	sign, err := w.Sign(tx.GetHash().GetBytes(), primary)
	if err != nil {
		return err
	}
	tx.Signature = *sign
	return nil
}

func EmptyTransaction() Transaction {
	tx := Transaction{
		TxData: TxData{
			Recipient: common.EmptyAddress(),
			Amount:    0,
			OptData:   []byte{},
		},
		TxParam: TxParam{
			ChainID:     0,
			Sender:      common.EmptyAddress(),
			SendingTime: 0,
			Nonce:       0,
		},
		Hash:      common.EmptyHash(),
		Signature: common.Signature{},
		Height:    0,
		GasPrice:  0,
		GasUsage:  0,
	}
	err := tx.CalcHashAndSet()
	if err != nil {
		logger.GetLogger().Println("empty transaction calc hash fails")
	}
	tx.Signature = common.EmptySignature()
	return tx
}
