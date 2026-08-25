# FleetRoll

FleetRoll is a self-contained control plane for staged IoT configuration rollout. It registers edge devices, publishes immutable JSON configuration revisions, snapshots rollout targets by labels, advances waves against health policy, detects drift, coordinates rollback, and preserves an audit trail.

The repository is a correct `standard`-tier baseline for controlled reliability evaluation. It contains the complete operational product and its ordinary regression coverage.

## Requirements

- Go 1.24 or newer
- Node.js 20 or newer only for the dependency-free frontend verification command
- Docker is optional

SQLite is embedded through the pure-Go `modernc.org/sqlite` driver, so a separate database server and C compiler are not required.

## Run Locally

```powershell
go mod download
go run ./cmd/fleetroll
```

Open [http://127.0.0.1:8080](http://127.0.0.1:8080). The application creates `./data/fleetroll.db`, runs schema migrations, starts the rollout reconciler, and serves both the JSON API and operational interface.

Environment variables are documented in `.env.example`. PowerShell example:

```powershell
$env:FLEETROLL_ADDRESS = "127.0.0.1:8090"
$env:FLEETROLL_DATABASE = ".\data\local.db"
go run ./cmd/fleetroll
```

Configuration defaults are safe for local development. In production, bind the service only behind an authenticated reverse proxy because FleetRoll intentionally does not implement identity management.

## Core Workflow

1. Register one or more devices with a shared label such as `site=shanghai`.
2. Create a JSON configuration draft and publish it.
3. Create a rollout selecting `site=shanghai`, then start it.
4. Submit monotonic device reports using the assigned `channel@revision` value.
5. The reconciler evaluates report coverage and health after each observation window, advances the next wave, or pauses the rollout.
6. Inspect configuration drift and immutable audit history from the interface or API.

The default policy uses a 30-second observation window. For a quick local exercise, create a rollout with `1s` observation, `30s` timeout, and `0s` drift grace.

## API

Health and readiness:

```text
GET /healthz
GET /readyz
```

Operational resources:

```text
POST /api/devices
GET  /api/devices
GET  /api/devices/{id}
POST /api/devices/{id}/reports

POST /api/configs
GET  /api/configs
GET  /api/configs/{id}
PUT  /api/configs/{id}
POST /api/configs/{id}/publish

POST /api/rollouts
GET  /api/rollouts
GET  /api/rollouts/{id}
POST /api/rollouts/{id}/start
POST /api/rollouts/{id}/pause
POST /api/rollouts/{id}/resume
POST /api/rollouts/{id}/rollback
POST /api/rollouts/{id}/cancel

GET /api/drift
GET /api/audit
```

Mutating calls may supply `Idempotency-Key` with 8-128 characters. Reusing the key and request body replays the stored response; reusing it with different content returns `409 idempotency_key_reused`. Set `X-Actor` to identify the operator in audit events.

Example registration:

```powershell
$body = @{ id = "gateway-shanghai-01"; name = "Shanghai gateway 01"; labels = @{ site = "shanghai" } } | ConvertTo-Json
Invoke-RestMethod -Method Post -Uri http://127.0.0.1:8080/api/devices -ContentType application/json -Headers @{ "X-Actor" = "local-admin" } -Body $body
```

Success responses use `{"data": ...}`. Errors use a stable code, safe message, optional field details, and request ID:

```json
{
  "error": {
    "code": "invalid_wave_total",
    "message": "wave percentages must total 100",
    "fields": { "wave_percentages": "current total is 90" }
  },
  "request_id": "req_..."
}
```

## Tests And Checks

```powershell
gofmt -w .
go test ./... -count=1
go vet ./...
go build ./...
npm --prefix frontend run build
```

Tests use isolated temporary SQLite databases and injected clocks. They do not require external services or depend on the wall clock.

## Architecture

- `internal/domain` owns device invariants, immutable configuration revisions, selectors, wave partitioning, rollout state transitions, health policy, drift values, and audit facts.
- `internal/service` orchestrates transactional application workflows and the periodic rollout reconciler.
- `internal/store` owns SQLite migrations, SQL constraints, repository behavior, transaction boundaries, assignment synchronization, audit history, and idempotency responses.
- `internal/httpapi` owns routing, strict JSON contracts, error mapping, request timeouts, recovery, logging, and embedded frontend delivery.
- `frontend` is a dependency-free responsive operations workspace embedded into the Go binary.
- `cmd/fleetroll` assembles the process and handles startup, signals, shutdown, and cleanup.

See `docs/project-design.md` for entity invariants, six end-to-end workflows, failure behavior, persistence strategy, and implementation slices.

## Persistence And Operations

Migrations are ordered in `internal/store/migrations.go` and recorded in `schema_migrations`. SQLite uses foreign keys, WAL mode, a five-second busy timeout, and bounded connection pooling. Back up a stopped instance by copying its database file. For a live backup, use SQLite's backup tooling so WAL contents are included.

The process exposes structured JSON logs on stdout. `/healthz` proves the HTTP process is alive; `/readyz` performs a database query. `SIGINT` and `SIGTERM` stop reconciliation, drain HTTP requests within the configured timeout, and close the database.

## Container

```powershell
docker build -t fleetroll:local .
docker run --rm -p 8080:8080 -v fleetroll-data:/app/data fleetroll:local
```

The Dockerfile uses portable Alpine images and builds the pure-Go binary for the target architecture selected by Docker. No local binary or architecture-specific artifact is copied into the image.
