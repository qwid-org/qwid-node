package genesis

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestDocsNameOnlyExistingThings(t *testing.T) {
	commands := regexp.MustCompile(`go run \./cmd/([[:alnum:]_-]+)`)
	for _, name := range []string{"CLAUDE.md", "README.md"} {
		data, err := os.ReadFile(filepath.Join("..", name))
		if err != nil {
			t.Fatal(err)
		}
		body := string(data)
		for _, retired := range strings.Fields("cmd/checkEVMState PersistEVMStateOrDie StoreAccounts StoreStakingAccounts StoreDexAccounts CheckSnapshotsLoadable StakingDetailsRetentionBlocks UseMemEVMBackendForTest ReadStakingSnapshotNear withdrawQWD") {
			if strings.Contains(body, retired) {
				t.Errorf("%s documents retired %s", name, retired)
			}
		}
		for _, current := range strings.Fields("cmd/checkState NV NT NW HK PersistStateOrDie HistoricalView DexMinimumLiquidity ChainTag") {
			if !strings.Contains(body, current) {
				t.Errorf("%s omits %s", name, current)
			}
		}
		for _, m := range commands.FindAllStringSubmatch(body, -1) {
			info, err := os.Stat(filepath.Join("..", "cmd", m[1]))
			if err != nil || !info.IsDir() {
				t.Errorf("%s refers to missing command %s", name, m[1])
			}
		}
	}
}
