package bridge

import (
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/qwid-org/qwid-node/internal/testhome"
	qwidmobile "github.com/qwid-org/qwid-node/mobile/bind"
	"github.com/qwid-org/qwid-node/mobile/core"
)

func TestMain(m *testing.M) { os.Exit(testhome.Run(m)) }

const password = "correct horse battery"

func vectors(t *testing.T) core.Vectors {
	t.Helper()
	v, err := core.EmbeddedVectors()
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func encode(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// call is a call that must succeed; its result is decoded into out (nil: the
// method has none).
func call(t *testing.T, h *Host, method string, args any, secret string, out any) {
	t.Helper()
	var in []byte
	if args != nil {
		in = encode(t, args)
	}
	got, err := h.Call(method, in, []byte(secret), nil)
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	if out == nil {
		if len(got) != 0 {
			t.Fatalf("%s: a result %s where there is none", method, got)
		}
		return
	}
	if err := json.Unmarshal(got, out); err != nil {
		t.Fatalf("%s: %v in %s", method, err, got)
	}
}

// fails is a call that must be refused with the code.
func fails(t *testing.T, h *Host, method string, args []byte, secret1, secret2, code string) {
	t.Helper()
	got, err := h.Call(method, args, []byte(secret1), []byte(secret2))
	if err == nil || !strings.HasPrefix(err.Error(), code+": ") {
		t.Fatalf("%s %s: want %s, got %v", method, args, code, err)
	}
	if got != nil {
		t.Fatalf("%s: a result with an error", method)
	}
}

func setNetwork(t *testing.T, h *Host, v core.Vectors) {
	t.Helper()
	var max int64
	call(t, h, "setNetwork", map[string]any{"chainTag": v.ChainTag, "chainId": v.ChainID,
		"primary": v.Primary, "secondary": v.Secondary, "primaryPaused": false, "maxGasPrice": 1000}, "", &max)
	if max != 1000 {
		t.Fatalf("setNetwork: max gas price %d", max)
	}
}

// opened is a host with the wallet of the first vector open.
func opened(t *testing.T) (*Host, core.Vectors, map[string]string) {
	t.Helper()
	v, h := vectors(t), &Host{}
	setNetwork(t, h, v)
	var info map[string]string
	call(t, h, "openWallet", map[string]any{"identityPrimary": "", "identitySecondary": ""}, v.Wallets[0].Phrase, &info)
	return h, v, info
}

type txResult struct {
	Hash   string `json:"hash"`
	Fee    int64  `json:"fee"`
	Gas    int64  `json:"gas"`
	Height int64  `json:"height"`
	Bytes  []byte `json:"bytes"`
}

func stakeArgs(x core.VectorTx) map[string]any {
	return map[string]any{"account": x.Account, "amount": x.Amount, "gasPrice": x.GasPrice,
		"height": x.Height, "sendingTime": x.SendingTime, "nonce": x.Nonce}
}

func transferArgs(x core.VectorTx) map[string]any {
	return map[string]any{"to": x.To, "amount": x.Amount, "gasPrice": x.GasPrice,
		"height": x.Height, "sendingTime": x.SendingTime, "nonce": x.Nonce}
}

// contractArgs are those of buildContractCall, or of buildDeploy for a vector
// without a contract.
func contractArgs(t *testing.T, x core.VectorTx) map[string]any {
	t.Helper()
	m := map[string]any{"data": x.Data, "amount": x.Amount, "gas": x.Gas, "gasPrice": x.GasPrice,
		"height": x.Height, "sendingTime": x.SendingTime, "nonce": x.Nonce}
	if x.To != "" {
		m["to"] = x.To
	}
	return m
}

func openingArgs(x core.VectorTx) map[string]any {
	return map[string]any{"gasPrice": x.GasPrice, "height": x.Height, "sendingTime": x.SendingTime, "nonce": x.Nonce}
}

func TestMethodsMatchAndroid(t *testing.T) {
	src, err := os.ReadFile("../../app/android/app/src/main/kotlin/org/qwid/qwidchain/MainActivity.kt")
	if err != nil {
		t.Fatal(err)
	}
	_, body, ok := strings.Cut(string(src), "private fun handle(")
	body, _, ok2 := strings.Cut(body, "override fun onDestroy")
	if !ok || !ok2 {
		t.Fatal("handle( not found in MainActivity.kt")
	}
	android := map[string]bool{}
	for _, c := range regexp.MustCompile(`(?m)^\s*((?:"\w+",\s*)*"\w+")\s*->`).FindAllStringSubmatch(body, -1) {
		for _, name := range strings.Split(c[1], ",") {
			android[strings.Trim(strings.TrimSpace(name), `"`)] = true
		}
	}
	added := []string{"setHome", "vaultState", "vaultSeal", "vaultOpen", "vaultChange", "vaultClear"}
	var want, got []string
	for name := range android {
		want = append(want, name)
	}
	for name := range methods {
		if !slices.Contains(added, name) {
			got = append(got, name)
		}
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("desktop\n %v\nandroid\n %v", got, want)
	}
	for _, name := range added {
		if methods[name] == nil {
			t.Errorf("no method %s", name)
		}
	}
	if methods["setSecure"] != nil {
		t.Error("setSecure is the window's, not the core's")
	}
}

func TestCallMatchesBind(t *testing.T) {
	h, v, info := opened(t)
	x := v.Wallets[0]
	want := map[string]string{"address": x.Address, "primaryKeyId": x.PrimaryKey, "secondaryKeyId": x.SecondaryKey,
		"currentPrimaryKeyId": x.PrimaryKey, "currentSecondaryKeyId": x.SecondaryKey,
		"primaryScheme": v.Primary, "secondaryScheme": v.Secondary,
		"networkPrimary": v.Primary, "networkSecondary": v.Secondary}
	for k, w := range want {
		if info[k] != w {
			t.Errorf("openWallet %s = %q, want %q", k, info[k], w)
		}
	}
	if len(info) != len(want) {
		t.Errorf("openWallet: %v", info)
	}
	check := func(method string, args any, x core.VectorTx) {
		t.Helper()
		var got txResult
		call(t, h, method, args, "", &got)
		if x.Hash != "" && got.Hash != x.Hash {
			t.Errorf("%s: hash %s, want %s", method, got.Hash, x.Hash)
		}
		if got.Fee != x.Fee || got.Gas != x.Gas || got.Height != x.Height {
			t.Errorf("%s: %d %d %d", method, got.Fee, got.Gas, got.Height)
		}
		if h, _ := hex.DecodeString(got.Hash); len(h) != 32 || !strings.Contains(string(got.Bytes), string(h)) {
			t.Errorf("%s: the bytes do not carry the hash", method)
		}
	}
	check("buildTransfer", transferArgs(x.Transfer), x.Transfer)
	check("buildOpening", openingArgs(x.Opening), x.Opening)
	check("buildStake", stakeArgs(x.Stake), x.Stake)
	check("buildUnstake", stakeArgs(x.Unstake), x.Unstake)
	check("buildWithdraw", stakeArgs(x.Withdraw), x.Withdraw)
	check("buildDeploy", contractArgs(t, x.Deploy), x.Deploy)
	check("buildContractCall", contractArgs(t, x.Call), x.Call)
	for method, r := range map[string]core.VectorTx{"buildRegisterSpare": x.RegisterSpare, "buildRegisterVouched": x.RegisterVouched} {
		args := openingArgs(r)
		args["slotPrimary"] = false
		check(method, args, r)
	}
}

func TestOtherMethods(t *testing.T) {
	h, v, _ := opened(t)
	x := v.Wallets[0]
	number := func(method string, args any, want int64) {
		t.Helper()
		var got int64
		call(t, h, method, args, "", &got)
		if got != want {
			t.Errorf("%s = %d, want %d", method, got, want)
		}
	}
	text := func(method string, args any, secret, want string) {
		t.Helper()
		var got string
		call(t, h, method, args, secret, &got)
		if got != want {
			t.Errorf("%s = %q, want %q", method, got, want)
		}
	}
	call(t, h, "selfTest", nil, "", nil)
	call(t, h, "checkPhrase", nil, x.Phrase, nil)
	number("transferFee", x.Transfer.GasPrice, x.Transfer.Fee)
	number("openingFee", x.Opening.GasPrice, x.Opening.Fee)
	registration := map[string]any{"identityPrimary": "", "identitySecondary": "", "vouched": false, "slotPrimary": false, "gasPrice": x.RegisterSpare.GasPrice}
	number("registrationFee", registration, x.RegisterSpare.Fee)
	registration["vouched"] = true
	number("registrationFee", registration, x.RegisterVouched.Fee)
	number("parseAmount", "1.5", 150000000)
	words, err := h.Call("newPhrase", nil, nil, nil)
	if err != nil || qwidmobile.CheckPhrase(words) != nil {
		t.Fatal("newPhrase does not give a phrase", err)
	}
	text("wordsWithPrefix", "aban", "", "abandon")
	text("findIdentitySchemes", map[string]any{"primaryKeyId": x.PrimaryKey, "secondaryKeyId": x.SecondaryKey}, x.Phrase, v.Primary+","+v.Secondary)
	a := v.AddressTexts[2]
	text("addressText", a.Hex, "", a.Text)
	text("keyIdText", a.Hex, "", a.KeyID)
	text("parseAddress", a.Text, "", a.Hex)
	text("validRecipient", map[string]any{"to": a.Text, "from": x.Address}, "", "")
	text("validRecipient", map[string]any{"to": strings.Repeat("ab", 20), "from": x.Address}, "", "address_bare_hex")
	call(t, h, "closeWallet", nil, "", nil)
	fails(t, h, "openingFee", []byte("10"), "", "", "wallet_closed")
}

func TestContractMethods(t *testing.T) {
	h, v, _ := opened(t)
	x := v.Wallets[0]
	var gas map[string]int64
	call(t, h, "contractGas", map[string]any{"deploy": true, "data": contractArgs(t, x.Deploy)["data"]}, "", &gas)
	if len(gas) != 3 || gas["min"] != x.Deploy.Gas || gas["estimate"] <= gas["min"] || gas["max"] != core.MaxContractGas {
		t.Fatal("contractGas of the deployment:", gas)
	}
	call(t, h, "contractGas", map[string]any{"deploy": false, "data": contractArgs(t, x.Call)["data"]}, "", &gas)
	if gas["estimate"] != x.Call.Gas {
		t.Fatal("contractGas of the call:", gas)
	}
	var result string
	call(t, h, "encodeCall", map[string]any{"function": "f(uint8,string)", "arguments": "7\nżółw"}, "", &result)
	call(t, h, "decodeResult", map[string]any{"function": "f()(uint8,string)", "output": result[8:]}, "", &result)
	if result != "7\n\"żółw\"" {
		t.Fatal("a value did not come back as it was encoded:", result)
	}
	call(t, h, "encodeDeploy", map[string]any{"code": "0x6001", "types": "", "arguments": ""}, "", &result)
	if result != "6001" {
		t.Fatal("initcode:", result)
	}
	// The longest code crosses whole.
	args := contractArgs(t, x.Deploy)
	args["data"], args["gas"] = strings.Repeat("00", core.MaxInitCode), core.MaxContractGas
	var got txResult
	call(t, h, "buildDeploy", args, "", &got)
	if len(got.Bytes) < core.MaxInitCode {
		t.Fatal("the code was cut:", len(got.Bytes))
	}
	refused := func(method string, x core.VectorTx, name string, value any, code string) {
		t.Helper()
		args := contractArgs(t, x)
		args[name] = value
		fails(t, h, method, encode(t, args), "", "", code)
	}
	refused("buildDeploy", x.Deploy, "data", strings.Repeat("00", core.MaxInitCode+1), "tx_field")
	refused("buildDeploy", x.Deploy, "gas", x.Deploy.Gas-1, "tx_field")
	refused("buildDeploy", x.Deploy, "data", "not hex!", "contract_data")
	refused("buildDeploy", x.Deploy, "to", x.Call.To, "internal")
	refused("buildContractCall", x.Call, "data", "", "tx_field")
	refused("buildContractCall", x.Call, "amount", -1, "amount_range")
	refused("buildContractCall", x.Call, "to", strings.Repeat("0", 40), "recipient_reserved")
	refused("buildContractCall", x.Call, "to", "0x"+x.Call.To, "recipient_format")
	call(t, h, "closeWallet", nil, "", nil)
	refused("buildDeploy", x.Deploy, "gas", x.Deploy.Gas, "wallet_closed")
	refused("buildContractCall", x.Call, "gas", x.Call.Gas, "wallet_closed")
}

// Nonces use the whole of int64: none may go through a float.
func TestInt64Arguments(t *testing.T) {
	h, v, _ := opened(t)
	n, err := qwidmobile.NewNetwork(v.ChainTag, v.ChainID, v.Primary, v.Secondary, false, 0)
	if err != nil {
		t.Fatal(err)
	}
	w, err := qwidmobile.OpenWallet(n, []byte(v.Wallets[0].Phrase))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	x := v.Wallets[0].Opening
	x.Nonce = math.MaxInt64
	want, err := w.BuildOpening(x.GasPrice, x.Height, x.SendingTime, x.Nonce)
	if err != nil {
		t.Fatal(err)
	}
	var got txResult
	call(t, h, "buildOpening", openingArgs(x), "", &got)
	if got.Hash != want.TxHash() {
		t.Fatal("the nonce lost its value on the way")
	}
	if want, err = w.BuildOpeningWithoutRecovery(x.GasPrice, x.Height, x.SendingTime, x.Nonce); err != nil {
		t.Fatal(err)
	}
	call(t, h, "buildOpeningWithoutRecovery", openingArgs(x), "", &got)
	if got.Hash != want.TxHash() {
		t.Fatal("buildOpeningWithoutRecovery built another transaction")
	}
}

func TestBadArguments(t *testing.T) {
	h, v, _ := opened(t)
	x := v.Wallets[0].Opening
	good := openingArgs(x)
	with := func(name string, value any) []byte {
		m := openingArgs(x)
		m[name] = value
		return encode(t, m)
	}
	delete(good, "nonce")
	for _, args := range [][]byte{nil, []byte("null"), []byte("{}"), []byte("7"), []byte("{"), encode(t, good),
		with("extra", 1), with("nonce", nil), with("nonce", "1"), with("nonce", 1.5), with("nonce", json.Number("9223372036854775808"))} {
		fails(t, h, "buildOpening", args, "", "", "internal")
	}
	for _, method := range []string{"transferFee", "openingFee", "parseAmount", "wordsWithPrefix", "addressText", "setNetwork", "vaultState", "setHome"} {
		fails(t, h, method, nil, "", "", "internal")
		fails(t, h, method, []byte("null"), "", "", "internal")
	}
	for _, method := range []string{"selfTest", "newPhrase", "closeWallet", "checkPhrase"} {
		fails(t, h, method, []byte(`{"x":1}`), "", "", "internal")
	}
	for _, method := range []string{"vaultState", "vaultClear"} {
		fails(t, h, method, encode(t, map[string]string{"path": ""}), "", "", "internal")
	}
}

func TestSetHome(t *testing.T) {
	for _, name := range []string{"HOME", "USERPROFILE"} {
		t.Setenv(name, os.Getenv(name)) // restored at the end
	}
	dir := filepath.Join(t.TempDir(), "home")
	call(t, &Host{}, "setHome", map[string]string{"dir": dir}, "", nil)
	if os.Getenv("HOME") != dir {
		t.Fatal("HOME is", os.Getenv("HOME"))
	}
	if runtime.GOOS == "windows" && os.Getenv("USERPROFILE") != dir {
		t.Fatal("USERPROFILE is", os.Getenv("USERPROFILE"))
	}
	fails(t, &Host{}, "setHome", []byte(`{"dir":""}`), "", "", "internal")
}

func TestVault(t *testing.T) {
	h := &Host{}
	words := vectors(t).Wallets[0].Phrase
	dir := t.TempDir()
	at := map[string]string{"path": filepath.Join(dir, "vault.json")}
	state := func(want string) {
		t.Helper()
		var got string
		call(t, h, "vaultState", at, "", &got)
		if got != want {
			t.Fatalf("state %q, want %q", got, want)
		}
	}
	run := func(method, secret1, secret2 string) []byte {
		t.Helper()
		got, err := h.Call(method, encode(t, at), []byte(secret1), []byte(secret2))
		if err != nil {
			t.Fatalf("%s: %v", method, err)
		}
		return got
	}
	args := encode(t, at)
	state("empty")
	fails(t, h, "vaultOpen", args, password, "", "vault_missing")
	fails(t, h, "vaultSeal", args, words, "short", "password_short")
	fails(t, h, "vaultSeal", args, "", password, "vault_fault")
	if run("vaultSeal", words, password) != nil {
		t.Fatal("vaultSeal has no result")
	}
	state("sealed")
	if string(run("vaultOpen", password, "")) != words {
		t.Fatal("vaultOpen does not give the words")
	}
	run("vaultChange", password, "another password")
	fails(t, h, "vaultOpen", args, password, "", "vault_password")
	if string(run("vaultOpen", "another password", "")) != words {
		t.Fatal("vaultChange lost the words")
	}
	run("vaultClear", "", "")
	state("empty")

	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(at["path"], []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("not a vault")
	state("unreadable")
	fails(t, h, "vaultOpen", args, password, "", "vault_fault")
	write(`{"version":` + strconv.Itoa(99) + `}`)
	state("newer")
	fails(t, h, "vaultOpen", args, password, "", "vault_newer")
	fails(t, h, "vaultClear", args, "", "", "vault_newer")
}

func TestSecretsOverwritten(t *testing.T) {
	h, v, _ := opened(t)
	words := v.Wallets[0].Phrase
	path := encode(t, map[string]string{"path": filepath.Join(t.TempDir(), "vault.json")})
	open := encode(t, map[string]any{"identityPrimary": "", "identitySecondary": ""})
	ids := encode(t, map[string]any{"primaryKeyId": v.Wallets[0].PrimaryKey, "secondaryKeyId": v.Wallets[0].SecondaryKey})
	for _, c := range []struct {
		name, method     string
		args             []byte
		secret1, secret2 string
		ok               bool
	}{
		{"open", "openWallet", open, words, "x", true},
		{"open bad phrase", "openWallet", open, "legal winner", "x", false},
		{"open bad arguments", "openWallet", nil, words, "x", false},
		{"check", "checkPhrase", nil, words, "x", true},
		{"check bad", "checkPhrase", nil, "legal winner", "x", false},
		{"find", "findIdentitySchemes", ids, words, "x", true},
		{"find bad", "findIdentitySchemes", ids, "legal winner", "x", false},
		{"seal", "vaultSeal", path, words, password, true},
		{"seal short", "vaultSeal", path, words, "short", false},
		{"seal bad arguments", "vaultSeal", nil, words, password, false},
		{"vault open", "vaultOpen", path, password, "x", true},
		{"vault open wrong", "vaultOpen", path, "not the password", "x", false},
		{"unknown method", "nothing", nil, words, password, false},
	} {
		s1, s2 := []byte(c.secret1), []byte(c.secret2)
		_, err := h.Call(c.method, c.args, s1, s2)
		if (err == nil) != c.ok {
			t.Errorf("%s: %v", c.name, err)
		}
		if !slices.Equal(s1, make([]byte, len(s1))) || !slices.Equal(s2, make([]byte, len(s2))) {
			t.Errorf("%s: a secret was left", c.name)
		}
		if err != nil && (strings.Contains(err.Error(), "legal") || strings.Contains(err.Error(), password)) {
			t.Errorf("%s: the error quotes a secret: %v", c.name, err)
		}
	}
}

func TestErrorsCarryCodes(t *testing.T) {
	h, v := &Host{}, vectors(t)
	x := v.Wallets[0]
	fails(t, h, "buildTransfer", encode(t, transferArgs(x.Transfer)), "", "", "wallet_closed")
	fails(t, h, "openWallet", []byte(`{"identityPrimary":"","identitySecondary":""}`), x.Phrase, "", "network_invalid")
	fails(t, h, "registrationFee", []byte(`{"identityPrimary":"","identitySecondary":"","vouched":false,"slotPrimary":false,"gasPrice":1}`), "", "", "network_invalid")
	fails(t, h, "nothing", nil, "", "", "internal")
	fails(t, h, "setSecure", []byte("true"), "", "", "internal")
	path := encode(t, map[string]string{"path": filepath.Join(t.TempDir(), "vault.json")})
	if _, err := h.Call("vaultSeal", path, []byte(x.Phrase), []byte(password)); err != nil {
		t.Fatal(err)
	}
	fails(t, h, "vaultOpen", path, "not the password", "", "vault_password")
}

func TestSetNetworkClosesWallet(t *testing.T) {
	h, v, _ := opened(t)
	setNetwork(t, h, v)
	fails(t, h, "buildOpening", encode(t, openingArgs(v.Wallets[0].Opening)), "", "", "wallet_closed")
}

func TestConcurrentCalls(t *testing.T) {
	h := &Host{}
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := h.Call("transferFee", []byte(strconv.Itoa(i)), nil, nil)
			if err != nil || string(got) != strconv.FormatInt(qwidmobile.TransferFee(int64(i)), 10) {
				t.Error(i, string(got), err)
			}
		}()
	}
	wg.Wait()
}
