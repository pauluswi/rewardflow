#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
cd "$repo_root"

check_only=false
case "${1:-}" in
  "") ;;
  --check) check_only=true ;;
  *)
    printf 'Usage: %s [--check]\n' "$0" >&2
    exit 2
    ;;
esac

if ! command -v go >/dev/null 2>&1; then
  printf 'Go is required. Install Go and ensure it is on PATH.\n' >&2
  exit 1
fi
if ! command -v curl >/dev/null 2>&1; then
  printf 'curl is required to verify the demo endpoints.\n' >&2
  exit 1
fi

address="${REWARDFLOW_HTTP_ADDR:-127.0.0.1:8080}"
case "$address" in
  :*) base_url="http://127.0.0.1${address}" ;;
  *) base_url="http://${address}" ;;
esac

build_dir="$(mktemp -d "${TMPDIR:-/tmp}/rewardflow-demo.XXXXXX")"
binary="$build_dir/rewardflow"
server_pid=""

cleanup() {
  if [ -n "$server_pid" ]; then
    kill -TERM "$server_pid" 2>/dev/null || true
    wait "$server_pid" 2>/dev/null || true
  fi
  rm -f "$binary"
  rmdir "$build_dir" 2>/dev/null || true
}

trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

printf 'Building RewardFlow demo...\n'
go build -o "$binary" ./cmd/rewardflow

printf 'Starting server at %s\n' "$base_url"
REWARDFLOW_HTTP_ADDR="$address" "$binary" &
server_pid=$!

ready=""
attempt=0
while [ "$attempt" -lt 50 ]; do
  if ! kill -0 "$server_pid" 2>/dev/null; then
    wait "$server_pid" || true
    printf 'RewardFlow server exited before becoming ready.\n' >&2
    exit 1
  fi
  ready="$(curl -fsS --max-time 1 "$base_url/readyz" 2>/dev/null || true)"
  if [ "$ready" = "ready" ]; then
    break
  fi
  attempt=$((attempt + 1))
  sleep 0.2
done

if [ "$ready" != "ready" ]; then
  printf 'Timed out waiting for %s/readyz\n' "$base_url" >&2
  exit 1
fi

health="$(curl -fsS "$base_url/healthz")"
printf '\nRewardFlow is running.\n'
printf 'Readiness: %s\n' "$ready"
printf 'Liveness:  %s\n' "$health"
printf 'This initial demo verifies service startup only; reward processing is not implemented yet.\n'
if [ "$check_only" = true ]; then
  printf 'Demo check passed.\n'
  exit 0
fi
printf 'Press Ctrl-C to stop the server.\n'

wait "$server_pid"
