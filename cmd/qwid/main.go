// Command qwid is a terminal wallet for a server without a screen: balance,
// transfers, staking, reward withdrawal, multisig approvals, contracts and the
// node's scheme vote, signed with a local wallet and sent to the node over RPC.
// Every transaction is shown with its fee and sent only after "y" (or -yes).
package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/cmd/qwid/answers"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/keyactions"
	"github.com/qwid-org/qwid-node/logger"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
	"golang.org/x/crypto/ssh/terminal"
)

func main() {
	logger.InitLogger()
	os.Stdout = answers.Stdout
	defer logger.CloseLogger()
	r, err := parseArgs(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		fmt.Fprintln(os.Stderr, usageText)
		os.Exit(2)
	}
	// The contract is compiled and its arguments are read before a password
	// is asked for.
	if err := r.prepareContract(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	oqs.RequireLibraryVersion()
	oqs.StopProcessOnKnownAnswerFailure()
	if err := run(r); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(exitStatus(err))
	}
}

// unknownOutcome is a transaction that was sent and may still be included:
// sending another in its place could pay twice.
type unknownOutcome struct{ text string }

func (e unknownOutcome) Error() string { return e.text }

// apiSays is a transaction sent to a public API, which says it came to nothing.
// The API may be lying and pass it on later, so it is no refusal a script may
// answer with another transaction (exit status 3, never 1).
type apiSays struct{ text string }

func (e apiSays) Error() string { return e.text }

func exitStatus(err error) int {
	var u unknownOutcome
	var s apiSays
	if errors.As(err, &u) || errors.As(err, &s) {
		return 3
	}
	return 1
}

func run(r request) error {
	var c chain = node{r.node}
	if r.api != "" {
		c = newAPI(r)
	}
	sig1, sig2, err := c.connect()
	if err != nil {
		return err
	}
	if r.cmd == "read" {
		// Free and without a password, but for a node that has no CVEW.
		res, err := whileBusy(func() (callResult, error) { return c.read(r.contract, r.code.data) })
		if r.api != "" || !errors.Is(err, errNotOffered) {
			return showRead(r, res, err)
		}
	}
	pass, err := password(r)
	if err != nil {
		return err
	}
	wallet.InitActiveWallet(r.wallet, pass, sig1, sig2) // zeroes pass; exits on a wrong password
	w := wallet.GetActiveWallet()
	defer w.Wipe()
	tag, _ := common.ChainTag()
	fmt.Printf("wallet %d: %s\nnetwork: chain ID %d, tag %x\n", r.wallet, common.AddressForCopy(w.MainAddress.ByteValue), common.GetChainID(), tag[:8])
	switch r.cmd {
	case "balance":
		return balance(c, w)
	case "vote":
		return vote(r, w, sig1, sig2)
	case "register":
		return register(r, c, w)
	case "read":
		res, err := signedRead(w, r.contract, r.code.data)
		return showRead(r, res, err)
	default:
		return transact(r, c, w)
	}
}

// chainTag fetches the node's network tag (and chain ID), a few tries while
// the connection comes up.
func chainTag() error {
	var err error
	for i := 0; i < 10; i++ {
		if err = clientrpc.EnsureChainTag(); err == nil {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return err
}

// installSchemes takes the node's two schemes (after their known answers)
// and the chain parameters ENCR carries.
func installSchemes() (string, string, error) {
	reply := clientrpc.Call(common.BytesToLenAndBytes([]byte("ENCR")))
	enc1b, left, err := common.BytesWithLenToBytes(reply)
	if err != nil {
		return "", "", fmt.Errorf("%q", reply)
	}
	enc2b, left, err := common.BytesWithLenToBytes(left)
	if err != nil {
		return "", "", err
	}
	enc1, err := blocks.FromBytesToEncryptionConfig(enc1b, true)
	if err != nil {
		return "", "", err
	}
	enc2, err := blocks.FromBytesToEncryptionConfig(enc2b, false)
	if err != nil {
		return "", "", err
	}
	if err := oqs.EnsureSchemesInForce(enc1.SigName, enc2.SigName); err != nil {
		return "", "", err
	}
	common.SetEncryption(enc1.SigName, enc1.PubKeyLength, enc1.PrivateKeyLength, enc1.SignatureLength, enc1.IsPaused, true)
	common.SetEncryption(enc2.SigName, enc2.PubKeyLength, enc2.PrivateKeyLength, enc2.SignatureLength, enc2.IsPaused, false)
	if err := common.ApplyChainParams(left); err != nil {
		return "", "", err
	}
	return enc1.SigName, enc2.SigName, nil
}

func password(r request) ([]byte, error) {
	if r.passwordFile != "" {
		return readPasswordFile(r.passwordFile)
	}
	fmt.Printf("Password for wallet %d: ", r.wallet)
	defer fmt.Println()
	if terminal.IsTerminal(0) {
		return terminal.ReadPassword(0)
	}
	line, err := bufio.NewReader(os.Stdin).ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return nil, err
	}
	return bytes.TrimRight(line, "\r\n"), nil
}

// readPasswordFile reads a password from a regular file no one but its
// owner may read or write, one trailing newline stripped (the node's rule,
// HOSTSUPPLY-15).
func readPasswordFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("password file %s is not a regular file", path)
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("password file %s has mode %v: no one but its owner may read or write it (chmod 600)", path, fi.Mode().Perm())
	}
	b, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b, []byte("\n")), nil
}

func signedCall(w *wallet.Wallet, line []byte) []byte {
	return clientrpc.Call(clientrpc.SignRequest(w, line))
}

// query is a read the node answers without a signature (STAT, PUBA, ACCS,
// VALS, DETS, TRAN): it works for a wallet the node neither holds nor knows -
// an unopened account - and against a node on another machine.
func query(line []byte) []byte {
	return clientrpc.Call(common.BytesToLenAndBytes(line))
}

// accountReply is the node's account record of addr (an ACCT reply), read
// through DETS, which needs no signature.
func accountReply(addr common.Address) ([]byte, error) {
	r := query(append([]byte("DETS"), addr.GetBytes()...))
	if len(r) < 2 || string(r[:2]) != "AC" {
		return nil, fmt.Errorf("the node did not answer the account: %q", r)
	}
	return r[2:], nil
}

func height() (int64, error) {
	st := &statistics.Stats{} // only the node's reply is read
	if err := common.Unmarshal(query([]byte("STAT")), common.StatDBPrefix, &st); err != nil {
		return 0, fmt.Errorf("cannot read the node's height: %w", err)
	}
	return st.Height, nil
}

func qwdText(units int64) string {
	return fmt.Sprintf("%.8f QWD", account.Int64toFloat64(units))
}

func balance(c chain, w *wallet.Wallet) error {
	h, err := c.height()
	if err != nil {
		return err
	}
	acc, err := c.account(w.MainAddress)
	if err != nil {
		return err
	}
	fmt.Printf("height %d\nliquid balance: %s\n", h, qwdText(acc.Balance))
	if acc.PolicyInForce() {
		fmt.Printf("policy: escrow %d blocks, multisig %d of %d\n", acc.TransactionDelay, acc.MultiSignNumber, len(acc.MultiSignAddresses))
	}
	positions, err := c.positions(w.MainAddress, h)
	if err != nil {
		return fmt.Errorf("cannot read staking positions: %w", err)
	}
	if len(positions) == 0 {
		fmt.Println("staking: none")
	}
	for _, p := range positions {
		fmt.Printf("delegated account %d: staked %s, rewards %s, locked %s\n", p.DelegatedAccount, qwdText(p.Staked), qwdText(p.Rewards), qwdText(p.Locked))
		if p.OperatorNote != "" {
			fmt.Println("  ", p.OperatorNote)
		}
	}
	return nil
}

// describe is what the user approves.
func describe(r request, tx transactionsDefinition.Transaction) string {
	var b strings.Builder
	switch r.cmd {
	case "send":
		fmt.Fprintf(&b, "send %s to %s", qwdText(r.amount), common.AddressForCopy(r.to.ByteValue))
	case "stake":
		fmt.Fprintf(&b, "stake %s in delegated account %d", qwdText(r.amount), r.account)
		if r.operator {
			b.WriteString(" (intend to be its operator)")
		}
	case "unstake":
		fmt.Fprintf(&b, "unstake %s from delegated account %d", qwdText(r.amount), r.account)
	case "withdraw":
		fmt.Fprintf(&b, "withdraw %s of rewards from delegated account %d", qwdText(r.amount), r.account)
	case "approve":
		fmt.Fprintf(&b, "approve multisig transfer %s to %s", r.msigTx.GetHex(), common.AddressForCopy(r.to.ByteValue))
	}
	if r.runsContract() {
		b.WriteString(describeContract(r, tx))
	}
	fmt.Fprintf(&b, "\nfee: %s (gas price %d x %d gas)", qwdText(tx.GasPrice*tx.GasUsage), tx.GasPrice, tx.GasUsage)
	if r.runsContract() {
		b.WriteString("\nthe whole fee is paid whatever the contract uses, also when it fails: unused gas is not refunded")
	}
	return b.String()
}

func confirm(r request, what string) bool {
	fmt.Println(what)
	if r.yes {
		return true
	}
	fmt.Print("Send? [y/N] ")
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	return strings.TrimSpace(strings.ToLower(line)) == "y"
}

// unseenFeeRefusal is for -yes with an API: what it says of the gas and of the
// account's policy raises the fee, and nobody is there to see it.
func unseenFeeRefusal(r request, tx transactionsDefinition.Transaction, estimate int64) error {
	if r.api == "" || !r.yes || tx.GasPrice*tx.GasUsage <= 10*estimate {
		return nil
	}
	return fmt.Errorf("the fee would be %s, over ten times the usual %s, on the word of the API: run it without -yes and look at the fee",
		qwdText(tx.GasPrice*tx.GasUsage), qwdText(estimate))
}

func transact(r request, c chain, w *wallet.Wallet) error {
	tx, err := buildTx(r, w.MainAddress)
	if err != nil {
		return err
	}
	signPrimary := !common.IsPaused()
	keys, err := c.keys(w)
	if err != nil {
		return err
	}
	signingPaused := (signPrimary && common.IsPaused()) || (!signPrimary && common.IsPaused2())
	if refusal := wallet.SendRefusal(keys, false, false, signingPaused, nil, false, tx.WalletShape()); refusal != "" {
		return errors.New(refusal)
	}
	if tx.Height, err = c.height(); err != nil {
		return err
	}
	tx.GasUsage = tx.GasUsageEstimate()
	// An escrow or multisig sender pays for the pool slot (F-POOL-01).
	acc, err := c.account(w.MainAddress)
	if err != nil {
		return err
	}
	estimate := max(tx.GasUsage, r.gas) * r.gasPrice
	if r.runsContract() {
		if err := contractGas(r, &tx, acc, c.simulate); err != nil {
			return err
		}
	} else if err := transactionsDefinition.ApplyHoldFeeFromAccount(&tx, acc.ReplyBytes()); err != nil {
		return err
	}
	if err := unseenFeeRefusal(r, tx, estimate); err != nil {
		return err
	}
	if err := tx.CalcHashAndSet(); err != nil {
		return err
	}
	if !confirm(r, describe(r, tx)+heightNote(r, tx)) {
		return errors.New("not sent")
	}
	if err := tx.SignTx(w, signPrimary); err != nil {
		return err
	}
	err = c.submit(tx)
	if r.runsContract() && !r.noWait {
		return awaitExecution(r, tx, err, c.status)
	}
	if err != nil {
		return err
	}
	if tx.TxData.Amount > 0 && acc.PolicyInForce() {
		fmt.Println("this account has a policy: the transfer waits in the pool until its delay ends or it is approved")
	}
	return nil
}

func vote(r request, w *wallet.Wallet, sig1, sig2 string) error {
	payload, err := votePayload(r.voteAction, r.scheme, sig1, sig2)
	if err != nil {
		return err
	}
	what := fmt.Sprintf("vote: %s", r.voteAction)
	if r.scheme != "" {
		what += " with " + r.scheme
	}
	if !confirm(r, what+"\n(the node carries this vote in every nonce until you change it)") {
		return errors.New("not sent")
	}
	reply := signedCall(w, append(append([]byte("VOTE"), w.MainAddress.GetBytes()...), payload...))
	if string(reply) != "Voting for new encryption is successful" {
		return fmt.Errorf("vote refused: %s", reply)
	}
	fmt.Println(string(reply))
	return nil
}

func setsCommitment(k keyactions.Kind) bool {
	return k == keyactions.Opening || k == keyactions.CommitmentChange
}

// dropRecoveryCommitment leaves the recovery commitment out of a registration
// made on the word of an API. The wallet knows only its first one; an account
// that was recovered has published the secret behind it, the chain would take it
// again, and whoever read the secret could take the account. Without it the
// chain keeps the commitment in force.
func dropRecoveryCommitment(act keyactions.Action) keyactions.Action {
	act.OptData = act.OptData[:common.AddressLength]
	act.Note = "Opens the account with this key and names your other key as the spare. It sets NO recovery commitment, so your recovery " +
		"phrase cannot replace a lost or broken key yet: set one through a node of your own (web wallet, \"Set recovery commitment\"). Fee only."
	return act
}

// commitmentRefusal is for a registration that changes an account's commitments
// although the API may be lying about them: not for a wallet whose keys are not
// the ones its address was made of, whose account was therefore opened long
// ago, and not with nobody there to answer.
func commitmentRefusal(r request, w *wallet.Wallet, k keyactions.Kind) error {
	if r.api == "" || !setsCommitment(k) {
		return nil
	}
	if made := common.IdentityAddress(w.Account1.Address, w.Account2.Address); made.ByteValue != w.MainAddress.ByteValue {
		return errors.New("this wallet's keys have been replaced since its account was made, yet the API says the account has no commitment: register it through a node of your own (-node)")
	}
	if r.yes {
		return errors.New("over an API this registration needs your answer, since it sets the account's spare key: run it without -yes")
	}
	return nil
}

// register sends what the web UI's "Register key" sends (keyactions.RegisterKey):
// the opening of an unopened account, the committed spare's own registration,
// or a vouched registration of the key the chain lacks.
func register(r request, c chain, w *wallet.Wallet) error {
	keys, err := c.keys(w)
	if err != nil {
		return fmt.Errorf("it is not known which keys are registered - try again: %w", err)
	}
	acc, err := c.account(w.MainAddress)
	if err != nil {
		return err
	}
	act, err := keyactions.RegisterKey(w, keys, acc.PolicyInForce(), common.IsPaused(), common.IsPaused2())
	if err != nil {
		return fmt.Errorf("nothing to register: %w", err)
	}
	if err := commitmentRefusal(r, w, act.Kind); err != nil {
		return err
	}
	withoutRecovery := r.api != "" && setsCommitment(act.Kind)
	if withoutRecovery {
		act = dropRecoveryCommitment(act)
	}
	act.GasPrice = r.gasPrice
	h, err := c.height()
	if err != nil {
		return err
	}
	tx, err := keyactions.Build(w, act, keys, h, acc.ReplyBytes())
	if err != nil {
		return err
	}
	if err := unseenFeeRefusal(r, tx, tx.GasUsageEstimate()*r.gasPrice); err != nil {
		return err
	}
	what := fmt.Sprintf("%s of key %s\n%s\nfee: %s (gas price %d x %d gas)", act.Kind, common.KeyIDText(act.Key.Address.ByteValue),
		act.Note, qwdText(tx.GasPrice*tx.GasUsage), tx.GasPrice, tx.GasUsage)
	if withoutRecovery {
		what += "\nThe API says that this account is not open yet. Go on only if you have not opened it: on an open account this" +
			"\ncancels a recovery commitment less than a week old and sets the spare key back to the wallet's first one."
	}
	if !confirm(r, what+heightNote(r, tx)) {
		return errors.New("not sent")
	}
	if err := tx.SignTx(w, act.SignPrimary); err != nil {
		return err
	}
	return c.submit(tx)
}

func submitToNode(tx transactionsDefinition.Transaction) error {
	msg, err := transactionServices.GenerateTransactionMsg([]transactionsDefinition.Transaction{tx}, []byte("tx"), [2]byte{'T', 'T'})
	if err != nil {
		return err
	}
	if err := clientrpc.SubmitTransaction(common.BytesToLenAndBytes(append([]byte("TRAN"), msg.GetBytes()...))); err != nil {
		text, refused := keyactions.SubmitFailure(err)
		if !refused {
			return unknownOutcome{fmt.Sprintf("transaction %s: %s", tx.Hash.GetHex(), text)}
		}
		return errors.New(text)
	}
	fmt.Println("sent:", tx.Hash.GetHex())
	return nil
}
