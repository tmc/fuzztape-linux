#!/bin/sh
# Run the documented example in a new module. Only the checkout case
# substitutes local source for fuzztape-linux itself.
set -eu
cd "$(dirname "$0")/.."
root=$PWD
export GOWORK=off
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

doc=docs/quickstart.md
awk '/^```go$/ {copy=1; next} /^```$/ {copy=0} copy' "$doc" > "$tmp/pair_test.go"
test -s "$tmp/pair_test.go"
pkg=$(awk '$1=="go" && $2=="get" {print $3; exit}' "$doc")
test "${pkg%@*}" = github.com/tmc/fuzztape-linux/linuxtest

if [ "$#" = 0 ]; then set -- release tidy checkout upgrade upgrade03; fi
for source do
    mkdir "$tmp/$source"
    cd "$tmp/$source"
    go mod init example.org/pair
    case "$source" in
        release) go get "$pkg" ;;
        tidy)
            cp ../pair_test.go .
            go mod tidy
            test "$(go list -m -f '{{.Version}}' github.com/tmc/fuzztape-linux)" = "${pkg#*@}" ;;
        checkout)
            go mod edit -replace="github.com/tmc/fuzztape-linux=$root"
            go get "${pkg%@*}@v0.0.0" ;;
        upgrade)
            # Reproduce the v0.2.0 quickstart before following the upgrade.
            old=github.com/tmc/go-linux@v0.1.2-0.20261214021235-33515f4594f6
            go mod edit -replace="github.com/goccy/go-linux=$old"
            go get "${pkg%@*}@v0.2.0"
            sed 's|github.com/tmc/go-linux/fuzztapelinux|github.com/goccy/go-linux|g' ../pair_test.go > pair_test.go
            go test -mod=readonly -count=1 -run '^TestPair$'
            cp ../pair_test.go .
            go mod edit -dropreplace=github.com/goccy/go-linux
            go get "$pkg"
            go mod tidy ;;
        upgrade03)
            go get "${pkg%@*}@v0.3.1"
            sed 's|github.com/tmc/go-linux/fuzztapelinux|github.com/tmc/go-linux|g' ../pair_test.go > pair_test.go
            go get "$pkg"
            go mod tidy
            go test -mod=readonly -count=1 -run '^TestPair$' ;;
        *) echo "expected release, tidy, checkout, upgrade or upgrade03" >&2; exit 2 ;;
    esac
    cp ../pair_test.go .
    go mod tidy
    go list -m -f '{{.Path}}{{if .Replace}} replaced{{end}}' all > modules
    grep -Fxq 'github.com/tmc/go-linux' modules
    grep -Fxq 'github.com/tmc/go-linux/fuzztapelinux' modules
    if [ "$source" != checkout ] && grep -q ' replaced$' modules; then
        echo "consumer has a replacement" >&2
        exit 1
    fi
    if grep -q '^github[.]com/goccy/go-linux' modules; then
        echo "unexpected upstream go-linux dependency" >&2
        exit 1
    fi
    go test -mod=readonly -count=1 -v -run '^TestPair$' > test.log || { cat test.log; exit 1; }
    cat test.log
    grep -q '^--- PASS: TestPair ' test.log
done
