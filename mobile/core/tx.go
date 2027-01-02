package core

import "math"

// Gas the node's floor gives the two shapes (Transaction.MinGasUsage): 30,000
// plus 100 per byte of OptData and of an enclosed key as it travels - its
// scheme's name, length-prefixed, then its bytes. Neither shape runs the
// EVM, so a wallet declares exactly the floor (GasUsageEstimate). Contract
// transactions declare their own (contract.go).
const (
	baseGas    = 30000
	gasPerByte = 100
)

// TransferGas is the gas a plain transfer declares.
const TransferGas = baseGas

// OpeningGas is the gas this wallet's opening declares.
func (w *Wallet) OpeningGas() int64 {
	k := w.identity[w.liveSlot()]
	return int64(baseGas + gasPerByte*(40+len(namedKey(k.scheme.Name, k.pub))))
}

// Tx is a signed transaction ready for POST /v1/transactions.
type Tx struct {
	Bytes  []byte   // the wire encoding (Transaction.GetBytes)
	Hash   [32]byte // its hash
	Gas    int64    // the gas it declares
	Fee    int64    // Gas x gas price, in base units
	Height int64    // the height stamped into it

	// Contract is the address a deployment will create, else zero.
	Contract [20]byte
}

// fields is what the two shapes vary in a transaction.
type fields struct {
	recipient           [20]byte
	amount              int64
	optData             []byte
	key                 *key     // the enclosed public key, nil for none
	delegatedForLocking [20]byte // zero, or delegated account 1 as keyactions.Build sets it
	signer              *key     // nil: the current key of the live slot
	signerSlot          int      // the slot of signer
	gas                 int64    // the gas to declare; 0: the floor
}

// flagged is an address in signed bytes: a slot flag byte (0 = "primary")
// before its 20 bytes (Address.GetBytesWithPrimary).
func flagged(flag byte, a [20]byte) []byte { return append([]byte{flag}, a[:]...) }

// txData is TxData.GetBytes. The tail after the amount is one length-prefixed
// block; the node omits it only when every byte of it is zero, which never
// happens here: the main address of an absent key carries flag 1.
func (w *Wallet) txData(f fields) []byte {
	b := flagged(0, f.recipient)
	b = append(b, le64(f.amount)...)
	keyOwner := flagged(1, [20]byte{}) // common.PubKey{}: no key, zero address, flag "not primary"
	var wire []byte
	if f.key != nil {
		keyOwner = flagged(0, w.address)
		wire = namedKey(f.key.scheme.Name, f.key.pub)
	}
	tail := LB(f.optData)
	tail = append(tail, LB(keyOwner)...)
	tail = append(tail, LB(wire)...)
	tail = append(tail, LB(le64(0))...)                  // LockedAmount
	tail = append(tail, LB(le64(0))...)                  // ReleasePerBlock
	tail = append(tail, LB(f.delegatedForLocking[:])...) // DelegatedAccountForLocking
	tail = append(tail, LB(le64(0))...)                  // EscrowTransactionsDelay
	tail = append(tail, LB([]byte{0})...)                // MultiSignNumber
	return append(b, LB(tail)...)
}

// liveSlot is the slot whose scheme signs now: the secondary exactly while
// the primary is paused.
func (w *Wallet) liveSlot() int {
	if w.net.PrimaryPaused {
		return 1
	}
	return 0
}

// sign signs msg with k: the raw signature of k's scheme, of its exact length.
func (w *Wallet) sign(k *key, msg []byte) ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if k.signer == nil {
		return nil, errClosed
	}
	sig, err := k.signer.Sign(msg)
	if err != nil || len(sig) != k.scheme.SigLen {
		return nil, errf(CodeInternal, "signing with %s failed", k.scheme.Name)
	}
	return sig, nil
}

// build encodes, hashes and signs one transaction: with the current key of
// the live slot, unless the shape names its own signer.
func (w *Wallet) build(f fields, gasPrice, height, sendingTime, nonce int64) (*Tx, error) {
	switch {
	case gasPrice < 1 || gasPrice > w.net.MaxGasPrice:
		return nil, errf(CodeGasPriceRange, "the gas price must be 1..%d", w.net.MaxGasPrice)
	case height < 0:
		return nil, errf(CodeTxField, "negative height")
	case nonce < 0:
		return nil, errf(CodeTxField, "negative nonce")
	case sendingTime <= 0:
		return nil, errf(CodeTxField, "no sending time")
	}
	keyBytes := 0
	if f.key != nil {
		keyBytes = len(namedKey(f.key.scheme.Name, f.key.pub))
	}
	gas := f.gas
	if gas == 0 {
		gas = int64(baseGas + gasPerByte*(len(f.optData)+keyBytes))
	}
	if gas > math.MaxInt64/gasPrice {
		return nil, errf(CodeGasPriceRange, "the fee does not fit")
	}
	fee := gas * gasPrice
	if f.amount > math.MaxInt64-fee {
		return nil, errf(CodeAmountRange, "amount and fee together are too large")
	}

	// TxParam.GetBytes
	body := le16(w.net.ChainID)
	body = append(body, flagged(0, w.address)...)
	body = append(body, le64(sendingTime)...)
	body = append(body, le64(nonce)...)
	body = append(body, LB(make([]byte, 32))...) // MultiSignTx: none
	body = append(body, w.txData(f)...)
	body = append(body, le64(height)...)
	body = append(body, le64(gasPrice)...)
	body = append(body, le64(gas)...)
	hash := Hash(body) // Transaction.hashPreimage: no contract address for these shapes

	slot, by := w.liveSlot(), f.signer
	if by == nil {
		by = w.current[slot]
	} else {
		slot = f.signerSlot
	}
	sig, err := w.sign(by, SigningMessage(KindTx, w.net.ChainTag, hash[:]))
	if err != nil {
		return nil, err
	}

	// Transaction.GetBytes: body, hash, LB(slot byte ‖ signature), the
	// contract address (an execution output: zero), LB(output logs: none).
	out := append(body, hash[:]...)
	out = append(out, LB(append([]byte{byte(slot)}, sig...))...)
	out = append(out, make([]byte, 20)...)
	out = append(out, LB(nil)...)
	return &Tx{Bytes: out, Hash: hash, Gas: gas, Fee: fee, Height: height}, nil
}

// Transfer builds and signs a plain transfer of amount base units.
func (w *Wallet) Transfer(to [20]byte, amount, gasPrice, height, sendingTime, nonce int64) (*Tx, error) {
	if code := RecipientRefusal(to, w.address); code != "" {
		return nil, errf(code, "coins cannot be sent to this address")
	}
	if amount <= 0 {
		return nil, errf(CodeAmountRange, "the amount must be above zero")
	}
	return w.build(fields{recipient: to, amount: amount}, gasPrice, height, sendingTime, nonce)
}

// Opening builds and signs the registration that opens the wallet's account
// (keyactions.AccountOpening for an unopened account without policy): the
// live slot's key, to the commitment address, with the other key's id as the
// spare and the recovery commitment.
func (w *Wallet) Opening(gasPrice, height, sendingTime, nonce int64) (*Tx, error) {
	c, err := w.RecoveryCommitment()
	if err != nil {
		return nil, err
	}
	return w.opening(c[:], gasPrice, height, sendingTime, nonce)
}

// OpeningWithoutRecovery is Opening without the recovery commitment. An
// account that is already open keeps the commitment in force, which this
// wallet, restored from a phrase, may not know; one still waiting out its
// week is dropped, so the app signs none once it has seen the account open.
func (w *Wallet) OpeningWithoutRecovery(gasPrice, height, sendingTime, nonce int64) (*Tx, error) {
	return w.opening(nil, gasPrice, height, sendingTime, nonce)
}

func (w *Wallet) opening(commitment []byte, gasPrice, height, sendingTime, nonce int64) (*Tx, error) {
	live := w.liveSlot()
	if w.replaced(live) {
		// The node takes a key only of its slot's scheme as of the parent.
		return nil, errf(CodeSchemeReplaced, "the network replaced the scheme of this account's opening key")
	}
	key, partner := w.identity[live], w.identity[1-live].id
	return w.build(fields{recipient: recoveryCommitAddress, optData: append(partner[:], commitment...), key: key, delegatedForLocking: delegatedOne()},
		gasPrice, height, sendingTime, nonce)
}

// possessionDomain is common.keyPossessionDomain.
const possessionDomain = "QWID-key-pop-v1"

// delegatedOne is common.GetDelegatedAccountAddress(1), as keyactions.Build
// sets it on every registration.
func delegatedOne() (a [20]byte) {
	a[1] = 1
	return a
}

func slotOf(primary bool) int {
	if primary {
		return 0
	}
	return 1
}

// RegistrationGas is the gas a registration of that slot's key declares: the
// floor, a signature longer when the key's proof of possession travels too.
func (w *Wallet) RegistrationGas(vouched, slotPrimary bool) int64 {
	slot := slotOf(slotPrimary)
	if !vouched {
		return registrationGas(w.identity[slot].scheme, false)
	}
	return registrationGas(w.current[slot].scheme, true)
}

func registrationGas(s Scheme, vouched bool) int64 {
	named := 4 + len(s.Name) + s.PubKeyLen // LB(scheme name) ‖ key
	if !vouched {
		return int64(baseGas + gasPerByte*named)
	}
	return int64(baseGas + gasPerByte*(1+s.SigLen+named))
}

// RegistrationGasFor is RegistrationGas without a wallet: for the quote of
// an identity created under the named schemes (empty: the network's).
func RegistrationGasFor(net *Network, identityPrimary, identitySecondary string, vouched, slotPrimary bool) (int64, error) {
	if net == nil {
		return 0, errf(CodeNetworkInvalid, "no network")
	}
	s, name := net.Primary, identityPrimary
	if !slotPrimary {
		s, name = net.Secondary, identitySecondary
	}
	if !vouched && name != "" && name != s.Name {
		var err error
		if s, err = schemeOf(name); err != nil {
			return 0, err
		}
	}
	return registrationGas(s, vouched), nil
}

// RegisterSpare is the pure registration of the identity key of that slot,
// signed by that key itself (keyactions.CommittedSpare): valid when the
// account committed to this key's id, whatever is paused, never voidable.
func (w *Wallet) RegisterSpare(slotPrimary bool, gasPrice, height, sendingTime, nonce int64) (*Tx, error) {
	slot := slotOf(slotPrimary)
	if w.replaced(slot) {
		return nil, errf(CodeSchemeReplaced, "the network replaced the scheme of this account's spare key")
	}
	k := w.identity[slot]
	return w.build(fields{recipient: w.address, key: k, delegatedForLocking: delegatedOne(), signer: k, signerSlot: slot},
		gasPrice, height, sendingTime, nonce)
}

// RegisterVouched registers the current key X of that slot on the signature
// of the current key of the other slot (keyactions.Vouched): to the
// key-register address, with X's proof of possession - X's signature, its
// slot byte first, over common.KeyPossessionMessage(identity, kid(X)).
func (w *Wallet) RegisterVouched(slotPrimary bool, gasPrice, height, sendingTime, nonce int64) (*Tx, error) {
	slot := slotOf(slotPrimary)
	k, voucher := w.current[slot], w.current[1-slot]
	b := LB([]byte(possessionDomain))
	b = append(b, w.net.ChainTag[:]...)
	b = append(b, w.address[:]...)
	b = append(b, k.id[:]...)
	msg := Hash(b)
	proof, err := w.sign(k, msg[:])
	if err != nil {
		return nil, err
	}
	return w.build(fields{recipient: keyRegisterAddress, optData: append([]byte{byte(slot)}, proof...), key: k,
		delegatedForLocking: delegatedOne(), signer: voucher, signerSlot: 1 - slot}, gasPrice, height, sendingTime, nonce)
}

// DelegatedAddress is the address of delegated account n: the id as two
// big-endian bytes, then zeros (common.GetDelegatedAccountAddress). Staking
// accounts are 1..255; the reward account of n is n+256.
func DelegatedAddress(n int) (a [20]byte) {
	a[0], a[1] = byte(n>>8), byte(n)
	return a
}

// maxStakeAmount bounds a staking amount in the core; the node judges it
// against the supply.
const maxStakeAmount = 1 << 62

// stakeOp builds a staking transaction as the node's front ends do: to the
// delegated account, the amount signed, nothing else set but the unused
// locking field, which they fill with delegated account 1.
func (w *Wallet) stakeOp(n, recipient int, signed, gasPrice, height, sendingTime, nonce int64) (*Tx, error) {
	if n < 1 || n > 255 {
		return nil, errf(CodeStakeAccountRange, "a staking account is 1..255")
	}
	if signed == 0 || signed <= -maxStakeAmount || signed >= maxStakeAmount {
		return nil, errf(CodeAmountRange, "the amount must be above zero")
	}
	return w.build(fields{recipient: DelegatedAddress(recipient), amount: signed, delegatedForLocking: DelegatedAddress(1)},
		gasPrice, height, sendingTime, nonce)
}

func positive(amount int64) int64 {
	if amount <= 0 {
		return 0 // refused by stakeOp
	}
	return amount
}

// Stake builds and signs a stake of amount base units into delegated
// account n (1..255).
func (w *Wallet) Stake(n int, amount, gasPrice, height, sendingTime, nonce int64) (*Tx, error) {
	return w.stakeOp(n, n, positive(amount), gasPrice, height, sendingTime, nonce)
}

// Unstake builds and signs the release of amount base units of the wallet's
// stake in delegated account n. The amount is given positive.
func (w *Wallet) Unstake(n int, amount, gasPrice, height, sendingTime, nonce int64) (*Tx, error) {
	return w.stakeOp(n, n, -positive(amount), gasPrice, height, sendingTime, nonce)
}

// WithdrawRewards builds and signs the withdrawal of amount base units of
// the wallet's rewards in delegated account n. The amount is given positive.
func (w *Wallet) WithdrawRewards(n int, amount, gasPrice, height, sendingTime, nonce int64) (*Tx, error) {
	return w.stakeOp(n, n+256, -positive(amount), gasPrice, height, sendingTime, nonce)
}
