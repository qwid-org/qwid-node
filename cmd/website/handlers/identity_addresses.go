package handlers

import (
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/wallet"
)

// Identity addresses (stage 2B, design section 8): an account's address is
// the identity of its wallet's two keys (common.IdentityAddress), not the
// hash of one key. users.json stores each account's address, and the welcome
// QWD and sale purchases go to that stored address - the welcome before the
// user ever logs in again (builder check B4). So at start-up every stored
// address is recomputed from the public keys in the account's wallet file
// (wallet.IdentityAddressOfWalletFile reads no secret and needs no password)
// before the site serves anything; the wallet files themselves are not
// touched. A wallet file with one key cannot form an identity: the account
// keeps its old address, is marked KeysIncomplete, and completes its wallet
// at a later login after the user consents (Login, completeWallet). A legacy
// file stored under other schemes than the chain's is marked the same way and
// keeps its address until a login loads it (stage 2C task 1, I-3).

// userWalletFile is the wallet file of a website account.
func userWalletFile(walletDir string) string {
	return filepath.Join(walletDir, "wallet0.json")
}

// recomputeAddresses sets every entry's address to the identity address of
// its wallet file and marks the entries whose file holds one key. It logs
// each change (old -> new) and saves the entries it changed in one record.
// The caller holds no lock (load, before the registry is shared).
func (u *UserRegistry) recomputeAddresses() error {
	var changed []string
	for name, e := range u.users {
		if e.WalletDir == "" {
			continue
		}
		id, err := wallet.IdentityAddressOfWalletFile(userWalletFile(e.WalletDir))
		addr := id.Address
		switch {
		case errors.Is(err, wallet.ErrWalletMissingKey):
			if !e.KeysIncomplete {
				e.KeysIncomplete = true
				changed = append(changed, name)
				logger.GetLogger().Printf("stage 2B: the wallet of %s holds one key; its address %s stays until the user completes "+
					"the wallet at login (nothing is paid or sold to it until then)", name, e.Address)
			}
			continue
		case err == nil && id.AddressMayChangeUnder(SigName, SigName2):
			// Stored under other schemes than the chain's: its first load
			// takes the identity of its keys of the chain's schemes, which
			// only the password unlocks (stage 2C task 1, I-3). Login sets
			// the address (SetIdentityAddress); nothing is paid before.
			if !e.KeysIncomplete {
				e.KeysIncomplete = true
				changed = append(changed, name)
				logger.GetLogger().Printf("stage 2C: the wallet of %s is stored under %s/%s, not the chain's %s/%s; its address %s "+
					"stays until the user's next login sets it (nothing is paid or sold to it until then)",
					name, id.SigName, id.SigName2, SigName, SigName2, e.Address)
			}
			continue
		case err != nil:
			if !os.IsNotExist(err) {
				logger.GetLogger().Println("WARNING: cannot read the wallet file of", name, "to recompute its address:", err)
			}
			continue
		}
		if e.KeysIncomplete {
			// Completed by the operator (resetWallet complete) meanwhile.
			e.KeysIncomplete = false
			changed = append(changed, name)
		}
		if newAddr := addr.GetHex(); e.Address != newAddr {
			logger.GetLogger().Printf("stage 2B: address of %s changed to its identity address: %s -> %s", name, e.Address, newAddr)
			e.Address = newAddr
			changed = append(changed, name)
		}
	}
	if len(changed) == 0 {
		return nil
	}
	return u.save(changed...)
}

// SetIdentityAddress records the address of username's wallet after a login
// moved or completed it, and clears KeysIncomplete. It logs a change.
func (u *UserRegistry) SetIdentityAddress(username, address string) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	e, ok := u.users[username]
	if !ok {
		return nil
	}
	if e.Address == address && !e.KeysIncomplete {
		return nil
	}
	prevAddr, prevIncomplete := e.Address, e.KeysIncomplete
	e.Address, e.KeysIncomplete = address, false
	if err := u.save(username); err != nil {
		e.Address, e.KeysIncomplete = prevAddr, prevIncomplete
		return err
	}
	if prevAddr != address {
		logger.GetLogger().Printf("stage 2B: address of %s changed to its identity address: %s -> %s", username, prevAddr, address)
	}
	return nil
}

// websiteMigrationNotice is wallet.AddressMigration.Notice for a website
// user: the old and new address, but not the server path of the kept copy.
func websiteMigrationNotice(m *wallet.AddressMigration) string {
	if m == nil {
		return ""
	}
	var parts []string
	if m.Old.ByteValue != m.New.ByteValue {
		old := "(none)"
		var zero [common.AddressLength]byte
		if m.Old.ByteValue != zero {
			old = m.Old.GetHex()
		}
		parts = append(parts, "Your wallet's address changed: addresses are now the identity of a wallet's two keys. Old address: "+old+
			". New address: "+m.New.GetHex()+". Your previous wallet file is kept on the server. Use the new address from now on.")
	}
	if n := m.LeftOutNotice(); n != "" {
		parts = append(parts, n+" Your previous wallet file is kept on the server.")
	}
	return strings.Join(parts, " ")
}

// keyCompletionConsent is what a user whose wallet holds one key agrees to
// before the site completes it (Login with completeWallet).
const keyCompletionConsent = "Your wallet holds only one of its two keys, so it cannot send under the new address rules. " +
	"To complete it, this site generates the missing key. Your ADDRESS WILL CHANGE to the identity of the two keys " +
	"(the new address is shown after completion), and the new key lives ONLY in this site's encrypted wallet file - " +
	"there is no recovery phrase. Until you agree you can log in and see your account, but not send."

// sessionAddress is the address a session reads its state under: its
// wallet's, or - for a session without one (a one-key wallet not completed
// yet) - the address the registry stores for the account.
func sessionAddress(sess *Session) (common.Address, bool) {
	if sess == nil {
		return common.Address{}, false
	}
	if sess.Wallet != nil {
		return sess.Wallet.MainAddress, true
	}
	e := Users.GetEntry(sess.Username)
	if e == nil {
		return common.Address{}, false
	}
	var a common.Address
	b, err := hex.DecodeString(strings.TrimPrefix(e.Address, "0x"))
	if err != nil || a.Init(b) != nil {
		return common.Address{}, false
	}
	return a, true
}
