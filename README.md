# RewardFlow

![Go version](https://img.shields.io/badge/Go-1.22%2B-00ADD8?logo=go&logoColor=white)
![No Docker required](https://img.shields.io/badge/demo-no%20Docker%20required-brightgreen)

RewardFlow is a Go portfolio project exploring reliable reward processing for publisher engagement events. It uses a local-first showcase setup: mock publisher authentication, an in-memory store, and in-process event transport, with no infrastructure containers required.

The application accepts authenticated engagement events, evaluates versioned reward tiers, and atomically records auditable decisions, immutable ledger entries, and payout outbox events. A bounded in-process queue and retrying workers handle event delivery, followed by signed callbacks to two local publisher simulators with attempt history, retries, and dead-letter replay.

## Architecture

The current implementation is intentionally small and runs as one Go process. It uses no database, message broker, or infrastructure containers.

<!-- mermaid-checked: no \n, no em-dash/en-dash, no {} in labels, subgraphs are id["label"], arrows are -->|"label"|, all subgraphs closed by end, ids unique -->
```mermaid
flowchart TD
    Client["Local HTTP client"]
    subgraph App["RewardFlow Go application"]
        Server["HTTP server and lifecycle"]
        API["Engagement and operational handlers"]
        Auth["Mock publisher authentication"]
        Outbox["Outbox publisher"]
        Bus["Bounded in-process event bus"]
        Workers["Retrying worker pool"]
        Processor["Reward engine and payout consumer"]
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

    Client -->|"HTTP requests"| Server
    Server -->|"routes requests"| API
    API -->|"authenticates publisher"| Auth
    API -->|"stores event and outbox atomically"| Store
    API -->|"checks readiness"| Store
    Store -->|"pending events"| Outbox
    Outbox -->|"publishes"| Bus
    Bus -->|"delivers"| Workers
    Workers -->|"processes"| Processor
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

Reward rules are seeded as data, not embedded in reward calculation logic. The demo campaign has 5-minute, 10-minute, and 30-minute session tiers that award 50, 100, and 350 points, with limits of 3 rewards per user and 100 rewards total. Both local mock publishers verify HMAC-SHA256 signatures and timestamps and suppress duplicate effects using the stable reward idempotency key.

Event delivery is not exactly-once. Consumers must use event IDs and idempotent state changes so a duplicate delivery cannot repeat business effects.

## Run the Demo

Requirements: Go 1.22 or later and `curl`.

```sh
./demo.sh
```

The script builds the app, starts the API at `127.0.0.1:8080`, and checks readiness, liveness, and a sample authenticated engagement submission. The sample lasts 10 minutes and qualifies for 100 points; the worker sends a signed callback to the first local mock publisher. Press Ctrl-C to stop it. To run the checks and exit automatically, including verifying successful callback delivery:

```sh
./demo.sh --check
```

The listen address can be changed with `REWARDFLOW_HTTP_ADDR`, for example:

```sh
REWARDFLOW_HTTP_ADDR=127.0.0.1:9090 ./demo.sh --check
```

Available endpoints:

| Method | Path | Purpose |
| --- | --- | --- |
| `GET` | `/healthz` | Liveness |
| `GET` | `/readyz` | Readiness |
| `GET` | `/version` | Service and Go build information |
| `GET` | `/metrics` | Prometheus text-format request, queue, event, and callback metrics |
| `POST` | `/api/v1/engagements` | Accept an authenticated engagement |

The local demo publisher is `PUB-DEMO-001`, with campaign `CAM-DEMO-001` and event type `GAME_SESSION_COMPLETED`. A second independent mock publisher and campaign are seeded on startup; both local callback receivers use separate HMAC secrets. The default bearer token is `local-demo-token` for local development only. Override it using `REWARDFLOW_DEMO_PUBLISHER_TOKEN`; never use the demo token outside a local demo.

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

## Publisher Callback Contract

Callbacks use the `reward.callback.v1` JSON payload and include the reward, publisher, user reference, amount, unit, source-event timestamp, and stable idempotency key. Each attempt sends `X-RewardFlow-Timestamp` as Unix seconds and `X-RewardFlow-Signature` as `sha256=<hex>`, calculated as HMAC-SHA256 over `timestamp + "." + raw_request_body`. The `Idempotency-Key` header matches the payload key. Both local receivers validate the signature and timestamp before accepting a callback; each uses its own generated secret. The API returns an `X-Correlation-ID` response header and accepts a valid incoming value to connect request and worker logs. Callback attempts and dead-letter state are in memory and disappear when the process exits.

The `GET /metrics` response is Prometheus text format and currently includes `rewardflow_http_requests_total`, HTTP request latency histograms, callback attempt and latency metrics, event processing duration and failures, and event/callback queue-depth gauges. `GET /version` returns the service name, build version (default `dev`), and Go runtime version.

Connection and total-request timeouts are configurable separately. HTTP 408, 429, 5xx, and network failures are retried with capped exponential backoff and jitter; a valid `Retry-After` value takes precedence. Other 4xx responses are dead-lettered immediately. Exhausted deliveries retain their attempt history and can be replayed through the callback dispatcher. The metrics endpoint exports request counts and latency, event processing duration and errors, queue depths, and callback attempt counts and latency.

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

Format Go code before submitting changes:

```sh
gofmt -w ./cmd ./internal
```

## Development Roadmap

Development is planned in phases:

1. Go foundation, domain types, and in-memory store.
2. Engagement API and publisher authentication.
3. In-process event flow with retries and dead-letter handling.
4. Configurable reward rules, eligibility decisions, reward limits, and immutable ledger.
5. HMAC callbacks, local publisher simulators, retries, and dead-letter replay.
6. End-to-end P1 showcase, observability, and quality gates.
7. Optional reporting, OAuth2, and mTLS mock integrations.
8. Optional persistent database, Kafka, and deployment adapters.

See [the requirements and phase exit checks](docs/REQUIREMENTS.md) for the full specification. A more detailed view of the current application and component relationships is in [the architecture diagram](.github/modernize/assessment/engines/facts/architecture-diagram.md).

Local performance measurements and their workload limitations are recorded in [the performance report](docs/performance.md).

## Data and Reliability Notes

The in-memory store and callback simulator are process-local and ephemeral. All stored state is lost when the process exits. They are intended for the local showcase and tests, not production persistence. Kafka, SQL storage, and container-based deployment are optional future adapters.
