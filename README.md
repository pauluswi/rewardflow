# RewardFlow

![Go version](https://img.shields.io/badge/Go-1.22%2B-00ADD8?logo=go&logoColor=white)
![No Docker required](https://img.shields.io/badge/demo-no%20Docker%20required-brightgreen)

RewardFlow is a Go portfolio project exploring reliable reward processing for publisher engagement events. The long-term showcase is designed around idempotent event handling, configurable reward rules, an auditable ledger, and signed publisher callbacks.

The project is at an early foundation stage. Today, it starts a local HTTP server with health and readiness endpoints and an in-memory domain store. Engagement ingestion, asynchronous reward processing, and callback delivery are planned, not implemented yet.

## Architecture Diagram

The current implementation is intentionally small and runs as one Go process. It uses no database, message broker, or infrastructure containers.

<!-- mermaid-checked: no \n, no em-dash/en-dash, no {} in labels, subgraphs are id["label"], arrows are -->|"label"|, all subgraphs closed by end, ids unique -->
```mermaid
flowchart TD
    Client["Local HTTP client"]
    subgraph App["RewardFlow Go application"]
        Server["HTTP server and lifecycle"]
        API["Health and readiness handlers"]
        Domain["Domain records and validation"]
        Store["In-memory store"]
        Config["Environment configuration"]
    end

    Client -->|"GET health and readiness"| Server
    Server -->|"routes requests"| API
    API -->|"checks readiness"| Store
    Store -->|"holds domain records"| Domain
    Config -->|"configures address and shutdown"| Server
```

Planned capabilities include authenticated engagement ingestion, an in-process event transport, reward evaluation and ledger entries, and HMAC-signed callbacks to simulated publishers. These will be added incrementally; they are not represented as working components in the current diagram.

## Run the Demo

Requirements: Go 1.22 or later and `curl`.

```sh
./demo.sh
```

The script builds the app, starts the server at `127.0.0.1:8080`, and checks readiness and liveness. Press Ctrl-C to stop it. To run the checks and exit automatically:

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
4. Configurable reward rules and immutable ledger.
5. HMAC callbacks and local publisher simulators.
6. End-to-end P1 showcase, observability, and quality gates.
7. Optional reporting, OAuth2, and mTLS mock integrations.
8. Optional persistent database, Kafka, and deployment adapters.

See [the requirements and phase exit checks](docs/REQUIREMENTS.md) for the full specification. A more detailed view of the current application and component relationships is in [the architecture diagram](.github/modernize/assessment/engines/facts/architecture-diagram.md).

## Data and Reliability Notes

The in-memory store is process-local and ephemeral. All stored state is lost when the process exits. It is intended for the local showcase and tests, not production persistence. Kafka, SQL storage, and container-based deployment are optional future adapters.
