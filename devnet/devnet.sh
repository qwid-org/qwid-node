#!/bin/bash
# A QWID chain of your own, on your machine, with test coins. Needs Docker, git
# and curl.
#
#   devnet/devnet.sh start         build (the first time takes a while) and start
#   devnet/devnet.sh qwid <args>   the qwid command inside it, as wallet 1
#   devnet/devnet.sh status        height, API address and chain tag
#   devnet/devnet.sh logs          follow the node's output
#   devnet/devnet.sh stop          stop; the chain is kept
#   devnet/devnet.sh reset         delete the chain; the next start makes a new one
#
# DEVNET_PORT (18091) is the API's port on 127.0.0.1, BLOCK_SECONDS (3) the
# block interval of a NEW chain. See devnet/README.md.
set -eu
NAME=qwid-devnet
PORT=${DEVNET_PORT:-18091}
REPO=$(cd "$(dirname "$0")/.." && pwd)

die() { echo "devnet: $*" >&2; exit 1; }
running() { [ "$(docker inspect -f '{{.State.Running}}' $NAME 2>/dev/null)" = true ]; }
need() { running || die "it is not running: devnet/devnet.sh start"; }
address() { docker port $NAME 8091/tcp | head -1; }
network() { curl -fsS --max-time 5 "http://$(address)/v1/network" 2>/dev/null; }

for c in docker git curl; do command -v $c > /dev/null || die "$c is not installed"; done
docker info > /dev/null 2>&1 || die "Docker is not running"

case "${1:-}" in
start)
  if running; then echo "already running"; exec "$REPO/devnet/devnet.sh" status; fi
  [ -z "$(git -C "$REPO" status --porcelain --untracked-files=no)" ] ||
    echo "note: the image is built from the last commit, without your uncommitted changes"
  git -C "$REPO" archive --format=tar HEAD | docker build -q -t $NAME -f devnet/Dockerfile - > /dev/null
  docker rm $NAME > /dev/null 2>&1 || true
  docker run -d --init --name $NAME --stop-timeout 60 -e BLOCK_SECONDS="${BLOCK_SECONDS:-3}" \
    -p "127.0.0.1:$PORT:8091" -v $NAME:/data $NAME > /dev/null
  for _ in $(seq 60); do
    running || { docker logs --tail 20 $NAME >&2; die "the node stopped"; }
    # A new block: the chain runs, also one that was stopped.
    height=$(network | sed -n 's/.*"nodeHeight": *\([0-9]*\).*/\1/p')
    if [ -n "$height" ]; then
      first=${first:-$height}
      [ "$height" -gt "$first" ] && exec "$REPO/devnet/devnet.sh" status
    fi
    sleep 1
  done
  docker logs --tail 20 $NAME >&2
  die "no new block after 60 seconds"
  ;;
status)
  need
  echo "API: http://$(address)"
  network || die "the API does not answer yet"
  echo
  ;;
qwid)
  need
  shift
  [ $# -gt 0 ] || die "which command? For example: devnet/devnet.sh qwid balance"
  cmd=$1; shift
  # These wallets' password is public: they must not sign for another network.
  takes=
  for f in "$@"; do
    case "$f" in
      -api|--api|-node|--node) takes=1; continue ;;
      -api=*|--api=*|-node=*|--node=*) f=${f#*=} ;;
      *) [ -n "$takes" ] || continue ;;
    esac
    takes=
    case "$f" in
      http://127.0.0.1:8091|127.0.0.1) ;; # the container's own
      *) die "$f is not the test chain: use your own qwid for it" ;;
    esac
  done
  tty=-i; [ -t 0 ] && [ -t 1 ] && tty=-it
  # The files in this folder reach the container as a copy, read by the compiler.
  docker exec $NAME sh -c 'rm -rf /work/*'
  args=() file=
  for f in "$@"; do
    flag=
    case "$f" in
      -abi=*|--abi=*|-bin=*|--bin=*|-source=*|--source=*) flag=${f%%=*}= f=${f#*=} file=1 ;;
      *.sol) file=1 ;;
    esac
    if [ -n "$file" ] && [ -f "$f" ]; then
      docker exec -i $NAME sh -c 'cat > "/work/$1"' - "$(basename "$f")" < "$f"
      f=$(basename "$f")
    fi
    case "$f" in -abi|--abi|-bin|--bin|-source|--source) file=1 ;; *) file= ;; esac
    args+=("$flag$f")
  done
  # The last -wallet wins, so "-wallet 2" of the user's replaces ours.
  exec docker exec $tty $NAME qwid "$cmd" -wallet 1 -password-file /data/pass ${args[@]+"${args[@]}"}
  ;;
logs) need; exec docker logs -f --tail 100 $NAME ;;
stop) running || { echo "not running"; exit 0; }; docker stop $NAME > /dev/null; echo "stopped; the chain is kept" ;;
reset)
  docker rm -f $NAME > /dev/null 2>&1 || true
  docker volume rm $NAME > /dev/null 2>&1 || true
  docker volume inspect $NAME > /dev/null 2>&1 && die "the chain is still there: docker volume rm $NAME says why"
  echo "deleted; the next start makes a new chain"
  ;;
*) sed -n '2,14p' "$0" | sed 's/^# \{0,1\}//'; exit 2 ;;
esac
