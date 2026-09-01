#!/usr/bin/env bash

set -Eeuo pipefail

readonly ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
readonly ARTIFACT_DIR="${CI_ARTIFACT_DIR:-$ROOT/.ci}"
readonly COVERAGE_PROFILE="$ARTIFACT_DIR/coverage.out"
readonly COVERAGE_REPORT="$ARTIFACT_DIR/coverage.txt"
readonly COVERAGE_MIN="${CI_COVERAGE_MIN:-85.0}"
readonly FAILURE_LINES="${CI_FAILURE_LINES:-200}"
readonly GO="${GO:-go}"
readonly GOLANGCI_LINT="github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.13.2"

unexpected_error() {
	local status=$?
	printf 'CI ERROR: unexpected failure at line %s (exit %s)\n' "$1" "$status" >&2
	exit "$status"
}
trap 'unexpected_error "$LINENO"' ERR

mkdir -p "$ARTIFACT_DIR"
rm -f "$ARTIFACT_DIR"/*.log "$COVERAGE_PROFILE" "$COVERAGE_REPORT"
cd "$ROOT"

step_count=0
start_time=$SECONDS

print_command() {
	printf '    command:'
	printf ' %q' "$@"
	printf '\n'
}

run_step() {
	local name="$1"
	shift
	local log="$ARTIFACT_DIR/$name.log"
	local step_start=$SECONDS
	step_count=$((step_count + 1))

	printf '==> %s\n' "$name"
	if "$@" >"$log" 2>&1; then
		printf '    PASS (%ss)\n' "$((SECONDS - step_start))"
		return 0
	else
		local status=$?
		printf '    FAIL (%ss, exit %s)\n' "$((SECONDS - step_start))" "$status"
		print_command "$@"
		printf '    log: %s\n' "$log"
		printf '%s\n' "---- last $FAILURE_LINES lines ----"
		tail -n "$FAILURE_LINES" "$log"
		exit "$status"
	fi
}

if ! [[ "$COVERAGE_MIN" =~ ^[0-9]+([.][0-9]+)?$ ]]; then
	printf 'FAIL: CI_COVERAGE_MIN must be a non-negative number; got %q\n' "$COVERAGE_MIN" >&2
	exit 2
fi
if ! [[ "$FAILURE_LINES" =~ ^[1-9][0-9]*$ ]]; then
	printf 'FAIL: CI_FAILURE_LINES must be a positive integer; got %q\n' "$FAILURE_LINES" >&2
	exit 2
fi

printf 'CI: %s\n' "$("$GO" version)"
printf 'CI: artifacts=%s coverage-min=%s%%\n' "$ARTIFACT_DIR" "$COVERAGE_MIN"

run_step build "$GO" build ./...
run_step vet "$GO" vet ./...
run_step lint "$GO" run "$GOLANGCI_LINT" run ./...
run_step test "$GO" test ./... -coverpkg=./... -covermode=atomic -coverprofile="$COVERAGE_PROFILE"
run_step coverage-report "$GO" tool cover -func="$COVERAGE_PROFILE"

cp "$ARTIFACT_DIR/coverage-report.log" "$COVERAGE_REPORT"
coverage="$(awk '$1 == "total:" { gsub(/%/, "", $3); print $3 }' "$COVERAGE_REPORT")"
if [[ -z "$coverage" ]]; then
	printf 'FAIL: coverage report has no total\n' >&2
	printf '    report: %s\n' "$COVERAGE_REPORT" >&2
	exit 1
fi

printf '==> coverage-gate\n'
if ! awk -v actual="$coverage" -v minimum="$COVERAGE_MIN" 'BEGIN { exit !(actual + 0 >= minimum + 0) }'; then
	printf '    FAIL: %s%% is below %s%%\n' "$coverage" "$COVERAGE_MIN"
	printf '    profile: %s\n' "$COVERAGE_PROFILE"
	printf '    report: %s\n' "$COVERAGE_REPORT"
	exit 1
fi
step_count=$((step_count + 1))
printf '    PASS: %s%% >= %s%%\n' "$coverage" "$COVERAGE_MIN"
printf 'CI PASS: %s steps in %ss; coverage=%s%%\n' "$step_count" "$((SECONDS - start_time))" "$coverage"
