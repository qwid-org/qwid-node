package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/keyactions"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

// The mainnet: the ChainTag of genesis/config/genesis.json under this build
// (TestMainnetTagIsTheShippedGenesis) and its chain ID. Through an API the
// wallet signs for this network unless -chain-tag names another.
const (
	mainnetTag           = "67b2bae4ecf71ee43360c152cab5456e391f746604e003fb601cb47b1d2dd2a5"
	mainnetChainID int16 = 1
	mainnetStart         = 1798145481 // the date of its genesis block
)

var clock = time.Now // replaced in tests

// heightRefusal refuses a height the mainnet cannot have reached: a block can
// include a transaction from the height it is stamped with, so one stamped far
// ahead could be kept and sent months after its owner gave it up. Blocks take
// 10 s on average; the room above that is 1% and a day.
func heightRefusal(height int64) error {
	most := (clock().Unix()-mainnetStart)/10*101/100 + common.MaxTransactionAgeBlocks
	if height > most {
		return fmt.Errorf("the API gives height %d, but by this computer's clock the mainnet cannot be above about %d: "+
			"nothing is signed. Check the clock, or use another API", height, most)
	}
	return nil
}

const (
	apiTimeout  = 30 * time.Second
	maxAPIReply = 4 << 20
)

// heightNote shows the height of a transaction for a network whose age this
// program does not know, so that the user can judge it.
func heightNote(r request, tx transactionsDefinition.Transaction) string {
	if r.api == "" || hex.EncodeToString(r.chainTag[:]) == mainnetTag {
		return ""
	}
	return fmt.Sprintf("\nvalid from height %d, which the API says is the chain's: if the chain is not there yet, this could be sent much later", tx.Height)
}

// api is the public HTTP API (docs/api-v1.md). Somebody else may run it, so
// nothing it says decides what is signed beyond the fee the user confirms: see
// "Whom you trust" in docs/cli-wallet.md.
type api struct {
	base     string
	tag      [32]byte
	mainnet  bool
	readOnly bool // no wallet, nothing is signed
	walletNo uint8
	client   *http.Client
}

// checkAPIURL takes https, or http on this machine.
func checkAPIURL(text string) (string, error) {
	u, err := url.Parse(text)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("-api must be a plain URL, for example https://api.example.org")
	}
	ip := net.ParseIP(u.Hostname())
	local := u.Hostname() == "localhost" || (ip != nil && ip.IsLoopback())
	if u.Scheme != "https" && !(u.Scheme == "http" && local) {
		return "", errors.New("-api must start with https:// (http:// only for this machine)")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func newAPI(r request) *api {
	return &api{base: r.api, tag: r.chainTag, mainnet: hex.EncodeToString(r.chainTag[:]) == mainnetTag, readOnly: r.cmd == "read", walletNo: r.wallet,
		client: &http.Client{Timeout: apiTimeout, CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("the API redirects elsewhere, which is not followed: give its own address")
		}}}
}

// apiError is an answer of the API that is no success.
type apiError struct {
	http    int
	Code    string `json:"code"`
	Reason  string `json:"reason"`
	Message string `json:"message"`
	Resend  bool   `json:"resend"`
}

func (e *apiError) Error() string {
	return fmt.Sprintf("the API answered %d %q: %q", e.http, e.Code, e.Message)
}

// do sends one request and reads its JSON answer into out.
func (a *api) do(method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, a.base+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIReply+1))
	if err != nil {
		return err
	}
	if len(b) > maxAPIReply {
		return errors.New("the API's answer is too long")
	}
	if resp.StatusCode/100 != 2 {
		var e struct {
			Error apiError `json:"error"`
		}
		_ = json.Unmarshal(b, &e) // a proxy's page leaves it empty
		e.Error.http = resp.StatusCode
		return &e.Error
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("the API's answer cannot be read: %w", err)
	}
	return nil
}

type apiScheme struct {
	Name           string `json:"name"`
	PublicKeyBytes int    `json:"publicKeyBytes"`
	SignatureBytes int    `json:"signatureBytes"`
	Paused         bool   `json:"paused"`
}

type apiNetwork struct {
	ChainTag   string `json:"chainTag"`
	ChainID    int16  `json:"chainId"`
	NodeHeight int64  `json:"nodeHeight"`
	Schemes    struct {
		Primary   apiScheme `json:"primary"`
		Secondary apiScheme `json:"secondary"`
	} `json:"schemes"`
}

func (a *api) connect() (string, string, error) {
	var n apiNetwork
	if err := a.do("GET", "/v1/network", nil, &n); err != nil {
		return "", "", fmt.Errorf("nothing sent: %w", err)
	}
	if want := hex.EncodeToString(a.tag[:]); n.ChainTag != want {
		return "", "", fmt.Errorf("nothing sent: the API serves the network with chain tag %q, this wallet signs for %s "+
			"(-chain-tag names another network)", n.ChainTag, want)
	}
	if a.mainnet && n.ChainID != mainnetChainID {
		return "", "", fmt.Errorf("nothing sent: the API gives chain ID %d, the mainnet's is %d", n.ChainID, mainnetChainID)
	}
	if a.readOnly {
		return "", "", nil
	}
	enc1, err := n.Schemes.Primary.config()
	if err != nil {
		return "", "", err
	}
	enc2, err := n.Schemes.Secondary.config()
	if err != nil {
		return "", "", err
	}
	if enc1.SigName == enc2.SigName || (enc1.IsPaused && enc2.IsPaused) {
		return "", "", errors.New("the API's signature schemes cannot be: the same twice, or both paused")
	}
	// Under other schemes than its own a wallet file is rewritten with new
	// keys at load. That follows a chain vote, which a stranger's word is not
	// enough for.
	have1, have2, err := wallet.StoredSchemesOfWallet(a.walletNo)
	if err != nil {
		return "", "", fmt.Errorf("cannot read wallet %d: %w", a.walletNo, err)
	}
	if have1 != enc1.SigName || have2 != enc2.SigName {
		return "", "", fmt.Errorf("the API says the chain signs with %s and %s, wallet %d has keys of %s and %s: "+
			"if a chain vote changed the schemes, open the wallet once with a node of your own (-node)", enc1.SigName, enc2.SigName, a.walletNo, have1, have2)
	}
	if err := oqs.EnsureSchemesInForce(enc1.SigName, enc2.SigName); err != nil {
		return "", "", err
	}
	if err := common.SetChainTag(a.tag); err != nil {
		return "", "", err
	}
	common.SetChainID(n.ChainID)
	common.SetEncryption(enc1.SigName, enc1.PubKeyLength, enc1.PrivateKeyLength, enc1.SignatureLength, enc1.IsPaused, true)
	common.SetEncryption(enc2.SigName, enc2.PubKeyLength, enc2.PrivateKeyLength, enc2.SignatureLength, enc2.IsPaused, false)
	return enc1.SigName, enc2.SigName, nil
}

// config takes the name and the pause flag from the API, the lengths from
// liboqs.
func (s apiScheme) config() (oqs.ConfigEnc, error) {
	if !oqs.ProtocolSchemeAllowed(s.Name) {
		return oqs.ConfigEnc{}, fmt.Errorf("the API names %q, which is no signature scheme of this protocol", s.Name)
	}
	enc, err := oqs.GenerateEncConfig(s.Name)
	if err != nil {
		return enc, err
	}
	if enc.PubKeyLength != s.PublicKeyBytes || enc.SignatureLength != s.SignatureBytes {
		return enc, fmt.Errorf("the API's lengths of %s are not those of this program", s.Name)
	}
	enc.IsPaused = s.Paused
	return enc, nil
}

func (a *api) height() (int64, error) {
	var n apiNetwork
	if err := a.do("GET", "/v1/network", nil, &n); err != nil {
		return 0, err
	}
	if n.NodeHeight < 1 {
		return 0, fmt.Errorf("the API gives no height: %d", n.NodeHeight)
	}
	if a.mainnet {
		return n.NodeHeight, heightRefusal(n.NodeHeight)
	}
	return n.NodeHeight, nil
}

// units reads an amount of base units, never negative.
func units(name, text string) (int64, error) {
	v, err := strconv.ParseInt(text, 10, 64)
	if err != nil || v < 0 {
		return 0, fmt.Errorf("the API's %s %q is no amount", name, text)
	}
	return v, nil
}

func hex20(text string) (out [20]byte, err error) {
	b, err := hex.DecodeString(text)
	if err != nil || len(b) != len(out) {
		return out, fmt.Errorf("the API's %q is not 40 hexadecimal digits", text)
	}
	copy(out[:], b)
	return out, nil
}

func (a *api) account(addr common.Address) (account.Account, error) {
	var out struct {
		AddressHex string `json:"addressHex"`
		Balance    string `json:"balance"`
		Policy     *struct {
			Delay     int64    `json:"escrowDelay"`
			Threshold uint8    `json:"multisigThreshold"`
			Signers   []string `json:"multisigSignersHex"`
		} `json:"policy"`
	}
	acc := account.Account{Address: addr.ByteValue}
	if err := a.do("GET", "/v1/accounts/"+addr.Text(), nil, &out); err != nil {
		return acc, err
	}
	if out.AddressHex != addr.GetHex() || out.Policy == nil {
		return acc, errors.New("the API did not answer this account")
	}
	var err error
	if acc.Balance, err = units("balance", out.Balance); err != nil {
		return acc, err
	}
	if out.Policy.Delay < 0 || out.Policy.Delay > common.MaxTransactionDelay || int(out.Policy.Threshold) > len(out.Policy.Signers) || len(out.Policy.Signers) > math.MaxUint8 {
		return acc, errors.New("the API gives this account a policy that cannot be")
	}
	acc.TransactionDelay, acc.MultiSignNumber = out.Policy.Delay, out.Policy.Threshold
	for _, s := range out.Policy.Signers {
		signer, err := hex20(s)
		if err != nil {
			return acc, err
		}
		acc.MultiSignAddresses = append(acc.MultiSignAddresses, signer)
	}
	return acc, nil
}

func (a *api) keys(w *wallet.Wallet) (wallet.RegisteredKeys, error) {
	var out struct {
		AddressHex      string `json:"addressHex"`
		HasPrimary      bool   `json:"hasPrimary"`
		HasSecondary    bool   `json:"hasSecondary"`
		AnyPrimary      bool   `json:"anyPrimary"`
		AnySecondary    bool   `json:"anySecondary"`
		RecoveryCommit  string `json:"recoveryCommit"`
		RecoveryPending string `json:"recoveryPending"`
		SpareCommit     string `json:"spareCommitHex"`
		SparePending    string `json:"sparePendingHex"`
		Keys            *[]struct {
			ID      string `json:"keyIdHex"`
			Primary bool   `json:"primary"`
			Scheme  string `json:"scheme"`
		} `json:"keys"`
		BoundElsewhere []string `json:"boundElsewhereHex"`
	}
	var k wallet.RegisteredKeys
	path := fmt.Sprintf("/v1/accounts/%s/keys?keyId=0x%s&keyId=0x%s", w.MainAddress.Text(), w.Account1.Address.GetHex(), w.Account2.Address.GetHex())
	if err := a.do("GET", path, nil, &out); err != nil {
		return k, err
	}
	// An answer without the list must not read as an account without keys.
	if out.AddressHex != w.MainAddress.GetHex() || out.Keys == nil {
		return k, errors.New("the API did not answer which keys are registered")
	}
	k.HasPrimary, k.HasSecondary, k.AnyPrimary, k.AnySecondary = out.HasPrimary, out.HasSecondary, out.AnyPrimary, out.AnySecondary
	for _, key := range *out.Keys {
		id, err := hex20(key.ID)
		if err != nil {
			return k, err
		}
		k.Keys = append(k.Keys, wallet.RegisteredKey{Address: id, Primary: key.Primary, Scheme: key.Scheme})
	}
	for _, id := range out.BoundElsewhere {
		b, err := hex20(id)
		if err != nil {
			return k, err
		}
		k.BoundElsewhere = append(k.BoundElsewhere, b)
	}
	for text, dst := range map[*string]*common.Address{&out.RecoveryCommit: &k.RecoveryCommit, &out.RecoveryPending: &k.RecoveryPending,
		&out.SpareCommit: &k.SpareCommit, &out.SparePending: &k.SparePending} {
		if *text == "" {
			continue
		}
		b, err := hex20(*text)
		if err != nil {
			return k, err
		}
		dst.ByteValue = b
	}
	return k, nil
}

func (a *api) positions(addr common.Address, _ int64) ([]keyactions.StakePosition, error) {
	var out struct {
		Positions *[]struct {
			ID           int    `json:"id"`
			Staked       string `json:"staked"`
			Withdrawable string `json:"withdrawable"`
			Locked       string `json:"locked"`
		} `json:"positions"`
	}
	if err := a.do("GET", "/v1/accounts/"+addr.Text()+"/staking", nil, &out); err != nil {
		return nil, err
	}
	if out.Positions == nil {
		return nil, errors.New("the API did not answer the staking positions")
	}
	var ps []keyactions.StakePosition
	for _, p := range *out.Positions {
		s := keyactions.StakePosition{DelegatedAccount: p.ID}
		for _, f := range []struct {
			name, text string
			dst        *int64
		}{{"stake", p.Staked, &s.Staked}, {"rewards", p.Withdrawable, &s.Rewards}, {"locked stake", p.Locked, &s.Locked}} {
			v, err := units(f.name, f.text)
			if err != nil {
				return nil, err
			}
			*f.dst = v
		}
		ps = append(ps, s)
	}
	return ps, nil
}

// submit relays tx once. An answer given before the API's node could take the
// transaction, or the node's own refusal, is what the API says and no proof.
func (a *api) submit(tx transactionsDefinition.Transaction) error {
	hash := tx.Hash.GetHex()
	unknown := func(why string) error {
		return unknownOutcome{fmt.Sprintf("transaction %s: the API did not confirm it (%s). It may still be included: "+
			"look it up before you send anything in its place, or both may be carried out", hash, why)}
	}
	var out struct {
		Hash string `json:"hash"`
	}
	err := a.do("POST", "/v1/transactions", map[string]string{"raw": hex.EncodeToString(tx.GetBytes())}, &out)
	var e *apiError
	switch {
	case err == nil && out.Hash == hash:
		fmt.Println("sent:", hash)
		return nil
	case err == nil:
		return unknown(fmt.Sprintf("it answered about %q", out.Hash))
	case !errors.As(err, &e):
		return unknown(err.Error())
	case e.http == http.StatusBadRequest, e.http == http.StatusRequestEntityTooLarge, e.http == http.StatusTooManyRequests,
		e.http == http.StatusUnprocessableEntity && e.Code == "tx_rejected" && e.Resend:
		return apiSays{fmt.Sprintf("transaction %s: the API says it was not taken (%v). That is no proof: an API that lies can still pass it on "+
			"for a day or a few. Ask a node or another API about it before you send anything in its place, or both may be carried out", hash, err)}
	}
	return unknown(err.Error())
}

func (a *api) status(hash common.Hash) (executionStatus, error) {
	var out struct {
		Hash      string `json:"hash"`
		State     string `json:"state"`
		Indexing  bool   `json:"indexing"`
		Execution string `json:"executionStatus"`
		Reason    string `json:"executionReason"`
		Contract  string `json:"contractAddressHex"`
	}
	if err := a.do("GET", "/v1/transactions/"+hash.GetHex(), nil, &out); err != nil {
		return executionStatus{}, err
	}
	if out.Hash != hash.GetHex() {
		return executionStatus{}, errors.New("the API answered another transaction")
	}
	if out.State != "confirmed" || out.Indexing {
		return executionStatus{}, nil
	}
	st := executionStatus{included: true, reason: out.Reason}
	if out.Execution == "completed" || out.Execution == "failed" {
		st.result = out.Execution
	}
	if out.Contract != "" {
		b, err := hex20(out.Contract)
		if err != nil {
			return executionStatus{}, err
		}
		st.contract.ByteValue = b
	}
	return st, nil
}

func (a *api) run(path string, in map[string]string) (callResult, error) {
	var out struct {
		Status string `json:"status"`
		Output string `json:"output"`
		Reason string `json:"reason"`
		Gas    string `json:"gas"`
	}
	if err := a.do("POST", path, in, &out); err != nil {
		var e *apiError
		if errors.As(err, &e) && e.http == http.StatusNotFound { // switched off, or an older API
			return callResult{}, errNotOffered
		}
		return callResult{}, err
	}
	r := callResult{status: out.Status, reason: out.Reason}
	if r.status != "ok" && r.status != "reverted" && r.status != "failed" {
		return callResult{}, fmt.Errorf("the API gives no outcome: %q", out.Status)
	}
	var err error
	if r.output, err = hex.DecodeString(strings.TrimPrefix(out.Output, "0x")); err != nil {
		return callResult{}, errors.New("the API's output is not hexadecimal")
	}
	if out.Gas != "" {
		if r.gas, err = units("gas", out.Gas); err != nil {
			return callResult{}, err
		}
	}
	return r, nil
}

func (a *api) read(contract common.Address, data []byte) (callResult, error) {
	return a.run("/v1/contracts/"+contract.Text()+"/read", map[string]string{"data": "0x" + hex.EncodeToString(data)})
}

func (a *api) simulate(tx transactionsDefinition.Transaction) (callResult, error) {
	in := map[string]string{"sender": tx.TxParam.Sender.Text(), "amount": strconv.FormatInt(tx.TxData.Amount, 10),
		"nonce": strconv.FormatInt(tx.TxParam.Nonce, 10), "data": "0x" + hex.EncodeToString(tx.TxData.OptData)}
	if !transactionsDefinition.IsContractDeployment(tx) {
		in["recipient"] = tx.TxData.Recipient.Text()
	}
	return a.run("/v1/contracts/simulate", in)
}
