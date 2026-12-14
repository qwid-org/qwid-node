// resetWallet is an operator tool for wallet files that no longer match the
// chain's signature schemes.
//
// It exists because a node's wallet file outlives the chain database. On a
// testnet the database is routinely deleted, which resets the chain to the
// genesis schemes — but the wallet file keeps whatever scheme it last adopted,
// and the node then signs with an algorithm the fresh chain does not expect
// ("incorrect signature size", or a header that never verifies). On a real
// network this cannot arise: the chain is not deleted underneath the wallet.
//
// The repair therefore lives here rather than in the node's load path, where it
// would be automatic magic guarding against a situation that only a wiped
// database can produce.
//
// The node MUST be stopped: it holds the wallet file and, for "inspect", the
// file is read directly.
//
// Usage:
//
//	resetWallet
//	    With no arguments: reset wallet 0 to its original state — the signature
//	    schemes this build starts a fresh chain with, and the keys the recovery
//	    phrase derives for them. This is the command to run before syncing a
//	    chain from scratch, once the database has been deleted.
//
//	resetWallet inspect <walletNumber>
//	    Print what the file claims and what it actually holds — scheme names,
//	    key lengths, addresses, archived per-scheme keys, whether a recovery
//	    phrase is present. No password needed; no secrets printed.
//
//	resetWallet realign <walletNumber> <sigName> <sigName2>
//	    Re-derive both accounts for the named schemes FROM THE RECOVERY PHRASE
//	    and keep MainAddress, so the wallet keeps its on-chain identity and its
//	    stake. Requires a phrase; refuses without one, because generating random
//	    keys would silently replace the staked identity.
//
//	resetWallet recreate <walletNumber> <sigName> <sigName2>
//	    Generate NEW random keys for the named schemes. This is a NEW identity
//	    with no stake and no registered keys: only for a throwaway testnet
//	    wallet. Requires typing the wallet number back, and is refused for a
//	    wallet with a recovery phrase (use realign).
//
//	resetWallet complete <walletNumber> [-dir <walletDir>] [<sigName> <sigName2>]
//	    For a wallet file from before identity addresses that holds only ONE
//	    of its two keys (the node refuses to load it): add the missing key -
//	    derived from the recovery phrase, or, for a wallet without one, a
//	    random key after a typed confirmation - and move the wallet to the
//	    identity address of its two keys. -dir names a wallet directory that
//	    is not ~/.qwid/wallet/<n> (a website user's). The schemes default to
//	    this build's starting schemes.
//
// Stage 2B: a wallet's address is the identity of the two keys it was
// created with (IdentityKeys). No mode changes it except recreate, which
// makes a new wallet; reset and realign only change the keys it signs with.
// Every mode that writes keeps a copy of the file as it was next to it
// (wallet<n>.json.pre-<mode>-<time>), never overwriting an earlier copy.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/wallet"
	"golang.org/x/term"
)

func main() {
	oqs.RequireLibraryVersion()
	logger.InitLogger()
	defer logger.CloseLogger()

	args := os.Args[1:]

	// No arguments: the routine case. Reset wallet 0 to the schemes a fresh
	// chain starts with — common.SigName()/SigName2() are still the build's
	// defaults here, because nothing has loaded a chain config into them.
	if len(args) == 0 {
		fmt.Printf("resetting wallet 0 to this build's starting schemes: %s / %s\n",
			common.SigName(), common.SigName2())
		if err := rewrite("reset", 0, common.SigName(), common.SigName2()); err != nil {
			fmt.Println("reset failed:", err)
			os.Exit(1)
		}
		return
	}

	if args[0] == "file-recovery" {
		if len(args) != 3 {
			usage()
			os.Exit(2)
		}
		pw, err := readPassword()
		if err == nil {
			err = wallet.MigrateFileRecovery(args[1], args[2], string(pw))
		}
		wallet.ZeroBytes(pw)
		if err != nil {
			fmt.Fprintln(os.Stderr, "file recovery migration failed:", err)
			os.Exit(1)
		}
		fmt.Println("Wallet and new backup contain the same recovery root. Keep the new backup before setting the on-chain commitment.")
		return
	}
	if len(args) < 2 {
		usage()
		os.Exit(2)
	}

	num, err := strconv.Atoi(args[1])
	if err != nil || num < 0 || num > 255 {
		fmt.Println("wallet number must be 0-255")
		os.Exit(2)
	}

	switch args[0] {
	case "complete":
		dir, sig1, sig2, err := completeArgs(uint8(num), args[2:])
		if err != nil {
			fmt.Println(err)
			usage()
			os.Exit(2)
		}
		if err := complete(os.Stdout, bufio.NewReader(os.Stdin), readPassword, dir, uint8(num), sig1, sig2); err != nil {
			fmt.Println("complete failed:", err)
			os.Exit(1)
		}
	case "inspect":
		if err := inspect(uint8(num)); err != nil {
			fmt.Println("inspect failed:", err)
			os.Exit(1)
		}
	case "realign", "recreate":
		if len(args) != 4 {
			usage()
			os.Exit(2)
		}
		if err := rewrite(args[0], uint8(num), args[2], args[3]); err != nil {
			fmt.Println(args[0], "failed:", err)
			os.Exit(1)
		}
	default:
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Println("usage:")
	fmt.Println("  resetWallet file-recovery <stopped-wallet.json> <new-backup-file>")
	fmt.Println("  resetWallet                                                 (reset wallet 0 to this build's starting schemes)")
	fmt.Println("  resetWallet inspect  <walletNumber>")
	fmt.Println("  resetWallet realign  <walletNumber> <sigName> <sigName2>   (re-derives from the recovery phrase, keeps the identity)")
	fmt.Println("  resetWallet recreate <walletNumber> <sigName> <sigName2>   (NEW random keys, NEW identity, no stake)")
	fmt.Println("  resetWallet complete <walletNumber> [-dir <walletDir>] [<sigName> <sigName2>]   (adds the missing key of a one-key wallet)")
	fmt.Println("run only while the node is stopped")
}

func walletPath(walletNumber uint8) (string, string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", err
	}
	// Same derivation the node uses (wallet.EmptyWallet): each wallet lives in
	// its own numbered directory, e.g. ~/.qwid/wallet/0/wallet0.json.
	dir := home + common.DefaultWalletHomePath + strconv.Itoa(int(walletNumber))
	return dir, walletFileIn(dir, walletNumber), nil
}

func walletFileIn(dir string, walletNumber uint8) string {
	return filepath.Join(dir, "wallet"+strconv.Itoa(int(walletNumber))+".json")
}

func readPassword() ([]byte, error) {
	fmt.Print("Password: ")
	pw, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Println()
	return pw, err
}

// completeArgs parses "[-dir <walletDir>] [<sigName> <sigName2>]".
func completeArgs(walletNumber uint8, args []string) (dir, sig1, sig2 string, err error) {
	if len(args) >= 2 && args[0] == "-dir" {
		dir, args = args[1], args[2:]
	} else {
		if dir, _, err = walletPath(walletNumber); err != nil {
			return "", "", "", err
		}
	}
	switch len(args) {
	case 0:
		return dir, common.SigName(), common.SigName2(), nil
	case 2:
		return dir, args[0], args[1], nil
	}
	return "", "", "", fmt.Errorf("complete takes [-dir <walletDir>] [<sigName> <sigName2>]")
}

// complete adds the missing key of a one-key legacy wallet
// (wallet.CompleteIdentityKeys): from the phrase when the file has one,
// otherwise a random key only after the operator types the confirmation.
func complete(out io.Writer, in *bufio.Reader, password func() ([]byte, error), dir string, walletNumber uint8, sigName, sigName2 string) error {
	if err := oqs.CheckSchemes(out, sigName, sigName2); err != nil {
		return err
	}
	path := walletFileIn(dir, walletNumber)
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var f struct {
		EncryptedMnemonic []byte `json:"encrypted_mnemonic"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		return err
	}
	allowRandom := false
	if len(f.EncryptedMnemonic) == 0 {
		want := fmt.Sprintf("complete wallet %d with a random key", walletNumber)
		fmt.Fprintf(out, "Wallet %d has no recovery phrase: its missing key will be a NEW random key, kept only in this file.\n", walletNumber)
		fmt.Fprintln(out, "Its address becomes the identity of the key it holds and this new key, and from then on the identity")
		fmt.Fprintln(out, "depends on that key FOREVER: lose the wallet file and the identity is lost, with no phrase to restore it from.")
		fmt.Fprintln(out, "Back the file up right afterwards, and keep the backup safe.")
		fmt.Fprintf(out, "To continue, type exactly: %s\n> ", want)
		answer, _ := in.ReadString('\n')
		if strings.Join(strings.Fields(strings.ToLower(answer)), " ") != want {
			return fmt.Errorf("not confirmed; nothing was written")
		}
		allowRandom = true
	}
	pw, err := password()
	if err != nil {
		return err
	}
	w, err := wallet.CompleteIdentityKeys(dir, walletNumber, string(pw), sigName, sigName2, allowRandom)
	wallet.ZeroBytes(pw)
	if err != nil {
		return err
	}
	if m := w.AddressMigration(); m != nil {
		fmt.Fprintln(out, m.Notice())
	}
	fmt.Fprintf(out, "wallet %d now holds both keys; address (identity) %s\n", walletNumber, common.AddressForCopy(w.MainAddress.ByteValue))
	return nil
}

// inspect reads the file directly. It deliberately prints lengths and addresses
// only — never key material — so its output can be pasted into a bug report.
func inspect(walletNumber uint8) error {
	_, path, err := walletPath(walletNumber)
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var f struct {
		SigName           string                   `json:"sig_name"`
		SigName2          string                   `json:"sig_name_2"`
		EncryptedMnemonic []byte                   `json:"encrypted_mnemonic"`
		MainAddress       json.RawMessage          `json:"main_address"`
		IdentityKeys      []json.RawMessage        `json:"identity_keys"`
		Account1          storedAccount            `json:"account_1"`
		Account2          storedAccount            `json:"account_2"`
		Accounts          map[string]storedAccount `json:"accounts"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		return err
	}

	fmt.Println("file:", path)
	fmt.Printf("recovery phrase present: %v\n", len(f.EncryptedMnemonic) > 0)
	fmt.Printf("main address (identity):  %s\n", showAddr(f.MainAddress))
	if len(f.IdentityKeys) == 2 {
		fmt.Printf("identity keys:            %s / %s\n", showAddr(f.IdentityKeys[0]), showAddr(f.IdentityKeys[1]))
	} else {
		fmt.Println("identity keys:            (absent: a file from before identity addresses; its first load moves it)")
	}
	if id, err := wallet.IdentityAddressOfWalletFile(path); err == nil {
		fmt.Printf("address after loading:    %s (under the schemes the file stores)\n", common.AddressForCopy(id.Address.ByteValue))
	} else {
		fmt.Println("address after loading:   ", err)
	}
	fmt.Println()
	report("primary  ", f.SigName, f.Account1)
	report("secondary", f.SigName2, f.Account2)

	if len(f.Accounts) > 0 {
		fmt.Println("\narchived per-scheme keys:")
		for name, a := range f.Accounts {
			fmt.Printf("  %-14s pubkey %4d bytes  address %s\n", name, len(a.PublicKey.ByteValue), showAddr(a.Address))
		}
	}
	return nil
}

type storedAccount struct {
	PublicKey struct {
		ByteValue []byte `json:"byte_value"`
	} `json:"public_key"`
	// Addresses are read as raw JSON: common.Address is serialised as a hex
	// string in some wallet files and as a byte_value object in others, and
	// inspect must survive both rather than refusing to report at all.
	Address            json.RawMessage `json:"address"`
	EncryptedSecretKey []byte          `json:"encrypted_secret_key"`
}

// showAddr renders whichever shape the file used, without interpreting it.
func showAddr(raw json.RawMessage) string {
	if len(raw) == 0 {
		return "(absent)"
	}
	var asString string
	if err := json.Unmarshal(raw, &asString); err == nil {
		return asString
	}
	var asObject struct {
		ByteValue []byte `json:"byte_value"`
	}
	if err := json.Unmarshal(raw, &asObject); err == nil && len(asObject.ByteValue) > 0 {
		return fmt.Sprintf("%x", asObject.ByteValue)
	}
	return strings.TrimSpace(string(raw))
}

// report is the whole point of inspect: put the claimed scheme next to the key
// actually stored, so a contradiction is visible rather than inferred.
func report(slot, claimed string, a storedAccount) {
	got := len(a.PublicKey.ByteValue)
	fmt.Printf("%s slot: names %q\n", slot, claimed)
	fmt.Printf("            stored pubkey: %d bytes, address %s, encrypted secret key %d bytes\n",
		got, showAddr(a.Address), len(a.EncryptedSecretKey))
	want, err := oqs.PubKeyLength(claimed)
	switch {
	case err != nil:
		fmt.Printf("            NOTE: %q is not a scheme this build knows\n", claimed)
	case got == 0:
		fmt.Printf("            NOTE: no public key stored in this slot\n")
	case got != want:
		fmt.Printf("            MISMATCH: %q expects %d bytes but %d are stored — this wallet signs with one algorithm while calling it another\n",
			claimed, want, got)
	default:
		fmt.Printf("            consistent\n")
	}
}

// originalAccount reproduces the wallet's key for one scheme without inventing
// anything: from the recovery phrase if there is one, otherwise from the
// per-scheme archive. Both sources hold the ORIGINAL key; a random key would
// not, and would silently replace the wallet's identity.
func originalAccount(w *wallet.Wallet, sigName string, primary bool) (wallet.Account, error) {
	if w.HasSeed() {
		acc, err := wallet.GenerateNewAccountFromSeed(*w, sigName, primary)
		if err != nil {
			return wallet.Account{}, fmt.Errorf("deriving the %s key from the recovery phrase: %v", sigName, err)
		}
		return acc, nil
	}
	if _, ok := w.Accounts[sigName]; ok {
		// Unlocked, so the write can re-encrypt it; an archived entry read off
		// disk carries no secret key in memory.
		acc, err := w.ArchivedAccount(sigName, primary)
		if err != nil {
			return wallet.Account{}, fmt.Errorf("the wallet has no recovery phrase and its archived %q key cannot be used (%v); nothing was written", sigName, err)
		}
		return acc, nil
	}
	return wallet.Account{}, fmt.Errorf("this wallet has no recovery phrase and no archived %q key, so its original key cannot be reproduced. "+
		"Restore it from its 24-word phrase or a wallet-file backup, or use \"recreate\" if this is a throwaway "+
		"testnet wallet whose identity and stake you are willing to lose", sigName)
}

func rewrite(mode string, walletNumber uint8, sigName, sigName2 string) error {
	dir, _, err := walletPath(walletNumber)
	if err != nil {
		return err
	}
	return rewriteWallet(os.Stdout, bufio.NewReader(os.Stdin), readPassword, mode, dir, walletNumber, sigName, sigName2)
}

func rewriteWallet(out io.Writer, in *bufio.Reader, password func() ([]byte, error), mode, dir string, walletNumber uint8, sigName, sigName2 string) error {
	if err := oqs.CheckSchemes(out, sigName, sigName2); err != nil {
		return err
	}
	for _, n := range []string{sigName, sigName2} {
		if _, err := oqs.PubKeyLength(n); err != nil {
			return fmt.Errorf("%q is not a signature scheme this build knows: %v", n, err)
		}
	}
	path := walletFileIn(dir, walletNumber)
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("no wallet file at %s: %v", path, err)
	}

	pw, err := password()
	if err != nil {
		return err
	}

	// Load naming the target schemes. A file from before identity addresses
	// is moved to its identity here, by the wallet package (its own backup).
	w, err := wallet.LoadJSONFromDir(dir, walletNumber, string(pw), sigName, sigName2)
	wallet.ZeroBytes(pw)
	if err != nil {
		// A mismatched wallet may refuse to load under the target schemes. Say
		// so plainly rather than leaving the operator with a Go error.
		return fmt.Errorf("could not load the wallet under %q/%q: %v\n"+
			"run \"resetWallet inspect %d\" to see what the file actually holds",
			sigName, sigName2, err, walletNumber)
	}
	if m := w.AddressMigration(); m != nil {
		fmt.Fprintln(out, m.Notice())
	}
	identity := w.MainAddress
	var done string // said only once the write succeeded

	switch mode {
	case "reset":
		// Prefer the recovery phrase: derivation is self-verifying, so it
		// reproduces the ORIGINAL keys exactly. Fall back to the per-scheme
		// archive, which is the only other place an original key can survive.
		// Never generate anything random here — that would quietly hand the
		// wallet a new, unstaked identity under the name "reset".
		acc1, err1 := originalAccount(w, sigName, true)
		if err1 != nil {
			return err1
		}
		acc2, err2 := originalAccount(w, sigName2, false)
		if err2 != nil {
			return err2
		}
		w.Account1, w.Account2 = acc1, acc2
		done = "restored both keys to their original values; the address (identity) is kept"
	case "realign":
		if !w.HasSeed() {
			return fmt.Errorf("this wallet has no recovery phrase, so its keys cannot be re-derived. " +
				"Restore it from its 24-word phrase or from a wallet-file backup, or use \"recreate\" " +
				"if this is a throwaway testnet wallet whose identity and stake you are willing to lose")
		}
		acc1, err := wallet.GenerateNewAccountFromSeed(*w, sigName, true)
		if err != nil {
			return fmt.Errorf("deriving the %s key: %v", sigName, err)
		}
		acc2, err := wallet.GenerateNewAccountFromSeed(*w, sigName2, false)
		if err != nil {
			return fmt.Errorf("deriving the %s key: %v", sigName2, err)
		}
		w.Account1, w.Account2 = acc1, acc2
		done = "re-derived both keys from the recovery phrase; identity kept"
	case "recreate":
		// A phrase wallet is never recreated: random keys beside a phrase that
		// no longer derives them would make the phrase a false backup, and
		// realign already gives such a wallet the keys of any scheme.
		if w.HasSeed() || len(w.EncryptedMnemonic) > 0 {
			return fmt.Errorf("wallet %d has a recovery phrase; recreate would leave the phrase backing keys the wallet no longer has. "+
				"Use \"realign\", or create a new wallet with cmd/generateNewWallet under a free number", walletNumber)
		}
		want := fmt.Sprintf("recreate wallet %d", walletNumber)
		fmt.Fprintf(out, "\nThis REPLACES the keys in wallet %d with new ones (the file as it was is kept next to it).\n", walletNumber)
		fmt.Fprintln(out, "The result is a NEW identity: no stake, no registered public keys, no funds.")
		fmt.Fprintf(out, "To continue, type exactly: %s\n> ", want)
		answer, _ := in.ReadString('\n')
		if strings.Join(strings.Fields(strings.ToLower(answer)), " ") != want {
			return fmt.Errorf("not confirmed; nothing was written")
		}
		w.SigName, w.SigName2 = sigName, sigName2
		fresh := *w
		fresh.Accounts = map[string]wallet.Account{}
		if err := fresh.GenerateIdentityAccounts(); err != nil {
			return err
		}
		*w = fresh
		// The archive holds the new keys only; the old ones stay in the copy.
		w.Accounts = map[string]wallet.Account{sigName2: w.Account2, sigName: w.Account1}
		identity = w.MainAddress
		done = "generated new keys; this wallet now has a NEW identity"
	default:
		return fmt.Errorf("unknown mode %q", mode)
	}

	w.SigName, w.SigName2 = sigName, sigName2
	// The identity is never recomputed here (except by recreate, above).
	w.SetIdentity(w.IdentityKeys)
	if w.MainAddress.ByteValue != identity.ByteValue {
		return fmt.Errorf("internal error: the identity moved from %s to %s; nothing was written", identity.GetHex(), w.MainAddress.GetHex())
	}
	// The copy of the file as it was is made by the write itself; if it
	// cannot be made nothing is written.
	backup, err := w.StoreJSONReplacing("pre-" + mode)
	if err != nil {
		return fmt.Errorf("writing the wallet (nothing was changed): %v", err)
	}
	fmt.Fprintln(out, done)
	for i, acc := range []wallet.Account{w.Account1, w.Account2} {
		if acc.Address.ByteValue != w.IdentityKeys[i].ByteValue {
			fmt.Fprintf(out, "note: slot %d now signs with key %s, not the identity key %s the wallet was created with\n",
				i+1, acc.Address.GetHex(), w.IdentityKeys[i].GetHex())
		}
	}
	fmt.Fprintf(out, "wrote %s (the file as it was: %s)\n", path, backup)
	fmt.Fprintf(out, "  primary   %s  key %s\n", w.SigName, common.KeyIDForCopy(w.Account1.Address.ByteValue))
	fmt.Fprintf(out, "  secondary %s  key %s\n", w.SigName2, common.KeyIDForCopy(w.Account2.Address.ByteValue))
	fmt.Fprintf(out, "  address (identity) %s\n", common.AddressForCopy(w.MainAddress.ByteValue))
	return nil
}
