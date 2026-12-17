#!/bin/bash
# End-to-end run of node reports (docs/explorer-node-reports.md): three real
# validators in Docker, each with STATS_URL set, and one explorer beside node 1.
# The same harness as cmd/api/e2e/run.sh (no sudo; the user must be able to run
# docker), on its own network and container names.
#
#   cmd/explorer/e2e/run.sh          build, start, check, remove
#   KEEP=1 cmd/explorer/e2e/run.sh   ... and leave it running: http://172.29.78.21:8090/#/network
#   E2E_DIR=<dir>                    state directory (default: a new temporary one)
set -u
REPO=$(cd "$(dirname "$0")/../../.." && pwd)
D=${E2E_DIR:-$(mktemp -d -t qwid-nr-e2e.XXXXXX)}
NET=qwid-nr-e2e
SUB=172.29.78
EX=http://$SUB.21:8090
PASSED=0; FAILED=0
say()  { printf '\n== %s\n' "$*"; }
pass() { PASSED=$((PASSED+1)); printf 'PASS  %s\n' "$*"; }
fail() { FAILED=$((FAILED+1)); printf 'FAIL  %s\n' "$*"; }
check() { if printf '%s' "$3" | jq -e "$2" >/dev/null 2>&1; then pass "$1"; else fail "$1 :: $(printf '%s' "$3" | cut -c1-400)"; fi; }
until_true() { local t=$1; shift; while [ $t -gt 0 ]; do "$@" && return 0; sleep 1; t=$((t-1)); done; return 1; }
run() { docker run -d --user "$(id -u):$(id -g)" -e HOME=/home/q -e LD_LIBRARY_PATH=/usr/local/lib \
  -v /usr/local/lib:/usr/local/lib:ro -v "$D/bin":/e2e:ro "$@" >/dev/null; }
http() { docker exec nr-n1 /e2e/tool "$@" 2>/dev/null | grep -a '^HTTP ' | tail -1 | cut -d' ' -f2-; }   # "<code> <body>"
net() { http get "http://127.0.0.1:8090/api/network" | cut -d' ' -f2-; }
teardown() { docker rm -f nr-ex nr-n1 nr-n2 nr-n3 >/dev/null 2>&1; docker network rm $NET >/dev/null 2>&1; }

say "build ($D)"
mkdir -p "$D/bin"
(cd "$REPO" && go build -o "$D/bin/mining" ./cmd/mining && go build -o "$D/bin/explorer" ./cmd/explorer &&
  go build -o "$D/bin/genesisTool" ./cmd/genesisTool && go build -o "$D/bin/tool" ./cmd/api/e2e/tool) || exit 1

say "wallets and genesis"
for i in 1 2 3; do
  mkdir -p "$D/n$i/.qwid/genesis/config"
  printf 'DELEGATED_ACCOUNT=%s\nREWARD_PERCENTAGE=100\nNODE_IP=%s.2%s\nHEIGHT_OF_NETWORK=0\nMIN_PEERS_FOR_LARGE_SYNC=1\nALLOW_PRIVATE_PEERS=true\nSTATS_URL=%s/api/node-report\nSTATS_NAME=node-%s\n' \
    $i $SUB $i $EX $i > "$D/n$i/.qwid/.env"
  (umask 077; printf 'e2e-pass-%s\n' $i > "$D/n$i/pass")
  HOME="$D/n$i" "$D/bin/tool" mkwallet e2e-pass-$i 2>/dev/null | grep -a ADDRESS || exit 1
  echo e2e-pass-$i | HOME="$D/n$i" "$D/bin/genesisTool" keys -out "$D/keys$i.json" >/dev/null 2>&1 || exit 1
done
python3 - "$D" "$REPO/genesis/testdata/genesis-3e.json" <<'PY' || exit 1
import json, sys, time
D, fixture = sys.argv[1], sys.argv[2]
g = json.load(open(fixture))
k = [json.load(open(f'{D}/keys{i}.json')) for i in (1, 2, 3)]
g['date'], g['block_time_interval'], g['difficulty'], g['signature'] = int(time.time()), 3, 500, ""
g['operator_pub_key'], g['operator_pub_key_2'] = k[0]['pub_key'], k[0]['pub_key_2']
g['staked_balances'] = [{"account": x['account'], "amount": 200000000000000, "locked_amount": 0,
    "released_per_block": 0, "delegated_account": i + 1, "operational_account": True,
    "pub_key": x['pub_key'], "pub_key_2": x['pub_key_2']} for i, x in enumerate(k)]
g['transactions'] = []
json.dump(g, open(f'{D}/genesis.json', 'w'), indent=1)
PY
echo e2e-pass-1 | HOME="$D/n1" "$D/bin/genesisTool" sign -genesis "$D/genesis.json" 2>&1 | grep -a "chain tag" || exit 1
for i in 1 2 3; do cp "$D/genesis.json" "$D/n$i/.qwid/genesis/config/genesis.json"; done

say "three nodes and the explorer"
teardown
docker network create --subnet $SUB.0/24 $NET >/dev/null || exit 1
for i in 1 2 3; do
  peers=""; for j in 1 2 3; do [ $j -ne $i ] && peers="$peers $SUB.2$j"; done
  run --name nr-n$i --network $NET --ip $SUB.2$i -v "$D/n$i":/home/q ubuntu:22.04 /e2e/mining -password-file=/home/q/pass $peers
done
sleep 10
run --name nr-ex --net=container:nr-n1 -e BIND_ADDRESS=0.0.0.0 -e EXPLORER_ACCESS_LOG=off ${EXPLORER_ENV:-} -v "$D/n1":/home/q ubuntu:22.04 /e2e/explorer 127.0.0.1 8090

say "reports"
three_online() { [ "$(net | jq '[.producers[] | select(.node.online)] | length')" = 3 ]; }
until_true 90 three_online && pass "all three nodes are listed online" || { fail "not all nodes reported: $(net | jq -c '[.producers[] | {id, node}]' | cut -c1-600)"; docker logs nr-n2 2>&1 | grep -a "node report" | tail -3; }
sleep 25    # two more rounds: latency and propagation need a second report
N=$(net)
check "each node reports under its own account and name" '[.producers[] | select(.node.name == "node-\(.id)")] | length == 3' "$N"
# A report is up to 10 s old and this chain makes a block every 3 s.
check "heights are near the chain's tip" '.best.height as $b | [.producers[] | select(.node.height >= $b - 6 and .node.height <= $b + 1)] | length == 3' "$N"
check "peers, latency and version are reported" '[.producers[] | select(.node.peers >= 1 and .node.latencyMs >= 0 and (.node.version | startswith("3G-")))] | length == 3' "$N"
check "block propagation is known for at least one node" '[.producers[] | select(.node.propagationMs >= 0)] | length >= 1' "$N"
check "no address of a node is in the answer" 'tostring | contains("172.29.78") | not' "$N"

say "a report nobody signed is refused"
out=$(http post "http://127.0.0.1:8090/api/node-report" '{"body":"{}","sig":"00"}')
[ "${out%% *}" = 400 ] && pass "a malformed report answers 400" || fail "malformed report: $out"

say "a stopped node goes silent"
docker stop nr-n3 >/dev/null
silent() { [ "$(net | jq '.producers[] | select(.id == 3) | .node.online')" = false ]; }
until_true 60 silent && pass "node 3 is shown silent within a minute of stopping" || fail "node 3 still online: $(net | jq -c '.producers[] | select(.id==3) | .node')"
check "the other two stay online" '[.producers[] | select(.node.online)] | length == 2' "$(net)"

printf '\n%d passed, %d failed\n' $PASSED $FAILED
if [ "${KEEP:-}" = 1 ]; then echo "left running: $EX/#/network (state in $D)"; else teardown; fi
[ $FAILED -eq 0 ]
