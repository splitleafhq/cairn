#!/bin/sh
# check.sh runs every check a change must pass. It prints what fails and exits non-zero. The tests take most of the
# time, so they start only when everything before them passes.
# staticcheck and go fix -diff need network access the first time, and go fix -diff needs Go 1.26 or later.
set -eu
cd "$(dirname "$0")/.."

fail=0
# Both commands can exit non-zero (go fix -diff does whenever it has a change), so a failure prints, not stops.
if ! out=$(gofmt -s -l . 2>&1) || [ -n "$out" ]; then
	echo "gofmt -s: these files need formatting:"
	echo "$out"
	fail=1
fi
if ! out=$(go fix -diff ./... 2>&1) || [ -n "$out" ]; then
	echo "go fix: run 'go fix ./...':"
	echo "$out"
	fail=1
fi
go vet ./... || fail=1
go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 -checks all ./... || fail=1
if [ $fail -ne 0 ]; then
	echo "tests not run: fix the above first"
	exit 1
fi
go test -timeout 8m ./... # less than the CI job's 10 minutes, so a test that hangs is named
