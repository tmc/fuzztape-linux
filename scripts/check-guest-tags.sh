#!/bin/sh
# Root tags are shared by every branch. The two original tags predate
# the fork's module path. New upstream tags can break go get -u.
set -eu
tags=$(git ls-remote --refs --tags https://github.com/tmc/go-linux.git 'refs/tags/v[0-9]*')
test -n "$tags"
echo "$tags" | awk '
    $2 ~ /^refs\/tags\/v0[.]1[.][01]$/ { next }
    $2 ~ /^refs\/tags\/v[0-9]+[.][0-9]+[.][0-9]+-fuzztape[.][0-9]+$/ { next }
    { print "unexpected go-linux root tag", $2; failed=1 }
    END { exit failed }
'
