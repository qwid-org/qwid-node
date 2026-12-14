//go:build qwid256

package common

import (
	"encoding/hex"
	"testing"
)

func TestPQ256EVMAliases(t *testing.T) {
	var id Address
	id.Primary = true
	id.ByteValue[0] = 1
	other := id
	other.ByteValue[0] = 2
	var alias [20]byte
	alias[0] = 0xfe
	key := hex.EncodeToString(alias[:])
	table, err := ParseEVMAliases(map[string]string{id.GetHex(): key})
	if err != nil {
		t.Fatal(err)
	}
	SetGenesisEVMAliases(table)
	t.Cleanup(func() { SetGenesisEVMAliases(nil) })
	if got, err := EVMAddress(id); got != alias || err != nil {
		t.Fatal(got, err)
	}
	if got := FromEVMAddress(alias); got != id {
		t.Fatal(got)
	}
	if _, err := EVMAddress(other); err == nil {
		t.Fatal("unregistered identity assigned an alias")
	}
	if _, err := EVMAddress(BytesToVMAddress(alias[:])); err == nil {
		t.Fatal("embedded alias accepted as a second owner")
	}
	if _, err := ParseEVMAliases(map[string]string{id.GetHex(): key, other.GetHex(): key}); err == nil {
		t.Fatal("duplicate alias accepted")
	}
}
