#!/usr/bin/env bash
# Cases for check-libs.sh (review rev-attested-a L-2), on a fake lib/ in a temporary directory:
#   bash check-libs_test.sh [path to the check-libs.sh under test]
set -uo pipefail
script=$(cd "$(dirname "${1:-$0}")" && pwd)/$(basename "${1:-check-libs.sh}")
fails=0
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
cp "$script" "$dir/check-libs.sh"
mkdir -p "$dir/lib/a/src" "$dir/lib/b/src"
echo one > "$dir/lib/a/src/x.sol"
echo two > "$dir/lib/b/src/y.sol"
hash_of() { # the hash check-libs.sh computes for lib/$1, read from its MISMATCH line
    printf '00 %s src\n' "$1" > "$dir/libs.sha256"
    rm -rf "$dir/lib.off" && mkdir "$dir/lib.off"
    for other in "$dir"/lib/*; do [ "$(basename "$other")" = "$1" ] || mv "$other" "$dir/lib.off/"; done
    bash "$dir/check-libs.sh" | sed -n 's/.*computed //p'
    mv "$dir"/lib.off/* "$dir/lib/" 2>/dev/null; rmdir "$dir/lib.off"
}
ha=$(hash_of a)
hb=$(hash_of b)
expect() { # expect <name> <exit status>: runs check-libs.sh on the current $dir
    bash "$dir/check-libs.sh" >"$dir/out" 2>&1
    local rc=$?
    if [ "$rc" -ne "$2" ]; then
        echo "FAIL $1: exit $rc, want $2"; sed 's/^/    /' "$dir/out"; fails=$((fails + 1))
    else
        echo "ok   $1"
    fi
}
printf '# comment\n%s a src\n%s b src\n' "$ha" "$hb" > "$dir/libs.sha256"
expect "both libraries match" 0
echo changed > "$dir/lib/b/src/y.sol"
printf '%s a src\n%s b src' "$ha" "$hb" > "$dir/libs.sha256"
expect "the last line without a newline is checked" 1
echo two > "$dir/lib/b/src/y.sol"
expect "the last line without a newline passes when it matches" 0
printf '# only a comment\n\n' > "$dir/libs.sha256"
mv "$dir/lib" "$dir/lib.keep" && mkdir "$dir/lib"
expect "a list of no library fails" 1
rmdir "$dir/lib" && mv "$dir/lib.keep" "$dir/lib"
printf '%s a src\n%s b src\n' "$ha" "$hb" > "$dir/libs.sha256"
mkdir -p "$dir/lib/unlisted" && echo x > "$dir/lib/unlisted/z.sol"
expect "an unlisted library fails" 1
rm -rf "$dir/lib/unlisted" && mkdir "$dir/lib/.hidden"
expect "an unlisted hidden directory fails" 1
rmdir "$dir/lib/.hidden"
echo extra > "$dir/lib/a/src/new.sol"
expect "a file added inside a subtree fails" 1
rm "$dir/lib/a/src/new.sol"
expect "back to the reviewed bytes" 0
[ "$fails" -eq 0 ] && echo "check-libs_test: all cases pass" || { echo "check-libs_test: $fails case(s) failed"; exit 1; }
