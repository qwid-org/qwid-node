package qtwidgets

import (
	"fmt"
	"strings"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/keyactions"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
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
		return keyactions.RegisterKey(w, keys, keyactions.PolicyAccount(acct, w.MainAddress), primaryPaused, secondaryPaused)
	})
}

// recoveryCommitmentTransaction is the "Set recovery commitment" button: the
// commitment change that gives an opened account of a phrase wallet the
// recovery commitment its opening could not carry
// (keyactions.SetRecoveryCommitment; from a policy account it pays the hold).
func recoveryCommitmentTransaction(w *wallet.Wallet, call func([]byte) []byte, primaryPaused, secondaryPaused bool) (keyactions.Action, transactionsDefinition.Transaction, error) {
	return keyTransaction(w, call, func(keys wallet.RegisteredKeys, _ []byte) (keyactions.Action, error) {
		// One commitment change at a time (final fix wave C5).
		if h, ok := keyactions.PendingCommitmentChange(call(append([]byte("PEND"), w.MainAddress.GetBytes()...)), w.MainAddress); ok {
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
