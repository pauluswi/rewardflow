# RewardFlow

[![Go CI](https://github.com/pauluswi/rewardflow/actions/workflows/go.yml/badge.svg?branch=main)](https://github.com/pauluswi/rewardflow/actions/workflows/go.yml)
[![Go version](https://img.shields.io/badge/Go-1.22%2B-00ADD8?logo=go&logoColor=white)](https://go.dev/doc/install)
![Tracing](https://img.shields.io/badge/tracing-OpenTelemetry-7B3FE4?logo=opentelemetry&logoColor=white)
![OpenAPI](https://img.shields.io/badge/OpenAPI-3.1-6BA539?logo=openapiinitiative&logoColor=white)
![No Docker required](https://img.shields.io/badge/demo-no%20Docker%20required-brightgreen)
![Storage](https://img.shields.io/badge/storage-in--memory-blue)

RewardFlow is a runnable Go showcase for reliable reward processing from publisher engagement events. It demonstrates authenticated ingestion, configurable reward tiers, an auditable ledger, asynchronous processing, signed callbacks, publisher reports, OpenTelemetry traces, and OAuth2/mTLS payout adapters against local mocks. Business state stays in memory; no database, broker, Docker, or external partner credentials are needed. OpenTelemetry is the only direct third-party dependency family.

The application atomically records engagement events and outbox entries, evaluates versioned reward tiers, and records decisions, ledger entries, and payout events. Bounded workers route one demo campaign through OAuth2 client credentials and another through mutual TLS; both local partner mocks deduplicate payouts by reward ID. Concurrent callback delivery adds HMAC signatures, retries, attempt history, and dead-letter replay. Two local publisher simulators validate signatures and suppress duplicate effects.

> **Scope:** This is an educational, single-process showcase—not a production persistence or deployment profile. All business state is in memory and disappears when the process exits.

## What the Demo Covers

- Bearer-authenticated engagement ingestion with validation and idempotency.
- Versioned reward rules, eligibility decisions, campaign limits, and an immutable ledger.
- An in-memory transactional outbox, bounded event transport, retrying workers, and dead-letter handling.
- HMAC-SHA256 callback delivery with retry/backoff, idempotency, and two local receiver simulators.
- Publisher-scoped statistics, reward, delivery, and daily-report APIs with date filters and bounded pagination.
- OpenTelemetry spans propagated from HTTP ingestion through asynchronous workers to partner payouts and callbacks; traces are written to stdout.
- Local OAuth2 and mTLS partner mocks with token caching/refresh, certificate validation/rotation, normalized payout results, and idempotency.
- Health, readiness, build information, Prometheus-format metrics, and structured logs with correlation IDs.

## Architecture

The current implementation is intentionally small and runs as one Go process. It includes an embedded local dashboard and requires no database, message broker, or infrastructure containers.

<!-- mermaid-checked: no \n, no em-dash/en-dash, no {} in labels, subgraphs are id["label"], arrows are -->|"label"|, all subgraphs closed by end, ids unique -->
```mermaid
flowchart TD
    Client["Publisher API client"]
    Browser["Local browser"]
    subgraph App["RewardFlow Go application"]
        Server["HTTP server and lifecycle"]
        Dashboard["Embedded dashboard"]
        API["Engagement, reporting, and operational handlers"]
        Auth["Mock publisher authentication"]
        Outbox["Outbox publisher"]
        Bus["Bounded in-process event bus"]
        Workers["Retrying worker pool"]
        Processor["Reward engine and payout consumer"]
        PartnerAdapters["OAuth2 and mTLS adapters"]
        Tracing["OpenTelemetry tracing"]
        CallbackDispatcher["Signed callback dispatcher"]
        Metrics["Prometheus metrics and request logs"]
        Domain["Domain records and validation"]
        Store["In-memory store"]
        Config["Environment configuration"]
    end
    subgraph MockLayer["Local mock publishers"]
        MockPublisherOne["HMAC receiver one"]
        MockPublisherTwo["HMAC receiver two"]
    end
    subgraph PartnerMocks["Local mock partners"]
        OAuthMock["OAuth2 token and payout service"]
        MTLSMock["mTLS payout service"]
    end

    Client -->|"HTTP requests"| Server
    Browser -->|"loads dashboard"| Server
    Server -->|"serves embedded HTML and assets"| Dashboard
    Dashboard -->|"submits events and queries reports"| API
    Server -->|"routes requests"| API
    API -->|"authenticates publisher"| Auth
    API -->|"stores event and outbox atomically"| Store
    API -->|"checks readiness"| Store
    Store -->|"pending events"| Outbox
    Outbox -->|"publishes"| Bus
    Bus -->|"delivers"| Workers
    Workers -->|"processes"| Processor
    Processor -->|"routes payout"| PartnerAdapters
    PartnerAdapters -->|"client credentials and payout"| OAuthMock
    PartnerAdapters -->|"mutual TLS payout"| MTLSMock
    Server -->|"propagates W3C trace context"| Tracing
    Workers -->|"continues trace"| Tracing
    Processor -->|"queues reward callback"| Store
    Store -->|"due delivery records"| CallbackDispatcher
    CallbackDispatcher -->|"signed HTTP POST"| MockPublisherOne
    CallbackDispatcher -->|"configured publisher callback"| MockPublisherTwo
    MockPublisherOne -->|"acknowledges idempotently"| CallbackDispatcher
    MockPublisherTwo -->|"acknowledges idempotently"| CallbackDispatcher
    Server -->|"records request telemetry"| Metrics
    Store -->|"holds domain records"| Domain
    Config -->|"configures address and shutdown"| Server
```

Reward rules are seeded as data, not embedded in reward calculation logic. The OAuth2 and mTLS demo campaigns have 5-minute, 10-minute, and 30-minute session tiers that award 50, 100, and 350 points, with limits of 3 rewards per user and 100 rewards total. Both local mock publishers verify HMAC-SHA256 signatures and timestamps and suppress duplicate effects using the stable reward idempotency key.

Event delivery is not exactly-once. Consumers must use event IDs and idempotent state changes so a duplicate delivery cannot repeat business effects.

## Run the Demo

Requirements: Go 1.22 or later and `curl`.

```sh
./demo.sh
```

The script builds the app, starts the API at `127.0.0.1:8080`, and checks readiness, liveness, and two authenticated engagement submissions. The samples each last 10 minutes and qualify for 100 points; one uses OAuth2 and the other mTLS before signed callbacks are sent to the local publisher simulator. Press Ctrl-C to stop it. To run the checks and exit automatically, including verifying both partner payouts and callback delivery:

```sh
./demo.sh --check
```

Callback failure behavior can be demonstrated with an opt-in scenario:

```sh
./demo.sh retry
./demo.sh dead-letter
```

- `retry` returns HTTP `429` once, waits for `Retry-After: 0`, then accepts the callback.
- `dead-letter` returns HTTP `400`, so the delivery is permanently dead-lettered.
- `success` is the default and preserves the normal end-to-end callback flow.

When `--check` finishes, it prints a concise OpenTelemetry span summary from the local stdout exporter.

With the demo running, open [http://127.0.0.1:8080](http://127.0.0.1:8080) for the local dashboard. Enter the demo bearer token, choose OAuth2 or mTLS, and submit an engagement to follow its reward, payout, and callback. The token is used for requests in the current page only and is not saved in browser storage.

![RewardFlow dashboard overview](docs/screenshots/dashboard-overview.png)

See [UI-Journey.md](UI-Journey.md) for the complete dashboard walkthrough and responsive screenshots.

The listen address can be changed with `REWARDFLOW_HTTP_ADDR`, for example:

```sh
REWARDFLOW_HTTP_ADDR=127.0.0.1:9090 ./demo.sh --check
```

Available endpoints:

| Method | Path | Purpose |
| --- | --- | --- |
| `GET` | `/` | Local dashboard for submitting engagements and viewing reports |
| `GET` | `/healthz` | Liveness |
| `GET` | `/readyz` | Readiness |
| `GET` | `/version` | Service and Go build information |
| `GET` | `/metrics` | Prometheus text-format request, queue, event, callback, and partner metrics |
| `POST` | `/api/v1/engagements` | Accept an authenticated engagement |
| `GET` | `/api/v1/publishers/{publisher_id}/statistics` | Publisher reward and callback aggregates |
| `GET` | `/api/v1/publishers/{publisher_id}/rewards` | Paginated reward ledger |
| `GET` | `/api/v1/publishers/{publisher_id}/deliveries` | Paginated callback delivery records |
| `GET` | `/api/v1/publishers/{publisher_id}/reports/daily` | Paginated daily reward and callback totals |

The local demo publisher is `PUB-DEMO-001`, with OAuth2 campaign `CAM-DEMO-001`, mTLS campaign `CAM-DEMO-MTLS-001`, and event type `GAME_SESSION_COMPLETED`. A second independent mock publisher and campaign are also seeded on startup; both local callback receivers use separate HMAC secrets. The default bearer token is `local-demo-token` for local development only. Override it using `REWARDFLOW_DEMO_PUBLISHER_TOKEN`; never use the demo token outside a local demo.

`POST /api/v1/engagements` requires a bearer token and `application/json`. Its body contains:

| Field | Type | Meaning |
| --- | --- | --- |
| `publisher_id` | string | Authenticated publisher ID |
| `user_id` | string | Publisher's stable user reference |
| `campaign_id` | string | Active campaign ID |
| `event_type` | string | Allowed event type (`GAME_SESSION_COMPLETED` in the demo) |
| `duration_seconds` | integer | Non-negative activity duration |
| `event_id` | string | Stable publisher event ID for idempotent submission |
| `occurred_at` | RFC 3339 timestamp | When the engagement occurred |

A valid submission returns HTTP `202` with `publisher_id`, `event_id`, `status`, and `correlation_id`. Repeated identical submissions are accepted idempotently; reusing an event ID with different data returns HTTP `409`.

Reporting endpoints use the same bearer token and restrict results to the configured demo publisher. `start_date` and `end_date` use `YYYY-MM-DD` in UTC; both bounds are inclusive. Paginated endpoints accept `limit` (default 50, maximum 100) and `offset` (default 0). Unknown or repeated parameters and invalid ranges return HTTP `400`. Reporting responses contain stable-sorted items and a total count; delivery records intentionally omit callback URLs and secrets.

The request, response, authentication, and error contracts are documented in the [OpenAPI specification](docs/openapi.yaml).

To exercise the mTLS campaign manually and then request a daily report:

```sh
publisher_id="${REWARDFLOW_DEMO_PUBLISHER_ID:-PUB-DEMO-001}"
token="${REWARDFLOW_DEMO_PUBLISHER_TOKEN:-local-demo-token}"
today="$(date -u '+%Y-%m-%d')"
occurred_at="$(date -u '+%Y-%m-%dT%H:%M:%SZ')"

curl -sS http://127.0.0.1:8080/api/v1/engagements \
  -H "Authorization: Bearer $token" \
  -H 'Content-Type: application/json' \
  --data-binary "{\"publisher_id\":\"$publisher_id\",\"user_id\":\"USER-MTLS-1001\",\"campaign_id\":\"CAM-DEMO-MTLS-001\",\"event_type\":\"GAME_SESSION_COMPLETED\",\"duration_seconds\":600,\"event_id\":\"EVENT-MTLS-$(date -u '+%Y%m%dT%H%M%SZ')\",\"occurred_at\":\"$occurred_at\"}"

curl -sS "http://127.0.0.1:8080/api/v1/publishers/$publisher_id/reports/daily?start_date=$today&end_date=$today" \
  -H "Authorization: Bearer $token"
```

The `CAM-DEMO-001` campaign exercises OAuth2; `CAM-DEMO-MTLS-001` exercises mTLS. `./demo.sh --check` submits both and verifies the reporting endpoints and signed callback flow.

| Environment variable | Default | Purpose |
| --- | --- | --- |
| `REWARDFLOW_HTTP_ADDR` | `127.0.0.1:8080` | HTTP listen address |
| `REWARDFLOW_SHUTDOWN_TIMEOUT` | `10s` | Graceful shutdown deadline |
| `REWARDFLOW_DEMO_PUBLISHER_ID` | `PUB-DEMO-001` | Mock publisher identity |
| `REWARDFLOW_DEMO_PUBLISHER_TOKEN` | `local-demo-token` | Local-only mock bearer token |
| `REWARDFLOW_MAX_EVENT_AGE` | `168h` | Maximum age of an accepted event |
| `REWARDFLOW_MAX_FUTURE_SKEW` | `5m` | Maximum allowed future timestamp skew |
| `REWARDFLOW_MAX_EVENT_DURATION_SECONDS` | `86400` | Maximum activity duration |
| `REWARDFLOW_DEMO_CALLBACK_URL` | Local ephemeral loopback listener | Override the mock publisher callback URL |
| `REWARDFLOW_DEMO_CALLBACK_SECRET` | Generated for each process | HMAC secret; required when overriding the callback URL |
| `REWARDFLOW_CALLBACK_CONNECT_TIMEOUT` | `500ms` | Callback connection timeout |
| `REWARDFLOW_CALLBACK_REQUEST_TIMEOUT` | `2s` | Total callback request timeout |
| `REWARDFLOW_CALLBACK_INITIAL_BACKOFF` | `100ms` | Initial retry delay |
| `REWARDFLOW_CALLBACK_MAX_BACKOFF` | `2s` | Maximum exponential retry delay |
| `REWARDFLOW_CALLBACK_MAX_ATTEMPTS` | `5` | Attempts before dead-lettering |
| `REWARDFLOW_CALLBACK_CONCURRENCY` | `100` | Maximum concurrent callback attempts (1-1000) |
| `REWARDFLOW_CALLBACK_MAX_TIMESTAMP_SKEW` | `5m` | Maximum age or future skew accepted by the mock receiver |
| `REWARDFLOW_DEMO_CALLBACK_SCENARIO` | `success` | Demo callback behavior: `success`, `retry`, or `dead-letter` |

## Publisher Callback Contract

Callbacks use the `reward.callback.v1` JSON payload and include the reward, publisher, user reference, amount, unit, source-event timestamp, and stable idempotency key. Each attempt sends `X-RewardFlow-Timestamp` as Unix seconds and `X-RewardFlow-Signature` as `sha256=<hex>`, calculated as HMAC-SHA256 over `timestamp + "." + raw_request_body`. The `Idempotency-Key` header matches the payload key. Both local receivers validate the signature and timestamp before accepting a callback; each uses its own generated secret. The API returns an `X-Correlation-ID` response header and accepts a valid incoming value to connect request and worker logs. Callback attempts and dead-letter state are in memory and disappear when the process exits.

The `GET /metrics` response is Prometheus text format and includes `rewardflow_http_requests_total`, HTTP request latency histograms, callback and partner attempt/latency metrics, event processing duration and failures, and event/callback queue-depth gauges. The OpenTelemetry stdout exporter emits spans with W3C trace-context propagation across HTTP requests, asynchronous event processing, partner requests, and callback requests. OAuth2 access tokens, client secrets, private keys, and callback secrets are not added to spans or application logs. `GET /version` returns the service name, build version (default `dev`), and Go runtime version.

Connection and total-request timeouts are configurable separately. HTTP 408, 429, 5xx, and network failures are retried with capped exponential backoff and jitter; a valid `Retry-After` value takes precedence. Other 4xx responses are dead-lettered immediately. Exhausted deliveries retain their attempt history and can be replayed through the callback dispatcher.

Example request:

```sh
publisher_id="${REWARDFLOW_DEMO_PUBLISHER_ID:-PUB-DEMO-001}"
token="${REWARDFLOW_DEMO_PUBLISHER_TOKEN:-local-demo-token}"
occurred_at="$(date -u '+%Y-%m-%dT%H:%M:%SZ')"

curl -sS http://127.0.0.1:8080/api/v1/engagements \
  -H "Authorization: Bearer $token" \
  -H 'Content-Type: application/json' \
  --data-binary @- <<JSON
{
  "publisher_id": "$publisher_id",
  "user_id": "USER-1001",
  "campaign_id": "CAM-DEMO-001",
  "event_type": "GAME_SESSION_COMPLETED",
  "duration_seconds": 600,
  "event_id": "EVENT-$(date -u '+%Y%m%dT%H%M%SZ')",
  "occurred_at": "$occurred_at"
}
JSON
```

## Development

Run the test suite and static analysis:

```sh
go test ./...
go test -race ./...
go vet ./...
```

These checks, including the no-Docker demo smoke test, also run in GitHub Actions for pushes and pull requests.

Format Go code before submitting changes:

```sh
gofmt -w ./cmd ./internal
```

## Performance Snapshot

A 10-second loopback run on macOS 27.2.1 / Apple Silicon with 32 client workers measured **8,596 requests/second**, **7.622 ms P95**, and **10.006 ms P99** for valid engagement submissions. This exceeded the documented local targets on that machine; it is not a production capacity claim. See the [performance report](docs/performance.md) for workload details and limitations.

## Data and Reliability Notes

The in-memory store and callback simulator are process-local and ephemeral. All stored state is lost when the process exits. They are intended for the local showcase and tests, not production persistence. Kafka, SQL storage, and container-based deployment are optional future adapters.
