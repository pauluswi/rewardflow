# RewardFlow

![Go version](https://img.shields.io/badge/Go-1.22%2B-00ADD8?logo=go&logoColor=white)
![No Docker required](https://img.shields.io/badge/demo-no%20Docker%20required-brightgreen)

RewardFlow is a Go portfolio project exploring reliable reward processing for publisher engagement events. It uses a local-first showcase setup: mock publisher authentication, an in-memory store, and in-process event transport, with no infrastructure containers required.

The application accepts authenticated engagement events, evaluates versioned reward tiers, and atomically records auditable decisions, immutable ledger entries, and payout outbox events. A bounded in-process queue and retrying workers handle event delivery; signed publisher callbacks remain planned.

## Architecture

The current implementation is intentionally small and runs as one Go process. It uses no database, message broker, or infrastructure containers.

<!-- mermaid-checked: no \n, no em-dash/en-dash, no {} in labels, subgraphs are id["label"], arrows are -->|"label"|, all subgraphs closed by end, ids unique -->
```mermaid
flowchart TD
    Client["Local HTTP client"]
    subgraph App["RewardFlow Go application"]
        Server["HTTP server and lifecycle"]
        API["Engagement and health handlers"]
        Auth["Mock publisher authentication"]
        Outbox["Outbox publisher"]
        Bus["Bounded in-process event bus"]
        Workers["Retrying worker pool"]
        Processor["Reward engine and payout consumer"]
        Domain["Domain records and validation"]
        Store["In-memory store"]
        Config["Environment configuration"]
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
    Store -->|"holds domain records"| Domain
    Config -->|"configures address and shutdown"| Server
```

Reward rules are seeded as data, not embedded in reward calculation logic. The demo campaign has 5-minute, 10-minute, and 30-minute session tiers that award 50, 100, and 350 points, with limits of 3 rewards per user and 100 rewards total. HMAC-signed callbacks to simulated publishers are the next planned capability.

Event delivery is not exactly-once. Consumers must use event IDs and idempotent state changes so a duplicate delivery cannot repeat business effects.

## Run the Demo

Requirements: Go 1.22 or later and `curl`.

```sh
./demo.sh
```

The script builds the app, starts the server at `127.0.0.1:8080`, and checks readiness, liveness, and a sample authenticated engagement submission. The sample lasts 10 minutes and qualifies for 100 points; the worker logs event consumption and payout creation. Press Ctrl-C to stop it. To run the checks and exit automatically:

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
| `POST` | `/api/v1/engagements` | Accept an authenticated engagement |

The local demo publisher is `PUB-DEMO-001`, with campaign `CAM-DEMO-001` and event type `GAME_SESSION_COMPLETED`. The default bearer token is `local-demo-token` for local development only. Override it using `REWARDFLOW_DEMO_PUBLISHER_TOKEN`; never use the demo token outside a local demo.

| Environment variable | Default | Purpose |
| --- | --- | --- |
| `REWARDFLOW_HTTP_ADDR` | `127.0.0.1:8080` | HTTP listen address |
| `REWARDFLOW_SHUTDOWN_TIMEOUT` | `10s` | Graceful shutdown deadline |
| `REWARDFLOW_DEMO_PUBLISHER_ID` | `PUB-DEMO-001` | Mock publisher identity |
| `REWARDFLOW_DEMO_PUBLISHER_TOKEN` | `local-demo-token` | Local-only mock bearer token |
| `REWARDFLOW_MAX_EVENT_AGE` | `168h` | Maximum age of an accepted event |
| `REWARDFLOW_MAX_FUTURE_SKEW` | `5m` | Maximum allowed future timestamp skew |
| `REWARDFLOW_MAX_EVENT_DURATION_SECONDS` | `86400` | Maximum activity duration |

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
5. HMAC callbacks and local publisher simulators.
6. End-to-end P1 showcase, observability, and quality gates.
7. Optional reporting, OAuth2, and mTLS mock integrations.
8. Optional persistent database, Kafka, and deployment adapters.

See [the requirements and phase exit checks](docs/REQUIREMENTS.md) for the full specification. A more detailed view of the current application and component relationships is in [the architecture diagram](.github/modernize/assessment/engines/facts/architecture-diagram.md).

## Data and Reliability Notes

The in-memory store is process-local and ephemeral. All stored state is lost when the process exits. It is intended for the local showcase and tests, not production persistence. Kafka, SQL storage, and container-based deployment are optional future adapters.
