# Architecture Diagram

RewardFlow is currently an early-stage Go application with a local HTTP server and in-memory store. The diagrams describe implemented components only; future reward-processing capabilities are not presented as available features.

## Application Architecture

<!-- mermaid-checked: no \n, no em-dash/en-dash, no {} in labels, subgraphs are id["label"], arrows are -->|"label"|, all subgraphs closed by end, ids unique -->
```mermaid
flowchart TD
    Caller["Local HTTP client"]
    subgraph AppLayer["RewardFlow application"]
        Server["Go HTTP server"]
        Handler["Health and readiness handlers"]
        Config["Environment configuration"]
        Domain["Domain records and validation"]
    end
    subgraph StateLayer["In-process state"]
        MemoryStore[("In-memory store")]
    end

    Caller -->|"GET health and readiness"| Server
    Server -->|"routes requests"| Handler
    Handler -->|"checks readiness"| MemoryStore
    MemoryStore -->|"stores domain records"| Domain
    Config -->|"sets address and shutdown timeout"| Server
```

### Technology Stack Summary

| Layer | Technology | Version | Purpose |
| --- | --- | --- | --- |
| Language | Go | Module targets 1.22; tested with 1.27.5 | Application runtime and standard library HTTP server |
| Configuration | Environment variables | N/A | Listen address and graceful-shutdown timeout |
| State | In-memory Go maps with synchronization | N/A | Process-local publisher, campaign, event, rule, and reward records |
| Demo | Bash and curl | System versions | Build, start, and check the local server |

### Data Storage & External Services

The current store is in memory and loses all state when the process stops. The running application does not connect to a database, message broker, cache, or external partner API. The demo exposes HTTP endpoints locally. SQL storage, Kafka, and partner integrations are optional future work described in the requirements.

### Key Architectural Decisions

- The initial showcase uses an in-memory store and requires no infrastructure containers.
- Domain and store types are separated from the HTTP transport.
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
        cHandler["Health and readiness handlers"]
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
    cHandler -->|"checks readiness through"| cStoreContract
    cMemory -.->|"implements"| cStoreContract
    cMemory -->|"stores"| cRecords
```

### Component Inventory

| Component | Layer | Type | Responsibility |
| --- | --- | --- | --- |
| `cmd/rewardflow` | Application startup | Command | Builds dependencies and runs the HTTP server |
| `internal/config` | Application startup | Configuration | Reads and validates environment-backed settings |
| `internal/httpapi` | HTTP layer | Handler | Serves liveness and readiness endpoints |
| `internal/store` | Domain and state | Interface and in-memory adapter | Defines store boundary and synchronizes process-local records |
| `internal/domain` | Domain and state | Domain types | Defines publisher, campaign, rule, event, reward, and callback records |
