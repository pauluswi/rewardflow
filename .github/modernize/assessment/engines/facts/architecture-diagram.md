# Architecture Diagram

RewardFlow is currently an early-stage Go application with authenticated engagement ingestion, an in-memory outbox, a bounded in-process transport, and retrying workers. The diagrams describe implemented components only; reward calculation and callback delivery are future capabilities.

## Application Architecture

<!-- mermaid-checked: no \n, no em-dash/en-dash, no {} in labels, subgraphs are id["label"], arrows are -->|"label"|, all subgraphs closed by end, ids unique -->
```mermaid
flowchart TD
    Caller["Publisher client"]
    subgraph AppLayer["RewardFlow application"]
        Server["Go HTTP server"]
        Handler["Engagement and health handlers"]
        Auth["Mock bearer authentication"]
        OutboxPublisher["Outbox publisher"]
        Bus["Bounded in-process event bus"]
        Workers["Retrying worker pool"]
        Processor["Current event logger"]
        Config["Environment configuration"]
    end
    subgraph StateLayer["In-process state"]
        MemoryStore[("In-memory store")]
        Domain["Domain records and validation"]
    end

    Caller -->|"HTTP requests"| Server
    Server -->|"routes requests"| Handler
    Handler -->|"authenticates publisher"| Auth
    Handler -->|"stores event and outbox atomically"| MemoryStore
    MemoryStore -->|"pending events"| OutboxPublisher
    OutboxPublisher -->|"publishes"| Bus
    Bus -->|"delivers"| Workers
    Workers -->|"processes"| Processor
    MemoryStore -->|"stores"| Domain
    Config -->|"sets credentials and limits"| Handler
    Config -->|"sets address and shutdown timeout"| Server
```

### Technology Stack Summary

| Layer | Technology | Version | Purpose |
| --- | --- | --- | --- |
| Language | Go | Module targets 1.22; tested with 1.27.5 | Application runtime and standard library HTTP server |
| Configuration | Environment variables | N/A | Listen address, shutdown timeout, demo credentials, and event limits |
| State | In-memory Go maps with synchronization | N/A | Process-local publisher, campaign, event, rule, and reward records |
| Event transport | Bounded in-process Go channels | N/A | Moves outbox events to a fixed-size worker pool with backpressure |
| Worker processing | Go goroutines | N/A | Retries processing failures and records exhausted deliveries in an in-memory dead-letter queue |
| Demo | Bash and curl | System versions | Build, start, and check the local server |

### Data Storage & External Services

The current store, outbox, and dead-letter queue are in memory and lose all state when the process stops. The running application does not connect to a database, message broker, cache, or external partner API. A local demo publisher and campaign are seeded on startup; the HTTP API authenticates the mock bearer token before accepting its engagement. The outbox publisher forwards events to a bounded in-process bus, where workers retry failures and record exhausted messages in the dead-letter queue. SQL storage, Kafka, and partner integrations are optional future work described in the requirements.

### Key Architectural Decisions

- The initial showcase uses an in-memory store and requires no infrastructure containers.
- Domain and store types are separated from the HTTP transport.
- Accepted engagements and outbox records are inserted atomically; asynchronous work is passed through a bounded queue and worker pool.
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
        cHandler["Engagement and health handlers"]
        cAuth["Mock bearer authentication"]
    end
    subgraph cEvents["Event processing"]
        cPublisher["Outbox publisher"]
        cBus["Bounded in-process bus"]
        cWorkers["Retrying worker pool"]
        cProcessor["Current event logger"]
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
    cMemory -.->|"implements"| cStoreContract
    cMemory -->|"stores"| cRecords
```

### Component Inventory

| Component | Layer | Type | Responsibility |
| --- | --- | --- | --- |
| `cmd/rewardflow` | Application startup | Command | Builds dependencies and runs the HTTP server |
| `internal/config` | Application startup | Configuration | Reads and validates environment-backed settings |
| `internal/httpapi` | HTTP layer | Handler | Authenticates mock publisher requests, validates engagement payloads, and serves health endpoints |
| `internal/eventing` | Event processing | Bus, publisher, and worker pool | Publishes pending outbox records through a bounded queue, retries failures, and manages dead letters |
| `internal/store` | Domain and state | Interface and in-memory adapter | Defines store boundary and synchronizes process-local records |
| `internal/domain` | Domain and state | Domain types | Defines publisher, campaign, rule, event, reward, and callback records |
