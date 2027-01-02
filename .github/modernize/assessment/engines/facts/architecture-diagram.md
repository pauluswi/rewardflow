# Architecture Diagram

RewardFlow is a local-first Go application that accepts authenticated publisher events, calculates rewards, and processes payouts and signed callbacks asynchronously. The embedded local dashboard provides a no-build browser view of the engagement, reward, payout, and callback flow.

## Application Architecture

<!-- mermaid-checked: no \n, no em-dash/en-dash, no {} in labels, subgraphs are id["label"], arrows are -->|"label"|, all subgraphs closed by end, ids unique -->
```mermaid
flowchart TD
    Caller["Publisher API client"]
    Browser["Local browser"]
    subgraph AppLayer["RewardFlow application"]
        Server["Go HTTP server"]
        Dashboard["Embedded dashboard"]
        Handler["Engagement and reporting handlers"]
        Auth["Mock bearer authentication"]
        OutboxPublisher["Outbox publisher"]
        Bus["Bounded in-process event bus"]
        Workers["Retrying worker pool"]
        Processor["Reward engine and payout consumer"]
        PartnerAdapters["OAuth2 and mTLS adapters"]
        CallbackDispatcher["Signed callback dispatcher"]
        Metrics["Prometheus metrics and JSON logs"]
        Tracing["OpenTelemetry tracing"]
        Config["Environment configuration"]
    end
    subgraph StateLayer["In-process state"]
        MemoryStore[("In-memory store")]
        Domain["Domain records and validation"]
    end
    subgraph PublisherMocks["Local publisher simulators"]
        MockPublisherOne["HMAC receiver one"]
        MockPublisherTwo["HMAC receiver two"]
    end
    subgraph PartnerMocks["Local partner simulators"]
        OAuthMock["OAuth2 token and payout service"]
        MTLSMock["mTLS payout service"]
    end

    Caller -->|"HTTP requests"| Server
    Browser -->|"loads dashboard"| Server
    Server -->|"serves embedded HTML and assets"| Dashboard
    Dashboard -->|"submits engagements and reads reports"| Handler
    Server -->|"routes requests"| Handler
    Handler -->|"authenticates publisher"| Auth
    Handler -->|"stores engagements and reads reports"| MemoryStore
    MemoryStore -->|"pending events"| OutboxPublisher
    OutboxPublisher -->|"publishes"| Bus
    Bus -->|"delivers"| Workers
    Workers -->|"evaluates events and consumes payouts"| Processor
    Processor -->|"routes payout by campaign"| PartnerAdapters
    PartnerAdapters -->|"client credentials and payout"| OAuthMock
    PartnerAdapters -->|"mutual TLS payout"| MTLSMock
    Processor -->|"queues callback delivery"| MemoryStore
    MemoryStore -->|"due callback records"| CallbackDispatcher
    CallbackDispatcher -->|"signed HTTP POST"| MockPublisherOne
    CallbackDispatcher -->|"configured publisher callback"| MockPublisherTwo
    MockPublisherOne -->|"acknowledges idempotently"| CallbackDispatcher
    MockPublisherTwo -->|"acknowledges idempotently"| CallbackDispatcher
    Server -->|"records request telemetry"| Metrics
    Server -.->|"creates request spans"| Tracing
    Workers -.->|"continues asynchronous traces"| Tracing
    PartnerAdapters -.->|"creates client spans"| Tracing
    MemoryStore -->|"stores"| Domain
    Config -->|"sets address and limits"| Server
```

### Technology Stack Summary

| Layer | Technology | Version | Purpose |
| --- | --- | --- | --- |
| Language | Go | Module targets 1.22.0 | Application runtime and HTTP server |
| Configuration | Environment variables | N/A | Listen address, shutdown timeout, demo credentials, and event limits |
| State | In-memory Go maps with synchronization | N/A | Process-local publisher, campaign, event, rule, decision, ledger, callback, attempt, and outbox records |
| Event transport | Bounded in-process Go channels | N/A | Moves outbox events to a fixed-size worker pool with backpressure |
| Worker processing | Go goroutines | N/A | Retries processing failures and records exhausted deliveries in an in-memory dead-letter queue |
| Reward engine | Go domain service | N/A | Applies active versioned tiers and commits decisions, ledger entries, and payout events atomically |
| Partner adapters | Go HTTP client, OAuth2 client credentials, TLS client certificates | N/A | Normalizes partner payout results; caches access tokens and supports validated client certificate rotation |
| Partner simulators | `net/http/httptest` with ephemeral local credentials | N/A | Simulates OAuth2 token/payout endpoints and a CA-verified mTLS payout endpoint |
| Callback delivery | Go HTTP client and two local HTTP simulators | N/A | Signs versioned callbacks, validates HMAC and timestamps, retries failures, and suppresses duplicate effects |
| Reporting | In-memory store queries and HTTP handlers | N/A | Exposes publisher-scoped statistics, reward, delivery, and daily reports |
| Observability | Prometheus text exposition, structured JSON logs, OpenTelemetry Go SDK | OpenTelemetry 1.35.0 | Reports bounded-cardinality metrics and exports correlated W3C traces to stdout |
| Demo | Bash and curl | System versions | Builds, starts, and checks the local server and both partner protocols |

### Data Storage & External Services

The store, outbox, callback attempts, and dead-letter queues are in memory and lose all state when the process stops. The running application does not connect to a database, message broker, cache, or real partner service. Local OAuth2 and mTLS mock servers are started on ephemeral loopback ports; the mTLS mock uses an ephemeral local CA and client/server certificates. Campaign `CAM-DEMO-001` routes payouts through OAuth2, while `CAM-DEMO-MTLS-001` uses mTLS. The APIs authenticate the configured demo publisher and scope reports to that publisher. The callback dispatcher signs payloads for local publisher receivers, which validate signatures and timestamps and deduplicate by reward idempotency key.

### Key Architectural Decisions

- The showcase uses an in-memory store and local mocks; no infrastructure containers or external partner credentials are required.
- Domain and store types are separated from HTTP transport and partner protocol adapters.
- Accepted engagements and outbox records are inserted atomically; reward decisions, ledger entries, and payout outbox events are committed atomically under the same store lock.
- Partner payout requests use the stable reward ID as their idempotency key so worker retries do not duplicate mock effects.
- OAuth2 credentials and tokens, private keys, and callback secrets are not logged or attached to spans; local HTTP is allowed only for loopback mock endpoints.
- W3C trace context is propagated from HTTP ingestion through outbox events to asynchronous partner and callback requests; stdout is the local trace exporter.
- Reporting queries enforce publisher scope, UTC date filters, stable ordering, and capped pagination.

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
        cDashboard["Embedded dashboard UI"]
        cHandler["Engagement and operational handlers"]
        cReports["Publisher reporting handlers"]
        cAuth["Mock bearer authentication"]
    end
    subgraph cEvents["Event processing"]
        cPublisher["Outbox publisher"]
        cBus["Bounded in-process bus"]
        cWorkers["Retrying worker pool"]
        cProcessor["Reward engine"]
        cPayout["Payout event consumer"]
    end
    subgraph cPartner["Partner integrations"]
        cAdapter["Partner adapter interface"]
        cOAuth["OAuth2 token source and adapter"]
        cMTLS["mTLS adapter and certificate rotation"]
        cOAuthMock["Local OAuth2 mock"]
        cMTLSMock["Local mTLS mock"]
    end
    subgraph cCallback["Callback delivery"]
        cDispatcher["Signed callback dispatcher"]
        cSimulatorOne["Mock publisher receiver one"]
        cSimulatorTwo["Mock publisher receiver two"]
    end
    subgraph cObservability["Observability"]
        cMetrics["Prometheus metrics and JSON request logs"]
        cTracing["OpenTelemetry tracing"]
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
    cServer -->|"serves page and assets"| cDashboard
    cDashboard -->|"submits events and reads reports"| cHandler
    cHandler -->|"validates credentials"| cAuth
    cHandler -->|"serves scoped reports"| cReports
    cHandler -->|"stores event and outbox"| cStoreContract
    cReports -->|"queries publisher data"| cStoreContract
    cStoreContract -->|"pending events"| cPublisher
    cPublisher -->|"publishes"| cBus
    cBus -->|"delivers"| cWorkers
    cWorkers -->|"processes"| cProcessor
    cProcessor -->|"commits reward and payout event"| cStoreContract
    cWorkers -->|"consumes payout event"| cPayout
    cPayout -->|"selects adapter by campaign"| cAdapter
    cAdapter -->|"uses"| cOAuth
    cAdapter -->|"uses"| cMTLS
    cOAuth -->|"token and payout requests"| cOAuthMock
    cMTLS -->|"verified TLS request"| cMTLSMock
    cPayout -->|"queues callback delivery"| cStoreContract
    cStoreContract -->|"due callback records"| cDispatcher
    cDispatcher -->|"signed HTTP POST"| cSimulatorOne
    cDispatcher -->|"configured publisher callback"| cSimulatorTwo
    cSimulatorOne -->|"validated response"| cDispatcher
    cSimulatorTwo -->|"validated response"| cDispatcher
    cDispatcher -.->|"creates outbound spans"| cTracing
    cHandler -->|"records HTTP telemetry"| cMetrics
    cProcessor -->|"records processing telemetry"| cMetrics
    cPayout -.->|"creates partner spans"| cTracing
    cHandler -.->|"creates request spans"| cTracing
    cMemory -.->|"implements"| cStoreContract
    cMemory -->|"stores"| cRecords
```

### Component Inventory

| Component | Layer | Type | Responsibility |
| --- | --- | --- | --- |
| `cmd/rewardflow` | Application startup | Command | Builds dependencies, starts local partner and publisher simulators, and runs the HTTP server |
| `internal/config` | Application startup | Configuration | Reads and validates environment-backed settings |
| `internal/httpapi` | HTTP layer | Handler and embedded UI | Authenticates publisher requests, serves reports and operational endpoints, and hosts a no-build dashboard |
| `internal/eventing` | Event processing | Bus, publisher, and worker pool | Publishes pending outbox records through a bounded queue, retries failures, and manages dead letters |
| `internal/rewards` | Business logic | Reward engine | Selects the best qualifying active rule and submits a deterministic decision |
| `internal/partner` | Partner integrations | Adapter, token source, and local simulators | Normalizes payout results, caches OAuth2 tokens, validates/rotates mTLS certificates, and deduplicates local mock payouts |
| `internal/callback` | Callback delivery | Dispatcher and simulators | Concurrently signs and sends callback payloads, applies retries and replay, and validates receiver signatures and idempotency |
| `internal/telemetry` | Cross-cutting | OpenTelemetry setup | Configures stdout trace export and W3C trace-context/baggage propagation |
| `internal/observability` | Cross-cutting | Metrics registry | Exposes bounded-cardinality Prometheus counters, histograms, and queue gauges |
| `internal/store` | Domain and state | Interface and in-memory adapter | Synchronizes decisions, immutable rewards, callback deliveries, attempt history, reports, and outbox records |
| `internal/domain` | Domain and state | Domain types | Defines publisher, campaign, rule, event, decision, reward, callback delivery, and attempt records |
