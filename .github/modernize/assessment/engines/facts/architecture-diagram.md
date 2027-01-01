# Architecture Diagram

RewardFlow is currently an early-stage Go application with an authenticated engagement endpoint, health checks, and an in-memory store. The diagrams describe implemented components only; reward calculation and callback delivery are future capabilities.

## Application Architecture

<!-- mermaid-checked: no \n, no em-dash/en-dash, no {} in labels, subgraphs are id["label"], arrows are -->|"label"|, all subgraphs closed by end, ids unique -->
```mermaid
flowchart TD
    Caller["Publisher client"]
    subgraph AppLayer["RewardFlow application"]
        Server["Go HTTP server"]
        Handler["Engagement and health handlers"]
        Auth["Mock bearer authentication"]
        Config["Environment configuration"]
    end
    subgraph StateLayer["In-process state"]
        MemoryStore[("In-memory store")]
        Domain["Domain records and validation"]
    end

    Caller -->|"HTTP requests"| Server
    Server -->|"routes requests"| Handler
    Handler -->|"authenticates publisher"| Auth
    Handler -->|"accepts events and checks readiness"| MemoryStore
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
| Demo | Bash and curl | System versions | Build, start, and check the local server |

### Data Storage & External Services

The current store is in memory and loses all state when the process stops. The running application does not connect to a database, message broker, cache, or external partner API. A local demo publisher and campaign are seeded on startup; the HTTP API authenticates the mock bearer token before accepting its engagement. SQL storage, Kafka, and partner integrations are optional future work described in the requirements.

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
        cHandler["Engagement and health handlers"]
        cAuth["Mock bearer authentication"]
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
    cHandler -->|"accepts events through"| cStoreContract
    cMemory -.->|"implements"| cStoreContract
    cMemory -->|"stores"| cRecords
```

### Component Inventory

| Component | Layer | Type | Responsibility |
| --- | --- | --- | --- |
| `cmd/rewardflow` | Application startup | Command | Builds dependencies and runs the HTTP server |
| `internal/config` | Application startup | Configuration | Reads and validates environment-backed settings |
| `internal/httpapi` | HTTP layer | Handler | Authenticates mock publisher requests, validates engagement payloads, and serves health endpoints |
| `internal/store` | Domain and state | Interface and in-memory adapter | Defines store boundary and synchronizes process-local records |
| `internal/domain` | Domain and state | Domain types | Defines publisher, campaign, rule, event, reward, and callback records |
