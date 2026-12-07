# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

Netrove is a network device configuration backup system (an Oxidized-style tool): one Go binary that is the
control plane, the remote collector, the CLI and a device simulator, plus an embedded React management UI.

## Commands

```sh
make test            # go test -race ./...
make lint            # go vet + golangci-lint (v2 config in .golangci.yml; gofmt + goimports enforced)
make generate        # regenerate internal/apigen and pkg/client from api/openapi.yaml
make run             # controller on http://127.0.0.1:8080 over plain HTTP, state in ./data
make build           # bin/netrove
make ui              # rebuild web UI into web/dist (npm ci, generate, test, build)

go test -race ./internal/scheduler -run TestName   # single test
```

Web UI (`web/ui`, Node 22+): `npm run dev` (Vite on :5173, proxies `/api` to `make run` on :8080),
`npm test` (vitest), `npm run typecheck`, `npm run generate` (TS types from the OpenAPI spec).

Store tests always run on SQLite. To also run them against PostgreSQL/MySQL, set
`NETROVE_TEST_POSTGRES_URL` / `NETROVE_TEST_MYSQL_URL` (each test creates and drops its own database;
see `internal/store/storetest`). CI runs all three.

Local Docker environment: `scripts/start.sh` (`--no-build`, `--fresh` to wipe data) builds the image from the
checkout and runs `deploy/docker-compose.dev.yml` — controller on https://localhost:8443 plus a simulated
switch the controller reaches as `sim:2222`; it prints the first-time setup code.

To try backups end to end without hardware: `netrove simulate-device` starts a fake Cisco IOS-XE switch on
127.0.0.1:2222 (SSH) / 2323 (Telnet), user `lab`, password `lab-password`; `--change` mutates its config.

## Generated and committed artifacts — CI fails if stale

- `api/openapi.yaml` is the single source of truth for the REST API. After editing it, run `make generate`
  **and** `make ui` (or `npm run generate` in `web/ui`), and commit `internal/apigen/apigen.gen.go`,
  `pkg/client/client.gen.go` and `web/ui/src/api/schema.d.ts`. Never hand-edit those files.
- `web/dist` is the committed, embedded UI bundle (`go build` needs no Node). Any change under `web/ui/src`
  requires `make ui` and committing the new `web/dist` (`make check-ui` verifies this).

## Architecture

**Roles in one binary.** `cmd/netrove` calls `pkg/app.Main`; `internal/cli` defines the server roles
(`controller`, `collector`, `simulate-device`) and kubectl-style client commands (`get`, `create`, `set`,
`apply -f`, `-o yaml`). Client commands talk to the server **only** through the REST API via `pkg/client`.
`pkg/ext` is the public extension Registry that other editions (Enterprise: SSO etc.) fill before calling
`app.Main`; the core never imports edition code. Treat `pkg/` as a versioned public contract.

**Database is the single source of truth**, and only the control plane touches it (`internal/store`, raw SQL,
no ORM, SQLite default / PostgreSQL / MySQL 8.0+). Schedules, queues, history and even Prometheus metrics
(`internal/metrics`, computed at scrape time) are read from the DB rather than kept in memory, so they
survive restarts and agree across controller replicas.

**Backup pipeline:**
1. `internal/scheduler`: `device_state` holds each device's next run (from its backup group's interval /
   daily / cron schedule, plus a stable per-device spread). The planner turns due devices into queued runs
   (max one active per device; open circuit breaker → a visible *skipped* run).
2. Collectors claim runs under a renewable **lease** respecting group concurrency; a reaper fails/retries
   runs whose lease lapses. `internal/worker` executes leased jobs from either source: the scheduler
   directly (controller's built-in collector) or the API (remote collectors via `internal/remote`, which
   register with a node-pool join token from `internal/nodes` and only make outbound HTTPS calls).
3. `internal/collect` logs in (SSH, Telnet, ssh-then-telnet) and runs the template's commands. It returns
   raw output, timings and a `internal/failure` class only — no cleaning, storage or output.
4. Back on the control plane: `internal/templates` renders/cleans/validates output; `internal/versions`
   stores it deduplicated (zstd, keyed by SHA-256; unchanged config → no new version); retries with backoff
   and the circuit breaker are driven by the failure class; `internal/output` delivers versions to git
   targets through a durable delivery queue (Oxidized-compatible repo layouts; overtaken deliveries are
   marked superseded). Every step writes to the per-run log (`internal/runlog`) in plain words.

**Inventory** (`internal/inventory`): devices, access profiles, credentials, backup groups, output groups,
scopes. A device is ready once it has a template, an access profile with ≥1 credential, a backup group and an
output group. Credentials are AES-256-GCM encrypted under a master key (`internal/secrets`) kept outside the
DB (`master.key` in the data dir or `NETROVE_MASTER_KEY`).

**Device templates** are declarative YAML in `internal/templates/builtin/` (login prompts, commands, output
cleaning/masking). Adding a platform should mean a YAML file plus recorded test sessions
(`internal/templates/testdata`), not Go code. `internal/collect/fakedevice` is an SSH fake CLI for collector
tests.

**API server** (`internal/apiserver`) implements `apigen.StrictServerInterface`. Key rules:
- Authorization: `operationAccess` in `authz.go` lists every operation (public / collector token / minimum
  role viewer < operator < admin). A missing entry is denied — **add one for every new operation**; a test
  checks the spec and the map agree.
- Device visibility: non-admin users see only devices granted via `--all-devices` or their scopes
  (`scopes.go`). Devices outside the caller's view, and their runs, logs, versions and diffs, must behave as
  if they don't exist anywhere (API, CLI, UI), and created/changed devices must stay inside the caller's
  scopes. New device-related endpoints must apply this filter.
- Errors are RFC 9457 problem responses (`problem.go`); input validation uses `internal/validate`, which
  collects all problems at once rather than failing on the first.

## Conventions

- Schema changes: add `internal/store/migrations/{sqlite,postgres,mysql}/NNNN_name.sql` — one file per
  dialect with the same number and name (a test enforces this). Prefer SQL all three accept; keep dialect
  differences inside `internal/store`.
- Standard library first; new dependencies need justification. No ORMs, no web frameworks.
- US English everywhere. User-visible errors say what failed and what to do next.
- Pre-v0.2: interfaces and the DB schema may still change, but `pkg/ext` changes must stay backwards
  compatible within a minor release.
