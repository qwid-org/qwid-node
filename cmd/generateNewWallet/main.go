package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"io"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/wallet"
	"golang.org/x/crypto/ssh/terminal"
)

var errGenesisMode = errors.New("genesis mode: no node asked")

const usage = "usage: go run cmd/generateNewWallet/main.go [-genesis | <node_ip>]"

// parseArgs reads the command line: -genesis (a wallet for a new genesis:
// ask no node, use the default schemes) or the node to ask (default
// 127.0.0.1), not both.
func parseArgs(args []string) (nodeIP string, genesis bool, err error) {
	nodeIP = "127.0.0.1"
	ipGiven := false
	for _, a := range args {
		switch {
		case a == "-genesis" || a == "--genesis":
			genesis = true
		case strings.HasPrefix(a, "-"):
			return "", false, fmt.Errorf("unknown flag %q; %s", a, usage)
		case ipGiven:
			return "", false, fmt.Errorf("more than one node address; %s", usage)
		default:
			nodeIP, ipGiven = a, true
		}
	}
	if genesis && ipGiven {
		return "", false, fmt.Errorf("-genesis asks no node: give no node address with it; %s", usage)
	}
	return nodeIP, genesis, nil
}

func main() {
	oqs.RequireLibraryVersion()
	// Get the current user
	currentUser, err := user.Current()
	if err != nil {
		fmt.Println("Error getting current user:", err)
		return
	}

	fmt.Println("Current user:", currentUser.Username)
	var input string
	fmt.Print("Enter wallet number (0-255): ")
	_, err = fmt.Scanln(&input)
	if err != nil {
		fmt.Println("Error reading input:", err)
		return
	}
	walletNumber, err := strconv.Atoi(input)
	if (err != nil) || (0 > walletNumber) || (walletNumber > 255) {
		logger.GetLogger().Fatalf("wallet number should be integer from 0 to 255. Not %d", walletNumber)
	}
	password, err := readNewPassword(func() ([]byte, error) {
		b, err := terminal.ReadPassword(0)
		fmt.Println()
		return b, err
	})
	if err != nil {
		logger.GetLogger().Fatal(err)
	}

	// Keys and the address must be those of the schemes the chain runs NOW.
	// Ask the node (argument 1, default 127.0.0.1); without one, fall back to
	// the built-in defaults - right only for a chain that never changed its
	// schemes. -genesis (preparing a new genesis) asks no node at all: a
	// still-running node of the previous chain would answer with that chain's
	// schemes (final review I3).
	nodeIP, genesisMode, err := parseArgs(os.Args[1:])
	if err != nil {
		logger.GetLogger().Fatal(err)
	}
	defaultSig, defaultSig2 := common.SigName(), common.SigName2()
	var sigName, sigName2 string
	var primaryPaused bool
	var schemeErr error
	if genesisMode {
		sigName, sigName2 = defaultSig, defaultSig2
		schemeErr = errGenesisMode
	} else {
		sigName, sigName2, primaryPaused, schemeErr = chainSchemes(nodeIP)
	}
	online := schemeErr == nil
	if genesisMode {
		fmt.Printf("Genesis mode: no node asked; the default schemes %s / %s.\n", sigName, sigName2)
	} else if online {
		fmt.Printf("Chain signature schemes: %s (primary%s) / %s\n", sigName, map[bool]string{true: ", PAUSED", false: ""}[primaryPaused], sigName2)
	} else {
		sigName, sigName2 = defaultSig, defaultSig2
		fmt.Printf("WARNING: %v\nUsing the default schemes %s / %s. That is right only for a chain that never changed\n"+
			"its schemes (e.g. preparing a genesis); otherwise run this with a reachable node:\n"+
			"  go run cmd/generateNewWallet/main.go <node_ip>\n", schemeErr, sigName, sigName2)
	}

	oqs.RequireKnownAnswers(sigName, sigName2)
	w := wallet.EmptyWallet(uint8(walletNumber), sigName, sigName2)
	walletFile := walletFilePath(w.HomePath, walletNumber)

	reader := bufio.NewReader(os.Stdin)

	// Refuse to overwrite an occupied wallet number without an explicit, typed
	// confirmation. This runs before ANY mode is chosen, so it protects the
	// restore path too — which is the dangerous one: it is run by an operator
	// who has just lost a wallet, the first prompt asks for a wallet number,
	// and "0" is the natural answer. StoreJSON is an unconditional
	// os.WriteFile, so without this guard one keystroke silently destroys the
	// only backup of a pre-existing wallet (a wallet created before recovery
	// phrases existed has NO phrase — its encrypted file is the sole copy of
	// its keys, and nothing can rebuild it).
	overwriteConfirmed, err := confirmOverwriteIfExists(reader, walletFile, walletNumber)
	if err != nil {
		logger.GetLogger().Fatalf("%v — no file was written", err)
	}

	fmt.Print("\n[1] create a new wallet  [2] restore from a 24-word phrase\nChoice [1]: ")
	mode, _ := reader.ReadString('\n')
	mode = strings.TrimSpace(mode)

	var mnemonic []byte
	if mode == "2" {
		fmt.Print("Enter the phrase (24 words separated by spaces): ")
		// Read without echo: the phrase owns every key of the wallet, so echoing
		// it would leave it in terminal scrollback, tmux/screen logs and any
		// recording of the session. ReadPassword reads fd 0 directly, which is
		// also why the password above is read the same way. A typo stays
		// invisible, but SeedFromMnemonic's checksum check below catches it.
		line, err := terminal.ReadPassword(int(os.Stdin.Fd()))
		if err != nil {
			logger.GetLogger().Fatal(err)
		}
		fmt.Println()
		mnemonic = []byte(strings.TrimSpace(string(line)))
		wallet.ZeroBytes(line)
		if _, err := wallet.SeedFromMnemonic(mnemonic); err != nil {
			logger.GetLogger().Fatal(err)
		}
	} else {
		mnemonic, err = wallet.NewMnemonic24()
		if err != nil {
			logger.GetLogger().Fatal(err)
		}
		fmt.Println("\n================ RECOVERY PHRASE ================")
		fmt.Println(string(mnemonic))
		fmt.Println("=================================================")
		fmt.Println("Write it down now. It cannot be recovered from the key,")
		fmt.Println("and without it or the wallet file the funds are lost.")

		positions, err := randomConfirmPositions(wallet.MnemonicWordCount)
		if err != nil {
			logger.GetLogger().Fatal(err)
		}

		// A typo here must not cost the operator the phrase they just wrote
		// down: the phrase is shown once, above, and is not repeated on retry
		// (a wrong answer here creates no wallet, but the very next run would
		// mint a brand-new phrase, making the one just written down worthless).
		// Three attempts catches fat-fingering without turning the check into
		// a formality.
		const maxConfirmAttempts = 3
		confirmed := false
		for attempt := 1; attempt <= maxConfirmAttempts; attempt++ {
			answers := make([]string, len(positions))
			for i, p := range positions {
				fmt.Printf("Enter word number %d: ", p)
				line, err := reader.ReadString('\n')
				if err != nil {
					logger.GetLogger().Fatal(err)
				}
				answers[i] = line
			}
			if err := checkConfirmation(string(mnemonic), positions, answers); err != nil {
				fmt.Printf("Confirmation failed (attempt %d/%d): %v\n", attempt, maxConfirmAttempts, err)
				continue
			}
			confirmed = true
			break
		}
		if !confirmed {
			logger.GetLogger().Fatalf("phrase confirmation failed after %d attempts", maxConfirmAttempts)
		}
	}
	defer wallet.ZeroBytes(mnemonic)

	w.SetPassword(string(password))
	wallet.ZeroBytes(password) // CRYPTOIMPL-09: the wallet keeps its own copy
	defer w.Wipe()             // and its keys, password and seed go at exit
	w.Iv = wallet.GenerateNewIv()

	// A derivation failure here must stop everything: the operator has already
	// been shown (or has already typed in) the recovery phrase and believes it
	// backs a real wallet. Fatal exits non-zero before any file is created.
	var known func(common.Address) bool
	if online {
		known = knownOnChain
	}
	if err := buildWallet(os.Stdout, &w, mnemonic, mode == "2", schemeContext{defaultSig, defaultSig2}, known); err != nil {
		logger.GetLogger().Fatalf("Can not create wallet, no file was written. Error %v", err)
	}

	folderPath := w.HomePath
	err = os.MkdirAll(folderPath, 0700) // CW-H3: owner-only; matches StoreJSON's 0700 (MkdirAll won't chmod an existing dir)
	if err != nil {
		logger.GetLogger().Fatal(err)
	}
	fileInfo, err := os.Stat(folderPath)
	if err != nil {
		fmt.Println("Error getting folder info:", err)
		return
	}
	// Get the folder permissions
	permissions := fileInfo.Mode().Perm()
	fmt.Printf("Folder permissions: %v\n", permissions)
	// Check if the current user has read, write, and execute permissions
	hasReadPermission := permissions&0400 != 0
	hasWritePermission := permissions&0200 != 0
	hasExecutePermission := permissions&0100 != 0
	fmt.Printf("Read permission: %v\n", hasReadPermission)
	fmt.Printf("Write permission: %v\n", hasWritePermission)
	fmt.Printf("Execute permission: %v\n", hasExecutePermission)

	if err := saveNewWallet(os.Stdout, &w, walletFile, overwriteConfirmed); err != nil {
		logger.GetLogger().Fatalf("%v", err)
	}

	fmt.Printf("\nWallet address: %s\n", common.AddressForCopy(w.MainAddress.ByteValue))
}

// saveNewWallet writes the new wallet to walletFile. Without a confirmed
// overwrite an existing file is never touched (it may have appeared since the
// first check, several prompts ago). With one, a copy of the old file is kept
// next to it first (wallet<n>.json.pre-generate-<time>) and nothing is written
// if the copy cannot be made: the old file may be the only copy of its keys.
func saveNewWallet(out io.Writer, w *wallet.Wallet, walletFile string, overwriteConfirmed bool) error {
	if !overwriteConfirmed {
		if _, statErr := os.Stat(walletFile); statErr == nil {
			return fmt.Errorf("file %s appeared while the wallet was being created and no overwrite was confirmed — nothing was written", walletFile)
		}
		return w.StoreJSON()
	}
	backup, err := w.StoreJSONReplacing("pre-generate")
	if err != nil {
		return fmt.Errorf("the old wallet file was not replaced: %w", err)
	}
	if backup != "" {
		fmt.Fprintf(out, "The wallet file it replaced is kept at %s\n", backup)
	}
	return nil
}

// schemeContext is what the generator knows about the schemes: the build's
// defaults, against which the schemes in force (the wallet's) are compared.
type schemeContext struct {
	defaultSig, defaultSig2 string
}

// buildWallet gives w its recovery phrase, derives both keys from it under
// the wallet's schemes, whatever is paused, and sets the identity: for a new
// wallet the identity of the two keys (stage 2B, common.IdentityAddress), for
// a restore the identity the phrase owns on chain (restoreIdentity). known
// is nil without a node. It prints the address - no node needed for that.
func buildWallet(out io.Writer, w *wallet.Wallet, mnemonic []byte, restore bool, sch schemeContext, known func(common.Address) bool) error {
	if err := w.SetMnemonic(mnemonic); err != nil {
		return err
	}
	if err := w.GenerateIdentityAccounts(); err != nil {
		return err
	}
	if restore {
		restoreIdentity(out, w, sch, known)
	}
	fmt.Fprintln(out, "Wallet address (identity):", common.AddressForCopy(w.MainAddress.ByteValue))
	return nil
}

// restoreIdentity sets the identity a restored wallet signs as. The phrase
// derives a key per scheme and slot, and an address is the identity of the
// two keys of the schemes in force when the wallet was CREATED. After a
// scheme replacement those are not the wallet's current keys, so a restore
// under the current schemes alone gives another address (spec "Residuals":
// the wallet file is the backup of the identity keys). With a node, look for
// the identity of every pair of current and default schemes that the chain
// knows; without one, or when none is known, keep the identity of the
// current keys and say what that means.
func restoreIdentity(out io.Writer, w *wallet.Wallet, sch schemeContext, known func(common.Address) bool) {
	schemesChanged := w.SigName != sch.defaultSig || w.SigName2 != sch.defaultSig2
	if known != nil {
		if known(w.MainAddress) {
			fmt.Fprintln(out, "Restored the on-chain identity of the two keys of the current schemes")
			return
		}
		var cands []identityCandidate
		for _, n1 := range uniqueNames(w.SigName, sch.defaultSig) {
			for _, n2 := range uniqueNames(w.SigName2, sch.defaultSig2) {
				k1, err1 := deriveAddress(w, n1, true)
				k2, err2 := deriveAddress(w, n2, false)
				if err1 != nil || err2 != nil {
					continue
				}
				cands = append(cands, identityCandidate{keys: [2]common.Address{k1, k2}, label: n1 + " / " + n2, names: [2]string{n1, n2}})
			}
		}
		if c, ok := chooseRestoredIdentity(identityCandidates(cands), known); ok {
			// The keys of the creation schemes go into the file's archive: a
			// load requires a key for every identity key.
			if err := w.SetIdentityFromSeed(c.names[0], c.names[1]); err == nil {
				fmt.Fprintln(out, "Restored the on-chain identity of the keys of the schemes", c.label)
				return
			} else {
				fmt.Fprintln(out, "WARNING: the identity", common.AddressForCopy(c.addr().ByteValue),
					"is on chain but its keys could not be kept in the wallet:", err,
					"- using the identity of the two keys of the current schemes.")
			}
		} else {
			fmt.Fprintln(out, "WARNING: no identity of this phrase is registered on chain; using the identity of the two keys of the current schemes.")
		}
	} else {
		fmt.Fprintln(out, "WARNING: no node to look the identity up; using the identity of the two keys of the schemes "+
			w.SigName+" / "+w.SigName2+".")
	}
	if schemesChanged {
		fmt.Fprintf(out, "WARNING: the chain's schemes (%s / %s) are not the defaults (%s / %s). An address is the identity of\n"+
			"the keys of the schemes in force when the wallet was created: a wallet created before a scheme change has\n"+
			"ANOTHER address than the one printed below, and restoring its phrase now cannot reproduce it. Restore the\n"+
			"wallet FILE for that address (it keeps the identity keys); an identity that never registered a key cannot\n"+
			"be found on chain by this tool.\n", w.SigName, w.SigName2, sch.defaultSig, sch.defaultSig2)
	} else {
		fmt.Fprintln(out, "If this wallet was created under other schemes, its address was another one: restore its wallet file instead.")
	}
}

func uniqueNames(a, b string) []string {
	if a == b {
		return []string{a}
	}
	return []string{a, b}
}

// walletFilePath is the file StoreJSON writes for this wallet number. Kept next
// to the overwrite guard so the guard can never end up checking a different path
// than the one that is about to be written.
func walletFilePath(homePath string, walletNumber int) string {
	return filepath.Join(homePath, "wallet"+strconv.Itoa(walletNumber)+".json")
}

// overwriteConfirmationPhrase is what the operator must type, verbatim, to
// destroy an existing wallet file. It deliberately names the wallet number: a
// bare "y" (or a reflex "yes") is exactly what a panicking operator types
// without reading, and the number is the thing they are most likely to have got
// wrong in the first place.
func overwriteConfirmationPhrase(walletNumber int) string {
	return fmt.Sprintf("overwrite wallet %d", walletNumber)
}

// checkOverwriteConfirmation reports whether answer is the exact confirmation
// phrase for walletNumber. Surrounding whitespace and letter case are ignored;
// nothing else is.
func checkOverwriteConfirmation(answer string, walletNumber int) error {
	want := overwriteConfirmationPhrase(walletNumber)
	got := strings.Join(strings.Fields(strings.ToLower(answer)), " ")
	if got != want {
		return fmt.Errorf("overwrite of wallet %d was not confirmed (expected exactly %q, got %q)", walletNumber, want, answer)
	}
	return nil
}

// confirmOverwriteIfExists refuses to continue when walletFile already exists,
// unless the operator types the confirmation phrase for walletNumber. It
// returns whether an overwrite was confirmed. A missing file needs no
// confirmation; a stat error that is not "does not exist" is treated as a
// refusal, because we cannot then prove the number is free.
func confirmOverwriteIfExists(in *bufio.Reader, walletFile string, walletNumber int) (bool, error) {
	if _, err := os.Stat(walletFile); err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, fmt.Errorf("cannot check whether wallet %d is occupied (%s): %v", walletNumber, walletFile, err)
	}

	fmt.Printf("\n!!! WARNING: wallet number %d ALREADY EXISTS !!!\n", walletNumber)
	fmt.Printf("File: %s\n", walletFile)
	fmt.Println("Continuing will REPLACE this file. A copy of it is kept next to it")
	fmt.Println("(wallet<n>.json.pre-generate-<time>), but the node will no longer use")
	fmt.Println("its keys - if this wallet was created before recovery phrases existed,")
	fmt.Println("that copy is the only one of its keys. Keep it safe.")
	fmt.Println("If you only meant to restore a wallet from a phrase, use a FREE number.")
	fmt.Printf("\nTo overwrite, type exactly: %s\nOtherwise press Enter to abort.\n> ", overwriteConfirmationPhrase(walletNumber))

	answer, err := in.ReadString('\n')
	if err != nil && answer == "" {
		return false, fmt.Errorf("overwrite of wallet %d was not confirmed (%s): %v", walletNumber, walletFile, err)
	}
	if err := checkOverwriteConfirmation(answer, walletNumber); err != nil {
		return false, err
	}
	fmt.Printf("Overwrite of wallet %d confirmed (%s).\n", walletNumber, walletFile)
	return true, nil
}

// confirmWordCount is how many words the operator must type back before the
// wallet is created. Three is enough to catch "I'll write it down later" without
// making the prompt tedious.
const confirmWordCount = 3

// confirmPositions picks distinct 1-based word positions to ask about, derived
// from seed64 so the choice is unpredictable but the function stays testable.
func confirmPositions(seed64 [8]byte, wordCount int) []int {
	n := binary.BigEndian.Uint64(seed64[:])
	chosen := map[int]bool{}
	out := make([]int, 0, confirmWordCount)
	for len(out) < confirmWordCount {
		p := int(n%uint64(wordCount)) + 1
		// Full-period 64-bit LCG (Hull-Dobell: odd increment, multiplier ≡ 1 mod 4;
		// this is the multiplier used by PCG/Numerical Recipes). n advances
		// unconditionally on every iteration, collision or not, so it can never
		// settle on a fixed point and spin forever — unlike the previous
		// `n = n/wordCount + 1`, which has a fixed point at n==1 (1/wordCount+1==1)
		// and can loop forever once it lands there and p is already chosen.
		n = n*6364136223846793005 + 1
		if chosen[p] {
			continue
		}
		chosen[p] = true
		out = append(out, p)
	}
	return out
}

// randomConfirmPositions is confirmPositions seeded from the system CSPRNG.
func randomConfirmPositions(wordCount int) ([]int, error) {
	var seed [8]byte
	if _, err := rand.Read(seed[:]); err != nil {
		return nil, err
	}
	return confirmPositions(seed, wordCount), nil
}

// checkConfirmation verifies the operator typed back the right words. Comparison
// ignores surrounding space and letter case; BIP39 words are lowercase ASCII.
func checkConfirmation(mnemonic string, positions []int, answers []string) error {
	words := strings.Fields(mnemonic)
	if len(positions) != len(answers) {
		return fmt.Errorf("expected %d answers, got %d", len(positions), len(answers))
	}
	for i, p := range positions {
		if p < 1 || p > len(words) {
			return fmt.Errorf("position %d out of range", p)
		}
		got := strings.ToLower(strings.TrimSpace(answers[i]))
		if got != words[p-1] {
			return fmt.Errorf("word at position %d does not match", p)
		}
	}
	return nil
}

// readNewPassword asks for the wallet password and its confirmation, up to
// three times. The generator creates validator wallets, so it enforces the
// minimum every other wallet-creating flow enforces (S10-02); with a weak
// password a leaked wallet file falls to offline guessing despite Argon2id.
func readNewPassword(read func() ([]byte, error)) ([]byte, error) {
	for attempt := 0; attempt < 3; attempt++ {
		fmt.Print("Enter password: ")
		pw, err := read()
		if err != nil {
			return nil, err
		}
		if err := wallet.ValidatePasswordStrength(string(pw)); err != nil {
			fmt.Println(err)
			wallet.ZeroBytes(pw)
			continue
		}
		fmt.Print("Repeat password: ")
		again, err := read()
		if err != nil {
			wallet.ZeroBytes(pw)
			return nil, err
		}
		same := string(again) == string(pw)
		wallet.ZeroBytes(again)
		if !same {
			fmt.Println("passwords do not match")
			wallet.ZeroBytes(pw)
			continue
		}
		return pw, nil
	}
	return nil, fmt.Errorf("no acceptable password after 3 attempts (minimum %d characters, typed twice)", wallet.MinPasswordLength)
}

// chainSchemes asks the node at ip which signature schemes are in force and
// installs them as this process's config. The generator used to derive keys
// for the built-in defaults whatever the chain ran: after the chain replaced a
// scheme, a new wallet's address came from a key the chain no longer verifies,
// and the account could never be opened.
func chainSchemes(ip string) (sigName, sigName2 string, primaryPaused bool, err error) {
	address := net.JoinHostPort(ip, strconv.Itoa(tcpip.Ports[tcpip.RPCTopic]))
	conn, err := net.DialTimeout("tcp", address, 2*time.Second)
	if err != nil {
		return "", "", false, fmt.Errorf("no node RPC at %s: %w", address, err)
	}
	conn.Close()
	go clientrpc.ConnectRPC(ip)
	reply := clientrpc.Call(common.BytesToLenAndBytes([]byte("ENCR")))
	if bytes.Equal(reply, []byte("Timeout")) {
		return "", "", false, fmt.Errorf("node at %s did not answer", address)
	}
	enc1b, left, err := common.BytesWithLenToBytes(reply)
	if err != nil {
		return "", "", false, err
	}
	enc2b, _, err := common.BytesWithLenToBytes(left)
	if err != nil {
		return "", "", false, err
	}
	enc1, err := blocks.FromBytesToEncryptionConfig(enc1b, true)
	if err != nil {
		return "", "", false, err
	}
	enc2, err := blocks.FromBytesToEncryptionConfig(enc2b, false)
	if err != nil {
		return "", "", false, err
	}
	common.SetEncryption(enc1.SigName, enc1.PubKeyLength, enc1.PrivateKeyLength, enc1.SignatureLength, enc1.IsPaused, true)
	common.SetEncryption(enc2.SigName, enc2.PubKeyLength, enc2.PrivateKeyLength, enc2.SignatureLength, enc2.IsPaused, false)
	return enc1.SigName, enc2.SigName, enc1.IsPaused, nil
}

// knownOnChain reports whether any key is registered under identity a.
func knownOnChain(a common.Address) bool {
	keys, err := wallet.ParsePUBA(clientrpc.Call(common.BytesToLenAndBytes(append([]byte("PUBA"), a.GetBytes()...))))
	return err == nil && (keys.AnyPrimary || keys.AnySecondary)
}

// identityCandidate is an identity the phrase may own: the ids of its two
// keys, with the schemes they come from.
type identityCandidate struct {
	keys  [2]common.Address
	label string
	// names: the schemes (primary, secondary) the phrase derived keys under.
	names [2]string
}

func (c identityCandidate) addr() common.Address {
	return common.IdentityAddress(c.keys[0], c.keys[1])
}

func identityCandidates(in []identityCandidate) []identityCandidate {
	out := []identityCandidate{}
	for _, c := range in {
		dup := false
		for _, o := range out {
			if o.addr().ByteValue == c.addr().ByteValue {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, c)
		}
	}
	return out
}

// chooseRestoredIdentity picks the candidate the chain already knows.
func chooseRestoredIdentity(cands []identityCandidate, known func(common.Address) bool) (identityCandidate, bool) {
	for _, c := range cands {
		if known(c.addr()) {
			return c, true
		}
	}
	return identityCandidate{}, false
}

// deriveAddress is the id of the key the phrase yields for one scheme and
// slot.
func deriveAddress(w *wallet.Wallet, sigName string, primary bool) (common.Address, error) {
	acc, err := wallet.GenerateNewAccountFromSeed(*w, sigName, primary)
	if err != nil {
		return common.Address{}, err
	}
	return acc.Address, nil
}
