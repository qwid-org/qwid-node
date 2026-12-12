package serverrpc

import (
	"bytes"
	"encoding/json"
	"net"
	"net/rpc"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/wallet"
)

func TestRPCRequestBudgetResetsOnReusedConnection(t *testing.T) {
	server, client := net.Pipe()
	defer client.Close()
	client.SetDeadline(time.Now().Add(10 * time.Second))
	srv := rpc.NewServer()
	if err := srv.Register(&Listener{}); err != nil {
		t.Fatal(err)
	}
	go srv.ServeCodec(newLimitedCodec(server))
	c := rpc.NewClient(client)
	defer c.Close()
	// Two individually valid frames exceed one request's budget together.
	payload := make([]byte, int(common.MaxMsgSizeRPC)/2+1024)
	for i := 0; i < 2; i++ {
		var reply []byte
		if err := c.Call("Listener.Send", payload, &reply); err != nil {
			t.Fatal(err)
		}
	}
}
func TestRPCRejectsOversizeRequest(t *testing.T) {
	server, client := net.Pipe()
	defer client.Close()
	client.SetDeadline(time.Now().Add(10 * time.Second))
	srv := rpc.NewServer()
	if err := srv.Register(&Listener{}); err != nil {
		t.Fatal(err)
	}
	go srv.ServeCodec(newLimitedCodec(server))
	c := rpc.NewClient(client)
	defer c.Close()
	var reply []byte
	if err := c.Call("Listener.Send", make([]byte, int(common.MaxMsgSizeRPC)+(128<<10)), &reply); err == nil {
		t.Fatal("request above wire limit accepted")
	}
}

func TestWalletRPCOnlyReturnsPublicView(t *testing.T) {
	old := wallet.GetActiveWallet()
	defer wallet.SetActiveWallet(old)
	w := &wallet.Wallet{WalletNumber: 42, EncryptedMnemonic: []byte("fixture")}
	wallet.SetActiveWallet(w)
	var got []byte
	handleWALL(nil, &got)
	want, err := json.Marshal(w.PublicView())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("WALL differs from the public wallet view")
	}
}

// LEDGER-17: WALL answers exactly the allow-listed public fields, by JSON
// path, for a wallet holding everything a wallet file can: a phrase, a
// recovery root, a salt, an IV, encrypted keys and an archive.
func TestWALLAnswersOnlyAllowListedFields(t *testing.T) {
	old := wallet.GetActiveWallet()
	defer wallet.SetActiveWallet(old)
	acc := wallet.Account{EncryptedSecretKey: []byte("sk"), PublicKey: common.PubKey{ByteValue: []byte{1}}}
	w := &wallet.Wallet{WalletNumber: 42, EncryptedMnemonic: []byte("phrase"), EncryptedRecoveryRoot: []byte("root"),
		Iv: []byte("iv"), KdfSalt: []byte("salt"), HomePath: "/home", SigName: "a", SigName2: "b",
		Account1: acc, Account2: acc, Accounts: map[string]wallet.Account{"a": acc}}
	wallet.SetActiveWallet(w)
	var reply []byte
	handleWALL(nil, &reply)
	var v any
	if err := json.Unmarshal(reply, &v); err != nil {
		t.Fatalf("WALL reply %q: %v", reply, err)
	}
	got := map[string]bool{}
	var walk func(any, string)
	walk = func(v any, prefix string) {
		switch x := v.(type) {
		case map[string]any:
			for k, e := range x {
				got[prefix+k] = true
				walk(e, prefix+k+".")
			}
		case []any:
			for _, e := range x {
				walk(e, prefix)
			}
		}
	}
	walk(v, "")
	want := map[string]bool{"wallet_number": true, "sig_name": true, "sig_name_2": true}
	addr := func(p string) { want[p] = true } // an address is one text value
	addr("main_address")
	for _, a := range []string{"account_1", "account_2"} {
		want[a], want[a+".public_key"], want[a+".public_key.byte_value"], want[a+".public_key.primary"] = true, true, true, true
		addr(a + ".public_key.address")
		addr(a + ".public_key.mainAddress")
		addr(a + ".address")
	}
	for p := range got {
		if !want[p] {
			t.Errorf("WALL answers %q, which is not on the allow list", p)
		}
	}
	for p := range want {
		if !got[p] {
			t.Errorf("WALL lacks the public field %q", p)
		}
	}
}
