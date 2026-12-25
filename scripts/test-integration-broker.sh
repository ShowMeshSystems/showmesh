#!/usr/bin/env bash
# Backs `make test-integration-broker`: the retained-message and reconnect tests need a real
# broker. Each test starts its own Mosquitto via docker and skips without it, so this script
# checks docker first and fails loudly rather than report success for skipped tests.
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

if ! command -v docker >/dev/null 2>&1; then
  echo "test-integration-broker: docker not found on PATH" >&2
  exit 1
fi
if ! docker info >/dev/null 2>&1; then
  echo "test-integration-broker: docker daemon not reachable" >&2
  exit 1
fi

echo "test-integration-broker: running against throwaway Mosquitto containers this suite manages itself"
TEST_LOG="$(mktemp)"
set +e
go test -tags=integration -race -count=1 -timeout=10m -v ./internal/coordinator/broker/... | tee "$TEST_LOG"
TEST_STATUS="${PIPESTATUS[0]}"
set -e

# Same silent-skip guard test-integration-fpp.sh uses (LESSONS.md: "a test
# that guards on a dependency must fail, not skip, when a harness whose
# whole job is to supply that dependency is what invoked it" — this
# script's own job is to prove docker is present before go test ever runs,
# so a zero-match run means something upstream of the tests themselves (a
# build tag typo, an empty package match) ate the suite silently, and that
# must fail loudly rather than exit 0).
RAN_COUNT="$(grep -c '^=== RUN' "$TEST_LOG" || true)"
rm -f "$TEST_LOG"
if [ "$RAN_COUNT" -eq 0 ]; then
  echo "test-integration-broker: matched ZERO tests — this is the silent-skip shape LESSONS.md already recorded once; treating a no-op match as a hard failure rather than a quiet, misleadingly-green exit 0" >&2
  exit 1
fi

if [ "$TEST_STATUS" -ne 0 ]; then
  exit "$TEST_STATUS"
fi
echo "test-integration-broker: ran $RAN_COUNT top-level/subtest cases"
