// recoverKey runs hash-only key recovery (CLAUDE.md "Recovery commitment"):
//
//	recoverKey prepare -wallet N [-node IP]          print bind data for identity wallet N
//	recoverKey bind -wallet P -data HEX [-node IP]   send the bind from payer wallet P
//	recoverKey reveal -wallet N [-node IP] [-gas-price P]
//	                                                 send the reveal (after the bind matured)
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
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/genesis"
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
	gasPrice := fs.Int64("gas-price", common.RecoveryRevealGasPrice, "gas price of the reveal (reveal only)")
	genesisPath := fs.String("genesis", defaultGenesisPath(), "genesis.json to take the network tag from when the node does not answer")
	_ = fs.Parse(os.Args[2:])
	if *num < 0 || *num > 255 {
		usage()
	}
	if err := checkGasPrice(*gasPrice); err != nil {
		fmt.Println("error:", err)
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
		err = prepare(w)
	case "bind":
		err = bind(w, *data)
	case "reveal":
		err = reveal(w, *gasPrice)
	default:
		usage()
	}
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
	fmt.Println("usage: recoverKey prepare|bind|reveal -wallet N [-data HEX] [-node IP] [-gas-price P] [-genesis PATH]")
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

func prepare(w *wallet.Wallet) error {
	keys, err := keysOf(w)
	if err != nil {
		return err
	}
	p, err := recoveryplan.Make(w, keys, common.IsPaused(), defaultSchemes)
	if err != nil {
		return err
	}
	fmt.Println("identity:", w.MainAddress.GetHex())
	fmt.Println("bind data (pass to 'bind' with a funded payer wallet):")
	fmt.Println(hex.EncodeToString(p.BindData))
	fmt.Printf("then wait %d blocks after the bind is included and run 'reveal'\n", common.RecoveryBindDelayBlocks)
	return nil
}

func bind(payer *wallet.Wallet, dataHex string) error {
	opt, err := hex.DecodeString(dataHex)
	if err != nil {
		return err
	}
	if _, _, _, err := transactionsDefinition.ParseRecoveryBind(opt); err != nil {
		return err
	}
	tx := newTx(payer.MainAddress, common.RecoveryBindAddress, opt, common.PubKey{})
	return signAndSend(payer, &tx, !common.IsPaused(), nil)
}

// checkGasPrice refuses a gas price no node admits.
func checkGasPrice(p int64) error {
	if p < 1 || p > common.MaxGasPrice {
		return fmt.Errorf("-gas-price must be between 1 and %d, got %d", common.MaxGasPrice, p)
	}
	return nil
}

func reveal(w *wallet.Wallet, gasPrice int64) error {
	keys, err := keysOf(w)
	if err != nil {
		return err
	}
	p, err := recoveryplan.Make(w, keys, common.IsPaused(), defaultSchemes)
	if err != nil {
		return err
	}
	if p.AddressMode {
		fmt.Printf("opening an account that never registered a key, with its old %s key\n", p.OldScheme)
	}
	tx := newTx(w.MainAddress, common.RecoveryRevealAddress, p.RevealOptData(), p.NewKey)
	// Above gas price 1 (KEYS-12): a producer that orders by price alone
	// must not leave the reveal behind cheap traffic. The node refuses it if
	// the account cannot pay the fee.
	tx.GasPrice = gasPrice
	return signAndSend(w, &tx, p.SlotPrimary, &p.BindKey)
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
func signAndSend(w *wallet.Wallet, tx *transactionsDefinition.Transaction, primary bool, bindKey *[32]byte) error {
	if err := clientrpc.EnsureChainTag(); err != nil {
		return fmt.Errorf("nothing sent: %w", err)
	}
	st := &statistics.Stats{} // only the node's reply is read; no stats manager runs here
	if err := common.Unmarshal(noWallet("STAT", nil), common.StatDBPrefix, &st); err != nil {
		return fmt.Errorf("cannot read node height: %w", err)
	}
	tx.Height = st.Height
	tx.GasUsage = tx.GasUsageEstimate()
	if err := tx.CalcHashAndSet(); err != nil {
		return err
	}
	if err := tx.SignTx(w, primary); err != nil {
		return err
	}
	msg, err := transactionServices.GenerateTransactionMsg([]transactionsDefinition.Transaction{*tx}, []byte("tx"), [2]byte{'T', 'T'})
	if err != nil {
		return err
	}
	if bindKey != nil {
		s := recoveryplan.Submission{Identity: w.MainAddress, Key: tx.TxData.Pubkey.Address, Primary: primary, Bind: *bindKey, Height: tx.Height, Hash: tx.Hash.GetHex(), Message: msg.GetBytes()}
		fmt.Println("Tracking recovery:", s.Hash)
		for {
			pending, status, err := s.Poll(w)
			if err != nil {
				return err
			}
			fmt.Println(status)
			if !pending {
				return nil
			}
			time.Sleep(10 * time.Second)
		}
	}
	reply := noWallet("TRAN", msg.GetBytes())
	if !bytes.Equal(reply, []byte("transaction sent")) {
		return fmt.Errorf("node refused: %s", reply)
	}
	fmt.Println("sent:", tx.Hash.GetHex())
	return nil
}

// defaultSchemes are the built-in schemes, captured before the chain's are
// installed: an old wallet's address may come from a key of one of them.
var defaultSchemes []string
