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
