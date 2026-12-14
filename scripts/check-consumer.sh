#!/bin/sh
# Run the quickstart as an independent module, first against the release
# and then against this checkout. Neither inherits the project's replaces.
set -eu
cd "$(dirname "$0")/.."
root=$PWD
export GOWORK=off
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

doc=docs/quickstart.md
awk '/^```go$/ {copy=1; next} /^```$/ {copy=0} copy' "$doc" > "$tmp/pair_test.go"
expected=$(go list -m -f '{{.Replace.Path}}@{{.Replace.Version}}' github.com/goccy/go-linux)
test -s "$tmp/pair_test.go"
if [ "$#" = 0 ]; then set -- release checkout; fi
for source do
    case "$source" in
        release) n=1 ;;
        checkout) n=2 ;;
        *) echo "expected release or checkout" >&2; exit 2 ;;
    esac
    fork=$(sed -n 's/^fork=//p' "$root/$doc" | sed -n "${n}p")
    pkg=$(sed -n 's/^go get //p' "$root/$doc" | sed -n "${n}p")
    test -n "$fork"
    test "${pkg%@*}" = github.com/tmc/fuzztape-linux/linuxtest
    mkdir "$tmp/$source"
    cd "$tmp/$source"
    cp ../pair_test.go .
    go mod init example.org/pair
    if [ "$source" = checkout ]; then
        if [ "$fork" != "$expected" ]; then
            echo "checkout instructions use $fork, go.mod requires $expected" >&2
            exit 1
        fi
        go mod edit -replace="github.com/tmc/fuzztape-linux=$root"
    fi
    go mod edit -replace="github.com/goccy/go-linux=$fork"
    go get "$pkg"
    go test -mod=readonly -count=1 -v -run '^TestPair$' > test.log || { cat test.log; exit 1; }
    cat test.log
    grep -q '^--- PASS: TestPair ' test.log
done
