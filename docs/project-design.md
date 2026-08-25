# FleetRoll Project Design

## Product Summary

FleetRoll is an operations service for safely applying versioned configuration to IoT fleets. Operators publish immutable configuration revisions, select devices by labels, execute the rollout in controlled waves, and use health reports to decide whether each wave may advance. The service also detects devices whose reported revision diverges from their assignment after a grace period.

The intended users are platform operators responsible for gateways, sensors, kiosks, and other managed edge devices. They need a local, auditable control plane that can be exercised without a cloud account or external device broker.

FleetRoll does not deliver firmware, open remote shells, ingest arbitrary telemetry, manage commercial orders, or provide a general-purpose inventory system. It models only configuration rollout coordination and the device observations needed to make rollout decisions.

## Product Name And Tier

- Literal project name: `FleetRoll`
- Go module: `fleetroll`
- Target tier: `standard` (at least 2,000 non-test Go lines and 20 non-test Go files)
- Frontend accounting: included; this repository contributes one frontend-bearing project to a batch
- Persistence: SQLite through `database/sql`, with ordered embedded migrations
- Deployment: single process and single container; one active reconciler process is assumed

## Entities And Invariants

### Device

A device has a stable operator-supplied identifier, display name, normalized labels, lifecycle status, last report sequence, last-seen time, reported revision, and health state.

- IDs contain lowercase letters, digits, hyphens, and dots and never change.
- A report sequence must increase monotonically for a device. Replayed reports are acknowledged without changing state.
- Retired devices cannot receive new assignments.
- Labels are normalized, non-empty key/value pairs with bounded lengths.
- A device is online only when its last report falls within the configured offline window.

### Configuration Revision

A configuration belongs to a named channel and has a monotonically increasing revision number, JSON document, content digest, author, creation time, and publication state.

- The JSON document must be an object and remain within the configured byte limit.
- Draft content may be replaced, but a published revision is immutable.
- Publishing is idempotent and only one digest may occupy a channel/revision pair.
- Rollouts may target only published revisions.

### Rollout

A rollout targets one published revision and a label selector. It owns an ordered set of waves, a health policy, aggregate status, current-wave index, and timestamps.

- States are `draft`, `scheduled`, `running`, `paused`, `completed`, `failed`, `rolling_back`, `rolled_back`, and `cancelled`.
- A rollout may start only from draft or scheduled state and only when its selector matches at least one active device.
- Exactly one wave is active at a time. Wave membership is snapshotted when the rollout starts.
- A wave advances only after its minimum observation window, sufficient reporting coverage, and acceptable unhealthy percentage.
- A policy violation pauses the rollout rather than silently advancing it.
- Completion requires every targeted assignment to report the desired revision as healthy.
- Rollback assigns each device its captured pre-rollout revision; missing prior revisions are recorded and skipped.

### Assignment And Observation

An assignment is the desired revision for one device within a rollout. Reports update the observed revision and health without erasing assignment history.

- A device has at most one active desired assignment.
- Assignment changes and device reports are committed transactionally with their audit events.
- Drift begins only when desired and reported revisions differ after the policy grace period.

### Audit Event And Idempotency Record

Audit events are append-only facts with category, subject, actor, timestamp, and structured details. Mutating HTTP requests may carry an `Idempotency-Key`; the key is scoped to method and route and retains the original response.

- An idempotency key cannot be reused with a different request body.
- Stored responses are replayed byte-for-byte with their original status.
- Audit events are never updated or deleted through the API.

## End-To-End Workflows

### 1. Register And Report A Device

An operator registers a device through the API or web interface. The transport validates the request, the device service normalizes labels, and the repository persists the device plus an audit event. A device then posts reports containing a sequence number, applied revision, and health. Reports with a newer sequence update observation state; retries return the current state without applying twice. Invalid or out-of-order reports return a domain conflict.

### 2. Author And Publish Configuration

An operator creates a draft for a channel. The configuration service canonicalizes the JSON document, computes its SHA-256 digest, allocates the next channel revision transactionally, and records an audit event. The draft can be replaced while retaining its revision. Publishing validates the final document and makes it immutable. Duplicate publish requests are successful no-ops; attempts to edit afterward fail with a state-transition error.

### 3. Plan And Execute A Staged Rollout

An operator creates a rollout from a published revision, selector, wave percentages, and health policy. Starting the rollout snapshots matching devices in stable ID order, partitions them into waves, captures their prior revisions, activates the first wave, and creates assignments. A background reconciler periodically evaluates active rollouts. When enough devices report the target revision and health thresholds pass, it completes the wave and activates the next one. If unhealthy or missing reports exceed policy, the rollout pauses with a recorded reason. An operator may resume after remediation.

### 4. Detect And Query Configuration Drift

Device reports update observed state while assignments hold desired state. The query service compares them using the rollout's drift grace period. The API and operational interface expose desired/reported revisions, elapsed divergence, health, and rollout context. Devices are not marked drifted during initial assignment propagation or when offline before any observation.

### 5. Roll Back Or Cancel

An operator can cancel a draft or scheduled rollout without assignments. A running, paused, or failed rollout can enter rollback. The service transactionally replaces target assignments with captured prior revisions, marks devices with no prior revision as skipped, and audits the request. Reports drive rollback completion; once all restorable targets report their prior revision, the reconciler marks the rollout rolled back.

### 6. Inspect Audit History

Operators query recent events by category or subject. The service returns a stable, newest-first view with parsed structured details. Audit failure aborts its associated state change because both use the same SQL transaction.

## Failure Behavior

- Invalid input maps to HTTP 400 with a stable error code and field details.
- Missing entities map to 404; duplicate IDs and stale sequences map to 409.
- Invalid state transitions map to 409 and leave storage unchanged.
- Storage failures map to 500 with a request ID; internal SQL and configuration details are logged but not exposed.
- Reconciler failures are logged with rollout context and retried on the next bounded interval.
- SQLite busy waits are bounded. Request contexts and server shutdown have deadlines.
- A failed wave never activates the next wave. Manual resume is explicit and audited.

## Package Ownership

- `cmd/fleetroll`: process assembly, signal handling, and lifecycle.
- `internal/config`: environment parsing and startup validation.
- `internal/domain`: entities, value normalization, state machines, selectors, wave calculations, and policy evaluation.
- `internal/store`: SQLite migrations, transaction boundaries, repositories, audit history, and idempotency records.
- `internal/service`: application workflows, orchestration, clock use, and reconciliation.
- `internal/httpapi`: JSON contracts, request validation, error mapping, middleware, routing, and health endpoints.
- `internal/clock`: injectable wall clock for deterministic policy tests.
- `frontend`: embedded operational interface and its dependency-free build verification.

Dependencies point from transport and storage adapters toward services and domain rules. Domain code imports neither SQL nor HTTP packages. Services depend on a cohesive store abstraction rather than global database state.

## Persistence And Migrations

SQLite runs in WAL mode with foreign keys enabled and a bounded busy timeout. Numbered embedded migrations are applied inside an exclusive migration transaction and recorded in `schema_migrations`. Tables cover devices, config revisions, rollouts, waves, assignments, audit events, and idempotency records. JSON fields retain normalized selectors, labels, policy, and event details. Foreign keys prevent orphaned rollout records; unique constraints enforce device IDs, channel revisions, and one wave index per rollout.

The initial schema is version 1. Future migrations must only append a higher version and remain safe to re-run. Development uses `./data/fleetroll.db`; tests use isolated temporary database files.

## HTTP Contracts

All endpoints use JSON except the embedded interface:

- `GET /healthz` reports process health; `GET /readyz` verifies database access.
- `POST /api/devices`, `GET /api/devices`, and `GET /api/devices/{id}` manage and inspect devices.
- `POST /api/devices/{id}/reports` ingests monotonic device observations.
- `POST /api/configs`, `PUT /api/configs/{id}`, `POST /api/configs/{id}/publish`, and `GET /api/configs` manage revisions.
- `POST /api/rollouts`, `POST /api/rollouts/{id}/start`, `pause`, `resume`, `rollback`, or `cancel`, and `GET /api/rollouts` expose rollout operations.
- `GET /api/drift` provides the current drift projection.
- `GET /api/audit` provides immutable event history.

Responses use `{\"data\": ...}` for success and `{\"error\": {\"code\", \"message\", \"fields\"}, \"request_id\": ...}` for failure. Collection endpoints accept bounded `limit` and `offset` parameters. Mutating endpoints accept `Idempotency-Key`.

## Concurrency, Idempotency, And Validation

- SQLite write transactions serialize allocation of channel revisions and rollout transitions.
- Services re-read a rollout inside each transition transaction and validate its current state.
- The reconciler acquires an in-process non-blocking guard so intervals cannot overlap.
- Device report sequence numbers make ingestion naturally idempotent.
- HTTP idempotency records protect operator retries and reject key/body mismatches.
- JSON decoding rejects unknown fields and multiple top-level values.
- Request bodies, labels, selectors, page size, wave count, and configuration document size are bounded.
- All time comparisons use an injected clock and UTC storage.

## Frontend

The embedded interface is an operational workspace, not a marketing page. It presents fleet status, configuration revisions, rollouts, and drift in compact tabular views. Operators can register devices, author and publish configuration, create a rollout, and trigger valid transitions. Loading, empty, validation, success, and server-error states are visible. Layout collapses to a usable single-column flow on mobile; controls retain stable dimensions and do not overlap.

## Test Plan

- Domain tests cover identifiers, labels, selectors, wave partitioning, state transitions, policy thresholds, and drift grace periods.
- Store tests cover migrations, constraints, transaction rollback, report ordering, revision allocation, and idempotency conflicts.
- Service tests cover registration/reporting, immutable publication, rollout start/advance/pause/resume/rollback, and deterministic reconciliation.
- HTTP integration tests cover JSON validation, error mapping, idempotent replay, and one representative full workflow.
- Runtime verification starts the documented server, probes health/readiness, creates and publishes a revision, registers devices, starts a rollout, posts reports, observes completion, and confirms an invalid transition is rejected.

Commands:

```powershell
go test ./... -count=1
go vet ./...
go build ./...
go run ./cmd/fleetroll
```

Frontend verification runs `npm run build` in `frontend`, then exercises the main interface at desktop and mobile viewport sizes.

## Implementation Slices

1. Configuration, clock, domain values, device registration, SQLite bootstrap, device APIs, and device reporting.
2. Configuration revision authoring, digesting, publication, persistence, APIs, and unit tests.
3. Rollout plans, selectors, wave partitioning, state transitions, assignments, and lifecycle APIs.
4. Reconciliation, policy evaluation, drift projection, rollback behavior, and audit queries.
5. Embedded frontend, operational forms and tables, Docker packaging, documentation, and runtime verification.

Each slice connects externally visible behavior through services and domain rules to durable storage. The scale target is reached through these complete behaviors rather than repetitive entity CRUD or generated filler.
