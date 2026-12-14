package qwid

import (
	"bytes"
	"encoding/json"
	"errors"
	"github.com/qwid-org/qwid-node/internal/testkeys"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

func detsReply(loc string, tx []byte) []byte {
	r := append([]byte("TX"), byte(len(loc)))
	r = append(r, loc...)
	return append(r, tx...)
}

func TestParseDETSLocation(t *testing.T) {
	cases := []struct {
		reply []byte
		want  Location
	}{
		{[]byte("TX"), LocUnknown},
		{detsReply("pool_db", []byte{1, 2}), LocPending},
		{detsReply("memory_main", []byte{1, 2}), LocPending},
		{detsReply("confirmed_db+escrow", []byte{1}), LocInEscrow},
		{detsReply("memory_escrow", []byte{1}), LocInEscrow},
		{detsReply("confirmed_db", []byte{1}), LocSettled},
		{detsReply("cancelled", []byte{1}), LocVoided},
		{detsReply("expired", []byte{1}), LocVoided},
		{detsReply("confirmed_db+multisig", []byte{1}), LocOther},
		{detsReply("memory_multisign", []byte{1}), LocOther},
		{detsReply("something_new", nil), LocOther},
	}
	for _, c := range cases {
		got, err := ParseDETSLocation(c.reply)
		if err != nil {
			t.Fatalf("%q: unexpected error %v", c.reply, err)
		}
		if got != c.want {
			t.Errorf("%q: got %v, want %v", c.reply, got, c.want)
		}
	}
	for _, bad := range [][]byte{nil, []byte("Timeout"), []byte("T"), []byte("TX\x09pool"), []byte("NO"), []byte("TX\x00"), []byte("the node could not read its transaction index - try again")} {
		if _, err := ParseDETSLocation(bad); err == nil {
			t.Errorf("%q: expected an error", bad)
		}
	}
}

// The voided strings must be exactly the node's.
func TestParseDETSLocationMatchesVoidedReason(t *testing.T) {
	for _, rec := range [][]byte{{common.VoidedCancelled}, {common.VoidedExpired}} {
		reason := common.VoidedReason(rec)
		if reason == "" {
			t.Fatalf("no reason for %v", rec)
		}
		got, err := ParseDETSLocation(detsReply(reason, []byte{1}))
		if err != nil || got != LocVoided {
			t.Errorf("%q: got %v %v", reason, got, err)
		}
	}
}

func addr(t *testing.T, b []byte) common.Address {
	t.Helper()
	var a common.Address
	if err := a.Init(b); err != nil {
		t.Fatal(err)
	}
	return a
}

func delegated(n uint16) []byte {
	b := make([]byte, common.AddressLength)
	b[0], b[1] = byte(n>>8), byte(n)
	return b
}

func TestRecipientRefusal(t *testing.T) {
	hot := addr(t, bytes.Repeat([]byte{0x42}, 20))
	token := addr(t, bytes.Repeat([]byte{0x77}, 20))

	precompile := make([]byte, 20)
	precompile[18], precompile[19] = 0x01, 0x00

	refused := map[string]common.Address{
		"zero":             addr(t, make([]byte, 20)),
		"precompile 0x100": addr(t, precompile),
		"delegated 1":      addr(t, delegated(1)),
		"delegated 255":    addr(t, delegated(255)),
		"delegated 256":    addr(t, delegated(256)),
		"delegated 511":    addr(t, delegated(511)),
		"delegated 512":    addr(t, delegated(512)),
		"delegated 65535":  addr(t, delegated(65535)),
		"dex account":      common.GetDexAccountAddress(),
		"recovery commit":  common.RecoveryCommitAddress,
		"recovery bind":    common.RecoveryBindAddress,
		"recovery reveal":  common.RecoveryRevealAddress,
		"key register":     common.KeyRegisterAddress,
		"hot":              hot,
	}
	for name, a := range refused {
		if r := RecipientRefusal(a, hot, false); r == "" {
			t.Errorf("%s (%x): not refused", name, a.GetBytes())
		}
	}

	nonZeroTail := delegated(5)
	nonZeroTail[19] = 1
	accepted := map[string]common.Address{
		"ordinary":                addr(t, append([]byte{0xab, 0xcd}, bytes.Repeat([]byte{0x11}, 18)...)),
		"n>=1 with non-zero tail": addr(t, nonZeroTail),
	}
	for name, a := range accepted {
		if r := RecipientRefusal(a, hot, false); r != "" {
			t.Errorf("%s (%x): refused: %s", name, a.GetBytes(), r)
		}
	}
	if r := RecipientRefusal(token, hot, true); r == "" {
		t.Error("registered token not refused")
	}
	if r := RecipientRefusal(token, hot, false); r != "" {
		t.Errorf("address that is no token refused: %s", r)
	}
}

func newTestWallet(t *testing.T) *wallet.Wallet {
	t.Helper()
	w := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	w.SetPassword("salebot-test-password")
	acc, err := wallet.GenerateNewAccount(w, common.SigName())
	if err != nil {
		t.Skipf("cannot build wallet: %v", err)
	}
	w.Account1 = acc
	acc2, err := wallet.GenerateNewAccount(w, common.SigName2())
	if err != nil {
		t.Skipf("cannot build wallet: %v", err)
	}
	w.Account2 = acc2
	w.SetIdentityFromAccounts()
	return &w
}

func withKeys(t *testing.T, keys wallet.RegisteredKeys, err error) {
	t.Helper()
	old := registeredKeys
	registeredKeys = func(common.Address) (wallet.RegisteredKeys, error) { return keys, err }
	t.Cleanup(func() { registeredKeys = old })
}

// ownKeys returns k with w's own primary and secondary keys listed as
// registered in force (PUBA "addresses").
func ownKeys(t *testing.T, w *wallet.Wallet, k wallet.RegisteredKeys) wallet.RegisteredKeys {
	t.Helper()
	k.Keys = append([]wallet.RegisteredKey(nil), k.Keys...)
	for _, s := range []struct {
		pk      []byte
		primary bool
	}{{w.Account1.PublicKey.GetBytes(), true}, {w.Account2.PublicKey.GetBytes(), false}} {
		a, err := testkeys.ID(s.pk, s.primary)
		if err != nil {
			t.Fatal(err)
		}
		k.Keys = append(k.Keys, wallet.RegisteredKey{Address: a.ByteValue, Primary: s.primary})
	}
	return k
}

var openKeys = wallet.RegisteredKeys{HasPrimary: true, AnyPrimary: true, SpareCommit: common.RecoveryBindAddress}

func escrowAccount(w *wallet.Wallet) []byte {
	return account.Account{Address: w.MainAddress.ByteValue, Balance: 1e12, TransactionDelay: 720}.ReplyBytes()
}

func TestBuildDeliveryHasNoOptDataAndHoldFee(t *testing.T) {
	w := newTestWallet(t)
	withKeys(t, ownKeys(t, w, openKeys), nil)
	to := addr(t, append([]byte{0xab, 0xcd}, bytes.Repeat([]byte{0x11}, 18)...))

	hash, txBytes, err := BuildDelivery(w, 42, to, 123456789, 1000, escrowAccount(w), 10)
	if err != nil {
		t.Fatal(err)
	}
	var tx transactionsDefinition.Transaction
	tx, rest, err := tx.GetFromBytes(txBytes)
	if err != nil {
		t.Fatal(err)
	}
	if len(rest) != 0 {
		t.Errorf("%d trailing bytes", len(rest))
	}
	if tx.TxParam.Nonce != 42 {
		t.Fatalf("order nonce %d", tx.TxParam.Nonce)
	}
	if len(tx.TxData.OptData) != 0 {
		t.Errorf("OptData = %x, want empty", tx.TxData.OptData)
	}
	if len(tx.TxData.Pubkey.GetBytes()) != 0 || tx.TxData.LockedAmount != 0 {
		t.Error("delivery carries a key or a lock")
	}
	if !bytes.Equal(tx.TxData.Recipient.GetBytes(), to.GetBytes()) || tx.TxData.Amount != 123456789 {
		t.Errorf("recipient/amount wrong: %x %d", tx.TxData.Recipient.GetBytes(), tx.TxData.Amount)
	}
	if !bytes.Equal(tx.TxParam.Sender.GetBytes(), w.MainAddress.GetBytes()) || tx.Height != 1000 {
		t.Error("sender/height wrong")
	}
	if !bytes.Equal(tx.Hash.GetBytes(), hash[:]) || !tx.HashMatchesBody() {
		t.Error("returned hash does not match the bytes")
	}
	// saleBot attest approves exactly this transaction as the node shows it.
	loc, shown, err := ParseDETSTx(detsReply("confirmed_db", txBytes))
	if err != nil || loc != LocSettled {
		t.Fatalf("DETS of the delivery: %v %v", loc, err)
	}
	if r := DeliveryRefusal(shown, hash, w.MainAddress.ByteValue, 42, to.ByteValue, 123456789); r != "" {
		t.Errorf("an attester refuses the bot's own delivery: %s", r)
	}
	fee, err := tx.CalcFee()
	if err != nil {
		t.Fatal(err)
	}
	if want := tx.MinGasUsage() + common.HoldFee(720); fee < want {
		t.Errorf("fee %d < min+hold %d", fee, want)
	}
	signed, err := common.SigningMessage(common.KindTx, hash[:])
	if err != nil {
		t.Fatal(err)
	}
	if !wallet.Verify(signed, tx.Signature.GetBytes(), w.Account1.PublicKey.GetBytes(),
		common.SigName(), common.SigName2(), common.IsPaused(), common.IsPaused2()) {
		t.Error("not signed by the live (primary) key")
	}
}

// The delivery signs at -gas-price at least (R3-WEB-02, bot review finding
// 3: it signed at 1), the hold fee raising it, and its fee is what
// DeliveryFeeAt reserves.
func TestBuildDeliveryGasPrice(t *testing.T) {
	w := newTestWallet(t)
	withKeys(t, ownKeys(t, w, openKeys), nil)
	to := addr(t, append([]byte{0xab, 0xcd}, bytes.Repeat([]byte{0x11}, 18)...))
	for _, price := range []int64{1, 10, 1000, common.MaxGasPrice} {
		_, txBytes, err := BuildDelivery(w, 42, to, 100, 10, escrowAccount(w), price)
		if err != nil {
			t.Fatal(err)
		}
		var tx transactionsDefinition.Transaction
		if tx, _, err = tx.GetFromBytes(txBytes); err != nil {
			t.Fatal(err)
		}
		fee, _ := tx.CalcFee()
		want, err := DeliveryFeeAt(price)
		if err != nil || tx.GasPrice < price || fee != want {
			t.Errorf("price %d: signed at %d, fee %d, DeliveryFeeAt %d (%v)", price, tx.GasPrice, fee, want, err)
		}
		if price == 1000 && tx.GasPrice != 1000 {
			t.Errorf("signed at %d, want the -gas-price 1000", tx.GasPrice)
		}
	}
	for _, price := range []int64{0, common.MaxGasPrice + 1} {
		if _, _, err := BuildDelivery(w, 42, to, 100, 10, escrowAccount(w), price); err == nil {
			t.Errorf("gas price %d accepted", price)
		}
	}
}

func TestBuildDeliveryRefusals(t *testing.T) {
	w := newTestWallet(t)
	to := addr(t, append([]byte{0xab, 0xcd}, bytes.Repeat([]byte{0x11}, 18)...))

	withKeys(t, ownKeys(t, w, wallet.RegisteredKeys{HasPrimary: true, AnyPrimary: true}), nil)
	if _, _, err := BuildDelivery(w, 42, to, 1, 1, escrowAccount(w), 10); err == nil || !strings.Contains(err.Error(), "spare") {
		t.Errorf("unopened account: got %v, want spare-rule refusal", err)
	}

	withKeys(t, ownKeys(t, w, openKeys), nil)
	if _, _, err := BuildDelivery(w, 42, common.GetDexAccountAddress(), 1, 1, escrowAccount(w), 10); err == nil {
		t.Error("special recipient accepted")
	}
	if _, _, err := BuildDelivery(w, 42, to, 0, 1, escrowAccount(w), 10); err == nil {
		t.Error("zero amount accepted")
	}
	if _, _, err := BuildDelivery(w, 42, to, 1, 1, []byte("junk"), 10); err == nil {
		t.Error("unreadable sender account accepted (hold fee would be skipped)")
	}
	other := account.Account{Address: [20]byte{9}, TransactionDelay: 720}.ReplyBytes()
	if _, _, err := BuildDelivery(w, 42, to, 1, 1, other, 10); err == nil {
		t.Error("another account's bytes accepted")
	}
}

type fakeCall struct {
	replies map[string][]byte
	sent    [][]byte
}

func (f *fakeCall) call(msg []byte) []byte {
	f.sent = append(f.sent, msg)
	line, _, err := common.BytesWithLenToBytes(msg)
	if err != nil || len(line) < 4 {
		return []byte("bad")
	}
	return f.replies[string(line[:4])]
}

func TestRPCClientReads(t *testing.T) {
	st := common.TipReply(4, 77)
	acc := account.Account{Address: [20]byte{1, 2}, Balance: 5000}
	tok := bytes.Repeat([]byte{0x77}, 20)
	f := &fakeCall{replies: map[string][]byte{
		"TIPS": st,
		"DETS": append([]byte("AC"), acc.ReplyBytes()...),
		"LTKN": []byte(`{"` + strings.Repeat("77", 20) + `":{"name":"T"}}`),
		"PEND": []byte(`[{"hash":"` + strings.Repeat("ab", 32) + `","sender":"` + strings.Repeat("01", 20) +
			`","recipient":"` + strings.Repeat("02", 20) + `","amount":1.23456789,"height":5,"pool":"escrow","maturesAt":17285}]`),
	}}
	// PEND and LTKN go signed: a real wallet, so the framing is what the node reads.
	c := &RPCClient{W: newTestWallet(t), call: f.call}

	if h, err := c.Height(); err != nil || h != 77 {
		t.Errorf("Height = %d %v", h, err)
	}
	if h, seq, err := c.Tip(); err != nil || h != 77 || seq != 4 {
		t.Errorf("Tip = %d %d %v", h, seq, err)
	}
	if b, err := c.Balance(addr(t, acc.Address[:])); err != nil || b != 5000 {
		t.Errorf("Balance = %d %v", b, err)
	}
	if is, err := c.IsToken(addr(t, tok)); err != nil || !is {
		t.Errorf("IsToken(token) = %v %v", is, err)
	}
	if sent := f.sent[len(f.sent)-1]; !bytes.Contains(sent, append([]byte("LTKN"), tok...)) {
		t.Errorf("IsToken did not ask LTKN for the address: %x", sent)
	}
	// An older node answers the whole list: another address is no token.
	if is, err := c.IsToken(addr(t, bytes.Repeat([]byte{0x78}, 20))); err != nil || is {
		t.Errorf("IsToken(other) = %v %v", is, err)
	}
	p, err := c.PendingFrom(addr(t, bytes.Repeat([]byte{1}, 20)))
	if err != nil || len(p) != 1 {
		t.Fatalf("PendingFrom = %v %v", p, err)
	}
	if p[0].Amount != 123456789 || p[0].Pool != "escrow" || p[0].MaturesAt != 17285 || p[0].Hash[0] != 0xab ||
		!bytes.Equal(p[0].Recipient.GetBytes(), bytes.Repeat([]byte{2}, 20)) {
		t.Errorf("PendingTx = %+v", p[0])
	}

	f.replies["DETS"] = detsReply("confirmed_db+escrow", []byte{1})
	if l, err := c.Location([32]byte{1}); err != nil || l != LocInEscrow {
		t.Errorf("Location = %v %v", l, err)
	}

	// Empty LTKN answer: the address is not a registered token.
	f.replies["LTKN"] = nil
	if is, err := c.IsToken(addr(t, tok)); err != nil || is {
		t.Errorf("empty IsToken = %v %v", is, err)
	}
	// Errors are errors, never "no tokens" or "nothing pending".
	for _, op := range []string{"LTKN", "PEND", "TIPS", "DETS"} {
		f.replies[op] = []byte("Timeout")
	}
	if _, err := c.IsToken(addr(t, tok)); err == nil {
		t.Error("IsToken: Timeout not an error")
	}
	if _, err := c.PendingFrom(addr(t, acc.Address[:])); err == nil {
		t.Error("PendingFrom: Timeout not an error")
	}
	if _, err := c.Height(); err == nil {
		t.Error("Height: Timeout not an error")
	}
	if _, err := c.Balance(addr(t, acc.Address[:])); err == nil {
		t.Error("Balance: Timeout not an error")
	}
	if _, err := c.Location([32]byte{1}); err == nil {
		t.Error("Location: Timeout not an error")
	}
}

func TestPendingAmountExact(t *testing.T) {
	for _, s := range []string{"0.00000001", "1", "21000000.12345678", "0.29", "92233720368.54775807"} {
		var n json.Number = json.Number(s)
		got, err := qwdToBaseUnits(n)
		if err != nil {
			t.Fatalf("%s: %v", s, err)
		}
		want, _ := decimalToUnits(s)
		if got != want {
			t.Errorf("%s: %d != %d", s, got, want)
		}
	}
	if v, _ := qwdToBaseUnits("1.23456789"); v != 123456789 {
		t.Errorf("1.23456789 -> %d", v)
	}
}

// decimalToUnits: reference conversion by string manipulation.
func decimalToUnits(s string) (int64, error) {
	ip, fp, _ := strings.Cut(s, ".")
	fp = (fp + "00000000")[:8]
	var v int64
	for _, c := range ip + fp {
		v = v*10 + int64(c-'0')
	}
	return v, nil
}

func TestBroadcastRoundTrip(t *testing.T) {
	w := newTestWallet(t)
	withKeys(t, ownKeys(t, w, openKeys), nil)
	to := addr(t, append([]byte{0xab, 0xcd}, bytes.Repeat([]byte{0x11}, 18)...))
	_, txBytes, err := BuildDelivery(w, 42, to, 100, 10, escrowAccount(w), 10)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeCall{replies: map[string][]byte{"TRAN": []byte("transaction sent")}}
	c := &RPCClient{call: f.call}
	if err := c.Broadcast(txBytes); err != nil {
		t.Fatal(err)
	}
	f.replies["TRAN"] = []byte("transaction refused: pool full")
	if err := c.Broadcast(txBytes); err == nil || !strings.Contains(err.Error(), "pool full") {
		t.Errorf("refusal not surfaced: %v", err)
	}
	if err := c.Broadcast([]byte{1, 2, 3}); err == nil {
		t.Error("junk bytes broadcast")
	}
}

func TestPendingFromKeepsOnlyTheSender(t *testing.T) {
	hot := strings.Repeat("01", 20)
	other := strings.Repeat("03", 20)
	entry := func(h, sender, recipient string) string {
		return `{"hash":"` + strings.Repeat(h, 32) + `","sender":"` + sender + `","recipient":"` + recipient +
			`","amount":1,"height":5,"pool":"escrow"}`
	}
	// PEND for an account also lists what is coming TO it.
	f := &fakeCall{replies: map[string][]byte{
		"PEND": []byte("[" + entry("aa", hot, other) + "," + entry("bb", other, hot) + "]"),
	}}
	c := &RPCClient{W: newTestWallet(t), call: f.call}
	p, err := c.PendingFrom(addr(t, bytes.Repeat([]byte{1}, 20)))
	if err != nil {
		t.Fatal(err)
	}
	if len(p) != 1 || p[0].Hash[0] != 0xaa || !bytes.Equal(p[0].Sender.GetBytes(), bytes.Repeat([]byte{1}, 20)) {
		t.Fatalf("PendingFrom = %+v, want only the hot account's own transfer", p)
	}
	f.replies["PEND"] = []byte(`[{"hash":"` + strings.Repeat("aa", 32) + `","sender":"zz","recipient":"` + hot + `","amount":1}]`)
	if _, err := c.PendingFrom(addr(t, bytes.Repeat([]byte{1}, 20))); err == nil {
		t.Error("bad sender accepted")
	}
}

func encrReply(t *testing.T, primaryPaused bool) []byte {
	t.Helper()
	e1, err := oqs.GenerateBytesFromParams(common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength(), primaryPaused)
	if err != nil {
		t.Fatal(err)
	}
	e2, err := oqs.GenerateBytesFromParams(common.SigName2(), common.PubKeyLength2(), common.PrivateKeyLength2(), common.SignatureLength2(), common.IsPaused2())
	if err != nil {
		t.Fatal(err)
	}
	r := append(common.BytesToLenAndBytes(e1), common.BytesToLenAndBytes(e2)...)
	return append(r, common.ChainParamsBytes()...)
}

func TestRefreshEncryptionFollowsTheNode(t *testing.T) {
	was := common.IsPaused()
	defer func() {
		common.SetEncryption(common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength(), was, true)
	}()
	f := &fakeCall{replies: map[string][]byte{"ENCR": encrReply(t, !was)}}
	c := &RPCClient{W: newTestWallet(t), call: f.call}
	if err := c.RefreshEncryption(); err != nil {
		t.Fatal(err)
	}
	if common.IsPaused() != !was {
		t.Fatalf("primary paused = %v after ENCR said %v", common.IsPaused(), !was)
	}
	f.replies["ENCR"] = []byte("Timeout")
	if err := c.RefreshEncryption(); err == nil {
		t.Error("Timeout not an error")
	}
	if common.IsPaused() != !was {
		t.Error("a failed refresh changed the schemes")
	}
}

func TestStampHeight(t *testing.T) {
	w := newTestWallet(t)
	withKeys(t, ownKeys(t, w, openKeys), nil)
	to := addr(t, append([]byte{0xab, 0xcd}, bytes.Repeat([]byte{0x11}, 18)...))
	_, txBytes, err := BuildDelivery(w, 42, to, 100, 4321, escrowAccount(w), 10)
	if err != nil {
		t.Fatal(err)
	}
	if h, err := StampHeight(txBytes); err != nil || h != 4321 {
		t.Fatalf("StampHeight = %d, %v; want 4321", h, err)
	}
	if _, err := StampHeight([]byte("junk")); err == nil {
		t.Fatal("junk bytes read")
	}
}

func TestCanSignWith(t *testing.T) {
	w := newTestWallet(t)
	// What CanSignWith checks depends on the scheme lengths in force, which
	// the test wallet was made for; the cases below pause nothing globally.
	paused := common.IsPaused()
	other := wallet.RegisteredKeys{Keys: []wallet.RegisteredKey{{Address: [20]byte{1, 2, 3}, Primary: true}, {Address: [20]byte{4, 5, 6}, Primary: false}}}
	for _, c := range []struct {
		name string
		keys wallet.RegisteredKeys
		w    *wallet.Wallet
		want bool
	}{
		{"own keys of both slots, scheme in force", ownKeys(t, w, wallet.RegisteredKeys{HasPrimary: true, HasSecondary: true}), w, true},
		{"own key listed, but no key of the scheme in force", ownKeys(t, w, wallet.RegisteredKeys{}), w, false},
		// After a replacement by a scheme with the same key length the slot
		// still reads as "a key of the current length": only the bytes tell
		// the superseded key apart.
		{"a key of the right length, not ours", func() wallet.RegisteredKeys {
			k := other
			k.HasPrimary, k.HasSecondary = true, true
			return k
		}(), w, false},
		{"no wallet", ownKeys(t, w, wallet.RegisteredKeys{HasPrimary: true, HasSecondary: true}), nil, false},
		{"no keys", wallet.RegisteredKeys{}, w, false},
	} {
		if got := CanSignWith(c.keys, c.w, paused); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	// The slot follows the pause: own key registered only in the slot that
	// is not in force -> cannot sign.
	k := wallet.RegisteredKeys{HasPrimary: true, HasSecondary: true}
	own := ownKeys(t, w, wallet.RegisteredKeys{})
	for _, rk := range own.Keys {
		if rk.Primary == paused { // keep only the slot NOT in force
			k.Keys = append(k.Keys, rk)
		}
	}
	if CanSignWith(k, w, paused) {
		t.Error("own key of the other slot only: want false")
	}
}

func TestRPCClientCanSign(t *testing.T) {
	w := newTestWallet(t)
	c := &RPCClient{}
	c.SetWallet(w, common.SigName(), common.SigName2())
	withKeys(t, ownKeys(t, w, wallet.RegisteredKeys{HasPrimary: !common.IsPaused(), HasSecondary: common.IsPaused()}), nil)
	if ok, err := c.CanSign(); err != nil || !ok {
		t.Fatalf("CanSign = %v, %v; want true", ok, err)
	}
	withKeys(t, ownKeys(t, w, wallet.RegisteredKeys{HasPrimary: common.IsPaused(), HasSecondary: !common.IsPaused()}), nil)
	if ok, err := c.CanSign(); err != nil || ok {
		t.Fatalf("CanSign = %v, %v; want false (no key of the scheme in force)", ok, err)
	}
	withKeys(t, wallet.RegisteredKeys{}, errors.New("PUBA timeout"))
	if ok, err := c.CanSign(); err == nil || ok {
		t.Fatalf("CanSign = %v, %v; want an error", ok, err)
	}
	if ok, err := (&RPCClient{}).CanSign(); err == nil || ok {
		t.Fatal("CanSign without a wallet must fail")
	}
	// A wallet whose schemes were never recorded cannot be checked.
	if ok, err := (&RPCClient{W: w}).CanSign(); err == nil || ok {
		t.Fatal("CanSign without the wallet's schemes must fail")
	}
}

// The wallet's keys and signers are loaded once, at startup. A replacement of
// the scheme in force by one with the same key length (Falcon-512 ->
// Falcon-padded-512) while the bot runs leaves the old key registered and of
// the right length, but the wallet would still sign with the old scheme.
func TestRPCClientCanSignRefusesSchemeReplacedSinceStart(t *testing.T) {
	w := newTestWallet(t)
	c := &RPCClient{}
	c.SetWallet(w, common.SigName(), common.SigName2())
	withKeys(t, ownKeys(t, w, wallet.RegisteredKeys{HasPrimary: true, HasSecondary: true}), nil)
	if ok, err := c.CanSign(); err != nil || !ok {
		t.Fatalf("CanSign = %v, %v before the replacement; want true", ok, err)
	}
	primary := !common.IsPaused()
	name, pkLen, skLen, sigLen := common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength()
	if !primary {
		name, pkLen, skLen, sigLen = common.SigName2(), common.PubKeyLength2(), common.PrivateKeyLength2(), common.SignatureLength2()
	}
	t.Cleanup(func() { common.SetEncryption(name, pkLen, skLen, sigLen, !primary, primary) })
	replacement := "Falcon-padded-512"
	if name == replacement {
		replacement = "Falcon-512"
	}
	// Same lengths, another scheme: only the name tells them apart.
	common.SetEncryption(replacement, pkLen, skLen, sigLen, false, primary)
	ok, err := c.CanSign()
	if ok || !errors.Is(err, ErrSchemeReplaced) {
		t.Fatalf("CanSign = %v, %v after the scheme in force was replaced; want ErrSchemeReplaced", ok, err)
	}
	if !strings.Contains(err.Error(), "restart the bot") {
		t.Fatalf("error %q does not tell the operator to restart", err)
	}
}

// The node verifies a transaction carrying no key with the NEWEST key of the
// slot (pubkeys.LoadPubKeyWithPrimaryOfLengthAsOf, last of the address list).
// The wallet's own key registered earlier, with a newer one after it, would
// not verify the delivery.
func TestCanSignWithRequiresNewestKeyOfSlot(t *testing.T) {
	w := newTestWallet(t)
	paused := common.IsPaused()
	primary := !paused
	k := ownKeys(t, w, wallet.RegisteredKeys{HasPrimary: true, HasSecondary: true})
	if !CanSignWith(k, w, paused) {
		t.Fatal("own key, newest of its slot: want true")
	}
	newer := k
	newer.Keys = append(append([]wallet.RegisteredKey(nil), k.Keys...), wallet.RegisteredKey{Address: [20]byte{0xee}, Primary: primary})
	if CanSignWith(newer, w, paused) {
		t.Fatal("a newer key of the slot registered after ours: want false")
	}
	// A newer key of the OTHER slot does not matter.
	other := k
	other.Keys = append(append([]wallet.RegisteredKey(nil), k.Keys...), wallet.RegisteredKey{Address: [20]byte{0xee}, Primary: !primary})
	if !CanSignWith(other, w, paused) {
		t.Fatal("a newer key of the other slot: want true")
	}
}

func TestBuildDeliveryRefusesWithoutKeyOfLiveScheme(t *testing.T) {
	w := newTestWallet(t)
	to := addr(t, append([]byte{0xab, 0xcd}, bytes.Repeat([]byte{0x11}, 18)...))
	// Open (spare committed) but no key of the scheme in force.
	keys := wallet.RegisteredKeys{SpareCommit: common.RecoveryBindAddress}
	if common.IsPaused() {
		keys.HasPrimary, keys.AnyPrimary = true, true
	} else {
		keys.HasSecondary, keys.AnySecondary = true, true
	}
	withKeys(t, ownKeys(t, w, keys), nil)
	if _, _, err := BuildDelivery(w, 42, to, 1, 1, escrowAccount(w), 10); err == nil || !strings.Contains(err.Error(), "no registered key") {
		t.Fatalf("got %v, want a missing-key refusal", err)
	}
	// A key of the scheme in force is registered, but it is not the wallet's
	// own (a superseded key of the same length): refused too.
	other := wallet.RegisteredKeys{HasPrimary: true, HasSecondary: true, AnyPrimary: true, AnySecondary: true, SpareCommit: common.RecoveryBindAddress,
		Keys: []wallet.RegisteredKey{{Address: [20]byte{9}, Primary: true}, {Address: [20]byte{8}, Primary: false}}}
	withKeys(t, other, nil)
	if _, _, err := BuildDelivery(w, 42, to, 1, 1, escrowAccount(w), 10); err == nil || !strings.Contains(err.Error(), "no registered key") {
		t.Fatalf("got %v, want a missing-key refusal", err)
	}
}

func TestSettledNotBeforeEscrowDelay(t *testing.T) {
	const stamp = 1000
	for _, c := range []struct {
		loc    Location
		height int64
		want   Location
	}{
		{LocSettled, stamp, LocInEscrow},
		{LocSettled, stamp + EscrowDelayBlocks - 1, LocInEscrow},
		{LocSettled, stamp + EscrowDelayBlocks, LocSettled},
		{LocSettled, stamp + 3*EscrowDelayBlocks, LocSettled},
		{LocPending, stamp, LocPending},
		{LocInEscrow, stamp + 3*EscrowDelayBlocks, LocInEscrow},
		{LocVoided, stamp, LocVoided},
		{LocUnknown, stamp, LocUnknown},
	} {
		if got := SettledNotBefore(c.loc, stamp, c.height); got != c.want {
			t.Errorf("%v at height %d: %v, want %v", c.loc, c.height, got, c.want)
		}
	}
	if EscrowDelayBlocks != 720 {
		t.Fatalf("EscrowDelayBlocks = %d, want 720 (the hot account's delay)", EscrowDelayBlocks)
	}
}

func TestRPCClientSentHistory(t *testing.T) {
	h1, h2 := common.Hash{}, common.Hash{}
	h1.Set(bytes.Repeat([]byte{0xa1}, 32))
	h2.Set(bytes.Repeat([]byte{0xa2}, 32))
	acc := account.Account{Address: [20]byte{1, 2}, Balance: 5000, SentCount: 2, TransactionsSender: []common.Hash{h1, h2}}
	f := &fakeCall{replies: map[string][]byte{"DETS": append([]byte("AC"), acc.ReplyBytes()...)}}
	c := &RPCClient{W: newTestWallet(t), call: f.call}
	n, recent, err := c.SentHistory(addr(t, acc.Address[:]))
	if err != nil || n != 2 || len(recent) != 2 || recent[0][0] != 0xa1 || recent[1][0] != 0xa2 {
		t.Fatalf("SentHistory = %d %x %v", n, recent, err)
	}
	// A long history: the node lists the last 50, ending at SentCount.
	long := make([]common.Hash, 50)
	for i := range long {
		long[i].Set(bytes.Repeat([]byte{byte(i + 1)}, 32))
	}
	big := account.Account{Address: acc.Address, SentCount: 120, TransactionsSender: long}
	f.replies["DETS"] = append([]byte("AC"), big.ReplyBytes()...)
	if n, recent, err := c.SentHistory(addr(t, acc.Address[:])); err != nil || n != 120 || len(recent) != 50 || recent[49][0] != 50 {
		t.Fatalf("long SentHistory = %d, %d hashes, %v", n, len(recent), err)
	}
	f.replies["DETS"] = append([]byte("AC"), acc.ReplyBytes()...)
	// More hashes than the count: a malformed answer, never trusted.
	acc.SentCount = 1
	f.replies["DETS"] = append([]byte("AC"), acc.ReplyBytes()...)
	if _, _, err := c.SentHistory(addr(t, acc.Address[:])); err == nil {
		t.Fatal("inconsistent history accepted")
	}
	// Fewer hashes than min(count, 50): a hole in the node's index, which
	// would misalign the list with the counter.
	acc.SentCount = 3
	f.replies["DETS"] = append([]byte("AC"), acc.ReplyBytes()...)
	if _, _, err := c.SentHistory(addr(t, acc.Address[:])); err == nil {
		t.Fatal("short history list accepted")
	}
	acc.SentCount = 2
	f.replies["DETS"] = append([]byte("AC"), acc.ReplyBytes()...)
	if _, _, err := c.SentHistory(addr(t, acc.Address[:])); err != nil {
		t.Fatalf("complete history refused: %v", err)
	}
	f.replies["DETS"] = []byte("Timeout")
	if _, _, err := c.SentHistory(addr(t, acc.Address[:])); err == nil {
		t.Fatal("timeout read as an empty history")
	}
}

func TestVoidFinalBoundary(t *testing.T) {
	const seen = 1000
	if VoidFinal(seen, seen+common.MaxForkRewindDepth) {
		t.Fatal("a void a rewind can still undo counted as final")
	}
	if !VoidFinal(seen, seen+common.MaxForkRewindDepth+1) {
		t.Fatal("a void past the rewind depth not final")
	}
}

// R2-SALE-02 review F1: the void's block comes from the node's record; any
// reply but the two VOID shapes is an error, never "not voided".
func TestParseVOID(t *testing.T) {
	rec := append([]byte("CX"), common.VoidedRecord(1040, common.VoidedCancelled)...)
	if h, v, err := ParseVOID(rec); err != nil || !v || h != 1040 {
		t.Fatalf("voided: %d %v %v", h, v, err)
	}
	if h, v, err := ParseVOID([]byte("CX")); err != nil || v || h != 0 {
		t.Fatalf("not voided: %d %v %v", h, v, err)
	}
	for _, r := range [][]byte{[]byte("Invalid operation"), []byte("VOID: needs a 32-byte transaction hash"), []byte("VOID: cannot read the void record: x"), []byte("Timeout"), nil, rec[:10], append([]byte("CX"), make([]byte, 9)...)} {
		if _, _, err := ParseVOID(r); err == nil {
			t.Fatalf("%q read as an answer", r)
		}
	}
}

// Beside a node without TIPS - it answers "Invalid operation", or only STAT
// carries the height - the height and the rewind sequence are errors, never a
// height paired with sequence 0. So is a rewind under way.
func TestRPCClientTipNeedsTIPS(t *testing.T) {
	stat, _ := common.Marshal(struct {
		Height int64 `json:"height"`
	}{77}, common.StatDBPrefix)
	for name, reply := range map[string][]byte{
		"older node": []byte("Invalid operation"),
		"rewinding":  common.TipReply(5, 77),
	} {
		f := &fakeCall{replies: map[string][]byte{"STAT": stat, "TIPS": reply}}
		c := &RPCClient{call: f.call, guard: func() error { return nil }}
		if h, seq, err := c.Tip(); err == nil {
			t.Errorf("%s: Tip = %d %d, want an error", name, h, seq)
		}
		if h, err := c.Height(); err == nil {
			t.Errorf("%s: Height = %d, want an error", name, h)
		}
	}
}
