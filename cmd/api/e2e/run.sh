#!/bin/bash
# End-to-end run of cmd/api on three real nodes in Docker (no sudo needed; the
# user must be able to run docker). See README.md.
#
#   cmd/api/e2e/run.sh            build, start three validators and two APIs, run the checks
#   KEEP=1 cmd/api/e2e/run.sh     ... and leave the containers running afterwards
#   E2E_DIR=<dir>                 state directory (default: a new temporary one)
#
# Needs: docker with the ubuntu:22.04 image, jq, python3, the Go toolchain and
# the node's build dependencies (liboqs in /usr/local/lib, mounted into the
# containers). Uses the Docker network qwid-api-e2e (172.29.77.0/24) and the
# containers e2e-n1..3, e2e-api1, e2e-api2; it removes and recreates them.
set -u
REPO=$(cd "$(dirname "$0")/../../.." && pwd)
D=${E2E_DIR:-$(mktemp -d -t qwid-api-e2e.XXXXXX)}
NET=qwid-api-e2e
SUB=172.29.77
PASSED=0; FAILED=0

say()  { printf '\n== %s\n' "$*"; }
pass() { PASSED=$((PASSED+1)); printf 'PASS  %s\n' "$*"; }
fail() { FAILED=$((FAILED+1)); printf 'FAIL  %s\n' "$*"; }
# check <description> <jq filter that must be true> <json>
check() { if printf '%s' "$3" | jq -e "$2" >/dev/null 2>&1; then pass "$1"; else fail "$1 :: $(printf '%s' "$3" | cut -c1-300)"; fi; }

# api <n> GET <path> | api <n> POST <path> <json>: sets CODE and BODY. The
# request is made inside the API's own container (the node's namespace), so
# it also works while that node is cut off.
api() {
  local n=$1 m=$2 p=$3 out
  if [ "$m" = GET ]; then out=$(docker exec e2e-api$n /e2e/tool get "http://127.0.0.1:8091$p" 2>/dev/null)
  else out=$(docker exec e2e-api$n /e2e/tool post "http://127.0.0.1:8091$p" "$4" 2>/dev/null); fi
  out=$(printf '%s\n' "$out" | grep -a '^HTTP ' | tail -1); out=${out#HTTP }
  CODE=${out%% *}; BODY=${out#* }
}
field() { printf '%s' "$BODY" | jq -r "$1"; }
# until_true <seconds> <command...>: retry once a second
until_true() { local t=$1; shift; while [ $t -gt 0 ]; do "$@" && return 0; sleep 1; t=$((t-1)); done; return 1; }

start_node() {
  local i=$1 peers="" j
  for j in 1 2 3; do [ $j -ne $i ] && peers="$peers $SUB.2$j"; done
  docker rm -f e2e-n$i >/dev/null 2>&1
  docker run -d --name e2e-n$i --network $NET --ip $SUB.2$i --user "$(id -u):$(id -g)" \
    -e HOME=/home/q -e LD_LIBRARY_PATH=/usr/local/lib -v /usr/local/lib:/usr/local/lib:ro \
    -v "$D/n$i":/home/q -v "$D/bin":/e2e:ro ubuntu:22.04 \
    /e2e/mining -password-file=/home/q/pass $peers >/dev/null
}
start_api() {
  local i=$1 genesis=()
  # API 2 must learn the network ID from RPC alone.
  if [ "$i" = 1 ]; then genesis=(-genesis /home/q/.qwid/genesis/config/genesis.json); fi
  docker rm -f e2e-api$i >/dev/null 2>&1
  docker run -d --name e2e-api$i --net=container:e2e-n$i --user "$(id -u):$(id -g)" \
    -e HOME=/home/q -e LD_LIBRARY_PATH=/usr/local/lib -v /usr/local/lib:/usr/local/lib:ro \
    -v "$D/n$i":/home/q -v "$D/bin":/e2e:ro ubuntu:22.04 \
    /e2e/api -db /home/q/api/index.db "${genesis[@]}" >/dev/null
}
synced() { api $1 GET /v1/health; [ "$CODE" = 200 ] && [ "$(field '.node and .lag == 0 and .indexed > 2')" = true ]; }

setup() {
  say "build ($D)"
  mkdir -p "$D/bin"
  (cd "$REPO" && go build -o "$D/bin/mining" ./cmd/mining && go build -o "$D/bin/api" ./cmd/api &&
    go build -o "$D/bin/genesisTool" ./cmd/genesisTool && go build -o "$D/bin/tool" ./cmd/api/e2e/tool) || exit 1

  say "wallets and genesis"
  local i
  for i in 1 2 3; do
    mkdir -p "$D/n$i/.qwid/genesis/config"
    printf 'DELEGATED_ACCOUNT=%s\nREWARD_PERCENTAGE=100\nNODE_IP=%s.2%s\nNODE_IP_SELF_NONCE=127.0.0.1\nHEIGHT_OF_NETWORK=0\nMIN_PEERS_FOR_LARGE_SYNC=1\nALLOW_PRIVATE_PEERS=true\n' \
      $i $SUB $i > "$D/n$i/.qwid/.env"
    (umask 077; printf 'e2e-pass-%s\n' $i > "$D/n$i/pass")
    HOME="$D/n$i" "$D/bin/tool" mkwallet e2e-pass-$i 2>/dev/null | grep -a ADDRESS || exit 1
    echo e2e-pass-$i | HOME="$D/n$i" "$D/bin/genesisTool" keys -out "$D/keys$i.json" >/dev/null 2>&1 || exit 1
  done
  # Three validators of 2,000,000 QWD each; validators 2 and 3 also get
  # 10,000 liquid QWD (genesis identities have their keys registered, so
  # they can send at once). Block interval 3 s.
  python3 - "$D" "$REPO/genesis/testdata/genesis-3e.json" <<'PY' || exit 1
import json, sys, time
D, fixture = sys.argv[1], sys.argv[2]
g = json.load(open(fixture))
g['chain_id'] = 1  # exercise a different ID from the process default (23)
k = [json.load(open(f'{D}/keys{i}.json')) for i in (1, 2, 3)]
g['date'], g['block_time_interval'], g['difficulty'], g['signature'] = int(time.time()), 3, 500, ""
g['operator_pub_key'], g['operator_pub_key_2'] = k[0]['pub_key'], k[0]['pub_key_2']
g['staked_balances'] = [{"account": x['account'], "amount": 200000000000000, "locked_amount": 0,
    "released_per_block": 0, "delegated_account": i + 1, "operational_account": True,
    "pub_key": x['pub_key'], "pub_key_2": x['pub_key_2']} for i, x in enumerate(k)]
t = g['transactions'][0]
g['transactions'] = [dict(t, account=x['account'], amount=1000000000000, escrow_transactions_delay=0, signature="") for x in k[1:]]
json.dump(g, open(f'{D}/genesis.json', 'w'), indent=1)
PY
  echo e2e-pass-1 | HOME="$D/n1" "$D/bin/genesisTool" sign -genesis "$D/genesis.json" 2>&1 | grep -a "chain tag" || exit 1
  for i in 1 2 3; do cp "$D/genesis.json" "$D/n$i/.qwid/genesis/config/genesis.json"; done

  say "three nodes and two APIs"
  docker network inspect $NET >/dev/null 2>&1 || docker network create --subnet $SUB.0/24 $NET >/dev/null || exit 1
  for i in 1 2 3; do start_node $i; done
  sleep 10
  start_api 1; start_api 2
}

teardown() { docker rm -f e2e-api1 e2e-api2 e2e-n1 e2e-n2 e2e-n3 >/dev/null 2>&1; docker network rm $NET >/dev/null 2>&1; }

# send <api n> <sender node dir n> <recipient> <amount>: signs offline from
# what /v1/network says and submits; sets HASH and RAW, CODE and BODY.
send() {
  api $1 GET /v1/network
  local tag id height out
  tag=$(field .chainTag); id=$(field .chainId); height=$(field .nodeHeight)
  out=$(HOME="$D/n$2" "$D/bin/tool" sign e2e-pass-$2 "$tag" "$id" "$height" "$3" "$4" 2>/dev/null)
  HASH=$(printf '%s\n' "$out" | awk '/^HASH/{print $2}'); RAW=$(printf '%s\n' "$out" | awk '/^RAW/{print $2}')
  api $1 POST /v1/transactions "{\"raw\":\"$RAW\"}"
}
state_is() { api $1 GET /v1/transactions/$2; [ "$(field .state)" = "$3" ] && [ "$(field '.indexing // false')" = false ]; }
# feed <api> <address> <cursor>: the address as given when it is in a prefixed
# form (qwd2…, 0x…), else 40 hex digits behind 0x - bare hex is refused.
feed() { local a=$2; case "$a" in qwd*|0x*) ;; *) a="0x$a";; esac; api $1 POST /v1/deposits/query "{\"addresses\":[\"$a\"],\"cursor\":\"$3\"}"; }

[ "${SKIP_SETUP:-}" = 1 ] || setup

say "sync"
until_true 120 synced 1 && until_true 60 synced 2 && pass "both APIs indexed their node to its tip" || { fail "the APIs did not reach their nodes' tips"; docker logs e2e-api1 2>&1 | tail -5; exit 1; }

say "a. network"
api 2 GET /v1/network
check "chain ID from RPC without a genesis file" '.chainId == 1' "$BODY"
api 1 GET /v1/network
check "chain ID with the genesis file" '.chainId == 1' "$BODY"
want=$(HOME="$D/n1" "$D/bin/genesisTool" tag -genesis "$D/genesis.json" 2>/dev/null | awk '/^chain tag:/{print $3}')
check "chain tag equals genesisTool's ($want)" ".chainTag == \"$want\" and .blockInterval == 3 and .maxGasPrice == \"100000\"" "$BODY"
A2=$(jq -r .account "$D/keys2.json")
api 1 GET /v1/accounts/0x$A2
check "validator 2's liquid balance is its genesis grant" '.balance == "1000000000000" and .receivedCount == 1' "$BODY"
api 1 GET "/v1/accounts/0x$A2/transactions"
check "its history is the genesis transfer, credited at block 0" '.transactions | length == 1 and .[0].height == 0 and .[0].creditHeight == 0 and .[0].direction == "received"' "$BODY"
api 1 GET /v1/accounts/0x$A2/keys
check "its two genesis keys are registered" '.hasPrimary and .hasSecondary and (.keys | length == 2)' "$BODY"

say "b. a transfer signed offline and submitted through the API"
R1=$(head -c 20 /dev/urandom | od -An -tx1 | tr -d ' \n')
send 1 2 $R1 123456789; H1=$HASH; RAW1=$RAW
check "submission accepted (202, pending)" ".hash == \"$H1\" and .state == \"pending\"" "$BODY"
[ "$CODE" = 202 ] && pass "HTTP 202" || fail "HTTP $CODE"
api 1 GET /v1/transactions/$H1
check "status right after: pending, amount and fee as signed" '.state == "pending" and .amount == "123456789" and .kind == "transfer"' "$BODY"
until_true 90 state_is 1 $H1 confirmed && pass "pending -> confirmed" || fail "not confirmed: $BODY"
check "confirmed with a credit height and confirmations" '.creditHeight == .height and .confirmations >= 1 and .final == false' "$BODY"
api 1 GET "/v1/accounts/0x$R1/transactions"
check "the recipient's history lists it as received" ".transactions | length == 1 and .[0].hash == \"$H1\" and .[0].direction == \"received\"" "$BODY"
api 1 GET /v1/accounts/0x$R1
check "the recipient's balance is the amount" '.balance == "123456789"' "$BODY"
api 1 GET "/v1/accounts/0x$A2/transactions"
check "the sender's history lists it as sent, newest first" ".transactions | length == 2 and .[0].hash == \"$H1\" and .[0].direction == \"sent\"" "$BODY"
feed 1 $R1 ""
check "the deposit feed has exactly one credit" ".events | length == 1 and .[0].type == \"credit\" and .[0].txHash == \"$H1\" and .[0].amount == \"123456789\"" "$BODY"
CUR1=$(field .cursor)
until_true 60 state_is 2 $H1 confirmed && pass "the API beside node 2 indexed the same transfer" || fail "API 2: $BODY"

say "c. the same bytes again"
api 1 POST /v1/transactions "{\"raw\":\"$RAW1\"}"
[ "$CODE" = 202 ] && pass "a confirmed transaction resubmitted: 202 (already known)" || fail "HTTP $CODE $BODY"
sleep 8
feed 1 $R1 ""
check "still one credit" '.events | length == 1' "$BODY"
api 1 POST /v1/transactions "{\"raw\":\"${RAW1}00\"}"
[ "$CODE" = 400 ] && pass "a trailing byte: 400, nothing sent" || fail "HTTP $CODE $BODY"

say "d. a fork: node 1 alone includes a transfer, the other two outgrow it"
docker network disconnect $NET e2e-n1
sleep 3
R2=$(head -c 20 /dev/urandom | od -An -tx1 | tr -d ' \n')
send 1 2 $R2 777; H2=$HASH; RAW2=$RAW
[ "$CODE" = 202 ] && pass "submitted to the cut-off node" || fail "HTTP $CODE $BODY"
if until_true 180 state_is 1 $H2 confirmed; then
  pass "the cut-off node included it"; FORKH=$(field .height)
  feed 1 $R2 ""
  check "API 1 credited it on its branch" ".events | length == 1 and .[0].type == \"credit\" and .[0].creditHeight == $FORKH" "$BODY"
  CUR2=$(field .cursor)
  docker pause e2e-n1 >/dev/null      # node 1's branch stops growing
  api 1 GET /v1/health
  check "with its node frozen the API reports node:false and keeps answering" '.node == false' "$BODY"
  ahead() { api 2 GET /v1/health; [ "$(field .nodeHeight)" -gt $((FORKH + 6)) ]; }
  until_true 240 ahead && pass "nodes 2 and 3 are past block $((FORKH + 6))" || fail "the majority branch did not grow"
  api 2 GET /v1/transactions/$H2
  [ "$CODE" = 404 ] && pass "the majority branch does not know the transfer" || fail "API 2 knows it: $CODE $BODY"
  docker unpause e2e-n1 >/dev/null
  docker network connect --ip $SUB.21 $NET e2e-n1
  # The revert may arrive alone or, when the adopted branch includes the
  # transfer again before the index's next pass, together with the new
  # credit: the first event after the cursor is the revert either way.
  reverted() { feed 1 $R2 "$CUR2"; [ "$(field '.events | length')" -ge 1 ]; }
  if until_true 300 reverted; then
    check "after healing the feed continues with a revert of that credit" ".events[0].type == \"revert\" and .events[0].txHash == \"$H2\" and .events[0].amount == \"777\" and .events[0].creditHeight == $FORKH and .events[0].confirmations == 0" "$BODY"
    # The cursor right after the revert: <feed id>.<its seq>.
    CUR2="$(field .cursor | cut -d. -f1).$(field '.events[0].seq')"
  else fail "no revert within 300 s: $BODY"; docker logs e2e-api1 2>&1 | grep -a "index:" | tail -5; fi
  # The revert is written when the index rolls back; the adopted branch is
  # indexed after it.
  caught_up() { api 1 GET /v1/blocks/$((FORKH + 5)); [ "$CODE" = 200 ]; }
  until_true 120 caught_up
  same=true
  for h in $((FORKH - 1)) $FORKH $((FORKH + 1)) $((FORKH + 5)); do
    api 1 GET /v1/blocks/$h; a=$(field .hash); api 2 GET /v1/blocks/$h; b=$(field .hash)
    [ -n "$a" ] && [ "$a" = "$b" ] || { same=false; echo "block $h: API 1 $a, API 2 $b"; }
  done
  $same && pass "blocks $((FORKH - 1)), $FORKH, $((FORKH + 1)), $((FORKH + 5)) are the same on both APIs" || fail "the two indexes differ"
  # After healing, node 1 may relay the orphaned transfer and the majority
  # branch include it again before this line runs: either the recipient holds
  # nothing, or the transfer is credited again above the fork height.
  api 1 GET /v1/accounts/0x$R2; bal=$(field .balance)
  api 1 GET /v1/transactions/$H2
  if [ "$bal" = 0 ]; then pass "the node's balance of the recipient is 0 again"
  elif [ "$bal" = 777 ] && [ "$(field '.creditHeight // 0')" -gt "$FORKH" ]; then pass "the transfer was included again by itself at block $(field .creditHeight) (balance 777)"
  else fail "recipient balance $bal after the fork: $BODY"; fi
  api 1 GET /v1/transactions/$H2; echo "      status of the orphaned transfer on API 1: $CODE $(printf '%s' "$BODY" | cut -c1-160)"
  api 1 POST /v1/transactions "{\"raw\":\"$RAW2\"}"
  if [ "$CODE" = 202 ] && until_true 120 state_is 1 $H2 confirmed; then
    feed 1 $R2 "$CUR2"
    check "resent after the fork: a new credit follows the revert" ".events | length == 1 and .[0].type == \"credit\" and .[0].txHash == \"$H2\" and .[0].creditHeight > $FORKH" "$BODY"
    feed 1 $R2 ""
    check "the whole feed for that address: credit, revert, credit" '[.events[].type] == ["credit","revert","credit"]' "$BODY"
  else fail "the resent transfer was not included: $CODE $BODY"; fi
else
  fail "the cut-off node did not include the transfer: $BODY"
  docker network connect --ip $SUB.21 $NET e2e-n1
fi

say "e. restart of the API"
feed 1 $R1 ""; before=$BODY
api 1 GET /v1/accounts/0x$R1; R1T=$(field .address)
feed 1 "$R1T" ""
[ "$(field '.events | map(.seq)')" = "$(printf '%s' "$before" | jq -r '.events | map(.seq)')" ] && check "a deposit query naming the address as text ($R1T) gives the same events, each with both forms" ".events | length >= 1 and all(.address == \"$R1T\" and .addressHex == \"$R1\")" "$BODY" || fail "text deposit query differs: $BODY"
api 1 POST /v1/deposits/query "{\"addresses\":[\"$R1\"],\"cursor\":\"\"}"
[ "$CODE" = 400 ] && pass "a deposit query with bare hex is refused (400)" || fail "bare hex deposit query: HTTP $CODE"
docker restart e2e-api1 >/dev/null
until_true 60 synced 1 && pass "the API is back at its node's tip" || fail "not synced after restart"
feed 1 $R1 "$CUR1"
check "the old cursor is accepted and returns nothing new" '.events | length == 0' "$BODY"
[ "$(field .cursor)" = "$CUR1" ] && pass "same index id, same position ($CUR1)" || fail "cursor $(field .cursor), was $CUR1"
feed 1 $R1 ""
[ "$(field '.events')" = "$(printf '%s' "$before" | jq -r '.events | map(del(.confirmations))' 2>/dev/null)" ] || true
check "the feed from the start is the same event with the same seq" ".events | length == 1 and .[0].seq == $(printf '%s' "$before" | jq '.events[0].seq')" "$BODY"

say "f. a phone wallet: the mobile core (mobile/cmd/qwidcore) opens its account and sends"
# What the QWIDChain app does, through the same Go surface it binds: keys from
# a 24-word phrase, no wallet file, no node package, only the API.
(cd "$REPO" && go build -o "$D/bin/qwidcore" ./mobile/cmd/qwidcore) || fail "qwidcore does not build"
MH="$D/phone"; mkdir -p "$MH"   # an empty HOME: the core needs no .env
(umask 077; echo "letter advice cage absurd amount doctor acoustic avoid letter advice cage absurd amount doctor acoustic avoid letter advice cage absurd amount doctor acoustic bless" > "$D/phrase")
core() { HOME="$MH" "$D/bin/qwidcore" "$@" -phrase-file "$D/phrase" -chain-tag "$TAG" -chain-id "$CHAIN_ID" 2>"$D/qwidcore.err"; }
HOME="$MH" "$D/bin/qwidcore" selftest 2>/dev/null | grep -q '^SELFTEST ok' && pass "the core's self-test passes on an empty HOME" || fail "self-test: $(cat "$D/qwidcore.err" 2>/dev/null)"
api 1 GET /v1/network; TAG=$(field .chainTag); CHAIN_ID=$(field .chainId)
out=$(core address); MW=$(printf '%s\n' "$out" | awk '$1=="ADDRESS"{print $2}'); MK=$(printf '%s\n' "$out" | awk '/^KEYIDS/{print $2}')
MWT=$(printf '%s\n' "$out" | awk '$1=="ADDRESSTEXT"{print $2}')
[ ${#MW} = 40 ] && pass "address from the phrase: $MW" || fail "no address: $(cat "$D/qwidcore.err")"
case "$MWT" in qwd2*) [ ${#MWT} = 42 ] && pass "and as people write it: $MWT" || fail "address text $MWT is not 42 characters";; *) fail "no address text: $out";; esac
api 1 GET /v1/accounts/$MWT
check "the API reads the text form and answers both forms of the same address" ".address == \"$MWT\" and .addressHex == \"$MW\"" "$BODY"
api 1 GET /v1/accounts/$MW
[ "$CODE" = 400 ] && check "bare hex is refused, with what to write instead" '.error.message | test("0x")' "$BODY" || fail "bare hex account path: HTTP $CODE $BODY"
kq="keyId=0x${MK%,*}&keyId=0x${MK#*,}"
api 1 GET "/v1/accounts/$MWT/keys?$kq"
check "before anything: no key in force, no commitment, nothing bound elsewhere" '(.keys | length == 0) and .recoveryCommit == "" and .recoveryPending == "" and .spareCommit == "" and (.boundElsewhere | length == 0)' "$BODY"
send 1 3 $MW 500000000; HF=$HASH
until_true 90 state_is 1 $HF confirmed && pass "funded with 5 QWD (an unopened address receives)" || fail "funding not confirmed: $BODY"

api 1 GET /v1/network; out=$(core opening -height "$(field .nodeHeight)")
HO=$(printf '%s\n' "$out" | awk '/^HASH/{print $2}'); FO=$(printf '%s\n' "$out" | awk '/^FEE/{print $2}')
api 1 POST /v1/transactions "{\"raw\":\"$(printf '%s\n' "$out" | awk '/^BYTES/{print $2}')\"}"
[ "$CODE" = 202 ] && pass "the opening is accepted (202)" || fail "opening: HTTP $CODE $BODY $(cat "$D/qwidcore.err")"
until_true 90 state_is 1 $HO confirmed && pass "the opening is confirmed" || fail "opening not confirmed: $BODY"
api 1 GET "/v1/accounts/$MWT/keys?$kq"
check "after it: the primary key is in force, the other key's id is the spare" ".hasPrimary and (.keys | length == 1) and .keys[0].keyIdHex == \"${MK%,*}\" and (.keys[0].keyId | startswith(\"qwdkey2\")) and .spareCommitHex == \"${MK#*,}\"" "$BODY"
check "and the recovery commitment is set (in force or pending)" '(.recoveryCommit + .recoveryPending) | length == 40' "$BODY"

R3=$(head -c 20 /dev/urandom | od -An -tx1 | tr -d ' \n')
# The recipient as a person gives it: the API's text form of R3, read by the
# phone core. The coins must arrive at R3's 20 bytes.
api 1 GET /v1/accounts/0x$R3; R3T=$(field .address)
case "$R3T" in qwd2*) pass "the recipient as text: $R3T";; *) fail "no text form of $R3: $BODY";; esac
api 1 GET /v1/network; out=$(core transfer -to $R3T -amount 1.25 -height "$(field .nodeHeight)")
HT=$(printf '%s\n' "$out" | awk '/^HASH/{print $2}'); FT=$(printf '%s\n' "$out" | awk '/^FEE/{print $2}'); RAWT=$(printf '%s\n' "$out" | awk '/^BYTES/{print $2}')
api 1 POST /v1/transactions "{\"raw\":\"$RAWT\"}"
[ "$CODE" = 202 ] && pass "the transfer of 1.25 QWD is accepted (202)" || fail "transfer: HTTP $CODE $BODY $(cat "$D/qwidcore.err")"
until_true 90 state_is 1 $HT confirmed && pass "the transfer is confirmed" || fail "transfer not confirmed: $BODY"
check "as signed: amount 125000000, fee $FT" ".amount == \"125000000\" and .fee == \"$FT\" and .kind == \"transfer\"" "$BODY"
api 1 GET /v1/accounts/0x$R3
check "the recipient holds 1.25 QWD" '.balance == "125000000"' "$BODY"
api 1 GET /v1/accounts/$MWT
check "the wallet holds 5 - 1.25 - both fees" ".balance == \"$((500000000 - 125000000 - FO - FT))\"" "$BODY"
api 1 GET "/v1/accounts/$MWT/transactions"
check "its history, newest first: transfer, opening, funding" "[.transactions[].hash] == [\"$HT\",\"$HO\",\"$HF\"]" "$BODY"
feed 1 $R3 ""
check "the deposit feed credits the recipient once" ".events | length == 1 and .[0].txHash == \"$HT\" and .[0].amount == \"125000000\"" "$BODY"
api 1 POST /v1/transactions "{\"raw\":\"$RAWT\"}"
[ "$CODE" = 202 ] && pass "the same bytes again: 202" || fail "HTTP $CODE $BODY"
sleep 8; feed 1 $R3 ""
check "still one credit" '.events | length == 1' "$BODY"

say "g. staking from the phone wallet: stake, pacing, reward withdrawal, unstake"
# stakeop <stake|unstake|withdraw> <account> <amount text>: sets HS, FS, CODE, BODY
stakeop() {
  api 1 GET /v1/network
  local out; out=$(core "$1" -account "$2" -amount "$3" -height "$(field .nodeHeight)")
  HS=$(printf '%s\n' "$out" | awk '/^HASH/{print $2}'); FS=$(printf '%s\n' "$out" | awk '/^FEE/{print $2}')
  api 1 POST /v1/transactions "{\"raw\":\"$(printf '%s\n' "$out" | awk '/^BYTES/{print $2}')\"}"
}
height_at_least() { api 1 GET /v1/network; [ "$(field .nodeHeight)" -ge "$1" ]; }
position() { api 1 GET "/v1/accounts/$MWT/staking"; }
send 1 3 $MW 220000000000; HF2=$HASH
until_true 90 state_is 1 $HF2 confirmed && pass "funded with 2,200 QWD more" || fail "funding not confirmed: $BODY"
api 1 GET /v1/accounts/$MWT; B0=$(field .balance)
position
check "no position yet; pacing 36 blocks, minimum stake from genesis" '(.positions | length == 0) and .pacingBlocks == 36 and .minStake == "100000000000"' "$BODY"
until_true 150 height_at_least 37 || fail "the chain did not reach height 37"
stakeop stake 1 1000; H1S=$HS; F1S=$FS
[ "$CODE" = 202 ] && pass "a stake of 1,000 QWD into delegated account 1 is accepted (202)" || fail "stake: HTTP $CODE $BODY $(cat "$D/qwidcore.err")"
until_true 90 state_is 1 $H1S confirmed && pass "the stake is confirmed" || fail "stake not confirmed: $BODY"
check "its kind is staking, amount 1,000 QWD" '.kind == "staking" and .amount == "100000000000"' "$BODY"
position
check "the position: 1,000 QWD staked in account 1, paced until lastStakeHeight + 36" '(.positions | length == 1) and .positions[0].id == 1 and .positions[0].staked == "100000000000" and .positions[0].locked == "0" and .positions[0].nextChangeAt == .positions[0].lastStakeHeight + 36 and .positions[0].operational == false' "$BODY"
NEXT=$(field '.positions[0].nextChangeAt')
api 1 GET /v1/accounts/$MWT
check "the balance fell by the stake and its fee" ".balance == \"$((B0 - 100000000000 - F1S))\"" "$BODY"
stakeop stake 1 1000
check "a second stake inside the pacing period is refused: 422 stake_rule" '.error.code == "tx_rejected" and .error.reason == "stake_rule" and .error.resend == true' "$BODY"
[ "$CODE" = 422 ] || fail "second stake: HTTP $CODE"
sleep 4; api 1 GET /v1/validators
check "validators: account 1 with its exact total (2,001,000 QWD) and 2 stakers" '[.validators[] | select(.id == 1)][0] | .totalStaked == "200100000000000" and .totalStakedApproximate == false and .stakerCount == 2 and .hasOperator' "$BODY"
check "its statistics: blocks produced, the operator share its node declares (100 per mille)" '[.validators[] | select(.id == 1)][0].stats | .blocksProduced > 0 and .lastBlockHeight > 0 and .rewardShare.last == 100 and .rewardShare.min == 100' "$BODY"
check "three validators listed, ascending" '[.validators[].id] == [1,2,3] and .window == 1000' "$BODY"
has_rewards() { position; [ "$(field '.positions[0].withdrawable | tonumber > 0')" = true ]; }
until_true 120 has_rewards && pass "rewards accrue to the position ($(field '.positions[0].withdrawable') base units)" || fail "no rewards: $BODY"
W=$(field '.positions[0].withdrawable')
api 1 GET /v1/accounts/$MWT; B1=$(field .balance)
stakeop withdraw 1 "$(awk -v w="$W" 'BEGIN{printf "%.8f", w/100000000}')"; HW=$HS; FW=$FS
[ "$CODE" = 202 ] && pass "a withdrawal of the rewards is accepted inside the pacing period (not paced)" || fail "withdraw: HTTP $CODE $BODY $(cat "$D/qwidcore.err")"
until_true 90 state_is 1 $HW confirmed && pass "the withdrawal is confirmed" || fail "withdrawal not confirmed: $BODY"
check "its amount is negative: -$W" ".kind == \"staking\" and .amount == \"-$W\"" "$BODY"
api 1 GET /v1/accounts/$MWT
check "the balance rose by the rewards less the fee" ".balance == \"$((B1 + W - FW))\"" "$BODY"; B2=$(field .balance)
until_true 200 height_at_least "$NEXT" && pass "the pacing period is over (height $NEXT)" || fail "height $NEXT not reached"
stakeop unstake 1 1000; HU=$HS; FU=$FS
[ "$CODE" = 202 ] && pass "the unstake of everything is accepted" || fail "unstake: HTTP $CODE $BODY $(cat "$D/qwidcore.err")"
until_true 90 state_is 1 $HU confirmed && pass "the unstake is confirmed" || fail "unstake not confirmed: $BODY"
position
check "nothing staked any more" '[.positions[] | select(.id == 1 and .staked != "0")] | length == 0' "$BODY"
api 1 GET /v1/accounts/$MWT
check "the stake is back in the balance, less the fee" ".balance == \"$((B2 + 100000000000 - FU))\"" "$BODY"
api 1 GET "/v1/accounts/$MWT/transactions"
check "history, newest first: unstake, withdrawal, stake" "[.transactions[0:3][].hash] == [\"$HU\",\"$HW\",\"$H1S\"] and ([.transactions[0:3][].kind] | unique) == [\"staking\"]" "$BODY"

say "h. the phone wallet registers its committed spare key, signed by itself"
# regop <register-spare|register-vouched> <slot>: sets HS, CODE, BODY
regop() {
  api 1 GET /v1/network
  local out; out=$(core "$1" -slot "$2" -height "$(field .nodeHeight)")
  HS=$(printf '%s\n' "$out" | awk '/^HASH/{print $2}'); FS=$(printf '%s\n' "$out" | awk '/^FEE/{print $2}')
  api 1 POST /v1/transactions "{\"raw\":\"$(printf '%s\n' "$out" | awk '/^BYTES/{print $2}')\"}"
}
api 1 GET /v1/accounts/$MWT; BR=$(field .balance)
regop register-spare secondary; HR=$HS; FR=$FS
[ "$CODE" = 202 ] && pass "the spare's own registration is accepted while the primary is live (202)" || fail "register-spare: HTTP $CODE $BODY $(cat "$D/qwidcore.err")"
until_true 90 state_is 1 $HR confirmed && pass "it is confirmed" || fail "spare registration not confirmed: $BODY"
api 1 GET "/v1/accounts/$MWT/keys?keyId=0x${MK%,*}&keyId=0x${MK#*,}"
check "both keys are in force: the primary, then the committed spare" ".hasPrimary and .hasSecondary and (.keys | length == 2) and .keys[0].keyIdHex == \"${MK%,*}\" and .keys[1].keyIdHex == \"${MK#*,}\" and .keys[1].primary == false and .spareCommitHex == \"${MK#*,}\"" "$BODY"
api 1 GET /v1/accounts/$MWT
check "it cost its fee only" ".balance == \"$((BR - FR))\"" "$BODY"
regop register-spare secondary
[ "$CODE" = 422 ] && pass "registering the same key again is refused (422)" || fail "second register-spare: HTTP $CODE $BODY"
api 1 GET /v1/network
out=$(core transfer -to $R3 -amount 1 -height "$(field .nodeHeight)"); HT2=$(printf '%s\n' "$out" | awk '/^HASH/{print $2}')
api 1 POST /v1/transactions "{\"raw\":\"$(printf '%s\n' "$out" | awk '/^BYTES/{print $2}')\"}"
until_true 90 state_is 1 $HT2 confirmed && pass "a transfer still works with two keys in force" || fail "transfer after the registration: $CODE $BODY"
rm -f "$D/phrase"

say "result: $PASSED passed, $FAILED failed (state in $D)"
[ "${KEEP:-}" = 1 ] || teardown
[ $FAILED -eq 0 ]
