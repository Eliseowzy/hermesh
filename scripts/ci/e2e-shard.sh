#!/bin/sh
# Runs shard $1 of $2 of the Go end-to-end tests (ci.yml's go-e2e): every
# $2-th test of ./e2e in the order go test lists them, so the shards share
# the long ones out.
set -eu
shard=$1 shards=$2
tests=$(go test -list '^Test' ./e2e | grep '^Test' | awk -v i="$shard" -v n="$shards" '(NR - 1) % n == i - 1' | paste -sd '|' -)
[ -n "$tests" ] || { echo "shard $shard of $shards has no tests" >&2; exit 1; }
exec go test ./e2e -run "^($tests)\$" -count=1 -timeout 45m
