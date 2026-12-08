package genesis

import (
	"encoding/hex"
	"reflect"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/params"
)

// Ruling R14 (Task 11 fix round 1): the EVM gas schedule and fork set reach
// the protocol digest mechanically - EVMGasSchedule hashes every numeric
// parameter of package params, EVMForks spells out the chain config the node
// executes with - not only through the hand-bumped EVMRules string.

// paramsExclusions are the exported values of package params that are not
// EVM parameters QWID executes with, each with its reason. Everything else in
// params is in the gas schedule (evmGasScheduleTable) or is the chain config
// of EVMForks.
func paramsExclusions() map[string]string {
	ex := map[string]string{}
	add := func(why, names string) {
		for _, n := range strings.Fields(names) {
			ex[n] = why
		}
	}
	add("Ethash difficulty (big.Int), QWID has its own difficulty controller and never reads it",
		`DifficultyBoundDivisor GenesisDifficulty MinimumDifficulty DurationLimit`)
	add("Ether denomination names, no QWID code path reads them", `Wei GWei Ether`)
	add("Ethereum light-client and pruning parameters", `BloomBitsBlocks BloomBitsBlocksClient BloomConfirms
		CHTFrequency BloomTrieFrequency HelperTrieConfirmations HelperTrieProcessConfirmations CheckpointFrequency
		CheckpointProcessConfirmations FullImmutabilityThreshold LightImmutabilityThreshold`)
	add("Ethereum DAO fork data", `DAOForkBlockExtra DAOForkExtraRange DAORefundContract`)
	add("go-ethereum client version", `VersionMajor VersionMinor VersionPatch VersionMeta Version VersionWithMeta`)
	add("Ethereum bootnodes", `MainnetBootnodes RopstenBootnodes SepoliaBootnodes RinkebyBootnodes GoerliBootnodes
		KilnBootnodes V5Bootnodes`)
	add("Ethereum network genesis hashes, checkpoints and chain configs other than the one QWID executes with",
		`MainnetGenesisHash RopstenGenesisHash SepoliaGenesisHash RinkebyGenesisHash GoerliGenesisHash
		KilnGenesisHash TrustedCheckpoints CheckpointOracles MainnetTerminalTotalDifficulty MainnetChainConfig
		MainnetTrustedCheckpoint MainnetCheckpointOracle RopstenChainConfig RopstenTrustedCheckpoint
		RopstenCheckpointOracle SepoliaChainConfig SepoliaTrustedCheckpoint RinkebyChainConfig
		RinkebyTrustedCheckpoint RinkebyCheckpointOracle GoerliChainConfig GoerliTrustedCheckpoint
		GoerliCheckpointOracle AllCliqueProtocolChanges TestChainConfig TestRules NetworkNames`)
	return ex
}

// TestEVMGasScheduleCoversParams: every exported const and var of package
// params is in the gas schedule, is the executed chain config
// (AllEthashProtocolChanges, line EVMForks), or is excluded with a reason -
// a new gas constant fails here until it enters the schedule.
func TestEVMGasScheduleCoversParams(t *testing.T) {
	inSchedule := map[string]bool{}
	for _, p := range evmGasScheduleTable() {
		if inSchedule[p.name] {
			t.Errorf("%s twice in the gas schedule", p.name)
		}
		inSchedule[p.name] = true
	}
	ex := paramsExclusions()
	seen := map[string]bool{}
	for _, v := range exportedValues(t, "params", "../params") {
		name := strings.TrimPrefix(v, "params.")
		seen[name] = true
		_, out := ex[name]
		switch {
		case name == "AllEthashProtocolChanges":
			if inSchedule[name] || out {
				t.Errorf("%s is the executed chain config (EVMForks), not a schedule entry or an exclusion", name)
			}
		case inSchedule[name] && out:
			t.Errorf("params.%s is in the gas schedule and excluded", name)
		case !inSchedule[name] && !out:
			t.Errorf("params.%s is neither in the EVM gas schedule (genesis/evmRules.go) nor excluded with a reason", name)
		}
	}
	for n := range inSchedule {
		if !seen[n] {
			t.Errorf("gas schedule entry %s names no params value", n)
		}
	}
	for n := range ex {
		if !seen[n] {
			t.Errorf("exclusion %s names no params value (remove it)", n)
		}
	}
}

// TestEVMGasScheduleChangesDigest: one gas constant of another value in a
// stubbed copy of the schedule - another binary - gives another
// EVMGasSchedule line and another protocol digest.
func TestEVMGasScheduleChangesDigest(t *testing.T) {
	before := ProtocolConstantsDigest()
	table := evmGasScheduleTable()
	for i := range table {
		if table[i].name == "SstoreSetGas" {
			table[i].value = "20001"
		}
	}
	stub, err := evmGasScheduleDigest(table)
	if err != nil {
		t.Fatal(err)
	}
	real, err := evmGasScheduleDigest(evmGasScheduleTable())
	if err != nil {
		t.Fatal(err)
	}
	if stub == real {
		t.Fatal("a changed gas constant left the schedule hash unchanged")
	}
	lines := ProtocolConstants()
	found := false
	for i, l := range lines {
		if strings.HasPrefix(l, "EVMGasSchedule=") {
			if l != "EVMGasSchedule="+hex.EncodeToString(real[:]) {
				t.Fatalf("listed %q, schedule hash %x", l, real)
			}
			lines[i] = "EVMGasSchedule=" + hex.EncodeToString(stub[:])
			found = true
		}
	}
	if !found {
		t.Fatal("no EVMGasSchedule line")
	}
	setProtocolConstantsForTest(t, lines)
	if ProtocolConstantsDigest() == before {
		t.Fatal("a changed gas constant left the protocol digest unchanged")
	}
}

// TestEVMGasScheduleFormula: H(LB("QWID-evm-gas-v1") || u32BE(n) ||
// LB("name=value")...), names sorted - the canonical-list digest of common.
func TestEVMGasScheduleFormula(t *testing.T) {
	got, err := evmGasScheduleDigest([]evmGasParam{{"B", "2"}, {"A", "1"}})
	if err != nil {
		t.Fatal(err)
	}
	want, err := common.CanonicalListDigest("QWID-evm-gas-v1", []string{"A=1", "B=2"})
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("%x, want %x", got, want)
	}
	for _, p := range evmGasScheduleTable() {
		if p.name == "SstoreSetGas" && p.value != "20000" {
			t.Errorf("SstoreSetGas=%s", p.value)
		}
		if p.name == "Bls12381MultiExpDiscountTable" && !strings.HasPrefix(p.value, "1200,888,764,") {
			t.Errorf("Bls12381MultiExpDiscountTable=%s", p.value)
		}
	}
}

// pinnedEVMForks is the fork set QWID executes: every fork through the
// Merge (Berlin access lists, London, Merge instruction set), no Shanghai or
// Cancun, chain id from genesis. A test failing here means the EVM rules
// changed: check consensus (this changes the protocol digest and the
// ChainTag; bump EVMRules) before updating the literal.
const pinnedEVMForks = "ArrowGlacierBlock=0,BerlinBlock=0,ByzantiumBlock=0,CancunBlock=nil,ChainID=chain_id," +
	"Clique=nil,ConstantinopleBlock=0,DAOForkBlock=nil,DAOForkSupport=false,EIP150Block=0," +
	"EIP150Hash=0000000000000000000000000000000000000000000000000000000000000000,EIP155Block=0,EIP158Block=0," +
	"Ethash=set,GrayGlacierBlock=0,HomesteadBlock=0,IstanbulBlock=0,LondonBlock=0,MergeNetsplitBlock=nil," +
	"MuirGlacierBlock=0,PetersburgBlock=0,Rules.IsBerlin=true,Rules.IsByzantium=true," +
	"Rules.IsConstantinople=true,Rules.IsEIP150=true,Rules.IsEIP155=true,Rules.IsEIP158=true," +
	"Rules.IsHomestead=true,Rules.IsIstanbul=true,Rules.IsLondon=true,Rules.IsMerge=true," +
	"Rules.IsPetersburg=true,Rules.IsShanghai=false,Rules.isCancun=false,ShanghaiBlock=nil," +
	"TerminalTotalDifficulty=nil,TerminalTotalDifficultyPassed=false"

// TestEVMForksPinned: the EVMForks line is the executed chain config
// (blocks.EVMChainConfig) and equals the pinned literal.
func TestEVMForksPinned(t *testing.T) {
	got := evmForks(blocks.EVMChainConfig())
	if got != pinnedEVMForks {
		t.Fatalf("the EVM fork set changed - check consensus, bump EVMRules, then update the literal:\n got  %s\n want %s",
			got, pinnedEVMForks)
	}
	if !containsString(ProtocolConstants(), "EVMForks="+pinnedEVMForks) {
		t.Fatal("the protocol constants do not carry the EVMForks line")
	}
}

// TestEVMForksCoverChainConfigAndRules: every field of params.ChainConfig
// and params.Rules is in the fork string - a field added to either fails here.
func TestEVMForksCoverChainConfigAndRules(t *testing.T) {
	s := "," + evmForks(blocks.EVMChainConfig()) + ","
	for _, c := range []struct {
		prefix string
		typ    reflect.Type
	}{{"", reflect.TypeOf(params.ChainConfig{})}, {"Rules.", reflect.TypeOf(params.Rules{})}} {
		for i := 0; i < c.typ.NumField(); i++ {
			name := c.typ.Field(i).Name
			if c.prefix == "Rules." && name == "ChainID" {
				continue // the chain id is ChainID=chain_id, once
			}
			if !strings.Contains(s, ","+c.prefix+name+"=") {
				t.Errorf("%s%s is not in the EVMForks string", c.prefix, name)
			}
		}
	}
	// The executed config carries the node's chain id (genesis chain_id),
	// which the JSON part of the digest covers.
	if blocks.EVMChainConfig().ChainID.Int64() != int64(common.GetChainID()) {
		t.Fatal("the executed chain config does not carry the genesis chain id")
	}
}

// TestHashTagLines (Task 11 fix round 1, minor 1): the consensus hash tags
// outside the scanned packages and the header's scheme-name field are lines.
func TestHashTagLines(t *testing.T) {
	for _, want := range []string{
		"StorageTreeTags=00,01", "ContractTreeTags=02,03", "RecordHashTag=04", "TokenHashTag=05",
		"TxMerkleTags=00,01", "SchemeNameFieldBytes=20",
	} {
		if !containsString(ProtocolConstants(), want) {
			t.Errorf("no line %q", want)
		}
	}
}
