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
grep -q 'linuxtest.Config{}' "$tmp/pair_test.go"
pkg=$(awk '$1=="go" && $2=="get" {print $3; exit}' "$doc")
test "${pkg%@*}" = github.com/tmc/fuzztape-linux/linuxtest
guest=github.com/tmc/go-linux/fuzztapelinux

# Older examples import the guest directly. Keep testing this path even
# though the quickstart now needs only linuxtest.
guest_example() {
    awk -v path="$1" '
        { gsub(/linuxtest[.]Config/, "linux.Config"); print }
        /^import [(]$/ { print "\tlinux \"" path "\"" }
    ' ../pair_test.go > pair_test.go
}

if [ "$#" = 0 ]; then set -- release tidy checkout upgrade upgrade03 update; fi
for source do
    echo "Testing $source"
    mkdir "$tmp/$source"
    cd "$tmp/$source"
    go mod init example.org/pair
    cp ../pair_test.go .
    case "$source" in
        release) go get "$pkg" ;;
        tidy)
            # Let Go discover both modules, independently of the pinned release.
            guest_example "$guest" ;;
        checkout)
            go mod edit -replace="github.com/tmc/fuzztape-linux=$root"
            go get "${pkg%@*}@v0.0.0" ;;
        upgrade)
            # Reproduce the v0.2.0 quickstart before following the upgrade.
            old=github.com/tmc/go-linux@v0.1.2-0.20261214021235-33515f4594f6
            go mod edit -replace="github.com/goccy/go-linux=$old"
            guest_example github.com/goccy/go-linux
            go get "${pkg%@*}@v0.2.0"
            go test -mod=readonly -count=1 -run '^TestPair$'
            cp ../pair_test.go .
            go mod edit -dropreplace=github.com/goccy/go-linux
            go get "$pkg" ;;
        upgrade03)
            guest_example github.com/tmc/go-linux
            go get "${pkg%@*}@v0.3.1"
            go get "$pkg" ;;
        update)
            go get "$pkg"
            go mod tidy
            # The imports are in a test file, so include test dependencies.
            go get -u -t ./... ;;
        *) echo "unknown consumer check: $source" >&2; exit 2 ;;
    esac
    go mod tidy
    case "$source" in
        release|upgrade|upgrade03)
            test "$(go list -m -f '{{.Version}}' github.com/tmc/fuzztape-linux)" = "${pkg#*@}" ;;
    esac
    go list -m -f '{{.Path}}{{if .Replace}} replaced{{end}}' all > modules
    grep -Fxq 'github.com/tmc/go-linux' modules
    grep -Fxq "$guest" modules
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
