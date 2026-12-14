// Package chainparams sets, from genesis.json and without loading a wallet or
// the genesis package, the chain parameters the offline tools
// (cmd/scanChain, cmd/checkSupply) need: the total supply and the attestation
// parameters, without which the blocks of a chain with attestations do not
// decode ("wrongly decompile block").
package chainparams

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/qwid-org/qwid-node/common"
)

// DefaultGenesisPath is the node's genesis.json, ~/.qwid/genesis/config/genesis.json.
func DefaultGenesisPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".qwid", "genesis", "config", "genesis.json"), nil
}

// ApplyGenesisFile reads the genesis config at path, applies its total supply
// and attestation parameters to common (as genesis.applyAttestationParams
// does: attestation_slots always, the other two only when present) and
// returns the total supply.
func ApplyGenesisFile(path string) (int64, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	var g struct {
		EVMAliases                  map[string]string `json:"evm_aliases"`
		ConsensusRules              string            `json:"consensus_rules"`
		MaxTotalSupply              int64             `json:"max_total_supply"`
		InitSupply                  int64             `json:"init_supply"`
		AttestationSlots            int64             `json:"attestation_slots"`
		AttestationProducerPerMille int64             `json:"attestation_producer_per_mille"`
		MinStakingForAttester       int64             `json:"min_staking_for_attester"`
	}
	if err := json.Unmarshal(content, &g); err != nil {
		return 0, err
	}
	if err := common.MaxTotalSupplyRefusal(g.MaxTotalSupply, g.InitSupply); err != nil {
		return 0, fmt.Errorf("genesis.json: %w", err)
	}
	if !common.SupportsConsensusRules(g.ConsensusRules) {
		return 0, fmt.Errorf("unknown consensus_rules %q", g.ConsensusRules)
	}
	table, err := common.ParseEVMAliases(g.EVMAliases)
	if err != nil {
		return 0, err
	}
	common.SetGenesisEVMAliases(table)
	common.ConsensusRules = g.ConsensusRules
	common.MaxTotalSupply = g.MaxTotalSupply
	common.AttestationSlots = g.AttestationSlots
	if g.AttestationProducerPerMille != 0 {
		common.AttestationProducerPerMille = g.AttestationProducerPerMille
	}
	if g.MinStakingForAttester != 0 {
		common.MinStakingForAttester = g.MinStakingForAttester
	}
	return g.MaxTotalSupply, nil
}

// ApplyDefaultGenesis is ApplyGenesisFile on DefaultGenesisPath.
func ApplyDefaultGenesis() (int64, error) {
	path, err := DefaultGenesisPath()
	if err != nil {
		return 0, err
	}
	return ApplyGenesisFile(path)
}
