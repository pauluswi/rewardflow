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
server_log="$build_dir/server.log"
server_pid=""

cleanup() {
  if [ -n "$server_pid" ]; then
    kill -TERM "$server_pid" 2>/dev/null || true
    wait "$server_pid" 2>/dev/null || true
  fi
  rm -f "$binary" "$server_log"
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
if [ "$check_only" = true ]; then
  REWARDFLOW_HTTP_ADDR="$address" \
  REWARDFLOW_DEMO_PUBLISHER_ID="$publisher_id" \
  REWARDFLOW_DEMO_PUBLISHER_TOKEN="$publisher_token" \
    "$binary" >"$server_log" 2>&1 &
else
  REWARDFLOW_HTTP_ADDR="$address" \
  REWARDFLOW_DEMO_PUBLISHER_ID="$publisher_id" \
  REWARDFLOW_DEMO_PUBLISHER_TOKEN="$publisher_token" \
    "$binary" &
fi
server_pid=$!

ready=""
attempt=0
while [ "$attempt" -lt 50 ]; do
  if ! kill -0 "$server_pid" 2>/dev/null; then
    wait "$server_pid" || true
    printf 'RewardFlow server exited before becoming ready.\n' >&2
    if [ "$check_only" = true ]; then
      cat "$server_log" >&2
    fi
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

dashboard="$(curl -fsS --max-time 5 "$base_url/")"
case "$dashboard" in
  *'<title>RewardFlow Local Dashboard</title>'*) ;;
  *)
    printf 'Dashboard returned an unexpected response.\n' >&2
    exit 1
    ;;
esac
dashboard_css="$(curl -fsS --max-time 5 "$base_url/assets/dashboard.css")"
dashboard_js="$(curl -fsS --max-time 5 "$base_url/assets/dashboard.js")"
if ! printf '%s\n' "$dashboard_css" | grep -q -- '--accent: #8be28a' ||
  ! printf '%s\n' "$dashboard_js" | grep -q 'waitForRewardFlow'; then
  printf 'Dashboard assets were not served correctly.\n' >&2
  exit 1
fi
health="$(curl -fsS "$base_url/healthz")"
version="$(curl -fsS "$base_url/version")"
metrics="$(curl -fsS "$base_url/metrics")"
case "$version" in
  *'"service":"rewardflow"'*) ;;
  *)
    printf 'Version endpoint returned an unexpected response: %s\n' "$version" >&2
    exit 1
    ;;
esac
if ! printf '%s\n' "$metrics" | grep -q '^rewardflow_http_requests_total'; then
  printf 'Metrics endpoint did not expose HTTP request measurements.\n' >&2
  exit 1
fi
occurred_at="$(date -u '+%Y-%m-%dT%H:%M:%SZ')"
today="${occurred_at%%T*}"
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
mtls_engagement_response="$(
  curl -fsS --max-time 5 "$base_url/api/v1/engagements" \
    -H "Authorization: Bearer $publisher_token" \
    -H 'Content-Type: application/json' \
    --data-binary "{\"publisher_id\":\"$publisher_id\",\"user_id\":\"USER-DEMO-MTLS-001\",\"campaign_id\":\"CAM-DEMO-MTLS-001\",\"event_type\":\"GAME_SESSION_COMPLETED\",\"duration_seconds\":600,\"event_id\":\"demo-check-mtls-event\",\"occurred_at\":\"$occurred_at\"}"
)"
case "$mtls_engagement_response" in
  *'"status":"accepted"'*) ;;
  *)
    printf 'mTLS demo engagement returned an unexpected response: %s\n' "$mtls_engagement_response" >&2
    exit 1
    ;;
esac

report_base="$base_url/api/v1/publishers/$publisher_id"
statistics_response=""
attempt=0
while [ "$attempt" -lt 50 ]; do
  statistics_response="$(
    curl -fsS --max-time 1 "$report_base/statistics?start_date=$today&end_date=$today" \
      -H "Authorization: Bearer $publisher_token" 2>/dev/null || true
  )"
  case "$statistics_response" in
    *'"engagement_count":2'*'"reward_count":2'*'"callback_delivery_count":2'*'"succeeded":2'*)
      break
      ;;
  esac
  attempt=$((attempt + 1))
  sleep 0.2
done
case "$statistics_response" in
  *'"engagement_count":2'*'"reward_count":2'*'"callback_delivery_count":2'*'"succeeded":2'*) ;;
  *)
    printf 'Timed out waiting for both demo reward flows to complete. Last statistics: %s\n' "$statistics_response" >&2
    exit 1
    ;;
esac
rewards_response="$(
  curl -fsS --max-time 5 "$report_base/rewards?start_date=$today&end_date=$today&limit=10&offset=0" \
    -H "Authorization: Bearer $publisher_token"
)"
deliveries_response="$(
  curl -fsS --max-time 5 "$report_base/deliveries?start_date=$today&end_date=$today&limit=10&offset=0" \
    -H "Authorization: Bearer $publisher_token"
)"
daily_response="$(
  curl -fsS --max-time 5 "$report_base/reports/daily?start_date=$today&end_date=$today&limit=10&offset=0" \
    -H "Authorization: Bearer $publisher_token"
)"
for report_response in "$statistics_response" "$rewards_response" "$deliveries_response" "$daily_response"; do
  case "$report_response" in
    *'"publisher_id"'*) ;;
    *)
      printf 'A publisher reporting endpoint returned an unexpected response: %s\n' "$report_response" >&2
      exit 1
      ;;
  esac
done
case "$rewards_response" in
  *'"total":2'*) ;;
  *)
    printf 'Expected two demo reward records, got: %s\n' "$rewards_response" >&2
    exit 1
    ;;
esac
case "$deliveries_response" in
  *'"total":2'*'"status":"succeeded"'*) ;;
  *)
    printf 'Expected two successful callback deliveries, got: %s\n' "$deliveries_response" >&2
    exit 1
    ;;
esac

printf '\nRewardFlow is running.\n'
printf 'Readiness: %s\n' "$ready"
printf 'Liveness:  %s\n' "$health"
printf 'Version:   %s\n' "$version"
printf 'Metrics:   HTTP and pipeline metrics available\n'
printf 'Engagement API: %s\n' "$engagement_response"
printf 'mTLS engagement: %s\n' "$mtls_engagement_response"
printf 'Publisher reporting: statistics, rewards, deliveries, and daily reports available\n'
printf 'Both 10-minute samples qualify for 100 points; OAuth2 and mTLS payouts run asynchronously.\n'
printf 'Dashboard: %s/\n' "$base_url"
if [ "$check_only" = true ]; then
  kill -TERM "$server_pid"
  if wait "$server_pid"; then
    server_status=0
  else
    server_status=$?
  fi
  server_pid=""
  if [ "$server_status" -ne 0 ]; then
    cat "$server_log" >&2
    printf 'RewardFlow server exited with status %s.\n' "$server_status" >&2
    exit 1
  fi
  if ! grep -q '"delivery_status":"succeeded"' "$server_log" ||
    ! grep -q '"partner":"oauth2"' "$server_log" ||
    ! grep -q '"partner":"mtls"' "$server_log"; then
    cat "$server_log" >&2
    printf 'Demo partner payouts or signed callback did not complete successfully.\n' >&2
    exit 1
  fi
  cat "$server_log"
  printf 'Signed callback accepted by the local publisher simulator.\n'
  printf 'Demo check passed.\n'
  exit 0
fi
printf 'Press Ctrl-C to stop the server.\n'

wait "$server_pid"
