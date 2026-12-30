package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/contracttool"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

func TestDeploymentReply(t *testing.T) {
	tx := transactionsDefinition.Transaction{
		TxData:    transactionsDefinition.TxData{Recipient: common.EmptyAddress(), OptData: []byte{1, 2, 3}},
		Signature: common.Signature{ByteValue: make([]byte, common.SignatureLength()+1)}, // flag 0
	}
	tx.Hash.Set([]byte(strings.Repeat("h", common.HashLength)))
	tx.RecordExecution("", nil)
	hash := tx.Hash.GetBytes()
	reply := func(loc string) []byte {
		return append(append([]byte("TX"), byte(len(loc))), append([]byte(loc), tx.GetBytes()...)...)
	}
	got, err := deployment(hash, reply("confirmed_db"))
	if err != nil || !transactionsDefinition.IsContractDeployment(got) || string(got.TxData.OptData) != "\x01\x02\x03" {
		t.Fatalf("%+v, %v", got, err)
	}
	if result, _ := got.ExecutionResult(); result != "completed" {
		t.Fatalf("result %q", result)
	}
	for why, r := range map[string][]byte{
		"does not know":   []byte("TX"),
		"not confirmed":   reply("memory_main"),
		"unexpected DETS": []byte("Timeout"),
	} {
		if _, err := deployment(hash, r); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%.20q: %v, want %q", r, err, why)
		}
	}
	if _, err := deployment(make([]byte, common.HashLength), reply("confirmed_db")); err == nil {
		t.Error("another transaction was taken")
	}
}

func TestWrite(t *testing.T) {
	dir := t.TempDir()
	v := contracttool.VerifiedSource{Address: strings.Repeat("ab", 20), Name: "A", Source: "contract A { /* <&> */ }\r\n", ABI: json.RawMessage(`[{"type":"fallback"}]`)}
	for range 2 { // the second replaces the first
		path, err := write(dir, v)
		if err != nil || path != filepath.Join(dir, v.Address+".json") {
			t.Fatal(path, err)
		}
	}
	b, err := os.ReadFile(filepath.Join(dir, v.Address+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var got contracttool.VerifiedSource
	if err := json.Unmarshal(b, &got); err != nil || !reflect.DeepEqual(got, v) {
		t.Fatalf("%+v, %v", got, err)
	}
	v.Source = strings.Repeat("x", contracttool.MaxVerifiedBytes)
	if _, err := write(dir, v); err == nil {
		t.Error("a record over the explorer's bound was written")
	}
	if left, _ := os.ReadDir(dir); len(left) != 1 {
		t.Errorf("%d files left, want the record alone", len(left))
	}
}
