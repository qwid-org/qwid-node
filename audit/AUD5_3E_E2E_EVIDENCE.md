# AUD5-3E-13: end-to-end evidence (stage 3E, real binaries, throwaway genesis)

Run 2026-12-08 00:50-03:40 (host clock), branch `feature/audit-1205-stage3e` at `de1a08c`, binaries built
once with `go build -o $S/bin/ ./cmd/mining ./cmd/generateNewWallet ./cmd/genesisTool ./cmd/explorer
./cmd/checkSupply ./cmd/checkEVMState ./cmd/scanChain ./cmd/webui` (S = a scratch directory outside the
repository). Every process ran inside ONE `unshare -rnm` session (user + net + mount namespaces), with
scratch HOMEs, the real `~/.qwid` bind-mounted over by an empty directory inside the mount namespace, and
three node namespaces a/b/c (10.77.0.1-3) on a bridge `br0`; a side run used namespaces d/e (10.78.0.4-5)
on a separate bridge `br1`. Checked before the first node: inside a namespace `ip -br addr` showed only
`lo` and `eth0 10.77.0.1/24`, `ss -ltn` showed no listener. The owner's live node on the host was
untouched (still running at the end). Nodes were started as
`(echo <pw>; sleep infinity) | script -qfec '$S/bin/mining -log <peers>' /dev/null` (the node reads the
wallet password from a tty), wallets with a pexpect driver of `generateNewWallet -genesis`.

A scratch probe (`e2eprobe`, built through `go build -overlay` from a file in the scratch directory, never
in the repo) reads a node's database read-only and prints per height: timestamp, declared difficulty,
delegated account, operator, number of attestations, supply, block fee, and from the stored snapshots the
checkSupply invariant (`GetSupplyInAccounts + GetSupplyInStakedAccounts + BlockFee - Supply`, the same
functions as `cmd/checkSupply`) and the sum of `StakingRewards` per delegated account 1-4. A scratch
`verify.py` checks, in integers, every height against the 3E rules (difficulty controller; R =
GetReward(supply(parent)), Pp = R*900/1000, S = R-Pp, pay = floor(S*m/E_att), minted = Pp + pay).

## Genesis (procedure followed: docs/genesis-procedure.md steps 1-4)

- Wallets: `generateNewWallet -genesis` in h1, h2, h3 (wallet 0, choice 1, three words confirmed),
  `genesisTool keys -out keys.json` (password on stdin): identities h1 `9d2386b3...`, h2 `d35f03e7...`,
  h3 `21c33895...`, keys 897 B (Falcon-padded-512) / 4912 B (MAYO-2).
- Config from `genesis/testdata/genesis-3e.json` (difficulty 820, block_time_interval 10,
  attestation_slots 254, attestation_producer_per_mille 900, min_staking_for_attester 100000000000):
  operator = h1; staking: delegated 1 = h1 1,000,000 QWD, delegated 2 = h2 2,000 QWD (attester),
  delegated 3 = h3 1,000,000 QWD, delegated 4 = bare address `4e2e00...04` 3,000 QWD operational (a
  second attester that runs no node: its stake is in E_att and never attests); transactions: the
  fixture's one, plus 100 QWD to h2 and h3 (so the explorer finds their accounts); `date` = now.
- `genesisTool sign -genesis genesis.json` (h1 wallet): `chain tag: 37981ce63da3cb25baba6863ab738d8972681ceb97bf69668294b68b416d94a1`
- `genesisTool tag -genesis` in h1, h2, h3 (gate b):
  ```
  chain tag: 37981ce63da3cb25baba6863ab738d8972681ceb97bf69668294b68b416d94a1
  protocol digest: 39859dcc0fb1b12bd4bff0afa43140bcf0e42acd32bd89ba3d9acf0dd6201ba0
  ```
  (identical three times). Every node logged the same tag and genesis hash:
  ```
  node1 00:52:12 chain tag: 37981ce63da3cb25baba6863ab738d8972681ceb97bf69668294b68b416d94a1
  node1 00:52:12 genesis block hash: 0bdc4d96a237ce9710587fe72e8d2094903e980b594213e48b75e0d1ca3af98e
  node2 00:52:36 chain tag: 37981ce6...   genesis block hash: 0bdc4d96a237...
  node3 01:02:10 chain tag: 37981ce6...   genesis block hash: 0bdc4d96a237...
  ```
  `genesisTool tag -node 127.0.0.1` against running node 1: `chain tag: 37981ce6...94a1`.
- liboqs (gate a), node 1 first start:
  ```
  WARNING: liboqs 0.13.0-dev is not the pinned release 0.13.0 - the known answers of the signature schemes decide
  liboqs known answers of [Falcon-padded-512 MAYO-2] checked in 3.53ms
  ```
  On a restart from the database only the version line appears; the tip-scheme known-answer check
  (`installTipSchemes` -> `oqs.EnsureSchemesInForce`) runs without a log line (finding F4).

## Step 3: validator + attester (namespaces a, b)

Node 1 `mining -log`, node 2 `mining -log 10.77.0.1` (DELEGATED_ACCOUNT=2).

- Height >= 20: PASS (38 blocks before the first stop, 1,008 at the end).
- Attestations: node 2 writes no line when it sends one (finding F5); node 1, the only producer, embeds
  them (only node 2 can sign for delegated account 2):
  ```
  00:52:50 Attestations in block 7: 0 embedded, 0 counting, bonus q = 0/1000
  00:53:09 Attestations in block 8: 1 embedded, 1 counting, bonus q = 0/1000
  00:53:27 Attestations in block 9: 1 embedded, 1 counting, bonus q = 0/1000
  ```
  node 3's log over the whole run: 854 blocks with 1 counting attestation, 156 with 0.
- q > 0: NOT reachable with the brief's stakes - q = floor(A*1000/E_all) = floor(2e11*1000 /
  (1e14+1e14+2e11+3e11)) = floor(0.9975) = 0, and every log line says q = 0 (finding F2). Side run with
  the same procedure (namespaces d/e, tag `c9d6d05319fde3b1e9912a1107cac1b56947656d5e9f57c10cf79552a6d22a8d`),
  attester stake 200,000 QWD: q = floor(2e13*1000/2.203e14) = 90, logged 33 times in 40 blocks:
  ```
  00:54:53 Attestations in block 2: 1 embedded, 1 counting, bonus q = 90/1000
  ```
- Attester paid by stake (m_2 = 2,000 QWD, E_att = 2,000 + 3,000 = 5,000 QWD; delegated 4 never attests):
  | block | supply(parent) | R | Pp = R*900/1000 | S | S*m_2/E_att | d2 rewards + | minted = supply(h)-supply(h-1) | Pp+pay |
  |---|---|---|---|---|---|---|---|---|
  | 8 | 23000030221998068 | 4139999396 | 3725999456 | 413999940 | 413999940*2e11/5e11 = 165599976 | 165599976 | 3891599432 | 3891599432 |
  | 9 | 23000034113597500 | 4139999318 | 3725999386 | 413999932 | 165599972 | 165599972 | 3891599358 | 3891599358 |
  | side 14 (m=2e13, E_att=2.03e13) | 23000056656810528 | 4139998867 | 3725998980 | 413999887 | 413999887*2e13/2.03e13 = 407881662 | 407881662 | 4133880642 | 4133880642 |

  The 60% of S that delegated 4's stake would have taken is not minted; a block without a counting
  attestation mints Pp only (block 12: 3725999175). Producer's account +Pp each block. Explorer at
  height ~20: `"stakingDetails": [{"delegatedAddress": "0002...", "staked": 2000, "rewards": 19.87199448}]`.
  `verify.py` over node 1's whole stored chain (after Step 4):
  ```
  heights 0..1005: difficulty checked 1005, reward settlement checked 981, supply invariant checked 984, mismatches 0
  ```
  (both producers, delegated 1 and 3; heights without a snapshot or with a fee are skipped.) Side run:
  `heights 0..40: difficulty checked 40, reward settlement checked 40, supply invariant checked 40, mismatches 0`.
- Difficulty from 820 under the controller: heights 1..6 declared 820, 820, 824, 834, 850, 866
  (h3: w=1, span 9 s, step 4*(10-9)=4; h4: w=2, span 15, step 4*(20-15)/2=10); every height 1..1005
  matches the rule (above).
- checkSupply on the STOPPED node 1 (height 38 and again at 1005): FAIL - the tool cannot decode a block
  of a chain with attestations (finding F1):
  ```
  $ checkSupply            -> cannot evaluate genesis: cannot load block 0: wrongly decompile block   (exit 1)
  $ checkSupply 1 39       -> cannot load block 1: wrongly decompile block ... (every height; exit 0)
  ```
  The same invariant through the same functions (probe, attestation slots set as `scanChain` does): 0 at
  every one of 984 heights.
- checkEVMState on the stopped node 1: PASS, at 38 and at 1005:
  `journal replay: full` / `RESULT: the EVM store is sound` (exit 0). scanChain: `scanned 1006 blocks, 7
  transactions, ... RESULT: nothing found` (exit 0).

## EVM through real transactions (gate c)

`webui 127.0.0.1 8080` in namespace a with h1's wallet, `POST /api/send` (wallets declare
`GasUsageEstimate()` = 10 x (30,000 + 100 x len(OptData))), all four in block 35:

| tx | recipient | OptData | declared gas | result |
|---|---|---|---|---|
| deploy `600a600c600039600a6000f3602a60005260206000f3` | zero | 22 B | 322,020 | contractAddress `b3e8396d...` (success) |
| MODEXP 8/1024/8, all-ones exponent | 0x...05 | 1,136 B | 1,436,000 | success (contractAddress set): new rule 16*(16*992+255) = 258,032 gas |
| MODEXP 64/1024/64 | 0x...05 | 1,248 B | 1,548,000 | `out of gas`: new rule 2*8^2*16,127 = 2,064,256 > 1,548,000 (the old rule, 64*8,191/3 = 174,741, would have succeeded) |
| ecrecover, 128 B input | 0x...01 | 128 B | 428,000 | `precompiled contract failed: ecrecover is not available on this chain` |

Block 35 fee 35,120,240 = 3,864,240 + 21,540,000 + 9,288,000 + 428,000: both failed transactions paid
their fee, the block applied on all nodes. Node log: `out of gas` (x2, one per logging site),
`precompiled contract failed: ecrecover is not available on this chain` (x2), `Number of transactions in block:  4`.

## Step 4: two validators, partition, heal (namespaces a, b, c on br0)

Node 3 `mining -log 10.77.0.1,10.77.0.2` started at height 63; first block of delegated 3 at 81.

- Both produce: heights 82..1005 by delegated account `{1: 429, 3: 495}`. Heights of the three nodes,
  sampled every 30 s for 2.6 h, equal in every sample (tips log).
- Mean interval over the last 100 blocks (906..1005): 9.92 s (stdev 9.59, median 6.5, max 47).
- Partition 1 (`ip link set vc down` at height 172, node 3 alone vs nodes 1+2):
  ```
  01:21:02 before heal: ns a h=179 tip 40206b65674b...   ns c h=178 tip 86400c0a901e...
  01:21:02 HEAL: ip link set vc up
  01:21:43 +41s heights 181/181/181, hash at 181: f9cf305d7a44 f9cf305d7a44 f9cf305d7a44
  CONVERGED after 41s
  node1/node2: 01:21:35 kept blocks 173..180: re-applied if the adopted branch stops advancing for 5m0s before it reaches 181
               01:21:35 fork rewind: no own blocks or nonces until height 181 is reached (at most 2m0s, 20s without progress)
               01:21:37 the adopted branch reached height 181 - dropping the kept blocks
  ```
  8 blocks on each side (173..180); the final chain holds node 3's branch (heights 173..181 all delegated 3).
- Partition 2 (`ip link set va down` at 503, node 1 alone vs nodes 2+3, >= 10 blocks per side):
  ```
  02:17:49 before heal: ns a h=515 tip b247de6a5937...   ns b/c h=516 tip 4291bf65db42...
  02:18:10 +20s heights 519/519/519, hash at 519: f500751b4d2a f500751b4d2a f500751b4d2a
  CONVERGED after 20s
  node1: 02:18:00 kept blocks 504..516: re-applied if the adopted branch stops advancing for 5m0s before it reaches 517
         02:18:00 fork rewind: no own blocks or nonces until height 517 is reached (...)
         02:18:01 the adopted branch reached height 517 - dropping the kept blocks
  ```
  13-block fork; heights 504..517 of the final chain all delegated 3. One organic equal-height fork
  (02:51:56, `kept blocks 726..726`) resolved the same way.
- Total: 1,008 blocks (target 1,000 reached).

## Step 5: restart

`stop_node.sh 1` (SIGINT) at height 1005: `Received quit signal, shutting down...` / `Database closed`;
restart `mining -log 10.77.0.2,10.77.0.3`:
```
03:38:44 chain tag: 37981ce6...94a1
03:38:44 blocks.LastHeightStoredInBlocks() height:  1005
03:39:02 New Block success ------------------------------------- 1006
03:39:38 New Block success ------------------------------------- 1008   (delegated 0001, operator 9d2386b3..., its own block)
```
Also after the first stop at height 38: `LastHeightStoredInBlocks() height: 38`, next block 39 produced
by node 1.

## Block time and difficulty (gate d)

| stage | heights | mean interval | stdev | median | min/max | difficulty min / mean / max |
|---|---|---|---|---|---|---|
| lone validator (+ attester) | 1..38 | 10.18 s | 9.40 | 7.0 | 1 / 41 | 820 / 903 / 985 |
| lone validator after restart | 40..64 | 9.84 s | 11.40 | 6 | 1 / 57 | 706 / 858 / 980 |
| two validators | 82..1005 | 9.98 s | 10.47 | 7.0 | 1 / 105 | 732 / 1045 / 1301 |
| two validators, last 100 | 906..1005 | 9.92 s | 9.59 | 6.5 | 1 / 47 | 906 / 1052 / 1156 |

Difficulty every 50 heights: 0:820 50:824 100:951 150:1121 200:971 250:1003 300:986 350:1095
400:1074 450:1104 500:1092 550:1055 600:1167 650:1075 700:771 750:966 800:919 850:1142 900:1011
950:1102 1000:1078.

## Findings

- F1 (tool defect, pre-existing since ee2bbd6, not 3E): `cmd/checkSupply` never sets
  `common.AttestationSlots` from genesis.json (scanChain's `applyGenesis` does), so on any chain with
  attestations every block fails to decode ("wrongly decompile block"); the range mode then exits 0 with
  every height failed.
- F2 (brief): with two 1,000,000 QWD validators an attester of 2,000 QWD gives q = 0; q > 0 needs
  A*1000 >= E_all (here > 2,002 QWD of attesting stake).
- F3 (node, pre-existing): `tcpip.Quit` is one unbuffered signal channel read by about ten goroutines
  (main loop, service loops, listeners); a SIGINT goes to any one of them. Nodes 2 and 3 needed 4 SIGINTs
  each to stop, side node 5 ignored two (stopped with SIGQUIT); each lost SIGINT ends some service loop.
- F4 (observability): on a restart the known-answer check of the tip's schemes logs nothing; only the
  genesis start logs `liboqs known answers of [...] checked`.
- F5 (observability): an attester node logs nothing when it sends an attestation.
- F6 (docs, genesis-procedure.md "The shipped config"): "For a devnet of your own, build a config with
  steps 1-3, starting from the parameters of `genesis/config/genesis.json`" - that file is refused by 3E;
  Step 2 (correctly) says `genesis/testdata/genesis-3e.json`.
- F7 (docs, step 4.0): "at start every one checks the library's version ... a mismatch stops the node" -
  a version mismatch only warns (`liboqs 0.13.0-dev is not the pinned release 0.13.0 - the known answers
  ... decide`); only a known-answer mismatch stops.
- F8 (docs, step 4.0): the node reads the wallet password from a terminal at start; the procedure does
  not say so (a node under a service manager needs a tty).
- F9 (docs, informational): "steady value about 820 + 240 x log2(validators)" - observed mean 903 with one
  validator, 1,045 with two.
- F10 (noise): every node logs `could not save price oracle invalid height in price oracle` once a second.
- F11 (noise): `genesisTool tag` prints both scheme JSON blobs and `Discover MyIP` lines before the tag;
  `genesisTool sign` logs `Database closed`; the explorer writes `WARNING: MainDB is not initialized`
  into the node's log file of the same HOME.

## Not run

- The kept suffix's RE-APPLICATION (the adopted branch stopping): both partitions' adopted branches kept
  advancing, so only "dropping the kept blocks" was exercised.
- Forks deeper than 13 blocks / beyond `MaxForkRewindDepth`; Docker harness (not needed).
- checkSupply's own verdict (F1); its invariant was checked through the same functions by the probe.
