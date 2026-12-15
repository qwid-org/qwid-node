// recoverKey runs hash-only key recovery (CLAUDE.md "Recovery commitment"):
//
//	recoverKey prepare -wallet N [-node IP]          print bind data for identity wallet N
//	recoverKey bind -wallet P -data HEX -max-bind-spend Q [-node IP] [-max-gas-price M]
//	                                                 send the bind from payer wallet P: signed
//	                                                 in advance at doubling prices up to M,
//	                                                 every copy together costing at most Q QWD,
//	                                                 sent until it is on chain - held until a
//	                                                 new bind epoch can start when the window
//	                                                 of the commitment's epoch closed (KEYS-12)
//	recoverKey reveal -wallet N [-node IP] [-gas-price P] [-max-gas-price M]
//	                                                 send the reveal (after the bind matured);
//	                                                 while it waits it is signed again at a
//	                                                 doubling price, up to M and the balance
//
// Every command takes [-genesis PATH]: the genesis.json whose ChainTag is used
// when the node does not answer CHTG (default ~/.qwid/genesis/config/genesis.json).
// Such a tag only serves prepare: bind and reveal send nothing until the node
// answers the same tag.
package main

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/genesis"
	"github.com/qwid-org/qwid-node/keyactions"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/recoveryplan"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
	"golang.org/x/crypto/ssh/terminal"
)

func main() {
	logger.InitLogger()
	defer logger.CloseLogger()
	// Stage 3E section 6: the version gate; the schemes the node's ENCR
	// names are checked when its answer arrives, and any known-answer
	// failure stops this tool.
	oqs.RequireLibraryVersion()
	oqs.StopProcessOnKnownAnswerFailure()
	if len(os.Args) < 2 {
		usage()
	}
	fs := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	num := fs.Int("wallet", -1, "wallet number")
	data := fs.String("data", "", "bind data hex (bind only)")
	node := fs.String("node", "127.0.0.1", "node IP")
	gasPrice := fs.Int64("gas-price", common.RecoveryRevealGasPrice, "starting gas price of the reveal (reveal only)")
	maxGasPrice := fs.Int64("max-gas-price", common.MaxGasPrice, "highest gas price the bind and the reveal are signed at")
	maxBindSpend := fs.String("max-bind-spend", "", "most all signed copies of the bind may cost together, in QWD (bind only, required)")
	genesisPath := fs.String("genesis", defaultGenesisPath(), "genesis.json to take the network tag from when the node does not answer")
	_ = fs.Parse(os.Args[2:])
	if *num < 0 || *num > 255 {
		usage()
	}
	for _, err := range []error{checkGasPrice("-gas-price", *gasPrice), checkGasPrice("-max-gas-price", *maxGasPrice)} {
		if err != nil {
			fmt.Println("error:", err)
			os.Exit(2)
		}
	}
	if *maxGasPrice < *gasPrice {
		fmt.Println("error: -max-gas-price is below -gas-price")
		os.Exit(2)
	}
	spend, err := bindSpend(*maxBindSpend)
	if err != nil {
		fmt.Println("error: -max-bind-spend:", err)
		os.Exit(2)
	}
	defaultSchemes = []string{common.SigName(), common.SigName2()} // before the chain's are installed
	go clientrpc.ConnectRPC(*node)
	time.Sleep(time.Second)
	source, err := resolveChainTag(clientrpc.EnsureChainTag, *genesisPath)
	if err != nil {
		fmt.Println("error:", err)
		os.Exit(1)
	}
	tag, _ := common.ChainTag()
	fmt.Printf("network tag %x (from %s)\n", tag, source)
	w := loadWallet(uint8(*num))
	switch os.Args[1] {
	case "prepare":
		err = prepare(w, *gasPrice, *maxGasPrice)
	case "bind":
		var l *recoveryplan.BindLadder
		if l, err = signBind(w, *data, *maxGasPrice, spend); err == nil && l != nil {
			w.Wipe() // the copies are signed: no key stays in memory while they wait
			err = sendBind(l)
		}
	case "reveal":
		err = reveal(w, *gasPrice, *maxGasPrice)
	default:
		w.Wipe()
		usage()
	}
	w.Wipe() // the reveal's polling ended: nothing signs any more (G7, review F4 d)
	if err != nil {
		fmt.Println("error:", err)
		os.Exit(1)
	}
}

// resolveChainTag sets this process's ChainTag (stage 2A) from the node
// (fetch, clientrpc.EnsureChainTag) or, when the node does not answer, from
// the genesis.json at genesisPath. It returns the source used: "node" or
// "genesis file <path>, unconfirmed by the node". A file tag serves prepare,
// which sends nothing; signAndSend sends only once the node confirmed it.
func resolveChainTag(fetch func() error, genesisPath string) (string, error) {
	nodeErr := fetch()
	if nodeErr == nil {
		return "node", nil
	}
	tag, err := genesis.ChainTagFromFile(genesisPath)
	if err != nil {
		return "", fmt.Errorf("no network tag: the node did not give one (%v) and genesis file %s: %w", nodeErr, genesisPath, err)
	}
	if err := common.SetChainTag(tag); err != nil {
		return "", err
	}
	// Unconfirmed: the node is asked again before anything is sent
	// (signAndSend), and nothing goes out unless it answers this tag.
	clientrpc.MarkChainTagUnconfirmed()
	return "genesis file " + genesisPath + ", unconfirmed by the node", nil
}

func defaultGenesisPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".qwid", "genesis", "config", "genesis.json")
	}
	return filepath.Join(home, ".qwid", "genesis", "config", "genesis.json")
}

func usage() {
	fmt.Println("usage: recoverKey prepare|bind|reveal -wallet N [-data HEX] [-max-bind-spend QWD] [-node IP] [-gas-price P] [-max-gas-price M] [-genesis PATH]")
	os.Exit(2)
}

func noWallet(cmd string, arg []byte) []byte {
	return clientrpc.Call(common.BytesToLenAndBytes(append([]byte(cmd), arg...)))
}

func loadWallet(n uint8) *wallet.Wallet {
	reply := noWallet("ENCR", nil)
	enc1b, left, err := common.BytesWithLenToBytes(reply)
	if err != nil {
		logger.GetLogger().Fatal("cannot read encryption from node: ", err)
	}
	enc2b, _, err := common.BytesWithLenToBytes(left)
	if err != nil {
		logger.GetLogger().Fatal(err)
	}
	enc1, err := blocks.FromBytesToEncryptionConfig(enc1b, true)
	if err != nil {
		logger.GetLogger().Fatal(err)
	}
	enc2, err := blocks.FromBytesToEncryptionConfig(enc2b, false)
	if err != nil {
		logger.GetLogger().Fatal(err)
	}
	oqs.RequireKnownAnswers(enc1.SigName, enc2.SigName) // before either is installed
	common.SetEncryption(enc1.SigName, enc1.PubKeyLength, enc1.PrivateKeyLength, enc1.SignatureLength, enc1.IsPaused, true)
	common.SetEncryption(enc2.SigName, enc2.PubKeyLength, enc2.PrivateKeyLength, enc2.SignatureLength, enc2.IsPaused, false)
	fmt.Printf("Password for wallet %d: ", n)
	pass, err := readPassword()
	fmt.Println()
	if err != nil {
		logger.GetLogger().Fatal(err)
	}
	wallet.InitActiveWallet(n, pass, enc1.SigName, enc2.SigName) // zeroes pass
	return wallet.GetActiveWallet()
}

// readPassword reads without echo from a terminal, or one line from a pipe
// (scripted runs, where there is no terminal to read from).
func readPassword() ([]byte, error) {
	if terminal.IsTerminal(0) {
		return terminal.ReadPassword(0)
	}
	line, err := bufio.NewReader(os.Stdin).ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return nil, err
	}
	return bytes.TrimRight(line, "\r\n"), nil
}

// keysOf asks the node about w's identity and whether any of w's keys or
// identity keys is bound to another identity (a reveal into one, or with one,
// could never apply).
func keysOf(w *wallet.Wallet) (wallet.RegisteredKeys, error) {
	// The identity keys too: an address reveal with an old key bound
	// elsewhere never applies (final review C1). PUBA answers for 4 ids.
	return wallet.ParsePUBA(noWallet("PUBA", wallet.PUBAPayload(w.MainAddress, w.Account1.PublicKey.Address, w.Account2.PublicKey.Address,
		w.IdentityKeys[0], w.IdentityKeys[1])))
}

func prepare(w *wallet.Wallet, gasPrice, maxGasPrice int64) error {
	keys, err := keysOf(w)
	if err != nil {
		return err
	}
	next, err := nextBlock(noWallet)
	if err != nil {
		return err
	}
	p, st, err := recoveryplan.Prepare(w, keys, common.IsPaused(), defaultSchemes, noWallet, next)
	if err != nil {
		return err
	}
	v := st.Verdict(p.Commit, next)
	fmt.Println("identity:", common.AddressForCopy(w.MainAddress.ByteValue))
	fmt.Println("bind:", st.Describe(v, p.Commit, next))
	switch v {
	case recoveryplan.BindNotInForce, recoveryplan.BindBurned:
		return errors.New("nothing to bind now")
	case recoveryplan.BindCounts:
		fmt.Println("run 'reveal' (from that block on)")
		return nil
	}
	fmt.Println("bind data (pass to 'bind' with a funded payer wallet and the most it may spend, -max-bind-spend):")
	fmt.Println(hex.EncodeToString(p.BindData))
	if v == recoveryplan.BindHold {
		fmt.Printf("'bind' signs it now and holds it until block %d; keep it running until the bind is on chain\n", st.NextEpochAt)
	}
	fmt.Printf("then wait %d blocks after the bind is included and run 'reveal'\n", common.RecoveryBindDelayBlocks)
	tx := newTx(w.MainAddress, common.RecoveryRevealAddress, p.RevealOptData(), p.NewKey)
	fmt.Println(recoveryplan.FundingAdvice(w.MainAddress, tx.GasUsageEstimate(), gasPrice, maxGasPrice))
	return nil
}

// nextBlock is the height of the node's next block.
func nextBlock(call func(string, []byte) []byte) (int64, error) {
	st := &statistics.Stats{} // only the node's reply is read; no stats manager runs here
	if err := common.Unmarshal(call("STAT", nil), common.StatDBPrefix, &st); err != nil {
		return 0, fmt.Errorf("cannot read node height: %w", err)
	}
	return st.Height + 1, nil
}

// signBind signs the bind of dataHex, paid by payer, in advance at doubling
// gas prices up to maxGasPrice, all copies together costing at most maxSpend
// base units (recoveryplan.BindLadder, KEYS-12): stamped at
// the next block when a bind counts now, at the block a new bind epoch can start
// when the window of the commitment's epoch has closed. It signs nothing for
// a bind already on chain (nil ladder) or one that cannot count.
func signBind(payer *wallet.Wallet, dataHex string, maxGasPrice, maxSpend int64) (*recoveryplan.BindLadder, error) {
	if err := clientrpc.EnsureChainTag(); err != nil {
		return nil, fmt.Errorf("nothing sent: %w", err)
	}
	return planBind(payer, dataHex, maxGasPrice, maxSpend, noWallet)
}

// bindSpend reads -max-bind-spend: QWD, 0 when not given.
func bindSpend(s string) (int64, error) {
	if s == "" {
		return 0, nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, err
	}
	return common.CoinToBaseUnitsChecked(f)
}

// planBind is signBind once the node's tag is confirmed, asking the node
// through call.
func planBind(payer *wallet.Wallet, dataHex string, maxGasPrice, maxSpend int64, call func(string, []byte) []byte) (*recoveryplan.BindLadder, error) {
	opt, err := hex.DecodeString(dataHex)
	if err != nil {
		return nil, err
	}
	identity, tag, payload, err := transactionsDefinition.ParseRecoveryBind(opt)
	if err != nil {
		return nil, err
	}
	next, err := nextBlock(call)
	if err != nil {
		return nil, err
	}
	key := common.RecoveryBindKey(identity, tag, payload)
	st, err := recoveryplan.ReadBind(call, key, identity)
	if err != nil {
		return nil, err
	}
	// An identity with no commitment, in force or pending, opens by an
	// address reveal, whose bind has no window.
	var c common.Address
	if st.Commit != "" || st.PendingAt != 0 || st.EpochCommit != "" {
		c = common.RecoveryCommitmentOfTag(tag)
	}
	v := st.Verdict(c, next)
	// Stamped at next, never the tip: a replacement block at the tip could
	// include it while the commitment the node reports for next is still
	// pending there - its fee paid for a bind that is not stored (delta
	// review M1).
	from := next
	switch v {
	case recoveryplan.BindCounts:
		fmt.Println("already on chain:", st.Describe(v, c, next))
		return nil, nil
	case recoveryplan.BindBurned, recoveryplan.BindNotInForce:
		return nil, fmt.Errorf("nothing sent: %s", st.Describe(v, c, next))
	case recoveryplan.BindHold:
		from = st.NextEpochAt
	}
	var acc account.Account
	if err := acc.ReadReply(call("ACCT", payer.MainAddress.GetBytes())); err != nil {
		return nil, fmt.Errorf("cannot read the paying account: %w", err)
	}
	start, _ := keyactions.GasPrice("") // the wallets' default, as the web UI's bind (G7)
	primary := !common.IsPaused()
	probe := newTx(payer.MainAddress, common.RecoveryBindAddress, opt, common.PubKey{})
	gas := probe.GasUsageEstimate()
	if maxSpend <= 0 {
		// Every copy a block includes pays its fee (review L1): the user sets
		// the total, after seeing what the copies could cost without one.
		prices, total := recoveryplan.LadderPrices(gas, start, maxGasPrice, acc.Balance)
		return nil, fmt.Errorf("nothing signed: give -max-bind-spend <QWD>, the most all copies of the bind may cost together; "+
			"limited only by the paying account's balance, the bind %s", recoveryplan.LadderCost(gas, prices, total))
	}
	l, err := recoveryplan.SignBindLadder(identity, c, key, from, gas, start, maxGasPrice, min(acc.Balance, maxSpend),
		func(price, height int64) ([]byte, error) {
			tx := newTx(payer.MainAddress, common.RecoveryBindAddress, opt, common.PubKey{})
			tx.GasPrice = price
			return signed(payer, &tx, primary, height)
		})
	if err != nil {
		return nil, err
	}
	fmt.Println("bind:", st.Describe(v, c, next))
	fmt.Println(l.Plan(st, next))
	return l, nil
}

// sendBind sends the ladder's copies until the bind is on chain or can no
// longer count, polling every 5 s (at least once per block).
func sendBind(l *recoveryplan.BindLadder) error {
	for {
		pending, status, err := l.Poll(noWallet)
		if err != nil {
			return err
		}
		fmt.Println(status)
		if !pending {
			return nil
		}
		time.Sleep(5 * time.Second)
	}
}

// checkGasPrice refuses a gas price no node admits.
func checkGasPrice(flag string, p int64) error {
	if p < 1 || p > common.MaxGasPrice {
		return fmt.Errorf("%s must be between 1 and %d, got %d", flag, common.MaxGasPrice, p)
	}
	return nil
}

func reveal(w *wallet.Wallet, gasPrice, maxGasPrice int64) error {
	keys, err := keysOf(w)
	if err != nil {
		return err
	}
	next, err := nextBlock(noWallet)
	if err != nil {
		return err
	}
	p, st, err := recoveryplan.Prepare(w, keys, common.IsPaused(), defaultSchemes, noWallet, next)
	if err != nil {
		return err
	}
	// KEYS-12: no reveal is signed for a bind that cannot count; one whose
	// bind is not on chain yet waits for it (Submission.Poll checks again).
	if v := st.Verdict(p.Commit, next); v == recoveryplan.BindNotInForce || v == recoveryplan.BindBurned {
		return fmt.Errorf("the reveal was not signed: %s", st.Describe(v, p.Commit, next))
	}
	if p.AddressMode {
		fmt.Printf("opening an account that never registered a key, with its old %s key\n", p.OldScheme)
	}
	tx := newTx(w.MainAddress, common.RecoveryRevealAddress, p.RevealOptData(), p.NewKey)
	// Above gas price 1 (KEYS-12): a producer that orders by price alone
	// must not leave the reveal behind cheap traffic. The node refuses it if
	// the account cannot pay the fee.
	tx.GasPrice = gasPrice
	track := &recoveryplan.Submission{Identity: w.MainAddress, Key: p.NewKey.Address, Primary: p.SlotPrimary, Bind: p.BindKey,
		Commit: p.Commit, MaxPrice: maxGasPrice,
		Resign: func(price, height int64) (string, []byte, error) {
			t := newTx(w.MainAddress, common.RecoveryRevealAddress, p.RevealOptData(), p.NewKey)
			t.GasPrice = price
			msg, err := signed(w, &t, p.SlotPrimary, height)
			return t.Hash.GetHex(), msg, err
		}}
	return signAndSend(w, &tx, p.SlotPrimary, track)
}

func newTx(sender, recipient common.Address, opt []byte, pk common.PubKey) transactionsDefinition.Transaction {
	return transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: sender,
			SendingTime: common.GetCurrentTimeStampInSecond(), Nonce: common.RandomNonce()},
		TxData:   transactionsDefinition.TxData{Recipient: recipient, OptData: opt, Pubkey: pk},
		GasPrice: 1,
	}
}

// signAndSend signs and sends tx only for the network the node serves:
// clientrpc.EnsureChainTag first, so a tag taken from genesis.json is
// confirmed by the node (or refused: unreachable, another network) before a
// bind or a reveal - which carries the recovery secret in clear - leaves.
//
// With track (a reveal) the signed body goes to track, which polls - at
// least once per block (review F2) - and sends, signing again as it says.
func signAndSend(w *wallet.Wallet, tx *transactionsDefinition.Transaction, primary bool, track *recoveryplan.Submission) error {
	if err := clientrpc.EnsureChainTag(); err != nil {
		return fmt.Errorf("nothing sent: %w", err)
	}
	st := &statistics.Stats{} // only the node's reply is read; no stats manager runs here
	if err := common.Unmarshal(noWallet("STAT", nil), common.StatDBPrefix, &st); err != nil {
		return fmt.Errorf("cannot read node height: %w", err)
	}
	msg, err := signed(w, tx, primary, st.Height)
	if err != nil {
		return err
	}
	if track != nil {
		track.Height, track.Hash, track.Message, track.Price, track.GasUsage = tx.Height, tx.Hash.GetHex(), msg, tx.GasPrice, tx.GasUsage
		fmt.Println("Tracking recovery:", track.Hash)
		for {
			pending, status, err := track.Poll(w)
			if err != nil {
				return err
			}
			fmt.Println(status)
			if !pending {
				return nil
			}
			time.Sleep(5 * time.Second)
		}
	}
	reply := noWallet("TRAN", msg)
	if !bytes.Equal(reply, []byte("transaction sent")) {
		return fmt.Errorf("node refused: %s", reply)
	}
	fmt.Println("sent:", tx.Hash.GetHex())
	return nil
}

// signed signs tx at height with w's key of slot primary and returns its
// TRAN body.
func signed(w *wallet.Wallet, tx *transactionsDefinition.Transaction, primary bool, height int64) ([]byte, error) {
	tx.Height = height
	tx.GasUsage = tx.GasUsageEstimate()
	if err := tx.CalcHashAndSet(); err != nil {
		return nil, err
	}
	if err := tx.SignTx(w, primary); err != nil {
		return nil, err
	}
	msg, err := transactionServices.GenerateTransactionMsg([]transactionsDefinition.Transaction{*tx}, []byte("tx"), [2]byte{'T', 'T'})
	if err != nil {
		return nil, err
	}
	return msg.GetBytes(), nil
}

// defaultSchemes are the built-in schemes, captured before the chain's are
// installed: an old wallet's address may come from a key of one of them.
var defaultSchemes []string
