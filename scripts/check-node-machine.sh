#!/usr/bin/env bash
# OPS-14: is this machine fast enough to apply the worst block? Runs the
# worst-case block benchmark (blocks.TestWorstCaseBlockSeconds) twice - OS page
# cache warm, then cold - and judges the slowest gas class of each run against
# the thresholds of docs/node-requirements.md (the owner has not chosen between
# them yet, so both are printed).
#
# Linux only: the cold run evicts the store's pages with POSIX_FADV_DONTNEED.
# Run it from a checkout of the release, in the shell you build the node in
# (Go, RocksDB and liboqs with the same CGO_CFLAGS/CGO_LDFLAGS), on an idle
# machine. A full-size run writes about 5-6 GB under QWID_BENCH_DB_DIR (default:
# the system temp directory; put it on the disk the node will use, since the
# cold run measures that disk) and needs about 5 GB of RAM.
# QWID_BENCH_FRACTION=f runs each class at f of the block and extrapolates
# linearly: quicker and smaller, but only a full-size run decides.
#
# Exit status: 0 both runs measured (the verdict lines are the result),
# 1 a run could not measure.
set -uo pipefail
cd "$(dirname "$0")/.." || exit 1
interval=10 # seconds, the network's genesis block_time_interval

[ "$(uname -s)" = Linux ] || { echo "the cold run needs Linux" >&2; exit 1; }
dbdir=${QWID_BENCH_DB_DIR:-${TMPDIR:-/tmp}}
[ -d "$dbdir" ] || { echo "$dbdir is not a directory" >&2; exit 1; }
if [ "$(stat -f -c %T "$dbdir")" = tmpfs ]; then
    echo "$dbdir is on tmpfs (RAM), which the cold run cannot evict: set QWID_BENCH_DB_DIR to a directory on the disk the node will use" >&2
    exit 1
fi
free_kb=$(df -Pk "$dbdir" | awk 'NR==2 {print $4}')
if [ -z "${QWID_BENCH_FRACTION:-}" ] && [ "${free_kb:-0}" -lt 6000000 ]; then
    echo "$dbdir has $((${free_kb:-0} / 1024 / 1024)) GB free; a full-size run needs about 6 GB (set QWID_BENCH_DB_DIR)" >&2
    exit 1
fi

logs=$(mktemp -d)
# measure warm|cold: runs the benchmark and prints "<seconds per 150M-gas block> <class>".
measure() {
    local log="$logs/$1.log" cold=""
    [ "$1" = cold ] && cold=1
    echo "running the $1 benchmark (log: $log) ..." >&2
    QWID_HEAVY_TESTS=1 QWID_BENCH_COLD=$cold go test ./blocks -run '^TestWorstCaseBlockSeconds$' -count=1 -timeout 120m -v >"$log" 2>&1
    grep -q -- '--- FAIL' "$log" && echo "WARNING: the $1 run reported a failure, see $log" >&2
    sed -n 's/^ *slowest: \(.*\), \([0-9.]*\) s per 150M-gas block.*/\2 \1/p' "$log"
}
le() { awk -v a="$1" -v b="$2" 'BEGIN { exit !(a <= b) }'; }
verdict() { if le "$1" "$2"; then echo PASS; else echo FAIL; fi; }

warm=$(measure warm)
cold=$(measure cold)
if [ -z "$warm" ] || [ -z "$cold" ]; then
    echo "a run printed no result: read the logs in $logs" >&2
    exit 1
fi
warm_s=${warm%% *} cold_s=${cold%% *}
grep -m1 -o 'machine: .*' "$logs/warm.log"
[ -n "${QWID_BENCH_FRACTION:-}" ] && echo "QWID_BENCH_FRACTION=$QWID_BENCH_FRACTION: every figure extrapolated linearly from that fraction of the block"
echo "warm slowest: ${warm#* }, $warm_s s per 150M-gas block"
echo "cold slowest: ${cold#* }, $cold_s s per 150M-gas block"
half=$((interval / 2))
printf '%-44s %s\n' "(a) cold <= $interval s (the block interval):" "$(verdict "$cold_s" "$interval")"
printf '%-44s %s\n' "(a) warm <= $half s (half the interval):" "$(verdict "$warm_s" "$half")"
printf '%-44s %s (cold <= %s s up to %sM gas per block on this machine)\n' "(b) cold <= $half s at 150M gas per block:" \
    "$(verdict "$cold_s" "$half")" "$half" "$(awk -v s="$cold_s" -v h="$half" 'BEGIN { printf "%d", 150 * h / s }')"
echo "logs: $logs"
