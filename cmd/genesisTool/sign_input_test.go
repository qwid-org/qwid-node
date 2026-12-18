package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSignRejectsInvalidInputBeforeWriting(t *testing.T) {
	tests := []struct{ name, input, want string }{
		{"unknown genesis field", `{"chain_idx":1}`, `unknown field "chain_idx"`},
		{"unknown transaction field", `{"transactions":[{"escrow_transaction_delay":10}]}`, `unknown field "escrow_transaction_delay"`},
		{"unknown staking field", `{"staked_balances":[{"locked_amout":100}]}`, `unknown field "locked_amout"`},
		{"short bare staking address", `{"staked_balances":[{"account":"` + strings.Repeat("ab", 19) + `"}]}`, "staked_balances[0].account"},
		{"long bare staking address", `{"staked_balances":[{"account":"` + strings.Repeat("ab", 21) + `"}]}`, "staked_balances[0].account"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "genesis.json")
			require.NoError(t, os.WriteFile(path, []byte(tt.input), 0o600))
			_, err := signFile(path, path, nil)
			require.ErrorContains(t, err, tt.want)
			after, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, tt.input, string(after))
		})
	}
}
