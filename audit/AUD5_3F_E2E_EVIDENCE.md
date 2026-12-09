# Stage 3F end-to-end verification

The run uses a throwaway genesis and four scratch wallets. Three mining processes run in separate Linux network namespaces, with delegated accounts 1 and 3 as validators and 2 as the attester. Wallet 4 starts with 20,000 QWD and no stake. The attester starts with 200,000 QWD. Each validator has 1,000,000 QWD staked. Operator commission is 200 per mille. All amounts below are integer base units unless labelled QWD.

| Network identifier | Value |
|---|---|
| Genesis config digest | `8c15477aaf167d894a45cc2e28e62a539a797d9386534c1212ed301743a73625` |
| ChainTag | `682965e199225a792527cf9821b50c3f393e094fe2110ad7604fefa22f2edea7` |
| Block 0 hash | `26697780aec398b283bdf158a84b617a508f538baaf5304bd9959bf3c93c7cdc` |
| Protocol | `3F-1` |

## Setup and instrumentation

The launcher uses `unshare -rnm`, a private tmpfs on `/run`, four network namespaces and a private bridge. The binaries are built from the stage branch with `go build`. The scratch mining overlay records elapsed application time and native startup reads. The restarted third node also records the byte lengths and duration of state batches and can return a single synthetic local storage error after the transaction transfers. The explorer overlay exposes integer supply, cumulative fees, staking transactions and attestation data in its existing block response. The transaction clients use the normal wallet signer and the node's local RPC.

Inside the namespaces the setup runs `generateNewWallet -genesis`, `genesisTool keys`, `genesisTool sign -genesis` and `genesisTool tag -genesis`. The first signing attempt exposed a missing native backend during offline genesis verification. Commit `2a50ae4` binds the signing verifier to its own temporary state. Signing then succeeded and the nodes agreed on genesis. Commit `e11901a` supplies the three raw integer totals in STAT.

## Rewards and supply

The independent Python verifier starts with genesis allocations and integer reward parameters. Its only inputs for the expected state are the genesis and the explorer's blocks. It checks parent hashes, regenerates the reward from parent supply, splits producer and attester shares, and replays stake changes and withdrawals with arbitrary-precision integers. It compares all four positions with RPC STAK and the three STAT totals plus cumulative block fees with header supply. When a fork replaces a height, both observed RPC samples are retained and the verifier follows the linked canonical headers.

The h4 account opened in block 13. Its first stake of 5,000 QWD entered block 37. The pacing rule first allowed submission at height 36. Five blocks with a counting attestation are shown below. Delegated account 2 was the sole eligible attester, with 20,000,000,000,000 matured base units. Its numerator and denominator in the stake fraction were equal. Each payout is the full difference between the gross reward and the floored 900-per-mille producer share.

| Height | Gross reward | Producer | Account 2 |
|---:|---:|---:|---:|
| 2 | 4,139,999,843 | 3,725,999,858 | 413,999,985 |
| 3 | 4,139,999,760 | 3,725,999,784 | 413,999,976 |
| 4 | 4,139,999,677 | 3,725,999,709 | 413,999,968 |
| 6 | 4,139,999,520 | 3,725,999,568 | 413,999,952 |
| 7 | 4,139,999,437 | 3,725,999,493 | 413,999,944 |

```text
Attestations in block 2: 1 embedded, 1 counting, bonus q = 90/1000
```

The online poller missed height 301 between two RPC reads. A disconnected copy rewound through the real journal to exactly 301. Its computed root, its durable SC and the signed parent-state commitment in block 302 all matched. The ordinary loopback RPC then served fresh STAK and STAT requests at height 301. The expected balances and rewards still came from the independent explorer replay. This recovered observation is identified separately from live samples.

```text
3F-PROBE recovered h=301 hash=9337bf776111eda35e1ee1bab925bd3232a2455be0fb1da0669969972f93d414 SC=a7c90407f658a44083360f283ee94db0c0418884b163fe6c9233b27090945683 child=4d11b37e0e2a78e8c553677c13978d24c81a8852285b20c4dfc30d766512e268
```

## DEX shares

The deployed template token was `c6b8a5e2f4491e18cb78d960a3c4752a85ed5e51`. The first deposit of 100,000,000,000 coin units and 500,000 token units created 223,606,797 total shares, of which the provider held 223,605,797. The second provider offered 20,000,000,000 coin and 200,000 tokens. The pool took 19,999,999,822 coin and 100,000 tokens, and minted 44,721,359 shares. The verifier checked actual account deltas including fees with DETS, token balances with GTBL and pooled amounts with ADEX. A third wallet bought 3,000 and sold 2,000 token units. Both constant products passed the monotonicity check. The second provider burned 22,360,679 shares and received both proportional reserves rounded down.

The retired operation 6 and the deposit missing its coin side were refused at submission. A well-formed buy with coin limit 1 entered a block, paid its fee and left the pool and token balances unchanged.

```json
{"name": "gate-C", "mismatches": 0, "height": 69}
```

## Failed live block

A test-only local storage error occurred after the third node had processed the 50 transfers in block 82. The next accepted application of block 82 persisted successfully. The three nodes returned the same block 83 hash, `1d1e8f32b77d60732d4b0c3e195564583339634bcca93c09f48b2277391cf6b8`, committing the same state after block 82, `27162e6d6f142da34b72eaf81b039700e55e692a3f0b3ba155f3584a7d6c38ff`.

```text
3F-PROBE simulated local storage failure after transfers h=82
3F-PROBE apply h=82 tx=50 us=2084 ok=false
3F-PROBE discard overlay at durable parent h=81
3F-PROBE apply h=82 tx=50 us=2161 ok=true
3F-PROBE persist h=82 puts=373 deletes=0 bytes=29089 us=120
```

## Offline checks at height 80

The third node stopped via SIGINT at its recorded PID. Its SC was `4ec10b4e44c1d83efd2384378d9ef051d4b7e264bb120b363f6db01e7f59a067`. The key scan counted 356 native account records and zero keys under the former AC, SA and DA prefixes. After copying the stopped database the checker found the flipped byte of the supply record and returned status 2. A read-only and a secondary RocksDB handle both reported an unsupported flush at close in the initial check. Commit `23c0e35` corrected that diagnostic. The same negative check still exited 2, and the intact supply check exited 0 without a flush error.

```text
journal replay: full
RESULT: the state store is sound
checked 81 retained heights through block 80
3F-PROBE startup E=80 EM=1 NV=257
CORRUPT key 4e5607: stored totals {Balances:22779499977780400 Staked:220500000000000 Rewards:72057923167669507}, recounted {Balances:22779499977780400 Staked:220500000000000 Rewards:329129741571}
RESULT: 1 corrupted key(s) found
```

The early RocksDB directory shrank from 1,867,293 to 1,236,887 bytes at close. The shutdown criterion uses the count and hash of the ordered, length-prefixed key/value pairs and the committed SC. Directory sizes are recorded separately because RocksDB may flush and compact files at close.

## Operator candidacy and shutdown

A transfer funded h4's candidacy in delegated account 2. That wallet's second key was registered before submission through node 2, the node configured for this delegated account. The existing operator had 200,000 QWD staked. The candidate added 210,000 in block 115. The existing operator, future operator address and activation height were read from VALS both before and after the node restarted. The recorded activation height was 8,755.

```json
{"pre": [["d39b396e15628cc0ebc23b96c364e91c3f0e3415", 8755]], "post": [["d39b396e15628cc0ebc23b96c364e91c3f0e3415", 8755]], "h": 133}
```

The first attempt to stop node 2 timed out after 20 seconds. The subprocess regression test reproduced the cause with one SIGINT and eight waiting services. The diagnostic was `only 1 of 8 waiters received shutdown`. Commit `d3f9fc8` broadcasts termination to every waiter. A second stop with the repaired binary took 0.050 seconds at block 136. Logical contents before and after shutdown agreed on 70,409 key/value pairs. The file sizes were 18,574,901 and 17,690,284 bytes.

```text
all_keys=70409 all_key_values_sha256=dfae6f459746175b6e12a74e68d85abe38c1dda947e9aebe70f02b60c1a4f2ae
height=136 SC=2f05d166a358baa13c86de4fb27c775cb76d742300605b62ee163a0b7396fb3b floor=-1
3F-PROBE startup E=136 EM=1 NV=257
```

## Recovery after the adopted branch stops advancing

The source node stopped at height 182 for a consistent database copy and restarted. A separate mining probe opened the copy in the disconnected fourth namespace with the test wallet for its configured operator. The probe invoked the normal fork-rewind entry point, checked that an immediate restore was refused, waited the full five-minute adoption window without a source and invoked the normal recovery handler. The production replay code recovered the same tip hash and state commitment. The FK record was cleared. The offline tools accepted the restored database. Intermediate heights 180 and 181 had no retained NW after batched re-application. The independent every-height comparison covered the supply at those heights on the original chain.

```text
3F-PROBE suffix initial h=182 hash=2d871ae5658f49eef79f4145df4fad17bfcbeb99cc00cbe219307c98eaf8df64 SC=ede94bf913a1aac7b1f96682fea7d923313d8119ae2ee0646a702a6571c2652c
2026/12/09 00:53:05 kept blocks 180..182: re-applied if the adopted branch stops advancing for 5m0s before it reaches 183
3F-PROBE RewindState from h=182 to h=179
2026/12/09 00:58:05 re-applied 3 kept block(s); height 182
3F-PROBE suffix restored wait=5m0.063246473s h=182 hash=2d871ae5658f49eef79f4145df4fad17bfcbeb99cc00cbe219307c98eaf8df64 SC=ede94bf913a1aac7b1f96682fea7d923313d8119ae2ee0646a702a6571c2652c kept=false
RESULT: the state store is sound
checked 181 retained heights through block 182
```

## Cost of growing the account set

The fixture submitted ordinary signed transfers of one base unit to 50,000 distinct scratch addresses. Each batch waited for the previous batch's confirmation. The canonical archive contains all 50,000 distinct recipients by block 337. For the timing samples the sender used batches of 50. Other batches contained up to 250. Measurements used the same third node at each size.

| New accounts around sample | Blocks with 50 transfers | Median live application | Median batch size | Median backend write | Median full application and persist on a copy |
|---:|---|---:|---:|---:|---:|
| 1,000 | 91–100 | 3.151 ms | 31,967 B | 0.205 ms | 4.6565 ms |
| 10,000 | 139–148 | 3.6945 ms | 45,345 B | 0.427 ms | 4.6435 ms |
| 50,000 | 318–337 | 3.5365 ms | 55,058.5 B | 0.5255 ms | 4.3715 ms |

The full-path measurement re-applied the same 40 signed blocks with one state commit per block on disconnected copies and compared each resulting SC with the child header in the original chain. The largest full-path median was 1.07 times the smallest. Live application medians were within 1.18 times each other. Backend write times alone rose by a factor of 2.56. Batch byte counts include keys, values and deletions before RocksDB encoding or compression.

The accepted batch criterion checks that native values and native tree nodes written actually change. A separate probe walked the genuine undo journal back to genesis, reconstructed each forward native delta, then persisted the deltas in order. It rejected a redundant put, a delete of an absent key or any reconstructed root differing from the original journal or tip. Keys in the undo journal and the per-height SC and NW are additional persistence metadata.

```text
persist_points=343 native_values_written_or_deleted=101891 native_nodes_written_or_deleted=400184 unchanged=0 root_mismatches=0
```

## Final RPC and difficulty results

Of the 501 canonical heights from genesis through 500, 500 have matching live observations. Height 301 uses the journal-restored RPC observation described above. The independent computation found exact equality at every height, including the two 1 QWD withdrawals.

```text
$ python3 verify.py 500
heights=0..500 positions=2004 supply_checks=501 mismatches=0
```

SHIS pages of two returned the following history for wallet 4. STKR pages of one returned 7,000 QWD for wallet 4 and 1,000,000 QWD for the operator on delegated account 1.

| Block | Event | Delegated account | QWD |
|---:|---|---:|---:|
| 37 | Stake | 1 | 5,000 |
| 115 | Stake with operator intent | 2 | 210,000 |
| 121 | Stake | 1 | 3,000 |
| 151 | Lock received | 1 | 1,000 |
| 251 | Unstake | 1 | 2,000 |
| 301 | Reward withdrawal | 1 | 1 |
| 451 | Reward withdrawal | 1 | 1 |

The independent difficulty calculation matched the headers at all 500 heights. Difficulty at heights 1 through 20 was respectively 820, 820, 820, 824, 834, 843, 860, 872, 871, 875, 879, 890, 900, 889, 862, 840, 828, 836, 857 and 870. The last 100 intervals totalled 1,023 seconds, averaging 10.23 seconds against the 9–11 second acceptance interval. Delegated accounts 1 and 3 produced 54 and 46 of those blocks.

## Partition and convergence on the live network

All three nodes agreed at height 505. The launcher disconnected the third node's bridge interface. Each side included an ordinary transfer creating an account at 506, a stake at 507, and a DEX trade at 508. The branch with nodes 1 and 2 also included wallet 4's withdrawal at 508. Its block hash at 508 was `b278d7aff874924bfed61edb8d3ec59b4ed2192dc6e95495b9ce9fe820c25e99`. Node 3's block hash at the same height was `6672b5b1bce77472327d79b5decde4a6c79fefa183ad7e07d3fd7a5bb41687fc`.

After the interface came up, nodes 1 and 2 rewound to 505 and adopted node 3's branch. Its first block included a counting attestation. Node 1 logged:

```text
2026/12/09 01:48:02 kept blocks 506..509: re-applied if the adopted branch stops advancing for 5m0s before it reaches 510
2026/12/09 01:48:02 verified fork at index 506 - rewound to the common ancestor 505
2026/12/09 01:48:02 Attestations in block 506: 1 embedded, 1 counting, bonus q = 169/1000
2026/12/09 01:48:02 the adopted branch reached height 510 - dropping the kept blocks
```

Within 17.04 seconds all three nodes agreed on block 510, hash `7422eb4d3f3735743acfce451254989fea40d3525e9ed3e8627075a72c68e14c`. Read-only scans of their committed markers returned SC `db0cbddb485beb934e01a02176dbb842451f878cd05bf94a2902cc4c72f1dc37`. Their RPC responses also agreed at that height for the four wallets' balances, stakes, settled and accrued rewards, and DEX positions, as well as operator status, staking history and the staker list.

## Final stopped databases and restarts

The launcher quiesced each process, hashed every ordered key and value with length prefixes, queued SIGINT and resumed the process. It scanned the database again after exit, ran both offline checkers, restarted the node and observed it advance. The pair count, SHA-256 digest and committed SC matched across each shutdown. The table gives physical file sizes in bytes, which include RocksDB flushes and compactions.

| Node | Stopped height → observed advance | Native accounts | All key/value pairs | Bytes before → after | Startup | Retained supply heights |
|---:|---|---:|---:|---|---:|---:|
| 3 | 512 → 513 | 50,007 | 376349 | 87,286,338 → 87,289,563 | 0.1007 s | 186 |
| 2 | 514 → 517 | 50,007 | 376361 | 91,860,066 → 90,886,880 | 0.1006 s | 182 |
| 1 | 519 → 520 | 50,007 | 376396 | 93,596,293 → 93,606,036 | 0.1008 s | 182 |

At height 80 node 3 had 356 accounts and took 0.1007 seconds to reach the startup probe. All three final starts read one EM and 257 NV records. Startup time includes launcher polling at 50 ms intervals. No AC, SA or DA keys appeared in any of the three stopped databases. Each full journal check returned exit code 0. Every retained supply height had delta zero. The checker identified gaps in retained totals explicitly.

```text
node 3: all_keys=376349 all_key_values_sha256=7f968a1952b9886c8707a1f98bafdd2ad6e385d53f81f8ec33de1ac741ca77c6
height=512 SC=7924f69e8cff827d39ff0b37d2fb83ca3cb1f08d7e436f396b3b128bd97a956c floor=-1
3F-PROBE startup E=512 EM=1 NV=257
checked 186 retained heights through block 512
node 2: all_keys=376361 all_key_values_sha256=5ca85cd3a5369714694640f9967d22bf235e8c822a2c2dc711552ec631a23ebe
height=514 SC=a8e1d4d4d27b1c4d8f5a87226a4b36d8e71a985272a5747cb12ba7d764c9adbc floor=-1
3F-PROBE startup E=514 EM=1 NV=257
checked 182 retained heights through block 514
node 1: all_keys=376396 all_key_values_sha256=5b600782ebb8a062d82fc902a88f154e81d4c08a53fb413279f1daa3e3e2996b
height=519 SC=b469b4e3228bb45942df21f6c3384ad0a584eae5b5963da0a3b192e08eed92da floor=-1
3F-PROBE startup E=519 EM=1 NV=257
checked 182 retained heights through block 519
```

Node 1’s journal yielded the following forward-write check through its final stopped height.

```text
persist_points=516 native_values_written_or_deleted=102571 native_nodes_written_or_deleted=410612 unchanged=0 root_mismatches=0
```

The checker on the deliberately altered copy of the height-80 database returned exit code 2 and named the altered key.

```text
CORRUPT key 4e5607: stored totals {Balances:22779499977780400 Staked:220500000000000 Rewards:72057923167669507}, recounted {Balances:22779499977780400 Staked:220500000000000 Rewards:329129741571}
```

## Branch verification

The final full Go runs passed 3,963 tests with the default build and 3,966 with the writer assertions enabled (59 packages with passing tests in each run). Each run reported 11 skipped tests. The separate heavy state-cost run passed, including the million-account fixture. The full build, go vet and targeted race runs passed.
