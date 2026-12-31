package main

import (
	"fmt"
	"time"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// policyFeeNotice is the operator's line about the rules that begin at a
// height without a new genesis; "" once they have begun.
func policyFeeNotice(height int64) string {
	from := blocks.PolicyFeeActivation()
	if height >= from {
		return ""
	}
	return fmt.Sprintf("network rules: from block %d on, fee limits of escrow and multisig accounts, no QWD price in blocks, random seeds fixed in advance, and nothing sent to delegated account 512 (this node is at %d and is ready)", from, height)
}

// announcePolicyFeeRule logs it at start and once an hour until the rule has
// begun or done closes.
func announcePolicyFeeRule(done <-chan struct{}) {
	tick := time.NewTicker(time.Hour)
	defer tick.Stop()
	for {
		line := policyFeeNotice(common.GetHeight())
		if line == "" {
			return
		}
		logger.GetLogger().Println(line)
		select {
		case <-done:
			return
		case <-tick.C:
		}
	}
}
