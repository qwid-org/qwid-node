#!/bin/bash
# Plays the lottery of docs/quickstart-contract.md on a running devnet: deploy,
# two tickets, an early draw that is refused before it costs anything, the draw
# and the claim. About 4 minutes.
#
#   devnet/test.sh          through the public API alone
#   devnet/test.sh node     through the node's own RPC
set -eu
cd "$(dirname "$0")/.."
port=${DEVNET_PORT:-18091}
via=()
if [ "${1:-api}" = api ]; then
  tag=$(curl -fsS --max-time 5 "http://127.0.0.1:$port/v1/network" | sed 's/.*"chainTag":"\([0-9a-f]*\)".*/\1/')
  via=(-api http://127.0.0.1:8091 -chain-tag "$tag")
fi
errors=$(mktemp); trap 'rm -f "$errors"' EXIT
# Prints the command's output and keeps it in $out, what it wrote to stderr in
# $err (the log's lines too) and its exit status in $code.
q() {
  local cmd=$1; shift
  code=0
  out=$(devnet/devnet.sh qwid "$cmd" ${via[@]+"${via[@]}"} "$@" < /dev/null 2> "$errors") || code=$?
  err=$(cat "$errors")
  printf '%s\n' "--- $cmd $*" "$out" "$err" | LC_ALL=C grep -aE '^(---|fee|sent|error|completed|contract address|liquid|[0-9]+$|qwd2)' || true
}
fail() { printf '%s\n' "$out" "$err" | tail -20; echo "FAILED: $*" >&2; exit 1; }
last() { printf '%s\n' "$out" | tail -1 | awk '{print $1}'; }
read_() { q read "$@"; [ $code = 0 ] || fail "read $*"; }
height() { curl -fsS --max-time 5 "http://127.0.0.1:$port/v1/network" | sed 's/.*"nodeHeight":\([0-9]*\).*/\1/'; }

q deploy -yes smartContracts/lottery.sol; [ $code = 0 ] || fail deploy
c=$(printf '%s\n' "$out" | awk '/^contract address/ {print $3}')
q call -yes -amount 1 "$c" 'enter()'; [ $code = 0 ] || fail "first ticket"
q call -yes -wallet 2 -amount 1 "$c" 'enter()'; [ $code = 0 ] || fail "second ticket"
read_ "$c" 'ticketsSold()(uint256)'; [ "$(last)" = 2 ] || fail "2 tickets were sold, not $(last)"
read_ "$c" 'closeBlock()(uint256)'; close=$(last)
q call -yes "$c" 'draw()'; [ $code = 1 ] || fail "an early draw must be refused"
case "$err" in *"Nothing was sent"*) ;; *) fail "the early draw was sent" ;; esac
tries=0
until [ "$(height || true)" -gt $((close + 2)) ] 2> /dev/null; do
  tries=$((tries + 1)); [ $tries -le 200 ] || fail "the chain stopped before block $close"
  sleep 3
done
q call -yes "$c" 'draw()'; [ $code = 0 ] || fail draw
read_ "$c" 'lastWinner()(address)'; winner=$(last)
for w in 1 2; do
  q balance -wallet $w
  case "$out" in *"$winner"*) break ;; esac
done
case "$out" in *"$winner"*) ;; *) fail "the winner $winner is neither player" ;; esac
before=$(printf '%s\n' "$out" | awk '/^liquid/ {print $3}')
q call -yes -wallet $w "$c" 'claim()'; [ $code = 0 ] || fail claim
q balance -wallet $w; after=$(printf '%s\n' "$out" | awk '/^liquid/ {print $3}')
awk -v a="$after" -v b="$before" 'BEGIN { exit !(a - b > 1.5 && a - b < 2) }' || fail "the pot was not paid: $before -> $after"
echo "PASS: wallet $w won, $before -> $after QWD"
