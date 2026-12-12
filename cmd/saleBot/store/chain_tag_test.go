package store

import (
	"encoding/hex"
	"os"
	"strings"
	"testing"
)

var (
	netA = [32]byte{0xA1, 0x01}
	netB = [32]byte{0xB2, 0x02}
)

// Stage 2A: the first run against a node records that node's ChainTag, durably
// (hex), and the same tag again is fine.
func TestSaleBotPinsTagOnFirstRun(t *testing.T) {
	s, p := open(t)
	if err := s.PinChainTag(netA); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"ChainTag":"`+hex.EncodeToString(netA[:])+`"`) {
		t.Fatalf("tag not stored as hex: %s", raw)
	}
	s2, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := s2.PinChainTag(netA); err != nil {
		t.Fatalf("same tag after a restart: %v", err)
	}
	if err := s2.PinChainTag([32]byte{}); err == nil {
		t.Fatal("zero tag accepted")
	}
}

// A store from one network never drives deliveries on another.
func TestSaleBotRefusesOtherTag(t *testing.T) {
	s, p := open(t)
	if err := s.PinChainTag(netA); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	err = s2.PinChainTag(netB)
	if err == nil {
		t.Fatal("store of network A accepted a node of network B")
	}
	if !strings.Contains(err.Error(), hex.EncodeToString(netA[:])) || !strings.Contains(err.Error(), hex.EncodeToString(netB[:])) {
		t.Fatalf("refusal does not name both networks: %v", err)
	}
	s3, _ := Open(p)
	if err := s3.PinChainTag(netA); err != nil {
		t.Fatalf("the stored tag was changed by the refused pin: %v", err)
	}
}

// A store from before the tag existed, holding purchases, belongs to the chain
// before the new genesis: refused.
func TestSaleBotRefusesUntaggedStoreWithRecords(t *testing.T) {
	s, p := open(t)
	if err := s.Put(rec(1, StateSeen)); err != nil {
		t.Fatal(err)
	}
	err := s.PinChainTag(netA)
	if err == nil {
		t.Fatal("untagged store with purchase records adopted")
	}
	if !strings.Contains(err.Error(), "before the new genesis") {
		t.Fatalf("refusal does not tell the operator why: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(p)
	if strings.Contains(string(raw), "ChainTag") {
		t.Fatalf("refused store was tagged: %s", raw)
	}
}

// An untagged store without purchase records is simply adopted.
func TestSaleBotAdoptsUntaggedEmptyStore(t *testing.T) {
	s, p := open(t)
	if err := s.SetLastEthBlock(42); err != nil { // an earlier run that saw no purchase
		t.Fatal(err)
	}
	if err := s.PinChainTag(netA); err != nil {
		t.Fatalf("empty untagged store refused: %v", err)
	}
	s2, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := s2.PinChainTag(netB); err == nil {
		t.Fatal("adopted store not pinned")
	}
	if s2.LastEthBlock() != 42 {
		t.Fatalf("adoption lost the store's state: %d", s2.LastEthBlock())
	}
}

// Fix round 1: an untagged store without purchases but with the hot
// account's sent-history guard state also belongs to the old chain.
func TestSaleBotRefusesUntaggedStoreWithHotSentState(t *testing.T) {
	for name, set := range map[string]func(*Store) error{
		"checked index": func(s *Store) error { return s.SetHotSentChecked(3) },
		"acked tx":      func(s *Store) error { return s.AckHotTx([32]byte{7}, "sweep") },
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := open(t)
			if err := set(s); err != nil {
				t.Fatal(err)
			}
			err := s.PinChainTag(netA)
			if err == nil || !strings.Contains(err.Error(), "before the new genesis") {
				t.Fatalf("got %v", err)
			}
		})
	}
}
