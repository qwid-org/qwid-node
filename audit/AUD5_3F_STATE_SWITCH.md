# Stage 3F state switch

## Verification before the switch

The independent engine review closed at `3ef4d47`. Replacing a branch at the same height invalidates the rewind walker, and native leaf hashing releases the reader lock. The reviewer verified both corrections under the race detector. The engine reference vectors match `b6cd4be`.

The map and store differential at `760f5ae` compared 10,000 generated steps. The race-enabled verification took 9.900 seconds. The full suite and the race suites for account, blocks, core/stateDB, services and RPC passed. The working tree was clean before the mechanical rename.

## Snapshot callers before conversion

```text
blocks/persistPoint.go:21 if err := account.StoreAccounts(h); err != nil {
blocks/persistPoint.go:24 if err := account.StoreStakingAccounts(h); err != nil {
blocks/persistPoint.go:27 if err := account.StoreViewInputs(h); err != nil {
blocks/persistPoint.go:29 } else if err := account.PruneViewInputs(h); err != nil {
blocks/persistPoint.go:34 if err := account.StoreDexAccounts(h); err != nil {
cmd/checkSupply/main.go:114 if err := account.LoadAccounts(height); err != nil {
cmd/checkSupply/main.go:117 if err := account.LoadStakingAccounts(height); err != nil {
cmd/checkSupply/main.go:174 if err := account.LoadAccounts(height); err != nil {
cmd/mining/main.go:119 err = account.LoadAccounts(-1)
cmd/mining/main.go:128 err = account.StoreAccounts(0)
cmd/mining/main.go:135 err = account.StoreDexAccounts(0)
cmd/mining/main.go:142 err = account.StoreStakingAccounts(0)
cmd/mining/main.go:150 err = account.LoadAccounts(-1)
cmd/mining/main.go:161 account.StoreAccounts(-1)
cmd/mining/main.go:166 err = account.LoadDexAccounts(-1)
cmd/mining/main.go:177 account.StoreDexAccounts(-1)
cmd/mining/main.go:182 err = account.LoadStakingAccounts(-1)
cmd/mining/main.go:193 account.StoreStakingAccounts(-1)
cmd/scanChain/main.go:132 if err := account.LoadAccounts(ah); err == nil {
genesis/genesis.go:540 err = account.StoreStakingAccounts(0)
internal/wiredchain/chain.go:231 for _, store := range []func(int64) error{account.StoreAccounts, account.StoreStakingAccounts, account.StoreViewInputs, account.StoreDexAccounts} {
services/helperLoadBlockchain.go:88 if err := account.LoadAccounts(height); err != nil {
services/helperLoadBlockchain.go:91 if err := account.LoadStakingAccounts(height); err != nil {
services/helperLoadBlockchain.go:94 if err := account.LoadDexAccounts(height); err != nil {
services/helperReset.go:126 if err := account.CheckSnapshotsLoadable(h); err != nil {
services/helperReset.go:272 if err := account.LoadAccounts(height); err != nil {
services/helperReset.go:276 if err := account.LoadStakingAccounts(height); err != nil {
services/helperReset.go:282 if err := account.LoadDexAccounts(height); err != nil {
services/syncService/onmessage.go:1373 if err := account.StoreAccounts(hNow); err != nil {
services/syncService/onmessage.go:1379 if err := account.StoreStakingAccounts(hNow); err != nil {
services/syncService/onmessage.go:1382 if err := account.StoreViewInputs(hNow); err != nil {
services/syncService/onmessage.go:1384 } else if err := account.PruneViewInputs(hNow); err != nil {
services/syncService/onmessage.go:1392 if err := account.StoreDexAccounts(hNow); err != nil {
```

The live commit and kept-suffix writer enter through `blocks.StorePersistPoint`. Sync also has a timed batch-end writer. Historical eligibility uses NW in addition to the snapshot families. The internal wired-chain fixture persists through a list of function values and also checks the snapshot height markers.

## Writer ownership

Live block application in `services/nonceService/onmessage.go` and the sync batch in `services/syncService/onmessage.go` take `common.BlockMutex`. The fork-suffix and reset entry points take the same lock before replay and rewind. The producer holds it around its candidate root in `services/blockCreation.go`. Native writes in block evaluation and EVM balance bridging run inside these calls.

Genesis initialization in `cmd/mining/main.go` runs before block processing starts and currently calls `genesis.InitGenesis(true)` without taking that lock. The wired-chain fixture also constructs state in a single goroutine. These paths need explicit writer ownership for the assertion build.
