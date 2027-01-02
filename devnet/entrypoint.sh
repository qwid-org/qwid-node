#!/bin/bash
# Runs inside the devnet container: makes the chain on the first start, then
# runs one validator and the public API beside it. Wallet 0 is the validator's;
# wallets 1 and 2 hold 1,000,000 test QWD each and can send at once.
set -eu
# It deletes $HOME/.qwid below: a real node's wallets anywhere but in the image.
[ "$HOME" = /data ] && [ -f /opt/qwid/genesis.json ] && [ -f /.dockerenv -o -f /run/.containerenv ] ||
  { echo "this runs only inside the devnet container: use devnet/devnet.sh start" >&2; exit 1; }
umask 077
PASS=devnet
G=$HOME/.qwid/genesis/config/genesis.json

if [ ! -f "$HOME/ready" ]; then
  # A first start that was interrupted leaves no "ready": begin again.
  rm -rf "$HOME/.qwid" "$HOME/api"
  mkdir -p "${G%/*}" "$HOME/api"
  # Loopback only: the chain has no other node.
  printf '%s\n' DELEGATED_ACCOUNT=1 REWARD_PERCENTAGE=100 NODE_IP=127.0.0.1 HEIGHT_OF_NETWORK=0 > "$HOME/.qwid/.env"
  printf '%s\n' $PASS > "$HOME/pass"
  for i in 0 1 2; do
    tool mkwallet $PASS $i > /dev/null
    echo $PASS | genesisTool keys -wallet $i -out "$HOME/keys$i.json" > /dev/null
  done
  jq --argjson now "$(date +%s)" --argjson interval "${BLOCK_SECONDS:-3}" \
     --slurpfile v "$HOME/keys0.json" --slurpfile a "$HOME/keys1.json" --slurpfile b "$HOME/keys2.json" '
    .chain_id = 1337 | .date = $now | .block_time_interval = $interval | .difficulty = 500 | .signature = ""
    | .operator_pub_key = $v[0].pub_key | .operator_pub_key_2 = $v[0].pub_key_2
    | .staked_balances = [.staked_balances[0] + $v[0] + {amount: 200000000000000}]
    | .transactions[0] as $t
    | .transactions = [$a[0], $b[0] | $t + . + {amount: 100000000000000, escrow_transactions_delay: 0}]
  ' /opt/qwid/genesis.json > "$G"
  echo $PASS | genesisTool sign -genesis "$G" > "$HOME/sign.log" 2>&1 || { cat "$HOME/sign.log" >&2; exit 1; }
  touch "$HOME/ready"
fi

mining -password-file="$HOME/pass" &
node=$!
BIND_ADDRESS=0.0.0.0 api -db "$HOME/api/index.db" -genesis "$G" &
api=$!
trap 'kill -TERM $node $api 2>/dev/null || true' TERM INT
code=0
wait -n || code=$?
# One ended, or we were told to stop: end both, and let the node finish writing.
kill -TERM $node $api 2>/dev/null || true
wait || true
exit $code
