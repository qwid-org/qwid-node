// Package bridge answers the app's calls on a desktop as MainActivity.kt does
// on Android: the same method names, arguments and results, served by
// mobile/bind, with the password vault (mobile/vault) added. Arguments and
// results are JSON, except that the words of a phrase are returned as they are;
// secrets never travel in the arguments. mobile/desktop exports it to C.
package bridge

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"sync"

	qwidmobile "github.com/qwid-org/qwid-node/mobile/bind"
	"github.com/qwid-org/qwid-node/mobile/core"
	"github.com/qwid-org/qwid-node/mobile/vault"
)

// The codes of the vault, beside those of core.
const (
	codeVaultPassword core.Code = "vault_password"
	codeVaultNewer    core.Code = "vault_newer"
	codeVaultMissing  core.Code = "vault_missing"
	codePasswordShort core.Code = "password_short"
	codeVaultFault    core.Code = "vault_fault"
)

// Host holds what the app has set up between calls: the network and the open
// wallet. The zero value is ready; calls run one at a time.
type Host struct {
	mu      sync.Mutex
	network *qwidmobile.Network
	wallet  *qwidmobile.Wallet
	// The names of the network's schemes, for openWallet's answer.
	primary, secondary string
}

// Call runs one method. args is its JSON argument, or nothing. A phrase is
// secret1; so is the password of vaultOpen, and the old one of vaultChange,
// whose new one is secret2, as is the password of vaultSeal. Both secrets are
// overwritten before Call returns, whatever happens.
//
// An error reads "<code>: <detail>" and comes without a result. The result of
// newPhrase and vaultOpen is the words themselves, which the caller
// overwrites; a method with nothing to say returns no bytes.
func (h *Host) Call(method string, args []byte, secret1, secret2 []byte) ([]byte, error) {
	defer clear(secret1)
	defer clear(secret2)
	h.mu.Lock()
	defer h.mu.Unlock()
	run := methods[method]
	if run == nil {
		return nil, internalError("unknown method " + method)
	}
	v, err := run(h, args, secret1, secret2)
	if err != nil {
		var coded *core.Error
		if !errors.As(err, &coded) {
			return nil, internalError(err.Error())
		}
		return nil, coded
	}
	switch v := v.(type) {
	case nil:
		return nil, nil
	case words:
		return v, nil
	}
	out, err := json.Marshal(v)
	if err != nil {
		return nil, internalError("the result does not encode")
	}
	return out, nil
}

// words is a result handed out as it is, not as JSON.
type words []byte

type method func(h *Host, args, secret1, secret2 []byte) (any, error)

func internalError(detail string) error {
	return &core.Error{Code: core.CodeInternal, Detail: detail}
}

// An argument error quotes nothing of the arguments.
var errArguments = internalError("bad arguments")

// none checks that a method without arguments got none.
func none(args []byte) error {
	if len(args) != 0 && string(args) != "null" {
		return errArguments
	}
	return nil
}

// value decodes args into dst. Integers keep the whole of int64: a fraction or
// a number out of range is refused.
func value(args []byte, dst any) error {
	if string(bytes.TrimSpace(args)) == "null" || json.Unmarshal(args, dst) != nil {
		return errArguments
	}
	return nil
}

// object decodes args, a JSON object with exactly the names of into.
func object(args []byte, into map[string]any) error {
	var given map[string]json.RawMessage
	if err := value(args, &given); err != nil || len(given) != len(into) {
		return errArguments
	}
	for name, dst := range into {
		if err := value(given[name], dst); err != nil {
			return err
		}
	}
	return nil
}

func (h *Host) openedWallet() (*qwidmobile.Wallet, error) {
	if h.wallet == nil {
		return nil, &core.Error{Code: core.CodeWalletClosed, Detail: "no wallet"}
	}
	return h.wallet, nil
}

func (h *Host) setUpNetwork() (*qwidmobile.Network, error) {
	if h.network == nil {
		return nil, &core.Error{Code: core.CodeNetworkInvalid, Detail: "no network set"}
	}
	return h.network, nil
}

func (h *Host) closeWallet() {
	if h.wallet != nil {
		h.wallet.Close()
		h.wallet = nil
	}
}

// ofText is a method of one string argument.
func ofText(f func(string) (any, error)) method {
	return func(_ *Host, args, _, _ []byte) (any, error) {
		var s string
		if err := value(args, &s); err != nil {
			return nil, err
		}
		return f(s)
	}
}

// ofGasPrice is a method of one gas price.
func ofGasPrice(f func(h *Host, gasPrice int64) (any, error)) method {
	return func(h *Host, args, _, _ []byte) (any, error) {
		var p int64
		if err := value(args, &p); err != nil {
			return nil, err
		}
		return f(h, p)
	}
}

func transaction(t *qwidmobile.SignedTx, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return map[string]any{"bytes": t.Bytes(), "hash": t.TxHash(), "fee": t.Fee(), "gas": t.Gas(), "height": t.Height(), "contract": t.Contract()}, nil
}

type registration func(w *qwidmobile.Wallet, slotPrimary bool, gasPrice, height, sendingTime, nonce int64) (*qwidmobile.SignedTx, error)

func buildRegistration(build registration) method {
	return func(h *Host, args, _, _ []byte) (any, error) {
		w, err := h.openedWallet()
		if err != nil {
			return nil, err
		}
		var slot bool
		var p, height, t, nonce int64
		if err := object(args, map[string]any{"slotPrimary": &slot, "gasPrice": &p, "height": &height,
			"sendingTime": &t, "nonce": &nonce}); err != nil {
			return nil, err
		}
		return transaction(build(w, slot, p, height, t, nonce))
	}
}

type stakeOp func(w *qwidmobile.Wallet, account int, amount, gasPrice, height, sendingTime, nonce int64) (*qwidmobile.SignedTx, error)

func buildOpening(build func(w *qwidmobile.Wallet, gasPrice, height, sendingTime, nonce int64) (*qwidmobile.SignedTx, error)) method {
	return func(h *Host, args, _, _ []byte) (any, error) {
		w, err := h.openedWallet()
		if err != nil {
			return nil, err
		}
		var p, height, t, nonce int64
		if err := object(args, map[string]any{"gasPrice": &p, "height": &height, "sendingTime": &t, "nonce": &nonce}); err != nil {
			return nil, err
		}
		return transaction(build(w, p, height, t, nonce))
	}
}

func buildStakeOp(build stakeOp) method {
	return func(h *Host, args, _, _ []byte) (any, error) {
		w, err := h.openedWallet()
		if err != nil {
			return nil, err
		}
		var account int
		var amount, p, height, t, nonce int64
		if err := object(args, map[string]any{"account": &account, "amount": &amount, "gasPrice": &p,
			"height": &height, "sendingTime": &t, "nonce": &nonce}); err != nil {
			return nil, err
		}
		return transaction(build(w, account, amount, p, height, t, nonce))
	}
}

// vaultMethod is a method of the vault at the argument "path".
func vaultMethod(run func(path string, secret1, secret2 []byte) (any, error)) method {
	return func(_ *Host, args, secret1, secret2 []byte) (any, error) {
		var path string
		if err := object(args, map[string]any{"path": &path}); err != nil {
			return nil, err
		}
		if path == "" {
			return nil, errArguments
		}
		v, err := run(path, secret1, secret2)
		if err != nil {
			return nil, vaultError(err)
		}
		return v, nil
	}
}

func vaultError(err error) error {
	code := codeVaultFault
	switch {
	case errors.Is(err, vault.ErrPassword):
		code = codeVaultPassword
	case errors.Is(err, vault.ErrNewer):
		code = codeVaultNewer
	case errors.Is(err, vault.ErrMissing):
		code = codeVaultMissing
	case errors.Is(err, vault.ErrShort):
		code = codePasswordShort
	}
	return &core.Error{Code: code, Detail: err.Error()}
}

// methods are those of MainActivity.kt's handle, then setHome and the vault's.
var methods = map[string]method{
	"selfTest": func(_ *Host, args, _, _ []byte) (any, error) {
		if err := none(args); err != nil {
			return nil, err
		}
		return nil, qwidmobile.SelfTest()
	},
	"setNetwork": func(h *Host, args, _, _ []byte) (any, error) {
		var tag, primary, secondary string
		var chainID, maxGasPrice int64
		var paused bool
		if err := object(args, map[string]any{"chainTag": &tag, "chainId": &chainID, "primary": &primary,
			"secondary": &secondary, "primaryPaused": &paused, "maxGasPrice": &maxGasPrice}); err != nil {
			return nil, err
		}
		n, err := qwidmobile.NewNetwork(tag, chainID, primary, secondary, paused, maxGasPrice)
		if err != nil {
			return nil, err
		}
		h.closeWallet()
		h.network, h.primary, h.secondary = n, primary, secondary
		return n.MaxGasPrice(), nil
	},
	"newPhrase": func(_ *Host, args, _, _ []byte) (any, error) {
		if err := none(args); err != nil {
			return nil, err
		}
		p, err := qwidmobile.NewPhrase()
		if err != nil {
			return nil, err
		}
		return words(p), nil
	},
	"wordsWithPrefix": ofText(func(prefix string) (any, error) {
		return qwidmobile.WordsWithPrefix(prefix, 6), nil
	}),
	"checkPhrase": func(_ *Host, args, phrase, _ []byte) (any, error) {
		if err := none(args); err != nil {
			return nil, err
		}
		return nil, qwidmobile.CheckPhrase(phrase)
	},
	"openWallet": func(h *Host, args, phrase, _ []byte) (any, error) {
		var identityPrimary, identitySecondary string
		if err := object(args, map[string]any{"identityPrimary": &identityPrimary,
			"identitySecondary": &identitySecondary}); err != nil {
			return nil, err
		}
		n, err := h.setUpNetwork()
		if err != nil {
			return nil, err
		}
		w, err := qwidmobile.OpenIdentity(n, phrase, identityPrimary, identitySecondary)
		if err != nil {
			return nil, err
		}
		h.closeWallet()
		h.wallet = w
		primaryID, secondaryID, _ := strings.Cut(w.KeyIDs(), ",")
		currentPrimaryID, currentSecondaryID, _ := strings.Cut(w.CurrentKeyIDs(), ",")
		primary, secondary, _ := strings.Cut(w.IdentitySchemes(), ",")
		return map[string]string{"address": w.Address(), "primaryKeyId": primaryID, "secondaryKeyId": secondaryID,
			"currentPrimaryKeyId": currentPrimaryID, "currentSecondaryKeyId": currentSecondaryID,
			"primaryScheme": primary, "secondaryScheme": secondary,
			"networkPrimary": h.primary, "networkSecondary": h.secondary}, nil
	},
	"findIdentitySchemes": func(_ *Host, args, phrase, _ []byte) (any, error) {
		var primaryID, secondaryID string
		if err := object(args, map[string]any{"primaryKeyId": &primaryID, "secondaryKeyId": &secondaryID}); err != nil {
			return nil, err
		}
		return qwidmobile.FindIdentitySchemes(phrase, primaryID, secondaryID)
	},
	"buildRegisterSpare":   buildRegistration((*qwidmobile.Wallet).BuildRegisterSpare),
	"buildRegisterVouched": buildRegistration((*qwidmobile.Wallet).BuildRegisterVouched),
	"registrationFee": func(h *Host, args, _, _ []byte) (any, error) {
		n, err := h.setUpNetwork()
		if err != nil {
			return nil, err
		}
		var identityPrimary, identitySecondary string
		var vouched, slot bool
		var p int64
		if err := object(args, map[string]any{"identityPrimary": &identityPrimary, "identitySecondary": &identitySecondary,
			"vouched": &vouched, "slotPrimary": &slot, "gasPrice": &p}); err != nil {
			return nil, err
		}
		return n.RegistrationFee(identityPrimary, identitySecondary, vouched, slot, p)
	},
	"buildTransfer": func(h *Host, args, _, _ []byte) (any, error) {
		w, err := h.openedWallet()
		if err != nil {
			return nil, err
		}
		var to string
		var amount, p, height, t, nonce int64
		if err := object(args, map[string]any{"to": &to, "amount": &amount, "gasPrice": &p,
			"height": &height, "sendingTime": &t, "nonce": &nonce}); err != nil {
			return nil, err
		}
		return transaction(w.BuildTransfer(to, amount, p, height, t, nonce))
	},
	"buildOpening":                buildOpening((*qwidmobile.Wallet).BuildOpening),
	"buildOpeningWithoutRecovery": buildOpening((*qwidmobile.Wallet).BuildOpeningWithoutRecovery),
	"buildStake":                  buildStakeOp((*qwidmobile.Wallet).BuildStake),
	"buildUnstake":                buildStakeOp((*qwidmobile.Wallet).BuildUnstake),
	"buildWithdraw":               buildStakeOp((*qwidmobile.Wallet).BuildWithdraw),
	"openingFee": ofGasPrice(func(h *Host, p int64) (any, error) {
		w, err := h.openedWallet()
		if err != nil {
			return nil, err
		}
		return w.OpeningFee(p), nil
	}),
	"transferFee": ofGasPrice(func(_ *Host, p int64) (any, error) {
		return qwidmobile.TransferFee(p), nil
	}),
	"closeWallet": func(h *Host, args, _, _ []byte) (any, error) {
		if err := none(args); err != nil {
			return nil, err
		}
		h.closeWallet()
		return nil, nil
	},
	"parseAmount": ofText(func(s string) (any, error) { return qwidmobile.ParseAmount(s) }),
	"validRecipient": func(_ *Host, args, _, _ []byte) (any, error) {
		var to, from string
		if err := object(args, map[string]any{"to": &to, "from": &from}); err != nil {
			return nil, err
		}
		return qwidmobile.ValidRecipient(to, from), nil
	},
	"addressText":  ofText(func(s string) (any, error) { return qwidmobile.AddressText(s) }),
	"keyIdText":    ofText(func(s string) (any, error) { return qwidmobile.KeyIdText(s) }),
	"parseAddress": ofText(func(s string) (any, error) { return qwidmobile.ParseAddress(s) }),

	// Contract transactions; data is hex.
	"buildDeploy": func(h *Host, args, _, _ []byte) (any, error) {
		w, err := h.openedWallet()
		if err != nil {
			return nil, err
		}
		var data string
		var amount, gas, p, height, t, nonce int64
		if err := object(args, map[string]any{"data": &data, "amount": &amount, "gas": &gas, "gasPrice": &p,
			"height": &height, "sendingTime": &t, "nonce": &nonce}); err != nil {
			return nil, err
		}
		return transaction(w.BuildDeploy(data, amount, gas, p, height, t, nonce))
	},
	"buildContractCall": func(h *Host, args, _, _ []byte) (any, error) {
		w, err := h.openedWallet()
		if err != nil {
			return nil, err
		}
		var to string
		var data string
		var amount, gas, p, height, t, nonce int64
		if err := object(args, map[string]any{"to": &to, "data": &data, "amount": &amount, "gas": &gas, "gasPrice": &p,
			"height": &height, "sendingTime": &t, "nonce": &nonce}); err != nil {
			return nil, err
		}
		return transaction(w.BuildContractCall(to, data, amount, gas, p, height, t, nonce))
	},
	"contractGas": func(_ *Host, args, _, _ []byte) (any, error) {
		var deploy bool
		var data string
		if err := object(args, map[string]any{"deploy": &deploy, "data": &data}); err != nil {
			return nil, err
		}
		least, err := qwidmobile.ContractMinGas(deploy, data)
		if err != nil {
			return nil, err
		}
		estimate, err := qwidmobile.ContractGasEstimate(deploy, data)
		if err != nil {
			return nil, err
		}
		return map[string]int64{"min": least, "estimate": estimate, "max": qwidmobile.ContractMaxGas()}, nil
	},
	"encodeCall": func(_ *Host, args, _, _ []byte) (any, error) {
		var function, arguments string
		if err := object(args, map[string]any{"function": &function, "arguments": &arguments}); err != nil {
			return nil, err
		}
		return qwidmobile.EncodeCall(function, arguments)
	},
	"encodeDeploy": func(_ *Host, args, _, _ []byte) (any, error) {
		var code, types, arguments string
		if err := object(args, map[string]any{"code": &code, "types": &types, "arguments": &arguments}); err != nil {
			return nil, err
		}
		return qwidmobile.EncodeDeploy(code, types, arguments)
	},
	"decodeResult": func(_ *Host, args, _, _ []byte) (any, error) {
		var function, output string
		if err := object(args, map[string]any{"function": &function, "output": &output}); err != nil {
			return nil, err
		}
		return qwidmobile.DecodeResult(function, output)
	},

	// What Android does in Kotlin: the core's home directory and the storage
	// of the phrase.
	"setHome": func(_ *Host, args, _, _ []byte) (any, error) {
		var dir string
		if err := object(args, map[string]any{"dir": &dir}); err != nil {
			return nil, err
		}
		return nil, qwidmobile.SetHome(dir)
	},
	"vaultState": vaultMethod(func(path string, _, _ []byte) (any, error) {
		return vault.StateOf(path)
	}),
	"vaultSeal": vaultMethod(func(path string, secret, password []byte) (any, error) {
		return nil, vault.Seal(path, secret, password)
	}),
	"vaultOpen": vaultMethod(func(path string, password, _ []byte) (any, error) {
		secret, err := vault.Open(path, password)
		if err != nil {
			return nil, err
		}
		return words(secret), nil
	}),
	"vaultChange": vaultMethod(func(path string, old, new []byte) (any, error) {
		return nil, vault.Change(path, old, new)
	}),
	"vaultClear": vaultMethod(func(path string, _, _ []byte) (any, error) {
		return nil, vault.Remove(path)
	}),
}
