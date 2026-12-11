#!/usr/bin/env bash
# R2-LEDGER-03: the libraries the sale compiles against must be the reviewed bytes (libs.sha256).
# A library's hash is the sha256 of `sha256sum` lines over every file of its listed subtrees, sorted by path.
# Fails on a mismatch, on a libs.sha256 that lists no library and on a directory under lib/ it does not list.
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
checked=0
listed=" "
# `|| [ -n "$want" ]`: the last line counts without a trailing newline.
while read -r want lib subtrees || [ -n "$want" ]; do
    case "$want" in ''|'#'*) continue ;; esac
    checked=$((checked + 1))
    listed="$listed$lib "
    # shellcheck disable=SC2086 # subtrees is a space-separated list
    got=$(tree_hash "$lib" $subtrees) || got=missing
    if [ "$got" = "$want" ]; then
        echo "ok       $lib"
    else
        echo "MISMATCH $lib: expected $want, computed $got"
        status=1
    fi
done < libs.sha256
if [ "$checked" -eq 0 ]; then
    echo "NONE     libs.sha256 lists no library"
    status=1
fi
shopt -s nullglob dotglob
for dir in lib/*; do
    [ -d "$dir" ] || continue
    case "$listed" in
        *" ${dir#lib/} "*) ;;
        *) echo "UNLISTED $dir: not in libs.sha256"; status=1 ;;
    esac
done
exit $status
