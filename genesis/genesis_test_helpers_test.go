package genesis

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/pubkeys"
)

func withTempRegistry(t *testing.T) {
	t.Helper()
	db := &database.BlockchainDB{}
	pdb, err := db.InitPermanent(filepath.Join(t.TempDir(), "blockchain"))
	if err != nil {
		t.Skipf("RocksDB unavailable: %v", err)
	}
	savedDB, savedTrie := database.MainDB, pubkeys.GlobalMerkleTree
	database.MainDB = pdb
	pubkeys.InitPermanentTrie()
	t.Cleanup(func() {
		pdb.Close()
		database.MainDB, pubkeys.GlobalMerkleTree = savedDB, savedTrie
	})
}

func newPubKeyHex(t *testing.T, sigName string) string {
	t.Helper()
	var s oqs.Signature
	defer s.Clean()
	if err := s.Init(sigName, nil); err != nil {
		t.Skipf("liboqs unavailable: %v", err)
	}
	pub, err := s.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(pub)
}

// Configs without the field keep their digest, so their signatures stay
// valid; a config that sets it is covered by the digest like any other field.
func TestOperatorPubKey2OmittedKeepsDigest(t *testing.T) {
	g := Genesis{ChainID: 23, OperatorPubKey: "aa"}
	b, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte("operator_pub_key_2")) {
		t.Fatal("an unset operator_pub_key_2 enters the digested JSON and would invalidate signed configs")
	}
	d0, _ := GenesisConfigDigest(g)
	g.OperatorPubKey2 = "bb"
	if d1, _ := GenesisConfigDigest(g); d0 == d1 {
		t.Fatal("operator_pub_key_2 is not covered by the genesis digest")
	}
}
