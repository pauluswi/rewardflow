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
publisher_id="${REWARDFLOW_DEMO_PUBLISHER_ID:-PUB-DEMO-001}"
publisher_token="${REWARDFLOW_DEMO_PUBLISHER_TOKEN:-local-demo-token}"
REWARDFLOW_HTTP_ADDR="$address" \
REWARDFLOW_DEMO_PUBLISHER_ID="$publisher_id" \
REWARDFLOW_DEMO_PUBLISHER_TOKEN="$publisher_token" \
  "$binary" &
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
occurred_at="$(date -u '+%Y-%m-%dT%H:%M:%SZ')"
engagement_response="$(
  curl -fsS --max-time 5 "$base_url/api/v1/engagements" \
    -H "Authorization: Bearer $publisher_token" \
    -H 'Content-Type: application/json' \
    --data-binary "{\"publisher_id\":\"$publisher_id\",\"user_id\":\"USER-DEMO-001\",\"campaign_id\":\"CAM-DEMO-001\",\"event_type\":\"GAME_SESSION_COMPLETED\",\"duration_seconds\":600,\"event_id\":\"demo-check-event\",\"occurred_at\":\"$occurred_at\"}"
)"
case "$engagement_response" in
  *'"status":"accepted"'*) ;;
  *)
    printf 'Engagement API returned an unexpected response: %s\n' "$engagement_response" >&2
    exit 1
    ;;
esac

printf '\nRewardFlow is running.\n'
printf 'Readiness: %s\n' "$ready"
printf 'Liveness:  %s\n' "$health"
printf 'Engagement API: %s\n' "$engagement_response"
printf 'The 10-minute sample qualifies for 100 points; reward and payout processing runs asynchronously.\n'
if [ "$check_only" = true ]; then
  printf 'Demo check passed.\n'
  exit 0
fi
printf 'Press Ctrl-C to stop the server.\n'

wait "$server_pid"
