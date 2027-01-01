# RewardFlow --- Requirements Specification

**Document:** Requirements.md\
**Project:** RewardFlow --- Distributed Reward Processing & Publisher
Integration Platform\
**Version:** 1.0\
**Status:** Proposed\
**Primary language:** Go\
**Purpose:** Engineering portfolio project aligned with senior backend,
distributed systems, and supply-integration roles.

------------------------------------------------------------------------

## 1. Project Overview

RewardFlow is an event-driven platform that receives user engagement
events from external publishers, validates eligibility, calculates
rewards, records reward transactions, and delivers payout notifications
to publisher systems. Its default showcase runs as a local Go
application; cloud deployment is an optional extension.

The showcase is designed to demonstrate production-oriented backend
engineering using Go, explicit integration boundaries, reliable
transaction processing, secure HTTP integrations, and observability.
Its default local profile uses in-process adapters, mock external
services, and an in-memory store; external infrastructure adapters are
optional extensions.

RewardFlow is an independent portfolio project. It is not affiliated
with, or a reproduction of, any proprietary adjoe system.

### 1.1 Problem Statement

A publisher reports that a user completed an eligible activity, such as
playing a mobile game for a required duration. RewardFlow must validate
the event, determine the reward, persist the result, and notify the
publisher.

The system must remain reliable when: - Publishers send duplicate
events. - Transport messages are delivered more than once. - Publisher
endpoints are slow or unavailable. - Network requests time out after the
remote system may have processed them. - Consumers restart or
temporarily fall behind. - Credentials expire or partner APIs return
rate-limit responses.

### 1.2 Goals

The project shall:

1.  Demonstrate idiomatic Go development and concurrency management.
2.  Implement asynchronous event processing behind a transport
    interface, with an in-process implementation for the default
    showcase and Kafka as an optional adapter.
3.  Provide reliable, idempotent reward processing.
4.  Deliver cryptographically signed server-to-server callbacks.
5.  Support configurable publisher integrations and retry policies.
6.  Expose documented publisher APIs and operational statistics.
7.  Demonstrate automated testing, performance measurement, and
    observability.
8.  Provide a reproducible local run requiring no infrastructure
    containers and an extensible path to external deployments.

### 1.3 Non-Goals

The initial project will not: - Process real money or connect to real
payment networks. - Store real personal or financial data. - Implement a
production-grade advertising marketplace. - Claim true end-to-end
exactly-once message delivery. - Build a sophisticated machine-learning
fraud model. - Reproduce the internal architecture or proprietary
business rules of any company.

------------------------------------------------------------------------

## 2. Users and Actors

  -----------------------------------------------------------------------
  Actor                   Description             Main interactions
  ----------------------- ----------------------- -----------------------
  Publisher system        External application or Submits engagement
                          loyalty platform        events and receives
                                                  callbacks

  Platform operator       Maintains RewardFlow    Configures publishers,
                                                  campaigns, and
                                                  operational policies

  Analytics consumer      Publisher or internal   Retrieves reward and
                          reporting client        delivery statistics

  Worker service          Internal Go service     Processes events and
                                                  dispatches callbacks

  Test simulator          Development tool        Simulates publisher
                                                  success, failures, and
                                                  outages
  -----------------------------------------------------------------------

------------------------------------------------------------------------

## 3. Scope and Delivery Priorities

### P1 --- Minimum Viable Showcase

-   Engagement ingestion API.
-   Publisher authentication and request validation.
-   Reward rules and eligibility evaluation.
-   Asynchronous processing through a controllable in-process event
    transport.
-   Auditable reward ledger in an in-memory store.
-   Idempotent event and reward processing.
-   HMAC-signed publisher callbacks.
-   Configurable retries and dead-letter handling.
-   Publisher simulator.
-   Local development and end-to-end showcase without infrastructure
    containers.
-   Unit and integration tests.
-   Basic metrics, logs, and health endpoints.

### P2 --- Advanced Showcase

-   OAuth2 client-credentials and mutual TLS demonstrations against
    local mock partner services.
-   Publisher statistics and reporting API.
-   Optional Redis caching and rate limiting adapter.
-   OpenTelemetry traces.
-   Kubernetes manifests.
-   Terraform infrastructure modules.
-   Load-testing and performance reports.
-   Automated CI/CD pipeline.

### P3 --- Optional Extensions

-   DynamoDB adapter.
-   AWS SQS transport adapter.
-   S3 and Athena analytics pipeline.
-   Apache Druid analytics integration.
-   Fraud-scoring interface and simulated scoring service.
-   Multi-region and disaster-recovery design.
-   Administrative dashboard.

------------------------------------------------------------------------

## 4. High-Level Architecture

The initial logical architecture consists of the following components,
which may run in one Go process for the default showcase:

1.  **API Gateway:** Routes requests and applies cross-cutting controls.
2.  **Engagement Service:** Accepts and validates publisher engagement
    events.
3.  **Reward Engine:** Evaluates eligibility and calculates reward
    amounts.
4.  **Payout Service:** Maintains reward transaction state and ledger
    records.
5.  **Callback Dispatcher:** Delivers signed notifications to publisher
    endpoints.
6.  **Statistics Service:** Exposes aggregated publisher reporting data.
7.  **Publisher Simulator:** Provides controllable external endpoints
    for testing.

The default showcase uses an in-process event transport and an
in-memory system-of-record adapter. These adapters exercise the same
application interfaces and failure behaviors as external adapters, but
do not provide Kafka's cross-process delivery guarantees or durable
storage across process termination. Redis is not required for the
default profile. Kafka, SQL persistence, and Redis may be added as
optional adapters without changing domain behavior.

### 4.1 Suggested Event Flow

1.  Publisher sends an engagement event to the Engagement Service.
2.  The service authenticates the publisher and validates the request.
3.  The event is recorded in the in-memory store with a unique
    publisher-scoped event identifier.
4.  An in-process publisher sends the accepted event through the
    transport interface.
5.  The Reward Engine consumes the event and evaluates campaign rules.
6.  The reward decision and ledger entry are committed atomically with
    the pending event in the in-memory store.
7.  A payout-created event is published through the in-process
    transport.
8.  The Callback Dispatcher creates a delivery attempt and sends the
    signed callback.
9.  The publisher responds with an HTTP status.
10. RewardFlow records the delivery result and schedules a retry when
    appropriate.
11. Statistics APIs expose reward and delivery information.

### 4.2 Reliability Principle

The system must provide **exactly-once business effects through
idempotent processing and stateful adapters**, not claim that a
transport or HTTP provides exactly-once delivery across the entire
distributed system. In the default profile, state is available only for
the lifetime of the process; persistence across process termination
requires an optional persistent adapter.

------------------------------------------------------------------------

## 5. Functional Requirements

### FR-001 --- Publisher Management

The system shall support multiple publishers.

Each publisher configuration shall include: - Unique publisher ID. -
Display name. - Active or suspended status. - Authentication
configuration. - Callback URL. - HMAC signing secret or supported
partner authentication configuration. - Allowed event types. -
Rate-limit settings. - Callback timeout and retry policy.

Secrets must not be returned in API responses or written to application
logs.

### FR-002 --- Engagement Event Ingestion

The Engagement Service shall expose:

`POST /api/v1/engagements`

The endpoint shall: - Authenticate the publisher. - Validate required
fields and supported event types. - Validate event timestamps and
configured limits. - Enforce a publisher-scoped idempotency key or event
ID. - Record accepted events in the configured store before
acknowledging acceptance. The default in-memory store retains them for
the lifetime of the process only. - Return a stable event or request
reference. - Reject malformed or unauthorized
requests with appropriate HTTP status codes.

Example request:

``` json
{
  "publisher_id": "PUB-001",
  "user_id": "USER-1001",
  "campaign_id": "CAM-2026-001",
  "event_type": "GAME_SESSION_COMPLETED",
  "duration_seconds": 600,
  "event_id": "EVT-000001",
  "occurred_at": "2026-12-31T08:00:00Z"
}
```

The server must derive the authenticated publisher identity from
credentials and verify that it matches the request's publisher ID.

### FR-003 --- Reward Eligibility and Calculation

The Reward Engine shall: - Retrieve the applicable campaign and rule
version. - Verify publisher, campaign, event type, and activity
constraints. - Apply configurable reward rules. - Enforce campaign and
user reward limits. - Reject ineligible events with a reason code. -
Record the rule version used for each decision. - Produce a
deterministic reward decision for the same accepted input and rule
version.

Example initial reward policy:

  Activity               Minimum duration       Reward
  -------------------- ------------------ ------------
  Game session                  5 minutes    50 points
  Game session                 10 minutes   100 points
  Game session                 30 minutes   350 points
  Completed referral                  N/A   500 points

The policy is illustrative and must be configurable rather than embedded
as fixed application logic. Multiple duration tiers may share one rule
version; only one version may be active for a campaign and event type at
a time. Campaigns may define per-user and total reward limits, where zero
means unlimited.

### FR-004 --- Reward Ledger

The Payout Service shall maintain an auditable reward ledger.

Each reward record shall include: - Reward ID. - Publisher ID. - User
reference. - Campaign ID. - Source event ID. - Reward amount and unit. -
Rule version. - Creation timestamp. - Current processing status.

Ledger entries shall be immutable after posting. Corrections shall be
represented by compensating entries rather than silently modifying
historical transactions.

The persistence adapter shall enforce uniqueness for reward creation
from the same business event and applicable reward rule. The in-memory
adapter shall provide this guarantee with synchronized atomic
operations; a database adapter shall enforce it with a unique
constraint.

### FR-005 --- Event Transport

The platform shall use an event-transport interface for asynchronous
service communication. The default showcase implementation shall run
in-process and require no broker or infrastructure container. A Kafka
adapter may be implemented as an optional extension.

Requirements: - Define versioned event schemas. - Use stable event IDs
and correlation IDs. - Keep transport-specific topic names and
partitioning in the optional Kafka adapter. - Make consumers safe
against duplicate message delivery. - Support controlled retry and
dead-letter handling. - Expose queue depth, processing delay, and
processing error metrics. - Provide test controls for duplicate
delivery, delayed consumption, and consumer failures. If Kafka is
implemented, handle consumer restarts and rebalancing and commit offsets
only after the relevant business transaction is safely persisted.

Suggested event types: - `engagement.accepted.v1` -
`reward.calculated.v1` - `payout.created.v1` -
`callback.delivery.requested.v1` - `callback.delivery.completed.v1` -
`callback.delivery.failed.v1`

### FR-006 --- Reliable Event Publication

The default in-memory adapter shall atomically record business state
and its pending event before making the event available to consumers.
An independent in-process publisher shall forward pending events and
mark them as published after successful handoff. This models the
transactional outbox boundary without requiring a database or broker.

Persistent adapters shall use a transactional outbox, committing the
business record and outbox record in the same database transaction. An
independent publisher shall forward outbox records to the configured
transport and mark them as published after successful delivery.

The implementation must tolerate duplicate publication and downstream
consumption.

### FR-007 --- Publisher Callback Delivery

The Callback Dispatcher shall send an HTTP POST request to the
publisher's configured callback URL.

The callback shall include: - Reward ID. - Publisher ID. - User
reference. - Reward amount and unit. - Event timestamp. - Idempotency
key. - Signature and signature timestamp headers.

The payload shall be versioned and documented.

### FR-008 --- HMAC Signature

The Callback Dispatcher shall sign callback requests using HMAC-SHA256.

The signature shall be calculated over a documented canonical
representation, for example:

`timestamp + "." + raw_request_body`

The receiver simulator shall: - Recompute the signature using the
publisher secret. - Compare signatures using constant-time comparison. -
Validate the timestamp against a configurable tolerance. - Reject
invalid or expired signatures. - Track processed idempotency keys to
prevent duplicate effects.

Secrets must be loaded from environment-backed development configuration
or a secrets manager, not committed to source control.

### FR-009 --- Retry and Delivery Management

The Callback Dispatcher shall: - Apply configurable connection and
request timeouts. - Classify retryable and non-retryable failures. - Use
exponential backoff with jitter. - Respect `Retry-After` for HTTP 429
when valid. - Limit the maximum number of attempts. - Persist every
delivery attempt. - Move exhausted deliveries to a dead-letter state. -
Support controlled replay of dead-letter deliveries. - Preserve the
original reward and idempotency key during retries.

Initial response handling:

  Result            Expected handling
  ----------------- ---------------------------------------------
  HTTP 2xx          Mark delivery successful
  HTTP 400          Permanent failure by default
  HTTP 401 / 403    Authentication/configuration failure; alert
  HTTP 404          Permanent failure by default
  HTTP 408          Retry
  HTTP 429          Retry, respecting `Retry-After`
  HTTP 5xx          Retry
  Network timeout   Retry safely using the same idempotency key

A timeout may occur after the publisher has processed the callback. The
publisher simulator must therefore demonstrate idempotent callback
handling.

### FR-010 --- Partner Adapter

The Partner Adapter shall provide a common interface for external
partner payout APIs. The advanced showcase shall exercise it against
local mock services without requiring real partner credentials or
infrastructure containers.

**OAuth2 Client Credentials** - Acquire tokens from a simulated
authorization server. - Cache tokens until near expiry. - Reacquire
expired tokens. - Avoid logging access tokens or client secrets.

**Mutual TLS** - Configure client certificates and trusted CA
material for a local test server. - Verify server certificates. -
Support certificate rotation through configuration. - Fail safely when
certificate validation fails.

Partner-specific request and response formats shall be normalized into
internal payout results.

### FR-011 --- Publisher Statistics API

The Statistics Service shall expose:

-   `GET /api/v1/publishers/{publisher_id}/statistics`
-   `GET /api/v1/publishers/{publisher_id}/rewards`
-   `GET /api/v1/publishers/{publisher_id}/deliveries`
-   `GET /api/v1/publishers/{publisher_id}/reports/daily`

The APIs shall support: - Publisher-scoped authorization. - Date-range
filtering. - Pagination. - Stable sorting. - Clear response schemas. -
Appropriate query limits. - Aggregated reward and callback metrics.

### FR-012 --- Publisher Simulator

The project shall include at least two simulated publishers.

The simulator shall support configurable callback responses: - HTTP
200. - HTTP 400. - HTTP 401. - HTTP 429. - HTTP 500. - Delayed
response. - Connection timeout. - Temporary outage followed by recovery.

The simulator shall expose its received callback history and demonstrate
duplicate suppression.

### FR-013 --- Health and Operational Endpoints

Each service shall expose: - Liveness endpoint. - Readiness endpoint. -
Service version/build information where appropriate. - Prometheus
metrics endpoint.

Readiness must reflect the dependencies required for safe service
operation. Liveness must not fail merely because a temporary downstream
dependency is unavailable.

------------------------------------------------------------------------

## 6. Non-Functional Requirements

### NFR-001 --- Performance

Initial local benchmark targets:

  Metric                                                         Target
  ----------------------------------------------- ---------------------
  Engagement API throughput                         500 requests/second
  Callback worker concurrency                               100 workers
  Engagement API P95 latency                               Below 200 ms
  Engagement API P99 latency                               Below 500 ms
  Duplicate reward business effects                                   0
  Accepted events lost in in-process failure tests                    0

These are showcase targets, not production guarantees. The zero-loss
target applies to injected worker, transport, and publisher failures
while the process remains running; it does not cover process termination
with the in-memory store. Test reports must identify hardware, resource
limits, dataset, workload, duration, concurrency, and test configuration.

### NFR-002 --- Scalability

The platform shall: - Use bounded worker pools. - Apply backpressure
when downstream systems are overloaded. - Avoid unbounded in-memory
queues. - Expose resource and queue saturation metrics. The default
in-process profile is a single-process showcase and does not claim
independent horizontal scaling. Multi-instance scaling, Kafka
consumer-group scaling, and database connection-pool configuration
apply to optional infrastructure adapters.

### NFR-003 --- Reliability

The platform shall: - Record accepted events and callback delivery
state in the configured store before acknowledging or advancing work. -
Use idempotent consumers. - Use atomic pending-event publication in the
default in-memory adapter and transactional outbox publishing in
persistent adapters. - Support graceful shutdown. - Recover pending
work when workers restart while the same in-memory store remains
available. - Provide dead-letter inspection and replay. Recovery after
full process termination is not guaranteed by the in-memory profile.

### NFR-004 --- Security

The platform shall: - Use TLS for network communication outside isolated
local development. - Authenticate publisher API requests. - Enforce
publisher-level authorization. - Sign callbacks using HMAC-SHA256. -
Validate timestamps and prevent replay. - Support OAuth2 and mTLS in the
advanced partner adapter. - Store secrets outside source control. -
Avoid logging credentials, secrets, and sensitive payload fields. -
Validate input and protect against request abuse. - Use least-privilege
database and infrastructure identities.

### NFR-005 --- Observability

The platform shall provide: - Structured JSON logs. - Request and
correlation IDs. - Distributed tracing using OpenTelemetry. - Prometheus
metrics. - Callback success, failure, retry, and latency metrics. -
In-process queue and service health metrics. Grafana dashboards, Kafka
consumer-lag monitoring, and database pool metrics are optional
infrastructure-adapter extensions.

### NFR-006 --- Maintainability

The codebase shall: - Follow idiomatic Go conventions. - Use explicit
interfaces at meaningful boundaries. - Separate transport, application,
domain, and infrastructure concerns. - Use dependency injection through
constructors. - Avoid unnecessary abstraction and framework
complexity. - Include clear configuration validation. - Provide unit and
integration tests. - Document architecture decisions.

### NFR-007 --- Portability

The default showcase shall run locally with Go tooling and no
infrastructure containers. Application container images, Docker
Compose, Kubernetes deployment, and Terraform modules are optional
deployment extensions. Environment-specific configuration shall remain
outside application code.

------------------------------------------------------------------------

## 7. Data Requirements

### 7.1 Initial In-Memory Records

  Entity                  Purpose
  ----------------------- ------------------------------------------
  `publishers`            Publisher configuration and status
  `campaigns`             Campaign definitions
  `reward_rules`          Versioned reward policies
  `engagement_events`     Accepted and evaluated engagement events
  `reward_ledger`         Immutable reward records
  `outbox_events`         Pending event publications during process lifetime
  `callback_deliveries`   Callback state and scheduling
  `callback_attempts`     Individual HTTP delivery attempts
  `idempotency_records`   Duplicate request protection

### 7.2 Data Integrity

-   Use unique constraints for publisher-scoped event IDs.
-   Use unique business keys for reward creation.
-   Apply atomic store operations for related state changes; persistent
    adapters shall use database transactions.
-   Store timestamps consistently in UTC.
-   Use appropriate decimal or integer representations for reward
    values.
-   Define retention policies for operational and analytical records.
-   Index common publisher, campaign, status, and timestamp queries.

The default store shall expose these records through a repository/store
interface and enforce uniqueness and atomic state transitions in
memory. It is intentionally ephemeral: a full process restart clears
all data. Tests shall create fresh stores per test and must not rely on
cross-test state.

### 7.3 Optional Persistent and Analytical Adapters

-   MySQL-compatible SQL store: optional durable source of truth.
-   Redis: optional cache, rate limiting, and ephemeral coordination.
-   DynamoDB: optional NoSQL persistence adapter.
-   Apache Druid: analytical event aggregation.
-   Amazon S3 and Athena: data lake and analytical query extension.

------------------------------------------------------------------------

## 8. API and Event Contract Requirements

The project shall publish an OpenAPI specification for external REST
APIs.

Every API shall document: - Authentication. - Required headers. -
Request and response schemas. - Validation rules. - HTTP status codes. -
Error response structure. - Idempotency behavior. - Pagination and
filtering. - Rate limits.

Every transported event shall document: - Event type and schema version. -
Event ID. - Occurrence timestamp. - Producer and correlation
identifiers. - Payload fields. - Compatibility and evolution policy.

Use a consistent error structure, for example:

``` json
{
  "code": "DUPLICATE_EVENT",
  "message": "The event has already been accepted.",
  "correlation_id": "corr-000001"
}
```

------------------------------------------------------------------------

## 9. Testing Requirements

### 9.1 Unit Testing

Test: - Reward eligibility and calculation. - Signature generation and
verification. - Timestamp validation. - Retry classification. - Backoff
calculations. - Idempotency rules. - Input validation. - Error mapping.

### 9.2 Integration Testing

Test: - In-memory store atomicity and uniqueness. - Event transport
publication, duplicate delivery, retry, and dead-letter behavior. -
Transactional outbox behavior for any persistent adapter. - Callback
delivery to publisher simulators. - OAuth2 token acquisition. - mTLS
certificate validation. Optional infrastructure adapters shall have
their own integration tests.

The default test suite shall run without Docker or external services.
Testcontainers may be used only for optional infrastructure-adapter
tests.

### 9.3 Concurrency Testing

The project shall include: - `go test -race` execution. - Concurrent
duplicate-event submissions. - Concurrent callback worker tests. -
Consumer restart tests. - Graceful shutdown tests. - Database connection
exhaustion tests.

### 9.4 End-to-End Testing

At minimum, validate these scenarios:

1.  Valid engagement results in one reward and one successful callback.
2.  Duplicate engagement does not create a second reward.
3.  Event redelivery does not create duplicate business effects.
4.  Publisher HTTP 500 causes a retry.
5.  Publisher HTTP 429 respects `Retry-After`.
6.  Publisher outage results in pending or dead-letter delivery, not
    lost reward state.
7.  Publisher recovery allows pending callback delivery.
8.  Invalid HMAC signature is rejected.
9.  Expired callback timestamp is rejected.
10. OAuth2 token expiry is handled.
11. Invalid mTLS certificate is rejected.
12. Worker restart with the same store instance recovers pending events
    and callback work. Full process restart persistence is out of scope
    for the in-memory profile.

------------------------------------------------------------------------

## 10. Performance and Load Testing

Use k6 or an equivalent tool to simulate publisher engagement traffic.

The performance report shall include: - Requests per second. - P50, P95,
and P99 latency. - HTTP error rate. - Event publication and
consumption rates. - In-process queue depth and processing delay
(Kafka rates and consumer lag when that adapter is enabled). - Callback
delivery throughput. - Store operation latency (database connection
utilization when a database adapter is enabled). - CPU and memory
usage. - Retry and dead-letter counts.

Test at least: - Normal traffic. - Traffic burst. - Slow publisher. -
Publisher outage. - Consumer slowdown. - Store contention. Optional
Kafka and database adapters may additionally test broker slowdown and
database connection pressure.

The report must distinguish test observations from targets and identify
bottlenecks and optimization decisions.

------------------------------------------------------------------------

## 11. Deployment and Infrastructure Requirements

### 11.1 Local Environment

The default local environment shall run with Go tooling and require no
Docker daemon or infrastructure containers. It shall start the
RewardFlow application with its in-process event transport, in-memory
store, and simulated publisher endpoints. Optional observability
backends and infrastructure containers may be supplied by a separate
development profile; they are not prerequisites for the quick start or
default test suite.

### 11.2 Kubernetes

Advanced deployment shall include: - Deployments. - Services. -
ConfigMaps. - Secret references. - Readiness and liveness probes. -
Resource requests and limits. - Horizontal scaling configuration where
appropriate. - Graceful termination settings.

### 11.3 Terraform

Terraform shall provision or describe the required cloud resources for
the chosen deployment environment.

Potential AWS components: - VPC and networking. - EKS or another compute
option. - Managed MySQL-compatible database. - ElastiCache. - MSK or an
alternative Kafka deployment. - SQS. - S3. - IAM roles and policies. -
CloudWatch integration.

Cloud resources should be optional for local development and must not be
created without explicit deployment configuration.

------------------------------------------------------------------------

## 12. CI/CD Requirements

GitHub Actions shall automate:

1.  Formatting checks using `gofmt`.
2.  Static analysis using `go vet`.
3.  Linting.
4.  Unit tests.
5.  Race-enabled tests.
6.  Integration tests where practical.
7.  Go vulnerability checks.
8.  Optional container image builds.
9.  Optional container vulnerability scanning.
10. Test and build artifact publication.

A pull request shall not pass required checks when formatting, tests, or
static analysis fail.

------------------------------------------------------------------------

## 13. Repository and Documentation Requirements

Suggested repository structure:

``` text
rewardflow/
├── services/
│   ├── api-gateway/
│   ├── engagement-service/
│   ├── reward-engine/
│   ├── payout-service/
│   ├── callback-dispatcher/
│   └── statistics-service/
├── pkg/
├── integrations/
│   ├── oauth2/
│   ├── mtls/
│   └── publisher/
├── api/
│   └── openapi/
├── events/
│   └── schemas/
├── deployments/
│   ├── docker/        # optional container deployment
│   ├── kubernetes/
│   └── terraform/
├── infrastructure/
├── simulator/
├── tests/
│   ├── integration/
│   ├── e2e/
│   └── performance/
├── docs/
│   ├── architecture.md
│   ├── security-design.md
│   ├── failure-scenarios.md
│   ├── performance-report.md
│   └── adr/
├── Makefile
└── README.md
```

The repository shall include: - Project overview and quick-start
guide. - Architecture diagrams. - API documentation. - Event schema
documentation. - Local setup instructions. - Environment variable
reference. - Security design. - Failure-handling guide. - Test
instructions. - Performance results. - Architecture decision records.

------------------------------------------------------------------------

## 14. Acceptance Criteria

The P1 showcase is considered complete when all of the following are
true:

-   [ ] A publisher can submit a valid engagement event.
-   [ ] Invalid or unauthorized requests are rejected.
-   [ ] Duplicate engagement requests do not create duplicate rewards.
-   [ ] Reward calculation is configurable and testable.
-   [ ] Accepted events are recorded in the in-memory store before
    acknowledgment.
-   [ ] The in-process event transport distributes events asynchronously.
-   [ ] Consumer redelivery does not duplicate reward business effects.
-   [ ] Reward ledger records are auditable.
-   [ ] Callback requests contain valid HMAC signatures.
-   [ ] Publisher simulator validates signatures.
-   [ ] Callback retry behavior is configurable.
-   [ ] Failed deliveries can be inspected and replayed.
-   [ ] Publisher downtime does not erase accepted reward state while
    the process and in-memory store remain running.
-   [ ] Services expose health and metrics endpoints.
-   [ ] Unit and integration tests pass.
-   [ ] Race detection has been executed.
-   [ ] The local environment starts and completes the flow without
    Docker or external infrastructure.
-   [ ] README explains how to run and test the complete flow.

P2 is complete when OAuth2, mTLS, reporting, tracing, Kubernetes,
Terraform, and performance evidence are also implemented and documented.

------------------------------------------------------------------------

## 15. Development Phases

Build and verify the default local showcase end to end before adding
optional infrastructure. Phases 1-7 shall require neither Docker nor
external services; Phase 8 is separate optional adapter work.

### Phase 1 --- Go Foundation and Domain

- Set up the Go module, application entry point, configuration
  validation, logging, and graceful shutdown.
- Define publisher, campaign, reward rule, engagement, ledger, outbox,
  and callback delivery domain types.
- Define store and event-transport interfaces at the application
  boundaries.
- Implement the in-memory store with atomic operations and
  publisher-scoped event and reward uniqueness.
- Add unit tests for domain rules, store atomicity, and duplicate
  handling.

**Exit check:** The app starts locally; unit tests pass; a fresh store
has isolated state and rejects duplicate business records.

### Phase 2 --- Engagement API and Authentication

- Implement `POST /api/v1/engagements` and health/readiness endpoints.
- Add mock publisher credentials, publisher-scoped authorization,
  request validation, timestamp checks, and stable error responses.
- Record accepted events before returning success; return the same
  stable result for a duplicate event.
- Add API tests for valid, malformed, unauthorized, and duplicate
  requests.

**Exit check:** API tests prove accepted events are in the in-memory
store before acknowledgment and invalid requests do not create state.

### Phase 3 --- In-Process Event Flow

- Implement the in-process transport and controllable test hooks for
  duplicate delivery, paused consumers, and processing failures.
- Atomically record accepted business state and pending events through
  the in-memory store.
- Add bounded workers, backpressure, retry handling, and dead-letter
  behavior.
- Add tests for redelivery, worker restart with the same store, and
  graceful shutdown.

**Exit check:** Injected transport and worker failures do not lose
accepted work while the process and store remain alive; duplicate
delivery produces no duplicate business effects.

### Phase 4 --- Reward Rules and Ledger

- Add configurable, versioned campaign and reward rules.
- Evaluate eligibility deterministically and record ineligible reason
  codes.
- Create immutable ledger entries atomically with the reward decision
  and pending payout event.
- Add focused tests for rule boundaries, rule versions, user/campaign
  limits, and concurrent duplicate events.

**Exit check:** Replaying the same accepted event and rule version
results in at most one reward, with an auditable decision.

### Phase 5 --- Signed Callback and Publisher Mocks

- Implement versioned callback payloads, canonical HMAC-SHA256 signing,
  signature timestamp validation, and idempotency keys.
- Build local mock publisher endpoints that validate signatures and
  simulate success, permanent errors, throttling, timeouts, delays, and
  recovery.
- Record delivery attempts in the configured store; implement retry
  classification, exponential backoff with jitter, `Retry-After`,
  dead-letter inspection, and replay.
- Test that retries preserve the reward ID and idempotency key and that
  mock publishers suppress duplicate effects.

**Exit check:** End-to-end callback tests cover successful delivery,
invalid/expired signatures, retryable failures, and dead-letter replay.

### Phase 6 --- Complete P1 Showcase and Quality Gates

- Wire the complete flow from engagement submission through reward
  creation to callback delivery.
- Add required metrics, structured logs, correlation IDs, and
  operational health checks.
- Complete API/event documentation and README quick-start instructions.
- Run unit, integration, end-to-end, and `go test -race` suites without
  Docker or external infrastructure.
- Measure the stated local performance targets and document hardware,
  workload, results, and limitations, including loss of state on
  process termination.

**Exit check:** A developer can run and verify the complete P1 flow
using only Go tooling; the P1 acceptance criteria pass.

### Phase 7 --- Optional P2 Mock Integrations

- Add statistics/reporting APIs, OpenTelemetry traces, and expanded
  operational metrics.
- Demonstrate OAuth2 client credentials against a simulated
  authorization server and mTLS against a local test server.
- Keep all mock integrations runnable without infrastructure
  containers; add automated tests for token expiry and certificate
  validation/rotation.

**Exit check:** P2 features work against local mocks and their
integration tests pass without real partner credentials.

### Phase 8 --- Optional Infrastructure Adapters

- Only after the local showcase is complete, add persistent storage,
  Kafka or another external transport, and deployment artifacts if
  desired.
- Verify adapter behavior with adapter-specific integration tests and
  document operational requirements and differences from the
  in-memory profile.

**Exit check:** The optional adapter passes its integration tests while
the default no-container profile and its tests continue to work.

------------------------------------------------------------------------

## 16. Definition of Done

A feature is done only when:

1.  Its functional behavior is implemented.
2.  Input validation and failure behavior are defined.
3.  Relevant unit tests are included.
4.  Integration tests cover external dependencies where applicable.
5.  Logs and metrics support operational diagnosis.
6.  Security implications have been reviewed.
7.  API or event contracts are documented.
8.  Configuration is externalized.
9.  The feature is runnable in the documented environment.
10. Known limitations are documented.

------------------------------------------------------------------------

## 17. Showcase Success Criteria

RewardFlow should demonstrate the ability to design, implement, test,
and operate a distributed Go platform using a lightweight local
showcase profile with:

-   Concurrent and asynchronous processing.
-   Reliable event-driven workflows.
-   Idempotent transaction handling.
-   Cryptographically signed HTTP callbacks.
-   OAuth2 and mTLS partner integration.
-   Retry, backpressure, and failure recovery.
-   Store and API performance optimization.
-   Observability and reproducible performance testing.
-   Clean boundaries that allow optional Kafka, persistent database,
    containerized deployment, and infrastructure automation adapters.

The most important demonstration is a complete reward lifecycle that
remains correct through duplicate events, transport redelivery, callback
timeouts, publisher outages, and worker restarts while the in-memory
store remains available. The showcase must clearly document that
in-memory state is lost when the process terminates; durable recovery
across process restarts requires an optional persistent adapter.
