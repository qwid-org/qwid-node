package qtwidgets

import (
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/keyactions"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

// The Qt wallet's transaction logic that involves keys, kept free of widgets
// so it is tested here (stage 2B, KEYS-09): a public key travels only in a
// key registration, built by keyactions; staking and account-policy
// transactions carry none.

// nodeCall sends one RPC request line, signed by MainWallet, and returns the
// node's reply.
func nodeCall(line []byte) []byte {
	clientrpc.InRPC <- SignMessage(line)
	return <-clientrpc.OutRPC
}

// stakingTxData is the data of a stake, unstake or reward withdrawal: no key.
func stakingTxData(delegated common.Address, amount int64, operatorFlag []byte) transactionsDefinition.TxData {
	return transactionsDefinition.TxData{
		Recipient:                  delegated,
		Amount:                     amount,
		OptData:                    operatorFlag,
		Pubkey:                     common.PubKey{},
		DelegatedAccountForLocking: common.GetDelegatedAccountAddress(1),
	}
}

// policyTxData is the data of an escrow / multisig policy change of self: no
// key.
func policyTxData(self common.Address, escrowDelay int64, multiSignNumber uint8, multiSignAddresses [][common.AddressLength]byte) transactionsDefinition.TxData {
	return transactionsDefinition.TxData{
		Recipient:               self,
		Amount:                  0,
		OptData:                 []byte{},
		Pubkey:                  common.PubKey{},
		EscrowTransactionsDelay: escrowDelay,
		MultiSignNumber:         multiSignNumber,
		MultiSignAddresses:      multiSignAddresses,
	}
}

// registerKeyTransaction is the "Register key" button: it asks the node
// (call) which keys and commitments w's identity has and the account's record,
// plans the one key registration that can work now (keyactions.RegisterKey:
// the opening of an unopened account - with the second key while the primary
// is paused, without the recovery commitment from an escrow/multisig account
// -, the committed spare's own registration, or a vouched one) and builds it.
// The transaction is hashed, not signed: sign it in act.SignPrimary.
func registerKeyTransaction(w *wallet.Wallet, call func([]byte) []byte, primaryPaused, secondaryPaused bool) (keyactions.Action, transactionsDefinition.Transaction, error) {
	return keyTransaction(w, call, func(keys wallet.RegisteredKeys, acct []byte) (keyactions.Action, error) {
		policy, err := keyactions.PolicyAccount(acct, w.MainAddress)
		if err != nil {
			return keyactions.Action{}, err
		}
		return keyactions.RegisterKey(w, keys, policy, primaryPaused, secondaryPaused)
	})
}

// recoveryCommitmentTransaction is the "Set recovery commitment" button: the
// commitment change that gives an opened account of a phrase wallet the
// recovery commitment its opening could not carry
// (keyactions.SetRecoveryCommitment; from a policy account it pays the hold).
func recoveryCommitmentTransaction(w *wallet.Wallet, call func([]byte) []byte, primaryPaused, secondaryPaused bool) (keyactions.Action, transactionsDefinition.Transaction, error) {
	return keyTransaction(w, call, func(keys wallet.RegisteredKeys, _ []byte) (keyactions.Action, error) {
		// One commitment change at a time (final fix wave C5).
		h, pendErr := keyactions.PendingCommitmentChange(call(append([]byte("PEND"), w.MainAddress.GetBytes()...)), w.MainAddress)
		if pendErr != nil {
			return keyactions.Action{}, pendErr
		}
		if h != "" {
			return keyactions.Action{}, fmt.Errorf("%s", keyactions.PendingCommitmentRefusal(h))
		}
		return keyactions.SetRecoveryCommitment(w, keys, primaryPaused, secondaryPaused)
	})
}

func keyTransaction(w *wallet.Wallet, call func([]byte) []byte, plan func(wallet.RegisteredKeys, []byte) (keyactions.Action, error)) (keyactions.Action, transactionsDefinition.Transaction, error) {
	keys, err := wallet.ParsePUBA(call(keyactions.PUBARequest(w)))
	if err != nil {
		return keyactions.Action{}, transactionsDefinition.Transaction{}, fmt.Errorf("the node did not say which keys are registered - try again")
	}
	acct := call(append([]byte("ACCT"), w.MainAddress.GetBytes()...))
	act, err := plan(keys, acct)
	if err != nil {
		return keyactions.Action{}, transactionsDefinition.Transaction{}, err
	}
	var st statistics.Stats
	if err := common.Unmarshal(call([]byte("STAT")), common.StatDBPrefix, &st); err != nil {
		return keyactions.Action{}, transactionsDefinition.Transaction{}, fmt.Errorf("can not unmarshal statistics: %w", err)
	}
	tx, err := keyactions.Build(w, act, keys, st.Height, acct)
	if err != nil {
		return keyactions.Action{}, transactionsDefinition.Transaction{}, err
	}
	return act, tx, nil
}

// restoreSchemeWarning is what the Qt restore-from-phrase says when the
// chain's schemes are not the defaults: an address is the identity of the
// keys of the schemes in force when the wallet was created, so a phrase
// restored under other schemes gives another address (as the CLI generator
// warns). Empty when the schemes are the defaults.
func restoreSchemeWarning(sigName, sigName2 string) string {
	def1, def2 := oqs.NewConfigEnc1().SigName, oqs.NewConfigEnc2().SigName
	if sigName == def1 && sigName2 == def2 {
		return ""
	}
	return fmt.Sprintf("WARNING: the chain's signature schemes (%s / %s) are not the defaults (%s / %s). An address is the "+
		"identity of the keys of the schemes in force when the wallet was created: a wallet created before a scheme change "+
		"has ANOTHER address than the one restored now, and restoring its phrase cannot reproduce it. Restore the wallet FILE "+
		"for that address (it keeps the identity keys).", sigName, sigName2, def1, def2)
}

// keyStatusMessage is the warning shown after a wallet load about the
// identity's keys on chain (PUBA reply keys, parse error err of wallet w):
// empty when nothing needs doing. A key the chain lacks is mentioned only when
// it is not covered: the committed spare in force (or pending) stays
// unpublished on purpose until it is needed, so a normally opened account
// hears nothing about it.
func keyStatusMessage(w *wallet.Wallet, keys wallet.RegisteredKeys, err error) string {
	if err != nil {
		return "The node did not say which keys of this wallet are registered: " + err.Error()
	}
	if keyactions.Unopened(keys) {
		return "This account is not open yet: fund its address, then press \"Register key\" on the Send tab to open it."
	}
	var zero [common.AddressLength]byte
	committed := func(a common.Address) bool {
		return a.ByteValue != zero && (keys.SpareCommit.ByteValue == a.ByteValue || keys.SparePending.ByteValue == a.ByteValue)
	}
	var missing []string
	if !keys.HasKey(w.Account1.Address.ByteValue, true) && !committed(w.Account1.Address) {
		missing = append(missing, fmt.Sprintf("the primary key (%s)", common.SigName()))
	}
	if !keys.HasKey(w.Account2.Address.ByteValue, false) && !committed(w.Account2.Address) {
		missing = append(missing, fmt.Sprintf("the secondary key (%s)", common.SigName2()))
	}
	msg := ""
	if len(missing) > 0 {
		msg = "Not registered on chain: " + strings.Join(missing, " and ") + ". Press \"Register key\" on the Send tab to register it."
	}
	if keyactions.NeedsRecoveryCommitment(w, keys) {
		if msg != "" {
			msg += "\n\n"
		}
		msg += "This account has no recovery commitment. Press \"Set recovery commitment\" on the Send tab to set it from your recovery phrase."
	}
	return msg
}

// policyCancelTransaction is the "Cancel pending policy" button: it reads
// w's account from the node (call) and, while a policy is pending, builds the
// cancel (keyactions.PolicyCancel) - hashed, not signed - with the pending
// policy it cancels.
func policyCancelTransaction(w *wallet.Wallet, call func([]byte) []byte) (transactionsDefinition.Transaction, *keyactions.PendingPolicy, error) {
	var acc account.Account
	if err := acc.ReadReply(call(append([]byte("ACCT"), w.MainAddress.GetBytes()...))); err != nil {
		return transactionsDefinition.Transaction{}, nil, fmt.Errorf("the node did not answer with the account - try again")
	}
	p := keyactions.PendingPolicyOf(acc)
	if p == nil {
		return transactionsDefinition.Transaction{}, nil, fmt.Errorf("this account has no pending policy to cancel")
	}
	var st statistics.Stats
	if err := common.Unmarshal(call([]byte("STAT")), common.StatDBPrefix, &st); err != nil {
		return transactionsDefinition.Transaction{}, nil, fmt.Errorf("can not unmarshal statistics: %w", err)
	}
	tx, err := keyactions.PolicyCancel(w.MainAddress, st.Height, keyactions.DefaultGasPrice)
	if err != nil {
		return transactionsDefinition.Transaction{}, nil, err
	}
	return tx, p, nil
}

// cancelTransaction is the "Cancel tx with Hash" button. The node (call)
// drops a transaction that waits in its pool and answers with a text, returned
// as is. A held escrow transfer is chain state: the node only asks for a
// cancellation transaction, returned here hashed, not signed; sign and send it.
func cancelTransaction(w *wallet.Wallet, call func([]byte) []byte, hashHex string) (*transactionsDefinition.Transaction, string, error) {
	h, err := hex.DecodeString(strings.TrimPrefix(strings.TrimSpace(hashHex), "0x"))
	if err != nil || len(h) != common.HashLength {
		return nil, "", fmt.Errorf("a transaction hash is %d hex digits", 2*common.HashLength)
	}
	// Name the account being cancelled for; without it the node checks
	// ownership against the wallet it mines with.
	reply := string(call(append(append([]byte("CNCL"), w.MainAddress.GetBytes()...), h...)))
	if reply != "escrow cancellation transaction required" {
		return nil, reply, nil
	}
	var st statistics.Stats
	if err := common.Unmarshal(call([]byte("STAT")), common.StatDBPrefix, &st); err != nil {
		return nil, "", fmt.Errorf("can not unmarshal statistics: %w", err)
	}
	tx, err := keyactions.EscrowCancel(w.MainAddress, common.GetHashFromBytes(h), st.Height, keyactions.DefaultGasPrice)
	if err != nil {
		return nil, "", err
	}
	return &tx, "", nil
}

// pendingPolicyText is the account page's line about a pending policy, ""
// when none waits.
func pendingPolicyText(acc account.Account) string {
	if p := keyactions.PendingPolicyOf(acc); p != nil {
		return p.Note
	}
	return ""
}

// stakingDetailsText lists the staking positions for the account page: per
// delegated account the stake, the operator with a recorded change, and
// whose each lock is.
func stakingDetailsText(positions []keyactions.StakePosition) string {
	txt := ""
	for _, p := range positions {
		txt += fmt.Sprintf("Delegated Address: %v\n", p.DelegatedAddress)
		txt += fmt.Sprintf("Staked: %v = %v\n", p.DelegatedAccount, account.Int64toFloat64(p.Staked))
		txt += fmt.Sprintf("Rewards: %v = %v\n", p.DelegatedAccount, account.Int64toFloat64(p.Rewards))
		if p.OperatorNote != "" {
			txt += p.OperatorNote + "\n"
		}
		for _, l := range p.Locks {
			who := "your own lock"
			if !l.Own {
				who = l.Note
			}
			txt += fmt.Sprintf("Locked %.8f QWD, fully released at block %d - %s\n", l.RemainingQWD, l.ReleasedAt, who)
		}
	}
	return txt
}

// submitSignedGUI signs tx in the given slot, submits it and returns what to
// show: ok and the hash, or the node's refusal as is.
func submitSignedGUI(tx *transactionsDefinition.Transaction, primary bool, ok string) string {
	if err := signTxForNode(tx, primary); err != nil {
		return fmt.Sprint(err)
	}
	msg, err := transactionServices.GenerateTransactionMsg([]transactionsDefinition.Transaction{*tx}, []byte("tx"), [2]byte{'T', 'T'})
	if err != nil {
		return fmt.Sprint(err)
	}
	if err := clientrpc.TransactionAccepted(nodeCall(append([]byte("TRAN"), msg.GetBytes()...))); err != nil {
		text, _ := keyactions.SubmitFailure(err) // whether sending again is safe (COORD-04)
		return text
	}
	return ok + "\nTx Hash: " + tx.Hash.GetHex()
}
