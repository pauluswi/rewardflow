# Architecture Diagram

RewardFlow is a local-first Go application with authenticated engagement ingestion, configurable reward tiers, an auditable in-memory ledger, and signed callbacks to two local publisher simulators. The bounded in-process event pipeline supports reward and callback delivery without infrastructure containers.

## Application Architecture

<!-- mermaid-checked: no \n, no em-dash/en-dash, no {} in labels, subgraphs are id["label"], arrows are -->|"label"|, all subgraphs closed by end, ids unique -->
```mermaid
flowchart TD
    Caller["Publisher client"]
    subgraph AppLayer["RewardFlow application"]
        Server["Go HTTP server"]
        Handler["Engagement and operational handlers"]
        Auth["Mock bearer authentication"]
        OutboxPublisher["Outbox publisher"]
        Bus["Bounded in-process event bus"]
        Workers["Retrying worker pool"]
        Processor["Reward engine and payout consumer"]
        CallbackDispatcher["Callback dispatcher"]
        Metrics["Prometheus metrics and request logs"]
        Config["Environment configuration"]
    end
    subgraph StateLayer["In-process state"]
        MemoryStore[("In-memory store")]
        Domain["Domain records and validation"]
    end
    subgraph MockLayer["Local publisher simulators"]
        MockPublisherOne["HMAC receiver one"]
        MockPublisherTwo["HMAC receiver two"]
    end

    Caller -->|"HTTP requests"| Server
    Server -->|"routes requests"| Handler
    Handler -->|"authenticates publisher"| Auth
    Handler -->|"stores event and outbox atomically"| MemoryStore
    MemoryStore -->|"pending events"| OutboxPublisher
    OutboxPublisher -->|"publishes"| Bus
    Bus -->|"delivers"| Workers
    Workers -->|"evaluates engagement and consumes payout"| Processor
    Processor -->|"queues callback delivery"| MemoryStore
    MemoryStore -->|"due callback records"| CallbackDispatcher
    CallbackDispatcher -->|"signed HTTP POST"| MockPublisherOne
    CallbackDispatcher -->|"configured publisher callback"| MockPublisherTwo
    MockPublisherOne -->|"acknowledges idempotently"| CallbackDispatcher
    MockPublisherTwo -->|"acknowledges idempotently"| CallbackDispatcher
    Server -->|"records request telemetry"| Metrics
    MemoryStore -->|"stores"| Domain
    Config -->|"sets credentials and limits"| Handler
    Config -->|"sets address and shutdown timeout"| Server
```

### Technology Stack Summary

| Layer | Technology | Version | Purpose |
| --- | --- | --- | --- |
| Language | Go | Module targets 1.22; tested with 1.27.5 | Application runtime and standard library HTTP server |
| Configuration | Environment variables | N/A | Listen address, shutdown timeout, demo credentials, and event limits |
| State | In-memory Go maps with synchronization | N/A | Process-local publisher, campaign, event, rule, decision, ledger, callback, attempt, and outbox records |
| Event transport | Bounded in-process Go channels | N/A | Moves outbox events to a fixed-size worker pool with backpressure |
| Worker processing | Go goroutines | N/A | Retries processing failures and records exhausted deliveries in an in-memory dead-letter queue |
| Reward engine | Go domain service | N/A | Applies active versioned tiers and commits decisions, ledger entries, and payout events atomically |
| Callback delivery | Go HTTP client and two local HTTP simulators | N/A | Signs versioned callbacks, validates HMAC and timestamps, retries failures, and suppresses duplicate effects |
| Observability | Prometheus text exposition and structured JSON logs | N/A | Reports HTTP latency, event processing, callback attempts, queue depths, correlation IDs, and build version |
| Demo | Bash and curl | System versions | Build, start, and check the local server |

### Data Storage & External Services

The current store, outbox, callback attempts, and dead-letter queues are in memory and lose all state when the process stops. The running application does not connect to a database, message broker, cache, or external partner API. Two local publishers and their campaigns are seeded on startup; the HTTP API authenticates the configured demo publisher before accepting an engagement. Workers evaluate accepted engagements and atomically persist reward decisions, ledger entries, and payout-created outbox events while enforcing campaign and per-user limits. A callback dispatcher signs the resulting payload and sends it to one of two separate loopback receivers; each validates timestamps and signatures and deduplicates effects using its own secret. SQL storage, Kafka, and partner integrations are optional future work described in the requirements.

### Key Architectural Decisions

- The initial showcase uses an in-memory store and requires no infrastructure containers.
- Domain and store types are separated from the HTTP transport.
- Accepted engagements and outbox records are inserted atomically; reward decisions, ledger entries, and payout outbox events are committed atomically under the same store lock.
- Reward tiers are data-driven and versioned; only one rule version per campaign and event type is active at a time.
- Callback delivery state and attempts are recorded before retries; receiver deduplication makes timeouts safe to retry.
- HTTP request logs and Prometheus metrics use bounded route labels and propagate correlation IDs through the event and callback flow.
- The HTTP server handles termination signals and shuts down with a configurable timeout.

## Component Relationships

<!-- mermaid-checked: no \n, no em-dash/en-dash, no {} in labels, subgraphs are id["label"], arrows are -->|"label"|, all subgraphs closed by end, ids unique -->
```mermaid
flowchart LR
    subgraph cEntry["Application startup"]
        cMain["Command entry point"]
        cConfig["Configuration loader"]
        cLogger["Structured logger"]
        cLifecycle["Server lifecycle"]
    end
    subgraph cHTTP["HTTP layer"]
        cServer["Standard library HTTP server"]
        cHandler["Engagement and operational handlers"]
        cAuth["Mock bearer authentication"]
    end
    subgraph cEvents["Event processing"]
        cPublisher["Outbox publisher"]
        cBus["Bounded in-process bus"]
        cWorkers["Retrying worker pool"]
        cProcessor["Reward engine"]
        cPayout["Payout event consumer"]
    end
    subgraph cCallback["Callback delivery"]
        cDispatcher["Signed callback dispatcher"]
        cSimulatorOne["Mock publisher receiver one"]
        cSimulatorTwo["Mock publisher receiver two"]
    end
    subgraph cObservability["Observability"]
        cMetrics["Prometheus metrics and JSON request logs"]
    end
    subgraph cObservability["Observability"]
        cMetrics["Prometheus metrics and JSON request logs"]
    end
    subgraph cDomain["Domain and state"]
        cStoreContract["Store interface"]
        cMemory["In-memory store"]
        cRecords["Domain records"]
    end

    cMain -->|"loads"| cConfig
    cMain -->|"creates"| cLogger
    cMain -->|"starts and stops"| cLifecycle
    cLifecycle -->|"serves"| cServer
    cServer -->|"routes"| cHandler
    cHandler -->|"validates credentials"| cAuth
    cHandler -->|"stores event and outbox"| cStoreContract
    cStoreContract -->|"pending events"| cPublisher
    cPublisher -->|"publishes"| cBus
    cBus -->|"delivers"| cWorkers
    cWorkers -->|"processes"| cProcessor
    cProcessor -->|"commits decision, ledger, and payout event"| cStoreContract
    cWorkers -->|"consumes payout event"| cPayout
    cPayout -->|"queues callback delivery"| cStoreContract
    cStoreContract -->|"due callback records"| cDispatcher
    cDispatcher -->|"signed HTTP POST"| cSimulatorOne
    cDispatcher -->|"configured publisher callback"| cSimulatorTwo
    cSimulatorOne -->|"validated response"| cDispatcher
    cSimulatorTwo -->|"validated response"| cDispatcher
    cHandler -->|"records HTTP telemetry"| cMetrics
    cProcessor -->|"records processing telemetry"| cMetrics
    cDispatcher -->|"records delivery telemetry"| cMetrics
    cHandler -->|"records HTTP telemetry"| cMetrics
    cMemory -.->|"implements"| cStoreContract
    cMemory -->|"stores"| cRecords
```

### Component Inventory

| Component | Layer | Type | Responsibility |
| --- | --- | --- | --- |
| `cmd/rewardflow` | Application startup | Command | Builds dependencies and runs the HTTP server |
| `internal/config` | Application startup | Configuration | Reads and validates environment-backed settings |
| `internal/httpapi` | HTTP layer | Handler | Authenticates mock publisher requests, validates engagement payloads, and serves health, version, and metrics endpoints |
| `internal/eventing` | Event processing | Bus, publisher, and worker pool | Publishes pending outbox records through a bounded queue, retries failures, and manages dead letters |
| `internal/rewards` | Business logic | Reward engine | Selects the best qualifying active rule and submits a deterministic decision |
| `internal/callback` | Callback delivery | Dispatcher and simulators | Concurrently signs and sends callback payloads, applies retries and replay, and validates receiver signatures and idempotency |
| `internal/observability` | Cross-cutting | Metrics registry | Exposes bounded-cardinality Prometheus counters, histograms, and queue gauges |
| `internal/store` | Domain and state | Interface and in-memory adapter | Synchronizes decisions, immutable rewards, callback deliveries, attempt history, and outbox records |
| `internal/domain` | Domain and state | Domain types | Defines publisher, campaign, rule, event, decision, reward, callback delivery, and attempt records |
