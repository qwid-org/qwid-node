# Node machine requirements

Every node applies every block, and a block may fill `MaxGasUsagePerBlock`
(150,000,000 gas) with the most expensive work per gas that the gas schedule
allows. A node that cannot apply such a block in time falls behind the
network for as long as an attacker keeps paying for such blocks. This page
gives the measurements, the open owner decision on the criterion, a proposed
minimum machine, and the commands an operator runs to check a machine
(OPS-14).

**Status: the criterion and the minimum below are proposals. The owner
decides; nothing here is a release requirement yet.**

## What is measured

`QWID_HEAVY_TESTS=1 go test ./blocks -run '^TestWorstCaseBlockSeconds$' -v`
fills one block per class of expensive EVM work - CALLs into distinct cold
24 KiB contracts, EXTCODESIZE/EXTCODECOPY of cold contracts, BN256 pairings,
MODEXP, BLAKE2F, KECCAK256, SSTORE, CREATE and others - and runs it through the
block path: `EvaluateSCForBlock` and `PersistState` on RocksDB, with a
contract of 10^6 storage slots in the store. It prints the seconds each class
takes per 150M-gas block and names the slowest. The slowest class is the
machine's figure: an attacker picks it.

- **Warm**: the OS page cache holds the store (it was just written).
- **Cold** (`QWID_BENCH_COLD=1`, Linux only): before every measured block
  RocksDB is reopened and the store's file pages are evicted
  (`POSIX_FADV_DONTNEED`), so the block reads its contracts and slots from
  the disk. A node whose state does not fit in RAM runs cold.
- `QWID_BENCH_FRACTION=f` runs every class at f of the block and extrapolates
  linearly to 150M gas. Quicker and smaller, but not a full-size figure (see
  below).

The block interval is 10 s on average (genesis `block_time_interval`). Block
times are geometric - median about 7 s, p90 about 23 s - so a node that needs
the whole 10 s for a block keeps up only on average.

## Measurements

Seconds per 150M-gas block of the slowest class, one figure per run. The
reference machine's figures are the documented runs (CLAUDE.md, EVM-09); they
were not re-measured for this page, and no full-size run was made for it.

| Machine | Size | Warm | Cold |
|---|---|---|---|
| AMD Ryzen 9 7900X (12 cores, 24 threads), Go 1.26.11 | full | 2.34 (CALL cold+JUMPDEST) | 6.468 (the cold-cache CALL run) |
| VM, 2 vCPUs, 6 GB, Linux arm64 on an Apple M4 Pro laptop, Go 1.26.12 | 0.25, extrapolated linearly | 4.101, 3.809, 3.549 | 4.945, 4.445, 6.906 |
| the same VM, 4 vCPUs, 6 GB | 0.25, extrapolated linearly | 3.199, 3.379 (8.128 in a run slowed by host load) | 5.145, 27.857 (54.426 in a run during which another job started in the VM) |
| a VM of the same kind, 4 vCPUs, 5 GB, other jobs running (an earlier run from the repository's history) | full | 33.263 | 31.984 |

On the reference machine, warm, the other classes above 1 s were BN256
pairing 1.91, MODEXP 32/4/32 1.49, EXTCODESIZE cold 1.44, CALL cold 1.43 and
BLAKE2F 1.07; every other class took under 1 s.

In the VM at fraction 0.25 the slowest class was CALL cold+JUMPDEST in every
warm run; in the cold runs CALL cold+JUMPDEST, EXTCODECOPY cold (4.945) or
CALL cold (27.857, 54.426). Every class above 1 s, as the range over the runs
above (the two marked runs left out; each figure extrapolated linearly from a
quarter of the block):

| VM | Classes above 1 s, s per 150M-gas block |
|---|---|
| 2 vCPUs, warm (3 runs) | CALL cold+JUMPDEST 3.55-4.10, CALL cold 2.33-2.74, MODEXP 32/4/32 1.86-2.10, EXTCODESIZE cold 1.50-1.81, BN256 pairing 1.37-1.41, SSTORE overwrite 1.06-1.38, EXTCODECOPY cold 1.03-1.35, BLAKE2F 1.22-1.29, KECCAK256 1 MiB 1.19-1.25 |
| 2 vCPUs, cold (3 runs) | CALL cold+JUMPDEST 4.45-6.91, CALL cold 2.94-5.09, EXTCODECOPY cold 2.03-4.95, SSTORE overwrite 4.09-4.86, EXTCODESIZE cold 2.97-3.18, MODEXP 32/4/32 1.79-1.82, BN256 pairing 1.34-1.38, BLAKE2F 1.22-1.25, KECCAK256 1 MiB 1.16-1.23 |
| 4 vCPUs, warm (2 runs) | CALL cold+JUMPDEST 3.20-3.38, CALL cold 1.87-2.00, MODEXP 32/4/32 1.74-1.79, EXTCODESIZE cold 1.23-1.56, BN256 pairing 1.34-1.39, BLAKE2F 1.21-1.26, KECCAK256 1 MiB 1.15-1.24, SSTORE overwrite 1.00-1.03 |
| 4 vCPUs, cold (2 runs) | CALL cold 3.27-27.86, SSTORE overwrite 4.77-27.66, CALL cold+JUMPDEST 5.14-18.75, EXTCODESIZE cold 2.80-17.40, EXTCODECOPY cold 2.04-17.05, SSTORE new 0.87-3.95, SLOAD cold 0.53-2.41, MODEXP 32/4/32 1.82-1.83, BN256 pairing 1.40-1.73, CREATE 49,152 B 0.45-1.61, KECCAK256 1 MiB 1.18-1.49, BLAKE2F 1.24-1.31 |

**The VM is not a server, and its figures decide nothing.**

- The laptop ran other work during the runs (load average about 23 on its 14
  cores). The warm runs stayed within 3.2-4.1 s but for one at 8.128 s.
- The cold runs spread from 4.4 to 27.9 s: the cold classes wait on the disk,
  which the VM shares with everything else on the laptop. "Cold" in the VM
  also evicts only the guest's page cache - the host may still hold the VM's
  disk image in its own RAM. No VM cold figure is a server's cold-disk figure,
  and none is evidence for or against the options below; only the reference
  machine's 6.468 s is a full-size cold-disk figure.
- The quarter-size figures say nothing about a full-size run here. The
  earlier full-size run in the table took about eight times the quarter-size
  warm figures; whether contention caused that (the 27.857 s quarter-size
  cold run had nothing else in the VM) or a full-size store that did not fit
  in 5 GB (a full-size run holds about 4.6 GB in the process and writes about
  5 GB of contract code) cannot be told apart.
- The 2- and 4-vCPU runs are too noisy to compare with each other.

## The criterion: an open owner decision

The proposed criterion was: the slowest class applies within half the block
interval (5 s) with a cold page cache, so a node keeps time for its own
production, propagation and sync under a sustained worst-case load. **The
reference machine fails it**: 6.468 s cold. The owner chooses one of:

**(a) Cold within the interval, warm within half of it: cold <= 10 s and warm
<= 5 s at 150M gas.**
- The reference machine passes: 6.468 s cold, 2.34 s warm.
- A qualifying machine may be up to 1.55x slower than the reference cold
  (10 / 6.468) and 2.14x warm (5 / 2.34); the cold bound decides.
- `MaxGasUsagePerBlock` stays 150,000,000; no consensus change.
- The price: at the bound a node needs the whole mean interval for a
  worst-case block. Under a sustained attack it keeps up only on average, with
  no margin, and falls behind whenever such blocks come faster than every
  10 s - most do (the median interval is about 7 s).

**(b) Keep cold <= 5 s and lower `MaxGasUsagePerBlock` to what the minimum
machine applies in 5 s cold.**
- Block gas = 150M x 5 / (that machine's cold seconds), linear: 115M for the
  reference machine (150 x 5 / 6.468 = 115.96, floored to whole millions); 93M
  for a machine at 8 s cold; 75M at 10 s.
- At 115M: about 336 DEX orders fit a block instead of about 439 (floor
  341,600 gas each); 8 transactions at the 13.7M per-transaction ceiling
  instead of 10; the recovery-reveal lane (a tenth of the block) is 11.5M
  instead of 15M; every gas-heavy workload gets 23% less room per block.
- A consensus change: `MaxGasUsagePerBlock` is a protocol constant, so the
  protocol digest, every ChainTag, `docs/chain-tag-vectors.md` and the pinned
  digest and tag of `TestChainTagOfPinnedConfig` change, as do the sizes
  derived from it at start-up (`RevealLaneGasShare`). It must be decided and
  built before the network restarts from its new genesis.

**(c) Keep both: 150M gas and cold <= 5 s.**
- No measured machine meets it. The reference misses by 1.468 s: a
  qualifying machine must apply the slowest class cold at least 1.3x faster
  than a Ryzen 9 7900X (6.468 / 5).
- No machine is known to pass, so operators have no reference to compare a
  candidate with.

`scripts/check-node-machine.sh` prints the verdict for (a) and for (b)'s
threshold at the current 150M, which is (c), and the block gas at which the
machine meets cold <= 5 s.

## Proposed minimum (proposed; the owner decides)

The script decides whether a machine qualifies under the chosen option.
Hardware that passes is expected to have at least:

| | Proposed minimum | Why |
|---|---|---|
| CPU | 4 dedicated cores or vCPUs (not shared or burstable), x86-64 or arm64, whose speed lets the script print PASS | A block's transactions execute one after another (`EvaluateSCForBlock`), so per-core speed and the disk decide the slowest classes; the other cores serve P2P, signature checks, sync and RPC while a block applies |
| RAM | 16 GB | The warm figures assume the store is in the page cache: a full-size benchmark holds about 4.6 GB in the process and writes about 5 GB of contract code, so 16 GB keeps both in RAM beside the operating system and the node's own buffers |
| Disk | Local NVMe SSD, 500 GB, with free-space monitoring | The cold classes wait on random reads, so network-attached volumes add their latency to every one. Under a sustained maximum-gas load the undo journals reach about 13 GB (EVM) plus up to about 64 GB (native, 64 locks per staking position) per retention window, and a full block carries up to about 35 MB of transaction bodies (about 300 GB a day if sustained); fees price that, no disk size bounds it. The benchmark needs about 6 GB more while it runs |
| Network | 100 Mbit/s or more, symmetric; public IPv4; TCP 16023, 17023, 18023 and 19023 open; not behind CGNAT (or set `NODE_IP_SELF_NONCE=127.0.0.1`) | A full block's bodies are about 35 MB per 10 s on average (about 28 Mbit/s in), relayed to up to 6 peers. Raise `net.core.wmem_max` to at least 524288 (`sysctl -w net.core.wmem_max=524288`, kept in `/etc/sysctl.d/`): with the default, a sync from a peer 150-200 ms away runs near 1-2 MB/s |
| OS | 64-bit Linux | The cold run of the check needs Linux |

The table in README's "Server requirements for a node" reflects the testnet's
ordinary load; it says nothing about worst-case blocks.

## Checking a machine

Prerequisites on the candidate machine:

- 64-bit Linux, idle: no node or other heavy work running (a running node
  skews both runs).
- Go 1.26.12, RocksDB 10.4.2 and liboqs 0.13.0 (the release tag), installed
  as for building the node (README, CLAUDE.md "Required System
  Dependencies"), and a checkout of the release the network runs.
- The `CGO_CFLAGS` and `CGO_LDFLAGS` the node is built with, exported in the
  shell.
- About 6 GB free on the disk the node will use (a full-size run writes about
  5-6 GB) and about 5 GB of free RAM.

Run, from the checkout:

```bash
# Full size, warm then cold; the store goes on the node's disk (not tmpfs).
QWID_BENCH_DB_DIR=/path/on/the/node/disk scripts/check-node-machine.sh

# A quick look first (a quarter of each block, extrapolated linearly; not a verdict).
QWID_BENCH_FRACTION=0.25 QWID_BENCH_DB_DIR=/path/on/the/node/disk scripts/check-node-machine.sh
```

Put `QWID_BENCH_DB_DIR` on the disk the node will use: the cold run measures
that disk. A directory on tmpfs is refused (it is RAM). Each run takes a few
minutes at full size (about 1.5 min warm on the reference machine).

Output of a functional test in the VM above, at fraction 0.25 while other
jobs ran in it (the format only; the figures mean nothing):

```
machine: unknown, 8 cores, GOMAXPROCS 2, linux/arm64, go1.26.12
QWID_BENCH_FRACTION=0.25: every figure extrapolated linearly from that fraction of the block
warm slowest: CALL cold+JUMPDEST, 4.475 s per 150M-gas block
cold slowest: SSTORE overwrite, 6.595 s per 150M-gas block
(a) cold <= 10 s (the block interval):       PASS
(a) warm <= 5 s (half the interval):         PASS
(b) cold <= 5 s at 150M gas per block:       FAIL (cold <= 5 s up to 113M gas per block on this machine)
logs: /tmp/tmp.XXXXXXXXXX
```

The script prints a line per run to standard error while it works
(`running the warm benchmark (log: ...)`).

How to read it:

- `warm slowest` / `cold slowest`: the slowest class of each run and its
  seconds per 150M-gas block - the machine's figures.
- `(a) ...` lines: PASS on both means the machine meets option (a).
- `(b) ...` line: PASS means it meets cold <= 5 s at 150M gas (options (b) and
  (c) as they stand); the bracket gives the block gas up to which it meets
  cold <= 5 s, the number option (b) would lower the block gas to if this
  machine were the minimum.
- A line starting `QWID_BENCH_FRACTION=`: the figures are extrapolated from a
  fraction of the block and decide nothing.
- `WARNING: the ... run reported a failure`: the benchmark failed a check of
  its own (a class filled less than 99% of its gas, or a MODEXP class was
  slower than the slowest other class); read the log before trusting the figures.
- `logs:` the directory holding both runs' full tables (every class, its
  execution and commit seconds).
- Exit status 0: both runs measured, the verdict lines are the result.
  1: a run could not measure (not Linux, too little disk, tmpfs, a build or
  test failure; the log says which).
