// registerPubKey is a DEVELOPMENT tool: it writes a public key directly into
// the LOCAL node database (blocks.StorePubKey + patricia trie), outside
// consensus. It refuses once the local chain holds any block above genesis
// (stage 2B): a key written here has none of the records a registration
// leaves (registration height and voucher slot, journal entry), so every rule
// that reads them would see a height-0, non-voidable key that survives every
// scheme break - and no other node has it. On a running chain the only way to
// register a key is a registration transaction. "list" and "header" only
// read, and work on any chain.
//
// Former use (before stage 2B, kept for a fresh development database only):
// Use case: a node cannot verify another validator's blocks because that
// validator's key for a newly voted-in signature scheme never propagated (the
// pre-fix self-registration bug). Injecting the peer's public key unblocks
// verification of the already-produced blocks.
//
// The key is self-certifying: its address is derived from the key bytes, so a
// wrong or tampered key simply registers a useless address and cannot hijack an
// existing one. The main address, however, decides whose identity the key is
// attached to - copy it exactly from the owning node.
//
// Usage (the node MUST be stopped - RocksDB allows one writer; operates on
// $HOME/.qwid/db/blockchain of the CURRENT user):
//
//	go run cmd/registerPubKey/main.go [-dev] <mainAddressHex> <pubKeyHex> <primary|secondary>
//	go run cmd/registerPubKey/main.go list <mainAddressHex>
//
// The owning node prints both values at startup (cmd/mining logs "MainAddress"
// and the "pub_key" / "pub_key_2" hex). "list" shows every key currently
// registered under a main address, with lengths - use it to confirm the
// injection landed in the database the node actually reads.
package main

import (
	"bufio"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/pubkeys"
)

func main() {
	logger.InitLogger()
	defer logger.CloseLogger()

	// -dev (first argument): the operator states this is a development
	// database that is not a node of a running network.
	dev := len(os.Args) > 1 && os.Args[1] == "-dev"
	if dev {
		os.Args = append(os.Args[:1], os.Args[2:]...)
	}

	if len(os.Args) == 3 && os.Args[1] == "list" {
		listKeys(os.Args[2])
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "header" {
		describeHeader(os.Args[2])
		return
	}
	if (len(os.Args) != 4 && len(os.Args) != 5) || (os.Args[3] != "primary" && os.Args[3] != "secondary") {
		fmt.Println("usage: registerPubKey [-dev] <mainAddressHex> <pubKeyHex> <primary|secondary> [<scheme name>]")
		fmt.Println("       the scheme name is part of the key's id; default: this build's default scheme of the slot")
		fmt.Println("       registerPubKey list <mainAddressHex>")
		fmt.Println("run only while the node is stopped")
		os.Exit(2)
	}
	mainAddrHex, pubKeyHex, slot := os.Args[1], os.Args[2], os.Args[3]
	primary := slot == "primary"
	scheme := common.SigName()
	if !primary {
		scheme = common.SigName2()
	}
	if len(os.Args) == 5 {
		scheme = os.Args[4]
	}

	mainAddrBytes, err := hex.DecodeString(mainAddrHex)
	if err != nil {
		fmt.Println("bad main address hex:", err)
		os.Exit(1)
	}
	mainAddress, err := common.BytesToAddress(mainAddrBytes)
	if err != nil {
		fmt.Println("bad main address:", err)
		os.Exit(1)
	}
	keyBytes, err := hex.DecodeString(pubKeyHex)
	if err != nil {
		fmt.Println("bad pubkey hex:", err)
		os.Exit(1)
	}
	address, err := common.KeyID(scheme, keyBytes)
	address.Primary = primary
	if err != nil {
		fmt.Println("cannot derive address from pubkey:", err)
		os.Exit(1)
	}
	// Built directly: any scheme name the operator gives is accepted.
	pk := common.PubKey{
		ByteValue:   keyBytes,
		Scheme:      scheme,
		Address:     address,
		MainAddress: mainAddress,
		Primary:     primary,
	}

	if !confirmLocalRegistration(bufio.NewReader(os.Stdin), mainAddrHex) {
		fmt.Println("not confirmed - nothing was written")
		os.Exit(1)
	}

	database.InitDB()
	defer database.CloseDB()
	if reason := runningChainRefusal(blocks.LoadHashOfBlock); reason != "" {
		fmt.Println(reason)
		os.Exit(1)
	}
	if reason := networkNodeRefusal(os.Getenv("HEIGHT_OF_NETWORK"), dev); reason != "" {
		fmt.Println(reason)
		os.Exit(1)
	}
	pubkeys.InitTrie()

	// One key, one identity (stage 2B, KEYS-01): a key whose record names
	// another identity stays with it; rewriting the record here would leave
	// the key in that identity's list under a record naming this one.
	bound, err := pubkeys.BoundElsewhereAsOf(address, mainAddress, pubkeys.NoHeightLimit)
	stopOnRegistryRead("cannot read the key record - nothing was written", err)
	if err != nil {
		fmt.Println("refusing: cannot read the key registry - nothing was written:", err)
		os.Exit(1)
	}
	if bound {
		fmt.Printf("refusing: key %s is bound to another identity - nothing was written\n", address.GetHex())
		os.Exit(1)
	}
	// Bind the key's address under the main address. Unlike the consensus path
	// (blocks.StorePubKeyInPatriciaTrie), this recovery tool also handles an
	// identity with NO trie yet whose key does not derive to the main address —
	// e.g. an identity created under a superseded scheme that never registered
	// on this chain: the operator explicitly asserts the binding here. The
	// list is read before anything is written: only an identity without one
	// starts one (AUD5-3A-1).
	addresses, err := pubkeys.LoadAddresses(mainAddress)
	stopOnRegistryRead("cannot read the key list - nothing was written", err)
	if err != nil {
		if !errors.Is(err, pubkeys.ErrKeyNotFound) {
			fmt.Println("refusing: cannot read the key list - nothing was written:", err)
			os.Exit(1)
		}
		addresses = []common.Address{}
	}

	if err := blocks.StorePubKey(pk); err != nil {
		fmt.Println("StorePubKey failed:", err)
		os.Exit(1)
	}
	present := false
	for _, a := range addresses {
		if a.GetHex() == address.GetHex() {
			present = true
			break
		}
	}
	if !present {
		addresses = append(addresses, address)
		tree, err := pubkeys.BuildMerkleTree(mainAddress, addresses, pubkeys.GlobalMerkleTree.DB)
		if err != nil {
			fmt.Println("BuildMerkleTree failed:", err)
			os.Exit(1)
		}
		if err := tree.StoreTree(mainAddress); err != nil {
			fmt.Println("StoreTree failed:", err)
			os.Exit(1)
		}
	}
	// A manually seeded development database gives this binding height zero.
	// Record that provenance explicitly for startup and the offline checker.
	rec, err := pubkeys.RegistrationRecord(address)
	if err != nil {
		fmt.Println("cannot read registration record:", err)
		os.Exit(1)
	}
	if rec == nil {
		if err := pubkeys.StoreRegistrationHeight(address, 0); err != nil {
			fmt.Println("cannot store development registration:", err)
			os.Exit(1)
		}
	}
	// Read back through the exact lookup the node's verifier uses.
	got, err := pubkeys.LoadPubKeyOfScheme(mainAddress, scheme)
	stopOnRegistryRead("the key was written but cannot be read back to verify it", err)
	if err != nil || got.GetHex() != pubKeyHex {
		fmt.Println("VERIFICATION FAILED: key not found back under the main address:", err)
		os.Exit(1)
	}
	fmt.Printf("registered and verified %s key of %d bytes as address %s under main address %s\n",
		slot, len(keyBytes), address.GetHex(), mainAddress.GetHex())
}

// describeHeader prints, for a stored block, exactly what its header
// verification will look for: the operator (main) address, which signature
// slot the header used, the scheme names from the header's own encryption
// config, and every key currently registered under that operator. The printed
// operator address is the exact value to pass to the register command.
func describeHeader(heightStr string) {
	height, err := strconv.ParseInt(heightStr, 10, 64)
	if err != nil {
		fmt.Println("bad height:", err)
		os.Exit(1)
	}
	database.InitDB()
	defer database.CloseDB()
	pubkeys.InitTrie()

	block, err := blocks.LoadBlock(height)
	if err != nil {
		fmt.Println("cannot load block", height, ":", err)
		os.Exit(1)
	}
	bh := block.GetHeader()
	operator := bh.OperatorAccount
	sig := bh.Signature.GetBytes()
	slot := "unknown (empty signature)"
	if primary, ok := common.SignatureFlag(sig); ok && primary {
		slot = "primary"
	} else if ok {
		slot = "secondary"
	} else if len(sig) > 0 {
		slot = fmt.Sprintf("invalid (slot flag %d)", sig[0])
	}
	fmt.Printf("block %d\n", height)
	fmt.Printf("  operator (main) address: %s\n", hex.EncodeToString(operator.GetBytes()))
	fmt.Printf("  header signed with:      %s key (signature %d bytes)\n", slot, len(sig))
	if sigName, sigName2, isPaused, isPaused2, err := block.GetSigNames(); err == nil {
		fmt.Printf("  header scheme config:    primary=%s (paused=%v)  secondary=%s (paused=%v)\n",
			sigName, isPaused, sigName2, isPaused2)
	} else {
		fmt.Println("  header scheme config:    unreadable:", err)
	}
	fmt.Println("  keys registered under this operator in THIS database:")
	addresses, err := pubkeys.LoadAddresses(operator)
	stopOnRegistryRead("cannot read the key list", err)
	if err != nil {
		fmt.Println("    none - no address trie:", err)
		return
	}
	for i, a := range addresses {
		s := "secondary"
		if a.Primary {
			s = "primary"
		}
		pk, err := pubkeys.LoadPubKey(a.GetBytes())
		stopOnRegistryRead("cannot read the key of "+a.GetHex(), err)
		if err != nil {
			fmt.Printf("    %d: %s address %s - NO KEY STORED (%v)\n", i, s, a.GetHex(), err)
			continue
		}
		fmt.Printf("    %d: %s address %s - key length %d bytes\n", i, s, a.GetHex(), len(pk.GetBytes()))
	}
}

// listKeys prints every key registered under a main address, newest last.
func listKeys(mainAddrHex string) {
	mainAddrBytes, err := hex.DecodeString(mainAddrHex)
	if err != nil {
		fmt.Println("bad main address hex:", err)
		os.Exit(1)
	}
	mainAddress, err := common.BytesToAddress(mainAddrBytes)
	if err != nil {
		fmt.Println("bad main address:", err)
		os.Exit(1)
	}
	database.InitDB()
	defer database.CloseDB()
	pubkeys.InitTrie()

	addresses, err := pubkeys.LoadAddresses(mainAddress)
	stopOnRegistryRead("cannot read the key list", err)
	if err != nil {
		fmt.Println("no address trie for this main address:", err)
		os.Exit(1)
	}
	for i, a := range addresses {
		slot := "secondary"
		if a.Primary {
			slot = "primary"
		}
		pk, err := pubkeys.LoadPubKey(a.GetBytes())
		stopOnRegistryRead("cannot read the key of "+a.GetHex(), err)
		if err != nil {
			fmt.Printf("%d: %s address %s - NO KEY STORED (%v)\n", i, slot, a.GetHex(), err)
			continue
		}
		fmt.Printf("%d: %s address %s - key length %d bytes\n", i, slot, a.GetHex(), len(pk.GetBytes()))
	}
}

// registryReadStop is the message the tool stops with when err is a failed
// read of the key registry (pubkeys.ErrRegistryRead, AUD5-3A-3), "" for any
// other error: a registry it cannot read is never shown as "no keys", and a
// write never starts on one.
func registryReadStop(what string, err error) string {
	if !errors.Is(err, pubkeys.ErrRegistryRead) {
		return ""
	}
	return fmt.Sprintf("refusing: %s: %v (check the disk and the database; run only while the node is stopped)", what, err)
}

// stopOnRegistryRead stops the tool (exit status 1) when err is a failed read
// of the key registry.
func stopOnRegistryRead(what string, err error) {
	if msg := registryReadStop(what, err); msg != "" {
		log.Fatal(msg)
	}
}

// runningChainRefusal refuses a local key write once the database holds a
// block above genesis (see the package comment); hashAt reads the stored
// block hash of a height.
func runningChainRefusal(hashAt func(height int64) ([]byte, error)) string {
	if h, err := hashAt(1); err == nil && len(h) > 0 {
		return "refusing: this database holds a chain above genesis. registerPubKey is a development tool for a fresh " +
			"database; on a running chain a key is registered only by a registration transaction (the key written here " +
			"would count as registered at height 0, survive every scheme break, and exist on this node alone). Nothing was written"
	}
	return ""
}

// networkNodeRefusal refuses a local key write on a node configured for a
// running network (HEIGHT_OF_NETWORK above 0 in its .env), even while its
// database is still empty - it is about to sync that network - unless the
// operator passed -dev.
func networkNodeRefusal(heightOfNetwork string, dev bool) string {
	if dev {
		return ""
	}
	if h, err := strconv.ParseInt(strings.TrimSpace(heightOfNetwork), 10, 64); err == nil && h > 0 {
		return "refusing: HEIGHT_OF_NETWORK is " + strconv.FormatInt(h, 10) + ", so this node belongs to a running network " +
			"and its database will hold that chain. Keys are registered there by registration transactions. Pass -dev as the " +
			"first argument only for a development database. Nothing was written"
	}
	return ""
}

// confirmLocalRegistration explains what a local registration does and
// requires the operator to type "register locally <first 8 hex of the main
// address>" (S10-04). The key goes into THIS node's registry only, outside
// consensus and outside the registration journal: the node starts accepting
// signatures the rest of the network does not, no rewind removes the entry,
// and nothing in later logs points back to it as the cause of a divergence.
func confirmLocalRegistration(r *bufio.Reader, mainAddrHex string) bool {
	prefix := strings.ToLower(mainAddrHex)
	if len(prefix) > 8 {
		prefix = prefix[:8]
	}
	want := "register locally " + prefix
	fmt.Println("WARNING: this writes the key into THIS node's registry only, outside consensus.")
	fmt.Println("  - this node will accept signatures by this key that other nodes reject;")
	fmt.Println("  - no rewind removes the entry (it is not in the registration journal);")
	fmt.Println("  - the network-wide way is a transaction carrying the pubkey (TxData.Pubkey).")
	fmt.Printf("Type %q to continue: ", want)
	line, _ := r.ReadString('\n')
	return strings.TrimSpace(line) == want
}
