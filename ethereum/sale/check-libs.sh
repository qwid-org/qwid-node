#!/usr/bin/env bash
# R2-LEDGER-03: the libraries the sale compiles against must be the reviewed bytes (libs.sha256).
# A library's hash is the sha256 of `sha256sum` lines over every file of its listed subtrees, sorted by path.
set -euo pipefail
cd "$(dirname "$0")"
sha="sha256sum"
command -v sha256sum >/dev/null || sha="shasum -a 256" # macOS; same output format
tree_hash() {
    local lib=$1; shift
    # shellcheck disable=SC2086 # $sha is a command with arguments
    (cd "lib/$lib" && find "$@" -type f -print0 | LC_ALL=C sort -z | xargs -0 $sha | $sha | cut -d' ' -f1)
}
status=0
while read -r want lib subtrees; do
    case "$want" in ''|'#'*) continue ;; esac
    # shellcheck disable=SC2086 # subtrees is a space-separated list
    got=$(tree_hash "$lib" $subtrees) || got=missing
    if [ "$got" = "$want" ]; then
        echo "ok       $lib"
    else
        echo "MISMATCH $lib: expected $want, computed $got"
        status=1
    fi
done < libs.sha256
exit $status
