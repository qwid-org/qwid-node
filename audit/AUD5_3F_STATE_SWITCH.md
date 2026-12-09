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

Genesis takes the block mutex before processing transactions. The wired-chain fixture takes it while constructing the initial state, sealing candidates and applying live blocks.

## Conversion of the callers listed above

| Caller | Conversion |
| --- | --- |
| blocks/persistPoint.go, sync batch end, kept-suffix persist, genesis persist, wiredchain persist | 33c4fe7 added the atomic persist. Task 23.5 removes the snapshot calls. |
| services/helperReset.go, including pruning above the target | 37900f1 switched rewind to the journal. 4169e51 handles a reset to the current durable height. |
| services/helperLoadBlockchain.go and blocks.InitStateDB | 9777607 binds the reopened store and reads the mirrors. Task 23.5 enables that path unconditionally. |
| cmd/mining, cmd/checkSupply, cmd/scanChain | Task 23.5 removes startup and shutdown snapshots, reads historical totals from NW and uses the store for account reads. |

A missing SC marker can be skipped during a candidate search. A present marker that conflicts with the journal roots stops the node before any block is removed. With durable height 86 and a conflicting marker at 85, the regression checks the fatal notification, the unchanged live root, durable height and stored tip. The old map implementation at 9777607 stopped at 86 under the same conditions.

## Independent review of the completed switch

The second independent review cleared the switch after regression tests for conflicting markers on startup and direct rewind, including a missing NW and dirty overlay. Genesis checks the final supply with checked addition before storing its block. Live, sync, kept-suffix and genesis fault tests compare all durable native and EVM keys before and after the refused atomic write. The heavy restart fixture contains 50,000 accounts and 5,000 staking entries and checks the 257 mirror reads. The full caller conversion is in 134954a.
